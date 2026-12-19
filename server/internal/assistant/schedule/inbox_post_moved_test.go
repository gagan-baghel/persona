package schedule

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// A task's inbox setting through the app: POST and PUT take it; a PUT without it (an app that does not know the field)
// and the old app's routines PUT keep it; a bad word is refused.
func TestTaskInboxThroughTheApp(t *testing.T) {
	h := newStorelessST(t, newFakeHubST())
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		serveST(h).ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}
	created := func(rec *httptest.ResponseRecorder) Task {
		t.Helper()
		var out struct{ Task Task }
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		return out.Task
	}
	mode := func(id string) string {
		task, ok := taskByID(h, id)
		if !ok {
			t.Fatalf("no task %s", id)
		}
		return task.Inbox
	}
	plain := created(do("POST", "/api/v1/assistant/tasks", `{"title":"早报","prompt":"给我早报","repeat":"daily","time":"09:00","enabled":true}`))
	if plain.Inbox != InboxOff {
		t.Fatalf("a task made without the setting puts nothing in the Inbox: %+v", plain)
	}
	watch := created(do("POST", "/api/v1/assistant/tasks", `{"title":"价格","prompt":"看看降价","repeat":"interval","every_minutes":30,"enabled":true,"push":"asked","inbox":"worthy"}`))
	if watch.Inbox != InboxWorthy || watch.Push != PushAsked {
		t.Fatalf("created with inbox worthy: %+v", watch)
	}
	body := `{"title":"价格","prompt":"看看降价了没","repeat":"interval","every_minutes":30,"enabled":true}`
	if rec := do("PUT", "/api/v1/assistant/tasks/"+watch.ID, body); rec.Code != 200 || mode(watch.ID) != InboxWorthy {
		t.Fatalf("a PUT without it keeps it: %d %s, %q", rec.Code, rec.Body, mode(watch.ID))
	}
	for _, bad := range []string{`null`, `1`, `"sometimes"`} {
		with := strings.TrimSuffix(body, "}") + `,"inbox":` + bad + `}`
		if rec := do("PUT", "/api/v1/assistant/tasks/"+watch.ID, with); rec.Code != 400 || mode(watch.ID) != InboxWorthy {
			t.Fatalf("inbox %s is refused and changes nothing: %d %s, %q", bad, rec.Code, rec.Body, mode(watch.ID))
		}
	}
	if rec := do("PUT", "/api/v1/assistant/tasks/"+watch.ID, strings.TrimSuffix(body, "}")+`,"inbox":"every"}`); rec.Code != 200 || mode(watch.ID) != InboxEvery {
		t.Fatalf("every: %d %s, %q", rec.Code, rec.Body, mode(watch.ID))
	}
	if rec := do("PUT", "/api/v1/assistant/tasks/"+watch.ID, strings.TrimSuffix(body, "}")+`,"inbox":"off"}`); rec.Code != 200 || mode(watch.ID) != InboxOff {
		t.Fatalf("off: %d %s, %q", rec.Code, rec.Body, mode(watch.ID))
	}
	daily := created(do("POST", "/api/v1/assistant/tasks", `{"title":"日报","prompt":"总结","repeat":"daily","time":"18:00","enabled":true,"inbox":"every"}`))
	routines := `{"routines":[{"id":"` + daily.ID + `","title":"日报","prompt":"总结","time":"18:30","enabled":true}]}`
	if rec := do("PUT", "/api/v1/assistant/routines", routines); rec.Code != 200 {
		t.Fatalf("routines: %d %s", rec.Code, rec.Body)
	}
	if got, _ := taskByID(h, daily.ID); got.Inbox != InboxEvery || got.Time != "18:30" {
		t.Fatalf("the old app's routines PUT keeps the setting: %+v", got)
	}
}
