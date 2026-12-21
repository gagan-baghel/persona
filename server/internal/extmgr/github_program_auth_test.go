//go:build !persona_without_github && !persona_core_only

package extmgr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/conformance/githubtest"
	"github.com/nwverse/persona/server/internal/connector/proc"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/githubwire"
)

// The user's choice of GitHub's source is kept and applied again at the next start; a machine the hub does not
// know is refused.
func TestGitHubSourceChoice(t *testing.T) {
	h := newTestManager(t)
	h.store = newKeepStore()
	h.connectors = connector.NewRegistry(nil)
	h.cfg.GitHub = &githubwire.Config{Auth: githubwire.AuthConfig{FromMachine: "mac"},
		Inbox: githubwire.InboxOptions{IgnoreBranches: []string{}}}
	start := func() *proc.Conn {
		h.connectors = connector.NewRegistry(nil)
		c := githubtest.Start(t, "", h.secretsFor("github"), false)
		if err := h.addExtensionConnector(t.Context(), c, false); err != nil {
			t.Fatal(err)
		}
		return c
	}
	gh := start()
	// An explicit empty list disables the default branch filter.
	var defaults githubwire.InboxOptions
	if err := json.Unmarshal(gh.Options(), &defaults); err != nil || defaults.IgnoreBranches == nil || len(defaults.IgnoreBranches) > 0 {
		t.Fatalf("legacy branch exclusions: %s, %v", gh.Options(), err)
	}
	mux := h.routes()
	code, out := call(t, mux, "GET", "/api/v1/connectors/github/auth", h.cfg.Token, "")
	if code != 200 || out["source"] != "machine" || out["machine"] != "mac" {
		t.Fatalf("hub.json's default: %d %v", code, out)
	}
	if code, _ := call(t, mux, "PUT", "/api/v1/connectors/github/auth", h.cfg.Token, `{"source":"machine","machine":"nope"}`); code != 400 {
		t.Fatalf("an unknown machine: %d", code)
	}
	code, out = call(t, mux, "PUT", "/api/v1/connectors/github/auth", h.cfg.Token, `{"source":"device"}`)
	if code != 200 || out["source"] != "device" {
		t.Fatalf("device: %d %v", code, out)
	}
	// The next start: hub.json still says mac, the kept choice wins.
	h.connectors.RemoveAndWait(gh.ID())
	gh2 := start()
	if av, err := gh2.Auth(t.Context()); err != nil || av.Source != githubwire.SourceDevice {
		t.Fatalf("restored %+v, %v", av, err)
	}
}

// Exercise the same encrypted connector slot across replacement programs.
func TestGitHubAuthPostgres(t *testing.T) {
	ctx := t.Context()
	db := isolatedExtensionStore(t)
	h := newTestManager(t)
	h.store, h.opts.Store = db, db
	h.connectors = connector.NewRegistry(nil)
	const id = githubwire.ID
	const first, second = "synthetic-device-first", "synthetic-device-second"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer " + first:
			_, _ = w.Write([]byte(`{"login":"one"}`))
		case "Bearer " + second:
			_, _ = w.Write([]byte(`{"login":"two"}`))
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	t.Cleanup(upstream.Close)
	h.cfg.GitHub = &githubwire.Config{Auth: githubwire.AuthConfig{FromMachine: "box"}}
	m := newMachine(h, MachineConfig{ID: "box", Kind: "local"})
	h.byID["box"] = m
	const route = "/api/v1/connectors/github/auth"
	secret := h.secretsFor(id)
	save := func(token string) {
		t.Helper()
		if err := secret.Save(ctx, []byte(`{"client_id":"legacy","token":"`+token+`"}`)); err != nil {
			t.Fatal(err)
		}
		sealed, found, err := db.ConnectorSecret(ctx, id)
		if err != nil || !found || strings.Contains(sealed, token) {
			t.Fatal("expected sealed connector secret", err)
		}
	}
	save(first)
	if err := db.PutSetting(ctx, githubAuthKey, githubAuth{Source: "device"}); err != nil {
		t.Fatal(err)
	}
	mux := h.routes()
	start := func() *proc.Conn {
		h.removeExtensionConnector(id)
		c := githubtest.Start(t, upstream.URL, secret, false)
		if err := h.addExtensionConnector(ctx, c, false); err != nil {
			t.Fatal(err)
		}
		return c
	}
	read := func(c *proc.Conn, want string) {
		t.Helper()
		run, cancel := context.WithCancel(ctx)
		defer cancel()
		go c.Watch(run, func(connector.Scope) {})
		done := make(chan struct{})
		go func() { defer close(done); c.Run(run) }()
		waitLong(t, "GitHub account "+want, func() bool {
			status := c.Status(ctx)
			if want == "" {
				return status.State == connector.StateNotSignedIn
			}
			return status.State == connector.StateOK && status.Account == want
		})
		cancel()
		<-done
	}
	read(start(), "one")
	save(second)
	c := start()
	read(c, "two")
	if err := c.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	read(start(), "")
	save(second)
	read(start(), "two")
	if code, _ := call(t, mux, "PUT", route, h.cfg.Token, `{"source":"machine","machine":"box"}`); code != 200 {
		t.Fatal(code)
	}
	if av, err := start().Auth(ctx); err != nil || av.Machine != "box" {
		t.Fatal("lost the saved machine")
	}
	if code, _ := call(t, mux, "PUT", route, h.cfg.Token, `{"source":"device"}`); code != 200 {
		t.Fatal(code)
	}
	read(start(), "")
	if code, _ := call(t, mux, "PUT", route, h.cfg.Token, `{"source":"device","token":"`+first+`"}`); code != 400 {
		t.Errorf("token in source settings returned %d", code)
	}
	var leaked bool
	if err := db.QueryRow(ctx, `SELECT EXISTS (
		SELECT FROM settings WHERE value::text LIKE $1
		UNION ALL SELECT FROM extension_storage_spaces WHERE state::text LIKE $1
		UNION ALL SELECT FROM plugins WHERE config::text LIKE $1
	)`, "%synthetic-device-%").Scan(&leaked); err != nil || leaked {
		t.Fatal("check for credentials in ordinary storage failed", err)
	}
}

// Restoring a retained business space must never restore the GitHub grant that
// was revoked while it was detached. Use the same public ID on both sides.
func TestGitHubRetainedSpacePostgres(t *testing.T) {
	ctx := t.Context()
	db := isolatedExtensionStore(t)
	h := newTestManager(t)
	h.store = db
	const id = githubwire.ID
	install := func(at time.Time) (extension.Record, extension.StorageScope) {
		t.Helper()
		row := extension.Record{ID: id, Source: extension.SourceInstalled, Origin: "market:example/github", MarketKey: "fixture-key", Version: "1.0.0",
			Manifest: json.RawMessage(`{}`), Enabled: true, NewInstallation: true, InstalledAt: at, UpdatedAt: at,
			Granted: extension.Permissions{Storage: &extension.StoragePermission{Keys: []string{"state"}}}}
		if err := db.PrepareExtensionReinstall(ctx, &row); err != nil {
			t.Fatal(err)
		}
		if err := db.PutExtension(ctx, row); err != nil {
			t.Fatal(err)
		}
		return row, extension.StorageScope{Plugin: row.StorageKey(), PublicID: id, InstalledAt: at, UpdatedAt: at, Run: "test", Start: true, Granted: row.Granted.Storage}
	}
	at := time.Now().UTC()
	row, scope := install(at)
	keep := func(data json.RawMessage, _ string) (json.RawMessage, any, bool, error) { return data, nil, false, nil }
	if _, err := db.ExtensionStorage(ctx, scope, json.RawMessage(`{"state":"saved"}`), keep); err != nil {
		t.Fatal(err)
	}
	secret := h.secretsFor(id)
	if err := secret.Save(ctx, []byte(`{"token":"synthetic-detached"}`)); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteExtensionRecordRetainingData(ctx, row, true); err != nil {
		t.Fatal(err)
	}
	c := githubtest.Start(t, "", secret, false)
	if err := c.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	_, owner := install(at.Add(time.Second))
	owner.Owner = true
	spaces, err := db.RetainedExtensionStorage(ctx, owner)
	if err != nil || len(spaces) != 1 {
		t.Fatal("expected one retained space", err)
	}
	if err := db.RestoreExtensionStorage(ctx, owner, spaces[0].ID, "request", "fingerprint", json.RawMessage(`{}`), keep); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := db.QueryRow(ctx, `SELECT state->>'state' FROM extension_storage_spaces WHERE plugin=$1`, id).Scan(&state); err != nil || state != "saved" {
		t.Fatal("business state not restored", err)
	}
	if raw, err := secret.Load(ctx); err != nil || strings.Contains(string(raw), "token") {
		t.Fatal("restored revoked connector secret", err)
	}
	if tok, _, ok, err := h.githubExtToken(ctx, githubAuth{Source: "device"}, false); err != nil || ok || tok != "" {
		t.Fatal("restored access to a revoked credential", err)
	}
}
