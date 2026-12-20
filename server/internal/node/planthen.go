package node

import (
	"context"
	"log"
	"time"

	"github.com/nwverse/persona/server/internal/hooks"
	"github.com/nwverse/persona/server/internal/node/secgate"
)

func planThenOf(mode, then string) string {
	return secgate.PlanThenOf(mode, then, permissionModes)
}
func planThenFlags(mode, then string) string {
	return secgate.PlanThenFlags(mode, then, permissionModes)
}
func (n *Node) isDispatchReadonly(id string) bool {
	if n.state != nil {
		st, ok := n.state.get(id)
		return ok && st.DispatchReadonly
	}
	return false
}

// planThen is the mode session id goes on in after its plan, "" when its start named none.
func (n *Node) planThen(id string) string {
	if st, ok := n.state.get(id); ok {
		return st.PlanThen
	}
	return ""
}

// How long, and how often, the node looks at the terminal while a plan waits to be decided. Long: a plan approved in
// the terminal with "manually approve" is followed at once by a permission dialog, which hides the footer until it is
// answered.
var (
	planThenWatch = 10 * time.Minute
	planThenEvery = 3 * time.Second
)

// planThenSet bounds pressing the session over to its mode (tuiSetMode: a read and a key per step of the cycle).
const planThenSet = 20 * time.Second

// terminalDecided marks an ask whose question the terminal's own dialog answered: its card is withdrawn as dismissed
// (decided on the computer), where a hook that merely went away is cancelled.
type terminalDecided = hooks.TerminalDecision

type terminalDecidedKey = hooks.TerminalKey

// planAfterTerminal watches the TUI footer while a plan card is open: when the terminal decides the plan it calls
// decidedHere once and moves the session to the recorded PlanThen mode if the terminal picked another.
func (n *Node) planAfterTerminal(id string, decidedHere func()) (stop func()) {
	want := n.planThen(id)
	// Both read here, not in the goroutine: a test shortens them (fastPlanThen) and puts them back when it ends, which
	// can come before a watch it stopped at once has even started (#3942).
	ctx, cancel := context.WithTimeout(context.Background(), planThenWatch)
	every := planThenEvery
	go func() {
		defer cancel()
		t := time.NewTicker(every)
		defer t.Stop()
		told := false
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			pane, err := n.paneFor(ctx, id)
			if err != nil {
				return // its tab is gone
			}
			screen, err := n.readPane(ctx, pane, "visible", 60)
			if err != nil {
				return
			}
			cur := tuiMode(screen)
			if cur == "" {
				continue // a dialog is up
			}
			if !told && decidedHere != nil {
				told = true
				decidedHere()
			}
			switch {
			case cur == "plan":
				return // sent back in the terminal: it plans again, and its next plan is a new card
			case want == "" || cur == want:
				return
			default:
				// Its own time: the watch may be nearly over when the approval is seen.
				sctx, done := context.WithTimeout(context.Background(), planThenSet)
				_, err := n.tuiSetMode(sctx, id, pane, want)
				done()
				if err != nil {
					log.Printf("plan %s: approved in the terminal in %s, could not move to %s: %v", short(id), cur, want, err)
					return
				}
				n.noteModes(id, want, "")
				n.notifySessions()
				log.Printf("plan %s: approved in the terminal in %s, moved to %s as its start said", short(id), cur, want)
				return
			}
		}
	}()
	return cancel
}
