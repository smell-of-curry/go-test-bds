package bot

import (
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

const inventoryReceiptLimit = 64
const inventoryReceiptStackLimit = 16

var namespacedItem = regexp.MustCompile(`^[a-z0-9_.-]+:[a-z0-9_./-]+$`)

// InventoryReceiptStack records only an explicitly requested namespaced
// item's wire type, count and slot. No NBT, names, stack IDs or tags are kept.
type InventoryReceiptStack struct {
	Slot       int   `json:"slot"`
	HotbarSlot *int  `json:"hotbarSlot,omitempty"`
	ItemType   int32 `json:"itemType"`
	Count      int   `json:"count"`
}

// InventoryReceipt records one relevant inbound packet. Other inventories or
// entities are represented only by packet-kind counters/metadata.
type InventoryReceipt struct {
	Sequence      uint64                  `json:"sequence"`
	Kind          string                  `json:"kind"`
	Window        string                  `json:"window,omitempty"`
	Container     string                  `json:"container,omitempty"`
	Subject       string                  `json:"subject,omitempty"`
	Handler       string                  `json:"handler"`
	MatchingSlots int                     `json:"matchingSlots,omitempty"`
	Stacks        []InventoryReceiptStack `json:"stacks,omitempty"`
	Responses     int                     `json:"responses,omitempty"`
	Failures      int                     `json:"failures,omitempty"`
	ChangedSlots  int                     `json:"changedSlots,omitempty"`
}

// InventoryReceiptReport is a bounded, observational trace from one bot.
// Totals span the whole opt-in window even when the recent packet ring rolls.
type InventoryReceiptReport struct {
	Item     string             `json:"item"`
	Totals   map[string]uint64  `json:"totals"`
	Dropped  uint64             `json:"dropped"`
	Receipts []InventoryReceipt `json:"receipts"`
}

type inventoryReceiptTrace struct {
	item     string
	sequence uint64
	totals   map[string]uint64
	dropped  uint64
	recent   []InventoryReceipt
}

// InventoryReceipts starts, reads, or stops the bot's private packet trace.
// The caller must run on the bot goroutine, like other inventory observations.
// Start with reset=true and read or stop using the same exact namespaced item.
func (b *Bot) InventoryReceipts(item string, reset, stop bool) (InventoryReceiptReport, error) {
	if !namespacedItem.MatchString(item) || len(item) > 128 || (reset && stop) {
		return InventoryReceiptReport{}, fmt.Errorf("invalid inventory receipt request")
	}
	if reset {
		b.inventoryReceipts = &inventoryReceiptTrace{item: item, totals: make(map[string]uint64)}
	}
	trace := b.inventoryReceipts
	if trace == nil || trace.item != item {
		return InventoryReceiptReport{}, fmt.Errorf("start an inventory receipt trace for this item first")
	}
	report := trace.report()
	if stop {
		b.inventoryReceipts = nil
	}
	return report, nil
}

func (b *Bot) observeInventoryReceipt(pk packet.Packet, handled, applied bool) {
	if trace := b.inventoryReceipts; trace != nil {
		trace.observe(pk, b.a.RuntimeID(), b.a.ItemStackName, handled, applied)
	}
}

func (t *inventoryReceiptTrace) report() InventoryReceiptReport {
	return InventoryReceiptReport{Item: t.item, Totals: maps.Clone(t.totals), Dropped: t.dropped,
		Receipts: append([]InventoryReceipt{}, t.recent...)}
}

func inventoryWindow(id uint32) string {
	switch id {
	case protocol.WindowIDInventory:
		return "inventory"
	case protocol.WindowIDOffHand:
		return "offhand"
	case protocol.WindowIDArmour:
		return "armour"
	case protocol.WindowIDUI:
		return "ui"
	default:
		return "other"
	}
}

// Logical container names disambiguate a hotbar/main-inventory receipt from
// an unrelated window without exposing dynamic container identifiers.
func inventoryContainer(id byte) string {
	switch id {
	case protocol.ContainerHotBar:
		return "hotbar"
	case protocol.ContainerInventory:
		return "inventory"
	case protocol.ContainerCombinedHotBarAndInventory:
		return "combined"
	case protocol.ContainerOffhand:
		return "offhand"
	default:
		return "other"
	}
}

func (t *inventoryReceiptTrace) observe(pk packet.Packet, self uint64, itemName func(protocol.ItemStack) string, handled, applied bool) {
	var row InventoryReceipt
	track := func(stack protocol.ItemStack, slot int, hotbar *int) {
		if stack.Count == 0 || itemName(stack) != t.item {
			return
		}
		row.MatchingSlots++
		if len(row.Stacks) < inventoryReceiptStackLimit {
			row.Stacks = append(row.Stacks, InventoryReceiptStack{Slot: slot, HotbarSlot: hotbar, ItemType: stack.NetworkID, Count: int(stack.Count)})
		}
	}
	selfInventory := func() bool {
		return row.Window == "inventory" || row.Window == "offhand" ||
			(row.Container != "" && row.Container != "other")
	}
	switch pk := pk.(type) {
	case *packet.InventorySlot:
		row.Kind, row.Window = "inventory_slot", inventoryWindow(pk.WindowID)
		if container, ok := pk.Container.Value(); ok {
			row.Container = inventoryContainer(container.ContainerID)
		}
		if selfInventory() {
			track(pk.NewItem.Stack, int(pk.Slot), nil)
		}
	case *packet.InventoryContent:
		row.Kind, row.Window = "inventory_content", inventoryWindow(pk.WindowID)
		row.Container = inventoryContainer(pk.Container.ContainerID)
		if selfInventory() {
			for slot, entry := range pk.Content {
				track(entry.Stack, slot, nil)
			}
		}
	case *packet.MobEquipment:
		row.Kind, row.Subject, row.Window = "mob_equipment", "other", inventoryWindow(uint32(pk.WindowID))
		if pk.EntityRuntimeID == self {
			row.Subject = "self"
			hotbar := int(pk.HotBarSlot)
			if row.Window == "inventory" || row.Window == "offhand" {
				track(pk.NewItem.Stack, int(pk.InventorySlot), &hotbar)
			}
		}
	case *packet.TakeItemActor:
		row.Kind, row.Subject = "take_item_actor", "other"
		if pk.TakerEntityRuntimeID == self {
			row.Subject = "self"
		}
	case *packet.ItemStackResponse:
		// Responses contain counts and stack IDs but no item type. Record only
		// aggregate response/slot counts, never infer the inventory contents.
		row.Kind = "item_stack_response"
		row.Responses = len(pk.Responses)
		for _, response := range pk.Responses {
			if response.Status != protocol.ItemStackResponseStatusOK {
				row.Failures++
			}
			for _, container := range response.ContainerInfo {
				row.ChangedSlots += len(container.SlotInfo)
			}
		}
	default:
		return
	}
	row.Handler = "unhandled"
	if handled {
		row.Handler = "error"
		if applied {
			row.Handler = "completed"
		}
	}
	t.sequence++
	row.Sequence = t.sequence
	key := row.Kind
	if row.Subject != "" {
		key += "_" + row.Subject
	}
	t.totals[key]++
	if len(t.recent) == inventoryReceiptLimit {
		t.recent = slices.Delete(t.recent, 0, 1)
		t.dropped++
	}
	t.recent = append(t.recent, row)
}
