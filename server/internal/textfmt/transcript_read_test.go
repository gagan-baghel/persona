package textfmt

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestTranscriptReadModesFinalOnlyAndSummary(t *testing.T) {
	items := []proto.Item{
		{ID: "u1", Role: "user", Kind: proto.KindText, Text: "Old task prompt"},
		{ID: "t1", Role: "assistant", Kind: proto.KindThinking, Text: "Thinking step 1 that should not appear in compact modes"},
		{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: "Intermediate narration"},
		{ID: "u2", Role: "user", Kind: proto.KindText, Text: "Ship PR #42 and verify tests"},
		{ID: "t2", Role: "assistant", Kind: proto.KindThinking, Text: "Running tests now..."},
		{ID: "tc1", Role: "assistant", Kind: proto.KindToolUse, ToolName: "Bash", ToolInput: json.RawMessage(`{"command":"go test ./..."}`)},
		{ID: "tr1", Role: "assistant", Kind: proto.KindToolResult, IsError: true, Text: "FAIL internal/foo: timeout"},
		{ID: "tc2", Role: "assistant", Kind: proto.KindToolUse, ToolName: "Bash", ToolInput: json.RawMessage(`{"command":"go test ./internal/foo"}`)},
		{ID: "tr2", Role: "assistant", Kind: proto.KindToolResult, Text: "ok"},
		{ID: "a2", Role: "assistant", Kind: proto.KindText, Text: "All checks passed. PR: https://example.com/pull/42"},
	}
	linkFn := func(id string) string { return "https://hub.example/s/box/s1?at=" + id }

	finalOut := FormatTranscriptRead("Worker on box (idle)", items, false, 0, TranscriptTail, TranscriptModeFinalOnly, linkFn, nil)
	for _, want := range []string{
		"Worker on box (idle)",
		"Agent (https://hub.example/s/box/s1?at=a2): All checks passed. PR: https://example.com/pull/42",
	} {
		if !strings.Contains(finalOut, want) {
			t.Fatalf("final_only missing %q:\n%s", want, finalOut)
		}
	}
	for _, unwanted := range []string{"Thinking step 1", "Running tests now", "Intermediate narration", "Old task prompt", "Ship PR #42", "→ Bash"} {
		if strings.Contains(finalOut, unwanted) {
			t.Fatalf("final_only leaked %q:\n%s", unwanted, finalOut)
		}
	}

	summaryOut := FormatTranscriptRead("Worker on box (idle)", items, false, 0, TranscriptTail, TranscriptModeSummary, linkFn, nil)
	for _, want := range []string{
		"[summary: 2 user, 2 assistant, 2 tool calls, 1 failed]",
		"User (https://hub.example/s/box/s1?at=u2): Ship PR #42 and verify tests",
		"✗ FAIL internal/foo: timeout",
		"Agent (https://hub.example/s/box/s1?at=a2): All checks passed. PR: https://example.com/pull/42",
	} {
		if !strings.Contains(summaryOut, want) {
			t.Fatalf("summary missing %q:\n%s", want, summaryOut)
		}
	}
	for _, unwanted := range []string{"Thinking step 1", "Running tests now", "Intermediate narration", "Old task prompt"} {
		if strings.Contains(summaryOut, unwanted) {
			t.Fatalf("summary leaked %q:\n%s", unwanted, summaryOut)
		}
	}

	// No assistant reply yet: surface tool error instead of blank output.
	noReply := FormatTranscriptRead("Worker", items[3:7], false, 0, TranscriptTail, TranscriptModeFinalOnly, nil, nil)
	if !strings.Contains(noReply, "[1 tool call, 1 failed; no assistant reply yet]") || !strings.Contains(noReply, "✗ FAIL internal/foo: timeout") {
		t.Fatalf("final_only without reply unexpected:\n%s", noReply)
	}

	if _, err := NormalizeTranscriptMode("bogus"); err == nil {
		t.Fatal("expected error for invalid mode")
	}
}

func TestShapeHeadTailPreservesHeadTailAndMiddleErrors(t *testing.T) {
	head := "HEADER: tool-run-123\nstatus: running\n"
	middle := strings.Repeat("ordinary verbose log line 0123456789\n", 400) +
		"ERROR: database connection refused on step 201\n" +
		"exit status 1\n" +
		strings.Repeat("more verbose output line 9876543210\n", 400)
	tail := "FINAL CONCLUSION: fixed and verified\nPR: https://example.com/pull/99\n"
	full := head + middle + tail

	shaped := ShapeHeadTail(full, 4096, "test_tool")
	if len(shaped) > 4096 || !utf8.ValidString(shaped) {
		t.Fatalf("shaped exceeded budget or invalid UTF-8: len=%d valid=%v", len(shaped), utf8.ValidString(shaped))
	}
	for _, want := range []string{
		"HEADER: tool-run-123",
		"test_tool truncated: kept head+tail",
		"ERROR: database connection refused on step 201",
		"exit status 1",
		"FINAL CONCLUSION: fixed and verified",
		"PR: https://example.com/pull/99",
	} {
		if !strings.Contains(shaped, want) {
			t.Fatalf("shaped missing %q:\n%s", want, shaped)
		}
	}

	// Small text passes through untouched.
	if got := ShapeHeadTail("short\n", 4096, "test_tool"); got != "short\n" {
		t.Fatalf("short text modified: %q", got)
	}

	// Multibyte UTF-8 text never produces invalid UTF-8.
	cjk := strings.Repeat("中文日志行内容测试🚀\n", 800) + "结论：全部完成 ✅\n"
	shapedCJK := ShapeHeadTail(cjk, 2048, "cjk_tool")
	if len(shapedCJK) > 2048 || !utf8.ValidString(shapedCJK) || !strings.Contains(shapedCJK, "结论：全部完成 ✅") {
		t.Fatalf("CJK shaped failed: len=%d valid=%v tail=%q", len(shapedCJK), utf8.ValidString(shapedCJK), shapedCJK[max(0, len(shapedCJK)-120):])
	}
}

func TestFormatAgentsListPageHeadTailAndFooterPreservation(t *testing.T) {
	var rows []string
	for i := 0; i < 40; i++ {
		rows = append(rows, "- [working] Agent "+strings.Repeat("x", 180)+" · machine=box session_id=s-"+string(rune('a'+(i%26)))+strings.Repeat("0", 8)+"\n    最后说：progress line\n")
	}
	rows[len(rows)-1] = "- [idle] Last Agent · machine=box session_id=last-session-99\n    最后说：final conclusion\n"
	footer := "(offline machines: old-mac)\n(launcher health: box/claude ok)\n"

	// Oversized list is bounded below 4000 bytes, keeps head, tail row, pagination offset, and footer.
	got := FormatAgentsListPage(rows, footer, 60, 0, 4000)
	if len(got) > 4000 || !utf8.ValidString(got) {
		t.Fatalf("agents list page exceeded cap: len=%d valid=%v", len(got), utf8.ValidString(got))
	}
	for _, want := range []string{"of 40 agents", "pass offset=", "last-session-99", "(offline machines: old-mac)", "(launcher health: box/claude ok)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("agents list page missing %q:\n%s", want, got)
		}
	}

	// Explicit offset paging works and keeps footer.
	page2 := FormatAgentsListPage(rows, footer, 5, 10, 9000)
	if !strings.Contains(page2, "showing 11-15 of 40 agents") || !strings.Contains(page2, "pass offset=15") || !strings.Contains(page2, "(offline machines: old-mac)") {
		t.Fatalf("offset page unexpected:\n%s", page2)
	}

	// Small list is returned byte-for-byte unchanged.
	small := FormatAgentsListPage(rows[:2], footer, 60, 0, 9000)
	if small != rows[0]+rows[1]+footer {
		t.Fatalf("small list was modified:\n%s", small)
	}
}

func TestTranscriptTextByteLimit(t *testing.T) {
	const prefix = "head\n\nAgent: "
	for _, tc := range []struct {
		requested, limit int
		budget           string
	}{
		{0, 9000, "(max_bytes=9000, the default)"},
		{-1, 9000, "(max_bytes=9000, the default)"},
		{1, 256, "(max_bytes=256, raised from 1: the least allowed)"},
		{800, 800, "(max_bytes=800)"},
		{12000, 12000, "(max_bytes=12000)"},
		{40000, 40000, "(max_bytes=40000)"},
		{50000, 40000, "(max_bytes=40000, lowered from 50000: the most allowed)"},
	} {
		t.Run(fmt.Sprint(tc.requested), func(t *testing.T) {
			for _, size := range []int{tc.limit - 1, tc.limit, tc.limit + 1} {
				const conclusion = "\nMerged https://example.com/pull/42\n\n"
				body := strings.Repeat("a", size-len(prefix)-len(conclusion)) + strings.TrimSuffix(conclusion, "\n\n")
				items := []proto.Item{{Kind: proto.KindText, Role: "assistant", Text: body}}
				got := FormatTranscriptRead("head", items, false, tc.requested, TranscriptTail, "", nil, nil)
				if size <= tc.limit {
					if got != prefix+body+"\n\n" {
						t.Fatal("text within the budget was modified")
					}
					continue
				}
				if len(got) > tc.limit || !strings.HasSuffix(got, conclusion) {
					t.Fatalf("at %d bytes, got %d bytes with conclusion=%v", size, len(got), strings.HasSuffix(got, conclusion))
				}
				notice, rest, _ := strings.Cut(got, "\n")
				if !strings.HasPrefix(notice, "[TRUNCATED: showing bytes ") || !strings.Contains(notice, tc.budget) || !strings.HasPrefix(rest, "head\n\n") {
					t.Fatalf("over-budget result does not start with the notice, then the session header:\n%s", got[:min(len(got), 400)])
				}
			}
		})
	}
}

// shownRange is the byte range [start, end) of total a read's notice says it returns, and the text after the notice.
func shownRange(t *testing.T, got string) (start, end, total int, text string) {
	t.Helper()
	notice, text, ok := strings.Cut(got, "\n")
	if !ok {
		t.Fatalf("no notice line in %q", got)
	}
	_, rest, ok := strings.Cut(notice, "showing bytes ")
	if !ok {
		t.Fatalf("notice names no range: %q", notice)
	}
	if _, err := fmt.Sscanf(rest, "%d-%d of %d", &start, &end, &total); err != nil {
		t.Fatalf("notice %q: %v", notice, err)
	}
	return start, end, total, text
}

func TestTranscriptTextTruncatesAtRuneBoundary(t *testing.T) {
	earlier := strings.Repeat("x", 400)
	recent := strings.Repeat("y", 400) + "结论：完成 😀"
	for _, char := range []string{"a", "é", "界", "あ", "😀"} {
		items := []proto.Item{{Kind: proto.KindText, Role: "assistant", Text: earlier + char + recent}}
		body := RenderTranscript(items, false, 0, nil)
		for limit := 600; limit <= 620; limit++ {
			t.Run(fmt.Sprintf("%s/%d", char, limit), func(t *testing.T) {
				got := FormatTranscriptRead("head", items, false, limit, TranscriptTail, "", nil, nil)
				if !utf8.ValidString(got) || len(got) > limit {
					t.Fatalf("invalid UTF-8 or over the limit: %d bytes", len(got))
				}
				start, end, total, text := shownRange(t, got)
				if total != len(body) || end != total || !utf8.RuneStart(body[start]) {
					t.Fatalf("range %d-%d of %d (body %d bytes)", start, end, total, len(body))
				}
				if text != "head\n\n"+body[start:] {
					t.Fatalf("the text after the notice is not the session header and body[%d:]: %q", start, text)
				}
			})
		}
	}
}

// A long conversation with a large budget: the read returns the requested budget, not a fraction of it, and says first
// what it left out.
func TestTranscriptReadLargeBudgetKeepsTheRequestedBytes(t *testing.T) {
	items := longTranscript(240)
	body := RenderTranscript(items, false, 0, nil)
	if len(body) < 70000 {
		t.Fatalf("fixture too small: %d bytes", len(body))
	}
	got := FormatTranscriptRead("「Weekend trip」 conv-1 (idle)", items, false, 35000, TranscriptTail, "", nil, nil)
	if len(got) > 35000 || len(got) < 34800 {
		t.Fatalf("a 35000-byte read returned %d bytes", len(got))
	}
	if !strings.HasPrefix(got, "[TRUNCATED: showing bytes ") {
		t.Fatalf("the notice is not the first line:\n%s", got[:300])
	}
	start, end, total, text := shownRange(t, got)
	notice, _, _ := strings.Cut(got, "\n")
	for _, want := range []string{
		fmt.Sprintf("bytes 0-%d omitted", start),
		"(max_bytes=35000)",
		"repeat the call with offset=0",
	} {
		if !strings.Contains(notice, want) {
			t.Fatalf("notice %q lacks %q", notice, want)
		}
	}
	if total != len(body) || end != total || text != "「Weekend trip」 conv-1 (idle)\n\n"+body[start:] {
		t.Fatalf("range %d-%d of %d does not match the %d-byte body", start, end, total, len(body))
	}
	if !strings.HasSuffix(got, "Final conclusion 239: merged https://example.com/pull/239\n\n") {
		t.Fatal("the newest reply is missing")
	}
}

// Paging from offset 0 with each page's next offset returns every byte a tail read left out, in order, and reading on
// to the end returns the whole transcript.
func TestTranscriptReadPagesReturnTheOmittedPart(t *testing.T) {
	items := longTranscript(240)
	body := RenderTranscript(items, false, 0, nil)
	const head = "「Weekend trip」 conv-1 (idle)"
	for _, limit := range []int{256, 1000, 9000, 35000} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			omittedEnd, _, _, _ := shownRange(t, FormatTranscriptRead(head, items, false, limit, TranscriptTail, "", nil, nil))
			var read strings.Builder
			offset, pages := 0, 0
			for {
				page := FormatTranscriptRead(head, items, false, limit, offset, "", nil, nil)
				if len(page) > limit || !utf8.ValidString(page) {
					t.Fatalf("page at %d: %d bytes, valid UTF-8 %v", offset, len(page), utf8.ValidString(page))
				}
				start, end, total, text := shownRange(t, page)
				if !strings.HasPrefix(page, "[PAGE: ") || start != offset || total != len(body) || end <= start {
					t.Fatalf("page at %d shows %d-%d of %d", offset, start, end, total)
				}
				shown, ok := strings.CutPrefix(text, head+"\n\n")
				if !ok && limit > 256 {
					t.Fatalf("page at %d lacks the session header", offset)
				}
				if !ok { // the smallest budget may cut the session line
					_, shown, _ = strings.Cut(text, "\n\n")
				}
				if shown != body[start:end] {
					t.Fatalf("page at %d does not hold body[%d:%d]", offset, start, end)
				}
				read.WriteString(shown)
				pages++
				if end == total {
					if !strings.Contains(page, "this is the end") {
						t.Fatalf("last page does not say so: %q", page[:120])
					}
					break
				}
				var next int
				if _, after, ok := strings.Cut(page, "Next page: offset="); !ok {
					t.Fatalf("page at %d names no next offset", offset)
				} else if _, err := fmt.Sscanf(after, "%d", &next); err != nil || next != end {
					t.Fatalf("next offset %d, want %d (%v)", next, end, err)
				}
				offset = next
			}
			if read.String() != body {
				t.Fatalf("pages returned %d bytes, the body has %d", read.Len(), len(body))
			}
			if !strings.HasPrefix(read.String(), body[:omittedEnd]) || pages < 2 {
				t.Fatalf("pages missed the omitted part (%d pages)", pages)
			}
		})
	}
}

func TestTranscriptReadOffsetEdges(t *testing.T) {
	items := []proto.Item{{Kind: proto.KindText, Role: "assistant", Text: strings.Repeat("界", 400)}}
	body := RenderTranscript(items, false, 0, nil)

	// A page asked for at offset 0 of a transcript that fits is the transcript as it is.
	if got := FormatTranscriptRead("head", items, false, 9000, 0, "", nil, nil); got != "head\n\n"+body {
		t.Fatalf("offset 0 within the budget changed the text: %q", got[:80])
	}
	// An offset inside a character starts the page at that character.
	inside := len("Agent: ") + 1
	got := FormatTranscriptRead("head", items, false, 9000, inside, "", nil, nil)
	start, end, _, text := shownRange(t, got)
	if start != inside-1 || end != len(body) || text != "head\n\n"+body[start:] || !strings.Contains(got, "this is the end") {
		t.Fatalf("offset inside a rune: %d-%d %q", start, end, got[:120])
	}
	// Past the end: says so, with the size to page within.
	got = FormatTranscriptRead("head", items, false, 9000, len(body), "", nil, nil)
	if want := fmt.Sprintf("[PAGE: offset=%d is past the end; the transcript has %d bytes.]\nhead", len(body), len(body)); got != want {
		t.Fatalf("past the end: %q, want %q", got, want)
	}
	// A long session line cut to make room still leaves no notice when the whole body fits.
	long := strings.Repeat("t", 5000)
	got = FormatTranscriptRead(long, items, false, 2000, TranscriptTail, "", nil, nil)
	if strings.HasPrefix(got, "[") || !strings.HasSuffix(got, "…\n\n"+body) || len(got) > 2000 {
		t.Fatalf("only the session line was cut: %q", got[:80])
	}
}

// longTranscript is n question-and-answer turns of mixed ASCII and CJK text, each answer ending with a conclusion.
func longTranscript(n int) []proto.Item {
	var items []proto.Item
	for i := range n {
		items = append(items,
			proto.Item{Kind: proto.KindText, Role: "user", Text: fmt.Sprintf("Question %d: 比较一下两个方案的成本 😀", i)},
			proto.Item{Kind: proto.KindToolUse, ToolName: "Bash", ToolInput: json.RawMessage(`{"command":"ls"}`)},
			proto.Item{Kind: proto.KindText, Role: "assistant", Text: fmt.Sprintf("%s\nFinal conclusion %d: merged https://example.com/pull/%d",
				strings.Repeat("方案对比：成本、速度、稳定性。", 10), i, i)},
		)
	}
	return items
}

func TestTranscriptTextFoldsToolRuns(t *testing.T) {
	items := []proto.Item{
		{Kind: proto.KindText, Role: "user", From: "Reviewer", Text: "First question"},
		{Kind: proto.KindToolUse, ToolName: "Read", ToolInput: json.RawMessage(`{"path":"main.go"}`)},
		{Kind: proto.KindToolResult, Text: "Successful output"},
		{Kind: proto.KindToolUse, ToolName: "Bash", ToolInput: json.RawMessage(`{"command":"go test"}`)},
		{Kind: proto.KindToolResult, IsError: true, Text: "The test failed"},
		{Kind: proto.KindText, Role: "assistant", Text: "First answer"},
		{Kind: proto.KindText, Role: "user", Text: "Second question"},
		{Kind: proto.KindNotice, Text: "Compacted"},
		{Kind: proto.KindToolUse, ToolName: "Read", ToolInput: json.RawMessage(`{"path":"result.txt"}`)},
	}
	const start = "head\n\nMessage from Reviewer: First question\n\n"
	const between = "Agent: First answer\n\nUser: Second question\n\n(Compacted)\n"
	for _, tc := range []struct {
		name         string
		includeTools bool
		want         string
	}{
		{"compact", false, start + "[2 tool calls, 1 failed]\n" + between + "[1 tool call]\n"},
		{"detail", true, start + "→ Read main.go\n→ Bash go test\n  ✗ The test failed\n" + between + "→ Read result.txt\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatTranscriptRead("head", items, tc.includeTools, 0, TranscriptTail, "", nil, nil); got != tc.want {
				t.Fatalf("transcript = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTranscriptTextLabelsThinkingAsProgressSummary(t *testing.T) {
	got := FormatTranscriptRead("head", []proto.Item{{Role: "assistant", Kind: proto.KindThinking, Text: "Summary, not verbatim"}}, false, 0, TranscriptTail, "", nil, nil)
	want := "head\n\n(agent, progress summary) Summary, not verbatim\n"
	if got != want {
		t.Fatalf("thinking label: got %q, want %q", got, want)
	}
}
