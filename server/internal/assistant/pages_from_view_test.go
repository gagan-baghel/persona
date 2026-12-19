//go:build !assistant_shard || assistant_cards_views

package assistant

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/views"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// showDashboardSource returns exactly the reference the authoring tool receives.
func showDashboardSource(t *testing.T, s *Service, session string, view json.RawMessage) map[string]any {
	t.Helper()
	out, err := runPageTool(s, session, "view_show", map[string]any{"view": view})
	if err != nil {
		t.Fatal(err)
	}
	var ref map[string]any
	if err := json.Unmarshal([]byte(out), &ref); err != nil || ref["id"] == nil || ref["version"] != float64(1) {
		t.Fatalf("view_show: %s, %v", out, err)
	}
	return ref
}

func TestPageFromViewSnapshotAndKeep(t *testing.T) {
	s, _, database := pagesToolService(t)
	const session = "conv-1"
	sourceView := json.RawMessage(strings.Replace(runPageView, `,"confirm":"Skip today?"`, "", 1))
	ref := showDashboardSource(t, s, session, sourceView)
	source := ref["id"].(string)
	// The card already has a real answer. Only its layout and actions become part of the page.
	if code, out := postCardAction(t, s, session, source, "skip"); code != http.StatusOK {
		t.Fatalf("answer original card: %d %v", code, out)
	}
	waitCardAction(t, database, session, source)
	out := mustCallPage(t, s, session, map[string]any{"action": "create", "title": "Run log", "from_view": ref})
	if out["status"] != "draft" {
		t.Fatalf("copied page bypassed Keep: %+v", out)
	}
	id := out["id"].(string)
	draft, err := database.AssistantPage(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if draft.OfferView == "" || draft.OfferView == source || draft.CreatedSession != session || draft.Status != db.AssistantPageDraft {
		t.Fatalf("new dashboard preview: %+v", draft)
	}
	offer, err := database.AssistantView(t.Context(), session, draft.OfferView)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := wire.ParseAssistantView(offer.View)
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, action := range wire.Actions(preview) {
		actions = append(actions, action.ID)
	}
	if !slices.Equal(actions, []string{views.PageOfferKeep, views.PageOfferKeepPin, views.PageOfferNotNow}) || pageItem(preview, "streak").Value != "12 days" {
		t.Fatalf("read-only preview and owner's choices: %s", offer.View)
	}
	if _, err := runPageTool(s, session, "view_update", map[string]any{"id": source, "version": ref["version"], "view": json.RawMessage(`{"fallback":"New result","sections":[]}`)}); err != nil {
		t.Fatalf("edit the source independently: %v", err)
	}
	if code, out := postCardAction(t, s, session, draft.OfferView, views.PageOfferKeep); code != http.StatusOK {
		t.Fatalf("keep: %d %v", code, out)
	}
	got := mustCallPage(t, s, session, map[string]any{"action": "get", "id": id})
	var want map[string]any
	if err := json.Unmarshal(sourceView, &want); err != nil {
		t.Fatal(err)
	}
	if got["status"] != db.AssistantPageActive || !reflect.DeepEqual(got["view"], want) {
		t.Fatalf("kept snapshot changed: %+v", got)
	}
	if taps, ok := got["recent_actions"].([]any); !ok || len(taps) != 0 {
		t.Fatalf("source replies copied into dashboard: %v", got["recent_actions"])
	}
}

func TestPageFromViewRefusalsWriteNoDraft(t *testing.T) {
	s, hub, database := pagesToolService(t)
	const session = "conv-1"
	hub.Hub.(*fakeHub).setSessions("second", proto.Session{SessionID: session, Assistant: true})
	ref := showDashboardSource(t, s, session, runView())
	old := map[string]any{"id": ref["id"], "version": ref["version"]}
	if _, err := runPageTool(s, session, "view_update", map[string]any{"id": ref["id"], "version": ref["version"], "view": runView()}); err != nil {
		t.Fatal(err)
	}
	ref["version"] = 2
	// Both cards are valid in the live conversation. Dashboards have a stricter component and action vocabulary.
	image := showDashboardSource(t, s, session, json.RawMessage(`{"fallback":"Map","sections":[{"items":[{"type":"image","src":{"url":"https://example.com/map.png"},"alt":"Map"}]}]}`))
	link := showDashboardSource(t, s, session, json.RawMessage(`{"fallback":"Notes","sections":[{"items":[{"type":"button","key":"visit","title":"Notes","action":{"id":"visit","open":"persona://kb/notes"}}]}]}`))
	for _, test := range []struct {
		name, machine, conversation string
		ref                         map[string]any
		explicit                    bool
		why                         string
	}{
		{"missing card", "server", session, map[string]any{"id": "view_0000000000000000", "version": 1}, false, "not_found"},
		{"old version", "server", session, old, false, "version_conflict"},
		{"other conversation", "server", "conv-2", ref, false, "not_found"},
		{"same session on different machine", "second", session, ref, false, "not_found"},
		{"unspecified version", "server", session, map[string]any{"id": ref["id"]}, false, "version"},
		{"two sources", "server", session, ref, true, "view"},
		{"image", "server", session, image, false, "image"},
		{"unavailable action", "server", session, link, false, "open"},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := map[string]any{"action": "create", "title": "Test notes", "from_view": test.ref}
			if test.explicit {
				input["view"] = runView()
			}
			if result, err := callPage(s, test.machine, test.conversation, input); err == nil || !strings.Contains(err.Error(), test.why) {
				t.Fatalf("expected %q, got %v, %v", test.why, result, err)
			}
		})
	}
	pages, err := database.AssistantPages(t.Context(), db.AssistantPageQuery{})
	if err != nil || len(pages) != 0 {
		t.Fatalf("failed imports persisted drafts: %v, %v", pages, err)
	}
	// The current reference still works after all refusals and snapshots the revision requested.
	got := mustCallPage(t, s, session, map[string]any{"action": "create", "title": "Allowed notes", "from_view": ref})
	if got["status"] != "draft" {
		t.Fatalf("current reference: %v", got)
	}
}

func legacyWatchDraft(t *testing.T, service *Service, database *db.DB) *db.AssistantPageRow {
	t.Helper()
	out := mustCallPage(t, service, "conv-1", map[string]any{
		"action": "create", "title": "Running", "view": runView(),
		"watch": map[string]any{"question": "Miles today", "display": "number"},
	})
	id := out["id"].(string)
	legacy := strings.Replace(runPageView, "https://example.com/guide", "persona://kb/notes", 1)
	pageSQL(t, `UPDATE assistant_pages SET view = $1 WHERE id = $2`, legacy, id)
	page, err := database.AssistantPage(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func TestPageFromViewStoredOfferRedraw(t *testing.T) {
	service, _, database := pagesToolService(t)
	page := legacyWatchDraft(t, service, database)
	mustCallPage(t, service, "conv-1", map[string]any{"action": "update", "id": page.ID, "watch": nil})
	offer, err := database.AssistantView(t.Context(), "conv-1", page.OfferView)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := wire.ParseAssistantView(offer.View)
	if err != nil {
		t.Fatal(err)
	}
	if offer.Version <= 1 || strings.Contains(string(offer.View), "Miles today") || !strings.Contains(preview.Fallback, "Morning run") ||
		pageItem(preview, "streak").Value != "12 days" || pageItem(preview, "week").Type != "table" {
		t.Fatalf("watch removal lost the stored preview: %s", offer.View)
	}
	if strings.Contains(string(offer.View), "persona://kb/notes") || len(wire.Actions(preview)) != 3 {
		t.Fatalf("expected only offer choices: %s", offer.View)
	}
}

func TestPagePatchStoredNavigation(t *testing.T) {
	service, _, database := pagesToolService(t)
	page := legacyWatchDraft(t, service, database)
	const session = "conv-1"
	if code, result := postCardActionValues(t, service, session, page.OfferView, views.PageOfferKeep,
		map[string]string{views.PageOfferFieldOverview: "false"}); code != http.StatusOK {
		t.Fatal(result)
	}
	metric := map[string]any{"type": "metric", "key": "streak", "label": "Streak", "value": "13 days"}
	updated := mustCallPage(t, service, session, map[string]any{"action": "patch", "id": page.ID, "items": []any{metric}})
	reading := map[string]any{"action": "patch", "id": page.ID, "reading": map[string]any{"value": 5}}
	version := updated["version"].(float64)
	if strings.Contains(string(prompts.Tool(views.PageToolName, "en").InputSchema), `"expected_version"`) {
		reading["expected_version"] = version
		version++
	}
	if out := mustCallPage(t, service, session, reading); out["reading"] != true || out["version"] != version {
		t.Fatalf("reading on stored page: %v", out)
	}
	guide := func(target string) map[string]any {
		button := map[string]any{"type": "button", "key": "guide", "title": "Guide", "action": map[string]any{"id": "guide", "open": target}}
		return map[string]any{"action": "patch", "id": page.ID, "items": []any{button}}
	}
	if _, err := callPage(service, "server", session, guide("persona://kb/notes")); err == nil || !strings.Contains(err.Error(), "guide.open") {
		t.Fatalf("accepted resubmitted legacy link: %v", err)
	}
	row, err := database.AssistantPage(t.Context(), page.ID)
	if err != nil || float64(row.Version) != version || !strings.Contains(string(row.View), "persona://kb/notes") {
		t.Fatalf("unexpected stored version or link: %+v %v", row, err)
	}
	live := mustPage(t, service, page.ID, wire.UIRequest{}).View
	if action := pageItem(live, "guide").Action; pageItem(live, "streak").Value != "13 days" || action == nil || action.Open != "" {
		t.Fatalf("unexpected live page: %+v", live)
	}
	if result := mustPage(t, service, page.ID, wire.UIRequest{Action: "guide", State: live.State}); result.OpenURL != "" || result.Toast == "" {
		t.Fatalf("unrepaired link: %+v", result)
	}
	const safe = "https://example.com/guide"
	mustCallPage(t, service, session, guide(safe))
	if result := mustPage(t, service, page.ID, wire.UIRequest{Action: "guide"}); result.OpenURL != safe {
		t.Fatalf("repaired link: %+v", result)
	}
}

func TestPageFromViewLegacyLinkWrites(t *testing.T) {
	service, _, database := pagesToolService(t)
	const session = "conv-1"
	id, offer := createPage(t, service, database, session, "Running")
	if code, result := postCardAction(t, service, session, offer, views.PageOfferKeep); code != http.StatusOK {
		t.Fatal(result)
	}
	legacy := json.RawMessage(strings.Replace(runPageView, "https://example.com/guide", "persona://kb/notes", 1))
	for _, input := range []map[string]any{
		{"action": "create", "title": "Notes", "view": legacy},
		{"action": "update", "id": id, "view": legacy},
	} {
		if _, err := callPage(service, "server", session, input); err == nil || !strings.Contains(err.Error(), "guide.open") {
			t.Fatalf("%s should reject the legacy link: %v", input["action"], err)
		}
	}
}

func TestPageFromViewEntityNavigation(t *testing.T) {
	service, _, database := pagesToolService(t)
	const session = "conv-1"
	source := showDashboardSource(t, service, session, json.RawMessage(`{"fallback":"Current task","sections":[{"items":[{"type":"button","key":"visit","title":"Task","action":{"id":"visit","open":"persona://task/task_1"}}]}]}`))
	out := mustCallPage(t, service, session, map[string]any{"action": "create", "title": "Current task", "from_view": source})
	page, err := database.AssistantPage(t.Context(), out["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if code, result := postCardAction(t, service, session, page.OfferView, views.PageOfferKeep); code != http.StatusOK {
		t.Fatal(result)
	}
	result := mustPage(t, service, page.ID, wire.UIRequest{Action: "visit"})
	if result.OpenURL != "persona://task/task_1" || result.View != nil {
		t.Fatalf("unexpected result %+v", result)
	}
}

func TestPageFromViewRefusesWithdrawnOffer(t *testing.T) {
	s, _, database := pagesToolService(t)
	const session = "conv-1"
	id, offer := createPage(t, s, database, session, "Run log")
	mustCallPage(t, s, session, map[string]any{"action": "remove", "id": id, "reason": "Draft withdrawn."})
	card, err := database.AssistantView(t.Context(), session, offer)
	if err != nil {
		t.Fatal(err)
	}
	view, err := wire.ParseAssistantView(card.View)
	if err != nil {
		t.Fatal(err)
	}
	if len(wire.Actions(view)) != 0 {
		t.Fatal("withdrawn offer still has owner actions")
	}
	_, err = callPage(s, "server", session, map[string]any{
		"action": "create", "title": "Copy of withdrawn preview",
		"from_view": map[string]any{"id": card.ID, "version": card.Version},
	})
	if err == nil || !strings.Contains(err.Error(), "dashboard offer") {
		t.Fatalf("withdrawn host-owned preview accepted as an ordinary live card: %v", err)
	}
}
