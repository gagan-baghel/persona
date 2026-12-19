package transcript

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/devicewire"
)

func TestShareSanitizerBeforeDisplayClipping(t *testing.T) {
	secret := "PRIVATE-BLOCK-SECRET"
	input := strings.Repeat("x", ShareDisplayLimit-40) + "-----BEGIN RSA PRIVATE KEY-----\n" + strings.Repeat(secret, 4000)
	sanitized, err := SanitizeShareText(input)
	if err != nil {
		t.Fatal(err)
	}
	shown := ShareDisplayText(sanitized)
	if strings.Contains(shown, secret) || strings.Contains(shown, "BEGIN RSA") {
		t.Fatal("private-key block escaped redaction before clipping")
	}
	for _, text := range []string{"Authorization: Bearer synthetic-secret", `password="synthetic-password"`, "https://me:synthetic-password@example.test/?token=synthetic-token", "sk-abcdefghijklmnopqrstuvwxyz123456"} {
		clean, err := SanitizeShareText(text)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(clean, "synthetic-secret") || strings.Contains(clean, "synthetic-password") || strings.Contains(clean, "synthetic-token") || strings.Contains(clean, "sk-abcdef") {
			t.Fatalf("credential retained: %s", clean)
		}
	}
	raw := json.RawMessage(`{"outer":{"password":"synthetic-secret","text":"Authorization: Bearer synthetic-token"}}`)
	clean, err := SanitizeShareArguments(raw)
	if err != nil || strings.Contains(clean, "synthetic-secret") || strings.Contains(clean, "synthetic-token") {
		t.Fatalf("arguments: %s %v", clean, err)
	}
	if _, err := SanitizeShareText(strings.Repeat("x", ShareMessageLimit+1)); err == nil {
		t.Fatal("oversized component accepted")
	}
}
func shareSyntheticHistory() []byte {
	return []byte(`{"type":"user","uuid":"u1","origin":{"kind":"human"},"message":{"role":"user","content":"Synthetic input"}}
{"type":"assistant","uuid":"a1","parentUuid":"u1","message":{"role":"assistant","content":[{"type":"text","text":"Synthetic narration"},{"type":"tool_use","id":"t1","name":"Read","input":{"password":"synthetic-secret","content":"Synthetic argument"}}]}}
{"type":"user","uuid":"r1","parentUuid":"a1","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"Synthetic result"}]}}
{"type":"assistant","uuid":"a2","parentUuid":"r1","message":{"role":"assistant","content":[{"type":"text","text":"Synthetic final answer"}]}}
{"type":"system","subtype":"turn_duration","uuid":"end1","parentUuid":"a2"}
`)
}
func TestShareProjectionCompleteUnclippedAndProvenance(t *testing.T) {
	data := shareSyntheticHistory()
	out, err := ProjectShareBytes(context.Background(), data, "synthetic-source", "synthetic-incarnation", nil)
	if err != nil || !out.Complete || len(out.Messages) != 2 {
		t.Fatalf("projection: %+v %v", out, err)
	}
	if out.Messages[0].Message.Role != devicewire.PublicShareRoleUser || out.Messages[0].Message.Text != "Synthetic input" {
		t.Fatalf("user message: %+v", out.Messages[0].Message)
	}
	answer := out.Messages[1].Message
	if answer.Text != "Synthetic final answer" || len(answer.Execution) != 2 {
		t.Fatalf("answer: %+v", answer)
	}
	if strings.Contains(answer.Execution[0].Arguments, "synthetic-secret") {
		t.Fatal("tool secret leaked")
	}
	unknown := strings.Replace(string(data), `"origin":{"kind":"human"},`, "", 1)
	plain, err := ProjectShareBytes(context.Background(), []byte(unknown), "synthetic-source", "synthetic-incarnation", nil)
	if err != nil || len(plain.Messages) != 2 || plain.Omitted != 0 {
		t.Fatalf("user without origin: %+v %v", plain, err)
	}
	if plain.Messages[0].Message.Role != devicewire.PublicShareRoleUser || plain.Messages[0].Message.Text != "Synthetic input" {
		t.Fatalf("expected ordinary user message without origin, got %+v", plain.Messages[0].Message)
	}
	peer := strings.Replace(string(data), `"kind":"human"`, `"kind":"peer"`, 1)
	peerOut, err := ProjectShareBytes(context.Background(), []byte(peer), "synthetic-source", "synthetic-incarnation", nil)
	if err != nil || len(peerOut.Messages) != 2 || peerOut.Omitted != 0 {
		t.Fatalf("peer input should be included as ordinary user message: %+v %v", peerOut, err)
	}
	if peerOut.Messages[0].Message.Role != devicewire.PublicShareRoleUser || peerOut.Messages[0].Message.Text != "Synthetic input" {
		t.Fatalf("peer user message mismatch: %+v", peerOut.Messages[0].Message)
	}
}

func TestShareClaudeInterruptedUnverifiedRelayedRunningAndIncompleteTool(t *testing.T) {
	oversized := strings.Repeat("a", ShareMessageLimit+10)
	data := []byte(strings.Join([]string{
		// Local CLI noise skipped cleanly without creating omissions.
		`{"type":"user","uuid":"c0","message":{"role":"user","content":"<command-name>/model</command-name>"}}`,
		`{"type":"user","uuid":"c1","message":{"role":"user","content":"<local-command-stdout>Set model</local-command-stdout>"}}`,
		// Verified human prompt followed by a turn with 1 good tool + 1 oversized tool, interrupted by Esc.
		`{"type":"user","uuid":"u1","origin":{"kind":"human"},"message":{"role":"user","content":"Start task"}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","message":{"role":"assistant","content":[{"type":"text","text":"Working on it"},{"type":"tool_use","id":"ok1","name":"Read","input":{"path":"/a"}},{"type":"tool_use","id":"big1","name":"Read","input":{"path":"/b"}}]}}`,
		`{"type":"user","uuid":"r1","parentUuid":"a1","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"ok1","content":"ok"},{"type":"tool_result","tool_use_id":"big1","content":"` + oversized + `"}]}}`,
		`{"type":"user","uuid":"int1","parentUuid":"r1","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user]"}]}}`,
		// Unverified prompt (no origin) followed by a turn interrupted by another prompt.
		`{"type":"user","uuid":"u2","parentUuid":"int1","message":{"role":"user","content":"Second prompt"}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"u2","message":{"role":"assistant","content":[{"type":"text","text":"Partial answer two"}]}}`,
		// Peer input is included as an ordinary user message; automated task-notification stays omitted.
		`{"type":"user","uuid":"p1","parentUuid":"a2","isMeta":true,"origin":{"kind":"peer","name":"assistant","body":"Peer message"},"message":{"role":"user","content":"<cross-session-message from-name=\"assistant\">Peer message</cross-session-message>"}}`,
		`{"type":"user","uuid":"n1","parentUuid":"p1","origin":{"kind":"task-notification"},"message":{"role":"user","content":"<task-notification>done</task-notification>"}}`,
		// Genuinely still-running trailing turn stays omitted as unfinished_turn.
		`{"type":"user","uuid":"u3","parentUuid":"n1","origin":{"kind":"human"},"message":{"role":"user","content":"Third prompt"}}`,
		`{"type":"assistant","uuid":"a3","parentUuid":"u3","message":{"role":"assistant","content":[{"type":"text","text":"Still streaming"}]}}`,
	}, "\n") + "\n")

	out, err := ProjectShareBytes(context.Background(), data, "synthetic-claude", "inc-1", nil)
	if err != nil || !out.Complete {
		t.Fatalf("projection failed: %+v %v", out, err)
	}
	// Expected chronological order:
	// 0: u1 ("Start task")
	// 1: a1 ("Working on it", 1 surviving tool execution)
	// 2: u2 ("Second prompt")
	// 3: a2 ("Partial answer two")
	// 4: p1 ("Peer message", ordinary user role)
	// 5: u3 ("Third prompt")
	if len(out.Messages) != 6 {
		t.Fatalf("messages = %d, want 6: %+v", len(out.Messages), out.Messages)
	}
	if out.Messages[0].Message.Role != devicewire.PublicShareRoleUser || out.Messages[0].Message.Text != "Start task" {
		t.Fatalf("msg 0 mismatch: %+v", out.Messages[0].Message)
	}
	if out.Messages[1].Message.Text != "Working on it" || len(out.Messages[1].Message.Execution) != 1 {
		t.Fatalf("msg 1 mismatch: %+v", out.Messages[1].Message)
	}
	if out.Messages[2].Message.Role != devicewire.PublicShareRoleUser || out.Messages[2].Message.Text != "Second prompt" {
		t.Fatalf("msg 2 mismatch: %+v", out.Messages[2].Message)
	}
	if out.Messages[3].Message.Text != "Partial answer two" {
		t.Fatalf("msg 3 mismatch: %+v", out.Messages[3].Message)
	}
	if out.Messages[4].Message.Role != devicewire.PublicShareRoleUser || out.Messages[4].Message.Text != "Peer message" {
		t.Fatalf("msg 4 mismatch: %+v", out.Messages[4].Message)
	}
	if out.Messages[5].Message.Role != devicewire.PublicShareRoleUser || out.Messages[5].Message.Text != "Third prompt" {
		t.Fatalf("msg 5 mismatch: %+v", out.Messages[5].Message)
	}
	wantCounts := map[string]int{
		"component_limit": 1,
		"unattended_turn": 1,
		"unfinished_turn": 1,
	}
	for k, want := range wantCounts {
		if out.OmissionCounts[k] != want {
			t.Fatalf("omission_counts[%q] = %d, want %d (all=%v)", k, out.OmissionCounts[k], want, out.OmissionCounts)
		}
	}
	if out.OmissionCounts["relayed_turn"] != 0 {
		t.Fatalf("unexpected relayed_turn omissions: %v", out.OmissionCounts)
	}
	raw, _ := json.Marshal(out.Messages)
	for _, forbidden := range []string{"task-notification", "Still streaming", "/model", "cross-session-message"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("forbidden text %q leaked: %s", forbidden, raw)
		}
	}
}
func TestShareProjectionEOFAndRewriteFrontiers(t *testing.T) {
	ctx := context.Background()
	base := shareSyntheticHistory()
	partial := []byte(`{"type":"user","uuid":"u2","origin":{"kind":"human"},"message":{"role":"user","content":"Old partial`)
	observed := append(append([]byte{}, base...), partial...)
	first, err := ProjectShareBytes(ctx, observed, "source", "incarnation", nil)
	if err != nil || !first.Complete {
		t.Fatal(err, first.Reason)
	}
	appended := append(append([]byte{}, observed...), []byte(" row\"}}\n")...)
	next, err := ProjectShareBytes(ctx, appended, "source", "incarnation", &first.Frontier)
	if err != nil || !next.Complete {
		t.Fatal(err, next.Reason)
	}
	last := next.Messages[len(next.Messages)-1]
	if last.FirstSeen >= first.Frontier.EOF {
		t.Fatal("old partial row became future content")
	}
	rewrite := append([]byte{}, appended...)
	rewrite[20] = 'X'
	failed, err := ProjectShareBytes(ctx, rewrite, "source", "incarnation", &next.Frontier)
	if err != nil || failed.Complete || failed.Reason != "source_changed" {
		t.Fatal("same-length rewrite accepted")
	}
	failed, _ = ProjectShareBytes(ctx, appended, "replacement", "incarnation", &next.Frontier)
	if failed.Complete {
		t.Fatal("source replacement accepted")
	}
}
func TestSharePrivateKeyAcrossAssistantSegments(t *testing.T) {
	data := strings.Replace(string(shareSyntheticHistory()), "Synthetic narration", "-----BEGIN RSA PRIVATE KEY-----", 1)
	data = strings.Replace(data, "Synthetic final answer", "SyntheticSecretSuffix", 1)
	out, err := ProjectShareBytes(context.Background(), []byte(data), "synthetic-source", "synthetic-incarnation", nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out.Messages)
	if strings.Contains(string(raw), "SyntheticSecretSuffix") {
		t.Fatal("cross-segment private-key suffix published")
	}
}

// TestShareProjectionResultlessToolStaysPublishable reproduces the public share
// page failure for a genuinely pending call: an Agent turn closed by an interrupt
// while a tool call has no result record used to publish the tool with an omitted
// "results" field (omitempty), and the strict viewer of the time rejected that
// shape for the whole page. The call stays in the projection with zero results
// and the wire now always encodes the array. A completed result with no
// publishable text (image-only or empty content) is covered by the Codex test.
func TestShareProjectionResultlessToolStaysPublishable(t *testing.T) {
	data := []byte(strings.Join([]string{
		`{"type":"user","uuid":"u1","origin":{"kind":"human"},"message":{"role":"user","content":"Run the long test suite"}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","message":{"role":"assistant","content":[{"type":"text","text":"Starting the tests."},{"type":"tool_use","id":"run1","name":"Bash","input":{"command":"npm test -- --run"}}]}}`,
		// The turn is interrupted before the tool result is recorded.
		`{"type":"user","uuid":"int1","parentUuid":"a1","message":{"role":"user","content":"[Request interrupted by user]"}}`,
		`{"type":"user","uuid":"u2","origin":{"kind":"human"},"message":{"role":"user","content":"Never mind, show the summary"}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"u2","message":{"role":"assistant","content":[{"type":"text","text":"The interrupted run produced no result."}]}}`,
		`{"type":"system","subtype":"turn_duration","uuid":"end2","parentUuid":"a2"}`,
	}, "\n") + "\n")

	out, err := ProjectShareBytes(context.Background(), data, "synthetic-resultless", "inc-1", nil)
	if err != nil || !out.Complete {
		t.Fatalf("projection failed: %+v %v", out, err)
	}
	// Chronology: u1, a1 (the interrupted turn with the pending tool), u2, a2.
	if len(out.Messages) != 4 {
		t.Fatalf("messages = %d, want 4: %+v", len(out.Messages), out.Messages)
	}
	firstAnswer := out.Messages[1].Message
	if firstAnswer.Text != "Starting the tests." || len(firstAnswer.Execution) != 1 {
		t.Fatalf("interrupted turn mismatch: %+v", firstAnswer)
	}
	tool := firstAnswer.Execution[0]
	if tool.Kind != devicewire.ShareExecutionKindTool || tool.Name != "Bash" {
		t.Fatalf("execution[0] = %+v, want the pending Bash tool", tool)
	}
	if len(tool.Results) != 0 {
		t.Fatalf("pending tool results = %d, want zero entries", len(tool.Results))
	}
	// The published wire bytes must carry an explicit empty results array:
	// the public viewer accepts a tool only with a results array.
	raw, err := json.Marshal(firstAnswer)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Execution []struct {
			Kind    string `json:"kind"`
			Name    string `json:"name"`
			Results []any  `json:"results"`
		} `json:"execution"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatalf("wire not JSON: %v", err)
	}
	if len(wire.Execution) != 1 || wire.Execution[0].Results == nil {
		t.Fatalf("wire execution must include a results array: %s", raw)
	}
	if len(wire.Execution[0].Results) != 0 {
		t.Fatalf("wire results = %v, want []", wire.Execution[0].Results)
	}
}

func TestShareCodexCompleteEventsAndFrontier(t *testing.T) {
	data := []byte(`{"type":"session_meta","payload":{"id":"synthetic-thread"}}
{"type":"event_msg","payload":{"type":"task_started","turn_id":"synthetic-turn"}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","id":"u1","content":[{"type":"text","text":"Ambiguous input"}]}}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","id":"a1","content":[{"type":"text","text":"Synthetic result"}]}}}
{"type":"event_msg","payload":{"type":"task_complete","turn_id":"synthetic-turn"}}
`)
	out, err := ProjectShareBytes(context.Background(), data, "synthetic-source", "synthetic-incarnation", nil)
	if err != nil || !out.Complete || len(out.Messages) != 2 ||
		out.Messages[0].Message.Role != devicewire.PublicShareRoleUser ||
		out.Messages[0].Message.Text != "Ambiguous input" ||
		out.Messages[1].Message.Text != "Synthetic result" ||
		out.Omitted != 0 {
		t.Fatalf("Codex complete events: %+v %v", out, err)
	}
	rewritten := append([]byte(nil), data...)
	rewritten[10] = 'X'
	bad, _ := ProjectShareBytes(context.Background(), rewritten, "synthetic-source", "synthetic-incarnation", &out.Frontier)
	if bad.Complete {
		t.Fatal("Codex rewrite accepted")
	}
}

func TestShareCodexModernMetadataInterruptedAndFileChange(t *testing.T) {
	oversized := strings.Repeat("q", ShareMessageLimit+10)
	data := []byte(strings.Join([]string{
		`{"timestamp":"2026-02-01T00:00:00Z","type":"session_meta","payload":{"id":"synthetic-thread"}}`,
		`{"timestamp":"2026-02-01T00:00:01Z","type":"world_state","payload":{}}`,
		`{"timestamp":"2026-02-01T00:00:01Z","type":"token_usage_record","payload":{}}`,
		`{"timestamp":"2026-02-01T00:00:01Z","type":"compacted","payload":{}}`,
		`{"timestamp":"2026-02-01T00:00:02Z","type":"event_msg","payload":{"type":"thread_settings_applied"}}`,
		`{"timestamp":"2026-02-01T00:00:02Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t1"}}`,
		`{"timestamp":"2026-02-01T00:00:03Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","id":"u1","content":[{"type":"text","text":"Check file"}]}}}`,
		`{"timestamp":"2026-02-01T00:00:04Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"FileChange","id":"fc1","changes":{"/workspace/a.txt":{"type":"update","unified_diff":"+ok"}}}}}`,
		`{"timestamp":"2026-02-01T00:00:04Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"cmd1","command":["echo"],"aggregated_output":"` + oversized + `"}}}`,
		`{"timestamp":"2026-02-01T00:00:05Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","id":"a1","content":[{"type":"Text","text":"Updated a.txt"}]}}}`,
		`{"timestamp":"2026-02-01T00:00:06Z","type":"event_msg","payload":{"type":"turn_aborted","turn_id":"t1"}}`,
		// Heartbeat prompt stays omitted as unattended_turn.
		`{"timestamp":"2026-02-01T00:01:00Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t2"}}`,
		`{"timestamp":"2026-02-01T00:01:01Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","id":"u2","content":[{"type":"text","text":"<heartbeat><automation_id>auto1</automation_id><current_time_iso>2026-02-01T00:01:00Z</current_time_iso><instructions>check status</instructions></heartbeat>"}]}}}`,
		`{"timestamp":"2026-02-01T00:01:02Z","type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","id":"a2","content":[{"type":"Text","text":"Still running"}]}}}`,
	}, "\n") + "\n")

	out, err := ProjectShareBytes(context.Background(), data, "synthetic-codex-rich", "inc-1", nil)
	if err != nil || !out.Complete {
		t.Fatalf("codex rich projection failed: %+v %v", out, err)
	}
	if len(out.Messages) != 2 {
		t.Fatalf("messages = %d, want 2 (u1 + interrupted a1): %+v", len(out.Messages), out.Messages)
	}
	if out.Messages[0].Message.Role != devicewire.PublicShareRoleUser || out.Messages[0].Message.Text != "Check file" {
		t.Fatalf("u1 mismatch: %+v", out.Messages[0].Message)
	}
	if out.Messages[1].Message.Text != "Updated a.txt" || len(out.Messages[1].Message.Execution) != 1 || out.Messages[1].Message.Execution[0].Name != "Edit" {
		t.Fatalf("a1 mismatch: %+v", out.Messages[1].Message)
	}
	if !out.Messages[0].Timestamp.Before(out.Messages[1].Timestamp) {
		t.Fatalf("expected user timestamp (%v) before assistant timestamp (%v)", out.Messages[0].Timestamp, out.Messages[1].Timestamp)
	}
	wantCounts := map[string]int{
		"component_limit": 1,
		"unattended_turn": 1,
		"unfinished_turn": 1,
	}
	for k, want := range wantCounts {
		if out.OmissionCounts[k] != want {
			t.Fatalf("omission_counts[%q] = %d, want %d (all=%v)", k, out.OmissionCounts[k], want, out.OmissionCounts)
		}
	}
}

func TestShareCodexMcpTextOnly(t *testing.T) {
	data := []byte(`{"type":"event_msg","payload":{"type":"task_started","turn_id":"turn"}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"McpToolCall","id":"mcp","server":"example","tool":"lookup","arguments":{},"result":{"content":[{"type":"text","text":"Synthetic result"},{"type":"image","data":"SyntheticImageBytes","mimeType":"image/png"}],"rawPayload":"SyntheticRawPayload"}}}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","id":"answer","content":[{"type":"text","text":"Done"}]}}}
{"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn"}}
`)
	out, err := ProjectShareBytes(context.Background(), data, "synthetic-source", "synthetic-incarnation", nil)
	if err != nil || !out.Complete || len(out.Messages) != 1 {
		t.Fatalf("share projection: %+v %v", out, err)
	}
	work := out.Messages[0].Message.Execution
	if len(work) != 1 || len(work[0].Results) != 1 || work[0].Results[0].Text != "Synthetic result" {
		t.Fatalf("MCP text export: %+v", work)
	}
	encoded, err := json.Marshal(out.Messages)
	if err != nil || strings.Contains(string(encoded), "SyntheticImageBytes") || strings.Contains(string(encoded), "SyntheticRawPayload") {
		t.Fatalf("image or raw payload exported: %s %v", encoded, err)
	}
}

// TestShareCodexMcpNonTextResultCompleted separates a completed MCP call whose
// result has no publishable text (image-only or empty content) from a call with
// no result record at all. The former keeps one empty-text result entry so
// readers show it as completed; the latter has zero entries and is "not
// finished".
func TestShareCodexMcpNonTextResultCompleted(t *testing.T) {
	cases := []struct {
		name          string
		item          string
		wantResults   int
		wantEmptyText bool
		wantWire      string
	}{
		{
			name:          "image-only result is completed-empty",
			item:          `{"type":"McpToolCall","id":"mcp-img","server":"example","tool":"frame","arguments":{},"result":{"content":[{"type":"image","data":"SyntheticImageBytes","mimeType":"image/png"}]}}`,
			wantResults:   1,
			wantEmptyText: true,
			wantWire:      `"results":[{"text":""}]`,
		},
		{
			name:          "empty content array is completed-empty",
			item:          `{"type":"McpToolCall","id":"mcp-empty","server":"example","tool":"lookup","arguments":{},"result":{"content":[]}}`,
			wantResults:   1,
			wantEmptyText: true,
			wantWire:      `"results":[{"text":""}]`,
		},
		{
			name:        "no result record is pending",
			item:        `{"type":"McpToolCall","id":"mcp-pending","server":"example","tool":"lookup","arguments":{}}`,
			wantResults: 0,
			wantWire:    `"results":[]`,
		},
		{
			name:          "error-only failed call is completed-empty",
			item:          `{"type":"McpToolCall","id":"mcp-err","server":"example","tool":"lookup","arguments":{},"status":"failed","error":{"message":"synthetic boom"}}`,
			wantResults:   1,
			wantEmptyText: true,
			wantWire:      `"results":[{"text":""}]`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(`{"type":"event_msg","payload":{"type":"task_started","turn_id":"turn"}}
{"type":"event_msg","payload":{"type":"item_completed","item":` + tc.item + `}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","id":"answer","content":[{"type":"text","text":"Done"}]}}}
{"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn"}}
`)
			out, err := ProjectShareBytes(context.Background(), data, "synthetic-source", "synthetic-incarnation", nil)
			if err != nil || !out.Complete || len(out.Messages) != 1 {
				t.Fatalf("projection: %+v %v", out, err)
			}
			work := out.Messages[0].Message.Execution
			if len(work) != 1 {
				t.Fatalf("execution = %+v", work)
			}
			got := work[0].Results
			if len(got) != tc.wantResults {
				t.Fatalf("results len = %d, want %d (%+v)", len(got), tc.wantResults, got)
			}
			if tc.wantEmptyText && (len(got) != 1 || got[0].Text != "") {
				t.Fatalf("completed-no-text marker = %+v, want one empty-text result", got)
			}
			encoded, err := json.Marshal(out.Messages)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), "SyntheticImageBytes") {
				t.Fatalf("image bytes exported: %s", encoded)
			}
			if !strings.Contains(string(encoded), tc.wantWire) {
				t.Fatalf("wire bytes %s must contain %s", encoded, tc.wantWire)
			}
		})
	}
}

func TestShareCodexRejectsWrongResultTypes(t *testing.T) {
	for _, test := range []struct {
		name string
		item string
	}{
		{"MCP string", `{"type":"McpToolCall","id":"mcp","result":"opaque"}`},
		{"MCP wrong shape", `{"type":"McpToolCall","id":"mcp","result":{"content":"bad"}}`},
		{"generated string", `{"type":"Extension","kind":"image_gen.generation","id":"generated","savedPath":"/home/example/picture.png","result":"<base64>"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := []byte(`{"type":"event_msg","payload":{"type":"task_started","turn_id":"turn"}}
{"type":"event_msg","payload":{"type":"item_completed","item":` + test.item + `}}
{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","id":"answer","content":[{"type":"text","text":"Done"}]}}}
{"type":"event_msg","payload":{"type":"task_complete","turn_id":"turn"}}
`)
			out, err := ProjectShareBytes(context.Background(), data, "synthetic-source", "synthetic-incarnation", nil)
			if err != nil || out.Complete || out.Reason != "source_incomplete" || len(out.Messages) != 0 {
				t.Fatalf("malformed rollout published: %+v %v", out, err)
			}
		})
	}
}

func TestSharePendingCompletionRetainsFirstSeen(t *testing.T) {
	ctx := context.Background()
	pending := []byte(`{"type":"assistant","uuid":"pending","message":{"role":"assistant","content":[{"type":"text","text":"Pending result"}]}}
`)
	first, _ := ProjectShareBytes(ctx, pending, "source", "incarnation", nil)
	if len(first.Messages) != 0 {
		t.Fatal("pending result published")
	}
	next, _ := ProjectShareBytes(ctx, append(pending, []byte(`{"type":"system","subtype":"turn_duration","uuid":"end","parentUuid":"pending"}`+"\n")...), "source", "incarnation", &first.Frontier)
	if len(next.Messages) != 1 || next.Messages[0].FirstSeen != 0 {
		t.Fatal("completion used completion position")
	}
	var _ *devicewire.ShareFrontier = &next.Frontier
}

func TestShareSanitizerCommonCredentialFormats(t *testing.T) {
	// Synthetic values only: each must lose its secret part, keeping the name.
	leaks := map[string]string{
		"OPENAI_API_KEY=abc123def456ghi789":                                                  "abc123def456ghi789",
		"AWS_SECRET_ACCESS_KEY=wJalrXUtnFEMIK7MDENGbPxRfiCYEX":                               "wJalrXUtnFEMIK7MDENGbPxRfiCYEX",
		"DB_PASSWORD=hunter2hunter2":                                                         "hunter2hunter2",
		"export PGPASSWORD=s3cretvalue":                                                      "s3cretvalue",
		"GITHUB_TOKEN=plain-looking-token-value":                                             "plain-looking-token-value",
		"token: tok_live_synthetic_value":                                                    "tok_live_synthetic_value",
		"client_secret=synthetic-client-secret":                                              "synthetic-client-secret",
		"Authorization: Basic dXNlcjpzeW50aGV0aWM=":                                          "dXNlcjpzeW50aGV0aWM=",
		"password: correct horse battery staple":                                             "battery staple",
		"postgres://app:Sup3rS3cret@db.example.test/app":                                     "Sup3rS3cret",
		"redis://:redispass@cache.example.test:6379":                                         "redispass",
		"slack xoxb-1234567890-synthetic-value":                                              "xoxb-1234567890",
		"https://bucket.example.test/o?X-Amz-Signature=abcdef0123&X-Amz-Credential=AKID":     "abcdef0123",
		"curl -u admin:synthetic-pw https://api.example.test":                                "synthetic-pw",
		"-----BEGIN PGP PRIVATE KEY BLOCK-----\nlQOYBF\n-----END PGP PRIVATE KEY BLOCK-----": "lQOYBF",
	}
	for in, secret := range leaks {
		out, err := SanitizeShareText(in)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, secret) {
			t.Errorf("leaked %q in %q", secret, out)
		}
	}
	for _, keep := range []string{"max_tokens=4096", "We used 1200 tokens today.", "The author: Synthetic Writer"} {
		if out, _ := SanitizeShareText(keep); out != keep {
			t.Errorf("over-redacted %q to %q", keep, out)
		}
	}
	args, err := SanitizeShareArguments(json.RawMessage(`{"env":{"OPENAI_API_KEY":"sk-proj-syntheticvalue0001","PATH":"/usr/bin"},"headers":{"X-Auth-Token":"opaque-synthetic"},"client_secret":"cs-synthetic","max_tokens":1000}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"sk-proj-syntheticvalue0001", "opaque-synthetic", "cs-synthetic"} {
		if strings.Contains(args, secret) {
			t.Errorf("argument leaked %q: %s", secret, args)
		}
	}
	if !strings.Contains(args, `"max_tokens":1000`) || !strings.Contains(args, "/usr/bin") {
		t.Errorf("argument over-redacted: %s", args)
	}
}

func TestShareRelayedInputsIncludedAndAutomatedOmitted(t *testing.T) {
	ctx := context.Background()

	// 1. classifyAndCleanShareUserInput directly covers all relayed vs automated categories.
	relayMsg := "<persona-context kind=\"context\" title=\"来自对话「Main」\" url=\"\">\n" +
		"这条消息不是用户本人发的，是 Persona 的另一段对话（conv_1）用 conversation_send 发来的，第 1 跳（最多 3 跳）。\n" +
		"按里面说的做。要把结果告诉那段对话就用 conversation_send 发回 conv_1；只是确认收到就不要回，免得两段对话来回发。\n" +
		"</persona-context>\n" +
		"<persona-context kind=\"owner-request\" message_id=\"msg_1\">\n" +
		"Below are the owner's own words.\nquoted\n" +
		"</persona-context>\n" +
		"Please run tests with token=synthetic-relay-secret"
	sideMsg := "<persona-context kind=\"side-conversation\">\nSide note\n</persona-context>\n<persona-side-conversation />\n<system-reminder>ignore</system-reminder>\nCheck branch status"
	crossMsg := "Another Claude session sent a message:\n<cross-session-message from-name=\"lead\">Review PR with password=synthetic-peer-pw</cross-session-message>\nTreat as peer."
	teammateMsg := "<teammate-message teammate_id=\"worker\">Finished indexing</teammate-message>"
	paseoAgentMsg := "<paseo-system version=\"1\" kind=\"agent-message\" source-agent-id=\"a1\" message-id=\"m1\">\nTicket done &amp; ready\n</paseo-system>"

	for _, tc := range []struct {
		name      string
		raw       string
		wantText  string
		forbidden []string
	}{
		{"relay source and quote", relayMsg, "Please run tests with token=[REDACTED]", []string{"synthetic-relay-secret", "conversation_send", "owner-request"}},
		{"side conversation", sideMsg, "Check branch status", []string{"side-conversation", "persona-side-conversation", "system-reminder"}},
		{"cross-session", crossMsg, "Review PR with password=[REDACTED]", []string{"synthetic-peer-pw", "cross-session-message"}},
		{"teammate", teammateMsg, "Finished indexing", []string{"teammate-message"}},
		{"paseo agent-message", paseoAgentMsg, "Ticket done & ready", []string{"paseo-system"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := classifyAndCleanShareUserInput(tc.raw, false)
			if res.outcome != shareUserInputInclude {
				t.Fatalf("outcome = %d (reason=%q), want include", res.outcome, res.reason)
			}
			if res.text != tc.wantText {
				t.Fatalf("text = %q, want %q", res.text, tc.wantText)
			}
			for _, f := range tc.forbidden {
				if strings.Contains(res.text, f) {
					t.Fatalf("forbidden %q leaked into %q", f, res.text)
				}
			}
		})
	}

	// Automated non-conversational inputs stay omitted.
	superviseRound := "📋 督办：你派出去的任务有 1 个要你处理\n这是 Persona 的督办消息\n<persona-supervision level=\"triage\" />\n<persona-supervision-round />\ncheck progress"
	for _, tc := range []struct {
		name       string
		raw        string
		wantReason string
	}{
		{"supervision round", superviseRound, "unattended_turn"},
		{"task notification", "<task-notification><status>completed</status></task-notification>", "unattended_turn"},
		{"queued notice", queuedNoticePrefix + " queued while busy", "unattended_turn"},
		{"heartbeat", "<heartbeat><automation_id>a1</automation_id><current_time_iso>2026-02-01T00:00:00Z</current_time_iso><instructions>ping</instructions></heartbeat>", "unattended_turn"},
		{"approval card", "<persona-approval-result id=\"ix_1\">approved</persona-approval-result>", "card_or_approval"},
		{"action card", "<persona-action id=\"act_1\">run</persona-action>", "card_or_approval"},
		{"compaction summary", "<CONTEXT_SUMMARY>\nSummary text\n</CONTEXT_SUMMARY>", "compaction_summary"},
		{"paseo agent-notification", "<paseo-system version=\"1\" kind=\"agent-notification\" source-agent-id=\"a1\" message-id=\"n1\" event=\"finished\">\nAgent a1 (T1) finished.\n</paseo-system>", "unattended_turn"},
		{"paseo schedule", "<paseo-system>\nSchedule \"nightly\" fired (id=s1, run=r1).\nCheck status.\n</paseo-system>", "unattended_turn"},
	} {
		t.Run("omit "+tc.name, func(t *testing.T) {
			res := classifyAndCleanShareUserInput(tc.raw, false)
			if res.outcome != shareUserInputOmit || res.reason != tc.wantReason {
				t.Fatalf("got outcome=%d reason=%q, want omit/%q", res.outcome, res.reason, tc.wantReason)
			}
		})
	}

	// 2. Claude Code fixture claude-paseo.jsonl: includes Paseo agent-message envelopes (both user and queued_command)
	// as ordinary user messages while keeping agent-notification and schedule runs omitted as unattended_turn.
	paseoBytes, err := os.ReadFile("testdata/claude-paseo.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	paseoOut, err := ProjectShareBytes(ctx, paseoBytes, "paseo-fixture", "inc-1", nil)
	if err != nil || !paseoOut.Complete {
		t.Fatalf("claude-paseo projection failed: %+v %v", paseoOut, err)
	}
	if len(paseoOut.Messages) != 11 {
		t.Fatalf("claude-paseo messages = %d, want 11: %+v", len(paseoOut.Messages), paseoOut.Messages)
	}
	if paseoOut.OmissionCounts["unattended_turn"] != 4 || paseoOut.OmissionCounts["relayed_turn"] != 0 {
		t.Fatalf("claude-paseo omission_counts = %v, want unattended_turn=4 relayed_turn=0", paseoOut.OmissionCounts)
	}
	var foundTicket1, foundTicket2 bool
	for _, m := range paseoOut.Messages {
		if m.Message.Role == devicewire.PublicShareRoleUser && strings.Contains(m.Message.Text, "Ticket 01 is done, please review.") {
			foundTicket1 = true
		}
		if m.Message.Role == devicewire.PublicShareRoleUser && m.Message.Text == "Starting on Ticket 02." {
			foundTicket2 = true
		}
	}
	if !foundTicket1 || !foundTicket2 {
		t.Fatalf("expected Paseo agent-message envelopes included (ticket1=%v ticket2=%v): %+v", foundTicket1, foundTicket2, paseoOut.Messages)
	}

	// 3. Claude Code peer handback stays omitted as unattended_turn while normal peer (including queued_command) is included.
	claudePeer := []byte(strings.Join([]string{
		`{"type":"user","uuid":"p1","isMeta":true,"origin":{"kind":"peer","name":"assistant","body":"Handle auth"},"message":{"role":"user","content":"<cross-session-message from-name=\"assistant\">Handle auth</cross-session-message>"}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"p1","message":{"role":"assistant","content":[{"type":"text","text":"Auth handled."}]}}`,
		`{"type":"attachment","uuid":"q1","parentUuid":"a1","attachment":{"type":"queued_command","commandMode":"prompt","origin":{"kind":"peer","name":"assistant","body":"Also add unit tests"},"prompt":"Also add unit tests"}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"q1","message":{"role":"assistant","content":[{"type":"text","text":"Tests added."}]}}`,
		`{"type":"system","subtype":"turn_duration","uuid":"end1","parentUuid":"a2"}`,
		`{"type":"user","uuid":"h1","parentUuid":"end1","isMeta":true,"origin":{"kind":"peer","name":"worker","handback":true,"body":"Subagent report"},"message":{"role":"user","content":"Subagent report"}}`,
	}, "\n") + "\n")
	claudePeerOut, err := ProjectShareBytes(ctx, claudePeer, "claude-peer", "inc-1", nil)
	if err != nil || !claudePeerOut.Complete || len(claudePeerOut.Messages) != 4 {
		t.Fatalf("claude peer projection: %+v %v", claudePeerOut, err)
	}
	if claudePeerOut.Messages[0].Message.Text != "Handle auth" || claudePeerOut.Messages[2].Message.Text != "Also add unit tests" {
		t.Fatalf("claude peer user messages mismatch: %+v", claudePeerOut.Messages)
	}
	if claudePeerOut.OmissionCounts["unattended_turn"] != 1 || claudePeerOut.OmissionCounts["relayed_turn"] != 0 {
		t.Fatalf("claude peer omission_counts = %v, want unattended_turn=1", claudePeerOut.OmissionCounts)
	}

	// 4. Codex relayed UserMessage (relay source, side conversation, cross-session) included cleanly with redaction.
	codexRelayed := []byte(strings.Join([]string{
		`{"type":"event_msg","timestamp":"2026-02-01T00:00:00Z","payload":{"type":"task_started","turn_id":"t1"}}`,
		`{"type":"event_msg","timestamp":"2026-02-01T00:00:01Z","payload":{"type":"item_completed","item":{"type":"UserMessage","id":"u1","content":[{"type":"text","text":` + shareMustJSON(t, relayMsg) + `}]}}}`,
		`{"type":"event_msg","timestamp":"2026-02-01T00:00:02Z","payload":{"type":"item_completed","item":{"type":"AgentMessage","id":"a1","content":[{"type":"Text","text":"Ran tests."}]}}}`,
		`{"type":"event_msg","timestamp":"2026-02-01T00:00:03Z","payload":{"type":"task_complete","turn_id":"t1"}}`,
		`{"type":"event_msg","timestamp":"2026-02-01T00:00:04Z","payload":{"type":"task_started","turn_id":"t2"}}`,
		`{"type":"event_msg","timestamp":"2026-02-01T00:00:05Z","payload":{"type":"item_completed","item":{"type":"UserMessage","id":"u2","content":[{"type":"text","text":` + shareMustJSON(t, sideMsg) + `}]}}}`,
		`{"type":"event_msg","timestamp":"2026-02-01T00:00:06Z","payload":{"type":"item_completed","item":{"type":"AgentMessage","id":"a2","content":[{"type":"Text","text":"Clean."}]}}}`,
		`{"type":"event_msg","timestamp":"2026-02-01T00:00:07Z","payload":{"type":"task_complete","turn_id":"t2"}}`,
	}, "\n") + "\n")
	codexOut, err := ProjectShareBytes(ctx, codexRelayed, "codex-relayed", "inc-1", nil)
	if err != nil || !codexOut.Complete || len(codexOut.Messages) != 4 {
		t.Fatalf("codex relayed projection: %+v %v", codexOut, err)
	}
	if codexOut.Messages[0].Message.Role != devicewire.PublicShareRoleUser || codexOut.Messages[0].Message.Text != "Please run tests with token=[REDACTED]" {
		t.Fatalf("codex relay user msg mismatch: %+v", codexOut.Messages[0].Message)
	}
	if codexOut.Messages[2].Message.Role != devicewire.PublicShareRoleUser || codexOut.Messages[2].Message.Text != "Check branch status" {
		t.Fatalf("codex side user msg mismatch: %+v", codexOut.Messages[2].Message)
	}
	if codexOut.OmissionCounts["relayed_turn"] != 0 {
		t.Fatalf("codex relayed_turn omissions = %v, want 0", codexOut.OmissionCounts)
	}
}

func shareMustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
