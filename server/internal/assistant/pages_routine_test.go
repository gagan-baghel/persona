//go:build !assistant_shard || assistant_cards_views

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/views"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func callToolText(s *Service, machine, session, name string, args map[string]any) (string, error) {
	raw, _ := json.Marshal(args)
	res := s.Tool(context.Background(), ToolCall{Name: name, Arguments: raw, MachineID: machine, SessionID: session})
	var b strings.Builder
	for _, c := range res.Content {
		b.WriteString(c.Text)
	}
	if res.IsError {
		return "", errors.New(b.String())
	}
	return b.String(), nil
}

func postCardActionValues(t *testing.T, s *Service, conversation, card, action string, values map[string]string) (int, map[string]any) {
	t.Helper()
	payload := map[string]any{
		"action":        action,
		"client_msg_id": "tap-" + randomHex(4),
	}
	if values != nil {
		payload["values"] = values
	}
	body, _ := json.Marshal(payload)
	r := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations/"+conversation+"/views/"+card+"/actions", strings.NewReader(string(body)))
	r.Header.Set(extwire.HeaderDevice, "phone")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func findTaskByPage(t *testing.T, s *Service, pageID string) (schedule.Task, bool) {
	t.Helper()
	sc, err := s.schedule().LockedSchedule(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Mu.Unlock()
	for _, task := range sc.Tasks {
		if task.PageID == pageID {
			return task, true
		}
	}
	return schedule.Task{}, false
}

func countTasksByPage(t *testing.T, s *Service, pageID string) int {
	t.Helper()
	sc, err := s.schedule().LockedSchedule(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Mu.Unlock()
	n := 0
	for _, task := range sc.Tasks {
		if task.PageID == pageID {
			n++
		}
	}
	return n
}

func readPreviewCard(t *testing.T, database *db.DB, session, cardID string) *wire.View {
	t.Helper()
	row, err := database.AssistantView(context.Background(), session, cardID)
	if err != nil {
		t.Fatal(err)
	}
	v, err := wire.ParseAssistantView(row.View)
	if err != nil {
		t.Fatalf("preview card invalid: %v", err)
	}
	return v
}

func sectionItemByKey(v *wire.View, key string) (wire.Component, bool) {
	for _, sec := range v.Sections {
		for _, item := range sec.Items {
			if item.Key == key {
				return item, true
			}
		}
	}
	return wire.Component{}, false
}

// End-to-end watch draft flow: page create (watch without view) -> preview shows Checks / How often / Shows /
// Alert switch (off) / Overview switch (off) -> schedule_routine(page_id) stores held routine and redraws preview
// with frequency -> Keep applies switches, grants data-only right, and arms routine -> remove/restore toggle
// routine -> deleting routine in Scheduled tasks unbinds page -> rebinding on kept page grants from conversation ->
// owner Delete now & 30-day purge leave no routine.
func TestPageWatchDraftPreviewKeepAndRoutineLifecycle(t *testing.T) {
	s, hub, database := pagesToolService(t)
	ctx := context.Background()

	watch := map[string]any{
		"question": "Monthly cloud spend",
		"display":  "number",
		"unit":     "USD",
		"alert":    map[string]any{"when": "above", "value": 100},
	}
	created := mustCallPage(t, s, "conv-1", map[string]any{
		"action": "create",
		"title":  "Cloud Spend",
		"icon":   "chart",
		"why":    "Keep an eye on monthly spend.",
		"watch":  watch,
	})
	pageID := created["id"].(string)
	p, err := database.AssistantPage(ctx, pageID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != db.AssistantPageDraft || string(p.View) != "{}" {
		t.Fatalf("draft: status=%q view=%s", p.Status, p.View)
	}

	preview := readPreviewCard(t, database, "conv-1", p.OfferView)
	checks, ok := sectionItemByKey(preview, "persona.watch.checks")
	if !ok || checks.Title != "Checks" || checks.Subtitle != "Monthly cloud spend" {
		t.Fatalf("checks item: %+v ok=%v", checks, ok)
	}
	often, ok := sectionItemByKey(preview, "persona.watch.often")
	if !ok || often.Title != "How often" || often.Subtitle != "Not scheduled yet" {
		t.Fatalf("often item before routine: %+v ok=%v", often, ok)
	}
	shows, ok := sectionItemByKey(preview, "persona.watch.shows")
	if !ok || shows.Title != "Shows" || shows.Subtitle != "A number (USD)" {
		t.Fatalf("shows item: %+v ok=%v", shows, ok)
	}
	alertSwitch, ok := sectionItemByKey(preview, "persona.offer.alert")
	if !ok || alertSwitch.Type != wire.ComponentField || alertSwitch.Kind != wire.FieldKindToggle || alertSwitch.Name != views.PageOfferFieldAlert || alertSwitch.Value != "false" || !strings.Contains(alertSwitch.Label, "100 USD") {
		t.Fatalf("alert switch: %+v ok=%v", alertSwitch, ok)
	}
	ovSwitch, ok := sectionItemByKey(preview, "persona.offer.overview")
	if !ok || ovSwitch.Type != wire.ComponentField || ovSwitch.Kind != wire.FieldKindToggle || ovSwitch.Name != views.PageOfferFieldOverview || ovSwitch.Value != "false" || ovSwitch.Label != "Show on Overview" {
		t.Fatalf("overview switch: %+v ok=%v", ovSwitch, ok)
	}
	for _, btnKey := range []string{views.PageOfferKeep, views.PageOfferKeepPin, views.PageOfferNotNow} {
		btn, ok := sectionItemByKey(preview, btnKey)
		if !ok || btn.Action == nil || !btn.Action.Submit {
			t.Fatalf("button %s must have submit=true: %+v", btnKey, btn)
		}
	}

	// Bind routine to the draft: stored held (Enabled: false), preview redrawn with frequency.
	reply, err := callToolText(s, "server", "conv-1", "schedule_routine", map[string]any{
		"page_id":  pageID,
		"title":    "Cloud Spend Refresh",
		"prompt":   "Check billing API and patch Cloud Spend.",
		"time":     "09:00",
		"weekdays": []int{1, 2, 3, 4, 5},
	})
	if err != nil {
		t.Fatalf("schedule_routine on draft: %v", err)
	}
	if !strings.Contains(reply, "held until the owner taps Keep") {
		t.Fatalf("expected held message, got: %s", reply)
	}
	rt, found := findTaskByPage(t, s, pageID)
	if !found {
		t.Fatal("routine not stored")
	}
	if rt.Enabled || rt.Push != schedule.PushAsked || rt.Inbox != schedule.InboxOff || rt.Report || rt.TodoID != "" || rt.SessionID != "" {
		t.Fatalf("draft routine invariants violated: %+v", rt)
	}
	// Preview redrawn with weekday frequency.
	preview = readPreviewCard(t, database, "conv-1", p.OfferView)
	often, _ = sectionItemByKey(preview, "persona.watch.often")
	if often.Subtitle != "Weekdays at 09:00" {
		t.Fatalf("expected preview frequency 'Weekdays at 09:00', got %q", often.Subtitle)
	}

	// Second routine without id refused naming the first's id.
	if _, err := callToolText(s, "server", "conv-1", "schedule_routine", map[string]any{
		"page_id": pageID,
		"title":   "Duplicate",
		"prompt":  "Check again.",
		"time":    "10:00",
	}); err == nil || !strings.Contains(err.Error(), rt.ID) {
		t.Fatalf("expected duplicate routine refusal naming %s, got: %v", rt.ID, err)
	}
	// Editing existing routine updates preview frequency and stays held on draft.
	if _, err := callToolText(s, "server", "conv-1", "schedule_routine", map[string]any{
		"id":      rt.ID,
		"cron":    "@hourly",
		"enabled": true, // must stay held until Keep
	}); err != nil {
		t.Fatalf("edit draft routine: %v", err)
	}
	rt, _ = findTaskByPage(t, s, pageID)
	if rt.Enabled || rt.Repeat != schedule.RepeatCron || rt.Cron != "@hourly" {
		t.Fatalf("edited draft routine should remain held with @hourly: %+v", rt)
	}
	preview = readPreviewCard(t, database, "conv-1", p.OfferView)
	often, _ = sectionItemByKey(preview, "persona.watch.often")
	if often.Subtitle == "Not scheduled yet" || often.Subtitle == "" {
		t.Fatalf("preview frequency not updated for @hourly: %q", often.Subtitle)
	}

	// Changing page_id on an existing routine is refused.
	if _, err := callToolText(s, "server", "conv-1", "schedule_routine", map[string]any{
		"id":      rt.ID,
		"page_id": db.NewAssistantPageID(),
	}); err == nil || !strings.Contains(err.Error(), "page_id") {
		t.Fatalf("expected page_id immutable error, got: %v", err)
	}

	// Owner taps Keep with alert=true and on_overview=true.
	code, _ := postCardActionValues(t, s, "conv-1", p.OfferView, views.PageOfferKeep, map[string]string{
		views.PageOfferFieldAlert:    "true",
		views.PageOfferFieldOverview: "true",
	})
	if code != http.StatusOK {
		t.Fatalf("Keep returned HTTP %d", code)
	}
	kept, err := database.AssistantPage(ctx, pageID)
	if err != nil {
		t.Fatal(err)
	}
	if kept.Status != db.AssistantPageActive || !kept.Alert.On || !kept.OnOverview || kept.RoutineID != rt.ID {
		t.Fatalf("kept page mismatch: status=%q alert=%+v overview=%v routine=%q", kept.Status, kept.Alert, kept.OnOverview, kept.RoutineID)
	}
	if countTasksByPage(t, s, pageID) != 1 {
		t.Fatalf("expected exactly 1 routine for page, got %d", countTasksByPage(t, s, pageID))
	}
	rt, _ = findTaskByPage(t, s, pageID)
	if !rt.Enabled {
		t.Fatalf("routine should be armed/enabled after Keep: %+v", rt)
	}
	grants, err := database.AssistantPageGrants(ctx, pageID)
	if err != nil {
		t.Fatal(err)
	}
	if len(grants) != 1 || grants[0].GranteeKind != db.AssistantPageGrantRoutine || grants[0].GranteeRef != rt.ID || grants[0].GrantedBy != "phone" {
		t.Fatalf("grants after Keep: %+v", grants)
	}

	// Remove page -> routine turned off; Restore page -> routine turned back on.
	if _, err := callPage(s, "server", "conv-1", map[string]any{"action": "remove", "id": pageID, "reason": "No longer tracking"}); err != nil {
		t.Fatalf("page remove: %v", err)
	}
	rt, _ = findTaskByPage(t, s, pageID)
	if rt.Enabled {
		t.Fatal("routine should be off after page remove")
	}
	if _, _, err := database.RestoreAssistantPage(ctx, pageID, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.pageRoutine().Restored(ctx, pageID, rt.ID)
	rt, _ = findTaskByPage(t, s, pageID)
	if !rt.Enabled {
		t.Fatal("routine should be back on after restore")
	}

	// Deleting routine in Scheduled tasks unbinds page and revokes grant, page stays kept.
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/assistant/tasks/"+rt.ID, nil)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE task returned %d: %s", rec.Code, rec.Body.String())
	}
	afterUnbind, err := database.AssistantPage(ctx, pageID)
	if err != nil {
		t.Fatal(err)
	}
	if afterUnbind.Status != db.AssistantPageActive || afterUnbind.RoutineID != "" {
		t.Fatalf("page should remain kept and unbound: status=%q routine=%q", afterUnbind.Status, afterUnbind.RoutineID)
	}
	if has, err := database.HasAssistantPageDataGrant(ctx, pageID, db.AssistantPageGrantRoutine, rt.ID); err != nil || has {
		t.Fatalf("grant should be revoked after routine deletion: has=%v err=%v", has, err)
	}

	// Binding a new routine on a kept page grants data right from that conversation and enables immediately.
	attestScheduleOwnerTurn(t, s, hub.Hub.(*fakeHub), "server", "conv-1", "每天定时帮我新建或修改这个周期任务")
	if _, err := callToolText(s, "server", "conv-1", "schedule_routine", map[string]any{
		"page_id":        pageID,
		"title":          "Cloud Spend Daily",
		"prompt":         "Check spend daily.",
		"time":           "08:00",
		"user_requested": true,
	}); err != nil {
		t.Fatalf("bind routine on kept page: %v", err)
	}
	rt2, found := findTaskByPage(t, s, pageID)
	if !found || !rt2.Enabled {
		t.Fatalf("kept-page routine should be enabled: found=%v task=%+v", found, rt2)
	}
	grants, err = database.AssistantPageGrants(ctx, pageID)
	if err != nil || len(grants) != 1 || grants[0].GrantedBy != "server/conv-1" {
		t.Fatalf("expected conversation grant on kept page, got %+v err=%v", grants, err)
	}

	// Owner Delete now removes page and deletes routine.
	if _, _, err := database.RemoveAssistantPage(ctx, pageID, db.AssistantPageRemovedByOwner, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.pageRoutine().Removed(ctx, pageID, rt2.ID)
	deleted, rid, err := database.DeleteAssistantPageWithRoutine(ctx, pageID)
	if err != nil || !deleted || rid != rt2.ID {
		t.Fatalf("DeleteAssistantPageWithRoutine: deleted=%v rid=%q err=%v", deleted, rid, err)
	}
	s.pageRoutine().Deleted(ctx, pageID, rid)
	if _, found := findTaskByPage(t, s, pageID); found {
		t.Fatal("routine should be deleted after owner Delete now")
	}

	// 30-day purge deletes routine too.
	out2 := mustCallPage(t, s, "conv-1", map[string]any{
		"action": "create", "title": "Purge Watch", "watch": watch,
	})
	page2 := out2["id"].(string)
	p2, _ := database.AssistantPage(ctx, page2)
	if _, err := callToolText(s, "server", "conv-1", "schedule_routine", map[string]any{
		"page_id": page2, "title": "Purge Check", "prompt": "Check.", "time": "09:00",
	}); err != nil {
		t.Fatal(err)
	}
	rtPurge, _ := findTaskByPage(t, s, page2)
	code, _ = postCardActionValues(t, s, "conv-1", p2.OfferView, views.PageOfferKeep, map[string]string{
		views.PageOfferFieldAlert: "false", views.PageOfferFieldOverview: "false",
	})
	if code != http.StatusOK {
		t.Fatalf("Keep page2: %d", code)
	}
	removedAt := time.Now().Add(-31 * 24 * time.Hour)
	if _, _, err := database.RemoveAssistantPage(ctx, page2, db.AssistantPageRemovedByOwner, removedAt); err != nil {
		t.Fatal(err)
	}
	nPurged, purgedRoutines, err := database.PurgeAssistantPagesWithRoutines(ctx, time.Now())
	if err != nil || nPurged != 1 || !slices.Equal(purgedRoutines, []string{rtPurge.ID}) {
		t.Fatalf("purge: n=%d routines=%v err=%v", nPurged, purgedRoutines, err)
	}
	for _, r := range purgedRoutines {
		s.pageRoutine().Deleted(ctx, "", r)
	}
	if _, found := findTaskByPage(t, s, page2); found {
		t.Fatal("routine should be deleted after purge")
	}
}

// Not now, draft expiry, Agent page remove of draft, and start-up orphan cleanup all leave no routine behind.
func TestPageWatchDraftDiscardAndOrphanCleanup(t *testing.T) {
	s, _, database := pagesToolService(t)
	ctx := context.Background()
	watch := map[string]any{"question": "Build green?", "display": "status"}

	makeDraftWithRoutine := func(title string) (string, string, string) {
		out := mustCallPage(t, s, "conv-1", map[string]any{"action": "create", "title": title, "watch": watch})
		id := out["id"].(string)
		p, err := database.AssistantPage(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := callToolText(s, "server", "conv-1", "schedule_routine", map[string]any{
			"page_id": id, "title": title + " check", "prompt": "Check CI.", "time": "09:00",
		}); err != nil {
			t.Fatal(err)
		}
		rt, ok := findTaskByPage(t, s, id)
		if !ok {
			t.Fatalf("routine missing for %s", title)
		}
		return id, p.OfferView, rt.ID
	}

	// 1. Not now deletes the held routine.
	id1, offer1, _ := makeDraftWithRoutine("Draft Not Now")
	code, _ := postCardActionValues(t, s, "conv-1", offer1, views.PageOfferNotNow, map[string]string{
		views.PageOfferFieldOverview: "false",
	})
	if code != http.StatusOK {
		t.Fatalf("Not now HTTP %d", code)
	}
	if _, found := findTaskByPage(t, s, id1); found {
		t.Fatal("Not now left routine behind")
	}

	// 2. Draft expiry deletes the held routine.
	id2, _, _ := makeDraftWithRoutine("Draft Expire")
	expired, err := database.ExpireAssistantDrafts(ctx, time.Now().Add(db.AssistantPageDraftLife+time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	s.viewsComp().ExpirePageOffers(ctx, expired)
	if _, found := findTaskByPage(t, s, id2); found {
		t.Fatal("draft expiry left routine behind")
	}

	// 3. Agent page remove of draft deletes the held routine.
	id3, _, _ := makeDraftWithRoutine("Draft Remove")
	if _, err := callPage(s, "server", "conv-1", map[string]any{"action": "remove", "id": id3, "reason": "Never mind"}); err != nil {
		t.Fatalf("draft remove: %v", err)
	}
	if _, found := findTaskByPage(t, s, id3); found {
		t.Fatal("draft remove left routine behind")
	}

	// 4. Start-up orphan cleanup removes routines whose page no longer exists, keeping live ones.
	liveID, _, liveRT := makeDraftWithRoutine("Live Draft")
	orphanPageID := db.NewAssistantPageID()
	sc, err := s.schedule().LockedSchedule(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sc.Tasks = append(sc.Tasks, schedule.Task{
		ID: "rt_orphan1", Title: "Orphan", Prompt: "Check.", Repeat: schedule.RepeatDaily, Time: "09:00",
		Push: schedule.PushAsked, PageID: orphanPageID, Enabled: true,
	})
	if err := s.schedule().SaveLocked(sc, sc.Tasks); err != nil {
		sc.Mu.Unlock()
		t.Fatal(err)
	}
	sc.Mu.Unlock()

	s.pageRoutine().CleanOrphans(ctx)
	if _, found := findTaskByPage(t, s, orphanPageID); found {
		t.Fatal("CleanOrphans did not delete orphan routine")
	}
	if rt, found := findTaskByPage(t, s, liveID); !found || rt.ID != liveRT {
		t.Fatalf("CleanOrphans removed live routine: found=%v rt=%+v", found, rt)
	}
}

// Data-only grant on routine runs: listed page narrowed to get/patch (non-deferred) and no notify_user;
// every call re-checks binding, grant, kept/unpaused status, latest run conversation, and 2-hour window.
func checkPagePatchSchema(t *testing.T, raw json.RawMessage) {
	t.Helper()
	var schema struct {
		AdditionalProperties *bool                     `json:"additionalProperties"`
		Properties           map[string]map[string]any `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil || schema.AdditionalProperties == nil || *schema.AdditionalProperties {
		t.Fatalf("expected closed schema: %s (%v)", raw, err)
	}
	for name, want := range map[string]map[string]any{
		"expected_version": {"type": "integer", "minimum": float64(1), "maximum": float64(9007199254740990)},
		"idempotency_key":  {"type": "string", "minLength": float64(1), "maxLength": float64(128), "pattern": `\S`},
	} {
		if !reflect.DeepEqual(schema.Properties[name], want) {
			t.Fatalf("%s: got %v, want %v", name, schema.Properties[name], want)
		}
	}
}

func TestPageRoutineDataGrantAndRefusals(t *testing.T) {
	s, hub, database := pagesToolService(t)
	ctx := context.Background()
	hub.Hub.(*fakeHub).setSessions("server",
		proto.Session{SessionID: "main-1", Assistant: true},
		proto.Session{SessionID: "conv-1", Assistant: true},
		proto.Session{SessionID: "conv-2", Assistant: true},
		proto.Session{SessionID: "rt-run-1", Assistant: true},
		proto.Session{SessionID: "rt-run-2", Assistant: true},
		proto.Session{SessionID: "plain-rt", Assistant: true},
	)

	watch := map[string]any{
		"question": "Open incidents",
		"display":  "status",
		"alert":    map[string]any{"when": "status", "value": "warning"},
	}
	// Create watch page WITH a custom view (root + detail page) so we test both reading and items patching.
	out := mustCallPage(t, s, "conv-1", map[string]any{
		"action": "create", "title": "Service Uptime", "watch": watch, "view": runView(),
	})
	pageID := out["id"].(string)
	p, _ := database.AssistantPage(ctx, pageID)
	// Also create a second kept page to test cross-page refusal.
	otherID, otherOffer := createPage(t, s, database, "conv-1", "Other Page")
	if code, _ := postCardAction(t, s, "conv-1", otherOffer, views.PageOfferKeep); code != http.StatusOK {
		t.Fatalf("keep other page: %d", code)
	}

	if _, err := callToolText(s, "server", "conv-1", "schedule_routine", map[string]any{
		"page_id": pageID, "title": "Health Poll", "prompt": "Check status.", "cron": "@hourly",
	}); err != nil {
		t.Fatal(err)
	}
	rt, _ := findTaskByPage(t, s, pageID)
	if code, _ := postCardActionValues(t, s, "conv-1", p.OfferView, views.PageOfferKeep, map[string]string{
		views.PageOfferFieldAlert: "false", views.PageOfferFieldOverview: "false",
	}); code != http.StatusOK {
		t.Fatalf("keep watch page: %d", code)
	}

	// Record an active run of rt in rt-run-1 started 5 minutes ago, plus a non-page routine in plain-rt.
	runStart := time.Now().Add(-5 * time.Minute).UTC()
	sc, err := s.schedule().LockedSchedule(ctx)
	if err != nil {
		t.Fatal(err)
	}
	idx := sc.IndexLocked(rt.ID)
	sc.Tasks[idx].RunMachineID = "server"
	sc.Tasks[idx].RunSessionID = "rt-run-1"
	sc.Tasks[idx].LastSessionID = "rt-run-1"
	sc.Tasks[idx].LastRun = runStart
	sc.Tasks = append(sc.Tasks, schedule.Task{ID: "rt_plain", Title: "Plain", Prompt: "Hi", Repeat: schedule.RepeatDaily, Time: "09:00", RunMachineID: "server", RunSessionID: "plain-rt"})
	sc.Runs = append(sc.Runs, schedule.ScheduleRun{
		ID: "run_1", Kind: "routine", RefID: rt.ID, Title: rt.Title,
		Due: runStart, At: runStart, Status: schedule.RunOK, MachineID: "server", SessionID: "rt-run-1", Conversation: "new",
	})
	sc.Mu.Unlock()
	s.originSet(ctx, "server", "rt-run-1", OriginTask, rt.ID, "")

	// Tool listing for rt-run-1: has narrowed page (get/patch only), no notify_user, no inbox_post, page not deferred.
	tools := s.withToolLoading(ctx, "rt-run-1", s.ToolsFor(ctx, "server", "rt-run-1"), true)
	var pageTool *proto.Tool
	for i := range tools {
		if tools[i].Name == "notify_user" {
			t.Fatal("notify_user must not be listed to a page-bound routine run")
		}
		if tools[i].Name == "inbox_post" {
			t.Fatal("inbox_post must not be listed to a page-bound routine run")
		}
		if tools[i].Name == views.PageToolName {
			pageTool = &tools[i]
		}
	}
	if pageTool == nil {
		t.Fatal("page tool not listed to active page-bound routine run")
	}
	if pageTool.DeferLoading {
		t.Fatal("page tool should not be deferred for a page-bound routine run")
	}
	if strings.Contains(string(pageTool.InputSchema), `"create"`) || !strings.Contains(string(pageTool.InputSchema), `"patch"`) {
		t.Fatalf("routine page schema should allow only get/patch: %s", pageTool.InputSchema)
	}
	checkPagePatchSchema(t, pageTool.InputSchema)
	checkPagePatchSchema(t, prompts.Tool(views.PageToolName, "en").InputSchema)
	// Direct call to notify_user / inbox_post refused.
	if _, err := callToolText(s, "server", "rt-run-1", "notify_user", map[string]any{"title": "hi", "body": "alert"}); err == nil {
		t.Fatal("notify_user should be refused for page routine run")
	}
	if _, err := callToolText(s, "server", "rt-run-1", "inbox_post", map[string]any{"title": "hi", "summary": "x", "reason": "y"}); err == nil {
		t.Fatal("inbox_post should be refused for page routine run")
	}

	// Routine run: page get and page patch on own page succeed!
	got, err := callPage(s, "server", "rt-run-1", map[string]any{"action": "get", "id": pageID})
	if err != nil {
		t.Fatalf("routine page get: %v", err)
	}
	if got["routine_id"] != rt.ID || got["watch"] == nil {
		t.Fatalf("routine page get missing watch/routine_id: %v", got)
	}
	patchArgs := map[string]any{
		"action":           "patch",
		"id":               pageID,
		"expected_version": got["version"],
		"idempotency_key":  "routine-reading",
		"reading":          map[string]any{"status": "ok", "text": "All systems nominal"},
		"alert_text":       "Check service dashboard",
		"note":             "Hourly check",
		"items": []map[string]any{
			{"type": "metric", "key": "streak", "label": "Uptime", "value": "99.9%"},
			{"type": "text", "key": "h1", "text": "Updated detail line"},
		},
	}
	patched, err := callPage(s, "server", "rt-run-1", patchArgs)
	if err != nil {
		t.Fatalf("routine page patch: %v", err)
	}
	if patched["reading"] != true || patched["patched"] != float64(2) {
		t.Fatalf("unexpected patch output: %v", patched)
	}
	replayed, err := callPage(s, "server", "rt-run-1", patchArgs)
	if err != nil || !reflect.DeepEqual(replayed, patched) || patched["version"] != got["version"].(float64)+1 {
		t.Fatalf("routine retry: %v %v %v", patched, replayed, err)
	}
	patchArgs["idempotency_key"] = "another-reading"
	if _, err := callPage(s, "server", "rt-run-1", patchArgs); err == nil || !strings.Contains(err.Error(), "version_conflict") {
		t.Fatalf("stale routine patch: %v", err)
	}
	readings, err := database.AssistantPageReadings(ctx, pageID, 5)
	if err != nil || len(readings) != 1 || readings[0].ByKind != db.AssistantPageByRoutine || readings[0].AlertText != "Check service dashboard" {
		t.Fatalf("stored readings: %+v err=%v", readings, err)
	}
	got2, err := callPage(s, "server", "rt-run-1", map[string]any{"action": "get", "id": pageID})
	if err != nil {
		t.Fatal(err)
	}
	if rList, ok := got2["readings"].([]any); !ok || len(rList) != 1 {
		t.Fatalf("page get should include latest readings: %v", got2["readings"])
	}
	checkPagePatchItemsPresence(t, s, database, "rt-run-1", pageID, map[string]any{"status": "ok"})

	// Routine run: other page refused; create/update/list/remove refused.
	if _, err := callPage(s, "server", "rt-run-1", map[string]any{"action": "get", "id": otherID}); err == nil || !strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("other page get should be forbidden: %v", err)
	}
	if _, err := callPage(s, "server", "rt-run-1", map[string]any{"action": "patch", "id": otherID, "items": []map[string]any{{"type": "metric", "key": "streak", "label": "X", "value": "1"}}}); err == nil || !strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("other page patch should be forbidden: %v", err)
	}
	for _, act := range []string{"create", "update", "list", "remove"} {
		if _, err := callPage(s, "server", "rt-run-1", map[string]any{"action": act, "id": pageID}); err == nil || !strings.Contains(err.Error(), "forbidden") {
			t.Fatalf("action %s should be forbidden for routine run: %v", act, err)
		}
	}

	// Non-page routine run stays refused as in phase 1.
	if pageListed(s, "server", "plain-rt") {
		t.Fatal("non-page routine should not be listed page")
	}
	if _, err := callPage(s, "server", "plain-rt", map[string]any{"action": "get", "id": pageID}); err == nil || !strings.Contains(err.Error(), "routine's run") {
		t.Fatalf("non-page routine refusal: %v", err)
	}

	// Newer run starts in rt-run-2: old run rt-run-1 is now refused (not_current_run), rt-run-2 works.
	run2Start := time.Now().Add(-1 * time.Minute).UTC()
	sc, _ = s.schedule().LockedSchedule(ctx)
	sc.Tasks[idx].RunSessionID = "rt-run-2"
	sc.Tasks[idx].LastSessionID = "rt-run-2"
	sc.Tasks[idx].LastRun = run2Start
	sc.Runs = append(sc.Runs, schedule.ScheduleRun{
		ID: "run_2", Kind: "routine", RefID: rt.ID, Title: rt.Title,
		Due: run2Start, At: run2Start, Status: schedule.RunOK, MachineID: "server", SessionID: "rt-run-2", Conversation: "new",
	})
	sc.Mu.Unlock()
	s.originSet(ctx, "server", "rt-run-2", OriginTask, rt.ID, "")

	if _, err := callPage(s, "server", "rt-run-1", map[string]any{"action": "patch", "id": pageID, "reading": map[string]any{"status": "ok"}}); err == nil || !strings.Contains(err.Error(), "not_current_run") {
		t.Fatalf("stale run should fail with not_current_run, got: %v", err)
	}
	if pageListed(s, "server", "rt-run-1") {
		t.Fatal("stale run should no longer be listed page")
	}
	if _, err := callPage(s, "server", "rt-run-2", map[string]any{"action": "patch", "id": pageID, "reading": map[string]any{"status": "ok"}}); err != nil {
		t.Fatalf("current run rt-run-2 should succeed: %v", err)
	}

	// After 2 hours: rt-run-2 is refused (not_current_run).
	sc, _ = s.schedule().LockedSchedule(ctx)
	sc.Runs[len(sc.Runs)-1].At = time.Now().Add(-2*time.Hour - time.Minute).UTC()
	sc.Tasks[idx].LastRun = sc.Runs[len(sc.Runs)-1].At
	sc.Mu.Unlock()
	if _, err := callPage(s, "server", "rt-run-2", map[string]any{"action": "patch", "id": pageID, "reading": map[string]any{"status": "ok"}}); err == nil || !strings.Contains(err.Error(), "not_current_run") {
		t.Fatalf("expired run window should fail with not_current_run, got: %v", err)
	}
	if pageListed(s, "server", "rt-run-2") {
		t.Fatal("expired run window should not list page")
	}

	// Restore run window, then check paused, revoked grant, removed, unbound.
	sc, _ = s.schedule().LockedSchedule(ctx)
	sc.Runs[len(sc.Runs)-1].At = time.Now().Add(-time.Minute).UTC()
	sc.Tasks[idx].LastRun = sc.Runs[len(sc.Runs)-1].At
	sc.Mu.Unlock()

	if _, _, err := database.PauseAssistantPage(ctx, pageID, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := callPage(s, "server", "rt-run-2", map[string]any{"action": "patch", "id": pageID, "reading": map[string]any{"status": "ok"}}); err == nil || !strings.Contains(err.Error(), "paused_by_owner") {
		t.Fatalf("paused page should fail with paused_by_owner, got: %v", err)
	}
	if _, _, err := database.PauseAssistantPage(ctx, pageID, false, time.Now()); err != nil {
		t.Fatal(err)
	}

	mustPage(t, s, pageID, wire.UIRequest{Action: pageItem(mustPage(t, s, pageID, wire.UIRequest{Action: "persona.slots"}).View, "persona.revoke").Action.ID})
	if _, err := callPage(s, "server", "rt-run-2", map[string]any{"action": "patch", "id": pageID, "reading": map[string]any{"status": "ok"}}); err == nil || !strings.Contains(err.Error(), "no_grant") {
		t.Fatalf("revoked grant should fail with no_grant, got: %v", err)
	}
	if _, err := database.GrantAssistantPageData(ctx, db.AssistantPageGrantRow{
		PageID: pageID, GranteeKind: db.AssistantPageGrantRoutine, GranteeRef: rt.ID, Rights: db.AssistantPageRightData, GrantedBy: "phone", CreatedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	if _, _, err := database.RemoveAssistantPage(ctx, pageID, db.AssistantPageRemovedByOwner, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := callPage(s, "server", "rt-run-2", map[string]any{"action": "patch", "id": pageID, "reading": map[string]any{"status": "ok"}}); err == nil || !strings.Contains(err.Error(), "removed") {
		t.Fatalf("removed page should fail with removed, got: %v", err)
	}
}

// The root's adapter hands the component a session's recorded origin, machine and ref in that order: a task's own
// conversation known only to the origin book is the task's on its machine and on no other.
func TestOriginTaskRefReadsTheOriginBook(t *testing.T) {
	s, ctx := newTestService(t, newFakeHub().withMachine()), t.Context()
	s.originSet(ctx, "server", "o-run", OriginTask, "rt_x", "")
	s.originSet(ctx, "server", "o-chat", OriginUser, "", "")
	for _, tc := range []struct{ machine, session, ref string }{
		{"server", "o-run", "rt_x"}, {"laptop", "o-run", ""}, {"server", "o-chat", ""}, {"server", "o-none", ""},
	} {
		if ref, ok := s.originTaskRef(ctx, tc.machine, tc.session); ref != tc.ref || ok != (tc.ref != "") {
			t.Errorf("originTaskRef(%q, %q) = %q, %v; want %q", tc.machine, tc.session, ref, ok, tc.ref)
		}
	}
}

func TestPagePatchItemsPresence(t *testing.T) {
	service, _, database := pagesToolService(t)
	page := keptWatchPage(t, database, "Counter", "heart", `{"display":"number","question":"Count"}`, runPageView, false, false, time.Now())
	checkPagePatchItemsPresence(t, service, database, "main-1", page.ID, map[string]any{"value": 1})
}

func checkPagePatchItemsPresence(t *testing.T, service *Service, database *db.DB, session, id string, reading map[string]any) {
	t.Helper()
	ctx := context.Background()
	snapshot := func() (*db.AssistantPageRow, []db.AssistantPageReadingRow) {
		page, err := database.AssistantPage(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := database.AssistantPageReadings(ctx, id, 30)
		if err != nil {
			t.Fatal(err)
		}
		return page, rows
	}
	before, original := snapshot()
	for _, field := range []string{"items", "reading", "alert_text", "note"} {
		args := map[string]any{"action": "patch", "id": id, "reading": reading}
		if field == "reading" {
			args["items"] = []map[string]any{{"type": "metric", "key": "streak", "label": "Count", "value": "10"}}
		}
		args[field] = nil
		for range 2 {
			if _, err := callPage(service, "server", session, args); err == nil || !strings.Contains(err.Error(), field) {
				t.Errorf("%s accepted null %s or returned the wrong error: %v", session, field, err)
			}
		}
	}
	args := map[string]any{"action": "patch", "id": id, "items": []any{}}
	if _, err := callPage(service, "server", session, args); err == nil || !strings.Contains(err.Error(), "at least one") {
		t.Fatalf("empty patch: %v", err)
	}
	unchanged, rows := snapshot()
	if !reflect.DeepEqual(before, unchanged) || !reflect.DeepEqual(original, rows) {
		t.Fatal("invalid patch changed page or readings")
	}
	args["reading"] = reading
	result, err := callPage(service, "server", session, args)
	if err != nil || result["version"] != float64(before.Version+1) || result["reading"] != true || result["patched"] != nil {
		t.Fatalf("reading with empty items: %v %v", result, err)
	}
	after, rows := snapshot()
	if after.Version != before.Version+1 || !reflect.DeepEqual(before.View, after.View) || len(rows) != len(original)+1 {
		t.Fatalf("empty items: version %d, readings %d", after.Version, len(rows))
	}
}

func TestPagePatchRejectsExplicitInvalidOptions(t *testing.T) {
	service, _, database := pagesToolService(t)
	ctx := context.Background()
	page := keptWatchPage(t, database, "Counter", "heart", `{"display":"number","question":"Count"}`, runPageView, false, false, time.Now())
	before, err := database.AssistantPage(ctx, page.ID)
	if err != nil {
		t.Fatal(err)
	}
	for field, values := range map[string][]any{
		"idempotency_key":  {nil, "", "   ", "\t\n", "\u3000", strings.Repeat("\u754c", 129), 1, false},
		"expected_version": {nil, "", "1", false, 0, -1, 1.5, 9007199254740991},
	} {
		for _, value := range values {
			args := map[string]any{"action": "patch", "id": page.ID, "reading": map[string]any{"value": 1}, field: value}
			for range 2 {
				if _, err := callPage(service, "server", "main-1", args); err == nil || !strings.Contains(err.Error(), field) {
					t.Errorf("%s=%v: expected rejection, got %v", field, value, err)
				}
			}
		}
	}
	after, err := database.AssistantPage(ctx, page.ID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("invalid patch changed the page: %v", err)
	}
	readings, err := database.AssistantPageReadings(ctx, page.ID, 30)
	if err != nil || len(readings) != 0 {
		t.Fatalf("unexpected readings: %v %v", readings, err)
	}
}

func TestPagePatchLegacyReadingHistory(t *testing.T) {
	service, _, database := pagesToolService(t)
	ctx := context.Background()
	page := keptWatchPage(t, database, "Counter", "heart", `{"display":"number","question":"Count"}`, runPageView, false, false, time.Now())
	history := func() []db.AssistantPageVersionRow {
		rows, err := database.AssistantPageVersions(ctx, page.ID)
		if err != nil || len(rows) == 0 {
			t.Fatalf("history: %v %v", rows, err)
		}
		return rows
	}
	before := history()
	appendValue := func(value int) error {
		out, err := callPage(service, "server", "main-1", map[string]any{
			"action": "patch", "id": page.ID, "reading": map[string]any{"value": value},
		})
		if err != nil || out["version"] != float64(page.Version) || out["reading"] != true {
			return fmt.Errorf("reading %d: %v %v", value, out, err)
		}
		return nil
	}
	for value := range 20 {
		if err := appendValue(value); err != nil {
			t.Fatal(err)
		}
	}
	results := make(chan error, 8)
	for value := range 8 {
		go func() { results <- appendValue(20 + value) }()
	}
	for range 8 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	rows, err := database.AssistantPageReadings(ctx, page.ID, 30)
	if err != nil || len(rows) != 28 || !reflect.DeepEqual(before, history()) {
		t.Fatalf("lost readings or changed history: %d readings, %v", len(rows), err)
	}
}

func TestPagePatchVersionAndRetry(t *testing.T) {
	service, _, database := pagesToolService(t)
	page := keptPage(t, database, "Metrics", "conv-1", time.Now(), false)
	args := map[string]any{
		"action": "patch", "id": page.ID, "expected_version": page.Version, "idempotency_key": "first",
		"items": []map[string]any{{"key": "streak", "type": "metric", "label": "Count", "value": "42"}},
	}
	first := mustCallPage(t, service, "conv-1", args)
	replacement := strings.ReplaceAll(runPageView, "streak", "distance")
	changed, err := database.UpdateAssistantPage(context.Background(), db.AssistantPageUpdate{
		ID: page.ID, Expected: page.Version + 1, At: time.Now(), View: json.RawMessage(replacement),
		By: db.AssistantPageWriter{Kind: db.AssistantPageByAgent},
	})
	if err != nil {
		t.Fatal(err)
	}
	args["expected_version"] = json.RawMessage(fmt.Sprintf("%d.0", page.Version))
	args["items"] = json.RawMessage(`[{"value":"42","type":"metric","label":"Count","key":"streak"}]`)
	replay := mustCallPage(t, service, "conv-1", args)
	if first["version"] != float64(page.Version+1) || first["patched"] != float64(1) || !reflect.DeepEqual(first, replay) {
		t.Fatalf("patch responses %v %v", first, replay)
	}
	args["note"] = "different"
	if _, err := callPage(service, "server", "conv-1", args); err == nil || !strings.Contains(err.Error(), "idempotency_key") {
		t.Fatalf("changed request: %v", err)
	}
	args["idempotency_key"] = "second"
	if _, err := callPage(service, "server", "conv-1", args); err == nil || !strings.Contains(err.Error(), "version_conflict") {
		t.Fatalf("stale patch: %v", err)
	}
	delete(args, "expected_version")
	if _, err := callPage(service, "server", "conv-1", args); err == nil || !strings.Contains(err.Error(), "unknown key") {
		t.Fatalf("new patch: %v", err)
	}
	current, err := database.AssistantPage(context.Background(), page.ID)
	if err != nil || current.Version != changed.Version || !strings.Contains(string(current.View), "distance") {
		t.Fatalf("replay modified the page: %v %v", current, err)
	}
}

// page patch items validation (types preserved, unknown keys/duplicate keys/>50/floor violations refused) and
// watch update rules (display fixed once kept, alert rule change turns Alert.On off).
func TestPagePatchValidationAndWatchUpdate(t *testing.T) {
	s, _, database := pagesToolService(t)
	ctx := context.Background()

	watch := map[string]any{
		"question": "Errors per hour",
		"display":  "number",
		"alert":    map[string]any{"when": "above", "value": 10},
	}
	out := mustCallPage(t, s, "conv-1", map[string]any{
		"action": "create", "title": "Error Rate", "watch": watch, "view": runView(),
	})
	pageID := out["id"].(string)
	p, _ := database.AssistantPage(ctx, pageID)

	// Draft patch is refused (not_kept).
	if _, err := callPage(s, "server", "conv-1", map[string]any{
		"action": "patch", "id": pageID, "reading": map[string]any{"value": 5},
	}); err == nil || !strings.Contains(err.Error(), "not_kept") {
		t.Fatalf("draft patch should fail with not_kept, got: %v", err)
	}

	// Keep with alert on.
	if code, _ := postCardActionValues(t, s, "conv-1", p.OfferView, views.PageOfferKeep, map[string]string{
		views.PageOfferFieldAlert: "true", views.PageOfferFieldOverview: "false",
	}); code != http.StatusOK {
		t.Fatalf("keep failed: %d", code)
	}

	// Patch validation errors:
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"neither reading nor items", map[string]any{"action": "patch", "id": pageID}, "at least one"},
		{"empty items only", map[string]any{"action": "patch", "id": pageID, "items": []any{}}, "at least one"},
		{"unknown key", map[string]any{"action": "patch", "id": pageID, "items": []map[string]any{{"type": "text", "key": "nope", "text": "hi"}}}, "unknown key"},
		{"wrong component type", map[string]any{"action": "patch", "id": pageID, "items": []map[string]any{{"type": "text", "key": "streak", "text": "hi"}}}, "does not match stored type"},
		{"duplicate key", map[string]any{"action": "patch", "id": pageID, "items": []map[string]any{
			{"type": "metric", "key": "streak", "label": "A", "value": "1"},
			{"type": "metric", "key": "streak", "label": "B", "value": "2"},
		}}, "duplicate key"},
		{"page floor violation (reserved action)", map[string]any{"action": "patch", "id": pageID, "items": []map[string]any{
			{"type": "button", "key": "done", "title": "Hack", "action": map[string]any{"id": "persona.hack", "reply": "Hack"}},
		}}, "page floor"},
		{"invalid reading shape", map[string]any{"action": "patch", "id": pageID, "reading": map[string]any{"status": "ok"}}, "invalid reading"},
	}
	for _, tc := range cases {
		if _, err := callPage(s, "server", "conv-1", tc.args); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.name, err, tc.want)
		}
	}
	// More than 50 items refused.
	many := make([]map[string]any, 51)
	for i := range many {
		many[i] = map[string]any{"type": "text", "key": fmt.Sprintf("k%d", i), "text": "x"}
	}
	if _, err := callPage(s, "server", "conv-1", map[string]any{"action": "patch", "id": pageID, "items": many}); err == nil || !strings.Contains(err.Error(), "at most 50") {
		t.Fatalf(">50 items should fail: %v", err)
	}

	// Writer patch succeeds (ByKind agent).
	if _, err := callPage(s, "server", "conv-1", map[string]any{
		"action": "patch", "id": pageID, "reading": map[string]any{"value": 7},
	}); err != nil {
		t.Fatalf("writer patch: %v", err)
	}
	readings, _ := database.AssistantPageReadings(ctx, pageID, 5)
	if len(readings) != 1 || readings[0].ByKind != db.AssistantPageByAgent {
		t.Fatalf("writer reading: %+v", readings)
	}

	// Rate limit on patch returns rate_limited.
	pageSQL(t, `UPDATE assistant_pages SET writes_window_n = $1, writes_window_start = $2 WHERE id = $3`,
		db.AssistantPageWritesPerHour, time.Now().UTC(), pageID)
	if _, err := callPage(s, "server", "conv-1", map[string]any{
		"action": "patch", "id": pageID, "reading": map[string]any{"value": 8},
	}); err == nil || !strings.Contains(err.Error(), "rate_limited") {
		t.Fatalf("rate limited patch: %v", err)
	}
	pageSQL(t, `UPDATE assistant_pages SET writes_window_n = 0 WHERE id = $1`, pageID)

	// Changing watch.display on kept page refused (watch_display_fixed).
	if _, err := callPage(s, "server", "conv-1", map[string]any{
		"action": "update", "id": pageID,
		"watch": map[string]any{"question": "Errors per hour", "display": "status"},
	}); err == nil || !strings.Contains(err.Error(), "watch_display_fixed") {
		t.Fatalf("changing display on kept page: %v", err)
	}
	// Clearing watch on kept page refused (watch_display_fixed).
	if _, err := callPage(s, "server", "conv-1", map[string]any{
		"action": "update", "id": pageID, "watch": nil,
	}); err == nil || !strings.Contains(err.Error(), "watch_display_fixed") {
		t.Fatalf("clearing watch on kept page: %v", err)
	}

	// Changing alert rule on kept page turns Alert.On off.
	if _, err := callPage(s, "server", "conv-1", map[string]any{
		"action": "update", "id": pageID,
		"watch": map[string]any{
			"question": "Errors per hour",
			"display":  "number",
			"alert":    map[string]any{"when": "above", "value": 25},
		},
	}); err != nil {
		t.Fatalf("updating alert rule: %v", err)
	}
	updated, err := database.AssistantPage(ctx, pageID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Alert.On {
		t.Fatal("changing watch alert rule must turn Alert.On off")
	}
}

// Page-bound routine rate limit (too_often in tool and app task editor), forbidden options,
// no push on failure/skip/streak, and skipped runs while draft/paused/removed.
func TestPageRoutineRateLimitAndNoPush(t *testing.T) {
	s, hub, database := pagesToolService(t)
	ctx := context.Background()

	watch := map[string]any{"question": "Queue depth", "display": "number"}
	out := mustCallPage(t, s, "conv-1", map[string]any{"action": "create", "title": "Queue Depth", "watch": watch})
	pageID := out["id"].(string)
	p, _ := database.AssistantPage(ctx, pageID)

	// Non-writer refused.
	if _, err := callToolText(s, "server", "conv-2", "schedule_routine", map[string]any{
		"page_id": pageID, "title": "Sneaky", "prompt": "Check.", "time": "09:00",
	}); err == nil || !strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("non-writer binding should be forbidden: %v", err)
	}
	// Forbidden options in schedule_routine.
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"sub-hourly cron 30m", map[string]any{"page_id": pageID, "title": "Fast", "prompt": "Check.", "cron": "*/30 * * * *"}, "too_often"},
		{"sub-hourly cron 1m", map[string]any{"page_id": pageID, "title": "Fast", "prompt": "Check.", "cron": "* * * * *"}, "too_often"},
		{"report true", map[string]any{"page_id": pageID, "title": "Rep", "prompt": "Check.", "time": "09:00", "report": true}, "report"},
		{"todo_id set", map[string]any{"page_id": pageID, "title": "Todo", "prompt": "Check.", "time": "09:00", "todo_id": "td_1"}, "todo"},
		{"push every", map[string]any{"page_id": pageID, "title": "Push", "prompt": "Check.", "time": "09:00", "push": "every"}, "push"},
		{"inbox worthy", map[string]any{"page_id": pageID, "title": "Inb", "prompt": "Check.", "time": "09:00", "inbox": "worthy"}, "inbox"},
		{"inbox every", map[string]any{"page_id": pageID, "title": "Inb2", "prompt": "Check.", "time": "09:00", "inbox": "every"}, "inbox"},
	} {
		if _, err := callToolText(s, "server", "conv-1", "schedule_routine", tc.args); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.name, err, tc.want)
		}
	}

	// Bind valid @hourly routine to draft.
	if _, err := callToolText(s, "server", "conv-1", "schedule_routine", map[string]any{
		"page_id": pageID, "title": "Queue Check", "prompt": "Check queue.", "cron": "@hourly",
	}); err != nil {
		t.Fatalf("hourly bind: %v", err)
	}
	rt, _ := findTaskByPage(t, s, pageID)

	// App task editor HTTP routes: too_often and fixed options.
	putTask := func(body map[string]any) (int, map[string]any) {
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(http.MethodPut, "/api/v1/assistant/tasks/"+rt.ID, strings.NewReader(string(raw)))
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		resp := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		return w.Code, resp
	}
	if code, resp := putTask(map[string]any{"repeat": "interval", "every_minutes": 30, "cron": ""}); code != http.StatusBadRequest || resp["code"] != "too_often" {
		t.Fatalf("PUT interval 30m: code=%d resp=%v", code, resp)
	}
	if code, resp := putTask(map[string]any{"repeat": "cron", "cron": "*/15 * * * *"}); code != http.StatusBadRequest || resp["code"] != "too_often" {
		t.Fatalf("PUT cron 15m: code=%d resp=%v", code, resp)
	}
	if code, resp := putTask(map[string]any{"repeat": "cron", "cron": "* * * * *"}); code != http.StatusBadRequest || resp["code"] != "too_often" {
		t.Fatalf("PUT cron 1m: code=%d resp=%v", code, resp)
	}
	if code, _ := putTask(map[string]any{"push": ""}); code != http.StatusBadRequest {
		t.Fatalf("PUT push every should return 400, got %d", code)
	}
	if code, _ := putTask(map[string]any{"inbox": "every"}); code != http.StatusBadRequest {
		t.Fatalf("PUT inbox every should return 400, got %d", code)
	}
	if code, _ := putTask(map[string]any{"report": true}); code != http.StatusBadRequest {
		t.Fatalf("PUT report true should return 400, got %d", code)
	}
	if code, _ := putTask(map[string]any{"page_id": db.NewAssistantPageID()}); code != http.StatusBadRequest {
		t.Fatalf("PUT changing page_id should return 400, got %d", code)
	}
	if code, resp := putTask(map[string]any{"repeat": "interval", "every_minutes": 60, "cron": ""}); code != http.StatusOK {
		t.Fatalf("PUT interval 60m should succeed: code=%d resp=%v", code, resp)
	}
	// POST /api/v1/assistant/tasks with page_id refused.
	postRaw, _ := json.Marshal(map[string]any{"title": "T", "prompt": "P", "repeat": "daily", "time": "09:00", "page_id": pageID})
	postReq := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/tasks", strings.NewReader(string(postRaw)))
	postRec := httptest.NewRecorder()
	s.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusBadRequest {
		t.Fatalf("POST with page_id should return 400, got %d", postRec.Code)
	}

	// Skipped without push while draft.
	pushesBefore := len(hub.Hub.(*fakeHub).pushed())
	rt, _ = findTaskByPage(t, s, pageID)
	if _, err := s.schedule().RunTask(rt, time.Now(), time.Now(), false, false); err == nil {
		t.Fatal("runTask on draft should skip")
	}
	if len(hub.Hub.(*fakeHub).pushed()) != pushesBefore {
		t.Fatal("draft skip must not push")
	}

	// Keep page, then pause -> skipped without push.
	if code, _ := postCardActionValues(t, s, "conv-1", p.OfferView, views.PageOfferKeep, map[string]string{
		views.PageOfferFieldOverview: "false",
	}); code != http.StatusOK {
		t.Fatalf("keep: %d", code)
	}
	if _, _, err := database.PauseAssistantPage(ctx, pageID, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	rt, _ = findTaskByPage(t, s, pageID)
	if _, err := s.schedule().RunTask(rt, time.Now(), time.Now(), false, false); err == nil {
		t.Fatal("runTask on paused page should skip")
	}
	if len(hub.Hub.(*fakeHub).pushed()) != pushesBefore {
		t.Fatal("paused skip must not push")
	}

	// Unpause, check PrepareRun renders header and taskPrompt omits notify_user line.
	if _, _, err := database.PauseAssistantPage(ctx, pageID, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	header, skipErr := s.pageRoutine().PrepareRun(ctx, rt)
	if skipErr != nil {
		t.Fatalf("PrepareRun on active page: %v", skipErr)
	}
	expectedHeader := prompts.RenderPageRoutineRun(prompts.PageRoutineRun{
		PageID: pageID, Title: "Queue Depth", Question: "Queue depth", Display: "number",
	})
	if header != expectedHeader || !strings.Contains(header, pageID) || !strings.Contains(header, "Queue Depth") || !strings.Contains(header, "Queue depth") || !strings.Contains(header, `{"value":`) {
		t.Fatalf("unexpected run header: %s", header)
	}
	rt.PageHeader = header
	fullPrompt := schedule.TaskPrompt(rt, time.Now(), time.Now(), time.UTC, false, true, false)
	if strings.Contains(fullPrompt, "notify_user") {
		t.Fatalf("page routine taskPrompt must not instruct notify_user: %s", fullPrompt)
	}

	// Remove page -> skipped without push.
	if _, _, err := database.RemoveAssistantPage(ctx, pageID, db.AssistantPageRemovedByOwner, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.schedule().RunTask(rt, time.Now(), time.Now(), false, false); err == nil {
		t.Fatal("runTask on removed page should skip")
	}
	if len(hub.Hub.(*fakeHub).pushed()) != pushesBefore {
		t.Fatal("removed skip must not push")
	}

	// Failure paths: notifyScheduleFailed, tellWaitingSkip, pushStreak, streakToldLocked never push for page routines.
	s.schedule().NotifyScheduleFailed(ctx, rt, schedule.ScheduleRun{ID: "run_f1", RefID: rt.ID}, &Device{ID: "server", Name: "Server"}, "upstream 500")
	s.schedule().TellWaitingSkip(ctx, rt, Device{ID: "server", Name: "Server"})
	if s.schedule().PushStreak(rt, 3, schedule.ScheduleRun{ID: "run_f3", RefID: rt.ID, Error: "upstream 500"}) {
		t.Fatal("pushStreak should return false for page routine")
	}
	sc, _ := s.schedule().LockedSchedule(ctx)
	for i := range 3 {
		sc.Runs = append(sc.Runs, schedule.ScheduleRun{ID: fmt.Sprintf("fail_%d", i), RefID: rt.ID, Status: schedule.RunFailed, Error: "err", At: time.Now()})
	}
	_, _, tell := schedule.StreakToldLocked(sc, len(sc.Runs)-1, false)
	sc.Mu.Unlock()
	if tell {
		t.Fatal("streakToldLocked must not trigger for page routine")
	}
	if len(hub.Hub.(*fakeHub).pushed()) != pushesBefore {
		t.Fatalf("page routine failures pushed %d notifications", len(hub.Hub.(*fakeHub).pushed())-pushesBefore)
	}
}
