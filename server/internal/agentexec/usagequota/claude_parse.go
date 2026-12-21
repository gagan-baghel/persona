// Claude Code quota parsing: status-line drops, stream-json rate_limit_events, the structured
// get_usage control response, the /usage JSON/text fallback and human reset-time inference.
// Subprocess execution and the .claude.json file cache stay in the node root.

package usagequota

import (
	"bytes"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// statusWindowDef is one rate_limits key of Claude Code's status line and its window length.
type statusWindowDef struct {
	Key     string
	Minutes int
}

// statusWindows are the five_hour / seven_day keys.
var statusWindows = []statusWindowDef{{Key: "five_hour", Minutes: 5 * 60}, {Key: "seven_day", Minutes: 7 * 24 * 60}}

// ClaudeUsagePrefix is the source prefix for CLI-probed Claude readings.
const ClaudeUsagePrefix = "claude-cli:"

// ClaudeBeginMarker / ClaudeEndMarker frame the interactive shell output.
const (
	ClaudeBeginMarker = "__PERSONA_CLAUDE_USAGE_BEGIN__"
	ClaudeEndMarker   = "__PERSONA_CLAUDE_USAGE_END__"
	// ClaudeResetSlack is clock-skew slack when inferring year/day for text reset times.
	ClaudeResetSlack = 2 * time.Hour
	// ClaudeStatusFresh is how long a status-line drop wins over a CLI probe.
	ClaudeStatusFresh = 15 * time.Minute
)

var (
	claudeUsageLineRE   = lazyre.New(`^Current (session|week(?: \(([^)]+)\))?):\s*([0-9.]+)% used(?:\s*·\s*resets (.+))?$`)
	claudeUsageCountsRE = lazyre.New(`(?: · )?Last [0-9]+[a-z]+ · [0-9][0-9,]* requests? · [0-9][0-9,]* sessions?`)
	claudeUsageDeniedRE = lazyre.New(`(?i)\b(401|403)\b|not (logged|signed) in|signed out|sign-in (has )?expired|unauthorized|forbidden|authentication (failed|required)|invalid (access )?token`)
	terminalEscapesRE   = lazyre.New(`\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b\[[0-9;?]*[A-Za-z]`)
)

// ParseClaudeStatusLimits reads a status-line wrapper drop with five_hour / seven_day
// {used_percentage, resets_at}. mod is when the file was written.
func ParseClaudeStatusLimits(data []byte, mod, now time.Time) (proto.UsageAccount, bool) {
	var in struct {
		RateLimits map[string]json.RawMessage `json:"rate_limits"`
	}
	if json.Unmarshal(data, &in) != nil {
		return proto.UsageAccount{}, false
	}
	var wins []proto.UsageWindow
	for _, def := range statusWindows {
		raw, ok := in.RateLimits[def.Key]
		if !ok {
			continue
		}
		var w struct {
			UsedPercentage *float64        `json:"used_percentage"`
			ResetsAt       json.RawMessage `json:"resets_at"`
		}
		if json.Unmarshal(raw, &w) != nil || w.UsedPercentage == nil {
			continue
		}
		win := proto.UsageWindow{Label: proto.WindowLabel(def.Minutes), WindowMinutes: def.Minutes, UsedPercent: ClampPercent(*w.UsedPercentage)}
		if t, ok := transcript.ParseResetsAt(w.ResetsAt); ok {
			win.ResetsAt = &t
		}
		wins = append(wins, win)
	}
	wins = LiveWindows(wins, now)
	if len(wins) == 0 {
		return proto.UsageAccount{}, false
	}
	return proto.UsageAccount{Provider: "claude", Name: "Claude", Windows: wins, SampledAt: mod.UTC()}, true
}

// ParseClaudeStatusAccount reads the persona_account object a local collector may write beside
// rate_limits. nil when absent or only empty/oversized values.
func ParseClaudeStatusAccount(data []byte) *proto.UsageAccountDetails {
	var in struct {
		Account *proto.UsageAccountDetails `json:"persona_account"`
	}
	if json.Unmarshal(data, &in) != nil || in.Account == nil {
		return nil
	}
	email, plan := strings.TrimSpace(in.Account.Email), strings.TrimSpace(in.Account.Plan)
	if len(email) > 254 {
		email = ""
	}
	if len(plan) > 64 {
		plan = ""
	}
	if email == "" && plan == "" {
		return nil
	}
	return &proto.UsageAccountDetails{Email: email, Plan: plan}
}

// ParseClaudeRateLimitEvent reads one stream-json rate_limit_event line.
func ParseClaudeRateLimitEvent(line []byte, now time.Time) (proto.UsageAccount, bool) {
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
	for _, def := range statusWindows {
		w, ok := ev.Info.Windows[def.Key]
		if !ok || w.Utilization == nil || math.IsNaN(*w.Utilization) || math.IsInf(*w.Utilization, 0) {
			continue
		}
		// Rounded to 1e-9 so 0.29 reads as 29, as a gateway's used_ratio is.
		used := ClampPercent(math.Round(*w.Utilization*100*1e9) / 1e9)
		win := proto.UsageWindow{Label: proto.WindowLabel(def.Minutes), WindowMinutes: def.Minutes, UsedPercent: used}
		if t, ok := transcript.ParseResetsAt(w.ResetsAt); ok {
			win.ResetsAt = &t
		}
		wins = append(wins, win)
	}
	wins = LiveWindows(wins, now)
	if len(wins) == 0 {
		return proto.UsageAccount{}, false
	}
	return proto.UsageAccount{Provider: "claude", Name: "Claude", Windows: wins, SampledAt: now.UTC()}, true
}

// claudeRateLimitWindow is one five_hour/seven_day window in a get_usage payload.
type claudeRateLimitWindow struct {
	Utilization *float64        `json:"utilization"`
	ResetsAt    json.RawMessage `json:"resets_at"`
}

// claudeRateLimitRow is one limits[] row.
type claudeRateLimitRow struct {
	Kind     string          `json:"kind"`
	Percent  *float64        `json:"percent"`
	ResetsAt json.RawMessage `json:"resets_at"`
	Scope    *struct {
		Model *struct {
			DisplayName string `json:"display_name"`
		} `json:"model"`
	} `json:"scope"`
}

// claudeRateLimitsPayload is the rate_limits object of get_usage / usage_report.
type claudeRateLimitsPayload struct {
	FiveHour       *claudeRateLimitWindow `json:"five_hour"`
	SevenDay       *claudeRateLimitWindow `json:"seven_day"`
	SevenDayOpus   *claudeRateLimitWindow `json:"seven_day_opus"`
	SevenDaySonnet *claudeRateLimitWindow `json:"seven_day_sonnet"`
	ModelScoped    []struct {
		DisplayName string          `json:"display_name"`
		Utilization *float64        `json:"utilization"`
		ResetsAt    json.RawMessage `json:"resets_at"`
	} `json:"model_scoped"`
	Limits []claudeRateLimitRow `json:"limits"`
}

// ParseClaudeGetUsage parses a get_usage control response. available is false when Claude Code
// reports rate_limits_available: false; ok is false for a malformed response.
func ParseClaudeGetUsage(data []byte, fallbackPlan string, now time.Time) (acct proto.UsageAccount, available, ok bool) {
	var resp struct {
		SubscriptionType    string                   `json:"subscription_type"`
		RateLimitsAvailable *bool                    `json:"rate_limits_available"`
		RateLimits          *claudeRateLimitsPayload `json:"rate_limits"`
	}
	if json.Unmarshal(data, &resp) != nil || resp.RateLimitsAvailable == nil {
		return proto.UsageAccount{}, false, false
	}
	if !*resp.RateLimitsAvailable {
		return proto.UsageAccount{}, false, true
	}
	plan := NormalizeClaudePlan(resp.SubscriptionType)
	if plan == "" {
		plan = NormalizeClaudePlan(fallbackPlan)
	}
	acct = proto.UsageAccount{
		Provider:  "claude",
		Name:      ClaudeAccountName(plan),
		Plan:      plan,
		SampledAt: now.UTC(),
	}
	if resp.RateLimits == nil {
		return acct, true, true
	}
	acct.Windows = ParseClaudeRateLimitsPayload(resp.RateLimits, now)
	return acct, true, true
}

// ParseClaudeRateLimitsPayload expands every supported Claude window shape, de-duplicating on
// (minutes, lower model) and dropping expired windows.
func ParseClaudeRateLimitsPayload(rl *claudeRateLimitsPayload, now time.Time) []proto.UsageWindow {
	if rl == nil {
		return nil
	}
	type slot struct {
		minutes int
		model   string
	}
	seen := map[slot]bool{}
	var wins []proto.UsageWindow
	add := func(minutes int, model string, pct *float64, rawResets json.RawMessage) {
		if pct == nil || minutes <= 0 {
			return
		}
		model = strings.TrimSpace(model)
		k := slot{minutes, strings.ToLower(model)}
		if seen[k] {
			return
		}
		seen[k] = true
		w := proto.UsageWindow{
			Label:         proto.WindowLabel(minutes),
			WindowMinutes: minutes,
			UsedPercent:   ClampPercent(*pct),
			Model:         model,
		}
		if t, ok := transcript.ParseResetsAt(rawResets); ok {
			w.ResetsAt = &t
		}
		wins = append(wins, w)
	}

	if rl.FiveHour != nil {
		add(5*60, "", rl.FiveHour.Utilization, rl.FiveHour.ResetsAt)
	}
	if rl.SevenDay != nil {
		add(7*24*60, "", rl.SevenDay.Utilization, rl.SevenDay.ResetsAt)
	}
	for _, ms := range rl.ModelScoped {
		if name := strings.TrimSpace(ms.DisplayName); name != "" {
			add(7*24*60, name, ms.Utilization, ms.ResetsAt)
		}
	}
	if rl.SevenDayOpus != nil {
		add(7*24*60, "Opus", rl.SevenDayOpus.Utilization, rl.SevenDayOpus.ResetsAt)
	}
	if rl.SevenDaySonnet != nil {
		add(7*24*60, "Sonnet", rl.SevenDaySonnet.Utilization, rl.SevenDaySonnet.ResetsAt)
	}
	for _, row := range rl.Limits {
		switch row.Kind {
		case "session":
			add(5*60, "", row.Percent, row.ResetsAt)
		case "weekly_all":
			add(7*24*60, "", row.Percent, row.ResetsAt)
		case "weekly_scoped":
			if row.Scope != nil && row.Scope.Model != nil {
				if name := strings.TrimSpace(row.Scope.Model.DisplayName); name != "" {
					add(7*24*60, name, row.Percent, row.ResetsAt)
				}
			}
		}
	}
	wins = LiveWindows(wins, now)
	sort.SliceStable(wins, func(i, j int) bool {
		if wins[i].WindowMinutes != wins[j].WindowMinutes {
			return wins[i].WindowMinutes < wins[j].WindowMinutes
		}
		return wins[i].Model < wins[j].Model
	})
	return wins
}

// ExtractClaudeUsageOutput strips interactive login-shell rc banners and exit lines outside the
// framing markers.
func ExtractClaudeUsageOutput(data []byte) []byte {
	if _, after, ok := bytes.Cut(data, []byte(ClaudeBeginMarker)); ok {
		data = after
	}
	if before, _, ok := bytes.Cut(data, []byte(ClaudeEndMarker)); ok {
		data = before
	}
	return bytes.TrimSpace(data)
}

// claudePrintItem is one JSON item of `claude -p /usage --output-format json`.
type claudePrintItem struct {
	Type          string          `json:"type"`
	IsError       bool            `json:"is_error"`
	Result        string          `json:"result"`
	TotalCostUSD  float64         `json:"total_cost_usd"`
	DurationAPIMS float64         `json:"duration_api_ms"`
	Message       json.RawMessage `json:"message"`
	UsageReport   *struct {
		Session *struct {
			TotalCostUSD       float64 `json:"total_cost_usd"`
			TotalAPIDurationMS float64 `json:"total_api_duration_ms"`
		} `json:"session"`
		RateLimits *claudeRateLimitsPayload `json:"rate_limits"`
	} `json:"usage_report"`
}

// ParseClaudePrintJSON finds a JSON array or one/more JSON objects, skipping banner lines.
func ParseClaudePrintJSON(trimmed []byte) (items []claudePrintItem, found bool) {
	for i := 0; i < len(trimmed); {
		line := bytes.TrimLeft(trimmed[i:], " \t\r")
		offset := len(trimmed) - len(line)
		if len(line) > 0 {
			switch line[0] {
			case '[':
				var arr []claudePrintItem
				dec := json.NewDecoder(bytes.NewReader(trimmed[offset:]))
				if dec.Decode(&arr) == nil && len(arr) > 0 {
					for _, it := range arr {
						if it.Type != "" || it.UsageReport != nil {
							return arr, true
						}
					}
				}
			case '{':
				var obj claudePrintItem
				dec := json.NewDecoder(bytes.NewReader(trimmed[offset:]))
				if dec.Decode(&obj) == nil && (obj.Type != "" || obj.UsageReport != nil) {
					items = append(items, obj)
					if step := int(dec.InputOffset()); step > 0 {
						i = offset + step
						continue
					}
				}
			}
		}
		nl := bytes.IndexByte(trimmed[i:], '\n')
		if nl < 0 {
			break
		}
		i += nl + 1
	}
	return items, len(items) > 0
}

// ParseClaudePrintUsage reads the /usage JSON output: structured rate_limits first, then result
// text, then plain stdout. modelTurn is true when the output shows a billed model turn, which
// disables the print fallback for that directory.
func ParseClaudePrintUsage(data []byte, now time.Time) (acct proto.UsageAccount, ok bool, modelTurn bool) {
	trimmed := ExtractClaudeUsageOutput(data)
	if len(trimmed) == 0 {
		return proto.UsageAccount{}, false, false
	}
	if items, found := ParseClaudePrintJSON(trimmed); found {
		var resultText string
		var isErr bool
		var structured []proto.UsageWindow
		for _, item := range items {
			if item.TotalCostUSD > 0 || item.DurationAPIMS > 0 {
				return proto.UsageAccount{}, false, true
			}
			if item.Type == "assistant" {
				msg := bytes.TrimSpace(item.Message)
				if len(msg) > 0 && !bytes.Equal(msg, []byte("null")) {
					return proto.UsageAccount{}, false, true
				}
			}
			if item.UsageReport != nil {
				if s := item.UsageReport.Session; s != nil && (s.TotalCostUSD > 0 || s.TotalAPIDurationMS > 0) {
					return proto.UsageAccount{}, false, true
				}
				if item.UsageReport.RateLimits != nil && len(structured) == 0 {
					structured = ParseClaudeRateLimitsPayload(item.UsageReport.RateLimits, now)
				}
			}
			if item.Type == "result" {
				isErr = item.IsError
				resultText = item.Result
			}
		}
		if isErr {
			return proto.UsageAccount{}, false, false
		}
		if len(structured) > 0 {
			return proto.UsageAccount{
				Provider:  "claude",
				Name:      "Claude",
				Windows:   structured,
				SampledAt: now.UTC(),
			}, true, false
		}
		if resultText != "" {
			a, ok := ParseClaudeUsageText(resultText, now)
			return a, ok, false
		}
		return proto.UsageAccount{}, false, false
	}
	a, ok := ParseClaudeUsageText(string(trimmed), now)
	return a, ok, false
}

// ParseClaudeUsageText parses human-readable /usage lines into a Claude UsageAccount.
func ParseClaudeUsageText(text string, now time.Time) (proto.UsageAccount, bool) {
	clean := strings.TrimSpace(terminalEscapesRE.ReplaceAllString(text, ""))
	if clean == "" {
		return proto.UsageAccount{}, false
	}
	lines := strings.Split(clean, "\n")
	for _, line := range lines {
		stripped := claudeUsageCountsRE.ReplaceAllString(line, "")
		if claudeUsageDeniedRE.MatchString(stripped) {
			return proto.UsageAccount{}, false
		}
	}

	type slot struct {
		minutes int
		model   string
	}
	seen := map[slot]bool{}
	var wins []proto.UsageWindow
	for _, line := range lines {
		m := claudeUsageLineRE.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		used, err := strconv.ParseFloat(m[3], 64)
		if err != nil {
			continue
		}
		minutes := 5 * 60
		span := 5 * time.Hour
		model := ""
		if m[1] != "session" {
			minutes = 7 * 24 * 60
			span = 7 * 24 * time.Hour
			scope := strings.TrimSpace(m[2])
			if cut, ok := strings.CutSuffix(strings.ToLower(scope), " only"); ok && cut != "" {
				scope = strings.TrimSpace(scope[:len(cut)])
			}
			if scope != "" && !strings.EqualFold(scope, "all models") {
				model = scope
			}
		}
		k := slot{minutes, strings.ToLower(model)}
		if seen[k] {
			continue
		}
		seen[k] = true
		w := proto.UsageWindow{
			Label:         proto.WindowLabel(minutes),
			WindowMinutes: minutes,
			UsedPercent:   ClampPercent(used),
			Model:         model,
		}
		if t, ok := ParseClaudeResetTime(m[4], now, span); ok {
			u := t.UTC()
			w.ResetsAt = &u
		}
		wins = append(wins, w)
	}
	wins = LiveWindows(wins, now)
	if len(wins) == 0 {
		return proto.UsageAccount{}, false
	}
	sort.SliceStable(wins, func(i, j int) bool {
		if wins[i].WindowMinutes != wins[j].WindowMinutes {
			return wins[i].WindowMinutes < wins[j].WindowMinutes
		}
		return wins[i].Model < wins[j].Model
	})
	return proto.UsageAccount{
		Provider:  "claude",
		Name:      "Claude",
		Windows:   wins,
		SampledAt: now.UTC(),
	}, true
}

// ParseClaudeResetTime parses /usage reset strings ("Nov 21 at 6:30pm (UTC)", "3pm (UTC)", RFC3339).
func ParseClaudeResetTime(s string, now time.Time, span time.Duration) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, true
	}
	loc := now.Location()
	if i := strings.LastIndex(s, "("); i >= 0 && strings.HasSuffix(s, ")") {
		if l, err := time.LoadLocation(strings.TrimSpace(s[i+1 : len(s)-1])); err == nil {
			loc = l
		}
		s = strings.TrimSpace(s[:i])
	}
	s = strings.ReplaceAll(strings.ReplaceAll(s, "AM", "am"), "PM", "pm")
	ref := now.In(loc)
	latest := ref.Add(span + ClaudeResetSlack)

	for _, layout := range []string{
		"Jan 2 at 3:04pm", "Jan 2 at 3pm", "Jan 2, 2006 at 3:04pm", "Jan 2, 2006 at 3pm",
		"Jan 2, 3:04pm", "Jan 2, 3pm", "Jan 2, 2006, 3:04pm", "Jan 2, 2006, 3pm",
	} {
		t, err := time.ParseInLocation(layout, s, loc)
		if err != nil {
			continue
		}
		if t.Year() != 0 {
			return t, true
		}
		var past time.Time
		for y := ref.Year() - 1; y <= ref.Year()+1; y++ {
			d := time.Date(y, t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, loc)
			if !d.Before(ref.Add(-24*time.Hour)) && !d.After(latest) {
				return d, true
			}
			if d.Before(ref) {
				past = d
			}
		}
		if !past.IsZero() {
			return past, true
		}
		return time.Time{}, false
	}
	for _, layout := range []string{"3:04pm", "3pm"} {
		c, err := time.ParseInLocation(layout, s, loc)
		if err != nil {
			continue
		}
		for d := 0; d <= 2; d++ {
			t := time.Date(ref.Year(), ref.Month(), ref.Day()+d, c.Hour(), c.Minute(), 0, 0, loc)
			if t.Hour() != c.Hour() || t.Minute() != c.Minute() {
				continue
			}
			if !t.Before(ref) {
				if !t.After(latest) {
					return t, true
				}
				break
			}
		}
		for d := 0; d >= -2; d-- {
			t := time.Date(ref.Year(), ref.Month(), ref.Day()+d, c.Hour(), c.Minute(), 0, 0, loc)
			if t.Hour() == c.Hour() && t.Minute() == c.Minute() && t.Before(ref) {
				return t, true
			}
		}
		return time.Time{}, false
	}
	return time.Time{}, false
}
