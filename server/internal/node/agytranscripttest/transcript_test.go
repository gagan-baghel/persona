package agytranscripttest_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

func TestAgyDirectReadMapsPlannerErrorsAndPersistedPromptNotices(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "agy-tt-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg"))
	t.Setenv("PERSONA_HOME", dir)
	t.Setenv("HERDR_SOCKET_PATH", filepath.Join(dir, "herdr.sock"))
	agyDir := filepath.Join(dir, "agy")
	t.Setenv("ANTIGRAVITY_CLI_CONFIG_DIR", agyDir)

	const rawID = "44444444-5555-4666-8777-888888888888"
	const sid = "agy-" + rawID
	brainDir := filepath.Join(agyDir, "brain", rawID)
	logsDir := filepath.Join(brainDir, ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	created := at.Format(time.RFC3339)
	later := at.Add(10 * time.Second).Format(time.RFC3339)
	transcript := strings.Join([]string{
		`{"step_index":0,"type":"USER_INPUT","source":"USER_EXPLICIT","status":"DONE","created_at":"` + created + `","content":"Run task."}`,
		`{"step_index":1,"type":"PLANNER_RESPONSE","source":"MODEL","status":"DONE","created_at":"` + created + `","tool_calls":[{"name":"run_command","args":{"CommandLine":"ls"}}]}`,
		`{"step_index":2,"type":"GENERIC","source":"MODEL","status":"DONE","created_at":"` + created + `","content":"ok"}`,
		`{"step_index":3,"type":"PLANNER_RESPONSE","source":"MODEL","status":"ERROR","created_at":"` + created + `","content":"","error":"response encountered a generation error"}`,
		`{"step_index":4,"type":"USER_INPUT","source":"USER_EXPLICIT","status":"DONE","created_at":"` + later + `","content":"Continue."}`,
		`{"step_index":5,"type":"PLANNER_RESPONSE","source":"MODEL","status":"DONE","created_at":"` + later + `","content":"Done."}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(logsDir, "transcript.jsonl"), []byte(transcript), 0o600); err != nil {
		t.Fatal(err)
	}
	// Match the companion's persisted prompt notice receipt for the first input.
	notice := map[string]any{
		"version": 1,
		"notices": []any{map[string]any{
			"input": 1, "startedAt": float64(at.UnixMilli()),
			"textHash": hashForTest("Run task."),
			"notice": map[string]any{"text": "API Error: Verification Required", "ts": at.Add(5 * time.Second).Format(time.RFC3339),
				"error": map[string]any{"turn_error": "Verification Required", "turn_error_kind": "user"}},
		}},
	}
	rawNotice, err := json.Marshal(notice)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(brainDir, ".persona-prompt-notices"), rawNotice, 0o600); err != nil {
		t.Fatal(err)
	}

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
	call := func(method string, params, out any) error {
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
			break
		}
		if time.Now().After(deadline) {
			select {
			case doneErr := <-nodeDone:
				t.Fatalf("node RPC did not become ready: %v (serve exited: %v)", err, doneErr)
			default:
			}
			t.Fatalf("node RPC did not become ready: %v", err)
		}
		<-ticker.C
	}

	var page struct {
		Items []proto.Item `json:"items"`
	}
	if err := call("session.items", map[string]any{"session_id": sid, "limit": 50}, &page); err != nil {
		t.Fatalf("session.items: %v", err)
	}
	var got []struct {
		id, role, kind, text string
		seq                  int
	}
	for _, item := range page.Items {
		got = append(got, struct {
			id, role, kind, text string
			seq                  int
		}{item.ID, item.Role, item.Kind, item.Text, item.Seq})
	}
	foundError, foundNotice, nextUser := -1, -1, -1
	for i, item := range got {
		if item.kind == "text" && item.text == "API Error: response encountered a generation error" {
			foundError = i
		}
		if item.kind == "text" && item.text == "Continue." {
			nextUser = i
		}
		if item.kind == "notice" && item.text == "API Error: Verification Required" {
			foundNotice = i
			if item.seq != 4 || !strings.HasSuffix(item.id, "#1") {
				t.Fatalf("persisted notice item = %+v, want tail seq 4 and owner item id suffix", item)
			}
		}
	}
	if foundError < 0 {
		t.Fatalf("missing PLANNER_RESPONSE API error item: %+v", got)
	}
	if foundNotice < 0 {
		t.Fatalf("missing persisted prompt notice item: %+v", got)
	}
	if foundNotice < foundError || nextUser < foundNotice {
		t.Fatalf("prompt notice must stay at the tail after the turn steps and before the next input: %+v", got)
	}
}

func hashForTest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
