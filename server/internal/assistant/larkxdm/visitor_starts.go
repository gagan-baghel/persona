package larkxdm

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// A start a visitor's tree makes (a conversation, an Agent, a scheduled run, a child of any of them) runs under the
// session id the hub gives it, kept in a book of its own as that visitor's before its computer is asked; a start that
// cannot be kept so is not made (KeepStart). The book keeps each id for good: an id the hub gives names no other
// session, so nothing is guessed of the sessions a computer lists, and none of the owner's is ever read as a visitor's.

const startsKey = "assistant.larkx_dm_visitor_starts"

type visitorStarts struct {
	mu     sync.Mutex
	loaded bool
	book   map[string]string // the root of the visitor's tree, by session id
}

// KeepStart readies p, the request of method starting a session on machine (session.start; assistant.send of a new
// conversation), when root's tree makes it ("" none): it names the id the hub gives the session (session_id,
// new_session_id), kept as root's before the computer is asked. It refuses the start when its runtime picks its own id
// (Claude alone takes the one it is given; agent is the agent a launcher on machine runs) or when the book cannot be
// saved. Nothing a computer answers is kept: a session it names under another id is not one the hub gave. A resume
// makes no session, and a guest's start is held by the guest's own record.
//
// While whose tree it is cannot be told (root Unsure: the books cannot be read), a start for a to-do whose origin is
// from (a conversation, or a task leader's Agent) goes on as the owner's would: a Claude one is kept as come from there
// (VisitorOf walks on to it once the books read), another is told by its to-do and custody as before. One for no
// to-do waits: it is refused, nothing started.
func (s *Service) KeepStart(ctx context.Context, root, from, machine, method string, p map[string]any,
	agent func(ctx context.Context, machine, launcher string) string) error {
	if resume, _ := p["resume_session_id"].(string); root == "" || resume != "" || p["guest"] != nil {
		return nil
	} else if p == nil || root == Unsure && from == "" {
		return errors.New("whose conversation this start is for cannot be told yet (what says so cannot be read); nothing was started, try again shortly")
	}
	launcher, _ := p["launcher"].(string)
	kind, _ := p["agent_type"].(string)
	if kind = cmp.Or(kind, agent(ctx, machine, launcher), launcher, "claude"); kind != "claude" && root == Unsure {
		return nil
	} else if kind != "claude" {
		return fmt.Errorf("a visitor's conversations and Agents start on Claude alone, which takes the session id the hub gives it; %s "+
			"picks its own, so nothing was started", cmp.Or(launcher, kind))
	}
	key := map[bool]string{true: "new_session_id", false: "session_id"}[method == assistantwire.DeviceAssistantSend]
	id, _ := p[key].(string)
	if id == "" {
		id = s.host.NewSessionID()
		p[key] = id
	}
	if root == Unsure {
		root = startedFrom + from
	}
	if err := s.keepStart(ctx, root, id); err != nil {
		return fmt.Errorf("a visitor's start is kept as theirs before it is made, and it could not be (%w); nothing was started", err)
	}
	return nil
}

// startedFrom marks a kept start whose tree could not be told when it was made: the rest is the session it came from.
const startedFrom = "from:"

// VisitorKept is the root of the visitor's tree session is as larkx's books keep it (a full session: itself; one a
// visitor's start made: its root; one made while that could not be told: startedFrom and where it came from; "" none),
// or why they cannot be read.
func (s *Service) VisitorKept(ctx context.Context, session string) (string, error) {
	if full, err := s.FullSession(ctx, session); err != nil || full {
		return map[bool]string{true: session}[full && err == nil], err
	} else if s.host == nil || s.host.Store() == nil { // no store, no book: nothing was kept (no visitor's start is made)
		return "", nil
	}
	b := &s.starts
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.load(ctx, s.host); err != nil {
		return "", err
	}
	return b.book[session], nil
}

// keepStart keeps session as root's for good; what is saved is what holds.
func (s *Service) keepStart(ctx context.Context, root, session string) error {
	b := &s.starts
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.load(ctx, s.host); err != nil || b.book[session] == root {
		return err
	}
	b.book[session] = root
	err := s.host.Store().PutSetting(context.WithoutCancel(ctx), startsKey, b.book)
	if err != nil {
		b.loaded = false // read again
	}
	return err
}

// load reads the book once; b.mu is held. A failed read is tried again on the next.
func (b *visitorStarts) load(ctx context.Context, h Host) error {
	if b.loaded {
		return nil
	}
	if h == nil || h.Store() == nil {
		return errors.New("a visitor's starts are kept in the manager store, and there is none")
	}
	book := map[string]string{}
	if _, err := h.Store().Setting(ctx, startsKey, &book); err != nil {
		return err
	}
	if book == nil {
		book = map[string]string{}
	}
	b.book, b.loaded = book, true
	return nil
}
