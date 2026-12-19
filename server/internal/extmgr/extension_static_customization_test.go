package extmgr

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extwire"
)

func TestWebSurfacePackAndLiveDiscovery(t *testing.T) {
	dir := declarativePackage(t, `{"manifest_version":1,"id":"report","name":"Report","version":"1.0.0","contributes":{
		"web_surfaces":[{"id":"summary","name":"Summary","dir":"report/dist"}]}}`)
	dist := filepath.Join(dir, "report", "dist")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		t.Fatal(err)
	}
	const page = "<main>Summary</main>"
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(t.TempDir(), "out")
	var stdout, stderr strings.Builder
	if err := packExtension(t.Context(), dir, map[string]string{"out": outDir}, &stdout, &stderr); err != nil {
		t.Fatalf("pack: %v (%s)", err, stderr.String())
	}

	m, _ := extensionTestHub(t) // Static discovery works with no Assistant connection.
	mux := m.routes()
	archive := filepath.Join(outDir, "report-1.0.0.tar.gz")
	status, pv := call(t, mux, http.MethodPost, "/api/v1/extensions/-/preview", m.cfg.Token,
		fmt.Sprintf(`{"source":%q}`, "file:"+archive))
	if status != http.StatusOK {
		t.Fatalf("preview: HTTP %d %v", status, pv)
	}
	status, out := call(t, mux, http.MethodPost, "/api/v1/extensions/-/install", m.cfg.Token,
		fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, pv["preview_id"], pv["permissions_digest"]))
	if status != http.StatusOK {
		t.Fatalf("install: HTTP %d %v", status, out)
	}

	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("Authorization", "Bearer "+m.cfg.Token)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	const listPath = "/api/v1/extensions/-/web-surfaces"
	w := get(listPath)
	var list extwire.WebSurfacesResponse
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.WebSurfaces) != 1 ||
		list.WebSurfaces[0].ID != "summary" {
		t.Fatalf("discovery: HTTP %d %s", w.Code, w.Body.String())
	}

	const payloadPath = "/api/v1/extensions/report/-/web-surfaces/summary"
	w = get(payloadPath)
	var payload extwire.WebSurfacePayload
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &payload) != nil || payload.HTML != page {
		t.Fatalf("payload: HTTP %d %s", w.Code, w.Body.String())
	}

	status, out = call(t, mux, http.MethodPut, "/api/v1/extensions/report/-/contributions/web_surfaces/summary", m.cfg.Token, `{"enabled":false}`)
	if status != http.StatusOK || get(payloadPath).Code != http.StatusNotFound {
		t.Fatalf("disabled contribution must lose payload access: HTTP %d %v", status, out)
	}
	status, out = call(t, mux, http.MethodPut, "/api/v1/extensions/report/-/contributions/web_surfaces/summary", m.cfg.Token, `{"enabled":true}`)
	if status != http.StatusOK || get(payloadPath).Code != http.StatusOK {
		t.Fatalf("reenabled contribution should return: HTTP %d %v", status, out)
	}

	installed := m.extensions.reg.Snapshot("report")
	index := filepath.Join(installed.Dir, "report", "dist", "index.html")
	if err := os.Rename(index, index+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(index+".saved", index); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	w = get(listPath)
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &list) != nil || list.WebSurfaces == nil || len(list.WebSurfaces) != 0 {
		t.Fatalf("a changed package must disappear from discovery: HTTP %d %s", w.Code, w.Body.String())
	}
	if w := get(payloadPath); w.Code != http.StatusNotFound {
		t.Fatalf("a changed package must lose payload access: HTTP %d %s", w.Code, w.Body.String())
	}
}
