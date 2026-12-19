package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestServeRejectsInvalidJSONRPCVersionAndRequestIDs(t *testing.T) {
	oldDial := dialNode
	t.Cleanup(func() { dialNode = oldDial })
	var dialed atomic.Int32
	dialNode = func(context.Context, any) ([]byte, error) {
		dialed.Add(1)
		return []byte(`{"content":[{"type":"text","text":"ran"}]}`), nil
	}

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":null,"method":"tools/call","params":{"name":"notify_user","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":true,"method":"tools/call","params":{"name":"notify_user","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":{},"method":"ping"}`,
		`{"jsonrpc":"2.0","id":[1],"method":"ping"}`,
		`{"jsonrpc":"1.0","id":42,"method":"ping"}`,
		`{"id":"req-1","method":"ping"}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := Serve(context.Background(), "test", strings.NewReader(input), &out); err != nil {
		t.Fatalf("Serve error = %v", err)
	}
	if got := dialed.Load(); got != 0 {
		t.Fatalf("invalid requests triggered %d node calls, want 0", got)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 6 {
		t.Fatalf("got %d responses, want 6:\n%s", len(lines), out.String())
	}
	wantIDs := []string{"null", "null", "null", "null", "42", `"req-1"`}
	for i, line := range lines {
		var resp struct {
			ID     json.RawMessage `json:"id"`
			Result any             `json:"result"`
			Error  *rpcError       `json:"error"`
		}
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("line %d unmarshal %q: %v", i, line, err)
		}
		if resp.Error == nil || resp.Error.Code != -32600 {
			t.Fatalf("line %d resp = %s, want -32600 Invalid Request", i, line)
		}
		if string(resp.ID) != wantIDs[i] {
			t.Fatalf("line %d id = %s, want %s", i, resp.ID, wantIDs[i])
		}
	}
}

func TestIDKeyAndCancellationPreserveLargeIntegerIDs(t *testing.T) {
	idA := json.RawMessage(`9007199254740992`)
	idB := json.RawMessage(`9007199254740993`)
	if idKey(idA) == idKey(idB) {
		t.Fatalf("idKey collapsed distinct 64-bit integer IDs: %q == %q", idKey(idA), idKey(idB))
	}
	if idKey(json.RawMessage(` 9007199254740993 `)) != idKey(idB) {
		t.Fatalf("idKey did not normalize whitespace around large integer ID")
	}
	if idKey(json.RawMessage(`"9007199254740993"`)) == idKey(idB) {
		t.Fatalf("idKey collapsed string and numeric large integer ID")
	}

	oldDial := dialNode
	t.Cleanup(func() { dialNode = oldDial })

	aStarted := make(chan struct{})
	bStarted := make(chan struct{})
	aCancelled := make(chan struct{})
	releaseB := make(chan struct{})
	var releaseBOnce sync.Once
	unblockB := func() { releaseBOnce.Do(func() { close(releaseB) }) }

	dialNode = func(ctx context.Context, req any) ([]byte, error) {
		name, _ := req.(map[string]any)["name"].(string)
		switch name {
		case "call_a":
			close(aStarted)
			<-ctx.Done()
			close(aCancelled)
			return nil, ctx.Err()
		case "call_b":
			close(bStarted)
			select {
			case <-releaseB:
				return []byte(`{"content":[{"type":"text","text":"call-b-ok"}]}`), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		default:
			return []byte(`{"content":[{"type":"text","text":"ok"}]}`), nil
		}
	}

	bAnswered := make(chan string, 1)
	var outMu sync.Mutex
	var outBuf bytes.Buffer
	out := writerFunc(func(p []byte) (int, error) {
		outMu.Lock()
		n, err := outBuf.Write(p)
		outMu.Unlock()
		line := string(p)
		if strings.Contains(line, `"id":9007199254740993`) {
			select {
			case bAnswered <- line:
			default:
			}
		}
		return n, err
	})

	in, w := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- Serve(context.Background(), "test", in, out) }()
	t.Cleanup(func() {
		unblockB()
		_ = w.Close()
		<-done
	})

	send := func(s string) {
		t.Helper()
		if _, err := io.WriteString(w, s+"\n"); err != nil {
			t.Fatal(err)
		}
	}

	send(`{"jsonrpc":"2.0","id":9007199254740992,"method":"tools/call","params":{"name":"call_a","arguments":{}}}`)
	<-aStarted
	send(`{"jsonrpc":"2.0","id":9007199254740993,"method":"tools/call","params":{"name":"call_b","arguments":{}}}`)
	<-bStarted

	send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":9007199254740992}}`)
	select {
	case <-aCancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("call_a was not cancelled")
	}

	unblockB()
	select {
	case line := <-bAnswered:
		if !strings.Contains(line, "call-b-ok") {
			t.Fatalf("call_b response = %q, want call-b-ok", line)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("call_b did not answer after cancelling unrelated large integer request ID")
	}
}

func TestSearchWorkToolsMatchesMixedCaseWorkGuideToolsCaseInsensitively(t *testing.T) {
	t.Setenv("PERSONA_ASSISTANT", "1")
	t.Setenv("PERSONA_GUEST", "")
	t.Setenv("PERSONA_TOOL_SET", "")
	t.Chdir(t.TempDir())
	for _, dir := range []string{".claude", ".agents"} {
		if err := assistantskills.Sync(filepath.Join(dir, "skills"), t.TempDir(), assistantskills.Selection{WorkGuide: true}, t.Logf); err != nil {
			t.Fatal(err)
		}
	}
	fakeNode(t, func(int) ([]byte, error) {
		return json.Marshal(assistantwire.MCPToolsReply{Tools: []proto.Tool{
			{Name: "Lark_Docs", WorkGuideTool: true},
			{Name: "Lark_Sheets", WorkGuideTool: true, DeferLoading: true},
			{Name: "todo_get", WorkGuideTool: true},
			{Name: "lark_misc"},
		}})
	})

	for _, tc := range []struct{ name, query, want string }{
		{
			name:  "mixed_case_work_guide_keeps_priority_over_non_guide",
			query: "lark",
			want:  "Already loaded in this conversation: Lark_Docs. Call directly. Deferred matches: Lark_Sheets. Use the runtime's tool search to open them, then call the original tool.",
		},
		{
			name:  "mixed_case_work_guide_included_alongside_lowercase_guide",
			query: "LARK todo",
			want:  "Already loaded in this conversation: Lark_Docs, todo_get. Call directly. Deferred matches: Lark_Sheets. Use the runtime's tool search to open them, then call the original tool.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := searchWorkTools(t.Context(), json.RawMessage(`{"query":"`+tc.query+`"}`))
			want := map[string]any{
				"content": []map[string]any{{"type": "text", "text": tc.want}},
				"isError": false,
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("search %q = %v, want %v", tc.query, got, want)
			}
		})
	}
}
