package extmgr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const notificationCategoriesPath = "/api/v1/extensions/-/notification-categories"

// notificationCategoriesPackage writes a declarative package with notify scope and the two alert categories the
// slice's fixture uses: a P2 "reminders" category and a default-P1 "digest" category, plus a Japanese l10n file
// translating the reminders title and the extension name.
func notificationCategoriesPackage(t *testing.T, id, name string, cats string) string {
	t.Helper()
	dir := t.TempDir()
	manifest := `{"manifest_version": 1, "id": "` + id + `", "name": "` + name + `", "version": "1.0.0",
		"permissions": {"hub": ["notify"]},
		"contributes": {"notification_categories": [` + cats + `]}}`
	if err := os.WriteFile(filepath.Join(dir, extension.ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "l10n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ja := `{"name": "カテゴリデモ", "notification_categories": {"reminders": "リマインダー"}}`
	if err := os.WriteFile(filepath.Join(dir, "l10n", "ja.json"), []byte(ja), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// getNotificationCategories performs the list request with an optional Accept-Language and decodes the typed answer.
func getNotificationCategories(t *testing.T, mux http.Handler, token, lang string) (int, extwire.ExtensionAlertCategories) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, notificationCategoriesPath, nil)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer "+token)
	if lang != "" {
		req.Header.Set("Accept-Language", lang)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	var out extwire.ExtensionAlertCategories
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %d %q: %v", w.Code, w.Body.String(), err)
	}
	return w.Code, out
}

func categoryByID(t *testing.T, list []extwire.ExtensionAlertCategory, extID, catID string) extwire.ExtensionAlertCategory {
	t.Helper()
	for _, c := range list {
		if string(c.Extension) == extID && string(c.ID) == catID {
			return c
		}
	}
	t.Fatalf("category %s/%s missing in %+v", extID, catID, list)
	return extwire.ExtensionAlertCategory{}
}

// The list answers every enabled extension's categories in manifest order, localized for the request language; the
// contribution switch and the read-only flag are reflected; the report carries the same rows; a disabled extension
// is absent from both; a hub.json extension is can_disable false and its switch is refused.
func TestNotificationCategoriesListAndReport(t *testing.T) {
	h, _ := extensionTestHub(t)
	mux := h.routes()
	master := h.cfg.Token

	dir := notificationCategoriesPackage(t, "cat-demo", "Cat Demo",
		`{"id": "reminders", "title": "Reminders", "priority": "P2"},
		 {"id": "digest", "title": "Morning digest"}`)
	installForTest(t, h, dir)

	// Japanese request: the translated category title and extension name come from l10n/ja.json; the untranslated
	// digest keeps its manifest title and defaults to P1. Manifest order is kept within the extension.
	code, got := getNotificationCategories(t, mux, master, "ja")
	if code != http.StatusOK {
		t.Fatalf("GET ja: %d", code)
	}
	if len(got.Categories) != 2 {
		t.Fatalf("want 2 categories, got %+v", got.Categories)
	}
	if got.Categories[0].ID != "reminders" || got.Categories[1].ID != "digest" {
		t.Fatalf("manifest order not kept: %+v", got.Categories)
	}
	reminders := categoryByID(t, got.Categories, "cat-demo", "reminders")
	if reminders.ExtensionName != "カテゴリデモ" {
		t.Errorf("localized extension name = %q", reminders.ExtensionName)
	}
	if reminders.Title != "リマインダー" {
		t.Errorf("ja title = %q, want リマインダー", reminders.Title)
	}
	if reminders.Priority != extwire.ExtensionAlertPriorityP2 || !reminders.Enabled || !reminders.CanDisable {
		t.Errorf("reminders row wrong: %+v", reminders)
	}
	digest := categoryByID(t, got.Categories, "cat-demo", "digest")
	if digest.Title != "Morning digest" || digest.Priority != extwire.ExtensionAlertPriorityP1 || !digest.Enabled {
		t.Errorf("digest row wrong: %+v", digest)
	}

	// An English request uses the manifest's own text (the package ships no en.json).
	if code, en := getNotificationCategories(t, mux, master, "en"); code != http.StatusOK ||
		categoryByID(t, en.Categories, "cat-demo", "reminders").Title != "Reminders" {
		t.Fatalf("en answer: %d %+v", code, en)
	}

	// Switching the P2 category off through the existing contribution PUT flips the row's enabled flag.
	if code, out := call(t, mux, http.MethodPut,
		"/api/v1/extensions/cat-demo/-/contributions/notification_categories/reminders", master, `{"enabled": false}`); code != http.StatusOK {
		t.Fatalf("switch category off: %d %v", code, out)
	}
	code, got = getNotificationCategories(t, mux, master, "ja")
	if code != http.StatusOK {
		t.Fatalf("GET after switch: %d", code)
	}
	if reminders := categoryByID(t, got.Categories, "cat-demo", "reminders"); reminders.Enabled {
		t.Errorf("switched-off category still enabled: %+v", reminders)
	}
	if digest := categoryByID(t, got.Categories, "cat-demo", "digest"); !digest.Enabled {
		t.Errorf("the other category must stay enabled: %+v", digest)
	}

	// h.report carries the declaration flag and the same switch values (in the default language).
	rep := h.report()
	if !rep.NotifyCategoriesDeclared {
		t.Fatal("report must set notify_categories_declared")
	}
	if len(rep.NotifyCategories) != 2 {
		t.Fatalf("report categories = %+v", rep.NotifyCategories)
	}
	repReminders := categoryByID(t, rep.NotifyCategories, "cat-demo", "reminders")
	if repReminders.Enabled != false || repReminders.Priority != extwire.ExtensionAlertPriorityP2 {
		t.Errorf("report reminders mismatch: %+v", repReminders)
	}
	if repDigest := categoryByID(t, rep.NotifyCategories, "cat-demo", "digest"); !repDigest.Enabled ||
		repDigest.Priority != extwire.ExtensionAlertPriorityP1 {
		t.Errorf("report digest mismatch: %+v", repDigest)
	}
	// The change also re-sent the report to the fake hub with the switched state.
	latest := latestCategoryReport(t, h)
	if latest.NotifyCategoriesDeclared != true ||
		categoryByID(t, latest.NotifyCategories, "cat-demo", "reminders").Enabled {
		t.Fatalf("latest sent report does not carry the mute: %+v", latest.NotifyCategories)
	}

	// A second extension with one category, then disabled as a whole: absent from the list and the report.
	offDir := notificationCategoriesPackage(t, "cat-off", "Cat Off",
		`{"id": "off-cat", "title": "Off Cat", "priority": "P0"}`)
	installForTest(t, h, offDir)
	if code, out := call(t, mux, http.MethodPut, "/api/v1/extensions/cat-off/-/enabled", master, `{"enabled": false}`); code != http.StatusOK {
		t.Fatalf("disable cat-off: %d %v", code, out)
	}
	if code, got = getNotificationCategories(t, mux, master, "ja"); code != http.StatusOK {
		t.Fatalf("GET with disabled extension: %d", code)
	}
	if len(got.Categories) != 2 {
		t.Fatalf("disabled extension's categories must be absent: %+v", got.Categories)
	}
	for _, c := range got.Categories {
		if string(c.Extension) == "cat-off" {
			t.Fatalf("disabled extension listed: %+v", c)
		}
	}
	rep = h.report()
	if len(rep.NotifyCategories) != 2 {
		t.Fatalf("report must omit the disabled extension: %+v", rep.NotifyCategories)
	}

	// A hub.json (read-only) extension declares a category: it is listed with can_disable false and the contribution
	// switch is refused by the existing read-only check.
	lockedManifest, err := extension.Parse([]byte(`{"manifest_version": 1, "id": "cat-locked", "name": "Locked Kinds", "version": "0.0.0",
		"permissions": {"hub": ["notify"]},
		"contributes": {"notification_categories": [{"id": "critical", "title": "Critical alerts", "priority": "P0"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := h.extensions.reg.AddHubJSON(lockedManifest, nil, true); err != nil {
		t.Fatal(err)
	}
	if code, got = getNotificationCategories(t, mux, master, "en"); code != http.StatusOK {
		t.Fatalf("GET with read-only extension: %d", code)
	}
	locked := categoryByID(t, got.Categories, "cat-locked", "critical")
	if locked.CanDisable || !locked.Enabled || locked.Priority != extwire.ExtensionAlertPriorityP0 {
		t.Errorf("read-only category row wrong: %+v", locked)
	}
	if code, out := call(t, mux, http.MethodPut,
		"/api/v1/extensions/cat-locked/-/contributions/notification_categories/critical", master, `{"enabled": false}`); code != http.StatusConflict {
		t.Fatalf("read-only contribution switch: want 409, got %d %v", code, out)
	}
}

// With no extensions the route answers a non-nil empty list (the wire shape always has "categories": []).
func TestNotificationCategoriesEmpty(t *testing.T) {
	h, _ := extensionTestHub(t)
	mux := h.routes()
	code, out := getNotificationCategories(t, mux, h.cfg.Token, "")
	if code != http.StatusOK {
		t.Fatalf("empty GET: %d", code)
	}
	if out.Categories == nil || len(out.Categories) != 0 {
		t.Fatalf("want non-nil empty categories, got %#v", out.Categories)
	}
	if rep := h.report(); rep.NotifyCategoriesDeclared != true || len(rep.NotifyCategories) != 0 {
		t.Fatalf("empty report wrong: declared=%v cats=%+v", rep.NotifyCategoriesDeclared, rep.NotifyCategories)
	}
}

// The route is full-credentials only (scope "-"): an extension token, even one granted notify or every scope, gets
// 403; the master token gets 200.
func TestNotificationCategoriesExtensionTokenForbidden(t *testing.T) {
	h, _ := extensionTestHub(t)
	mux := h.routes()
	notifyTok := h.extTokens.issue("cat-demo", "Cat Demo", []string{extension.ScopeNotify})
	if code, _ := call(t, mux, http.MethodGet, notificationCategoriesPath, notifyTok, ""); code != http.StatusForbidden {
		t.Fatalf("notify-scoped extension token: want 403, got %d", code)
	}
	allTok := h.extTokens.issueAll("cat-demo", "Cat Demo")
	if code, _ := call(t, mux, http.MethodGet, notificationCategoriesPath, allTok, ""); code != http.StatusForbidden {
		t.Fatalf("all-scopes extension token: want 403, got %d", code)
	}
	if code, _ := call(t, mux, http.MethodGet, notificationCategoriesPath, h.cfg.Token, ""); code != http.StatusOK {
		t.Fatalf("master token: want 200, got %d", code)
	}
}

// Sorting is by localized extension name then extension id; manifest order survives within one extension.
func TestNotificationCategoriesSortedByName(t *testing.T) {
	h, _ := extensionTestHub(t)
	add := func(id, name string, cats ...string) {
		t.Helper()
		doc := `{"manifest_version": 1, "id": "` + id + `", "name": "` + name + `", "version": "1.0.0",
			"permissions": {"hub": ["notify"]},
			"contributes": {"notification_categories": [` + joinCats(cats) + `]}}`
		m, err := extension.Parse([]byte(doc))
		if err != nil {
			t.Fatal(err)
		}
		if err := h.extensions.reg.AddHubJSON(m, nil, true); err != nil {
			t.Fatal(err)
		}
	}
	add("zeta", "Zeta Kinds", `{"id": "z-one", "title": "Z One"}`, `{"id": "z-two", "title": "Z Two"}`)
	add("alpha", "Alpha Kinds", `{"id": "a-one", "title": "A One"}`)
	add("same-a", "Same Name", `{"id": "s-a", "title": "Same A"}`)
	add("same-b", "Same Name", `{"id": "s-b", "title": "Same B"}`)

	got := h.alertCategories(context.Background(), i18n.En)
	want := [][2]string{
		{"alpha", "a-one"},
		{"same-a", "s-a"}, // same display name: extension id breaks the tie
		{"same-b", "s-b"},
		{"zeta", "z-one"}, // manifest order within zeta
		{"zeta", "z-two"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d rows: %+v", len(got), got)
	}
	for i, w := range want {
		if string(got[i].Extension) != w[0] || string(got[i].ID) != w[1] {
			t.Errorf("row %d = %s/%s, want %s/%s (full: %+v)", i, got[i].Extension, got[i].ID, w[0], w[1], got)
		}
	}
}

func joinCats(cats []string) string {
	out := ""
	for i, c := range cats {
		if i > 0 {
			out += ", "
		}
		out += c
	}
	return out
}

// latestCategoryReport returns the newest fake-hub report that carries the category declaration.
func latestCategoryReport(t *testing.T, h *Manager) extwire.Report {
	t.Helper()
	hub := hubOf(h)
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for i := len(hub.reports) - 1; i >= 0; i-- {
		if hub.reports[i].NotifyCategoriesDeclared {
			return hub.reports[i]
		}
	}
	t.Fatal("no extensions.report with notify_categories_declared was sent")
	return extwire.Report{}
}
