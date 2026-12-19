package recovery

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	todoruntime "github.com/nwverse/persona/server/internal/assistant/todo/runtime"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// fakeHost is the restart recovery's Host in its tests: the platform's fake, one task (task-1 in conversation conv-1,
// ready unless notReady says otherwise, whose active Agent is mac/s-1), the open asks, the starts on their way, the
// sessions with an unresolved approval, whether a session is a stopped Agent and whether a failed send may have landed,
// what changes right after the recovery's first read of the task (afterTaskRead), and what the recovery asked of it, in
// order.
type fakeHost struct {
	*platformtest.FakeBase
	notReady      bool
	taskErr       error
	asked         map[string]bool
	starting      map[string]bool
	approval      map[string]bool
	stopped       bool
	unknown       bool
	receipt       bool
	afterTaskRead func(*fakeHost)
	mu            sync.Mutex
	reports       []db.TodoRecoveryState
	resumes       []string
	feed          []string
	taskReads     []string
}

func (h *fakeHost) BootEpoch() string { return "boot-now" }

func (h *fakeHost) ActiveAgent(_ context.Context, todoID, machine, session string) (bool, error) {
	return todoID == "task-1" && machine == "mac" && session == "s-1", h.taskErr
}

func (h *fakeHost) Task(_ context.Context, rec db.TodoRecoveryState) (string, bool, error) {
	h.note(&h.taskReads, "read "+rec.TodoID)
	if h.taskErr != nil {
		return "", false, h.taskErr
	}
	origin, ready := h.TaskNow(rec)
	if then := h.afterTaskRead; then != nil {
		h.afterTaskRead = nil
		then(h)
	}
	return origin, ready, nil
}

func (h *fakeHost) TaskNow(rec db.TodoRecoveryState) (string, bool) {
	if rec.TodoID != "task-1" {
		return "", false
	}
	return "conv-1", !h.notReady && rec.MachineID == "mac" && rec.SessionID == "s-1"
}

func (h *fakeHost) OpenAsks(context.Context) map[string]bool { return h.asked }

func (h *fakeHost) TaskStartOnWay(id string) bool { return h.starting[id] }

func (h *fakeHost) SessionUnresolvedApproval(c proto.Session) bool {
	return c.PendingInteractions > 0 || h.approval[c.MachineID+"/"+c.SessionID]
}

func (h *fakeHost) SessionReceipt(context.Context, todoruntime.Transport) (bool, error) {
	return h.receipt, nil
}

func (h *fakeHost) ReportToSupervisor(_ context.Context, rec db.TodoRecoveryState) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reports = append(h.reports, rec)
	return nil
}

func (h *fakeHost) ResumeStopped(_ context.Context, origin, machine string, session proto.Session, params map[string]any, prompt string) (bool, error) {
	if !h.stopped {
		return false, nil
	}
	h.note(&h.resumes, origin+" "+machine+"/"+session.SessionID+" "+params["client_msg_id"].(string))
	return true, nil
}

func (h *fakeHost) LiveSendWait() time.Duration { return time.Minute }

func (h *fakeHost) SendUnknown(error) bool { return h.unknown }

func (h *fakeHost) AppendFeedOnce(_ context.Context, id, conversation, kind, ref string, body any) (bool, error) {
	from := body.(map[string]string)["from"]
	h.note(&h.feed, conversation+" "+kind+" "+ref+" "+from+" "+id)
	return true, nil
}

func (h *fakeHost) note(list *[]string, line string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	*list = append(*list, line)
}

// recoveryStore is the checkpoint store in the tests: the platform's memory store with the recovery's ledger on it,
// one row per to-do, the checkpoints and resets the component wrote, and the pool each ledger read and write asked for.
type recoveryStore struct {
	*platformtest.MemStore
	mu       sync.Mutex
	rows     map[string]db.TodoRecoveryState
	recorded []db.TodoRecoveryState
	resets   []string
	pools    []db.PoolRole
}

func newRecoveryStore(rows ...db.TodoRecoveryState) *recoveryStore {
	st := &recoveryStore{MemStore: &platformtest.MemStore{}, rows: map[string]db.TodoRecoveryState{}}
	for _, r := range rows {
		st.rows[r.TodoID] = r
	}
	return st
}

func (s *recoveryStore) AcquireManagerBackgroundLease(_ context.Context, name, holder string, _ time.Duration) (*db.ManagerBackgroundLease, error) {
	return &db.ManagerBackgroundLease{Name: name, Holder: holder}, nil
}

func (s *recoveryStore) RenewManagerBackgroundLease(context.Context, *db.ManagerBackgroundLease, time.Duration) error {
	return nil
}

func (s *recoveryStore) ReleaseManagerBackgroundLease(context.Context, *db.ManagerBackgroundLease) error {
	return nil
}

func (s *recoveryStore) ListTodoRecoveryStates(ctx context.Context) ([]db.TodoRecoveryState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pools = append(s.pools, db.PoolRoleFromContext(ctx))
	var out []db.TodoRecoveryState
	for _, r := range s.rows {
		out = append(out, r)
	}
	return out, nil
}

func (s *recoveryStore) UpdateTodoRecoveryState(ctx context.Context, before, after db.TodoRecoveryState) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pools = append(s.pools, db.PoolRoleFromContext(ctx))
	if s.rows[before.TodoID].OperationID != before.OperationID {
		return false, nil
	}
	s.rows[after.TodoID] = after
	return true, nil
}

func (s *recoveryStore) RecordTodoActiveCheckpoint(_ context.Context, r db.TodoRecoveryState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recorded = append(s.recorded, r)
	return nil
}

func (s *recoveryStore) ResetTodoRecoveryState(_ context.Context, todoID string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resets = append(s.resets, todoID)
	return nil
}

func (s *recoveryStore) row(id string) db.TodoRecoveryState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rows[id]
}

func TestRecordSupervisedTaskActiveCheckpointsOnlyTheTasksActiveAgent(t *testing.T) {
	h := &fakeHost{FakeBase: platformtest.NewBase(t)}
	h.SetStore(nil)
	c := New(h)
	if err := c.RecordSupervisedTaskActive(t.Context(), "task-1", "mac", "s-1", "boot-a"); err != nil {
		t.Fatalf("no store: %v", err)
	}

	st := newRecoveryStore()
	h.SetStore(st)
	for _, other := range [][3]string{{"task-2", "mac", "s-1"}, {"task-1", "mac", "s-2"}, {"task-1", "pc", "s-1"}} {
		if err := c.RecordSupervisedTaskActive(t.Context(), other[0], other[1], other[2], "boot-a"); err != nil {
			t.Fatalf("%v: %v", other, err)
		}
	}
	if len(st.recorded) != 0 {
		t.Fatalf("checkpoints of Agents that are not the task's active one: %+v", st.recorded)
	}
	h.taskErr = errors.New("to-dos unavailable")
	if err := c.RecordSupervisedTaskActive(t.Context(), "task-1", "mac", "s-1", "boot-a"); !errors.Is(err, h.taskErr) || len(st.recorded) != 0 {
		t.Fatalf("unreadable to-dos: err %v, checkpoints %+v", err, st.recorded)
	}
	h.taskErr = nil
	if err := c.RecordSupervisedTaskActive(t.Context(), "task-1", "mac", "s-1", "boot-a"); err != nil {
		t.Fatal(err)
	}
	want := db.TodoRecoveryState{TodoID: "task-1", MachineID: "mac", SessionID: "s-1", LastActiveBootEpoch: "boot-a"}
	if len(st.recorded) != 1 || st.recorded[0] != want {
		t.Fatalf("checkpoints = %+v, want %+v", st.recorded, want)
	}
}

func TestResetSupervisedTaskRecoveryResetsTheTasksCheckpoint(t *testing.T) {
	h := &fakeHost{FakeBase: platformtest.NewBase(t)}
	h.SetStore(nil)
	if err := New(h).ResetSupervisedTaskRecovery(t.Context(), "task-1"); err != nil {
		t.Fatalf("no store: %v", err)
	}
	st := newRecoveryStore()
	h.SetStore(st)
	if err := New(h).ResetSupervisedTaskRecovery(t.Context(), "task-1"); err != nil || !slices.Equal(st.resets, []string{"task-1"}) {
		t.Fatalf("resets = %v, err %v", st.resets, err)
	}
}

// interrupted is task-1's checkpoint from the boot before this one, and its session as the computer lists it now:
// interrupted by the restart.
func interrupted(t *testing.T) (*fakeHost, *recoveryStore, proto.Session) {
	t.Helper()
	h := &fakeHost{FakeBase: platformtest.NewBase(t)}
	st := newRecoveryStore(db.TodoRecoveryState{TodoID: "task-1", MachineID: "mac", SessionID: "s-1", LastActiveBootEpoch: "boot-before"})
	h.SetStore(st)
	h.SetDevices(assistantwire.Device{ID: "mac", Name: "Mac", Online: true, Reachable: true})
	session := proto.Session{MachineID: "mac", SessionID: "s-1", Status: proto.StatusInterrupted, UpdatedAt: time.Now().Add(-time.Minute)}
	return h, st, session
}

func sessionsOf(list ...proto.Session) func(context.Context, string) ([]proto.Session, error) {
	return func(_ context.Context, machine string) ([]proto.Session, error) {
		if machine != "mac" {
			return nil, assistantwire.ErrNoDevice
		}
		return list, nil
	}
}

func TestSweepReportsAnInterruptedTaskToTheSupervisorUnlessAutoResumeIsOn(t *testing.T) {
	h, st, session := interrupted(t)
	if err := New(h).Sweep(t.Context(), false, time.Now(), sessionsOf(session)); err != nil {
		t.Fatal(err)
	}
	if len(h.reports) != 1 || h.reports[0].TodoID != "task-1" || h.reports[0].OperationID == "" ||
		!strings.Contains(h.reports[0].ReportReason, "Supervisor review is required") {
		t.Fatalf("reports = %+v", h.reports)
	}
	if !slices.ContainsFunc(h.Logs(), func(l string) bool {
		return strings.Contains(l, "todo=task-1") && strings.Contains(l, "action=reported")
	}) {
		t.Fatalf("logs = %q", h.Logs())
	}
	if rec := st.row("task-1"); rec.OperationID != "" || rec.RecoveryAttempts != 0 {
		t.Fatalf("checkpoint after the report = %+v, want settled with no attempt spent", rec)
	}
}

func TestSweepResumesALiveAgentWithTheRecoveryPrompt(t *testing.T) {
	h, st, session := interrupted(t)
	var sent []map[string]any
	h.HandleCalls(func(_ context.Context, target, method string, params any) (any, error) {
		if target != "mac" || method != assistantwire.DeviceSessionSend {
			t.Errorf("call %s %s", target, method)
		}
		sent = append(sent, params.(map[string]any))
		return nil, nil
	})
	if err := New(h).Sweep(t.Context(), true, time.Now(), sessionsOf(session)); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0]["session_id"] != "s-1" || sent[0]["client_msg_id"] == "" ||
		!strings.Contains(sent[0]["text"].(string), "automatic resume attempt 1/2") {
		t.Fatalf("sends = %+v", sent)
	}
	operation := sent[0]["client_msg_id"].(string)
	if want := []string{"conv-1 routed task-1 assistant " + operation}; !slices.Equal(h.feed, want) {
		t.Fatalf("feed = %q, want %q", h.feed, want)
	}
	if len(h.reports) != 0 || len(h.resumes) != 0 {
		t.Fatalf("reports %+v, stopped resumes %q", h.reports, h.resumes)
	}
	if rec := st.row("task-1"); rec.RecoveryAttempts != 1 || rec.OperationID != "" {
		t.Fatalf("checkpoint after the resume = %+v, want one attempt spent and settled", rec)
	}
}

func TestSweepResumesAStoppedAgentThroughTheHost(t *testing.T) {
	h, st, session := interrupted(t)
	h.stopped = true
	h.HandleCalls(func(context.Context, string, string, any) (any, error) {
		t.Error("a stopped Agent was sent to as a live one")
		return nil, nil
	})
	if err := New(h).Sweep(t.Context(), true, time.Now(), sessionsOf(session)); err != nil {
		t.Fatal(err)
	}
	if len(h.resumes) != 1 || !strings.HasPrefix(h.resumes[0], "conv-1 mac/s-1 restart-recovery:") || len(h.feed) != 0 {
		t.Fatalf("stopped resumes %q, feed %q", h.resumes, h.feed)
	}
	if rec := st.row("task-1"); rec.RecoveryAttempts != 1 {
		t.Fatalf("checkpoint after the resume = %+v", rec)
	}
}

func TestSweepKeepsTheAttemptOnlyWhenAFailedSendMayHaveLanded(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		h, st, session := interrupted(t)
		h.unknown = unknown
		h.HandleCalls(func(context.Context, string, string, any) (any, error) { return nil, errors.New("send failed") })
		if err := New(h).Sweep(t.Context(), true, time.Now(), sessionsOf(session)); err == nil {
			t.Fatal("a failed send was not reported")
		}
		rec := st.row("task-1")
		if unknown && (rec.RecoveryAttempts != 1 || rec.OperationID != "") {
			t.Fatalf("a send that may have landed: checkpoint %+v, want the attempt spent", rec)
		}
		if !unknown && (rec.RecoveryAttempts != 0 || rec.OperationID == "") {
			t.Fatalf("a refused send: checkpoint %+v, want the intent and the attempt budget kept", rec)
		}
		if len(h.feed) != 0 {
			t.Fatalf("feed after a failed send: %q", h.feed)
		}
	}
}

func TestSweepLeavesATaskItMayNotRecoverNow(t *testing.T) {
	for name, set := range map[string]func(*fakeHost, *proto.Session){
		"task not ready":        func(h *fakeHost, _ *proto.Session) { h.notReady = true },
		"start on its way":      func(h *fakeHost, _ *proto.Session) { h.starting = map[string]bool{"task-1": true} },
		"open ask":              func(h *fakeHost, _ *proto.Session) { h.asked = map[string]bool{"task-1": true} },
		"computer unreachable":  func(h *fakeHost, _ *proto.Session) { h.SetDevices(assistantwire.Device{ID: "mac"}) },
		"session needs you":     func(_ *fakeHost, s *proto.Session) { s.State = proto.StateNeedsYou },
		"unresolved approval":   func(h *fakeHost, _ *proto.Session) { h.approval = map[string]bool{"mac/s-1": true} },
		"pending interactions":  func(_ *fakeHost, s *proto.Session) { s.PendingInteractions = 1 },
		"to-dos unavailable":    func(h *fakeHost, _ *proto.Session) { h.taskErr = errors.New("to-dos unavailable") },
		"inventory not read in": nil,
	} {
		t.Run(name, func(t *testing.T) {
			h, st, session := interrupted(t)
			sessions := func(context.Context, string) ([]proto.Session, error) { return nil, errors.New("not listed yet") }
			if set != nil {
				set(h, &session)
				sessions = sessionsOf(session)
			}
			h.HandleCalls(func(context.Context, string, string, any) (any, error) {
				t.Error("sent to a task the recovery may not touch now")
				return nil, nil
			})
			err := New(h).Sweep(t.Context(), true, time.Now(), sessions)
			if (err != nil) != (h.taskErr != nil) {
				t.Fatalf("sweep error %v", err)
			}
			if len(h.reports) != 0 || len(h.feed) != 0 {
				t.Fatalf("reports %+v, feed %q", h.reports, h.feed)
			}
			if rec := st.row("task-1"); rec.RecoveryAttempts != 0 || rec.OperationID != "" {
				t.Fatalf("checkpoint = %+v, want no intent and no attempt spent", rec)
			}
		})
	}
}

// The task and its asks may change between the sweep's read of its target and the resume, so the resume reads the
// to-do book and the open asks again and sends nothing to a task it may no longer recover.
func TestSweepReadsTheTaskAndItsAsksAgainBeforeItResumes(t *testing.T) {
	for name, then := range map[string]func(*fakeHost){
		"task no longer ready": func(h *fakeHost) { h.notReady = true },
		"ask opened":           func(h *fakeHost) { h.asked = map[string]bool{"task-1": true} },
	} {
		t.Run(name, func(t *testing.T) {
			h, st, session := interrupted(t)
			h.afterTaskRead = then
			h.HandleCalls(func(context.Context, string, string, any) (any, error) {
				t.Error("resumed a task the recovery may no longer recover")
				return nil, nil
			})
			if err := New(h).Sweep(t.Context(), true, time.Now(), sessionsOf(session)); err != nil {
				t.Fatal(err)
			}
			if h.afterTaskRead != nil || len(h.reports) != 0 || len(h.feed) != 0 {
				t.Fatalf("task read %t, reports %+v, feed %q", h.afterTaskRead == nil, h.reports, h.feed)
			}
			if rec := st.row("task-1"); rec.RecoveryAttempts != 0 || rec.OperationID == "" {
				t.Fatalf("checkpoint = %+v, want the intent and the attempt budget kept", rec)
			}
		})
	}
}

// A computer may list a session without its machine id: the sweep takes it as the checkpoint's computer's, so the
// approval check sees that computer's session.
func TestSweepTakesASessionListedWithoutItsComputerAsTheCheckpoints(t *testing.T) {
	for _, approval := range []bool{false, true} {
		h, st, session := interrupted(t)
		session.MachineID = ""
		if approval {
			h.approval = map[string]bool{"mac/s-1": true}
		}
		sends := 0
		h.HandleCalls(func(context.Context, string, string, any) (any, error) {
			sends++
			return nil, nil
		})
		if err := New(h).Sweep(t.Context(), true, time.Now(), sessionsOf(session)); err != nil {
			t.Fatal(err)
		}
		rec := st.row("task-1")
		if !approval && (sends != 1 || rec.RecoveryAttempts != 1) {
			t.Fatalf("no approval: %d sends, checkpoint %+v, want one resume", sends, rec)
		}
		if approval && (sends != 0 || rec.RecoveryAttempts != 0 || rec.OperationID != "") {
			t.Fatalf("an unresolved approval on mac/s-1: %d sends, checkpoint %+v, want no resume", sends, rec)
		}
	}
}

// The sweep is the manager's own work: its ledger reads and writes borrow from the background pool (#18578), whatever
// pool its caller's ctx names.
func TestSweepUsesTheBackgroundPool(t *testing.T) {
	h, st, session := interrupted(t)
	if err := New(h).Sweep(db.Control(t.Context()), false, time.Now(), sessionsOf(session)); err != nil {
		t.Fatal(err)
	}
	if len(st.pools) < 2 || slices.ContainsFunc(st.pools, func(r db.PoolRole) bool { return r != db.PoolBackground }) {
		t.Fatalf("ledger pools = %v, want only %q", st.pools, db.PoolBackground)
	}
}

// The live send runs to its own bound, not to the sweep's ctx: a sweep whose ctx ends after it picked the task (a
// shutdown) does not cut the send short.
func TestSweepSendsTheResumeBeyondTheSweepsCtx(t *testing.T) {
	h, st, session := interrupted(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	h.afterTaskRead = func(*fakeHost) { cancel() }
	var sendErrs []error
	h.HandleCalls(func(ctx context.Context, _, _ string, _ any) (any, error) {
		_, bounded := ctx.Deadline()
		if !bounded {
			t.Error("the live send has no bound")
		}
		sendErrs = append(sendErrs, ctx.Err())
		return nil, nil
	})
	if err := New(h).Sweep(ctx, true, time.Now(), sessionsOf(session)); err != nil {
		t.Fatal(err)
	}
	if len(sendErrs) != 1 || sendErrs[0] != nil || len(h.feed) != 1 {
		t.Fatalf("send ctx errors %v, feed %q, want one send on a live ctx and its feed item", sendErrs, h.feed)
	}
	if rec := st.row("task-1"); rec.RecoveryAttempts != 1 {
		t.Fatalf("checkpoint after the resume = %+v", rec)
	}
}

func TestSweepReportsASessionMissingAfterAManagerRestart(t *testing.T) {
	h, _, _ := interrupted(t)
	if err := New(h).Sweep(t.Context(), true, time.Now(), sessionsOf()); err != nil {
		t.Fatal(err)
	}
	if len(h.reports) != 1 || !strings.Contains(h.reports[0].ReportReason, "missing from its computer") {
		t.Fatalf("reports = %+v", h.reports)
	}

	h, _, _ = interrupted(t)
	h.approval = map[string]bool{"mac/s-1": true}
	if err := New(h).Sweep(t.Context(), true, time.Now(), sessionsOf()); err != nil || len(h.reports) != 0 {
		t.Fatalf("a missing session with an unresolved approval: reports %+v, err %v", h.reports, err)
	}
}

func TestSweepWithoutTheLedgerDoesNothing(t *testing.T) {
	h, _, session := interrupted(t)
	h.SetStore(nil)
	if err := New(h).Sweep(t.Context(), true, time.Now(), sessionsOf(session)); err != nil || len(h.taskReads) != 0 {
		t.Fatalf("no store: err %v, task reads %q", err, h.taskReads)
	}
}

func TestSessionReadyAsksTheHostForApprovals(t *testing.T) {
	h := &fakeHost{FakeBase: platformtest.NewBase(t), approval: map[string]bool{"mac/s-2": true}}
	d := recoveryDelivery{s: New(h)}
	for _, tc := range []struct {
		session proto.Session
		want    bool
	}{
		{proto.Session{MachineID: "mac", SessionID: "s-1", Status: proto.StatusIdle}, true},
		{proto.Session{MachineID: "mac", SessionID: "s-1", State: proto.StateNeedsYou}, false},
		{proto.Session{MachineID: "mac", SessionID: "s-2"}, false},
	} {
		if got := d.sessionReady(tc.session); got != tc.want {
			t.Errorf("sessionReady(%+v) = %t, want %t", tc.session, got, tc.want)
		}
	}
}
