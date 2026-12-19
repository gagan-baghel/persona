package schedule

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// skipFixture, skipRequest and markSkip are the root's (schedule_skip_next_test.go), whose other skip tests keep them
// there; undoSkipPath came along with the only tests that use it. The store is a plain memory one: the root's fails a
// batch write on demand, which none of the tests here asks for.
func skipFixture(t *testing.T, task Task) (*Component, *hubST, *platformtest.MemStore) {
	t.Helper()
	st := &platformtest.MemStore{}
	if err := st.PutSetting(t.Context(), TasksKey, []Task{task}); err != nil {
		t.Fatal(err)
	}
	f := readyHubST()
	f.settings = &settingsL4{Timezone: "UTC"}
	return newServiceOnST(t, f, st), f, st
}

func skipRequest(t *testing.T, s *Component, method, path, role, body string, status int) Task {
	t.Helper()
	r := httptest.NewRequest(method, "/api/v1/assistant/tasks"+path, strings.NewReader(body))
	if role != "" {
		r.Header.Set(assistantwire.RoleHeader, role)
	}
	w := httptest.NewRecorder()
	serveST(s).ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s got %d, want %d: %s", method, path, w.Code, status, w.Body)
	}
	var out struct {
		Task  Task   `json:"task"`
		Tasks []Task `json:"tasks"`
	}
	if status == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Tasks) == 1 {
			return out.Tasks[0]
		}
	}
	return out.Task
}

func markSkip(t *testing.T, s *Component, id string, at time.Time) Task {
	t.Helper()
	return skipRequest(t, s, "POST", "/"+id+"/skip-next", "", fmt.Sprintf(`{"at":%q}`, at.Format(time.RFC3339Nano)), 200)
}

func undoSkipPath(task Task) string {
	query := url.Values{"at": {task.SkipNextAt.Format(time.RFC3339Nano)}, "token": {task.SkipNextToken}}
	return "/" + task.ID + "/skip-next?" + query.Encode()
}

func TestScheduleSkipNextOwnerAndOccurrenceFence(t *testing.T) {
	at := time.Now().UTC().Truncate(time.Second).Add(time.Hour + 123456789)
	task := Task{ID: "interval", Title: "Status report", Prompt: "Review progress", Repeat: RepeatInterval, EveryMinutes: 30, Enabled: true, At: at}
	s, f, st := skipFixture(t, task)
	path := "/interval/skip-next"
	valid := fmt.Sprintf(`{"at":%q}`, at.Format(time.RFC3339Nano))
	if row := skipRequest(t, s, "GET", "", "", "", 200); !row.CanSkipNext || !row.NextRun.Equal(at) {
		t.Fatalf("an active interval's view lacks its available skip: %+v", row)
	}
	for _, body := range []string{`{}`, `{"at":null}`, `{"at":"next week"}`, valid + `{}`, `{"at":"2040-01-01T00:00:00Z","enabled":false}`} {
		skipRequest(t, s, "POST", path, "", body, 400)
	}
	skipRequest(t, s, "POST", "/gone/skip-next", "", valid, 404)
	skipRequest(t, s, "POST", path, "answer", valid, 403)
	skipRequest(t, s, "POST", path, "", fmt.Sprintf(`{"at":%q}`, at.Add(time.Second).Format(time.RFC3339Nano)), 409)
	first := markSkip(t, s, task.ID, at)
	if !first.CanSkipNext || !first.SkipNextAt.Equal(at) || first.SkipNextToken == "" || first.SkipNextZone != "" {
		t.Fatalf("owner did not receive its pending marker: %+v", first)
	}
	if row := skipRequest(t, s, "GET", "", "answer", "", 200); row.CanSkipNext || row.SkipNextToken != "" || !row.SkipNextAt.Equal(at) {
		t.Fatalf("read-only task view has the wrong authority: %+v", row)
	}
	if retry := markSkip(t, s, task.ID, at); retry.SkipNextToken != first.SkipNextToken {
		t.Fatal("marking the same occurrence again replaced the pending operation")
	}
	restarted := newServiceOnST(t, f, st)
	if row := skipRequest(t, restarted, "GET", "", "", "", 200); !row.SkipNextAt.Equal(at) || row.SkipNextToken != first.SkipNextToken {
		t.Fatalf("pending skip changed across restart: %+v", row)
	}
	skipRequest(t, restarted, "DELETE", undoSkipPath(first), "answer", "", 403)
	skipRequest(t, restarted, "DELETE", undoSkipPath(first), "", "", 200)
	second := markSkip(t, restarted, task.ID, at)
	if second.SkipNextToken == first.SkipNextToken {
		t.Fatal("another owner skip of the same occurrence reused its old token")
	}
	skipRequest(t, restarted, "DELETE", undoSkipPath(first), "", "", 409)
	last := skipRequest(t, restarted, "DELETE", undoSkipPath(second), "", "", 200)
	if !last.SkipNextAt.IsZero() || last.SkipNextToken != "" || !last.Enabled || !last.NextRun.Equal(at) {
		t.Fatalf("cancel changed recurrence or retained a marker: %+v", last)
	}
	if _, runs := scheduleState(restarted); len(runs) != 0 {
		t.Fatalf("a mark/cancel recorded an execution: %+v", runs)
	}
}

func TestScheduleSkipNextPreservedAcrossOrdinaryAndConcurrentEdits(t *testing.T) {
	at := time.Now().UTC().Add(time.Hour)
	old := Task{ID: "interval", Title: "Status report", Prompt: "Review progress", Repeat: RepeatInterval, EveryMinutes: 30, Enabled: true, At: at}
	s, _, _ := skipFixture(t, old)
	saved := markSkip(t, s, old.ID, at)
	body := fmt.Sprintf(`{"title":"Rename","prompt":"Review progress","repeat":"interval","every_minutes":30,"at":%q,"enabled":true,"skip_next_at":"2040-01-01T00:00:00Z","skip_next_token":"forged"}`, at.Format(time.RFC3339Nano))
	row := skipRequest(t, s, "PUT", "/"+old.ID, "", body, 200)
	if row.Title != "Rename" || row.SkipNextToken != saved.SkipNextToken || !row.SkipNextAt.Equal(at) {
		t.Fatalf("an ordinary PUT did not preserve the real marker: %+v", row)
	}
	// A title edit was read before the marker was set. Validation can be slow and must not erase a newer marker.
	cur := old
	cur.SkipNextAt, cur.SkipNextToken = saved.SkipNextAt, saved.SkipNextToken
	edited := old
	edited.Title = "Concurrent rename"
	if err := MergeTaskEditRuntime(&edited, old, cur); err != nil || edited.SkipNextToken != saved.SkipNextToken {
		t.Fatalf("ordinary concurrent edit lost marker: %+v %v", edited, err)
	}
	for _, change := range []func(*Task){
		func(task *Task) { task.Enabled = false },
		func(task *Task) { task.EveryMinutes = 45 },
		func(task *Task) { task.At = at.Add(time.Minute) },
		func(task *Task) { task.Repeat = RepeatOnce },
		func(task *Task) { task.Until = at },
	} {
		edited := cur
		change(&edited)
		Rearm(cur, &edited, time.Now())
		if !edited.SkipNextAt.IsZero() || edited.SkipNextToken != "" {
			t.Fatalf("rule or availability changed but the marker survived: %+v", edited)
		}
	}
	// A pre-run edit cannot resurrect a marker consumed while the edit was being checked.
	consumed := cur
	consumed.ConsumeOwnerSkip("en")
	edited = cur
	edited.Title = "Rename after consumption"
	if err := MergeTaskEditRuntime(&edited, cur, consumed); err != nil || !edited.SkipNextAt.IsZero() || !edited.At.Equal(consumed.At) {
		t.Fatalf("edit attempted to restore consumed skip or former interval cursor: %+v %v", edited, err)
	}
}

func TestScheduleSkipNextZoneChangesOnlyInvalidateCalendarMarkers(t *testing.T) {
	for _, repeat := range []string{RepeatDaily, RepeatInterval} {
		t.Run(repeat, func(t *testing.T) {
			now := time.Now().UTC()
			task := Task{ID: "plan", Title: "Follow progress", Prompt: "Check the work.", Repeat: repeat, Enabled: true,
				At: now.Add(time.Hour), Time: now.Add(2 * time.Hour).Format("15:04"), EveryMinutes: 30}
			s, _, _ := skipFixture(t, task)
			at := task.Next(now, time.UTC)
			markSkip(t, s, task.ID, at)
			setZoneST(t, s, "Asia/Shanghai")
			s.RunDue(t.Context(), now)
			got, runs := scheduleState(s)
			if got[0].SkipNextAt.IsZero() != (repeat == RepeatDaily) || len(runs) != 0 {
				t.Fatalf("time zone change kept/canceled the wrong marker: %+v %+v", got, runs)
			}
		})
	}
}
