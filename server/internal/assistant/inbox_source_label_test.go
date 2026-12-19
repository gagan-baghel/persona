//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestInboxPostSourceLabel(t *testing.T) {
	h := postHub(t)
	ctx := context.Background()
	for _, args := range []string{
		`{"title":"Report","summary":"One result","reason":"Requested","source_label":"  Reports  "}`,
		`{"title":"Report","summary":"Updated result","reason":"Requested"}`,
	} {
		if _, err := h.Service.toolInboxPost(ctx, "m1", "s1", json.RawMessage(args)); err != nil {
			t.Fatal(err)
		}
	}
	items := postItems(h)
	if len(items) != 1 || items[0].Source != "assistant" || items[0].SourceLabel != "Reports" {
		t.Fatalf("repeated post should update the same assistant item: %+v", items)
	}
	args := `{"title":"Report","summary":"Result","reason":"Requested","source_label":"` + strings.Repeat("報", 25) + `"}`
	if _, err := h.Service.toolInboxPost(ctx, "m1", "s2", json.RawMessage(args)); err == nil {
		t.Fatal("post accepted a label longer than 24 characters")
	}

	for _, tc := range []struct {
		path  string
		count int
	}{
		{"/api/v1/inbox?source_label=Reports", 1},
		{"/api/v1/inbox?sources=all&source=assistant&source_label=Reports", 1},
		{"/api/v1/inbox?sources=all&source=github&source_label=Reports", 0},
	} {
		rec := httptest.NewRecorder()
		h.Service.ServeHTTP(rec, httptest.NewRequest("GET", tc.path, nil))
		var out inboxListResponse
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Items) != tc.count {
			t.Fatalf("%s: %d %s", tc.path, rec.Code, rec.Body)
		}
	}
}

func TestInboxSourceLabelIncludesStoredHistory(t *testing.T) {
	ctx := t.Context()
	h := postHub(t)
	now := time.Now()
	done := now.AddDate(0, 0, -30)
	stored := []byte(`{"id":"older","source":"assistant","source_label":"Archive","connector":{}}`)
	if err := h.st.PutInboxItem(ctx, "older", stored, done, &done); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.Service.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/inbox/done?source_label=Archive", nil))
	var page inboxHistoryPage
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &page) != nil || len(page.Items) != 1 || page.Items[0].ID != "older" {
		t.Fatalf("filtered history: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.Service.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/inbox/sources", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"source_label":"Archive"`) {
		t.Fatalf("the source options should include labels outside the load window: %d %s", rec.Code, rec.Body)
	}
}

func TestScheduledInboxDestination(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	h := postHub(t)
	attestScheduleOwnerTurn(t, h.Service, h.f, "server", "s1", "Schedule a daily report")
	if _, err := h.Service.schedule().ToolScheduleRoutine(ctx, "server", "s1", json.RawMessage(
		`{"title":"Report","prompt":"Read the report","time":"09:00","inbox":"every","inbox_source":"  Reports ","inbox_folder":" Work / Briefs ","user_requested":true}`)); err != nil {
		t.Fatal(err)
	}
	sc, err := h.Service.schedule().LockedSchedule(ctx)
	if err != nil {
		t.Fatal(err)
	}
	task := sc.Tasks[len(sc.Tasks)-1]
	sc.Mu.Unlock()
	if task.InboxSource != "Reports" || task.InboxFolder != "Work/Briefs" {
		t.Fatalf("saved destination: %+v", task)
	}

	rec := httptest.NewRecorder()
	h.Service.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/inbox/sources", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"source_label":"Reports"`) ||
		!strings.Contains(rec.Body.String(), `"source_label":"定时任务"`) {
		t.Fatalf("source options should include configured and default labels: %d %s", rec.Code, rec.Body)
	}

	now := time.Now()
	h.Service.schedule().NoteRound("server", "s2", task.ID, "", now)
	h.f.setItems(proto.Item{ID: "request", Role: "user", Kind: proto.KindText, Source: schedule.TaskMessageSource(task), Text: task.Prompt, TS: now})
	args := json.RawMessage(`{"title":"Report","summary":"One result","reason":"Scheduled"}`)
	if _, err := h.Service.toolInboxPost(ctx, "server", "s2", args); err != nil {
		t.Fatal(err)
	}
	items := postItems(h)
	if len(items) != 1 || items[0].Source != "assistant" || items[0].SourceLabel != "Reports" ||
		items[0].Folder != "Work/Briefs" || items[0].FolderBy != FolderByUser {
		t.Fatalf("scheduled items: %+v", items)
	}
}

func TestFollowupInboxDestinationSurvivesAnOlderTaskEdit(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	h := postHub(t)
	attestScheduleOwnerTurn(t, h.Service, h.f, "server", "s1", "In one hour, remind me to review the report")
	if _, err := h.Service.schedule().ToolScheduleFollowup(ctx, "server", "s1", json.RawMessage(
		`{"at":"1h","title":"Review","prompt":"Review the report","inbox":"every","inbox_source":" Reports ","inbox_folder":" Work / Briefs ","user_requested":true}`)); err != nil {
		t.Fatal(err)
	}
	sc, err := h.Service.schedule().LockedSchedule(ctx)
	if err != nil {
		t.Fatal(err)
	}
	task := sc.Tasks[len(sc.Tasks)-1]
	sc.Mu.Unlock()
	if task.Repeat != schedule.RepeatOnce || task.InboxSource != "Reports" || task.InboxFolder != "Work/Briefs" {
		t.Fatalf("follow-up destination: %+v", task)
	}
	rec := httptest.NewRecorder()
	h.Service.ServeHTTP(rec, httptest.NewRequest("PUT", "/api/v1/assistant/tasks/"+task.ID,
		strings.NewReader(`{"title":"Review the report"}`)))
	after, ok := taskByID(h.Service, task.ID)
	if rec.Code != 200 || !ok || after.InboxSource != "Reports" || after.InboxFolder != "Work/Briefs" {
		t.Fatalf("older edit should keep the destination: %d %s %+v", rec.Code, rec.Body, after)
	}
}

func TestScheduledInboxPostEveryDefaultsToScheduledTasks(t *testing.T) {
	ctx := t.Context()
	h := postHub(t)
	setTasks(h.Service, schedule.Task{ID: "fu_report", Title: "Report", Inbox: schedule.InboxEvery, RunMachineID: "server", RunSessionID: "s1"})
	h.f.setSessions("server", proto.Session{MachineID: "server", SessionID: "s1", Assistant: true, Status: proto.StatusIdle, LastText: "Result"})
	h.Service.inboxPostEvery(ctx, "server", "s1")
	items := postItems(h)
	if len(items) != 1 || items[0].Source != "assistant" || items[0].SourceLabel != "定时任务" {
		t.Fatalf("default scheduled source: %+v", items)
	}
}

func TestScheduledInboxPostUsesTheRunInASharedChat(t *testing.T) {
	ctx := t.Context()
	h := postHub(t)
	first := schedule.Task{ID: "fu_first", Title: "First", Inbox: schedule.InboxEvery, InboxSource: "First label", SessionID: "s1"}
	second := schedule.Task{ID: "fu_second", Title: "Second", Inbox: schedule.InboxEvery, InboxSource: "Second label", InboxFolder: "Reports", SessionID: "s1"}
	setTasks(h.Service, first, second)
	sc, err := h.Service.schedule().LockedSchedule(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sc.Runs = []schedule.ScheduleRun{{ID: "run_second", RefID: second.ID, SessionID: "s1", MachineID: "server", Status: schedule.RunOK}}
	sc.Mu.Unlock()
	h.f.setSessions("server", proto.Session{MachineID: "server", SessionID: "s1", Assistant: true, Status: proto.StatusIdle, LastText: "Result"})
	h.Service.inboxPostEvery(ctx, "server", "s1")
	items := postItems(h)
	if len(items) != 1 || items[0].SourceLabel != "Second label" || items[0].Folder != "Reports" {
		t.Fatalf("shared chat used the wrong destination: %+v", items)
	}
}
