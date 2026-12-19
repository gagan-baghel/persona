// Package spendcap enforces a global spending cap across all model calls
// (direct API, via-node HTTP, CLI model.run, extension model RPC) and Agent
// runs/usage across the user's computers (#22316).
//
// Callers pass through CheckModelCall / RecordModelCall (hooked inside
// internal/ai) and CheckAgentRun / RecordAgentRun / RecordAgentUsage (hooked
// inside internal/devices). When a daily or monthly cap is reached, non-exempt
// callers receive a typed ExceededError (coded assistantwire.CodeSpendingCapExceeded)
// and the owner notification callback fires at most once per breached window.
//
//persona:layer application
package spendcap

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// ValidatePolicy validates and normalizes a SpendingCapPolicy before applying
// or persisting it.
func ValidatePolicy(p assistantwire.SpendingCapPolicy) (assistantwire.SpendingCapPolicy, error) {
	p.Action = strings.TrimSpace(p.Action)
	if p.Action == "" {
		p.Action = assistantwire.SpendingCapActionStop
	}
	switch p.Action {
	case assistantwire.SpendingCapActionStop,
		assistantwire.SpendingCapActionAskOwner,
		assistantwire.SpendingCapActionWarnOnly:
	default:
		return assistantwire.SpendingCapPolicy{}, fmt.Errorf("spendcap: invalid action %q (want stop, ask_owner, or warn_only)", p.Action)
	}

	var err error
	if p.Daily, err = normalizeWindowConfig(assistantwire.SpendingCapWindowDaily, p.Daily); err != nil {
		return assistantwire.SpendingCapPolicy{}, err
	}
	if p.Monthly, err = normalizeWindowConfig(assistantwire.SpendingCapWindowMonthly, p.Monthly); err != nil {
		return assistantwire.SpendingCapPolicy{}, err
	}
	if p.Enabled && !hasWindowLimit(p.Daily) && !hasWindowLimit(p.Monthly) {
		return assistantwire.SpendingCapPolicy{}, errors.New("spendcap: enabled policy requires at least one positive daily or monthly limit")
	}
	return p, nil
}

func normalizeWindowConfig(window string, w assistantwire.SpendingCapWindowConfig) (assistantwire.SpendingCapWindowConfig, error) {
	if w.MaxCostUSD != nil {
		v := *w.MaxCostUSD
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return assistantwire.SpendingCapWindowConfig{}, fmt.Errorf("spendcap: %s max_cost_usd must be a finite non-negative number", window)
		}
		if v == 0 {
			w.MaxCostUSD = nil
		} else {
			copied := v
			w.MaxCostUSD = &copied
		}
	}
	if w.MaxTokens != nil {
		v := *w.MaxTokens
		if v < 0 {
			return assistantwire.SpendingCapWindowConfig{}, fmt.Errorf("spendcap: %s max_tokens must be non-negative", window)
		}
		if v == 0 {
			w.MaxTokens = nil
		} else {
			copied := v
			w.MaxTokens = &copied
		}
	}
	if w.MaxCalls != nil {
		v := *w.MaxCalls
		if v < 0 {
			return assistantwire.SpendingCapWindowConfig{}, fmt.Errorf("spendcap: %s max_calls must be non-negative", window)
		}
		if v == 0 {
			w.MaxCalls = nil
		} else {
			copied := v
			w.MaxCalls = &copied
		}
	}
	return w, nil
}

func hasWindowLimit(w assistantwire.SpendingCapWindowConfig) bool {
	return (w.MaxCostUSD != nil && *w.MaxCostUSD > 0) ||
		(w.MaxTokens != nil && *w.MaxTokens > 0) ||
		(w.MaxCalls != nil && *w.MaxCalls > 0)
}

func clonePolicy(p assistantwire.SpendingCapPolicy) assistantwire.SpendingCapPolicy {
	out := p
	out.Daily = cloneWindowConfig(p.Daily)
	out.Monthly = cloneWindowConfig(p.Monthly)
	return out
}

func cloneWindowConfig(w assistantwire.SpendingCapWindowConfig) assistantwire.SpendingCapWindowConfig {
	var out assistantwire.SpendingCapWindowConfig
	if w.MaxCostUSD != nil {
		v := *w.MaxCostUSD
		out.MaxCostUSD = &v
	}
	if w.MaxTokens != nil {
		v := *w.MaxTokens
		out.MaxTokens = &v
	}
	if w.MaxCalls != nil {
		v := *w.MaxCalls
		out.MaxCalls = &v
	}
	return out
}
