package attentionmetrics

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"

	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

var ageBucketKeys = []string{"lt_1d", "d1_7", "d7_30", "gt_30d"}

func normalizedNow(now time.Time) time.Time {
	if now.IsZero() {
		return time.Now().UTC()
	}
	return now.UTC()
}

func windowStart(now time.Time, days int) time.Time {
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	return day.AddDate(0, 0, -(days - 1))
}

func inWindow(at, since, until time.Time) bool {
	return !at.IsZero() && !at.Before(since) && !at.After(until)
}

func build(in input) w.AttentionMetrics {
	in.now = normalizedNow(in.now)
	return w.AttentionMetrics{
		GeneratedAt: in.now,
		Window7:     buildWindow(in, 7),
		Window30:    buildWindow(in, 30),
	}
}

func buildWindow(in input, days int) w.AttentionWindow {
	since, until := windowStart(in.now, days), in.now
	out := w.AttentionWindow{Days: days, Since: since, Until: until}
	out.Sources = w.AttentionSources{
		Interruptions: w.AttentionSourceUnavailable,
		Confirmations: sourceOrUnavailable(in.confirmationState[days]),
		Todos:         sourceOrUnavailable(in.states.todos),
		Decisions:     sourceOrUnavailable(in.states.decisions),
		Acceptance:    sourceOrUnavailable(in.states.acceptance),
		Reopens:       sourceOrUnavailable(in.states.reopens),
		Reconcile:     sourceOrUnavailable(in.states.reconcile),
	}
	if out.Sources.Confirmations == w.AttentionSourceAvailable {
		for _, row := range in.confirmations[days] {
			out.Confirmations.AutoAuthorized += row.AutoAuthorized
			out.Confirmations.UserNotified += row.UserNotified
		}
	}
	if out.Sources.Todos == w.AttentionSourceAvailable {
		out.Todos = buildTodos(in.todos, since, until)
	}
	out.Queue = buildQueue(in, since, until)
	out.Guardrails.AutoClose = buildAutoCloseGuardrail(in, since, until)
	out.Guardrails.Reconcile = buildReconcileGuardrail(in, since, until)
	return out
}

func sourceOrUnavailable(state sourceState) w.AttentionSourceState {
	if state == stateAvailable {
		return w.AttentionSourceAvailable
	}
	return w.AttentionSourceUnavailable
}

func buildTodos(rows []db.AttentionTodo, since, until time.Time) w.AttentionTodos {
	var out w.AttentionTodos
	for _, row := range rows {
		if row.Open || !inWindow(row.DoneAt, since, until) || row.Failed {
			continue
		}
		out.TotalClosed++
		switch row.DoneBy {
		case "", "user":
			out.OwnerClosed++
		case db.DoneByAuto:
			out.AutoClosed++
		case db.DoneByReview:
			out.ReviewClosed++
		default:
			out.OtherClosed++
		}
	}
	return out
}

type pendingItem struct {
	id      string
	since   time.Time
	kind    string
	expired bool
}

func buildQueue(in input, since, until time.Time) w.AttentionQueue {
	out := w.AttentionQueue{}
	buckets := make([]w.AttentionAgeBucket, len(ageBucketKeys))
	for i, key := range ageBucketKeys {
		buckets[i].Key = key
	}
	pending := pendingItems(in)
	for _, item := range pending {
		age := max(0, in.now.Sub(item.since))
		index := 0
		switch {
		case age >= 30*24*time.Hour:
			index = 3
		case age >= 7*24*time.Hour:
			index = 2
		case age >= 24*time.Hour:
			index = 1
		}
		buckets[index].Total++
		if item.kind == "decision" {
			out.DecisionPending++
			buckets[index].Decision++
			if item.expired {
				out.ExpiredDecisionPending++
			}
		} else {
			out.AcceptancePending++
			buckets[index].Acceptance++
		}
	}
	out.AgeBuckets = buckets

	decisionResponses, acceptanceResponses := uniqueResponses(in, since, until)
	decisionSamples, acceptanceSamples := responseDurations(decisionResponses), responseDurations(acceptanceResponses)
	out.DecisionResponseSamples = len(decisionSamples)
	out.MedianDecisionResponseSeconds = median(decisionSamples)
	out.AcceptanceResponseSamples = len(acceptanceSamples)
	out.MedianAcceptanceResponseSeconds = median(acceptanceSamples)
	all := slices.Concat(decisionSamples, acceptanceSamples)
	out.ResponseSamples = len(all)
	out.MedianResponseSeconds = median(all)
	return out
}

type timedResponse struct {
	answeredAt time.Time
	seconds    int64
}

// responseKey is the stable todo ask-round identity shared by the two write paths. Interaction created_at
// and acceptAsk.AskedAt identify the round; rounding matches Postgres timestamptz with JSON's nanoseconds.
func responseKey(todo string, questionAt time.Time) string {
	if todo == "" || questionAt.IsZero() {
		return ""
	}
	return todo + "\x00" + questionAt.UTC().Round(time.Microsecond).Format(time.RFC3339Nano)
}

func addResponse(out map[string]timedResponse, key string, sample timedResponse) {
	if key == "" {
		return
	}
	if old, ok := out[key]; !ok || sample.answeredAt.Before(old.answeredAt) {
		out[key] = sample
	}
}

// uniqueResponses returns the first valid owner response per todo ask round. A physical decision answer
// may write both todo_decisions and assistant.acceptance; multi-question/superseded card rows may add more.
func uniqueResponses(in input, since, until time.Time) (decisions, acceptances map[string]timedResponse) {
	decisions, acceptances = map[string]timedResponse{}, map[string]timedResponse{}
	if in.states.decisions == stateAvailable {
		for _, row := range in.decisions {
			if !inWindow(row.AnsweredAt, since, until) || row.AskedAt.IsZero() || row.AnsweredAt.Before(row.AskedAt) {
				continue
			}
			addResponse(decisions, responseKey(string(row.TodoID), row.QuestionAt), timedResponse{
				answeredAt: row.AnsweredAt, seconds: durationSeconds(row.AnsweredAt.Sub(row.AskedAt)),
			})
		}
	}
	if in.states.acceptance == stateAvailable {
		for id, ask := range in.acceptance {
			if !ownerAcceptance(ask) || !inWindow(ask.AcceptedAt, since, until) || ask.AskedAt.IsZero() || ask.AcceptedAt.Before(ask.AskedAt) {
				continue
			}
			sample := timedResponse{answeredAt: ask.AcceptedAt, seconds: durationSeconds(ask.AcceptedAt.Sub(ask.AskedAt))}
			if isDecisionAsk(ask) {
				addResponse(decisions, responseKey(id, ask.AskedAt), sample)
			} else {
				addResponse(acceptances, responseKey(id, ask.AskedAt), sample)
			}
		}
	}
	return decisions, acceptances
}

func responseDurations(responses map[string]timedResponse) []int64 {
	out := make([]int64, 0, len(responses))
	for _, response := range responses {
		out = append(out, response.seconds)
	}
	return out
}

func pendingItems(in input) []pendingItem {
	byKey := map[string]pendingItem{}
	askedAt := map[string]time.Time{}
	for _, ask := range in.askTodos {
		if ask.TodoID != "" && !ask.AskedAt.IsZero() {
			askedAt[ask.TodoID] = ask.AskedAt
		}
	}
	if in.states.todos == stateAvailable {
		for _, row := range in.todos {
			id := string(row.ID)
			if !row.Open || !strings.HasPrefix(id, "todo_ask_") {
				continue
			}
			at := askedAt[id]
			if at.IsZero() {
				at = row.CreatedAt
			}
			byKey["decision\x00"+id] = pendingItem{id: id, since: at, kind: "decision", expired: row.Lifecycle == "expired"}
		}
	}
	if in.states.acceptance == stateAvailable {
		for id, ask := range in.acceptance {
			if ask.AskedAt.IsZero() || !ask.AcceptedAt.IsZero() || ask.BySupervisor || ask.ByAssistant || ask.ByDefault ||
				!ask.WithdrawnAt.IsZero() || ask.Superseded || ask.AgentReply != nil {
				continue
			}
			kind := "acceptance"
			if isDecisionAsk(ask) {
				kind = "decision"
			}
			key := kind + "\x00" + id
			if old, ok := byKey[key]; !ok || ask.AskedAt.Before(old.since) {
				byKey[key] = pendingItem{id: id, since: ask.AskedAt, kind: kind}
			}
		}
	}
	out := make([]pendingItem, 0, len(byKey))
	for _, item := range byKey {
		if item.since.IsZero() || item.since.After(in.now) {
			continue
		}
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b pendingItem) int {
		return cmp.Or(strings.Compare(a.kind, b.kind), strings.Compare(a.id, b.id))
	})
	return out
}

func isDecisionAsk(ask acceptanceAsk) bool {
	return strings.TrimSpace(ask.WhyOwner) != "" || strings.EqualFold(strings.TrimSpace(ask.Outcome), "decide")
}

func ownerAcceptance(ask acceptanceAsk) bool {
	return !ask.AcceptedAt.IsZero() && !ask.BySupervisor && !ask.ByAssistant && !ask.ByDefault && ask.WithdrawnAt.IsZero() && !ask.Superseded
}

func durationSeconds(d time.Duration) int64 {
	return int64(math.Round(max(0, d).Seconds()))
}

// median uses the same nearest-rank convention as handoffstats: ceil(n/2)'s sorted sample.
func median(samples []int64) int64 {
	if len(samples) == 0 {
		return 0
	}
	slices.Sort(samples)
	return samples[(len(samples)-1)/2]
}

func buildAutoCloseGuardrail(in input, since, until time.Time) w.AttentionAutoCloseGuardrail {
	out := w.AttentionAutoCloseGuardrail{Available: in.states.todos == stateAvailable && in.states.reopens == stateAvailable}
	closed := map[string]bool{}
	reopened := map[string]bool{}
	if in.states.todos == stateAvailable {
		for _, row := range in.todos {
			if !row.Open && inWindow(row.DoneAt, since, until) && !row.Failed && automaticDoneBy(row.DoneBy) {
				closed[string(row.ID)] = true
			}
		}
	}
	if in.states.reopens == stateAvailable {
		for _, event := range in.reopens {
			if event.Kind != todoReopenedEvent || !inWindow(event.At, since, until) {
				continue
			}
			by, _ := event.Detail["done_by"].(string)
			id, _ := event.Detail["todo"].(string)
			if id == "" || !automaticDoneBy(by) {
				continue
			}
			closed[id] = true
			reopened[id] = true
		}
	}
	out.Closed, out.Reopened = len(closed), len(reopened)
	out.ReopenRate = rate(out.Reopened, out.Closed)
	return out
}

func automaticDoneBy(by string) bool {
	return by == db.DoneByAuto || by == db.DoneByReview
}

func buildReconcileGuardrail(in input, since, until time.Time) w.AttentionReconcileGuardrail {
	out := w.AttentionReconcileGuardrail{Available: in.states.reconcile == stateAvailable}
	if !out.Available {
		return out
	}
	for _, row := range in.reconcile {
		if !inWindow(row.CreatedAt, since, until) {
			continue
		}
		out.Proposed++
		switch row.Status {
		case w.ReconcileProposalConfirmed:
			out.Confirmed++
		case w.ReconcileProposalDismissed:
			out.Dismissed++
		default:
			out.Pending++
		}
	}
	out.DismissalRate = rate(out.Dismissed, out.Confirmed+out.Dismissed)
	return out
}

func rate(numerator, denominator int) *float64 {
	if denominator <= 0 {
		return nil
	}
	value := float64(numerator) / float64(denominator)
	return &value
}
