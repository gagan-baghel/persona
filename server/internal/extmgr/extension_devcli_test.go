package extmgr

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

// devAttachCapture records the one attach request devHang sends to the hub.
type devAttachCapture struct {
	mu   sync.Mutex
	body map[string]json.RawMessage
	raw  []byte
}

func (c *devAttachCapture) record(r *http.Request) {
	data, _ := io.ReadAll(r.Body)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.raw = data
	c.body = map[string]json.RawMessage{}
	_ = json.Unmarshal(data, &c.body)
}

func (c *devAttachCapture) config() (json.RawMessage, []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.body["config"], c.raw
}

func (c *devAttachCapture) secrets() json.RawMessage {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.body["secrets"]
}

// TestDevHangConfigObject pins the CLI side of #23175: a directory without extension.dev.json has no dev settings,
// so the attach body must carry "config": {} (an empty object). A nil json.RawMessage used to encode as JSON null,
// which the hub's strict config-object validation rejects with 400. A present extension.dev.json is forwarded as is:
// the subtest asserts both its config object and its secrets object reach the attach request unchanged.
func TestDevHangConfigObject(t *testing.T) {
	t.Run("missing dev config sends an empty object", func(t *testing.T) {
		dir := t.TempDir()
		capture := &devAttachCapture{}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/api/v1/extensions/-/dev" {
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			}
			if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
				t.Errorf("Authorization header = %q, want Bearer test-token", got)
			}
			capture.record(r)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		}))
		defer srv.Close()

		c := &extensionClient{cfg: &Config{Listen: srv.Listener.Addr().String(), Token: "test-token"}, lang: i18n.En}
		var out strings.Builder
		if err := c.devHang(context.Background(), &devProject{dir: dir}, &out); err != nil {
			t.Fatalf("devHang with no extension.dev.json: %v", err)
		}
		cfg, raw := capture.config()
		if cfg == nil {
			t.Fatalf("attach body has no config field: %s", raw)
		}
		if string(cfg) != "{}" {
			t.Fatalf("config = %s, want {}; raw body: %s", cfg, raw)
		}
		if strings.Contains(string(raw), `"config":null`) || strings.Contains(string(raw), `"config": null`) {
			t.Fatalf("config encoded as JSON null: %s", raw)
		}
	})

	t.Run("present dev config is forwarded unchanged", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "extension.dev.json"),
			[]byte(`{"config":{"greeting":"hi"},"secrets":{"api_key":"secret"}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		capture := &devAttachCapture{}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			capture.record(r)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		}))
		defer srv.Close()

		c := &extensionClient{cfg: &Config{Listen: srv.Listener.Addr().String(), Token: "test-token"}, lang: i18n.En}
		if err := c.devHang(context.Background(), &devProject{dir: dir}, &strings.Builder{}); err != nil {
			t.Fatalf("devHang with extension.dev.json: %v", err)
		}
		cfg, raw := capture.config()
		if string(cfg) != `{"greeting":"hi"}` {
			t.Fatalf("config = %s, want the dev file's object; raw body: %s", cfg, raw)
		}
		// The secrets map must be forwarded as the object from extension.dev.json, not dropped or encoded as null.
		if sec := capture.secrets(); string(sec) != `{"api_key":"secret"}` {
			t.Fatalf("secrets = %s, want {\"api_key\":\"secret\"}; raw body: %s", sec, raw)
		}
	})
}
