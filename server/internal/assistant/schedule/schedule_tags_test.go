package schedule

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestTaskTagsNormalization(t *testing.T) {
	for _, tc := range []struct {
		name     string
		in, want []string
		invalid  bool
	}{
		{"missing", nil, []string{}, false},
		{"trim and deduplicate", []string{" work ", "", "巡检", "work", "Work", "  "}, []string{"work", "巡检", "Work"}, false},
		{"unicode boundary", []string{strings.Repeat("巡", 64)}, []string{strings.Repeat("巡", 64)}, false},
		{"too long", []string{strings.Repeat("巡", 65)}, nil, true},
		{"too many", strings.Fields("a b c d e f g h i j k l m n o p q"), nil, true},
		{"count after normalization", strings.Fields("a b c d e f g h i j k l m n o p p p"), strings.Fields("a b c d e f g h i j k l m n o p"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeTaskTags(tc.in)
			if (err != nil) != tc.invalid || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, %v; want %v (invalid %v)", got, err, tc.want, tc.invalid)
			}
		})
	}
}

func TestTaskTagsSparseEdit(t *testing.T) {
	old := Task{Title: "Daily", Prompt: "Summarize", Repeat: RepeatDaily, Time: "09:00", Tags: []string{"work"}}
	for _, tc := range []struct {
		body string
		want []string
	}{
		{`{"title":"Changed"}`, []string{"work"}},
		{`{"tags":[]}`, []string{}},
		{`{"tags":null}`, []string{}},
		{`{"tags":[" news ","news"]}`, []string{"news"}},
	} {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(tc.body), &raw); err != nil {
			t.Fatal(err)
		}
		in, err := decodeTaskEdit(raw, old)
		if err != nil {
			t.Fatal(err)
		}
		updated := editTask(old, in, time.Unix(1800000000, 0))
		if err := CheckTask(&updated, time.Unix(1800000000, 0)); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(updated.Tags, tc.want) {
			t.Fatalf("%s: got %v", tc.body, updated.Tags)
		}
		if old.Tags[0] != "work" {
			t.Fatal("edit mutated stored tags")
		}
	}
}

type tagsTestHost struct{ *hostL4 }

func (h *tagsTestHost) KnownMain(context.Context) (string, bool) { return "", true }

func (h *tagsTestHost) SettingsMachineID(context.Context) string { return "" }
func (h *tagsTestHost) MachineFallbackScheduleMachine(_ context.Context, machine string, _ time.Time) string {
	return machine
}
func (h *tagsTestHost) DefaultPermissionMode(context.Context) string { return "default" }

type tagsModelHost struct{ *modelsTestHost }

func (h *tagsModelHost) TaskViews(context.Context) []assistantwire.TaskView { return nil }

func (h *tagsModelHost) Lang(context.Context) i18n.Lang { return i18n.Default }

func (h *tagsTestHost) WithTaskViewMemo(ctx context.Context) context.Context { return ctx }

func TestTaskTagsRoutes(t *testing.T) {
	st := &platformtest.MemStore{}
	tasks := []Task{
		{ID: "tagged", Title: "Tagged", Prompt: "Summarize", Repeat: RepeatDaily, Time: "09:00", Tags: []string{"work"}},
		{ID: "legacy", Title: "Legacy", Prompt: "Summarize", Repeat: RepeatDaily, Time: "09:00"},
	}
	if err := st.PutSetting(t.Context(), TasksKey, tasks); err != nil {
		t.Fatal(err)
	}
	c := newServiceOnL4(t, newFakeHubL4(), st)
	base := c.host.(*hostL4).FakeBase
	c.host.(*hostL4).models = models.New(&tagsModelHost{&modelsTestHost{base: base}})
	c.host = &tagsTestHost{c.host.(*hostL4)}
	c.ScheduleRoutes()
	for _, tc := range []struct {
		query string
		count int
	}{{"", 2}, {"?tag=work", 1}, {"?tag=missing", 0}, {"?tag=%20work%20", 1}, {"?tag=Work", 0}} {
		response := httptest.NewRecorder()
		base.Route("GET /api/v1/assistant/tasks")(response, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/tasks"+tc.query, nil))
		if response.Code != http.StatusOK {
			t.Fatalf("%s: %s", tc.query, response.Body.String())
		}
		var body struct {
			Tasks []Task `json:"tasks"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body.Tasks) != tc.count {
			t.Fatalf("%s: %s", tc.query, response.Body.String())
		}
		for _, task := range body.Tasks {
			if task.Tags == nil {
				t.Fatal("legacy tags must be an empty array")
			}
		}
	}
	request := httptest.NewRequest(http.MethodPut, "/api/v1/assistant/tasks/tagged", strings.NewReader(`{"tags":[" updated ","updated"]}`))
	request.SetPathValue("id", "tagged")
	response := httptest.NewRecorder()
	base.Route("PUT /api/v1/assistant/tasks/{id}")(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("edit: %s", response.Body.String())
	}

	for _, tc := range []struct {
		method, body string
		status       int
	}{
		{http.MethodPatch, `{"tags":[]}`, http.StatusOK},
		{http.MethodPut, `{"tags":"invalid"}`, http.StatusBadRequest},
		{http.MethodPut, `{"tags":["` + strings.Repeat("x", 65) + `"]}`, http.StatusBadRequest},
		{http.MethodPut, `{"tags":["updated"]}`, http.StatusOK},
		{http.MethodPut, `{"title":"Metadata edit"}`, http.StatusOK},
	} {
		req := httptest.NewRequest(tc.method, "/api/v1/assistant/tasks/tagged", strings.NewReader(tc.body))
		req.SetPathValue("id", "tagged")
		res := httptest.NewRecorder()
		base.Route(tc.method+" /api/v1/assistant/tasks/{id}")(res, req)
		if res.Code != tc.status {
			t.Fatalf("%s %s: %d %s", tc.method, tc.body, res.Code, res.Body.String())
		}
	}
	create := httptest.NewRecorder()
	base.Route("POST /api/v1/assistant/tasks")(create, httptest.NewRequest(http.MethodPost, "/api/v1/assistant/tasks", strings.NewReader(`{"title":"New task","prompt":"Summarize","repeat":"daily","time":"09:00","tags":[" new ","new"]}`)))
	if create.Code != http.StatusOK {
		t.Fatalf("create: %d %s", create.Code, create.Body.String())
	}
	var created struct {
		Task Task `json:"task"`
	}
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(created.Task.Tags, []string{"new"}) {
		t.Fatalf("created tags %v", created.Task.Tags)
	}
	var stored []Task
	if _, err := st.Setting(t.Context(), TasksKey, &stored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stored[0].Tags, []string{"updated"}) {
		t.Fatalf("stored tags %v", stored[0].Tags)
	}
}

func TestTaskTagsDefinition(t *testing.T) {
	old := Task{Title: "Daily"}
	if !sameTaskDefinition(old, Task{Title: "Daily", Tags: []string{}}) {
		t.Fatal("empty tags changed legacy definition")
	}
	if sameTaskDefinition(old, Task{Title: "Daily", Tags: []string{"work"}}) {
		t.Fatal("tag-only edit ignored by no-op or stale-edit checks")
	}
}

type tagsPauseHost struct {
	*tagsTestHost
	cards int
}

func (h *tagsPauseHost) ValidateScheduleTodo(context.Context, string, *string) error { return nil }
func (h *tagsPauseHost) SelfSpace(context.Context, string) (string, bool)            { return "", true }
func (h *tagsPauseHost) SettingCardWait() time.Duration                              { return time.Minute }
func (h *tagsPauseHost) WaitPreparedCard(context.Context, proto.Interaction, approval.Operation) (approval.Outcome, error) {
	h.cards++
	return approval.Outcome{Text: "needs approval"}, nil
}

func TestRoutinePauseWithTagsRequiresConsent(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		cards       int
	}{
		{"pure pause", "", 0},
		{"replace tags", `,"tags":["new"]`, 1},
		{"clear tags", `,"tags":[]`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &scheduleWriteStore{Store: &platformtest.MemStore{}}
			old := Task{ID: "daily", Title: "Daily", Prompt: "Summarize", Repeat: RepeatDaily, Time: "09:00", Enabled: true, Tags: []string{"old"}}
			if err := st.PutSetting(t.Context(), TasksKey, []Task{old}); err != nil {
				t.Fatal(err)
			}
			c := newServiceOnL4(t, newFakeHubL4(), st)
			c.host.(*hostL4).models = models.New(&tagsModelHost{&modelsTestHost{base: c.host.(*hostL4).FakeBase}})
			h := &tagsPauseHost{tagsTestHost: &tagsTestHost{c.host.(*hostL4)}}
			c.host = h
			// Stop the pure-pause commit at storage, before unrelated model and broadcast work.
			st.failWrites(TasksKey)
			out, err := c.ToolScheduleRoutine(t.Context(), "server", "chat", json.RawMessage(`{"id":"daily","enabled":false`+tc.extra+`}`))
			if h.cards != tc.cards {
				t.Fatalf("cards=%d, want %d; result=%q err=%v", h.cards, tc.cards, out, err)
			}
			if tc.cards > 0 && (err != nil || out != "needs approval") {
				t.Fatalf("consent: %q, %v", out, err)
			}
			if tc.cards == 0 && err == nil {
				t.Fatal("pure pause never attempted its storage write")
			}
			var stored []Task
			if _, err := st.Setting(t.Context(), TasksKey, &stored); err != nil {
				t.Fatal(err)
			}
			if len(stored) != 1 || !stored[0].Enabled || !reflect.DeepEqual(stored[0].Tags, old.Tags) {
				t.Fatalf("changed without consent: %+v", stored)
			}
		})
	}
}

// A task saved before tags has no tags field. Renaming or pausing it with selected content does not change its run
// settings: the edit succeeds from every client, and nothing asks its computer to check the selections again (#29333).
func TestTaskTagsMissingKeepsSelectedTaskEditsLocal(t *testing.T) {
	const prompt = `<persona-context kind="skill" ref="review">Review</persona-context>` + "\n\nReview notes"
	saved := `[{"id":"job","title":"Review","prompt":` + strconv.Quote(prompt) + `,"prompt_selections":true,` +
		`"repeat":"daily","time":"12:00","weekdays":[1,3],"enabled":true,"machine_id":"box","session_id":"source"}]`
	legacy := `{"routines":[{"id":"job","title":"Renamed","prompt":` + strconv.Quote(prompt) + `,"time":"12:00","weekdays":[1,3],"enabled":false}]}`
	for _, tc := range []struct {
		name, route, path, body, title string
		enabled                        bool
	}{
		{"rename", "PUT /api/v1/assistant/tasks/{id}", "/api/v1/assistant/tasks/job", `{"title":"Renamed"}`, "Renamed", true},
		{"pause", assistantwire.RoutePatchTask, "/api/v1/assistant/tasks/job", `{"enabled":false}`, "Review", false},
		{"legacy routines client", "PUT /api/v1/assistant/routines", "/api/v1/assistant/routines", legacy, "Renamed", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &platformtest.MemStore{}
			st.SetRaw(TasksKey, []byte(saved))
			f := newFakeHubL4()
			c := newServiceOnL4(t, f, st)
			base := c.host.(*hostL4).FakeBase
			c.host.(*hostL4).models = models.New(&tagsModelHost{&modelsTestHost{base: base}})
			var mu sync.Mutex
			var asked []string
			base.HandleCalls(func(ctx context.Context, device, method string, params any) (any, error) {
				mu.Lock()
				asked = append(asked, device+" "+method)
				mu.Unlock()
				return f.call(ctx, device, method, params)
			})
			c.host = &tagsTestHost{c.host.(*hostL4)}
			c.ScheduleRoutes()
			method, _, _ := strings.Cut(tc.route, " ")
			req := httptest.NewRequest(method, tc.path, strings.NewReader(tc.body))
			req.SetPathValue("id", "job")
			res := httptest.NewRecorder()
			base.Route(tc.route)(res, req)
			var stored []Task
			if _, err := st.Setting(t.Context(), TasksKey, &stored); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if res.Code != http.StatusOK || len(stored) != 1 || slices.Contains(asked, "box assistant.content") {
				t.Fatalf("edit: %d %s; asked %v; stored %+v", res.Code, res.Body.String(), asked, stored)
			}
			got := stored[0]
			if got.Title != tc.title || got.Enabled != tc.enabled || got.Prompt != prompt || !got.PromptSelections ||
				got.MachineID != "box" || got.SessionID != "source" || len(got.Tags) != 0 {
				t.Fatalf("edit changed the task's selections, source or tags: %+v", got)
			}
		})
	}
}
