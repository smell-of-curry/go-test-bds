package bot

import (
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
	"github.com/smell-of-curry/go-test-bds/gotestbds/inventory"
)

// Bot handles server packets and Actor's actions.
type Bot struct {
	a         *actor.Actor
	closed    chan struct{}
	closeOnce sync.Once
	conn      Conn

	handlers                  map[uint32]packetHandler
	tasks                     chan task
	pendingItemStackResponses map[int32]*inventory.History

	currentRequestID int32

	currentContainerID uint32
	currentContainer   *actor.Container

	packets chan packet.Packet
	logger  *slog.Logger

	// chatOut carries outbound status chat off the tick loop (see EnqueueChat).
	chatOut chan string
	// chatParts streams fragments without filling the single-reply buffer.
	chatParts chan string

	chunks chunkHealth
	// Optional, bounded receipt trace owned by the bot goroutine.
	inventoryReceipts *inventoryReceiptTrace
}

// NewBot ...
func NewBot(conn Conn, logger *slog.Logger) *Bot {
	bot := &Bot{
		closed:                    make(chan struct{}),
		conn:                      conn,
		handlers:                  make(map[uint32]packetHandler),
		tasks:                     make(chan task, 256),
		pendingItemStackResponses: make(map[int32]*inventory.History),
		packets:                   make(chan packet.Packet, packetBuf),
		chatOut:                   make(chan string, chatOutBuf),
		chatParts:                 make(chan string),
		logger:                    logger,
	}
	bot.a = actor.Config{
		Conn:      conn,
		Inventory: inventory.NewHandle(36, protocol.ContainerInventory, bot),
		Offhand:   inventory.NewHandle(1, protocol.ContainerOffhand, bot),
		Armour:    inventory.NewArmour(bot),
		Ui:        inventory.NewHandle(54, protocol.ContainerCursor, bot),
	}.New()
	bot.registerHandlers()

	return bot
}

// Close stops the tick loop, which disconnects the bot.
//
// Safe to call more than once and from any goroutine: shutdown races with the
// loop ending on its own, and a second close of the channel would panic.
//
// @returns nil, always.
func (b *Bot) Close() error {
	b.closeOnce.Do(func() { close(b.closed) })
	return nil
}

// Closed is closed when Close has been called (or the tick loop is shutting down).
//
// @returns a receive-only channel that closes on shutdown.
func (b *Bot) Closed() <-chan struct{} {
	return b.closed
}

// maxPriorityTicks bounds how many due ticks are taken back-to-back before the
// loop must offer packets and tasks a turn. When a tick itself runs longer than
// the tick interval, the ticker is due again the moment it returns; an
// unbounded priority path then degenerates into ticking forever — the tick
// counters look perfectly healthy while every inbound packet (and with them
// every test instruction) starves without a single warning. Seen live as a bot
// that answers forms all run and then goes permanently silent the moment the
// world grows expensive enough to push a tick past 50ms.
const maxPriorityTicks = 3

// StartTickLoop starts handling loop.
//
// The tick is what makes the bot a client: physics, navigation and every timeout
// expressed in ticks run off it. A due tick is therefore taken before anything
// else — `select` picks at random between ready cases, and `time.Ticker` drops
// ticks rather than queueing them, so a busy packet queue would otherwise cost
// simulated time with nothing to show it happened. The priority is bounded by
// maxPriorityTicks so an over-budget tick cannot starve I/O forever.
func (b *Bot) StartTickLoop() {
	ticker := time.NewTicker(tickInterval)
	defer ticker.Stop()

	defer b.conn.Close()
	defer b.a.Close()

	go b.handlePackets()
	b.startChatWriter()

	var health tickHealth
	health.watchStalls(b.logger, b.closed)
	priorityTicks := 0
	for {
		now := time.Now()
		health.report(b.logger, now)
		if b.chunks.report(b.logger, b.a, now) {
			b.retryStuckColumns()
		}

		if priorityTicks < maxPriorityTicks {
			select {
			case <-b.closed:
				return
			case <-ticker.C:
				b.a.Tick()
				health.tick()
				priorityTicks++
				continue
			default:
			}
		}
		priorityTicks = 0

		select {
		case <-b.closed:
			return
		case <-ticker.C:
			b.a.Tick()
			health.tick()
		case t := <-b.tasks:
			t.fn(b.a)
			close(t.done)
		case pk := <-b.packets:
			start := time.Now()
			b.HandlePacket(pk)
			health.packet(pk, time.Since(start))
		}
	}
}

// Execute - executes fn on the Actor.
//
// Blocks until the task is queued (or the bot is closed). Callers that must not
// wait on a saturated queue should use TryExecute.
func (b *Bot) Execute(fn func(*actor.Actor)) chan struct{} {
	done := make(chan struct{})
	select {
	case <-b.closed:
		close(done)
		return done
	case b.tasks <- task{fn: fn, done: done}:
		return done
	}
}

// TryExecute queues fn without blocking. Returns false when the task buffer is
// full or the bot is closed (fn is not run).
//
// @param fn Work to run on the tick loop.
// @returns true when the task was queued.
func (b *Bot) TryExecute(fn func(*actor.Actor)) bool {
	done := make(chan struct{})
	select {
	case <-b.closed:
		return false
	case b.tasks <- task{fn: fn, done: done}:
		return true
	default:
		return false
	}
}

// Conn returns network connection.
func (b *Bot) Conn() Conn {
	return b.conn
}

// SetPassive forwards a movement-off flag to the actor.
//
// Call before StartTickLoop. See actor.Actor.SetPassive.
//
// @param passive True when an external client owns position.
func (b *Bot) SetPassive(passive bool) {
	b.a.SetPassive(passive)
}

// SetItemInteractionTransport selects the session's item-click packet format.
// Call before StartTickLoop; after that, use Execute with the actor setter.
func (b *Bot) SetItemInteractionTransport(transport actor.ItemInteractionTransport) error {
	return b.a.SetItemInteractionTransport(transport)
}

// SetHandler sets the actor handler before the tick loop starts.
//
// Safe only before StartTickLoop: after that, use Execute so the write happens
// on the tick goroutine.
//
// @param h Handler to install. Nil becomes NopHandler.
func (b *Bot) SetHandler(h actor.Handler) {
	b.a.Handle(h)
}

// packetBuf bounds inbound packets waiting for the tick loop. When full,
// enqueuePacket drops the oldest rather than blocking ReadPacket — a blocked
// read stops RakNet ACK processing, which then stalls every WritePacket
// (AuthInput / SubChunkRequest / status chat) and freezes StartTickLoop.
// Live: post-arena silence after "ticking below the client rate" with
// slowestPacket=*packet.Text or *packet.NetworkChunkPublisherUpdate.
// A teleport into a built-up area queues thousands of chunk, actor-data and
// sound packets at once; at 1024 that burst dropped LevelChunk / SubChunk /
// RemoveActor and left recorded takes with void columns and ghost entities.
const packetBuf = 16384

// handlePackets reads the connection forever and hands packets to the tick loop.
//
// Must never block on b.packets: the tick loop itself calls WritePacket, and
// gophertunnel needs ReadPacket to keep running for those writes to complete.
func (b *Bot) handlePackets() {
	for {
		pk, err := b.conn.ReadPacket()
		if err != nil {
			select {
			case <-b.Closed():
			default:
				b.logger.Info("connection closed", "reason", err)
			}
			_ = b.Close()
			return
		}
		// Stamp only forms, before a busy tick loop can delay their delivery.
		if request, ok := pk.(*packet.ModalFormRequest); ok {
			pk = &receivedForm{ModalFormRequest: request, at: time.Now()}
		}
		if !b.enqueuePacket(pk) {
			return
		}
	}
}

// enqueuePacket queues pk for the tick loop without blocking ReadPacket.
//
// When the buffer is full the oldest packet is dropped so fresher state
// (movement, chunks) still arrives. Returns false when the bot is closed.
//
// @param pk Inbound packet from Conn.ReadPacket.
// @returns false when the bot is shutting down.
func (b *Bot) enqueuePacket(pk packet.Packet) bool {
	select {
	case <-b.closed:
		return false
	case b.packets <- pk:
		return true
	default:
	}
	// Drop oldest to make room.
	select {
	case <-b.packets:
	default:
	}
	select {
	case <-b.closed:
		return false
	case b.packets <- pk:
		if b.logger != nil {
			b.logger.Warn("inbound packet dropped; tick loop behind",
				slog.String("packet", fmt.Sprintf("%T", pk)),
				slog.Int("buf", packetBuf),
			)
		}
		return true
	default:
		if b.logger != nil {
			b.logger.Warn("inbound packet dropped; tick loop behind",
				slog.String("packet", fmt.Sprintf("%T", pk)),
				slog.Int("buf", packetBuf),
			)
		}
		return true
	}
}

// HandlePacket handles incoming packet.
func (b *Bot) HandlePacket(pk packet.Packet) {
	handler, ok := b.handlers[pk.ID()]
	if !ok {
		b.observeInventoryReceipt(pk, false, false)
		b.logger.Debug("unhandled packet", "packet", fmt.Sprintf("%T", pk))
		return
	}

	// there is no need to call Bot.Execute() as it is running in the same goroutine anyway.
	err := handler.Handle(pk, b, b.a)
	b.observeInventoryReceipt(pk, true, err == nil)
	if err != nil {
		b.logger.Error("error handling packet",
			"packet", fmt.Sprintf("%T", pk),
			"error", err,
		)
	}
}

// registerHandlers registers all packet handlers.
func (b *Bot) registerHandlers() {
	b.handlers = map[uint32]packetHandler{
		packet.IDBossEvent:                   &BossEventHandler{},
		packet.IDAddActor:                    &AddEntityHandler{},
		packet.IDAddItemActor:                &AddEntityHandler{},
		packet.IDAddPlayer:                   &AddEntityHandler{},
		packet.IDLevelChunk:                  &LevelChunkHandler{},
		packet.IDSubChunk:                    &SubChunkHandler{},
		packet.IDUpdateBlock:                 &UpdateBlockHandler{},
		packet.IDUpdateSubChunkBlocks:        &UpdateSubChunkBlocksHandler{},
		packet.IDSetActorData:                &SetActorDataHandler{},
		packet.IDSetActorLink:                &SetActorLinkHandler{},
		packet.IDSetActorMotion:              &SetActorMotionHandler{},
		packet.IDMoveActorAbsolute:           &MoveActorAbsoluteHandler{},
		packet.IDMoveActorDelta:              MoveActorDeltaHandler{},
		packet.IDMovePlayer:                  &MovePlayerHandler{},
		packet.IDInventoryContent:            &InventoryContentHandler{},
		packet.IDInventorySlot:               &InventorySlotHandler{},
		packet.IDItemStackResponse:           &ItemStackResponseHandler{},
		packet.IDMobEffect:                   &MobEffectHandler{},
		packet.IDUpdateAttributes:            &UpdateAttributesHandler{},
		packet.IDCorrectPlayerMovePrediction: &CorrectPlayerMovePredictionHandler{},
		packet.IDRemoveActor:                 &RemoveActorHandler{},
		packet.IDActorEvent:                  &ActorEventHandler{},
		packet.IDAnimate:                     &AnimateHandler{},
		packet.IDAnimateEntity:               &AnimateEntityHandler{},
		packet.IDChangeDimension:             &ChangeDimensionHandler{},
		packet.IDChunkRadiusUpdated:          &ChunkRadiusUpdatedHandler{},
		packet.IDNetworkChunkPublisherUpdate: &NetworkChunkPublisherUpdateHandler{},
		packet.IDModalFormRequest:            &ModalFormRequestHandler{},
		packet.IDText:                        &TextHandler{},
		packet.IDSetTitle:                    &SetTitleHandler{},
		packet.IDSetTime:                     &SetTimeHandler{},
		packet.IDSpawnParticleEffect:         &SpawnParticleEffectHandler{},
		packet.IDCameraPresets:               &CameraPresetsHandler{},
		packet.IDCameraInstruction:           &CameraInstructionHandler{},
		packet.IDMobArmourEquipment:          &MobArmourEquipmentHandler{},
		packet.IDMobEquipment:                &MobEquipmentHandler{},
		packet.IDBlockActorData:              &BlockActorDataHandler{},
		packet.IDOpenSign:                    &OpenSignHandler{},
		packet.IDNPCDialogue:                 &NpcDialogueHandler{},
		packet.IDContainerOpen:               &ContainerOpenHandler{},
		packet.IDCommandOutput:               &CommandOutputHandler{},
		packet.IDPlayerList:                  &PlayerListHandler{},
		packet.IDPlayerSkin:                  &PlayerSkinHandler{},
		packet.IDSetPlayerGameType:           &SetPlayerGameTypeHandler{},
		packet.IDUpdatePlayerGameType:        &UpdatePlayerGameTypeHandler{},
		packet.IDEmote:                       &EmoteHandler{},
		packet.IDItemRegistry:                &ItemRegistryHandler{},
		packet.IDSyncActorProperty:           &SyncActorPropertyHandler{},
	}
}

// task ...
type task struct {
	fn   func(a *actor.Actor)
	done chan struct{}
}
