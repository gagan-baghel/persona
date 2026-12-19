package hub

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalWebShellWithoutManager(t *testing.T) {
	h := newTestHub(t)
	write := func(name, body string) {
		t.Helper()
		file := filepath.Join(h.cfg.dir, name)
		requireNoError(t, os.MkdirAll(filepath.Dir(file), 0o755))
		requireNoError(t, os.WriteFile(file, []byte(body), 0o644))
	}
	const id = "shell_" + "abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyzabcdef"
	write("web/index.html", "Builtin shell")
	write("shells/"+id+"/index.html", "Local shell")
	write("shells/"+id+"/assets/main.js", "localScript()")
	write("shells/incomplete/assets/main.js", "incompleteScript()")
	handler := h.webHandler(filepath.Join(h.cfg.dir, "web"))
	get := func(path, selector string, worker bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.AddCookie(&http.Cookie{Name: webShellCookie, Value: selector})
		if worker {
			r.Header.Set("Service-Worker", "script")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/", "/reports/today"} {
		w := get(path, "local%2F"+id, false)
		if w.Code != http.StatusOK || w.Body.String() != "Local shell" || w.Header().Get(webShellHeader) != "local/"+id {
			t.Fatalf("%s: %d %q %v", path, w.Code, w.Body, w.Header())
		}
	}
	w := get("/assets/main.js", "local/"+id, false)
	if w.Code != http.StatusOK || w.Body.String() != "localScript()" || w.Header().Get("ETag") == "" {
		t.Fatalf("local asset: %d %q %v", w.Code, w.Body, w.Header())
	}
	if w := get("/sw.js", "local/"+id, true); w.Code != http.StatusNotFound || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("service worker: %d %v", w.Code, w.Header())
	}
	w = get("/reports?shell=builtin&tab=today", "local/"+id, false)
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/reports?tab=today" ||
		w.Header().Get("Clear-Site-Data") != `"cache"` || !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Fatalf("escape hatch: %d %v", w.Code, w.Header())
	}
	for _, selector := range []string{"local/", "local/missing", "local/incomplete", "local/../web", "local/%2e%2e%2fweb", "local/UPPER", "local/a/b", "local/" + strings.Repeat("a", 65)} {
		if w := get("/", selector, false); w.Code != http.StatusOK || w.Body.String() != "Builtin shell" || w.Header().Get(webShellHeader) != "" {
			t.Errorf("%s: %d %q %v", selector, w.Code, w.Body, w.Header())
		}
	}
	t.Run("disk containment", func(t *testing.T) {
		if err := os.Symlink("../web", filepath.Join(h.cfg.dir, "shells", "escape")); err != nil {
			t.Skipf("cannot create symlinks: %v", err)
		}
		if w := get("/", "local/escape", false); w.Header().Get(webShellHeader) != "" {
			t.Fatal("selected a shell outside the shells directory")
		}
		write("outside.js", "outside the shell")
		requireNoError(t, os.Symlink("../../../outside.js", filepath.Join(h.cfg.dir, "shells", id, "assets", "escape.js")))
		if w := get("/assets/escape.js", "local/"+id, false); w.Code != http.StatusNotFound {
			t.Fatalf("asset outside shell root: %d %q", w.Code, w.Body)
		}
	})
}
