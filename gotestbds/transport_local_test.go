package gotestbds

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/df-mc/go-nethernet"
	"github.com/df-mc/go-nethernet/endpoint"
	"github.com/pion/webrtc/v4"
	"github.com/sandertv/gophertunnel/minecraft"
)

func TestLiteralLoopbackOffersOnlyItsBoundSocket(t *testing.T) {
	ip := net.ParseIP("127.0.0.1")
	api, mux, err := literalLoopbackNetherNetAPI(ip)
	if err != nil {
		t.Fatal(err)
	}
	defer mux.Close()
	bound := mux.GetListenAddresses()[0].(*net.UDPAddr)
	gatherer, err := api.NewICEGatherer(webrtc.ICEGatherOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer gatherer.Close()
	gathered := make(chan struct{})
	gatherer.OnLocalCandidate(func(candidate *webrtc.ICECandidate) {
		if candidate == nil {
			close(gathered)
		}
	})
	if err := gatherer.Gather(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-gathered:
	case <-time.After(5 * time.Second):
		t.Fatal("local candidate gathering timed out")
	}
	candidates, err := gatherer.GetLocalCandidates()
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) == 0 {
		t.Fatal("local listener has no usable candidate")
	}
	for _, c := range candidates {
		if c.Typ != webrtc.ICECandidateTypeHost || !net.ParseIP(c.Address).Equal(ip) || int(c.Port) != bound.Port {
			t.Fatalf("ICE advertised a candidate outside the bound loopback socket: %+v", c)
		}
	}
}

func TestFailedLiteralLoopbackAttemptReleasesItsUDPPort(t *testing.T) {
	_, mux, err := literalLoopbackNetherNetAPI(net.ParseIP("127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	defer mux.Close()
	bound := mux.GetListenAddresses()[0].(*net.UDPAddr)
	var typedNil *nethernet.Conn
	_, err = ownLoopbackMux(typedNil, mux, context.DeadlineExceeded)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("failed connection returned %v", err)
	}
	socket, err := net.ListenUDP("udp4", bound)
	if err != nil {
		t.Fatalf("failed handshake retained its UDP socket: %v", err)
	}
	defer socket.Close()
}

// Exercises real HTTP signaling, ICE, DTLS and SCTP with two independently
// authenticated test peers against one listening UDP port. Both must remain
// connected and exchange independent packets after their negotiations settle.
func TestTwoLocalNetherNetPeersShareOneListener(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	ip := net.ParseIP("127.0.0.1")
	api, mux, err := literalLoopbackNetherNetAPI(ip)
	if err != nil {
		t.Fatal(err)
	}
	defer mux.Close()
	handler, err := endpoint.Serve("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer handler.Close()
	listener, err := (nethernet.ListenConfig{API: api, DisableTrickleICE: true}).Listen(handler)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	type result struct {
		conn net.Conn
		err  error
	}
	accepted := make(chan result, 2)
	go func() {
		for range 2 {
			conn, err := listener.Accept()
			accepted <- result{conn, err}
			if err != nil {
				return
			}
		}
	}()
	started := make(chan result, 2)
	address := "http://" + handler.Addr().String()
	for range 2 {
		key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			conn, err := (testNetherNet{minecraft.NetherNet{}}).DialContextIdentity(ctx, address, "", key)
			started <- result{conn, err}
		}()
	}

	clients := make([]*loopbackPeer, 0, 2)
	defer func() {
		for _, peer := range clients {
			_ = peer.Abort()
		}
	}()
	var failures []error
	for range 2 {
		r := <-started
		if r.err != nil {
			failures = append(failures, r.err)
			continue
		}
		peer, ok := r.conn.(*loopbackPeer)
		if !ok {
			_ = r.conn.Close()
			failures = append(failures, errors.New("dial did not return an owned loopback transport"))
			continue
		}
		clients = append(clients, peer)
	}
	if len(failures) > 0 {
		t.Fatal(errors.Join(failures...))
	}
	servers := make(map[uint16]*nethernet.Conn, 2)
	defer func() {
		for _, peer := range servers {
			_ = peer.Abort()
		}
	}()
	for range 2 {
		select {
		case r := <-accepted:
			if r.err != nil {
				t.Fatal(r.err)
			}
			peer := r.conn.(*nethernet.Conn)
			// Connection IDs are local to each side of this negotiation.
			candidate := peer.RemoteAddr().(*nethernet.Addr).SelectedCandidate
			if candidate == nil || candidate.Port == 0 || servers[candidate.Port] != nil {
				_ = peer.Abort()
				t.Fatal("missing or duplicate client endpoint")
			}
			servers[candidate.Port] = peer
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if len(servers) != 2 {
		t.Fatalf("distinct sessions expected; accepted %d", len(servers))
	}
	ports := make(map[int]bool)
	for i, peer := range clients {
		local := peer.LocalAddr().(*nethernet.Addr)
		remote := peer.RemoteAddr().(*nethernet.Addr)
		if local.SelectedCandidate == nil || remote.SelectedCandidate == nil || !net.ParseIP(local.SelectedCandidate.Address).Equal(ip) || !net.ParseIP(remote.SelectedCandidate.Address).Equal(ip) {
			t.Fatal("the connected pair did not use the bound loopback route")
		}
		bound := peer.mux.GetListenAddresses()[0].(*net.UDPAddr)
		if ports[bound.Port] {
			t.Fatal("two clients shared a local socket")
		}
		ports[bound.Port] = true
		server := servers[local.SelectedCandidate.Port]
		if server == nil || int(local.SelectedCandidate.Port) != bound.Port {
			t.Fatal("client and server endpoints did not agree")
		}
		assertLocalPacket(t, ctx, peer.Conn, server, []byte{byte(i + 1), 0x22, 0x33})
	}
	// Closing the first peer releases only its UDP socket. The other peer is
	// still alive on a separate socket and can exchange a fresh packet.
	firstAddr := clients[0].mux.GetListenAddresses()[0].(*net.UDPAddr)
	_ = clients[0].Close()
	rebound, err := net.ListenUDP("udp4", firstAddr)
	if err != nil {
		t.Fatalf("closed peer retained its UDP socket: %v", err)
	}
	_ = rebound.Close()
	if clients[1].Context().Err() != nil {
		t.Fatal("closing one peer terminated the other")
	}
	second := clients[1]
	assertLocalPacket(t, ctx, second.Conn, servers[second.LocalAddr().(*nethernet.Addr).SelectedCandidate.Port], []byte{0x45, 0x67})

	// Simulate an underlying transport closing independently of the wrapper,
	// as it does after a remote disconnect or a transport error.
	secondAddr := second.mux.GetListenAddresses()[0].(*net.UDPAddr)
	_ = second.Conn.Abort()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		rebound, err := net.ListenUDP("udp4", secondAddr)
		if err == nil {
			_ = rebound.Close()
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("underlying peer closure did not release its mux")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func assertLocalPacket(t *testing.T, ctx context.Context, sender, receiver *nethernet.Conn, payload []byte) {
	t.Helper()
	if _, err := sender.Write(payload); err != nil {
		t.Fatal(err)
	}
	type result struct {
		packet []byte
		err    error
	}
	read := make(chan result, 1)
	go func() {
		packet, err := receiver.ReadPacket()
		read <- result{packet, err}
	}()
	select {
	case got := <-read:
		if got.err != nil || !bytes.Equal(got.packet, payload) {
			t.Fatalf("a peer received the wrong packet: %v (%v)", got.packet, got.err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
