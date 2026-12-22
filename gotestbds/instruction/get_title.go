package instruction

import (
	"context"

	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
	"github.com/smell-of-curry/go-test-bds/gotestbds/bot"
)

// GetTitle observes the last SetTitle state received on this connection.
// Durations are packet fields. The client may have finished displaying the text.
type GetTitle struct {
	result any
}

func (*GetTitle) Name() string { return "getTitle" }

func (g *GetTitle) Run(_ context.Context, b *bot.Bot) error {
	return execute(b, func(a *actor.Actor) error {
		g.result = observeTitle(a)
		return nil
	})
}

func observeTitle(a *actor.Actor) map[string]any {
	t := a.ScreenTitle()
	return map[string]any{
		"title":        t.Title,
		"subtitle":     t.Subtitle,
		"actionBar":    t.ActionBar,
		"fadeInTicks":  t.FadeInTicks,
		"stayTicks":    t.StayTicks,
		"fadeOutTicks": t.FadeOutTicks,
		"sequence":     t.Seq,
		"tick":         a.CurrentTick(),
	}
}

func (g *GetTitle) Data() any { return g.result }
