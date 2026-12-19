package taskworkspace

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/modapi"
)

// The triage of a past window and the owner's corrections, for the command line on the hub's machine
// (docs/assistant/owner-utterances.md "Sorting a past window"): owner-only routes (full-device credentials, the
// request's manager checked first, as the module's other routes), served while the module runs the triage's loop.
//
//   - POST windowPath {since, until, max_new, dry_run} starts a window run (dry_run: a measurement that writes
//     nothing, #28779): 202 with the run; 409 window_running (with the run)
//     while the last one still runs, 409 triage_busy while a round holds the triage's lease; 400 for a window that is
//     not one; 503 while the triage is unavailable (the module's loop, the Task Kernel).
//   - GET windowPath[?rows=1] is the latest window run, with what each line became when rows=1 (the owner's words,
//     masked and cut short: for the owner, never logged); 404 no_window_run before the first.
//   - POST correctionsPath {line, verdict, task} records the owner's correction of a line through the queue's port: a
//     later triage never overwrites it. 404 no_line or no_task, 400 for a correction the core refuses.
const (
	windowPath      = modapi.TaskWorkspacePath + "/triage/window"
	correctionsPath = modapi.TaskWorkspacePath + "/triage/corrections"
	// windowBodyMax and correctionBodyMax bound the requests' bodies.
	windowBodyMax     = 4 << 10
	correctionBodyMax = 4 << 10
)

// windowRequest is what POST windowPath takes: the window, the most tasks it may open (0: the default), and whether
// it is a dry run.
type windowRequest struct {
	Since  time.Time `json:"since"`
	Until  time.Time `json:"until"`
	MaxNew int       `json:"max_new"`
	DryRun bool      `json:"dry_run,omitempty"`
}

// windowResponse is a window run as the routes answer it (modapi.OwnerUtteranceWindowRun).
type windowResponse struct {
	Since           time.Time                        `json:"since"`
	Until           time.Time                        `json:"until"`
	MaxNew          int                              `json:"max_new"`
	DryRun          bool                             `json:"dry_run,omitempty"`
	State           modapi.OwnerUtteranceWindowState `json:"state"`
	Detail          string                           `json:"detail,omitempty"`
	Started         time.Time                        `json:"started"`
	Finished        time.Time                        `json:"finished,omitzero"`
	Batches         int                              `json:"batches"`
	Attached        int                              `json:"attached"`
	Opened          int                              `json:"opened"`
	NotTask         int                              `json:"not_task"`
	Unsure          int                              `json:"unsure"`
	Invalid         int                              `json:"invalid"`
	Left            int                              `json:"left"`
	OpenedTasks     []windowTask                     `json:"opened_tasks"`
	Calls           int                              `json:"calls"`
	InputTokens     int                              `json:"input_tokens"`
	CacheReadTokens int                              `json:"cache_read_tokens"`
	OutputTokens    int                              `json:"output_tokens"`
	Rows            []windowRow                      `json:"rows,omitempty"`
}

type windowTask struct {
	Task  modapi.WorkspaceTaskID `json:"task"`
	Title string                 `json:"title"`
}

type windowRow struct {
	Line    modapi.OwnerUtteranceID      `json:"line"`
	At      time.Time                    `json:"at"`
	Channel modapi.OwnerUtteranceChannel `json:"channel"`
	Rule    modapi.OwnerUtteranceRule    `json:"rule"`
	Text    string                       `json:"text"`
	Verdict modapi.OwnerUtteranceVerdict `json:"verdict"`
	Task    modapi.WorkspaceTaskID       `json:"task,omitempty"`
	Title   string                       `json:"title,omitempty"`
	Project string                       `json:"project,omitempty"`
	Reason  string                       `json:"reason"`
	// Standing: the direction the line is the owner's standing instruction for, and why (#29466).
	Standing       string `json:"standing,omitempty"`
	StandingReason string `json:"standing_reason,omitempty"`
}

func windowOf(r modapi.OwnerUtteranceWindowRun) windowResponse {
	out := windowResponse{Since: r.Window.Since, Until: r.Window.Until, MaxNew: r.Window.MaxNew, DryRun: r.Window.DryRun, State: r.State,
		Detail: r.Detail, Started: r.Started, Finished: r.Finished, Batches: r.Batches, Attached: r.Report.Attached,
		Opened: r.Report.Opened, NotTask: r.Report.NotTask, Unsure: r.Report.Unsure, Invalid: r.Report.Invalid,
		Left: r.Report.Left, OpenedTasks: []windowTask{}, Calls: r.Calls, InputTokens: r.InputTokens,
		CacheReadTokens: r.CacheReadTokens, OutputTokens: r.OutputTokens}
	for _, t := range r.Opened {
		out.OpenedTasks = append(out.OpenedTasks, windowTask{Task: t.Task, Title: t.Title})
	}
	for _, x := range r.Rows {
		out.Rows = append(out.Rows, windowRow{Line: x.Line, At: x.At, Channel: x.Channel, Rule: x.Rule, Text: x.Text,
			Verdict: x.Verdict, Task: x.Task, Title: x.Title, Project: x.Project, Reason: x.Reason, Standing: x.Standing,
			StandingReason: x.StandingReason})
	}
	return out
}

// correctionRequest is what POST correctionsPath takes: the line, the owner's verdict (task, new_task, not_task) and
// the task it names (none for not_task).
type correctionRequest struct {
	Line    modapi.OwnerUtteranceID      `json:"line"`
	Verdict modapi.OwnerUtteranceVerdict `json:"verdict"`
	Task    modapi.WorkspaceTaskID       `json:"task"`
}

// correctionResponse is the correction recorded, with the title of the task it names.
type correctionResponse struct {
	Line    modapi.OwnerUtteranceID      `json:"line"`
	Verdict modapi.OwnerUtteranceVerdict `json:"verdict"`
	Task    modapi.WorkspaceTaskID       `json:"task,omitempty"`
	Title   string                       `json:"title,omitempty"`
}

// Why a correction names nothing to correct.
var (
	errNoLine = errors.New("no such line of the owner's words")
	errNoTask = errors.New("no such task")
)

// errorBody is a refusal as the hub's routes write one: its words, a code the command line tells apart, and for
// window_running the run that is going.
type errorBody struct {
	Error string          `json:"error"`
	Code  string          `json:"code"`
	Run   *windowResponse `json:"run,omitempty"`
}

// writeError writes a refusal with status.
func writeError(w http.ResponseWriter, status int, code string, err error) {
	writeJSON(w, status, errorBody{Error: err.Error(), Code: code})
}

// writeJSON writes v as JSON with status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// registerWindow adds the window run's and the corrections' routes. Without the owner-words port they answer 503.
// target is the workspace's check of the manager a request names, run first; todos tells a task the correction names
// exists (nil: not checked).
func registerWindow(h modapi.Host, words modapi.OwnerUtterancePort, target workspaceTarget, todos modapi.TodoPort) error {
	routes := []struct {
		pattern string
		handle  http.HandlerFunc
	}{
		{"POST " + windowPath, startWindow(words, h.Logf)},
		{"GET " + windowPath, latestWindow(words)},
		{"POST " + correctionsPath, correctLine(words, todos, h.Logf)},
	}
	for _, r := range routes {
		handle := r.handle
		if err := h.AddHubRoute(r.pattern, ownerRoute(func(w http.ResponseWriter, req *http.Request) {
			if target != nil && !target.CheckTarget(w, req) {
				return
			}
			if words == nil {
				writeError(w, http.StatusServiceUnavailable, "unavailable", modapi.ErrOwnerUtteranceTriageUnavailable)
				return
			}
			handle(w, req)
		})); err != nil {
			return err
		}
	}
	return nil
}

// decodeStrict reads r's body, at most limit bytes, into v: one JSON object and nothing else, no unknown field.
func decodeStrict(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil {
		if _, more := dec.Token(); more != io.EOF {
			err = errors.New("more after the request")
		}
	}
	if err == nil {
		return true
	}
	status, code := http.StatusBadRequest, "bad_request"
	if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
		status, code = http.StatusRequestEntityTooLarge, "too_large"
	}
	writeError(w, status, code, errors.New(http.StatusText(status)))
	return false
}

func startWindow(words modapi.OwnerUtterancePort, logf func(string, ...any)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in windowRequest
		if !decodeStrict(w, r, windowBodyMax, &in) {
			return
		}
		run, err := words.TriageOwnerUtteranceWindow(r.Context(), modapi.OwnerUtteranceWindow{Since: in.Since, Until: in.Until, MaxNew: in.MaxNew,
			DryRun: in.DryRun})
		switch {
		case err == nil:
			writeJSON(w, http.StatusAccepted, windowOf(run))
		case errors.Is(err, modapi.ErrOwnerUtteranceWindowRunning):
			going := windowOf(run)
			writeJSON(w, http.StatusConflict, errorBody{Error: err.Error(), Code: "window_running", Run: &going})
		case errors.Is(err, modapi.ErrOwnerUtteranceTriageBusy):
			writeError(w, http.StatusConflict, "triage_busy", err)
		case errors.Is(err, modapi.ErrOwnerUtteranceInvalid):
			writeError(w, http.StatusBadRequest, "bad_request", err)
		case errors.Is(err, modapi.ErrOwnerUtteranceTriageUnavailable):
			writeError(w, http.StatusServiceUnavailable, "unavailable", err)
		default:
			logf("start the window triage: %v", err)
			writeError(w, http.StatusServiceUnavailable, "unavailable", errors.New("the window triage could not start; try again"))
		}
	}
}

func latestWindow(words modapi.OwnerUtterancePort) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		run, ok := words.LatestOwnerUtteranceWindow(r.Context(), r.URL.Query().Get("rows") == "1")
		if !ok {
			writeError(w, http.StatusNotFound, "no_window_run", errors.New("no window triage has run since the manager started"))
			return
		}
		writeJSON(w, http.StatusOK, windowOf(run))
	}
}

func correctLine(words modapi.OwnerUtterancePort, todos modapi.TodoPort, logf func(string, ...any)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in correctionRequest
		if !decodeStrict(w, r, correctionBodyMax, &in) {
			return
		}
		out := correctionResponse{Line: in.Line, Verdict: in.Verdict, Task: in.Task}
		if in.Task != "" && todos != nil {
			title, ok := todos.TodoTitle(string(in.Task))
			if !ok {
				writeError(w, http.StatusNotFound, "no_task", errNoTask)
				return
			}
			out.Title = title
		}
		err := words.CorrectOwnerUtterance(r.Context(), modapi.OwnerUtteranceCorrection{ID: in.Line, Verdict: in.Verdict, Task: in.Task})
		switch {
		case err == nil:
			writeJSON(w, http.StatusOK, out)
		case errors.Is(err, modapi.ErrOwnerUtteranceMissing):
			writeError(w, http.StatusNotFound, "no_line", errNoLine)
		case errors.Is(err, modapi.ErrOwnerUtteranceInvalid):
			writeError(w, http.StatusBadRequest, "bad_request", err)
		default:
			logf("correct a line of the owner's words: %v", err)
			writeError(w, http.StatusServiceUnavailable, "unavailable", errors.New("the correction could not be recorded; try again"))
		}
	}
}
