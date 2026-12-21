package tuisubmit

import (
	"context"
	"fmt"
	"time"
)

type refusalFn func(ctx context.Context) (code string, err error)

// waitTypeable waits until the pane's input box may take a paste, bounded by
// timeout. A draft already in the box is a previous message whose Enter was
// lost: after it has held for grace, Enter sends it first (the legacy
// recovery behaviour, kept so a stuck pre-existing draft is not pasted over).
func waitTypeable(ctx context.Context, p Pane, target string, check refusalFn, timeout, grace, poll time.Duration) error {
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	if grace <= 0 {
		grace = 3 * time.Second
	}
	if poll <= 0 {
		poll = 300 * time.Millisecond
	}
	deadline := time.Now().Add(timeout)
	draftSince := time.Time{}
	for {
		code, err := check(ctx)
		if err != nil {
			return err
		}
		if code == "" {
			return nil
		}
		if code == "input_draft" {
			if draftSince.IsZero() {
				draftSince = time.Now()
			} else if time.Since(draftSince) > grace {
				_ = p.Keys(ctx, target, "enter")
				draftSince = time.Time{}
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the input box did not take a message within %s (%s)", timeout, code)
		}
		t := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
}
