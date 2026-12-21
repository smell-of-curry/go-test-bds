package instruction

import (
	"context"
	"fmt"
	"time"

	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
	"github.com/smell-of-curry/go-test-bds/gotestbds/bot"
)

// WaitForForm blocks until a form is open, then returns the same shape as getForm.
type WaitForForm struct {
	TimeoutMs int `json:"timeoutMs"`
	result    any
}

// Name returns the instruction name.
func (*WaitForForm) Name() string {
	return "waitForForm"
}

// Run polls until a form is open or the timeout elapses.
func (w *WaitForForm) Run(ctx context.Context, b *bot.Bot) error {
	return waitForOpenForm(ctx, b, w.TimeoutMs, func(f *actor.Form) error {
		w.result = formToData(f)
		return nil
	})
}

// Data returns the form payload from the last successful Run.
func (w *WaitForForm) Data() any {
	return w.result
}

// WaitForFormReceipt returns metadata without copying form contents.
type WaitForFormReceipt struct {
	TimeoutMs     int    `json:"timeoutMs"`
	AfterSequence uint64 `json:"afterSequence"`
	result        actor.FormReceipt
}

// Name returns the instruction name.
func (*WaitForFormReceipt) Name() string {
	return "waitForFormReceipt"
}

// Run waits for an open form and optionally times a transition.
func (w *WaitForFormReceipt) Run(ctx context.Context, b *bot.Bot) error {
	return waitForOpenForm(ctx, b, w.TimeoutMs, func(f *actor.Form) error {
		receipt, err := f.Receipt(w.AfterSequence)
		w.result = receipt
		return err
	})
}

// Data returns the receipt from the last successful Run.
func (w *WaitForFormReceipt) Data() any {
	return w.result
}

func waitForOpenForm(ctx context.Context, b *bot.Bot, timeoutMs int, visit func(*actor.Form) error) error {
	if timeoutMs > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
		defer cancel()
	}

	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	for {
		var found bool
		if err := execute(b, func(a *actor.Actor) error {
			f, ok := a.LastForm()
			if !ok {
				return nil
			}
			found = true
			return visit(f)
		}); err != nil {
			return err
		}
		if found {
			return nil
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("timed out waiting for form: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}
