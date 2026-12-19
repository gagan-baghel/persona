package spendcap

import (
	"errors"
	"fmt"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// ExceededError is returned when a model call or Agent run is blocked by the
// global spending cap. Its text includes "spending cap exceeded" so retry
// classifiers treat it as a permanent stop rather than a transient failure.
type ExceededError struct {
	window       string
	metric       string
	action       string
	resetsAt     time.Time
	usedCostUSD  float64
	limitCostUSD float64
	usedTokens   int64
	limitTokens  int64
	usedCalls    int64
	limitCalls   int64
	source       string
}

func (e *ExceededError) Error() string {
	if e == nil {
		return "spending cap exceeded"
	}
	detail := e.Detail()
	actionHint := "paused until reset or limit update"
	if e.action == assistantwire.SpendingCapActionAskOwner {
		actionHint = "owner confirmation or higher limit required"
	}
	if !e.resetsAt.IsZero() {
		return fmt.Sprintf("spending cap exceeded (%s %s: %s; %s; resets at %s)",
			e.window, e.metric, detail, actionHint, e.resetsAt.UTC().Format(time.RFC3339))
	}
	return fmt.Sprintf("spending cap exceeded (%s %s: %s; %s)", e.window, e.metric, detail, actionHint)
}

// Detail formats the breached metric's used vs limit values concisely.
func (e *ExceededError) Detail() string {
	if e == nil {
		return ""
	}
	return formatBreachDetail(e.metric, e.usedCostUSD, e.limitCostUSD, e.usedTokens, e.limitTokens, e.usedCalls, e.limitCalls)
}

// Window returns "daily" or "monthly".
func (e *ExceededError) Window() string { return e.window }

// Metric returns "cost_usd", "tokens", or "calls".
func (e *ExceededError) Metric() string { return e.metric }

// Action returns the active cap action ("stop" or "ask_owner").
func (e *ExceededError) Action() string { return e.action }

// ResetsAt returns when the breached window rolls over.
func (e *ExceededError) ResetsAt() time.Time { return e.resetsAt }

// Source returns the caller source that triggered the rejection.
func (e *ExceededError) Source() string { return e.source }

// RPCError converts the cap breach into a coded RPC error for hub/device/extension callers.
func (e *ExceededError) RPCError() *rpc.Error {
	return &rpc.Error{
		Code:    assistantwire.CodeSpendingCapExceeded,
		Message: e.Error(),
	}
}

// IsExceeded reports whether err is a global spending cap rejection, either
// directly (*ExceededError) or across an RPC boundary (*rpc.Error with
// CodeSpendingCapExceeded).
func IsExceeded(err error) bool {
	if err == nil {
		return false
	}
	var se *ExceededError
	if errors.As(err, &se) {
		return true
	}
	var re *rpc.Error
	return errors.As(err, &re) && re.Code == assistantwire.CodeSpendingCapExceeded
}

// AsExceeded extracts an *ExceededError from err when present.
func AsExceeded(err error) (*ExceededError, bool) {
	var se *ExceededError
	if errors.As(err, &se) {
		return se, true
	}
	return nil, false
}

func formatBreachDetail(metric string, usedCost, limitCost float64, usedTokens, limitTokens, usedCalls, limitCalls int64) string {
	switch metric {
	case assistantwire.SpendingCapMetricCostUSD:
		return fmt.Sprintf("$%.4f / $%.2f USD", usedCost, limitCost)
	case assistantwire.SpendingCapMetricTokens:
		return fmt.Sprintf("%d / %d tokens", usedTokens, limitTokens)
	case assistantwire.SpendingCapMetricCalls:
		return fmt.Sprintf("%d / %d calls", usedCalls, limitCalls)
	default:
		return "limit reached"
	}
}
