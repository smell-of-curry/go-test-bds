package gotestbds

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/df-mc/go-nethernet"
	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"
	"github.com/sandertv/gophertunnel/minecraft"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// testNetherNet limits transport setup before the larger Bedrock login and pack download.
type testNetherNet struct{ minecraft.NetherNet }

func (n testNetherNet) DialContextIdentity(ctx context.Context, address, token string, key *ecdsa.PrivateKey) (net.Conn, error) {
	local := loopbackNetherNetKey(address)
	host, _, _ := net.SplitHostPort(local)
	ip := net.ParseIP(host)
	if local != "" && ip == nil && n.Dialer.API == nil {
		// A named local target may resolve to either address family. Retain
		// the existing general local configuration for that case.
		n.Dialer.API = loopbackNetherNetAPI()
	}
	return dialTransport(ctx, local, func(attempt context.Context) (net.Conn, error) {
		if ip == nil || n.Dialer.API != nil {
			return n.NetherNet.DialContextIdentity(attempt, address, token, key)
		}
		// Native BDS can bind its listener to one literal loopback address.
		// A fresh, loopback-only UDP mux per attempt keeps ICE off unrelated
		// interfaces and gives simultaneous local clients separate sockets.
		api, mux, err := literalLoopbackNetherNetAPI(ip)
		if err != nil {
			return nil, err
		}
		network := n.NetherNet
		network.Dialer.API = api
		conn, err := network.DialContextIdentity(attempt, address, token, key)
		owned, err := ownLoopbackMux(conn, mux, err)
		if err != nil {
			return nil, err
		}
		logLocalNetherNetRoute(n.Log, owned)
		return owned, nil
	})
}

// PingContext bounds the optional status probe that runs before signaling.
func (n testNetherNet) PingContext(ctx context.Context, address string) ([]byte, error) {
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return n.NetherNet.PingContext(probe, address)
}

// loopbackNetherNetKey identifies a local signaling endpoint for ICE configuration
// and per-listener negotiation scheduling. Remote targets keep their default API.
func loopbackNetherNetKey(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		host = ip.String()
	} else if strings.EqualFold(host, "localhost") {
		host = "localhost"
	} else {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	return net.JoinHostPort(host, port)
}

// loopbackNetherNetAPI includes the interface a locally bound BDS can reach.
// Pion excludes loopback candidates by default. Other candidates remain
// available in case a local signaling endpoint advertises another route.
func loopbackNetherNetAPI() *webrtc.API {
	var settings webrtc.SettingEngine
	settings.SetIncludeLoopbackCandidate(true)
	settings.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	settings.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4, webrtc.NetworkTypeUDP6})
	return webrtc.NewAPI(webrtc.WithSettingEngine(settings))
}

// literalLoopbackNetherNetAPI binds a single fresh UDP socket on the literal
// signaling address. Neither external interface addresses nor alternate address
// families are offered to a BDS listener bound to this local address.
func literalLoopbackNetherNetAPI(ip net.IP) (*webrtc.API, ice.UDPMux, error) {
	if !ip.IsLoopback() {
		return nil, nil, errors.New("literal local NetherNet mux needs a loopback address")
	}
	network, family := "udp6", webrtc.NetworkTypeUDP6
	if v4 := ip.To4(); v4 != nil {
		ip = v4
		network, family = "udp4", webrtc.NetworkTypeUDP4
	}
	udp, err := net.ListenUDP(network, &net.UDPAddr{IP: ip})
	if err != nil {
		return nil, nil, err
	}
	mux := webrtc.NewICEUDPMux(nil, udp)
	var settings webrtc.SettingEngine
	settings.SetICEUDPMux(mux)
	settings.SetIPFilter(func(candidate net.IP) bool { return candidate.Equal(ip) })
	settings.SetIncludeLoopbackCandidate(true)
	settings.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	settings.SetNetworkTypes([]webrtc.NetworkType{family})
	return webrtc.NewAPI(webrtc.WithSettingEngine(settings)), mux, nil
}

// loopbackPeer retains the concrete peer methods that gophertunnel's packet
// reader, framing, encryption and context handling depend upon.
// A separate mux is owned by each successful connection, never by all bots.
type loopbackPeer struct {
	*nethernet.Conn
	mux        ice.UDPMux
	releaseMux func() error
}

var _ packet.TransportCapabilities = (*loopbackPeer)(nil)

func (p *loopbackPeer) Close() error {
	return errors.Join(p.Conn.Close(), p.releaseMux())
}

func (p *loopbackPeer) Abort() error {
	return errors.Join(p.Conn.Abort(), p.releaseMux())
}

// ownLoopbackMux closes a failed attempt immediately. A successful peer keeps
// its mux until the session ends (whether the caller or remote closes it).
func ownLoopbackMux(conn net.Conn, mux ice.UDPMux, err error) (*loopbackPeer, error) {
	peer, ok := conn.(*nethernet.Conn)
	if err != nil || !ok || peer == nil {
		_ = mux.Close()
		if peer != nil {
			_ = peer.Abort()
		} else if !ok && conn != nil {
			_ = conn.Close()
		}
		if err == nil {
			err = errors.New("local NetherNet dial returned no peer")
		}
		return nil, err
	}
	release := sync.OnceValue(mux.Close)
	go func() {
		<-peer.Context().Done()
		_ = release()
	}()
	return &loopbackPeer{Conn: peer, mux: mux, releaseMux: release}, nil
}

// logLocalNetherNetRoute reports only candidate classes and counts, without
// endpoint addresses, keys, or identities. The test runner can distinguish a
// proven loopback ICE route from a successful connection by another route.
func logLocalNetherNetRoute(log *slog.Logger, peer *loopbackPeer) {
	if log == nil {
		log = slog.Default()
	}
	local, _ := peer.LocalAddr().(*nethernet.Addr)
	remote, _ := peer.RemoteAddr().(*nethernet.Addr)
	if local == nil || remote == nil {
		return
	}
	classify := func(candidate *webrtc.ICECandidate) string {
		if candidate == nil {
			return "unknown"
		}
		if net.ParseIP(candidate.Address).IsLoopback() {
			return "loopback"
		}
		return "other"
	}
	log.Info("local NetherNet ICE established",
		"local_candidates", len(local.Candidates),
		"remote_candidates", len(remote.Candidates),
		"local_route", classify(local.SelectedCandidate),
		"remote_route", classify(remote.SelectedCandidate))
}

// One local BDS endpoint may receive several bots launched by the same CLI.
// Schedule only ICE negotiations, not their Minecraft login, pack downloads,
// or established sessions. The gate is released between attempts so another
// bot can try while a failed peer backs off and is cleaned up.
var loopbackAttempts struct {
	sync.Mutex
	byAddress map[string]*attemptGate
}

type attemptGate struct {
	token chan struct{}
	users int
}

// acquireLoopbackAttempt waits outside the individual ICE handshake timeout.
// It respects caller cancellation and drops unused endpoint entries.
func acquireLoopbackAttempt(ctx context.Context, address string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if address == "" {
		return func() {}, nil
	}
	loopbackAttempts.Lock()
	if loopbackAttempts.byAddress == nil {
		loopbackAttempts.byAddress = make(map[string]*attemptGate)
	}
	gate := loopbackAttempts.byAddress[address]
	if gate == nil {
		gate = &attemptGate{token: make(chan struct{}, 1)}
		loopbackAttempts.byAddress[address] = gate
	}
	gate.users++
	loopbackAttempts.Unlock()

	forget := func() {
		loopbackAttempts.Lock()
		gate.users--
		if gate.users == 0 {
			delete(loopbackAttempts.byAddress, address)
		}
		loopbackAttempts.Unlock()
	}
	select {
	case gate.token <- struct{}{}:
		unlock := func() {
			<-gate.token
			forget()
		}
		if err := ctx.Err(); err != nil {
			unlock()
			return nil, err
		}
		return unlock, nil
	case <-ctx.Done():
		forget()
		return nil, ctx.Err()
	}
}

// dialTransport budgets up to 40 seconds for three handshakes and two pauses,
// plus any waiting for another local client's attempt. All waiting honors the
// caller's deadline. Each retry uses a fresh peer.
func dialTransport(ctx context.Context, local string, dial func(context.Context) (net.Conn, error)) (net.Conn, error) {
	for attempt := 1; ; attempt++ {
		release, err := acquireLoopbackAttempt(ctx, local)
		if err != nil {
			return nil, err
		}
		handshake, cancel := context.WithTimeout(ctx, 12*time.Second)
		conn, err := dial(handshake)
		timedOut := errors.Is(handshake.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded)
		cancel()
		if err != nil && conn != nil {
			// A failed NetherNet dial can wrap a nil *Conn in a non-nil net.Conn.
			// Close only a real, partially opened transport before retrying.
			if peer, ok := conn.(*nethernet.Conn); !ok || peer != nil {
				_ = conn.Close()
			}
			conn = nil
		}
		release()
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
