package collab_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/collab"
	"github.com/nwverse/persona/server/internal/collabwire"
)

// scriptedReviewer is one reviewer's behaviour in a test panel.
type scriptedReviewer func(ctx context.Context, a collabwire.ReviewAssignment) (collabwire.ReviewOpinion, error)

// scriptedRunner dispatches each assignment to its reviewer's script and records every assignment it saw.
type scriptedRunner struct {
	mu      sync.Mutex
	scripts map[collabwire.ParticipantID]scriptedReviewer
	seen    []collabwire.ReviewAssignment
}

func (r *scriptedRunner) Review(ctx context.Context, a collabwire.ReviewAssignment) (collabwire.ReviewOpinion, error) {
	r.mu.Lock()
	r.seen = append(r.seen, a)
	script := r.scripts[a.Reviewer.ParticipantID]
	r.mu.Unlock()
	if script == nil {
		return collabwire.ReviewOpinion{}, errors.New("no script")
	}
	return script(ctx, a)
}

func (r *scriptedRunner) assignments() []collabwire.ReviewAssignment {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.seen)
}

func opinion(v collabwire.ReviewVerdict, tokens int, checks map[string]bool, scores map[string]int) scriptedReviewer {
	return func(context.Context, collabwire.ReviewAssignment) (collabwire.ReviewOpinion, error) {
		op := collabwire.ReviewOpinion{Verdict: v, Summary: "looked at it", TokensUsed: tokens}
		for _, c := range []string{"tests pass", "docs updated", "no regressions"} {
			if met, ok := checks[c]; ok {
				op.Checks = append(op.Checks, collabwire.ReviewPanelCheck{Criterion: c, Met: met, Evidence: "checked " + c})
			}
		}
		for _, d := range []string{"correctness", "risk"} {
			if s, ok := scores[d]; ok {
				op.Scores = append(op.Scores, collabwire.ReviewDimensionScore{Dimension: d, Score: s})
			}
		}
		return op, nil
	}
}

// blockUntilDone ignores nothing: it returns only when ctx ends.
func blockUntilDone(ctx context.Context, _ collabwire.ReviewAssignment) (collabwire.ReviewOpinion, error) {
	<-ctx.Done()
	return collabwire.ReviewOpinion{}, ctx.Err()
}

var panelReviewers = []collabwire.ReviewPanelReviewer{
	{ParticipantID: "p_rev_a", Model: "model-alpha"},
	{ParticipantID: "p_rev_b", Model: "model-beta"},
	{ParticipantID: "p_rev_c", Model: "model-gamma"},
}

func setupReviewPanelGroup(t *testing.T, runner collab.ReviewRunner) (*collab.Engine, collabwire.Group) {
	t.Helper()
	ctx := context.Background()
	opts := []collab.EngineOption{collab.WithClock(newFakeClock().Now)}
	if runner != nil {
		opts = append(opts, collab.WithReviewRunner(runner))
	}
	eng := collab.NewEngine(collab.NewMemoryStore(), opts...)
	g, err := eng.CreateGroup(ctx, collabwire.CreateGroupRequest{ID: "grp_review", Name: "Patch review", Topic: "WAL patch"})
	if err != nil {
		t.Fatalf("CreateGroup: %v", err)
	}
	agent := func(id collabwire.ParticipantID, role collabwire.GroupMemberRole) collabwire.AddMemberRequest {
		return collabwire.AddMemberRequest{
			GroupID: g.ID, ParticipantID: id, DisplayName: strings.ToUpper(string(id)),
			Kind: collabwire.ParticipantKindCodingAgent, Role: role,
			Binding: collabwire.ParticipantBinding{
				EndpointKind: collabwire.BindingEndpointKindCodingA2a,
				Capabilities: []collabwire.BindingCapability{
					collabwire.BindingCapabilityStructuredReply, collabwire.BindingCapabilityNonImpersonatingSend,
				},
			},
		}
	}
	reqs := []collabwire.AddMemberRequest{
		{GroupID: g.ID, ParticipantID: "p_owner", DisplayName: "Owner", Kind: collabwire.ParticipantKindHuman, Role: collabwire.GroupMemberRoleOwner},
		agent("p_coder", collabwire.GroupMemberRoleMember),
		agent("p_rev_a", collabwire.GroupMemberRoleReviewer),
		agent("p_rev_b", collabwire.GroupMemberRoleReviewer),
		agent("p_rev_c", collabwire.GroupMemberRoleReviewer),
		{GroupID: g.ID, ParticipantID: "p_observer", DisplayName: "Observer", Kind: collabwire.ParticipantKindPersonaAgent, Role: collabwire.GroupMemberRoleObserver},
	}
	for _, m := range reqs {
		if _, err := eng.AddMember(ctx, m); err != nil {
			t.Fatalf("AddMember(%s): %v", m.ParticipantID, err)
		}
	}
	return eng, g
}

func panelRequest(g collabwire.Group, limits collabwire.ReviewPanelLimits) collabwire.ReviewPanelRequest {
	return collabwire.ReviewPanelRequest{
		GroupID:    g.ID,
		ActorID:    "p_owner",
		Subject:    "Review the WAL patch",
		Artifact:   "diff --git a/wal.go b/wal.go",
		Criteria:   []string{"tests pass", "docs updated"},
		Dimensions: []string{"correctness", "risk"},
		Reviewers:  slices.Clone(panelReviewers),
		Limits:     limits,
	}
}

func outcomeOf(t *testing.T, res collabwire.ReviewPanelResult, id collabwire.ParticipantID) collabwire.ReviewerOutcome {
	t.Helper()
	for _, o := range res.Reviewers {
		if o.Reviewer.ParticipantID == id {
			return o
		}
	}
	t.Fatalf("no outcome for %s in %+v", id, res.Reviewers)
	return collabwire.ReviewerOutcome{}
}

func runMessages(t *testing.T, eng *collab.Engine, g collabwire.Group, runID collabwire.GroupRunID) []collabwire.GroupMessage {
	t.Helper()
	msgs, _, _, err := eng.ListGroupMessages(context.Background(), g.ID, 0, 0, 100)
	if err != nil {
		t.Fatalf("ListGroupMessages: %v", err)
	}
	var out []collabwire.GroupMessage
	for _, m := range msgs {
		if m.RunID == runID {
			out = append(out, m)
		}
	}
	return out
}

func TestReviewPanelRunsHeterogeneousReviewersConcurrently(t *testing.T) {
	var started atomic.Int32
	allIn := make(chan struct{})
	barrier := func(next scriptedReviewer) scriptedReviewer {
		return func(ctx context.Context, a collabwire.ReviewAssignment) (collabwire.ReviewOpinion, error) {
			if started.Add(1) == 3 {
				close(allIn)
			}
			select {
			case <-allIn:
			case <-ctx.Done():
				return collabwire.ReviewOpinion{}, errors.New("reviewers were not run in parallel")
			}
			return next(ctx, a)
		}
	}
	met := map[string]bool{"tests pass": true, "docs updated": true}
	runner := &scriptedRunner{scripts: map[collabwire.ParticipantID]scriptedReviewer{
		"p_rev_a": barrier(opinion(collabwire.ReviewVerdictAccept, 10, met, map[string]int{"correctness": 90, "risk": 80})),
		"p_rev_b": barrier(opinion(collabwire.ReviewVerdictAccept, 20, met, map[string]int{"correctness": 85, "risk": 75})),
		"p_rev_c": barrier(opinion(collabwire.ReviewVerdictAccept, 30, met, map[string]int{"correctness": 80, "risk": 70})),
	}}
	eng, g := setupReviewPanelGroup(t, runner)

	res, err := eng.RunReviewPanel(context.Background(), panelRequest(g, collabwire.ReviewPanelLimits{ReviewerTimeoutMs: 5_000}))
	if err != nil {
		t.Fatalf("RunReviewPanel: %v", err)
	}
	if res.Verdict != collabwire.ReviewVerdictAccept || !res.QuorumMet || res.Degraded {
		t.Fatalf("verdict=%s quorum=%v degraded=%v, want accept/true/false; %s", res.Verdict, res.QuorumMet, res.Degraded, res.Summary)
	}
	if res.StopReason != collabwire.RunStopReasonCompleted || res.TokensUsed != 60 {
		t.Fatalf("stop=%s tokens=%d, want completed/60", res.StopReason, res.TokensUsed)
	}
	if len(res.Checks) != 2 || !res.Checks[0].Met || !res.Checks[1].Met || res.Checks[0].Criterion != "tests pass" {
		t.Fatalf("checks = %+v", res.Checks)
	}
	if len(res.Dimensions) != 2 || res.Dimensions[0].Mean != 85 || res.Dimensions[0].Spread != 10 || res.Dimensions[0].Divergent {
		t.Fatalf("dimensions = %+v", res.Dimensions)
	}
	if len(res.Disagreements) != 0 {
		t.Fatalf("unexpected disagreements %+v", res.Disagreements)
	}

	// Each seat got its own permit, its model and the scoped context.
	seen := runner.assignments()
	if len(seen) != 3 {
		t.Fatalf("assignments = %d, want 3", len(seen))
	}
	permits := map[collabwire.GroupTurnID]bool{}
	for _, a := range seen {
		if a.Context.Permit.SpeakerID != a.Reviewer.ParticipantID || a.Context.Permit.RunID != res.RunID {
			t.Errorf("assignment for %s carries permit %+v", a.Reviewer.ParticipantID, a.Context.Permit)
		}
		if a.Reviewer.Model == "" || a.Attempt != 1 || a.Artifact == "" || len(a.Criteria) != 2 || a.Deadline.IsZero() {
			t.Errorf("incomplete assignment %+v", a)
		}
		permits[a.Context.Permit.TurnID] = true
	}
	if len(permits) != 3 {
		t.Errorf("permits not distinct: %v", permits)
	}

	run, err := eng.GetRun(context.Background(), res.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != collabwire.GroupRunStatusConverged || run.Policy.Mode != collabwire.RunPolicyModeReviewPanel || run.Resolution == nil {
		t.Fatalf("run = %+v", run)
	}
	msgs := runMessages(t, eng, g, res.RunID)
	if len(msgs) != 4 {
		t.Fatalf("run messages = %d, want 3 statements + 1 summary", len(msgs))
	}
	if last := msgs[3]; last.Kind != collabwire.GroupMessageKindChairSummary || !strings.Contains(last.Text, "accept") {
		t.Fatalf("summary message = %+v", last)
	}
	group, _ := eng.GetGroup(context.Background(), g.ID)
	if group.ActiveRunID != "" {
		t.Fatalf("group still has active run %s", group.ActiveRunID)
	}
}

func TestReviewPanelAggregatesDisagreementsIntoStructuredResult(t *testing.T) {
	runner := &scriptedRunner{scripts: map[collabwire.ParticipantID]scriptedReviewer{
		"p_rev_a": opinion(collabwire.ReviewVerdictAccept, 0, map[string]bool{"tests pass": true, "docs updated": true}, map[string]int{"correctness": 90, "risk": 70}),
		"p_rev_b": opinion(collabwire.ReviewVerdictAccept, 0, map[string]bool{"tests pass": true, "docs updated": false}, map[string]int{"correctness": 40, "risk": 70}),
		"p_rev_c": opinion(collabwire.ReviewVerdictRework, 0, map[string]bool{"tests pass": true, "docs updated": false, "no regressions": false}, map[string]int{"correctness": 85, "risk": 60}),
	}}
	eng, g := setupReviewPanelGroup(t, runner)

	res, err := eng.RunReviewPanel(context.Background(), panelRequest(g, collabwire.ReviewPanelLimits{}))
	if err != nil {
		t.Fatalf("RunReviewPanel: %v", err)
	}
	if res.Verdict != collabwire.ReviewVerdictRework {
		t.Fatalf("verdict = %s, want rework (docs updated failed 1:2); %s", res.Verdict, res.Summary)
	}
	// Requested criteria first, then the one a reviewer added.
	wantCriteria := []string{"tests pass", "docs updated", "no regressions"}
	if len(res.Criteria) != 3 {
		t.Fatalf("criteria = %+v", res.Criteria)
	}
	for i, c := range res.Criteria {
		if c.Criterion != wantCriteria[i] || res.Checks[i].Criterion != wantCriteria[i] {
			t.Fatalf("criterion %d = %q, want %q", i, c.Criterion, wantCriteria[i])
		}
	}
	if c := res.Criteria[0]; !c.Met || c.MetVotes != 3 || c.Divergent {
		t.Errorf("tests pass tally = %+v", c)
	}
	if c := res.Criteria[1]; c.Met || c.MetVotes != 1 || c.UnmetVotes != 2 || !c.Divergent || len(c.Evidence) != 3 {
		t.Errorf("docs updated tally = %+v", c)
	}
	if chk := res.Checks[1]; chk.Met || !strings.Contains(chk.Evidence, "2 of 3") || !strings.Contains(chk.Evidence, "model-beta") {
		t.Errorf("docs updated check = %+v", chk)
	}
	if c := res.Criteria[2]; c.Met || c.UnmetVotes != 1 || c.Divergent {
		t.Errorf("no regressions tally = %+v", c)
	}
	if d := res.Dimensions[0]; d.Dimension != "correctness" || d.Min != 40 || d.Max != 90 || d.Spread != 50 || !d.Divergent || d.Mean != 72 {
		t.Errorf("correctness = %+v", d)
	}
	if d := res.Dimensions[1]; d.Divergent || d.Spread != 10 {
		t.Errorf("risk = %+v", d)
	}
	var kinds []string
	for _, d := range res.Disagreements {
		kinds = append(kinds, string(d.Kind)+":"+d.Topic)
	}
	want := []string{"verdict:verdict", "criterion:docs updated", "dimension:correctness"}
	if !slices.Equal(kinds, want) {
		t.Fatalf("disagreements = %v, want %v", kinds, want)
	}
	if v := res.Disagreements[0]; len(v.Positions) != 3 || v.Positions[2].Model != "model-gamma" || !strings.HasPrefix(v.Positions[2].Stance, "rework") {
		t.Errorf("verdict positions = %+v", v.Positions)
	}
	run, _ := eng.GetRun(context.Background(), res.RunID)
	if run.Resolution == nil || len(run.Resolution.MinorityObjections) != 3 {
		t.Fatalf("resolution = %+v", run.Resolution)
	}
}

func TestReviewPanelDegradesOnPartialTimeoutAndFailure(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	var bCalls atomic.Int32
	met := map[string]bool{"tests pass": true, "docs updated": true}
	runner := &scriptedRunner{scripts: map[collabwire.ParticipantID]scriptedReviewer{
		"p_rev_a": opinion(collabwire.ReviewVerdictAccept, 0, met, nil),
		// B fails once, then answers on its retry.
		"p_rev_b": func(ctx context.Context, a collabwire.ReviewAssignment) (collabwire.ReviewOpinion, error) {
			if bCalls.Add(1) == 1 {
				return collabwire.ReviewOpinion{}, errors.New("runtime unavailable")
			}
			return opinion(collabwire.ReviewVerdictAccept, 0, met, nil)(ctx, a)
		},
		// C ignores its context and never answers in time; the panel must not wait for it.
		"p_rev_c": func(context.Context, collabwire.ReviewAssignment) (collabwire.ReviewOpinion, error) {
			<-release
			return collabwire.ReviewOpinion{}, errors.New("too late")
		},
	}}
	eng, g := setupReviewPanelGroup(t, runner)

	begin := time.Now()
	res, err := eng.RunReviewPanel(context.Background(), panelRequest(g, collabwire.ReviewPanelLimits{
		ReviewerTimeoutMs: 40, PanelTimeoutMs: 5_000, MaxAttempts: 2,
	}))
	if err != nil {
		t.Fatalf("RunReviewPanel: %v", err)
	}
	if elapsed := time.Since(begin); elapsed > 3*time.Second {
		t.Fatalf("panel waited %v for a hung reviewer", elapsed)
	}
	if res.Verdict != collabwire.ReviewVerdictAccept || !res.QuorumMet || !res.Degraded || res.StopReason != collabwire.RunStopReasonCompleted {
		t.Fatalf("verdict=%s quorum=%v degraded=%v stop=%s", res.Verdict, res.QuorumMet, res.Degraded, res.StopReason)
	}
	if o := outcomeOf(t, res, "p_rev_b"); o.Status != collabwire.ReviewerStatusCompleted || o.Attempts != 2 || o.Failure != nil {
		t.Errorf("B outcome = %+v, want completed on attempt 2", o)
	}
	if o := outcomeOf(t, res, "p_rev_c"); o.Status != collabwire.ReviewerStatusTimedOut || o.Attempts != 2 || o.Opinion != nil ||
		o.Failure == nil || o.Failure.Code != collabwire.ReviewerErrorTimeout {
		t.Errorf("C outcome = %+v, want timed out after 2 attempts", o)
	}
	if !strings.Contains(res.Summary, "2 of 3 reviewers") {
		t.Errorf("summary = %q", res.Summary)
	}
	if msgs := runMessages(t, eng, g, res.RunID); len(msgs) != 3 {
		t.Fatalf("run messages = %d, want 2 statements + summary", len(msgs))
	}
}

func TestReviewPanelFailingReviewerDoesNotBlockTwoSeatPanel(t *testing.T) {
	runner := &scriptedRunner{scripts: map[collabwire.ParticipantID]scriptedReviewer{
		"p_rev_a": opinion(collabwire.ReviewVerdictRework, 0, map[string]bool{"tests pass": false}, nil),
		"p_rev_b": func(context.Context, collabwire.ReviewAssignment) (collabwire.ReviewOpinion, error) {
			return collabwire.ReviewOpinion{}, errors.New("model quota exceeded")
		},
	}}
	eng, g := setupReviewPanelGroup(t, runner)
	req := panelRequest(g, collabwire.ReviewPanelLimits{MaxAttempts: 3})
	req.Reviewers = req.Reviewers[:2]
	res, err := eng.RunReviewPanel(context.Background(), req)
	if err != nil {
		t.Fatalf("RunReviewPanel: %v", err)
	}
	if o := outcomeOf(t, res, "p_rev_b"); o.Status != collabwire.ReviewerStatusFailed || o.Attempts != 3 || o.Failure == nil ||
		o.Failure.Code != collabwire.ReviewerErrorFailed || !strings.Contains(o.Failure.Message, "quota") {
		t.Fatalf("B outcome = %+v", o)
	}
	if !res.QuorumMet || !res.Degraded || res.Verdict != collabwire.ReviewVerdictRework {
		t.Fatalf("verdict=%s quorum=%v degraded=%v", res.Verdict, res.QuorumMet, res.Degraded)
	}
	// "docs updated" was requested but nobody judged it: never met.
	if c := res.Checks[1]; c.Met || c.Evidence != "no reviewer judged this criterion" {
		t.Errorf("unjudged check = %+v", c)
	}
}

func TestReviewPanelInvalidOpinionIsExcluded(t *testing.T) {
	met := map[string]bool{"tests pass": true, "docs updated": true}
	runner := &scriptedRunner{scripts: map[collabwire.ParticipantID]scriptedReviewer{
		"p_rev_a": opinion(collabwire.ReviewVerdictAccept, 0, met, map[string]int{"correctness": 250}),
		"p_rev_b": opinion(collabwire.ReviewVerdictAccept, 0, met, map[string]int{"correctness": -5}),
		"p_rev_c": opinion("lgtm", 0, met, nil),
	}}
	eng, g := setupReviewPanelGroup(t, runner)
	res, err := eng.RunReviewPanel(context.Background(), panelRequest(g, collabwire.ReviewPanelLimits{}))
	if err != nil {
		t.Fatalf("RunReviewPanel: %v", err)
	}
	if o := outcomeOf(t, res, "p_rev_c"); o.Status != collabwire.ReviewerStatusInvalid || o.Failure == nil ||
		o.Failure.Code != collabwire.ReviewerErrorInvalidOpinion || !strings.Contains(o.Failure.Message, "lgtm") {
		t.Fatalf("C outcome = %+v, want invalid", o)
	}
	if d := res.Dimensions[0]; d.Max != collabwire.ReviewPanelMaxScore || d.Min != 0 || d.Votes != 2 {
		t.Fatalf("scores not clamped: %+v", d)
	}
	if res.Verdict != collabwire.ReviewVerdictAccept || !res.Degraded {
		t.Fatalf("verdict=%s degraded=%v", res.Verdict, res.Degraded)
	}
}

func TestReviewPanelStopsWhenTokenBudgetExceeded(t *testing.T) {
	runner := &scriptedRunner{scripts: map[collabwire.ParticipantID]scriptedReviewer{
		"p_rev_a": opinion(collabwire.ReviewVerdictAccept, 150, map[string]bool{"tests pass": true, "docs updated": true}, nil),
		"p_rev_b": blockUntilDone,
		"p_rev_c": blockUntilDone,
	}}
	eng, g := setupReviewPanelGroup(t, runner)
	res, err := eng.RunReviewPanel(context.Background(), panelRequest(g, collabwire.ReviewPanelLimits{
		MaxTotalTokens: 100, ReviewerTimeoutMs: 10_000, PanelTimeoutMs: 20_000, MaxAttempts: 3,
	}))
	if err != nil {
		t.Fatalf("RunReviewPanel: %v", err)
	}
	if res.StopReason != collabwire.RunStopReasonCausalBudgetExhausted || res.TokensUsed != 150 {
		t.Fatalf("stop=%s tokens=%d, want causal_budget_exhausted/150", res.StopReason, res.TokensUsed)
	}
	for _, id := range []collabwire.ParticipantID{"p_rev_b", "p_rev_c"} {
		if o := outcomeOf(t, res, id); o.Status != collabwire.ReviewerStatusCancelled || o.Attempts > 1 ||
			o.Failure == nil || o.Failure.Code != collabwire.ReviewerErrorBudgetExhausted {
			t.Errorf("%s outcome = %+v, want cancelled without retries", id, o)
		}
	}
	if res.Verdict == collabwire.ReviewVerdictAccept || !res.Degraded {
		t.Fatalf("a budget-stopped panel must not accept: verdict=%s degraded=%v", res.Verdict, res.Degraded)
	}
	if !strings.Contains(res.Summary, "token budget") {
		t.Errorf("summary = %q", res.Summary)
	}
	if !slices.ContainsFunc(runner.assignments(), func(a collabwire.ReviewAssignment) bool { return a.TokenBudget == 100 }) {
		t.Errorf("no assignment carried the token budget: %+v", runner.assignments())
	}
	run, _ := eng.GetRun(context.Background(), res.RunID)
	if run.Status != collabwire.GroupRunStatusStopped || run.StopReason != collabwire.RunStopReasonCausalBudgetExhausted {
		t.Fatalf("run status=%s stop=%s", run.Status, run.StopReason)
	}
}

func TestReviewPanelTimeoutGuardrail(t *testing.T) {
	runner := &scriptedRunner{scripts: map[collabwire.ParticipantID]scriptedReviewer{
		"p_rev_a": blockUntilDone, "p_rev_b": blockUntilDone, "p_rev_c": blockUntilDone,
	}}
	eng, g := setupReviewPanelGroup(t, runner)
	res, err := eng.RunReviewPanel(context.Background(), panelRequest(g, collabwire.ReviewPanelLimits{
		ReviewerTimeoutMs: 10_000, PanelTimeoutMs: 50, MaxAttempts: 3,
	}))
	if err != nil {
		t.Fatalf("RunReviewPanel: %v", err)
	}
	if res.StopReason != collabwire.RunStopReasonTimeoutGuardrail || res.QuorumMet || res.Verdict != collabwire.ReviewVerdictInconclusive {
		t.Fatalf("stop=%s quorum=%v verdict=%s", res.StopReason, res.QuorumMet, res.Verdict)
	}
	for _, o := range res.Reviewers {
		if o.Status != collabwire.ReviewerStatusTimedOut || o.Attempts != 1 || o.Failure == nil || o.Failure.Code != collabwire.ReviewerErrorTimeout {
			t.Errorf("outcome = %+v, want timed out on its only attempt", o)
		}
	}
	run, _ := eng.GetRun(context.Background(), res.RunID)
	if run.Status != collabwire.GroupRunStatusStopped || run.StopReason != collabwire.RunStopReasonTimeoutGuardrail {
		t.Fatalf("run status=%s stop=%s", run.Status, run.StopReason)
	}
	// The group is free for the next run.
	group, _ := eng.GetGroup(context.Background(), g.ID)
	if group.ActiveRunID != "" {
		t.Fatalf("group still holds run %s", group.ActiveRunID)
	}
}

func TestReviewPanelOwnerTakeoverQuarantinesOpinions(t *testing.T) {
	entered := make(chan struct{}, 3)
	release := make(chan struct{})
	waiting := func(ctx context.Context, a collabwire.ReviewAssignment) (collabwire.ReviewOpinion, error) {
		entered <- struct{}{}
		<-release
		return opinion(collabwire.ReviewVerdictAccept, 0, map[string]bool{"tests pass": true, "docs updated": true}, nil)(ctx, a)
	}
	runner := &scriptedRunner{scripts: map[collabwire.ParticipantID]scriptedReviewer{
		"p_rev_a": waiting, "p_rev_b": waiting, "p_rev_c": waiting,
	}}
	eng, g := setupReviewPanelGroup(t, runner)

	type result struct {
		res collabwire.ReviewPanelResult
		err error
	}
	done := make(chan result, 1)
	go func() {
		res, err := eng.RunReviewPanel(context.Background(), panelRequest(g, collabwire.ReviewPanelLimits{ReviewerTimeoutMs: 10_000}))
		done <- result{res, err}
	}()
	for range 3 {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("reviewers did not start")
		}
	}
	// A second run cannot start while the panel holds the group.
	if _, err := eng.RunReviewPanel(context.Background(), panelRequest(g, collabwire.ReviewPanelLimits{})); !errors.Is(err, collab.ErrInvalidTransition) {
		t.Fatalf("concurrent panel err = %v, want ErrInvalidTransition", err)
	}
	if _, _, err := eng.Takeover(context.Background(), g.ID, "p_owner", "taking this over"); err != nil {
		t.Fatalf("Takeover: %v", err)
	}
	close(release)
	r := <-done
	if r.err != nil {
		t.Fatalf("RunReviewPanel: %v", r.err)
	}
	if r.res.Verdict != collabwire.ReviewVerdictInconclusive || r.res.StopReason != collabwire.RunStopReasonOwnerTakeover {
		t.Fatalf("verdict=%s stop=%s, want inconclusive/owner_takeover", r.res.Verdict, r.res.StopReason)
	}
	for _, m := range runMessages(t, eng, g, r.res.RunID) {
		if m.Kind == collabwire.GroupMessageKindStatement || m.Kind == collabwire.GroupMessageKindChairSummary {
			t.Fatalf("quarantined panel appended %+v", m)
		}
	}
}

func TestReviewPanelCallerCancelStopsRun(t *testing.T) {
	runner := &scriptedRunner{scripts: map[collabwire.ParticipantID]scriptedReviewer{
		"p_rev_a": blockUntilDone, "p_rev_b": blockUntilDone, "p_rev_c": blockUntilDone,
	}}
	eng, g := setupReviewPanelGroup(t, runner)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	res, err := eng.RunReviewPanel(ctx, panelRequest(g, collabwire.ReviewPanelLimits{ReviewerTimeoutMs: 10_000}))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the caller's deadline", err)
	}
	run, _ := eng.GetRun(context.Background(), res.RunID)
	if run.Status != collabwire.GroupRunStatusStopped {
		t.Fatalf("run status = %s, want stopped", run.Status)
	}
}

func TestReviewPanelDefaultSeatsPreferReviewersAndIgnoreOrgGraph(t *testing.T) {
	ctx := context.Background()
	runner := &scriptedRunner{scripts: map[collabwire.ParticipantID]scriptedReviewer{}}
	accept := opinion(collabwire.ReviewVerdictAccept, 0, nil, nil)
	for _, id := range []collabwire.ParticipantID{"p_coder", "p_rev_a", "p_rev_b", "p_rev_c"} {
		runner.scripts[id] = accept
	}
	eng, g := setupReviewPanelGroup(t, runner)
	// Linking the group to the frozen org graph must not change who reviews.
	node, err := eng.CreateOrgNode(ctx, collabwire.CreateOrgNodeRequest{Name: "Storage", Kind: collabwire.OrgNodeKindDepartment, OwnerParticipantID: "p_coder"})
	if err != nil {
		t.Fatalf("CreateOrgNode: %v", err)
	}
	if _, err := eng.LinkGroupOrg(ctx, collabwire.LinkGroupOrgRequest{GroupID: g.ID, OrgNodeID: node.ID, Relation: collabwire.GroupOrgRelationReviews}); err != nil {
		t.Fatalf("LinkGroupOrg: %v", err)
	}
	req := panelRequest(g, collabwire.ReviewPanelLimits{})
	req.Reviewers = nil
	req.Criteria = nil
	res, err := eng.RunReviewPanel(ctx, req)
	if err != nil {
		t.Fatalf("RunReviewPanel: %v", err)
	}
	var seats []collabwire.ParticipantID
	for _, o := range res.Reviewers {
		seats = append(seats, o.Reviewer.ParticipantID)
	}
	if want := []collabwire.ParticipantID{"p_rev_a", "p_rev_b", "p_rev_c"}; !slices.Equal(seats, want) {
		t.Fatalf("seats = %v, want reviewers first, capped at 3: %v", seats, want)
	}
	if res.Verdict != collabwire.ReviewVerdictAccept {
		t.Fatalf("verdict = %s", res.Verdict)
	}
}

func TestReviewPanelRejectsInvalidRequests(t *testing.T) {
	ctx := context.Background()
	runner := &scriptedRunner{scripts: map[collabwire.ParticipantID]scriptedReviewer{}}
	eng, g := setupReviewPanelGroup(t, runner)
	cases := []struct {
		name   string
		mutate func(*collabwire.ReviewPanelRequest)
		want   error
	}{
		{"one reviewer", func(r *collabwire.ReviewPanelRequest) { r.Reviewers = r.Reviewers[:1] }, collab.ErrInvalidInput},
		{"four reviewers", func(r *collabwire.ReviewPanelRequest) {
			r.Reviewers = append(r.Reviewers, collabwire.ReviewPanelReviewer{ParticipantID: "p_coder", Model: "model-delta"})
		}, collab.ErrInvalidInput},
		{"same model twice", func(r *collabwire.ReviewPanelRequest) { r.Reviewers[1].Model = "Model-Alpha" }, collab.ErrInvalidInput},
		{"reviewer twice", func(r *collabwire.ReviewPanelRequest) { r.Reviewers[1].ParticipantID = "p_rev_a" }, collab.ErrInvalidInput},
		{"human reviewer", func(r *collabwire.ReviewPanelRequest) { r.Reviewers[0].ParticipantID = "p_owner" }, collab.ErrUnauthorizedSpeaker},
		{"observer reviewer", func(r *collabwire.ReviewPanelRequest) { r.Reviewers[0].ParticipantID = "p_observer" }, collab.ErrUnauthorizedSpeaker},
		{"stranger reviewer", func(r *collabwire.ReviewPanelRequest) { r.Reviewers[0].ParticipantID = "p_stranger" }, collab.ErrNotGroupMember},
		{"observer actor", func(r *collabwire.ReviewPanelRequest) { r.ActorID = "p_observer" }, collab.ErrUnauthorizedSpeaker},
		{"stranger actor", func(r *collabwire.ReviewPanelRequest) { r.ActorID = "p_stranger" }, collab.ErrNotGroupMember},
		{"empty artifact", func(r *collabwire.ReviewPanelRequest) { r.Artifact = "  " }, collab.ErrInvalidInput},
		{"unknown group", func(r *collabwire.ReviewPanelRequest) { r.GroupID = "grp_missing" }, collab.ErrNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := panelRequest(g, collabwire.ReviewPanelLimits{})
			tc.mutate(&req)
			if _, err := eng.RunReviewPanel(ctx, req); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
	if len(runner.assignments()) != 0 {
		t.Fatal("a rejected request reached the runner")
	}
	group, _ := eng.GetGroup(ctx, g.ID)
	if group.ActiveRunID != "" {
		t.Fatal("a rejected request left an active run")
	}

	noRunner, g2 := setupReviewPanelGroup(t, nil)
	if _, err := noRunner.RunReviewPanel(ctx, panelRequest(g2, collabwire.ReviewPanelLimits{})); !errors.Is(err, collab.ErrInvalidPolicy) {
		t.Fatalf("no runner err = %v, want ErrInvalidPolicy", err)
	}
}

func TestReviewPanelRunRejectsSubmitTurn(t *testing.T) {
	entered := make(chan collabwire.ReviewAssignment, 3)
	release := make(chan struct{})
	waiting := func(ctx context.Context, a collabwire.ReviewAssignment) (collabwire.ReviewOpinion, error) {
		entered <- a
		<-release
		return opinion(collabwire.ReviewVerdictAccept, 0, nil, nil)(ctx, a)
	}
	runner := &scriptedRunner{scripts: map[collabwire.ParticipantID]scriptedReviewer{
		"p_rev_a": waiting, "p_rev_b": waiting, "p_rev_c": waiting,
	}}
	eng, g := setupReviewPanelGroup(t, runner)
	done := make(chan error, 1)
	go func() {
		_, err := eng.RunReviewPanel(context.Background(), panelRequest(g, collabwire.ReviewPanelLimits{}))
		done <- err
	}()
	a := <-entered
	// Reviewers answer through the runner, never by speaking with their permit.
	_, err := eng.SubmitTurn(context.Background(), collabwire.SubmitTurnRequest{Permit: a.Context.Permit, Text: "sneaking in"})
	if err == nil {
		t.Fatal("SubmitTurn on a review panel permit succeeded")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("RunReviewPanel: %v", err)
	}
}
