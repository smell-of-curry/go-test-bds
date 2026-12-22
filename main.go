// Command gotestbds connects headless test clients ("bots") to a Minecraft
// Bedrock Dedicated Server so that a Script API addon can drive them and assert
// against the result.
//
// The bots do not authenticate with Xbox Live, so dial the dedicated server
// directly rather than a proxy that terminates authentication.
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/FDUTCH/dummy_item_blocks/dummy"
	"github.com/google/uuid"
	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol/login"
	"github.com/smell-of-curry/go-test-bds/gotestbds"
	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
	"github.com/smell-of-curry/go-test-bds/gotestbds/control"
	"github.com/smell-of-curry/go-test-bds/gotestbds/skinfile"
)

// botIdentityNamespace keeps a bot's UUID stable across runs so the server sees
// the same player returning rather than a new one each time. Tests that depend
// on persisted player data need that.
var botIdentityNamespace = uuid.MustParse("6f1c2a94-3d8f-4f2b-9f2c-1a5b7d9e0c31")

func main() {
	exitCode := 0
	defer func() {
		if exitCode != 0 {
			os.Exit(exitCode)
		}
	}()

	config, err := ReadConfig()
	if err != nil {
		slog.Error("reading config", "error", err)
		exitCode = 1
		return
	}

	// Gives the bots block and item knowledge for identifiers the server has
	// but vanilla dragonfly does not, which makes their actions more accurate.
	dummy.Register()

	var level slog.Level
	if err := level.UnmarshalText([]byte(config.LogLevel)); err != nil {
		slog.Error("invalid log level", "value", config.LogLevel, "error", err)
		exitCode = 1
		return
	}
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go watchStackDump(logger)

	checkedSkins := map[string]bool{}
	for i := 0; i < config.Bots.Count; i++ {
		path := config.SkinPath(config.BotName(i))
		if path == "" || checkedSkins[path] {
			continue
		}
		if _, _, _, err := skinfile.Decode(path); err != nil {
			slog.Error("skin", "path", path, "error", err)
			exitCode = 1
			return
		}
		checkedSkins[path] = true
	}

	var fleet *gotestbds.Fleet
	if config.Control.Address != "" {
		fleet = gotestbds.NewFleet()
		ctl := control.New(os.Getenv("GOTESTBDS_CONTROL_TOKEN"), fleet, logger.With("src", "control"))
		if err := ctl.Start(config.Control.Address); err != nil {
			slog.Error("starting control", "error", err)
			exitCode = 1
			return
		}
		defer ctl.Close()
	}

	logger.Info("starting bots",
		"address", config.Network.ServerAddress,
		"count", config.Bots.Count,
	)

	var (
		wg       sync.WaitGroup
		failures = make(chan error, config.Bots.Count)
	)
	for i := 0; i < config.Bots.Count; i++ {
		name := config.BotName(i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := runBot(ctx, config, name, logger, fleet); err != nil {
				logger.Error("bot stopped", "bot", name, "error", err)
				failures <- err
			}
		}()
	}
	wg.Wait()
	close(failures)

	// A bot that stops because we asked it to is not a failure.
	if ctx.Err() != nil {
		logger.Info("shut down")
		return
	}
	if len(failures) > 0 {
		exitCode = 1
		return
	}
}

// runBot connects a single bot and blocks until it disconnects or ctx is done.
//
// @param ctx Cancelled to disconnect the bot.
// @param config The resolved runner configuration.
// @param name The bot's display name.
// @param logger Logger, tagged with the bot's name for this bot's records.
// @returns nil once the bot disconnects cleanly, or the error that stopped it.
func runBot(ctx context.Context, config Config, name string, logger *slog.Logger, fleet *gotestbds.Fleet) error {
	dialer := minecraft.Dialer{
		// No TokenSource: these are offline identities. The server must
		// accept unauthenticated clients (BDS `online-mode=false`).
		IdentityData: login.IdentityData{
			DisplayName: name,
			Identity:    uuid.NewSHA1(botIdentityNamespace, []byte(name)).String(),
		},
		// Packet decode failures close the connection; without this they vanish.
		ErrorLog: logger.With("bot", name),
		// Batches containing many subchunks can exceed the 16 MiB default.
		// A nil DownloadResourcePack would download every offered texture pack.
		DownloadResourcePack: func(uuid.UUID, string, int, int) bool { return false },
		MaxDecompressedLen:   256 << 20,
	}
	if err := applyBotSkin(&dialer.ClientData, config, name); err != nil {
		return err
	}

	test := &gotestbds.Test{
		Dialer:                   dialer,
		RemoteAddress:            config.Network.ServerAddress,
		Logger:                   logger.With("bot", name),
		Fleet:                    fleet,
		ItemInteractionTransport: actor.ItemInteractionTransport(config.Network.ItemInteractionTransport),
	}

	err := test.RunCtx(ctx)
	if err != nil && errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

// applyBotSkin is shared by every login; distinct actors retain distinct skins.
func applyBotSkin(data *login.ClientData, config Config, name string) error {
	if path := config.SkinPath(name); path != "" {
		return skinfile.Apply(data, path, config.Skin.Slim, name)
	}
	return nil
}
