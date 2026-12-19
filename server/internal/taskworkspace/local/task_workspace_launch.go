package local

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/taskworkspace"
)

type backendLaunchKey struct{}

type sessionReply struct {
	Session *proto.Session `json:"session"`
}

type Launch struct {
	executor     *Executor
	use          string
	taskDispatch bool
	pinned       bool
}

func LaunchFrom(ctx context.Context) *Launch {
	b, _ := ctx.Value(backendLaunchKey{}).(*Launch)
	return b
}

func (b *Launch) CwdMismatch() error {
	j := &b.executor.journal
	return taskworkspace.Failure("result_mismatch", "start", j.OperationID, "", j.Plan.RootPath)
}

// Persist the intent before the first command can reach the terminal or runtime.
// A lost response or a crashed node cannot authorize a second command.
func (b *Launch) BeforeDispatch(expectedID string) error {
	if b.executor.journal.Launch != nil {
		return nil // A resume keeps the original session and use.
	}
	b.executor.journal.Launch = &taskworkspace.Launch{UseID: b.use, ExpectedSessionID: expectedID, TaskDispatch: b.taskDispatch}
	if err := b.executor.save(); err != nil {
		b.executor.journal.Launch = nil
		return err
	}
	return nil
}

// ClearConfirmedClosedLaunch releases a fresh launch receipt once its newly
// created tab has been positively closed and no live session remains. A pinned
// resume or send never clears the committed launch receipt.
func (b *Launch) ClearConfirmedClosedLaunch(id string) error {
	if b == nil || b.pinned || b.executor.journal.Launch == nil {
		return nil
	}
	if id == "" {
		id = b.executor.journal.Launch.ExpectedSessionID
	}
	return b.executor.RejectLaunch(id, true)
}

func (e *Executor) startSession(ctx context.Context, req taskworkspace.Request, params json.RawMessage) (any, error) {
	j := &e.journal
	problem := func(code string, causes ...error) (any, error) {
		p := taskworkspace.Failure(code, "start", j.OperationID, "", j.Plan.RootPath)
		for _, cause := range causes {
			if cause != nil {
				if re, ok := errors.AsType[*rpc.Error](cause); ok && re.Code != "" && !strings.HasPrefix(re.Message, re.Code+":") {
					p.Reason = re.Code + ": " + re.Message
				} else {
					p = p.WithReason(cause)
				}
				break
			}
		}
		return taskworkspace.Record{Error: p}, nil
	}
	if !strings.HasPrefix(req.UseID, "launch_") || j.State != "ready" || j.Cleanup != nil || !slices.Contains(j.Uses, req.UseID) {
		return problem("not_ready")
	}
	var in struct {
		Cwd       string `json:"cwd"`
		Resume    string `json:"resume_session_id"`
		Workspace string `json:"workspace_id"`
		InPane    string `json:"in_pane"`
		Task      string `json:"task_id"`
		Launcher  string `json:"launcher"`
		Async     bool   `json:"async"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, err
	}
	if in.Cwd != j.Plan.RootPath || in.Resume != "" || in.InPane != "" || in.Async ||
		!req.TaskDispatch && (in.Workspace != "" || in.Task != "") {
		return problem("invalid_input")
	}
	if j.Launch != nil {
		if j.Launch.UseID == req.UseID {
			if observed := e.ObservedLaunch(ctx); observed != nil {
				return sessionReply{observed}, nil
			}
			if e.launchStopped(ctx) {
				j.Launch = nil
				if err := e.save(); err != nil {
					return nil, err
				}
			}
		}
		if j.Launch != nil {
			return problem("operation_unknown")
		}
	}
	if !e.owned(j.Plan.RootPath) {
		return problem("identity_mismatch")
	}
	for i := range j.Repositories {
		repo := &j.Repositories[i]
		if code := e.inspect(ctx, repo); code != "" {
			return taskworkspace.Record{Error: taskworkspace.Failure(code, "start", j.OperationID, repo.RepoID, repo.Path)}, nil
		}
	}
	if !req.TaskDispatch && e.n.host.DesktopLauncher(in.Launcher) {
		return problem("unsupported")
	}
	b := &Launch{executor: e, use: req.UseID, taskDispatch: req.TaskDispatch}
	ctx = b.Context(ctx)
	s, out, err := e.n.host.StartSession(ctx, params)
	if err != nil {
		if p, ok := errors.AsType[*taskworkspace.Problem](err); ok {
			return taskworkspace.Record{Error: p}, nil
		}
		if rpcCode(err) == "backend_workspace_unsupported" {
			return problem("unsupported")
		}
		if b.taskDispatch && j.Launch != nil && j.Launch.SessionID != "" {
			return nil, err // Desktop creation can succeed before its prompt is accepted.
		}
		if j.Launch != nil && (e.n.host.StartFailed(err) || rpcCode(err) == "backend_workspace_start_refused") {
			j.Launch = nil
			if saveErr := e.save(); saveErr != nil {
				return nil, saveErr
			}
			if isPreservedStartRefusal(err) {
				return nil, err
			}
			return problem("engine_start_failed")
		}
		if j.Launch != nil {
			if observed := e.ObservedLaunch(ctx); observed != nil {
				return sessionReply{observed}, nil
			}
			return problem("operation_unknown", err)
		}
		return nil, err
	}
	if s == nil || s.SessionID == "" {
		return problem("operation_unknown")
	}
	if j.Launch == nil {
		return problem("operation_unknown")
	}
	if err := e.RecordLaunchSession(s.SessionID); err != nil {
		return nil, err
	}
	if filepath.Clean(s.Cwd) != j.Plan.RootPath {
		return problem("result_mismatch")
	}
	if s.StartError != "" {
		return problem("engine_start_failed")
	}
	if s.Starting && !b.taskDispatch {
		return problem("operation_unknown")
	}
	return out, nil
}

func (e *Executor) RecordLaunchSession(id string) error {
	if err := e.rememberLaunch(id); err != nil {
		return err
	}
	e.journal.Launch.SessionID = id
	return e.save()
}

// A verified close makes the Use retryable. When a session ID exists, keep it
// in the session index so an independent resume cannot bypass the receipt and
// reopen the rejected start. Never write an empty ID into the session index.
func (e *Executor) RejectLaunch(id string, closed bool) error {
	if !closed {
		if id == "" {
			return nil
		}
		return e.RecordLaunchSession(id)
	}
	if id != "" {
		if err := e.rememberLaunch(id); err != nil {
			return err
		}
	}
	if e.journal.Launch == nil {
		return nil
	}
	previous := e.journal.Launch
	e.journal.Launch = nil
	if err := e.save(); err != nil {
		e.journal.Launch = previous
		return err
	}
	return nil
}

// isPreservedStartRefusal reports coded start refusals whose user-facing reason
// should reach the hub card intact instead of being replaced with generic engine_start_failed (#21106).
func isPreservedStartRefusal(err error) bool {
	switch rpcCode(err) {
	case proto.CodeAgyPoolFull, proto.CodeAgyUpgrading, proto.CodeAgyColdStartTimeout,
		proto.CodeAgyStartTimeout, proto.CodeAgyIncompatible, proto.CodeAgyMCPUnavailable,
		proto.CodeWorkspaceStartInFlight, proto.CodeWorkspaceSessionActive:
		return true
	default:
		return false
	}
}

// Reconcile the exact identity named before dispatch or returned by the engine.
// When an engine assigns its own session ID after dispatch (for example, Antigravity
// ACP) and the start RPC timed out before returning it, a unique live runtime session
// running in this dedicated task workspace root is reconciled to the launch receipt (#21106).
func (e *Executor) ObservedLaunch(ctx context.Context) *proto.Session {
	l := e.journal.Launch
	id := l.SessionID
	if id == "" {
		id = l.ExpectedSessionID
	}
	if id == "" {
		if !l.TaskDispatch {
			return nil
		}
		var match *proto.Session
		for _, row := range e.n.host.Sessions(ctx) {
			if row.Assistant || row.Starting || row.Archived || row.StartError != "" || row.Cwd != e.journal.Plan.RootPath {
				continue
			}
			if cid := strings.TrimSpace(row.CreationID()); cid != "" && cid != e.journal.Plan.Source.TodoID {
				continue
			}
			if row.SourceKind != proto.SourceRuntime && !row.StartedByPersona {
				continue
			}
			switch row.Status {
			case proto.StatusWorking, proto.StatusIdle, proto.StatusBlocked, proto.StatusDone:
				if match != nil {
					return nil // ambiguous: stay fail-closed
				}
				cp := row
				match = &cp
			}
		}
		if match != nil && match.SessionID != "" {
			if e.RecordLaunchSession(match.SessionID) != nil {
				return nil
			}
			return match
		}
		return nil
	}
	for _, row := range e.n.host.Sessions(ctx) {
		if row.SessionID != id || row.Starting || row.Archived || row.StartError != "" {
			continue
		}
		if host.ParsePane(row.PaneID).Kind == host.Orca {
			cwd, live := e.n.host.AgentCwd(ctx, id, row.PaneID)
			if !live {
				continue
			}
			row.Cwd = cwd
		}
		if row.Cwd != e.journal.Plan.RootPath {
			continue
		}
		switch row.Status {
		case proto.StatusWorking, proto.StatusIdle, proto.StatusBlocked, proto.StatusDone:
			if l.SessionID == "" {
				if e.RecordLaunchSession(id) != nil {
					return nil
				}
			}
			return &row
		}
	}
	return nil
}

// A disconnected engine or an empty inventory alone cannot release a checkout.
func (e *Executor) launchStopped(ctx context.Context) bool {
	l := e.journal.Launch
	if l == nil {
		return true
	}
	confirmedStarted := l.SessionID != ""
	id := l.SessionID
	if id == "" {
		id = l.ExpectedSessionID
	}
	if id == "" {
		return false
	}
	return e.n.host.LaunchStopped(ctx, e.journal.Plan.RootPath, id, confirmedStarted)
}

func rpcCode(err error) string {
	if re, ok := errors.AsType[*rpc.Error](err); ok {
		return re.Code
	}
	return ""
}

func (b *Launch) Context(ctx context.Context) context.Context {
	return context.WithValue(ctx, backendLaunchKey{}, b)
}

func (e *Executor) Launch(use string, task, pinned bool) *Launch {
	return &Launch{executor: e, use: use, taskDispatch: task, pinned: pinned}
}
func (e *Executor) RecordedLaunch() *taskworkspace.Launch { return e.journal.Launch }
func (b *Launch) Root() string                            { return b.executor.journal.Plan.RootPath }
func (b *Launch) Repositories() []taskworkspace.Instance  { return b.executor.journal.Repositories }
func (b *Launch) TaskDispatch() bool                      { return b.taskDispatch }
func (b *Launch) Fresh() bool                             { return !b.pinned && b.executor.journal.Launch != nil }
func (b *Launch) RecordLaunchSession(id string) error     { return b.executor.RecordLaunchSession(id) }
func (b *Launch) RejectLaunch(id string, closed bool) error {
	return b.executor.RejectLaunch(id, closed)
}
