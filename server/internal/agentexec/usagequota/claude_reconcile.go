// Claude account reconciliation: matching status-line / CLI / stream readings of one account,
// plan carrying, snapshot dedupe and the per-directory probe debounce decision.

package usagequota

import (
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

const (
	// ClaudeMinInterval is the minimum interval between probes for one config directory.
	ClaudeMinInterval = 5 * time.Minute
	// ClaudeIdleBackoff is the retry interval for an idle directory with no subscription windows.
	ClaudeIdleBackoff = 30 * time.Minute
)

// IsClaudeStatusKey reports a status-line drop source key.
func IsClaudeStatusKey(k string) bool { return strings.HasPrefix(k, "claude:") }

// IsClaudeStreamKey reports a stream-json source key.
func IsClaudeStreamKey(k string) bool { return strings.HasPrefix(k, "claude-stream:") }

// ClaudeStreamUsageKey is the source of one launcher/config-dir pair's stream readings.
func ClaudeStreamUsageKey(launcher, configDir string) string {
	if launcher == "" {
		launcher = "claude"
	}
	return "claude-stream:" + HashKey(launcher + "\x00" + configDir)[:16]
}

// ShouldProbeClaudeDir is the refresh debounce state machine for one config directory: a fresh
// status drop suppresses probing; an unseen directory is due; otherwise the min interval gates it,
// active directories with windows and reset-bound directories re-read, while a windowless idle
// directory backs off to ClaudeIdleBackoff.
func ShouldProbeClaudeDir(now, prevAt time.Time, hasWindows bool, nextReset time.Time, seen, active, singleDirStatusFresh bool) bool {
	if singleDirStatusFresh {
		return false
	}
	if !seen {
		return true
	}
	if now.Sub(prevAt) < ClaudeMinInterval {
		return false
	}
	if active && hasWindows {
		return true
	}
	if !nextReset.IsZero() && !now.Before(nextReset) {
		return true
	}
	if !hasWindows && now.Sub(prevAt) >= ClaudeIdleBackoff {
		return true
	}
	return false
}

// HasFreshClaudeStatusFile reports whether any status-line reading is fresh enough to win over CLI.
func HasFreshClaudeStatusFile(found map[string]proto.UsageNodeAccount, now time.Time) bool {
	for k, a := range found {
		if IsClaudeStatusKey(k) && len(a.Windows) > 0 && now.Sub(a.SampledAt) <= ClaudeStatusFresh {
			return true
		}
	}
	return false
}

// SanitizeClaudeDetailsAccount clears heuristic top-level Plan/Name on a Claude sample carrying
// persona_account Details; named drops own their plan exclusively via Details.Plan.
func SanitizeClaudeDetailsAccount(a *proto.UsageNodeAccount) bool {
	if a.Provider != "claude" || a.Details == nil {
		return false
	}
	if a.Plan == "" && a.Name == "Claude" {
		return false
	}
	a.Plan = ""
	a.Name = "Claude"
	return true
}

// SameClaudeNodeAccount reports whether two Claude node readings are the same account: a shared
// non-empty AccountKey is authoritative, otherwise reset proximity decides.
func SameClaudeNodeAccount(a, b proto.UsageNodeAccount) bool {
	if a.AccountKey != "" && b.AccountKey != "" {
		return a.AccountKey == b.AccountKey
	}
	return SameClaudeAccount(a.UsageAccount, b.UsageAccount)
}

// SameClaudeAccount reports whether two readings share a plan window whose reset lands within 5s.
func SameClaudeAccount(a, b proto.UsageAccount) bool {
	const resetTolerance = 5 * time.Second
	for _, wa := range a.Windows {
		if wa.Model != "" || wa.ResetsAt == nil {
			continue
		}
		for _, wb := range b.Windows {
			if wb.Model != "" || wb.ResetsAt == nil || wa.WindowMinutes != wb.WindowMinutes {
				continue
			}
			diff := wa.ResetsAt.Sub(*wb.ResetsAt)
			if diff < 0 {
				diff = -diff
			}
			if diff <= resetTolerance {
				return true
			}
		}
	}
	return false
}

// NamedDropsOf counts distinct emails of named status drops describing the same account.
func NamedDropsOf(accounts map[string]proto.UsageNodeAccount, statusKeys []string, a proto.UsageNodeAccount) int {
	emails := map[string]bool{}
	for _, sk := range statusKeys {
		st, ok := accounts[sk]
		if ok && st.Details != nil && st.Details.Email != "" && SameClaudeNodeAccount(st, a) {
			emails[strings.ToLower(st.Details.Email)] = true
		}
	}
	return len(emails)
}

// ApplyCarriedClaudePlan copies/updates an unnamed status drop's plan from a 1:1 CLI reading.
func ApplyCarriedClaudePlan(stAcct *proto.UsageNodeAccount, cliAcct proto.UsageNodeAccount) bool {
	if cliAcct.Plan == "" || stAcct.Details != nil {
		return false
	}
	oldPlan := stAcct.Plan
	if oldPlan != "" && cliAcct.Plan == oldPlan {
		return false
	}
	if oldPlan != "" && !cliAcct.SampledAt.After(stAcct.SampledAt) && !strings.HasPrefix(cliAcct.Plan, oldPlan+" ") {
		return false
	}
	stAcct.Plan = cliAcct.Plan
	if stAcct.Name == "" || stAcct.Name == "Claude" || (oldPlan != "" && stAcct.Name == ClaudeAccountName(oldPlan)) {
		stAcct.Name = ClaudeAccountName(cliAcct.Plan)
	}
	return true
}

// MergeClaudeUsageAccount combines two readings of the same account: primary's sample time and live
// windows win, while identity/plan metadata and non-overlapping secondary windows are preserved.
func MergeClaudeUsageAccount(primary, secondary proto.UsageNodeAccount, now time.Time) proto.UsageNodeAccount {
	merged := primary
	if merged.AccountKey == "" && secondary.AccountKey != "" {
		merged.AccountKey = secondary.AccountKey
	}
	if merged.AccountKey == "" && strings.HasPrefix(secondary.SourceKey, ClaudeUsagePrefix) && !strings.HasPrefix(merged.SourceKey, ClaudeUsagePrefix) {
		merged.SourceKey = secondary.SourceKey
	}
	if merged.Details == nil {
		merged.Details = secondary.Details
	}
	if merged.Details != nil {
		SanitizeClaudeDetailsAccount(&merged)
	} else if merged.Plan == "" && secondary.Plan != "" {
		merged.Plan = secondary.Plan
		merged.Name = secondary.Name
	}
	type slot struct {
		minutes int
		model   string
	}
	seen := map[slot]bool{}
	wins := make([]proto.UsageWindow, 0, len(primary.Windows)+len(secondary.Windows))
	for _, w := range LiveWindows(primary.Windows, now) {
		seen[slot{w.WindowMinutes, strings.ToLower(w.Model)}] = true
		wins = append(wins, w)
	}
	for _, w := range LiveWindows(secondary.Windows, now) {
		k := slot{w.WindowMinutes, strings.ToLower(w.Model)}
		if seen[k] {
			continue
		}
		seen[k] = true
		wins = append(wins, w)
	}
	slices.SortStableFunc(wins, func(a, b proto.UsageWindow) int {
		if a.WindowMinutes != b.WindowMinutes {
			return a.WindowMinutes - b.WindowMinutes
		}
		return strings.Compare(a.Model, b.Model)
	})
	merged.Windows = wins
	return merged
}

// DedupeClaudeUsage reconciles CLI, status-line and stream readings of one account in place.
// A fresh status drop wins over a CLI probe; an aged drop yields to a newer CLI reading; matching
// stream/CLI readings merge. See docs/server/usage-windows.md "Account details".
func DedupeClaudeUsage(accounts map[string]proto.UsageNodeAccount, now time.Time) {
	var statusKeys, streamKeys, cliKeys []string
	for k := range accounts {
		switch {
		case IsClaudeStatusKey(k):
			statusKeys = append(statusKeys, k)
		case IsClaudeStreamKey(k):
			streamKeys = append(streamKeys, k)
		case strings.HasPrefix(k, ClaudeUsagePrefix):
			cliKeys = append(cliKeys, k)
		}
	}
	if len(cliKeys) == 0 || (len(statusKeys) == 0 && len(streamKeys) == 0) {
		return
	}
	slices.Sort(statusKeys)
	slices.Sort(streamKeys)
	slices.Sort(cliKeys)
	cliMatchesByStatus := make(map[string]int, len(statusKeys))
	for _, sk := range statusKeys {
		stAcct := accounts[sk]
		for _, ck := range cliKeys {
			if SameClaudeNodeAccount(stAcct, accounts[ck]) {
				cliMatchesByStatus[sk]++
			}
		}
	}
	for _, ck := range cliKeys {
		cliAcct, ok := accounts[ck]
		if !ok {
			continue
		}
		seats := NamedDropsOf(accounts, statusKeys, cliAcct)
		matchingStatus := 0
		for _, sk := range statusKeys {
			if stAcct, ok := accounts[sk]; ok && SameClaudeNodeAccount(stAcct, cliAcct) {
				matchingStatus++
			}
		}
		carryPlanToStatus := func(sk string, stAcct proto.UsageNodeAccount) {
			if matchingStatus != 1 || seats > 0 || stAcct.Details != nil || cliMatchesByStatus[sk] != 1 {
				return
			}
			changed := ApplyCarriedClaudePlan(&stAcct, cliAcct)
			if stAcct.AccountKey == "" && cliAcct.AccountKey != "" {
				stAcct.AccountKey = cliAcct.AccountKey
				changed = true
			}
			if changed {
				accounts[sk] = stAcct
			}
		}
		var outlived []string
		kept := true
		for _, sk := range statusKeys {
			stAcct, ok := accounts[sk]
			if !ok {
				continue
			}
			if !SameClaudeNodeAccount(stAcct, cliAcct) {
				continue
			}
			if now.Sub(stAcct.SampledAt) <= ClaudeStatusFresh {
				carryPlanToStatus(sk, stAcct)
				delete(accounts, ck)
				kept = false
				break
			}
			named := stAcct.Details != nil && stAcct.Details.Email != ""
			if named && seats > 1 {
				continue
			}
			if cliAcct.SampledAt.After(stAcct.SampledAt) {
				if named {
					outlived = append(outlived, sk)
					continue
				}
				if stAcct.Details != nil {
					continue
				}
				delete(accounts, sk)
			} else {
				carryPlanToStatus(sk, stAcct)
				delete(accounts, ck)
				kept = false
				break
			}
		}
		if kept && len(outlived) > 0 {
			cliAcct.Details = accounts[outlived[len(outlived)-1]].Details
			SanitizeClaudeDetailsAccount(&cliAcct)
			accounts[ck] = cliAcct
			for _, sk := range outlived {
				delete(accounts, sk)
			}
		}
	}
	for _, ck := range cliKeys {
		cliAcct, ok := accounts[ck]
		if !ok {
			continue
		}
		for _, sk := range streamKeys {
			streamAcct, ok := accounts[sk]
			if !ok {
				continue
			}
			if !SameClaudeNodeAccount(streamAcct, cliAcct) {
				continue
			}
			if streamAcct.SampledAt.After(cliAcct.SampledAt) {
				accounts[sk] = MergeClaudeUsageAccount(streamAcct, cliAcct, now)
				delete(accounts, ck)
				break
			}
			cliAcct = MergeClaudeUsageAccount(cliAcct, streamAcct, now)
			accounts[ck] = cliAcct
			delete(accounts, sk)
		}
	}
}

// CarryClaudeCLIPlansToStatus persists a 1:1 CLI reading's plan onto an unnamed matching status
// account so the tier survives refreshes and CLI sample expiry.
func CarryClaudeCLIPlansToStatus(accounts map[string]proto.UsageNodeAccount) {
	var statusKeys, cliKeys []string
	for k := range accounts {
		switch {
		case IsClaudeStatusKey(k):
			statusKeys = append(statusKeys, k)
		case strings.HasPrefix(k, ClaudeUsagePrefix):
			cliKeys = append(cliKeys, k)
		}
	}
	if len(statusKeys) == 0 || len(cliKeys) == 0 {
		return
	}
	slices.Sort(statusKeys)
	slices.Sort(cliKeys)
	for _, ck := range cliKeys {
		cliAcct := accounts[ck]
		if cliAcct.Plan == "" {
			continue
		}
		matchedKey := ""
		matches := 0
		for _, sk := range statusKeys {
			if SameClaudeNodeAccount(accounts[sk], cliAcct) {
				matchedKey = sk
				matches++
			}
		}
		if matches != 1 {
			continue
		}
		stAcct := accounts[matchedKey]
		if stAcct.Details != nil {
			continue
		}
		cliMatches := 0
		for _, otherCK := range cliKeys {
			if SameClaudeNodeAccount(stAcct, accounts[otherCK]) {
				cliMatches++
			}
		}
		if cliMatches != 1 {
			continue
		}
		if ApplyCarriedClaudePlan(&stAcct, cliAcct) {
			accounts[matchedKey] = stAcct
		}
	}
}
