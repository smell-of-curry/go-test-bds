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

// dialTransport uses the upstream NetherNet default of 15 seconds per handshake.
// Each retry uses a fresh peer and keeps the caller's deadline for the whole join.
func dialTransport(ctx context.Context, dial func(context.Context) (net.Conn, error)) (net.Conn, error) {
	for attempt := 1; ; attempt++ {
		handshake, cancel := context.WithTimeout(ctx, 15*time.Second)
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
