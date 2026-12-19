package assistant

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/todo/conflict"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// planWriteScope is the scope explicitly declared on task_plan and retained on the saved plan.
type planWriteScope struct {
	WritePrefixes []string `json:"write_prefixes,omitempty"`
	ChangedFiles  []string `json:"changed_files,omitempty"`
	ForceParallel bool     `json:"force_parallel,omitempty"`
}

type plannedWriteAssignment struct {
	planID string
	scope  conflict.TaskScope
	title  string
}

type writeConflictWake struct {
	PeerTodo   string `json:"peer_todo"`
	PlanID     string `json:"plan_id"`
	PeerPlanID string `json:"peer_plan_id"`
}

func (w writeConflictWake) key() string { return w.PlanID + "|" + w.PeerPlanID }

func declaredTaskScope(t PlanTask, todoID string) conflict.TaskScope {
	if t.WriteScope == nil {
		return conflict.TaskScope{}
	}
	return conflict.TaskScope{TodoID: todoID, RepoKey: plannedTaskRepoKey(t), WritePrefixes: t.WriteScope.WritePrefixes,
		ChangedFiles: t.WriteScope.ChangedFiles, ForceParallel: t.WriteScope.ForceParallel}
}

// signalPlannedWriteConflicts advises the newly bound plan's supervisor about persisted overlapping work.
func (s *Service) signalPlannedWriteConflicts(ctx context.Context, p *TaskPlan) {
	if !hasBoundWriteScope(p) {
		return
	}
	cfg := s.settings(ctx)
	open, err := s.openWriteScopes(ctx)
	if err != nil {
		s.logf("plan %s: read active write scopes: %v", p.ID, err)
		return
	}
	for _, pair := range openWriteConflicts(open) {
		if pair.Action != conflict.ActionSerialize {
			continue
		}
		task, peer := open[pair.TodoA], open[pair.TodoB]
		if task.planID != p.ID {
			task, peer = peer, task
		}
		if task.planID != p.ID {
			continue
		}
		if t, ok := s.todoNow(task.scope.TodoID); ok && t.DoneAt == nil && !t.Cancelled() {
			wake := &writeConflictWake{PeerTodo: peer.scope.TodoID, PlanID: task.planID, PeerPlanID: peer.planID}
			s.signal(superviseSignal{Todo: t.ID, Kind: sigWriteConflict, Key: wake.key(), WriteConflict: wake,
				To: s.todoReadySupervisor(ctx, cfg, t)})
		}
	}
}

func openWriteConflicts(open map[string]plannedWriteAssignment) []conflict.PairConflict {
	scopes := make([]conflict.TaskScope, 0, len(open))
	for _, assignment := range open {
		scopes = append(scopes, assignment.scope)
	}
	return conflict.Detect(scopes)
}

func hasBoundWriteScope(p *TaskPlan) bool {
	for _, t := range p.Tasks {
		if t.TodoID != "" && t.Error == "" && t.WriteScope != nil {
			return true
		}
	}
	return false
}

func (s *Service) writeScopePlans(ctx context.Context) ([]*TaskPlan, error) {
	if st, ok := s.store().(interface {
		TaskPlansWithOpenWriteScopes(context.Context) ([]db.TaskPlanRow, error)
	}); ok {
		rows, err := st.TaskPlansWithOpenWriteScopes(ctx)
		if err != nil {
			return nil, err
		}
		plans := make([]*TaskPlan, 0, len(rows))
		for _, row := range rows {
			plans = append(plans, planFromRow(row))
		}
		return plans, nil
	}
	return s.planExecutionHistory(ctx)
}

func (s *Service) openWriteScopes(ctx context.Context) (map[string]plannedWriteAssignment, error) {
	if err := s.ensureTodosLoaded(ctx); err != nil {
		return nil, err
	}
	return s.readOpenWriteScopes(ctx)
}

// readOpenWriteScopes checks exact current execution bindings against the loaded inventory. A historical plan or
// ReuseTodo reference alone confers no write scope.
func (s *Service) readOpenWriteScopes(ctx context.Context) (map[string]plannedWriteAssignment, error) {
	plans, err := s.writeScopePlans(ctx)
	if err != nil {
		return nil, err
	}
	open := make(map[string]plannedWriteAssignment)
	seen := make(map[string]bool)
	history := s.planHistoryOnce()
	for _, p := range plans {
		if p.State != planStarted {
			continue
		}
		for _, task := range p.Tasks {
			id := task.TodoID
			if id == "" || task.WriteScope == nil || seen[id] {
				continue
			}
			seen[id] = true
			todo, ok := s.todoNow(id)
			if !ok || todo.DoneAt != nil || todo.Cancelled() || todo.StartError != "" {
				continue
			}
			assignment, err := s.currentWriteAssignment(ctx, todo, history)
			if err != nil {
				return nil, err
			}
			if assignment.scope.RepoKey != "" {
				open[id] = assignment
			}
		}
	}
	return open, nil
}

func (s *Service) currentWriteAssignment(ctx context.Context, todo Todo, history func(context.Context) ([]*TaskPlan, error)) (plannedWriteAssignment, error) {
	p, index, err := s.currentPlanAssignmentIn(ctx, todo, history)
	if errors.Is(err, errTaskNotInPlan) {
		return plannedWriteAssignment{}, nil
	}
	if err != nil {
		return plannedWriteAssignment{}, err
	}
	task := p.Tasks[index]
	if p.State != planStarted || task.Error != "" {
		return plannedWriteAssignment{}, nil
	}
	return plannedWriteAssignment{planID: p.ID, scope: declaredTaskScope(task, todo.ID), title: task.Title}, nil
}

// planWriteScopeConflicts is the immediate task_plan advisory, before approval or dispatch.
func (s *Service) planWriteScopeConflicts(ctx context.Context, planned []PlanTask) string {
	labels := make(map[string]string, len(planned))
	plannedIDs := make(map[string]bool, len(planned))
	skipExisting := make(map[string]bool, len(planned))
	scopes := make([]conflict.TaskScope, 0, len(planned))
	for i, task := range planned {
		id := task.ReuseTodo
		if id == "" {
			id = fmt.Sprintf("planned:%d", i+1)
		}
		skipExisting[task.ReuseTodo], skipExisting[task.Continues] = true, true
		scope := declaredTaskScope(task, id)
		if scope.RepoKey == "" {
			continue
		}
		plannedIDs[id] = true
		if task.ReuseTodo == "" {
			labels[id] = fmt.Sprintf("planned #%d (%s)", i+1, task.Title)
		} else {
			labels[id] = fmt.Sprintf("%s (%s)", id, task.Title)
		}
		scopes = append(scopes, scope)
	}
	if len(scopes) == 0 {
		return ""
	}
	open, err := s.openWriteScopes(ctx)
	if err != nil {
		s.logf("task plan: read active write scopes: %v", err)
	}
	for id, assignment := range open {
		if !skipExisting[id] {
			scopes = append(scopes, assignment.scope)
			labels[id] = fmt.Sprintf("%s (%s)", id, assignment.title)
		}
	}
	var pairs []conflict.PairConflict
	for _, pair := range conflict.Detect(scopes) {
		if plannedIDs[pair.TodoA] || plannedIDs[pair.TodoB] {
			pairs = append(pairs, pair)
		}
	}
	return formatPlannedWriteScopeConflicts(pairs, labels)
}

// recheckWriteConflict reads the two exact execution bindings so a closed task, replacement plan, or changed workspace
// cannot leave a stale advisory in the outbox. The saved declarations also let a restarted manager recheck a queued wake.
func (s *Service) recheckWriteConflict(ctx context.Context, g superviseSignal) (conflict.PairConflict, Todo, error) {
	wake := g.WriteConflict
	if wake == nil || g.Key != wake.key() {
		return conflict.PairConflict{}, Todo{}, nil
	}
	own, ownOpen := s.todoNow(g.Todo)
	peer, peerOpen := s.todoNow(wake.PeerTodo)
	if !ownOpen || own.DoneAt != nil || own.Cancelled() || !peerOpen || peer.DoneAt != nil || peer.Cancelled() {
		return conflict.PairConflict{}, Todo{}, nil
	}
	history := s.planHistoryOnce()
	first, err := s.currentWriteAssignment(ctx, own, history)
	if err != nil || first.planID != wake.PlanID {
		return conflict.PairConflict{}, Todo{}, err
	}
	second, err := s.currentWriteAssignment(ctx, peer, history)
	if err != nil || second.planID != wake.PeerPlanID {
		return conflict.PairConflict{}, Todo{}, err
	}
	for _, pair := range conflict.Detect([]conflict.TaskScope{first.scope, second.scope}) {
		if pair.Action == conflict.ActionSerialize {
			return pair, peer, nil
		}
	}
	return conflict.PairConflict{}, Todo{}, nil
}

func plannedTaskRepoKey(t PlanTask) string {
	if strings.TrimSpace(t.Repo) != "" {
		if key := normalizeConflictRepoPathKey(t.Machine, t.Repo); key != "" {
			return key
		}
	}
	if t.WorkspaceResolved != nil && strings.TrimSpace(t.WorkspaceResolved.Path) != "" {
		machine := t.WorkspaceResolved.Machine
		if strings.TrimSpace(machine) == "" {
			machine = t.Machine
		}
		if key := normalizeConflictRepoPathKey(machine, t.WorkspaceResolved.Path); key != "" {
			return key
		}
	}
	if dir := strings.TrimSpace(taskRunDir(t)); dir != "" {
		if key := normalizeConflictRepoPathKey(t.Machine, dir); key != "" {
			return key
		}
	}
	return ""
}

func normalizeConflictRepoPathKey(machine, dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	cleaned := proto.NodeClean(dir)
	if cleaned == "" || cleaned == "." {
		return ""
	}
	machine = strings.ToLower(strings.TrimSpace(machine))
	if machine == "" {
		return cleaned
	}
	return machine + ":" + cleaned
}

func formatPlannedWriteScopeConflicts(conflicts []conflict.PairConflict, labels map[string]string) string {
	if len(conflicts) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\nWrite-scope conflicts (same repository):")
	for _, c := range conflicts {
		labelA := c.TodoA
		if l := labels[c.TodoA]; l != "" {
			labelA = l
		}
		labelB := c.TodoB
		if l := labels[c.TodoB]; l != "" {
			labelB = l
		}
		var details []string
		if len(c.StaticOverlaps) > 0 {
			details = append(details, "static overlaps: "+strings.Join(c.StaticOverlaps, ", "))
		}
		if len(c.RuntimeFiles) > 0 {
			details = append(details, "runtime files: "+strings.Join(c.RuntimeFiles, ", "))
		}
		var guidance string
		switch c.Action {
		case conflict.ActionWarnOverridden:
			guidance = "static overlap explicitly allowed via force_parallel"
		default:
			if c.Layer == conflict.LayerRuntime || c.Layer == conflict.LayerBoth {
				guidance = "runtime file intersection detected; downgrade to serial execution/merge (force_parallel does not override runtime intersections)"
			} else {
				guidance = "recommend running serially or setting force_parallel=true if write scopes are actually disjoint"
			}
		}
		fmt.Fprintf(&b, "\n- %s <-> %s [repo=%s, layer=%s, action=%s] (%s): %s",
			labelA, labelB, c.RepoKey, c.Layer, c.Action, strings.Join(details, "; "), guidance)
	}
	return b.String()
}
