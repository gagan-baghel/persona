package textfmt

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestClipHandoffSummaryBytesPrioritizesXMLSummaryOverLargeUserRequests(t *testing.T) {
	var reqs strings.Builder
	reqs.WriteString("# Resuming from a compaction\n\n")
	reqs.WriteString("You are continuing work on the task described above.\n\n")
	reqs.WriteString("# User Requests\n")
	reqs.WriteString("The following were user requests from the truncated conversation in chronological order:\n")
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&reqs, "%d. Request %d %s\n", i, i, strings.Repeat("context payload ", 55))
	}
	// ~9.5 KB of leading user requests before the real summary.
	if reqs.Len() < 8500 {
		t.Fatalf("test fixture user requests too small: %d bytes", reqs.Len())
	}

	summaryBlock := "<summary>\n## Decisions\n" +
		strings.Repeat("- Keep the existing wire format compatible across upgrades.\n", 55) +
		"\n## Active Tasks\n- Task A is verifying migration step 2.\n\n" +
		"## Constraints\n- Never modify production state without approval.\n\n" +
		"## Next Steps\n- Finish regression tests and open the pull request.\n</summary>"

	full := reqs.String() + "\n" + summaryBlock + "\n\n# Conversation Logs\n- /tmp/example/transcript.jsonl\n"
	if len(full) <= 12000 {
		t.Fatalf("test fixture must exceed 12000 bytes, got %d", len(full))
	}
	got := ClipHandoffSummaryBytes(full, 12000)

	if len(got) > 12000 || !utf8.ValidString(got) {
		t.Fatalf("invalid output: bytes=%d valid=%v", len(got), utf8.ValidString(got))
	}
	if !strings.HasPrefix(got, summaryBlock) {
		t.Fatalf("expected core <summary> block intact at the start, got prefix %q", got[:min(120, len(got))])
	}
	for _, want := range []string{"## Decisions", "## Active Tasks", "## Constraints", "## Next Steps", "Finish regression tests"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing critical summary section %q in output", want)
		}
	}
	if !strings.Contains(got, "# User Requests\n") || !strings.Contains(got, "10. Request 10") {
		t.Fatalf("expected remaining budget to retain recent user requests, got tail %q", got[max(0, len(got)-200):])
	}
	if strings.Contains(got, "# Conversation Logs") {
		t.Fatalf("trailing conversation logs should be dropped before core summary")
	}
}

func TestClipHandoffSummaryBytesPreviousSessionSummaryWithoutXMLTags(t *testing.T) {
	var b strings.Builder
	b.WriteString("# User Requests\n")
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&b, "%d. %s\n", i, strings.Repeat("verbose user request ", 45))
	}
	core := "# Previous Session Summary:\n## Decisions\n" +
		strings.Repeat("- Selected approach B for retry backoff under high load.\n", 55) +
		"\n## Open Todos\n- Validate edge cases on reconnect."

	full := b.String() + "\n" + core + "\n\n# Artifacts\n- notes.md\n\n# Conversation Logs\n- log.jsonl\n"
	if len(full) <= 12000 {
		t.Fatalf("test fixture must exceed 12000 bytes, got %d", len(full))
	}
	got := ClipHandoffSummaryBytes(full, 12000)

	if len(got) > 12000 || !utf8.ValidString(got) {
		t.Fatalf("invalid output: bytes=%d valid=%v", len(got), utf8.ValidString(got))
	}
	if !strings.HasPrefix(got, core) {
		t.Fatalf("expected # Previous Session Summary section first and intact, got %q", got[:min(120, len(got))])
	}
	if strings.Contains(got, "# Artifacts") || strings.Contains(got, "# Conversation Logs") {
		t.Fatalf("expected trailing metadata sections to be excluded from core summary")
	}
}

func TestClipHandoffSummaryBytesKeepsHeadingImmediatelyBeforeXMLSummary(t *testing.T) {
	req := "# User Requests\n1. " + strings.Repeat("alpha ", 1600) + "\n\n"
	core := "# Previous Session Summary:\n<summary>\nKey decision: keep heading.\n</summary>"
	full := req + core + "\n\n# Conversation Logs\n- log.jsonl"

	got := ClipHandoffSummaryBytes(full, 400)
	if len(got) > 400 || !utf8.ValidString(got) {
		t.Fatalf("invalid output: bytes=%d valid=%v", len(got), utf8.ValidString(got))
	}
	if !strings.HasPrefix(got, core) {
		t.Fatalf("expected heading + <summary> intact at start, got %q", got)
	}
}

func TestClipHandoffSummaryBytesClipsOversizedSummaryUTF8Safely(t *testing.T) {
	req := "# User Requests\n1. " + strings.Repeat("request ", 400) + "\n\n"
	oversized := "<summary>\n" + strings.Repeat("界😀", 2200) + "\n</summary>" // > 15,000 UTF-8 bytes
	full := req + oversized

	got := ClipHandoffSummaryBytes(full, 12000)
	if len(got) == 0 || len(got) > 12000 || !utf8.ValidString(got) {
		t.Fatalf("invalid clipped summary: bytes=%d valid=%v", len(got), utf8.ValidString(got))
	}
	if !strings.HasPrefix(got, "<summary>\n界") {
		t.Fatalf("expected oversized <summary> to start output, got prefix %q", got[:min(40, len(got))])
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("expected trailing ellipsis on clipped oversized summary")
	}
	if strings.Contains(got, "# User Requests") {
		t.Fatalf("oversized <summary> should not spend budget on # User Requests")
	}
}

func TestClipHandoffSummaryBytesSkipsUserRequestsWhenRemainingBudgetTooSmall(t *testing.T) {
	req := "# User Requests\n1. " + strings.Repeat("old request ", 400) + "\n\n"
	core := "<summary>\n" + strings.Repeat("a", 250) + "\n</summary>"
	full := req + core

	// Remaining budget after core (~271 bytes) is < minHandoffUserRequestsBudget.
	got := ClipHandoffSummaryBytes(full, len(core)+40)
	if got != core {
		t.Fatalf("expected clean core without tiny user-request fragment, got len=%d (%q)", len(got), got)
	}
}

func TestClipHandoffSummaryBytesClipsSingleLargeNewestUserRequest(t *testing.T) {
	req := "# User Requests\n1. First short request\n2. " + strings.Repeat("界", 1500) + "\n\n"
	core := "<summary>\nCore summary stays intact.\n</summary>"
	full := req + core

	got := ClipHandoffSummaryBytes(full, 300)
	if len(got) > 300 || !utf8.ValidString(got) {
		t.Fatalf("invalid output: bytes=%d valid=%v", len(got), utf8.ValidString(got))
	}
	if !strings.HasPrefix(got, core+"\n\n# User Requests\n2. ") {
		t.Fatalf("expected core followed by clipped newest request, got %q", got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("expected clipped newest request to end with ellipsis, got %q", got)
	}
}

func TestClipHandoffSummaryBytesPlainSummaryUnchangedBehavior(t *testing.T) {
	short := "  Plain short summary without tags.  "
	if got := ClipHandoffSummaryBytes(short, 12000); got != "Plain short summary without tags." {
		t.Fatalf("short summary = %q", got)
	}

	big := strings.Repeat("界", 5000) // 15,000 bytes
	got := ClipHandoffSummaryBytes(big, 12000)
	if len(got) == 0 || len(got) > 12000 || !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
		t.Fatalf("plain big summary not clipped safely: bytes=%d valid=%v", len(got), utf8.ValidString(got))
	}
	if want := ClipBytes(big, 12000); got != want {
		t.Fatalf("plain summary clipping diverged from ClipBytes: len=%d vs %d", len(got), len(want))
	}
}

func TestClipHandoffSummaryBytesIgnoresNestedDetailsAndTaskNotificationSummary(t *testing.T) {
	// Nested <summary> tags inside <details> or <task-notification> must not be mistaken
	// for a checkpoint <summary> block.
	plainWithNested := strings.Repeat("Lead text ", 40) + "\n" +
		"<details>\n<summary>More details</summary>\nHidden body.\n</details>\n" +
		"<task-notification>\n<task-id>t1</task-id>\n<summary>Job completed</summary>\n</task-notification>\n" +
		strings.Repeat("Trailing text ", 40)

	got := ClipHandoffSummaryBytes(plainWithNested, 200)
	if want := ClipBytes(plainWithNested, 200); got != want {
		t.Fatalf("nested details/task-notification summary should not trigger reordering:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestClipHandoffSummaryBytesHandlesQuotedSummaryInsideUserRequests(t *testing.T) {
	full := "# Resuming from a compaction\n\n" +
		"# User Requests\n" +
		"1. User pasted an example:\n<summary>\nQuoted example inside user request.\n</summary>\n" +
		"2. " + strings.Repeat("More request detail ", 50) + "\n\n" +
		"<summary>\nReal checkpoint summary decision.\n</summary>\n"

	got := ClipHandoffSummaryBytes(full, 250)
	if !strings.HasPrefix(got, "<summary>\nReal checkpoint summary decision.\n</summary>") {
		t.Fatalf("expected real trailing <summary> to win over quoted example, got %q", got)
	}
}

func TestClipHandoffSummaryBytesHandlesTruncatedContextWrapperBeforeSummary(t *testing.T) {
	full := "# Resuming from a compaction\n\n" +
		"# User Requests\n" +
		"1. <details>\n<summary>Folded</summary>\n" + strings.Repeat("truncated content ", 60) + "\n" +
		"<truncated 2048 bytes>\n\n" +
		"<summary>\nReal summary after truncated user request.\n</summary>\n"

	got := ClipHandoffSummaryBytes(full, 200)
	if !strings.HasPrefix(got, "<summary>\nReal summary after truncated user request.\n</summary>") {
		t.Fatalf("expected real <summary> after truncation marker, got %q", got)
	}
}

func TestClipHandoffSummaryBytesMonotonicAcrossBudgets(t *testing.T) {
	full := "# Resuming from a compaction\n\n" +
		"# User Requests\n" +
		"The following were user requests from the truncated conversation in chronological order:\n" +
		"1. First request " + strings.Repeat("α", 60) + "\n" +
		"2. Second request " + strings.Repeat("界", 50) + "\n" +
		"3. Third request " + strings.Repeat("😀", 40) + "\n\n" +
		"<summary>\n## Decisions\n" + strings.Repeat("keep this ", 25) + "\n</summary>\n\n" +
		"# Conversation Logs\n- log.jsonl"

	prevLen := 0
	for budget := 0; budget <= len(full)+10; budget++ {
		got := ClipHandoffSummaryBytes(full, budget)
		if len(got) > budget {
			t.Fatalf("budget=%d: len(got)=%d exceeds budget", budget, len(got))
		}
		if !utf8.ValidString(got) {
			t.Fatalf("budget=%d: invalid UTF-8", budget)
		}
		if len(got) < prevLen {
			t.Fatalf("non-monotonic output length at budget=%d: len=%d < prev=%d", budget, len(got), prevLen)
		}
		prevLen = len(got)
	}
}

func largeMultibyteCoreSummary() string {
	return "<summary>\n## Decisions\n" + strings.Repeat("€", 5000) +
		"\n## Active Tasks\n- Preserve the complete task list.\n" + strings.Repeat("λ", 1000) +
		"\n## Next Steps\n- UNIQUE_CORE_TAIL_MARKER\n</summary>"
}

func largeUserRequestsPrefix() string {
	var reqs strings.Builder
	reqs.WriteString("# Resuming from a compaction\n\n# User Requests\n")
	reqs.WriteString("The following were user requests from the truncated conversation in chronological order:\n")
	for i := 1; i <= 8; i++ {
		fmt.Fprintf(&reqs, "%d. Request %d %s\n", i, i, strings.Repeat("request context ", 75))
	}
	return reqs.String()
}

func TestClipHandoffSummaryBytesPreservesLargeMultibyteCoreWithinSharedCeiling(t *testing.T) {
	core := largeMultibyteCoreSummary()
	if len(core) < 16<<10 || len(core) > 20<<10 {
		t.Fatalf("core fixture must be 16-20 KiB, got %d bytes", len(core))
	}
	full := largeUserRequestsPrefix() + "\n" + core + "\n\n# Conversation Logs\n- log.jsonl\n"
	if len(full) <= HandoffSummaryMaxBytes {
		t.Fatalf("full fixture must exceed %d bytes, got %d", HandoffSummaryMaxBytes, len(full))
	}

	got := ClipHandoffSummaryBytes(full, HandoffSummaryMaxBytes)
	if len(got) > HandoffSummaryMaxBytes || !utf8.ValidString(got) {
		t.Fatalf("invalid bounded output: bytes=%d valid=%v", len(got), utf8.ValidString(got))
	}
	if !strings.HasPrefix(got, core) {
		t.Fatalf("complete core summary was not placed first (core=%d bytes, output=%d)", len(core), len(got))
	}
	if !strings.Contains(got, "UNIQUE_CORE_TAIL_MARKER") {
		t.Fatal("tail of the multibyte core summary was clipped away")
	}

	prevLen := 0
	for budget := len(core) - 64; budget <= HandoffSummaryMaxBytes+128; budget += 31 {
		out := ClipHandoffSummaryBytes(full, budget)
		if len(out) > budget || !utf8.ValidString(out) {
			t.Fatalf("budget=%d produced len=%d valid=%v", budget, len(out), utf8.ValidString(out))
		}
		if len(out) < prevLen {
			t.Fatalf("non-monotonic output near the shared ceiling at budget=%d: len=%d < prev=%d", budget, len(out), prevLen)
		}
		prevLen = len(out)
	}
}

func TestClipHandoffSummaryBytesOversizedMultibyteCoreMonotonicBoundaries(t *testing.T) {
	core := "<summary>\n" + strings.Repeat("€", 9000) + "\n## Next Steps\n- UNIQUE_OVERSIZED_TAIL\n</summary>"
	full := "# User Requests\n1. Old request\n\n" + core
	if len(core) <= HandoffSummaryMaxBytes {
		t.Fatalf("oversized core fixture must exceed %d bytes, got %d", HandoffSummaryMaxBytes, len(core))
	}

	budgets := []int{0, 1, 3, 4, 95, 96, 11998, 11999, 12000, 12001, 12002,
		16383, 16384, 16385, 20479, 20480, 20481,
		HandoffSummaryMaxBytes - 2, HandoffSummaryMaxBytes - 1, HandoffSummaryMaxBytes,
		HandoffSummaryMaxBytes + 1, HandoffSummaryMaxBytes + 2, len(core) - 1, len(core), len(core) + 1, len(full)}
	prevLen := 0
	for _, budget := range budgets {
		got := ClipHandoffSummaryBytes(full, budget)
		if len(got) > budget {
			t.Fatalf("budget=%d produced len=%d", budget, len(got))
		}
		if !utf8.ValidString(got) {
			t.Fatalf("budget=%d produced invalid UTF-8", budget)
		}
		if len(got) < prevLen {
			t.Fatalf("non-monotonic output at budget=%d: len=%d < prev=%d", budget, len(got), prevLen)
		}
		prevLen = len(got)
	}

	got := ClipHandoffSummaryBytes(full, HandoffSummaryMaxBytes)
	if !strings.HasPrefix(got, "<summary>\n") || !strings.HasSuffix(got, "…") {
		t.Fatalf("oversized core was not clipped on a UTF-8 boundary: prefix=%q suffix=%q", got[:min(20, len(got))], got[max(0, len(got)-20):])
	}
	if strings.Contains(got, "UNIQUE_OVERSIZED_TAIL") || strings.Contains(got, "# User Requests") {
		t.Fatal("oversized core should spend the whole budget on its leading section")
	}
}

func TestClipHandoffSummaryBytesIgnoresFencedSummaryTagsAndHeadings(t *testing.T) {
	req := "# User Requests\n1. " + strings.Repeat("background context ", 60) + "\n\n"
	core := "<summary>\n## Decisions\nHandle summary tags like:\n```xml\n<summary>\nexample\n</summary>\n```\n\n## Active Tasks\n- CRITICAL_AFTER_FENCE\n</summary>"
	trailingFenced := "\n\n# Conversation Logs\n```markdown\n# Previous Session Summary:\nFake trailing example\n```\n"
	full := req + core + trailingFenced

	got := ClipHandoffSummaryBytes(full, 400)
	if !strings.HasPrefix(got, core) {
		t.Fatalf("fenced </summary> or trailing fenced heading broke core extraction:\ngot:  %q\nwant prefix: %q", got, core)
	}
	if !strings.Contains(got, "CRITICAL_AFTER_FENCE") {
		t.Fatalf("content after fenced </summary> was lost: %q", got)
	}

	// An unclosed code fence left in # User Requests must not hide the real summary.
	unclosed := "# User Requests\n1. Broken fence:\n```go\n" + strings.Repeat("x ", 200) + "\n\n<summary>\nReal summary after unclosed fence.\n</summary>"
	gotUnclosed := ClipHandoffSummaryBytes(unclosed, 160)
	if !strings.HasPrefix(gotUnclosed, "<summary>\nReal summary after unclosed fence.\n</summary>") {
		t.Fatalf("unclosed fence hid real summary: %q", gotUnclosed)
	}

	// A 4-space-indented closing fence inside an open fence does not close it early.
	indentedClose := req + "<summary>\n```xml\n    ```\n</summary>\n```\n- AFTER_INDENTED_FENCE\n</summary>"
	gotIndented := ClipHandoffSummaryBytes(indentedClose, 400)
	if !strings.Contains(gotIndented, "AFTER_INDENTED_FENCE") {
		t.Fatalf("4-space indented fence closed outer fence early: %q", gotIndented)
	}
}

func TestClipHandoffSummaryBytesIgnoresIndentedSublistsAndFencedNumbersInUserRequests(t *testing.T) {
	req := "# User Requests\n" +
		"The following were the most recent user requests in chronological order:\n" +
		"1. First request with checklist:\n" +
		"   1. sub item one " + strings.Repeat("pad ", 40) + "\n" +
		"   2. sub item two " + strings.Repeat("pad ", 40) + "\n" +
		"```txt\n2. fenced line two\n```\n" +
		"2. FINAL_TOP_LEVEL_REQUEST\n\n"
	core := "<summary>\nCore summary.\n</summary>"
	full := req + core

	got := ClipHandoffSummaryBytes(full, 220)
	if len(got) > 220 || !utf8.ValidString(got) {
		t.Fatalf("invalid output: len=%d valid=%v", len(got), utf8.ValidString(got))
	}
	want := core + "\n\n# User Requests\n2. FINAL_TOP_LEVEL_REQUEST"
	if got != want {
		t.Fatalf("indented sublist corrupted user request splitting:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestClipHandoffSummaryBytesStripsMostRecentUserRequestsIntroLine(t *testing.T) {
	req := "# User Requests\n" +
		"The following were the most recent user requests in chronological order:\n" +
		"Unnumbered user request payload " + strings.Repeat("details ", 40) + "\n\n"
	core := "<summary>\nCore summary.\n</summary>"
	full := req + core

	got := ClipHandoffSummaryBytes(full, 180)
	if len(got) > 180 || !utf8.ValidString(got) {
		t.Fatalf("invalid output: len=%d valid=%v", len(got), utf8.ValidString(got))
	}
	if strings.Contains(got, "most recent user requests") {
		t.Fatalf("expected boilerplate intro line to be stripped, got %q", got)
	}
	if !strings.Contains(got, "Unnumbered user request payload") {
		t.Fatalf("expected user request body to survive, got %q", got)
	}
}

func TestClipHandoffSummaryBytesTracksSameLineReopenedDetailsTag(t *testing.T) {
	plain := strings.Repeat("Lead text ", 40) + "\n" +
		"<details><summary>A</summary></details> <details>\n" +
		"<summary>Nested inside reopened details</summary>\n" +
		"Hidden body.\n</details>\n" +
		strings.Repeat("Trailing text ", 40)

	got := ClipHandoffSummaryBytes(plain, 200)
	if want := ClipBytes(plain, 200); got != want {
		t.Fatalf("same-line reopened <details> should still suppress nested <summary>:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestClipHandoffSummaryBytesPreservesClosedFenceContainingTruncationMarker(t *testing.T) {
	req := "# User Requests\n1. " + strings.Repeat("context ", 80) + "\n\n"
	core := "<summary>\n## Decisions\n```xml\n<truncated 128 bytes>\n</summary>\n```\n## Active Tasks\n- KEEP_AFTER_TRUNCATED_FENCE\n</summary>"
	trailing := "\n\n# Conversation Logs\n```markdown\n<truncated 128 bytes>\n# Previous Session Summary:\nFake heading inside closed fence after truncation marker\n```\n"
	full := req + core + trailing

	got := ClipHandoffSummaryBytes(full, 400)
	if !strings.HasPrefix(got, core) {
		t.Fatalf("closed fence containing <truncated ...> broke core extraction:\ngot:  %q\nwant prefix: %q", got, core)
	}
	if !strings.Contains(got, "KEEP_AFTER_TRUNCATED_FENCE") {
		t.Fatalf("content after fenced truncation marker and </summary> was lost: %q", got)
	}
	if strings.Contains(got, "Fake heading inside closed fence") {
		t.Fatalf("fenced heading after truncation marker hijacked handoff summary: %q", got)
	}
}
