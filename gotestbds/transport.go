package gotestbds

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"log/slog"
	"net"
	"time"

	"github.com/sandertv/gophertunnel/minecraft"
)

// testNetherNet limits transport setup before the larger Bedrock login and pack download.
type testNetherNet struct{ minecraft.NetherNet }

func (n testNetherNet) DialContextIdentity(ctx context.Context, address, token string, key *ecdsa.PrivateKey) (net.Conn, error) {
	return dialTransport(ctx, func(attempt context.Context) (net.Conn, error) {
		return n.NetherNet.DialContextIdentity(attempt, address, token, key)
	})
}

// PingContext bounds the optional status probe that runs before signaling.
func (n testNetherNet) PingContext(ctx context.Context, address string) ([]byte, error) {
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return n.NetherNet.PingContext(probe, address)
}

// dialTransport budgets up to 40 seconds for three handshakes and two pauses.
// Including the optional probe, a late success can still leave 47 seconds
// for Bedrock login and resource packs on a fresh 90-second rejoin.
// Each retry uses a fresh peer and keeps the caller's deadline for the whole join.
func dialTransport(ctx context.Context, dial func(context.Context) (net.Conn, error)) (net.Conn, error) {
	for attempt := 1; ; attempt++ {
		handshake, cancel := context.WithTimeout(ctx, 12*time.Second)
		conn, err := dial(handshake)
		timedOut := errors.Is(handshake.Err(), context.DeadlineExceeded)
		cancel()
		if err == nil || !timedOut || ctx.Err() != nil || attempt >= 3 {
			return conn, err
		}
		slog.Warn("NetherNet handshake timed out, retrying transport", "attempt", attempt)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}
