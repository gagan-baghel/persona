package assistant

import (
	"context"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/acceptgap"
	"github.com/nwverse/persona/server/internal/assistant/acceptlanding"
	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	"github.com/nwverse/persona/server/internal/assistant/turnread"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/closeout"
	"github.com/nwverse/persona/server/internal/proto"
)

var acceptanceEvidenceHasGap = acceptlanding.EvidenceHasGap

var acceptanceReportLabels = acceptlanding.ReportLabels

const (
	acceptanceGapCriterionSource = "unmet criterion"
	acceptanceGapEvidenceSource  = "check evidence"
	acceptanceGapMissingSource   = "Closeout Missing"
	acceptanceGapWaitingSource   = "Closeout Waiting"
)

// acceptanceGap keeps the unstable report text together with the check and, when
// available, the current done_when criterion that gives it a stable identity.
type acceptanceGap struct {
	Text       string
	Criterion  string
	Evidence   string
	CheckIndex int
	Source     string
}

// acceptanceGapDisposition is the supervisor's deferred-scope hand-off. Follow-up
// existence and linkage are enforced again by the review write boundary.
type acceptanceGapDisposition struct {
	scope         string
	followUpID    string
	followUp      Todo
	followUpKnown bool
	// coveredBy is the open task the supervisor registered as carrying the remaining work (#31238). It is an
	// explicit disposition at the same trust level as a bound follow-up, but does not require a deferred_scope line.
	coveredBy      Todo
	coveredByKnown bool
	doneWhen       []string
}

func (s *Service) acceptanceGapDisposition(doneWhen []string, scope, followUpID string) acceptanceGapDisposition {
	d := acceptanceGapDisposition{scope: scope, followUpID: followUpID, doneWhen: doneWhen}
	if followUpID != "" {
		d.followUp, d.followUpKnown = s.todoNow(followUpID)
	}
	return d
}

// withCoveredBy attaches the validated covered-by target to the gap disposition.
func (d acceptanceGapDisposition) withCoveredBy(t Todo) acceptanceGapDisposition {
	d.coveredBy, d.coveredByKnown = t, true
	return d
}

func checkAcceptanceGap(check assistantwire.ReviewCheck, index int, doneWhen []string) (acceptanceGap, bool) {
	criterion := acceptgap.StableCriterion(check.Criterion, doneWhen)
	switch {
	case !check.Met:
		return acceptanceGap{Text: check.Criterion, Criterion: criterion, Evidence: check.Evidence, CheckIndex: index + 1, Source: acceptanceGapCriterionSource}, true
	case acceptanceEvidenceHasGap(check.Evidence):
		return acceptanceGap{Text: check.Evidence, Criterion: criterion, Evidence: check.Evidence, CheckIndex: index + 1, Source: acceptanceGapEvidenceSource}, true
	default:
		return acceptanceGap{}, false
	}
}

// acceptedGapError guards concrete unfinished-work signals even when model-led review
// accepts a short note. Dispositions are recorded in the review, not inferred from optimism.
func (s *Service) acceptedGapError(ctx context.Context, t Todo, checks []assistantwire.ReviewCheck, note, reason string, disposition acceptanceGapDisposition) error {
	declineText := note + "\n" + reason
	var coveredCheckTexts []string
	for i, check := range checks {
		gap, ok := checkAcceptanceGap(check, i, disposition.doneWhen)
		if !ok {
			continue
		}
		if !disposition.covers(gap) && !acceptgap.Declines(declineText, gap.Text, gap.Criterion, acceptlanding.DeclinesGap) {
			return acceptgap.RefusalError(gap.Source, gap.CheckIndex, gap.Text, gap.Criterion)
		}
		coveredCheckTexts = append(coveredCheckTexts, gap.Text, gap.Criterion, gap.Evidence)
	}
	var closeoutGaps []acceptanceGap
	for _, agent := range t.Agents {
		if agent.ReleasedAt != nil || agent.DismissedAt != nil {
			continue
		}
		readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		// Apply the same task attribution as reportedTaskPR: a latest turn that
		// answers another request, a peer/side/injected exchange, or a reply older
		// than the link is not this task's report and cannot gate it. Unlike the PR
		// reader, re-fetch a clipped final report in full so a Missing/Waiting line
		// past the preview limit is still seen (ARK review #21629).
		items, _, _, attributed := s.attributedTaskTurn(readCtx, t, agent)
		var answer string
		if attributed {
			_, preview := turnread.Exchange(items)
			answer = s.taskAnswer(readCtx, agent.MachineID, agent.SessionID, items, preview)
		}
		cancel()
		if !attributed {
			continue
		}
		if report := deliveryCloseout(acceptanceReportLabels.Replace(answer)); report != "" {
			if c, _, ok := closeout.Parse(report); ok {
				// An outstanding Closeout Waiting line is the same hand-off signal as
				// Missing: bare acceptance must name a disposition for it too (#21629).
				if c.Missing != "" {
					closeoutGaps = append(closeoutGaps, acceptanceGap{Text: c.Missing, Source: acceptanceGapMissingSource})
				}
				if c.Waiting != "" {
					closeoutGaps = append(closeoutGaps, acceptanceGap{Text: c.Waiting, Source: acceptanceGapWaitingSource})
				}
			}
		}
	}
	// The existing write-boundary guard validates that this follow-up is open and linked.
	for _, gap := range closeoutGaps {
		if disposition.covers(gap) || acceptgap.BridgesCoveredGap(gap.Text, coveredCheckTexts) || acceptgap.Declines(declineText, gap.Text, gap.Criterion, acceptlanding.DeclinesGap) {
			continue
		}
		return acceptgap.RefusalError(gap.Source, gap.CheckIndex, gap.Text, gap.Criterion)
	}
	return nil
}

// covers reports whether the supervisor named this gap through the deferred scope (acceptgap.CoversWithTitle), or explicitly
// registered an open task that carries the remaining work (#31238). A valid covered-by target is itself the disposition:
// the relation is audited on the task and the target's terminal state wakes the supervisor for a look-back, so the gap
// is not silently dropped.
func (d acceptanceGapDisposition) covers(gap acceptanceGap) bool {
	if d.coveredByKnown && d.coveredBy.ID != "" {
		return true
	}
	var title string
	var parts []string
	if d.followUpKnown {
		title = d.followUp.Title
		if d.followUp.Supervision != nil {
			parts = d.followUp.Supervision.DoneWhen
		}
		parts = acceptgap.FollowUpParts(title, d.followUp.Notes, parts...)
	}
	return acceptgap.CoversWithTitle(d.scope, d.followUpID, title, parts, gap.Text, gap.Criterion)
}

// Deferred or explicitly declined checks remain unmet in the persisted review. Only
// their acceptance-proof requirement is settled; unrelated criteria still need proof.
func completeGapReviewCriteriaError(doneWhen []string, checks []assistantwire.ReviewCheck, note, reason string, disposition acceptanceGapDisposition) error {
	proof := slices.Clone(checks)
	declineText := note + "\n" + reason
	for i, check := range proof {
		gap, unfinished := checkAcceptanceGap(check, i, doneWhen)
		if unfinished && (disposition.covers(gap) || acceptgap.Declines(declineText, gap.Text, gap.Criterion, acceptlanding.DeclinesGap)) {
			// Validate shape/coverage with the disposition as proof. Never persist this copy:
			// the original unmet check and its evidence remain in the review audit.
			proof[i].Met = true
			proof[i].Evidence = "Explicit gap disposition recorded in the review"
		}
	}
	return taskapp.CompleteReviewCriteriaError(doneWhen, proof)
}

func (s *Service) acceptLandingGuards(ctx context.Context, t Todo, a taskReviewArgs, checks []ReviewCheck, readonly bool) error {
	cfg := s.settings(ctx)
	on := func(p *bool) bool { return p != nil && *p }
	brief, _ := s.committedBriefOfTodo(t.ID)
	links := make([]string, len(a.Links))
	for i, l := range a.Links {
		links[i] = l.URL
	}
	facts := func(rep string, items []proto.Item, code bool) acceptlanding.ReviewFacts {
		return acceptlanding.NewReviewFacts(t.ID, brief.Goal, brief.CompletionModeNow).Delivery(t.PRURL, a.Link, links, checks).Review(a.Note, a.Reason, a.DeferredScope, a.FollowUpTodoID).Turn(rep, items, code, ciPRURL.MatchString, repository.OtherReviewLink, clip)
	}
	if !readonly && on(cfg.AcceptGoalLandingCheck) {
		if err := acceptlanding.G1Refusal(facts("", nil, false).Code(func() bool { return s.codeDelivery(ctx, t) }), true); err != nil {
			return err
		}
	}
	checkLanding := !readonly && on(cfg.AcceptUnlandedFollowupRequired)
	if checkLanding || on(cfg.HandoffRequiresStructure) {
		rep, items := s.landingReportItems(ctx, t)
		if checkLanding {
			criteria := []string{}
			if t.Supervision != nil {
				for _, c := range t.Supervision.Criteria {
					criteria = append(criteria, c.Criterion)
				}
			}
			rp, _, _, _, _ := s.todoLinkedDeliveryRefs(context.Background(), t.ID, t.PRURL)
			code := acceptlanding.CodeContext(brief.Goal, criteria, t.PRURL, t.PRs, len(rp))
			if err := acceptlanding.G2Refusal(facts(rep, nil, code), true); err != nil {
				return err
			}
		}
		if on(cfg.HandoffRequiresStructure) {
			if err := acceptlanding.G3Refusal(facts(rep, items, false), true); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) landingReportItems(ctx context.Context, t Todo) (string, []proto.Item) {
	for _, ag := range t.Agents {
		if ag.ReleasedAt != nil || ag.DismissedAt != nil {
			continue
		}
		c, cancel := context.WithTimeout(ctx, 2*time.Second)
		items, _, _, ok := s.attributedTaskTurn(c, t, ag)
		ans := ""
		if ok {
			_, prev := turnread.Exchange(items)
			ans = s.taskAnswer(c, ag.MachineID, ag.SessionID, items, prev)
		}
		cancel()
		if ok {
			return deliveryCloseout(acceptanceReportLabels.Replace(ans)), items
		}
	}
	return "", nil
}
