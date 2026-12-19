package availability

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// Availability metrics (#4924, docs/assistant/assistant.md "Availability metrics"; step M1 of
// docs/design/proposals/main-chat-availability.md): how long the owner waits for an assistant conversation's reply,
// what its rounds are spent on, how long system messages wait in its queue, and who answers the cards. Everything is
// a work event (session_work_events, kept 30 days like the others): one per answered owner message, per round, per
// delivered queued message and per ended card. Nothing here calls a model or reads a transcript. What supervision
// costs per accepted task, by the supervisor's model and effort, is read with them (availability_supervision.go).
//
// GET /api/v1/assistant/availability reads them. It is a route of its own, not part of #4601's north-star read
// (northstar/north_star.go): that one reads a single day from the database alone, this one a window of days plus the
// queues and the acceptance book as the running manager has them. Its top-level fields do not collide with the north
// star's.
const (
	// ReplyWaitEvent: the owner's message to an assistant conversation got its first reply text. Detail: state (what the
	// conversation was doing when the message came, the wait* constants), wait (seconds), main, open_tasks (the open
	// tasks when the message came; absent when not known); unanswered when no text came within ReplyWaitMax (wait is
	// then that bound); by "turn_end" when a turn's end stood in for a text the session list never showed changing.
	ReplyWaitEvent = "reply_wait"
	// RoundEvent: an assistant conversation's round ended. Detail: source (who started it, the round* constants and
	// the message sources), seconds, main; stopped when it ended without a turn's end (interrupted, its process gone);
	// model, effort and output_tokens (the conversation's output so far in all) as its node listed them at the end,
	// each absent when not known (RoundRan, availability_supervision.go).
	RoundEvent = "round"
	// QueueWaitEvent: a queued system message was delivered. Detail: kind (as RoundEvent's source), wait (seconds since
	// it was first queued), depth (the queue's length with it when it was added), main.
	QueueWaitEvent = "queue_wait"
	// askOutcomeEvent: an agent's or the assistant's card ended. Detail: interaction (its id; not "id", which the
	// delegate's marks of a card are read back by), kind (the card's, "ask_user" for the
	// assistant's own question), by (AskByOwner, askByAssistant or AskByRemembered), status, after (seconds); expired
	// when the card ended because nobody answered it in time.
	askOutcomeEvent = "ask_outcome"
)

// What started a round, besides the message sources (proto.SourceSupervision, SourceFollowup, SourcePatrol,
// SourceConversation) and roundNotice (owner_preempt.go; here also a late ask_user answer and a spawned
// conversation's report).
const (
	RoundOwner = "owner"
	// RoundOther: the manager neither sent nor saw the input: a new conversation's first message, a background task
	// reporting back, a round under way when the manager started.
	RoundOther = "other"
)

// What the conversation was doing when the owner's message came.
const (
	WaitIdle       = "idle"
	waitOwnerRound = "owner_round"
	WaitBackground = "background_round"
	// waitUnknownRound: working on a round the manager did not see start (it restarted meanwhile).
	waitUnknownRound = "unknown_round"
)

// Who ended a card, as recorded; the read says which of the assistant's it was (the askWho* constants).
const (
	AskByOwner      = "owner"
	askByAssistant  = "assistant"
	AskByRemembered = "remembered" // an "Always allow in this session" kept earlier
)

// Variables for the tests.
var (
	// AvailInputFor: a noted input starts the conversation's next round when that starts within this long (resuming a
	// stopped conversation takes a while). An owner message to an idle conversation that started no turn in this
	// long was not delivered (a refused send) and is no wait.
	AvailInputFor = 5 * time.Minute
	// AvailQueuedGrace: an input noted during a round that did not take it starts the next round within this long of
	// the round's end; later, it was taken into the round it came in.
	AvailQueuedGrace = 15 * time.Second
	// ReplyWaitMax: an owner message with no reply text this long after it is recorded unanswered.
	ReplyWaitMax = 30 * time.Minute
)

const (
	// availSentKeep: how long an owner message's client_msg_id is remembered, to tell its replay.
	availSentKeep = time.Hour
	// availReplayFor: a replayed message's session.user_spoke and its assistant.send_params come within this long of
	// each other, in either order.
	availReplayFor = 5 * time.Second
	// availMarkBefore: how long before the read's window the marks of whose answer a card's was (delegate_start,
	// standing_authorized) are still read: the card may have been taken up before the window began.
	availMarkBefore = 48 * time.Hour
)

type availInput struct {
	source string
	until  time.Time
}

type availWait struct {
	at    time.Time
	state string
	// tasks: the open tasks when the message came; -1 when the to-dos are not loaded.
	tasks int
	// began: a turn was seen starting after the message. queued: its node showed the message waiting behind the
	// running turn. Text counts as the reply only after one of them: until then it is the running round's own.
	began, queued bool
	// ended: the round the message came in ended with neither seen. Unless a turn starts at once, the message was
	// taken into that round and its end stands in for the reply.
	ended time.Time
	// fresh: the owner's latest message opened it: that message turning out a replay takes it back.
	fresh bool
}

// waitBook is what the metrics need between two events, in memory: a restart loses the waits under way. The rounds
// are the root's book beside it (the root's availability_wire.go).
type waitBook struct {
	mu     sync.Mutex
	known  map[[2]string]bool       // the conversations an input was noted for: assistant conversations
	inputs map[[2]string]availInput // the input a conversation's next round starts with
	waits  map[[2]string]availWait  // the owner's earliest message still without a reply
	// sent: the client_msg_id of the owner's messages of the last availSentKeep; replayed: the conversations a
	// replay was seen for whose session.user_spoke has not come yet.
	sent     map[string]time.Time
	replayed map[[2]string]time.Time
	// waiting is len(waits): the session lists are not looked at while nobody waits.
	waiting atomic.Int32
}

func (b *waitBook) init() {
	if b.known == nil {
		b.known, b.inputs = map[[2]string]bool{}, map[[2]string]availInput{}
		b.waits = map[[2]string]availWait{}
		b.sent, b.replayed = map[string]time.Time{}, map[[2]string]time.Time{}
	}
}

// dropWait forgets k's wait; with b.mu held.
func (b *waitBook) dropWait(k [2]string) {
	delete(b.waits, k)
	b.waiting.Store(int32(len(b.waits)))
}

// AvailInput notes that an input from source goes to machine's assistant conversation now.
func (c *Component) AvailInput(machine, session, source string, now time.Time) {
	if machine == "" || session == "" || source == "" || source == proto.SourceMeeting {
		return // a meeting's batch is a side exchange, not a round (meeting_turns.go)
	}
	b := &c.book
	b.mu.Lock()
	defer b.mu.Unlock()
	b.init()
	k := [2]string{machine, session}
	b.known[k] = true
	b.inputs[k] = availInput{source: source, until: now.Add(AvailInputFor)}
}

// AvailStartedBy: machine's assistant conversation session was just started for source: by the manager itself (the
// background supervisor, supervise_background.go) or for the owner (RoundOwner, start.go launchAppConversation). Its
// first round is that source's, not RoundOther as a new conversation's is: the id is known only once the start
// answered, by when the round may already have been seen starting, or even ending.
func (c *Component) AvailStartedBy(machine, session, source string, now time.Time) {
	if machine == "" || session == "" || source == "" {
		return
	}
	b := &c.book
	b.mu.Lock()
	defer b.mu.Unlock()
	b.init()
	k := [2]string{machine, session}
	b.known[k] = true
	if c.host.RenameRound(machine, session, RoundOther, source) {
		return
	}
	b.inputs[k] = availInput{source: source, until: now.Add(AvailInputFor)}
}

// AvailOwnerSpoke: the owner's message for machine's assistant conversation was accepted. The earliest one without a
// reply is what the reply wait is measured from.
func (s *Component) AvailOwnerSpoke(r assistantwire.SessionRef, now time.Time) {
	if r.MachineID == "" || r.SessionID == "" {
		return
	}
	k := [2]string{r.MachineID, r.SessionID}
	c, listed := s.host.NodeSession(r.MachineID, r.SessionID)
	working := listed && c.Status == proto.StatusWorking
	tasks := s.host.OpenTasks()
	b := &s.book
	b.mu.Lock()
	b.init()
	if at, ok := b.replayed[k]; ok {
		delete(b.replayed, k)
		if now.Sub(at) < availReplayFor {
			b.mu.Unlock()
			return // a replay of a message already counted (availOwnerSent saw it first)
		}
	}
	if w, waits := b.waits[k]; waits {
		w.fresh = false
		b.waits[k] = w
	} else {
		// A round still in the book of a conversation its node lists as stopped never ended (interrupted, its
		// process gone): the conversation is idle.
		source, _, onRound := s.host.OpenRound(r.MachineID, r.SessionID)
		onRound = onRound && (!listed || working)
		state := WaitIdle
		switch {
		case onRound && source == RoundOwner:
			state = waitOwnerRound
		case onRound:
			state = WaitBackground
		case working:
			state = waitUnknownRound
		}
		b.waits[k] = availWait{at: now, state: state, tasks: tasks, fresh: true}
		b.waiting.Store(int32(len(b.waits)))
	}
	b.mu.Unlock()
	s.AvailInput(r.MachineID, r.SessionID, RoundOwner, now)
}

// AvailOwnerSent: the owner's message id (its client_msg_id) for machine's conversation is about to be sent
// (assistant.send_params). The hub says session.user_spoke before it knows a message for a replay of one it already
// delivered, so a second sight of an id takes back the wait that replay opened, or keeps it from opening.
func (c *Component) AvailOwnerSent(machine, session, id string, now time.Time) {
	if machine == "" || session == "" || id == "" {
		return
	}
	k := [2]string{machine, session}
	b := &c.book
	b.mu.Lock()
	defer b.mu.Unlock()
	b.init()
	at, seen := b.sent[id]
	if !seen || now.Sub(at) >= availSentKeep {
		if len(b.sent) >= 256 {
			for old, at := range b.sent {
				if now.Sub(at) >= availSentKeep {
					delete(b.sent, old)
				}
			}
		}
		b.sent[id] = now
		return
	}
	w, waits := b.waits[k]
	switch {
	case !waits:
		b.replayed[k] = now // its session.user_spoke is still on the way
	case now.Sub(w.at) < availReplayFor:
		b.takeBack(k)
	}
}

// AvailOwnerFailed: the owner's latest message for machine's conversation was not sent (the hub's
// session.assistant_sent, or the manager refused it): the wait and the round's input it opened are taken back. A
// wait an earlier message opened stays.
func (c *Component) AvailOwnerFailed(machine, session string) {
	k := [2]string{machine, session}
	b := &c.book
	b.mu.Lock()
	defer b.mu.Unlock()
	b.takeBack(k)
}

// takeBack undoes the owner's latest message to k when it opened the wait; with b.mu held.
func (b *waitBook) takeBack(k [2]string) {
	if w, ok := b.waits[k]; !ok || !w.fresh {
		return
	}
	b.dropWait(k)
	if in, ok := b.inputs[k]; ok && in.source == RoundOwner {
		delete(b.inputs, k)
	}
}

// availConversation: k (machine, session) is one of the assistant's conversations, as far as is known without
// asking its node.
func (c *Component) availConversation(k [2]string) bool {
	b := &c.book
	b.mu.Lock()
	known := b.known[k]
	b.mu.Unlock()
	if known {
		return true
	}
	return c.host.AssistantConversation(k[0], k[1])
}

// AvailTurnStarted: machine's session is seen working; newTurn: it was seen stopped before. An assistant
// conversation's round starts with the input noted for it.
func (c *Component) AvailTurnStarted(machine, session string, newTurn bool, now time.Time) {
	k := [2]string{machine, session}
	if !c.availConversation(k) {
		return
	}
	b := &c.book
	b.mu.Lock()
	defer b.mu.Unlock()
	b.init()
	in, noted := b.inputs[k]
	noted = noted && now.Before(in.until)
	if _, _, open := c.host.OpenRound(machine, session); open && !newTurn && !noted {
		// The same round seen again (a reconnect). With an input waiting to start a round it is a new one: the round
		// in the book stopped unseen (its node went away with it), and is dropped rather than carried on.
		return
	}
	source := RoundOther
	if noted {
		source = in.source
	}
	delete(b.inputs, k)
	c.host.StartRound(machine, session, source, now)
}

// closeRound ends k's round at now (availRoundEnds): who started it and when, false when none was under way. With
// b.mu held. An input noted while it ran starts the next round when that follows at once, however long ago it was
// noted.
func (c *Component) closeRound(b *waitBook, k [2]string, now time.Time) (source string, started time.Time, ok bool) {
	source, started, ok = c.host.CloseRound(k[0], k[1])
	if !ok {
		return source, started, false
	}
	if in, open := b.inputs[k]; open {
		in.until = now.Add(AvailQueuedGrace)
		b.inputs[k] = in
	}
	return source, started, true
}

// AvailTurnEnded: machine's session finished a turn: its round is recorded, and an owner message the round started
// after is answered by now, whether or not the list showed its text.
func (c *Component) AvailTurnEnded(ctx context.Context, machine, session string, now time.Time) {
	k := [2]string{machine, session}
	b := &c.book
	b.mu.Lock()
	b.init()
	source, started, ok := c.closeRound(b, k, now)
	if !ok {
		b.mu.Unlock()
		return
	}
	wait, waits := b.waits[k]
	answered := waits && !started.Before(wait.at)
	switch {
	case answered:
		b.dropWait(k)
	case waits && !wait.began: // began: this end is of the round before the one the message started, come late
		wait.ended = now // came during this round: answered by it, unless a turn starts at once (AvailSeen)
		b.waits[k] = wait
	}
	b.mu.Unlock()
	main := c.host.IsMain(ctx, session)
	c.host.WorkEvent(machine, session, RoundEvent, c.RoundRan(machine, session,
		map[string]any{"source": source, "seconds": now.Sub(started).Seconds(), "main": main}))
	if answered {
		c.replyWaited(machine, session, wait, now.Sub(wait.at), main, map[string]any{"by": "turn_end"})
	}
}

// AvailStopped: machine's session went from working to stopped without a turn's end (interrupted, its process gone):
// the round is over all the same, and its time was spent.
func (c *Component) AvailStopped(machine, session string, now time.Time) {
	k := [2]string{machine, session}
	b := &c.book
	b.mu.Lock()
	b.init()
	source, started, ok := c.closeRound(b, k, now)
	b.mu.Unlock()
	if !ok {
		return
	}
	c.host.WorkEvent(machine, session, RoundEvent, c.RoundRan(machine, session, map[string]any{"source": source,
		"seconds": now.Sub(started).Seconds(), "main": c.host.IsMain(context.Background(), session), "stopped": true}))
}

// replyWaited records wait as over after waited.
func (c *Component) replyWaited(machine, session string, wait availWait, waited time.Duration, main bool, more map[string]any) {
	detail := map[string]any{"state": wait.state, "wait": waited.Seconds(), "main": main}
	if wait.tasks >= 0 {
		detail["open_tasks"] = wait.tasks
	}
	for k, v := range more {
		detail[k] = v
	}
	c.host.WorkEvent(machine, session, ReplyWaitEvent, detail)
}

// What became of a wait at a look (availWait.look).
const (
	waitOn         = iota
	waitReplied    // the reply's text showed
	waitTaken      // taken into the round it came in, which ended
	waitUnanswered // no reply within ReplyWaitMax
	waitDropped    // never delivered: no wait
)

// look is what became of the wait as its conversation's node lists it now: status, text (changed is whether the last
// text differs from the list before) and what is queued behind its turn. began is whether a turn is seen starting.
// The wait itself is updated.
func (w *availWait) look(status string, began, changed bool, queued int, now time.Time) int {
	if began {
		w.began, w.ended = true, time.Time{}
	}
	if queued > 0 {
		w.queued, w.ended = true, time.Time{}
	}
	switch {
	// The reply: text once nothing of the owner's is queued any more. For a message that came during a round, only
	// after its node showed it queued or a turn started: before, the text is that round's own (a node that lists no
	// queue cannot say when the message is taken in).
	case changed && queued == 0 && (w.state == WaitIdle || w.began || w.queued):
		return waitReplied
	case w.state == WaitIdle && !w.began && now.Sub(w.at) > AvailInputFor:
		return waitDropped
	case !w.ended.IsZero() && status != proto.StatusWorking && queued == 0 && now.Sub(w.ended) > AvailQueuedGrace:
		return waitTaken
	case now.Sub(w.at) > ReplyWaitMax:
		return waitUnanswered
	}
	return waitOn
}

// AvailSeen looks at machine's session as its node lists it now (wasStatus and wasText: the status and last text it
// listed before): the first change of its last text after the owner's message is the reply (availWait.look).
func (c *Component) AvailSeen(machine string, sess *proto.Session, wasStatus, wasText string, now time.Time) {
	b := &c.book
	if b.waiting.Load() == 0 {
		return
	}
	k := [2]string{machine, sess.SessionID}
	b.mu.Lock()
	wait, ok := b.waits[k]
	if !ok {
		b.mu.Unlock()
		return
	}
	// A turn starting: from a known stopped turn, or, for a message to an idle conversation, from anything (it may
	// have been resumed from offline).
	began := sess.Status == proto.StatusWorking && wasStatus != proto.StatusWorking &&
		(wait.state == WaitIdle || wasStatus == proto.StatusDone || wasStatus == proto.StatusIdle || wasStatus == proto.StatusInterrupted)
	what := wait.look(sess.Status, began, sess.LastText != "" && sess.LastText != wasText, len(sess.Queued), now)
	if what == waitOn {
		b.waits[k] = wait
	} else {
		b.dropWait(k)
	}
	b.mu.Unlock()
	c.availWaitOver(machine, sess.SessionID, wait, what, now)
}

// availWaitOver records a wait that ended as what (not waitOn).
func (c *Component) availWaitOver(machine, session string, wait availWait, what int, now time.Time) {
	if what == waitOn || what == waitDropped {
		return
	}
	main := c.host.IsMain(context.Background(), session)
	switch what {
	case waitReplied:
		c.replyWaited(machine, session, wait, now.Sub(wait.at), main, nil)
	case waitTaken:
		c.replyWaited(machine, session, wait, wait.ended.Sub(wait.at), main, map[string]any{"by": "turn_end"})
	case waitUnanswered:
		c.replyWaited(machine, session, wait, ReplyWaitMax, main, map[string]any{"unanswered": true})
	}
}

// AvailSweep ends the waits no list will: those of machine's conversations its node no longer lists (list is its
// whole list), and those of a machine that sent no list for longer than ReplyWaitMax.
func (s *Component) AvailSweep(machine string, list []proto.Session, now time.Time) {
	b := &s.book
	if b.waiting.Load() == 0 {
		return
	}
	type over struct {
		k    [2]string
		wait availWait
		what int
	}
	var done []over
	b.mu.Lock()
	for k, wait := range b.waits {
		if k[0] == machine {
			if slices.ContainsFunc(list, func(c proto.Session) bool { return c.SessionID == k[1] }) {
				continue
			}
		} else if now.Sub(wait.at) <= ReplyWaitMax+time.Minute {
			continue
		}
		// Gone or silent: as a look at a stopped conversation with nothing new.
		if what := wait.look(proto.StatusOffline, false, false, 0, now); what != waitOn {
			done = append(done, over{k, wait, what})
			delete(b.waits, k)
		}
	}
	b.waiting.Store(int32(len(b.waits)))
	b.mu.Unlock()
	for _, o := range done {
		s.availWaitOver(o.k[0], o.k[1], o.wait, o.what, now)
	}
}

// AvailQueueDelivered: a queued message of kind (relayKind) went into machine's conversation to. queuedAt is when it
// was first queued and depth how long the queue was with it then.
func (c *Component) AvailQueueDelivered(machine, to, kind string, queuedAt time.Time, depth int, now time.Time) {
	if queuedAt.IsZero() {
		return // queued by a manager from before the metric
	}
	c.host.WorkEvent(machine, to, QueueWaitEvent, map[string]any{"kind": kind, "wait": now.Sub(queuedAt).Seconds(),
		"depth": depth, "main": c.host.IsMain(context.Background(), to)})
}

// AvailAskEnded: a card ended (InteractionResolved). One whose answer failed is still open and not counted.
func (c *Component) AvailAskEnded(r assistantwire.InteractionResolved, now time.Time) {
	ix := r.Interaction
	if ix.ID == "" || ix.CreatedAt.IsZero() || r.Status == "failed" {
		return
	}
	by := AskByOwner
	switch {
	case r.Resolution.Remembered:
		by = AskByRemembered
	case r.Resolution.AnsweredBy != "":
		by = askByAssistant
	}
	kind := ix.Kind
	if ix.ToolName == "ask_user" {
		kind = "ask_user"
	}
	detail := map[string]any{"interaction": ix.ID, "kind": kind, "by": by, "status": r.Status, "after": max(now.Sub(ix.CreatedAt).Seconds(), 0)}
	if r.Resolution.Dismiss && r.Resolution.Reason == proto.DismissedExpired {
		detail["expired"] = true
	}
	c.host.WorkEvent(ix.MachineID, ix.SessionID, askOutcomeEvent, detail)
}

// ---- the read ----

// AvailabilityStats is GET /api/v1/assistant/availability: the four metrics over the last hours.
type AvailabilityStats struct {
	Hours int `json:"hours"`
	// ReplyWait: seconds from the owner's message to the conversation's first reply text.
	ReplyWait replyWaits `json:"reply_wait"`
	// BackgroundShare: per day (the owner's time zone) and conversation, round time and rounds by what started them;
	// newest day first.
	BackgroundShare []roundDay `json:"background_share"`
	// QueueWait: seconds a system message waited in a conversation's queue, by kind, and what waits now.
	QueueWait queueWaits `json:"queue_wait"`
	// AskOutcome: by card kind, then by who answered: how many and after how long.
	AskOutcome map[string]map[string]waitStats `json:"ask_outcome"`
	// Supervision: per model and effort the reviewer ran on, the tasks it accepted, those reopened within a day and
	// their rework rounds; per day and supervisor conversation, the tasks accepted next to the output
	// tokens it generated (availability_supervision.go, #5086).
	Supervision supervisionStats `json:"supervision"`
	// Rework: per collaboration tier and the worker model/effort that actually did the task, dispatches, first-pass
	// rate, average rework rounds, escalations and mean duration (rework_stats.go, #31963).
	Rework reworkStats `json:"rework"`
}

type replyWaits struct {
	// All and Main: by what the conversation was doing when the message came (idle, owner_round, background_round,
	// unknown_round); Main is the main conversation alone.
	All  map[string]replyWaitStats `json:"all"`
	Main map[string]replyWaitStats `json:"main"`
	// MainDays: the main conversation's waits per day, whatever it was doing; newest first.
	MainDays []replyWaitDay `json:"main_days"`
}

type replyWaitStats struct {
	waitStats
	// Unanswered: how many of them got no reply text within 30 minutes (counted at that bound).
	Unanswered int `json:"unanswered"`
}

type replyWaitDay struct {
	Day string `json:"day"`
	replyWaitStats
	// OpenTasks: the most tasks open when one of the day's messages came (acceptance A1 compares a day with ten or
	// more against a day with none); absent when no wait of the day knew.
	OpenTasks *int `json:"open_tasks,omitempty"`
}

type roundDay struct {
	Day          string `json:"day"`
	Conversation string `json:"conversation"`
	Main         bool   `json:"main"`
	// Seconds and Rounds by what started the round: owner, supervision, followup, patrol, conversation, notice, other.
	Seconds map[string]float64 `json:"seconds"`
	Rounds  map[string]int     `json:"rounds"`
	// BackgroundShare: of the Seconds whose round's start is known (all but "other"), the share the owner did not
	// start.
	BackgroundShare float64 `json:"background_share"`
}

type queueWaits struct {
	// ByKind: every assistant conversation's; MainByKind: the main conversation's alone.
	ByKind     map[string]queueWaitStats `json:"by_kind"`
	MainByKind map[string]queueWaitStats `json:"main_by_kind"`
	// QueuedNow: the conversations with system messages waiting now, the longest wait first.
	QueuedNow []QueuedNow `json:"queued_now"`
}

type queueWaitStats struct {
	waitStats
	// MaxSeconds: the longest one of them waited.
	MaxSeconds float64 `json:"max_seconds"`
	// MaxDepth: the longest the queue was when one of them was added, itself included.
	MaxDepth int `json:"max_depth"`
}

type QueuedNow struct {
	Conversation  string  `json:"conversation"`
	Main          bool    `json:"main"`
	Depth         int     `json:"depth"`
	OldestSeconds float64 `json:"oldest_seconds"`
}

// Who answered a card, as the read says it, besides AskByOwner and AskByRemembered.
const (
	AskWhoSupervisor = "supervisor"
	AskWhoDelegate   = "delegate"
	AskWhoStanding   = "standing_authorization"
	AskWhoDefault    = "default"
	AskWhoDismissed  = "dismissed" // ended without an answer: dismissed, cancelled, withdrawn
	AskWhoExpired    = "expired"   // ended because nobody answered it in time
)

// TaskAsk is one answered task card of the acceptance book (availAsks, availability_wire.go), for
// SummarizeAvailability.
type TaskAsk struct {
	Kind, Who string  `json:"-"`
	After     float64 `json:"-"`
}

func waitsOf(v []float64) waitStats {
	if len(v) == 0 {
		return waitStats{}
	}
	slices.Sort(v)
	return waitStats{N: len(v), Median: v[len(v)/2], P90: v[min(len(v)-1, len(v)*9/10)]}
}

// SummarizeAvailability reads the four metrics out of the events since since (events: oldest first, and from
// availMarkBefore earlier for the marks of whose answer a card's was); days are loc's. asks and queued are what is
// not an event: the answered task cards and the queues as they are now.
func SummarizeAvailability(hours int, since time.Time, events []db.WorkEvent, loc *time.Location, asks []TaskAsk, queued []QueuedNow) AvailabilityStats {
	out := AvailabilityStats{Hours: hours, ReplyWait: replyWaits{All: map[string]replyWaitStats{}, Main: map[string]replyWaitStats{}, MainDays: []replyWaitDay{}},
		BackgroundShare: []roundDay{}, QueueWait: queueWaits{ByKind: map[string]queueWaitStats{}, MainByKind: map[string]queueWaitStats{}, QueuedNow: queued},
		AskOutcome: map[string]map[string]waitStats{}, Rework: reworkStats{ByTierModel: []reworkTierModel{}}}
	if out.QueueWait.QueuedNow == nil {
		out.QueueWait.QueuedNow = []QueuedNow{}
	}
	type waits struct {
		v          []float64
		unanswered int
	}
	add := func(m map[string]*waits, k string, wait float64, unanswered bool) {
		w := m[k]
		if w == nil {
			w = &waits{}
			m[k] = w
		}
		w.v = append(w.v, wait)
		if unanswered {
			w.unanswered++
		}
	}
	replyAll, replyMain, replyDays := map[string]*waits{}, map[string]*waits{}, map[string]*waits{}
	dayTasks := map[string]int{}
	days := map[[2]string]*roundDay{}
	type queued1 struct {
		v     []float64
		depth int
	}
	queue, queueMain := map[string]*queued1{}, map[string]*queued1{}
	addQueue := func(m map[string]*queued1, kind string, wait float64, depth int) {
		q := m[kind]
		if q == nil {
			q = &queued1{}
			m[kind] = q
		}
		q.v, q.depth = append(q.v, wait), max(q.depth, depth)
	}
	// The cards a standing authorization answered, and those the delegate was deciding on: which of the assistant's
	// answers were theirs.
	standing, delegated := map[string]bool{}, map[string]bool{}
	type outcome struct {
		id, kind, by, status string
		after                float64
		expired              bool
	}
	var outcomes []outcome
	counted := map[string]bool{} // a card's first end counts (an answer changed later ends it again)
	for _, e := range events {
		str := func(k string) string { v, _ := e.Detail[k].(string); return v }
		num := func(k string) float64 {
			switch v := e.Detail[k].(type) {
			case float64:
				return v
			case int: // as recorded, before the store's JSON
				return float64(v)
			}
			return 0
		}
		main, _ := e.Detail["main"].(bool)
		if e.At.Before(since) && e.Kind != "standing_authorized" && e.Kind != "delegate_start" {
			continue
		}
		switch e.Kind {
		case ReplyWaitEvent:
			unanswered, _ := e.Detail["unanswered"].(bool)
			state := cmp.Or(str("state"), WaitIdle)
			add(replyAll, state, num("wait"), unanswered)
			if main {
				add(replyMain, state, num("wait"), unanswered)
				day := e.At.In(loc).Format(time.DateOnly)
				add(replyDays, day, num("wait"), unanswered)
				if _, known := e.Detail["open_tasks"]; known {
					dayTasks[day] = max(dayTasks[day], int(num("open_tasks")))
				}
			}
		case RoundEvent:
			k := [2]string{e.At.In(loc).Format(time.DateOnly), e.SessionID}
			d := days[k]
			if d == nil {
				d = &roundDay{Day: k[0], Conversation: k[1], Seconds: map[string]float64{}, Rounds: map[string]int{}}
				days[k] = d
			}
			source := cmp.Or(str("source"), RoundOther)
			d.Main = d.Main || main
			d.Seconds[source] += num("seconds")
			d.Rounds[source]++
		case QueueWaitEvent:
			kind := cmp.Or(str("kind"), proto.SourceNotice)
			addQueue(queue, kind, num("wait"), int(num("depth")))
			if main {
				addQueue(queueMain, kind, num("wait"), int(num("depth")))
			}
		case "standing_authorized":
			standing[str("interaction")] = true
		case "delegate_start":
			delegated[str("id")] = true
		case askOutcomeEvent:
			if id := str("interaction"); !counted[id] {
				counted[id] = true
				expired, _ := e.Detail["expired"].(bool)
				outcomes = append(outcomes, outcome{id: id, kind: str("kind"), by: str("by"), status: str("status"), after: num("after"), expired: expired})
			}
		}
	}
	stats := func(w *waits) replyWaitStats {
		return replyWaitStats{waitStats: waitsOf(w.v), Unanswered: w.unanswered}
	}
	for k, w := range replyAll {
		out.ReplyWait.All[k] = stats(w)
	}
	for k, w := range replyMain {
		out.ReplyWait.Main[k] = stats(w)
	}
	for day, w := range replyDays {
		d := replyWaitDay{Day: day, replyWaitStats: stats(w)}
		if n, known := dayTasks[day]; known {
			d.OpenTasks = &n
		}
		out.ReplyWait.MainDays = append(out.ReplyWait.MainDays, d)
	}
	slices.SortFunc(out.ReplyWait.MainDays, func(a, b replyWaitDay) int { return cmp.Compare(b.Day, a.Day) })
	for _, d := range days {
		// A round nobody saw start ("other": a new conversation's first message is the owner's, a background task's
		// report is not) is on neither side of the share.
		total := 0.0
		for source, sec := range d.Seconds {
			if source != RoundOther {
				total += sec
			}
		}
		if total > 0 {
			d.BackgroundShare = (total - d.Seconds[RoundOwner]) / total
		}
		out.BackgroundShare = append(out.BackgroundShare, *d)
	}
	slices.SortFunc(out.BackgroundShare, func(a, b roundDay) int {
		return cmp.Or(cmp.Compare(b.Day, a.Day), cmp.Compare(a.Conversation, b.Conversation))
	})
	for kind, q := range queue {
		out.QueueWait.ByKind[kind] = queueWaitStats{waitStats: waitsOf(q.v), MaxSeconds: slices.Max(q.v), MaxDepth: q.depth}
	}
	for kind, q := range queueMain {
		out.QueueWait.MainByKind[kind] = queueWaitStats{waitStats: waitsOf(q.v), MaxSeconds: slices.Max(q.v), MaxDepth: q.depth}
	}
	afters := map[[2]string][]float64{}
	for _, o := range outcomes {
		who := o.by
		switch {
		case o.expired:
			who = AskWhoExpired
		case o.status != "resolved":
			who = AskWhoDismissed
		case o.by != askByAssistant:
		case standing[o.id]:
			who = AskWhoStanding
		case delegated[o.id]:
			who = AskWhoDelegate
		default: // a conversation's interaction_answer
			who = AskWhoSupervisor
		}
		afters[[2]string{o.kind, who}] = append(afters[[2]string{o.kind, who}], o.after)
	}
	for _, a := range asks {
		afters[[2]string{a.Kind, a.Who}] = append(afters[[2]string{a.Kind, a.Who}], a.After)
	}
	for k, v := range afters {
		if out.AskOutcome[k[0]] == nil {
			out.AskOutcome[k[0]] = map[string]waitStats{}
		}
		out.AskOutcome[k[0]][k[1]] = waitsOf(v)
	}
	out.Supervision = SummarizeSupervision(since, since.Add(time.Duration(hours)*time.Hour), events, loc)
	return out
}

func (c *Component) AvailabilityRoutes() {
	// ?hours=168 (the default: a week; at most 30 days, as long as the events are kept).
	c.host.Handle("GET /api/v1/assistant/availability", func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("only a full device reads the availability metrics"))
			return
		}
		hours, _ := strconv.Atoi(r.URL.Query().Get("hours"))
		if hours <= 0 || hours > 24*30 {
			hours = 24 * 7
		}
		now := time.Now()
		since := now.Add(-time.Duration(hours) * time.Hour)
		events, ok, err := c.host.WorkEvents(r.Context(), since.Add(-availMarkBefore))
		if !ok {
			apierr.Write(w, http.StatusServiceUnavailable, errors.New("no database"))
			return
		}
		if err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, err)
			return
		}
		stats := SummarizeAvailability(hours, since, events, c.host.Location(r.Context()), c.host.TaskAsks(r.Context(), since),
			c.host.QueuedConversations(r.Context(), now))
		// The worker tier/model cells come from model_routing, the same dispatch record the ladder will act on.
		if st := c.host.Store(); st != nil {
			if reader, ok := st.(modelRoutingReader); ok {
				if routings, rerr := reader.ModelRoutings(r.Context(), "", since); rerr == nil {
					stats.Rework = SummarizeRework(since, routings, events)
				}
			}
		}
		apierr.WriteJSON(w, stats)
	})
}
