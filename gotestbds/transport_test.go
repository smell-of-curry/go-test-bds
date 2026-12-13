package gotestbds

import (
	"context"
	"errors"
	"net"
	"testing"
	"testing/synctest"
	"time"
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
		conn, err := dialTransport(ctx, func(attempt context.Context) (net.Conn, error) {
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
				_, err := dialTransport(ctx, func(attempt context.Context) (net.Conn, error) {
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
