package main

import (
	"flag"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/restartfu/gophig"
	"github.com/restartfu/gophig/codecs"
	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
)

// Config controls how the runner connects bots to a server.
type Config struct {
	// LogLevel is one of debug, info, warn or error.
	LogLevel string
	Network  struct {
		// ServerAddress is the host:port the bots dial. Point this at the
		// Bedrock server directly rather than at a proxy that terminates Xbox
		// authentication: bots have no Xbox identity.
		ServerAddress string
		// ItemInteractionTransport is auth-input (BDS default) or
		// inventory-transaction for servers using the legacy click handler.
		ItemInteractionTransport string
	}
	Bots struct {
		// Name is the display name of the first bot. Additional bots append
		// their index, e.g. TestBot, TestBot2, TestBot3.
		//
		// The addon finds its bots by name, so this has to match whatever the
		// test suite expects.
		Name string
		// Count is how many bots to connect. Suites that exercise trading,
		// battling or any other two-player feature need more than one.
		Count int
	}
	// Control is the external instruction HTTP API. An empty address leaves it off.
	Control struct {
		Address string
	}
	// Skin is an optional PNG applied to the bot at login. An empty path keeps
	// the default client skin.
	Skin struct {
		Path string
		Slim bool
		// ByBot overrides Path for an exact bot display name.
		ByBot map[string]string
	}
}

// DefaultConfig returns the configuration used when no config file or flag is
// supplied.
func DefaultConfig() Config {
	c := Config{}
	c.LogLevel = "info"
	c.Network.ServerAddress = "127.0.0.1:19132"
	c.Network.ItemInteractionTransport = string(actor.ItemInteractionAuthInput)
	c.Bots.Name = "TestBot"
	c.Bots.Count = 1
	return c
}

// fileConfig accepts old files with capture disabled. A shadow listener must
// never silently turn into an ordinary bot session after an upgrade.
type fileConfig struct {
	Config
	Viewer struct{ Enabled bool }
	Shadow struct{ Listen string }
	Record string
}

func (f fileConfig) validateHeadless() error {
	enabled := f.Viewer.Enabled
	if v := strings.ToLower(os.Getenv("GOTESTBDS_VIEWER")); v != "" {
		enabled = v != "0" && v != "false" && v != "off" && v != "no"
	}
	if enabled || f.Record != "" || f.Shadow.Listen != "" ||
		os.Getenv("GOTESTBDS_RECORD") != "" || os.Getenv("GOTESTBDS_SHADOW_LISTEN") != "" {
		return fmt.Errorf("viewer, recording and shadow modes have been removed. Use a separate game client for visual evidence")
	}
	return nil
}

// ReadConfig resolves the runner's configuration.
//
// Sources are applied in increasing order of precedence: the defaults, then
// config.toml (created with the defaults when absent), then GOTESTBDS_*
// environment variables, then command line flags. CI passes flags; a developer
// running locally gets the config file.
//
// @returns the resolved configuration.
// @throws an error if config.toml exists but cannot be read or written.
func ReadConfig() (Config, error) {
	g := gophig.NewGophig[fileConfig]("./config.toml", codecs.TOMLMarshaler{}, os.ModePerm)
	file, err := g.LoadConf()
	c := file.Config
	if os.IsNotExist(err) {
		c = DefaultConfig()
		if err = gophig.NewGophig[Config]("./config.toml", codecs.TOMLMarshaler{}, os.ModePerm).SaveConf(c); err != nil {
			return Config{}, err
		}
	} else if err != nil {
		return Config{}, err
	}

	if err := file.validateHeadless(); err != nil {
		return Config{}, err
	}

	// A config file written by an older version leaves these zeroed.
	def := DefaultConfig()
	if c.Bots.Name == "" {
		c.Bots.Name = def.Bots.Name
	}
	if c.Bots.Count <= 0 {
		c.Bots.Count = 1
	}
	applyEnv(&c)
	if err := applyFlags(&c); err != nil {
		return Config{}, err
	}
	return c, nil
}

// applyEnv overlays GOTESTBDS_* environment variables onto a configuration.
//
// @param c The configuration to modify in place.
func applyEnv(c *Config) {
	if v := os.Getenv("GOTESTBDS_ITEM_INTERACTION_TRANSPORT"); v != "" {
		c.Network.ItemInteractionTransport = v
	}
	if v := os.Getenv("GOTESTBDS_ADDRESS"); v != "" {
		c.Network.ServerAddress = v
	}
	if v := os.Getenv("GOTESTBDS_BOT_NAME"); v != "" {
		c.Bots.Name = v
	}
	if v := os.Getenv("GOTESTBDS_LOG_LEVEL"); v != "" {
		c.LogLevel = v
	}
	if v := os.Getenv("GOTESTBDS_BOTS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			c.Bots.Count = n
		}
	}
	if v, ok := os.LookupEnv("GOTESTBDS_CONTROL"); ok {
		c.Control.Address = normalizeControl(v)
	}
	if v := os.Getenv("GOTESTBDS_SKIN"); v != "" {
		c.Skin.Path = v
	}
	if v := os.Getenv("GOTESTBDS_SKIN_SLIM"); v != "" {
		switch strings.ToLower(v) {
		case "1", "true", "yes", "on":
			c.Skin.Slim = true
		case "0", "false", "no", "off":
			c.Skin.Slim = false
		}
	}
}

// applyFlags overlays command line flags onto a configuration.
//
// @param c The configuration to modify in place. Its current values become the
// flag defaults, so an unspecified flag changes nothing.
// @returns an error if the flags could not be parsed or are invalid.
func applyFlags(c *Config) error {
	set := flag.NewFlagSet(os.Args[0], flag.ContinueOnError)
	address := set.String("address", c.Network.ServerAddress, "host:port of the Bedrock server to dial")
	itemTransport := set.String("item-interaction-transport", c.Network.ItemInteractionTransport, "item-click packet: auth-input (BDS) or inventory-transaction (legacy servers)")
	name := set.String("name", c.Bots.Name, "display name of the first bot")
	count := set.Int("bots", c.Bots.Count, "number of bots to connect")
	logLevel := set.String("log-level", c.LogLevel, "debug, info, warn or error")
	controlAddr := set.String("control", c.Control.Address, "host:port for the external instruction HTTP API (empty disables; loopback by default)")
	skinPath := set.String("skin", c.Skin.Path, "PNG skin applied at login (64x32, 64x64, or 128x128)")
	skinSlim := set.Bool("skin-slim", c.Skin.Slim, "use the slim arm model for --skin")
	botSkins := skinOverrides{}
	for name, path := range c.Skin.ByBot {
		botSkins[name] = path
	}
	set.Var(&botSkins, "bot-skin", "override one bot's login skin: name=PNG path (repeatable)")

	if err := set.Parse(os.Args[1:]); err != nil {
		return err
	}
	if *count <= 0 {
		return fmt.Errorf("bots must be at least 1, got %d", *count)
	}
	if *address == "" {
		return fmt.Errorf("address must not be empty")
	}
	transport, err := actor.ParseItemInteractionTransport(*itemTransport)
	if err != nil {
		return err
	}

	c.Network.ServerAddress = *address
	c.Network.ItemInteractionTransport = string(transport)
	c.Bots.Name = *name
	c.Bots.Count = *count
	c.LogLevel = *logLevel
	c.Control.Address = normalizeControl(*controlAddr)
	c.Skin.Path = *skinPath
	c.Skin.Slim = *skinSlim
	c.Skin.ByBot = botSkins
	return nil
}

// SkinPath selects the exact-name override, otherwise the shared login skin.
func (c Config) SkinPath(name string) string {
	if path, ok := c.Skin.ByBot[name]; ok {
		return path
	}
	return c.Skin.Path
}

type skinOverrides map[string]string

func (s *skinOverrides) Set(value string) error {
	name, path, ok := strings.Cut(value, "=")
	if !ok || strings.TrimSpace(name) == "" || strings.TrimSpace(path) == "" {
		return fmt.Errorf("bot-skin requires name=PNG path")
	}
	if *s == nil {
		*s = skinOverrides{}
	}
	(*s)[name] = path
	return nil
}

func (s *skinOverrides) String() string {
	var values []string
	for name, path := range *s {
		values = append(values, name+"="+path)
	}
	sort.Strings(values)
	return strings.Join(values, ", ")
}

// defaultControlAddr is the loopback bind used when control is enabled without a host.
const defaultControlAddr = "127.0.0.1:24781"

// normalizeControl maps the on/off words onto a loopback address and leaves a
// real host:port untouched. Empty and the off words disable the API.
func normalizeControl(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "0", "false", "no", "off":
		return ""
	case "1", "true", "yes", "on":
		return defaultControlAddr
	default:
		return v
	}
}

// BotName returns the display name for the bot at a zero-based index.
//
// @param index Zero-based bot index.
// @returns the first bot's configured name for index 0, and that name suffixed
// with the one-based index for the rest.
func (c Config) BotName(index int) string {
	if index == 0 {
		return c.Bots.Name
	}
	return fmt.Sprintf("%s%d", c.Bots.Name, index+1)
}
