//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr"
)

type larkAgentTestExtStore struct {
	records []extension.Record
	loadErr error
}

func (s *larkAgentTestExtStore) Extensions(context.Context) ([]extension.Record, error) {
	if s.loadErr != nil {
		return nil, s.loadErr
	}
	out := make([]extension.Record, len(s.records))
	copy(out, s.records)
	return out, nil
}

func (s *larkAgentTestExtStore) PutExtension(_ context.Context, r extension.Record) error {
	for i := range s.records {
		if s.records[i].ID == r.ID {
			s.records[i] = r
			return nil
		}
	}
	s.records = append(s.records, r)
	return nil
}

func (s *larkAgentTestExtStore) DeleteExtension(_ context.Context, id string) error {
	for i := range s.records {
		if s.records[i].ID == id {
			s.records = append(s.records[:i], s.records[i+1:]...)
			return nil
		}
	}
	return nil
}

func (s *larkAgentTestExtStore) ExtensionSecrets(context.Context, string) (map[string]string, error) {
	return map[string]string{}, nil
}

func (s *larkAgentTestExtStore) PutExtensionSecret(context.Context, string, string, string) error {
	return nil
}

func (s *larkAgentTestExtStore) DeleteExtensionSecret(context.Context, string, string) error {
	return nil
}

func (s *larkAgentTestExtStore) AddExtensionAudit(context.Context, string, string, string, json.RawMessage) error {
	return nil
}

func (s *larkAgentTestExtStore) Setting(context.Context, string, any) (bool, error) {
	return false, nil
}

func (s *larkAgentTestExtStore) PutSetting(context.Context, string, any) error {
	return nil
}

func larkAgentExtensionManifest(t *testing.T, withAliasesAndRoutes bool) json.RawMessage {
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
		"manifest_version": 1,
		"id":               "example-lark",
		"name":             "Example Lark",
		"version":          "1.0.0",
		"engines":          map[string]any{"plugin_protocol": 1},
		"runtime": map[string]any{
			"command": map[string]string{runtime.GOOS + "-" + runtime.GOARCH: "bin/lark"},
			"http":    true,
		},
		"activation_events": []string{"on_startup"},
		"contributes": map[string]any{
			"api": []map[string]any{
				{"id": "lark", "prefix": "lark"},
			},
			"connectors": []map[string]any{
				{"id": "lark", "name": "Lark", "capabilities": []string{"status", "inbox"}},
			},
			"messaging": []map[string]any{
				{"id": "lark", "name": "Lark"},
			},
		},
		"configuration": map[string]any{
			"type":       "object",
			"properties": props,
		},
		"secrets": []map[string]any{
			{"name": "token", "title": "Token", "required": true},
		},
	}
	raw, _ := json.Marshal(m)
	if _, err := extension.Parse(raw); err != nil {
		t.Fatalf("larkAgentExtensionManifest invalid: %v", err)
	}
	return raw
}

func startExtmgrForInboxConfig(t *testing.T, st *larkAgentTestExtStore) json.RawMessage {
	t.Helper()
	dir := t.TempDir()
	for _, r := range st.records {
		pkgDir := filepath.Join(dir, "extensions", "installed", r.ID, r.Version)
		if err := os.MkdirAll(pkgDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pkgDir, extension.ManifestFile), r.Manifest, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ext := extmgr.New(extmgr.Options{
		Dir:    dir,
		Config: &extmgr.Config{},
		Store:  st,
		Logf:   testLogf(t),
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = ext.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("extmgr did not stop within 10s")
		}
	})
	select {
	case <-ext.Started():
	case <-time.After(10 * time.Second):
		t.Fatal("extmgr did not start within 10s")
	}
	raw, ok, err := ext.AppCall(context.Background(), assistantwire.AppCall{
		AppID:  assistantwire.AppInbox,
		Method: assistantwire.InboxConfigMethod,
		Params: json.RawMessage(`{}`),
	})
	if err != nil || !ok {
		t.Fatalf("ext.AppCall(inbox.config): ok=%v err=%v", ok, err)
	}
	return raw
}

func newLarkInboxReplyFixture(t *testing.T, configRaw json.RawMessage) (*inboxHub, *extensionLark, *InboxItem) {
	t.Helper()
	h, lark, it := handledHub(t)
	h.in.mu.Lock()
	h.in.configRaw = configRaw
	h.in.mu.Unlock()
	h.Service.inbox.cfgMu.Lock()
	h.Service.inbox.cfgAt = time.Time{}
	h.Service.inbox.cfgMu.Unlock()
	return h, lark, it
}

// Reproduces and verifies that restricted callers cannot bypass inbox reply and suggestion guards
// by using non-/agent prefixes configured on the Lark extension (agent_prefix, agent_prefix_aliases,
// agent_prefix_routes, non-slash/symbol prefixes, leading @mentions), while preserving default /agent
// handling, legacy schemas without aliases, and fail-closed behavior when config cannot be read.
func TestInboxAgentPrefixGuardsFromExtensionConfig(t *testing.T) {
	t.Run("custom primary alias and route prefixes block restricted replies and suggestions", func(t *testing.T) {
		rawCfg := startExtmgrForInboxConfig(t, &larkAgentTestExtStore{
			records: []extension.Record{{
				ID:       "example-lark",
				Source:   extension.SourceInstalled,
				Version:  "1.0.0",
				Manifest: larkAgentExtensionManifest(t, true),
				Enabled:  true,
				Config: json.RawMessage(`{
					"agent": true,
					"agent_prefix": "/ask",
					"agent_prefix_aliases": [">>"],
					"agent_prefix_routes": ["/ai=main", "/cx=target=conversation,launcher=codex"]
				}`),
			}},
		})

		blockedTexts := []string{
			"/ask check this",
			"/ASK: check this",
			"/ask\ncheck this",
			"/ask",
			">>check this",
			">> check this",
			"/ai summarize",
			"/cx run tests",
			"@Alice /ask check this",
			"@Alice @Bob >>check this",
		}
		for _, role := range []string{roleAnswer, roleExtension} {
			for _, text := range blockedTexts {
				h, lark, it := newLarkInboxReplyFixture(t, rawCfg)
				body, _ := json.Marshal(map[string]string{"text": text})
				code, out := inboxCall(t, h.routes(), http.MethodPost, "/api/v1/inbox/"+it.ID+"/reply", string(body), role)
				if code != http.StatusForbidden || len(lark.got) != 0 {
					t.Errorf("reply role=%s text=%q: got %d %v sent=%d, want 403 and 0 sent", role, text, code, out, len(lark.got))
				}
			}
		}

		// Allowed replies: plain text and non-boundary words like "/askx check".
		allowedTexts := []string{
			"looks good to me",
			"/askx check this",
			"/aix check this",
		}
		for _, role := range []string{roleAnswer, roleExtension} {
			for _, text := range allowedTexts {
				h, lark, it := newLarkInboxReplyFixture(t, rawCfg)
				body, _ := json.Marshal(map[string]string{"text": text})
				code, out := inboxCall(t, h.routes(), http.MethodPost, "/api/v1/inbox/"+it.ID+"/reply", string(body), role)
				if code != http.StatusOK || len(lark.got) != 1 {
					t.Errorf("reply role=%s text=%q: got %d %v sent=%d, want 200 and 1 sent", role, text, code, out, len(lark.got))
				}
			}
		}

		// Full role is unaffected.
		for _, text := range []string{"/ask check this", ">>check this"} {
			h, lark, it := newLarkInboxReplyFixture(t, rawCfg)
			body, _ := json.Marshal(map[string]string{"text": text})
			code, out := inboxCall(t, h.routes(), http.MethodPost, "/api/v1/inbox/"+it.ID+"/reply", string(body), roleFull)
			if code != http.StatusOK || len(lark.got) != 1 {
				t.Errorf("reply role=full text=%q: got %d %v sent=%d, want 200 and 1 sent", text, code, out, len(lark.got))
			}
		}

		// Suggestion confirmation: edited text or drafted suggestion text matching configured prefixes is blocked.
		for _, text := range []string{"/ask check this", ">>check this", "/ai summarize"} {
			h, lark, it := newLarkInboxReplyFixture(t, rawCfg)
			if _, err := suggestTool(t, h, `{"kind":"reply","text":"safe draft"}`); err != nil {
				t.Fatal(err)
			}
			body, _ := json.Marshal(map[string]any{"version": 1, "action": "confirm", "text": text})
			code, out := suggestionCall(t, h, it.ID, string(body), roleAnswer)
			if code != http.StatusForbidden || len(lark.got) != 0 {
				t.Errorf("suggestion edited text=%q: got %d %v sent=%d, want 403 and 0 sent", text, code, out, len(lark.got))
			}
		}
		{
			h, lark, it := newLarkInboxReplyFixture(t, rawCfg)
			if _, err := suggestTool(t, h, `{"kind":"reply","text":">>drafted trigger"}`); err != nil {
				t.Fatal(err)
			}
			code, out := suggestionCall(t, h, it.ID, `{"version":1,"action":"confirm"}`, roleAnswer)
			if code != http.StatusForbidden || len(lark.got) != 0 {
				t.Errorf("suggestion drafted >>: got %d %v sent=%d, want 403 and 0 sent", code, out, len(lark.got))
			}
		}
		{
			h, lark, it := newLarkInboxReplyFixture(t, rawCfg)
			if _, err := suggestTool(t, h, `{"kind":"reply","text":"/askx looks fine"}`); err != nil {
				t.Fatal(err)
			}
			code, out := suggestionCall(t, h, it.ID, `{"version":1,"action":"confirm"}`, roleAnswer)
			if code != http.StatusOK || len(lark.got) != 1 {
				t.Errorf("suggestion allowed /askx: got %d %v sent=%d, want 200 and 1 sent", code, out, len(lark.got))
			}
		}
	})

	t.Run("not installed or agent disabled keeps default /agent behavior", func(t *testing.T) {
		cases := []struct {
			name  string
			store *larkAgentTestExtStore
		}{
			{"not installed", &larkAgentTestExtStore{}},
			{"agent disabled", &larkAgentTestExtStore{
				records: []extension.Record{{
					ID:       "example-lark",
					Source:   extension.SourceInstalled,
					Version:  "1.0.0",
					Manifest: larkAgentExtensionManifest(t, true),
					Enabled:  true,
					Config:   json.RawMessage(`{"agent": false, "agent_prefix": "/ask", "agent_prefix_aliases": [">>"]}`),
				}},
			}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rawCfg := startExtmgrForInboxConfig(t, tc.store)
				for _, text := range []string{"/agent check", "@Alice /agent check"} {
					h, lark, it := newLarkInboxReplyFixture(t, rawCfg)
					body, _ := json.Marshal(map[string]string{"text": text})
					code, out := inboxCall(t, h.routes(), http.MethodPost, "/api/v1/inbox/"+it.ID+"/reply", string(body), roleAnswer)
					if code != http.StatusForbidden || len(lark.got) != 0 {
						t.Errorf("%s text=%q: got %d %v sent=%d, want 403", tc.name, text, code, out, len(lark.got))
					}
				}
				for _, text := range []string{"/agents are fine", "normal reply", "/ask check"} {
					h, lark, it := newLarkInboxReplyFixture(t, rawCfg)
					body, _ := json.Marshal(map[string]string{"text": text})
					code, out := inboxCall(t, h.routes(), http.MethodPost, "/api/v1/inbox/"+it.ID+"/reply", string(body), roleAnswer)
					if code != http.StatusOK || len(lark.got) != 1 {
						t.Errorf("%s text=%q: got %d %v sent=%d, want 200", tc.name, text, code, out, len(lark.got))
					}
				}
			})
		}
	})

	t.Run("older extension without aliases or routes works", func(t *testing.T) {
		rawCfg := startExtmgrForInboxConfig(t, &larkAgentTestExtStore{
			records: []extension.Record{{
				ID:       "example-lark",
				Source:   extension.SourceInstalled,
				Version:  "0.39.0",
				Manifest: larkAgentExtensionManifest(t, false),
				Enabled:  true,
				Config:   json.RawMessage(`{"agent": true, "agent_prefix": "/ask"}`),
			}},
		})
		h, lark, it := newLarkInboxReplyFixture(t, rawCfg)
		code, out := inboxCall(t, h.routes(), http.MethodPost, "/api/v1/inbox/"+it.ID+"/reply", `{"text":"/ask check"}`, roleAnswer)
		if code != http.StatusForbidden || len(lark.got) != 0 {
			t.Fatalf("legacy extension /ask: got %d %v sent=%d, want 403", code, out, len(lark.got))
		}
		h2, lark2, it2 := newLarkInboxReplyFixture(t, rawCfg)
		code, out = inboxCall(t, h2.routes(), http.MethodPost, "/api/v1/inbox/"+it2.ID+"/reply", `{"text":"/askx check"}`, roleAnswer)
		if code != http.StatusOK || len(lark2.got) != 1 {
			t.Fatalf("legacy extension /askx: got %d %v sent=%d, want 200", code, out, len(lark2.got))
		}
	})

	t.Run("unreadable config fails closed for restricted callers", func(t *testing.T) {
		t.Run("inbox.config RPC error", func(t *testing.T) {
			h, lark, it := handledHub(t)
			h.in.mu.Lock()
			h.in.configErr = errors.New("synthetic config outage")
			h.in.mu.Unlock()
			code, out := inboxCall(t, h.routes(), http.MethodPost, "/api/v1/inbox/"+it.ID+"/reply", `{"text":"plain reply"}`, roleAnswer)
			if code != http.StatusForbidden || len(lark.got) != 0 {
				t.Fatalf("reply under config outage: got %d %v sent=%d, want 403", code, out, len(lark.got))
			}

			h2, lark2, it2 := handledHub(t)
			if _, err := suggestTool(t, h2, `{"kind":"reply","text":"plain draft"}`); err != nil {
				t.Fatal(err)
			}
			h2.in.mu.Lock()
			h2.in.configErr = errors.New("synthetic config outage")
			h2.in.mu.Unlock()
			code, out = suggestionCall(t, h2, it2.ID, `{"version":1,"action":"confirm"}`, roleAnswer)
			if code != http.StatusForbidden || len(lark2.got) != 0 {
				t.Fatalf("suggestion under config outage: got %d %v sent=%d, want 403", code, out, len(lark2.got))
			}
		})

		t.Run("extmgr extension store load failure", func(t *testing.T) {
			rawCfg := startExtmgrForInboxConfig(t, &larkAgentTestExtStore{
				loadErr: errors.New("synthetic plugins table outage"),
			})
			h, lark, it := newLarkInboxReplyFixture(t, rawCfg)
			code, out := inboxCall(t, h.routes(), http.MethodPost, "/api/v1/inbox/"+it.ID+"/reply", `{"text":"plain reply"}`, roleAnswer)
			if code != http.StatusForbidden || len(lark.got) != 0 {
				t.Fatalf("reply under extmgr load failure: got %d %v sent=%d, want 403", code, out, len(lark.got))
			}
		})

		t.Run("corrupt extension config JSON", func(t *testing.T) {
			rawCfg := startExtmgrForInboxConfig(t, &larkAgentTestExtStore{
				records: []extension.Record{{
					ID:       "example-lark",
					Source:   extension.SourceInstalled,
					Version:  "1.0.0",
					Manifest: larkAgentExtensionManifest(t, true),
					Enabled:  true,
					Config:   json.RawMessage(`{"agent": "not-a-bool"}`),
				}},
			})
			h, lark, it := newLarkInboxReplyFixture(t, rawCfg)
			code, out := inboxCall(t, h.routes(), http.MethodPost, "/api/v1/inbox/"+it.ID+"/reply", `{"text":"plain reply"}`, roleAnswer)
			if code != http.StatusForbidden || len(lark.got) != 0 {
				t.Fatalf("reply under corrupt extension config: got %d %v sent=%d, want 403", code, out, len(lark.got))
			}
		})
	})
}
