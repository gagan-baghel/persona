package turnrecovery

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const (
	desyncText  = "agent executor error: expected pending tool step at index 7, got status CORTEX_STEP_STATUS_CANCELED"
	doneText    = "agent executor error: expected pending tool step at index 5, got status CORTEX_STEP_STATUS_DONE"
	plannerText = "agent executor error: expected tool step at index 6, got CORTEX_STEP_TYPE_PLANNER_RESPONSE"
	bareText    = "INVALID_ARGUMENT (code 400): Request contains an invalid argument."
)

func TestDesyncWords(t *testing.T) {
	withTools := desyncText + " (not run: mcp_github_search, run_command)"
	for _, text := range []string{desyncText, withTools, strings.Replace(desyncText, "CANCELED", "CANCELLED", 1), doneText, plannerText} {
		if !DesyncWords(text) {
			t.Errorf("%q: not read as a runtime step desync", text)
		}
	}
	// Words that only look like a desync are never read as one.
	for _, text := range []string{
		"agent executor error: expected pending model step at index 4, got status CORTEX_STEP_STATUS_DONE",
		"agent executor error: expected tool step at index N, got CORTEX_STEP_TYPE_PLANNER_RESPONSE",
		"agent executor error: expected pending tool step at index 4, got status cortex_step_status_done",
		"expected pending tool step at index 4, got status CORTEX_STEP_STATUS_DONE",
		"Request was canceled by the user",
	} {
		if DesyncWords(text) || DesyncCollision(text) {
			t.Errorf("%q: read as a runtime step desync", text)
		}
	}
	if got := DesyncTools(withTools); strings.Join(got, "|") != "mcp_github_search|run_command" {
		t.Fatalf("DesyncTools = %v", got)
	}
	if DesyncCollision(desyncText) || DesyncCollision(withTools) || !DesyncCollision(doneText) || !DesyncCollision(plannerText) ||
		DesyncCollision("Request was canceled") {
		t.Fatal("DesyncCollision does not tell the cancelled variant from a collision")
	}
	for _, text := range []string{desyncText, desyncText + " (not run: a b)", desyncText + " (not run: {\"q\":1})",
		doneText + " (not run: run_command)", plannerText + " (not run: run_command)"} {
		if got := DesyncTools(text); got != nil {
			t.Fatalf("DesyncTools(%q) = %v, want none", text, got)
		}
	}
}

// The service's bare 400, as the Antigravity runtime words it (sanitized from real turns), and nothing that names more.
func TestInvalidArgumentWords(t *testing.T) {
	for _, text := range []string{bareText, " " + bareText + "\n", "Request contains an invalid argument.",
		strings.TrimSuffix(bareText, "."), bareText + " (not run: run_command, call_mcp_tool)"} {
		if !InvalidArgumentWords(text) {
			t.Errorf("%q: not read as the bare 400", text)
		}
	}
	for _, text := range []string{
		"",
		bareText + " (INVALID_MEDIA)",
		bareText + " The input token count exceeds the maximum number of tokens allowed.",
		"INVALID_ARGUMENT (code 400): Unable to process input image.",
		"INVALID_ARGUMENT (code 400): Request contains an invalid argument: context window exceeded.",
		"FAILED_PRECONDITION (code 400): Request contains an invalid argument.",
		"INVALID_ARGUMENT (code 403): Request contains an invalid argument.",
		"API Error: 400 Request contains an invalid argument.",
		bareText + " (not run: a b)",
		bareText + " (not run: 1, 2, 3, 4, 5, 6, 7, 8, 9)",
		desyncText,
	} {
		if InvalidArgumentWords(text) {
			t.Errorf("%q: read as the bare 400", text)
		}
	}
}

func TestInvalidArgumentTools(t *testing.T) {
	if got := InvalidArgumentTools(bareText + " (not run: run_command, mcp_github_search)"); strings.Join(got, "|") != "run_command|mcp_github_search" {
		t.Fatalf("InvalidArgumentTools = %v", got)
	}
	if got := InvalidArgumentTools(bareText); got != nil {
		t.Fatalf("InvalidArgumentTools without tools = %v", got)
	}
	if got := InvalidArgumentTools(desyncText + " (not run: run_command)"); got != nil {
		t.Fatalf("InvalidArgumentTools of a desync = %v", got)
	}
}

// One failed turn gets at most one continue on the same model and one on another, and only under autonomous.
func TestInvalidArgumentContinueIsBoundedAndAutonomousOnly(t *testing.T) {
	for _, tc := range []struct {
		autonomous, other bool
		sent              int
		goOn, otherModel  bool
	}{
		{false, true, 0, false, false}, // default/guided: never by itself
		{false, true, 1, false, false},
		{true, true, 0, true, false},
		{true, false, 0, true, false},
		{true, true, 1, true, true},
		{true, false, 1, false, false}, // fixed model or no healthy alternative: stop after 1
		{true, true, 2, false, false},  // hard 1+1 bound
		{true, true, 7, false, false},
		{true, true, -1, true, false},
	} {
		if goOn, other := InvalidArgumentContinue(tc.autonomous, tc.sent, tc.other); goOn != tc.goOn || other != tc.otherModel {
			t.Errorf("autonomous=%v sent=%d other=%v: %v %v, want %v %v", tc.autonomous, tc.sent, tc.other, goOn, other, tc.goOn, tc.otherModel)
		}
	}
	if MaxInvalidArgumentContinues != 2 {
		t.Fatalf("MaxInvalidArgumentContinues = %d", MaxInvalidArgumentContinues)
	}
}

func TestPickOtherModelPicksHealthyDifferentModel(t *testing.T) {
	rows := []proto.AgentModel{
		{ID: "gemini-pro-high", Aliases: []string{"gemini-pro"}},
		{ID: "gemini-flash", Default: true},
		{ID: "claude-sonnet", Resolved: "claude-sonnet-4"},
		{ID: "typed-in", Custom: true},
	}
	none := func(string) bool { return false }
	for _, tc := range []struct {
		current string
		cooling []string
		want    string
	}{
		{"gemini-pro-high", nil, "gemini-flash"}, // launcher's default first
		{"GEMINI-PRO", nil, "gemini-flash"},      // alias counts as the same model
		{"gemini-pro-high[1m]", nil, "gemini-flash"},
		{"gemini-flash", nil, "gemini-pro-high"},
		{"", nil, "gemini-pro-high"}, // empty current runs launcher default
		{"gemini-pro-high", []string{"gemini-flash"}, "claude-sonnet"},
		{"claude-sonnet-4", []string{"gemini-flash", "gemini-pro-high"}, ""}, // resolved match + never custom
		{"gemini-pro-high", []string{"gemini-flash", "claude-sonnet"}, ""},   // never a custom typed-in row
	} {
		unusable := none
		if tc.cooling != nil {
			unusable = func(id string) bool { return strings.Contains(strings.Join(tc.cooling, " "), id) }
		}
		if got := PickOtherModel(tc.current, rows, unusable); got != tc.want {
			t.Errorf("current %q cooling %v: %q, want %q", tc.current, tc.cooling, got, tc.want)
		}
	}
	if got := PickOtherModel("gemini-flash", rows[1:2], nil); got != "" {
		t.Fatalf("a launcher with one model: %q", got)
	}
	if got := PickOtherModel("gemini-flash", nil, nil); got != "" {
		t.Fatalf("no rows: %q", got)
	}
}

func TestCarriesTransientCountAndCarryCounts(t *testing.T) {
	if !CarriesTransientCount(true, false, bareText) || CarriesTransientCount(true, false, "API Error: 503 Service Unavailable") {
		t.Fatal("bare 400 must carry retries only from another bare 400")
	}
	if !CarriesTransientCount(false, true, desyncText) || CarriesTransientCount(false, true, bareText) {
		t.Fatal("desync must carry retries only from another desync")
	}
	cur := proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitTransient}
	prevBare := proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitTransient, Wait: bareText}
	prev503 := proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitTransient, Wait: "API Error: 503"}
	if r, _, _, _ := CarryCounts(cur, prevBare, false, true, false, false, "agy", "", 1, 0, 0); r != 1 {
		t.Fatalf("bare 400 after bare 400 retries = %d, want 1", r)
	}
	if r, _, _, _ := CarryCounts(cur, prev503, false, true, false, false, "agy", "", 2, 0, 0); r != 0 {
		t.Fatalf("bare 400 after 503 retries = %d, want 0", r)
	}

	// Stored Work.Wait is clipped at 200 runes with a trailing "…" (textfmt.Clip); bare-400 retry carry must survive
	// every legal clip boundary inside "(not run: ...)" while keeping InvalidArgumentWords strict and rejecting
	// cause-bearing 400s clipped with "…".
	prefix := bareText + " (not run: "
	lead := prefix + strings.Repeat("a", 60) + ", "
	rem := 200 - len([]rune(lead))
	rawMidTool := prefix + strings.Repeat("a", 40) + ", " + strings.Repeat("b", 40) + ", " + strings.Repeat("c", 50) + ")"
	clippedMidTool := textfmt.Clip(textfmt.OneLine(rawMidTool), 200)
	if !strings.HasSuffix(clippedMidTool, "c…") {
		t.Fatalf("mid-tool clip fixture = %q", clippedMidTool)
	}
	rawBeforeClose := lead + strings.Repeat("b", rem) + ")"
	clippedBeforeClose := textfmt.Clip(textfmt.OneLine(rawBeforeClose), 200)
	if !strings.HasSuffix(clippedBeforeClose, "b…") {
		t.Fatalf("before-close clip fixture = %q", clippedBeforeClose)
	}
	rawAfterComma := lead + strings.Repeat("b", rem-1) + ", " + strings.Repeat("c", 20) + ")"
	clippedAfterComma := textfmt.Clip(textfmt.OneLine(rawAfterComma), 200)
	if !strings.HasSuffix(clippedAfterComma, ",…") {
		t.Fatalf("after-comma clip fixture = %q", clippedAfterComma)
	}
	rawAfterSpace := lead + strings.Repeat("b", rem-2) + ", " + strings.Repeat("c", 20) + ")"
	clippedAfterSpace := textfmt.Clip(textfmt.OneLine(rawAfterSpace), 200)
	if !strings.HasSuffix(clippedAfterSpace, ", …") {
		t.Fatalf("after-space clip fixture = %q", clippedAfterSpace)
	}
	clippedOver8 := textfmt.Clip(prefix+"tool_01_alpha_beta, tool_02_alpha_beta, tool_03_alpha_beta, tool_04_alpha_beta, tool_05_alpha_beta, tool_06_alpha_beta, tool_07_alpha_beta, tool_08_alpha_beta, tool_09_alpha_beta, tool_10_alpha_beta)", 200)
	clippedOver8ShortNames := prefix + "t1, t2, t3, t4, t5, t6, t7, t8, t9, t10…"
	clippedNoCodeNoDot := "Request contains an invalid argument (not run: " + strings.Repeat("tool_name_a, ", 12) + "tool_part…"
	for _, clipped := range []string{
		clippedMidTool,
		clippedBeforeClose,
		clippedAfterComma,
		clippedAfterSpace,
		clippedOver8,
		clippedOver8ShortNames,
		clippedNoCodeNoDot,
		" " + clippedMidTool + "\n",
	} {
		if InvalidArgumentWords(clipped) {
			t.Errorf("InvalidArgumentWords(%q) = true, want false for clipped wait", clipped)
		}
		if !InvalidArgumentWaitWords(clipped) {
			t.Errorf("InvalidArgumentWaitWords(%q) = false, want true", clipped)
		}
		if !CarriesTransientCount(true, false, clipped) {
			t.Errorf("CarriesTransientCount(true, false, %q) = false, want true", clipped)
		}
		prevClipped := proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitTransient, Wait: clipped}
		if r, _, _, _ := CarryCounts(cur, prevClipped, false, true, false, false, "agy", "", 1, 0, 0); r != 1 {
			t.Errorf("CarryCounts with clipped wait %q = %d, want 1", clipped, r)
		}
	}
	for _, rejected := range []string{
		"",
		"Request contains an invalid argument: context too long…",
		"Request contains an invalid argument. image too large…",
		bareText + " The input token count exceeds the maximum…",
		bareText + " (INVALID_MEDIA)…",
		"INVALID_ARGUMENT (code 400): Request contains an invalid argument…",
		prefix + "…",
		prefix + ", …",
		prefix + "a b…",
		prefix + "run_command)…",
		prefix + "run_command) extra reason…",
		prefix + "run_command",
		prefix + strings.Repeat("a", 81) + "…",
		"FAILED_PRECONDITION (code 400): Request contains an invalid argument. (not run: run_command…",
		"API Error: 503 Service Unavailable",
		desyncText + " (not run: run_command…",
	} {
		if InvalidArgumentWaitWords(rejected) {
			t.Errorf("InvalidArgumentWaitWords(%q) = true, want false", rejected)
		}
		if CarriesTransientCount(true, false, rejected) {
			t.Errorf("CarriesTransientCount(true, false, %q) = true, want false", rejected)
		}
	}
}

func TestLimitClockAndWakeAfter(t *testing.T) {
	at := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		reset time.Time
		want  string
	}{
		{at.Add(3 * time.Hour), "13:00"},
		{at.Add(-time.Minute), "09:59"},
		{at.Add(3 * 24 * time.Hour), "03-07 10:00"},
		{at.Add(20 * time.Hour), "03-05 06:00"},
	} {
		if got := LimitClock(tc.reset, at, time.UTC); got != tc.want {
			t.Errorf("LimitClock(%v) = %q, want %q", tc.reset, got, tc.want)
		}
	}
	if got := LimitClock(at.Add(3*time.Hour), at, time.FixedZone("UTC+8", 8*3600)); got != "21:00" {
		t.Errorf("in the user's time zone: %q", got)
	}
	if !strings.Contains(LimitLine(i18n.En, at.Add(time.Hour), true, at, time.UTC), "11:00") {
		t.Fatal("LimitLine missing formatted time")
	}
	if WakeAfter(5, 0) != 5*time.Minute || WakeAfter(5, 2) != 20*time.Minute || WakeAfter(5, 5) != time.Hour ||
		WakeAfter(0, 0) != 10*time.Minute || WakeAfter(120, 3) != 2*time.Hour {
		t.Fatal("WakeAfter")
	}
	if !CleanWorkerProcessExit(proto.Session{TurnError: "agy acp exited (0)"}) ||
		CleanWorkerProcessExit(proto.Session{TurnError: "agy acp exited (0)", TurnErrorKind: proto.TurnErrorTransient}) {
		t.Fatal("CleanWorkerProcessExit")
	}
}

func TestWakeAfterOverflowAndNegativeWakes(t *testing.T) {
	for _, tc := range []struct {
		checkMinutes int
		wakes        int
		want         time.Duration
	}{
		{5, -1, 5 * time.Minute},
		{0, -10, 10 * time.Minute},
		{10, 24, time.Hour},
		{10, 63, time.Hour},
		{10, 1024, time.Hour},
		{240, 20, 4 * time.Hour},
		{240, 64, 4 * time.Hour},
		{120, 1, 2 * time.Hour},
		{45, 1, time.Hour},
	} {
		if got := WakeAfter(tc.checkMinutes, tc.wakes); got != tc.want {
			t.Errorf("WakeAfter(%d, %d) = %v, want %v", tc.checkMinutes, tc.wakes, got, tc.want)
		}
	}
}
