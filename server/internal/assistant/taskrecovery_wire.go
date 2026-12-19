package assistant

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/task/recovery"
	todoruntime "github.com/nwverse/persona/server/internal/assistant/todo/runtime"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The restart recovery's side of the root package (internal/assistant/task/recovery): the component and its Host,
// what the recovery reads of the to-do book, the asks, the starts on their way and the supervisor's wakes and a
// stopped Agent's resume, each answered in values, and the root's names for the recovery that the supervision sweep,
// the task starts, the reviews and the to-do tools, which #19908's lane owns, and the root's tests call.

// taskRecoveryOf is the Service's restart recovery (internal/assistant/task/recovery). It holds no state, so each use
// makes it on the Service, a Service a test builds as a literal too, and the move adds no field; it is no Service
// method, so the move adds none either.
func taskRecoveryOf(s *Service) *recovery.Component { return recovery.New(taskRecoveryHost{s, s}) }

// runtimeBootEpoch is stable for the lifetime of this manager, including in-place restarts.
func (s *Service) runtimeBootEpoch() string {
	if p := s.recoveryBootEpoch.Load(); p != nil {
		return *p
	}
	epoch := "boot_" + randomHex(8)
	s.recoveryBootEpoch.CompareAndSwap(nil, &epoch)
	return *s.recoveryBootEpoch.Load()
}

// supervisedTaskRecoveryEnabled serves the review and completion callers during graduation.
func (*Service) supervisedTaskRecoveryEnabled(context.Context) bool { return true }

// RecordSupervisedTaskActive checkpoints a linked, supervised Agent that is observed working.
func (s *Service) RecordSupervisedTaskActive(ctx context.Context, todoID, machineID, sessionID, boot string) error {
	return taskRecoveryOf(s).RecordSupervisedTaskActive(ctx, todoID, machineID, sessionID, boot)
}

func (s *Service) ResetSupervisedTaskRecovery(ctx context.Context, todoID string) error {
	return taskRecoveryOf(s).ResetSupervisedTaskRecovery(ctx, todoID)
}

// runRestartRecovery is one restart recovery sweep with cfg's policy, reading each machine's session list once into
// lists, which the rest of the supervision sweep reads too.
func (s *Service) runRestartRecovery(ctx context.Context, cfg Settings, now time.Time, lists machineSessions) error {
	return taskRecoveryOf(s).Sweep(ctx, cfg.restartAutoResumeOn(), now, func(ctx context.Context, machine string) ([]proto.Session, error) {
		list, read := lists[machine]
		if !read {
			list.list, list.err = s.sessions(ctx, machine)
			lists[machine] = list
		}
		return list.list, list.err
	})
}

// taskRecoveryHost is the restart recovery's Host: the Service it forwards to, held in a field (platform_host.go says
// why).
type taskRecoveryHost struct {
	platform.Base
	s *Service
}

var _ recovery.Host = taskRecoveryHost{}

func (h taskRecoveryHost) BootEpoch() string { return h.s.runtimeBootEpoch() }

func (h taskRecoveryHost) ActiveAgent(ctx context.Context, todoID, machine, session string) (bool, error) {
	t, ok, err := h.s.todo(ctx, todoID)
	if err != nil || !ok {
		return false, err
	}
	return activeRecoveryAgent(t, machine, session), nil
}

func (h taskRecoveryHost) Task(ctx context.Context, rec db.TodoRecoveryState) (string, bool, error) {
	t, ok, err := h.s.todo(ctx, rec.TodoID)
	if err != nil || !ok {
		return "", false, err
	}
	return t.Origin, recoveryTaskReady(t, rec), nil
}

func (h taskRecoveryHost) TaskNow(rec db.TodoRecoveryState) (string, bool) {
	t, ok := h.s.todoNow(rec.TodoID)
	if !ok {
		return "", false
	}
	return t.Origin, recoveryTaskReady(t, rec)
}

func (h taskRecoveryHost) OpenAsks(ctx context.Context) map[string]bool {
	asks := h.s.todoAsks(ctx)
	ids := make(map[string]bool, len(asks))
	for id := range asks {
		ids[id] = true
	}
	return ids
}

func (h taskRecoveryHost) TaskStartOnWay(id string) bool { return h.s.taskStartOnWay(id) }

func (h taskRecoveryHost) SessionUnresolvedApproval(c proto.Session) bool {
	return h.s.sessionUnresolvedApproval(c)
}

func (h taskRecoveryHost) SessionReceipt(ctx context.Context, to todoruntime.Transport) (bool, error) {
	return h.s.todoSessionReceipt(ctx, to)
}

func (h taskRecoveryHost) ReportToSupervisor(ctx context.Context, rec db.TodoRecoveryState) error {
	return h.s.enqueueTodoWake(ctx, superviseSignal{
		Todo: rec.TodoID, Kind: sigRecovered, Key: rec.OperationID,
		Machine: rec.MachineID, Session: rec.SessionID, Detail: rec.ReportReason,
	})
}

func (h taskRecoveryHost) ResumeStopped(ctx context.Context, origin, machine string, session proto.Session, params map[string]any, prompt string) (bool, error) {
	if !stoppedAgent(session) {
		return false, nil
	}
	device, ok := h.s.device(ctx, machine)
	if !ok || !device.Reachable {
		return true, rpc.NotSent(machineOffline(device.Name))
	}
	const why = "a Persona manager or computer restart interrupted this supervised task"
	if err := h.s.resumeAllowed(ctx, origin, device, session, why, nil, resumeReview{}); err != nil {
		return true, rpc.NotSent(err)
	}
	_, err := h.s.resumeAndSend(ctx, origin, device, session, params, why, prompt, "", nil)
	return true, err
}

func (h taskRecoveryHost) LiveSendWait() time.Duration { return liveSendWait }

func (h taskRecoveryHost) SendUnknown(err error) bool { return sendUnknown(err) }

func (h taskRecoveryHost) AppendFeedOnce(ctx context.Context, id, conversation, kind, ref string, body any) (bool, error) {
	return h.s.appendFeedOnce(ctx, id, conversation, kind, ref, body)
}

// recoveryTaskReady: rec's Agent is still t's active supervised Agent, and t's supervision waits on nothing: no review
// state, no wait, no pending plan, no check that needs the owner or is done, no progress reported done.
func recoveryTaskReady(t Todo, rec db.TodoRecoveryState) bool {
	return activeRecoveryAgent(t, rec.MachineID, rec.SessionID) &&
		t.Supervision.state(t) == "" && t.Supervision.Waits == nil && !t.planPending &&
		(t.Check == nil || t.Check.Verdict != verdictNeedsUser && t.Check.Verdict != verdictDone) &&
		(t.Supervision.Progress == nil || t.Supervision.Progress.Kind != "done")
}

func activeRecoveryAgent(t Todo, machine, session string) bool {
	if t.DoneAt != nil || t.Cancelled() || t.Supervision == nil || t.Supervision.State == reviewAccepted ||
		t.Supervision.State == reviewParked || strings.TrimSpace(t.Origin) == "" {
		return false
	}
	a, linked := findActiveLinkedAgent(t, machine, session)
	return linked && !strings.EqualFold(strings.TrimSpace(a.Source), "manual") &&
		slices.ContainsFunc(t.Supervision.DoneWhen, func(criterion string) bool { return strings.TrimSpace(criterion) != "" })
}

func findActiveLinkedAgent(t Todo, machine, session string) (TodoAgent, bool) {
	for _, a := range t.Agents {
		if a.active() && a.MachineID == machine && a.SessionID == session {
			return a, true
		}
	}
	return TodoAgent{}, false
}
