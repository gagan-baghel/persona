package quotacli

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/nwverse/persona/server/internal/proto"
)

const (
	verdictOK        = "OK"
	verdictLOW       = "LOW"
	verdictExhausted = "EXHAUSTED"
	verdictUnhealthy = "UNHEALTHY"
	verdictUnknown   = "UNKNOWN"
)

var providerAliases = map[string]string{
	"agy":         "antigravity",
	"antigravity": "antigravity",
	"gemini":      "antigravity",
	"codex":       "codex",
	"cxd":         "codex",
	"openai":      "codex",
	"claude":      "claude",
	"ccd":         "claude",
	"anthropic":   "claude",
	"deepseek":    "deepseek",
}

type evaluatedHealth struct {
	Launcher    string     `json:"launcher"`
	Machine     string     `json:"machine"`
	Agent       string     `json:"agent"`
	State       string     `json:"state"`
	Kind        string     `json:"kind"`
	Healthy     bool       `json:"healthy"`
	Cooldown    bool       `json:"cooldown"`
	ResetsAt    *time.Time `json:"resets_at"`
	ResetsIn    *string    `json:"resets_in"`
	LimitModels []string   `json:"limit_models"`
	Error       string     `json:"error"`
	Model       string     `json:"model"`
	CheckedAt   *time.Time `json:"checked_at"`
	Summary     string     `json:"summary"`
}

type normalizedWindow struct {
	Label            string     `json:"label"`
	WindowMinutes    int        `json:"window_minutes"`
	Model            string     `json:"model"`
	UsedPercent      float64    `json:"used_percent"`
	RemainingPercent float64    `json:"remaining_percent"`
	ResetsAt         *time.Time `json:"resets_at"`
	ResetsLocal      string     `json:"resets_local"`
	ResetsIn         string     `json:"resets_in"`
	ProtectPercent   *float64   `json:"protect_percent"`
	Paused           bool       `json:"paused"`
}

type modelGroupSummary struct {
	Group    string             `json:"group"`
	Status   string             `json:"status"`
	Tightest *normalizedWindow  `json:"tightest"`
	Windows  []normalizedWindow `json:"windows"`
}

type enrichedAccount struct {
	ID               string              `json:"id"`
	Provider         string              `json:"provider"`
	RawProvider      string              `json:"raw_provider"`
	Name             string              `json:"name"`
	Plan             string              `json:"plan"`
	AccountLabel     string              `json:"account_label"`
	Launchers        []string            `json:"launchers"`
	Machines         []string            `json:"machines"`
	MachineLaunchers map[string][]string `json:"machine_launchers"`
	Local            bool                `json:"local"`
	SampledAt        *time.Time          `json:"sampled_at"`
	SampledAge       string              `json:"sampled_age"`
	StaleAt          *time.Time          `json:"stale_at"`
	Stale            bool                `json:"stale"`
	Balance          *proto.UsageBalance `json:"balance,omitempty"`
	Windows          []normalizedWindow  `json:"windows"`
	allWindows       []normalizedWindow
	ModelGroups      []modelGroupSummary `json:"model_groups"`
	Health           []evaluatedHealth   `json:"health"`
}

type secondaryGroupInfo struct {
	Group            string   `json:"group"`
	Status           string   `json:"status"`
	RemainingPercent *float64 `json:"remaining_percent"`
	Window           *string  `json:"window"`
	ResetsIn         *string  `json:"resets_in"`
}

type checkModelGroupInfo struct {
	Group            string   `json:"group"`
	Status           string   `json:"status"`
	TightestWindow   *string  `json:"tightest_window"`
	RemainingPercent *float64 `json:"remaining_percent"`
	ResetsIn         *string  `json:"resets_in"`
}

type checkResult struct {
	Target           string                `json:"target"`
	Verdict          string                `json:"verdict"`
	Usable           bool                  `json:"usable"`
	Provider         string                `json:"provider"`
	Account          string                `json:"account"`
	AccountLabel     string                `json:"account_label"`
	Stale            bool                  `json:"stale"`
	ModelGroup       string                `json:"model_group"`
	TightestWindow   *string               `json:"tightest_window"`
	RemainingPercent *float64              `json:"remaining_percent"`
	UsedPercent      *float64              `json:"used_percent"`
	ResetsAt         *time.Time            `json:"resets_at"`
	ResetsLocal      *string               `json:"resets_local"`
	ResetsIn         *string               `json:"resets_in"`
	HealthOK         bool                  `json:"health_ok"`
	HealthSummary    string                `json:"health_summary"`
	SecondaryGroups  []secondaryGroupInfo  `json:"secondary_groups"`
	ModelGroups      []checkModelGroupInfo `json:"model_groups"`
}

func canonicalProvider(raw string) string {
	text := strings.ToLower(strings.TrimSpace(raw))
	if text == "" {
		return ""
	}
	if mapped, ok := providerAliases[text]; ok {
		return mapped
	}
	return text
}

func inferProviderFromLauncher(name string) string {
	low := strings.ToLower(strings.TrimSpace(name))
	if mapped, ok := providerAliases[low]; ok {
		return mapped
	}
	switch {
	case strings.HasPrefix(low, "agy"), strings.HasPrefix(low, "antigravity"):
		return "antigravity"
	case strings.HasPrefix(low, "cxd"), strings.HasPrefix(low, "codex"):
		return "codex"
	case strings.HasPrefix(low, "ccd"), strings.HasPrefix(low, "claude"):
		return "claude"
	case strings.HasPrefix(low, "deepseek"):
		return "deepseek"
	default:
		return ""
	}
}

func clampPct(val float64) float64 {
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return 0
	}
	if val < 0 {
		return 0
	}
	if val > 100 {
		return 100
	}
	return val
}

func roundTo(val float64, decimals int) float64 {
	pow := math.Pow(10, float64(decimals))
	return math.Round(val*pow) / pow
}

func formatPct(value float64) string {
	rounded := math.Round(value*10) / 10
	if math.Abs(rounded-math.Round(rounded)) < 1e-9 {
		return fmt.Sprintf("%d%%", int(math.Round(rounded)))
	}
	return fmt.Sprintf("%.1f%%", rounded)
}

func truncateSingleLine(text string, maxLen int) string {
	cleaned := strings.Join(strings.Fields(text), " ")
	if maxLen <= 0 || cleaned == "" {
		return ""
	}
	runes := []rune(cleaned)
	if len(runes) <= maxLen {
		return cleaned
	}
	const suffix = "..."
	if maxLen <= len(suffix) {
		return suffix[:maxLen]
	}
	return string(runes[:maxLen-len(suffix)]) + suffix
}

// maskEmail masks an email address for safe default display (e.g. al***@example.com).
func maskEmail(label string) string {
	text := strings.TrimSpace(label)
	if text == "" {
		return ""
	}
	local, domain, ok := strings.Cut(text, "@")
	if !ok || local == "" || domain == "" || strings.Contains(domain, "@") ||
		strings.ContainsFunc(local, unicode.IsSpace) || strings.ContainsFunc(domain, unicode.IsSpace) {
		return truncateSingleLine(text, 24)
	}
	localRunes := []rune(local)
	keep := 1
	if len(localRunes) > 2 {
		keep = 2
	}
	return string(localRunes[:keep]) + "***@" + domain
}

func formatAccountLabel(raw string, showEmail bool) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if showEmail {
		return trimmed
	}
	return maskEmail(trimmed)
}

func formatLocalTime(ts *time.Time, now time.Time) string {
	if ts == nil || ts.IsZero() {
		return "-"
	}
	loc := now.Location()
	localTS := ts.In(loc)
	localNow := now.In(loc)
	if localTS.Year() == localNow.Year() && localTS.Month() == localNow.Month() && localTS.Day() == localNow.Day() {
		return localTS.Format("15:04")
	}
	return localTS.Format("01-02 15:04")
}

func formatCountdown(target *time.Time, now time.Time) string {
	if target == nil || target.IsZero() {
		return "-"
	}
	deltaSec := int(target.Sub(now).Seconds())
	if deltaSec <= 0 {
		return "now"
	}
	if deltaSec < 60 {
		return "<1m"
	}
	totalMinutes := (deltaSec + 30) / 60
	if totalMinutes < 60 {
		return fmt.Sprintf("%dm", totalMinutes)
	}
	hours, minutes := totalMinutes/60, totalMinutes%60
	if hours < 24 {
		if minutes > 0 {
			return fmt.Sprintf("%dh%dm", hours, minutes)
		}
		return fmt.Sprintf("%dh", hours)
	}
	days, remHours := hours/24, hours%24
	if remHours > 0 {
		return fmt.Sprintf("%dd%dh", days, remHours)
	}
	return fmt.Sprintf("%dd", days)
}

func formatAge(ts *time.Time, now time.Time) string {
	if ts == nil || ts.IsZero() {
		return "-"
	}
	deltaSec := int(now.Sub(*ts).Seconds())
	if deltaSec < 0 {
		deltaSec = 0
	}
	if deltaSec < 60 {
		return fmt.Sprintf("%ds ago", deltaSec)
	}
	totalMinutes := deltaSec / 60
	if totalMinutes < 60 {
		return fmt.Sprintf("%dm ago", totalMinutes)
	}
	hours, minutes := totalMinutes/60, totalMinutes%60
	if hours < 24 {
		if minutes > 0 {
			return fmt.Sprintf("%dh%dm ago", hours, minutes)
		}
		return fmt.Sprintf("%dh ago", hours)
	}
	days, remHours := hours/24, hours%24
	if remHours > 0 {
		return fmt.Sprintf("%dd%dh ago", days, remHours)
	}
	return fmt.Sprintf("%dd ago", days)
}

func extractLaunchers(acct usageAccountWire) []string {
	var found []string
	seen := map[string]bool{}
	add := func(raw string) {
		val := strings.TrimSpace(raw)
		if val != "" && !seen[val] {
			seen[val] = true
			found = append(found, val)
		}
	}
	for _, l := range acct.Launchers {
		add(l)
	}
	if len(acct.MachineLaunchers) > 0 {
		machines := make([]string, 0, len(acct.MachineLaunchers))
		for m := range acct.MachineLaunchers {
			machines = append(machines, m)
		}
		slices.Sort(machines)
		for _, m := range machines {
			for _, l := range acct.MachineLaunchers[m] {
				add(l)
			}
		}
	}
	return found
}

func isAccountStale(acct usageAccountWire, now time.Time) bool {
	if acct.Stale {
		return true
	}
	if acct.StaleAt != nil && !acct.StaleAt.IsZero() {
		return !now.Before(*acct.StaleAt)
	}
	if acct.SampledAt != nil && !acct.SampledAt.IsZero() {
		return now.Sub(*acct.SampledAt) >= defaultStaleWindow
	}
	return false
}

func evaluateHealthRecord(rec launcherHealthWire, now time.Time) evaluatedHealth {
	state := strings.ToLower(strings.TrimSpace(rec.State))
	if state == "" {
		state = "ok"
	}
	kind := strings.ToLower(strings.TrimSpace(rec.Kind))
	launcher := strings.TrimSpace(rec.Launcher)
	machine := strings.TrimSpace(rec.Machine)
	agent := canonicalProvider(rec.Agent)
	errorText := strings.TrimSpace(cmp.Or(rec.BlockedReason, rec.Error))

	limitModels := make([]string, 0, len(rec.LimitModels))
	for _, m := range rec.LimitModels {
		if m != "" {
			limitModels = append(limitModels, m)
		}
	}

	healthy := true
	cooldown := false
	summary := "ok"

	if state != "ok" {
		if kind == "usage_limit" {
			var activeResets []time.Time
			hasKnownReset := false
			if rec.ResetsAt != nil && !rec.ResetsAt.IsZero() {
				hasKnownReset = true
				if rec.ResetsAt.After(now) {
					activeResets = append(activeResets, *rec.ResetsAt)
				}
			}
			for _, ts := range rec.LimitResets {
				if ts.IsZero() {
					continue
				}
				hasKnownReset = true
				if ts.After(now) {
					activeResets = append(activeResets, ts)
				}
			}

			if hasKnownReset && len(activeResets) == 0 {
				healthy = true
				cooldown = false
				summary = "ok (limit expired)"
			} else {
				healthy = false
				cooldown = true
				parts := []string{state + "/usage_limit"}
				if len(limitModels) > 0 {
					parts = append(parts, "["+strings.Join(limitModels, ",")+"]")
				}
				if len(activeResets) > 0 {
					soonest := activeResets[0]
					for _, ts := range activeResets[1:] {
						if ts.Before(soonest) {
							soonest = ts
						}
					}
					parts = append(parts, "resets in "+formatCountdown(&soonest, now))
				} else if errorText != "" {
					parts = append(parts, truncateSingleLine(errorText, 48))
				}
				summary = strings.Join(parts, " ")
			}
		} else {
			healthy = false
			detail := state
			if kind != "" {
				detail = state + "/" + kind
			}
			if errorText != "" {
				detail += ": " + truncateSingleLine(errorText, 48)
			}
			summary = detail
		}
	}

	var resetsIn *string
	if rec.ResetsAt != nil && !rec.ResetsAt.IsZero() && rec.ResetsAt.After(now) {
		val := formatCountdown(rec.ResetsAt, now)
		resetsIn = &val
	}

	return evaluatedHealth{
		Launcher:    launcher,
		Machine:     machine,
		Agent:       agent,
		State:       state,
		Kind:        kind,
		Healthy:     healthy,
		Cooldown:    cooldown,
		ResetsAt:    rec.ResetsAt,
		ResetsIn:    resetsIn,
		LimitModels: limitModels,
		Error:       truncateSingleLine(errorText, 80),
		Model:       rec.Model,
		CheckedAt:   rec.CheckedAt,
		Summary:     summary,
	}
}

func indexHealthRecords(records []launcherHealthWire, now time.Time) (map[string][]evaluatedHealth, map[string][]evaluatedHealth) {
	byLauncher := map[string][]evaluatedHealth{}
	byAgent := map[string][]evaluatedHealth{}
	for _, rec := range records {
		ev := evaluateHealthRecord(rec, now)
		if ev.Launcher != "" {
			key := strings.ToLower(ev.Launcher)
			byLauncher[key] = append(byLauncher[key], ev)
		}
		if ev.Agent != "" {
			byAgent[ev.Agent] = append(byAgent[ev.Agent], ev)
		}
	}
	return byLauncher, byAgent
}

func associateAccountHealth(
	acct usageAccountWire,
	byLauncher map[string][]evaluatedHealth,
	byAgent map[string][]evaluatedHealth,
	explicitLaunchersAll map[string]bool,
) ([]string, []evaluatedHealth) {
	launchers := extractLaunchers(acct)
	var matched []evaluatedHealth
	type machineLauncherKey struct{ machine, launcher string }
	seen := map[machineLauncherKey]bool{}

	if len(launchers) > 0 {
		for _, lName := range launchers {
			for _, rec := range byLauncher[strings.ToLower(lName)] {
				key := machineLauncherKey{rec.Machine, rec.Launcher}
				if !seen[key] {
					seen[key] = true
					matched = append(matched, rec)
				}
			}
		}
		return launchers, matched
	}

	prov := canonicalProvider(acct.Provider)
	var inferred []string
	for _, rec := range byAgent[prov] {
		if explicitLaunchersAll[strings.ToLower(rec.Launcher)] {
			continue
		}
		key := machineLauncherKey{rec.Machine, rec.Launcher}
		if !seen[key] {
			seen[key] = true
			matched = append(matched, rec)
		}
		if rec.Launcher != "" && !slices.Contains(inferred, rec.Launcher) {
			inferred = append(inferred, rec.Launcher)
		}
	}
	return inferred, matched
}

func normalizeWindow(w proto.UsageWindow, now time.Time) normalizedWindow {
	used := clampPct(w.UsedPercent)
	remaining := math.Max(0, 100-used)
	var protectPct *float64
	paused := false
	if w.ProtectPercent != nil {
		p := roundTo(clampPct(*w.ProtectPercent), 2)
		protectPct = &p
		paused = used >= p
	}
	label := strings.TrimSpace(w.Label)
	if label == "" {
		label = proto.WindowLabel(w.WindowMinutes)
	}
	if label == "" {
		label = "?"
	}
	model := strings.TrimSpace(cmp.Or(w.Model, w.Group))
	return normalizedWindow{
		Label:            label,
		WindowMinutes:    w.WindowMinutes,
		Model:            model,
		UsedPercent:      roundTo(used, 2),
		RemainingPercent: roundTo(remaining, 2),
		ResetsAt:         w.ResetsAt,
		ResetsLocal:      formatLocalTime(w.ResetsAt, now),
		ResetsIn:         formatCountdown(w.ResetsAt, now),
		ProtectPercent:   protectPct,
		Paused:           paused,
	}
}

func sortNormalizedWindows(windows []normalizedWindow) {
	groupRank := func(model string) int {
		low := strings.ToLower(model)
		if strings.Contains(low, "gemini") {
			return 0
		}
		if low == "" {
			return 1
		}
		return 2
	}
	winMins := func(m int) int {
		if m <= 0 {
			return math.MaxInt
		}
		return m
	}
	slices.SortFunc(windows, func(a, b normalizedWindow) int {
		if c := cmp.Compare(groupRank(a.Model), groupRank(b.Model)); c != 0 {
			return c
		}
		if c := strings.Compare(strings.ToLower(a.Model), strings.ToLower(b.Model)); c != 0 {
			return c
		}
		if c := cmp.Compare(winMins(a.WindowMinutes), winMins(b.WindowMinutes)); c != 0 {
			return c
		}
		return strings.Compare(a.Label, b.Label)
	})
}

func filterWindowsByModelGroup(windows []normalizedWindow, modelGroup string) []normalizedWindow {
	needle := strings.ToLower(strings.TrimSpace(modelGroup))
	if needle == "" || needle == "all" {
		return slices.Clone(windows)
	}
	needleScope := proto.AntigravityModelScope(needle)
	var out []normalizedWindow
	for _, w := range windows {
		lowModel := strings.ToLower(w.Model)
		if strings.Contains(lowModel, needle) {
			out = append(out, w)
			continue
		}
		if w.Model != "" && proto.AntigravityModelScope(w.Model) == needleScope {
			out = append(out, w)
		}
	}
	return out
}

func classifyWindowGroup(windows []normalizedWindow, lowThreshold float64) (string, *normalizedWindow) {
	if len(windows) == 0 {
		return verdictUnknown, nil
	}
	bestIdx := 0
	for i := 1; i < len(windows); i++ {
		if isTighterWindow(windows[i], windows[bestIdx]) {
			bestIdx = i
		}
	}
	tightest := windows[bestIdx]
	switch {
	case tightest.RemainingPercent <= 0 || tightest.UsedPercent >= 100 || tightest.Paused:
		return verdictExhausted, &tightest
	case tightest.RemainingPercent <= lowThreshold:
		return verdictLOW, &tightest
	default:
		return verdictOK, &tightest
	}
}

func isTighterWindow(a, b normalizedWindow) bool {
	if a.Paused != b.Paused {
		return a.Paused
	}
	if a.RemainingPercent != b.RemainingPercent {
		return a.RemainingPercent < b.RemainingPercent
	}
	am, bm := a.WindowMinutes, b.WindowMinutes
	if am <= 0 {
		am = math.MaxInt
	}
	if bm <= 0 {
		bm = math.MaxInt
	}
	return am < bm
}

func summarizeModelGroups(windows []normalizedWindow, lowThreshold float64) []modelGroupSummary {
	sorted := slices.Clone(windows)
	sortNormalizedWindows(sorted)

	buckets := map[string][]normalizedWindow{}
	var order []string
	for _, w := range sorted {
		gName := w.Model
		if gName == "" {
			gName = "default"
		}
		if _, exists := buckets[gName]; !exists {
			order = append(order, gName)
		}
		buckets[gName] = append(buckets[gName], w)
	}

	groups := make([]modelGroupSummary, 0, len(order))
	for _, gName := range order {
		status, tightest := classifyWindowGroup(buckets[gName], lowThreshold)
		groups = append(groups, modelGroupSummary{
			Group:    gName,
			Status:   status,
			Tightest: tightest,
			Windows:  buckets[gName],
		})
	}
	return groups
}

func buildEnrichedAccounts(
	snap snapshot,
	opts commonOptions,
) ([]enrichedAccount, map[string][]evaluatedHealth, map[string][]evaluatedHealth) {
	byLauncher, byAgent := indexHealthRecords(snap.healthRecords, snap.now)

	explicitLaunchersAll := map[string]bool{}
	for _, acct := range snap.usage.Accounts {
		for _, lName := range extractLaunchers(acct) {
			explicitLaunchersAll[strings.ToLower(lName)] = true
		}
	}

	provNeedle := canonicalProvider(opts.provider)
	launcherNeedle := strings.ToLower(strings.TrimSpace(opts.launcher))

	enriched := make([]enrichedAccount, 0, len(snap.usage.Accounts))
	for _, acct := range snap.usage.Accounts {
		prov := canonicalProvider(acct.Provider)
		launchers, healthList := associateAccountHealth(acct, byLauncher, byAgent, explicitLaunchersAll)

		if provNeedle != "" && prov != provNeedle {
			continue
		}
		if launcherNeedle != "" {
			matchedLauncher := false
			for _, l := range launchers {
				if strings.ToLower(l) == launcherNeedle {
					matchedLauncher = true
					break
				}
			}
			if !matchedLauncher {
				continue
			}
		}

		normWindows := make([]normalizedWindow, 0, len(acct.Windows))
		for _, w := range acct.Windows {
			normWindows = append(normWindows, normalizeWindow(w, snap.now))
		}
		sortNormalizedWindows(normWindows)

		filteredWindows := filterWindowsByModelGroup(normWindows, opts.modelGroup)
		groups := summarizeModelGroups(filteredWindows, opts.lowThreshold)

		name := strings.TrimSpace(acct.Name)
		if name == "" {
			name = cmp.Or(prov, "unknown")
		}
		machines := acct.Machines
		if machines == nil {
			machines = []string{}
		}
		ml := acct.MachineLaunchers
		if ml == nil {
			ml = map[string][]string{}
		}
		if launchers == nil {
			launchers = []string{}
		}
		if healthList == nil {
			healthList = []evaluatedHealth{}
		}

		enriched = append(enriched, enrichedAccount{
			ID:               acct.ID,
			Provider:         prov,
			RawProvider:      cmp.Or(acct.Provider, prov),
			Name:             name,
			Plan:             acct.Plan,
			AccountLabel:     formatAccountLabel(acct.AccountLabel, opts.showEmail),
			Launchers:        launchers,
			Machines:         machines,
			MachineLaunchers: ml,
			Local:            acct.Local,
			SampledAt:        acct.SampledAt,
			SampledAge:       formatAge(acct.SampledAt, snap.now),
			StaleAt:          acct.StaleAt,
			Stale:            isAccountStale(acct, snap.now),
			Balance:          acct.Balance,
			Windows:          filteredWindows,
			allWindows:       normWindows,
			ModelGroups:      groups,
			Health:           healthList,
		})
	}
	return enriched, byLauncher, byAgent
}

func selectPrimaryGroup(
	acct enrichedAccount,
	modelGroup string,
	lowThreshold float64,
) (string, *normalizedWindow, []modelGroupSummary, string) {
	allGroups := summarizeModelGroups(acct.allWindows, lowThreshold)

	mg := strings.TrimSpace(modelGroup)
	if mg != "" && !strings.EqualFold(mg, "all") {
		filtered := filterWindowsByModelGroup(acct.allWindows, mg)
		status, tightest := classifyWindowGroup(filtered, lowThreshold)
		label := mg
		// Use the actual matched group name when exactly one group matched.
		matchedGroups := summarizeModelGroups(filtered, lowThreshold)
		if len(matchedGroups) == 1 {
			label = matchedGroups[0].Group
		}
		return status, tightest, allGroups, label
	}

	// For Antigravity accounts without an explicit --model-group filter, prefer the
	// Gemini model group so an exhausted Claude/GPT bucket does not falsely mark a
	// healthy Gemini launcher unavailable.
	if acct.Provider == "antigravity" && mg == "" {
		var geminiWindows []normalizedWindow
		geminiLabel := ""
		for _, g := range allGroups {
			if strings.Contains(strings.ToLower(g.Group), "gemini") {
				if geminiLabel == "" {
					geminiLabel = g.Group
				}
				geminiWindows = append(geminiWindows, g.Windows...)
			}
		}
		if len(geminiWindows) > 0 {
			status, tightest := classifyWindowGroup(geminiWindows, lowThreshold)
			return status, tightest, allGroups, geminiLabel
		}
	}

	status, tightest := classifyWindowGroup(acct.allWindows, lowThreshold)
	label := "all"
	if len(allGroups) == 1 {
		label = allGroups[0].Group
	}
	return status, tightest, allGroups, label
}

type resolvedTarget struct {
	name   string
	acct   *enrichedAccount
	health []evaluatedHealth
}

func resolveTarget(
	target string,
	accounts []enrichedAccount,
	byLauncher map[string][]evaluatedHealth,
	byAgent map[string][]evaluatedHealth,
) []resolvedTarget {
	low := strings.ToLower(strings.TrimSpace(target))
	if low == "" {
		return nil
	}

	// 1. Exact launcher match on an account (explicit or inferred via health).
	var matchedAccounts []*enrichedAccount
	for i := range accounts {
		for _, l := range accounts[i].Launchers {
			if strings.ToLower(l) == low {
				matchedAccounts = append(matchedAccounts, &accounts[i])
				break
			}
		}
	}
	if len(matchedAccounts) > 0 {
		out := make([]resolvedTarget, 0, len(matchedAccounts))
		healthRecs := byLauncher[low]
		for _, acct := range matchedAccounts {
			recs := healthRecs
			if len(recs) == 0 {
				recs = acct.Health
			}
			out = append(out, resolvedTarget{name: target, acct: acct, health: recs})
		}
		return out
	}

	// 2. Exact launcher match in health records -> map to provider account if unambiguous.
	if healthRecs, ok := byLauncher[low]; ok && len(healthRecs) > 0 {
		agentProv := healthRecs[0].Agent
		var provAccounts []*enrichedAccount
		for i := range accounts {
			if accounts[i].Provider == agentProv {
				provAccounts = append(provAccounts, &accounts[i])
			}
		}
		if len(provAccounts) == 1 {
			return []resolvedTarget{{name: target, acct: provAccounts[0], health: healthRecs}}
		}
		return []resolvedTarget{{name: target, acct: nil, health: healthRecs}}
	}

	// 3. Provider alias match or launcher-prefix fallback (e.g. offline mode).
	_, isAlias := providerAliases[low]
	inferredProv := inferProviderFromLauncher(low)
	if isAlias {
		inferredProv = canonicalProvider(low)
	}
	if inferredProv != "" {
		var provAccounts []*enrichedAccount
		for i := range accounts {
			if accounts[i].Provider == inferredProv {
				provAccounts = append(provAccounts, &accounts[i])
			}
		}
		if len(provAccounts) > 0 {
			// If target names a specific launcher (not a bare provider alias) and multiple
			// accounts exist for that provider, avoid guessing the wrong seat.
			if !isAlias && len(provAccounts) > 1 {
				return []resolvedTarget{{name: target}}
			}
			out := make([]resolvedTarget, 0, len(provAccounts))
			for _, acct := range provAccounts {
				label := target
				if len(provAccounts) > 1 {
					seat := acct.Name
					if len(acct.Launchers) > 0 {
						seat = acct.Launchers[0]
					}
					label = fmt.Sprintf("%s(%s)", target, seat)
				}
				recs := acct.Health
				if len(recs) == 0 {
					recs = byAgent[inferredProv]
				}
				out = append(out, resolvedTarget{name: label, acct: acct, health: recs})
			}
			return out
		}
	}

	return []resolvedTarget{{name: target}}
}

func evaluateCheckTargets(
	snap snapshot,
	accounts []enrichedAccount,
	byLauncher map[string][]evaluatedHealth,
	byAgent map[string][]evaluatedHealth,
	targets []string,
	modelGroup string,
	lowThreshold float64,
) []checkResult {
	var resolved []resolvedTarget
	if len(targets) > 0 {
		for _, t := range targets {
			resolved = append(resolved, resolveTarget(t, accounts, byLauncher, byAgent)...)
		}
	} else {
		covered := map[string]bool{}
		for i := range accounts {
			acct := &accounts[i]
			if len(acct.Launchers) > 0 {
				ordered := slices.Clone(acct.Launchers)
				slices.SortFunc(ordered, func(a, b string) int {
					aBare, bBare := a == "agy", b == "agy"
					if aBare != bBare {
						if aBare {
							return 1
						}
						return -1
					}
					return strings.Compare(a, b)
				})
				primary := ordered[0]
				for _, l := range acct.Launchers {
					covered[strings.ToLower(l)] = true
				}
				recs := byLauncher[strings.ToLower(primary)]
				if len(recs) == 0 {
					recs = acct.Health
				}
				resolved = append(resolved, resolvedTarget{name: primary, acct: acct, health: recs})
			} else {
				resolved = append(resolved, resolvedTarget{name: acct.Name, acct: acct, health: acct.Health})
			}
		}
		extraKeys := make([]string, 0, len(byLauncher))
		for k := range byLauncher {
			if !covered[k] {
				extraKeys = append(extraKeys, k)
			}
		}
		slices.Sort(extraKeys)
		for _, k := range extraKeys {
			recs := byLauncher[k]
			resolved = append(resolved, resolvedTarget{name: recs[0].Launcher, health: recs})
		}
	}

	results := make([]checkResult, 0, len(resolved))
	for _, entry := range resolved {
		var unhealthy []evaluatedHealth
		for _, h := range entry.health {
			if !h.Healthy {
				unhealthy = append(unhealthy, h)
			}
		}
		healthOK := len(unhealthy) == 0

		var healthSummary string
		switch {
		case len(unhealthy) > 0:
			summaries := make([]string, 0, len(unhealthy))
			for _, h := range unhealthy {
				summaries = append(summaries, h.Summary)
			}
			healthSummary = strings.Join(summaries, "; ")
		case len(entry.health) > 0:
			healthSummary = "ok"
		case snap.offline:
			healthSummary = "n/a (offline)"
		default:
			healthSummary = "unknown"
		}

		primaryGroupName := ""
		var allGroups []modelGroupSummary
		var tightest *normalizedWindow
		stale := false
		quotaStatus := verdictUnknown

		if entry.acct != nil {
			stale = entry.acct.Stale
			quotaStatus, tightest, allGroups, primaryGroupName = selectPrimaryGroup(*entry.acct, modelGroup, lowThreshold)
		}

		verdict := quotaStatus
		if !healthOK {
			verdict = verdictUnhealthy
		}

		secondary := make([]secondaryGroupInfo, 0)
		modelGroupsOut := make([]checkModelGroupInfo, 0, len(allGroups))
		for _, g := range allGroups {
			var rem *float64
			var win *string
			var resetsIn *string
			if g.Tightest != nil {
				r := g.Tightest.RemainingPercent
				w := g.Tightest.Label
				ri := g.Tightest.ResetsIn
				rem, win, resetsIn = &r, &w, &ri
			}
			modelGroupsOut = append(modelGroupsOut, checkModelGroupInfo{
				Group:            g.Group,
				Status:           g.Status,
				TightestWindow:   win,
				RemainingPercent: rem,
				ResetsIn:         resetsIn,
			})
			if g.Group != primaryGroupName && g.Group != "default" {
				secondary = append(secondary, secondaryGroupInfo{
					Group:            g.Group,
					Status:           g.Status,
					RemainingPercent: rem,
					Window:           win,
					ResetsIn:         resetsIn,
				})
			}
		}

		var provider, acctName, acctLabel string
		if entry.acct != nil {
			provider = entry.acct.Provider
			acctName = entry.acct.Name
			acctLabel = entry.acct.AccountLabel
		} else if len(entry.health) > 0 {
			provider = entry.health[0].Agent
		}

		res := checkResult{
			Target:          entry.name,
			Verdict:         verdict,
			Usable:          verdict == verdictOK || verdict == verdictLOW,
			Provider:        provider,
			Account:         acctName,
			AccountLabel:    acctLabel,
			Stale:           stale,
			ModelGroup:      primaryGroupName,
			HealthOK:        healthOK,
			HealthSummary:   healthSummary,
			SecondaryGroups: secondary,
			ModelGroups:     modelGroupsOut,
		}
		if tightest != nil {
			lbl := tightest.Label
			rem := tightest.RemainingPercent
			used := tightest.UsedPercent
			rl := tightest.ResetsLocal
			ri := tightest.ResetsIn
			res.TightestWindow = &lbl
			res.RemainingPercent = &rem
			res.UsedPercent = &used
			res.ResetsAt = tightest.ResetsAt
			res.ResetsLocal = &rl
			res.ResetsIn = &ri
		}
		results = append(results, res)
	}
	return results
}
