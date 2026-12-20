package rolepipeline

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func rulesTestRoles() []assistantwire.CollaborationRole {
	return []assistantwire.CollaborationRole{
		FromTier("codeinsight", assistantwire.ModelTier{Launcher: "claude", DisplayName: "Code Insight"}),
		FromTier("dev", assistantwire.ModelTier{Launcher: "isoline-claude", DisplayName: "Developer"}),
		FromTier("review", assistantwire.ModelTier{Launcher: "claude", DisplayName: "Reviewer"}),
	}
}

func testPipeline(t *testing.T, maxRework int) *assistantwire.RolePipeline {
	t.Helper()
	now := time.Now()
	p, err := Normalize("t1", "Fix the bug", assistantwire.RolePipelineStartRequest{
		MaxReworkRounds: &maxRework,
		Stages: []assistantwire.RolePipelineStage{
			{Role: "@codeinsight", Kind: assistantwire.RoleStageInvestigate, Prompt: "find the failing path"},
			{Role: "@dev", Kind: assistantwire.RoleStageImplement, Prompt: "fix it"},
			{Role: "@review", Kind: assistantwire.RoleStageReview, Prompt: "check the commit"},
		},
	}, maxRework, now, rulesTestRoles())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDecideProgressionReworkAndReviewContract(t *testing.T) {
	p := testPipeline(t, 2)
	now := time.Now()
	// Investigate: an artifact is required.
	if _, err := Decide(p, assistantwire.RolePipelineReceipt{StageIndex: 0, Kind: assistantwire.RoleReceiptDone}, now); err == nil {
		t.Fatal("an investigation without an artifact was accepted")
	}
	if p.Current != 0 || len(p.Attempts) != 1 {
		t.Fatalf("a refused receipt moved the pipeline: current=%d attempts=%d", p.Current, len(p.Attempts))
	}
	dec, err := Decide(p, assistantwire.RolePipelineReceipt{StageIndex: 0, Kind: assistantwire.RoleReceiptDone,
		ArtifactRef: "artifacts/findings.md", Summary: "the retry loop never resets"}, now)
	if err != nil || !dec.Accepted || p.Current != 1 || dec.NextStage != 1 {
		t.Fatalf("investigate receipt: %+v %v current=%d", dec, err, p.Current)
	}
	// Implement: a full commit is required.
	if _, err := Decide(p, assistantwire.RolePipelineReceipt{StageIndex: 1, Kind: assistantwire.RoleReceiptDone,
		Head: "abc123"}, now); err == nil {
		t.Fatal("a short head was accepted")
	}
	head := strings.Repeat("a", 40)
	dec, err = Decide(p, assistantwire.RolePipelineReceipt{StageIndex: 1, Kind: assistantwire.RoleReceiptDone,
		Head: head, Summary: "reset the retry counter"}, now)
	if err != nil || !dec.Accepted || p.Current != 2 || p.StageHeads[1] != head {
		t.Fatalf("implement receipt: %+v %v current=%d heads=%v", dec, err, p.Current, p.StageHeads)
	}
	// Review must name the exact commit.
	if _, err := Decide(p, assistantwire.RolePipelineReceipt{StageIndex: 2, Kind: assistantwire.RoleReceiptDone,
		Head: strings.Repeat("b", 40), Verdict: assistantwire.RoleVerdictPass}, now); err == nil {
		t.Fatal("a review of another commit was accepted")
	}
	dec, err = Decide(p, assistantwire.RolePipelineReceipt{StageIndex: 2, Kind: assistantwire.RoleReceiptDone,
		Head: head, Verdict: assistantwire.RoleVerdictChanges, Findings: []string{"the error path still leaks"}}, now)
	if err != nil || !dec.Accepted || !dec.Rework || p.Current != 1 || p.ReworkRounds != 1 {
		t.Fatalf("rework: %+v %v current=%d rounds=%d", dec, err, p.Current, p.ReworkRounds)
	}
	if blocked, _ := BlocksReview(p); !blocked || FinalPassed(p) {
		t.Fatal("a change request passed final review")
	}
	if summary := SummaryOf(p); summary.Stages[1].Done || summary.Stages[2].Done || !summary.Stages[0].Done {
		t.Fatalf("wrong rework projection: %+v", summary)
	}
	if changed, _ := SyncTaskReview(p, "accepted", "", now); changed {
		t.Fatal("accepted active rework")
	}
	// The rework carries the review's findings and evidence back to the implementing stage.
	if len(p.Reworks) != 1 || p.Reworks[0].ToStage != 1 || p.Reworks[0].Findings[0] != "the error path still leaks" || p.Reworks[0].Head != head {
		t.Fatalf("rework record = %+v", p.Reworks)
	}
	second := strings.Repeat("c", 64)
	if dec, err = Decide(p, assistantwire.RolePipelineReceipt{StageIndex: 1, Kind: assistantwire.RoleReceiptDone, Head: second}, now); err != nil || !dec.Accepted || p.Current != 2 {
		t.Fatalf("second implement: %+v %v", dec, err)
	}
	if FinalPassed(p) || SummaryOf(p).Stages[2].Done {
		t.Fatal("old review applied to a new commit")
	}
	dec, err = Decide(p, assistantwire.RolePipelineReceipt{StageIndex: 2, Kind: assistantwire.RoleReceiptDone,
		Head: second, Verdict: assistantwire.RoleVerdictPass}, now)
	if err != nil || !dec.WaitReview || p.State != assistantwire.RolePipelinePendingReview {
		t.Fatalf("final pass: %+v %v state=%s", dec, err, p.State)
	}
}

func TestDecideReworkBudgetAndBlocked(t *testing.T) {
	p := testPipeline(t, 0)
	now := time.Now()
	p.Current, p.State = 2, assistantwire.RolePipelineRunning
	head := strings.Repeat("d", 40)
	p.StageHeads = []string{"", head, ""}
	dec, err := Decide(p, assistantwire.RolePipelineReceipt{StageIndex: 2, Kind: assistantwire.RoleReceiptDone,
		Head: head, Verdict: assistantwire.RoleVerdictChanges, Findings: []string{"missing test"}}, now)
	if err != nil || dec.Rework || p.State != assistantwire.RolePipelineNeedsUser || p.ReworkRounds != 0 {
		t.Fatalf("exhausted budget: %+v %v state=%s rounds=%d", dec, err, p.State, p.ReworkRounds)
	}
	p = testPipeline(t, 2)
	dec, err = Decide(p, assistantwire.RolePipelineReceipt{StageIndex: 0, Kind: assistantwire.RoleReceiptBlocked,
		Summary: "the checkout is gone"}, now)
	if err != nil || p.State != assistantwire.RolePipelineNeedsUser || dec.Accepted {
		t.Fatalf("blocked: %+v %v state=%s", dec, err, p.State)
	}
}

func TestNormalizeAcceptsEveryValidModelRoleHandle(t *testing.T) {
	tiers := map[string]assistantwire.ModelTier{
		"qa_1":     {Launcher: "claude", DisplayName: "QA One"},
		"0-verify": {Launcher: "claude", DisplayName: "Verify Zero"},
		"_draft":   {Launcher: "claude", DisplayName: "Draft"},
	}
	roles := make([]assistantwire.CollaborationRole, 0, len(tiers))
	for _, id := range Order(tiers) {
		roles = append(roles, FromTier(id, tiers[id]))
	}
	now := time.Now()
	for _, role := range []string{"@qa_1", "@0-verify", "@_draft"} {
		p, err := Normalize("t1", "Check", assistantwire.RolePipelineStartRequest{Stages: []assistantwire.RolePipelineStage{
			{Role: assistantwire.CollaborationRoleSlug(role), Prompt: "check it"},
		}}, 1, now, roles)
		if err != nil || len(p.Stages) != 1 || string(p.Stages[0].Role) != role {
			t.Fatalf("role %s: %+v %v", role, p, err)
		}
	}
	if _, err := Normalize("t1", "Bad", assistantwire.RolePipelineStartRequest{Stages: []assistantwire.RolePipelineStage{
		{Role: "@a.b", Prompt: "check it"},
	}}, 1, now, roles); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an invalid handle error = %v, want ErrInvalid", err)
	}
}

func TestNormalizeHonorsRoleWorktreeDefault(t *testing.T) {
	now := time.Now()
	roles := []assistantwire.CollaborationRole{
		FromTier("dev", assistantwire.ModelTier{Launcher: "isoline-claude"}),
		FromTier("solo", assistantwire.ModelTier{Launcher: "isoline-claude", PipelineWorktree: assistantwire.OptionalBoolPtr(false)}),
		FromTier("writer", assistantwire.ModelTier{Launcher: "claude", PipelineKind: assistantwire.RoleStageImplement, PipelineWorktree: assistantwire.OptionalBoolPtr(false)}),
	}
	stage := func(role string, worktree bool) (*assistantwire.RolePipeline, error) {
		return Normalize("t1", "Fix", assistantwire.RolePipelineStartRequest{Stages: []assistantwire.RolePipelineStage{{
			Role: assistantwire.CollaborationRoleSlug(role), Kind: assistantwire.RoleStageImplement, Worktree: worktree, Prompt: "fix it",
		}}}, 1, now, roles)
	}
	if p, err := stage("@dev", false); err != nil || !p.Stages[0].Worktree {
		t.Fatalf("default implement role = %+v %v", p, err)
	}
	for _, role := range []string{"@solo", "@writer"} {
		p, err := stage(role, false)
		if err != nil || p.Stages[0].Worktree {
			t.Fatalf("%s with pipeline_worktree false = %+v %v", role, p, err)
		}
		if _, err := stage(role, true); err == nil {
			t.Fatalf("%s accepted a worktree it opted out of", role)
		}
	}
}

func TestStageAssignmentExpiresOnReworkAndReplacement(t *testing.T) {
	p := testPipeline(t, 2)
	now := time.Now()
	p.Current = 1
	first := assistantwire.RolePipelineStageSession{StageIndex: 1, MachineID: "one", SessionID: "old"}
	BindStageSession(p, first, now)
	replacement := first
	replacement.SessionID = "new"
	BindStageSession(p, replacement, now)
	if StageBoundToAgent(p, "one", "old") || !StageBoundToAgent(p, "one", "new") {
		t.Fatal("replaced worker still owns stage")
	}
	if _, err := Reporter(p, "one", "old"); err == nil {
		t.Fatal("stale worker accepted")
	}
	if _, err := Reporter(p, "two", "new"); err == nil {
		t.Fatal("wrong computer accepted")
	}
	if _, err := Reporter(p, "one", "new"); err != nil {
		t.Fatal(err)
	}
	p.Reworks = append(p.Reworks, assistantwire.RolePipelineRework{FromStage: 2, ToStage: 1, At: now.Add(time.Second)})
	if StageBoundToAgent(p, "one", "new") {
		t.Fatal("new round accepted the previous assignment")
	}
	if !BindStageSession(p, replacement, now.Add(2*time.Second)) || !StageBoundToAgent(p, "one", "new") {
		t.Fatal("rework handoff did not renew the binding")
	}
	p.Current = 2
	if !NeedsHandoff(p, replacement, StageLaunch{}) {
		t.Fatal("author may not supply the verdict")
	}
}

func TestStagePlanKeepsTaskCeilingAcrossHandoffs(t *testing.T) {
	roles := rulesTestRoles()
	spec := &assistantwire.RolePipelinePlanSpec{Enabled: true, Stages: []assistantwire.RolePipelineStage{
		{Role: "@codeinsight", Prompt: "Find the cause"},
		{Role: "@dev", Prompt: "Fix it"},
		{Role: "@dev", Kind: assistantwire.RoleStageReview, Prompt: "Check the commit"},
	}}
	in, _ := StartRequest(spec, roles, true)
	if _, err := Normalize("t", "fix", in, 1, time.Now(), roles); !errors.Is(err, ErrInvalid) {
		t.Fatalf("read-only plan accepted implementation: %v", err)
	}
	in, _ = StartRequest(spec, roles, false)
	p, err := Normalize("t", "fix", in, 1, time.Now(), roles)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Stages[0].ReadOnly || p.Stages[1].ReadOnly || !p.Stages[2].ReadOnly || !p.Stages[2].Contract.Verdict {
		t.Fatalf("wrong stage capabilities: %+v", p.Stages)
	}
}

func TestStageSummaryShowsCurrentBlocker(t *testing.T) {
	p := testPipeline(t, 2)
	_, err := Decide(p, assistantwire.RolePipelineReceipt{StageIndex: 0, Kind: assistantwire.RoleReceiptBlocked, Summary: "The computer is offline."}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got := SummaryOf(p); got.State != assistantwire.RolePipelineNeedsUser || got.LastFinding != "The computer is offline." {
		t.Fatalf("blocked stage: %+v", got)
	}
}

func TestCurrentRoundPredicates(t *testing.T) {
	base := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	head := strings.Repeat("a", 40)
	ptr := func(ts time.Time) *time.Time { return &ts }

	t.Run("final_passed_at", func(t *testing.T) {
		p := testPipeline(t, 2)
		p.CreatedAt = base
		if _, err := Decide(p, assistantwire.RolePipelineReceipt{StageIndex: 0, Kind: assistantwire.RoleReceiptDone, ArtifactRef: "a.md"}, base.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, ok := FinalPassedAt(p); ok {
			t.Fatal("running pipeline reported FinalPassedAt")
		}
		finalAt := base.Add(2 * time.Second)
		if _, err := Decide(p, assistantwire.RolePipelineReceipt{StageIndex: 1, Kind: assistantwire.RoleReceiptDone, Head: head}, finalAt); err != nil {
			t.Fatal(err)
		}
		if _, err := Decide(p, assistantwire.RolePipelineReceipt{StageIndex: 2, Kind: assistantwire.RoleReceiptDone, Head: head, Verdict: assistantwire.RoleVerdictPass}, finalAt.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if got, ok := FinalPassedAt(p); !ok || !got.Equal(finalAt.Add(time.Second)) {
			t.Fatalf("FinalPassedAt = (%v, %t), want %v", got, ok, finalAt.Add(time.Second))
		}
		// Pre-rework attempt cannot prove a later pass.
		preRework := Clone(p)
		preRework.Reworks = []assistantwire.RolePipelineRework{{FromStage: 2, ToStage: 1, Round: 1, At: finalAt.Add(2 * time.Second)}}
		if _, ok := FinalPassedAt(preRework); ok {
			t.Fatal("pre-rework attempt satisfied FinalPassedAt")
		}
		// Missing attempts fails closed.
		empty := Clone(p)
		empty.Attempts = nil
		if _, ok := FinalPassedAt(empty); ok {
			t.Fatal("missing attempts satisfied FinalPassedAt")
		}
		// Parallel verification seats must all be passed.
		par := Clone(p)
		par.Stages[2].ParallelRoles = []assistantwire.CollaborationRoleSlug{"@review", "@codeinsight"}
		par.Stages[2].VerifySeats = []assistantwire.RolePipelineVerifySeat{
			{Role: "@review", State: assistantwire.RolePipelineSeatStatePassed},
			{Role: "@codeinsight", State: assistantwire.RolePipelineSeatStateFailed},
		}
		if _, ok := FinalPassedAt(par); ok {
			t.Fatal("partial parallel seats satisfied FinalPassedAt")
		}
		par.Stages[2].VerifySeats[1].State = assistantwire.RolePipelineSeatStatePassed
		if _, ok := FinalPassedAt(par); !ok {
			t.Fatal("all-passed parallel seats rejected by FinalPassedAt")
		}
	})

	t.Run("owns_agent", func(t *testing.T) {
		p := testPipeline(t, 2)
		p.CreatedAt = base
		p.StageSessions = []assistantwire.RolePipelineStageSession{{StageIndex: 0, MachineID: "box", SessionID: "s0", At: base}}
		p.Stages[2].VerifySeats = []assistantwire.RolePipelineVerifySeat{{Role: "@review", MachineID: "box", SessionID: "seat-1", State: assistantwire.RolePipelineSeatStateRunning}}
		p.Delivery = &assistantwire.RoleStageDelivery{Target: assistantwire.RolePipelineStageSession{MachineID: "box", SessionID: "deliv-1"}}
		for _, tc := range []struct {
			name string
			ag   RoundAgent
			want bool
		}{
			{"stage_session", RoundAgent{MachineID: "box", SessionID: "s0", Source: "plan"}, true},
			{"verify_seat", RoundAgent{MachineID: "box", SessionID: "seat-1", Source: "manual"}, true},
			{"delivery_target", RoundAgent{MachineID: "box", SessionID: "deliv-1", Source: "manual"}, true},
			{"role_stage_after_created", RoundAgent{MachineID: "box", SessionID: "swap-1", Source: "role-stage", LinkedAt: base}, true},
			{"role_seat_before_created", RoundAgent{MachineID: "box", SessionID: "old-seat", Source: "role-seat", LinkedAt: base.Add(-time.Microsecond)}, false},
			{"external_manual", RoundAgent{MachineID: "box", SessionID: "rep-1", Source: "manual", LinkedAt: base.Add(time.Second)}, false},
			{"external_plan", RoundAgent{MachineID: "box", SessionID: "rep-2", Source: "plan", LinkedAt: base.Add(time.Second)}, false},
		} {
			if got := OwnsAgent(p, tc.ag); got != tc.want {
				t.Fatalf("OwnsAgent(%s) = %t, want %t", tc.name, got, tc.want)
			}
		}
	})

	t.Run("current_active", func(t *testing.T) {
		p := testPipeline(t, 2)
		p.CreatedAt = base
		p.StageSessions = []assistantwire.RolePipelineStageSession{{StageIndex: 0, MachineID: "box", SessionID: "s0", At: base}}
		for _, st := range []assistantwire.RolePipelineState{assistantwire.RolePipelineReady, assistantwire.RolePipelineRunning, assistantwire.RolePipelineStateRework} {
			p.State = st
			if !CurrentActive(p, RoundState{}) {
				t.Fatalf("CurrentActive(%s) = false", st)
			}
		}
		for _, st := range []assistantwire.RolePipelineState{assistantwire.RolePipelinePendingReview, assistantwire.RolePipelineCompleted, assistantwire.RolePipelineNeedsUser, assistantwire.RolePipelineCancelled} {
			p.State = st
			if CurrentActive(p, RoundState{}) {
				t.Fatalf("CurrentActive(%s) = true", st)
			}
		}
		p.State = assistantwire.RolePipelineRunning
		// Same-microsecond reopen fails closed.
		if CurrentActive(p, RoundState{ReopenedAt: ptr(base)}) {
			t.Fatal("same-microsecond reopen stayed active")
		}
		if !CurrentActive(p, RoundState{ReopenedAt: ptr(base.Add(-time.Microsecond))}) {
			t.Fatal("earlier reopen invalidated newer active pipeline")
		}
		// Non-pipeline replacement after bound work invalidates; same-round hot-swap role-stage stays active.
		if CurrentActive(p, RoundState{Agents: []RoundAgent{{MachineID: "box", SessionID: "rep", Source: "manual", LinkedAt: base.Add(time.Second)}}}) {
			t.Fatal("manual replacement agent left pipeline active")
		}
		if !CurrentActive(p, RoundState{Agents: []RoundAgent{{MachineID: "box", SessionID: "swap", Source: "role-stage", LinkedAt: base.Add(time.Second)}}}) {
			t.Fatal("same-round role-stage hot-swap invalidated active pipeline")
		}
	})

	t.Run("current_final_passed", func(t *testing.T) {
		p := testPipeline(t, 1)
		p.CreatedAt = base
		passedAt := base.Add(5 * time.Second)
		if _, err := Decide(p, assistantwire.RolePipelineReceipt{StageIndex: 0, Kind: assistantwire.RoleReceiptDone, ArtifactRef: "a.md"}, base.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err := Decide(p, assistantwire.RolePipelineReceipt{StageIndex: 1, Kind: assistantwire.RoleReceiptDone, Head: head}, base.Add(2*time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err := Decide(p, assistantwire.RolePipelineReceipt{StageIndex: 2, Kind: assistantwire.RoleReceiptDone, Head: head, Verdict: assistantwire.RoleVerdictPass}, passedAt); err != nil {
			t.Fatal(err)
		}
		if !CurrentFinalPassed(p, RoundState{}) {
			t.Fatal("valid pending_review rejected")
		}
		// Completed on an open to-do must never exempt closeout.
		completed := Clone(p)
		completed.State = assistantwire.RolePipelineCompleted
		if CurrentFinalPassed(completed, RoundState{Done: false}) {
			t.Fatal("completed pipeline exempted open todo")
		}
		if !CurrentFinalPassed(completed, RoundState{Done: true}) {
			t.Fatal("completed pipeline rejected on closed todo")
		}
		// ReopenedAt / ResumedAt / SentAfterReviewAt boundaries (same microsecond fails closed).
		for _, tc := range []struct {
			name string
			st   RoundState
			want bool
		}{
			{"reopened_same_us", RoundState{ReopenedAt: ptr(passedAt)}, false},
			{"reopened_before", RoundState{ReopenedAt: ptr(passedAt.Add(-time.Microsecond))}, true},
			{"resumed_same_us", RoundState{ResumedAt: ptr(passedAt)}, false},
			{"sent_after_review_same_us", RoundState{SentAfterReviewAt: ptr(passedAt)}, false},
			{"post_final_agent_link", RoundState{Agents: []RoundAgent{{MachineID: "box", SessionID: "s0", Source: "manual", LinkedAt: passedAt.Add(time.Microsecond)}}}, false},
			{"post_final_owned_stage_link", RoundState{Agents: []RoundAgent{{MachineID: "box", SessionID: "s0", Source: "role-stage", LinkedAt: passedAt.Add(time.Microsecond)}}}, true},
			{"post_final_owned_seat_link", RoundState{Agents: []RoundAgent{{MachineID: "box", SessionID: "seat-1", Source: "role-seat", LinkedAt: passedAt.Add(time.Microsecond)}}}, true},
			{"pre_final_agent_link", RoundState{Agents: []RoundAgent{{MachineID: "box", SessionID: "s0", Source: "manual", LinkedAt: passedAt}}}, true},
		} {
			if got := CurrentFinalPassed(p, tc.st); got != tc.want {
				t.Fatalf("CurrentFinalPassed(%s) = %t, want %t", tc.name, got, tc.want)
			}
		}
		// BuildRoundState marks SentAfterReviewAt when followedUpAt > latest review or a review invalidated the pass.
		st := BuildRoundState(false, nil, nil, ptr(passedAt.Add(time.Second)), []RoundReview{{At: passedAt}}, nil)
		if st.SentAfterReviewAt == nil || CurrentFinalPassed(p, st) {
			t.Fatalf("BuildRoundState failed to flag follow-up send after review: %+v", st)
		}
		stNoFollow := BuildRoundState(false, nil, nil, ptr(passedAt), []RoundReview{{At: passedAt}}, nil)
		if stNoFollow.SentAfterReviewAt != nil || !CurrentFinalPassed(p, stNoFollow) {
			t.Fatalf("BuildRoundState wrongly flagged review timestamp as follow-up: %+v", stNoFollow)
		}
		stInvalidated := BuildRoundState(false, nil, nil, ptr(passedAt.Add(time.Second)), []RoundReview{{At: passedAt.Add(time.Second), Invalidates: true}}, nil)
		if stInvalidated.SentAfterReviewAt == nil || CurrentFinalPassed(p, stInvalidated) {
			t.Fatalf("BuildRoundState failed to invalidate pass after rework/cancel review: %+v", stInvalidated)
		}
		stNeedsUser := BuildRoundState(false, nil, nil, ptr(passedAt), []RoundReview{{At: passedAt.Add(time.Second), Invalidates: false}}, nil)
		if stNeedsUser.SentAfterReviewAt != nil || !CurrentFinalPassed(p, stNeedsUser) {
			t.Fatalf("BuildRoundState wrongly invalidated pass on needs_user review: %+v", stNeedsUser)
		}
		// ClampAfter (multi-bound), BoundaryTime with multiple priors, and NewWorkBoundaryErr non-unwrapping.
		if clamped := ClampAfter(base, ptr(base), ptr(base.Add(2*time.Microsecond))); !clamped.Equal(base.Add(3 * time.Microsecond)) {
			t.Fatalf("ClampAfter = %v, want %v", clamped, base.Add(3*time.Microsecond))
		}
		boundary := BoundaryTime(base, p, []RoundReview{{At: passedAt.Add(6 * time.Second)}}, ptr(passedAt.Add(4*time.Second)), ptr(passedAt.Add(8*time.Second)))
		if want := passedAt.Add(8*time.Second + time.Microsecond); !boundary.Equal(want) {
			t.Fatalf("BoundaryTime = %v, want %v", boundary, want)
		}
		bErr := NewWorkBoundaryErr(context.DeadlineExceeded)
		if !IsNewWorkBoundaryErr(bErr) || errors.Is(bErr, context.DeadlineExceeded) {
			t.Fatalf("NewWorkBoundaryErr must match IsNewWorkBoundaryErr and never unwrap DeadlineExceeded: %v", bErr)
		}
		needsUser := Clone(p)
		needsUser.State = assistantwire.RolePipelineNeedsUser
		if IsCurrent(needsUser, RoundState{ReopenedAt: ptr(base)}) {
			t.Fatal("IsCurrent kept needs_user current at ReopenedAt == CreatedAt")
		}
		if !IsCurrent(needsUser, RoundState{ReopenedAt: ptr(base.Add(-time.Microsecond))}) {
			t.Fatal("IsCurrent rejected needs_user with earlier ReopenedAt")
		}
		// CurrentActive and SendNeedsBoundary preserve owned stage steering while flagging non-owned or passed pipelines.
		activeP := testPipeline(t, 1)
		activeP.CreatedAt = base
		activeP.StageSessions = []assistantwire.RolePipelineStageSession{{StageIndex: 0, MachineID: "box", SessionID: "s0", At: base}}
		if CurrentActive(activeP, RoundState{ReopenedAt: ptr(base)}) {
			t.Fatal("CurrentActive stayed active at ReopenedAt == CreatedAt")
		}
		if CurrentActive(activeP, RoundState{Agents: []RoundAgent{{MachineID: "box", SessionID: "rep", Source: "manual", LinkedAt: base.Add(time.Microsecond)}}}) {
			t.Fatal("CurrentActive kept active after non-owned replacement link")
		}
		if SendNeedsBoundary(nil, RoundState{}, "box", "s0") {
			t.Fatal("SendNeedsBoundary flagged nil pipeline")
		}
		cancelledP := Clone(activeP)
		cancelledP.State = assistantwire.RolePipelineCancelled
		if SendNeedsBoundary(cancelledP, RoundState{}, "box", "s0") {
			t.Fatal("SendNeedsBoundary flagged cancelled pipeline")
		}
		if SendNeedsBoundary(activeP, RoundState{}, "box", "s0") {
			t.Fatal("SendNeedsBoundary flagged owned active stage worker")
		}
		if !SendNeedsBoundary(activeP, RoundState{}, "box", "other") {
			t.Fatal("SendNeedsBoundary skipped non-owned session on active pipeline")
		}
		// OwnsStageStart allows only the active unbound non-personal current stage with matching CreatedAt.
		unboundP := testPipeline(t, 1)
		unboundP.CreatedAt = base
		if !OwnsStageStart(unboundP, RoundState{}, 0, base) {
			t.Fatal("OwnsStageStart rejected matching unbound active stage")
		}
		for _, tc := range []struct {
			name string
			p    *assistantwire.RolePipeline
			st   RoundState
			idx  int
			at   time.Time
		}{
			{"nil_pipeline", nil, RoundState{}, 0, base},
			{"zero_pipeline_at", unboundP, RoundState{}, 0, time.Time{}},
			{"mismatched_created_at", unboundP, RoundState{}, 0, base.Add(time.Microsecond)},
			{"wrong_stage_index", unboundP, RoundState{}, 1, base},
			{"already_bound", activeP, RoundState{}, 0, base},
			{"pending_review", p, RoundState{}, 2, base},
			{"cancelled", cancelledP, RoundState{}, 0, base},
			{"reopened_round", unboundP, RoundState{ReopenedAt: ptr(base)}, 0, base},
			{"replacement_agent_invalidated", activeP, RoundState{Agents: []RoundAgent{{MachineID: "box", SessionID: "rep", Source: "manual", LinkedAt: base.Add(time.Microsecond)}}}, 0, base},
		} {
			if OwnsStageStart(tc.p, tc.st, tc.idx, tc.at) {
				t.Fatalf("OwnsStageStart(%s) = true, want false", tc.name)
			}
		}
		personalP := Clone(unboundP)
		personalP.Stages[0].PersonalAgent = &assistantwire.RolePersonalAgent{AccountID: "ext", SessionKey: "c1", Name: "Helper"}
		if OwnsStageStart(personalP, RoundState{}, 0, base) {
			t.Fatal("OwnsStageStart allowed personal stage")
		}
		if !SendNeedsBoundary(p, RoundState{}, "box", "s0") {
			t.Fatal("SendNeedsBoundary skipped pending_review pipeline")
		}
		if !SendNeedsBoundary(completed, RoundState{Done: true}, "box", "s0") {
			t.Fatal("SendNeedsBoundary skipped completed pipeline")
		}
		if !SendNeedsBoundary(needsUser, RoundState{}, "box", "s0") {
			t.Fatal("SendNeedsBoundary skipped needs_user pipeline")
		}
		if !SendNeedsBoundary(activeP, RoundState{ReopenedAt: ptr(base)}, "box", "s0") {
			t.Fatal("SendNeedsBoundary skipped reopened active pipeline")
		}
		if err := CheckReplace(p, RoundState{}); !errors.Is(err, ErrConflict) {
			t.Fatalf("CheckReplace current = %v, want ErrConflict", err)
		}
		if err := CheckReplace(p, RoundState{ReopenedAt: ptr(passedAt)}); err != nil {
			t.Fatalf("CheckReplace stale = %v, want nil", err)
		}
		if !ReadonlyCloseBlocked(p, RoundState{}, false, false) || ReadonlyCloseBlocked(nil, RoundState{}, false, false) {
			t.Fatal("ReadonlyCloseBlocked collab-off/nil mismatch")
		}
		if !ReadonlyCloseBlocked(p, RoundState{ReopenedAt: ptr(passedAt)}, true, false) {
			t.Fatal("ReadonlyCloseBlocked allowed reopened stale pipeline")
		}
		if CancelManual(p) {
			t.Fatal("CancelManual allowed pending_review")
		}
		runP := testPipeline(t, 1)
		if !CancelManual(runP) || runP.State != assistantwire.RolePipelineCancelled {
			t.Fatalf("CancelManual running failed: %+v", runP)
		}
	})
}
