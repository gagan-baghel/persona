package taskworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/modapi"
)

// windowWords is the owner-words port as the window's routes use it: it records what they hand it and answers what a
// test sets.
type windowWords struct {
	modapi.OwnerUtterancePort
	asked     []modapi.OwnerUtteranceWindow
	startErr  error
	run       modapi.OwnerUtteranceWindowRun
	have      bool
	rowsAsked []bool
	corrected []modapi.OwnerUtteranceCorrection
	correct   error
}

func (w *windowWords) OwnerWordsProgress() modapi.OwnerWordsProgressPort {
	return modapi.NoOwnerWordsProgress{}
}

func (w *windowWords) RunOwnerUtteranceTriage(context.Context) error { return nil }

func (w *windowWords) TriageOwnerUtteranceWindow(_ context.Context, in modapi.OwnerUtteranceWindow) (modapi.OwnerUtteranceWindowRun, error) {
	w.asked = append(w.asked, in)
	return w.run, w.startErr
}

func (w *windowWords) LatestOwnerUtteranceWindow(_ context.Context, rows bool) (modapi.OwnerUtteranceWindowRun, bool) {
	w.rowsAsked = append(w.rowsAsked, rows)
	run := w.run
	if !rows {
		run.Rows = nil
	}
	return run, w.have
}

func (w *windowWords) CorrectOwnerUtterance(_ context.Context, c modapi.OwnerUtteranceCorrection) error {
	w.corrected = append(w.corrected, c)
	return w.correct
}

// windowTodos knows the titles of the owner's to-dos.
type windowTodos struct {
	modapi.TodoPort
	titles map[string]string
}

func (t windowTodos) TodoTitle(id string) (string, bool) {
	title, ok := t.titles[id]
	return title, ok
}

func serve(h *testHost, method, path, role, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-Persona-Role", role)
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, r)
	return w
}

// The window triage's routes are the module's, in its manifest; only the owner's full
// devices reach them (an answer-only or scoped device and an extension are refused before the port is asked); they
// start a run with the window asked for, map what the port refuses to a status the command line tells apart, and hand
// out the rows (the owner's words) only when asked for them.
func TestTheWindowTriageRoutes(t *testing.T) {
	info := (Module{}).Info()
	for _, pattern := range []string{"POST " + windowPath, "GET " + windowPath, "POST " + correctionsPath} {
		if !slices.Contains(info.HubRoutes, pattern) {
			t.Errorf("%s is not in the manifest", pattern)
		}
	}
	registered := &testHost{mux: http.NewServeMux(), words: &windowWords{}}
	if err := (Module{}).Register(registered); err != nil {
		t.Fatal(err)
	}
	if w := serve(registered, http.MethodGet, windowPath, "full", ""); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "no_window_run") {
		t.Fatalf("the module's GET before any run = %d %s", w.Code, w.Body)
	}

	words := &windowWords{}
	h := &testHost{mux: http.NewServeMux()}
	if err := registerWindow(h, words, nil, windowTodos{titles: map[string]string{"todo_trip": "Plan the trip"}}); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"answer", "scoped", "extension"} {
		for _, r := range [][3]string{{http.MethodPost, windowPath, `{}`}, {http.MethodGet, windowPath, ""}, {http.MethodPost, correctionsPath, `{}`}} {
			if w := serve(h, r[0], r[1], role, r[2]); w.Code != http.StatusForbidden {
				t.Errorf("%s %s from a %s device = %d, want 403", r[0], r[1], role, w.Code)
			}
		}
	}
	if len(words.asked)+len(words.rowsAsked)+len(words.corrected) != 0 {
		t.Fatal("a refused request reached the port")
	}

	since, until := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	words.run = modapi.OwnerUtteranceWindowRun{Window: modapi.OwnerUtteranceWindow{Since: since, Until: until, MaxNew: 2},
		State: modapi.OwnerUtteranceWindowRunning, Started: time.Now().UTC()}
	body := `{"since":"2026-11-20T00:00:00Z","until":"2026-12-04T00:00:00Z","max_new":2}`
	w := serve(h, http.MethodPost, windowPath, "full", body)
	var started windowResponse
	if err := json.Unmarshal(w.Body.Bytes(), &started); w.Code != http.StatusAccepted || err != nil || started.State != modapi.OwnerUtteranceWindowRunning ||
		started.MaxNew != 2 {
		t.Fatalf("start = %d %s", w.Code, w.Body)
	}
	if len(words.asked) != 1 || !words.asked[0].Since.Equal(since) || !words.asked[0].Until.Equal(until) || words.asked[0].MaxNew != 2 {
		t.Fatalf("the port was asked %+v", words.asked)
	}
	// A dry run (#28779) is asked of the port as one, and answered as one.
	words.run.Window.DryRun = true
	w = serve(h, http.MethodPost, windowPath, "full", `{"since":"2026-11-20T00:00:00Z","until":"2026-12-04T00:00:00Z","dry_run":true}`)
	var dry windowResponse
	if err := json.Unmarshal(w.Body.Bytes(), &dry); w.Code != http.StatusAccepted || err != nil || !dry.DryRun || len(words.asked) != 2 || !words.asked[1].DryRun {
		t.Fatalf("dry run start = %d %s, port asked %+v", w.Code, w.Body, words.asked)
	}
	words.run.Window.DryRun, words.asked = false, words.asked[:1]
	for name, bad := range map[string]string{"unknown field": `{"since":"2026-11-20T00:00:00Z","dry":true}`,
		"two objects": body + body, "not JSON": "since"} {
		if w := serve(h, http.MethodPost, windowPath, "full", bad); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, w.Code)
		}
	}
	if len(words.asked) != 1 {
		t.Fatal("a request that does not read reached the port")
	}
	for err, want := range map[error][2]string{
		modapi.ErrOwnerUtteranceWindowRunning:                                            {"409", `"code":"window_running"`},
		modapi.ErrOwnerUtteranceTriageBusy:                                               {"409", `"code":"triage_busy"`},
		modapi.ErrOwnerUtteranceInvalid:                                                  {"400", ""},
		modapi.ErrOwnerUtteranceTriageUnavailable:                                        {"503", ""},
		errors.Join(modapi.ErrOwnerUtteranceTriageUnavailable, errors.New("kernel off")): {"503", "kernel off"},
		errors.New("the database failed"):                                                {"503", "could not start"},
	} {
		words.startErr = err
		w := serve(h, http.MethodPost, windowPath, "full", body)
		if got := w.Result().Status[:3]; got != want[0] || !strings.Contains(w.Body.String(), want[1]) {
			t.Errorf("%v: %s %s, want %s with %q", err, got, w.Body, want[0], want[1])
		}
		if errors.Is(err, modapi.ErrOwnerUtteranceWindowRunning) && !strings.Contains(w.Body.String(), `"run":{`) {
			t.Errorf("window_running without the run: %s", w.Body)
		}
	}

	words.have = true
	words.run.State, words.run.Report = modapi.OwnerUtteranceWindowDone, modapi.OwnerUtteranceTriageReport{Attached: 3, Opened: 1, Left: 4}
	words.run.Opened = []modapi.OwnerUtteranceWindowTask{{Task: "todo_trip", Title: "Plan the trip"}}
	words.run.Rows = []modapi.OwnerUtteranceWindowRow{{Line: "7", At: since, Verdict: modapi.OwnerUtteranceVerdictNewTask,
		Task: "todo_trip", Title: "Plan the trip", Text: "Plan a trip.", Reason: "New."}}
	var plain, full windowResponse
	if w := serve(h, http.MethodGet, windowPath, "full", ""); w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &plain) != nil ||
		plain.Rows != nil || strings.Contains(w.Body.String(), "Plan a trip.") || plain.Attached != 3 || plain.Left != 4 ||
		len(plain.OpenedTasks) != 1 || plain.OpenedTasks[0].Task != "todo_trip" {
		t.Errorf("GET = %d %s", w.Code, w.Body)
	}
	if w := serve(h, http.MethodGet, windowPath+"?rows=1", "full", ""); w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &full) != nil ||
		len(full.Rows) != 1 || full.Rows[0].Line != "7" || full.Rows[0].Text != "Plan a trip." || full.Rows[0].Verdict != modapi.OwnerUtteranceVerdictNewTask {
		t.Errorf("GET with rows = %d %s", w.Code, w.Body)
	}
	if !slices.Equal(words.rowsAsked, []bool{false, true}) {
		t.Errorf("rows asked %v", words.rowsAsked)
	}
}

// The corrections route records the owner's correction through the port, naming only a task that exists; the port's
// refusals come back as statuses.
func TestTheCorrectionsRoute(t *testing.T) {
	words := &windowWords{}
	h := &testHost{mux: http.NewServeMux()}
	if err := registerWindow(h, words, nil, windowTodos{titles: map[string]string{"todo_trip": "Plan the trip"}}); err != nil {
		t.Fatal(err)
	}
	w := serve(h, http.MethodPost, correctionsPath, "full", `{"line":"7","verdict":"task","task":"todo_trip"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"title":"Plan the trip"`) {
		t.Fatalf("correct = %d %s", w.Code, w.Body)
	}
	if want := []modapi.OwnerUtteranceCorrection{{ID: "7", Verdict: modapi.OwnerUtteranceVerdictTask, Task: "todo_trip"}}; !slices.Equal(words.corrected, want) {
		t.Fatalf("the port got %+v, want %+v", words.corrected, want)
	}
	if w := serve(h, http.MethodPost, correctionsPath, "full", `{"line":"7","verdict":"task","task":"todo_nope"}`); w.Code != http.StatusNotFound ||
		!strings.Contains(w.Body.String(), "no_task") || len(words.corrected) != 1 {
		t.Errorf("an unknown task: %d %s, port asked %d times", w.Code, w.Body, len(words.corrected))
	}
	if w := serve(h, http.MethodPost, correctionsPath, "full", `{"line":"7","verdict":"not_task"}`); w.Code != http.StatusOK || len(words.corrected) != 2 ||
		words.corrected[1].Verdict != modapi.OwnerUtteranceVerdictNotTask {
		t.Errorf("not a task: %d %s", w.Code, w.Body)
	}
	for err, want := range map[error]int{modapi.ErrOwnerUtteranceMissing: http.StatusNotFound, modapi.ErrOwnerUtteranceInvalid: http.StatusBadRequest,
		errors.New("the database failed"): http.StatusServiceUnavailable} {
		words.correct = err
		if w := serve(h, http.MethodPost, correctionsPath, "full", `{"line":"7","verdict":"unsure"}`); w.Code != want {
			t.Errorf("%v: %d %s, want %d", err, w.Code, w.Body, want)
		}
	}
}

// The window's routes check the manager a request names before anything else, as the workspace's other routes do,
// and answer 503 without the owner-words port.
func TestTheWindowRoutesCheckTheTargetFirst(t *testing.T) {
	words := &windowWords{}
	h := &testHost{mux: http.NewServeMux()}
	if err := registerWindow(h, words, refuseTarget{}, nil); err != nil {
		t.Fatal(err)
	}
	for _, r := range [][3]string{{http.MethodPost, windowPath, `{}`}, {http.MethodGet, windowPath, ""}, {http.MethodPost, correctionsPath, `{"line":"7","verdict":"not_task"}`}} {
		if w := serve(h, r[0], r[1], "full", r[2]); w.Code != http.StatusForbidden {
			t.Errorf("%s %s for another manager = %d, want 403", r[0], r[1], w.Code)
		}
	}
	if len(words.asked)+len(words.rowsAsked)+len(words.corrected) != 0 {
		t.Fatal("a request for another manager reached the port")
	}
	bare := &testHost{mux: http.NewServeMux()}
	if err := registerWindow(bare, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if w := serve(bare, http.MethodGet, windowPath, "full", ""); w.Code != http.StatusServiceUnavailable {
		t.Errorf("without the port: %d, want 503", w.Code)
	}
}
