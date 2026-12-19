package lark

import (
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/botcard"
)

// Forwarding with a note in Feishu's forward dialog arrives as two events: the merged forward, then, some 300 to 700 ms
// later, a text whose parent is the forward (#27554). The forward waits for that note (the timing "forward_note_wait"),
// and the two go in as one message: the note, with the forwarded history (botSendIn).

// forwardNote is a private merged forward waiting for the note sent with it. Its fields are under the book's mutex.
type forwardNote struct {
	until   time.Time
	settled chan struct{} // closed once there is nothing more to wait for
	over    bool          // settled is closed
	note    string        // the message that is its note, "" for none
}

func (f *forwardNote) settle(note string) {
	if !f.over {
		f.over, f.note = true, note
		close(f.settled)
	}
}

// canBeForwardNote: a reply in words that is not a bot command.
func canBeForwardNote(ev botcard.MessageEvent) bool {
	msg := ev.Message
	if msg.ParentID == "" || (msg.MessageType != "text" && msg.MessageType != "post") {
		return false
	}
	text := botcard.ParseContent(msg.MessageType, msg.Content, msg.Mentions).Text
	_, _, isCommand := parseBotCommand(text)
	return text != "" && !isCommand
}

// trackForwardNote looks at a private message as it is taken, since its turn comes only after the forward's: the note
// of a waiting forward ends the wait, and so does any other message. The note is the next message in the chat, so
// another one means that none is coming, and it is not held up by the forward.
func (s core) trackForwardNote(ev botcard.MessageEvent, since time.Time) {
	msg := ev.Message
	isNote := canBeForwardNote(ev)
	wait := s.timing("forward_note_wait")
	b := s.fbot()
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, f := range b.forwardNotes {
		if isNote && id == msg.ParentID && since.Before(f.until) {
			f.settle(msg.MessageID)
		} else {
			f.settle("")
		}
	}
	if msg.MessageType == "merge_forward" {
		if b.forwardNotes == nil {
			b.forwardNotes = map[string]*forwardNote{}
		}
		b.forwardNotes[msg.MessageID] = &forwardNote{until: since.Add(wait), settled: make(chan struct{})}
	}
}

// releaseForwards ends the wait of the forwards without a note: a menu press came.
func (s core) releaseForwards() {
	b := s.fbot()
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, f := range b.forwardNotes {
		f.settle("")
	}
}

// forwardAlone waits for the note of forward id and says whether the forward is answered on its own. It is not when its
// note carries it, when it was recalled, or when the assistant is stopping: the connection to the hub is gone by then,
// so it stays in the chat's state for the next start (resumeForwards).
func (s core) forwardAlone(id string) bool {
	b := s.fbot()
	b.mu.Lock()
	f := b.forwardNotes[id]
	_, carried := b.carried[id] // its note was delivered first
	var left time.Duration
	if f != nil {
		left = f.until.Sub(b.clock())
	}
	b.mu.Unlock()
	stop := s.runBaseCtx()
	if f != nil && !carried && left > 0 {
		timer := time.NewTimer(left)
		defer timer.Stop()
		select {
		case <-f.settled:
		case <-timer.C:
		case <-stop.Done():
		}
	}
	if s.botRecalled(id) {
		s.finishForward(id)
		s.logf("bots: a message recalled before it went in: not sent")
		return false
	}
	if stop.Err() != nil {
		s.logf("bots: a forward was still waiting for its note at the end: kept for the next start")
		return false
	}
	note := s.finishForward(id)
	switch {
	case carried:
		s.logf("bots: a forward went with the note that came before it")
		return false
	case note != "" && !s.botRecalled(note): // a note recalled already carries nothing
		s.markCarried(id)
		s.logf("bots: a forward goes with the note that replies to it")
		return false
	}
	return true
}

// finishForward forgets that forward id waits, also in the chat's state, and returns its note ("" for none).
func (s core) finishForward(id string) string {
	b := s.fbot()
	b.mu.Lock()
	defer b.mu.Unlock()
	note := ""
	if f := b.forwardNotes[id]; f != nil {
		note = f.note
		delete(b.forwardNotes, id)
	}
	if i := slices.IndexFunc(b.st.Forwards, func(ev botcard.MessageEvent) bool { return ev.Message.MessageID == id }); i >= 0 {
		b.st.Forwards = slices.Delete(b.st.Forwards, i, i+1)
		s.saveBotStateLocked()
	}
	return note
}

// markCarried remembers for feishuRecalledKeep that a note goes in with the history of forward id.
func (s core) markCarried(id string) {
	b := s.fbot()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.carried = rememberFor(b.carried, id, b.clock(), feishuRecalledKeep)
}

// forwardCarried says whether a note goes in with the history of forward id.
func (s core) forwardCarried(id string) bool {
	b := s.fbot()
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.carried[id]
	return ok
}

// resumeForwards takes up, once, the forwards that were waiting for their note when the assistant last stopped. They
// were claimed, so neither the hub nor Feishu hands them over again. Each waits for its note afresh: the hub keeps
// trying to hand over a note that came while the assistant was away.
func (s core) resumeForwards(st FeishuStatus) {
	if !st.Enabled || s.runBaseCtx().Err() != nil {
		return
	}
	b := s.fbot()
	b.mu.Lock()
	left := b.leftForwards
	b.leftForwards = nil
	b.mu.Unlock()
	for _, ev := range left {
		turn := s.takeFeishuTurn()
		s.trackForwardNote(ev, turn.since)
		s.handleInTurn(turn, func() { s.feishuMessage(ev, st, "") })
	}
}

// forwardNoteText is the text of a forward's note. Feishu can wrap it in paragraphs; the original text is kept if
// anything sits outside the wrappers.
func forwardNoteText(text string) string {
	var paragraphs []string
	rest := strings.TrimSpace(text)
	for strings.HasPrefix(rest, "<p>") {
		paragraph, tail, ok := strings.Cut(rest[len("<p>"):], "</p>")
		if !ok || strings.Contains(paragraph, "<p>") {
			return text
		}
		paragraphs = append(paragraphs, paragraph)
		rest = strings.TrimSpace(tail)
	}
	if len(paragraphs) == 0 || rest != "" {
		return text
	}
	return strings.TrimSpace(strings.Join(paragraphs, "\n"))
}
