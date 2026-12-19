package collab

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/collabwire"
)

// ReviewRunner runs one reviewer attempt of a review panel: it asks the reviewer's runtime (an Agent session, a model
// call) to judge the assignment and returns its opinion. The Engine calls it concurrently, once per seat and attempt,
// outside its lock. An implementation must return when ctx is done; the Engine also stops waiting for it at the
// attempt's deadline, so a runner that hangs costs a goroutine, never the panel.
type ReviewRunner interface {
	Review(ctx context.Context, assignment collabwire.ReviewAssignment) (collabwire.ReviewOpinion, error)
}

// ReviewRunnerFunc adapts a function to ReviewRunner.
type ReviewRunnerFunc func(ctx context.Context, assignment collabwire.ReviewAssignment) (collabwire.ReviewOpinion, error)

// Review calls f.
func (f ReviewRunnerFunc) Review(ctx context.Context, assignment collabwire.ReviewAssignment) (collabwire.ReviewOpinion, error) {
	return f(ctx, assignment)
}

// WithReviewRunner sets the runner review panels call for every reviewer.
func WithReviewRunner(runner ReviewRunner) EngineOption {
	return func(e *Engine) {
		e.reviewRunner = runner
	}
}

var (
	errReviewBudgetExhausted = errors.New("collab: review panel token budget exhausted")
	errReviewAttemptTimeout  = errors.New("collab: reviewer attempt timed out")
	errReviewInvalidOpinion  = errors.New("collab: reviewer returned no valid verdict")
)

// RunReviewPanel runs a review_panel GroupRun: two or three heterogeneous reviewers judge req.Artifact in parallel
// and their opinions are reduced into one structured ReviewPanelResult. Each completed opinion is appended to the
// group as the reviewer's statement and the result as a summary, and the run converges (or stops at the guardrail that
// ended it). Guardrails: one attempt and the whole panel are bounded by time, failing reviewers are retried at most
// MaxAttempts times, the reviewers together may not exceed MaxTotalTokens, and a reviewer that fails or times out only
// degrades the result. An owner Takeover while the panel runs quarantines its opinions: nothing is appended and the
// verdict is inconclusive.
func (e *Engine) RunReviewPanel(ctx context.Context, req collabwire.ReviewPanelRequest) (collabwire.ReviewPanelResult, error) {
	started, err := e.startReviewPanel(ctx, req)
	if err != nil {
		return collabwire.ReviewPanelResult{}, err
	}
	exec := executeReviewPanel(ctx, started.runner, started.assignments, started.limits, e.now)
	return e.finishReviewPanel(context.WithoutCancel(ctx), ctx.Err(), started, exec)
}

type startedReviewPanel struct {
	runner      ReviewRunner
	groupID     collabwire.GroupID
	runID       collabwire.GroupRunID
	epoch       int
	criteria    []string
	dimensions  []string
	limits      collabwire.ReviewPanelLimits
	assignments []collabwire.ReviewAssignment
	startedAt   time.Time
}

func (e *Engine) startReviewPanel(ctx context.Context, req collabwire.ReviewPanelRequest) (startedReviewPanel, error) {
	defer e.lock()()

	if e.reviewRunner == nil {
		return startedReviewPanel{}, fmt.Errorf("%w: review_panel needs a ReviewRunner (WithReviewRunner)", ErrInvalidPolicy)
	}
	if strings.TrimSpace(req.Artifact) == "" {
		return startedReviewPanel{}, fmt.Errorf("%w: review panel artifact is required", ErrInvalidInput)
	}
	g, ok, err := e.store.GetGroup(ctx, req.GroupID)
	if err != nil {
		return startedReviewPanel{}, err
	}
	if !ok {
		return startedReviewPanel{}, fmt.Errorf("%w: group %s", ErrNotFound, req.GroupID)
	}
	if g.ActiveRunID != "" {
		existing, found, err := e.store.GetRun(ctx, g.ActiveRunID)
		if err != nil {
			return startedReviewPanel{}, err
		}
		if found && (existing.Status == collabwire.GroupRunStatusRunning || existing.Status == collabwire.GroupRunStatusQueued) {
			return startedReviewPanel{}, fmt.Errorf("%w: group %s already has active run %s (%s)",
				ErrInvalidTransition, g.ID, existing.ID, existing.Status)
		}
	}
	actor, isMember, err := e.store.GetMember(ctx, g.ID, req.ActorID)
	if err != nil {
		return startedReviewPanel{}, err
	}
	if !isMember {
		return startedReviewPanel{}, fmt.Errorf("%w: %s", ErrNotGroupMember, req.ActorID)
	}
	if actor.Role == collabwire.GroupMemberRoleObserver {
		return startedReviewPanel{}, fmt.Errorf("%w: observers cannot start a review panel", ErrUnauthorizedSpeaker)
	}
	members, err := e.store.ListMembers(ctx, g.ID)
	if err != nil {
		return startedReviewPanel{}, err
	}
	policy := mergePolicyWithGroupDefaults(g.DefaultPolicy, collabwire.RunPolicy{Mode: collabwire.RunPolicyModeReviewPanel})
	policy.Mode = collabwire.RunPolicyModeReviewPanel
	policy = collabwire.NormalizedPolicy(policy)
	kernel := e.policies[collabwire.RunPolicyModeReviewPanel]
	if kernel == nil {
		return startedReviewPanel{}, fmt.Errorf("%w: no review_panel policy kernel", ErrInvalidPolicy)
	}
	seats, err := resolveReviewSeats(kernel, policy, members, req.Reviewers)
	if err != nil {
		return startedReviewPanel{}, err
	}
	limits := collabwire.NormalizedReviewPanelLimits(req.Limits, len(seats))
	policy.MaxWallClockMs = limits.PanelTimeoutMs
	policy.MaxRounds = 1

	// Read the room before anything is written, so a failure leaves no run behind.
	msgs, err := e.listAllMessages(ctx, g.ID)
	if err != nil {
		return startedReviewPanel{}, err
	}

	now := e.now()
	deadline := now.Add(time.Duration(limits.PanelTimeoutMs) * time.Millisecond)
	queue := make([]collabwire.ParticipantID, 0, len(seats))
	for _, s := range seats {
		queue = append(queue, s.ParticipantID)
	}
	run := collabwire.GroupRun{
		ID:           collabwire.GroupRunID(e.nextID("run")),
		GroupID:      g.ID,
		Topic:        firstNonEmpty(strings.TrimSpace(req.Subject), g.Topic),
		Status:       collabwire.GroupRunStatusRunning,
		Policy:       policy,
		Epoch:        g.Epoch,
		CurrentRound: 1,
		PendingQueue: queue,
		StartedAt:    now,
		DeadlineAt:   deadline,
		UpdatedAt:    now,
	}
	if err := e.store.PutRun(ctx, run); err != nil {
		return startedReviewPanel{}, err
	}
	g.ActiveRunID = run.ID
	g.UpdatedAt = now
	if err := e.store.PutGroup(ctx, g); err != nil {
		return startedReviewPanel{}, err
	}
	e.emit(collabwire.CollabEvent{
		Kind:    collabwire.CollabEventKindRunStarted,
		GroupID: g.ID,
		RunID:   run.ID,
		Epoch:   run.Epoch,
		Detail:  fmt.Sprintf("review panel started with %d reviewers", len(seats)),
		At:      now,
	})
	criteria := cleanReviewLabels(req.Criteria)
	dimensions := cleanReviewLabels(req.Dimensions)
	assignments := make([]collabwire.ReviewAssignment, 0, len(seats))
	for _, seat := range seats {
		permit := e.issuePermitLocked(g.ID, run.ID, run.Epoch, seat.ParticipantID, 1, now, deadline)
		assignments = append(assignments, collabwire.ReviewAssignment{
			Reviewer:     seat,
			Subject:      run.Topic,
			Artifact:     req.Artifact,
			EvidenceRefs: slices.Clone(req.EvidenceRefs),
			Criteria:     slices.Clone(criteria),
			Dimensions:   slices.Clone(dimensions),
			Context:      kernel.BuildContext(g, run, permit, msgs),
		})
		e.emit(collabwire.CollabEvent{
			Kind:    collabwire.CollabEventKindTurnIssued,
			GroupID: g.ID,
			RunID:   run.ID,
			Epoch:   run.Epoch,
			Detail:  string(seat.ParticipantID),
			At:      now,
		})
	}
	return startedReviewPanel{
		runner:      e.reviewRunner,
		groupID:     g.ID,
		runID:       run.ID,
		epoch:       run.Epoch,
		criteria:    criteria,
		dimensions:  dimensions,
		limits:      limits,
		assignments: assignments,
		startedAt:   now,
	}, nil
}

// resolveReviewSeats picks the panel's seats: the requested reviewers, each an eligible member, or else the kernel's
// schedule. It enforces the panel size and that non-empty models differ.
func resolveReviewSeats(kernel PolicyKernel, policy collabwire.RunPolicy, members []collabwire.GroupMember, requested []collabwire.ReviewPanelReviewer) ([]collabwire.ReviewPanelReviewer, error) {
	byID := map[collabwire.ParticipantID]collabwire.GroupMember{}
	for _, m := range members {
		byID[m.ParticipantID] = m
	}
	eligible := kernel.Eligible(policy, members)
	var seats []collabwire.ReviewPanelReviewer
	if len(requested) == 0 {
		run := collabwire.GroupRun{Policy: policy}
		for _, id := range kernel.Schedule(run, members, nil) {
			m := byID[id]
			seats = append(seats, collabwire.ReviewPanelReviewer{ParticipantID: id, DisplayName: m.DisplayName})
		}
	} else {
		for _, r := range requested {
			m, ok := byID[r.ParticipantID]
			if !ok {
				return nil, fmt.Errorf("%w: reviewer %s", ErrNotGroupMember, r.ParticipantID)
			}
			if !slices.Contains(eligible, r.ParticipantID) {
				return nil, fmt.Errorf("%w: %s cannot review autonomously (human, observer or draft-relay member)", ErrUnauthorizedSpeaker, r.ParticipantID)
			}
			if slices.ContainsFunc(seats, func(s collabwire.ReviewPanelReviewer) bool { return s.ParticipantID == r.ParticipantID }) {
				return nil, fmt.Errorf("%w: reviewer %s is listed twice", ErrInvalidInput, r.ParticipantID)
			}
			seat := r
			seat.Model = strings.TrimSpace(seat.Model)
			if seat.DisplayName == "" {
				seat.DisplayName = m.DisplayName
			}
			seats = append(seats, seat)
		}
	}
	if len(seats) < collabwire.ReviewPanelMinReviewers || len(seats) > collabwire.ReviewPanelMaxReviewers {
		return nil, fmt.Errorf("%w: a review panel needs %d to %d eligible reviewers, got %d",
			ErrInvalidInput, collabwire.ReviewPanelMinReviewers, collabwire.ReviewPanelMaxReviewers, len(seats))
	}
	seen := map[string]collabwire.ParticipantID{}
	for _, s := range seats {
		if s.Model == "" {
			continue
		}
		key := strings.ToLower(s.Model)
		if other, dup := seen[key]; dup {
			return nil, fmt.Errorf("%w: reviewers %s and %s use the same model %q; a review panel is heterogeneous",
				ErrInvalidInput, other, s.ParticipantID, s.Model)
		}
		seen[key] = s.ParticipantID
	}
	return seats, nil
}

func cleanReviewLabels(in []string) []string {
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// reviewPanelExecution is what the parallel reviewers produced, before reduction.
type reviewPanelExecution struct {
	outcomes   []collabwire.ReviewerOutcome
	stopReason collabwire.RunStopReason
	tokensUsed int
}

// reviewTokenBook is the panel's shared token budget.
type reviewTokenBook struct {
	mu     sync.Mutex
	used   int
	budget int
}

// spend records tokens and reports whether the budget is now exceeded.
func (b *reviewTokenBook) spend(tokens int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.used += max(0, tokens)
	return b.budget > 0 && b.used > b.budget
}

func (b *reviewTokenBook) remaining() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.budget <= 0 {
		return 0
	}
	return max(0, b.budget-b.used)
}

func (b *reviewTokenBook) total() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used
}

// executeReviewPanel runs every seat in its own goroutine and waits for all of them. Outcomes keep the seats' order.
func executeReviewPanel(ctx context.Context, runner ReviewRunner, seats []collabwire.ReviewAssignment, limits collabwire.ReviewPanelLimits, now func() time.Time) reviewPanelExecution {
	panelTimeout := time.Duration(limits.PanelTimeoutMs) * time.Millisecond
	timed, cancelTimed := context.WithTimeout(ctx, panelTimeout)
	defer cancelTimed()
	panelCtx, cancelPanel := context.WithCancelCause(timed)
	defer cancelPanel(nil)

	book := &reviewTokenBook{budget: limits.MaxTotalTokens}
	outcomes := make([]collabwire.ReviewerOutcome, len(seats))
	var wg sync.WaitGroup
	for i, seat := range seats {
		wg.Go(func() {
			outcomes[i] = runReviewSeat(panelCtx, runner, seat, limits, book, cancelPanel, now)
		})
	}
	wg.Wait()

	stop := collabwire.RunStopReasonCompleted
	switch {
	case errors.Is(context.Cause(panelCtx), errReviewBudgetExhausted):
		stop = collabwire.RunStopReasonCausalBudgetExhausted
	case panelCtx.Err() != nil:
		stop = collabwire.RunStopReasonTimeoutGuardrail
	}
	return reviewPanelExecution{outcomes: outcomes, stopReason: stop, tokensUsed: book.total()}
}

func runReviewSeat(panelCtx context.Context, runner ReviewRunner, seat collabwire.ReviewAssignment, limits collabwire.ReviewPanelLimits,
	book *reviewTokenBook, cancelPanel context.CancelCauseFunc, now func() time.Time) collabwire.ReviewerOutcome {
	out := collabwire.ReviewerOutcome{Reviewer: seat.Reviewer, StartedAt: now()}
	attemptTimeout := time.Duration(limits.ReviewerTimeoutMs) * time.Millisecond
	var lastErr error
	for attempt := 1; attempt <= limits.MaxAttempts; attempt++ {
		if panelCtx.Err() != nil {
			break
		}
		a := seat
		a.Attempt = attempt
		a.TokenBudget = book.remaining()
		a.Deadline = now().Add(attemptTimeout)
		if d, ok := panelCtx.Deadline(); ok && d.Before(a.Deadline) {
			a.Deadline = d
		}
		out.Attempts = attempt
		opinion, err := callReviewer(panelCtx, runner, a, attemptTimeout)
		if err == nil {
			opinion, err = normalizeReviewOpinion(opinion)
		}
		if err != nil {
			lastErr = err
			continue
		}
		out.Status = collabwire.ReviewerStatusCompleted
		out.Opinion = &opinion
		out.FinishedAt = now()
		if book.spend(opinion.TokensUsed) {
			cancelPanel(errReviewBudgetExhausted)
		}
		return out
	}
	out.FinishedAt = now()
	switch {
	case errors.Is(context.Cause(panelCtx), errReviewBudgetExhausted):
		out.Status = collabwire.ReviewerStatusCancelled
		out.Failure = &collabwire.ReviewerFailure{Code: collabwire.ReviewerErrorBudgetExhausted, Message: "the panel's token budget was spent before this reviewer finished"}
	case panelCtx.Err() != nil, errors.Is(lastErr, errReviewAttemptTimeout):
		out.Status = collabwire.ReviewerStatusTimedOut
		out.Failure = &collabwire.ReviewerFailure{Code: collabwire.ReviewerErrorTimeout, Message: "reviewer did not answer before its deadline"}
	case errors.Is(lastErr, errReviewInvalidOpinion):
		out.Status = collabwire.ReviewerStatusInvalid
		out.Failure = &collabwire.ReviewerFailure{Code: collabwire.ReviewerErrorInvalidOpinion, Message: truncateRunes(lastErr.Error(), 300)}
	default:
		out.Status = collabwire.ReviewerStatusFailed
		out.Failure = &collabwire.ReviewerFailure{Code: collabwire.ReviewerErrorFailed}
		if lastErr != nil {
			out.Failure.Message = truncateRunes(lastErr.Error(), 300)
		}
	}
	return out
}

type reviewCallResult struct {
	opinion collabwire.ReviewOpinion
	err     error
}

// callReviewer runs one attempt and stops waiting at the attempt timeout or when the panel ends, whether or not the
// runner honours ctx. The channel is buffered so a late runner never blocks.
func callReviewer(panelCtx context.Context, runner ReviewRunner, a collabwire.ReviewAssignment, timeout time.Duration) (collabwire.ReviewOpinion, error) {
	attemptCtx, cancel := context.WithTimeout(panelCtx, timeout)
	defer cancel()
	done := make(chan reviewCallResult, 1)
	go func() {
		opinion, err := runner.Review(attemptCtx, a)
		done <- reviewCallResult{opinion: opinion, err: err}
	}()
	select {
	case r := <-done:
		if r.err != nil && attemptCtx.Err() != nil && panelCtx.Err() == nil {
			return collabwire.ReviewOpinion{}, errReviewAttemptTimeout
		}
		return r.opinion, r.err
	case <-attemptCtx.Done():
		if panelCtx.Err() != nil {
			return collabwire.ReviewOpinion{}, context.Cause(panelCtx)
		}
		return collabwire.ReviewOpinion{}, errReviewAttemptTimeout
	}
}

// normalizeReviewOpinion rejects an opinion without a valid verdict, clamps scores and drops blank entries.
func normalizeReviewOpinion(op collabwire.ReviewOpinion) (collabwire.ReviewOpinion, error) {
	if !op.Verdict.Valid() {
		return collabwire.ReviewOpinion{}, fmt.Errorf("%w: %q", errReviewInvalidOpinion, op.Verdict)
	}
	out := op
	out.Summary = strings.TrimSpace(op.Summary)
	out.Checks = nil
	for _, c := range op.Checks {
		c.Criterion = strings.TrimSpace(c.Criterion)
		c.Evidence = strings.TrimSpace(c.Evidence)
		if c.Criterion != "" {
			out.Checks = append(out.Checks, c)
		}
	}
	out.Scores = nil
	for _, s := range op.Scores {
		s.Dimension = strings.TrimSpace(s.Dimension)
		s.Score = min(max(s.Score, 0), collabwire.ReviewPanelMaxScore)
		if s.Dimension != "" {
			out.Scores = append(out.Scores, s)
		}
	}
	out.EvidenceRefs = cleanReviewLabels(op.EvidenceRefs)
	out.TokensUsed = max(0, op.TokensUsed)
	return out, nil
}

// reduceReviewPanel folds the outcomes into the panel's structured conclusion.
func reduceReviewPanel(outcomes []collabwire.ReviewerOutcome, criteria, dimensions []string, limits collabwire.ReviewPanelLimits) collabwire.ReviewPanelResult {
	var valid []collabwire.ReviewerOutcome
	degraded := false
	for _, o := range outcomes {
		if o.Status == collabwire.ReviewerStatusCompleted && o.Opinion != nil {
			valid = append(valid, o)
		} else {
			degraded = true
		}
	}
	res := collabwire.ReviewPanelResult{
		QuorumMet: len(valid) >= limits.MinQuorum,
		Degraded:  degraded,
		Reviewers: slices.Clone(outcomes),
	}

	// Criteria: the requested ones in order, then any a reviewer added, in seat order.
	labels := slices.Clone(criteria)
	for _, o := range valid {
		for _, c := range o.Opinion.Checks {
			if !slices.Contains(labels, c.Criterion) {
				labels = append(labels, c.Criterion)
			}
		}
	}
	allMet := true
	for _, label := range labels {
		tally := collabwire.ReviewCriterionTally{Criterion: label}
		var metPos, unmetPos []collabwire.ReviewPosition
		var metEv, unmetEv []string
		for _, o := range valid {
			i := slices.IndexFunc(o.Opinion.Checks, func(c collabwire.ReviewPanelCheck) bool { return c.Criterion == label })
			if i < 0 {
				continue
			}
			c := o.Opinion.Checks[i]
			ev := reviewerLabel(o.Reviewer) + ": " + firstNonEmpty(c.Evidence, "no evidence given")
			pos := collabwire.ReviewPosition{ParticipantID: o.Reviewer.ParticipantID, Model: o.Reviewer.Model}
			if c.Met {
				tally.MetVotes++
				metEv = append(metEv, ev)
				pos.Stance = "met: " + firstNonEmpty(c.Evidence, "no evidence given")
				metPos = append(metPos, pos)
			} else {
				tally.UnmetVotes++
				unmetEv = append(unmetEv, ev)
				pos.Stance = "not met: " + firstNonEmpty(c.Evidence, "no evidence given")
				unmetPos = append(unmetPos, pos)
			}
		}
		// A strict majority of the opinions that judged it; a tie or no vote at all is not met.
		tally.Met = tally.MetVotes > tally.UnmetVotes
		tally.Divergent = tally.MetVotes > 0 && tally.UnmetVotes > 0
		tally.Evidence = append(slices.Clone(metEv), unmetEv...)
		check := collabwire.ReviewPanelCheck{Criterion: label, Met: tally.Met}
		switch {
		case tally.MetVotes+tally.UnmetVotes == 0:
			check.Evidence = "no reviewer judged this criterion"
		case tally.Met:
			check.Evidence = fmt.Sprintf("%d of %d reviewers: %s", tally.MetVotes, tally.MetVotes+tally.UnmetVotes, strings.Join(metEv, "; "))
		default:
			check.Evidence = fmt.Sprintf("%d of %d reviewers found it unmet: %s", tally.UnmetVotes, tally.MetVotes+tally.UnmetVotes, strings.Join(unmetEv, "; "))
		}
		if !tally.Met {
			allMet = false
		}
		if tally.Divergent {
			res.Disagreements = append(res.Disagreements, collabwire.ReviewDisagreement{
				Kind:      collabwire.ReviewDisagreementCriterion,
				Topic:     label,
				Positions: append(metPos, unmetPos...),
			})
		}
		res.Criteria = append(res.Criteria, tally)
		res.Checks = append(res.Checks, check)
	}

	// Dimensions: the requested ones in order, then any a reviewer added.
	dims := slices.Clone(dimensions)
	for _, o := range valid {
		for _, s := range o.Opinion.Scores {
			if !slices.Contains(dims, s.Dimension) {
				dims = append(dims, s.Dimension)
			}
		}
	}
	for _, dim := range dims {
		sum := collabwire.ReviewDimensionSummary{Dimension: dim}
		var positions []collabwire.ReviewPosition
		total := 0
		for _, o := range valid {
			i := slices.IndexFunc(o.Opinion.Scores, func(s collabwire.ReviewDimensionScore) bool { return s.Dimension == dim })
			if i < 0 {
				continue
			}
			s := o.Opinion.Scores[i]
			if sum.Votes == 0 || s.Score < sum.Min {
				sum.Min = s.Score
			}
			if sum.Votes == 0 || s.Score > sum.Max {
				sum.Max = s.Score
			}
			sum.Votes++
			total += s.Score
			stance := fmt.Sprintf("score %d", s.Score)
			if s.Note != "" {
				stance += ": " + s.Note
			}
			positions = append(positions, collabwire.ReviewPosition{ParticipantID: o.Reviewer.ParticipantID, Model: o.Reviewer.Model, Stance: stance})
		}
		if sum.Votes > 0 {
			sum.Mean = (2*total + sum.Votes) / (2 * sum.Votes)
			sum.Spread = sum.Max - sum.Min
			sum.Divergent = sum.Votes > 1 && sum.Spread >= limits.DivergenceSpread
		}
		if sum.Divergent {
			res.Disagreements = append(res.Disagreements, collabwire.ReviewDisagreement{
				Kind:      collabwire.ReviewDisagreementDimension,
				Topic:     dim,
				Positions: positions,
			})
		}
		res.Dimensions = append(res.Dimensions, sum)
	}

	// Verdicts.
	counts := map[collabwire.ReviewVerdict]int{}
	var verdictPositions []collabwire.ReviewPosition
	for _, o := range valid {
		counts[o.Opinion.Verdict]++
		verdictPositions = append(verdictPositions, collabwire.ReviewPosition{
			ParticipantID: o.Reviewer.ParticipantID,
			Model:         o.Reviewer.Model,
			Stance:        string(o.Opinion.Verdict) + reviewSummarySuffix(o.Opinion.Summary),
		})
	}
	if len(counts) > 1 {
		res.Disagreements = append([]collabwire.ReviewDisagreement{{
			Kind:      collabwire.ReviewDisagreementVerdict,
			Topic:     "verdict",
			Positions: verdictPositions,
		}}, res.Disagreements...)
	}
	accept, rework := counts[collabwire.ReviewVerdictAccept], counts[collabwire.ReviewVerdictRework]
	switch {
	case !res.QuorumMet:
		res.Verdict = collabwire.ReviewVerdictInconclusive
	case !allMet:
		res.Verdict = collabwire.ReviewVerdictRework
	case rework > 0 && rework >= accept:
		res.Verdict = collabwire.ReviewVerdictRework
	case accept > 0:
		res.Verdict = collabwire.ReviewVerdictAccept
	default:
		res.Verdict = collabwire.ReviewVerdictInconclusive
	}
	res.Summary = reviewPanelSummary(res, len(valid), len(outcomes))
	return res
}

func reviewerLabel(r collabwire.ReviewPanelReviewer) string {
	name := firstNonEmpty(r.DisplayName, string(r.ParticipantID))
	if r.Model != "" {
		return name + " (" + r.Model + ")"
	}
	return name
}

func reviewSummarySuffix(summary string) string {
	if summary == "" {
		return ""
	}
	return ": " + truncateRunes(summary, 200)
}

func reviewPanelSummary(res collabwire.ReviewPanelResult, valid, seats int) string {
	met := 0
	for _, c := range res.Checks {
		if c.Met {
			met++
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Review panel verdict: %s (%d of %d reviewers answered", res.Verdict, valid, seats)
	if !res.QuorumMet {
		b.WriteString(", quorum not met")
	}
	b.WriteString(").")
	if len(res.Checks) > 0 {
		fmt.Fprintf(&b, " Criteria met: %d of %d.", met, len(res.Checks))
	}
	for _, d := range res.Dimensions {
		if d.Votes > 0 {
			fmt.Fprintf(&b, " %s: %d (range %d-%d).", d.Dimension, d.Mean, d.Min, d.Max)
		}
	}
	if n := len(res.Disagreements); n > 0 {
		topics := make([]string, 0, n)
		for _, d := range res.Disagreements {
			topics = append(topics, d.Topic)
		}
		fmt.Fprintf(&b, " Disagreements: %s.", strings.Join(topics, ", "))
	}
	return b.String()
}

func reviewOpinionText(o collabwire.ReviewerOutcome) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Review verdict: %s", o.Opinion.Verdict)
	if o.Opinion.Summary != "" {
		b.WriteString("\n" + o.Opinion.Summary)
	}
	for _, c := range o.Opinion.Checks {
		mark := "not met"
		if c.Met {
			mark = "met"
		}
		fmt.Fprintf(&b, "\n- [%s] %s", mark, c.Criterion)
		if c.Evidence != "" {
			b.WriteString(": " + c.Evidence)
		}
	}
	for _, s := range o.Opinion.Scores {
		fmt.Fprintf(&b, "\n- %s: %d", s.Dimension, s.Score)
		if s.Note != "" {
			b.WriteString(" (" + s.Note + ")")
		}
	}
	return b.String()
}

// finishReviewPanel reduces the execution and records it in the group, unless an owner Takeover (or anything else)
// ended the run meanwhile, in which case the opinions are quarantined and the verdict is inconclusive.
func (e *Engine) finishReviewPanel(ctx context.Context, callerErr error, s startedReviewPanel, exec reviewPanelExecution) (collabwire.ReviewPanelResult, error) {
	defer e.lock()()

	res := reduceReviewPanel(exec.outcomes, s.criteria, s.dimensions, s.limits)
	res.GroupID = s.groupID
	res.RunID = s.runID
	res.StopReason = exec.stopReason
	res.TokensUsed = exec.tokensUsed
	res.StartedAt = s.startedAt
	now := e.now()
	res.FinishedAt = now
	if exec.stopReason == collabwire.RunStopReasonCausalBudgetExhausted {
		// The budget ended the panel early: what it concluded rests on a partial panel, so it is never an accept.
		res.Degraded = true
		if res.Verdict == collabwire.ReviewVerdictAccept {
			res.Verdict = collabwire.ReviewVerdictInconclusive
		}
		res.Summary = reviewPanelSummary(res, countCompleted(exec.outcomes), len(exec.outcomes)) + " Stopped: token budget exhausted."
	}

	g, ok, err := e.store.GetGroup(ctx, s.groupID)
	if err != nil {
		return res, err
	}
	run, found, err := e.store.GetRun(ctx, s.runID)
	if err != nil {
		return res, err
	}
	if !ok || !found || run.Status != collabwire.GroupRunStatusRunning || run.Epoch != s.epoch || g.ActiveRunID != run.ID || g.Epoch != s.epoch {
		res.Verdict = collabwire.ReviewVerdictInconclusive
		res.StopReason = collabwire.RunStopReasonOwnerTakeover
		if found && run.StopReason != "" {
			res.StopReason = run.StopReason
		}
		res.Summary = "Review panel ended before it finished; its opinions were not recorded."
		e.emit(collabwire.CollabEvent{
			Kind:    collabwire.CollabEventKindLateReplyQuarantined,
			GroupID: s.groupID,
			RunID:   s.runID,
			Epoch:   s.epoch,
			Detail:  "review panel opinions quarantined",
			At:      now,
		})
		return res, callerErr
	}
	if callerErr != nil {
		res.Verdict = collabwire.ReviewVerdictInconclusive
		res.StopReason = collabwire.RunStopReasonTimeoutGuardrail
		if err := e.stopRunWithReasonLocked(ctx, &g, &run, collabwire.RunStopReasonTimeoutGuardrail, now); err != nil {
			return res, err
		}
		return res, callerErr
	}

	for i, o := range exec.outcomes {
		if o.Status != collabwire.ReviewerStatusCompleted || o.Opinion == nil {
			continue
		}
		msg := collabwire.GroupMessage{
			ID:           collabwire.GroupMessageID(e.nextID("msg")),
			GroupID:      g.ID,
			RunID:        run.ID,
			TurnID:       s.assignments[i].Context.Permit.TurnID,
			Round:        1,
			Epoch:        run.Epoch,
			Revision:     1,
			SenderID:     o.Reviewer.ParticipantID,
			SenderName:   reviewerLabel(o.Reviewer),
			SenderKind:   memberKindOr(ctx, e.store, g.ID, o.Reviewer.ParticipantID),
			Kind:         collabwire.GroupMessageKindStatement,
			Text:         reviewOpinionText(o),
			EvidenceRefs: slices.Clone(o.Opinion.EvidenceRefs),
			CreatedAt:    now,
		}
		stored, _, err := e.store.AppendMessage(ctx, msg)
		if err != nil {
			return res, err
		}
		e.emit(collabwire.CollabEvent{
			Kind:      collabwire.CollabEventKindMessageAppended,
			GroupID:   g.ID,
			RunID:     run.ID,
			MessageID: stored.ID,
			Epoch:     run.Epoch,
			At:        now,
		})
	}
	summary := collabwire.GroupMessage{
		ID:         collabwire.GroupMessageID(e.nextID("msg")),
		GroupID:    g.ID,
		RunID:      run.ID,
		Round:      1,
		Epoch:      run.Epoch,
		Revision:   1,
		SenderID:   "system",
		SenderName: "Review Panel",
		SenderKind: collabwire.ParticipantKindPersonaAgent,
		Kind:       collabwire.GroupMessageKindChairSummary,
		Text:       res.Summary,
		CreatedAt:  now,
	}
	stored, _, err := e.store.AppendMessage(ctx, summary)
	if err != nil {
		return res, err
	}
	e.emit(collabwire.CollabEvent{
		Kind:      collabwire.CollabEventKindMessageAppended,
		GroupID:   g.ID,
		RunID:     run.ID,
		MessageID: stored.ID,
		Epoch:     run.Epoch,
		At:        now,
	})

	var objections []string
	for _, d := range res.Disagreements {
		objections = append(objections, fmt.Sprintf("%s: %s", d.Kind, d.Topic))
	}
	run.Resolution = &collabwire.RunResolution{
		Kind:               collabwire.ResolutionKindRecommendation,
		Summary:            res.Summary,
		MinorityObjections: objections,
		CreatedAt:          now,
	}
	run.PendingQueue = nil
	run.ActiveTurn = nil
	run.UpdatedAt = now
	if exec.stopReason == collabwire.RunStopReasonCompleted && res.QuorumMet {
		run.Status = collabwire.GroupRunStatusConverged
		run.StopReason = collabwire.RunStopReasonConverged
	} else {
		run.Status = collabwire.GroupRunStatusStopped
		run.StopReason = exec.stopReason
	}
	if err := e.store.PutRun(ctx, run); err != nil {
		return res, err
	}
	g.ActiveRunID = ""
	g.UpdatedAt = now
	if err := e.store.PutGroup(ctx, g); err != nil {
		return res, err
	}
	e.emit(collabwire.CollabEvent{
		Kind:    collabwire.CollabEventKindRunStopped,
		GroupID: g.ID,
		RunID:   run.ID,
		Epoch:   run.Epoch,
		Detail:  fmt.Sprintf("review panel %s: %s", run.StopReason, res.Verdict),
		At:      now,
	})
	return res, nil
}

func countCompleted(outcomes []collabwire.ReviewerOutcome) int {
	n := 0
	for _, o := range outcomes {
		if o.Status == collabwire.ReviewerStatusCompleted {
			n++
		}
	}
	return n
}

func memberKindOr(ctx context.Context, store Store, groupID collabwire.GroupID, id collabwire.ParticipantID) collabwire.ParticipantKind {
	if m, ok, err := store.GetMember(ctx, groupID, id); err == nil && ok {
		return m.Kind
	}
	return collabwire.ParticipantKindPersonaAgent
}
