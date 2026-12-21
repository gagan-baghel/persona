package agytranscripttest_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/node"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func startDirectAgyFixture(t *testing.T) (agyDir string, call func(method string, params, out any) error) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg"))
	t.Setenv("PERSONA_HOME", dir)
	t.Setenv("HERDR_SOCKET_PATH", filepath.Join(dir, "h.sock"))
	agyDir = filepath.Join(dir, "agy")
	t.Setenv("ANTIGRAVITY_CLI_CONFIG_DIR", agyDir)

	host, err := node.New("test")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	device, manager := net.Pipe()
	peer := rpc.New("fixture-manager", manager)
	peer.OnRequest = func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		if method == "state.load" {
			return map[string]any{"sessions": map[string]any{}}, nil
		}
		return struct{}{}, nil
	}
	nodeDone := make(chan error, 1)
	go func() { nodeDone <- host.Serve(ctx, device, device, nil) }()
	go func() { _ = peer.Serve(ctx, manager) }()
	t.Cleanup(func() {
		cancel()
		_ = manager.Close()
		_ = device.Close()
		select {
		case <-nodeDone:
		case <-time.After(5 * time.Second):
			t.Error("fixture Node did not stop")
		}
	})
	call = func(method string, params, out any) error {
		callCtx, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		return peer.Call(callCtx, method, params, out)
	}
	deadline := time.Now().Add(5 * time.Second)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var info struct{}
		err := call("node.info", struct{}{}, &info)
		if err == nil {
			return agyDir, call
		}
		if time.Now().After(deadline) {
			t.Fatalf("node RPC did not become ready: %v", err)
		}
		<-ticker.C
	}
}

func TestDirectAgyReadRestoresTruncatedUserInputAndMatchesPromptNotice(t *testing.T) {
	agyDir, call := startDirectAgyFixture(t)

	const rawID = "55555555-6666-4777-8888-999999999999"
	const sid = "agy-" + rawID
	brainDir := filepath.Join(agyDir, "brain", rawID)
	logsDir := filepath.Join(brainDir, ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	created := at.Format(time.RFC3339)

	middle := strings.Repeat("context-line ", 300)
	fullPrompt := "Start prompt\n" + middle + "\nEnd prompt"
	preview := fmt.Sprintf("Start prompt\n<truncated %d bytes>\nEnd prompt", len(middle)+2)

	compactLine := fmt.Sprintf(
		`{"step_index":0,"type":"USER_INPUT","source":"USER_EXPLICIT","status":"DONE","created_at":%q,"client_msg_id":"msg-1","content":%q,"truncated_fields":["content"]}`,
		created, preview,
	)
	fullLine := fmt.Sprintf(
		`{"step_index":0,"type":"USER_INPUT","source":"USER_EXPLICIT","status":"DONE","created_at":%q,"client_msg_id":"msg-1","content":%q}`,
		created, fullPrompt,
	)
	replyLine := fmt.Sprintf(
		`{"step_index":1,"type":"PLANNER_RESPONSE","source":"MODEL","status":"DONE","created_at":%q,"content":"Acknowledged."}`,
		created,
	)
	if err := os.WriteFile(filepath.Join(logsDir, "transcript.jsonl"), []byte(compactLine+"\n"+replyLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Companion persists prompt notice keyed by SHA-256 of the full prompt text.
	notice := map[string]any{
		"version": 1,
		"notices": []any{map[string]any{
			"input":     1,
			"startedAt": float64(at.UnixMilli()),
			"textHash":  hashForTest(fullPrompt),
			"notice": map[string]any{
				"text": "API Error: Rate limit exceeded",
				"ts":   at.Add(5 * time.Second).Format(time.RFC3339),
				"error": map[string]any{
					"turn_error":      "Rate limit exceeded",
					"turn_error_kind": "user",
				},
			},
		}},
	}
	rawNotice, err := json.Marshal(notice)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(brainDir, ".persona-prompt-notices"), rawNotice, 0o600); err != nil {
		t.Fatal(err)
	}

	var before struct {
		Items   []proto.Item `json:"items"`
		History string       `json:"history"`
	}
	if err := call("session.items", map[string]any{"session_id": sid, "limit": 50}, &before); err != nil {
		t.Fatalf("session.items before full export: %v", err)
	}
	if len(before.Items) == 0 || before.Items[0].Text != preview {
		t.Fatalf("expected compact preview before full export arrives: %+v", before.Items)
	}

	// Once transcript_full.jsonl arrives, USER_INPUT must restore to fullPrompt and match the prompt notice.
	if err := os.WriteFile(filepath.Join(logsDir, "transcript_full.jsonl"), []byte(fullLine+"\n"+replyLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var page struct {
		Items   []proto.Item `json:"items"`
		History string       `json:"history"`
	}
	if err := call("session.items", map[string]any{"session_id": sid, "limit": 50}, &page); err != nil {
		t.Fatalf("session.items: %v", err)
	}
	var userItem proto.Item
	foundUser, foundNotice := false, false
	for _, it := range page.Items {
		if it.Role == "user" && it.Kind == proto.KindText {
			userItem = it
			foundUser = true
		}
		if it.Kind == proto.KindNotice && it.Text == "API Error: Rate limit exceeded" {
			foundNotice = true
		}
	}
	if !foundUser {
		t.Fatalf("missing user text item: %+v", page.Items)
	}
	if userItem.Text != fullPrompt {
		t.Fatalf("user prompt was not restored from transcript_full.jsonl: got len=%d text=%q, want len=%d",
			len(userItem.Text), userItem.Text, len(fullPrompt))
	}
	if page.History == before.History {
		t.Fatalf("history token did not advance after restoring USER_INPUT full text: %q", page.History)
	}
	if !foundNotice {
		t.Fatalf("persisted prompt notice hashed from full prompt was dropped: %+v", page.Items)
	}
}

func TestDirectAgyReadRejectsMismatchedUserInputFullText(t *testing.T) {
	agyDir, call := startDirectAgyFixture(t)

	const rawID = "66666666-7777-4888-8999-aaaaaaaaaaaa"
	const sid = "agy-" + rawID
	brainDir := filepath.Join(agyDir, "brain", rawID)
	logsDir := filepath.Join(brainDir, ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)

	middle := strings.Repeat("abcde", 400)
	fullPrompt := "Start\n" + middle + "\nEnd"
	preview := fmt.Sprintf("Start\n<truncated %d bytes>\nEnd", len(middle)+2)

	compactLine := fmt.Sprintf(
		`{"step_index":0,"type":"USER_INPUT","source":"USER_EXPLICIT","status":"DONE","created_at":%q,"client_msg_id":"msg-A","content":%q,"truncated_fields":["content"]}`,
		created, preview,
	)
	mismatchedFullLine := fmt.Sprintf(
		`{"step_index":0,"type":"USER_INPUT","source":"USER_EXPLICIT","status":"DONE","created_at":%q,"client_msg_id":"msg-B","content":%q}`,
		created, fullPrompt,
	)
	if err := os.WriteFile(filepath.Join(logsDir, "transcript.jsonl"), []byte(compactLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logsDir, "transcript_full.jsonl"), []byte(mismatchedFullLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var page struct {
		Items []proto.Item `json:"items"`
	}
	if err := call("session.items", map[string]any{"session_id": sid, "limit": 20}, &page); err != nil {
		t.Fatalf("session.items: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].Text != preview {
		t.Fatalf("mismatched client_msg_id full record must not overwrite compact preview: got %+v", page.Items)
	}
}
