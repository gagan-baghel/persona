package quotacli

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/clitext"
)

func formatHealthInline(healthList []evaluatedHealth, offline bool) string {
	if offline {
		return "n/a (offline)"
	}
	if len(healthList) == 0 {
		return "no health record"
	}
	parts := make([]string, 0, len(healthList))
	for _, h := range healthList {
		label := h.Launcher
		if label == "" {
			label = h.Agent
		}
		if label == "" {
			label = "launcher"
		}
		parts = append(parts, clitext.Inert(label)+"="+clitext.Inert(h.Summary))
	}
	return strings.Join(parts, ", ")
}

func renderStatusText(snap snapshot, accounts []enrichedAccount, title string) string {
	var lines []string

	var bannerTags []string
	if snap.offline {
		bannerTags = append(bannerTags, "[offline cache]")
	}
	if snap.usage.CheckedAt != nil && !snap.usage.CheckedAt.IsZero() {
		bannerTags = append(bannerTags, fmt.Sprintf(
			"checked %s (%s)",
			formatLocalTime(snap.usage.CheckedAt, snap.now),
			formatAge(snap.usage.CheckedAt, snap.now),
		))
	}
	if snap.usage.CanRefresh != nil {
		val := "no"
		if *snap.usage.CanRefresh {
			val = "yes"
		}
		bannerTags = append(bannerTags, "can_refresh="+val)
	}

	header := title
	if len(bannerTags) > 0 {
		header += "  " + strings.Join(bannerTags, " · ")
	}
	lines = append(lines, header)
	for _, notice := range snap.notices {
		lines = append(lines, "  ! "+clitext.Inert(notice))
	}

	if len(accounts) == 0 {
		lines = append(lines, "(no matching subscription accounts)")
		return strings.Join(lines, "\n")
	}

	for _, acct := range accounts {
		lines = append(lines, "")
		var metaBits []string
		if acct.Plan != "" && !strings.EqualFold(acct.Plan, acct.Name) {
			metaBits = append(metaBits, clitext.Inert(acct.Plan))
		}
		if acct.AccountLabel != "" {
			metaBits = append(metaBits, clitext.Inert(acct.AccountLabel))
		}
		metaStr := ""
		if len(metaBits) > 0 {
			metaStr = " (" + strings.Join(metaBits, " · ") + ")"
		}
		staleTag := ""
		if acct.Stale {
			staleTag = " [stale]"
		}
		lines = append(lines, fmt.Sprintf("[%s] %s%s%s",
			clitext.Inert(acct.Provider),
			clitext.Inert(acct.Name),
			metaStr,
			staleTag,
		))

		launchersStr := "-"
		if len(acct.Launchers) > 0 {
			safeLaunchers := make([]string, len(acct.Launchers))
			for i, l := range acct.Launchers {
				safeLaunchers[i] = clitext.Inert(l)
			}
			launchersStr = strings.Join(safeLaunchers, ", ")
		}
		healthStr := formatHealthInline(acct.Health, snap.offline)
		lines = append(lines, fmt.Sprintf("  launchers: %s  |  health: %s  |  sampled: %s",
			launchersStr, healthStr, acct.SampledAge))

		if acct.Balance != nil {
			bal := strings.TrimSpace(clitext.Inert(acct.Balance.Amount) + " " + clitext.Inert(acct.Balance.Currency))
			lines = append(lines, "  balance: "+bal)
		}

		if len(acct.ModelGroups) == 0 {
			lines = append(lines, "  (no window data)")
			continue
		}

		showGroupNames := false
		for _, g := range acct.ModelGroups {
			if g.Group != "default" {
				showGroupNames = true
				break
			}
		}
		for _, g := range acct.ModelGroups {
			indent := "  - "
			if showGroupNames {
				lines = append(lines, fmt.Sprintf("  - %s [%s]:", clitext.Inert(g.Group), g.Status))
				indent = "      "
			}
			for _, w := range g.Windows {
				pausedTag := ""
				if w.Paused {
					pausedTag = " [PAUSED]"
				}
				resetStr := "no reset"
				if w.ResetsAt != nil && !w.ResetsAt.IsZero() {
					resetStr = fmt.Sprintf("resets %s (%s)", w.ResetsLocal, w.ResetsIn)
				}
				lines = append(lines, fmt.Sprintf(
					"%s%-4s %6s left (%5s used)  %s%s",
					indent,
					clitext.Inert(w.Label),
					formatPct(w.RemainingPercent),
					formatPct(w.UsedPercent),
					resetStr,
					pausedTag,
				))
			}
		}
	}

	return strings.Join(lines, "\n")
}

func renderCheckText(snap snapshot, results []checkResult) string {
	var lines []string
	if snap.offline {
		lines = append(lines, "[offline cache] local cache mode (no live launcher health)")
	}
	for _, notice := range snap.notices {
		if snap.offline && strings.HasPrefix(notice, "offline mode:") {
			continue
		}
		lines = append(lines, "! "+clitext.Inert(notice))
	}

	if len(results) == 0 {
		lines = append(lines, "UNKNOWN  (no targets to check)")
		return strings.Join(lines, "\n")
	}

	nameWidth := 0
	for _, r := range results {
		if l := len(clitext.Inert(r.Target)); l > nameWidth {
			nameWidth = l
		}
	}

	for _, r := range results {
		var parts []string
		if r.RemainingPercent != nil && r.TightestWindow != nil {
			grpPrefix := ""
			if r.ModelGroup != "" && r.ModelGroup != "default" && r.ModelGroup != "all" {
				grpPrefix = clitext.Inert(r.ModelGroup) + " "
			}
			parts = append(parts, fmt.Sprintf("%s%s %s left",
				grpPrefix,
				clitext.Inert(*r.TightestWindow),
				formatPct(*r.RemainingPercent),
			))
			if r.ResetsIn != nil && *r.ResetsIn != "" && *r.ResetsIn != "-" {
				parts = append(parts, "reset "+*r.ResetsIn)
			}
		} else {
			parts = append(parts, "no quota data")
		}
		if r.Stale {
			parts = append(parts, "stale")
		}
		parts = append(parts, "health="+clitext.Inert(r.HealthSummary))

		if len(r.SecondaryGroups) > 0 {
			secBits := make([]string, 0, len(r.SecondaryGroups))
			for _, sg := range r.SecondaryGroups {
				remStr := "?"
				if sg.RemainingPercent != nil {
					remStr = formatPct(*sg.RemainingPercent)
				}
				secBits = append(secBits, fmt.Sprintf("%s:%s(%s)", clitext.Inert(sg.Group), sg.Status, remStr))
			}
			parts = append(parts, "other=["+strings.Join(secBits, ", ")+"]")
		}

		lines = append(lines, fmt.Sprintf("%-*s  %-9s  %s",
			nameWidth,
			clitext.Inert(r.Target),
			r.Verdict,
			strings.Join(parts, " | "),
		))
	}

	return strings.Join(lines, "\n")
}

func renderDetailsText(snap snapshot, accounts []enrichedAccount) string {
	lines := []string{renderStatusText(snap, accounts, "Persona Quota Details")}

	var extra []string
	for _, acct := range accounts {
		machinesStr := "-"
		if len(acct.Machines) > 0 {
			safe := make([]string, len(acct.Machines))
			for i, m := range acct.Machines {
				safe[i] = clitext.Inert(m)
			}
			machinesStr = strings.Join(safe, ", ")
		}
		mlStr := "-"
		if len(acct.MachineLaunchers) > 0 {
			keys := make([]string, 0, len(acct.MachineLaunchers))
			for k := range acct.MachineLaunchers {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			pairs := make([]string, 0, len(keys))
			for _, k := range keys {
				vals := make([]string, len(acct.MachineLaunchers[k]))
				for i, v := range acct.MachineLaunchers[k] {
					vals[i] = clitext.Inert(v)
				}
				pairs = append(pairs, fmt.Sprintf("%s=[%s]", clitext.Inert(k), strings.Join(vals, ", ")))
			}
			mlStr = strings.Join(pairs, "; ")
		}
		idLabel := acct.ID
		if idLabel == "" {
			idLabel = acct.Name
		}
		sampled := "-"
		if acct.SampledAt != nil && !acct.SampledAt.IsZero() {
			sampled = acct.SampledAt.UTC().Format(time.RFC3339)
		}
		staleAt := "-"
		if acct.StaleAt != nil && !acct.StaleAt.IsZero() {
			staleAt = acct.StaleAt.UTC().Format(time.RFC3339)
		}
		extra = append(extra, fmt.Sprintf(
			"  * %s: machines=[%s]  machine_launchers=%s  sampled_at=%s  stale_at=%s",
			clitext.Inert(idLabel), machinesStr, mlStr, sampled, staleAt,
		))
	}

	if len(snap.usage.HiddenProviders) > 0 {
		safeHidden := make([]string, len(snap.usage.HiddenProviders))
		for i, p := range snap.usage.HiddenProviders {
			safeHidden[i] = clitext.Inert(p)
		}
		extra = append(extra, "  * hidden_providers: "+strings.Join(safeHidden, ", "))
	}

	if len(extra) > 0 {
		lines = append(lines, "", "Metadata:")
		lines = append(lines, extra...)
	}
	return strings.Join(lines, "\n")
}

func encodeJSON(w io.Writer, payload any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(payload)
}

func writeStatusJSON(w io.Writer, snap snapshot, accounts []enrichedAccount) error {
	notices := snap.notices
	if notices == nil {
		notices = []string{}
	}
	return encodeJSON(w, struct {
		OK         bool              `json:"ok"`
		Command    string            `json:"command"`
		Source     string            `json:"source"`
		Offline    bool              `json:"offline"`
		CheckedAt  *time.Time        `json:"checked_at,omitempty"`
		CanRefresh *bool             `json:"can_refresh,omitempty"`
		Notices    []string          `json:"notices"`
		Accounts   []enrichedAccount `json:"accounts"`
	}{
		OK:         true,
		Command:    "status",
		Source:     snap.source,
		Offline:    snap.offline,
		CheckedAt:  snap.usage.CheckedAt,
		CanRefresh: snap.usage.CanRefresh,
		Notices:    notices,
		Accounts:   accounts,
	})
}

func writeCheckJSON(w io.Writer, snap snapshot, results []checkResult, anyUsable bool, exitCode int, lowThreshold float64) error {
	notices := snap.notices
	if notices == nil {
		notices = []string{}
	}
	return encodeJSON(w, struct {
		OK           bool          `json:"ok"`
		Command      string        `json:"command"`
		Source       string        `json:"source"`
		Offline      bool          `json:"offline"`
		ExitCode     int           `json:"exit_code"`
		LowThreshold float64       `json:"low_threshold"`
		Notices      []string      `json:"notices"`
		Results      []checkResult `json:"results"`
	}{
		OK:           anyUsable,
		Command:      "check",
		Source:       snap.source,
		Offline:      snap.offline,
		ExitCode:     exitCode,
		LowThreshold: lowThreshold,
		Notices:      notices,
		Results:      results,
	})
}

func sanitizeAccountsWire(in []usageAccountWire, showEmail bool) []usageAccountWire {
	if len(in) == 0 {
		return nil
	}
	out := slices.Clone(in)
	for i := range out {
		if out[i].AccountLabel != "" {
			out[i].AccountLabel = formatAccountLabel(out[i].AccountLabel, showEmail)
		}
	}
	return out
}

func writeDetailsJSON(w io.Writer, snap snapshot, accounts []enrichedAccount, showEmail bool) error {
	notices := snap.notices
	if notices == nil {
		notices = []string{}
	}
	raw := snap.usage
	raw.Accounts = sanitizeAccountsWire(raw.Accounts, showEmail)
	raw.Details = sanitizeAccountsWire(raw.Details, showEmail)

	evalHealth := make([]evaluatedHealth, 0, len(snap.healthRecords))
	for _, rec := range snap.healthRecords {
		evalHealth = append(evalHealth, evaluateHealthRecord(rec, snap.now))
	}

	return encodeJSON(w, struct {
		OK              bool              `json:"ok"`
		Command         string            `json:"command"`
		Source          string            `json:"source"`
		Offline         bool              `json:"offline"`
		DetailsFallback bool              `json:"details_fallback"`
		Notices         []string          `json:"notices"`
		Accounts        []enrichedAccount `json:"accounts"`
		Raw             hubResponse       `json:"raw"`
		HealthRecords   []evaluatedHealth `json:"health_records"`
	}{
		OK:              true,
		Command:         "details",
		Source:          snap.source,
		Offline:         snap.offline,
		DetailsFallback: snap.detailsFallback,
		Notices:         notices,
		Accounts:        accounts,
		Raw:             raw,
		HealthRecords:   evalHealth,
	})
}
