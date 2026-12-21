package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/task/workspace"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

type workspaceGovernancePort struct{ s *Service }

func (p briefTodoPort) WorkspaceGovernance() modapi.WorkspaceGovernancePort {
	return workspaceGovernancePort{s: p.s}
}

// WriteError keeps the batch limit in decision errors and the task-not-found code
// on trace reads. The topology fallback would treat both as internal errors.
func (p workspaceGovernancePort) WriteError(w http.ResponseWriter, err error) {
	var badReorganization reorganizeBadRequestError
	switch {
	case errors.Is(err, modapi.ErrWorkspaceDecisionBatchSize):
		apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-tasks.workspace_decision_batch_size", i18n.Args{"limit": modapi.WorkspaceDecisionBatchLimit}))
	case errors.As(err, &badReorganization):
		apierr.Write(w, http.StatusBadRequest, err)
	case errors.Is(err, modapi.ErrWorkspaceTraceTaskNotFound):
		writeTaskNotFound(w)
	default:
		writeTopologyError(w, err)
	}
}

func (p workspaceGovernancePort) DecisionGroups(ctx context.Context) (modapi.WorkspaceDecisionGroups, error) {
	s := p.s
	if err := s.ensureTodosLoaded(ctx); err != nil {
		return modapi.WorkspaceDecisionGroups{}, errTodosUnavailable
	}
	pending, titles := s.pendingDecisionEntries(ctx, false)
	ids := make([]string, 0, len(pending))
	for _, entry := range pending {
		if !workspaceHasTaskWork(entry.todo, false) {
			ids = append(ids, entry.todo.ID)
		}
	}
	repos := s.loadOpenTodoRepositories(ctx, ids)
	tasks := pending[:0]
	asks := make(map[wireids.TodoID]assistantwire.TodoDecisionAsk, len(pending))
	for _, entry := range pending {
		id := entry.todo.ID
		if !workspaceHasTaskWork(entry.todo, len(repos[id]) > 0) {
			continue
		}
		tasks = append(tasks, entry)
		asks[wireids.TodoID(id)] = entry.ask.TodoDecisionAsk
	}
	return workspace.DecisionGroups(s.groupPendingDecisions(ctx, tasks, titles, true), asks), nil
}

func (p workspaceGovernancePort) AnswerDecision(ctx context.Context, in modapi.WorkspaceDecisionAnswer) modapi.WorkspaceDecisionResult {
	s := p.s
	item := cleanBatchDecisionItem(batchDecisionItem{
		TodoID: in.TaskID.String(), Option: in.Option, Reply: in.Reply,
		ExpectedAskID: string(in.ExpectedAskID), ExpectedAskedAt: in.ExpectedAskedAt,
	})
	out := modapi.WorkspaceDecisionResult{TaskID: assistantwire.TaskID(item.TodoID)}
	reject := func(status int, code assistantwire.WorkspaceDecisionErrorCode, err error) modapi.WorkspaceDecisionResult {
		out.Error = &assistantwire.WorkspaceDecisionFailure{Status: status, Code: code, Message: s.batchDecisionErrText(ctx, err)}
		return out
	}
	if item.TodoID == "" {
		return reject(http.StatusBadRequest, "", i18n.Err("assistant-tasks.workspace_decision_task_required"))
	}
	if item.ExpectedAskID == "" || item.ExpectedAskedAt == "" {
		return reject(http.StatusBadRequest, assistantwire.WorkspaceDecisionFenceRequired, i18n.Err("assistant-tasks.workspace_decision_fence_required"))
	}
	if err := validateBatchDecisionReply(item); err != nil {
		return reject(http.StatusBadRequest, "", err)
	}
	if err := s.ensureTodosLoaded(ctx); err != nil {
		return reject(http.StatusServiceUnavailable, "", errTodosUnavailable)
	}
	err := s.answerBatchDecision(ctx, item, p.workspaceDecisionStillPending)
	if err == nil {
		out.OK = true
		return out
	}
	if delivered := writeDelivered(err); delivered != "none" {
		return reject(http.StatusBadGateway, assistantwire.WorkspaceDecisionSendInDoubt, i18n.ErrEnglish(answerInDoubtKeys[delivered]))
	}
	status := batchDecisionErrStatus(err)
	var code assistantwire.WorkspaceDecisionErrorCode
	if status == http.StatusConflict && (errors.Is(err, errAskStale) || errors.Is(err, db.ErrTodoCompleted)) {
		code = assistantwire.WorkspaceDecisionAskStale
	}
	return reject(status, code, err)
}

func (p workspaceGovernancePort) workspaceDecisionStillPending(ctx context.Context, t Todo, _ *acceptAsk, _ batchDecisionItem) error {
	if !workspaceHasTaskWork(t, false) && len(p.s.loadOpenTodoRepositories(ctx, []string{t.ID})[t.ID]) == 0 {
		return db.ErrTodoNotFound
	}
	dismissed, err := p.s.decisionDismissed(ctx, t)
	if dismissed {
		return errAskStale
	}
	return err
}

func (p workspaceGovernancePort) Reorganize(ctx context.Context, req modapi.WorkspaceReorganizeRequest) (modapi.WorkspaceReorganizeResult, error) {
	if err := p.s.ensureTodosLoaded(ctx); err != nil {
		return modapi.WorkspaceReorganizeResult{}, errTodosUnavailable
	}
	in := todoReorganizeRequest{
		IDs: workspaceIDs[string](req.IDs), IncludeChildren: req.IncludeChildren, TransferSupervision: req.TransferSupervision,
	}
	if req.PartOf != nil {
		parent := req.PartOf.String()
		in.PartOf = &parent
	}
	if req.DirectionID != nil {
		direction := req.DirectionID.String()
		in.DirectionID = &direction
	}
	res, err := p.s.reorganizeTodos(ctx, in)
	if err != nil {
		return modapi.WorkspaceReorganizeResult{}, err
	}
	updated := make([]assistantwire.WorkspaceReorganizedTask, 0, len(res.Updated))
	for _, t := range res.Updated {
		updated = append(updated, assistantwire.WorkspaceReorganizedTask{
			ID: assistantwire.TaskID(t.ID), Title: assistantwire.TaskTitle(t.Title),
			PartOf: assistantwire.TaskID(t.PartOf), DirectionID: wireids.ConversationID(t.DirectionID),
		})
	}
	return modapi.WorkspaceReorganizeResult{Updated: updated, TransferredIDs: workspaceIDs[assistantwire.TaskID](res.TransferredIDs)}, nil
}

func (p workspaceGovernancePort) Retitle(ctx context.Context, dryRun bool) (modapi.WorkspaceRetitleResult, error) {
	return p.s.retitleTodos(ctx, dryRun)
}

func (p workspaceGovernancePort) TaskTimeline(ctx context.Context, id modapi.WorkspaceTaskID) (modapi.WorkspaceTaskTimeline, bool, error) {
	s := p.s
	if err := s.ensureTodosLoaded(ctx); err != nil {
		return modapi.WorkspaceTaskTimeline{}, false, errTodosUnavailable
	}
	t, found := s.todoNow(id.String())
	if !found {
		return modapi.WorkspaceTaskTimeline{}, false, nil
	}
	timeline, err := s.taskTimeline(ctx, t, true, false)
	if err != nil {
		s.logf("task %s: lifecycle feed: %v", id, err)
		return modapi.WorkspaceTaskTimeline{}, false, errTodosUnavailable
	}
	return timeline, true, nil
}

func (p workspaceGovernancePort) ConfirmWrite(ctx context.Context, call modapi.ToolCall, tool string) error {
	if call.Machine == "" || call.Session == "" {
		return i18n.Err("assistant-tasks.workspace_write_conversation_required")
	}
	now := time.Now().UTC()
	card := proto.Interaction{
		ID: "ix_" + randomHex(6), MachineID: call.Machine.String(), SessionID: call.Session.String(),
		Kind: proto.IxPermission, ToolName: tool, OwnerProposal: true, SessionTitle: "Persona",
		Summary: i18n.T(p.s.lang(ctx), "assistant-tasks.workspace_write_confirm"), ToolInput: json.RawMessage(call.Args),
		CreatedAt: now, ExpiresAt: now.Add(15 * time.Minute),
	}
	answer, err := p.s.ask(ctx, card)
	if err != nil {
		return err
	}
	if !validInternalAnswer(card, answer) {
		return i18n.Err("assistant-tasks.workspace_write_not_confirmed")
	}
	return nil
}
