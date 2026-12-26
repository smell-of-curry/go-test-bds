package gotestbds

import (
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
	"github.com/smell-of-curry/go-test-bds/gotestbds/bot"
)

type statusConn struct {
	itemSessionConn
	chat chan string
}

func (c *statusConn) WritePacket(pk packet.Packet) error {
	if text, ok := pk.(*packet.Text); ok {
		c.chat <- text.Message
	}
	return nil
}

func TestStatusRepliesShareBotChatBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conn := &statusConn{itemSessionConn: itemSessionConn{closed: make(chan struct{})}, chat: make(chan string, 100)}
		b := bot.NewBot(conn, nil)
		go b.StartTickLoop()
		defer b.Close()

		// Two simultaneous 34-part observations and an ordinary reply share
		// one connection. Neither reassembly may lose a fragment.
		pending := make(map[string]bool)
		for _, id := range []string{"100", "101", "102"} {
			data := ""
			if id != "102" {
				data = strings.Repeat("x", 8400)
			}
			payload, err := MarshalStatusEnvelope(id, StatusSuccess, "", data)
			if err != nil {
				t.Fatal(err)
			}
			for _, msg := range EncodeStatusMessages(id, string(payload)) {
				pending[msg] = true
			}
			broadcastStatus(id, StatusSuccess, "", data, b)
		}
		if len(pending) != 69 {
			t.Fatalf("expected 69 distinct messages, got %d", len(pending))
		}
		deadline := time.After(DefaultInstructionTimeout)
		var last time.Time
		for len(pending) > 0 {
			select {
			case msg := <-conn.chat:
				if !pending[msg] {
					t.Fatalf("duplicate or unexpected status %q", msg)
				}
				delete(pending, msg)
				if !last.IsZero() && time.Since(last) < time.Second/10 {
					t.Fatalf("status writes only %s apart, exceeding 10 packets/s", time.Since(last))
				}
				last = time.Now()
			case <-deadline:
				t.Fatalf("still missing %d status messages", len(pending))
			}
		}
	})
}

func TestFormReceiptUsesOneStatusMessage(t *testing.T) {
	elapsed := 123.456789
	receipt := actor.FormReceipt{Sequence: 123456, Bytes: 1000000, ButtonCount: 10000, ElapsedMs: &elapsed}
	payload, err := MarshalStatusEnvelope("42", StatusSuccess, "", receipt)
	if err != nil {
		t.Fatal(err)
	}
	if msgs := EncodeStatusMessages("42", string(payload)); len(msgs) != 1 {
		t.Fatalf("expected a single status message, got %d", len(msgs))
	}
}

func TestEncodeStatusMessagesSmall(t *testing.T) {
	payload := `{"id":"7","status":"success"}`
	msgs := EncodeStatusMessages("7", payload)
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}
	if msgs[0] != StatusMessagePrefix+payload {
		t.Fatalf("unexpected message: %s", msgs[0])
	}
}

func TestEncodeStatusMessagesChunked(t *testing.T) {
	// A multi-KB payload with multi-byte runes sprinkled in, like § colour
	// codes in form button text.
	payload := strings.Repeat(`{"text":"§aStarter §rPokémon option"},`, 120)
	msgs := EncodeStatusMessages("42", payload)
	if len(msgs) < 2 {
		t.Fatalf("expected chunked output, got %d message(s)", len(msgs))
	}
	var rebuilt strings.Builder
	for i, msg := range msgs {
		if len(msg) > maxStatusChatBytes {
			t.Fatalf("message %d exceeds chat budget: %d bytes", i, len(msg))
		}
		rest, ok := strings.CutPrefix(msg, StatusPartPrefix)
		if !ok {
			t.Fatalf("message %d missing part prefix: %s", i, msg)
		}
		wantHeader := fmt.Sprintf("42:%d/%d:", i+1, len(msgs))
		fragment, ok := strings.CutPrefix(rest, wantHeader)
		if !ok {
			t.Fatalf("message %d has wrong header, want %q got %q", i, wantHeader, rest[:min(len(rest), 20)])
		}
		if !utf8.ValidString(fragment) {
			t.Fatalf("message %d split mid-rune", i)
		}
		rebuilt.WriteString(fragment)
	}
	if rebuilt.String() != payload {
		t.Fatalf("reassembled payload does not match original")
	}
}
