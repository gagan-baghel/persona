package views

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/i18n"
)

// The places, the index and a page as the apps get them: fitted to the app's UI version, the page's title as the
// View's, its actions an extension page's own, the hub's footer and state; nothing while Dashboards are off.
func TestPagesPlacesIndexAndPage(t *testing.T) {
	s, _, database := pagesTestServiceL5(t)
	ctx := context.Background()
	if got := s.PagePlaces(ctx, i18n.En); got != nil {
		t.Fatalf("nothing kept, nothing listed: %v", got)
	}
	day := 25 * time.Hour
	run := keptPage(t, database, "Morning run", "conv-1", time.Now().Add(-3*day), true)
	reading := keptPage(t, database, "Reading list", "main", time.Now().Add(-2*day), false)
	trip := keptPage(t, database, "Weekend trip", "main", time.Now().Add(-day), false)
	if _, _, err := database.RemoveAssistantPage(ctx, trip.ID, db.AssistantPageRemovedByOwner, time.Now()); err != nil {
		t.Fatal(err)
	}
	places := s.PagePlaces(ctx, i18n.Ja)
	if len(places) != 2 || places[0].ID != PagesIndex || places[0].Title != "ダッシュボード" || places[0].Icon != "chart" || places[0].Placement != "nav_page" ||
		places[1].ID != run.ID || places[1].Title != "Morning run" || places[1].Extension != extmgr.PagesExtension || places[1].Badge != nil {
		t.Fatalf("the index, then the pinned page: %+v", places)
	}

	res := mustPage(t, s, PagesIndex, wire.UIRequest{})
	v := res.View
	pinned, _ := pageSection(v, "pinned")
	all, _ := pageSection(v, "all")
	removed, _ := pageSection(v, "removed")
	if v.Title != "Dashboards" || len(pinned.Items) != 1 || len(all.Items) != 1 || len(removed.Items) != 1 {
		t.Fatalf("Pinned, All, Recently removed: %+v", v)
	}
	row := pageItem(v, "page:"+run.ID)
	if !strings.HasPrefix(row.Subtitle, "Updated ") || row.Action == nil || row.Action.Push == nil || row.Action.Push.UI != run.ID {
		t.Fatalf("a row opens its page: %+v", row)
	}
	gone := pageItem(v, "removed:"+trip.ID)
	if len(gone.Actions) != 2 || gone.Actions[0].Action.ID != "persona.restore:"+trip.ID || gone.Actions[1].Action.ID != "persona.delete:"+trip.ID ||
		gone.Actions[1].Action.Confirm == "" || !strings.HasPrefix(gone.Subtitle, "Removed ") {
		t.Fatalf("restore, and delete with a confirmation: %+v", gone)
	}
	_ = reading

	res = mustPage(t, s, run.ID, wire.UIRequest{})
	v = res.View
	exposure := readPageState(v.State).Exposure
	if v.Title != "Morning run" || exposure <= 0 || v.State != (PageState{V: run.Version, Exposure: exposure}).Encode() || v.Fallback != "" || len(v.Pages) != 0 {
		t.Fatalf("the page's title and state: %q %q", v.Title, v.State)
	}
	for _, key := range []string{"done", "skip", "guide"} {
		a := pageItem(v, key).Action
		if a == nil || a.Reply != "" || a.Open != "" || a.Pop || a.ID != key {
			t.Fatalf("%s: an extension page's action: %+v", key, a)
		}
	}
	if a := pageItem(v, "history").Action; a == nil || a.Push == nil || a.Push.UI != run.ID || a.Push.Page != "" || a.Push.State != pageState2("history", run.Version) {
		t.Fatalf("a detail page is this page with its state: %+v", a)
	}
	if pageItem(v, "week").Type != "table" {
		t.Fatal("UI version 10 draws a table")
	}
	footer, ok := pageSection(v, "persona.footer")
	if !ok || pageItem(v, "persona.updated").Text == "" || pageItem(v, "persona.pin").Action.ID != "persona.unpin" ||
		pageItem(v, "persona.rename").Action.Push == nil || pageItem(v, "persona.remove").Action.Confirm == "" || pageItem(v, "persona.status").Type != "" {
		t.Fatalf("the hub's footer: %+v", footer)
	}
	// an older app gets what it draws
	old := mustPage(t, s, run.ID, wire.UIRequest{Context: &wire.UIContext{UIVersion: 2}}).View
	if pageItem(old, "week").Type == "table" || old.Title != "Morning run" {
		t.Fatalf("fitted to UI version 2: %+v", old.Sections)
	}
	// the detail page
	detail := mustPage(t, s, run.ID, wire.UIRequest{State: pageState2("history", run.Version)}).View
	next := readPageState(detail.State).Exposure
	if pageItem(detail, "h1").Text != "Last week" || detail.Title != "Morning run" || next <= exposure || detail.State != (PageState{P: "history", V: run.Version, Exposure: next}).Encode() {
		t.Fatalf("the detail page: %+v", detail)
	}
	if res := mustPage(t, s, run.ID, wire.UIRequest{Action: "back", State: pageState2("history", run.Version)}); !res.Pop {
		t.Fatalf("its pop is answered: %+v", res)
	}
	if res := mustPage(t, s, run.ID, wire.UIRequest{Action: "guide", State: pageState2("", run.Version)}); res.OpenURL != "https://example.com/guide" {
		t.Fatalf("its link is answered: %+v", res)
	}
	// a removed page opens to say so; a draft or another id is no page
	if v := mustPage(t, s, trip.ID, wire.UIRequest{}).View; pageItem(v, "persona.gone").Button == nil {
		t.Fatalf("a removed page: %+v", v)
	}
	if _, err := pagesUI(t, s, "pg_0000000000000000", wire.UIRequest{}); !pagesRefused(err, http.StatusNotFound) {
		t.Fatalf("no such page: %v", err)
	}
	// off: nothing listed, nothing drawn
	setSettingsL5(t, s, func(v *pagesSettings) { v.Dashboards = nil })
	if got := s.PagePlaces(ctx, i18n.En); got != nil {
		t.Fatalf("off lists nothing: %v", got)
	}
	if _, err := pagesUI(t, s, PagesIndex, wire.UIRequest{}); !pagesRefused(err, http.StatusNotFound) {
		t.Fatalf("off draws nothing: %v", err)
	}
}

// The upkeep: drafts past their week expire, pages removed 30 days are deleted (and the places told), and each day's
// taps are logged once: how many, the queue time, the turn wait and the turns preempted (none).
func TestPagesCleanup(t *testing.T) {
	var mu sync.Mutex
	var lines []string
	s, hub, database := pagesTestServiceL5(t, func(format string, args ...any) {
		mu.Lock()
		lines = append(lines, fmt.Sprintf(format, args...))
		mu.Unlock()
	})
	ctx := context.Background()
	st, _ := s.PageStore()
	now := time.Now()
	removed := keptPage(t, database, "Old trip", "main", now.Add(-50*time.Hour), false)
	if _, _, err := database.RemoveAssistantPage(ctx, removed.ID, db.AssistantPageRemovedByOwner, now); err != nil {
		t.Fatal(err)
	}
	id := db.NewAssistantPageID()
	if _, err := database.CreateAssistantPage(ctx, db.NewAssistantPage{ID: id, Title: "A draft", OwnerKind: db.AssistantPageOwnerMain,
		CreatedMachine: "server", CreatedSession: "conv-1", OfferView: "view-" + id, View: json.RawMessage(runPageView), At: now.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	kept := keptPage(t, database, "Morning run", "main", now.Add(-26*time.Hour), false)
	mustPage(t, s, kept.ID, wire.UIRequest{Action: "done", Values: map[string]string{"minutes": "30"}, State: pageState2("", kept.Version)})
	tap := waitTap(t, database, lastTap(t, database, kept.ID).ID, func(a *db.AssistantPageActionRow) bool { return a.Status == db.AssistantPageTapSent })

	lists := len(hub.sent("assistant_pages"))
	s.CleanPages(ctx, st, now.Add(31*24*time.Hour))
	if _, err := database.AssistantPage(ctx, removed.ID); !errors.Is(err, db.ErrAssistantPageNotFound) {
		t.Fatalf("removed 30 days ago: %v", err)
	}
	if p, err := database.AssistantPage(ctx, id); err == nil && p.Status != db.AssistantPageRemoved || err != nil && !errors.Is(err, db.ErrAssistantPageNotFound) {
		t.Fatalf("an old draft expires: %+v %v", p, err)
	}
	if len(hub.sent("assistant_pages")) != lists+1 {
		t.Fatal("Recently removed changed: the places are told")
	}
	// the day of the tap, logged once
	s.LogPageTaps(ctx, st, tap.At.AddDate(0, 0, 1))
	s.LogPageTaps(ctx, st, tap.At.AddDate(0, 0, 1))
	mu.Lock()
	defer mu.Unlock()
	var logged []string
	for _, l := range lines {
		if strings.HasPrefix(l, "assistant pages: taps on "+tap.At.UTC().Format(time.DateOnly)) {
			logged = append(logged, l)
		}
	}
	if len(logged) != 1 || !strings.Contains(logged[0], ": 1 (delivered 1, redirected 0, failed 0)") || !strings.Contains(logged[0], "preempted turns 0") {
		t.Fatalf("the day's line: %q", logged)
	}
}
