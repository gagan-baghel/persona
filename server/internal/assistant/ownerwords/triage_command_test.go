package ownerwords_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/ownerwordstest"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/db"
)

// triageDB is the manager's database as the triage's dry run reads it: settings beside the queue's stores.
type triageDB struct {
	*platformtest.MemStore
	*ownerwordstest.Store
}

// Setting is the settings' (MemStore), else the queue's (the directions the triage reads, #29256).
func (d triageDB) Setting(ctx context.Context, key string, out any) (bool, error) {
	if ok, err := d.MemStore.Setting(ctx, key, out); ok || err != nil {
		return ok, err
	}
	return d.Store.Setting(ctx, key, out)
}

// modelServer is a model that says every line is not a task, counting its calls.
func modelServer(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
			http.NotFound(w, r) // not the dry run's call (a local port scan reaches test servers too)
			return
		}
		calls.Add(1)
		var req struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var in struct{ Lines []struct{ ID string } }
		_ = json.Unmarshal([]byte(req.Messages[0].Content), &in)
		var rows []string
		for _, l := range in.Lines {
			rows = append(rows, `"`+l.ID+`":{"reason":"Chat.","decision":"not_task"}`)
		}
		text, _ := json.Marshal(`{"lines":{` + strings.Join(rows, ",") + `}}`)
		fmt.Fprintf(w, `{"model":"model-a","content":[{"type":"text","text":%s}],"usage":{"input_tokens":10,"output_tokens":2}}`, text)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &calls
}

// modelFile writes a model file naming provider and model at base, with a key file beside it.
func modelFile(t *testing.T, provider, model, base string) string {
	t.Helper()
	dir := t.TempDir()
	key := filepath.Join(dir, "key")
	if err := os.WriteFile(key, []byte("example-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"provider": provider, "model": model, "base_url": base, "api_key_file": key})
	path := filepath.Join(dir, "model.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// The dry run checks the model before it calls one: the file must name the triage's stored provider and model (the
// provider's default model when the record names none), else it refuses unless --allow-other-model; it never writes.
func TestTriageCommandChecksTheModelAndWritesNothing(t *testing.T) {
	ctx := context.Background()
	url, calls := modelServer(t)
	mem, st := &platformtest.MemStore{}, &ownerwordstest.Store{}
	from := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	st.Lines = []db.SearchHitRow{{MachineID: "mac-1", SessionID: "chat-1", ItemID: "i1", Role: "user", TS: from.Add(time.Hour), Body: "Hello there."},
		{MachineID: "mac-1", SessionID: "chat-1", ItemID: "i2", Role: "user", TS: from.Add(2 * time.Hour), Body: "Fix the login page."}}
	var opened []bool
	open := func(_ context.Context, dryRun bool) (ownerwords.BackfillStore, func(), error) {
		opened = append(opened, dryRun)
		return triageDB{MemStore: mem, Store: st}, func() {}, nil
	}
	window := []string{"triage", "--since", "2026-11-20T00:00:00Z", "--until", "2026-11-21T00:00:00Z"}
	run := func(extra ...string) (string, error) {
		var out, errs bytes.Buffer
		err := ownerwords.Command(ctx, append(append([]string{}, window...), extra...), &out, &errs, open, nil)
		return out.String(), err
	}
	good := modelFile(t, "launcher.relay", "model-a", url)
	if _, err := run("--model-file", good); err == nil || !strings.Contains(err.Error(), "--dry-run") {
		t.Errorf("without --dry-run: %v", err)
	}
	if _, err := run("--dry-run"); err == nil || !strings.Contains(err.Error(), "--model-file") {
		t.Errorf("without a model file: %v", err)
	}
	if out, err := run("--dry-run", "--model-file", good); err == nil || !strings.Contains(out, "stored none") {
		t.Errorf("nothing stored: %v\n%s", err, out)
	}
	if err := mem.PutSetting(ctx, "model_config.inbox.triage", map[string]any{"revision": 1,
		"binding": map[string]any{"provider": "launcher.relay"}}); err != nil {
		t.Fatal(err)
	}
	if err := mem.PutSetting(ctx, "launchers.managed", []map[string]any{{"name": "relay", "model": "model-b", "base_url": url}}); err != nil {
		t.Fatal(err)
	}
	if out, err := run("--dry-run", "--model-file", good); err == nil || !strings.Contains(out, "stored launcher.relay / model-b") {
		t.Errorf("another model than the launcher's default: %v\n%s", err, out)
	}
	if calls.Load() != 0 {
		t.Fatalf("a refused run called the model %d times", calls.Load())
	}
	out, err := run("--dry-run", "--model-file", good, "--allow-other-model", "--rows")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"running anyway", "window [2026-11-20T00:00:00Z, 2026-11-21T00:00:00Z): 2 lines",
		"model calls: 1, input tokens 10", `"triage":"not_task"`} {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
	if err := mem.PutSetting(ctx, "model_config.inbox.triage", map[string]any{"revision": 2,
		"binding": map[string]any{"provider": "launcher.relay", "model": "model-a"}}); err != nil {
		t.Fatal(err)
	}
	if out, err := run("--dry-run", "--model-file", good); err != nil || !strings.Contains(out, "stored launcher.relay / model-a") {
		t.Errorf("the stored model: %v\n%s", err, out)
	}
	// The triage's own record, once it has a provider, is the one it runs on (#28773), Sorting's then aside.
	if err := mem.PutSetting(ctx, "model_config.owner_words.triage", map[string]any{"revision": 1,
		"binding": map[string]any{"provider": "launcher.relay", "model": "model-c"}}); err != nil {
		t.Fatal(err)
	}
	if out, err := run("--dry-run", "--model-file", good); err == nil || !strings.Contains(out, "stored launcher.relay / model-c") {
		t.Errorf("the triage's own model: %v\n%s", err, out)
	}
	if out, err := run("--dry-run", "--model-file", modelFile(t, "launcher.relay", "model-c", url)); err != nil || !strings.Contains(out, "stored launcher.relay / model-c") {
		t.Errorf("a file naming the triage's own model: %v\n%s", err, out)
	}
	if len(st.Rows()) != 0 {
		t.Errorf("the dry run wrote %d lines", len(st.Rows()))
	}
	for _, dry := range opened {
		if !dry {
			t.Error("the triage opened the database for writing")
		}
	}
	if strings.Contains(out, "example-key") {
		t.Error("the output shows the key")
	}
}

// --without-opened offers the open tasks but those the triage opened itself, still as many as a batch offers
// (#24292): a window measured again after a real run sees what it saw before that run.
func TestDryRunWithoutOpenedLeavesOutTheTriagesTasks(t *testing.T) {
	st := &ownerwordstest.Store{}
	for i := range 45 {
		st.Tasks = append(st.Tasks, db.TriageTask{ID: fmt.Sprintf("todo_%02d", i), Title: "task", UpdatedAt: time.Date(2026, 12, 6, 0, i, 0, 0, time.UTC)})
	}
	opened := []string{"todo_44", "todo_40", "todo_02"}
	tasks, err := ownerwords.WithoutOpened(st, opened).TriageTasks(t.Context(), db.TriageTaskSpan{}, 40)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 40 {
		t.Errorf("%d tasks offered, want 40", len(tasks))
	}
	for _, task := range tasks {
		if slices.Contains(opened, task.ID) {
			t.Errorf("%s is offered", task.ID)
		}
	}
}

// --queue sorts the window's rows of the queue itself, the lines typed into Agents' terminals included, each with its
// own id, and writes nothing (#28732); without the queue's table it says so.
func TestDryRunFromTheQueueSortsTerminalLines(t *testing.T) {
	ctx := context.Background()
	url, calls := modelServer(t)
	mem, st := &platformtest.MemStore{}, &ownerwordstest.Store{}
	if err := mem.PutSetting(ctx, "model_config.inbox.triage", map[string]any{"revision": 1,
		"binding": map[string]any{"provider": "launcher.relay", "model": "model-a"}}); err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	put := func(at time.Duration, channel, source, rule, text string) {
		t.Helper()
		if _, err := st.PutOwnerUtterance(ctx, db.OwnerUtteranceRow{At: from.Add(at), Channel: channel, MachineID: "mac-1",
			SessionID: "s-" + text[:4], ItemID: "i-" + text[:4], Text: text, Source: source,
			Evidence: []byte(`{"rule":"` + rule + `"}`)}); err != nil {
			t.Fatal(err)
		}
	}
	put(-time.Hour, db.UtteranceChannelPersona, db.UtteranceSourceOwnerApp, "chat_search_index", "Before the window.")
	put(time.Hour, db.UtteranceChannelTerminal, db.UtteranceSourceOwnerTyped, "node_report", "Start the load test.")
	put(2*time.Hour, db.UtteranceChannelPersona, db.UtteranceSourceOwnerApp, "chat_search_index", "Fix the login page.")
	open := func(_ context.Context, dryRun bool) (ownerwords.BackfillStore, func(), error) {
		if !dryRun {
			t.Error("the triage opened the database for writing")
		}
		return triageDB{MemStore: mem, Store: st}, func() {}, nil
	}
	run := func(extra ...string) (string, error) {
		var out, errs bytes.Buffer
		args := append([]string{"triage", "--since", "2026-11-20T00:00:00Z", "--until", "2026-11-21T00:00:00Z"}, extra...)
		err := ownerwords.Command(ctx, args, &out, &errs, open, nil)
		return out.String(), err
	}
	good := modelFile(t, "launcher.relay", "model-a", url)
	if _, err := run("--queue"); err == nil || !strings.Contains(err.Error(), "--dry-run") {
		t.Errorf("--queue without --dry-run: %v", err)
	}
	out, err := run("--dry-run", "--queue", "--model-file", good, "--rows")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"queue [2026-11-20T00:00:00Z, 2026-11-21T00:00:00Z): 2 rows, 1 of them typed into Agents' terminals",
		"triage of 2 lines", `"line":"m2","at":"2026-11-20T01:00:00Z","channel":"terminal","rule":"node_report"`,
		`"line":"m3","at":"2026-11-20T02:00:00Z","channel":"persona"`} {
		if !strings.Contains(out, want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Before the window") || calls.Load() != 1 {
		t.Errorf("a row outside the window, or %d calls for one batch:\n%s", calls.Load(), out)
	}
	for _, r := range st.Rows() {
		if r.TriageState != db.UtteranceStatePending || r.Triage != "" {
			t.Errorf("the dry run wrote row %d: %s %q", r.ID, r.TriageState, r.Triage)
		}
	}
	st.NoTable = true
	if _, err := run("--dry-run", "--queue", "--model-file", good); err == nil || !strings.Contains(err.Error(), "no queue") {
		t.Errorf("a database without the queue: %v", err)
	}
}
