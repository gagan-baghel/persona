package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/todo/statestore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

func openEvidenceDB(t *testing.T) *db.DB {
	t.Helper()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip(dbtest.Env + " not set")
	}
	dsn, drop, err := dbtest.Own(t.Context(), base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(drop)
	database, err := db.Open(context.Background(), dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	database.UseTodoState(statestore.Machine{})
	return database
}

func newDBEvidenceService(t *testing.T, database *db.DB, hub assistant.Hub, scratch string) *assistant.Service {
	t.Helper()
	st := repositorystore.New(database)
	return assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return st },
		Logf: func(format string, args ...any) { t.Logf(format, args...) }, DecisionScratchRoot: scratch, Modules: kernel.Builtin()})
}

func TestDecisionImageSurvivesSourceDeletionAndManagerRestart(t *testing.T) {
	database := openEvidenceDB(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := database.PutSetting(ctx, "assistant", assistant.Settings{MachineID: "server", Main: "conv1"}); err != nil {
		t.Fatal(err)
	}
	const todoID = "todo_dec_persist"
	if err := database.CreateTodo(ctx, db.TodoRow{ID: todoID, Title: "Persist evidence", Origin: "conv1", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := database.LinkTodoAgentWithSource(ctx, todoID, "box", "s1", "worker", "/code/app", "claude", "", "manual", "", now); err != nil {
		t.Fatal(err)
	}
	if err := database.PutTodoSupervision(ctx, db.TodoSupervisionRow{TodoID: todoID, Supervisor: "conv1",
		State: "pending_review", UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}

	// Exercise the reported /tmp cleanup case literally on Unix; other platforms keep their
	// normal temporary directory because /tmp does not exist there.
	scratch := t.TempDir()
	if os.PathSeparator == '/' {
		var err error
		scratch, err = os.MkdirTemp("/tmp", "persona-28964-evidence-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(scratch) })
	}
	png := scratchPNG(t, scratch, "review.png")
	rawPNG, err := os.ReadFile(png)
	if err != nil {
		t.Fatal(err)
	}
	hub := &evidenceHub{stubHub: &stubHub{hello: assistant.Hello{Locale: "en",
		Assistant: assistantwire.Placement{MachineID: "server", Machines: []string{"server"}}}}}
	svc := newDBEvidenceService(t, database, hub, scratch)
	args := decisionArgs(png, "")
	args["todo_id"] = todoID
	raw, _ := json.Marshal(args)
	res := svc.Tool(ctx, assistant.ToolCall{Name: "task_review", Arguments: raw, MachineID: "server", SessionID: "conv1"})
	if res.IsError {
		t.Fatalf("task_review: %s", resultText(res))
	}
	if err := os.Remove(png); err != nil {
		t.Fatal(err)
	}

	rows, err := database.ListTodoSupervision(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatalf("supervision rows = %+v, %v", rows, err)
	}
	var reviews []struct {
		At string `json:"at"`
	}
	if err := json.Unmarshal(rows[0].Reviews, &reviews); err != nil || len(reviews) == 0 {
		t.Fatalf("reviews = %s, %v", rows[0].Reviews, err)
	}
	askKey := reviews[len(reviews)-1].At
	if _, err := database.DecisionImageContent(ctx, todoID, askKey, 0); err != nil {
		var found string
		qerr := database.QueryRow(ctx, `SELECT coalesce(string_agg(ask_key || ':' || position || ':' || octet_length(data), ','), '<none>')
			FROM decision_images WHERE todo_id=$1`, todoID).Scan(&found)
		t.Fatalf("committed bytes for ask_key=%q: %v; rows=%s qerr=%v reviews=%s", askKey, err, found, qerr, rows[0].Reviews)
	}
	imageURL := "/api/v1/todos/" + todoID + "/images/decision-" + askKey + "-0"
	get := func(s *assistant.Service) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, imageURL, nil))
		return rec
	}
	if rec := get(svc); rec.Code != http.StatusOK || rec.Body.Len() != len(rawPNG) {
		t.Fatalf("after source deletion: HTTP %d, %d bytes, %s", rec.Code, rec.Body.Len(), rec.Body.String())
	}

	restarted := newDBEvidenceService(t, database, hub, scratch)
	rec := get(restarted)
	if rec.Code != http.StatusOK || rec.Body.Len() != len(rawPNG) || rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("after manager restart: HTTP %d, %d bytes, cache=%q", rec.Code, rec.Body.Len(), rec.Header().Get("Cache-Control"))
	}
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "image/png") {
		t.Fatalf("content type = %q", rec.Header().Get("Content-Type"))
	}
}
