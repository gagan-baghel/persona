// Antigravity account reconciliation inside the cross-source quota state machine: provider
// classification, opaque identity keys, title normalization, built-in runtime slot eviction,
// timed-reset collision detection and newest-sample dedupe. The agy wire parsing and the wrapper
// probe process live in agentexec/agy/quota and the node root respectively.

package usagequota

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

const (
	// AgyAgent is the Antigravity agent/provider name.
	AgyAgent = "agy"
	// AgyRuntimeID is the built-in runtime id.
	AgyRuntimeID = "agy"
	// AgyUsagePrefix is the source prefix for wrapper-launcher readings.
	AgyUsagePrefix = "agy-launcher:"
)

// IsAgyUsageProvider reports an Antigravity/agy provider.
func IsAgyUsageProvider(provider string) bool {
	return strings.EqualFold(provider, AgyAgent) || strings.EqualFold(provider, "antigravity")
}

// AgyAccountKey hashes a cleaned lower-cased email into the opaque account key.
func AgyAccountKey(cleanEmail string) string {
	if cleanEmail == "" {
		return ""
	}
	return HashKey("agy:" + strings.ToLower(cleanEmail))
}

// AgyUsageEmail extracts the lower-cased email from a label/name, or "" when none.
func AgyUsageEmail(name string) string {
	if !strings.Contains(name, "@") {
		return ""
	}
	return strings.ToLower(CleanText(name, 0))
}

// AgyUsageLabel returns the meaningful display label of an Antigravity account, dropping the
// generic "Antigravity" title and plan-only names.
func AgyUsageLabel(a proto.UsageAccount) string {
	if a.AccountLabel != "" {
		return a.AccountLabel
	}
	if a.Name == a.Plan || strings.EqualFold(strings.TrimSpace(a.Name), "Antigravity") {
		return ""
	}
	return a.Name
}

// NormalizeAgyUsageTitle keeps the label metadata while titling the account by its plan (or the
// generic Antigravity name) for non-local-file Antigravity readings.
func NormalizeAgyUsageTitle(a *proto.UsageAccount) {
	if a.ReadingSource == proto.UsageReadingLocalFile || !IsAgyUsageProvider(a.Provider) {
		return
	}
	a.AccountLabel = CleanText(AgyUsageLabel(*a), 128)
	a.Name = cmp.Or(a.Plan, "Antigravity")
}

// IsBuiltinAgyRuntimeSource reports a built-in "runtime:agy" slot or its keyed variants.
func IsBuiltinAgyRuntimeSource(source string) bool {
	return source == "runtime:"+AgyRuntimeID || strings.HasPrefix(source, "runtime:"+AgyRuntimeID+":")
}

// MergeUsageLaunchers unions and sorts launcher names, dropping blanks/duplicates.
func MergeUsageLaunchers(existing, extra []string) []string {
	var out []string
	add := func(items []string) {
		for _, raw := range items {
			name := strings.TrimSpace(raw)
			if name != "" && !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	add(existing)
	add(extra)
	slices.Sort(out)
	return out
}

// AgySampleLaunchers preserves launcher attribution for a runtime sample, adding the built-in agy
// agent for the built-in runtime source.
func AgySampleLaunchers(source string, account proto.UsageNodeAccount) []string {
	if IsBuiltinAgyRuntimeSource(source) {
		return MergeUsageLaunchers(account.Launchers, []string{AgyAgent})
	}
	return MergeUsageLaunchers(nil, account.Launchers)
}

// ReplaceSingleAgyRuntimeUsage preserves replacement for a legacy companion with one account. Once
// a runtime reported multiple accounts, a locally inferred identity cannot safely replace any.
func ReplaceSingleAgyRuntimeUsage(accounts map[string]proto.UsageNodeAccount, base string, sampledAt time.Time) bool {
	if legacy, ok := accounts[base]; ok && IsAgyUsageProvider(legacy.Provider) && sampledAt.Before(legacy.SampledAt) {
		return false
	}
	var previous string
	for source, account := range accounts {
		if strings.HasPrefix(source, base+":") && IsAgyUsageProvider(account.Provider) {
			if previous != "" || sampledAt.Before(account.SampledAt) {
				return false
			}
			previous = source
		}
	}
	delete(accounts, previous)
	return true
}

// ReplaceBuiltinAgyRuntimeUsage evicts older "runtime:agy" entries when switching accounts or
// refreshing a verified account, rejecting out-of-order reports.
func ReplaceBuiltinAgyRuntimeUsage(accounts map[string]proto.UsageNodeAccount, targetSource string, sampledAt time.Time) bool {
	const base = "runtime:" + AgyRuntimeID
	const prefix = base + ":"
	var stale []string
	for source, account := range accounts {
		if (source != base && !strings.HasPrefix(source, prefix)) || !IsAgyUsageProvider(account.Provider) {
			continue
		}
		if sampledAt.Before(account.SampledAt) {
			return false
		}
		if source != targetSource {
			stale = append(stale, source)
		}
	}
	for _, source := range stale {
		delete(accounts, source)
	}
	return true
}

// HasBuiltinAgyNamedOrKeyedEntry reports an identified built-in runtime:agy entry.
func HasBuiltinAgyNamedOrKeyedEntry(accounts map[string]proto.UsageNodeAccount) bool {
	const base = "runtime:" + AgyRuntimeID
	const prefix = base + ":"
	for k, existing := range accounts {
		if !IsAgyUsageProvider(existing.Provider) {
			continue
		}
		if strings.HasPrefix(k, prefix) {
			return true
		}
		if k == base && AgyUsageLabel(existing.UsageAccount) != "" {
			return true
		}
	}
	return false
}

// agyTimedReset is one canonical timed window of an Antigravity sample.
type agyTimedReset struct {
	Minutes int
	Model   string
	Reset   int64
}

// AgyTimedResetSignature canonicalizes the non-empty, non-expired timed windows (exact to the
// second) of a sample. Open/full windows without ResetsAt are excluded.
func AgyTimedResetSignature(windows []proto.UsageWindow, now time.Time) (string, bool) {
	var timed []agyTimedReset
	for _, w := range windows {
		if w.ResetsAt == nil || !w.ResetsAt.After(now) {
			continue
		}
		timed = append(timed, agyTimedReset{
			Minutes: w.WindowMinutes,
			Model:   strings.ToLower(strings.TrimSpace(w.Model)),
			Reset:   w.ResetsAt.UTC().Unix(),
		})
	}
	if len(timed) == 0 {
		return "", false
	}
	slices.SortFunc(timed, func(a, b agyTimedReset) int {
		if c := cmp.Compare(a.Minutes, b.Minutes); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Model, b.Model); c != 0 {
			return c
		}
		return cmp.Compare(a.Reset, b.Reset)
	})
	var b strings.Builder
	for i, t := range timed {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(strconv.Itoa(t.Minutes))
		b.WriteByte('\x00')
		b.WriteString(t.Model)
		b.WriteByte('\x00')
		b.WriteString(strconv.FormatInt(t.Reset, 10))
	}
	return b.String(), true
}

// CollidingAgyWrapperTargets finds wrappers participating in a same-host timed-reset collision:
// at least two distinct AccountKeys share a signature and at least one colliding sample is new.
// wrapperNames maps a source key to its launcher name; the returned colliding sources are ordered by
// launcher name (then source) for deterministic processing.
func CollidingAgyWrapperTargets(
	existing, found map[string]proto.UsageNodeAccount,
	wrapperNames map[string]string,
	failedSources map[string]bool,
	now time.Time,
) []string {
	merged := make(map[string]proto.UsageNodeAccount, len(existing)+len(found))
	for source, account := range existing {
		if !IsAgyUsageProvider(account.Provider) || now.Sub(account.SampledAt) > MaxAge {
			continue
		}
		merged[source] = account
	}
	for source, account := range found {
		if !IsAgyUsageProvider(account.Provider) {
			continue
		}
		merged[source] = account
	}

	type sigGroup struct {
		accountKeys map[string]struct{}
		sources     []string
		hasFound    bool
	}
	groups := make(map[string]*sigGroup)
	for source, account := range merged {
		if account.AccountKey == "" {
			continue
		}
		sig, ok := AgyTimedResetSignature(account.Windows, now)
		if !ok {
			continue
		}
		g := groups[sig]
		if g == nil {
			g = &sigGroup{accountKeys: make(map[string]struct{})}
			groups[sig] = g
		}
		g.accountKeys[account.AccountKey] = struct{}{}
		g.sources = append(g.sources, source)
		if _, inFound := found[source]; inFound {
			g.hasFound = true
		}
	}

	type target struct {
		name   string
		source string
	}
	var out []target
	seen := make(map[string]bool)
	for _, g := range groups {
		if len(g.accountKeys) < 2 || !g.hasFound {
			continue
		}
		for _, source := range g.sources {
			if seen[source] || failedSources[source] {
				continue
			}
			name, ok := wrapperNames[source]
			if !ok {
				continue
			}
			seen[source] = true
			out = append(out, target{name: name, source: source})
		}
	}
	slices.SortFunc(out, func(a, b target) int {
		if c := cmp.Compare(a.name, b.name); c != 0 {
			return c
		}
		return cmp.Compare(a.source, b.source)
	})
	sources := make([]string, 0, len(out))
	for _, t := range out {
		sources = append(sources, t.source)
	}
	return sources
}

// ApplyAgyWrapperIdentity stamps a wrapper reading with its cached identity.
func ApplyAgyWrapperIdentity(account proto.UsageNodeAccount, name, plan, accountKey string) proto.UsageNodeAccount {
	if len(account.Windows) == 0 {
		return account
	}
	account.Name = cmp.Or(plan, "Antigravity")
	account.AccountLabel = name
	account.Plan = plan
	account.AccountKey = accountKey
	return account
}

// DedupeAgyUsage keeps the newest sample per account, using an unambiguous email when a key is
// missing; a tied runtime sample wins and launcher names merge onto the survivor.
func DedupeAgyUsage(accounts map[string]proto.UsageNodeAccount) {
	isAgySample := func(source string, account proto.UsageNodeAccount) bool {
		return IsAgyUsageProvider(account.Provider) &&
			(strings.HasPrefix(source, "runtime:agy") || strings.HasPrefix(source, AgyUsagePrefix))
	}
	emailKeys := make(map[string]string)
	for source, account := range accounts {
		if !isAgySample(source, account) || account.AccountKey == "" {
			continue
		}
		if email := AgyUsageEmail(cmp.Or(account.AccountLabel, account.Name)); email != "" {
			if key, seen := emailKeys[email]; seen && key != account.AccountKey {
				emailKeys[email] = ""
			} else {
				emailKeys[email] = account.AccountKey
			}
		}
	}

	latest := make(map[string]string)
	for source, account := range accounts {
		if !isAgySample(source, account) {
			continue
		}
		account.Launchers = AgySampleLaunchers(source, account)
		accounts[source] = account
		group := "key:" + account.AccountKey
		if account.AccountKey == "" {
			email := AgyUsageEmail(cmp.Or(account.AccountLabel, account.Name))
			key, seen := emailKeys[email]
			if email == "" || seen && key == "" {
				continue
			}
			if key == "" {
				group = "email:" + email
			} else {
				group = "key:" + key
				account.AccountKey = key
				accounts[source] = account
			}
		}
		previous, seen := latest[group]
		if !seen {
			latest[group] = source
			continue
		}
		prevAccount := accounts[previous]
		mergedLaunchers := MergeUsageLaunchers(account.Launchers, prevAccount.Launchers)
		order := account.SampledAt.Compare(prevAccount.SampledAt)
		if order > 0 || order == 0 && source > previous {
			account.Launchers = mergedLaunchers
			accounts[source] = account
			delete(accounts, previous)
			latest[group] = source
		} else {
			prevAccount.Launchers = mergedLaunchers
			accounts[previous] = prevAccount
			delete(accounts, source)
		}
	}
}
