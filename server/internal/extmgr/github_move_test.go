package extmgr

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/githubwire"
)

// installGitHubExtension is one install of a GitHub extension whose settings have proxy and host, installed at `at`
// with config: a new registry each time, as an uninstall deletes the row and its settings.
func installGitHubExtension(t *testing.T, h *Manager, at time.Time, config string) {
	t.Helper()
	m, err := extension.Parse(providerManifest(t, githubwire.ID))
	if err != nil {
		t.Fatal(err)
	}
	h.extensions = marketManager(t, "", m).extensions
	putMarket(h, "official", 0, extension.SigSigned)
	makeOfficial(t, h, "official")
	p := h.extensions.reg.GetExact(githubwire.ID)
	p.Record.Source, p.Record.InstalledAt, p.Record.Config = extension.SourceInstalled, at, json.RawMessage(config)
	p.Record.Origin, p.Record.MarketKey = extension.MarketOrigin("official", githubwire.ID), extension.Official.SigningKey
}

func githubExtensionConfig(t *testing.T, h *Manager) map[string]any {
	t.Helper()
	cfg := map[string]any{}
	_ = json.Unmarshal(h.extensions.reg.Get("github").Record.Config, &cfg)
	return cfg
}

// manager.json's github.proxy and github.auth.host move into the GitHub extension's settings once per install of it:
// a reinstall (its settings went with the uninstall) gets them again, a key the user cleared in the same install stays
// cleared, and a mark from before installs were told apart counts only while the extension holds one of the keys.
func TestGitHubConfigMovesIntoEachInstall(t *testing.T) {
	ctx := context.Background()
	moved := map[string]any{"proxy": "http://proxy.example:3128", "host": "github.example.com"}
	setup := func(t *testing.T) *Manager {
		h := newTestManager(t)
		h.store = newExtensionStore()
		h.cfg.GitHub = &githubwire.Config{Proxy: "http://proxy.example:3128", Auth: githubwire.AuthConfig{Host: "github.example.com"}}
		return h
	}
	first := time.Date(2026, 11, 6, 8, 0, 0, 0, time.UTC)

	t.Run("only the local official package", func(t *testing.T) {
		h := setup(t)
		installGitHubExtension(t, h, first, `{}`)
		row := &h.extensions.reg.GetExact(githubwire.ID).Record
		row.Remote = &extension.Remote{Package: true}
		h.migrateGitHubConfig(ctx)
		row.Remote, row.MarketKey = nil, "untrusted"
		h.migrateGitHubConfig(ctx)
		if cfg := githubExtensionConfig(t, h); len(cfg) != 0 {
			t.Fatalf("ineligible package received defaults: %v", cfg)
		}
		row.MarketKey = extension.Official.SigningKey
		if !h.migrateGitHubConfig(ctx) || !reflect.DeepEqual(githubExtensionConfig(t, h), moved) {
			t.Fatal("ineligible package consumed the migration marker")
		}
	})
	t.Run("replaced during restart", func(t *testing.T) {
		h := setup(t)
		installGitHubExtension(t, h, first, `{}`)
		reg := h.extensions.reg
		reg.OnChange = func(extension.Change) {
			reg.OnChange = nil
			row := &reg.GetExact(githubwire.ID).Record
			row.InstalledAt, row.Config = first.Add(time.Hour), nil
		}
		h.migrateGitHubConfig(ctx)
		if !h.migrateGitHubConfig(ctx) {
			t.Fatal("a completed move must not mark its replacement as migrated")
		}
	})
	t.Run("reinstalled", func(t *testing.T) {
		h := setup(t)
		installGitHubExtension(t, h, first, `{}`)
		h.migrateGitHubConfig(ctx)
		if cfg := githubExtensionConfig(t, h); !reflect.DeepEqual(cfg, moved) {
			t.Fatalf("first install: %v", cfg)
		}
		// The user clears the proxy in the extension's settings: the next start leaves it so.
		if err := h.extensions.reg.SetConfig(ctx, "github", json.RawMessage(`{"host":"github.example.com"}`), "user"); err != nil {
			t.Fatal(err)
		}
		h.migrateGitHubConfig(ctx)
		if cfg := githubExtensionConfig(t, h); cfg["proxy"] != nil {
			t.Fatalf("a cleared key was put back: %v", cfg)
		}
		// Uninstalled and installed again: a new install, its settings empty.
		installGitHubExtension(t, h, first.Add(time.Hour), `{}`)
		h.migrateGitHubConfig(ctx)
		if cfg := githubExtensionConfig(t, h); !reflect.DeepEqual(cfg, moved) {
			t.Fatalf("the reinstall did not get them: %v", cfg)
		}
	})
	t.Run("marked by an older hub", func(t *testing.T) {
		h := setup(t)
		if err := h.store.PutSetting(ctx, githubMigratedKey, true); err != nil {
			t.Fatal(err)
		}
		installGitHubExtension(t, h, first, `{"proxy":"http://other.example:8080"}`)
		h.migrateGitHubConfig(ctx)
		if cfg := githubExtensionConfig(t, h); !reflect.DeepEqual(cfg, map[string]any{"proxy": "http://other.example:8080"}) {
			t.Fatalf("an install the old mark covers was changed: %v", cfg)
		}
		installGitHubExtension(t, h, first.Add(time.Hour), `{}`)
		if err := h.store.PutSetting(ctx, githubMigratedKey, true); err != nil {
			t.Fatal(err)
		}
		h.migrateGitHubConfig(ctx)
		if cfg := githubExtensionConfig(t, h); !reflect.DeepEqual(cfg, moved) {
			t.Fatalf("an install holding none of the keys did not get them: %v", cfg)
		}
	})
}
