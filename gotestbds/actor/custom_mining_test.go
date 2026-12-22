package actor

import (
	"testing"
	"time"

	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	dfworld "github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	botworld "github.com/smell-of-curry/go-test-bds/gotestbds/world"
)

type miningTestHandler struct {
	NopHandler
	broken, aborted int
}

func (h *miningTestHandler) HandleBlockBreak(_ *Context, _ cube.Pos, _ dfworld.Block) { h.broken++ }
func (h *miningTestHandler) HandleAbortBreaking(_ *Context, _ cube.Pos)               { h.aborted++ }

func customMiningFixture(t *testing.T, components map[string]any) (*Actor, *lookRecordingConn, *miningTestHandler, cube.Pos, uint32) {
	t.Helper()
	a, conn := newLookActor(t)
	handler := &miningTestHandler{}
	a.Handle(handler)
	a.SetGamemode(0)
	const name = "fixture:rotating_block"
	const direction = "minecraft:sixteen_way_rotation"
	// Generate the simulated observed hash from Dragonfly's pinned registry,
	// rather than using the same hash helper as the code under test.
	reg := dfworld.NewBlockRegistry()
	props := map[string]any{direction: int32(12)}
	reg.RegisterBlockState(dfworld.BlockState{Name: name, Properties: props})
	reg.Finalize()
	reference, ok := reg.BlockByName(name, props)
	if !ok {
		t.Fatal("reference state missing")
	}
	rid, ok := reg.RuntimeIDToHash(reg.BlockRuntimeID(reference))
	if !ok {
		t.Fatal("reference hash missing")
	}
	values := make([]int32, 16)
	for i := range values {
		values[i] = int32(i)
	}
	a.world = botworld.NewWorld(true)
	a.world.SetCustomBlockDefinitions([]protocol.BlockEntry{{Name: name, Properties: map[string]any{
		"properties": []map[string]any{{"name": direction, "enum": values}},
		"components": components,
	}}})
	pos := cube.PosFromVec3(a.EyePos().Add(mgl64.Vec3{2, 0, 0}))
	ensureChunks(a.world, pos.X()-4, pos.X()+4, pos.Z()-4, pos.Z()+4)
	a.world.SetBlockRuntimeID(pos, rid, 0)
	a.LookAt(pos.Vec3Centre())
	return a, conn, handler, pos, rid
}

func sentMiningAction(t *testing.T, a *Actor, conn *lookRecordingConn, expected int32, pos cube.Pos) {
	t.Helper()
	conn.written = nil
	a.SendMovement()
	pk := lookAuthInput(t, conn)
	actions, ok := pk.BlockActions.Value()
	if expected < 0 {
		if ok || pk.InputData.Load(packet.InputFlagPerformBlockActions) {
			t.Fatal("waiting packet falsely advertised block actions")
		}
		return
	}
	if !ok || len(actions) != 1 || !pk.InputData.Load(packet.InputFlagPerformBlockActions) || actions[0].Action != expected || actions[0].BlockPos != posToProtocol(pos) {
		t.Fatalf("unexpected mining input: %+v", actions)
	}
	if actions[0].Face != int32(cube.FaceWest) {
		t.Fatalf("wrong hit face %d", actions[0].Face)
	}
}

func TestKnownCustomMiningWaitsForObservedAir(t *testing.T) {
	a, conn, handler, pos, original := customMiningFixture(t, map[string]any{})
	if duration, err := a.StartBreakingBlock(pos); err != nil || duration != 0 {
		t.Fatalf("default custom mining duration=%s error=%v", duration, err)
	}
	sentMiningAction(t, a, conn, protocol.PlayerActionStartBreak, pos)
	sentMiningAction(t, a, conn, protocol.PlayerActionStopBreak, pos)
	sentMiningAction(t, a, conn, -1, pos)
	if rid, _ := a.world.NetworkBlockRuntimeID(pos, 0); rid != original || handler.broken != 0 || !a.BreakingBlock() {
		t.Fatal("custom mining was reported complete before a server block update")
	}
	air, ok := dfworld.DefaultBlockRegistry.RuntimeIDToHash(dfworld.BlockRuntimeID(block.Air{}))
	if !ok {
		t.Fatal("air hash missing")
	}
	a.world.SetBlockRuntimeID(pos, air, 0) // same received path as UpdateBlock and UpdateSubChunkBlocks
	sentMiningAction(t, a, conn, protocol.PlayerActionAbortBreak, pos)
	sentMiningAction(t, a, conn, -1, pos)
	if handler.broken != 1 || handler.aborted != 0 || a.BreakingBlock() {
		t.Fatal("server air update did not finish the custom break")
	}
}

func TestUnknownAndExplicitlyUnbreakableCustomBlocksAreRefused(t *testing.T) {
	a, conn, handler, pos, _ := customMiningFixture(t, map[string]any{"minecraft:destructible_by_mining": false})
	if _, err := a.StartBreakingBlock(pos); err == nil {
		t.Fatal("indestructible custom block was accepted")
	}
	a.world.SetBlockRuntimeID(pos, 1<<30, 0)
	if _, err := a.StartBreakingBlock(pos); err == nil {
		t.Fatal("unresolved custom block was accepted")
	}
	sentMiningAction(t, a, conn, -1, pos)
	if handler.broken != 0 {
		t.Fatal("unresolved block was reported broken")
	}
}

func TestCustomMiningUsesDurationAndCanAbort(t *testing.T) {
	a, conn, handler, pos, original := customMiningFixture(t, map[string]any{"minecraft:destructible_by_mining": map[string]any{"value": float32(0.25)}})
	if duration, err := a.StartBreakingBlock(pos); err != nil || duration != 250*time.Millisecond {
		t.Fatalf("duration=%s err=%v", duration, err)
	}
	sentMiningAction(t, a, conn, protocol.PlayerActionStartBreak, pos)
	sentMiningAction(t, a, conn, protocol.PlayerActionContinueDestroyBlock, pos)
	a.AbortBreaking()
	sentMiningAction(t, a, conn, protocol.PlayerActionAbortBreak, pos)
	if rid, _ := a.world.NetworkBlockRuntimeID(pos, 0); rid != original || handler.aborted != 1 || handler.broken != 0 || a.BreakingBlock() {
		t.Fatal("custom abort changed the client block or reported success")
	}
}

func TestInstantCustomBreakReleasesBeforeReplacement(t *testing.T) {
	a, conn, handler, pos, original := customMiningFixture(t, map[string]any{})
	if _, err := a.StartBreakingBlock(pos); err != nil {
		t.Fatal(err)
	}
	sentMiningAction(t, a, conn, protocol.PlayerActionStartBreak, pos)
	air, ok := dfworld.DefaultBlockRegistry.RuntimeIDToHash(dfworld.BlockRuntimeID(block.Air{}))
	if !ok {
		t.Fatal("air hash missing")
	}
	a.world.SetBlockRuntimeID(pos, air, 0)
	sentMiningAction(t, a, conn, protocol.PlayerActionAbortBreak, pos)
	a.world.SetBlockRuntimeID(pos, original, 0)
	sentMiningAction(t, a, conn, -1, pos)
	if handler.broken != 1 || handler.aborted != 0 || a.BreakingBlock() {
		t.Fatal("instant mining must release the server input without a second break callback")
	}
}
