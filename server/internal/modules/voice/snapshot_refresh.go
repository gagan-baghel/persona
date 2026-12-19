package voice

import (
	"slices"

	"github.com/nwverse/persona/server/internal/prompts"
)

// The bound conversation's snapshot told again within a session (#33179). A call's instructions carry a snapshot of
// the conversation it is bound to (target.go) as each upstream session starts; after a result is told (tell, an
// agent's final words), the snapshot is read again and the session told quietly where its service allows it:
//   - realtime (instructionsUpdater): its instructions replaced whole, with the new snapshot (no response is asked for);
//   - pipeline and the fake (quietContextWire): voice/snapshot_refresh as quiet context;
//   - live, codex, Volcengine: nothing put into a running session is sure to stay unspoken (wire.go), so the new
//     snapshot goes with the next commentary (snapOwed, withOwedSnapshotLocked) and with the next session anyway.
//
// It does not move the user-speech gate: the result it follows already did (told), and the snapshot it reads holds
// that same turn.

// snapTold is what an upstream session of a bound call was told as it started: its instructions' inputs and tools.
type snapTold struct {
	up    upLink
	in    prompts.VoiceInstructions
	tools []string
}

// snapToldAt notes what session up of a bound call is told as it starts (not a meeting call: meeting.go has its own).
func (c *conversation) snapToldAt(up upLink, in prompts.VoiceInstructions, tools []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.target == nil || c.dictation {
		return
	}
	in.History = nil // what was said before a drop is in the session already
	c.snapTold = snapTold{up: up, in: in, tools: slices.Clone(tools)}
	c.snapOwed = false
}

// quietRefresh reads the bound conversation's snapshot again and tells the current session, as its wire allows.
func (c *conversation) quietRefresh() {
	c.mu.Lock()
	t, up, w, told := c.target, c.up, c.w, c.snapTold
	ok := t != nil && c.meeting == nil && !c.dictation && c.ready && up != nil && told.up == up && !c.closed
	c.mu.Unlock()
	if !ok {
		return
	}
	snap := c.refreshSnapshot(c.ctx, t)
	if snap == nil {
		return
	}
	c.faceTellMu.Lock() // one write of new instructions at a time (avatar_instructions.go)
	defer c.faceTellMu.Unlock()
	c.mu.Lock()
	if c.closed || !c.ready || c.up != up || c.snapTold.up != up {
		c.mu.Unlock()
		return
	}
	c.snap = snap
	c.snapWords = agentWords(snap)
	in := c.snapTold.in
	in.Target, in.Waiting = snap, c.waiting()
	c.snapTold.in = in
	_, updates := w.(instructionsUpdater)
	quiet, hasQuiet := w.(quietContextWire)
	if updates {
		in.Avatar = c.avatarShown()
	}
	if !updates && !hasQuiet {
		c.snapOwed = true
	}
	n := sessionNo(c.gen)
	c.mu.Unlock()
	switch {
	case updates:
		text := c.instructions(in, told.tools)
		if err := c.writeUp(up, w.(instructionsUpdater).newInstructions(text)); err != nil {
			c.logf("upstream: session %d: could not tell it the new snapshot: %v", n, err)
			return
		}
		c.avatarToldAt(up, w, in, told.tools, text)
		c.logf("upstream: session %d told the new snapshot (instructions)", n)
	case hasQuiet:
		for _, f := range quiet.quietContext(prompts.RenderVoiceSnapshotRefresh(in)) {
			if err := c.writeUp(up, f); err != nil {
				c.logf("upstream: session %d: could not tell it the new snapshot: %v", n, err)
				return
			}
		}
		c.logf("upstream: session %d told the new snapshot (quiet context)", n)
	}
}

// withOwedSnapshotLocked is w with the new snapshot after it when one is owed to a session that takes nothing in
// quietly, and it fits a commentary (mu held): told once.
func (c *conversation) withOwedSnapshotLocked(w words) words {
	if !c.snapOwed || c.snap == nil || c.snapTold.up != c.up {
		return w
	}
	in := c.snapTold.in
	in.Target = c.snap
	note := prompts.RenderVoiceSnapshotRefresh(in)
	if runeLen(w.text)+runeLen(note)+2 > commentaryRunes {
		return w
	}
	c.snapOwed = false
	w.text += "\n\n" + note
	return w
}
