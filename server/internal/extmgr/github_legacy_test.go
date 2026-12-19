//go:build !persona_without_github && !persona_core_only

package extmgr

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/githubwire"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/subscriptions"
)

// The pre-standard program contributed UI, had Inbox filters and lacked catalog and recall.
const legacyGitHubManifest = `{
	"manifest_version":1,"id":"github","name":"GitHub","version":"0.5.7",
	"engines":{"extension_protocol":1},"runtime":{"command":"github"},
	"permissions":{"gh_login":true,"network":["github.com","api.github.com","avatars.githubusercontent.com","*.actions.githubusercontent.com","*.blob.core.windows.net"]},
	"contributes":{
		"connectors":[{"id":"github","name":"GitHub","capabilities":["status","tools","actions","events","inbox","settle","archive","login","options","threads","machines","fallback"],"kinds":["mention","assign"]}],
		"ui":[{"id":"github","title":"GitHub","placement":"nav_page"}]
	},
	"configuration":{"type":"object","properties":{
		"host":{"type":"string"},"proxy":{"type":"string"},"triage_rules":{"type":"string","maxLength":4000},
		"inbox":{"type":"object","properties":{"repos":{"type":"array","items":{"type":"string"}}}}
	}}
}`

func installLegacyGitHub(t *testing.T, h *Manager, key marketKey) *extension.Extension {
	t.Helper()
	h.extensions = newExtensionsWith(h.cfg.dir, nil, h.logf, h)
	h.extensions.reg = extension.NewRegistry(h.extensions.root, h.store.(extension.Store), nil, h.build.Number)
	p := signedProvider(t, h, key, githubwire.ID, "0.5.7", []byte(legacyGitHubManifest))
	if p.Record.BuiltinPredecessor || githubHandoff(p.Full) {
		t.Fatal("expected a pre-standard independent package")
	}
	return p
}

func TestGitHubLegacyPackageRequiresVerifiedMarket(t *testing.T) {
	h := newTestManager(t)
	h.store = newExtensionStore()
	key := newMarketKey(t)
	useOfficialMarket(t, "github:example/plugins", key.text)
	installed := installLegacyGitHub(t, h, key)
	for name, alter := range map[string]func(*extension.Record){
		"wrong version": func(r *extension.Record) { r.Version = "0.4.22" },
		"missing grant": func(r *extension.Record) { r.Granted.GhLogin = false },
		"missing key":   func(r *extension.Record) { r.MarketKey = "" },
		"wrong key":     func(r *extension.Record) { r.MarketKey = newMarketKey(t).text },
		"wrong market":  func(r *extension.Record) { r.Origin = "market:other/github" },
		"wrong entry":   func(r *extension.Record) { r.Origin = "market:official/other" },
		"attached":      func(r *extension.Record) { r.Remote = &extension.Remote{Package: true} },
		"renamed":       func(r *extension.Record) { r.StorageID = "other" },
	} {
		p := *installed
		alter(&p.Record)
		if chosen, err := h.checkPreexistingConnector(&p); chosen || !errors.Is(err, extension.ErrIdentity) {
			t.Errorf("%s: superseded=%v, error=%v", name, chosen, err)
		}
	}
}

func TestGitHubLegacyMarketUpgradePostgres(t *testing.T) {
	ctx := t.Context()
	const id = githubwire.ID
	h := newTestManagerWithModules(t, moduleswitch.Off(mailID))
	store := isolatedExtensionStore(t)
	h.ctx, h.store, h.opts.Store = ctx, store, store
	key := newMarketKey(t)
	useOfficialMarket(t, "github:example/plugins", key.text)
	old := installLegacyGitHub(t, h, key)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// Both kinds of write can survive the switch from the old market package.
	comment, review := githubRowOf("github_comment", chatIssue12), githubRowOf("github_review", chatReview)
	comment.MessageRef, review.MessageRef = "71", "72"
	commentID, err := store.RecordSentAsUser(ctx, comment)
	must(err)
	reviewID, err := store.RecordSentAsUser(ctx, review)
	must(err)
	must(h.extensions.reg.SetConfig(ctx, id, []byte(`{"inbox":{"repos":["Example/*"]},"triage_rules":"Flag reviews"}`), "owner"))
	must(h.secretsFor(id).Save(ctx, []byte(`{"token":"synthetic-grant","account":{"login":"tester","epoch":7}}`)))
	must(store.PutSetting(ctx, githubAuthKey, githubAuth{Source: "device"}))
	must(store.PutSetting(ctx, connectorSettingsKey, connectorSettings{Options: map[string]json.RawMessage{id: json.RawMessage(`{"ci":"off"}`)}}))
	now := time.Now().UTC().Truncate(time.Second)
	subs := subscriptions.NewDBStore(store)
	var recipe subscriptions.Recipe
	must(json.Unmarshal([]byte(`{"mode":"items","tool":"search","args":{"query":"repo:example/repo"},"fields":{"id":"$.id","title":"$.title","sender":"$.author","time":"$.time","body":"$.body","link":"$.link"},"kind":"sub_update","group_by":"thread"}`), &recipe))
	must(subs.CreateSubscription(ctx, subscriptions.Subscription{
		ID: "existing", Connector: id, Extension: id, Source: id, ToInbox: true, Revision: 3, CreatedAt: now, UpdatedAt: now, SinceAt: &now,
		Recipe: recipe, Tool: recipe.Tool, RunState: subscriptions.StateOK, IntervalSeconds: 3600, NextRunAt: &now,
	}))
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic-grant" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/user":
			fmt.Fprint(w, `{"login":"tester"}`)
		case "/search/issues":
			fmt.Fprintf(w, `{"total_count":1,"items":[{"number":12,"title":"Update","state":"open","user":{"login":"tester"},"html_url":"https://github.com/example/repo/issues/12","repository_url":"https://api.github.com/repos/example/repo","created_at":%q,"updated_at":%q}]}`, now.Format(time.RFC3339), now.Format(time.RFC3339))
		case "/notifications":
			note := fmt.Sprintf(`{"id":"71","reason":"mention","updated_at":%q,"subject":{"type":"Issue","title":"Update","url":"https://api.github.com/repos/example/repo/issues/71"},"repository":{"full_name":"example/repo"}}`, now.Format(time.RFC3339))
			fmt.Fprintf(w, "[%s,%s]", note, strings.NewReplacer("example/", "other/", "71", "72").Replace(note))
		case "/repos/example/repo/issues/71":
			fmt.Fprint(w, `{"state":"open"}`)
		default:
			fmt.Fprint(w, "[]")
		}
	}))
	t.Cleanup(upstream.Close)
	data := h.extensions.reg.DataDir(id)
	must(os.MkdirAll(data, 0700))
	must(os.WriteFile(filepath.Join(data, "fixture"), []byte(upstream.Listener.Addr().String()), 0600))
	h.cfg.GitHub = &githubwire.Config{Auth: githubwire.AuthConfig{Host: "github.com", FromMachine: "unselected"}}
	h.connectors = h.newConnectors(nil)
	h.extensions = newExtensionsWith(h.cfg.dir, nil, h.logf, h)
	h.extensions.sandboxes.noDefault = true
	h.startTokenRecord(ctx)
	h.startConnectors(ctx)
	t.Cleanup(func() {
		h.connectors.Stop()
		if hp := h.extensions.get(id); hp != nil {
			hp.stop()
		}
	})
	reg := h.extensions.reg
	p := reg.SnapshotExact(id)
	v := h.extensions.summaryView(ctx, p)
	if p.Record.Source != extension.SourceBuiltin || !p.Record.Enabled || p.Problem != "" || !githubHandoff(p.Full) || !strings.Contains(strings.Join(v.Warnings, " "), old.Record.Version) {
		t.Fatalf("expected built-in and replacement notice, got %s %s %s %v", v.Source, v.Status, v.Error, v.Warnings)
	}
	check := func() {
		t.Helper()
		c := h.githubExtension()
		if c == nil {
			t.Fatal("no GitHub connector")
		}
		waitLong(t, "built-in account and filtered Inbox", func() bool {
			rows, err := c.Collect(ctx)
			return c.Status(ctx).Account == "tester" && err == nil && len(rows) == 1 && rows[0].Thread == "example/repo#71" && rows[0].Rules == "Flag reviews"
		})
		if who, ok := c.ExtensionIdentity(); !ok || who.Source != extension.SourceBuiltin || !bytes.Contains(c.Options(), []byte("off")) {
			t.Fatalf("unexpected worker or options: %+v %s", who, c.Options())
		}
		page := ledgerPage(t, h)
		if page[commentID]["can_recall"] != true || page[reviewID]["can_recall"] != false {
			t.Fatalf("recall after market handoff: comment %v, review %v", page[commentID], page[reviewID])
		}
		sub, err := subs.GetSubscription(ctx, "existing")
		must(err)
		if sub == nil || sub.Revision != 3 || !sub.ToInbox || sub.SinceAt == nil || !sub.SinceAt.Equal(now) {
			t.Fatal("subscription or checkpoint changed")
		}
	}
	check()
	checkModuleConnectorCatalog(t, h, id, extension.SourceBuiltin)
	if !p.Record.SupersedesPackage() || p.Record.Granted.Covers(old.Full.Permissions) {
		t.Fatal("the built-in must serve the old installation with its own narrower grants")
	}
	wantMarker := fmt.Sprintf("%s@%d", id, old.Record.InstalledAt.Unix())
	var marker string
	if ok, err := store.Setting(ctx, githubMigratedKey, &marker); err != nil || !ok || marker != wantMarker {
		t.Fatalf("migration marker = %q, want the original package identity %q: %v", marker, wantMarker, err)
	}
	must(reg.SetEnabled(ctx, id, false, "owner"))
	if h.githubExtension() != nil || h.extensions.summaryView(ctx, reg.SnapshotExact(id)).Status != extensionDisabled {
		t.Fatal("disabled built-in still active")
	}
	if err := reg.Uninstall(ctx, id, true, "owner"); err == nil {
		t.Fatal("uninstall removed the built-in or rollback package")
	}
	rollback := extension.NewRegistry(h.extensions.root, store, nil, h.build.Number)
	must(rollback.Load(ctx))
	saved := rollback.SnapshotExact(id)
	if saved == nil || saved.Record.Source != extension.SourceInstalled || saved.Record.Version != old.Record.Version || saved.Record.Enabled ||
		saved.Record.BuiltinPredecessor || !saved.Record.Granted.Covers(old.Full.Permissions) ||
		saved.Record.MarketKey != key.text || saved.Record.Origin != old.Record.Origin ||
		!saved.Record.InstalledAt.Equal(p.Record.InstalledAt) || saved.Problem != "" || !extension.ManifestsEqual(saved.Full, old.Full) ||
		!sameValue(saved.Record.Config, []byte(`{"host":"github.com","inbox":{"repos":["Example/*"]},"triage_rules":"Flag reviews"}`)) {
		t.Fatal("rollback lost the original signed package, switch or settings")
	}
	// Reopen the same disabled installation on a build with GitHub embedded.
	reopen := func() *extension.Extension {
		t.Helper()
		fresh := extension.NewRegistry(h.extensions.root, store, nil, h.build.Number)
		h.addStandardBuiltins(fresh)
		must(fresh.Load(ctx))
		row := fresh.SnapshotExact(id)
		if row == nil || row.Problem != "" || row.Record.Enabled || !row.Record.InstalledAt.Equal(p.Record.InstalledAt) {
			t.Fatal("reopening lost the disabled installation")
		}
		return row
	}
	if got := reopen(); got.Record.Source != extension.SourceBuiltin || !got.Record.SupersedesPackage() || githubInstall(got) != marker {
		t.Fatal("reopening lost the temporary handoff")
	}
	must(reg.SetEnabled(ctx, id, true, "owner"))
	check()
	service := subscriptions.New(h.subscriptionOptions(subs))
	service.RunDue(ctx)
	_, runs, err := service.Get(ctx, "existing")
	must(err)
	if len(runs) != 1 || runs[0].Count != 1 || runs[0].Error != nil {
		t.Fatalf("existing subscription did not resume: %+v", runs)
	}

	// A later approved standard package can still take over and roll back.
	must(reg.SetEnabled(ctx, id, false, "owner"))
	successor, err := extension.Parse(githubMarketManifest())
	must(err)
	successor.Runtime.Command = extension.Command{Path: id}
	raw, err := json.Marshal(successor)
	must(err)
	updated := signedProvider(t, h, key, id, "2.0.0", raw)
	if !updated.Record.VerifiedBuiltinPredecessor() || updated.Record.Enabled {
		t.Fatal("signed upgrade lost the built-in predecessor or the switch")
	}
	if got := reopen(); !got.Record.VerifiedBuiltinPredecessor() || got.Record.SupersedesPackage() || got.Record.Version != updated.Record.Version {
		t.Fatal("reopening confused the approved successor with the old package")
	}
	back, err := reg.Rollback(ctx, id, "owner")
	must(err)
	if back.Record.Source != extension.SourceBuiltin || back.Record.SupersedesPackage() || back.Record.Enabled {
		t.Fatal("rollback revived the superseded package")
	}
}

func TestGitHubPreexistingMarketConflict(t *testing.T) {
	ctx := t.Context()
	const id = githubwire.ID
	h := newTestManagerWithModules(t, moduleswitch.Off(mailID))
	store := newExtensionStore()
	h.store = store
	useOfficialMarket(t, "github:example/plugins", newMarketKey(t).text)
	if err := store.PutSetting(ctx, officialMarketKey, map[string]string{"spec": extension.Official.Spec}); err != nil {
		t.Fatal(err)
	}
	installLegacyGitHub(t, h, newMarketKey(t))
	h.connectors = h.newConnectors(nil)
	h.extensions = newExtensionsWith(h.cfg.dir, nil, h.logf, h)
	h.extensions.sandboxes.noDefault = true
	h.attachExtensions(ctx)
	reg := h.extensions.reg
	p := reg.SnapshotExact(id)
	for _, v := range []ExtensionView{h.extensions.summaryView(ctx, p), h.extensions.view(ctx, p)} {
		if v.Enabled || v.Status != extensionIncompatible || !strings.Contains(v.Error, "uninstall github --purge") || h.githubExtension() != nil {
			t.Fatalf("hidden identity conflict: %s %s", v.Status, v.Error)
		}
	}
	if err := reg.SetEnabled(ctx, id, true, "owner"); !errors.Is(err, extension.ErrIdentity) || strings.Contains(err.Error(), "manager.json") {
		t.Fatalf("enable: %v", err)
	}
	if err := reg.Uninstall(ctx, id, true, "owner"); !errors.Is(err, extension.ErrIdentity) {
		t.Fatalf("retaining a conflicting identity: %v", err)
	}
	if err := reg.Uninstall(ctx, id, false, "owner"); err != nil {
		t.Fatal(err)
	}
	if got := reg.SnapshotExact(id); got == nil || got.Record.Source != extension.SourceBuiltin || got.Record.Enabled || got.Problem != "" {
		t.Fatal("explicit purge failed to restore a clean, stopped built-in")
	}
}
