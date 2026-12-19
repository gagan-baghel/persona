package workouts

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/answerlang"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/identity"
)

// fakeHost is the workout uploads' Host in their tests: the platform's fake (its store keeps the receipts), a schedule
// held in memory, and the Health module's strength calls.
type fakeHost struct {
	*platformtest.FakeBase
	sc         *schedule.Schedule
	lockErr    error
	received   []assistantwire.StrengthWorkout
	receiveErr error
	report     assistantwire.StrengthReportPrompt
	reportOK   bool
	reportErr  error
	languages  []string
}

var _ Host = (*fakeHost)(nil)

const route = "POST /api/v1/assistant/health/workouts"

func newFake(t *testing.T) (*Component, *fakeHost) {
	h := &fakeHost{FakeBase: platformtest.NewBase(t), sc: &schedule.Schedule{Loaded: true}}
	c := New(h)
	c.Routes()
	return c, h
}

func (h *fakeHost) HealthWorkoutReceived(_ context.Context, w assistantwire.StrengthWorkout) error {
	h.received = append(h.received, w)
	return h.receiveErr
}

func (h *fakeHost) HealthWorkoutReport(_ context.Context, _, language string) (assistantwire.StrengthReportPrompt, bool, error) {
	h.languages = append(h.languages, language)
	return h.report, h.reportOK, h.reportErr
}

func (h *fakeHost) LockedSchedule(context.Context) (*schedule.Schedule, error) {
	if h.lockErr != nil {
		return nil, h.lockErr
	}
	h.sc.Mu.Lock()
	return h.sc, nil
}

func (h *fakeHost) SaveLocked(sc *schedule.Schedule, tasks []schedule.Task) error {
	sc.Tasks = tasks
	return nil
}

// upload posts v to the route as a device with role ("" is the user's own full device) and answers its status.
func upload(t *testing.T, h *fakeHost, role string, v WorkoutReport) int {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/health/workouts", strings.NewReader(string(raw)))
	if role != "" {
		r.Header.Set(assistantwire.RoleHeader, role)
	}
	w := httptest.NewRecorder()
	h.Route(route)(w, r)
	if w.Code == http.StatusOK && w.Body.String() != `{"accepted":true}` {
		t.Fatalf("accepted body = %q", w.Body.String())
	}
	return w.Code
}

func (h *fakeHost) receipt(t *testing.T, id string) bool {
	t.Helper()
	var kept bool
	if _, err := h.Store().Setting(context.Background(), "health.workout.receipt."+id, &kept); err != nil {
		t.Fatal(err)
	}
	return kept
}

// An upload becomes one report task in the Health space with its receipt; the same workout again, in any case, and
// after its task was deleted, adds nothing.
func TestUploadKeepsOneReportTaskAndItsReceipt(t *testing.T) {
	_, h := newFake(t)
	v := sampleWorkout()
	if code := upload(t, h, "", v); code != http.StatusOK {
		t.Fatalf("upload = %d", code)
	}
	if len(h.sc.Tasks) != 1 {
		t.Fatalf("tasks = %+v", h.sc.Tasks)
	}
	task := h.sc.Tasks[0]
	if task.ID != "workout-"+v.ID || task.WorkoutID != v.ID || task.Space != identity.SpaceHealth ||
		task.Repeat != schedule.RepeatOnce || !task.Enabled || task.CreatedBy != "device" || task.Title != v.Title ||
		!strings.Contains(task.Prompt, `"activity":"Running"`) {
		t.Fatalf("task = %+v", task)
	}
	if !h.receipt(t, v.ID) {
		t.Fatal("no receipt after the upload")
	}
	if len(h.received) != 0 {
		t.Fatalf("a run was handed to the Health module: %+v", h.received)
	}
	again := v
	again.ID = strings.ToUpper(v.ID)
	if code := upload(t, h, "full", again); code != http.StatusOK || len(h.sc.Tasks) != 1 {
		t.Fatalf("upload again = %d, tasks = %+v", code, h.sc.Tasks)
	}
	h.sc.Tasks = nil // the owner deleted the report
	if code := upload(t, h, "", v); code != http.StatusOK || len(h.sc.Tasks) != 0 {
		t.Fatalf("upload after the deletion = %d, tasks = %+v", code, h.sc.Tasks)
	}
}

// A task whose receipt was never written (the write failed) is the second deduplication key: the upload again writes
// the receipt and no second task.
func TestUploadAgainKeepsTheReceiptOfItsTask(t *testing.T) {
	_, h := newFake(t)
	v := sampleWorkout()
	v.Activity = assistantwire.WorkoutActivityStrength
	h.MemStore().FailPuts(errors.New("receipt unavailable"))
	if code := upload(t, h, "", v); code != http.StatusServiceUnavailable || len(h.sc.Tasks) != 1 || h.receipt(t, v.ID) {
		t.Fatalf("failed receipt write: status %d, tasks %+v", code, h.sc.Tasks)
	}
	h.MemStore().FailPuts(nil)
	if code := upload(t, h, "", v); code != http.StatusOK || len(h.sc.Tasks) != 1 || !h.receipt(t, v.ID) || len(h.received) != 1 {
		t.Fatalf("retry: status %d, tasks %+v, Health received %d workouts", code, h.sc.Tasks, len(h.received))
	}
}

// A strength workout's window reaches the Health module before the upload is acknowledged; when the module refuses it,
// the upload fails (the phone sends it again) and keeps neither a task nor a receipt.
func TestStrengthUploadReachesTheHealthModuleFirst(t *testing.T) {
	_, h := newFake(t)
	v := sampleWorkout()
	v.Activity = assistantwire.WorkoutActivityStrength
	h.receiveErr = errors.New("module down")
	if code := upload(t, h, "", v); code != http.StatusServiceUnavailable {
		t.Fatalf("upload with the module down = %d", code)
	}
	if len(h.sc.Tasks) != 0 || h.receipt(t, v.ID) {
		t.Fatalf("a refused upload kept tasks %+v, receipt %v", h.sc.Tasks, h.receipt(t, v.ID))
	}
	h.receiveErr = nil
	if code := upload(t, h, "", v); code != http.StatusOK || len(h.sc.Tasks) != 1 {
		t.Fatalf("upload = %d, tasks = %+v", code, h.sc.Tasks)
	}
	if len(h.received) != 2 {
		t.Fatalf("module received %d workouts, want 2", len(h.received))
	}
	got := h.received[1]
	if got.ID != v.ID || !got.Start.Equal(v.Start) || !got.End.Equal(v.End) || !strings.Contains(string(got.Report), `"id":"`+v.ID+`"`) {
		t.Fatalf("module received %+v", got)
	}
}

// Only a device that may do everything uploads; an answer-only watch is refused before the body is read, and nothing
// is kept without a store or a readable schedule.
func TestUploadRefusals(t *testing.T) {
	_, h := newFake(t)
	if code := upload(t, h, "answer", sampleWorkout()); code != http.StatusForbidden {
		t.Fatalf("answer-only upload = %d", code)
	}
	bad := sampleWorkout()
	bad.Duration = 599
	if code := upload(t, h, "", bad); code != http.StatusBadRequest {
		t.Fatalf("short workout = %d", code)
	}
	h.lockErr = schedule.ErrScheduleUnavailable
	if code := upload(t, h, "", sampleWorkout()); code != http.StatusServiceUnavailable {
		t.Fatalf("upload with the schedule unread = %d", code)
	}
	h.lockErr = nil
	h.SetStore(nil)
	if code := upload(t, h, "", sampleWorkout()); code != http.StatusServiceUnavailable || len(h.sc.Tasks) != 0 {
		t.Fatalf("upload without a store = %d, tasks = %+v", code, h.sc.Tasks)
	}
	if !h.sc.Mu.TryLock() {
		t.Fatal("a refused upload left the schedule locked")
	}
}

// When the report task runs, the Health module's prompt replaces the stored one and names the workout's local start
// day; without it, or when it fails, the stored prompt stays.
func TestPromptNowAssemblesTheStrengthReport(t *testing.T) {
	c, h := newFake(t)
	h.SetHello(assistantwire.Hello{Locale: "ja"})
	h.SetLocation(time.FixedZone("UTC+9", 9*3600))
	stored := schedule.Task{ID: "workout-w", WorkoutID: "w", Space: identity.SpaceHealth, Prompt: "stored", PromptSelections: true}
	if got, day := c.PromptNow(t.Context(), stored); got.Prompt != "stored" || day != "" {
		t.Fatalf("without the module: %q %q", got.Prompt, day)
	}
	h.report = assistantwire.StrengthReportPrompt{Prompt: "assembled", Start: time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)}
	h.reportOK = true
	got, day := c.PromptNow(t.Context(), stored)
	if got.Prompt != "assembled" || got.PromptSelections || day != "2026-12-11" {
		t.Fatalf("assembled: %+v, day %q", got, day)
	}
	if want := answerlang.Of("ja"); want == "" || h.languages[len(h.languages)-1] != want {
		t.Fatalf("languages = %q, want the owner's %q", h.languages, want)
	}
	h.reportErr = errors.New("assembly failed")
	if got, day := c.PromptNow(t.Context(), stored); got.Prompt != "stored" || day != "" {
		t.Fatalf("on a failure: %q %q", got.Prompt, day)
	}
	asked := len(h.languages)
	for _, other := range []schedule.Task{{ID: "x", Prompt: "p"}, {ID: "y", WorkoutID: "w", Prompt: "p"}} {
		if got, day := c.PromptNow(t.Context(), other); got.Prompt != "p" || day != "" {
			t.Fatalf("not a Health workout report: %+v %q", got, day)
		}
	}
	if len(h.languages) != asked {
		t.Fatal("the module was asked about a task that is no Health workout report")
	}
}
