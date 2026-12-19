package inboxview

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	todoproj "github.com/nwverse/persona/server/internal/assistant/todo/projection"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// TaskWorkspaceProgressStore batch-reads rolling task progress rows from task_workspace_tasks.
type TaskWorkspaceProgressStore interface {
	ListTaskWorkspaceProgress(context.Context, []string) (map[string]db.TaskWorkspaceProgressRow, error)
}

// DirectionRef snapshots one direction entry for read-time owning-leader resolution.
type DirectionRef struct {
	id        string
	name      string
	machineID wireids.MachineID
	sessionID wireids.SessionID
	outside   bool
	ended     bool
}

// NewDirectionRef constructs a DirectionRef for OwnerDirectory.
func NewDirectionRef(id, name string, machineID wireids.MachineID, sessionID wireids.SessionID, outside, ended bool) DirectionRef {
	return DirectionRef{
		id:        strings.TrimSpace(id),
		name:      strings.TrimSpace(name),
		machineID: machineID,
		sessionID: sessionID,
		outside:   outside,
		ended:     ended,
	}
}

// TaskOwnerHints carries the Core Task ownership pointers used to resolve the owning leader or lane
// and the latest Core Task progress timestamp used to detect stale workspace progress snapshots.
type TaskOwnerHints struct {
	directionID       string
	supervisorID      string
	originID          string
	agentMachineID    wireids.MachineID
	agentSessionID    wireids.SessionID
	coreProgressAt    time.Time
	coreProgressKnown bool
}

// NewTaskOwnerHints constructs TaskOwnerHints from a Core Task's ownership fields and primary active agent.
func NewTaskOwnerHints(directionID, supervisorID, originID string, agentMachineID wireids.MachineID, agentSessionID wireids.SessionID) TaskOwnerHints {
	return TaskOwnerHints{
		directionID:    strings.TrimSpace(directionID),
		supervisorID:   strings.TrimSpace(supervisorID),
		originID:       strings.TrimSpace(originID),
		agentMachineID: agentMachineID,
		agentSessionID: agentSessionID,
	}
}

// WithCoreProgressAt attaches the latest Core Task progress timestamp used to suppress stale workspace snapshots.
func (h TaskOwnerHints) WithCoreProgressAt(at time.Time) TaskOwnerHints {
	if !at.IsZero() {
		h.coreProgressAt = at.UTC()
	} else {
		h.coreProgressAt = time.Time{}
	}
	return h
}

// TaskHintsFromFacts builds TaskOwnerHints from a Core Task's projected facts, own view, own wait,
// summary, direction ID, and primary active agent.
func TaskHintsFromFacts(
	directionID string,
	agentMachineID wireids.MachineID,
	agentSessionID wireids.SessionID,
	facts *todoproj.Facts,
	view assistantwire.TodoSummary,
	wait *assistantwire.TodoWait,
	task assistantwire.TaskSummary,
) TaskOwnerHints {
	var sup, origin string
	if facts != nil {
		origin = facts.Origin
		if facts.Supervision != nil {
			sup = facts.Supervision.Supervisor
		}
	}
	hints := NewTaskOwnerHints(directionID, sup, origin, agentMachineID, agentSessionID).
		WithCoreProgressAt(CoreTaskProgressAt(facts, view, wait, task))
	hints.coreProgressKnown = true
	return hints
}

// CoreTaskProgressAt computes the latest durable Core Task progress or status-update timestamp from
// in-memory projection facts, own view, own wait, and task summary. It excludes generic metadata
// edits (facts.UpdatedAt except for the narrow external ledgerWait fallback), volatile in-memory
// session StateSince timestamps (Hub restarts and user read-receipt transitions), silent parked
// background polls, and polling/read timestamps (PRStatus.CheckedAt, OtherPRs[].CheckedAt, SeenAt).
func CoreTaskProgressAt(
	facts *todoproj.Facts,
	view assistantwire.TodoSummary,
	wait *assistantwire.TodoWait,
	task assistantwire.TaskSummary,
) time.Time {
	var best time.Time
	advance := func(at time.Time) {
		if !at.IsZero() && at.After(best) {
			best = at
		}
	}
	advancePtr := func(at *time.Time) {
		if at != nil {
			advance(*at)
		}
	}
	advanceIfDurable := func(at time.Time) {
		if !isVolatileSessionStateSince(facts, at) {
			advance(at)
		}
	}

	advanceIfDurable(view.Since)
	hasDurableWaitSince := false
	if wait != nil && !wait.Since.IsZero() && !isVolatileSessionStateSince(facts, wait.Since) {
		advance(wait.Since)
		hasDurableWaitSince = true
	}
	advanceIfDurable(taskIdleSince(task))
	if facts == nil {
		if best.IsZero() {
			return time.Time{}
		}
		return best.UTC()
	}

	advance(facts.RuntimeAt)
	if facts.StartWait != nil {
		advance(facts.StartWait.Since)
	}
	advance(facts.StartQueuedAt)
	advance(facts.OrphanSince)
	if facts.Ask != nil {
		advance(facts.Ask.AskedAt)
	}
	advancePtr(facts.ReopenedAt)
	advancePtr(facts.RestoredAt)
	if facts.Delivery != nil {
		advance(facts.Delivery.At)
	}
	if facts.ExternalRun != nil {
		advance(facts.ExternalRun.UpdatedAt)
	}
	if sv := facts.Supervision; sv != nil {
		hasParkedReviewAt := false
		for _, rv := range sv.Reviews {
			advance(rv.At)
			if rv.Verdict == "parked" && !rv.At.IsZero() {
				hasParkedReviewAt = true
			}
		}
		// Silent parked background polls refresh sv.UpdatedAt without real task progress, while
		// entering or re-entering parked appends a "parked" review (and wakes leave "parked").
		if !(sv.State == "parked" && sv.Parked != nil && (hasParkedReviewAt || hasDurableWaitSince)) {
			advance(sv.UpdatedAt)
		}
		advancePtr(sv.PendingSince)
		advancePtr(sv.FollowedUpAt)
		if sv.Progress != nil {
			advance(sv.Progress.At)
		}
	}
	for _, a := range facts.Agents {
		if a.StartError == "" {
			advancePtr(a.LinkedAt)
		}
		advancePtr(a.ReleasedAt)
		advancePtr(a.DismissedAt)
		if a.ReleasedAt != nil || a.DismissedAt != nil || a.StartError != "" {
			continue
		}
		for i := range facts.Sessions {
			s := &facts.Sessions[i]
			if s.MachineID == a.MachineID && s.SessionID == a.SessionID {
				if !s.Archived && !s.IsDeleted() {
					advance(sessionDurableProgressAt(s))
				}
				break
			}
		}
	}
	// ledgerWait in todo/projection/wait.go does not store a separate waiting_since timestamp
	// and instead records an external wait by updating todos.updated_at.
	if task.Phase == assistantwire.CoreTaskPhaseWaiting &&
		facts.WaitingKind == string(assistantwire.TodoJourneyWaitingExternal) &&
		(wait == nil || (wait.Since.IsZero() && wait.Kind == assistantwire.TodoWaitKindExternalEvent &&
			wait.WaitingOn == "" && wait.URL == "" && wait.HandoffTodoID == "")) {
		advance(facts.UpdatedAt)
	}
	if best.IsZero() {
		return time.Time{}
	}
	return best.UTC()
}

func sessionDurableProgressAt(s *proto.Session) time.Time {
	var best time.Time
	advance := func(at time.Time) {
		if !at.IsZero() && at.After(best) {
			best = at
		}
	}
	advance(s.UpdatedAt)
	if s.ActivityAt != nil {
		advance(*s.ActivityAt)
	}
	if s.Work != nil {
		advance(s.Work.TurnAt)
	}
	return best
}

// isVolatileSessionStateSince reports whether at matches a session's in-memory StateSince while
// strictly exceeding that session's durable progress timestamps (UpdatedAt, ActivityAt, Work.TurnAt).
func isVolatileSessionStateSince(facts *todoproj.Facts, at time.Time) bool {
	if facts == nil || at.IsZero() {
		return false
	}
	for i := range facts.Sessions {
		s := &facts.Sessions[i]
		if !s.StateSince.IsZero() && s.StateSince.Equal(at) {
			durable := sessionDurableProgressAt(s)
			if durable.IsZero() || at.After(durable) {
				return true
			}
		}
	}
	return false
}

// EffectiveWorkspaceProgress returns ws with its rolling progress snapshot cleared when the Core
// Task is terminal or has recorded newer progress than ws.ProgressAt. Lane routing pointers
// (LaneMachineID, LaneSessionID) are always preserved.
func EffectiveWorkspaceProgress(
	task assistantwire.TaskSummary,
	ws db.TaskWorkspaceProgressRow,
	coreProgressAt time.Time,
) db.TaskWorkspaceProgressRow {
	return effectiveWorkspaceProgressAt(task, ws, latestTime(coreProgressAt, taskIdleSince(task)))
}

func effectiveWorkspaceProgressForHints(
	task assistantwire.TaskSummary,
	ws db.TaskWorkspaceProgressRow,
	hints TaskOwnerHints,
) db.TaskWorkspaceProgressRow {
	if hints.coreProgressKnown {
		return effectiveWorkspaceProgressAt(task, ws, hints.coreProgressAt)
	}
	return EffectiveWorkspaceProgress(task, ws, hints.coreProgressAt)
}

func effectiveWorkspaceProgressAt(
	task assistantwire.TaskSummary,
	ws db.TaskWorkspaceProgressRow,
	coreAt time.Time,
) db.TaskWorkspaceProgressRow {
	if isTerminalTaskPhase(task.Phase) {
		clearWorkspaceProgress(&ws)
		return ws
	}
	if !ws.ProgressAt.IsZero() && !coreAt.IsZero() && coreAt.After(ws.ProgressAt) {
		clearWorkspaceProgress(&ws)
	}
	return ws
}

func clearWorkspaceProgress(ws *db.TaskWorkspaceProgressRow) {
	ws.ProgressState = ""
	ws.ProgressSummary = ""
	ws.ProgressOn = ""
	ws.ProgressAt = time.Time{}
}

func latestTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func taskIdleSince(task assistantwire.TaskSummary) time.Time {
	if task.Idle == nil {
		return time.Time{}
	}
	return task.Idle.Since
}

// OwnerDirectory resolves a task's owning leader name and target session in memory without extra I/O.
type OwnerDirectory struct {
	directions       map[string]DirectionRef
	inactive         map[string]bool
	inactivePairs    map[string]bool
	defaultMachineID wireids.MachineID
	mainName         string
	mainMachineID    wireids.MachineID
	mainSessionID    wireids.SessionID
}

// NewOwnerDirectory builds an OwnerDirectory from active direction records and main conversation defaults.
// Outside and ended directions are recorded as inactive so fallback paths never point to them.
func NewOwnerDirectory(refs []DirectionRef, mainName string, mainMachineID wireids.MachineID, mainSessionID wireids.SessionID) OwnerDirectory {
	dirs := make(map[string]DirectionRef, len(refs))
	inactive := make(map[string]bool)
	for _, ref := range refs {
		if ref.id == "" {
			continue
		}
		if ref.outside || ref.ended {
			inactive[ref.id] = true
			continue
		}
		dirs[ref.id] = ref
	}
	return OwnerDirectory{
		directions:    dirs,
		inactive:      inactive,
		mainName:      strings.TrimSpace(mainName),
		mainMachineID: mainMachineID,
		mainSessionID: mainSessionID,
	}
}

// PopulateOwnerDirectory builds an OwnerDirectory from archived IDs, non-hidden deleted (id, machine) pairs,
// direction records, and remaining leader names, marking archived and deleted entries inactive.
func PopulateOwnerDirectory(
	mainName string,
	mainMachine, defaultMachine wireids.MachineID,
	mainSession wireids.SessionID,
	archivedIDs []string,
	deletedPairs [][2]string,
	sameMachine func(a, b string) bool,
	dirs []DirectionRef,
	leaderNames map[string]string,
) OwnerDirectory {
	archived := make(map[string]bool, len(archivedIDs))
	for _, id := range archivedIDs {
		archived[id] = true
	}
	gone := make(map[string][]string, len(deletedPairs))
	for _, pair := range deletedPairs {
		gone[pair[0]] = append(gone[pair[0]], pair[1])
	}
	isDeleted := func(id, host string) bool {
		return slices.ContainsFunc(gone[id], func(m string) bool {
			return m == "" || host == "" || (sameMachine != nil && sameMachine(m, host)) || m == host
		})
	}
	refs := make([]DirectionRef, 0, len(dirs)+len(leaderNames))
	seen := make(map[string]bool, len(dirs))
	for _, d := range dirs {
		seen[d.id] = true
		d.ended = d.ended || archived[d.id] || isDeleted(d.id, string(d.machineID))
		refs = append(refs, d)
	}
	for id, name := range leaderNames {
		if !seen[id] {
			ended := archived[id] || isDeleted(id, string(defaultMachine))
			refs = append(refs, NewDirectionRef(id, name, defaultMachine, wireids.SessionID(id), false, ended))
		}
	}
	dir := NewOwnerDirectory(refs, mainName, mainMachine, mainSession).
		WithDefaultMachine(defaultMachine).WithInactive(archivedIDs...)
	for id, machines := range gone {
		for _, m := range machines {
			dir = dir.WithInactivePair(wireids.MachineID(m), wireids.SessionID(id))
		}
	}
	return dir
}

// WithDefaultMachine sets the fallback machine ID for non-main leader conversations whose record omits one.
func (d OwnerDirectory) WithDefaultMachine(machineID wireids.MachineID) OwnerDirectory {
	d.defaultMachineID = machineID
	return d
}

// WithInactive marks additional conversation IDs (e.g. archived or machine-less deletions) as ineligible for routing.
func (d OwnerDirectory) WithInactive(ids ...string) OwnerDirectory {
	if len(ids) == 0 {
		return d
	}
	nextInactive := make(map[string]bool, len(d.inactive)+len(ids))
	for id := range d.inactive {
		nextInactive[id] = true
	}
	for _, raw := range ids {
		if id := strings.TrimSpace(raw); id != "" {
			nextInactive[id] = true
		}
	}
	nextDirs := make(map[string]DirectionRef, len(d.directions))
	for id, ref := range d.directions {
		if !nextInactive[id] {
			nextDirs[id] = ref
		}
	}
	d.directions = nextDirs
	d.inactive = nextInactive
	return d
}

// WithInactivePair marks one machine-scoped conversation (e.g. a deleted workspace lane) as ineligible for routing.
func (d OwnerDirectory) WithInactivePair(machineID wireids.MachineID, sessionID wireids.SessionID) OwnerDirectory {
	sid := strings.TrimSpace(string(sessionID))
	if sid == "" {
		return d
	}
	mid := strings.TrimSpace(string(machineID))
	if mid == "" {
		return d.WithInactive(sid)
	}
	next := make(map[string]bool, len(d.inactivePairs)+1)
	for k := range d.inactivePairs {
		next[k] = true
	}
	next[mid+"\x00"+sid] = true
	d.inactivePairs = next
	return d
}

func (d OwnerDirectory) isInactive(mid wireids.MachineID, sid wireids.SessionID) bool {
	s := strings.TrimSpace(string(sid))
	if s == "" {
		return false
	}
	if d.inactive[s] {
		return true
	}
	if m := strings.TrimSpace(string(mid)); m != "" && d.inactivePairs[m+"\x00"+s] {
		return true
	}
	return false
}

// Resolve picks the owning leader display name and (machine_id, session_id) in strict priority order:
//  1. direction_id, supervision.supervisor, or origin matching an active non-outside direction;
//  2. task_workspace_tasks.(lane_machine_id, lane_session_id) when both are non-empty and active;
//  3. active non-failed task agent when both IDs are non-empty and active;
//  4. configured main conversation when both IDs are non-empty and active.
//
// Resolve always enforces (machineID == "") == (sessionID == "") so clients never receive a half-pair link.
func (d OwnerDirectory) Resolve(hints TaskOwnerHints, ws db.TaskWorkspaceProgressRow) (string, wireids.MachineID, wireids.SessionID) {
	finish := func(name string, mid wireids.MachineID, sid wireids.SessionID) (string, wireids.MachineID, wireids.SessionID) {
		if mid == "" || sid == "" {
			return name, "", ""
		}
		return name, mid, sid
	}
	nameFor := func(sid wireids.SessionID) string {
		if dir, ok := d.directions[string(sid)]; ok {
			return dir.name
		}
		if d.mainSessionID != "" && sid == d.mainSessionID {
			return d.mainName
		}
		return ""
	}
	for _, cand := range [...]string{hints.directionID, hints.supervisorID, hints.originID} {
		if cand == "" || d.inactive[cand] {
			continue
		}
		if dir, ok := d.directions[cand]; ok {
			machineID := cmp.Or(dir.machineID, d.defaultMachineID, d.mainMachineID)
			sessionID := cmp.Or(dir.sessionID, wireids.SessionID(dir.id))
			if d.isInactive(machineID, sessionID) {
				continue
			}
			return finish(dir.name, machineID, sessionID)
		}
	}
	laneMachine := wireids.MachineID(strings.TrimSpace(ws.LaneMachineID))
	laneSession := wireids.SessionID(strings.TrimSpace(ws.LaneSessionID))
	if laneMachine != "" && laneSession != "" && !d.isInactive(laneMachine, laneSession) {
		return finish(nameFor(laneSession), laneMachine, laneSession)
	}
	if hints.agentMachineID != "" && hints.agentSessionID != "" && !d.isInactive(hints.agentMachineID, hints.agentSessionID) {
		return finish(nameFor(hints.agentSessionID), hints.agentMachineID, hints.agentSessionID)
	}
	if d.mainMachineID != "" && d.mainSessionID != "" && !d.isInactive(d.mainMachineID, d.mainSessionID) {
		return finish(d.mainName, d.mainMachineID, d.mainSessionID)
	}
	return "", "", ""
}

// TaskBatch holds one batched read of Core Task summaries, optional Task Workspace progress rows,
// and owning-leader context for Inbox read-time projection.
type TaskBatch struct {
	tasks    map[string]assistantwire.TaskSummary
	personal map[string]assistantwire.InboxLinkedPersonalTodo
	progress map[string]db.TaskWorkspaceProgressRow
	hints    map[string]TaskOwnerHints
	owners   OwnerDirectory
}

// NewTaskBatch constructs a Core-only TaskBatch with no Task Workspace progress rows.
func NewTaskBatch(
	tasks map[string]assistantwire.TaskSummary,
	personal map[string]assistantwire.InboxLinkedPersonalTodo,
) TaskBatch {
	return TaskBatch{tasks: tasks, personal: personal}
}

// WithProgress attaches batched Task Workspace progress rows and leader resolution data to the batch.
func (b TaskBatch) WithProgress(
	progress map[string]db.TaskWorkspaceProgressRow,
	hints map[string]TaskOwnerHints,
	owners OwnerDirectory,
) TaskBatch {
	b.progress = progress
	b.hints = hints
	b.owners = owners
	return b
}

// AttachWorkspaceProgress loads optional task workspace progress rows when st is non-nil
// and attaches them with hints and owners to batch.
func AttachWorkspaceProgress(
	ctx context.Context,
	st TaskWorkspaceProgressStore,
	batch TaskBatch,
	listedIDs []string,
	hints map[string]TaskOwnerHints,
	owners OwnerDirectory,
	logf func(string, ...any),
) TaskBatch {
	if len(listedIDs) == 0 {
		return batch
	}
	var progress map[string]db.TaskWorkspaceProgressRow
	if st != nil {
		if p, err := st.ListTaskWorkspaceProgress(ctx, listedIDs); err != nil {
			if logf != nil {
				logf("inbox: read task workspace progress: %v", err)
			}
		} else {
			progress = p
		}
	}
	return batch.WithProgress(progress, hints, owners)
}
