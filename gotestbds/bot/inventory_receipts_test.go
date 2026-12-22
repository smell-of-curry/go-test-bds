package bot

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

func TestInventoryReceiptTraceReportsOnlySelectedWireStack(t *testing.T) {
	const target = "fixture:collectible"
	const self, other = uint64(123456789), uint64(987654321)
	trace := &inventoryReceiptTrace{item: target, totals: make(map[string]uint64)}
	name := func(stack protocol.ItemStack) string {
		if stack.NetworkID == 701 {
			return target
		}
		return "fixture:unrelated"
	}
	selected := protocol.ItemInstance{StackNetworkID: 432123,
		Stack: protocol.ItemStack{ItemType: protocol.ItemType{NetworkID: 701}, Count: 1,
			NBTData: map[string]any{"private": "custom-text-never-exported"}}}
	unrelated := protocol.ItemInstance{Stack: protocol.ItemStack{ItemType: protocol.ItemType{NetworkID: 912345}, Count: 19}}
	trace.observe(&packet.InventorySlot{WindowID: protocol.WindowIDInventory, Slot: 8, NewItem: selected}, self, name, true, true)
	trace.observe(&packet.InventoryContent{WindowID: protocol.WindowIDInventory, Content: []protocol.ItemInstance{unrelated, selected}}, self, name, true, true)
	trace.observe(&packet.InventoryContent{WindowID: 50, Content: []protocol.ItemInstance{selected}}, self, name, true, true)
	trace.observe(&packet.InventorySlot{WindowID: 51, Slot: 3, Container: protocol.Option(protocol.FullContainerName{ContainerID: protocol.ContainerHotBar}), NewItem: selected}, self, name, true, false)
	trace.observe(&packet.MobEquipment{EntityRuntimeID: self, InventorySlot: 8, HotBarSlot: 7, WindowID: protocol.WindowIDInventory, NewItem: selected}, self, name, true, true)
	trace.observe(&packet.MobEquipment{EntityRuntimeID: other, InventorySlot: 8, HotBarSlot: 8, WindowID: protocol.WindowIDInventory, NewItem: selected}, self, name, true, true)
	trace.observe(&packet.TakeItemActor{ItemEntityRuntimeID: other, TakerEntityRuntimeID: self}, self, name, false, false)
	trace.observe(&packet.TakeItemActor{ItemEntityRuntimeID: self, TakerEntityRuntimeID: other}, self, name, false, false)
	trace.observe(&packet.ItemStackResponse{Responses: []protocol.ItemStackResponse{
		{Status: protocol.ItemStackResponseStatusOK, RequestID: 555666, ContainerInfo: []protocol.StackResponseContainerInfo{
			{SlotInfo: []protocol.StackResponseSlotInfo{{Slot: 0, Count: 1, StackNetworkID: 432123, CustomName: "private-response-text"}}},
		}}, {Status: protocol.ItemStackResponseStatusError},
	}}, self, name, true, false)
	report := trace.report()
	if len(report.Receipts) != 9 || report.Totals["take_item_actor_self"] != 1 || report.Totals["take_item_actor_other"] != 1 {
		t.Fatalf("unexpected wire receipt counts: %+v", report.Totals)
	}
	for index, receipt := range report.Receipts {
		if receipt.Sequence != uint64(index+1) {
			t.Fatal("receipt sequence out of order")
		}
	}
	first, content, otherWindow, hotbar, equip, otherEquip, take, response := report.Receipts[0], report.Receipts[1], report.Receipts[2], report.Receipts[3], report.Receipts[4], report.Receipts[5], report.Receipts[6], report.Receipts[8]
	if first.MatchingSlots != 1 || len(first.Stacks) != 1 || first.Stacks[0].Slot != 8 || first.Stacks[0].ItemType != 701 || first.Stacks[0].Count != 1 {
		t.Fatalf("selected slot receipt lost: %+v", first)
	}
	if content.MatchingSlots != 1 || otherWindow.MatchingSlots != 0 || hotbar.MatchingSlots != 1 || hotbar.Container != "hotbar" || hotbar.Window != "other" || otherEquip.MatchingSlots != 0 || equip.MatchingSlots != 1 || *equip.Stacks[0].HotbarSlot != 7 {
		t.Fatal("trace failed to scope content and equipment to this bot and requested item")
	}
	if take.Handler != "unhandled" || response.Handler != "error" || response.Responses != 2 || response.Failures != 1 || response.ChangedSlots != 1 {
		t.Fatal("handler outcome or stack response summary lost")
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, hidden := range []string{"123456789", "987654321", "432123", "912345", "555666", "fixture:unrelated", "custom-text-never-exported", "private-response-text"} {
		if strings.Contains(string(encoded), hidden) {
			t.Fatalf("trace included unrelated or identifying packet data")
		}
	}
}

func TestInventoryReceiptTraceIsOptInAndBounded(t *testing.T) {
	b := &Bot{}
	if _, err := b.InventoryReceipts("fixture:collectible", false, false); err == nil {
		t.Fatal("trace was enabled without opt-in")
	}
	if _, err := b.InventoryReceipts("unqualified", true, false); err == nil {
		t.Fatal("unqualified trace item accepted")
	}
	if _, err := b.InventoryReceipts("fixture:collectible", true, false); err != nil {
		t.Fatal(err)
	}
	trace := b.inventoryReceipts
	for i := 0; i < inventoryReceiptLimit+10; i++ {
		trace.observe(&packet.TakeItemActor{TakerEntityRuntimeID: 1}, 1, nil, false, false)
	}
	report, err := b.InventoryReceipts("fixture:collectible", false, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Receipts) != inventoryReceiptLimit || report.Dropped != 10 || report.Totals["take_item_actor_self"] != inventoryReceiptLimit+10 || report.Receipts[0].Sequence != 11 {
		t.Fatal("trace ring did not preserve bounded recent receipts and overall totals")
	}
	if b.inventoryReceipts != nil {
		t.Fatal("stopping the trace left it enabled")
	}
	if _, err := b.InventoryReceipts("fixture:other", true, false); err != nil {
		t.Fatal(err)
	}
	if b.inventoryReceipts.sequence != 0 || len(b.inventoryReceipts.recent) != 0 {
		t.Fatal("new trace inherited a previous run's packet data")
	}
}
