package actor

import (
	"fmt"
	"math"
	"time"

	"github.com/FDUTCH/Pathfinder"
	"github.com/df-mc/dragonfly/server/block"
	"github.com/df-mc/dragonfly/server/block/cube"
	"github.com/df-mc/dragonfly/server/entity/effect"
	"github.com/df-mc/dragonfly/server/event"
	"github.com/df-mc/dragonfly/server/item"
	w "github.com/df-mc/dragonfly/server/world"
	"github.com/go-gl/mathgl/mgl32"
	"github.com/go-gl/mathgl/mgl64"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/smell-of-curry/go-test-bds/gotestbds/mcmath"
	"github.com/smell-of-curry/go-test-bds/gotestbds/mcmath/physics"
	"github.com/smell-of-curry/go-test-bds/gotestbds/mcmath/physics/movement"
	"github.com/smell-of-curry/go-test-bds/gotestbds/world"
)

// movementData ...
type movementData struct {
	moving bool
	delta  mgl64.Vec3
	tick   uint64

	sneaking, sprinting, swimming, crawling, gliding, immobile, onGround bool
	movementBitset                                                       protocol.InputFlags
	// By default item clicks ride PlayerAuthInput, one per tick. Sending the
	// same click as InventoryTransaction too dispatches two item-use events.
	// Keep rapid consecutive SDK calls in order instead of overwriting one;
	// subsequent release/entity transactions must not overtake those clicks.
	pendingItemInteractions  []protocol.InventoryTransactionData
	itemInteractionTransport ItemInteractionTransport

	path             *pathfind.Path
	navigationTarget cube.Pos
	// repathCooldown skips FindPath for this many ticks after a re-path.
	// Tick loop is 20 Hz and single-threaded — unthrottled FindPath on every
	// stuck tick stalls the bot.
	repathCooldown int
	// fruitlessRepaths counts consecutive re-paths that made no progress.
	fruitlessRepaths int
	// emptyPathWaits counts ticks spent retrying while the start column is
	// still incomplete (FindPath returns empty against pathSource bedrock).
	emptyPathWaits int

	// Last Navigate / fail-fast diagnostic for the instruction error line.
	navFailDetail         string
	navLastTarget         cube.Pos
	navLastGoal           cube.Pos
	navLastStart          cube.Pos
	navLastPathCount      int
	navLastReached        bool
	navLastMaxVisited     int
	navLastStartState     string
	navLastGoalState      string
	navLastUnknownNear    int
	navLastIncompleteNear int

	// Navigation-window diagnostics for zero-displacement failures.
	navStartedAt       time.Time
	navStartTick       uint64
	navPhysicsSkipped  int // ticks physics gated on missing/incomplete column
	navMoveAttempts    int
	navMoveZero        int     // MoveRawInput ran but position unchanged
	navMoveRejected    int     // MoveRawInput returned false
	navBestDist        float64 // closest distToNavTarget this leg (0 = unset)
	navNoProgressTicks int     // ticks since navBestDist last improved
	physicsSkipStreak  int     // consecutive ticks physics was skipped (any time)

	// vehicleUniqueID is the unique id of the entity this actor is riding.
	// 0 means not riding. Set from SetActorLink.
	vehicleUniqueID int64
	holdInput       movement.Input
	holdTicks       int
	holdDone        chan struct{}
	// rideMove is the local stick vector while holding input on a vehicle.
	// Player physics must not walk the rider; the server moves the vehicle
	// from this vector plus the directional input flags.
	rideMove    mgl32.Vec2
	rideMoveSet bool

	mc *physics.Computer
}

// HoldingInput reports whether an explicit held-input instruction owns movement.
func (a *Actor) HoldingInput() bool { return a.holdTicks > 0 }

// CurrentTick returns current tick of the actor
func (a *Actor) CurrentTick() uint64 {
	return a.tick
}

// OnGround ...
func (a *Actor) OnGround() bool {
	return a.onGround
}

// Sneaking ...
func (a *Actor) Sneaking() bool {
	return a.sneaking
}

// StartSneaking ...
func (a *Actor) StartSneaking() {
	if a.sneaking {
		return
	}
	a.movementBitset.Unset(packet.InputFlagStopSneaking)
	a.movementBitset.Set(packet.InputFlagStartSneaking)
	a.sneaking = true
}

// StopSneaking ...
func (a *Actor) StopSneaking() {
	if !a.sneaking {
		return
	}
	a.movementBitset.Unset(packet.InputFlagStartSneaking)
	a.movementBitset.Set(packet.InputFlagStopSneaking)
	a.sneaking = false
}

// Sprinting ...
func (a *Actor) Sprinting() bool {
	return a.sprinting
}

// StartSprinting ...
func (a *Actor) StartSprinting() {
	if a.CanSprint() {
		a.movementBitset.Set(packet.InputFlagStartSprinting)
		a.sprinting = true
	}
}

// StopSprinting ...
func (a *Actor) StopSprinting() {
	a.movementBitset.Set(packet.InputFlagStopSprinting)
	a.sprinting = false
}

// Swimming ...
func (a *Actor) Swimming() bool {
	return a.swimming
}

// StartSwimming ...
func (a *Actor) StartSwimming() {
	if a.CanSprint() && a.InsideOfWater() {
		a.movementBitset.Set(packet.InputFlagStartSwimming)
		a.swimming = true
	}
}

// StopSwimming ...
func (a *Actor) StopSwimming() {
	a.movementBitset.Set(packet.InputFlagStopSwimming)
	a.swimming = false
}

// Crawling ...
func (a *Actor) Crawling() bool {
	return a.crawling
}

// StartCrawling ...
func (a *Actor) StartCrawling() {
	a.movementBitset.Set(packet.InputFlagStartCrawling)
	a.crawling = true
}

// StopCrawling ...
func (a *Actor) StopCrawling() {
	a.movementBitset.Set(packet.InputFlagStopCrawling)
	a.crawling = false
}

// Gliding ...
func (a *Actor) Gliding() bool {
	return a.gliding
}

// StartGliding ...
func (a *Actor) StartGliding() {
	chest := a.Armour().Chestplate()
	if _, ok := chest.Item().(item.Elytra); !ok || chest.Durability() < 2 {
		return
	}
	a.movementBitset.Set(packet.InputFlagStartGliding)
	a.gliding = true
}

// StopGliding ...
func (a *Actor) StopGliding() {
	a.movementBitset.Set(packet.InputFlagStopGliding)
	a.gliding = false
}

// BreakingBlock ...
func (a *Actor) BreakingBlock() bool {
	return a.breakingBlock
}

// defaultMovementAttribute is vanilla player movement until UpdateAttributes
// arrives. A zero attribute makes MoveRawInput a no-op, so every navigateToBlock
// fails instantly with "0 blocks of progress" under fail-fast.
const defaultMovementAttribute = 0.1

// Speed returns Actor's speed in blocks per tick.
func (a *Actor) Speed() float64 {
	// https://minecraft.wiki/w/Walking
	mPerSecond := 4.317
	mPerTick := mPerSecond / 20
	// TODO swimming speed.
	attr := a.Attributes().Speed()
	// NaN/Inf fail `attr <= 0` in Go, then poison walk → clampVel zeroes move
	// → fruitless_stuck with a path. Treat non-finite like missing.
	if attr <= 0 || math.IsNaN(attr) || math.IsInf(attr, 0) {
		attr = defaultMovementAttribute
	}
	multiplier := attr * 10
	if !a.OnGround() && a.State().Sprinting() {
		// sprinting does not affect air strafing.
		multiplier /= 1.3
	}
	return mPerTick * multiplier
}

// Jump makes Actor jump.
// for what ever reason it can not jump on the block.
func (a *Actor) Jump() {
	ctx := event.C(a)
	if a.Handler().HandleJump(ctx); ctx.Cancelled() {
		return
	}

	// TODO take into account sprinting.
	if !a.OnGround() {
		return
	}
	vel := a.Velocity()
	jumpVel := 0.52
	if e, ok := a.Effect(effect.JumpBoost); ok {
		jumpVel = jumpVel + float64(e.Level())/10
	}
	vel[1] = jumpVel
	a.SetVelocity(vel)
}

// Immobile ...
func (a *Actor) Immobile() bool {
	return a.immobile
}

// fillMovementBitset ...
func (a *Actor) fillMovementBitset() {
	if a.Sneaking() {
		a.movementBitset.Set(packet.InputFlagSneaking)
		// StartSneaking is an edge, not the held input. BDS simulates sneak
		// from SneakDown on every auth-input tick, including idle/use ticks.
		a.movementBitset.Set(packet.InputFlagSneakDown)
	} else {
		a.movementBitset.Unset(packet.InputFlagSneaking)
		a.movementBitset.Unset(packet.InputFlagSneakDown)
	}
	if a.Sprinting() {
		a.movementBitset.Set(packet.InputFlagSprinting)
	}
	// A custom mining action may wait for server confirmation without sending
	// another block action. Set the flag only when this packet has actions.
	a.movementBitset.Unset(packet.InputFlagPerformBlockActions)
	a.movementBitset.Unset(packet.InputFlagPerformItemInteraction)
}

// SendMovement sends movement to the server.
func (a *Actor) SendMovement() {
	var moveVector mgl32.Vec2
	pitch := float32(a.Rotation().Pitch())
	yaw := float32(a.Rotation().Yaw())
	// This actor sends its head facing along its look yaw. Keep the local
	// observation identical to that input, including the wire's precision.
	a.SetHeadYaw(float64(yaw))

	if a.moving {
		// Prefer this-tick walk delta. Velocity alone is usually friction-
		// decayed horizontal ~0 after physics, so encoding it made every
		// PlayerAuthInput look idle while Navigate thought it was walking
		// (server Correct then fought the local sim).
		src := a.delta
		if src.LenSqr() < 1e-12 {
			src = a.Velocity()
		}
		rotated := mcmath.RotateVec2(mgl64.Vec2{src.X(), src.Z()}, -a.Rotation().Yaw())
		moveVector = mgl32.Vec2{float32(rotated.X()), float32(rotated.Y())}
	}
	// Riding: the stick is already in local space. Do not rebuild it from a
	// walk delta the rider did not take.
	if a.vehicleUniqueID != 0 && a.rideMoveSet {
		moveVector = a.rideMove
	}
	// mathgl normalizes zero to NaN. Idle and look-only input must retain a
	// finite zero vector, otherwise BDS can reject the entire movement packet.
	normalizedMove := moveVector
	if moveVector.LenSqr() > 0 {
		normalizedMove = moveVector.Normalize()
	}

	a.fillMovementBitset()
	pk := &packet.PlayerAuthInput{
		Pitch:             pitch,
		Yaw:               yaw,
		Position:          mcmath.Vec64To32(a.Position().Add(mgl64.Vec3{0, 1.62})),
		MoveVector:        normalizedMove,
		HeadYaw:           yaw,
		InputData:         a.movementBitset,
		InputMode:         packet.InputModeTouch,
		InteractionModel:  packet.InteractionModelTouch,
		InteractPitch:     pitch,
		InteractYaw:       yaw,
		Tick:              a.tick,
		Delta:             mcmath.Vec64To32(a.delta),
		CameraOrientation: mcmath.Vec64To32(a.Rotation().Vec3()),
		RawMoveVector:     moveVector,
	}
	if actions := a.blockActions(); len(actions) > 0 {
		pk.InputData.Set(packet.InputFlagPerformBlockActions)
		pk.BlockActions = protocol.Option(actions)
	}
	if a.vehicleUniqueID != 0 {
		pk.InputData.Set(packet.InputFlagClientPredictedVehicle)
		pk.ClientPredictedVehicle = protocol.Option(a.vehicleUniqueID)
		pk.VehicleRotation = protocol.Option(mgl32.Vec2{pitch, yaw})
	}
	if len(a.pendingItemInteractions) > 0 {
		switch action := a.pendingItemInteractions[0].(type) {
		case *protocol.UseItemTransactionData:
			action.Position = pk.Position
			if a.itemInteractionTransport == ItemInteractionInventoryTransaction {
				_ = a.conn.WritePacket(&packet.InventoryTransaction{TransactionData: action})
			} else {
				pk.InputData.Set(packet.InputFlagPerformItemInteraction)
				pk.ItemInteractionData = protocol.Option(*action)
			}
		default:
			// Release/entity transactions have no auth-input representation.
			// Pair them with this tick after preceding queued uses have run.
			_ = a.conn.WritePacket(&packet.InventoryTransaction{TransactionData: action})
		}
		a.pendingItemInteractions[0] = nil
		a.pendingItemInteractions = a.pendingItemInteractions[1:]
	}
	_ = a.conn.WritePacket(pk)
}

// VehicleUniqueID returns the ridden entity's unique id, or 0 when not riding.
func (a *Actor) VehicleUniqueID() int64 {
	return a.vehicleUniqueID
}

// SetVehicle marks the actor as riding the entity with the given unique id.
//
// @param uniqueID Ridden entity unique id from SetActorLink.
func (a *Actor) SetVehicle(uniqueID int64) {
	a.vehicleUniqueID = uniqueID
}

// ClearVehicle marks the actor as not riding.
func (a *Actor) ClearVehicle() {
	a.vehicleUniqueID = 0
	a.rideMoveSet = false
}

// StartHold applies input once per tick for ticks ticks, then signals done.
// The returned channel has buffer 1 and is written exactly once.
//
// @param input Stick and buttons to hold.
// @param ticks How many actor ticks to apply it. Clamped to 1..600.
// @returns A channel that receives when the hold finishes or is stopped.
func (a *Actor) StartHold(input movement.Input, ticks int) (<-chan struct{}, error) {
	if ticks < 1 || ticks > 20*30 {
		return nil, fmt.Errorf("hold ticks out of range: %d", ticks)
	}
	if a.holdDone != nil {
		return nil, fmt.Errorf("already holding input")
	}
	done := make(chan struct{}, 1)
	a.holdInput = input
	a.holdTicks = ticks
	a.holdDone = done
	return done, nil
}

// StopHold ends an in-progress hold and signals its waiter.
func (a *Actor) StopHold() {
	a.finishHold()
}

// finishHold signals the hold waiter. Must run on the tick goroutine.
func (a *Actor) finishHold() {
	if a.holdDone == nil {
		return
	}
	ch := a.holdDone
	a.holdDone = nil
	a.holdTicks = 0
	select {
	case ch <- struct{}{}:
	default:
	}
}

// tickHoldInput applies one tick of a StartHold. While riding, it only sets
// input flags and the vehicle move vector — local walk would desync the rider
// from the entity the server is moving.
func (a *Actor) tickHoldInput() {
	if a.holdTicks <= 0 || a.holdDone == nil {
		return
	}
	input := a.holdInput
	if a.vehicleUniqueID != 0 {
		a.fillInput(input)
		a.moving = true
		mv := input.MoveVector()
		a.rideMove = mgl32.Vec2{float32(mv.X()), float32(mv.Y())}
		a.rideMoveSet = mv.LenSqr() > 0
	} else {
		_ = a.MoveRawInput(input, cube.Rotation{})
	}
	a.holdTicks--
	if a.holdTicks <= 0 {
		a.finishHold()
	}
}

// tickPhysicsOnly runs gravity/collision without sending AuthInput or clearing
// the walk bitset. Actor.Tick sends movement after navigation and any held
// input so the packet includes this tick's walk delta.
func (a *Actor) tickPhysicsOnly() {
	// A ridden player does not simulate their own walk. The server moves the
	// vehicle from auth input; local physics would fall the rider off it.
	if a.vehicleUniqueID != 0 {
		a.SetVelocity(mgl64.Vec3{})
		return
	}
	// Simulating against a missing OR incomplete column reads air (World.Block),
	// so gravity walks the bot into the void / into solids that appear later.
	// Pathfinding already treats incomplete as bedrock (pathSource) — physics
	// must use the same completeness gate or it freezes/falls while FindPath
	// happily plans.
	if !a.chunkLoaded() {
		a.physicsSkipStreak++
		if a.Navigating() {
			a.navPhysicsSkipped++
		}
		a.SetVelocity(mgl64.Vec3{})
		return
	}
	a.physicsSkipStreak = 0

	physicsTick := a.tickPhysics()
	a.Move(physicsTick.Position(), a.Rotation())

	a.resolveVelocity(physicsTick.Velocity())

	a.onGround = physicsTick.OnGround()
}

// chunkLoaded reports whether the chunk the Actor stands in is ready for physics.
//
// @returns true when the bot's own column is present and ColumnComplete.
func (a *Actor) chunkLoaded() bool {
	return chunkLoadedAt(a.world, a.Position())
}

// chunkLoadedAt reports whether the column containing a position is complete.
//
// Presence alone is not enough: LevelChunk in sub-chunk request mode inserts a
// column that still reads as air until SubChunk responses land. Physics on that
// air voids the bot; pathfinding already refuses incomplete columns.
//
// @param wr The world to look in.
// @param pos The position whose column matters.
// @returns true when that column is ColumnComplete.
func chunkLoadedAt(wr *world.World, pos mgl64.Vec3) bool {
	block := cube.PosFromVec3(pos)
	c, ok := wr.Chunk(w.ChunkPos{int32(block[0] >> 4), int32(block[2] >> 4)})
	return ok && c.State == world.ColumnComplete
}

// blockActions ...
func (a *Actor) blockActions() []protocol.PlayerBlockAction {
	if !a.breakingBlock {
		return nil
	}
	if a.customMining != nil {
		return a.customBlockActions()
	}

	action := protocol.PlayerBlockAction{
		Action:   protocol.PlayerActionStartBreak,
		BlockPos: protocol.BlockPos{int32(a.breakingPos[0]), int32(a.breakingPos[1]), int32(a.breakingPos[2])},
	}

	if a.breakingTick == 0 {
		action.Action = protocol.PlayerActionCrackBreak
	}
	a.breakingTick++

	if int(a.BreakTime(a.breakingPos)/(time.Millisecond*50)) <= a.breakingTick {
		ctx := event.C(a)
		if a.Handler().HandleBlockBreak(ctx, a.breakingPos, a.world.Block(a.breakingPos)); ctx.Cancelled() {
			goto continueBreaking
		}

		action.Action = protocol.PlayerActionStopBreak
		a.world.SetBlock(a.breakingPos, block.Air{})
		a.finishBreaking()
	}

continueBreaking:
	if a.abortBreaking {
		a.finishBreaking()
		action.Action = protocol.PlayerActionAbortBreak
	}
	return []protocol.PlayerBlockAction{action}
}

// finishBreaking ...
func (a *Actor) finishBreaking() {
	a.breakingTick = 0
	a.breakingBlock = false
	a.abortBreaking = false
	a.customMining = nil
}

// AbortBreaking makes Actor cancel block breaking.
func (a *Actor) AbortBreaking() {
	ctx := event.C(a)
	if a.Handler().HandleAbortBreaking(ctx, a.breakingPos); ctx.Cancelled() {
		return
	}
	a.abortBreaking = true
}

// Move directly moves Actor.
func (a *Actor) Move(pos mgl64.Vec3, rot cube.Rotation) {
	a.move(pos, rot)
}

// move reports whether HandleMove accepted the move. LookAt uses the result
// to update the local head only when its rotation was accepted.
func (a *Actor) move(pos mgl64.Vec3, rot cube.Rotation) bool {
	ctx := event.C(a)
	if a.Handler().HandleMove(ctx, &rot, &pos); ctx.Cancelled() {
		return false
	}

	// Accumulate delta BEFORE updating position. Doing it after made
	// pos.Sub(Position()) always zero, so SendMovement/resolveVelocity never
	// saw walk displacement (PlayerAuthInput looked idle every tick).
	before := a.Position()
	a.Player.Move(pos, rot)
	a.delta = a.delta.Add(pos.Sub(before))
	return true
}

// MoveRawInput moves Actor according to Input
// should be called once in the tick.
func (a *Actor) MoveRawInput(input movement.Input, deltaRotation cube.Rotation) bool {
	ctx := event.C(a)
	if a.Handler().HandleInput(ctx, &input); ctx.Cancelled() {
		return false
	}

	if a.moving {
		// cannot handle input twice.
		return false
	}

	a.fillInput(input)
	moveVec := input.MoveVector()
	rotation := a.Rotation().Add(deltaRotation)
	if moveVec.LenSqr() == 0 {
		// just rotating.
		a.Move(a.Position(), rotation)
		return true
	}

	a.moving = true

	var move mgl64.Vec3
	switch {
	case a.Gliding():
		// gliding should be simulated by the physics package.
	case a.Swimming():
		move = a.swim(rotation)
	default:
		move = a.walk(moveVec, rotation)
	}

	newPos := a.moveLimit(move)
	a.Move(newPos, rotation)

	return true
}

// walk makes Actor simulate walking motion.
func (a *Actor) walk(moveVec mgl64.Vec2, rotation cube.Rotation) mgl64.Vec3 {
	// TODO implement 0.5 step.
	moveVec = moveVec.Normalize()
	move := mcmath.RotateVec2(moveVec, rotation.Yaw()).Mul(a.Speed())
	return mgl64.Vec3{move.X(), 0, move.Y()}
}

// swim makes Actor simulate swimming motion.
func (a *Actor) swim(rotation cube.Rotation) mgl64.Vec3 {
	return rotation.Vec3().Mul(a.Speed())
}

// tickPhysics ...
func (a *Actor) tickPhysics() *physics.Movement {
	// TODO implement gliding & swimming simulation.
	return a.mc.TickMovement(a.State().Box(), a.Position(), a.Velocity(), a.Rotation(), a.World())
}

// resolveVelocity ...
func (a *Actor) resolveVelocity(vel mgl64.Vec3) {
	if vel.LenSqr() < a.delta.LenSqr() && a.moving {
		if !a.Gliding() && !a.Swimming() {
			// walking does not affect vertical velocity.
			a.delta[1] = vel.Y()
		}
		a.SetVelocity(a.delta)
	} else {
		a.SetVelocity(vel)
	}
}

// moveLimit ...
func (a *Actor) moveLimit(direction mgl64.Vec3) mgl64.Vec3 {
	dPos, _, _ := physics.CheckCollision(a.World(), a.State().Box(), a.Position(), direction)
	return dPos.Add(a.Position())
}

// fillInput fills input flags into movementBitset.
func (a *Actor) fillInput(input movement.Input) {
	if input.Jump {
		a.Jump()
	}
	// Sneak is level-held, not a one-tick toggle. The previous else-if stopped
	// sneaking on the tick after it started, so a hold never stayed crouched.
	if input.Sneak {
		if !a.Sneaking() {
			a.StartSneaking()
		}
	} else if a.Sneaking() {
		a.StopSneaking()
	}
	if input.Forward {
		a.movementBitset.Set(packet.InputFlagUp)
		if input.Right {
			a.movementBitset.Set(packet.InputFlagUpRight)
		}
		if input.Left {
			a.movementBitset.Set(packet.InputFlagUpLeft)
		}
	}
	if input.Right {
		a.movementBitset.Set(packet.InputFlagRight)
	}
	if input.Left {
		a.movementBitset.Set(packet.InputFlagLeft)
	}
	if input.Back {
		a.movementBitset.Set(packet.InputFlagDown)
	}
}

// clearMovement resets movement.
func (a *Actor) clearMovement() {
	a.moving = false
	a.delta = mgl64.Vec3{}
	a.rideMoveSet = false
	a.movementBitset = protocol.NewInputFlags(packet.InputFlagCount)
}
