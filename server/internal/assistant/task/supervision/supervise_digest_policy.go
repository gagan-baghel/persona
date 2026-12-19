package supervision

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/answerlang"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const (
	defaultSupervisionDigestBatchMinutes  = 10
	defaultSupervisionTodoIntervalMinutes = 10
	defaultSupervisionDedupWindowMinutes  = 30
	maxSupervisionDigestMinutes           = 1440

	// UrgencyRoutine and UrgencyImmediate are the urgency verdicts the policy records on a notice: it may wait for its
	// merge window, or it wakes its recipient now.
	UrgencyRoutine   = "routine"
	UrgencyImmediate = "immediate"
)

// ValidMinutes reports whether v is a valid saved value of the policy's minute settings: unset, or 0 to 1440.
func ValidMinutes(v *int) bool {
	return v == nil || *v >= 0 && *v <= maxSupervisionDigestMinutes
}

// PolicyOf is the routine-wake policy in effect (the root's supervisionDigestPolicy): on is the unified policy,
// not merely the legacy batch interval, and batchWait, todoWait and dedupWait are the merge window, the same-to-do
// interval and the deduplication window. It resolves optional values without changing the unset/default path. Invalid
// saved values fall back to the same behavior as an absent value, as the old batch setting did. legacyBatchMinutes is
// the legacy batch setting's valid value (zero for none); enabled is the master switch and the three minutes the saved
// values, nil when unset.
func PolicyOf(legacyBatchMinutes int, enabled *bool, batch, todoInterval, dedupWindow *int) (on bool,
	batchWait, todoWait, dedupWait time.Duration) {
	batchMinutes := legacyBatchMinutes
	if enabled == nil {
		return false, time.Duration(batchMinutes) * time.Minute, 0, 0
	}
	if !*enabled {
		// An explicit user switch off also disables a legacy manager-pinned interval. The untouched/unset case above
		// is the exact pre-#24025 upgrade path.
		return false, 0, 0, 0
	}
	if batch == nil {
		batchMinutes = defaultSupervisionDigestBatchMinutes
	}
	todoMinutes := defaultSupervisionTodoIntervalMinutes
	if todoInterval != nil && ValidMinutes(todoInterval) {
		todoMinutes = *todoInterval
	}
	dedupMinutes := defaultSupervisionDedupWindowMinutes
	if dedupWindow != nil && ValidMinutes(dedupWindow) {
		dedupMinutes = *dedupWindow
	}
	return true, time.Duration(batchMinutes) * time.Minute, time.Duration(todoMinutes) * time.Minute,
		time.Duration(dedupMinutes) * time.Minute
}

// SwitchOn reports the new unified policy, not the legacy manager-pinned batch. An unset master keeps that older
// batch behavior without making the new switch appear on; turning the new policy on is always explicit.
func SwitchOn(enabled *bool) bool {
	return enabled != nil && *enabled
}

// BatchViewMinutes exposes the effective merge value (batchWait) while the unified policy is on, so a nil saved
// value reads as its 10-minute default. Off/legacy keep the saved number, including zero (legacyBatchMinutes).
func BatchViewMinutes(on bool, batchWait time.Duration, legacyBatchMinutes int) int {
	if on {
		return int(batchWait / time.Minute)
	}
	return legacyBatchMinutes
}

// digestUrgencyWith returns one canWait value per input. Every failure mode is false (wake now): a model cannot decide,
// an item is missing, a number repeats or is out of range, the JSON is unusable, or a verdict has no explanation.
func digestUrgencyWith(ctx context.Context, m Model, lang i18n.Lang, items []supervisionTriageItem) []bool {
	canWait := make([]bool, len(items))
	if len(items) == 0 {
		return canWait
	}
	var reply struct {
		Verdicts []supervisionTriageVerdict `json:"verdicts"`
	}
	input, _ := json.Marshal(items)
	if err := m.JSON(ctx, prompts.RenderSupervisionDigestUrgency(answerlang.Of(string(lang))), string(input), &reply); err != nil {
		return canWait
	}
	seen := make([]bool, len(items))
	for _, v := range reply.Verdicts {
		i := v.Number - 1
		if i < 0 || i >= len(items) || seen[i] || strings.TrimSpace(v.Reason) == "" {
			return make([]bool, len(items)) // malformed or duplicate evidence: do not hold anything back
		}
		seen[i] = true
		switch v.Decision {
		case supervisionDefer:
			canWait[i] = true
		case supervisionWake:
			canWait[i] = false
		default:
			return make([]bool, len(items))
		}
	}
	for i := range seen {
		if !seen[i] {
			return make([]bool, len(items))
		}
	}
	return canWait
}

// TodoIntervalMinutes is the same-to-do interval's saved value v, or its default when v is unset or invalid.
func TodoIntervalMinutes(v *int) int {
	if v != nil && ValidMinutes(v) {
		return *v
	}
	return defaultSupervisionTodoIntervalMinutes
}

// MarkPriority marks structured high-priority work before the legacy shared-spacing calculation. Without this,
// an urgent to-do could still wait behind a previous routine message even though the gate would release it later.
func (c *Component) MarkPriority(list []Notice) {
	for _, g := range list {
		if g.Todo() == "" || g.Immediate() || g.Urgency() == UrgencyImmediate {
			continue
		}
		if _, priority, ok := c.host.TodoNow(g.Todo()); ok && digestHighPriority(priority) {
			g.SetUrgency(UrgencyImmediate)
		}
	}
}

// WaitForPolicy applies only the gather, explicit NotBefore and each signal's own merge deadline. The legacy
// recipient-wide last-message spacing and cooldown are replaced by the configured merge and same-to-do intervals.
func WaitForPolicy(now time.Time, pending []Notice, gather time.Duration) (time.Duration, bool) {
	var due time.Time
	for _, g := range pending {
		at := g.GatherAt(gather)
		if g.NotBefore().After(at) {
			at = g.NotBefore()
		}
		if !g.AtOnce() && g.BatchUntil().After(at) {
			at = g.BatchUntil()
		}
		if due.IsZero() || at.Before(due) {
			due = at
		}
	}
	if due.IsZero() {
		return 0, false
	}
	return max(0, due.Sub(now)), true
}

// DedupWindowMinutes is the deduplication window's saved value v, or its default when v is unset or invalid.
func DedupWindowMinutes(v *int) int {
	if v != nil && ValidMinutes(v) {
		return *v
	}
	return defaultSupervisionDedupWindowMinutes
}

// digestHighPriority reports whether a to-do's saved priority means P0 for wake merging. The stored vocabulary is
// high/normal/low; some newer projections also accept urgent. This never infers urgency from free-form message text.
func digestHighPriority(priority string) bool {
	switch strings.ToLower(strings.TrimSpace(priority)) {
	case "high", "urgent", "p0":
		return true
	}
	return false
}

// Notice is one supervision signal as the digest policy reads it; the root's superviseSignal answers it
// (supervision_wire.go). SetUrgency records the policy's verdict on the signal itself.
type Notice interface {
	// Todo is the id of the to-do the signal is about, "" for none.
	Todo() string
	// Kind is the signal's kind and Report its report's kind ("" for none); the model reads them as kind:report.
	Kind() string
	Report() string
	// Detail is what the signal says and Ask what it asks; Minutes how long its state has lasted.
	Detail() string
	Ask() string
	Minutes() int
	// Immediate reports whether the signal goes out at once by its custody class (Return or Decision); AtOnce also
	// when this policy marked it immediate.
	Immediate() bool
	AtOnce() bool
	// KnownRoutine reports whether the signal is on the deterministic routine allowlist, which needs no model.
	KnownRoutine() bool
	// Urgency is this policy's verdict on the signal: "", UrgencyRoutine or UrgencyImmediate.
	Urgency() string
	SetUrgency(urgency string)
	// GatherAt is when the signal is gathered with gather as the shared gather; NotBefore when it may go out at the
	// earliest, BatchUntil its own merge deadline (zero for none).
	GatherAt(gather time.Duration) time.Time
	NotBefore() time.Time
	BatchUntil() time.Time
}

// MustWake applies the deterministic P0 rule and, for notices whose urgency is still unknown, the
// small-model rule. Unknown, invalid, timed-out or failed model judgments return true: uncertainty always wakes.
// Return and Decision signals are never sent to the model; they already bypass every routine window.
// The deterministic routine allowlist (Notice.KnownRoutine) needs no model: only notices outside it need the
// small model; in particular a common no-progress sweep must not become immediate merely because no model is
// configured. It records each verdict on next's signals.
func (c *Component) MustWake(ctx context.Context, next []Notice) bool {
	unknown := 0
	for _, g := range next {
		if g.Immediate() {
			return true
		}
		if g.Todo() != "" {
			if _, priority, ok := c.host.TodoNow(g.Todo()); ok && digestHighPriority(priority) {
				return true
			}
		}
		if g.Urgency() == "" && g.KnownRoutine() {
			g.SetUrgency(UrgencyRoutine)
		}
		if g.Urgency() == "" {
			unknown++
		} else if g.Urgency() == UrgencyImmediate {
			return true
		}
	}
	if unknown == 0 {
		return false
	}
	items := make([]supervisionTriageItem, 0, unknown)
	index := make([]int, 0, unknown)
	for i, g := range next {
		if g.Immediate() || g.Urgency() != "" {
			continue
		}
		title, _, _ := c.host.TodoNow(g.Todo())
		detail := textfmt.Clip(textfmt.OneLine(g.Detail()), 240)
		if detail == "" {
			detail = textfmt.Clip(textfmt.OneLine(g.Ask()), 240)
		}
		kind := g.Kind()
		if g.Report() != "" {
			kind += ":" + g.Report()
		}
		index = append(index, i)
		items = append(items, supervisionTriageItem{Number: len(items) + 1, Signal: kind,
			Title: textfmt.Clip(textfmt.OneLine(title), 120), Detail: detail, Minutes: g.Minutes()})
	}
	modelCtx, cancel := context.WithTimeout(ctx, supervisionTriageTimeout)
	defer cancel()
	lang := i18n.Resolve(c.host.Hello(ctx).Locale)
	model := c.host.UrgencyModel()
	verdicts := digestUrgencyWith(modelCtx, model, lang, items)
	for n, canWait := range verdicts {
		if n >= len(index) {
			break
		}
		if canWait {
			next[index[n]].SetUrgency(UrgencyRoutine)
		} else {
			next[index[n]].SetUrgency(UrgencyImmediate)
		}
	}
	for _, g := range next {
		if g.Immediate() || g.Urgency() != UrgencyRoutine {
			return true
		}
	}
	return false
}

// TriageBatch groups routine notices for a single sorting request.
type TriageBatch []supervisionTriageItem

// Add assigns consecutive numbers so each verdict maps to its stored signal.
func (items *TriageBatch) Add(kind, title, detail string, minutes int, orphan string) {
	*items = append(*items, supervisionTriageItem{len(*items) + 1, kind, title, detail, minutes, orphan})
}

// Decide defers notices without a usable verdict to the briefing.
func (items TriageBatch) Decide(ctx context.Context, m Model, lang i18n.Lang) []supervisionTriageVerdict {
	var reply struct {
		Verdicts []supervisionTriageVerdict `json:"verdicts"`
	}
	ctx, cancel := context.WithTimeout(ctx, supervisionTriageTimeout)
	defer cancel()
	input, _ := json.Marshal(items)
	err := m.JSON(ctx, prompts.RenderSupervisionTriage(answerlang.Of(string(lang))), string(input), &reply)
	fallback := "assistant-briefing.supervision_triage_invalid"
	if err != nil {
		fallback = "assistant-briefing.supervision_triage_unavailable"
	}
	result := make([]supervisionTriageVerdict, len(items))
	seen := make([]bool, len(items))
	if err == nil {
		for _, v := range reply.Verdicts {
			i := v.Number - 1
			if i < 0 || i >= len(items) {
				continue
			}
			if seen[i] {
				result[i] = supervisionTriageVerdict{}
				continue
			}
			seen[i] = true
			v.Reason = textfmt.Clip(textfmt.OneLine(v.Reason), 180)
			if (v.Decision == supervisionWake || v.Decision == supervisionDefer) && v.Reason != "" {
				result[i] = v
			}
		}
	}
	for i := range result {
		if result[i].Decision == "" {
			result[i] = supervisionTriageVerdict{i + 1, supervisionDefer, i18n.T(lang, fallback)}
		}
	}
	return result
}
