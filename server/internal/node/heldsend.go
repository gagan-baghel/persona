package node

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/dialogwire"
	"github.com/nwverse/persona/server/internal/screen"
)

// A message the node sent through an outside Claude's peer inbox that the session did not take in time (held for
// approval at the computer, or dropped) is kept here a while, with who the manager said wrote it (#25941). When the
// session's screen then shows Claude Code's held-message dialog, a screen card's read (session.screen with dialog)
// gets the one the dialog shows: the card names its sender and shows all of it, where the dialog shows a few rows. A
// message is the one shown only when its first words are in the dialog's message rows; anything less certain gives
// nothing, so a card never shows one message's text for another (the owner decides on what it shows).
//
// For a Claude session Persona cannot read a terminal pane from (the desktop app, an IDE extension, #25972) there is
// no screen dialog to match against: the session.screen handler's empty/offline fallback returns the newest record as
// a keyless read-only held payload, and the assistant projects it as the same HeldMessageCard in its no-action form.
// The card ends with the session's blocked state (the held dialog closes when the owner delivers or denies on the
// computer), exactly as every screen card does.
const (
	heldSendKeep = 24 * time.Hour // Claude Code holds a message until it is answered, or the session ends
	heldSendMost = 16             // per session; the oldest goes first
)

// heldSendLog is the messages kept, by session. The zero value is empty and ready.
type heldSendLog struct {
	mu   sync.Mutex
	sent map[string][]heldSend
}

type heldSend struct {
	send   dialogwire.HeldSend
	cause  dialogwire.HeldCause // why Claude Code held it, read from its transcript notice (#25972)
	held   bool                 // the Persona-signed "Held peer message" notice was seen at send time
	armed  bool                 // the newest record's Held-message dialog was observed open (status waiting)
	at     time.Time
	offset int64 // transcript size just before the send; take evidence is read past it (#26490)
}

// heldEpisode is the Claude process status evidence for the newest held record's dialog lifecycle (#26490):
// Waiting means the session file says "waiting" (the Held-message dialog or another own dialog has the keyboard);
// Terminal means a positive non-waiting status (busy/idle/shell) observed after the record was armed, i.e. the
// dialog episode ended (Deliver released the message into a turn, or Deny/expire closed it).
type heldEpisode struct {
	Waiting  bool
	Terminal bool
}

// heldEpisodeFromStatus maps a claudeProc status (claudebg.go claudeBgStatus source string) to episode evidence.
// Unknown/empty/spare statuses give no evidence rather than a false terminal transition.
func heldEpisodeFromStatus(status string) heldEpisode {
	switch status {
	case "waiting":
		return heldEpisode{Waiting: true}
	case "busy", "idle", "shell":
		return heldEpisode{Terminal: true}
	default:
		return heldEpisode{}
	}
}

// cardRev is the stable revision of this kept occurrence for the read-only card's id: the same record polled on
// repeated screen reads keeps one card, a newer held message is a new occurrence. There is no screen-dialog hash for
// a session with no readable pane, so the record's text and send time name it; the "ro" prefix keeps it out of the
// screen-revision namespace (the hub builds the card id as scr_<machine>_<session>_<rev>).
func (h heldSend) cardRev() string {
	sum := sha256.Sum256([]byte(h.send.Text + "\x00" + h.at.UTC().Format(time.RFC3339Nano)))
	return "ro" + hex.EncodeToString(sum[:])[:14]
}

// add keeps text, sent to session id for the sender from (zero when the manager named none), the hold cause the
// session's held notice names ("" when its wording names no reason), whether that Persona-signed notice was seen at
// send time (the evidence for the pane-less read-only card), the send time and the transcript offset before the
// send (used by reconcile to detect the later take line).
func (l *heldSendLog) add(id, text string, from dialogwire.HeldSend, cause dialogwire.HeldCause, held bool, now time.Time, offset int64) {
	if id == "" || strings.TrimSpace(text) == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sent == nil {
		l.sent = map[string][]heldSend{}
	}
	from.Text = text
	kept := slices.DeleteFunc(l.sent[id], func(h heldSend) bool { return now.Sub(h.at) > heldSendKeep })
	kept = append(kept, heldSend{send: from, cause: cause, held: held, at: now, offset: offset})
	if len(kept) > heldSendMost {
		kept = kept[len(kept)-heldSendMost:]
	}
	l.sent[id] = kept
}

// latest returns the newest still-live kept record for session id, without matching a screen dialog. It feeds the
// read-only held card for pane-less sessions (#25972): the node knows the message it sent and that the session
// held it (peerHeldSeen), even though no screen read exposes the Held-message dialog. ok false when the session has
// no live kept message.
func (l *heldSendLog) latest(id string, now time.Time) (heldSend, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var best *heldSend
	for i := range l.sent[id] {
		h := &l.sent[id][i]
		if now.Sub(h.at) > heldSendKeep {
			continue
		}
		if best == nil || h.at.After(best.at) {
			best = h
		}
	}
	if best == nil {
		return heldSend{}, false
	}
	return *best, true
}

// hasRecords reports whether the session has any kept held records (the cheap guard for the per-list reconcile
// call, which otherwise resolves the transcript path).
func (l *heldSendLog) hasRecords(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.sent[id]) > 0
}

// recordKeys returns the occurrence identity keys of the session's current records (for pruning the transcript
// scan cache to live records).
func (l *heldSendLog) recordKeys(id string) map[string]bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make(map[string]bool, len(l.sent[id]))
	for _, h := range l.sent[id] {
		out[heldRecordKey(h)] = true
	}
	return out
}

// hasConfirmed reports whether session id has a live kept send whose Persona-signed "Held peer message" notice was
// seen at send time. It is the evidence that the pane-less read-only held card (#25972) exists, so the session row
// advertises the card-settling capability the clients' answer gates require (the card's only action is hand-back;
// Deliver/Deny stay on the computer).
func (l *heldSendLog) hasConfirmed(id string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.sent[id] {
		h := &l.sent[id][i]
		if now.Sub(h.at) <= heldSendKeep && h.held {
			return true
		}
	}
	return false
}

// reconcile prunes stale records for one session before a projection or the session list uses the log (#26490).
//
// take reports whether a record's message is already taken in the transcript (the caller binds peerSeen to the
// record's offset and needle); a nil take predicate skips transcript evidence. episode carries the current Claude
// process status. Only the newest live record is the projected card, so the episode latch arms/drops exactly that
// occurrence; older records keep their own state and are evaluated when they become newest. Filesystem evidence is
// evaluated outside the log lock; drops are matched by record identity so a concurrent add cannot shift indices.
func (l *heldSendLog) reconcile(id string, now time.Time, take func(heldSend) bool, episode heldEpisode) {
	l.mu.Lock()
	snapshot := slices.Clone(l.sent[id])
	l.mu.Unlock()
	if len(snapshot) == 0 {
		return
	}
	type liveRec struct {
		idx int
		h   heldSend
	}
	var live []liveRec
	bestSnap := -1
	for i, h := range snapshot {
		if now.Sub(h.at) > heldSendKeep {
			continue
		}
		live = append(live, liveRec{i, h})
		if bestSnap < 0 || h.at.After(snapshot[bestSnap].at) {
			bestSnap = i
		}
	}
	if len(live) == 0 {
		// Every record in the snapshot is past the keep window. Prune the CURRENT slice under the lock instead of
		// replacing it with nil: a concurrent add() may have appended a fresh record after the snapshot was taken
		// (list rebuilds and sends run on separate goroutines), and an unconditional clear would delete it and its
		// card/capability around the 24h expiry (#26506 ARK P2).
		l.mu.Lock()
		l.sent[id] = slices.DeleteFunc(l.sent[id], func(h heldSend) bool { return now.Sub(h.at) > heldSendKeep })
		l.mu.Unlock()
		return
	}
	taken := map[string]bool{}
	if take != nil {
		for _, c := range live {
			if take(c.h) {
				taken[heldRecordKey(c.h)] = true
			}
		}
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	current := l.sent[id]
	if len(taken) > 0 {
		next := make([]heldSend, 0, len(current))
		for _, h := range current {
			if taken[heldRecordKey(h)] {
				continue
			}
			next = append(next, h)
		}
		l.sent[id] = next
		current = next
	}
	best := -1
	for i := range current {
		if now.Sub(current[i].at) <= heldSendKeep && (best < 0 || current[i].at.After(current[best].at)) {
			best = i
		}
	}
	if best < 0 {
		return
	}
	switch {
	case episode.Waiting:
		current[best].armed = true
	case current[best].armed && episode.Terminal:
		// The Held-message dialog this record's card represents has ended (Deliver started a turn, or Deny/expire
		// closed the modal): the stale occurrence must not be projected on a later unrelated block.
		l.sent[id] = append(append([]heldSend{}, current[:best]...), current[best+1:]...)
	}
}

// heldRecordKey identifies a record across the lock boundary (send text + send time are the occurrence identity
// cardRev also uses).
func heldRecordKey(h heldSend) string {
	return h.at.UTC().Format(time.RFC3339Nano) + "\x00" + h.send.Text
}

// on is the kept message to session id that the held-message dialog at the bottom of plain shows: the newest whose
// first words (peerNeedle) are in the dialog's message rows, white space aside. ok false when the screen shows no such
// dialog, or no kept message is certainly the one shown.
func (l *heldSendLog) on(id, plain string) (dialogwire.HeldSend, bool) {
	l.mu.Lock()
	kept := slices.Clone(l.sent[id])
	l.mu.Unlock()
	if len(kept) == 0 {
		return dialogwire.HeldSend{}, false
	}
	d := screen.ParseDialog(plain)
	if d == nil || d.Held == nil {
		return dialogwire.HeldSend{}, false
	}
	shown := strings.Join(strings.Fields(d.Detail), "")
	for i := len(kept) - 1; i >= 0; i-- {
		needle := strings.Join(strings.Fields(peerNeedle(kept[i].send.Text)), "")
		if needle != "" && strings.Contains(shown, needle) && time.Since(kept[i].at) <= heldSendKeep {
			return kept[i].send, true
		}
	}
	return dialogwire.HeldSend{}, false
}
