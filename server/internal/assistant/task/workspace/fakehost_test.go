package workspace

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/todo/journey"
	"github.com/nwverse/persona/server/internal/assistant/todo/mergetrain"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

var errBookDown = errors.New("todos service unavailable")

// fakeTask is a to-do as the root's to-dos answer TraceTask and MergeTrainTask: its id and title, the DTO journey
// decodes (a map of the journey's fields), and the merge train entries of its open PRs. Entries keeps what it was
// handed, and leaves out the entries whose PR URL excluded holds.
type fakeTask struct {
	id, title string
	dto       any
	entries   []mergetrain.Entry
	excluded  *map[string]bool
}

func (t fakeTask) ID() string    { return t.id }
func (t fakeTask) Title() string { return t.title }
func (t fakeTask) DTO() any      { return t.dto }

func (t fakeTask) Entries(excluded map[string]bool) []mergetrain.Entry {
	if t.excluded != nil {
		*t.excluded = excluded
	}
	var out []mergetrain.Entry
	for _, e := range t.entries {
		if !excluded[e.PRURL] {
			out = append(out, e)
		}
	}
	return out
}

// newTask is a to-do with id and title whose DTO carries them, as the root's Todo does.
func newTask(id, title string) fakeTask {
	return fakeTask{id: id, title: title, dto: map[string]any{"id": id, "title": title, "created_at": time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}}
}

// fakeHost is the read views' Host in their tests: the platform's fake, the to-do book (tasks, by id) and what an
// extension may not see of it, each to-do's queue places, blockers, wait on the owner and neighbours, the merge train's
// to-dos and exclusions, and what the views asked of it, in order.
type fakeHost struct {
	*platformtest.FakeBase
	loadErr       error
	inventoryErr  error
	tasks         map[string]fakeTask
	hidden        map[string]bool
	queue         map[string][]journey.QueueItem
	blockers      map[string][]db.TodoBlockerRow
	blockersErr   error
	waitingSince  map[string]time.Time
	neighbors     map[string][]string
	now           time.Time
	trains        []MergeTrainTask
	exclusions    map[string]map[string]bool
	exclusionsErr error
	mu            sync.Mutex
	asked         []string
	hiddenAsked   [][]string
	exclusionIDs  [][]string
}

func newHost(base *platformtest.FakeBase) *fakeHost {
	return &fakeHost{FakeBase: base, tasks: map[string]fakeTask{}, now: time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)}
}

func (h *fakeHost) note(what string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked = append(h.asked, what)
}

func (h *fakeHost) askedOf() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.asked)
}

func (h *fakeHost) EnsureTodosLoaded(context.Context) error {
	h.note("load")
	return h.loadErr
}

func (h *fakeHost) LoadTodoInventory(context.Context) (bool, error) {
	h.note("inventory")
	return h.inventoryErr == nil, h.inventoryErr
}

func (h *fakeHost) TodosUnavailable() error { return errBookDown }

func (h *fakeHost) TodosHidden(_ context.Context, ids []string, _ map[[2]string]proto.Session) map[string]bool {
	h.note("hidden")
	h.mu.Lock()
	h.hiddenAsked = append(h.hiddenAsked, slices.Clone(ids))
	h.mu.Unlock()
	out := map[string]bool{}
	for _, id := range ids {
		if h.hidden[id] {
			out[id] = true
		}
	}
	return out
}

func (h *fakeHost) TodoViewNow() time.Time { return h.now }

func (h *fakeHost) TaskNow(id string) (TraceTask, bool) {
	h.note("task " + id)
	t, ok := h.tasks[id]
	if !ok {
		return nil, false
	}
	return t, true
}

func (h *fakeHost) QueueOf(_ context.Context, id string) []journey.QueueItem {
	h.note("queue " + id)
	return h.queue[id]
}

func (h *fakeHost) ListTodoBlockers(_ context.Context, id string) ([]db.TodoBlockerRow, error) {
	h.note("blockers " + id)
	return h.blockers[id], h.blockersErr
}

func (h *fakeHost) RunSessions(_ context.Context, machine string, _ map[string]bool) ([]proto.Session, error) {
	h.note("runs " + machine)
	return nil, nil
}

func (h *fakeHost) AskWaiting(_ context.Context, task TraceTask) (bool, time.Time) {
	h.note("ask " + task.ID())
	at, ok := h.waitingSince[task.ID()]
	return ok, at
}

func (h *fakeHost) Neighbors(task TraceTask) []TraceTask {
	h.note("neighbors " + task.ID())
	var out []TraceTask
	for _, id := range h.neighbors[task.ID()] {
		out = append(out, h.tasks[id])
	}
	return out
}

func (h *fakeHost) MergeTrainTasks() []MergeTrainTask {
	h.note("trains")
	return h.trains
}

func (h *fakeHost) PRExclusions(_ context.Context, ids []string) (map[string]map[string]bool, error) {
	h.note("exclusions")
	h.mu.Lock()
	h.exclusionIDs = append(h.exclusionIDs, slices.Clone(ids))
	h.mu.Unlock()
	return h.exclusions, h.exclusionsErr
}

// traceStore is the store a trace reads besides the platform's: a to-do's restart checkpoint, its recorded decisions
// and its row, each counted when read.
type traceStore struct {
	*platformtest.MemStore
	recovery  db.TodoRecoveryState
	decisions []db.TodoDecisionRow
	row       *db.TodoRow
	mu        sync.Mutex
	reads     []string
}

func (s *traceStore) read(what string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads = append(s.reads, what)
}

func (s *traceStore) GetTodoRecoveryState(_ context.Context, id string) (db.TodoRecoveryState, bool, error) {
	s.read("recovery " + id)
	return s.recovery, s.recovery.TodoID == id, nil
}

func (s *traceStore) ListTodoDecisions(_ context.Context, id string, all bool) ([]db.TodoDecisionRow, error) {
	s.read("decisions " + id)
	if !all {
		return nil, errors.New("the trace reads every decision")
	}
	return s.decisions, nil
}

func (s *traceStore) GetTodo(_ context.Context, id string) (*db.TodoRow, error) {
	s.read("row " + id)
	return s.row, nil
}
