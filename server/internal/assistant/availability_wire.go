package assistant

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/availability"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/db"
)

// The availability metrics' side of the root package (#24055, internal/assistant/availability): what the metrics read
// of the rest of the assistant — the acceptance book's answered cards, the open to-dos, the conversations with system
// messages waiting and the work events of a window — as methods whose words the metrics can name on their own, each a
// read of a book the root keeps, and the rounds the manager saw, which stay here (availBook) because
// supervise_background_test.go, which #19908's lane owns, seeds one and reads its source back.

// availability is the Service's availability component (internal/assistant/availability). A Service gets it at its
// first use, a Service a test builds as a literal too, with the empty book the Service's own field had before the
// move (#24055).
func (s *Service) availability() *availability.Component {
	if c := s.avail.c.Load(); c != nil {
		return c
	}
	s.avail.c.CompareAndSwap(nil, availability.New(availabilityHost{s, s, s, s}))
	return s.avail.c.Load()
}

// The names the files #19908's lane owns read the metrics by, each forwarding to the component so that those files
// compile unchanged: they go once those files can name it themselves.

// availStartedBy: the manager itself started machine's assistant conversation session for source
// (supervise_background.go, supervise_background_test.go).
func (s *Service) availStartedBy(machine, session, source string, now time.Time) {
	s.availability().AvailStartedBy(machine, session, source, now)
}

const (
	// roundEvent and roundOther are the round the metrics record and the source of one nobody saw start
	// (supervise_background_test.go).
	roundEvent = availability.RoundEvent
	roundOther = availability.RoundOther
	// askByOwner is a card the owner answered (supervise_withdraw_needs_user_test.go).
	askByOwner = availability.AskByOwner
	// taskReviewedEvent is the review a conversation or a task leader's agent gave (tasks_test.go,
	// schedule_todo_escalation_test.go).
	taskReviewedEvent = availability.TaskReviewedEvent
)

// availabilityHost is the availability component's Host: the Service it forwards to, held in a field (platform_host.go
// says why).
type availabilityHost struct {
	platform.Base
	platform.Routes
	platform.SessionLookup
	s *Service
}

var _ availability.Host = availabilityHost{}

func (h availabilityHost) AssistantConversation(machine string, session string) bool {
	return h.s.assistantCwdConversation(machine, session)
}

func (h availabilityHost) CloseRound(machine string, session string) (string, time.Time, bool) {
	return h.s.availRoundEnds(machine, session)
}

func (h availabilityHost) ConversationMachine(ctx context.Context, id string) string {
	return h.s.directionMachineNow(ctx, id)
}

func (h availabilityHost) IsBackground(ctx context.Context, id string) bool {
	return h.s.isBackground(ctx, id)
}

func (h availabilityHost) IsLeader(ctx context.Context, id string) bool {
	return h.s.supervisionRoleOf(ctx, id).IsLeader()
}

func (h availabilityHost) IsMain(ctx context.Context, id string) bool { return h.s.isMain(ctx, id) }

func (h availabilityHost) Models() *models.Component { return h.s.models() }

func (h availabilityHost) OpenRound(machine string, session string) (string, time.Time, bool) {
	return h.s.availRoundOpen(machine, session)
}

func (h availabilityHost) OpenTasks() int { return h.s.availOpenTasks() }

func (h availabilityHost) QueuedConversations(ctx context.Context, now time.Time) []availability.QueuedNow {
	return h.s.availabilityQueued(ctx, now)
}

func (h availabilityHost) RenameRound(machine string, session string, from string, to string) bool {
	return h.s.availRoundRenamed(machine, session, from, to)
}

func (h availabilityHost) StartRound(machine string, session string, source string, at time.Time) {
	h.s.availRoundStarts(machine, session, source, at)
}

func (h availabilityHost) TaskAsks(ctx context.Context, since time.Time) []availability.TaskAsk {
	return h.s.availAsks(ctx, since)
}

func (h availabilityHost) WorkEvent(machine string, session string, kind string, detail map[string]any) {
	h.s.workEvent(machine, session, kind, detail)
}

func (h availabilityHost) WorkEvents(ctx context.Context, since time.Time) ([]db.WorkEvent, bool, error) {
	return h.s.availWorkEvents(ctx, since)
}

// availRound is one round of an assistant conversation: who started it (the round* constants and the message
// sources) and when it started.
type availRound struct {
	source  string
	started time.Time
}

// availBook is the root's side of the availability metrics in one Service field: the rounds the manager saw, in
// memory (a restart loses the round under way), and the component that reads them. The component's own book stands
// beside it and reaches the rounds through the four methods below, which take this book's lock on their own; a caller
// of theirs holds no lock of it.
type availBook struct {
	mu     sync.Mutex
	rounds map[[2]string]availRound // the rounds under way
	ended  map[[2]string]availRound // each conversation's latest round that ended (availLastRound)
	// c is the availability component, made on first use (availability()).
	c atomic.Pointer[availability.Component]
}

// init makes the maps on first use; with b.mu held.
func (b *availBook) init() {
	if b.rounds == nil {
		b.rounds, b.ended = map[[2]string]availRound{}, map[[2]string]availRound{}
	}
}

// availRoundOpen is the round under way in machine's conversation session: who started it and when; false when none
// is.
func (s *Service) availRoundOpen(machine, session string) (source string, started time.Time, open bool) {
	b := &s.avail
	b.mu.Lock()
	defer b.mu.Unlock()
	round, open := b.rounds[[2]string{machine, session}]
	return round.source, round.started, open
}

// availRoundStarts notes a round from source starting in machine's conversation session at at, in place of any round
// still in the book for it.
func (s *Service) availRoundStarts(machine, session, source string, at time.Time) {
	b := &s.avail
	b.mu.Lock()
	defer b.mu.Unlock()
	b.init()
	b.rounds[[2]string{machine, session}] = availRound{source: source, started: at}
}

// availRoundRenamed makes the round of machine's new conversation session to's when it is from's (a round seen
// starting before its source was known): the open one, else, with none open, the latest that ended (a first message
// a usage limit refused at once can end before its start answers); false when there is none or it has another source.
func (s *Service) availRoundRenamed(machine, session, from, to string) bool {
	b := &s.avail
	b.mu.Lock()
	defer b.mu.Unlock()
	b.init()
	k := [2]string{machine, session}
	book := b.rounds
	round, found := book[k]
	if !found {
		book = b.ended
		round, found = book[k]
	}
	if !found || round.source != from {
		return false
	}
	round.source = to
	book[k] = round
	return true
}

// availRoundEnds takes the round of machine's conversation session out of the book as it ends and keeps it as the
// conversation's latest (availLastRound): who started it and when; false when none was under way.
func (s *Service) availRoundEnds(machine, session string) (source string, started time.Time, ok bool) {
	b := &s.avail
	b.mu.Lock()
	defer b.mu.Unlock()
	k := [2]string{machine, session}
	round, ok := b.rounds[k]
	if !ok {
		return source, started, false
	}
	b.init()
	delete(b.rounds, k)
	b.ended[k] = round
	return round.source, round.started, true
}

// availLastRound is machine's assistant conversation session's latest round that ended, as this manager saw it start
// (its source: who started it); false when none ended since the manager started.
func (s *Service) availLastRound(machine, session string) (availRound, bool) {
	b := &s.avail
	b.mu.Lock()
	defer b.mu.Unlock()
	round, ok := b.ended[[2]string{machine, session}]
	return round, ok
}

// acceptedAsk is one answered task card as the root reads it out: the availability read takes its own
// availability.TaskAsk, which goes with the metrics (#24055).
type acceptedAsk struct {
	kind, who string
	after     float64
}

// availabilityAsks are the answered task cards since since, for supervise_withdraw_needs_user_test.go, which reads
// them by these names (#19908 owns that file).
func (s *Service) availabilityAsks(ctx context.Context, since time.Time) []acceptedAsk {
	var out []acceptedAsk
	for _, a := range s.availAsks(ctx, since) {
		out = append(out, acceptedAsk{kind: a.Kind, who: a.Who, after: a.After})
	}
	return out
}

// availAsks are the task cards (a supervised task's decision or conclusion, a deployed task's "Please verify") asked
// since since and answered, as the acceptance book still has them: by the owner, the task's supervisor, or by default
// at a reversible decision's deadline. A card whose task was closed or asked again is no longer in the book.
func (s *Service) availAsks(ctx context.Context, since time.Time) []availability.TaskAsk {
	b := &s.accept
	b.mu.Lock()
	defer b.mu.Unlock()
	if !s.loadAcceptLocked(ctx) {
		return nil
	}
	var out []availability.TaskAsk
	for _, a := range b.asks {
		if a == nil || a.AskedAt.Before(since) || a.AcceptedAt.IsZero() {
			continue
		}
		t := availability.TaskAsk{Kind: "verify", Who: availability.AskByOwner, After: max(a.AcceptedAt.Sub(a.AskedAt).Seconds(), 0)}
		switch {
		case decideAsk(a):
			t.Kind = "decision"
		case a.Conclusion:
			t.Kind = "conclusion"
		}
		switch {
		case a.ByDefault:
			t.Who = availability.AskWhoDefault
		case a.BySupervisor, a.ByAssistant:
			t.Who = availability.AskWhoSupervisor
		case a.Superseded:
			// Its supervisor moved on or took it back (supersedeDecision): ended without the owner's answer, never theirs.
			t.Who = availability.AskWhoDismissed
		}
		out = append(out, t)
	}
	return out
}

// availabilityQueued are the conversations with system messages waiting now.
func (s *Service) availabilityQueued(ctx context.Context, now time.Time) []availability.QueuedNow {
	b := &s.relays
	b.mu.Lock()
	if !s.relayLocked(ctx) {
		b.mu.Unlock()
		return nil
	}
	var out []availability.QueuedNow
	for id, q := range b.st.Queue {
		if len(q) == 0 {
			continue
		}
		oldest := now
		for _, msg := range q {
			at := msg.QueuedAt
			if at.IsZero() {
				at = msg.At
			}
			if !at.IsZero() && at.Before(oldest) {
				oldest = at
			}
		}
		out = append(out, availability.QueuedNow{Conversation: id, Depth: len(q), OldestSeconds: now.Sub(oldest).Seconds()})
	}
	b.mu.Unlock()
	for i := range out {
		out[i].Main = s.isMain(ctx, out[i].Conversation)
	}
	slices.SortFunc(out, func(a, b availability.QueuedNow) int {
		return cmp.Or(cmp.Compare(b.OldestSeconds, a.OldestSeconds), cmp.Compare(a.Conversation, b.Conversation))
	})
	return out
}

// availWorkEvents are the work events since since, oldest first; false when the assistant runs without a database.
func (s *Service) availWorkEvents(ctx context.Context, since time.Time) ([]db.WorkEvent, bool, error) {
	st := s.workDB()
	if st == nil {
		return nil, false, nil
	}
	events, err := st.WorkEvents(ctx, since)
	return events, true, err
}

// reworkedSinceAccepted is how many times the task was sent back since it was last accepted (by anyone: a
// conversation, a task leader, the independent reviewer), the review just written counted when it is a rework and
// passed over when it is the acceptance being recorded. Out of the ledger's reviews, of which it keeps the last 20.
func (v Supervision) reworkedSinceAccepted() int {
	n := 0
	for i := len(v.Reviews) - 1; i >= 0; i-- {
		switch r := v.Reviews[i]; {
		case r.Verdict == reviewRework:
			n++
		case r.Verdict == reviewAccepted && i < len(v.Reviews)-1:
			return n
		}
	}
	return n
}

// taskReviewed records conversation self's review of task todo: verdict as written, kind the round's rework_kind, v the ledger after it.
func (s *Service) taskReviewed(ctx context.Context, self, todo, verdict, kind string, v Supervision) {
	s.availability().TaskReviewed(ctx, self, todo, verdict, v.Round, v.reworkedSinceAccepted(), kind)
}

// leaderTaskReviewed records task leader agent lead's review of its worker task todo, by what the agent's node lists
// it running on, kind the round's rework_kind.
func (s *Service) leaderTaskReviewed(ctx context.Context, lead TodoAgent, todo, verdict, kind string, v Supervision) {
	s.availability().LeaderTaskReviewed(ctx, lead.MachineID, lead.SessionID, todo, verdict, v.Round, v.reworkedSinceAccepted(), kind)
}

// availOpenTasks is how many tasks are open now; -1 when the to-dos are not loaded.
func (s *Service) availOpenTasks() int {
	s.todos.mu.RLock()
	defer s.todos.mu.RUnlock()
	if !s.todos.loaded {
		return -1
	}
	n := 0
	for _, t := range s.todos.todos {
		if t != nil && t.DoneAt == nil && !t.Cancelled() {
			n++
		}
	}
	return n
}
