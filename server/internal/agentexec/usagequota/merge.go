// The cross-source aggregation state machine: laying a fresh poll over the kept samples and
// projecting the sorted usage.windows snapshot view.

package usagequota

import (
	"sort"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// MergeUsage lays this poll over the kept samples. An old rollout does not displace a newer
// verified Codex snapshot during a failed refresh. A quiet source keeps its last sample for MaxAge.
func MergeUsage(kept, found map[string]proto.UsageNodeAccount, now time.Time) map[string]proto.UsageNodeAccount {
	out := map[string]proto.UsageNodeAccount{}
	for k, a := range kept {
		if now.Sub(a.SampledAt) <= MaxAge {
			out[k] = a
		}
	}
	for k, a := range found {
		previous, hadPrev := out[k]
		if a.ReadingSource == proto.UsageReadingLocalFile && hadPrev && !a.SampledAt.After(previous.SampledAt) {
			continue
		}
		if previous.AccountKey != "" && a.AccountKey == "" && !a.SampledAt.After(previous.SampledAt) {
			continue
		}
		// A wrapper can read fresh quota windows even when its account status is temporarily unavailable.
		if strings.HasPrefix(k, AgyUsagePrefix) && IsAgyUsageProvider(a.Provider) && IsAgyUsageProvider(previous.Provider) &&
			a.Name == "Antigravity" && a.Plan == "" && a.AccountKey == "" {
			if !a.SampledAt.After(previous.SampledAt) {
				continue
			}
			a.Name, a.Plan, a.AccountKey = previous.Name, previous.Plan, previous.AccountKey
			a.AccountLabel = previous.AccountLabel
		}
		// Preserve a carried Claude tier on an unnamed status-line drop across repeated refreshes and CLI sample
		// expiry while its active plan window still identifies the same account.
		if IsClaudeStatusKey(k) && hadPrev && previous.Details == nil && a.Details == nil &&
			a.Plan == "" && previous.Plan != "" && SameClaudeNodeAccount(previous, a) {
			a.Plan = previous.Plan
			if a.Name == "" || a.Name == "Claude" {
				a.Name = ClaudeAccountName(previous.Plan)
			}
		}
		if len(a.Launchers) == 0 && len(previous.Launchers) > 0 {
			a.Launchers = previous.Launchers
		}
		out[k] = a
	}
	BoundLocalUsageFiles(out)
	CarryClaudeCLIPlansToStatus(out)
	return out
}

// FormatSnapshot deduplicates and orders the view into the usage.windows payload. It mutates the
// passed map's accounts through the dedupe steps (the node passes a cloned map). now is the
// clock used for freshness decisions so callers can inject a controlled time.
func FormatSnapshot(view map[string]proto.UsageNodeAccount, at, now time.Time) proto.UsageSnapshot {
	DedupeClaudeUsage(view, now)
	DedupeAgyUsage(view)
	keys := make([]string, 0, len(view))
	for k := range view {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := proto.UsageSnapshot{Enabled: true, CollectedAt: at, Accounts: []proto.UsageNodeAccount{}}
	for _, k := range keys {
		a := view[k]
		if a.ReadingSource == proto.UsageReadingLocalFile && len(a.Windows) == 0 && a.Balance == nil {
			continue
		}
		SanitizeClaudeDetailsAccount(&a)
		NormalizeAgyUsageTitle(&a.UsageAccount)
		out.Accounts = append(out.Accounts, a)
	}
	return out
}
