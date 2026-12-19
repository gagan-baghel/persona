package integration_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
)

func TestTaskWorkspaceQueueJSONValidation(t *testing.T) {
	var w assistant.TaskWorkspace
	if err := json.Unmarshal([]byte(`{"existing":"/code/app","queue":true}`), &w); err != nil {
		t.Fatalf("unmarshal valid queued existing: %v", err)
	}
	if w.Mode != "existing" || w.Existing != "/code/app" || !w.Queue {
		t.Fatalf("got %+v", w)
	}
	raw, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"existing":"/code/app"`) || !strings.Contains(string(raw), `"queue":true`) {
		t.Fatalf("marshal queued existing = %s", raw)
	}
	w.Queue = false
	raw, err = json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"existing":"/code/app"}` {
		t.Fatalf("non-queued existing must keep exact legacy JSON, got %s", raw)
	}
	for _, invalid := range []string{`{"queue":true}`, `{"new":{"branch":"a"},"queue":true}`, `{"backend":{"operation_id":"op_1"},"queue":true}`, `{"container":{"selected_repo_ids":["r1"]},"queue":true}`} {
		var bad assistant.TaskWorkspace
		if err := json.Unmarshal([]byte(invalid), &bad); err == nil {
			t.Fatalf("%s should be rejected", invalid)
		}
	}
}
