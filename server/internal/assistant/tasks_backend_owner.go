package assistant

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/launch/launchadapt"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/task/planproposal"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/wireids"
)

type ownerBackendTodoKey struct{}

type backendStartInput struct {
	StartID     string `json:"start_id"`
	OperationID string `json:"operation_id"`
	Host        string `json:"host,omitempty"`
	Launcher    string `json:"launcher,omitempty"`
	Prompt      string `json:"prompt,omitempty"`
}

func (s *Service) startOwnerBackendPlan(w http.ResponseWriter, r *http.Request) {
	planproposal.New(planProposalHost{s, s, s}).HandleOwnerBackendStart(w, r)
}

func (s *Service) ownerBackendPlan(ctx context.Context, id string, in backendStartInput) (*TaskPlan, error) {
	planID, digest := "plan_"+taskworkspace.Hash([]string{id, in.StartID})[:32], taskworkspace.Hash(in)
	p, err := s.loadPlan(ctx, planID)
	if errors.Is(err, errPlanNotFound) {
		todo, ok, err := s.todo(ctx, id)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, taskworkspace.Failure("not_found", "plan", in.OperationID, "", "")
		}
		named, err := s.managedWorkspace().Plan(ctx, id, in.OperationID)
		if err != nil {
			return nil, err
		}
		conversation := firstNonEmpty(supervisorOf(todo), todo.Origin, s.settings(ctx).Main)
		if _, err = s.reusableTodo(ctx, conversation, id, false); err != nil {
			return nil, err
		}
		callerPermission := "" // this entry point has no permission field: the caller named none
		task := PlanTask{Title: todo.Title, Prompt: firstNonEmpty(strings.TrimSpace(in.Prompt), todo.Notes, todo.Title), Machine: named.Source.MachineID, Launcher: in.Launcher,
			CallerPermission: &callerPermission, ReuseTodo: id, BackendStartDigest: digest, Workspace: &TaskWorkspace{Mode: workspaceBackend, Backend: &BackendWorkspaceSelection{OperationID: in.OperationID, Host: in.Host}}}
		if err = s.resolveBackendTask(ctx, &task); err != nil {
			return nil, err
		}
		now := time.Now().UTC()
		p = &TaskPlan{ID: planID, Conversation: conversation, Tasks: []PlanTask{task}, State: planOpen, CreatedAt: now, UpdatedAt: now}
		if err = s.savePlan(ctx, p); err != nil {
			prior, readErr := s.loadPlan(ctx, planID)
			if readErr != nil {
				return nil, err
			}
			p = prior
		}
	} else if err != nil {
		return nil, err
	}
	if len(p.Tasks) != 1 || p.Tasks[0].BackendStartDigest != digest {
		return nil, taskworkspace.Failure("operation_conflict", "start", in.OperationID, "", "")
	}
	if p.State != planOpen {
		return p, nil
	}
	started, err := s.startPlan(ctx, planID, nil, false)
	if errors.Is(err, errPlanNotOpen) {
		return s.loadPlan(ctx, planID)
	}
	return started, err
}

// planProposalHost bridges assistant.Service onto task/planproposal's narrow Host interface.
type planProposalHost struct {
	platform.Routes
	platform.Request
	s *Service
}

var _ planproposal.Host = planProposalHost{}

func (h planProposalHost) ProposeTaskPlan(ctx context.Context, req assistantwire.TaskPlanProposalExec) (assistantwire.TaskPlanProposalResult, error) {
	return h.s.proposeTodoPlan(ctx, req)
}
func (h planProposalHost) LoadPlanForProposal(ctx context.Context, id string, lang i18n.Lang) (assistantwire.ProposedPlanView, bool, error) {
	p, err := h.s.loadPlan(ctx, id)
	if errors.Is(err, errPlanNotFound) {
		return assistantwire.ProposedPlanView{}, false, nil
	}
	if err != nil {
		return assistantwire.ProposedPlanView{}, false, err
	}
	raw, err := json.Marshal(h.s.planWithSpace(ctx, h.s.planWithSuggestion(ctx, p, lang)))
	v := assistantwire.ProposedPlanView{Plan: assistantwire.SerializedTaskPlan(raw), Origin: p.Origin, Conversation: p.Conversation}
	if len(p.Tasks) == 1 {
		v.TodoID, v.Digest = wireids.TodoID(p.Tasks[0].ReuseTodo), p.Tasks[0].ProposalDigest
	}
	return v, true, err
}
func (h planProposalHost) ConversationHiddenFromExtension(ctx context.Context, conv string) bool {
	return h.s.feedHiddenFromExtension(ctx, conv)
}
func (h planProposalHost) StartOwnerBackendPlan(ctx context.Context, id, startID, operationID, host, launcher, prompt string) (json.RawMessage, error) {
	p, err := h.s.ownerBackendPlan(context.WithValue(ownerStart(ctx), ownerBackendTodoKey{}, id), id, backendStartInput{StartID: startID, OperationID: operationID, Host: host, Launcher: launcher, Prompt: prompt})
	if err != nil {
		return nil, err
	}
	return json.Marshal(p)
}
func (h planProposalHost) WriteBackendWorkspaceError(w http.ResponseWriter, err error) {
	backendWorkspaceError(w, err)
}

// proposeTodoPlan validates eligibility, dispatch guards, launch resolution, privacy, and persists an open TaskPlan.
// Proposals never auto-start Agents; only explicit owner Start can launch work on the to-do.
func (s *Service) proposeTodoPlan(ctx context.Context, req assistantwire.TaskPlanProposalExec) (assistantwire.TaskPlanProposalResult, error) {
	if err := s.ensureTodosLoaded(ctx); err != nil {
		return assistantwire.TaskPlanProposalResult{}, errTodosUnavailable
	}
	todoID, planID := string(req.TodoID), string(req.PlanID)
	todo, ok, err := s.todo(ctx, todoID)
	if err != nil {
		return assistantwire.TaskPlanProposalResult{}, err
	}
	if !ok {
		return assistantwire.TaskPlanProposalResult{}, planproposal.NewFailure(http.StatusNotFound, "todo_not_found", "todo not found")
	}
	conv := supervisorOf(todo)
	if conv == "" && todo.DirectionID != "" && s.supervisionRoleOf(ctx, todo.DirectionID).IsLeader() {
		conv = todo.DirectionID
	}
	if conv = firstNonEmpty(conv, todo.Origin, s.settings(ctx).Main); conv == "" {
		return assistantwire.TaskPlanProposalResult{}, planproposal.NewFailure(http.StatusConflict, "no_supervisor", "no supervising conversation is available for this to-do")
	}
	if req.FromExtension && s.feedHiddenFromExtension(ctx, conv) {
		return assistantwire.TaskPlanProposalResult{}, planproposal.NewFailure(http.StatusNotFound, "todo_not_found", "todo not found")
	}
	convMachine := s.conversationMachine(ctx, conv, "")
	if err := cmp.Or(s.guardRefusal(ctx, convMachine, conv, "task_plan"), s.dispatchToolGuard(ctx, convMachine, conv, "task_plan")); err != nil {
		return assistantwire.TaskPlanProposalResult{}, planproposal.NewFailure(http.StatusForbidden, "dispatch_refused", err.Error())
	}
	checkCtx := ctx
	if todo.Origin == "" && supervisorOf(todo) == "" {
		checkCtx = context.WithValue(ownerStart(ctx), ownerBackendTodoKey{}, todoID)
	}
	if _, err := s.reusableTodo(checkCtx, conv, todoID, false); err != nil {
		return assistantwire.TaskPlanProposalResult{}, planproposal.NewFailure(http.StatusConflict, "todo_not_eligible", err.Error())
	}
	task, err := s.buildProposedPlanTask(ctx, checkCtx, convMachine, conv, todo, req)
	if err != nil {
		return assistantwire.TaskPlanProposalResult{}, err
	}
	tasks := []PlanTask{task}
	s.applyPlanPrivacy(ctx, convMachine, conv, tasks)
	now := time.Now().UTC()
	p := &TaskPlan{ID: planID, Conversation: conv, Origin: req.Origin, Tasks: tasks, State: planOpen, CreatedAt: now, UpdatedAt: now}
	if err := s.savePlan(ctx, p); err != nil {
		prior, readErr := s.loadPlan(ctx, planID)
		if readErr != nil {
			return assistantwire.TaskPlanProposalResult{}, err
		}
		if len(prior.Tasks) != 1 || prior.Tasks[0].ReuseTodo != todoID || prior.Tasks[0].ProposalDigest != req.Digest || prior.Origin != req.Origin {
			return assistantwire.TaskPlanProposalResult{}, planproposal.NewFailure(http.StatusConflict, "idempotency_conflict", "idempotency_key was already used with a different task plan proposal")
		}
		raw, mErr := json.Marshal(s.planWithSpace(ctx, s.planWithSuggestion(ctx, prior, s.lang(ctx))))
		return assistantwire.TaskPlanProposalResult{Plan: assistantwire.SerializedTaskPlan(raw), Replayed: true}, mErr
	}
	s.appendPlanFeed(ctx, conv, p, now)
	presented := s.planWithSpace(ctx, s.planWithSuggestion(ctx, p, s.lang(ctx)))
	s.broadcastEvent(ctx, assistantwire.TaskPlanEvent[*TaskPlan]{Type: assistantwire.TaskPlanChanged, Plan: presented})
	s.scheduleOpenPlanSuspectedRefresh(p.Conversation)
	s.logf("task plan %s: proposed by %s for todo %s (conversation %s, open for owner start)", p.ID, cmp.Or(req.Origin, "owner"), todoID, conv)
	raw, err := json.Marshal(presented)
	return assistantwire.TaskPlanProposalResult{Plan: assistantwire.SerializedTaskPlan(raw)}, err
}

func (s *Service) buildProposedPlanTask(ctx, checkCtx context.Context, convMachine, conv string, todo Todo, req assistantwire.TaskPlanProposalExec) (PlanTask, error) {
	emptyPerm := ""
	task := PlanTask{
		Title: firstNonEmpty(req.Title, todo.Title), Prompt: firstNonEmpty(req.Prompt, todo.Notes, todo.Title), Context: req.Context, Goal: clip(oneLine(req.Goal), 300),
		DoneWhen: cleanDoneWhen(req.DoneWhen), OutOfBounds: cleanDoneWhen(req.OutOfBounds), ExpectMinutes: req.ExpectMinutes, Cwd: req.Cwd, Machine: req.Machine, MachinePolicy: req.MachinePolicy,
		PlacementConstraints: req.PlacementConstraints, Pool: req.Pool, Tier: req.Tier, Launcher: req.Launcher, Runtime: req.Runtime, Channel: req.Channel, Model: req.Model, Effort: req.Effort,
		Speed: req.Speed, Host: req.Host, Readonly: req.Readonly, OwnerStep: req.OwnerStep, Role: "worker", ReuseTodo: string(req.TodoID), ReservedTodoID: string(req.TodoID), Origin: req.Origin,
		ProposalDigest: req.Digest, CallerPermission: &emptyPerm,
	}
	if req.Workspace != nil {
		task.Workspace = &TaskWorkspace{Mode: req.Workspace.Mode, Existing: req.Workspace.Existing, Queue: req.Workspace.Queue, Branch: req.Workspace.Branch}
	}
	bad := func(err error) (PlanTask, error) {
		return PlanTask{}, planproposal.NewFailure(http.StatusBadRequest, "invalid_input", err.Error())
	}
	if err := cmp.Or(s.enforceReadonlyRole(ctx, &task, map[string]rolePolicyLookup{})); err != nil {
		return bad(err)
	}
	task.normalizeReadonlyPermission(readonlyModeOf(s.settings(ctx)))
	if task.Pool != "" {
		if err := s.applyTaskPool(ctx, &task); err != nil {
			return bad(err)
		}
	}
	if err := cmp.Or(s.normalizePlacementConstraints(ctx, &task), s.normalizeDispatchWorkspace(ctx, convMachine, conv, &task), models.CheckStartHostName(task.Host), task.normalizeMachinePolicy()); err != nil {
		return bad(err)
	}
	if task.Title == "" || task.Prompt == "" || (task.Cwd == "" && !task.scratchWorkspace() && !task.spaceWorkspace()) {
		return bad(errors.New("title, prompt, and cwd (or scratch workspace) are required"))
	}
	if err := s.takeOver(checkCtx, conv, &task, true); err != nil {
		return PlanTask{}, planproposal.NewFailure(http.StatusConflict, "todo_not_eligible", err.Error())
	}
	if err := s.resolveProposedTaskMachine(ctx, conv, &task); err != nil {
		return bad(err)
	}
	task.RequestGate = s.planRequestGate(task)
	contract := taskContract{WorkMode: req.WorkMode, CompletionMode: req.CompletionMode}
	origin := briefRecord{StartedBy: cmp.Or(req.Origin, briefByOwner), Conversation: conv}
	if req.FromExtension {
		origin.Trigger = "extension"
	}
	tasks := []PlanTask{task}
	if err := s.planBriefsFromOrigin(ctx, convMachine, conv, tasks, &origin, contract); err != nil {
		return bad(err)
	}
	return tasks[0], nil
}

// resolveProposedTaskMachine runs Persona Core's unified launch.Resolve / start_defaults and workspace checks.
func (s *Service) resolveProposedTaskMachine(ctx context.Context, conv string, task *PlanTask) error {
	if task.Machine == "" {
		if s.autoTaskUsesAssistantWorkspace(ctx, task) {
			return i18n.Err("rpc-errors.agent_assistant_workspace")
		}
		if err := s.checkPlanDirectory(ctx, *task); err != nil {
			return err
		}
		draftIn := assistantwire.LaunchDraftInput{Pool: task.Pool, Workdir: task.Cwd, Host: task.Host, Preset: task.Tier, Runtime: task.Runtime, Channel: task.Channel, Launcher: task.Launcher, Model: task.Model, Effort: task.Effort, Speed: task.Speed, Capability: task.Capability, LegacyPermissionMode: task.Permission, ReadonlyWork: task.Readonly}
		return s.models().PreflightTaskDraft(ctx, models.LaunchResolveReq{Draft: draftIn, Lang: s.lang(ctx), Space: s.taskDispatchSpace(ctx, conv)})
	}
	if !s.placeTask(ctx, task) {
		return fmt.Errorf("unknown machine %q (machines: %s)", task.Machine, s.machineIDs(ctx))
	}
	fitMachine, fitOK := s.machineByName(ctx, task.Machine)
	if fitOK && assistantWorkspace(fitMachine, task.Cwd) {
		return i18n.Err("rpc-errors.agent_assistant_workspace")
	}
	if err := s.preflightPlacementMachineVerdict(ctx, task, task.Machine, true); err != nil {
		return err
	}
	var targetPtr *Device
	if fitOK {
		targetPtr = &fitMachine
	}
	resolved, _, fit, params, err := s.resolvePlanTask(ctx, task, launchadapt.DraftFromTaskPlan, nil, targetPtr)
	if err != nil {
		return err
	}
	if err := models.CheckHostLauncher(params, fit); err != nil {
		return err
	}
	if resolved.SwappedLauncher() {
		task.Launcher, task.Model, task.Effort = cmp.Or(resolved.LegacyLauncher, resolved.Runtime), resolved.EffectiveModel(), resolved.Effort
	}
	if fitOK && !models.StartTakesModes(fit.Agent) {
		if err := models.StartModesRefused(cmp.Or(task.Launcher, resolved.LegacyLauncher, resolved.Runtime), fit.Agent, "", task.Effort); err != nil {
			return err
		}
	}
	if task.Permission == "" && (!fitOK || models.StartTakesModes(fit.Agent)) {
		task.Permission = s.taskPermission(ctx, task.Machine, map[string]string{})
	}
	if err := s.resolveTaskWorkspace(ctx, task); err != nil {
		return err
	}
	s.resolveTaskRepo(ctx, task)
	return nil
}
