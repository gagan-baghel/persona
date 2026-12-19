package views

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

type overviewHost struct{ *fakeHub }

func (h *overviewHost) AssistantID() string                    { return assistantwire.AssistantID }
func (h *overviewHost) DashboardsSetting(context.Context) bool { return true }
func (h *overviewHost) SameMachine(a, b string) bool           { return a == b }
func (h *overviewHost) ShowInSidebar(context.Context, []string) error {
	return nil
}
func (h *overviewHost) PageRoutineRemoved(context.Context, string, string)  {}
func (h *overviewHost) PageRoutineRestored(context.Context, string, string) {}
func (h *overviewHost) PageRoutineDeleted(context.Context, string, string)  {}

type overviewStore struct {
	*overviewHost
	store platform.Store
}

func (h overviewStore) Store() platform.Store { return h.store }

type overviewFixture struct {
	c  *Component
	h  *overviewHost
	db *db.DB
	st PageStore
}

func newOverviewFixture(t *testing.T) *overviewFixture {
	t.Helper()
	if os.Getenv("PERSONA_TEST_DATABASE_URL") == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Open(ctx, os.Getenv("PERSONA_TEST_DATABASE_URL"), db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	if err := database.TruncateForTest(ctx); err != nil {
		t.Fatal(err)
	}
	fh := &fakeHub{base: platformtest.NewBase(t)}
	fh.withMachine()
	h := &overviewHost{fakeHub: fh}
	c := New(overviewStore{overviewHost: h, store: repositorystore.New(database)})
	st, ok := c.PageStore()
	if !ok {
		t.Fatal("Dashboard store unavailable")
	}
	return &overviewFixture{c: c, h: h, db: database, st: st}
}

const overviewRunView = `{"fallback":"Morning run","sections":[{"key":"streak","items":[
	{"type":"metric","key":"streak","label":"Streak","value":"12 days"},
	{"type":"button","key":"done","title":"Done today","action":{"id":"done","reply":"Done today"}}
]}]}`

func keptOverviewPage(t *testing.T, database *db.DB, title, owner, view string) *db.AssistantPageRow {
	t.Helper()
	id := db.NewAssistantPageID()
	p := db.NewAssistantPage{ID: id, Title: title, Icon: "heart", CreatedMachine: "server", CreatedSession: "main-1",
		OfferView: "view-" + id, View: json.RawMessage(view), At: time.Now().Add(-time.Hour)}
	if owner == "main" {
		p.OwnerKind = db.AssistantPageOwnerMain
	} else {
		p.OwnerKind, p.OwnerMachine, p.OwnerRef = db.AssistantPageOwnerConversation, "server", owner
	}
	if _, err := database.CreateAssistantPage(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	row, _, err := database.KeepAssistantPage(context.Background(), db.AssistantPageKeep{OfferView: p.OfferView, Device: "phone", At: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	full, err := database.AssistantPage(context.Background(), row.ID)
	if err != nil {
		t.Fatal(err)
	}
	return full
}

func overviewPage(t *testing.T, c *Component, ui string, in wire.UIRequest) extension.ActionResult {
	t.Helper()
	res, err := c.PageUI(context.Background(), i18n.En, ui, in, "phone")
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func overviewStatus(err error) int {
	var pe *extmgr.PagesError
	if errors.As(err, &pe) {
		return pe.Status
	}
	return 0
}

func overviewItem(v *wire.View, key string) wire.Component {
	if v != nil {
		for _, sec := range v.Sections {
			for _, item := range sec.Items {
				if item.Key == key {
					return item
				}
			}
		}
	}
	return wire.Component{}
}

func overviewInvalidations(h *overviewHost, ui string) int {
	n := 0
	for _, event := range h.base.Events() {
		if event["type"] == "extension_ui" && event["extension"] == extmgr.PagesExtension && event["id"] == ui && event["invalidate"] == true {
			n++
		}
	}
	return n
}

func waitOverview(t *testing.T, what string, condition func() bool) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	for {
		if condition() {
			return
		}
		select {
		case <-t.Context().Done():
			t.Fatalf("waiting for %s: %v", what, t.Context().Err())
		case <-timer.C:
			t.Fatalf("waiting for %s", what)
		case <-ticker.C:
		}
	}
}

func awaitOverview(t *testing.T, f *overviewFixture, gid string, want int) {
	t.Helper()
	waitOverview(t, "Overview invalidation", func() bool { return overviewInvalidations(f.h, gid) >= want })
}

func TestStoredViewOverviewOwnerProjectionAndFallback(t *testing.T) {
	f := newOverviewFixture(t)
	ctx := context.Background()
	p := keptOverviewPage(t, f.db, "Direction handoff", "main", overviewRunView)
	root := json.RawMessage(`{"fallback":"Direction summary","sections":[
		{"key":"summary","items":[
			{"type":"text","key":"s1","text":"Arbitrary category, project and direction content"},
			{"type":"row","key":"r1","title":"Open project","action":{"id":"open","open":"https://example.com/project"}},
			{"type":"metric","key":"m1","label":"Ready","value":"3"},
			{"type":"table","key":"t1","columns":[{"title":"Step"}],"rows":[["Review"]]}
		]},
		{"key":"details","items":[
			{"type":"text","key":"d1","text":"one"},{"type":"text","key":"d2","text":"two"},
			{"type":"text","key":"d3","text":"three"},{"type":"text","key":"d4","text":"four"},
			{"type":"text","key":"d5","text":"five"},{"type":"text","key":"d6","text":"six"},
			{"type":"text","key":"d7","text":"seven"},{"type":"text","key":"d8","text":"eight"},
			{"type":"field","key":"f1","name":"f1","label":"Editable","kind":"text"},
			{"type":"button","key":"b1","title":"Mutate","action":{"id":"mutate","reply":"Mutate"}}
		]},
		{"key":"overflow","items":[{"type":"text","key":"overflow","text":"not projected"}]}
	],"pages":{"detail":{"fallback":"Detail","sections":[{"key":"detail","items":[{"type":"text","key":"detail","text":"not projected"}]}]}}}`)
	updated, err := f.db.UpdateAssistantPage(ctx, db.AssistantPageUpdate{ID: p.ID, Expected: p.Version, View: root,
		By: db.AssistantPageWriter{Kind: db.AssistantPageByAgent, Machine: "server", Session: "main-1"}, At: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	p = updated

	web := wire.UIRequest{Context: &wire.UIContext{UIVersion: 10, Platform: "web"}}
	full := overviewPage(t, f.c, p.ID, web).View
	control := overviewItem(full, "persona.overview")
	if control.Control == nil || control.Control.On || control.Control.Action.ID != "persona.overview" {
		t.Fatalf("non-watch owner control: %+v", control)
	}
	ios := overviewPage(t, f.c, p.ID, wire.UIRequest{Context: &wire.UIContext{UIVersion: 10, Platform: "ios"}}).View
	if overviewItem(ios, "persona.overview").Type != "" {
		t.Fatal("Show on Overview must remain Web/Desktop-only")
	}
	web.Action, web.Values = "persona.overview", map[string]string{"overview": "true"}
	res := overviewPage(t, f.c, p.ID, web)
	if res.Toast != "Added to Overview" || !overviewItem(res.View, "persona.overview").Control.On {
		t.Fatalf("enable non-watch Overview: %+v", res)
	}
	gid := OverviewCardID(p.ID)
	places := f.c.pagePlacesFor(ctx, i18n.En, "overview_card", true)
	if len(places) != 1 || places[0].ID != gid || places[0].Opens != p.ID || places[0].Title != p.Title {
		t.Fatalf("stored-root Overview place: %+v", places)
	}

	for _, version := range []int{2, 8, 10} {
		card := overviewPage(t, f.c, gid, wire.UIRequest{Context: &wire.UIContext{UIVersion: version, Platform: "web"}}).View
		if card.Title != p.Title || card.Fallback != "Direction summary" || len(card.Pages) != 0 || len(card.Sections) > extension.CompactSections {
			t.Fatalf("UI %d compact contract: %+v", version, card)
		}
		items := 0
		for _, sec := range card.Sections {
			items += len(sec.Items)
			for _, item := range sec.Items {
				items += max(len(item.Tiles)-1, 0)
			}
		}
		if items > extension.CompactItems || len(wire.Actions(card)) != 0 {
			t.Fatalf("UI %d bounds/actions: %d items, %+v", version, items, wire.Actions(card))
		}
		raw, err := json.Marshal(card)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		if !strings.Contains(text, "Arbitrary category") || !strings.Contains(text, "seven") || !strings.Contains(text, "Updated") ||
			strings.Contains(text, "eight") || strings.Contains(text, "not projected") || strings.Contains(text, "Editable") || strings.Contains(text, "Mutate") {
			t.Fatalf("UI %d deterministic root projection: %s", version, text)
		}
		if version == 10 && (overviewItem(card, "s1").Text == "" || overviewItem(card, "d7").Text == "" || overviewItem(card, "d8").Type != "" ||
			overviewItem(card, "overflow").Type != "" || overviewItem(card, "f1").Type != "" || overviewItem(card, "b1").Type != "" ||
			overviewItem(card, "persona.updated").Type != wire.ComponentText) {
			t.Fatalf("UI 10 keyed projection: %+v", card.Sections)
		}
		if _, err := f.c.PageUI(ctx, i18n.En, gid, wire.UIRequest{Action: "mutate"}, "phone"); overviewStatus(err) != http.StatusBadRequest {
			t.Fatalf("UI %d model action must be refused: %v", version, err)
		}
	}

	web.Action, web.Values = "persona.overview", map[string]string{"overview": "false"}
	overviewPage(t, f.c, p.ID, web)
	if got := f.c.pagePlacesFor(ctx, i18n.En, "overview_card", true); len(got) != 0 {
		t.Fatalf("unpinned stored-root cards: %+v", got)
	}
	if _, err := f.c.PageUI(ctx, i18n.En, gid, wire.UIRequest{}, "phone"); overviewStatus(err) != http.StatusNotFound {
		t.Fatalf("unpinned stored-root card should 404: %v", err)
	}
	if got := overviewPage(t, f.c, p.ID, wire.UIRequest{Context: &wire.UIContext{UIVersion: 10, Platform: "web"}}).View; got.Title != p.Title {
		t.Fatalf("full Dashboard lost after unpin: %+v", got)
	}
	web.Action, web.Values = "persona.overview", map[string]string{"overview": "true"}
	overviewPage(t, f.c, p.ID, web)

	current, err := f.db.AssistantPage(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.UpdateAssistantPage(ctx, db.AssistantPageUpdate{ID: p.ID, Expected: current.Version,
		View: json.RawMessage(`{"sections":[]}`), By: db.AssistantPageWriter{Kind: db.AssistantPageByAgent}, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	broken := overviewPage(t, f.c, gid, wire.UIRequest{Context: &wire.UIContext{UIVersion: 10, Platform: "web"}}).View
	if overviewItem(broken, "persona.broken").Type != wire.ComponentEmpty || !strings.Contains(broken.Fallback, "This page can't be shown") ||
		overviewItem(broken, "persona.updated").Type != wire.ComponentText {
		t.Fatalf("invalid stored root fallback: %+v", broken)
	}
}

func TestStoredViewOverviewInvalidation(t *testing.T) {
	f := newOverviewFixture(t)
	ctx := context.Background()
	p := keptOverviewPage(t, f.db, "Morning run", "main", overviewRunView)
	gid := OverviewCardID(p.ID)
	overviewPage(t, f.c, p.ID, wire.UIRequest{Action: "persona.overview", Values: map[string]string{"overview": "true"},
		Context: &wire.UIContext{UIVersion: 10, Platform: "web"}})
	awaitOverview(t, f, gid, 1)
	assertTold := func(name string, operation func() error) {
		t.Helper()
		before := overviewInvalidations(f.h, gid)
		if err := operation(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		waitOverview(t, name+" Overview invalidation", func() bool { return overviewInvalidations(f.h, gid) > before })
	}
	caller := PageCaller{machine: "server", session: "main-1", main: true}

	assertTold("content write", func() error {
		_, err := f.c.pageUpdate(ctx, f.st, caller, pageToolInput{ID: p.ID, View: json.RawMessage(overviewRunView)})
		return err
	})
	assertTold("content patch", func() error {
		_, err := f.c.pagePatchByWriter(ctx, f.st, caller, pageToolInput{ID: p.ID,
			Items: json.RawMessage(`[{"type":"metric","key":"streak","label":"Streak","value":"13 days"}]`)})
		return err
	})
	assertTold("rename", func() error {
		_, err := f.c.PageUI(ctx, i18n.En, p.ID, wire.UIRequest{Action: "persona.rename", Values: map[string]string{"title": "Renamed dashboard"},
			State: PageState{Form: "rename"}.Encode(), Context: &wire.UIContext{UIVersion: 10, Platform: "web"}}, "phone")
		return err
	})
	assertTold("agent remove", func() error {
		_, err := f.c.pageRemove(ctx, f.st, caller, pageToolInput{ID: p.ID, Reason: "No longer needed"})
		return err
	})
	assertTold("restore", func() error {
		_, err := f.c.PageUI(ctx, i18n.En, PagesIndex, wire.UIRequest{Action: "persona.restore:" + p.ID,
			Context: &wire.UIContext{UIVersion: 10, Platform: "web"}}, "phone")
		return err
	})
	assertTold("owner remove", func() error {
		_, err := f.c.PageUI(ctx, i18n.En, p.ID, wire.UIRequest{Action: "persona.remove",
			Context: &wire.UIContext{UIVersion: 10, Platform: "web"}}, "phone")
		return err
	})
	assertTold("second restore", func() error {
		_, err := f.c.PageUI(ctx, i18n.En, PagesIndex, wire.UIRequest{Action: "persona.restore:" + p.ID,
			Context: &wire.UIContext{UIVersion: 10, Platform: "web"}}, "phone")
		return err
	})
}

func TestOverviewVersionAndConversationRemoval(t *testing.T) {
	f := newOverviewFixture(t)
	ctx := context.Background()
	caller := PageCaller{machine: "server", session: "main-1", main: true}
	p := keptOverviewPage(t, f.db, "Garden notes", "main", overviewRunView)
	gid := OverviewCardID(p.ID)
	overviewPage(t, f.c, p.ID, wire.UIRequest{Action: "persona.overview", Values: map[string]string{"overview": "true"},
		Context: &wire.UIContext{UIVersion: 10, Platform: "web"}})
	awaitOverview(t, f, gid, 1)
	if _, err := f.c.pageUpdate(ctx, f.st, caller, pageToolInput{ID: p.ID,
		View: json.RawMessage(strings.Replace(overviewRunView, "12 days", "18 days", 1))}); err != nil {
		t.Fatal(err)
	}
	awaitOverview(t, f, gid, 2)
	state := PageState{V: 2, Form: "version", Rev: 1}.Encode()
	preview := overviewPage(t, f.c, p.ID, wire.UIRequest{State: state, Context: &wire.UIContext{UIVersion: 10, Platform: "web"}}).View
	if overviewItem(preview, "persona.restore_version").Action == nil {
		t.Fatal("historical preview does not offer its confirmed restore")
	}
	before := overviewInvalidations(f.h, gid)
	overviewPage(t, f.c, p.ID, wire.UIRequest{Action: "persona.restore_version", State: state,
		Context: &wire.UIContext{UIVersion: 10, Platform: "web"}})
	waitOverview(t, "version restore Overview invalidation", func() bool { return overviewInvalidations(f.h, gid) > before })
	saved, err := f.db.AssistantPage(ctx, p.ID)
	if err != nil || saved.Version != 3 || !saved.Paused || !strings.Contains(string(saved.View), "12 days") {
		t.Fatalf("restored Dashboard: %+v %v", saved, err)
	}

	conversation := keptOverviewPage(t, f.db, "Conversation dashboard", "conv-1", overviewRunView)
	conversationGID := OverviewCardID(conversation.ID)
	overviewPage(t, f.c, conversation.ID, wire.UIRequest{Action: "persona.overview", Values: map[string]string{"overview": "true"},
		Context: &wire.UIContext{UIVersion: 10, Platform: "web"}})
	awaitOverview(t, f, conversationGID, 1)
	removed, err := f.db.RemoveConversationAssistantPages(ctx, "server", "conv-1", time.Now())
	if err != nil || len(removed) != 1 || removed[0].ID != conversation.ID || !removed[0].OnOverview {
		t.Fatalf("conversation removal: %+v %v", removed, err)
	}
	before = overviewInvalidations(f.h, conversationGID)
	f.c.PageConversationRemoved(ctx, conversation.ID)
	waitOverview(t, "conversation removal Overview invalidation", func() bool { return overviewInvalidations(f.h, conversationGID) > before })
	if _, err := f.c.PageUI(ctx, i18n.En, conversationGID, wire.UIRequest{}, "phone"); overviewStatus(err) != http.StatusNotFound {
		t.Fatalf("removed conversation Dashboard card should 404: %v", err)
	}
}

func TestStoredViewOverviewFitFallbackTilesAndKeys(t *testing.T) {
	f := newOverviewFixture(t)
	ctx := context.Background()
	makePage := func(title string, view json.RawMessage) *db.AssistantPageRow {
		t.Helper()
		p := keptOverviewPage(t, f.db, title, "main", overviewRunView)
		updated, err := f.db.UpdateAssistantPage(ctx, db.AssistantPageUpdate{ID: p.ID, Expected: p.Version, View: view,
			By: db.AssistantPageWriter{Kind: db.AssistantPageByAgent, Machine: "server", Session: "main-1"}, At: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.db.SetAssistantPageOverview(ctx, p.ID, true, time.Now()); err != nil {
			t.Fatal(err)
		}
		return updated
	}

	t.Run("genuine text fallback after downgrade", func(t *testing.T) {
		rows := make([][]string, 12)
		for i := range rows {
			rows[i] = []string{fmt.Sprintf("Row %d", i)}
		}
		raw, _ := json.Marshal(map[string]any{"fallback": "Table summary", "sections": []any{map[string]any{
			"key": "table", "items": []any{map[string]any{"type": "table", "key": "table",
				"columns": []any{map[string]any{"title": "Step"}}, "rows": rows}},
		}}})
		p := makePage("Table fallback", raw)
		gid := OverviewCardID(p.ID)
		rich := overviewPage(t, f.c, gid, wire.UIRequest{Context: &wire.UIContext{UIVersion: 10, Platform: "web"}}).View
		if overviewItem(rich, "table").Type != wire.ComponentTable {
			t.Fatalf("UI 10 should draw the rich table: %+v", rich)
		}
		card := overviewPage(t, f.c, gid, wire.UIRequest{Context: &wire.UIContext{UIVersion: 2, Platform: "web"}}).View
		if card.Fallback != "Table summary" || len(card.Sections) != 1 || card.Sections[0].Key != "persona.overview" || len(card.Sections[0].Items) != 2 {
			t.Fatalf("downgraded text fallback: %+v", card)
		}
		if card.Sections[0].Items[0].Text != "Table summary" || !strings.Contains(card.Sections[0].Items[1].Text, "Updated") ||
			overviewItem(card, "table").Type != "" {
			t.Fatalf("fallback must be text plus timestamp, not expanded table rows: %+v", card)
		}
	})

	t.Run("multi-tile item weights overflow", func(t *testing.T) {
		tiles := []any{map[string]any{"title": "One"}, map[string]any{"title": "Two"}, map[string]any{"title": "Three"}, map[string]any{"title": "Four"}}
		items := []any{map[string]any{"type": "grid", "key": "grid", "tiles": tiles}}
		for i := 0; i < 10; i++ {
			items = append(items, map[string]any{"type": "text", "key": fmt.Sprintf("t%d", i), "text": fmt.Sprintf("Text %d", i)})
		}
		raw, _ := json.Marshal(map[string]any{"fallback": "Tile summary", "sections": []any{map[string]any{"key": "tiles", "items": items}}})
		card := overviewPage(t, f.c, OverviewCardID(makePage("Tile overflow", raw).ID), wire.UIRequest{Context: &wire.UIContext{UIVersion: 10, Platform: "web"}}).View
		grid := overviewItem(card, "grid")
		if len(grid.Tiles) != 4 || overviewItem(card, "t6").Text == "" || overviewItem(card, "t7").Type != "" {
			t.Fatalf("four-tile grid must consume four item slots: %+v", card)
		}
		weighted := 0
		for _, sec := range card.Sections {
			for _, item := range sec.Items {
				weighted += 1 + max(len(item.Tiles)-1, 0)
			}
		}
		if weighted != extension.CompactItems {
			t.Fatalf("weighted items = %d, want %d: %+v", weighted, extension.CompactItems, card)
		}
	})

	t.Run("oversized multi-tile item is skipped", func(t *testing.T) {
		tiles := make([]any, 12)
		for i := range tiles {
			tiles[i] = map[string]any{"title": fmt.Sprintf("Tile %d", i)}
		}
		raw, _ := json.Marshal(map[string]any{"fallback": "Oversized summary", "sections": []any{map[string]any{"key": "tiles", "items": []any{
			map[string]any{"type": "grid", "key": "oversized", "tiles": tiles},
			map[string]any{"type": "text", "key": "small", "text": "Still shown"},
		}}}})
		card := overviewPage(t, f.c, OverviewCardID(makePage("Oversized grid", raw).ID), wire.UIRequest{Context: &wire.UIContext{UIVersion: 10, Platform: "web"}}).View
		if overviewItem(card, "oversized").Type != "" || overviewItem(card, "small").Text != "Still shown" || overviewItem(card, "persona.updated").Type != wire.ComponentText {
			t.Fatalf("oversized grid must not displace all compact content: %+v", card)
		}
	})

	t.Run("timestamp key is unique across sections", func(t *testing.T) {
		raw := json.RawMessage(`{"fallback":"Key summary","sections":[
			{"key":"first","items":[{"type":"text","key":"persona.updated","text":"model timestamp"}]},
			{"key":"second","items":[{"type":"text","key":"other","text":"other"}]}
		]}`)
		card := overviewPage(t, f.c, OverviewCardID(makePage("Cross-section key", raw).ID), wire.UIRequest{Context: &wire.UIContext{UIVersion: 10, Platform: "web"}}).View
		if overviewItem(card, "persona.updated").Text != "model timestamp" || !strings.Contains(overviewItem(card, "persona.updated.").Text, "Updated") {
			t.Fatalf("cross-section timestamp collision: %+v", card)
		}
		seen := map[string]bool{}
		for _, sec := range card.Sections {
			for _, item := range sec.Items {
				if seen[item.Key] {
					t.Fatalf("duplicate component key %q: %+v", item.Key, card)
				}
				seen[item.Key] = true
			}
		}
	})

	t.Run("empty content after successful downgrade uses stored fallback", func(t *testing.T) {
		p := keptOverviewPage(t, f.db, "Empty table", "main", overviewRunView)
		// Zero-row tables and empty file trees are rejected before fitting. Newline-only code is valid input but produces
		// no downgrade rows, exercising a successful fit that leaves only the hub timestamp.
		root := &wire.View{Fallback: "Empty content summary", Sections: []wire.Section{{Key: "empty", Items: []wire.Component{{
			Type: wire.ComponentCode, Key: "empty", Text: "\n",
		}}}}}
		now := time.Now()
		r := &pageRequest{s: f.c, st: f.st, l: i18n.En, version: 2, platform: "web", now: now, loc: time.UTC}
		fitted := r.overviewRootProjection(p, root)
		slot, _ := extension.Slot("overview_card")
		if _, err := extension.Fit(&fitted, slot, 2, i18n.En); err != nil {
			t.Fatalf("fixture must fit successfully: %v", err)
		}
		if overviewHasMeaningfulContent(&fitted, pageTime(i18n.En, time.UTC, now, p.ContentAt, "updated")) {
			t.Fatalf("fixture must leave only the hub timestamp: %+v", fitted)
		}
		res, err := r.overviewRootFit(p, root, OverviewCardID(p.ID))
		if err != nil {
			t.Fatal(err)
		}
		card := res.View
		if card.Fallback != "Empty content summary" || len(card.Sections) != 1 || card.Sections[0].Key != "persona.overview" || len(card.Sections[0].Items) != 2 {
			t.Fatalf("successful empty downgrade did not select text fallback: %+v", card)
		}
		if card.Sections[0].Items[0].Text != "Empty content summary" || !strings.Contains(card.Sections[0].Items[1].Text, "Updated") {
			t.Fatalf("empty downgrade fallback must retain summary and timestamp: %+v", card)
		}
	})

	t.Run("dropped component type selects stored fallback", func(t *testing.T) {
		card := &wire.View{Sections: []wire.Section{{Items: []wire.Component{
			{Type: wire.ComponentText, Key: "remaining", Text: "Remaining content"},
			{Type: wire.ComponentText, Key: "persona.updated", Text: "Updated today 09:00", Style: "caption"},
		}}}}
		if !overviewNeedsTextFallback([]string{"grid", "fallback"}, card, "Updated today 09:00") {
			t.Fatal("a dropped component type must select the stored fallback even when other content remains")
		}
		for _, dropped := range [][]string{nil, {"fallback"}, {"assistant_action"}} {
			if overviewNeedsTextFallback(dropped, card, "Updated today 09:00") {
				t.Fatalf("non-component drops must not force fallback: %v", dropped)
			}
		}
	})

	t.Run("model controls and nested actions are stripped", func(t *testing.T) {
		sec := wire.Section{Key: "controls", Items: []wire.Component{
			{Type: wire.ComponentRow, Key: "row", Title: "Model switch", Action: &wire.Action{ID: "model.open"},
				Control: &wire.RowControl{Kind: wire.RowControlKindSwitch, Name: "model", On: true, Action: wire.Action{ID: "model.toggle"}},
				Actions: []wire.RowAction{{Title: "Mutate", Action: wire.Action{ID: "model.menu"}}}},
			{Type: wire.ComponentGrid, Key: "grid", Tiles: []wire.Tile{{Key: "tile", Title: "Tile switch", Action: &wire.Action{ID: "tile.open"},
				Control: &wire.RowControl{Kind: wire.RowControlKindSwitch, Name: "tile_model", On: true, Action: wire.Action{ID: "tile.toggle"}},
				Actions: []wire.RowAction{{Title: "Tile mutate", Action: wire.Action{ID: "tile.menu"}}}}}},
			{Type: wire.ComponentGraph, Key: "graph", Nodes: []wire.GraphNode{{ID: "node", Title: "Node", Action: &wire.Action{ID: "node.open"}}}},
		}}
		projected, ok := readOnlySection(sec)
		if !ok || len(projected.Items) != 3 {
			t.Fatalf("read-only content was not retained: %+v", projected)
		}
		card := &wire.View{Sections: []wire.Section{projected}}
		if len(wire.Actions(card)) != 0 {
			t.Fatalf("read-only actions survived: %+v", wire.Actions(card))
		}
		for _, item := range projected.Items {
			if item.Control != nil {
				t.Fatalf("component control survived: %+v", item)
			}
			for _, tile := range item.Tiles {
				if tile.Control != nil || tile.Action != nil || len(tile.Actions) != 0 || tile.Title != "Tile switch" {
					t.Fatalf("tile content/action mismatch: %+v", tile)
				}
			}
			for _, node := range item.Nodes {
				if node.Action != nil || node.Title != "Node" {
					t.Fatalf("graph node content/action mismatch: %+v", node)
				}
			}
		}
		if projected.Items[0].Title != "Model switch" {
			t.Fatalf("row content was not retained: %+v", projected.Items[0])
		}
		encoded, _ := json.Marshal(card)
		if strings.Contains(string(encoded), `"control"`) || strings.Contains(string(encoded), `"action"`) {
			t.Fatalf("control/action carrier in read-only JSON: %s", encoded)
		}
	})

	t.Run("timestamp key avoids nested tile keys without text fallback", func(t *testing.T) {
		f = newOverviewFixture(t)
		raw := json.RawMessage(`{"fallback":"Tile key summary","sections":[{"key":"tiles","items":[
			{"type":"grid","key":"grid","tiles":[{"key":"persona.updated","title":"Tile title"}]}
		]}]}`)
		card := overviewPage(t, f.c, OverviewCardID(makePage("Nested tile key", raw).ID), wire.UIRequest{Context: &wire.UIContext{UIVersion: 10, Platform: "web"}}).View
		grid := overviewItem(card, "grid")
		if len(card.Sections) != 1 || card.Sections[0].Key != "tiles" || len(grid.Tiles) != 1 || grid.Tiles[0].Key != "persona.updated" {
			t.Fatalf("rich tile content fell back unnecessarily: %+v", card)
		}
		if !strings.Contains(overviewItem(card, "persona.updated.").Text, "Updated") {
			t.Fatalf("timestamp did not avoid the nested tile key: %+v", card)
		}
	})
}

func TestOverviewFooterComponentBudget(t *testing.T) {
	f := newOverviewFixture(t)
	ctx := context.Background()
	boundaryPage := func(n int) *db.AssistantPageRow {
		t.Helper()
		items := make([]wire.Component, n)
		for i := range items {
			items[i] = wire.Component{Type: wire.ComponentText, Key: fmt.Sprintf("item.%d", i), Text: "Boundary content"}
		}
		raw, _ := json.Marshal(wire.View{Fallback: "Boundary content", Sections: []wire.Section{{Key: "root", Items: items}}})
		p := keptOverviewPage(t, f.db, fmt.Sprintf("Boundary %d", n), "main", overviewRunView)
		updated, err := f.db.UpdateAssistantPage(ctx, db.AssistantPageUpdate{ID: p.ID, Expected: p.Version, View: raw,
			By: db.AssistantPageWriter{Kind: db.AssistantPageByAgent, Machine: "server", Session: "main-1"}, At: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		return updated
	}
	request := wire.UIRequest{Context: &wire.UIContext{UIVersion: 10, Platform: "web"}}

	// 293 root + six existing footer components + Overview = exactly 300: the control remains.
	plain := overviewPage(t, f.c, boundaryPage(293).ID, request).View
	if overviewItem(plain, "persona.broken").Type != "" || overviewItem(plain, "persona.overview").Control == nil ||
		len(plain.Sections) != 2 || len(plain.Sections[0].Items) != 293 || countPageComponents(plain.Sections) != wire.ItemsMost {
		t.Fatalf("no-overflow footer behavior changed: %+v", plain)
	}

	// 294 root + six existing footer components was exactly 300 before D3a. Only Overview is withheld.
	boundary := overviewPage(t, f.c, boundaryPage(294).ID, request).View
	if overviewItem(boundary, "persona.broken").Type != "" || overviewItem(boundary, "persona.overview").Type != "" ||
		len(boundary.Sections) != 2 || len(boundary.Sections[0].Items) != 294 || len(boundary.Sections[1].Items) != 6 || countPageComponents(boundary.Sections) != wire.ItemsMost {
		t.Fatalf("Overview row overflowed the prior valid 300-component page: %+v", boundary)
	}
	for _, key := range []string{"persona.updated", "persona.pause", "persona.history", "persona.pin", "persona.rename", "persona.remove"} {
		if overviewItem(boundary, key).Type == "" {
			t.Fatalf("existing footer control %s was degraded: %+v", key, boundary.Sections[1])
		}
	}

	// 295 was already 301 before D3a. The direct drawing proves only the new row is withheld; it does not hide the
	// pre-existing overflow or remove any prior content/control.
	p := boundaryPage(295)
	direct := drawPageWith(p, "", nil, pageDrawExtra{platform: "web"}, i18n.En, time.UTC, time.Now(), "")
	if overviewItem(&direct, "persona.overview").Type != "" || len(direct.Sections[0].Items) != 295 || countPageComponents(direct.Sections) != 301 {
		t.Fatalf("295-root drawing did not isolate the new optional row: %+v", direct)
	}
	broken := overviewPage(t, f.c, p.ID, request).View
	if overviewItem(broken, "persona.broken").Type != wire.ComponentEmpty {
		t.Fatalf("already-overfloor page should retain its pre-existing fallback: %+v", broken)
	}
}

func TestOverviewTapAnswerKeepsOwnerControl(t *testing.T) {
	f := newOverviewFixture(t)
	p := keptOverviewPage(t, f.db, "Morning run", "main", overviewRunView)
	r := &pageRequest{s: f.c, st: f.st, l: i18n.En, version: 10, platform: "web", now: time.Now(), loc: time.UTC}
	res, err := r.tapAnswer(context.Background(), p, "", &db.AssistantPageActionRow{Status: db.AssistantPageTapPending, At: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if overviewItem(res.View, "persona.overview").Control == nil || overviewItem(res.View, "persona.status").Text != "Received" {
		t.Fatalf("tap answer lost the owner control or receipt: %+v", res.View)
	}
}

func TestDeleteConversationPagesAfterEmptySnapshot(t *testing.T) {
	f := newOverviewFixture(t)
	ctx := context.Background()
	if snapshot := f.c.ConversationKeptPages(ctx, "server", "conv-1"); len(snapshot) != 0 {
		t.Fatalf("initial snapshot should be empty: %v", snapshot)
	}
	p := keptOverviewPage(t, f.db, "Concurrent keep", "conv-1", overviewRunView)
	gid := OverviewCardID(p.ID)
	overviewPage(t, f.c, p.ID, wire.UIRequest{Action: "persona.overview", Values: map[string]string{"overview": "true"},
		Context: &wire.UIContext{UIVersion: 10, Platform: "web"}})
	awaitOverview(t, f, gid, 1)
	removed, err := f.c.DeleteConversationPages(ctx, f.db, "server", "conv-1", json.RawMessage(`{"machine_id":"server","session_id":"conv-1"}`))
	if err != nil || len(removed) != 1 || removed[0] != p.ID {
		t.Fatalf("deletion must return the keep after the empty snapshot: %v %v", removed, err)
	}
	before := overviewInvalidations(f.h, gid)
	for _, id := range removed {
		f.c.PageConversationRemoved(ctx, id)
	}
	waitOverview(t, "concurrent keep Overview invalidation", func() bool { return overviewInvalidations(f.h, gid) > before })
	saved, err := f.db.AssistantPage(ctx, p.ID)
	if err != nil || saved.Status != db.AssistantPageRemoved || saved.RemovedBy != db.AssistantPageRemovedByConversation {
		t.Fatalf("concurrently kept page was not removed: %+v %v", saved, err)
	}
}
