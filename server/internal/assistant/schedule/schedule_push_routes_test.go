package schedule

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// The app sets a task's "Push when done" (#2396): POST and PUT take push; a PUT without it — an app that does not know the
// field — keeps it, so does the old app's routines PUT; null, a number or an unknown word is refused, not taken for
// "every".
func TestTaskPushThroughTheApp(t *testing.T) {
	h, do := routesL4(t, newFakeHubL4(), nil)
	created := func(rec *httptest.ResponseRecorder) Task {
		t.Helper()
		var out struct{ Task Task }
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		return out.Task
	}
	push := func(id string) string {
		t.Helper()
		task, ok := taskByID(h, id)
		if !ok {
			t.Fatalf("no task %s", id)
		}
		return task.Push
	}

	// New recurring tasks created without push default to asked (#21109); explicit push "" pushes every run;
	// new one-shot tasks without push still push every run.
	plain := created(do("POST", "/api/v1/assistant/tasks", `{"title":"早报","prompt":"给我早报","repeat":"daily","time":"09:00","enabled":true,"push":""}`))
	if plain.Push != PushEvery {
		t.Fatalf("a daily task created with explicit push \"\" pushes every run: %+v", plain)
	}
	dailyDefault := created(do("POST", "/api/v1/assistant/tasks", `{"title":"每日巡检","prompt":"有异常才提醒","repeat":"daily","time":"10:00","enabled":true}`))
	if dailyDefault.Push != PushAsked {
		t.Fatalf("a daily task created without push defaults to asked: %+v", dailyDefault)
	}
	intervalDefault := created(do("POST", "/api/v1/assistant/tasks", `{"title":"间隔巡检","prompt":"检查状态","repeat":"interval","every_minutes":15,"enabled":true}`))
	if intervalDefault.Push != PushAsked {
		t.Fatalf("an interval task created without push defaults to asked: %+v", intervalDefault)
	}
	cronDefault := created(do("POST", "/api/v1/assistant/tasks", `{"title":"定时巡检","prompt":"检查状态","repeat":"cron","cron":"0 9 * * 1-5","enabled":true}`))
	if cronDefault.Push != PushAsked {
		t.Fatalf("a cron task created without push defaults to asked: %+v", cronDefault)
	}
	onceDefault := created(do("POST", "/api/v1/assistant/tasks", `{"title":"喝水","prompt":"提醒我喝水","repeat":"once","at":"2099-01-01T09:00:00Z","enabled":true}`))
	if onceDefault.Push != PushEvery {
		t.Fatalf("a one-shot task created without push still pushes every run: %+v", onceDefault)
	}
	mail := created(do("POST", "/api/v1/assistant/tasks", `{"title":"新邮件","prompt":"看看邮箱","repeat":"interval","every_minutes":5,"enabled":true,"push":"asked"}`))
	if mail.Push != PushAsked || !strings.Contains(do("GET", "/api/v1/assistant/tasks", "").Body.String(), `"push":"asked"`) {
		t.Fatalf("created with push asked: %+v", mail)
	}

	body := `{"title":"新邮件","prompt":"看看邮箱有没有新的","repeat":"interval","every_minutes":5,"enabled":false}`
	if rec := do("PUT", "/api/v1/assistant/tasks/"+mail.ID, body); rec.Code != 200 || push(mail.ID) != PushAsked {
		t.Fatalf("a PUT without push keeps it: %d %s, push %q", rec.Code, rec.Body, push(mail.ID))
	}
	for _, bad := range []string{`null`, `1`, `"sometimes"`} {
		with := strings.TrimSuffix(body, "}") + `,"push":` + bad + `}`
		if rec := do("PUT", "/api/v1/assistant/tasks/"+mail.ID, with); rec.Code != 400 || push(mail.ID) != PushAsked {
			t.Fatalf("push %s is refused and changes nothing: %d %s, push %q", bad, rec.Code, rec.Body, push(mail.ID))
		}
		if rec := do("POST", "/api/v1/assistant/tasks", with); rec.Code != 400 {
			t.Fatalf("a new task with push %s is refused: %d %s", bad, rec.Code, rec.Body)
		}
	}
	if rec := do("PUT", "/api/v1/assistant/tasks/"+mail.ID, strings.TrimSuffix(body, "}")+`,"push":""}`); rec.Code != 200 || push(mail.ID) != PushEvery {
		t.Fatalf("push \"\" sets every run: %d %s, push %q", rec.Code, rec.Body, push(mail.ID))
	}

	// The app from before 2026-10-31 saves its routines (the daily tasks) as a list without the field.
	daily := created(do("POST", "/api/v1/assistant/tasks", `{"title":"日报","prompt":"有要紧的才说","repeat":"daily","time":"18:00","enabled":true,"push":"asked"}`))
	routines := `{"routines":[{"id":"` + plain.ID + `","title":"早报","prompt":"给我早报","time":"09:00","enabled":true},` +
		`{"id":"` + daily.ID + `","title":"日报","prompt":"有要紧的才说","time":"18:30","enabled":true}]}`
	if rec := do("PUT", "/api/v1/assistant/routines", routines); rec.Code != 200 {
		t.Fatalf("routines: %d %s", rec.Code, rec.Body)
	}
	if got, _ := taskByID(h, daily.ID); got.Push != PushAsked || got.Time != "18:30" {
		t.Fatalf("the old app's routines PUT keeps push: %+v", got)
	}
}
