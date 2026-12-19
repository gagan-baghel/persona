package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
)

func larkPrefixTestManifest(t *testing.T, withAliasesAndRoutes bool) json.RawMessage {
	t.Helper()
	props := map[string]any{
		"agent":        map[string]any{"type": "boolean", "title": "Agent", "default": false},
		"agent_prefix": map[string]any{"type": "string", "title": "Prefix", "default": "/agent"},
	}
	if withAliasesAndRoutes {
		props["agent_prefix_aliases"] = map[string]any{
			"type":    "array",
			"title":   "Aliases",
			"default": []string{},
			"items":   map[string]any{"type": "string"},
		}
		props["agent_prefix_routes"] = map[string]any{
			"type":    "array",
			"title":   "Routes",
			"default": []string{},
			"items":   map[string]any{"type": "string"},
		}
		props["agent_trigger_prefix"] = map[string]any{"type": "boolean", "title": "Prefix trigger", "default": true}
	}
	m := map[string]any{
		"manifest_version":  1,
		"id":                "example-lark",
		"name":              "Example Lark",
		"version":           "1.0.0",
		"engines":           map[string]any{"plugin_protocol": 1},
		"runtime":           map[string]any{"command": map[string]string{runtime.GOOS + "-" + runtime.GOARCH: "bin/lark"}, "http": true},
		"activation_events": []string{"on_startup"},
		"contributes": map[string]any{
			"api":        []map[string]any{{"id": "lark", "prefix": "lark"}},
			"connectors": []map[string]any{{"id": "lark", "name": "Lark", "capabilities": []string{"status", "inbox"}}},
			"messaging":  []map[string]any{{"id": "lark", "name": "Lark"}},
		},
		"configuration": map[string]any{"type": "object", "properties": props},
		"secrets":       []map[string]any{{"name": "token", "title": "Token", "required": true}},
	}
	raw, _ := json.Marshal(m)
	if _, err := extension.Parse(raw); err != nil {
		t.Fatalf("larkPrefixTestManifest invalid: %v", err)
	}
	return raw
}

func seedInstalledExtension(t *testing.T, h *Manager, store *extensionStore, r extension.Record) {
	t.Helper()
	pkgDir := filepath.Join(h.cfg.dir, "extensions", "installed", r.ID, r.Version)
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, extension.ManifestFile), r.Manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	store.rows[r.ID] = r
	store.mu.Unlock()
}

type failingLoadExtensionStore struct {
	*extensionStore
	err error
}

func (s *failingLoadExtensionStore) Extensions(context.Context) ([]extension.Record, error) {
	return nil, s.err
}

func TestInboxAgentPrefixesReportAndConfigViewLifecycle(t *testing.T) {
	h := newTestManager(t)
	store := newExtensionStore()
	h.store = store
	seedInstalledExtension(t, h, store, extension.Record{
		ID:       "example-lark",
		Source:   extension.SourceInstalled,
		Version:  "1.0.0",
		Manifest: larkPrefixTestManifest(t, true),
		Enabled:  true,
		Config:   json.RawMessage(`{"agent": false, "agent_prefix": "/ask"}`),
	})
	startTestExtensions(t, h)

	var mu sync.Mutex
	var reports []extwire.Report
	h.opts.Hub = &recordingHubNotify{onNotify: func(method string, params any) {
		if method != extwire.EventReport {
			return
		}
		raw, err := json.Marshal(params)
		if err != nil {
			return
		}
		var r extwire.Report
		if json.Unmarshal(raw, &r) == nil {
			mu.Lock()
			reports = append(reports, r)
			mu.Unlock()
		}
	}}
	lastReport := func() (int, extwire.Report) {
		mu.Lock()
		defer mu.Unlock()
		if len(reports) == 0 {
			return 0, extwire.Report{}
		}
		return len(reports), reports[len(reports)-1]
	}

	// Agent disabled: default /agent behavior (nil prefixes, readable).
	if r := h.report(); !r.InboxAgentPrefixesDeclared || r.InboxAgentPrefixesUnreadable || len(r.InboxAgentPrefixes) != 0 {
		t.Fatalf("disabled agent report = %+v, want declared=true empty readable", r)
	}
	if cfg, err := h.inboxConfigView(context.Background()); err != nil || cfg.AgentPrefixesUnreadable || len(cfg.AgentPrefixes) != 0 {
		t.Fatalf("disabled agent config view = %+v, want empty readable", cfg)
	}

	// Updating extension config enables custom primary, aliases and routes and notifies hub immediately.
	ctx := context.Background()
	if err := h.extensions.reg.SetConfig(ctx, "example-lark", json.RawMessage(`{
		"agent": true,
		"agent_prefix": "/ask",
		"agent_prefix_aliases": [">>"],
		"agent_prefix_routes": ["/ai=main", "/cx=target=conversation,launcher=codex"]
	}`), "test"); err != nil {
		t.Fatal(err)
	}
	want := []string{"/ask", "/ai", "/cx", ">>"}
	if r := h.report(); !r.InboxAgentPrefixesDeclared || r.InboxAgentPrefixesUnreadable || !slices.Equal(r.InboxAgentPrefixes, want) {
		t.Fatalf("active report = declared:%v unreadable:%v prefixes:%v, want %v", r.InboxAgentPrefixesDeclared, r.InboxAgentPrefixesUnreadable, r.InboxAgentPrefixes, want)
	}
	if cfg, err := h.inboxConfigView(ctx); err != nil || cfg.AgentPrefixesUnreadable || !slices.Equal(cfg.AgentPrefixes, want) {
		t.Fatalf("active config view = unreadable:%v prefixes:%v, want %v", cfg.AgentPrefixesUnreadable, cfg.AgentPrefixes, want)
	}
	if n, r := lastReport(); n == 0 || !slices.Equal(r.InboxAgentPrefixes, want) {
		t.Fatalf("SetConfig did not emit EventReport with prefixes %v: n=%d last=%+v", want, n, r)
	}

	// Turning off agent_trigger_prefix restores default /agent behavior.
	beforeOff, _ := lastReport()
	if err := h.extensions.reg.SetConfig(ctx, "example-lark", json.RawMessage(`{
		"agent": true,
		"agent_prefix": "/ask",
		"agent_trigger_prefix": false
	}`), "test"); err != nil {
		t.Fatal(err)
	}
	if n, r := lastReport(); n <= beforeOff || len(r.InboxAgentPrefixes) != 0 || r.InboxAgentPrefixesUnreadable {
		t.Fatalf("prefix trigger off report: n=%d (was %d) last=%+v", n, beforeOff, r)
	}

	// Re-enabling custom prefix, then disabling the extension reverts to default and notifies hub.
	if err := h.extensions.reg.SetConfig(ctx, "example-lark", json.RawMessage(`{"agent": true, "agent_prefix": "/ask"}`), "test"); err != nil {
		t.Fatal(err)
	}
	beforeDisable, _ := lastReport()
	if err := h.extensions.reg.SetEnabled(ctx, "example-lark", false, "test"); err != nil {
		t.Fatal(err)
	}
	if n, r := lastReport(); n <= beforeDisable || len(r.InboxAgentPrefixes) != 0 || r.InboxAgentPrefixesUnreadable {
		t.Fatalf("disable extension report: n=%d (was %d) last=%+v", n, beforeDisable, r)
	}
}

func TestInboxAgentPrefixesFailClosedOnLoadFailureAndCorruptConfig(t *testing.T) {
	t.Run("registry load error marks unreadable", func(t *testing.T) {
		h := newTestManager(t)
		h.store = &failingLoadExtensionStore{extensionStore: newExtensionStore(), err: errors.New("db unavailable")}
		startTestExtensions(t, h)
		if r := h.report(); !r.InboxAgentPrefixesDeclared || !r.InboxAgentPrefixesUnreadable {
			t.Fatalf("report under load error = declared:%v unreadable:%v, want true/true", r.InboxAgentPrefixesDeclared, r.InboxAgentPrefixesUnreadable)
		}
		if cfg, err := h.inboxConfigView(context.Background()); err != nil || !cfg.AgentPrefixesUnreadable {
			t.Fatalf("config view under load error = %+v, want AgentPrefixesUnreadable=true", cfg)
		}
	})

	t.Run("corrupt saved config marks unreadable", func(t *testing.T) {
		h := newTestManager(t)
		store := newExtensionStore()
		h.store = store
		seedInstalledExtension(t, h, store, extension.Record{
			ID:       "example-lark",
			Source:   extension.SourceInstalled,
			Version:  "1.0.0",
			Manifest: larkPrefixTestManifest(t, true),
			Enabled:  true,
			Config:   json.RawMessage(`{"agent": "bad-bool"}`),
		})
		startTestExtensions(t, h)
		if r := h.report(); !r.InboxAgentPrefixesDeclared || !r.InboxAgentPrefixesUnreadable {
			t.Fatalf("report under corrupt config = declared:%v unreadable:%v, want true/true", r.InboxAgentPrefixesDeclared, r.InboxAgentPrefixesUnreadable)
		}
		if cfg, err := h.inboxConfigView(context.Background()); err != nil || !cfg.AgentPrefixesUnreadable {
			t.Fatalf("config view under corrupt config = %+v, want AgentPrefixesUnreadable=true", cfg)
		}
	})

	t.Run("older extension without aliases or routes works", func(t *testing.T) {
		h := newTestManager(t)
		store := newExtensionStore()
		h.store = store
		seedInstalledExtension(t, h, store, extension.Record{
			ID:       "example-lark",
			Source:   extension.SourceInstalled,
			Version:  "0.39.0",
			Manifest: larkPrefixTestManifest(t, false),
			Enabled:  true,
			Config:   json.RawMessage(`{"agent": true, "agent_prefix": "/ask"}`),
		})
		startTestExtensions(t, h)
		want := []string{"/ask"}
		if r := h.report(); !r.InboxAgentPrefixesDeclared || r.InboxAgentPrefixesUnreadable || !slices.Equal(r.InboxAgentPrefixes, want) {
			t.Fatalf("legacy extension report = %+v, want %v", r, want)
		}
	})
}
