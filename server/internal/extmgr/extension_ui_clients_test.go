package extmgr

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
)

func relayedExtensionUIRequest(t *testing.T, h *Manager, method, path, client, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set(extwire.HeaderClient, client)
	r.Header.Set(extwire.HeaderUIPlatform, extwire.UIPlatform(client))
	r.Header.Set(extwire.HeaderRole, roleFull)
	r.Header.Set("Accept-Language", "en")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestExtensionUIWebBundleCapabilities(t *testing.T) {
	manager, _ := extensionTestHub(t)
	dir := uiPackage(t)
	const content = "<main>Report</main>"
	writePackageFile(t, dir, "web/static/report/index.html", content)
	writePackageFile(t, dir, extension.ManifestFile, fmt.Sprintf(`{
		"manifest_version":1,"id":"example-ui","name":"Example UI","version":"1.0.0",
		"engines":{"plugin_protocol":1},"runtime":{"command":{%q:"bin/ui"}},"activation_events":["on_startup"],
		"contributes":{"ui":[{"id":"report","title":"Report","placement":"nav_page","fallback_ui":"list",
		"web_bundle":{"tier":"static","entry":"index.html","files":[{"path":"index.html","bytes":%d,"sha256":"%x"}]}},
		{"id":"list","title":"List","placement":"extension_page"}]}}`, runtime.GOOS+"-"+runtime.GOARCH, len(content), sha256.Sum256([]byte(content))))
	installForTest(t, manager, dir)
	waitLong(t, "UI runtime", func() bool {
		return manager.extensions.get("example-ui").hasUI()
	})
	for _, test := range []struct {
		client, caps string
		custom       bool
	}{
		{"web", "", true}, {"ios", "", false}, {"desktop", "none", false}, {"web", "future_only", false},
		{"ios", "web_bundle", true}, {"macos", "web_bundle", true}, {"android", "future, web_bundle", true},
	} {
		for _, path := range []string{"/api/v1/extensions/-/ui", "/api/v1/extensions/example-ui/-/"} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set(extwire.HeaderClient, test.client+"/1")
			req.Header.Set(extwire.HeaderUIPlatform, extwire.UIPlatform(test.client))
			req.Header.Set(extwire.HeaderRole, roleFull)
			if test.caps != "" {
				req.Header.Set(extwire.HeaderUICapabilities, test.caps)
			}
			reply := httptest.NewRecorder()
			manager.ServeHTTP(reply, req)
			var result struct{ UI []UIPlace }
			if reply.Code != http.StatusOK || json.Unmarshal(reply.Body.Bytes(), &result) != nil || !slices.ContainsFunc(result.UI, func(place UIPlace) bool {
				return place.ID == "report" && (place.WebBundle != nil) == test.custom
			}) {
				t.Errorf("%s %s %q: expected custom=%v, got %d %s", path, test.client, test.caps, test.custom, reply.Code, reply.Body)
			}
		}
	}
}

func TestExtensionUIPlatformNegotiation(t *testing.T) {
	h, _ := extensionTestHub(t)
	dir := uiPackage(t)
	editManifest(t, dir, func(m map[string]any) {
		m["clients"] = []string{"web", "ios", "android"}
		m["contributes"] = map[string]any{"ui": json.RawMessage(`[
			{"id":"nav","title":"Primary","placement":"nav_page","clients":["web"],"fallback_ui":"alternate"},
			{"id":"alternate","title":"Android page","placement":"extension_page","clients":["android"],"fallback_ui":"list"},
			{"id":"list","title":"Notes","placement":"plugin_page","clients":["ios"]},
			{"id":"home","title":"Home","placement":"extension_page"},
			{"id":"badpush","title":"Web page","placement":"nav_page","clients":["web"]},
			{"id":"card","title":"Summary","placement":"overview_card","clients":["web"],"opens":"nav"},
			{"id":"widget","title":"Widget","placement":"widget","clients":["ios"],"families":["small"]}
		]`)}
	})
	installForTest(t, h, dir)
	waitLong(t, "extension process to be ready", func() bool {
		hp := h.extensions.get("example-ui")
		return hp != nil && hp.proc != nil && hp.proc.Ready()
	})
	const discovery = "/api/v1/extensions/-/ui"
	request := func(t *testing.T, method, path, client, body string) *httptest.ResponseRecorder {
		return relayedExtensionUIRequest(t, h, method, path, client, body)
	}
	for _, tc := range []struct {
		name, path, client string
		ids                []string
	}{
		{"legacy list", discovery, "", []string{"nav", "alternate", "list", "home", "badpush", "card"}},
		{"desktop header", discovery, "desktop/1", []string{"nav", "home", "badpush", "card"}},
		{"iOS chain", discovery, "ios-app/1", []string{"nav", "alternate", "list", "home"}},
		{"platform override", discovery + "?platform=android", "web/1", []string{"nav", "alternate", "home"}},
		{"native Mac", discovery, "macos-app/1", nil},
		{"nav slot", discovery + "?placement=nav_page&platform=ios", "", []string{"nav"}},
		{"legacy path", "/api/v1/plugins/-/ui?placement=nav_page&platform=desktop", "", []string{"nav", "badpush"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := request(t, http.MethodGet, tc.path, tc.client, "")
			var data struct{ UI []UIPlace }
			if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil || w.Code != http.StatusOK {
				t.Fatalf("list: %d %s (%v)", w.Code, w.Body, err)
			}
			var ids []string
			for _, u := range data.UI {
				ids = append(ids, u.ID)
			}
			if !slices.Equal(ids, tc.ids) {
				t.Fatalf("IDs = %v, want %v", ids, tc.ids)
			}
		})
	}

	olderHub := httptest.NewRequest(http.MethodGet, discovery, nil)
	olderHub.Header.Set(extwire.HeaderRole, roleFull)
	olderHub.Header.Set(extwire.HeaderClient, "ios-app/1")
	olderHub.Header.Set("Accept-Language", "en")
	old, legacy := httptest.NewRecorder(), request(t, http.MethodGet, discovery, "", "")
	h.ServeHTTP(old, olderHub)
	if old.Code != http.StatusOK || !bytes.Equal(old.Body.Bytes(), legacy.Body.Bytes()) {
		t.Fatalf("an older hub could cache a filtered list for other clients: %d %s", old.Code, old.Body)
	}

	const path = "/api/v1/extensions/example-ui/-/ui/"
	for _, tc := range []struct {
		name, path, client, body, want string
		status                         int
	}{
		{"legacy direct link", path + "nav", "", `{"context":{"ui_version":2}}`, " v2", http.StatusOK},
		{"legacy desktop body", path + "nav", "", `{"context":{"platform":"desktop","ui_version":2}}`, " web v2", http.StatusOK},
		{"iOS fallback chain", path + "nav", "ios-app/1", `{"state":"example","context":{"ui_version":3}}`, ` example"`, http.StatusOK},
		{"Android fallback action", path + "nav?platform=android", "web/1", `{"action":"where","state":"next","context":{"platform":"desktop"}}`, "alternate/android next", http.StatusOK},
		{"native Mac direct link", path + "nav", "macos-app/1", `{}`, `"code":"unsupported_client"`, http.StatusNotFound},
		{"missing fallback", path + "badpush", "ios-app/1", `{}`, `"code":"unsupported_client"`, http.StatusNotFound},
		{"widget mismatch", "/api/v1/extensions/example-ui/-/widget/widget", "web/1", `{"context":{"size":"small"}}`, `"code":"unsupported_client"`, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := request(t, http.MethodPost, tc.path, tc.client, tc.body)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) {
				t.Fatalf("open: %d %s, want %d %q", w.Code, w.Body, tc.status, tc.want)
			}
		})
	}

	detail := request(t, http.MethodGet, "/api/v1/extensions/example-ui/-/", "macos-app/1", "")
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), `"clients":["web","ios","android"]`) ||
		strings.Contains(detail.Body.String(), `"ui":[{"extension"`) {
		t.Fatalf("unsupported client can still read extension details: %d %s", detail.Code, detail.Body)
	}
	for _, client := range []string{"", "ios-widget/1", "web/1"} {
		w := request(t, http.MethodGet, "/api/v1/extensions/-/widgets", client, "")
		if listed := strings.Contains(w.Body.String(), `"id":"widget"`); w.Code != http.StatusOK || listed != (client != "web/1") {
			t.Fatalf("widget list for %q: %d %s", client, w.Code, w.Body)
		}
	}

	const id = "example-ui"
	ps := h.extensions
	hp, p := ps.runtimeAt(id), ps.reg.SnapshotExact(id)
	ps.invalidate(hp, p, json.RawMessage(`{"contribution":"list"}`))
	ps.tellInvalid(hp, p)
	th := hubOf(h)
	th.mu.Lock()
	var invalidated []string
	for _, event := range th.broadcasts {
		if event["type"] == "extension_ui" && event["extension"] == id && event["invalidate"] == true {
			invalidated = append(invalidated, event["id"].(string))
		}
	}
	th.mu.Unlock()
	if !slices.Equal(invalidated, []string{"alternate", "list", "nav"}) {
		t.Fatalf("fallback views were not invalidated: %v", invalidated)
	}
	if err := ps.reg.SetContribution(t.Context(), id, "ui", "alternate", false, "test"); err != nil {
		t.Fatal(err)
	}
	w := request(t, http.MethodGet, discovery+"?placement=nav_page", "ios-app/1", "")
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), `"id":"nav"`) {
		t.Fatalf("disabled page still served as fallback: %d %s", w.Code, w.Body)
	}
}

func TestExtensionUIOmittedClientsKeepsLegacyProjection(t *testing.T) {
	h, _ := extensionTestHub(t)
	installForTest(t, h, uiPackage(t))
	waitLong(t, "extension process to be ready", func() bool {
		hp := h.extensions.get("example-ui")
		return hp != nil && hp.proc != nil && hp.proc.Ready()
	})
	const list = "/api/v1/extensions/-/ui"
	baseline := relayedExtensionUIRequest(t, h, http.MethodGet, list, "", "")
	for _, platform := range []string{"web", "desktop", "ios", "mac", "android"} {
		w := relayedExtensionUIRequest(t, h, http.MethodGet, list+"?platform="+platform, "", "")
		if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), baseline.Body.Bytes()) {
			t.Fatalf("legacy discovery changed on %s: %d %s", platform, w.Code, w.Body)
		}
	}
	const render = "/api/v1/extensions/example-ui/-/ui/nav"
	original := relayedExtensionUIRequest(t, h, http.MethodPost, render, "", `{"context":{"ui_version":2}}`)
	desktop := relayedExtensionUIRequest(t, h, http.MethodPost, render, "web/1", `{"context":{"platform":"desktop","ui_version":2}}`)
	if original.Code != http.StatusOK || desktop.Code != http.StatusOK || !bytes.Equal(desktop.Body.Bytes(), original.Body.Bytes()) {
		t.Fatalf("legacy desktop rendering changed: %d %s vs %d %s", desktop.Code, desktop.Body, original.Code, original.Body)
	}
}
