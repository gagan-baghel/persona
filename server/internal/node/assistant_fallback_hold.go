package node

import (
	"time"

	"github.com/nwverse/persona/server/internal/node/assistantrecovery"
)

// ---- staying on the fallback that answered (#3788) ----
//
// A refusal sticks to a conversation: the refused turn stays in its transcript, so a resend carries it again (on one
// install 43 of 67 refused turns came in runs, #3204). The main conversation and a scheduled task's ask for the
// configured model with every message (the manager's sendModel), so a fallback that answered would last one turn: the
// next message restarts the process on the refused model, is refused, retried, and moved back again, each restart
// writing the whole prompt cache anew. After a model switch answered, the conversation stays on it for a while, and
// a refusal soon after skips the same-model retry.
//
// The timing/identity decision itself is the node-free assistantrecovery.ClassifyHold core; this file keeps the
// assistantFallback record (it carries the richer modelExecution), the map/lock and the field copy onto the run.

const (
	// assistantFallbackHold: how long messages asking for the model a recovery moved away from stay on its fallback.
	// A compaction ends it sooner (the refused turns are summarized away), and so does any other model picked.
	assistantFallbackHold = assistantrecovery.HoldDuration
	// assistantRefusalSticky: a conversation refused again this soon after its last fallback answered skips the
	// same-model retry and goes on to the next model at once.
	assistantRefusalSticky = assistantrecovery.RefusalSticky
)

// assistantFallback is a conversation's last model switch that answered: on launcher, away from what it was asked
// to run (from) to the model that answered (to), at at; until ends the hold (zero once over).
type assistantFallback struct {
	launcher string
	from, to modelExecution
	at       time.Time
	until    time.Time
}

// recoveryChoice projects the root execution's identity onto the node-free policy value.
func recoveryChoice(e modelExecution) assistantrecovery.Choice {
	return assistantrecovery.NewChoice(e.Model, e.Effort, e.UseEffort, e.Fingerprint)
}

// sameModelChoice: two requests for the same model, whatever the message around them.
func sameModelChoice(a, b modelExecution) bool {
	return assistantrecovery.SameChoice(recoveryChoice(a), recoveryChoice(b))
}

// holdFallback starts conversation id's hold on to, after a recovery's switch away from from answered there. n.mu is
// held.
func (n *Node) holdFallback(id, launcher string, from, to modelExecution) {
	if n.fallbacks == nil {
		n.fallbacks = map[string]*assistantFallback{}
	}
	now := time.Now()
	n.fallbacks[id] = &assistantFallback{launcher: launcher, from: from, to: to, at: now, until: now.Add(assistantFallbackHold)}
}

// heldFallback is the execution conversation id's message runs on: its fallback while the hold lasts and the message
// asks for the model the switch moved away from, else what it asks for. Another model asked for ends the hold.
func (n *Node) heldFallback(id, launcher string, asked modelExecution) modelExecution {
	execution, _ := n.heldFallbackWithExpiry(id, launcher, asked)
	return execution
}

// heldFallbackWithExpiry also reports whether an existing hold for this exact request expired naturally. A missing
// hold after a restart is not expiry, and another model choice is not expiry either. Classification leaves the old
// chain untouched for a new choice; commitModelChoice ends it only once that choice's input is delivered.
func (n *Node) heldFallbackWithExpiry(id, launcher string, asked modelExecution) (modelExecution, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	asked.NewModelChoice = false
	f := n.fallbacks[id]
	now := time.Now()
	if f != nil {
		d := assistantrecovery.ClassifyHold(
			assistantrecovery.NewHold(f.launcher, recoveryChoice(f.from), f.at, f.until),
			launcher, recoveryChoice(asked), now)
		switch {
		case d.DeleteHold():
			delete(n.fallbacks, id)
			return asked, true // age does not turn this exact old request into a cold restart
		case d.Aged():
			asked.NewModelChoice = true
			return asked, false
		case d.NaturalExpiry() || d.NewChoice():
			expired := d.NaturalExpiry()
			asked.NewModelChoice = d.NewChoice()
			return asked, expired
		default:
			out := f.to
			// The hold selects a fallback model, never the fallback turn's authorization. Keep this message's fresh origin
			// decision so an ordinary-to-Inbox change still selects a new built-in tool policy before any input is written.
			out.Origin, out.OriginKnown = asked.Origin, asked.OriginKnown
			out.IsMain, out.Public, out.Interject, out.Ultracode = asked.IsMain, asked.Public, asked.Interject, asked.Ultracode // the message's own
			out.SupervisionInstructions = asked.SupervisionInstructions
			out.SupervisionRole = asked.SupervisionRole
			out.StyleInstructions = asked.StyleInstructions
			out.NewModelChoice = false // the old hold selected this execution, not a new pick
			out.PersistedModel = false
			out.FromRecovery = true
			return out, false
		}
	}

	// A cold restart can leave only the persisted marker. Its own original execution identity is authoritative:
	// recovery sends may have overwritten the session's current model and effort.
	r := n.recoveryMarks[id]
	var st sessionState
	haveState := false
	if n.state != nil {
		if s, ok := n.state.get(id); ok {
			st, haveState = s, true
			if r == nil {
				r = s.ModelRecovery
			}
		}
	}
	if !modelRecoverySwitched(r) {
		return asked, false
	}
	_, _, asked.NewModelChoice = assistantrecovery.ReconstructCold(r, recoveryChoice(asked), launcher,
		assistantrecovery.NewColdState(st.Launcher, st.Model, st.ModelEffort, st.ModelFingerprint, haveState))
	return asked, false
}

// commitModelChoice ends the old recovery chain after the new choice's input was actually delivered. A rejected
// preflight or an active process that retains its old execution never reaches this commit.
func (n *Node) commitModelChoice(id string, execution modelExecution) {
	if !execution.NewModelChoice {
		return
	}
	n.mu.Lock()
	if f := n.fallbacks[id]; f != nil {
		if time.Since(f.at) >= assistantRefusalSticky {
			delete(n.fallbacks, id)
		} else {
			f.until = time.Time{} // the hold is over; the sticky record keeps the old chain's retry budget
		}
	}
	n.mu.Unlock()
	n.clearModelRecovery(id)
}

// recentFallback: conversation id's last fallback answered within assistantRefusalSticky, and what the conversation
// was asked to run before it (the model a hold keeps it away from). n.mu is held.
func (n *Node) recentFallback(id string) (from modelExecution, launcher string, ok bool) {
	f := n.fallbacks[id]
	if f == nil || time.Since(f.at) >= assistantRefusalSticky {
		return modelExecution{}, "", false
	}
	return f.from, f.launcher, true
}

// noteUnavailable records that launcher's model is unavailable, so later chains skip it. n.mu is held.
func (n *Node) noteUnavailable(launcher, model string) {
	if model == "" {
		return
	}
	if n.unavailable == nil {
		n.unavailable = map[string]time.Time{}
	}
	n.unavailable[launcher+"\x00"+model] = time.Now().Add(assistantrecovery.UnavailableDuration)
}

// isModelUnavailable reports whether model was recently found unavailable on launcher and has not expired.
func (n *Node) isModelUnavailable(launcher, model string) bool {
	if launcher == "" || model == "" {
		return false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	available, expired := assistantrecovery.UnavailableLookup(n.unavailable, launcher, model, oneMillionSuffix, time.Now())
	for _, k := range expired {
		delete(n.unavailable, k)
	}
	return available
}

// markUnavailableUsed marks every model of launcher found unavailable, and not expired, as used by chain r. n.mu is
// held.
func (n *Node) markUnavailableUsed(launcher string, used map[string]bool) {
	now := time.Now()
	for _, k := range assistantrecovery.ExpiredUnavailableKeys(n.unavailable, now) {
		delete(n.unavailable, k)
	}
	for m := range assistantrecovery.LauncherUnavailableModels(n.unavailable, launcher, now) {
		used[m] = true
	}
}

// forgetFallback ends conversation id's hold and its sticky window: it compacted, so the refused turns are gone.
func (n *Node) forgetFallback(id string) {
	n.mu.Lock()
	delete(n.fallbacks, id)
	n.mu.Unlock()
}
