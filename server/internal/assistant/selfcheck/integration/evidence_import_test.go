package integration_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func callEvidenceTool(f *evidenceFixture, session, name string, args map[string]any) (string, bool) {
	raw, _ := json.Marshal(args)
	res := f.svc.Tool(context.Background(), assistant.ToolCall{Name: name, Arguments: raw,
		MachineID: "server", SessionID: session})
	return resultText(res), res.IsError
}

func TestTodoEvidenceAddAuthorization(t *testing.T) {
	scratch := t.TempDir()
	png := scratchPNG(t, scratch, "import.png")
	f := newEvidenceFixture(t, nil, scratch)
	if text, failed := callEvidenceTool(f, "side-other", "todo_evidence_add", map[string]any{
		"todo_id": "todo_evidence", "path": png,
	}); !failed || !strings.Contains(text, "not handed out") {
		t.Fatalf("unauthorized import: failed=%v text=%s", failed, text)
	}
	if f.store.puts() != 0 {
		t.Fatal("unauthorized import wrote evidence")
	}
}

func TestTodoEvidenceAddImportedBytesPersistAfterSourceDeletion(t *testing.T) {
	database := openEvidenceDB(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := database.PutSetting(ctx, "assistant", assistant.Settings{MachineID: "server", Main: "conv1"}); err != nil {
		t.Fatal(err)
	}
	const todoID = "todo_evidence_import"
	if err := database.CreateTodo(ctx, db.TodoRow{ID: todoID, Title: "Import evidence", Origin: "conv1", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := database.PutTodoSupervision(ctx, db.TodoSupervisionRow{TodoID: todoID, Supervisor: "conv1",
		State: "pending_review", UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	scratch := t.TempDir()
	png := scratchPNG(t, scratch, "import.png")
	hub := &evidenceHub{stubHub: &stubHub{hello: assistant.Hello{Locale: "en",
		Assistant: assistantwire.Placement{MachineID: "server", Machines: []string{"server"}}}}}
	svc := newDBEvidenceService(t, database, hub, scratch)
	call := func(session, name string, args map[string]any) (string, bool) {
		raw, _ := json.Marshal(args)
		res := svc.Tool(ctx, assistant.ToolCall{Name: name, Arguments: raw, MachineID: "server", SessionID: session})
		return resultText(res), res.IsError
	}
	text, failed := call("conv1", "todo_evidence_add", map[string]any{"todo_id": todoID, "path": png})
	if failed {
		t.Fatalf("authorized import failed: %s", text)
	}
	var out struct {
		EvidenceID string `json:"evidence_id"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil || out.EvidenceID == "" {
		t.Fatalf("import result = %s, %v", text, err)
	}
	if err := os.Remove(png); err != nil {
		t.Fatal(err)
	}
	args := decisionArgs("", "")
	args["todo_id"] = todoID
	args["visual_evidence"] = map[string]any{"screenshots": []any{map[string]any{
		"label": "Imported", "evidence_id": out.EvidenceID,
	}}}
	if text, failed := call("conv1", "task_review", args); failed {
		t.Fatalf("review with imported evidence failed: %s", text)
	}
}

func TestTodoEvidenceAddRejectsMissingAndOutsidePaths(t *testing.T) {
	scratch := t.TempDir()
	f := newEvidenceFixture(t, nil, scratch)
	for _, p := range []string{filepath.Join(scratch, "missing.png"), "/etc/passwd.png", "../escape.png"} {
		text, failed := callEvidenceTool(f, "conv1", "todo_evidence_add", map[string]any{
			"todo_id": "todo_evidence", "path": p,
		})
		if !failed || (!strings.Contains(text, "not_found") && !strings.Contains(text, "invalid_path")) {
			t.Errorf("path %q: failed=%v text=%s", p, failed, text)
		}
	}
}
