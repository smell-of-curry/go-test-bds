package gotestbds

import (
	"context"
	"errors"
	"fmt"
	"net"
	"reflect"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/df-mc/go-nethernet"
	"github.com/pion/webrtc/v4"
)

func TestTransportRetriesBeforePackDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		calls := 0
		time.Sleep(3 * time.Second) // optional status probe
		client, server := net.Pipe()
		defer client.Close()
		defer server.Close()
		conn, err := dialTransport(ctx, "", func(attempt context.Context) (net.Conn, error) {
			calls++
			if calls < 3 {
				<-attempt.Done()
				return nil, attempt.Err()
			}
			time.Sleep(11 * time.Second)
			return client, nil
		})
		if err != nil || conn != client || calls != 3 {
			t.Fatalf("join after a stalled handshake: %v, attempts %d", err, calls)
		}
		time.Sleep(46 * time.Second)
		if ctx.Err() != nil {
			t.Fatal("transport used the pack download window")
		}
	})
}

func TestTransportHonorsCallerAndStops(t *testing.T) {
	for _, tc := range []struct {
		name     string
		deadline time.Duration
		attempts int
		failure  error
	}{
		{"parent", 5 * time.Second, 1, nil},
		{"limit", 90 * time.Second, 3, nil},
		{"rejected", 90 * time.Second, 1, errors.New("rejected")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), tc.deadline)
				defer cancel()
				calls := 0
				_, err := dialTransport(ctx, "", func(attempt context.Context) (net.Conn, error) {
					calls++
					if tc.failure != nil {
						return nil, tc.failure
					}
					<-attempt.Done()
					return nil, attempt.Err()
				})
				want := tc.failure
				if want == nil {
					want = context.DeadlineExceeded
				}
				if !errors.Is(err, want) || calls != tc.attempts {
					t.Fatalf("err=%v attempts=%d", err, calls)
				}
			})
		})
	}
}

func TestLoopbackNetherNetKey(t *testing.T) {
	for _, tc := range []struct{ address, want string }{
		{"http://127.0.0.1:19202", "127.0.0.1:19202"},
		{"http://127.0.0.1:19206", "127.0.0.1:19206"},
		{"https://127.0.0.2", "127.0.0.2:443"},
		{"http://[::1]:19202", "[::1]:19202"},
		{"http://localhost:19202", "localhost:19202"},
		{"http://192.0.2.10:19202", ""},
		{"https://example.com:19132", ""},
		{"127.0.0.1:19132", ""},
	} {
		if got := loopbackNetherNetKey(tc.address); got != tc.want {
			t.Errorf("%s: key=%q, want %q", tc.address, got, tc.want)
		}
	}
}

func TestLoopbackNetherNetAdvertisesLocalInterface(t *testing.T) {
	gatherer, err := loopbackNetherNetAPI().NewICEGatherer(webrtc.ICEGatherOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gatherer.Close() })
	done := make(chan struct{})
	gatherer.OnLocalCandidate(func(candidate *webrtc.ICECandidate) {
		if candidate == nil {
			close(done)
		}
	})
	if err := gatherer.Gather(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	case <-time.After(5 * time.Second):
		t.Fatal("ICE candidate gathering did not finish")
	}
	candidates, err := gatherer.GetLocalCandidates()
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range candidates {
		if candidate.Typ == webrtc.ICECandidateTypeHost && net.ParseIP(candidate.Address).IsLoopback() {
			return
		}
	}
	t.Fatal("a local BDS dial must offer a loopback ICE host candidate")
}

func TestLocalAttemptsWaitAndYieldBetweenRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
		defer cancel()
		const endpoint = "127.0.0.1:19202"
		var mu sync.Mutex
		var order []string
		record := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }
		started := make(chan struct{})
		results := make(chan error, 2)
		firstClient, firstServer := net.Pipe()
		defer firstClient.Close()
		defer firstServer.Close()
		secondClient, secondServer := net.Pipe()
		defer secondClient.Close()
		defer secondServer.Close()
		go func() {
			calls := 0
			_, err := dialTransport(ctx, endpoint, func(attempt context.Context) (net.Conn, error) {
				calls++
				record(fmt.Sprintf("first-%d", calls))
				if calls == 1 {
					close(started)
					<-attempt.Done()
					return nil, attempt.Err()
				}
				return firstClient, nil
			})
			results <- err
		}()
		<-started
		go func() {
			_, err := dialTransport(ctx, endpoint, func(attempt context.Context) (net.Conn, error) {
				record("second-1")
				return secondClient, nil
			})
			results <- err
		}()
		for range 2 {
			if err := <-results; err != nil {
				t.Fatal(err)
			}
		}
		// The second connected even though the first peer timed out; neither
		// retained the gate for its established session or for the retry pause.
		if want := []string{"first-1", "second-1", "first-2"}; !reflect.DeepEqual(order, want) {
			t.Fatalf("got %v, want %v", order, want)
		}
		loopbackAttempts.Lock()
		defer loopbackAttempts.Unlock()
		if _, exists := loopbackAttempts.byAddress[endpoint]; exists {
			t.Fatal("completed dials retained an endpoint gate")
		}
	})
}

func TestLocalAttemptCancellationDoesNotTakeOtherEndpoints(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const a, b = "127.0.0.1:19202", "127.0.0.1:19206"
		release, err := acquireLoopbackAttempt(t.Context(), a)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		other, err := acquireLoopbackAttempt(ctx, b)
		if err != nil {
			t.Fatalf("unrelated local listener was blocked: %v", err)
		}
		other()
		_, err = dialTransport(ctx, a, func(context.Context) (net.Conn, error) {
			t.Error("a cancelled waiter entered a handshake")
			return nil, errors.New("unexpected dial")
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("waiter cancellation: %v", err)
		}
	})
}

func TestTransportRetriesWrappedDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
		defer cancel()
		client, server := net.Pipe()
		defer client.Close()
		defer server.Close()
		calls := 0
		conn, err := dialTransport(ctx, "", func(context.Context) (net.Conn, error) {
			calls++
			if calls == 1 {
				return nil, fmt.Errorf("start ICE: %w", context.DeadlineExceeded)
			}
			return client, nil
		})
		if err != nil || conn != client || calls != 2 {
			t.Fatalf("wrapped timeout retry: conn=%v, error=%v, attempts=%d", conn, err, calls)
		}
	})
}

// Reproduce the concrete failure value returned by a timed out loopback session.
func TestTransportRetriesTypedNilNetherNetConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, server := net.Pipe()
		defer client.Close()
		defer server.Close()
		calls := 0
		conn, err := dialTransport(t.Context(), "127.0.0.1:19132", func(context.Context) (net.Conn, error) {
			calls++
			if calls == 1 {
				var peer *nethernet.Conn
				return peer, fmt.Errorf("start ICE: %w", context.DeadlineExceeded)
			}
			return client, nil
		})
		if err != nil || conn != client || calls != 2 {
			t.Fatalf("got err=%v after %d attempts", err, calls)
		}
	})
}
