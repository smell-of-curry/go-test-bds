package wire

import (
	"testing"

	dfworld "github.com/df-mc/dragonfly/server/world"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

func TestCanonicalBlockHashMatchesPinnedRegistry(t *testing.T) {
	reg := dfworld.NewBlockRegistry()
	states := []dfworld.BlockState{
		{Name: "fixture:multi", Properties: map[string]any{"fixture:open": uint8(1), "fixture:direction": "west", "fixture:level": int32(12)}},
		{Name: "fixture:empty"},
	}
	for _, state := range states {
		reg.RegisterBlockState(state)
	}
	reg.Finalize()
	for _, state := range states {
		b, ok := reg.BlockByName(state.Name, state.Properties)
		if !ok {
			t.Fatal("missing reference block")
		}
		expected, ok := reg.RuntimeIDToHash(reg.BlockRuntimeID(b))
		if !ok {
			t.Fatal("missing reference hash")
		}
		got, ok := blockStateNetworkHash(state.Name, state.Properties)
		if !ok || got != expected {
			t.Fatalf("state %s hash %#x, expected %#x", state.Name, got, expected)
		}
	}
}

func TestUnknownOrUnsupportedStateIsNotInvented(t *testing.T) {
	const trait = "minecraft:sixteen_way_rotation"
	r := NewBlockStateRegistry([]protocol.BlockEntry{
		{Name: "fixture:rotating_label_without_state"},
		{Name: "fixture:invalid", Properties: map[string]any{"properties": []any{map[string]any{"name": "fixture:unsupported", "enum": []any{float64(1)}}}}},
	})
	id, _ := blockStateNetworkHash("fixture:rotating_label_without_state", map[string]any{trait: int32(7)})
	if _, known, _ := r.Lookup(id); known {
		t.Fatal("state guessed from a block name without a wire declaration")
	}
	if r.Count() != 1 {
		t.Fatalf("unsupported declaration became a false known state; count %d", r.Count())
	}
}
