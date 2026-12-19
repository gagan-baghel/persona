package node

import (
	"encoding/json"
	"math"
	"path/filepath"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// After a model reply, Claude Code's stream-json output carries a rate_limit_event with the windows of the account the
// process runs on (#12855, docs/server/usage-windows.md): rate_limit_info.unifiedWindows holds five_hour and seven_day,
// each with utilization (a fraction) and resetsAt (epoch seconds), measured on Claude Code 2.1.330. The node already
// reads that stream for its Claude assistant conversations (readAssistant), so every turn refreshes the windows with no
// process, credential or request of its own. An event without unifiedWindows (an API key or a gateway) adds nothing.

// claudeStreamUsageKey is the usage source of the Claude conversations one launcher runs with one config directory
// choice (modelExecution.ConfigDir): their newer report replaces their own older one and never another pair's, which
// may be signed in to another account.
func claudeStreamUsageKey(launcher, configDir string) string {
	if launcher == "" {
		launcher = "claude"
	}
	return "claude-stream:" + codexUsageKey(launcher + "\x00" + configDir)[:16]
}

// parseClaudeRateLimitEvent reads one stream-json line's rate_limit_event as the account's windows sampled at now.
func parseClaudeRateLimitEvent(line []byte, now time.Time) (proto.UsageAccount, bool) {
	var ev struct {
		Type string `json:"type"`
		Info struct {
			Windows map[string]struct {
				Utilization *float64        `json:"utilization"`
				ResetsAt    json.RawMessage `json:"resetsAt"`
			} `json:"unifiedWindows"`
		} `json:"rate_limit_info"`
	}
	if json.Unmarshal(line, &ev) != nil || ev.Type != "rate_limit_event" {
		return proto.UsageAccount{}, false
	}
	var wins []proto.UsageWindow
	for _, def := range claudeStatusWindows {
		w, ok := ev.Info.Windows[def.key]
		if !ok || w.Utilization == nil || math.IsNaN(*w.Utilization) || math.IsInf(*w.Utilization, 0) {
			continue
		}
		// Rounded to 1e-9 so 0.29 reads as 29, as a gateway's used_ratio is (usagesource).
		used := clampPercent(math.Round(*w.Utilization*100*1e9) / 1e9)
		win := proto.UsageWindow{Label: proto.WindowLabel(def.minutes), WindowMinutes: def.minutes, UsedPercent: used}
		if t, ok := transcript.ParseResetsAt(w.ResetsAt); ok {
			win.ResetsAt = &t
		}
		wins = append(wins, win)
	}
	wins = liveWindows(wins, now)
	if len(wins) == 0 {
		return proto.UsageAccount{}, false
	}
	return proto.UsageAccount{Provider: "claude", Name: "Claude", Windows: wins, SampledAt: now.UTC()}, true
}

// claudeStreamLocalPlan resolves the non-secret .claude.json plan metadata for a stream conversation's launcher and
// config directory choice strictly to a single execution profile (never falling back across distinct profiles).
func (n *Node) claudeStreamLocalPlan(launcher, configDir string) claudeLocalPlan {
	if n.sessionScope != nil {
		return readClaudeLocalPlan(claudeGlobalConfigPath(n.home, n.sessionScope.claude))
	}
	if configDir == "default" {
		return readClaudeLocalPlan(claudeGlobalConfigPath(n.home, ""))
	}
	if configDir != "" {
		expanded := proto.ExpandHome(configDir, n.home)
		if !filepath.IsAbs(expanded) {
			return claudeLocalPlan{}
		}
		return readClaudeLocalPlan(claudeGlobalConfigPath(n.home, expanded))
	}
	if launcher == "" {
		return claudeLocalPlan{}
	}
	profileDir := n.assistantConfigDir(launcher, "")
	if !filepath.IsAbs(profileDir) {
		return claudeLocalPlan{}
	}
	return readClaudeLocalPlan(claudeGlobalConfigPath(n.home, profileDir))
}

// claudeStreamUsage keeps a rate_limit_event line as its launcher's usage source, the way a local runtime's
// usage.windows report is kept (runtimeUsageWindows): nothing while collection is off, the newest sample wins, and the
// next polls keep it like any quiet source.
func (n *Node) claudeStreamUsage(launcher, configDir string, line []byte, now time.Time) {
	a, ok := parseClaudeRateLimitEvent(line, now)
	if !ok {
		return
	}
	local := n.claudeStreamLocalPlan(launcher, configDir)
	applyClaudeLocalPlan(&a, local)
	source := claudeStreamUsageKey(launcher, configDir)
	n.restoreUsageWindows(now)
	st := &n.usageWin
	st.mu.Lock()
	if st.off || a.SampledAt.Before(st.accounts[source].SampledAt) {
		st.mu.Unlock()
		return
	}
	accounts := st.copyAccounts()
	accounts[source] = proto.UsageNodeAccount{UsageAccount: a, AccountKey: local.accountKey, SourceKey: source}
	st.setAccounts(accounts, now)
	st.mu.Unlock()
	n.persistUsageWindows()
}
