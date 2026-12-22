package world

import (
	"reflect"
	"testing"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	dfworld "github.com/df-mc/dragonfly/server/world"
	"github.com/df-mc/dragonfly/server/world/chunk"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// The expected network IDs come from the dependency-pinned Dragonfly registry,
// not the SDK's resolver. The test uses two data-defined, rotating blocks to
// catch the same class as a normal/variant placement observed by a client.
func TestObserveCustomBlockPermutations(t *testing.T) {
	const (
		first    = "fixture:sculpture"
		second   = "fixture:polished_sculpture"
		rotation = "minecraft:sixteen_way_rotation"
	)
	reg := dfworld.NewBlockRegistry()
	for _, name := range []string{first, second} {
		for value := int32(0); value < 16; value++ {
			reg.RegisterBlockState(dfworld.BlockState{Name: name, Properties: map[string]any{rotation: value}})
		}
	}
	reg.Finalize()
	hashOf := func(name string, value int32) uint32 {
		t.Helper()
		b, ok := reg.BlockByName(name, map[string]any{rotation: value})
		if !ok {
			t.Fatal("reference registry did not register state")
		}
		hash, ok := reg.RuntimeIDToHash(reg.BlockRuntimeID(b))
		if !ok {
			t.Fatal("reference registry did not hash state")
		}
		return hash
	}
	values := make([]int32, 16)
	for i := range values {
		values[i] = int32(i)
	}
	w := NewWorld(true)
	w.SetCustomBlockDefinitions([]protocol.BlockEntry{
		{Name: first, Properties: map[string]any{
			"properties": []map[string]any{{"name": rotation, "enum": values}},
		}},
		{Name: second, Properties: map[string]any{
			"components": map[string]any{"minecraft:geometry": map[string]any{
				"identifier": "geometry.fixture.sculpture", "n_way_visual_rotation": map[string]any{"y": rotation},
			}},
		}},
	})
	w.AddChunk(dfworld.ChunkPos{0, 0}, NewColumn(chunk.New(dfworld.DefaultBlockRegistry, dfworld.Overworld.Range()), nil))
	pos := cube.Pos{2, 70, 2}
	for _, tc := range []struct {
		name      string
		direction int32
	}{
		{first, 0}, {first, 7}, {second, 15}, {second, 2},
	} {
		rid := hashOf(tc.name, tc.direction)
		w.SetBlockRuntimeID(pos, rid, 0)
		stored, loaded := w.NetworkBlockRuntimeID(pos, 0)
		if !loaded || stored != rid {
			t.Fatalf("client palette ID lost: %d", stored)
		}
		name, states, known := w.ResolveNetworkBlockState(stored)
		if !known || name != tc.name || !reflect.DeepEqual(states, map[string]any{rotation: tc.direction}) {
			t.Fatalf("observed %q %+v (%v), expected %s rotation %v", name, states, known, tc.name, tc.direction)
		}
		if b := w.Block(pos); len(b.Model().BBox(pos, nil)) == 0 {
			t.Fatal("observation lookup must not make the custom block non-solid in bot physics")
		}
	}
	if count := w.CustomStateCount(); count != 32 {
		t.Fatalf("custom state count %d", count)
	}
	w.SetBlock(pos, block.Air{})
	stored, _ := w.NetworkBlockRuntimeID(pos, 0)
	if name, _, known := w.ResolveNetworkBlockState(stored); !known || name != "minecraft:air" {
		t.Fatal("mining the variant should leave observed air")
	}
	// One other connection has no declaration for the same raw custom ID.
	other := NewWorld(true)
	if _, _, known := other.ResolveNetworkBlockState(hashOf(first, 7)); known {
		t.Fatal("a custom state leaked to another connection")
	}
	if _, _, known := NewWorld(false).ResolveNetworkBlockState(hashOf(first, 7)); known {
		t.Fatal("an unhashed runtime ID must not be guessed from a hashed state table")
	}
	// An unregistered low network hash must not be mistaken for a local runtime ID.
	low := uint32(1)
	if _, ok := dfworld.DefaultBlockRegistry.HashToRuntimeID(low); !ok && low != dfworld.DefaultBlockRegistry.AirRuntimeID() {
		if _, _, known := w.ResolveNetworkBlockState(low); known {
			t.Fatal("an unknown network hash was guessed as a vanilla local runtime ID")
		}
	}
}
