package instruction

import (
	"context"

	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
	"github.com/smell-of-curry/go-test-bds/gotestbds/bot"
)

// GetInventoryReceipts starts, reads or stops a bounded client packet receipt trace for one namespaced item.
type GetInventoryReceipts struct {
	Item   string `json:"item"`
	Reset  bool   `json:"reset,omitempty"`
	Stop   bool   `json:"stop,omitempty"`
	result any
}

func (*GetInventoryReceipts) Name() string { return "getInventoryReceipts" }

func (g *GetInventoryReceipts) Run(_ context.Context, b *bot.Bot) error {
	return execute(b, func(_ *actor.Actor) error {
		report, err := b.InventoryReceipts(g.Item, g.Reset, g.Stop)
		if err != nil {
			return err
		}
		g.result = report
		return nil
	})
}

func (g *GetInventoryReceipts) Data() any { return g.result }
