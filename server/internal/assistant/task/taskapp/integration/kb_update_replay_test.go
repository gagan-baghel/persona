package integration_test

import (
	"context"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/modapi"
)

type replayKBHub struct{ inboxHub }

func (replayKBHub) Hello(context.Context) (assistantwire.Hello, error) {
	return assistantwire.Hello{Locale: "en", KB: &assistantwire.KBSettings{}}, nil
}

func TestKBUpdateEntityAndReplayMCPTool(t *testing.T) {
	_, store := openTerminalTestDB(t)
	dir := t.TempDir()
	svc := assistant.New(assistant.Options{
		Hub:     replayKBHub{},
		Store:   func() assistant.Store { return store },
		Modules: []modapi.Module{},
		KB:      &knowledge.Options{Dir: dir, KeyDir: t.TempDir()},
		Logf:    func(string, ...any) {},
	})
	project := map[string]any{"kind": "projects", "id": "sample-project", "op_id": "log-entry-1", "log": "First evidence"}
	for _, item := range []struct {
		args map[string]any
		want string
	}{
		{project, "Saved projects/sample-project."},
		{project, "Saved projects/sample-project."},
		{map[string]any{
			"kind": "topics", "id": "sample-topic", "create": true, "name": "Sample Topic", "op_id": "topic-1",
		}, "Saved topics/sample-topic."},
		{map[string]any{
			"kind": "people", "id": "sample-person", "create": true, "name": "Sample Person", "op_id": "person-1",
			"stable_identity": []kb.Handle{{Kind: kb.HandleEmail, Value: "sample@example.com"}},
		}, "Saved people/sample-person."},
	} {
		out, err := runToolJSON(t, svc, "conv1", "kb_update", item.args)
		if err != nil || out != item.want {
			t.Fatalf("kb_update = %q, %v; want %q", out, err, item.want)
		}
	}
	project["log"] = "Changed evidence"
	if _, err := runToolJSON(t, svc, "conv1", "kb_update", project); err == nil || !strings.Contains(err.Error(), "different payload") {
		t.Fatalf("same key with a changed log: %v", err)
	}
	state, err := kb.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if entries := state.Log("sample-project", 10); len(entries) != 1 || !strings.Contains(entries[0], "First evidence") {
		t.Fatalf("project timeline: %q", entries)
	}
	if topic, ok := state.Topic("sample-topic"); !ok || topic.Name != "Sample Topic" {
		t.Fatalf("topic state: %+v", topic)
	}
	if person, ok := state.Person("sample-person"); !ok || person.Name != "Sample Person" || len(state.PersonHandles("sample-person")) != 1 {
		t.Fatalf("person state: %+v", person)
	}
}
