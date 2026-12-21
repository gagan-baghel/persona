package integration_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	g "github.com/nwverse/persona/server/internal/assistant/convtags/grouptest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// direction.filing (#33333) reads back over the node link what direction.file wrote, with the direction's project,
// and changes nothing; direction.file's arguments are refused as before.
func TestDirectionFilingNodeReadsWhatDirectionFileWrote(t *testing.T) {
	ctx := context.Background()
	store := newMemTodoStore()
	seedProfileRaw(t, store, "main-0001", []string{"dir-a", "dir-b"})
	g.Put(t, store, settings.DirectionsKey, map[string]any{
		"dir-a": map[string]any{"machine_id": "mac", "project": "persona", "by": "user", "at": time.Now().UTC(), "name": "Backend"},
		"dir-b": map[string]any{"machine_id": "mac", "by": "user", "at": time.Now().UTC(), "name": "Organization"},
	})
	svc, _ := newHandoffService(t, store, idleAssistant("main-0001"), idleAssistant("dir-a"), idleAssistant("dir-b"),
		codingAgent("term-1", proto.StatusIdle))
	call := func(node, method, params string) map[string]any {
		t.Helper()
		reply, handled, err := svc.NodeRequest(ctx, node, method, json.RawMessage(params))
		if !handled || err != nil {
			t.Fatalf("%s %s: handled=%v err=%v", method, params, handled, err)
		}
		raw, _ := json.Marshal(reply)
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	read := func(want map[string]any, nodes ...string) {
		t.Helper()
		for _, node := range append(nodes, "mac") {
			if got := call(node, w.MethodDirectionFiling, `{"machine_id":"mac","session_id":"term-1"}`); !reflect.DeepEqual(got, want) {
				t.Fatalf("read from %s: %v, want %v", node, got, want)
			}
		}
		if got := call("mac", w.MethodDirectionFiling, `{"session_id":"term-1"}`); !reflect.DeepEqual(got, want) {
			t.Fatalf("read omitting machine_id: %v, want %v", got, want)
		}
	}
	file := func(direction string) {
		t.Helper()
		if got := call("mac", "direction.file", `{"session_id":"term-1","direction":`+direction+`}`); got["status"] != "ok" {
			t.Fatalf("file %s: %v", direction, got)
		}
	}

	read(map[string]any{"status": "ok", "direction": nil})
	file(`"dir-a"`)
	read(map[string]any{"status": "ok", "direction": "dir-a", "project": "persona"}, "another-node")
	file(`"dir-b"`)
	read(map[string]any{"status": "ok", "direction": "dir-b"})
	file(`""`)
	read(map[string]any{"status": "ok", "direction": ""})
	file(`null`)
	read(map[string]any{"status": "ok", "direction": nil})

	before := g.Read[map[string]any](t, store, "assistant.direction_sessions")
	for _, params := range []string{`{"session_id":""}`, `not json`} {
		if got := call("mac", w.MethodDirectionFiling, params); got["status"] != "invalid" {
			t.Fatalf("read %s: %v, want invalid", params, got)
		}
	}
	call("mac", w.MethodDirectionFiling, `{"session_id":"never-filed"}`)
	if after := g.Read[map[string]any](t, store, "assistant.direction_sessions"); !reflect.DeepEqual(before, after) {
		t.Fatalf("a read changed the book:\n%v\n%v", before, after)
	}

	for params, want := range map[string]string{
		`{"session_id":"term-1"}`:               "direction is required (string or null)",
		`{"session_id":"term-1","direction":5}`: "direction: ",
		`not json`:                              "arguments: ",
	} {
		got := call("mac", "direction.file", params)
		if msg, _ := got["error"].(string); got["status"] != "invalid" || !strings.Contains(msg, want) {
			t.Fatalf("file %s: %v, want invalid with %q", params, got, want)
		}
	}
}
