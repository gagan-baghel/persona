package ownerwords

import (
	"slices"
	"sync"
	"time"
)

// A prompt an Agent's hook says the user submitted (UserPromptSubmit, prompt_source user) carries no words, and a
// relay typed into the pane without a message source looks the same to the node's hook. On a computer whose node
// reports its Agents' lines (NodeLines), the line itself arrives a few seconds later judged by the owner words rule,
// sender search included. A task waiting on the owner holds such a prompt here until its line is judged, at most
// PromptHoldFor, and its deadline default waits meanwhile (#28478): an owner's line pauses the default, any other
// sender's does not, and a prompt whose line never comes is taken for the owner's, as before.

const (
	// PromptHoldFor is the longest a prompt waits for its line's judgement (lines reach the manager in about 10 s,
	// 9 in 10 within 25 s).
	PromptHoldFor = 60 * time.Second
	// promptLineSkew: a line's transcript time may be this much before its hook's (two clocks).
	promptLineSkew = 5 * time.Second
	// promptLineAfter: a line this long after its hook is a later turn's.
	promptLineAfter = 45 * time.Second
	// promptSeenFor is how long a judged line is kept for a hook that arrives after it (a spooled hook).
	promptSeenFor = 2 * time.Minute
)

// LineJudged hears a line NodeLines judged: owner when the owner typed it (owner_typed, and no conversation of the
// assistant's sent it), and its words.
type LineJudged func(machine, session string, at time.Time, owner bool, text string)

// PromptHold is the manager's prompts held for their lines, and the lines judged lately. The zero value is ready.
type PromptHold struct {
	mu    sync.Mutex
	waits []*heldPrompt
	seen  []judgedLine
}

type heldPrompt struct {
	machine, session, todo string
	at, expires            time.Time
	owners                 func(text string)
}

type judgedLine struct {
	machine, session string
	at, until        time.Time
	owner            bool
	text             string
}

func (p *heldPrompt) answers(machine, session string, at time.Time) bool {
	return p.machine == machine && p.session == session &&
		!at.Before(p.at.Add(-promptLineSkew)) && !at.After(p.at.Add(promptLineAfter))
}

// Hold holds the prompt of task todo submitted at at in machine's session for its line, for at most hold
// (PromptHoldFor): owners hears the line's words when the owner typed it, or no words when no line came by then; a
// line of another sender ends the wait unheard. A line judged already settles it at once. release ends the wait
// unjudged: true when it was still held.
func (h *PromptHold) Hold(machine, session, todo string, at, now time.Time, hold time.Duration, owners func(text string)) (release func() bool) {
	p := &heldPrompt{machine: machine, session: session, todo: todo, at: at, expires: now.Add(hold), owners: owners}
	release = func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		n := len(h.waits)
		h.waits = slices.DeleteFunc(h.waits, func(w *heldPrompt) bool { return w == p })
		return len(h.waits) < n
	}
	h.mu.Lock()
	h.seen = slices.DeleteFunc(h.seen, func(l judgedLine) bool { return now.After(l.until) })
	if i := slices.IndexFunc(h.seen, func(l judgedLine) bool { return p.answers(l.machine, l.session, l.at) }); i >= 0 {
		l := h.seen[i]
		h.seen = slices.Delete(h.seen, i, i+1)
		h.mu.Unlock()
		if l.owner {
			owners(l.text)
		}
		return release
	}
	h.waits = append(h.waits, p)
	h.mu.Unlock()
	time.AfterFunc(hold, func() {
		if release() {
			owners("")
		}
	})
	return release
}

// Judge settles the prompts a line answers (outside the lock); a line no prompt waits for is kept a while for a hook
// that arrives after it.
func (h *PromptHold) Judge(machine, session string, at time.Time, owner bool, text string, now time.Time) {
	var settled []*heldPrompt
	h.mu.Lock()
	h.waits = slices.DeleteFunc(h.waits, func(w *heldPrompt) bool {
		if w.answers(machine, session, at) {
			settled = append(settled, w)
			return true
		}
		return false
	})
	if len(settled) == 0 {
		h.seen = append(h.seen, judgedLine{machine: machine, session: session, at: at, until: now.Add(promptSeenFor), owner: owner, text: text})
	}
	h.mu.Unlock()
	for _, p := range settled {
		if owner {
			p.owners(text)
		}
	}
}

// Holds says whether a prompt of task todo waits for its line now: its deadline default waits too.
func (h *PromptHold) Holds(todo string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.ContainsFunc(h.waits, func(w *heldPrompt) bool { return w.todo == todo && now.Before(w.expires) })
}
