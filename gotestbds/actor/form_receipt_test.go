package actor

import (
	"errors"
	"testing"
	"time"

	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

const receiptMenu = `{"type":"form","title":"§aMenu","buttons":[{"text":"Next"}]}`

func newReceiptMenu(t *testing.T, conn Conn) *Form {
	t.Helper()
	f, err := NewForm([]byte(receiptMenu), 42, conn)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestFormReceipt(t *testing.T) {
	c := &formResponseConn{}
	current := newReceiptMenu(t, c)
	current.recordReceipt(nil, time.Now())
	first, err := current.Receipt(0)
	if err != nil || first.Sequence != 1 || first.Bytes != len(receiptMenu) || first.ButtonCount != 1 || first.ElapsedMs != nil {
		t.Fatalf("first receipt = %+v, %v", first, err)
	}
	buttons, _ := current.MenuFormButtons()
	if err := buttons[0].Press(); err != nil {
		t.Fatal(err)
	}
	// Server form IDs can repeat. The session sequence must still advance.
	next := newReceiptMenu(t, c)
	next.recordReceipt(current, current.submittedAt.Add(12500*time.Microsecond))
	metadata, err := next.Receipt(0)
	if err != nil || metadata.ElapsedMs != nil {
		t.Fatalf("metadata = %+v, %v", metadata, err)
	}
	timed, err := next.Receipt(first.Sequence)
	if err != nil || timed.Sequence != 2 || timed.ElapsedMs == nil || *timed.ElapsedMs != 12.5 || next.used {
		t.Fatalf("timed receipt = %+v, %v", timed, err)
	}
	if _, err := next.Receipt(timed.Sequence); err == nil {
		t.Fatal("timed the current form against itself")
	}
}

type failingFormConn struct{ Conn }

func (*failingFormConn) WritePacket(packet.Packet) error {
	return errors.New("connection closed")
}

func TestFormReceiptRejectsInvalidTransitions(t *testing.T) {
	for _, reason := range []string{"unanswered", "canceled", "failed", "queued", "skipped"} {
		t.Run(reason, func(t *testing.T) {
			previous := newReceiptMenu(t, &formResponseConn{})
			previous.recordReceipt(nil, time.Now())
			at := time.Now()
			switch reason {
			case "canceled":
				if err := previous.Ignore(); err != nil {
					t.Fatal(err)
				}
			case "failed":
				previous.conn = &failingFormConn{}
				if err := previous.submit(0); err == nil {
					t.Fatal("write should fail")
				}
			case "queued", "skipped":
				if err := previous.submit(0); err != nil {
					t.Fatal(err)
				}
				if reason == "queued" {
					at = previous.submittedAt.Add(-time.Millisecond)
				} else {
					previous.receipt.Sequence++
					at = previous.submittedAt.Add(time.Millisecond)
				}
			}
			next := newReceiptMenu(t, &formResponseConn{})
			next.recordReceipt(previous, at)
			if _, err := next.Receipt(1); err == nil {
				t.Fatal("unexpected timing for an invalid transition")
			}
		})
	}
}
