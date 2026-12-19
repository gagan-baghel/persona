package codereview

import (
	"fmt"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Server-side hard execution budgets and automatic rework cap.
const (
	DefaultMaxDuration  = 30 * time.Minute
	DefaultMaxTurns     = 40
	DefaultMaxToolCalls = 80
	MaxAutoReworkRounds = 2
)

// BudgetLimits derives effective hard budget limits from manager.json agents.review configuration.
func BudgetLimits(cfg assistantwire.ReviewConfig) assistantwire.CodeReviewBudgetLimits {
	dur := cfg.Timeout()
	if dur <= 0 {
		dur = DefaultMaxDuration
	}
	maxTurns := cfg.MaxTurns
	if maxTurns <= 0 {
		maxTurns = DefaultMaxTurns
	}
	maxTools := cfg.MaxToolCalls
	if maxTools <= 0 {
		maxTools = DefaultMaxToolCalls
	}
	return assistantwire.CodeReviewBudgetLimits{
		MaxDuration:  dur,
		MaxTurns:     maxTurns,
		MaxToolCalls: maxTools,
	}
}

type budgetSessionState struct {
	turns           int
	toolCalls       int
	lastSeq         int
	inAssistantStep bool
	observedZeroSeq bool
}

// BudgetTracker incrementally tracks turns and tool calls per reviewer session using transcript item sequences.
// Its mutex is a strict leaf lock; callers perform all RPCs outside BudgetTracker.
type BudgetTracker struct {
	mu       sync.Mutex
	sessions map[[2]string]*budgetSessionState
}

// NewBudgetTracker creates an empty BudgetTracker.
func NewBudgetTracker() *BudgetTracker {
	return &BudgetTracker{sessions: map[[2]string]*budgetSessionState{}}
}

// AfterSeq returns the highest transcript sequence already accounted for in (machineID, sessionID).
func (bt *BudgetTracker) AfterSeq(machineID, sessionID string) int {
	if bt == nil || sessionID == "" {
		return 0
	}
	bt.mu.Lock()
	defer bt.mu.Unlock()
	if st := bt.sessions[[2]string{machineID, sessionID}]; st != nil {
		return st.lastSeq
	}
	return 0
}

// Observe folds newly fetched transcript items for (machineID, sessionID) into cumulative turn and tool-call counts.
// Items with Seq <= lastSeq are ignored, making polling safe against nodes or mocks that return overlapping slices.
// Both explicit KindToolUse items and folded Fold.Tools counts are included in ToolCalls.
func (bt *BudgetTracker) Observe(machineID, sessionID string, items []proto.Item) assistantwire.CodeReviewBudgetUsage {
	if bt == nil || sessionID == "" {
		return assistantwire.CodeReviewBudgetUsage{}
	}
	bt.mu.Lock()
	defer bt.mu.Unlock()
	if bt.sessions == nil {
		bt.sessions = map[[2]string]*budgetSessionState{}
	}
	key := [2]string{machineID, sessionID}
	st := bt.sessions[key]
	if st == nil {
		st = &budgetSessionState{}
		bt.sessions[key] = st
	}
	hasPositiveSeq := false
	for _, it := range items {
		if it.Seq > 0 {
			hasPositiveSeq = true
			break
		}
	}
	if !hasPositiveSeq {
		if len(items) > 0 && st.lastSeq == 0 && !st.observedZeroSeq {
			st.observedZeroSeq = true
			countItems(st, items)
		}
		return assistantwire.CodeReviewBudgetUsage{Turns: st.turns, ToolCalls: st.toolCalls, LastSeq: st.lastSeq}
	}
	maxSeq := st.lastSeq
	var fresh []proto.Item
	for _, it := range items {
		if it.Seq <= st.lastSeq {
			continue
		}
		fresh = append(fresh, it)
		if it.Seq > maxSeq {
			maxSeq = it.Seq
		}
		if it.Fold != nil && it.Fold.ThroughSeq > maxSeq {
			maxSeq = it.Fold.ThroughSeq
		}
	}
	countItems(st, fresh)
	st.lastSeq = maxSeq
	return assistantwire.CodeReviewBudgetUsage{Turns: st.turns, ToolCalls: st.toolCalls, LastSeq: st.lastSeq}
}

func countItems(st *budgetSessionState, items []proto.Item) {
	for _, it := range items {
		switch {
		case it.Kind == proto.KindToolResult || it.Role == "user":
			st.inAssistantStep = false
		case it.Kind == proto.KindFold && it.Fold != nil:
			if !st.inAssistantStep && (it.Fold.Tools > 0 || it.Fold.Items > 0) {
				st.turns++
			}
			if it.Fold.Tools > 0 {
				st.toolCalls += it.Fold.Tools
			}
			// A fold encapsulates tool calls and their results; the next assistant item begins a fresh step.
			st.inAssistantStep = false
		case it.Kind == proto.KindToolUse:
			if !st.inAssistantStep {
				st.turns++
				st.inAssistantStep = true
			}
			st.toolCalls++
		case it.Role == "assistant" && (it.Kind == proto.KindText || it.Kind == proto.KindThinking):
			if !st.inAssistantStep {
				st.turns++
				st.inAssistantStep = true
			}
		}
		if it.TurnDuration != nil {
			st.inAssistantStep = false
		}
	}
}

// Usage returns the current tracked turns, tool calls, and cursor sequence for (machineID, sessionID).
func (bt *BudgetTracker) Usage(machineID, sessionID string) assistantwire.CodeReviewBudgetUsage {
	if bt == nil || sessionID == "" {
		return assistantwire.CodeReviewBudgetUsage{}
	}
	bt.mu.Lock()
	defer bt.mu.Unlock()
	if st := bt.sessions[[2]string{machineID, sessionID}]; st != nil {
		return assistantwire.CodeReviewBudgetUsage{Turns: st.turns, ToolCalls: st.toolCalls, LastSeq: st.lastSeq}
	}
	return assistantwire.CodeReviewBudgetUsage{}
}

// Forget removes budget tracking state for an ended reviewer session.
func (bt *BudgetTracker) Forget(machineID, sessionID string) {
	if bt == nil || sessionID == "" {
		return
	}
	bt.mu.Lock()
	delete(bt.sessions, [2]string{machineID, sessionID})
	bt.mu.Unlock()
}

// Prune removes budget tracking entries whose (machineID, sessionID) keys are not in active.
func (bt *BudgetTracker) Prune(active map[[2]string]bool) {
	if bt == nil {
		return
	}
	bt.mu.Lock()
	for k := range bt.sessions {
		if !active[k] {
			delete(bt.sessions, k)
		}
	}
	bt.mu.Unlock()
}

// CheckBudget verifies duration, turn count, and tool-call count against hard limits.
// Returns BudgetBreachNone and "" when within budget.
func CheckBudget(startedAt, now time.Time, usage assistantwire.CodeReviewBudgetUsage, limits assistantwire.CodeReviewBudgetLimits) (assistantwire.CodeReviewBudgetBreach, string) {
	if limits.MaxDuration > 0 && !startedAt.IsZero() && now.Sub(startedAt) > limits.MaxDuration {
		return assistantwire.BudgetBreachDuration, "评审超时" // i18n-ignore: supervisor prompt
	}
	if limits.MaxTurns > 0 && usage.Turns > limits.MaxTurns {
		return assistantwire.BudgetBreachTurns, fmt.Sprintf("评审轮次超限（%d/%d），已强制中止并交主管验收", usage.Turns, limits.MaxTurns) // i18n-ignore: supervisor prompt
	}
	if limits.MaxToolCalls > 0 && usage.ToolCalls > limits.MaxToolCalls {
		return assistantwire.BudgetBreachToolCalls, fmt.Sprintf("评审工具调用超限（%d/%d），已强制中止并交主管验收", usage.ToolCalls, limits.MaxToolCalls) // i18n-ignore: supervisor prompt
	}
	return assistantwire.BudgetBreachNone, ""
}

// CanAutoRework enforces the hard 2-round cap on reviewer-triggered automatic rework loops.
// It is independent of assistant.max_rework_rounds and never reset by substantive_new.
func CanAutoRework(reviewerReworkRounds int) bool {
	return reviewerReworkRounds < MaxAutoReworkRounds
}
