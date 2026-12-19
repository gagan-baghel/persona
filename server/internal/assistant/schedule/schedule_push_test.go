package schedule

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A task that pushes only what its runs send never runs in the main conversation (#2396): set from the app, a
// follow-up that ran in the main one moves to its own; switched back, it stays there.
func TestQuietTaskRunsInItsOwnConversation(t *testing.T) {
	h := newStorelessST(t, newFakeHubST().withMachine())
	setSettingsST(h, func(v *settingsST) { v.Main, v.MachineID = "main-1", "server" })
	setTasks(h, Task{ID: "fu_1", Title: "新邮件", Prompt: "看看邮箱", Repeat: RepeatInterval, EveryMinutes: 5, At: time.Now().Add(time.Minute),
		Enabled: true, MachineID: "server", SessionID: "main-1"})
	put := func(body string) {
		t.Helper()
		rec := httptest.NewRecorder()
		serveST(h).ServeHTTP(rec, httptest.NewRequest("PUT", "/api/v1/assistant/tasks/fu_1", strings.NewReader(body)))
		if rec.Code != 200 {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
	}
	put(`{"title":"新邮件","prompt":"看看邮箱","repeat":"interval","every_minutes":5,"enabled":true,"session_id":"main-1","push":"asked"}`)
	if got, _ := taskByID(h, "fu_1"); got.Push != PushAsked || got.SessionID != "" {
		t.Fatalf("push asked moves it to its own conversation: %+v", got)
	}
	put(`{"title":"新邮件","prompt":"看看邮箱","repeat":"interval","every_minutes":5,"enabled":true,"push":""}`)
	if got, _ := taskByID(h, "fu_1"); got.Push != PushEvery || got.SessionID != "" {
		t.Fatalf("switched back, it keeps its own conversation: %+v", got)
	}
	// The snapshot tells the hub (TaskView.Push), which leaves that conversation's finished turns unpushed.
	put(`{"title":"新邮件","prompt":"看看邮箱","repeat":"interval","every_minutes":5,"enabled":true,"push":"asked"}`)
	views := h.TaskViews(context.Background())
	if len(views) != 1 || views[0].Push != PushAsked {
		t.Fatalf("task views: %+v", views)
	}
}

// The app sets push "asked" on a follow-up that goes on in a conversation other than the main one: it keeps that
// conversation, as the API reads back (#3673).
func TestQuietFollowupKeepsItsConversationThroughTheApp(t *testing.T) {
	h := newStorelessST(t, newFakeHubST().withMachine())
	setSettingsST(h, func(v *settingsST) { v.Main, v.MachineID = "main-1", "server" })
	setTasks(h, Task{ID: "fu_1", Title: "巡检", Prompt: "巡检一遍待办", Repeat: RepeatInterval, EveryMinutes: 30, At: time.Now().Add(time.Minute),
		Enabled: true, MachineID: "server", SessionID: "lead1"})
	rec := httptest.NewRecorder()
	serveST(h).ServeHTTP(rec, httptest.NewRequest("PUT", "/api/v1/assistant/tasks/fu_1", strings.NewReader(
		`{"title":"巡检","prompt":"巡检一遍待办","repeat":"interval","every_minutes":30,"enabled":true,"machine_id":"server","session_id":"lead1","push":"asked"}`)))
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	got, _ := taskByID(h, "fu_1")
	if got.Push != PushAsked || got.SessionID != "lead1" {
		t.Fatalf("push asked keeps the conversation it came from: %+v", got)
	}
	list := httptest.NewRecorder()
	serveST(h).ServeHTTP(list, httptest.NewRequest("GET", "/api/v1/assistant/tasks", nil))
	if body := list.Body.String(); !strings.Contains(body, `"session_id":"lead1"`) || !strings.Contains(body, `"push":"asked"`) {
		t.Fatalf("read back: %s", body)
	}
}
