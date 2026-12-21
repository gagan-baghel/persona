//go:build !persona_without_github && !persona_core_only

package extmgr

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/githubwire"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

func TestGitHubModuleRestoresSavedPreferencesAndSource(t *testing.T) {
	id := githubwire.ID
	for _, choice := range []githubAuth{
		{Source: githubwire.SourceDevice},
		{Source: githubwire.SourceMachine, Machine: "preferred-computer"},
	} {
		t.Run(choice.Source, func(t *testing.T) {
			ctx := t.Context()
			h := newTestManagerWithModules(t, moduleswitch.Off(id))
			store := isolatedExtensionStore(t)
			h.store, h.opts.Store = store, store
			h.ctx = ctx
			h.cfg.GitHub = &githubwire.Config{Auth: githubwire.AuthConfig{FromMachine: "default-computer"}}
			h.connectors = h.newConnectors(nil)
			h.extensions = newExtensionsWith(h.cfg.dir, nil, h.logf, h)
			prefs := connectorSettings{
				Switch:  map[string]bool{id: false},
				Archive: map[string]bool{id: false},
				Options: map[string]json.RawMessage{id: json.RawMessage(`{"muted_repos":["example/project"]}`)},
			}
			if err := store.PutSetting(ctx, connectorSettingsKey, prefs); err != nil {
				t.Fatal(err)
			}
			if err := store.PutSetting(ctx, githubAuthKey, choice); err != nil {
				t.Fatal(err)
			}
			secret := []byte(`{"token":"fixture"}`)
			if err := h.secretsFor(id).Save(ctx, secret); err != nil {
				t.Fatal(err)
			}
			h.startConnectors(ctx)
			t.Cleanup(h.connectors.Stop)
			assertSaved := func() {
				t.Helper()
				var gotPrefs connectorSettings
				if found, err := store.Setting(ctx, connectorSettingsKey, &gotPrefs); err != nil || !found || !bytes.Equal(mustJSON(gotPrefs), mustJSON(prefs)) {
					t.Fatalf("saved connector preferences changed: %+v, %v", gotPrefs, err)
				}
				var gotChoice githubAuth
				if found, err := store.Setting(ctx, githubAuthKey, &gotChoice); err != nil || !found || gotChoice != choice {
					t.Fatalf("saved source changed: %+v, %v", gotChoice, err)
				}
				if got, err := h.secretsFor(id).Load(ctx); err != nil || string(got) != string(secret) {
					t.Fatalf("stored device login changed: %v", err)
				}
			}
			assertConnector := func() {
				t.Helper()
				c := h.githubExtension()
				if c == nil || h.connectors.Enabled(id) || h.connectors.Feeds(id, connector.FeedArchive) {
					t.Fatal("GitHub must be registered with its main and archive switches off")
				}
				if saved, ok := h.githubChoice(ctx); !ok || saved != choice {
					t.Fatalf("connector source = %+v, want %+v", saved, choice)
				}
				var opts githubwire.InboxOptions
				if err := json.Unmarshal(c.Options(), &opts); err != nil || !slices.Equal(opts.MutedRepos, []string{"example/project"}) {
					t.Fatalf("connector options = %+v, %v", opts, err)
				}
			}

			h.SyncModules(moduleswitch.Set{})
			assertConnector()
			h.SyncModules(moduleswitch.Off(id))
			if c := h.connectors.Get(id); c != nil {
				t.Fatalf("GitHub stayed registered while switched off: %T", c)
			}
			mux := http.NewServeMux()
			h.githubAuthRoutes(mux)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/connectors/github/auth", nil))
			if w.Code != http.StatusNotFound {
				t.Fatalf("auth while the module is off = %d", w.Code)
			}
			assertSaved()
			h.SyncModules(moduleswitch.Set{})
			assertConnector()
			assertSaved()
		})
	}
}
