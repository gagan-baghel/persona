//go:build !assistant_shard || assistant_channels_ext

package assistant

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
)

func watchHTTPDo(s *Service, role, lang, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, nil)
	if role != "" {
		req.Header.Set(RoleHeader, role)
	}
	if lang != "" {
		req.Header.Set("Accept-Language", lang)
	}
	s.ServeHTTP(rec, req)
	return rec
}

func TestExternalWatchesHTTPListPlainLanguageAndPrivacy(t *testing.T) {
	f := newExternalRoutingFixture(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)

	// 1. Mail with opaque account ID + INBOX mailbox + sender filter.
	mailOpaque, err := f.store.CreateExternalWatch(ctx, "watch_mail_opaque", w.ExternalWatchInput{
		Title:       "Alice emails",
		ExternalRef: w.ExternalRef{Provider: "mail", Channel: "acc_9f8e7d6c5b4a", Container: w.ExternalRefNode{Kind: "mailbox", ID: "INBOX"}},
		PreFilter:   w.ExternalPreFilter{Senders: []string{"alice@example.com"}},
		OnMatch:     w.ExternalWatchActionNotify,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	// 2. Lark chat/thread with opaque oc_/omt_ IDs + keywords + mentions (wake, standing).
	if _, err := f.store.CreateExternalWatch(ctx, "watch_lark_chat", w.ExternalWatchInput{
		Title: "Billing questions in team chat",
		ExternalRef: w.ExternalRef{
			Provider:  "lark",
			Channel:   "7382910456",
			Container: w.ExternalRefNode{Kind: "chat", ID: "oc_a1b2c3d4e5f67890"},
			Item:      w.ExternalRefNode{Kind: "thread", ID: "omt_9876543210abcdef"},
		},
		PreFilter:   w.ExternalPreFilter{Keywords: []string{"billing"}, Mentions: []string{"me"}},
		OnMatch:     w.ExternalWatchActionWake,
		Instruction: "Summarize and draft a reply",
	}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	// 3. GitHub repo PR (one-shot, completed via claim) — repo name and PR number ARE human-readable.
	ghWatch, err := f.store.CreateExternalWatch(ctx, "watch_gh_pr", w.ExternalWatchInput{
		Title: "Release PR updates",
		ExternalRef: w.ExternalRef{
			Provider:  "github",
			Container: w.ExternalRefNode{Kind: "repository", ID: "example/repo"},
			Item:      w.ExternalRefNode{Kind: "pull_request", ID: "42"},
		},
		PreFilter: w.ExternalPreFilter{Keywords: []string{"ready"}},
		OnMatch:   w.ExternalWatchActionNotify,
		OneShot:   true,
	}, now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, claimed, err := f.store.ClaimExternalWatchHit(ctx, ghWatch.ID, "gh-ev-42", now.Add(3*time.Minute)); err != nil || !claimed {
		t.Fatalf("claim github watch: claimed=%v err=%v", claimed, err)
	}
	// 4. Subscription in Health space, paused, with opaque container ID.
	subWatch, err := f.store.CreateExternalWatch(ctx, "watch_sub_health", w.ExternalWatchInput{
		Title:       "Weekly digest feed",
		ExternalRef: w.ExternalRef{Provider: "subscription", Container: w.ExternalRefNode{Kind: "source", ID: "sub_feed_01928374"}},
		OnMatch:     w.ExternalWatchActionWake,
		Space:       SpaceHealth,
	}, now.Add(4*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.SetExternalWatchStatus(ctx, subWatch.ID, w.ExternalWatchPaused, now.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}

	// Check English plain-language response and verify ZERO opaque IDs or internal terms leak.
	rec := watchHTTPDo(f.Service, "", "en", http.MethodGet, w.ExternalWatchesPath)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET watches (en): %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("Cache-Control = %q, want private, no-store", rec.Header().Get("Cache-Control"))
	}
	rawBody := rec.Body.String()
	for _, forbidden := range []string{
		"external_ref", "pre_filter", "binding",
		"acc_9f8e7d6c5b4a", "7382910456", "oc_a1b2c3d4e5f67890", "omt_9876543210abcdef", "sub_feed_01928374",
	} {
		if strings.Contains(rawBody, forbidden) {
			t.Errorf("plain-language watch response leaked %q:\n%s", forbidden, rawBody)
		}
	}

	var list w.ExternalWatchListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.Counts != (w.ExternalWatchCounts{Active: 2, Paused: 1, Completed: 1, Total: 4}) {
		t.Fatalf("counts = %+v, want active=2 paused=1 completed=1 total=4", list.Counts)
	}
	if len(list.Watches) != 4 {
		t.Fatalf("got %d watches, want 4", len(list.Watches))
	}

	byID := map[w.ExternalWatchID]w.ExternalWatchView{}
	for _, item := range list.Watches {
		byID[item.ID] = item
	}
	mailView := byID[mailOpaque.ID]
	if mailView.Source != "mail" || mailView.SourceLabel != "Mail · Inbox" || mailView.StatusLabel != "Watching" ||
		mailView.OnMatchLabel != "Notify me directly" || mailView.LifecycleLabel != "Always on until turned off" {
		t.Fatalf("unexpected mail view: %+v", mailView)
	}
	if !strings.Contains(mailView.MatchSummary, "alice@example.com") {
		t.Fatalf("mail match_summary missing sender: %+v", mailView)
	}
	larkView := byID["watch_lark_chat"]
	if larkView.Source != "lark" || larkView.SourceLabel != "Lark thread" || larkView.SourceDetail != "" ||
		larkView.OnMatchLabel != "Ask Persona to read and follow up" || larkView.Instruction != "Summarize and draft a reply" {
		t.Fatalf("unexpected lark view: %+v", larkView)
	}
	if !strings.Contains(larkView.MatchSummary, "billing") || !strings.Contains(larkView.MatchSummary, "@me") {
		t.Fatalf("lark match_summary missing keyword or @mention: %+v", larkView)
	}
	ghView := byID[ghWatch.ID]
	if ghView.Source != "github" || ghView.SourceDetail != "example/repo · PR #42" || ghView.Status != w.ExternalWatchCompleted ||
		ghView.StatusLabel != "Triggered" || ghView.LifecycleLabel != "Once" || ghView.TriggerCount != 1 || ghView.LastTriggeredAt.IsZero() {
		t.Fatalf("unexpected github view: %+v", ghView)
	}
	subView := byID[subWatch.ID]
	if subView.Source != "subscription" || subView.SourceLabel != "Subscription" || subView.SourceDetail != "" ||
		subView.StatusLabel != "Paused" || subView.Space != SpaceHealth || subView.SpaceLabel != "Health" {
		t.Fatalf("unexpected subscription view: %+v", subView)
	}

	// Check Simplified Chinese and Japanese localization.
	for _, tc := range []struct {
		lang       string
		wantStatus string
		wantAction string
		wantLife   string
	}{
		{"zh-Hans", "正在盯", "直接发通知", "一直有效"},
		{"ja", "見守り中", "直接通知", "有効"},
	} {
		r := watchHTTPDo(f.Service, "", tc.lang, http.MethodGet, w.ExternalWatchesPath)
		if r.Code != http.StatusOK {
			t.Fatalf("GET watches (%s): %d %s", tc.lang, r.Code, r.Body)
		}
		var loc w.ExternalWatchListResponse
		if err := json.Unmarshal(r.Body.Bytes(), &loc); err != nil {
			t.Fatal(err)
		}
		var foundMail w.ExternalWatchView
		for _, item := range loc.Watches {
			if item.ID == mailOpaque.ID {
				foundMail = item
			}
		}
		if !strings.Contains(foundMail.StatusLabel, tc.wantStatus) ||
			!strings.Contains(foundMail.OnMatchLabel, tc.wantAction) ||
			!strings.Contains(foundMail.LifecycleLabel, tc.wantLife) {
			t.Errorf("lang=%s unexpected labels: %+v", tc.lang, foundMail)
		}
	}

	// Filtering by status preserves scope counts; invalid status returns 400.
	pausedRec := watchHTTPDo(f.Service, "", "en", http.MethodGet, w.ExternalWatchesPath+"?status=paused")
	if pausedRec.Code != http.StatusOK {
		t.Fatalf("GET ?status=paused: %d %s", pausedRec.Code, pausedRec.Body)
	}
	var pausedList w.ExternalWatchListResponse
	if err := json.Unmarshal(pausedRec.Body.Bytes(), &pausedList); err != nil {
		t.Fatal(err)
	}
	if len(pausedList.Watches) != 1 || pausedList.Watches[0].ID != subWatch.ID || pausedList.Counts.Total != 4 || pausedList.Counts.Paused != 1 {
		t.Fatalf("paused filter = %+v", pausedList)
	}
	if bad := watchHTTPDo(f.Service, "", "en", http.MethodGet, w.ExternalWatchesPath+"?status=bogus"); bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid status: %d %s", bad.Code, bad.Body)
	}

	// Filtering by space restricts to that space and its counts.
	healthRec := watchHTTPDo(f.Service, "", "en", http.MethodGet, w.ExternalWatchesPath+"?space="+SpaceHealth)
	if healthRec.Code != http.StatusOK {
		t.Fatalf("GET ?space=health: %d %s", healthRec.Code, healthRec.Body)
	}
	var healthList w.ExternalWatchListResponse
	if err := json.Unmarshal(healthRec.Body.Bytes(), &healthList); err != nil {
		t.Fatal(err)
	}
	if len(healthList.Watches) != 1 || healthList.Watches[0].ID != subWatch.ID || healthList.Counts.Total != 1 {
		t.Fatalf("space filter = %+v", healthList)
	}
}

func TestExternalWatchesHTTPPauseResumeDeleteAndLiveEvents(t *testing.T) {
	f := newExternalRoutingFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()

	countWatchEvents := func() int {
		f.hub.mu.Lock()
		defer f.hub.mu.Unlock()
		n := 0
		for _, ev := range f.hub.events {
			if ev == string(w.EventExternalWatchesChanged) {
				n++
			}
		}
		return n
	}

	mailRef := w.ExternalRef{Provider: "mail", Channel: "work"}
	standing := addExternalWatch(t, f, "watch_http_standing", w.ExternalWatchInput{
		Title:       "Alice mail",
		ExternalRef: mailRef,
		PreFilter:   w.ExternalPreFilter{Senders: []string{"alice@example.com"}},
		OnMatch:     w.ExternalWatchActionNotify,
	})
	oneShot := addExternalWatch(t, f, "watch_http_once", w.ExternalWatchInput{
		Title:       "Next release",
		ExternalRef: w.ExternalRef{Provider: "github", Container: w.ExternalRefNode{Kind: "repository", ID: "example/repo"}},
		PreFilter:   w.ExternalPreFilter{Keywords: []string{"release"}},
		OnMatch:     w.ExternalWatchActionNotify,
		OneShot:     true,
	})

	// Pause active -> paused + broadcasts assistant_watches.
	before := countWatchEvents()
	rec := watchHTTPDo(f.Service, "", "en", http.MethodPost, w.ExternalWatchesPath+"/"+string(standing.ID)+"/pause")
	if rec.Code != http.StatusOK {
		t.Fatalf("pause active: %d %s", rec.Code, rec.Body)
	}
	var out w.ExternalWatchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Watch.Status != w.ExternalWatchPaused || out.Watch.StatusLabel != "Paused" {
		t.Fatalf("pause response: %+v err=%v", out, err)
	}
	if got := countWatchEvents(); got != before+1 {
		t.Fatalf("pause broadcast count = %d, want %d", got, before+1)
	}
	// Idempotent pause when already paused: 200 and no duplicate broadcast.
	rec = watchHTTPDo(f.Service, "", "en", http.MethodPost, w.ExternalWatchesPath+"/"+string(standing.ID)+"/pause")
	if rec.Code != http.StatusOK || countWatchEvents() != before+1 {
		t.Fatalf("idempotent pause: code=%d events=%d", rec.Code, countWatchEvents())
	}

	// Resume paused -> active + broadcasts assistant_watches.
	rec = watchHTTPDo(f.Service, "", "en", http.MethodPost, w.ExternalWatchesPath+"/"+string(standing.ID)+"/resume")
	if rec.Code != http.StatusOK {
		t.Fatalf("resume paused: %d %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Watch.Status != w.ExternalWatchActive || out.Watch.StatusLabel != "Watching" {
		t.Fatalf("resume response: %+v err=%v", out, err)
	}
	if got := countWatchEvents(); got != before+2 {
		t.Fatalf("resume broadcast count = %d, want %d", got, before+2)
	}
	// Idempotent resume when already active: 200 and no duplicate broadcast.
	rec = watchHTTPDo(f.Service, "", "en", http.MethodPost, w.ExternalWatchesPath+"/"+string(standing.ID)+"/resume")
	if rec.Code != http.StatusOK || countWatchEvents() != before+2 {
		t.Fatalf("idempotent resume: code=%d events=%d", rec.Code, countWatchEvents())
	}

	// Trigger one-shot via inbox routing -> completes watch AND broadcasts assistant_watches.
	hitBefore := countWatchEvents()
	collectAt := f.collect(t, w.InboxSource{ID: "github", Things: []connector.InboxThing{{
		Thread: "example/repo#99", Last: "rel_99", Title: "Release v4.0", Preview: "Out now", Sender: "Maintainer", At: now,
	}}})
	f.sweep(t, collectAt)
	if got := countWatchEvents(); got <= hitBefore {
		t.Fatalf("watch hit delivery did not broadcast assistant_watches (before=%d after=%d)", hitBefore, got)
	}
	// Pausing a completed one-shot watch returns 409 Conflict.
	if rec := watchHTTPDo(f.Service, "", "en", http.MethodPost, w.ExternalWatchesPath+"/"+string(oneShot.ID)+"/pause"); rec.Code != http.StatusConflict {
		t.Fatalf("pause completed one-shot: %d %s, want 409", rec.Code, rec.Body)
	}
	// Resuming a completed one-shot watch re-arms it to active.
	resBefore := countWatchEvents()
	rec = watchHTTPDo(f.Service, "", "en", http.MethodPost, w.ExternalWatchesPath+"/"+string(oneShot.ID)+"/resume")
	if rec.Code != http.StatusOK {
		t.Fatalf("resume completed one-shot: %d %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Watch.Status != w.ExternalWatchActive {
		t.Fatalf("re-armed one-shot: %+v err=%v", out, err)
	}
	if countWatchEvents() != resBefore+1 {
		t.Fatalf("re-arm did not broadcast assistant_watches")
	}

	// Delete removes the watch, cascades its paired binding, and broadcasts assistant_watches.
	delBefore := countWatchEvents()
	rec = watchHTTPDo(f.Service, "", "en", http.MethodDelete, w.ExternalWatchesPath+"/"+string(standing.ID))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete watch: %d %s", rec.Code, rec.Body)
	}
	if countWatchEvents() != delBefore+1 {
		t.Fatalf("delete did not broadcast assistant_watches")
	}
	if _, watched, err := f.store.ExternalInboxCaptureRefs(ctx, []w.ExternalRef{mailRef}); err != nil || len(watched) != 0 {
		t.Fatalf("deleted watch left capture ref behind: %+v err=%v", watched, err)
	}

	// Missing watch returns 404 across pause, resume, delete.
	for _, req := range [][2]string{
		{http.MethodPost, w.ExternalWatchesPath + "/watch_missing/pause"},
		{http.MethodPost, w.ExternalWatchesPath + "/watch_missing/resume"},
		{http.MethodDelete, w.ExternalWatchesPath + "/watch_missing"},
	} {
		if rec := watchHTTPDo(f.Service, "", "en", req[0], req[1]); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d %s, want 404", req[0], req[1], rec.Code, rec.Body)
		}
	}

	// watch_source tool mutations also broadcast assistant_watches.
	setSettings(t, f.Service, func(cfg *Settings) { cfg.Main = "main"; cfg.MachineID = "server" })
	attestScheduleOwnerTurn(t, f.Service, f.hub, "server", "main", "Tell me when Bob emails me")
	toolBefore := countWatchEvents()
	created := decodeWatchReply(t, f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{
		"action": "create",
		"title": "Bob emails",
		"external_ref": {"provider": "mail", "channel": "work"},
		"senders": ["bob@example.com"],
		"on_match": "notify",
		"user_requested": true
	}`), true)).Watch
	if created == nil || countWatchEvents() != toolBefore+1 {
		t.Fatalf("watch_source create did not broadcast: events=%d want=%d", countWatchEvents(), toolBefore+1)
	}
	decodeWatchReply(t, f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{"action":"pause","watch_id":"`+string(created.ID)+`"}`), true))
	if countWatchEvents() != toolBefore+2 {
		t.Fatalf("watch_source pause did not broadcast: events=%d want=%d", countWatchEvents(), toolBefore+2)
	}
	attestScheduleOwnerTurn(t, f.Service, f.hub, "server", "main", "Resume the Bob emails watch")
	decodeWatchReply(t, f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{"action":"resume","watch_id":"`+string(created.ID)+`","user_requested":true}`), true))
	if countWatchEvents() != toolBefore+3 {
		t.Fatalf("watch_source resume did not broadcast: events=%d want=%d", countWatchEvents(), toolBefore+3)
	}
	decodeWatchReply(t, f.Service.mcpCall(ctx, "server", "main", watchSourceTool, json.RawMessage(`{"action":"delete","watch_id":"`+string(created.ID)+`"}`), true))
	if countWatchEvents() != toolBefore+4 {
		t.Fatalf("watch_source delete did not broadcast: events=%d want=%d", countWatchEvents(), toolBefore+4)
	}
	f.hub.mu.Lock()
	hasEvent := slices.Contains(f.hub.events, string(w.EventExternalWatchesChanged))
	f.hub.mu.Unlock()
	if !hasEvent {
		t.Fatal("hub events missing assistant_watches")
	}
}

func TestExternalWatchesHTTPAuthAndStoreUnavailable(t *testing.T) {
	f := newExternalRoutingFixture(t)
	for _, role := range []string{"extension", "read", "answer"} {
		for _, tc := range [][2]string{
			{http.MethodGet, w.ExternalWatchesPath},
			{http.MethodPost, w.ExternalWatchesPath + "/watch_1/pause"},
			{http.MethodPost, w.ExternalWatchesPath + "/watch_1/resume"},
			{http.MethodDelete, w.ExternalWatchesPath + "/watch_1"},
		} {
			if rec := watchHTTPDo(f.Service, role, "en", tc[0], tc[1]); rec.Code != http.StatusForbidden {
				t.Errorf("role=%s %s %s = %d %s, want 403", role, tc[0], tc[1], rec.Code, rec.Body)
			}
		}
	}

	noStore := newStorelessService(t, newFakeHub())
	for _, tc := range [][2]string{
		{http.MethodGet, w.ExternalWatchesPath},
		{http.MethodPost, w.ExternalWatchesPath + "/watch_1/pause"},
		{http.MethodPost, w.ExternalWatchesPath + "/watch_1/resume"},
		{http.MethodDelete, w.ExternalWatchesPath + "/watch_1"},
	} {
		if rec := watchHTTPDo(noStore, "", "en", tc[0], tc[1]); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("storeless %s %s = %d %s, want 503", tc[0], tc[1], rec.Code, rec.Body)
		}
	}
}
