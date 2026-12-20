package rolepipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/answerlang"
	"github.com/nwverse/persona/server/internal/assistant/dispatchcap"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// Clone copies a pipeline document through its JSON form, so concurrent readers and writers never share slices.
func Clone(p *assistantwire.RolePipeline) *assistantwire.RolePipeline {
	if p == nil {
		return nil
	}
	b, _ := json.Marshal(p)
	var out assistantwire.RolePipeline
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return &out
}

// SummaryOf projects the durable document into the compact form a to-do carries.
func SummaryOf(p *assistantwire.RolePipeline) *assistantwire.RolePipelineSummary {
	if p == nil {
		return nil
	}
	// A sent-back stage and its finding are an active rework signal, not history: once the rework passes and the
	// pipeline waits in pending review, the compact rail must show every stage done and no failing review.
	reworkActive := p.State == assistantwire.RolePipelineStateRework || p.State == assistantwire.RolePipelineStateNeedsUser
	sentBack := map[int]bool{}
	var reworkFinding string
	if reworkActive {
		if n := len(p.Reworks); n > 0 {
			last := p.Reworks[n-1]
			sentBack[last.FromStage] = true
			if len(last.Findings) > 0 {
				reworkFinding = last.Findings[0]
			}
		}
	}
	live := p.State == assistantwire.RolePipelineRunning || p.State == assistantwire.RolePipelineStateRework || p.State == assistantwire.RolePipelineReady
	stages := make([]assistantwire.RolePipelineSummaryStage, len(p.Stages))
	for i, st := range p.Stages {
		done := i < p.Current
		if (p.State == assistantwire.RolePipelinePendingReview || p.State == assistantwire.RolePipelineCompleted) && i == p.Current {
			done = true
		}
		seats := make([]assistantwire.RolePipelineSummarySeat, 0, len(st.VerifySeats))
		for _, seat := range st.VerifySeats {
			state := seat.State
			if state == "" || !state.Valid() {
				state = assistantwire.RolePipelineSeatStatePending
			}
			seats = append(seats, assistantwire.RolePipelineSummarySeat{Role: seat.Role, State: state})
		}
		runtime := st.Runtime
		if st.PersonalAgent != nil {
			runtime = "personal_agent"
		}
		stages[i] = assistantwire.RolePipelineSummaryStage{ID: st.ID, Kind: st.Kind, Role: st.Role, Runtime: runtime,
			Done: done, Current: live && i == p.Current, SentBack: sentBack[i], VerifySeats: seats}
	}
	lastHead := ""
	for i := len(p.StageHeads) - 1; i >= 0; i-- {
		if p.StageHeads[i] != "" {
			lastHead = p.StageHeads[i]
			break
		}
	}
	lastArtifact := ""
	for i := len(p.Attempts) - 1; i >= 0; i-- {
		a := &p.Attempts[i]
		if lastHead == "" {
			lastHead = a.Head
		}
		if lastArtifact == "" {
			lastArtifact = a.ArtifactRef
		}
	}
	lastFinding := reworkFinding
	if n := len(p.Attempts); n > 0 && p.State == assistantwire.RolePipelineNeedsUser {
		if last := p.Attempts[n-1]; last.Kind == assistantwire.RoleReceiptBlocked && last.StageIndex == p.Current && last.Summary != "" {
			lastFinding = textfmt.ClipRunes(textfmt.OneLine(last.Summary), 200)
		}
	}
	var lastSwap *assistantwire.RolePipelineSummarySwap
	if len(p.HotSwaps) > 0 {
		h := p.HotSwaps[len(p.HotSwaps)-1]
		lastSwap = &assistantwire.RolePipelineSummarySwap{FromRole: h.FromRole, ToRole: h.ToRole}
	}
	return &assistantwire.RolePipelineSummary{State: p.State, Current: p.Current, Total: len(p.Stages),
		ReworkRounds: p.ReworkRounds, MaxReworkRounds: p.MaxReworkRounds, Stages: stages,
		LastHead: lastHead, LastArtifact: lastArtifact, LastFinding: lastFinding, LastSwap: lastSwap,
		UpdatedAt: p.UpdatedAt}
}

// FinalPassed follows the current state. A valid request for changes also has an accepted receipt.
func FinalPassed(p *assistantwire.RolePipeline) bool {
	return p != nil && (p.State == assistantwire.RolePipelinePendingReview || p.State == assistantwire.RolePipelineCompleted)
}

// Active reports whether a persisted pipeline governs the task (anything except cancelled).
func Active(p *assistantwire.RolePipeline) bool {
	return p != nil && p.State != assistantwire.RolePipelineCancelled
}

type roundAgent struct {
	MachineID, SessionID, Source string
	LinkedAt                     time.Time
}

type RoundAgent = roundAgent

type roundReview struct {
	At          time.Time
	Invalidates bool
}

type RoundReview = roundReview

type roundState struct {
	Done                                     bool
	ReopenedAt, ResumedAt, SentAfterReviewAt *time.Time
	Agents                                   []RoundAgent
}

type RoundState = roundState

// BuildRoundState derives the round validity facts from the to-do's timestamps, review history, and agents.
func BuildRoundState(done bool, reopenedAt, resumedAt, followedUpAt *time.Time, reviews []RoundReview, agents []RoundAgent) RoundState {
	st := RoundState{Done: done, ReopenedAt: reopenedAt, ResumedAt: resumedAt, Agents: agents}
	var latest, invalidated time.Time
	for _, r := range reviews {
		if r.At.After(latest) {
			latest = r.At
		}
		if r.Invalidates && r.At.After(invalidated) {
			invalidated = r.At
		}
	}
	if !invalidated.IsZero() {
		st.SentAfterReviewAt = &invalidated
	}
	if followedUpAt != nil && followedUpAt.Truncate(time.Microsecond).After(latest.Truncate(time.Microsecond)) &&
		(st.SentAfterReviewAt == nil || followedUpAt.Truncate(time.Microsecond).After(st.SentAfterReviewAt.Truncate(time.Microsecond))) {
		st.SentAfterReviewAt = followedUpAt
	}
	return st
}

// newWorkBoundaryError does not unwrap its cause, so storage timeouts are never misclassified as node sendUnknown.
type newWorkBoundaryError struct{ cause error }

func (e *newWorkBoundaryError) Error() string {
	return fmt.Sprintf("nothing was started: could not persist the new-work boundary (%v); try again", e.cause)
}

func NewWorkBoundaryErr(cause error) error { return &newWorkBoundaryError{cause: cause} }
func IsNewWorkBoundaryErr(err error) bool {
	_, ok := errors.AsType[*newWorkBoundaryError](err)
	return ok
}

// SendNeedsBoundary reports whether sending to (mid, sid) must first persist a new-work boundary for p.
func SendNeedsBoundary(p *assistantwire.RolePipeline, st RoundState, mid, sid string) bool {
	if p == nil || p.State == assistantwire.RolePipelineCancelled {
		return false
	}
	if CurrentActive(p, st) {
		agent := RoundAgent{MachineID: mid, SessionID: sid}
		for _, a := range st.Agents {
			if a.MachineID == mid && a.SessionID == sid {
				agent = a
				break
			}
		}
		if OwnsAgent(p, agent) {
			return false
		}
	}
	return true
}

// ClampAfter ensures a timestamp is strictly after every given bound at microsecond precision.
func ClampAfter(now time.Time, bounds ...*time.Time) time.Time {
	for _, b := range bounds {
		if b != nil && !b.IsZero() && !now.Truncate(time.Microsecond).After(b.Truncate(time.Microsecond)) {
			now = b.Truncate(time.Microsecond).Add(time.Microsecond)
		}
	}
	return now
}

// BoundaryTime computes a new-work boundary strictly after prior bounds, pipeline creation,
// final pass receipts, and every recorded review at microsecond precision.
func BoundaryTime(now time.Time, p *assistantwire.RolePipeline, reviews []RoundReview, priors ...*time.Time) time.Time {
	bounds := make([]*time.Time, 0, len(reviews)+len(priors)+2)
	bounds = append(bounds, priors...)
	if p != nil {
		if !p.CreatedAt.IsZero() {
			created := p.CreatedAt
			bounds = append(bounds, &created)
		}
		if passed, ok := FinalPassedAt(p); ok {
			bounds = append(bounds, &passed)
		}
	}
	for i := range reviews {
		at := reviews[i].At
		bounds = append(bounds, &at)
	}
	return ClampAfter(now.UTC(), bounds...)
}

// IsCurrent reports whether p still governs the task's current round (active, final-passed, or blocked post-reopen).
func IsCurrent(p *assistantwire.RolePipeline, st RoundState) bool {
	return CurrentActive(p, st) || CurrentFinalPassed(p, st) ||
		p != nil && p.State == assistantwire.RolePipelineNeedsUser && afterMicros(p.CreatedAt, st.ReopenedAt)
}

// CheckReplace refuses overwriting a current-round pipeline that already holds receipts, deliveries, or a live turn.
func CheckReplace(prev *assistantwire.RolePipeline, st RoundState) error {
	if prev != nil && prev.State != assistantwire.RolePipelineCancelled && IsCurrent(prev, st) &&
		(prev.Delivery != nil || len(prev.Attempts) > 0 || prev.PersonalTurn != nil) {
		return fmt.Errorf("%w: it already has receipts; cancel it first", ErrConflict)
	}
	return nil
}

// ReadonlyCloseBlocked reports whether a persisted pipeline prevents an empty investigation closeout on a readonly task.
func ReadonlyCloseBlocked(p *assistantwire.RolePipeline, st RoundState, collabOn, forPark bool) bool {
	if p == nil {
		return false
	}
	if !collabOn {
		return true
	}
	return !(CurrentFinalPassed(p, st) || forPark && CurrentActive(p, st))
}

// SeatsToRelease returns the verification seats recorded on p's current stage, if any.
func SeatsToRelease(p *assistantwire.RolePipeline) []assistantwire.RolePipelineVerifySeat {
	if p == nil || p.Current < 0 || p.Current >= len(p.Stages) {
		return nil
	}
	return p.Stages[p.Current].VerifySeats
}

// RevisionOf returns p's revision, or zero when p is nil.
func RevisionOf(p *assistantwire.RolePipeline) int64 {
	if p == nil {
		return 0
	}
	return p.Revision
}

// DecodeRow unmarshals a persisted pipeline JSON body and attaches its revision.
func DecodeRow(raw []byte, rev int64) (*assistantwire.RolePipeline, error) {
	var p assistantwire.RolePipeline
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	p.Revision = rev
	return &p, nil
}

// FillMissing copies loaded pipeline clones into dst for ids not already cached.
func FillMissing(dst, loaded map[string]*assistantwire.RolePipeline) map[string]*assistantwire.RolePipeline {
	if len(loaded) == 0 {
		return dst
	}
	if dst == nil {
		dst = map[string]*assistantwire.RolePipeline{}
	}
	for id, p := range loaded {
		if dst[id] == nil {
			dst[id] = Clone(p)
		}
	}
	return dst
}

// ApplyMemoryCAS stores p in an in-memory pipeline map when expected revision matches.
func ApplyMemoryCAS(dst map[string]*assistantwire.RolePipeline, p *assistantwire.RolePipeline, expected int64) (map[string]*assistantwire.RolePipeline, error) {
	if dst == nil {
		dst = map[string]*assistantwire.RolePipeline{}
	}
	cur := dst[string(p.TodoID)]
	if expected == 0 && cur != nil || expected != 0 && (cur == nil || cur.Revision != expected) {
		return dst, ErrConflict
	}
	p.Revision = expected + 1
	dst[string(p.TodoID)] = Clone(p)
	return dst, nil
}

// CancelManual transitions a running, rework, ready, or blocked pipeline to cancelled.
func CancelManual(p *assistantwire.RolePipeline) bool {
	if p == nil || p.State == assistantwire.RolePipelinePendingReview || p.State == assistantwire.RolePipelineCompleted || p.State == assistantwire.RolePipelineCancelled {
		return false
	}
	p.State, p.PersonalTurn = assistantwire.RolePipelineCancelled, nil
	return true
}

// ApplyHotSwap records a resolved non-personal hot-swap on p and caps history at 20 entries.
func ApplyHotSwap(p *assistantwire.RolePipeline, idx int, from assistantwire.CollaborationRoleSlug, in assistantwire.RolePipelineHotSwapRequest, role assistantwire.CollaborationRole, reason string, now time.Time) {
	st := &p.Stages[idx]
	st.Launcher, st.Runtime, st.Model = cmpOr(in.Launcher, role.Launcher), cmpOr(in.Runtime, role.Runtime), cmpOr(in.Model, role.Model)
	p.HotSwaps = append(p.HotSwaps, assistantwire.RolePipelineHotSwap{StageIndex: idx, FromRole: from, ToRole: in.Role, Runtime: in.Runtime, Launcher: in.Launcher, Model: in.Model, Reason: reason, At: now})
	if len(p.HotSwaps) > 20 {
		p.HotSwaps = p.HotSwaps[len(p.HotSwaps)-20:]
	}
}

func afterMicros(at time.Time, bound *time.Time) bool {
	if bound == nil || bound.IsZero() {
		return true
	}
	return !at.IsZero() && at.Truncate(time.Microsecond).After(bound.Truncate(time.Microsecond))
}

// OwnsAgent reports whether agent a belongs to pipeline p (bound stage session, verification seat, active delivery,
// or a role-stage/role-seat agent linked at or after p.CreatedAt).
func OwnsAgent(p *assistantwire.RolePipeline, a RoundAgent) bool {
	if p == nil || a.SessionID == "" {
		return false
	}
	mid, sid := assistantwire.RolePipelineMachineID(a.MachineID), assistantwire.RolePipelineSessionID(a.SessionID)
	for _, ss := range p.StageSessions {
		if ss.MachineID == mid && ss.SessionID == sid {
			return true
		}
	}
	for i := range p.Stages {
		if _, ok := SeatForSession(&p.Stages[i], mid, sid); ok {
			return true
		}
	}
	if p.Delivery != nil && p.Delivery.Target.MachineID == mid && p.Delivery.Target.SessionID == sid {
		return true
	}
	return (a.Source == "role-stage" || a.Source == "role-seat") && !a.LinkedAt.IsZero() && !a.LinkedAt.Truncate(time.Microsecond).Before(p.CreatedAt.Truncate(time.Microsecond))
}

func hasBoundPipelineWork(p *assistantwire.RolePipeline) bool {
	if len(p.StageSessions) > 0 || len(p.Attempts) > 0 {
		return true
	}
	for i := range p.Stages {
		for _, seat := range p.Stages[i].VerifySeats {
			if seat.SessionID != "" {
				return true
			}
		}
	}
	return false
}

// FinalPassedAt returns the accepted final-stage receipt timestamp proving p passed its last stage.
func FinalPassedAt(p *assistantwire.RolePipeline) (time.Time, bool) {
	if !FinalPassed(p) || len(p.Stages) == 0 {
		return time.Time{}, false
	}
	last := len(p.Stages) - 1
	if len(p.Stages[last].ParallelRoles) > 0 {
		seats := p.Stages[last].VerifySeats
		if len(seats) == 0 {
			return time.Time{}, false
		}
		for _, seat := range seats {
			if seat.State != assistantwire.RolePipelineSeatStatePassed {
				return time.Time{}, false
			}
		}
	}
	for i := len(p.Attempts) - 1; i >= 0; i-- {
		a := p.Attempts[i]
		if a.StageIndex != last || !a.Accepted || a.Kind != assistantwire.RoleReceiptDone || a.At.IsZero() {
			continue
		}
		if len(p.Reworks) > 0 && a.At.Before(p.Reworks[len(p.Reworks)-1].At) {
			return time.Time{}, false
		}
		return a.At, true
	}
	return time.Time{}, false
}

// CurrentActive reports whether p is actively running for the current supervision round (not invalidated by a reopen
// or a later non-pipeline replacement agent link, even if that link was later dismissed, released, or failed start).
func CurrentActive(p *assistantwire.RolePipeline, st RoundState) bool {
	if p == nil || (p.State != assistantwire.RolePipelineReady && p.State != assistantwire.RolePipelineRunning && p.State != assistantwire.RolePipelineStateRework) {
		return false
	}
	if !afterMicros(p.CreatedAt, st.ReopenedAt) {
		return false
	}
	if hasBoundPipelineWork(p) {
		created := p.CreatedAt.Truncate(time.Microsecond)
		for _, a := range st.Agents {
			if a.SessionID == "" || OwnsAgent(p, a) {
				continue
			}
			if !a.LinkedAt.IsZero() && a.LinkedAt.Truncate(time.Microsecond).After(created) {
				return false
			}
		}
	}
	return true
}

// CurrentFinalPassed reports whether p's final-stage pass belongs strictly to the current round and has not been
// invalidated by reopening, resuming, follow-up sends, new-work boundaries, or any later non-owned agent link
// (even if that replacement link was later dismissed, released, or failed start).
func CurrentFinalPassed(p *assistantwire.RolePipeline, st RoundState) bool {
	if p == nil || p.State == assistantwire.RolePipelineCancelled {
		return false
	}
	if !st.Done && p.State == assistantwire.RolePipelineCompleted {
		return false
	}
	finalAt, ok := FinalPassedAt(p)
	if !ok {
		return false
	}
	if !afterMicros(finalAt, st.ReopenedAt) || !afterMicros(finalAt, st.ResumedAt) || !afterMicros(finalAt, st.SentAfterReviewAt) {
		return false
	}
	finalTrunc := finalAt.Truncate(time.Microsecond)
	for _, a := range st.Agents {
		if a.SessionID == "" || OwnsAgent(p, a) {
			continue
		}
		if !a.LinkedAt.IsZero() && a.LinkedAt.Truncate(time.Microsecond).After(finalTrunc) {
			return false
		}
	}
	return true
}

// HasVerdictStage reports a pipeline whose own review/verify stage owns acceptance.
func HasVerdictStage(p *assistantwire.RolePipeline) bool {
	if p == nil || p.State == assistantwire.RolePipelineCancelled {
		return false
	}
	for _, st := range p.Stages {
		if st.Contract.Verdict || st.Kind == assistantwire.RoleStageReview || st.Kind == assistantwire.RoleStageVerify {
			return true
		}
	}
	return false
}

// StageBoundToAgent says the current stage's prompt was delivered as the first prompt of this exact session.
func StageBoundToAgent(p *assistantwire.RolePipeline, machine assistantwire.RolePipelineMachineID, session assistantwire.RolePipelineSessionID) bool {
	if p == nil || p.Current < 0 || p.Current >= len(p.Stages) {
		return false
	}
	ss, ok := StageSessionFor(p, p.Current)
	if !ok || ss.MachineID != machine || ss.SessionID != session {
		return false
	}
	if n := len(p.Reworks); n > 0 && ss.At.Before(p.Reworks[n-1].At) {
		return false
	}
	for i := len(p.HotSwaps) - 1; i >= 0; i-- {
		swap := p.HotSwaps[i]
		if swap.StageIndex == p.Current {
			return swap.HandoffSent || ss.At.After(swap.At)
		}
	}
	return true
}

// NeedsHandoff keeps verdicts independent of the session producing the work.
func NeedsHandoff(p *assistantwire.RolePipeline, prev assistantwire.RolePipelineStageSession, launch StageLaunch) bool {
	stage := p.Stages[p.Current]
	return StageNeedsNewAgent(prev, launch) || (p.Current > 0 && stage.Contract.Verdict && prev.StageIndex != p.Current)
}

// StageSessionFor returns the Agent metadata a stage started on.
func StageSessionFor(p *assistantwire.RolePipeline, index int) (assistantwire.RolePipelineStageSession, bool) {
	for i := len(p.StageSessions) - 1; i >= 0; i-- {
		if p.StageSessions[i].StageIndex == index {
			return p.StageSessions[i], true
		}
	}
	return assistantwire.RolePipelineStageSession{}, false
}

// LiveStageSession is the newest recorded stage session for the Agent currently linked to the to-do, or a synthetic
// one from the link itself when that session predates stage-session recording.
func LiveStageSession(p *assistantwire.RolePipeline, machine assistantwire.RolePipelineMachineID, session assistantwire.RolePipelineSessionID, agent, cwd string) assistantwire.RolePipelineStageSession {
	if p != nil {
		for i := len(p.StageSessions) - 1; i >= 0; i-- {
			ss := p.StageSessions[i]
			if ss.MachineID == machine && ss.SessionID == session {
				return ss
			}
		}
	}
	return assistantwire.RolePipelineStageSession{MachineID: machine, SessionID: session, Agent: agent, Cwd: cwd}
}

// ExistingPipelineWorktree is the worktree a pipeline already created, preferring one recorded for the target stage.
func ExistingPipelineWorktree(p *assistantwire.RolePipeline, stageIndex int) string {
	if p != nil {
		for i := len(p.StageSessions) - 1; i >= 0; i-- {
			ss := p.StageSessions[i]
			if ss.StageIndex == stageIndex && ss.Worktree && ss.Cwd != "" {
				return ss.Cwd
			}
		}
		for i := len(p.StageSessions) - 1; i >= 0; i-- {
			ss := p.StageSessions[i]
			if ss.Worktree && ss.Cwd != "" {
				return ss.Cwd
			}
		}
	}
	return ""
}

// PriorStageSession finds the recorded session a stage starts from when no live session is linked: the target
// stage's own last session (a rework re-enters its worktree), else the latest earlier stage's session.
func PriorStageSession(p *assistantwire.RolePipeline, stageIndex int) (assistantwire.RolePipelineStageSession, bool) {
	if p == nil {
		return assistantwire.RolePipelineStageSession{}, false
	}
	for i := len(p.StageSessions) - 1; i >= 0; i-- {
		ss := p.StageSessions[i]
		if ss.StageIndex == stageIndex && ss.SessionID != "" {
			return ss, true
		}
	}
	for i := len(p.StageSessions) - 1; i >= 0; i-- {
		ss := p.StageSessions[i]
		if ss.StageIndex < stageIndex && ss.SessionID != "" {
			return ss, true
		}
	}
	return assistantwire.RolePipelineStageSession{}, false
}

// HandoffEvidence is the compact handoff for a role switch: the stage's last accepted result, and the findings
// still open from a rework.
func HandoffEvidence(p *assistantwire.RolePipeline, idx int) (string, []string) {
	var summary string
	for i := len(p.Attempts) - 1; i >= 0; i-- {
		a := p.Attempts[i]
		if a.StageIndex == idx && a.Accepted {
			summary = a.Summary
			break
		}
	}
	var findings []string
	if len(p.Reworks) > 0 {
		findings = p.Reworks[len(p.Reworks)-1].Findings
	}
	return summary, findings
}

// StageLaunch is the concrete launch a stage's @role resolves to: the live model role's real launcher, runtime,
// channel, model and effort, under the stage's read-only and worktree ceilings.
type stageLaunch struct {
	Launcher, Runtime, Channel, Model, Effort, Speed string
	Orchestrator                                     proto.OrchestratorConfig
	ReadOnly, Worktree                               bool
}

// StageLaunch is the concrete launch shape (an alias keeps the package's exported-record count at zero).
type StageLaunch = stageLaunch

// StageNeedsNewAgent compares the resolved launch with the session that ran the previous stage. A read-only review
// keeps the writable worktree it must inspect; a writable stage needs an isolated worktree when the previous session
// only read. Another launcher, runtime, model, effort or channel is always incompatible.
func StageNeedsNewAgent(prev assistantwire.RolePipelineStageSession, launch StageLaunch) bool {
	if prev.SessionID == "" {
		return false
	}
	if launch.Runtime != "" && prev.Agent != "" && !strings.EqualFold(launch.Runtime, prev.Agent) {
		return true
	}
	if launch.Launcher != "" && prev.Launcher != "" && launch.Launcher != prev.Launcher {
		return true
	}
	for _, pair := range [][2]string{{launch.Model, prev.Model}, {launch.Effort, prev.Effort}, {launch.Channel, prev.Channel}} {
		if pair[0] != "" && pair[1] != "" && pair[0] != pair[1] {
			return true
		}
	}
	if launch.ReadOnly != prev.ReadOnly {
		return true
	}
	return launch.Worktree && !prev.Worktree
}

// StartRequest turns a planned task's spec into the pipeline creation request. False keeps the ordinary
// single-agent start (no spec, or enabled false).
func StartRequest(spec *assistantwire.RolePipelinePlanSpec, roles []assistantwire.CollaborationRole, readonly bool) (assistantwire.RolePipelineStartRequest, bool) {
	if spec == nil || !spec.Enabled {
		return assistantwire.RolePipelineStartRequest{}, false
	}
	stages := spec.Stages
	if len(stages) == 0 {
		stages = DefaultStages(roles)
	}
	// A read-only task cannot acquire write access when its first worker hands off.
	if readonly {
		stages = slices.Clone(stages)
		for i := range stages {
			stages[i].ReadOnly = true
		}
	}
	return assistantwire.RolePipelineStartRequest{Stages: stages, MaxReworkRounds: spec.MaxReworkRounds}, true
}

// BlocksReview reports whether a running pipeline has not passed its final contract yet, and why. An agent that
// stops in the middle of a stage is not a finished task, and must not wake the supervisor for task_review.
func BlocksReview(p *assistantwire.RolePipeline) (bool, string) {
	if p == nil || FinalPassed(p) {
		return false, ""
	}
	if p.State != assistantwire.RolePipelineRunning && p.State != assistantwire.RolePipelineStateRework && p.State != assistantwire.RolePipelineReady {
		return false, ""
	}
	stage := "the current stage"
	if p.Current >= 0 && p.Current < len(p.Stages) {
		stage = fmt.Sprintf("stage %d (%s)", p.Current+1, p.Stages[p.Current].Role)
	}
	return true, "Collaboration pipeline: " + stage + " has not passed its contract yet; it is not ready for task_review."
}

// BindStageSession records the Agent a stage was started on. A second bind for the same stage/session is a no-op.
// It reports whether the document changed.
func BindStageSession(p *assistantwire.RolePipeline, session assistantwire.RolePipelineStageSession, now time.Time) bool {
	if p == nil || session.SessionID == "" || session.StageIndex < 0 || session.StageIndex >= len(p.Stages) {
		return false
	}
	if session.StageIndex == p.Current && StageBoundToAgent(p, session.MachineID, session.SessionID) {
		return false
	}
	session.Model, session.At = cmpOr(session.Model, p.Stages[session.StageIndex].Model), now
	p.StageSessions = append(p.StageSessions, session)
	return true
}

// SyncTaskReview makes task_review authoritative over a pipeline that reached pending_review: an acceptance settles
// it, a cancellation cancels it, and a supervisor rework reopens the previous producing stage with that note. It
// reports whether the document changed and whether the reopened stage should be dispatched.
func SyncTaskReview(p *assistantwire.RolePipeline, verdict, note string, now time.Time) (changed, dispatch bool) {
	if p == nil || p.State == assistantwire.RolePipelineCancelled {
		return false, false
	}
	switch verdict {
	case "accepted":
		if p.State != assistantwire.RolePipelinePendingReview && p.State != assistantwire.RolePipelineNeedsUser {
			return false, false
		}
		p.PersonalTurn = nil
		p.State = assistantwire.RolePipelineCompleted
	case "cancelled":
		p.PersonalTurn = nil
		p.State = assistantwire.RolePipelineCancelled
	case "rework":
		if p.Delivery != nil {
			return false, false
		}
		if p.State != assistantwire.RolePipelinePendingReview && p.State != assistantwire.RolePipelineNeedsUser && p.State != assistantwire.RolePipelineCompleted {
			return false, false
		}
		from := p.Current
		target := PreviousProducingStage(p, from)
		if target < 0 {
			return false, false
		}
		p.ReworkRounds++
		var findings []string
		if trimmed := strings.TrimSpace(note); trimmed != "" {
			if len([]rune(trimmed)) > 300 {
				trimmed = string([]rune(trimmed)[:300])
			}
			findings = append(findings, trimmed)
		}
		p.Reworks = append(p.Reworks, assistantwire.RolePipelineRework{FromStage: from, ToStage: target, Round: p.ReworkRounds,
			Findings: findings, Head: LastProducedHead(p), At: now})
		p.Current, p.State = target, assistantwire.RolePipelineStateRework
		return true, true
	default:
		return false, false
	}
	p.UpdatedAt = now
	return true, false
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// StageMessage renders the compact handoff an advancing stage receives on an existing or newly started Agent.
func StageMessage(p *assistantwire.RolePipeline, stageIndex int, locale, title, notes string) string {
	language := answerlang.Of(locale)
	stage := p.Stages[stageIndex]
	var rework *assistantwire.RolePipelineRework
	if len(p.Reworks) > 0 && p.Reworks[len(p.Reworks)-1].Round == p.ReworkRounds && p.ReworkRounds > 0 {
		rework = &p.Reworks[len(p.Reworks)-1]
	}
	prompt := prompts.RoleStagePrompt{
		Language: language, Index: stageIndex + 1, Total: len(p.Stages), Role: string(stage.Role), Kind: string(stage.Kind),
		Prompt: stage.Prompt, Commit: stage.Contract.Commit, Artifact: stage.Contract.Artifact, Verdict: stage.Contract.Verdict,
	}
	if rework != nil {
		prompt.Rework, prompt.Round, prompt.Findings, prompt.Head = true, rework.Round, strings.Join(rework.Findings, "; "), rework.Head
	}
	prompt.Title, prompt.Notes = title, textfmt.ClipRunes(notes, 4000)
	prompt.ReadOnly = stage.ReadOnly
	if stage.PersonalAgent != nil && p.PersonalTurn != nil {
		prompt.Turn = string(p.PersonalTurn.ID)
	}
	if prompt.Verdict || prompt.Turn != "" {
		prompt.Head = LastProducedHead(p)
	}
	if n := len(p.Attempts); n > 0 {
		last := p.Attempts[n-1]
		if last.Accepted {
			prompt.Previous = textfmt.ClipRunes(last.Summary, 2000)
			prompt.Reference = textfmt.ClipRunes(last.ArtifactRef, 500)
		}
	}
	rendered := prompts.RenderRoleStage(prompt)
	if n := len(p.HotSwaps); n > 0 {
		swap := p.HotSwaps[n-1]
		if !swap.HandoffSent && swap.StageIndex == stageIndex && swap.ToRole == stage.Role {
			summary, findings := HandoffEvidence(p, stageIndex)
			return prompts.RenderRoleHotSwap(prompts.RoleHotSwapPrompt{Language: language, Index: stageIndex + 1, Total: len(p.Stages), FromRole: string(swap.FromRole), ToRole: string(swap.ToRole), Summary: summary, Findings: strings.Join(findings, "; "), Reason: swap.Reason, Prompt: rendered})
		}
	}
	return rendered
}

// VerifySeatMessage renders one parallel verification seat's English single-source prompt, naming its @role and the
// exact locked commit SHA.
func VerifySeatMessage(p *assistantwire.RolePipeline, stageIndex int, kind string, role assistantwire.CollaborationRoleSlug, head, locale string) string {
	return prompts.RenderRoleVerifySeat(prompts.RoleVerifySeatPrompt{Language: answerlang.Of(locale), Index: stageIndex + 1, Total: len(p.Stages),
		Role: string(role), Kind: kind, Head: head, Prompt: p.Stages[stageIndex].Prompt})
}

// ReportOutcome says what a report receipt did, so reportToSupervisor does not mistake an intermediate stage's
// receipt for the whole task finishing.
type reportOutcome struct {
	Note         string
	Handled      bool
	Refused      bool
	WaitReview   bool
	NeedsUser    bool
	Intermediate bool
}

// ReportOutcome is the receipt outcome shape (an alias keeps the package's exported-record count at zero).
type ReportOutcome = reportOutcome

// OutcomeFor turns an applied receipt's decision into the outcome report_to_supervisor returns. A parallel seat's
// partial receipt is intermediate, never a task completion.
func OutcomeFor(decision assistantwire.RolePipelineDecision, seatRole assistantwire.CollaborationRoleSlug) ReportOutcome {
	out := ReportOutcome{Handled: true}
	switch {
	case decision.WaitReview:
		out.WaitReview = true
		out.Note = "Collaboration pipeline: the final stage passed. The task is now in pending review; the supervisor reviews it with task_review."
	case decision.State == assistantwire.RolePipelineNeedsUser:
		out.NeedsUser = true
		out.Note = "Collaboration pipeline: it now needs the user (" + decision.Reason + ")."
	case decision.Waiting:
		out.Intermediate = true
		out.Note = fmt.Sprintf("Collaboration pipeline: verification seat %s's receipt was recorded; waiting for the other seats.", seatRole)
	case decision.Rework:
		out.Intermediate = true
		out.Note = fmt.Sprintf("Collaboration pipeline: rework round %d sent back to stage %d with the review's findings.", decision.ReworkRound, decision.NextStage+1)
	case decision.Accepted:
		out.Intermediate = true
		out.Note = fmt.Sprintf("Collaboration pipeline: stage accepted; stage %d is next.", decision.NextStage+1)
	default:
		out.Note = "Collaboration pipeline: recorded."
	}
	return out
}

// MergeLaunch folds the live /model-roles tier a stage's role resolved to into its launch, under the stage's
// read-only and worktree ceilings.
func MergeLaunch(stage assistantwire.RolePipelineStage, tier assistantwire.ModelTier) StageLaunch {
	out := StageLaunch{Launcher: stage.Launcher, Runtime: stage.Runtime, Model: stage.Model, ReadOnly: stage.ReadOnly, Worktree: stage.Worktree}
	out.Launcher, out.Runtime = cmpOr(tier.Launcher, out.Launcher), cmpOr(tier.Runtime, out.Runtime)
	out.Channel, out.Model = cmpOr(tier.Channel, out.Channel), cmpOr(tier.Model, out.Model)
	out.Effort, out.Speed = cmpOr(tier.Effort, out.Effort), tier.Speed
	out.Orchestrator = tier.Orchestrator
	out.ReadOnly = out.ReadOnly || tier.Readonly
	if out.ReadOnly || stage.Kind == assistantwire.RoleStageReview || stage.Kind == assistantwire.RoleStageVerify {
		out.Worktree = false
	}
	return out
}

// Reporter verifies a worker before its stage receipt is applied. Legacy documents
// without session bindings still rely on task membership at the reporting tool.
func Reporter(p *assistantwire.RolePipeline, machine, session string) (assistantwire.CollaborationRoleSlug, error) {
	if p.Delivery != nil {
		return "", ErrConflict
	}
	mid, sid := assistantwire.RolePipelineMachineID(machine), assistantwire.RolePipelineSessionID(session)
	if stage := &p.Stages[p.Current]; len(stage.ParallelRoles) > 0 {
		role, ok := SeatForSession(stage, mid, sid)
		if !ok {
			return "", fmt.Errorf("collaboration pipeline: only a verification seat's session may report during a parallel verification stage")
		}
		return role, nil
	}
	if len(p.StageSessions) > 0 && !StageBoundToAgent(p, mid, sid) {
		return "", fmt.Errorf("only the current stage worker may report")
	}
	return "", nil
}

// StagePermission limits normal writing stages to the workspace, even when
// the originating assistant has full access.
func StagePermission(stage assistantwire.RolePipelineStage) (string, string) {
	if stage.ReadOnly {
		return "readonly", "plan"
	}
	return "workspace", ""
}

// Independent seats may commit concurrently within one review round. A
// single-worker verdict is valid only for the assignment just checked.
func ReportRevision(p *assistantwire.RolePipeline, in assistantwire.RolePipelineReceipt) int64 {
	if in.SeatRole != "" {
		return 0
	}
	return p.Revision
}

// WorkerDraft carries only explicit swap dimensions. Ordinary starts use the live role.
func WorkerDraft(p *assistantwire.RolePipeline, stage assistantwire.RolePipelineStage, machine, cwd string) assistantwire.LaunchDraftInput {
	d := assistantwire.LaunchDraftInput{Machine: machine, Workdir: cwd, Preset: string(stage.Role), Todo: string(p.TodoID), ReadonlyWork: stage.ReadOnly}
	d.Capability, d.LegacyPermissionMode = StagePermission(stage)
	for i := len(p.HotSwaps) - 1; i >= 0; i-- {
		swap := p.HotSwaps[i]
		if swap.StageIndex == p.Current && swap.ToRole == stage.Role {
			if !swap.HandoffSent {
				d.Runtime, d.Model, d.Launcher = swap.Runtime, swap.Model, swap.Launcher
			}
			break
		}
	}
	return d
}

// ResolvedStage compares and records the actual selection that reaches the node.
func ResolvedStage(stage assistantwire.RolePipelineStage, r assistantwire.ResolvedLaunchWire) StageLaunch {
	runtime := r.Runtime
	if runtime == "unknown" {
		runtime = ""
	}
	return StageLaunch{Launcher: r.LegacyLauncher, Runtime: runtime, Model: r.EffectiveModel(), Channel: r.Channel, Effort: r.Effort, Speed: r.Speed, ReadOnly: r.Capability == "readonly", Worktree: stage.Worktree}
}

// PreviewDirect checks the entire plan before agent_start creates a terminal.
func PreviewDirect(a *assistantwire.AgentStartInput, roles []assistantwire.CollaborationRole, maxRework int, now time.Time) (*assistantwire.RolePipelineStartRequest, *assistantwire.RolePipeline, error) {
	in, ok := StartRequest(a.RolePipeline, roles, dispatchcap.ReadonlyIntent(false, a.PermissionMode, a.Capability))
	if !ok {
		return nil, nil, nil
	}
	preview, err := Normalize("agent-start", a.Prompt, in, maxRework, now, roles)
	if err != nil {
		return nil, nil, fmt.Errorf("the role pipeline is not valid; no agent was started: %w", err)
	}
	first := preview.Stages[0]
	if first.PersonalAgent != nil {
		return nil, nil, fmt.Errorf("use a task plan or the task pipeline to start with a personal Agent; no terminal was started")
	}
	if first.Worktree && a.Worktree.Branch == "" {
		return nil, nil, fmt.Errorf("use a task plan or specify a worktree branch for this stage")
	}
	a.Tier = strings.TrimPrefix(string(first.Role), "@")
	if first.ReadOnly {
		a.Capability, a.PermissionMode = "readonly", "plan"
	}
	return &in, preview, nil
}

// WriteErrorStatus maps a pipeline error to its HTTP status and stable error code.
func WriteErrorStatus(err, offErr error) (int, string) {
	switch {
	case errors.Is(err, offErr):
		return 409, "collaboration_roles_off"
	case errors.Is(err, ErrNotFound):
		return 404, "pipeline_not_found"
	case errors.Is(err, ErrConflict):
		return 409, "pipeline_conflict"
	case errors.Is(err, ErrInvalid):
		return 400, "pipeline_invalid"
	default:
		return 503, ""
	}
}

// BuildReportReceipt checks reporter eligibility and builds a receipt for an active pipeline report.
func BuildReportReceipt(p *assistantwire.RolePipeline, kind, head, artifactRef, verdict, summary string, findings, evidence []string, machine, session string, doneKind, blockedKind string) (assistantwire.RolePipelineReceipt, int64, string, bool) {
	if PersonalStage(p) {
		return assistantwire.RolePipelineReceipt{}, 0, "This stage is assigned to a personal Agent.", false
	}
	var receiptKind assistantwire.RoleReceiptKind
	switch kind {
	case doneKind:
		receiptKind = assistantwire.RoleReceiptDone
	case blockedKind:
		receiptKind = assistantwire.RoleReceiptBlocked
	default:
		return assistantwire.RolePipelineReceipt{}, 0, "", false
	}
	in := assistantwire.RolePipelineReceipt{
		StageIndex: p.Current, Kind: receiptKind, Head: head, ArtifactRef: artifactRef,
		Verdict: verdict, Summary: summary, Findings: append(append([]string{}, findings...), evidence...),
	}
	seat, err := Reporter(p, machine, session)
	if err != nil {
		return assistantwire.RolePipelineReceipt{}, 0, err.Error(), false
	}
	in.SeatRole = seat
	return in, ReportRevision(p, in), "", true
}

// LiveSeatSessions collects non-empty seat session ids on stageIndex.
func LiveSeatSessions(p *assistantwire.RolePipeline, stageIndex int) map[assistantwire.RolePipelineSessionID]bool {
	live := make(map[assistantwire.RolePipelineSessionID]bool)
	if p != nil && stageIndex >= 0 && stageIndex < len(p.Stages) {
		for _, seat := range p.Stages[stageIndex].VerifySeats {
			if seat.SessionID != "" {
				live[seat.SessionID] = true
			}
		}
	}
	return live
}

// ShouldUnlinkParallelAgent reports whether an agent row should be released once a parallel stage resolves.
func ShouldUnlinkParallelAgent(sid string, released, dismissed bool, live map[assistantwire.RolePipelineSessionID]bool) bool {
	return sid != "" && !released && !dismissed && !live[assistantwire.RolePipelineSessionID(sid)]
}

// NextBoundRequired reports whether a start/send needs a supervision write for pipeline or investigation rules.
func NextBoundRequired(hasPipeline, hasReportedInv, forceRequireInv, hasSup, hasInv, invRequired, invItemsPresent bool) bool {
	return hasPipeline || hasReportedInv || forceRequireInv && (!hasSup || !hasInv || !invRequired || !invItemsPresent)
}

// ActiveAgentIndex picks the newest active non-empty agent index, or -1.
func ActiveAgentIndex(n int, info func(int) (sid string, released, dismissed bool)) int {
	for i := n - 1; i >= 0; i-- {
		if sid, rel, dis := info(i); sid != "" && !rel && !dis {
			return i
		}
	}
	return -1
}

// DispatchKind selects whether dispatchRoleStage runs parallel verification, personal stage, or standard worker.
func DispatchKind(p *assistantwire.RolePipeline, collabOn bool) string {
	if p == nil || p.Delivery != nil || !collabOn || (p.State != assistantwire.RolePipelineRunning && p.State != assistantwire.RolePipelineStateRework) || p.Current < 0 || p.Current >= len(p.Stages) {
		return ""
	}
	if len(p.Stages[p.Current].ParallelRoles) > 0 {
		return "parallel"
	}
	if PersonalStage(p) {
		return "personal"
	}
	return "worker"
}

// ShouldAdvanceReport reports whether a pipeline receipt decision triggers dispatching the next stage.
func ShouldAdvanceReport(d assistantwire.RolePipelineDecision) bool {
	return d.Rework || (d.Accepted && !d.Waiting && d.State == assistantwire.RolePipelineRunning)
}

// DecodePipelineRows decodes persisted pipeline rows into a map keyed by todo id.
func DecodePipelineRows(n int, rowAt func(int) (todoID string, raw []byte, rev int64)) map[string]*assistantwire.RolePipeline {
	loaded := map[string]*assistantwire.RolePipeline{}
	for i := range n {
		id, raw, rev := rowAt(i)
		if id == "" {
			continue
		}
		if p, err := DecodeRow(raw, rev); err == nil {
			loaded[id] = p
		}
	}
	return loaded
}

// PendingSeatRoles returns the verification seat roles still awaiting launch.
func PendingSeatRoles(seats []assistantwire.RolePipelineVerifySeat) []assistantwire.CollaborationRoleSlug {
	var pending []assistantwire.CollaborationRoleSlug
	for _, seat := range seats {
		if seat.State == assistantwire.RolePipelineSeatStatePending && seat.SessionID == "" {
			pending = append(pending, seat.Role)
		}
	}
	return pending
}

// HandoffStartFailed reports whether a startRoleWorker result must leave the delivery claim for reconciliation.
func HandoffStartFailed(unknown bool, err error, sid string) bool {
	return unknown || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || err == nil && sid == ""
}

// ShouldIgnoreReport returns true when a report should be ignored without handling.
func ShouldIgnoreReport(p *assistantwire.RolePipeline, st RoundState, kind, doneKind, blockedKind string) bool {
	return p == nil || !CurrentActive(p, st) || p.State == assistantwire.RolePipelineReady || kind != doneKind && kind != blockedKind
}

// OwnsStageStart reports whether a PlanTask start explicitly owns p's current unbound non-personal stage.
func OwnsStageStart(p *assistantwire.RolePipeline, st RoundState, stageIndex int, pipelineAt time.Time) bool {
	if p == nil || pipelineAt.IsZero() || p.CreatedAt.IsZero() || !CurrentActive(p, st) {
		return false
	}
	if !p.CreatedAt.Truncate(time.Microsecond).Equal(pipelineAt.Truncate(time.Microsecond)) {
		return false
	}
	if stageIndex != p.Current || stageIndex < 0 || stageIndex >= len(p.Stages) || PersonalStage(p) {
		return false
	}
	_, bound := StageSessionFor(p, stageIndex)
	return !bound
}

// NewStageSession builds a RolePipelineStageSession record for a newly started stage worker.
func NewStageSession(stageIndex int, mid, sid, agent, launcher, model, effort, cwd string, readOnly, worktree bool) assistantwire.RolePipelineStageSession {
	return assistantwire.RolePipelineStageSession{
		StageIndex: stageIndex, MachineID: assistantwire.RolePipelineMachineID(mid),
		SessionID: assistantwire.RolePipelineSessionID(sid), Agent: agent,
		Launcher: launcher, Model: model, Effort: effort, Cwd: cwd,
		ReadOnly: readOnly, Worktree: worktree,
	}
}

// StartWorkerParams builds the device session.start parameter map for a role-stage worker.
func StartWorkerParams(prompt, tabName, cwd, capability string, key proto.StartIdempotencyKey, orch proto.OrchestratorConfig) map[string]any {
	params := map[string]any{"prompt": prompt, "tab_name": tabName, "cwd": cwd}
	if key != "" {
		params["idempotency_key"] = key
	}
	if capability == "readonly" {
		params["readonly"] = true
	}
	if orch != (proto.OrchestratorConfig{}) {
		params["orchestrator"] = orch
	}
	return params
}

// PrepareAndApplyHotSwap validates and applies a hot-swap request onto p.
func PrepareAndApplyHotSwap(p *assistantwire.RolePipeline, in assistantwire.RolePipelineHotSwapRequest, roles []assistantwire.CollaborationRole, reason string, now time.Time) (int, bool, bool, error) {
	in.Role = assistantwire.CollaborationRoleSlug(strings.ToLower(strings.TrimSpace(string(in.Role))))
	if !ValidRoleSlug(string(in.Role)) {
		return 0, false, false, fmt.Errorf("%w: role must be @name", ErrInvalid)
	}
	if p == nil {
		return 0, false, false, ErrNotFound
	}
	idx, from, changed, err := PrepareHotSwap(p, in, roles)
	if err != nil || !changed {
		return idx, changed, false, err
	}
	if p.Stages[idx].PersonalAgent != nil {
		return idx, true, true, HotSwapPersonal(p, idx, from, in, now)
	}
	role, _ := Find(roles, string(in.Role))
	ApplyHotSwap(p, idx, from, in, role, reason, now)
	return idx, true, false, nil
}
