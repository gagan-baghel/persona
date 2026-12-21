package triage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

// Purpose is the model use the triage runs on: under Sorting (inbox.triage), whose model it follows until it is given
// its own.
const Purpose = assistantwire.PurposeOwnerWordsTriage

// PromptVersion is the version of the triage's prompt and input, kept with each verdict it writes.
const PromptVersion = 10

const (
	// batchSize is the most lines one model call sorts; roundBatches the most calls one round makes.
	batchSize    = 20
	roundBatches = 3
	// backlog is how far back a round looks for pending lines: older ones stay pending (nothing is lost), so turning
	// the triage on sorts at most the last two days, newest first.
	backlog = 48 * time.Hour
	// due is the number of pending lines that starts a round at once; fewer wait at most the owner's interval (every).
	due = batchSize
	// tick is how often the loop looks at the queue.
	tick = time.Minute
	// leaseName and leaseTTL are the round's background lease (manager_background_leases).
	leaseName = "owner-words-triage"
	leaseTTL  = 10 * time.Minute
	// renewEvery is how often a round renews its lease while it runs, well inside leaseTTL: a round of three slow
	// batches can outlive one lease.
	renewEvery = leaseTTL / 3
	// storeTimeout bounds each database step of a round, callTimeout each model call.
	storeTimeout = 30 * time.Second
	callTimeout  = 3 * time.Minute
)

// Host is what the triage needs of the manager: platform.Base, the triage model's client, the Task Kernel's create
// path, and the settings that let triage run. Waking a task's supervisor is the separate Waker collaborator (wake.go).
type Host interface {
	platform.Base
	// PurposeModel is the client of the model use id (Purpose).
	PurposeModel(id string) *ai.Client
	// CreateTask creates a task through the Task Kernel's create path (the one task_create uses: item type task), with
	// the id the triage chose for it, its title, notes (the owner's words) and project ("" for none).
	CreateTask(ctx context.Context, id, title, notes, project string) error
	// TasksKernelOn says the Task Kernel experiment is on: without it the triage writes nothing into the Task Workspace.
	TasksKernelOn(ctx context.Context) bool
	// TriageSetting is one of the triage's module settings as stored, in JSON, nil when never set: its opt-in
	// (modapi.OwnerWordsTriageEnabledKey) or its interval (modapi.OwnerWordsTriageEveryKey).
	TriageSetting(ctx context.Context, key string) []byte
}

// Store is what the triage reads and writes of the manager's database (db/task_workspace_words.go,
// db/owner_utterances.go).
type Store interface {
	RetainedOwnerUtterances(ctx context.Context, ids []int64, task string) (map[int64]bool, error)
	PendingOwnerUtterances(ctx context.Context, since time.Time, limit int) ([]db.OwnerUtteranceRow, error)
	PendingOwnerUtteranceCount(ctx context.Context, since time.Time) (int, error)
	OwnerUtterances(ctx context.Context, q db.OwnerUtteranceQuery) ([]db.OwnerUtteranceRow, error)
	OwnerUtteranceCorrections(ctx context.Context, limit int) ([]db.OwnerUtteranceRow, error)
	SortOwnerUtteranceInto(ctx context.Context, s db.OwnerUtteranceSorting) error
	TriageTasks(ctx context.Context, span db.TriageTaskSpan, limit int) ([]db.TriageTask, error)
	// Setting reads the assistant's directions and the owner's filings of sessions under them (#29256).
	Setting(ctx context.Context, key string, out any) (bool, error)
	LatestTaskWords(ctx context.Context, tasks []string, perTask int) ([]db.TaskWordsLine, error)
	SessionTaskHints(ctx context.Context, since time.Time) ([]db.SessionTaskWords, error)
	SearchTurnReply(ctx context.Context, machine, session, item string, before, replies int) ([]db.SearchItemRow, []db.SearchItemRow, error)
	SearchLaterTurns(ctx context.Context, machine, session, item string, exchanges int) ([]db.SearchItemRow, error)
	SuggestedOwnerUtterances(ctx context.Context, since time.Time, limit int) ([]db.OwnerUtteranceRow, error)
	PruneTaskWords(ctx context.Context) error
	GetTodo(ctx context.Context, id string) (*db.TodoRow, error)
	// ReadTodoState reads whether a task has an owner ask open (wake.go waitsOnOwner, #33400).
	ReadTodoState(ctx context.Context, id string) (db.TodoStateRow, error)
	AcquireManagerBackgroundLease(ctx context.Context, name, holder string, ttl time.Duration) (*db.ManagerBackgroundLease, error)
	RenewManagerBackgroundLease(ctx context.Context, l *db.ManagerBackgroundLease, ttl time.Duration) error
	ReleaseManagerBackgroundLease(ctx context.Context, l *db.ManagerBackgroundLease) error
}

var _ Store = (*db.DB)(nil)

// errNoStore: this manager has no database, so no queue to sort.
var errNoStore = errors.New("no database on this hub")

// errLeaseLost ends a round whose lease another holder took over: the lines it had not written stay pending for that
// holder, so no two rounds sort the same lines.
var errLeaseLost = errors.New("the triage lease was lost mid-round")

// Triage is the triage of one manager's queue. It runs while its loop runs (Run), and holds no state besides: the
// lines, tasks and links are in the database.
type Triage struct {
	host    Host
	waker   Waker  // the task-supervisor path (wake.go); nil tells nobody
	holder  string // this triage's name for the background lease
	running atomic.Bool
	round   sync.Mutex    // one round at a time in this process; the lease keeps others out
	renew   time.Duration // how often a round renews its lease (renewEvery; shorter in tests)
	tick    time.Duration // how often the loop looks at the queue (tick; shorter in tests)
	// wmu guards loop (the running loop's context, nil while it does not run: a window run lives in it) and win (the
	// latest window run, window.go).
	wmu  sync.Mutex
	loop context.Context
	win  *window
	// waking is what the triage remembers of the supervisors it woke (wake.go); now its clock for them (time.Now).
	waking waking
	now    func() time.Time
}

// New is the triage of host's queue. waker is the supervision path for attached words (wake.go); nil disables those
// messages, for a caller with no supervisor to tell.
func New(host Host, waker Waker) *Triage {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return &Triage{host: host, waker: waker, holder: "owner-words-triage-" + hex.EncodeToString(b), renew: renewEvery, tick: tick, now: time.Now}
}

// Run sorts the lines when enabled until ctx ends: at once when 20 are pending, else once the owner's interval has
// passed since the last round while any is (every).
// While the loop runs, Now is available. A second Run answers modapi.ErrOwnerUtteranceTriageRunning.
func (t *Triage) Run(ctx context.Context) error {
	if !t.running.CompareAndSwap(false, true) {
		return modapi.ErrOwnerUtteranceTriageRunning
	}
	defer t.running.Store(false)
	t.wmu.Lock()
	t.loop = ctx
	t.wmu.Unlock()
	defer func() {
		t.wmu.Lock()
		t.loop = nil
		win := t.win
		t.wmu.Unlock()
		if win != nil {
			<-win.done // unload joins the window, including its lease release
		}
	}()
	tk := time.NewTicker(t.tick)
	defer tk.Stop()
	var last time.Time
	for {
		if t.due(ctx, last) {
			if _, err := t.sort(ctx); err != nil && ctx.Err() == nil {
				t.host.Logf("assistant: owner words triage: %v", err)
			}
			last = time.Now()
		}
		t.flush(ctx) // the lines held for a supervisor told less than wakeEvery ago (wake.go)
		select {
		case <-ctx.Done():
			return nil
		case <-tk.C:
		}
	}
}

// Now runs one round at once when enabled, while a loaded module runs the loop. Without the loop it returns
// modapi.ErrOwnerUtteranceTriageUnavailable.
func (t *Triage) Now(ctx context.Context) (modapi.OwnerUtteranceTriageReport, error) {
	if !t.running.Load() {
		return modapi.OwnerUtteranceTriageReport{}, modapi.ErrOwnerUtteranceTriageUnavailable
	}
	return t.sort(ctx)
}

func (t *Triage) enabled(ctx context.Context) bool {
	var enabled bool
	return json.Unmarshal(t.host.TriageSetting(ctx, modapi.OwnerWordsTriageEnabledKey), &enabled) == nil && enabled
}

// due says a round should run now: 20 lines are pending, or any is and the last round was the owner's interval ago or
// more.
func (t *Triage) due(ctx context.Context, last time.Time) bool {
	on := t.host.TasksKernelOn(ctx) && t.enabled(ctx)
	t.waking.seen(on, t.now()) // a line from before triage was turned on wakes nobody (wake.go)
	if !on {
		return false
	}
	st := t.store()
	if st == nil {
		return false
	}
	cctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	n, err := st.PendingOwnerUtteranceCount(cctx, time.Now().Add(-backlog))
	if err != nil {
		if ctx.Err() == nil {
			t.host.Logf("assistant: owner words triage: count: %v", err)
		}
		return false
	}
	return n >= due || n > 0 && time.Since(last) >= t.every(ctx)
}

// every is the longest a pending line waits for a round: the owner's interval (modapi.OwnerWordsTriageEveryKey), or
// its default while nothing valid is stored.
func (t *Triage) every(ctx context.Context) time.Duration {
	minutes, ok := modapi.OwnerWordsTriageEveryMinutes(t.host.TriageSetting(ctx, modapi.OwnerWordsTriageEveryKey))
	if !ok {
		minutes = modapi.OwnerWordsTriageEveryDefault
	}
	return time.Duration(minutes) * time.Minute
}

func (t *Triage) store() Store {
	st, _ := t.host.Store().(Store)
	return st
}

// sort is one round: up to roundBatches batches of the newest pending lines of the backlog, each one model call. It
// holds the background lease and starts only while the Task Kernel and triage settings are on.
func (t *Triage) sort(ctx context.Context) (report modapi.OwnerUtteranceTriageReport, err error) {
	t.round.Lock()
	defer t.round.Unlock()
	if !t.host.TasksKernelOn(ctx) || !t.enabled(ctx) {
		return report, nil
	}
	st := t.store()
	if st == nil {
		return report, errNoStore
	}
	lease, err := withTimeout(ctx, func(ctx context.Context) (*db.ManagerBackgroundLease, error) {
		return st.AcquireManagerBackgroundLease(ctx, leaseName, t.holder, leaseTTL)
	})
	if err != nil || lease == nil {
		return report, err // nil, nil: another round holds it
	}
	defer func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
		defer cancel()
		if err := st.ReleaseManagerBackgroundLease(rctx, lease); err != nil {
			t.host.Logf("assistant: owner words triage: release: %v", err)
		}
	}()
	ctx, stop := context.WithCancelCause(ctx)
	kept := make(chan struct{})
	go t.keep(ctx, st, lease, stop, kept)
	defer func() { stop(nil); <-kept }() // no renewal after the release above
	defer func() {
		if errors.Is(context.Cause(ctx), errLeaseLost) {
			err = errLeaseLost
		}
	}()
	if _, err := withTimeout(ctx, func(ctx context.Context) (struct{}, error) { return struct{}{}, st.PruneTaskWords(ctx) }); err != nil {
		t.host.Logf("assistant: owner words triage: prune: %v", err)
	}
	// What the round attaches and the standing instructions it finds, and the lines it read, for the supervisors and
	// leaders it wakes once it ends (wake.go): only a round's, never a window run's.
	start, read := t.now(), map[int64]db.OwnerUtteranceRow{}
	var attached []db.TaskWordsLink
	var standings []standingLine
	defer func() { t.wake(ctx, st, start, read, attached, standings) }()
	g := liveGround{st: st, host: t.host, attached: &attached, standings: &standings}
	j := judge{model: t.host.PurposeModel(Purpose), lang: t.host.Lang(ctx)}
	since := time.Now().Add(-backlog)
	for range roundBatches {
		lines, err := withTimeout(ctx, func(ctx context.Context) ([]db.OwnerUtteranceRow, error) {
			return st.PendingOwnerUtterances(ctx, since, batchSize)
		})
		if err != nil {
			return report, err
		}
		if len(lines) == 0 {
			break
		}
		for _, l := range lines {
			read[l.ID] = l
		}
		got, err := sortBatch(ctx, g, j, lines)
		add(&report, got)
		if err != nil {
			report.Left = t.left(ctx, st, since)
			return report, err
		}
	}
	report.Left = t.left(ctx, st, since)
	return report, nil
}

// keep renews a round's lease every t.renew until ctx ends, and ends the round (stop with errLeaseLost) once another
// holder has it; a failed renewal that is not a loss is logged and tried again at the next tick. It closes kept when
// it returns.
func (t *Triage) keep(ctx context.Context, st Store, lease *db.ManagerBackgroundLease, stop context.CancelCauseFunc, kept chan<- struct{}) {
	defer close(kept)
	tk := time.NewTicker(t.renew)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
		}
		_, err := withTimeout(ctx, func(ctx context.Context) (struct{}, error) {
			return struct{}{}, st.RenewManagerBackgroundLease(ctx, lease, leaseTTL)
		})
		switch {
		case errors.Is(err, db.ErrConversationLeaseLost):
			t.host.Logf("assistant: owner words triage: %v", errLeaseLost)
			stop(errLeaseLost)
			return
		case err != nil && ctx.Err() == nil:
			t.host.Logf("assistant: owner words triage: renew the lease: %v", err)
		}
	}
}

// left is how many lines of the backlog are still pending.
func (t *Triage) left(ctx context.Context, st Store, since time.Time) int {
	n, _ := withTimeout(ctx, func(ctx context.Context) (int, error) { return st.PendingOwnerUtteranceCount(ctx, since) })
	return n
}

// add adds what one batch did to a round's report.
func add(r *modapi.OwnerUtteranceTriageReport, b modapi.OwnerUtteranceTriageReport) {
	r.Attached += b.Attached
	r.Opened += b.Opened
	r.NotTask += b.NotTask
	r.Unsure += b.Unsure
	r.Invalid += b.Invalid
}

// withTimeout runs one database step within storeTimeout.
func withTimeout[T any](ctx context.Context, step func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	return step(ctx)
}

// retained filters a private copy of a window or delayed notification before
// disclosure. The source or its task attachment may have gone away in between.
func retained[T any](ctx context.Context, st Store, task string, lines []T, id func(T) int64) ([]T, error) {
	if len(lines) == 0 {
		return nil, nil
	}
	if st == nil {
		return nil, errNoStore
	}
	ids := make([]int64, len(lines))
	for i, line := range lines {
		ids[i] = id(line)
	}
	kept, err := withTimeout(ctx, func(ctx context.Context) (map[int64]bool, error) {
		return st.RetainedOwnerUtterances(ctx, ids, task)
	})
	if err != nil {
		return nil, err
	}
	out := lines[:0]
	for i, line := range lines {
		if kept[ids[i]] {
			out = append(out, line)
		}
	}
	return out, nil
}
