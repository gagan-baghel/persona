package decisionformat

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// TestSplitDecisionTextBoundaries covers sentence, clause, word, URL, version, and number boundaries.
func TestSplitDecisionTextBoundaries(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		maxRunes int
		wantHead string
		wantRest string
	}{
		{
			name:     "short text unchanged",
			input:    "Enable Region-B daily schedule?",
			maxRunes: 120,
			wantHead: "Enable Region-B daily schedule?",
			wantRest: "",
		},
		{
			name:     "paragraph break split",
			input:    "Enable Region-B daily schedule?\n\nStage-1 backfill passed: 1,516 rows verified on build 1.0.0.29 with zero duplicates across service-alpha and service-beta.",
			maxRunes: 120,
			wantHead: "Enable Region-B daily schedule?",
			wantRest: "Stage-1 backfill passed: 1,516 rows verified on build 1.0.0.29 with zero duplicates across service-alpha and service-beta.",
		},
		{
			name:     "does not break inside version, thousands, or time",
			input:    "Build 1.0.0.29 verified 1,516 rows at 13:17. Next step is enabling cluster-b scheduled runs and auditing service-alpha metrics across every shard.",
			maxRunes: 120,
			wantHead: "Build 1.0.0.29 verified 1,516 rows at 13:17.",
			wantRest: "Next step is enabling cluster-b scheduled runs and auditing service-alpha metrics across every shard.",
		},
		{
			name:     "does not cut mid-word on English run-on",
			input:    "Approve enabling the Region-B automated daily schedule and submitting the 365-day read-only access request for service-alpha-controller now",
			maxRunes: 120,
			wantHead: "Approve enabling the Region-B automated daily schedule and submitting the 365-day read-only access request for…",
			wantRest: "Approve enabling the Region-B automated daily schedule and submitting the 365-day read-only access request for service-alpha-controller now",
		},
		{
			name:     "does not cut inside URL token",
			input:    "Confirm final approval and inspect the full diff at https://code.example.com/team/service-alpha/-/merge_requests/102 before rollout",
			maxRunes: 80,
			wantHead: "Confirm final approval and inspect the full diff at…",
			wantRest: "Confirm final approval and inspect the full diff at https://code.example.com/team/service-alpha/-/merge_requests/102 before rollout",
		},
		{
			name:     "CJK sentence boundary split",
			input:    "阶段一补跑已全部通过。具体明细：构建 1.0.0.29 在 cluster-b 回读 1,516/1,516 行零重复，零 tmp_* 残留，现待拍板是否开启每日定时日跑并提交只读权限申请。",
			maxRunes: 60,
			wantHead: "阶段一补跑已全部通过。",
			wantRest: "具体明细：构建 1.0.0.29 在 cluster-b 回读 1,516/1,516 行零重复，零 tmp_* 残留，现待拍板是否开启每日定时日跑并提交只读权限申请。",
		},
		{
			name:     "CJK directly before URL does not slice URL",
			input:    "看https://example.invalid/team/service-alpha/merge_requests/102确认是否发布",
			maxRunes: 20,
			wantHead: "看…",
			wantRest: "看https://example.invalid/team/service-alpha/merge_requests/102确认是否发布",
		},
		{
			name:     "CJK plus open paren before URL does not slice URL",
			input:    "看(https://example.invalid/team/service-alpha/merge_requests/102)确认是否发布",
			maxRunes: 20,
			wantHead: "看…",
			wantRest: "看(https://example.invalid/team/service-alpha/merge_requests/102)确认是否发布",
		},
		{
			name:     "URL directly before CJK keeps whole URL intact when it fits",
			input:    "请确认https://example.invalid/mr/102然后继续合并到主分支并通知团队",
			maxRunes: 34,
			wantHead: "请确认https://example.invalid/mr/102…",
			wantRest: "请确认https://example.invalid/mr/102然后继续合并到主分支并通知团队",
		},
		{
			name:     "URL directly before CJK cuts before URL when URL exceeds budget",
			input:    "请确认https://example.invalid/mr/102然后继续合并到主分支并通知团队",
			maxRunes: 25,
			wantHead: "请确认…",
			wantRest: "请确认https://example.invalid/mr/102然后继续合并到主分支并通知团队",
		},
		{
			name:     "numbered list markers are not treated as sentence endings",
			input:    "Pending items: 1. Alpha rollout 2. Beta checks 7. Gamma signoff before region-b deploy",
			maxRunes: 52,
			wantHead: "Pending items: 1. Alpha rollout 2. Beta checks…",
			wantRest: "Pending items: 1. Alpha rollout 2. Beta checks 7. Gamma signoff before region-b deploy",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			head, rest := Split(tc.input, tc.maxRunes)
			if utf8.RuneCountInString(head) > tc.maxRunes {
				t.Errorf("head len=%d exceeds maxRunes=%d (%q)", utf8.RuneCountInString(head), tc.maxRunes, head)
			}
			if head != tc.wantHead {
				t.Errorf("head = %q, want %q", head, tc.wantHead)
			}
			if rest != tc.wantRest {
				t.Errorf("rest = %q, want %q", rest, tc.wantRest)
			}
			assertNoMidWordCut(t, tc.name, head, tc.input)
		})
	}

	t.Run("numbered list never leaves dangling marker without ellipsis", func(t *testing.T) {
		input := "Review checklist: 1. Alpha 2. Beta 3. Gamma 4. Delta 5. Epsilon 6. Zeta 7. Eta rollout gate"
		head, _ := Split(input, 75)
		if strings.HasSuffix(head, "7.") {
			t.Fatalf("numbered list marker treated as sentence end: %q", head)
		}
		assertNoMidWordCut(t, "numbered list", head, input)
	})

	t.Run("AppendDetail preserves paragraphs when capped", func(t *testing.T) {
		p1 := "First verification paragraph: build 1.0.0.29 passed all checks on cluster-b."
		p2 := strings.Repeat("Detailed verification metrics and checklist line. ", 60)
		got := AppendDetail(p1, p2)
		if utf8.RuneCountInString(got) > EvidenceMaxRunes {
			t.Errorf("capped detail runes = %d, want <= %d", utf8.RuneCountInString(got), EvidenceMaxRunes)
		}
		if !strings.HasPrefix(got, p1+"\n\n") {
			t.Errorf("expected paragraph break preserved after first paragraph, got prefix %q", string([]rune(got)[:min(120, len([]rune(got)))]))
		}
		assertNoMidWordCut(t, "capped detail", got, p1+"\n\n"+p2)
	})
}

// assertNoMidWordCut fails when a line of text ends a Latin token at "…" that is not a whole token of source: a word,
// a version or a number cut in the middle. (The root package's copy also strips Lark card tags: Split's text has none.)
func assertNoMidWordCut(t *testing.T, label, text, source string) {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		idx := strings.Index(line, "…")
		if idx <= 0 {
			continue
		}
		runes := []rune(line[:idx])
		start := len(runes)
		for start > 0 && IsTokenRune(runes[start-1]) {
			start--
		}
		if tok := string(runes[start:]); start < len(runes) && !containsWholeToken(source, tok) {
			t.Errorf("%s appears mid-word truncated at %q in line %q", label, tok+"…", line)
		}
	}
}

// containsWholeToken says whether tok is in source, case aside, with no token rune right before or after it.
func containsWholeToken(source, tok string) bool {
	sr, tr := []rune(source), []rune(tok)
	for i := 0; i+len(tr) <= len(sr); i++ {
		match := true
		for j := range tr {
			if unicode.ToLower(sr[i+j]) != unicode.ToLower(tr[j]) {
				match = false
				break
			}
		}
		if match && (i == 0 || !IsTokenRune(sr[i-1])) && (i+len(tr) == len(sr) || !IsTokenRune(sr[i+len(tr)])) {
			return true
		}
	}
	return tok == ""
}

// An owner's reply names an option only exactly: a letter in displayed order or a whole label, whitespace and
// punctuation aside; prose, partial labels, other case and anything ambiguous name none.
func TestMatchOption(t *testing.T) {
	options := []string{"Small rollout", "Full rollout"}
	for _, tc := range []struct {
		name, text string
		want       int
	}{
		{"first letter", "A", 0},
		{"second letter", "B", 1},
		{"lowercase letter", "b", 1},
		{"letter punctuation", "「 B!」", 1},
		{"full label", "Full rollout", 1},
		{"label spacing", " Full \trollout! ", 1},
		{"label punctuation", "Full-rollout", 1},
		{"incomplete label", "Full", -1},
		{"label case is exact", "full rollout", -1},
		{"prose", "I choose B", -1},
		{"two letters", "A/B", -1},
		{"negation", "Not B, A", -1},
		{"out of range", "C", -1},
		{"number", "2", -1},
		{"empty", " \t\n", -1},
		{"punctuation only", "!?...", -1},
	} {
		if got := MatchOption(tc.text, options, true); got != tc.want {
			t.Errorf("%s: MatchOption(%q) = %d, want %d", tc.name, tc.text, got, tc.want)
		}
	}
	if got := MatchOption("D.", append(options, "Wait", "Cancel"), true); got != 3 {
		t.Errorf("the fourth letter chose %d", got)
	}
	if got := MatchOption("B", options, false); got != -1 {
		t.Errorf("a letter chose %d where letters are not allowed", got)
	}
	if got := MatchOption("Ship now", []string{"Ship now", "Ship-now"}, true); got != -1 {
		t.Errorf("two labels alike chose %d", got)
	}
	if got := MatchOption("A", []string{"B", "A"}, true); got != -1 {
		t.Errorf("a letter and a label naming different options chose %d", got)
	}
}

// TestCleanRestoresEscapedNewlinesOutsideCode covers the literal \n and \r\n a double-escaped JSON argument leaves
// in decision text: outside Markdown code they become real line breaks, inside a fence or an
// inline code span they stay code, and a Windows path is never split at a backslash.
func TestCleanRestoresEscapedNewlinesOutsideCode(t *testing.T) {
	for _, tc := range []struct {
		name, in, want string
	}{
		{"literal newline", `Steps:\n1. Check\n2. Ship`, "Steps:\n1. Check\n2. Ship"},
		{"literal crlf", `line one\r\nline two`, "line one\nline two"},
		{"heading and list", `Summary\n## Results\n- alpha\n- beta`, "Summary\n## Results\n- alpha\n- beta"},
		{"Chinese prose", `结论如下\n新情况：canary 已连续两小时全绿`, "结论如下\n新情况：canary 已连续两小时全绿"},
		{"inline code", "Use `\\n` literally", "Use `\\n` literally"},
		{"longer inline code", "Use ``a\\nb`` here", "Use ``a\\nb`` here"},
		{"fenced block", "Before\n```go\nfmt.Println(\"a\\nb\")\n```\nAfter", "Before\n```go\nfmt.Println(\"a\\nb\")\n```\nAfter"},
		{"tilde fence", "~~~\nx\\ny\n~~~", "~~~\nx\\ny\n~~~"},
		{"fence opened by a restored newline", "Before\\n```\nx\ny\n```", "Before\n```\nx\ny\n```"},
		{"double escaped paragraph break", `Line 1\n\nLine 2`, "Line 1\n\nLine 2"},
		{"space-free word lines", `alpha\nbeta\ngamma`, "alpha\nbeta\ngamma"},
		{"space-free CJK lines", `甲\n乙\n丙`, "甲\n乙\n丙"},
		{"space-free URL and text lines", `Read:\nhttps://x/a\nNext`, "Read:\nhttps://x/a\nNext"},
		{"windows drive path", `Open C:\new\test now`, `Open C:\new\test now`},
		{"windows drive path with a next segment", `Open C:\new\next now`, `Open C:\new\next now`},
		{"relative path after a separator", `Open foo\bar\new now`, `Open foo\bar\new now`},
		{"windows relative path", `Open foo\new\bar now`, `Open foo\new\bar now`},
		{"windows path beside real escapes", `Note:\n- C:\new\test\n- done`, "Note:\n- C:\\new\\test\n- done"},
		{"escaped backslash", `a \\n b`, `a \\n b`},
		{"sentence continues after escape", `Done.\nNext step`, "Done.\nNext step"},
		{"escape before a drive path", `Done.\nC:\notes`, "Done.\nC:\\notes"},
		{"escape before a drive path with slashes", `Done.\nC:/notes`, "Done.\nC:/notes"},
		{"escape before a URL", `Read:\nhttps://example.com/a`, "Read:\nhttps://example.com/a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Clean(tc.in); got != tc.want {
				t.Errorf("Clean(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
