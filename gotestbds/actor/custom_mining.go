package actor

import (
	"time"

	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/event"
	"github.com/df-mc/dragonfly/server/world"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
)

// customMiningState tracks the exact original wire permutation. Its physical
// model remains conservative; completion requires a received air block rather
// than an optimistic local change.
type customMiningState struct {
	runtimeID uint32
	face      cube.Face
	duration  time.Duration
	original  world.Block
	stopped   bool
}

func (a *Actor) customBlockActions() []protocol.PlayerBlockAction {
	mining := a.customMining
	pos := a.breakingPos
	action := protocol.PlayerBlockAction{BlockPos: posToProtocol(pos), Face: int32(mining.face)}
	if a.abortBreaking {
		started := a.breakingTick != 0
		a.finishBreaking()
		if !started {
			return nil
		}
		action.Action = protocol.PlayerActionAbortBreak
		return []protocol.PlayerBlockAction{action}
	}
	current, loaded := a.world.NetworkBlockRuntimeID(pos, 0)
	loaded = loaded && chunkLoadedAt(a.world, pos.Vec3())
	if !loaded || current != mining.runtimeID {
		// A real (including instantaneous) break can be confirmed as soon as
		// BDS removes the original block after we sent StartBreak. A different
		// replacement, or an unloaded target, does not confirm a break.
		name, _, known := a.world.ResolveNetworkBlockState(current)
		if loaded && a.breakingTick > 0 && known && name == "minecraft:air" {
			a.Handler().HandleBlockBreak(event.C(a), pos, mining.original)
			a.finishBreaking()
			// A zero-duration block can disappear on StartBreak alone. Tell
			// BDS the input is released even when no StopBreak was needed.
			// Leaving the server mining at this coordinate can immediately
			// break a replacement block without a second player action.
			action.Action = protocol.PlayerActionAbortBreak
			return []protocol.PlayerBlockAction{action}
		}
		a.Handler().HandleAbortBreaking(event.C(a), pos)
		started := a.breakingTick != 0
		a.finishBreaking()
		if started {
			action.Action = protocol.PlayerActionAbortBreak
			return []protocol.PlayerBlockAction{action}
		}
		return nil
	}
	if mining.stopped {
		// Wait for the server's UpdateBlock, not a local predicted air write.
		// The instruction's normal deadline aborts if no confirmation arrives.
		return nil
	}
	if a.breakingTick == 0 {
		action.Action = protocol.PlayerActionStartBreak
	} else if time.Duration(a.breakingTick)*50*time.Millisecond >= mining.duration {
		action.Action = protocol.PlayerActionStopBreak
		mining.stopped = true
	} else {
		action.Action = protocol.PlayerActionContinueDestroyBlock
	}
	a.breakingTick++
	return []protocol.PlayerBlockAction{action}
}
