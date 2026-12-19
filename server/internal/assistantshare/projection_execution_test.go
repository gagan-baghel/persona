package assistantshare_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantshare"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

func toolIDOf(useID string) devicewire.ShareToolID {
	sum := sha256.Sum256([]byte(useID))
	return devicewire.ShareToolID(hex.EncodeToString(sum[:]))
}

func projectOwner(t *testing.T, origin string, items ...assistantshare.LedgerItem) assistantshare.Result {
	t.Helper()
	res := assistantshare.Project(
		assistantshare.NewConversationInput("m1", "conv-exec-"+origin).
			WithOrigin(origin).
			WithLogicalState(1, 0, false, false, true).
			WithSegments(baseSegment(items...)),
		nil,
	)
	if !res.Complete() {
		t.Fatalf("projection incomplete: reason=%q", res.Reason())
	}
	return res
}

// executionText flattens every execution of every message so a test can look for leaked words.
func executionText(msgs []devicewire.ShareProjectionMessage) string {
	var b strings.Builder
	for _, m := range msgs {
		for _, e := range m.Message.Execution {
			b.WriteString(e.Text + "\n" + e.Name + "\n" + e.Arguments + "\n")
			for _, r := range e.Results {
				b.WriteString(r.Text + "\n")
			}
		}
	}
	return b.String()
}

func TestProjectAttachesWorkDetailsToFinalReplyInOrder(t *testing.T) {
	res := projectOwner(t, "user",
		ledgerItem("u1", 1, 0, true, proto.Item{Role: "user", Kind: proto.KindText, ClientMsgID: "c1", Text: "Find the release notes."}),
		ledgerItem("th1", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindThinking, Text: "private chain of thought"}),
		ledgerItem("a-mid1", 3, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Let me search the docs."}),
		ledgerItem("tu1", 4, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "toolu_1", ToolName: "search_docs",
			ToolInput: json.RawMessage(`{"query":"release notes","api_key":"abc123"}`)}),
		ledgerItem("tu2", 4, 1, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "toolu_2", ToolName: "read_file",
			ToolInput: json.RawMessage(`{"path":"NOTES.md"}`)}),
		ledgerItem("tr2", 5, 0, true, proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "toolu_2", Text: "v2.0: faster sync"}),
		ledgerItem("tr1", 5, 1, true, proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "toolu_1", Text: "Found NOTES.md; token sk-1234567890abcdef123456"}),
		ledgerItem("img1", 6, 0, true, proto.Item{Role: "assistant", Kind: proto.KindImage, Text: "screenshot"}),
		ledgerItem("viz1", 6, 1, true, proto.Item{Role: "assistant", Kind: proto.KindVisualization, Text: "chart body"}),
		ledgerItem("a-mid2", 7, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Reading the notes now."}),
		ledgerItem("tu3", 8, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "toolu_3", ToolName: "list_tags"}),
		ledgerItem("tr3", 8, 1, true, proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "toolu_3"}),
		// A call whose result never came is left out: readers need a results list on every tool call.
		ledgerItem("tu4", 8, 2, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "toolu_4", ToolName: "never_answered"}),
		ledgerItem("a-final", 9, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Release notes: v2.0 brings faster sync."}),
	)
	msgs := res.Messages()
	if len(msgs) != 2 {
		t.Fatalf("got %d messages, want 2: %+v", len(msgs), msgs)
	}
	if len(msgs[0].Message.Execution) != 0 {
		t.Fatalf("user message carries execution: %+v", msgs[0].Message)
	}
	final := msgs[1].Message
	if final.Text != "Release notes: v2.0 brings faster sync." {
		t.Fatalf("final text = %q", final.Text)
	}
	want := []devicewire.ShareExecution{
		{Kind: devicewire.ShareExecutionKindText, Text: "Let me search the docs."},
		{Kind: devicewire.ShareExecutionKindTool, ToolID: toolIDOf("toolu_1"), Name: "search_docs",
			Arguments: `{"api_key":"[REDACTED]","query":"release notes"}`,
			Results:   []devicewire.ShareResult{{Text: "Found NOTES.md; token [REDACTED]"}}},
		{Kind: devicewire.ShareExecutionKindTool, ToolID: toolIDOf("toolu_2"), Name: "read_file",
			Arguments: `{"path":"NOTES.md"}`,
			Results:   []devicewire.ShareResult{{Text: "v2.0: faster sync"}}},
		{Kind: devicewire.ShareExecutionKindText, Text: "Reading the notes now."},
		{Kind: devicewire.ShareExecutionKindTool, ToolID: toolIDOf("toolu_3"), Name: "list_tags", Arguments: `{}`, Results: []devicewire.ShareResult{{Text: ""}}},
	}
	gotJSON, _ := json.Marshal(final.Execution)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("execution mismatch\n got: %s\nwant: %s", gotJSON, wantJSON)
	}
	if all := executionText(msgs); strings.Contains(all, "private chain of thought") || strings.Contains(all, "screenshot") || strings.Contains(all, "chart body") || strings.Contains(all, "never_answered") {
		t.Fatalf("thinking, image or visualization leaked into work details: %s", all)
	}
	// Tool calls, results, thinking, images and intermediate replies stay counted as hidden: 4 calls + 3 results +
	// thinking + image + visualization = 10 items, and 2 intermediate replies.
	if got := res.OmissionCounts()[assistantshare.OmissionToolOutput]; got != 12 {
		t.Fatalf("tool_output omission = %d, want 12 (%+v)", got, res.OmissionCounts())
	}
}

func TestProjectWorkDetailsSkipOnlyUnpublishableComponents(t *testing.T) {
	res := projectOwner(t, "user",
		ledgerItem("u1", 1, 0, true, proto.Item{Role: "user", Kind: proto.KindText, Text: "Check the logs."}),
		// No tool_use_id: never associated, left out.
		ledgerItem("tu0", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolName: "anonymous_tool"}),
		// A cut result (over the ledger's row limit) leaves its whole call out, like an over-limit result does for an Agent session.
		ledgerItem("tu1", 3, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "t1", ToolName: "huge_output", ToolInput: json.RawMessage(`{}`)}),
		ledgerItem("tr1", 4, 0, false, proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "t1", Text: "partial huge output", FullSize: 900000}),
		// A cut call (its input dropped from the row) is left out with its results.
		ledgerItem("tu2", 5, 0, false, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "t2", ToolName: "cut_call"}),
		ledgerItem("tr2", 6, 0, true, proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "t2", Text: "result of cut call"}),
		// Arguments the sanitizer refuses leave the call out.
		ledgerItem("tu3", 7, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "t3", ToolName: "bad_args", ToolInput: json.RawMessage(`{"unterminated":`)}),
		ledgerItem("tr3", 8, 0, true, proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "t3", Text: "result of bad args"}),
		// A duplicated tool_use_id keeps only the first call.
		ledgerItem("tu4", 9, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "t4", ToolName: "kept_call", ToolInput: json.RawMessage(`{"n":1}`)}),
		ledgerItem("tu4b", 10, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "t4", ToolName: "duplicate_call", ToolInput: json.RawMessage(`{"n":2}`)}),
		ledgerItem("tr4", 11, 0, true, proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "t4", Text: "kept result"}),
		// A result with no matching call in the turn is dropped.
		ledgerItem("tr9", 12, 0, true, proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "t-unknown", Text: "orphan result"}),
		// A cut intermediate reply is skipped; the final reply still publishes.
		ledgerItem("a-mid", 13, 0, false, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "cut narration", FullSize: 70000}),
		ledgerItem("a-final", 14, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "The logs are clean."}),
	)
	msgs := res.Messages()
	if len(msgs) != 2 || msgs[1].Message.Text != "The logs are clean." {
		t.Fatalf("messages = %+v", msgs)
	}
	exec := msgs[1].Message.Execution
	if len(exec) != 1 || exec[0].Name != "kept_call" || exec[0].Arguments != `{"n":1}` ||
		len(exec[0].Results) != 1 || exec[0].Results[0].Text != "kept result" {
		t.Fatalf("execution = %+v", exec)
	}
	for _, leaked := range []string{"anonymous_tool", "huge_output", "partial huge output", "cut_call", "result of cut call", "bad_args", "result of bad args", "duplicate_call", "orphan result", "cut narration"} {
		if strings.Contains(executionText(msgs), leaked) {
			t.Fatalf("unpublishable component %q leaked: %+v", leaked, exec)
		}
	}
}

func TestProjectDroppedTurnsNeverLeakWorkDetails(t *testing.T) {
	items := []assistantshare.LedgerItem{
		// Owner turn with its own call.
		ledgerItem("u1", 1, 0, true, proto.Item{Role: "user", Kind: proto.KindText, ClientMsgID: "c1", Text: "Plan the week."}),
		ledgerItem("tu-own", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "own", ToolName: "calendar_week", ToolInput: json.RawMessage(`{}`)}),
		ledgerItem("tr-own", 3, 0, true, proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "own", Text: "5 meetings"}),
		ledgerItem("a1", 4, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Your week has 5 meetings."}),

		// Relayed turn.
		ledgerItem("u-relay", 5, 0, true, proto.Item{Role: "user", Kind: proto.KindText, From: "other-session", Text: "relayed ask"}),
		ledgerItem("tu-relay", 6, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "relay", ToolName: "relay_tool", ToolInput: json.RawMessage(`{"q":"relay secret"}`)}),
		ledgerItem("tr-relay", 7, 0, true, proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "relay", Text: "relay result"}),
		ledgerItem("a-relay", 8, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "relay reply"}),

		// Unattended (supervision) turn.
		ledgerItem("u-sup", 9, 0, true, proto.Item{Role: "user", Kind: proto.KindText, Source: &proto.MessageSource{Kind: proto.SourceSupervision}, Text: "wake"}),
		ledgerItem("tu-sup", 10, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "sup", ToolName: "sup_tool", ToolInput: json.RawMessage(`{}`)}),
		ledgerItem("tr-sup", 11, 0, true, proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "sup", Text: "sup result"}),
		ledgerItem("a-sup", 12, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "sup reply"}),

		// Card / approval turn.
		ledgerItem("u-card", 13, 0, true, proto.Item{Role: "user", Kind: proto.KindText, Text: "<persona-approval-result decision=\"approve\" summary=\"x\" />\nApproved"}),
		ledgerItem("tu-card", 14, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "card", ToolName: "card_tool", ToolInput: json.RawMessage(`{}`)}),
		ledgerItem("a-card", 15, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "card reply"}),

		// Incomplete owner prompt.
		ledgerItem("u-cut", 16, 0, false, proto.Item{Role: "user", Kind: proto.KindText, Text: "cut prompt", FullSize: 99999}),
		ledgerItem("tu-cut", 17, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "cut", ToolName: "cut_tool", ToolInput: json.RawMessage(`{}`)}),
		ledgerItem("a-cut", 18, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "cut reply"}),

		// Owner turn whose result's call belonged to a dropped turn: the result is not attached.
		ledgerItem("u2", 19, 0, true, proto.Item{Role: "user", Kind: proto.KindText, ClientMsgID: "c2", Text: "Thanks."}),
		ledgerItem("tr-late", 20, 0, true, proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "relay", Text: "late relay result"}),
		ledgerItem("a2", 21, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "You're welcome."}),
	}
	res := projectOwner(t, "user", items...)
	msgs := res.Messages()
	if len(msgs) != 4 {
		t.Fatalf("got %d messages, want 4: %+v", len(msgs), msgs)
	}
	if exec := msgs[1].Message.Execution; len(exec) != 1 || exec[0].Name != "calendar_week" || exec[0].Results[0].Text != "5 meetings" {
		t.Fatalf("owner turn execution = %+v", exec)
	}
	if len(msgs[3].Message.Execution) != 0 {
		t.Fatalf("result of a dropped turn's call attached: %+v", msgs[3].Message.Execution)
	}
	all := executionText(msgs)
	for _, leaked := range []string{"relay", "sup", "card", "cut"} {
		if strings.Contains(all, leaked) {
			t.Fatalf("dropped turn's work leaked (%q): %s", leaked, all)
		}
	}

	// Derived conversations: the delegation brief's turn keeps its calls to itself.
	spawned := projectOwner(t, "spawned",
		ledgerItem("u0", 1, 0, true, proto.Item{Role: "user", Kind: proto.KindText, Text: "Internal brief"}),
		ledgerItem("tu0", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "brief", ToolName: "brief_tool", ToolInput: json.RawMessage(`{}`)}),
		ledgerItem("a0", 3, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Brief reply"}),
		ledgerItem("u1", 4, 0, true, proto.Item{Role: "user", Kind: proto.KindText, ClientMsgID: "c1", Text: "Go on."}),
		ledgerItem("a1", 5, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Done."}),
	)
	if strings.Contains(executionText(spawned.Messages()), "brief") {
		t.Fatalf("delegation brief's work leaked: %+v", spawned.Messages())
	}

	// Calls before any turn opened stay out of ordinary conversations.
	preamble := projectOwner(t, "user",
		ledgerItem("tu-pre", 1, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "pre", ToolName: "pre_tool", ToolInput: json.RawMessage(`{}`)}),
		ledgerItem("a-pre", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "unattended"}),
		ledgerItem("u1", 3, 0, true, proto.Item{Role: "user", Kind: proto.KindText, Text: "Hello"}),
		ledgerItem("a1", 4, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Hi"}),
	)
	if strings.Contains(executionText(preamble.Messages()), "pre_tool") {
		t.Fatalf("pre-turn call leaked: %+v", preamble.Messages())
	}
}

func TestProjectScheduledReportCarriesItsWorkDetails(t *testing.T) {
	res := projectOwner(t, "task",
		ledgerItem("tu-pre", 1, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "pre", ToolName: "calendar_list", ToolInput: json.RawMessage(`{"day":"today"}`)}),
		ledgerItem("tr-pre", 2, 0, true, proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "pre", Text: "3 meetings"}),
		ledgerItem("a1", 3, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Morning summary: 3 meetings today."}),
		ledgerItem("u2", 4, 0, true, proto.Item{
			Role:     "user",
			Kind:     proto.KindText,
			Injected: &proto.Injected{Kind: proto.InjectedFollowup, State: "daily", Line: "Evening report"},
			Text:     "⏰ Evening report（定时任务）\nGather notes",
		}),
		ledgerItem("tu2", 5, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "eve", ToolName: "notes_list", ToolInput: json.RawMessage(`{}`)}),
		ledgerItem("tr2", 6, 0, true, proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "eve", Text: "2 notes"}),
		ledgerItem("a2", 7, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Evening summary: 2 notes."}),
	)
	msgs := res.Messages()
	if len(msgs) != 2 {
		t.Fatalf("got %d messages, want 2: %+v", len(msgs), msgs)
	}
	if e := msgs[0].Message.Execution; len(e) != 1 || e[0].Name != "calendar_list" || e[0].Results[0].Text != "3 meetings" {
		t.Fatalf("first report execution = %+v", e)
	}
	if e := msgs[1].Message.Execution; len(e) != 1 || e[0].Name != "notes_list" || e[0].Results[0].Text != "2 notes" {
		t.Fatalf("second report execution = %+v", e)
	}
}

// TestProjectWorkDetailsKeepCatalogUnchanged pins everything but the new execution field to what the projection
// produced before work details existed (the same counts, codes, identities, first-seen values, texts and frontier),
// so catalogs and existing shares do not change.
func TestProjectWorkDetailsKeepCatalogUnchanged(t *testing.T) {
	items := []assistantshare.LedgerItem{
		ledgerItem("u1", 1, 0, true, proto.Item{Role: "user", Kind: proto.KindText, ClientMsgID: "c1",
			Text: "<persona-context>snapshot</persona-context>\nSummarize the deployment checklist."}),
		ledgerItem("t1", 2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindThinking, Text: "thinking"}),
		ledgerItem("a1-mid", 3, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Let me check the files first."}),
		ledgerItem("tu1", 4, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "x1", ToolName: "bash", ToolInput: json.RawMessage(`{"command":"ls"}`)}),
		ledgerItem("tr1", 5, 0, true, proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "x1", Text: "README.md"}),
		ledgerItem("a1", 6, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Checklist ready."}),
		ledgerItem("u-relay", 7, 0, true, proto.Item{Role: "user", Kind: proto.KindText, From: "other", Text: "relayed"}),
		ledgerItem("tu-r", 8, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "x2", ToolName: "bash", ToolInput: json.RawMessage(`{}`)}),
		ledgerItem("a-r", 9, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "relay reply"}),
		ledgerItem("u2", 10, 0, true, proto.Item{Role: "user", Kind: proto.KindText, ClientMsgID: "c2", Text: "And the rollback plan?"}),
		ledgerItem("tu3", 11, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "x3", ToolName: "read", ToolInput: json.RawMessage(`{"path":"ROLLBACK.md"}`)}),
		ledgerItem("tr3", 12, 0, false, proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "x3", Text: "cut", FullSize: 200000}),
		ledgerItem("a2", 13, 0, false, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "cut reply", FullSize: 70000}),
		ledgerItem("u3", 14, 0, true, proto.Item{Role: "user", Kind: proto.KindText, ClientMsgID: "c3", Text: "Thanks."}),
		ledgerItem("img", 15, 0, true, proto.Item{Role: "assistant", Kind: proto.KindImage}),
		ledgerItem("a3", 16, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Anytime."}),
	}
	res := projectOwner(t, "user", items...)

	wantCounts := map[string]int{
		assistantshare.OmissionContextSnapshot:      1,
		assistantshare.OmissionToolOutput:           8,
		assistantshare.OmissionRelayedTurn:          1,
		assistantshare.OmissionIncompleteOrUnclosed: 1,
	}
	if got := res.OmissionCounts(); !maps.Equal(got, wantCounts) {
		t.Fatalf("omission counts = %+v, want %+v", got, wantCounts)
	}
	wantOrder := []string{assistantshare.OmissionContextSnapshot, assistantshare.OmissionToolOutput, assistantshare.OmissionRelayedTurn, assistantshare.OmissionIncompleteOrUnclosed}
	if got := res.Omissions(); strings.Join(got, ",") != strings.Join(wantOrder, ",") || res.Omitted() != 11 {
		t.Fatalf("omissions = %v (omitted %d), want %v (11)", got, res.Omitted(), wantOrder)
	}

	type pinned struct {
		identity  string
		firstSeen int64
		role      devicewire.PublicShareRole
		text      string
	}
	ident := func(s string) string {
		sum := sha256.Sum256([]byte(s))
		return hex.EncodeToString(sum[:])
	}
	want := []pinned{
		{ident("user:seg:1:u1"), 1, devicewire.PublicShareRoleUser, "Summarize the deployment checklist."},
		{ident("asst:seg:1:a1"), 6, devicewire.PublicShareRoleAssistant, "Checklist ready."},
		{ident("user:seg:1:u2"), 10, devicewire.PublicShareRoleUser, "And the rollback plan?"},
		{ident("user:seg:1:u3"), 14, devicewire.PublicShareRoleUser, "Thanks."},
		{ident("asst:seg:1:a3"), 16, devicewire.PublicShareRoleAssistant, "Anytime."},
	}
	msgs := res.Messages()
	if len(msgs) != len(want) {
		t.Fatalf("got %d messages, want %d: %+v", len(msgs), len(want), msgs)
	}
	for i, w := range want {
		m := msgs[i]
		if m.Identity != w.identity || m.FirstSeen != w.firstSeen || m.Message.Role != w.role || m.Message.Text != w.text {
			t.Fatalf("msg[%d] = %+v, want %+v", i, m, w)
		}
	}
	// Only the new field differs: the first reply carries its work, the cut turn's call and the image carry nothing.
	if e := msgs[1].Message.Execution; len(e) != 2 || e[0].Text != "Let me check the files first." || e[1].Name != "bash" {
		t.Fatalf("first reply execution = %+v", e)
	}
	if len(msgs[4].Message.Execution) != 0 {
		t.Fatalf("last reply execution = %+v", msgs[4].Message.Execution)
	}
	f := res.Frontier()
	if f.WindowLogicalSeq() != int64(len(items)+100) || len(f.FirstSeen()) != len(want) || f.SegmentCount() != 1 {
		t.Fatalf("frontier = window %d, first seen %d, segments %d", f.WindowLogicalSeq(), len(f.FirstSeen()), f.SegmentCount())
	}
	if res.EmptyAfterFilter() || res.Reason() != "" {
		t.Fatalf("empty=%v reason=%q", res.EmptyAfterFilter(), res.Reason())
	}
}

func TestProjectIncrementalRefreshBuildsWorkOnlyForNewReplies(t *testing.T) {
	turn := func(n string, seq int) []assistantshare.LedgerItem {
		return []assistantshare.LedgerItem{
			ledgerItem("u"+n, seq, 0, true, proto.Item{Role: "user", Kind: proto.KindText, Text: "question " + n}),
			ledgerItem("tu"+n, seq+1, 0, true, proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "t" + n, ToolName: "tool_" + n, ToolInput: json.RawMessage(`{}`)}),
			ledgerItem("tr"+n, seq+1, 1, true, proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: "t" + n, Text: "result " + n}),
			ledgerItem("a"+n, seq+2, 0, true, proto.Item{Role: "assistant", Kind: proto.KindText, Text: "answer " + n}),
		}
	}
	first := turn("1", 1)
	input := func(committed int, items []assistantshare.LedgerItem) assistantshare.ConversationInput {
		return assistantshare.NewConversationInput("m1", "conv-incr").
			WithOrigin("user").
			WithLogicalState(1, 0, false, false, true).
			WithSegments(segmentWith(1, "seg-1", "m1", "phys-1", "hist-1", 0, committed, nil, true, items...))
	}
	initial := assistantshare.Project(input(3, first), nil)
	if msgs := initial.Messages(); len(msgs) != 2 || len(msgs[1].Message.Execution) != 1 {
		t.Fatalf("initial = %+v", msgs)
	}
	prev := initial.Frontier()
	refreshed := assistantshare.Project(input(6, append(append([]assistantshare.LedgerItem(nil), first...), turn("2", 4)...)), &prev)
	msgs := refreshed.Messages()
	if !refreshed.Complete() || len(msgs) != 4 {
		t.Fatalf("refresh = complete %v reason %q msgs %+v", refreshed.Complete(), refreshed.Reason(), msgs)
	}
	if msgs[1].Identity != initial.Messages()[1].Identity || len(msgs[1].Message.Execution) != 0 {
		t.Fatalf("already-seen reply rebuilt its work: %+v", msgs[1])
	}
	if e := msgs[3].Message.Execution; len(e) != 1 || e[0].Name != "tool_2" {
		t.Fatalf("new reply execution = %+v", e)
	}
}
