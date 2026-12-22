package instruction

import (
	"reflect"
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
)

func TestGetTitleKeepsRawTextAndSequence(t *testing.T) {
	if _, err := DefaultPull(nil).DecodeAction("getTitle", nil); err != nil {
		t.Fatal(err)
	}
	a := &actor.Actor{}
	title := `{"rawtext":[{"translate":"test.title","with":["A"]}]}`
	a.ApplyTitleAction(packet.TitleActionSetDurations, "", 3, 20, 4)
	a.ApplyTitleAction(packet.TitleActionSetTitle, title, 0, 0, 0)
	a.ApplyTitleAction(packet.TitleActionSetSubtitle, "subtitle", 0, 0, 0)
	a.ApplyTitleAction(packet.TitleActionSetActionBar, "action", 0, 0, 0)
	want := map[string]any{
		"title": title, "subtitle": "subtitle", "actionBar": "action",
		"fadeInTicks": int32(3), "stayTicks": int32(20), "fadeOutTicks": int32(4),
		"sequence": uint64(4), "tick": uint64(0),
	}
	for range 2 {
		if got := observeTitle(a); !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	a.ApplyTitleAction(packet.TitleActionClear, "", 0, 0, 0)
	got := observeTitle(a)
	if got["title"] != "" || got["actionBar"] != "" || got["sequence"] != uint64(5) {
		t.Fatalf("clear not observed: %v", got)
	}
}
