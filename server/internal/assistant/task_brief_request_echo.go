package assistant

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// A historical check can quote the request without belonging to the formal brief.
// Hide only that exact, untruncated source-backed echo in the read projection. A
// criterion actually present in the brief remains authoritative, even if similar.
// Storage, scope, original words and revision-bound owner actions are not rewritten.
func withoutRequestEcho(t Todo, brief TaskBrief) Todo {
	canonical := brief.Criteria
	if canonical == nil {
		canonical = brief.DoneWhen
	}
	if len(canonical) > 0 {
		t.GoalReview = nil
	}
	if t.Supervision != nil && len(canonical) == 0 && len(t.Supervision.DoneWhen) == 0 {
		return withGoalReview(t, brief)
	}
	if t.Supervision == nil || brief.Request == nil || brief.Request.Truncated || brief.Request.Part {
		return t
	}
	norm := func(text string) string { return strings.Join(strings.Fields(text), " ") }
	request := norm(brief.Request.Text)
	if request == "" || slices.ContainsFunc(canonical, func(c string) bool { return norm(c) == request }) {
		return t
	}
	same := func(text string) bool { return norm(text) == request }
	out := t
	copy := *t.Supervision
	copy.Criteria = slices.Clone(t.Supervision.Criteria)
	copy.Reviews = slices.Clone(t.Supervision.Reviews)
	for i := range copy.Reviews {
		copy.Reviews[i].Checks = slices.Clone(copy.Reviews[i].Checks)
	}
	out.Supervision = &copy
	out.Supervision.DoneWhen = slices.DeleteFunc(slices.Clone(out.Supervision.DoneWhen), same)
	out.Supervision.Criteria = slices.DeleteFunc(out.Supervision.Criteria, func(c db.TodoCriterion) bool { return same(c.Criterion) })
	for i := range out.Supervision.Reviews {
		out.Supervision.Reviews[i].Checks = slices.DeleteFunc(out.Supervision.Reviews[i].Checks, func(c ReviewCheck) bool { return same(c.Criterion) })
	}
	return out
}

// withGoalReview classifies exact goal/request checks only in a zero-criteria read projection.
// All input slices, formal scope and the persisted review history remain untouched.
func withGoalReview(t Todo, brief TaskBrief) Todo {
	norm := func(text string) string { return strings.Join(strings.Fields(text), " ") }
	goal := strings.TrimSpace(brief.Goal)
	request := ""
	if brief.Request != nil && !brief.Request.Truncated && !brief.Request.Part {
		request = brief.Request.Text
	}
	if goal == "" {
		goal = request
	}
	if norm(goal) == "" {
		return t
	}
	same := func(text string) bool {
		v := norm(text)
		return v != "" && (v == norm(goal) || request != "" && v == norm(request))
	}
	out := t
	projection := &assistantwire.TodoGoalReview{Text: goal}
	if t.GoalReview != nil && t.GoalReview.Text == goal {
		copy := *t.GoalReview
		copy.Artifacts = slices.Clone(copy.Artifacts)
		projection = &copy
	}
	out.GoalReview = projection
	copy := *t.Supervision
	copy.Criteria = slices.DeleteFunc(slices.Clone(t.Supervision.Criteria), func(c db.TodoCriterion) bool { return same(c.Criterion) })
	copy.Reviews = slices.Clone(t.Supervision.Reviews)
	for i := range copy.Reviews {
		checks := slices.Clone(copy.Reviews[i].Checks)
		for _, check := range checks {
			if i == len(copy.Reviews)-1 && same(check.Criterion) {
				projection.Checked = true
				projection.Met = check.Met
				projection.Evidence = check.Evidence
				projection.Artifacts = artifactViews(t, check.Artifacts, &copy.Reviews[i].At)
			}
		}
		copy.Reviews[i].Checks = slices.DeleteFunc(checks, func(c ReviewCheck) bool { return same(c.Criterion) })
	}
	out.Supervision = &copy
	return out
}
