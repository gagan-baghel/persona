package larkxdm

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// A start a visitor's tree makes (a conversation, an Agent, a scheduled run, a child of any of them) runs under the
// session id the hub gives it, kept in a book of its own as that visitor's before its computer is asked; a start that
// cannot be kept so is not made (KeepStart), and one a node answers under another id is kept under that one too, or
// stopped, unless that id names a session the hub knows, when the start is refused with nothing kept (KeepAnswer).
// The book keeps each id for good: an id the hub gives names no other session, so nothing is guessed of the sessions a
// computer lists, and none of the owner's is ever read as a visitor's.

const startsKey = "assistant.larkx_dm_visitor_starts"

type visitorStarts struct {
	mu      sync.Mutex
	loaded  bool
	book    map[string]string // the root of the visitor's tree, by session id
	given   map[string]time.Time
	owners  map[int]ownerStart   // the owner's starts sent and not answered yet
	next    int                  // the last of owners' keys
	stopped map[string]time.Time // the sessions stopped as a visitor's start's answer while an owner's start was under way
}

// ownerStart is an owner's start sent to machine at at: one the hub sends for an app (hub), else the manager's own;
// lost, one whose answer was lost: under way until ownerStartingFor, as it may be.
type ownerStart struct {
	machine   string
	at        time.Time
	hub, lost bool
}

// ownerLost is what an owner's start whose answer was lost answers (KeepStart's func): it stays under way.
const ownerLost = "\x00lost"

// givenFor is how long the id the hub gives a start (anyone's), or one any start is answered under, names that start:
// until its own records hold it. ownerStartingFor is how long an owner's start whose answer is never heard of is taken
// for one under way: the longest a start waits for its computer.
const givenFor, ownerStartingFor = 30 * time.Minute, 10 * time.Minute

// give notes id as given to a start now; gave says whether it was, within givenFor.
func (b *visitorStarts) give(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	if b.given == nil {
		b.given = map[string]time.Time{}
	}
	maps.DeleteFunc(b.given, func(_ string, at time.Time) bool { return now.Sub(at) > givenFor })
	b.given[id] = now
}

func (b *visitorStarts) gave(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	at, ok := b.given[id]
	return ok && time.Since(at) <= givenFor
}

// ownerStarting notes an owner's start sent to machine now (hub: by the hub for an app), and answers its key.
func (b *visitorStarts) ownerStarting(machine string, hub bool) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	if b.owners == nil {
		b.owners = map[int]ownerStart{}
	}
	maps.DeleteFunc(b.owners, func(_ int, o ownerStart) bool { return now.Sub(o.at) > ownerStartingFor })
	b.next++
	b.owners[b.next] = ownerStart{machine: machine, at: now, hub: hub}
	return b.next
}

// ownerAnswered is the owner's start key (0: the oldest of those the hub sent to machine; one not under way: none)
// answered under session id ("" none): it is no longer under way, and id names it (give); ownerLost: its answer was
// lost, so it stays (and "" leaves it). It says whether id was stopped as a visitor's start's answer meanwhile.
func (b *visitorStarts) ownerAnswered(key int, machine, id string) bool {
	b.mu.Lock()
	if o, ok := b.owners[key]; id == ownerLost || ok && id == "" && o.lost {
		if ok {
			o.lost = true
			b.owners[key] = o
		}
		b.mu.Unlock()
		return false
	}
	if key == 0 { // the hub's: the oldest it sent to machine
		var oldest time.Time
		for k, o := range b.owners {
			if o.hub && o.machine == machine && (oldest.IsZero() || o.at.Before(oldest)) {
				key, oldest = k, o.at
			}
		}
	}
	delete(b.owners, key)
	stopped := id != "" && !b.stopped[id].IsZero() && time.Since(b.stopped[id]) <= givenFor
	b.mu.Unlock()
	if id != "" {
		b.give(id)
	}
	return stopped
}

// ownerUnderWay says whether an owner's start sent to machine has not answered yet.
func (b *visitorStarts) ownerUnderWay(machine string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.ContainsFunc(slices.Collect(maps.Values(b.owners)), func(o ownerStart) bool {
		return o.machine == machine && time.Since(o.at) <= ownerStartingFor
	})
}

// wasStopped notes session as stopped now, a visitor's start's answer that could not be told from an owner's start's.
func (b *visitorStarts) wasStopped(session string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	if b.stopped == nil {
		b.stopped = map[string]time.Time{}
	}
	maps.DeleteFunc(b.stopped, func(_ string, at time.Time) bool { return now.Sub(at) > givenFor })
	b.stopped[session] = now
}

// KeepStart readies p, the request of method starting a session on machine (session.start; assistant.send of a new
// conversation), when root's tree makes it ("" none): it names the id the hub gives the session (session_id,
// new_session_id), kept as root's before the computer is asked, and answers the root it is kept under ("" none: no
// visitor's start). Only a start that runs under that id is made: Claude Code in a terminal or a headless
// conversation, on a node that says it takes the id (runs: the agent launcher runs on machine, the machine's engine,
// and whether the launch picks its own id there: Claude's desktop app, an external or a runtime's launcher, a node
// from before nodeproto.StartSessionID), never in a runtime engine. Another, or one whose record cannot be saved, is
// refused with nothing started. A resume makes no session, and a guest's start is held by the guest's own record.
//
// While whose tree it is cannot be told (root Unsure: the books cannot be read), a start that comes from somewhere
// (from: its to-do's origin, or the session that started it, machine/session) is kept as come from there, and
// VisitorOf walks on to it once the books read; one from nowhere waits, refused with nothing started, as does one that
// would not run under the id it is given: an owner's too, until the books read again.
//
// A visitor's start also takes what the hub knows of machine's sessions before it is sent (before: listed, noted,
// recorded), for its answer (KeepAnswer); while what its computer lists there, or its to-dos, cannot be read it is not
// sent. The id any start is given is noted too, so no visitor's start answered under another start's id is kept as theirs;
// and an owner's start (root "") is noted as under way on machine until it answers, under the id it answers (the func
// answered: KeepAnswer), or until the func is answered "" (its call returned: a start not sent, or answered).
func (s *Service) KeepStart(ctx context.Context, root, from, machine, method string, p map[string]any,
	runs func(ctx context.Context, machine, launcher string) (agent, engine string, ownID bool),
	before func(ctx context.Context, machine string) (func(id string) (bool, error), error)) (string, func(string) (bool, error), error) {
	key := map[bool]string{true: "new_session_id", false: "session_id"}[method == assistantwire.DeviceAssistantSend]
	if id, _ := p[key].(string); id != "" {
		s.starts.give(id)
	}
	if resume, _ := p["resume_session_id"].(string); resume != "" || p["guest"] != nil {
		return "", nil, nil
	} else if root == "" { // the owner's: under way on machine until it answers (KeepAnswer), or is not sent ("")
		k := s.starts.ownerStarting(machine, false)
		return "", func(id string) (bool, error) { return s.starts.ownerAnswered(k, machine, id), nil }, nil
	} else if p == nil || root == Unsure && from == "" {
		return "", nil, refused("whose conversation this start is for cannot be told yet (what says so cannot be read); nothing was started, try again shortly")
	}
	launcher, _ := p["launcher"].(string)
	kind, _ := p["agent_type"].(string)
	agent, engine, ownID := runs(ctx, machine, launcher)
	if host, _ := p["host"].(string); method != assistantwire.DeviceAssistantSend && proto.RuntimeEngine(cmp.Or(host, engine)) {
		launcher, ownID = cmp.Or(host, engine), true
	}
	if kind = cmp.Or(kind, agent, launcher, "claude"); (kind != "claude" || ownID) && root == Unsure {
		return "", nil, refused("whose conversation this start is for cannot be told yet (what says so cannot be read), and %s "+
			"picks its own session id, so it could not be kept before it starts; nothing was started, try again shortly", cmp.Or(launcher, kind))
	} else if kind != "claude" || ownID {
		return "", nil, refused("a visitor's conversations and Agents start only where they run under the session id the hub gives "+
			"them (Claude Code in a terminal, or a conversation, on a computer whose Persona takes it); %s picks its own, so "+
			"nothing was started", cmp.Or(launcher, kind))
	}
	known, err := before(ctx, machine)
	if err != nil {
		return "", nil, refused("what the hub knows of the sessions on %s cannot be read (%v), so a session a visitor's start makes "+
			"there could not be told from one already there; nothing was started, try again shortly", machine, err)
	}
	id, _ := p[key].(string)
	if id == "" {
		id = s.nextSessionID()
		p[key] = id
	}
	if root == Unsure {
		root = startedFrom + from
	}
	if err := s.keepStart(ctx, root, id); err != nil {
		return "", nil, refused("a visitor's start is kept as theirs before it is made, and it could not be (%v); nothing was started", err)
	}
	return root, known, nil
}

// KeepAnswer is res and err, the answer to a start kept under root (KeepStart; "" none), once a session it names under
// another id than the one p gave it is kept as root's too, before the start's caller hears of it: a runtime that picks
// its own id answers so, and the session the start made is the visitor's whatever its id, also when its computer
// listed it, or the hub noted it, while the start was under way. That holds only for an id the hub did not know before
// the start was sent (known, KeepStart's before: a conversation's origin, a session the computer listed, main, the
// background supervisor, a meeting's room, an Agent's to-do or custody record; else these books: a full session, a
// kept start; or another start's id, given or answered): one it knew is someone else's, so the start is refused with
// nothing kept, nothing stopped and no answer (nil) for its caller to read an id from. One no record it read knows,
// while another cannot be read (known's error, or these books') or an owner's start on that computer has not answered
// yet (so it may be that one's), was not on its computer before the start: it is stopped, nothing kept, and the start
// refused; so is one that cannot be kept.
//
// The answer to an owner's start (root "", known its KeepStart's) names that start from then on: its id is noted as
// given, and the start is no longer under way. One answered under a session larkx's books keep for a visitor, or one
// stopped as a visitor's start's answer while it was under way, is refused (nil): nothing of it is the owner's, start it
// again. One whose answer was lost stays under way until ownerStartingFor: it may be under way still.
func (s *Service) KeepAnswer(ctx context.Context, root, machine, method string, params any, res json.RawMessage, err error,
	known func(id string) (bool, error)) (json.RawMessage, error) {
	p, _ := params.(map[string]any)
	var a struct {
		ID      string `json:"session_id"`
		Session struct {
			ID string `json:"session_id"`
		} `json:"session"`
	}
	given, _ := p[map[bool]string{true: "new_session_id", false: "session_id"}[method == assistantwire.DeviceAssistantSend]].(string)
	if re := (*rpc.Error)(nil); root == "" && known != nil && err != nil && (!errors.As(err, &re) || re.Code == proto.CodeStartOutcomeUnknown ||
		re.Message == rpc.ErrClosed.Error()) { // its answer lost (as agent_start tells: startResultUnknown)
		_, _ = known(ownerLost)
		return res, err
	} else if root == "" && known == nil {
		return res, err
	} else if root == "" {
		if err != nil || json.Unmarshal(res, &a) != nil {
			a.ID, a.Session.ID = "", ""
		}
		id := cmp.Or(a.Session.ID, a.ID)
		stopped, _ := known(id) // answered: no longer under way, and id names it
		if kept, _ := s.VisitorKept(ctx, id); id != "" && (stopped || kept != "") {
			s.host.Logf("larkx dm: an owner's start was answered as %s on %s, a visitor's start's (stopped: %v); refused", id, machine, stopped)
			return nil, refused("this start was answered under the session of a visitor's start on the same computer (%s), which "+
				"was %s; nothing of it is yours: start it again", id, map[bool]string{true: "stopped", false: "kept as theirs"}[stopped])
		}
		return res, err
	}
	if err != nil || json.Unmarshal(res, &a) != nil || cmp.Or(a.Session.ID, a.ID, given) == given {
		return res, err
	}
	id := cmp.Or(a.Session.ID, a.ID)
	kept, unread := s.VisitorKept(ctx, id)
	knew := known == nil
	if !knew {
		k, err := known(id)
		knew, unread = k, errors.Join(unread, err)
	}
	if knew || kept != "" || s.starts.gave(id) {
		s.host.Logf("larkx dm: a visitor's start (%s) was answered as %s on %s, a session the hub knows; refused, nothing kept", root, id, machine)
		return nil, refused("a visitor's start was answered under another session id than the one it was given, which names a " +
			"session already known; nothing was kept as theirs or stopped")
	}
	if err = unread; err == nil && s.starts.ownerUnderWay(machine) {
		err = errors.New("an owner's start there had not answered yet")
	} else if err == nil {
		err = s.keepStart(ctx, root, id)
	}
	if err != nil {
		s.starts.wasStopped(id) // an owner's start answered under it later is refused
		if wh, ok := s.host.(WorkspaceHost); !ok || !wh.StopGuestSession(ctx, machine, id) {
			s.host.Logf("larkx dm: a visitor's start answered as %s on %s, which could not be told of or kept, or stopped: %v", id, machine, err)
		}
		return nil, refused("a visitor's start was answered under another session id than the one it was given, which could not be told of "+
			"or kept as theirs (%v); it was not on its computer before the start, which was asked to stop it", err)
	}
	return res, nil
}

// OwnerStarting notes p, a start the hub is about to send for an app (its params asked of this manager; a resume
// makes no session), as an owner's start under way on its machine until the hub reports its end (OwnerStartEnded), or
// for ownerStartingFor when it does not (a background start's), as KeepStart notes the manager's own.
func (s *Service) OwnerStarting(p assistantwire.AgentStartParams) {
	if resume, _ := p.Params["resume_session_id"].(string); resume == "" && (p.Plan == nil || p.Plan.ResumeSessionID == "") {
		s.starts.ownerStarting(p.MachineID, true)
	}
}

// OwnerStartEnded is the hub's report of a start it sent for an app (a resume's: no session made): the oldest of those
// under way on its machine is no more, and the session it answered under names it (KeepAnswer).
func (s *Service) OwnerStartEnded(r assistantwire.StartEnded) {
	if r.SessionID != "" {
		return
	}
	id := ""
	if r.Result != nil {
		id = string(r.Result.SessionID)
	}
	s.ownerAnswered(0, r.MachineID, id)
}

// OwnerLinked is the hub's link of a session an app's start made for a to-do (Started; else one it resumed): it names
// that start (KeepAnswer).
func (s *Service) OwnerLinked(p assistantwire.TodoLinkParams) {
	if p.Started && p.SessionID != "" {
		s.ownerAnswered(-1, p.MachineID, p.SessionID)
	}
}

// ownerAnswered is visitorStarts.ownerAnswered of a start the hub sent (key 0: the oldest on machine; -1: none of those
// under way), logged when it names a session a visitor's start's answer was stopped as: the app shows that one.
func (s *Service) ownerAnswered(key int, machine, id string) {
	if stopped := s.starts.ownerAnswered(key, machine, id); stopped && s.host != nil {
		s.host.Logf("larkx dm: an app's start was answered as %s on %s, a visitor's start's answer stopped as theirs; start it again", id, machine)
	}
}

// AdoptsOnlyByID says whether a start whose answer was lost is found on its computer only under expectID, the id the
// hub gave it (session_adopt.go): a visitor's start (kept as theirs before it is sent), or one while larkx's books
// cannot be read. No other session is guessed to be such a start's: one the owner started by hand in the same folder
// would be taken for the visitor's.
func (s *Service) AdoptsOnlyByID(ctx context.Context, expectID string) bool {
	kept, err := s.VisitorKept(ctx, expectID)
	return expectID != "" && (kept != "" || err != nil)
}

// StartRequest is params as KeepStart reads them: a map as it is; when start (a call starting a session: session.start,
// assistant.send) a typed request read as its node reads it, so that it says what it starts for as a map does (nil: one
// that cannot be read).
func (*Service) StartRequest(params any, start bool) map[string]any {
	p, ok := params.(map[string]any)
	if ok || !start || params == nil {
		return p
	}
	raw, err := json.Marshal(params)
	if err == nil {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber() // as sent: a number keeps its digits
		err = d.Decode(&p)
	}
	return map[bool]map[string]any{true: p}[err == nil]
}

// refused is a start this book does not let be made: the request's fault, not its launcher's (startfailure counts a
// bad_request as the one attempt's).
func refused(format string, a ...any) error {
	return &rpc.Error{Code: "bad_request", Message: fmt.Sprintf(format, a...)}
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
