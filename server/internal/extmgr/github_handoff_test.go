//go:build !persona_without_github && !persona_core_only

package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gh "github.com/nwverse/persona/server/extensions/github"
	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector/proc"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/githubwire"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/subscriptions"
)

// TestMain re-executes the registered program over real stdio. Only the
// test binary redirects upstream requests. Production has no API override.
type githubFixtureTransport struct{ host string }

func (f githubFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != "api.github.com" || !strings.HasPrefix(f.host, "127.0.0.1:") {
		return nil, errors.New("unexpected fixture destination")
	}
	req := r.Clone(r.Context())
	req.URL.Scheme, req.URL.Host = "http", f.host
	req.Header.Set("X-Test-Process", fmt.Sprint(os.Getpid()))
	return (&http.Transport{DisableKeepAlives: true}).RoundTrip(req)
}

func githubMarketManifest() []byte {
	return bytes.Replace(gh.Manifest, []byte("1.0.0"), []byte("2.0.0"), 1)
}

func init() {
	if len(os.Args) > 1 && os.Args[1] == "github" {
		target, _ := os.ReadFile(filepath.Join(os.Getenv("PERSONA_PLUGIN_DATA"), "fixture"))
		http.DefaultTransport = githubFixtureTransport{string(target)}
		if len(os.Args) == 3 && os.Args[2] == "2.0.0" {
			gh.Manifest = githubMarketManifest()
		}
	}
}

func TestGitHubStandardHandoffPostgres(t *testing.T) {
	ctx := t.Context()
	const id = githubwire.ID
	const head = "0123456789abcdef0123456789abcdef01234567"
	store := isolatedExtensionStore(t)
	var posts, polls atomic.Int32
	var readOnly atomic.Bool
	started, drained := make(chan struct{}), make(chan struct{})
	var firstPID atomic.Value
	now := time.Now().UTC().Truncate(time.Second)
	at := now.Format(time.RFC3339)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The host discovers local services by probing their root paths.
		if r.URL.Path == "/" && r.Header.Get("X-Test-Process") == "" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer synthetic-grant" {
			t.Errorf("lost the selected credential on %s", r.URL.Path)
			w.WriteHeader(401)
			return
		}
		switch {
		case r.URL.Path == "/user":
			scope := "repo"
			if readOnly.Load() {
				scope = "notifications"
			}
			w.Header().Set("X-OAuth-Scopes", scope)
			fmt.Fprint(w, `{"login":"tester"}`)
		case r.URL.Path == "/notifications":
			if polls.Add(1) == 1 {
				firstPID.Store(r.Header.Get("X-Test-Process"))
				close(started)
				select {
				case <-r.Context().Done():
				case <-ctx.Done():
				}
				close(drained)
				return
			}
			select {
			case <-drained:
			default:
				t.Error("new poll before the first watcher drained")
			}
			if r.Header.Get("X-Test-Process") == firstPID.Load() {
				t.Error("old process polled again")
			}
			note := fmt.Sprintf(`{"id":"71","reason":"mention","updated_at":%q,"subject":{"type":"Issue","title":"Update","url":"https://api.github.com/repos/example/repo/issues/71"},"repository":{"full_name":"example/repo"}}`, at)
			fmt.Fprintf(w, "[%s,%s]", note, note)
		case r.URL.Path == "/repos/example/repo/issues/71":
			fmt.Fprint(w, `{"state":"open","comments":1}`)
		case r.URL.Path == "/repos/example/repo/issues/71/comments":
			fmt.Fprintf(w, `[{"id":2,"user":{"login":"other"},"body":"New","created_at":%q}]`, at)
		case r.URL.Path == "/search/issues":
			fmt.Fprintf(w, `{"total_count":1,"items":[{"number":12,"title":"Example change","state":"open","user":{"login":"tester"},"body":"Example text","html_url":"https://github.com/example/repo/issues/12","repository_url":"https://api.github.com/repos/example/repo","created_at":%q,"updated_at":%q}]}`, at, at)
		case r.Method == "POST":
			posts.Add(1)
			if strings.HasSuffix(r.URL.Path, "/reviews") {
				fmt.Fprint(w, `{"id":`)
				return
			}
			fmt.Fprint(w, `{"id":3000000001,"html_url":"https://github.com/example/repo/issues/12"}`)
		case r.URL.Path == "/repos/example/repo/issues/12":
			fmt.Fprint(w, `{"number":12,"title":"Example change","state":"open"}`)
		case r.URL.Path == "/repos/example/repo/pulls/12":
			fmt.Fprint(w, `{"head":{"sha":"`+head+`"}}`)
		case strings.HasSuffix(r.URL.Path, "/check-runs"):
			fmt.Fprint(w, `{"total_count":1,"check_runs":[{"id":1,"name":"lint","status":"completed","conclusion":"failure"}]}`)
		case strings.HasSuffix(r.URL.Path, "/status"):
			fmt.Fprint(w, `{"total_count":1,"statuses":[{"context":"preview","state":"pending"}]}`)
		default:
			fmt.Fprint(w, `[]`)
		}
	}))
	t.Cleanup(upstream.Close)
	h := newTestManagerWithModules(t, moduleswitch.Set{})
	h.store, h.opts.Store = store, store
	h.ctx = ctx
	data := filepath.Join(extensionsRoot(h.cfg.dir, h.logf), "data", id)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(data, 0700))
	must(os.WriteFile(filepath.Join(data, "fixture"), []byte(upstream.Listener.Addr().String()), 0600))
	must(h.secretsFor(id).Save(ctx, []byte(`{"token":"synthetic-grant","account":{"login":"tester","epoch":7},"inbox_messages":{"example/repo#12":{"last":"previous#7","seen":"`+at+`"}}}`)))
	must(store.PutSetting(ctx, githubAuthKey, githubAuth{Source: "device"}))
	must(store.PutSetting(ctx, connectorSettingsKey, connectorSettings{Archive: map[string]bool{id: true}, Options: map[string]json.RawMessage{id: json.RawMessage(`{"ci":"mine","muted_repos":["example/muted"]}`)}}))
	clock := &stepClock{t: now}
	start := func(m *Manager) {
		m.cfg.GitHub = &githubwire.Config{Auth: githubwire.AuthConfig{Host: "github.com", FromMachine: "unselected"}}
		m.connectors = m.newConnectors(nil)
		m.extensions = newExtensionsWith(m.cfg.dir, nil, m.logf, m)
		m.extensions.sandboxes.noDefault = true
		m.startTokenRecord(ctx)
		m.startConnectors(ctx)
		subOpts := m.subscriptionOptions(subscriptions.NewDBStore(store))
		subOpts.Clock = clock
		m.subs = subscriptions.New(subOpts)
	}
	stop := func(m *Manager) {
		m.extensions.ops.wg.Wait()
		m.connectors.Stop()
		if hp := m.extensions.get(id); hp != nil {
			hp.stop()
		}
	}
	start(h)
	t.Cleanup(func() { stop(h) })
	reg := h.extensions.reg
	builtin := reg.SnapshotExact(id)
	if builtin == nil || !reg.CanHandoffBuiltin(id) || !builtin.Record.Enabled || builtin.Problem != "" {
		t.Fatal("missing enabled built-in")
	}
	var subID, inboxLast string
	cursor := fmt.Sprintf(`{"since":%q,"threads":{"example/repo#5":%q},"rechecked":true}`, now.Add(-time.Hour).Format(time.RFC3339), at)
	check := func(source, version string) *proc.Conn {
		t.Helper()
		row := reg.SnapshotExact(id)
		if row == nil {
			t.Fatal("installation missing")
		}
		if row.Record.Source != source || row.Record.Version != version || row.Record.StorageKey() != id || row.Record.InstalledAt.UnixMicro() != builtin.Record.InstalledAt.UnixMicro() {
			t.Fatalf("expected %s %s installed at %v, got %s %s installed at %v", source, version, builtin.Record.InstalledAt, row.Record.Source, row.Record.Version, row.Record.InstalledAt)
		}
		if row.Record.SupersedesPackage() || row.Record.VerifiedBuiltinPredecessor() != (source == extension.SourceInstalled) || githubInstall(row) != id {
			t.Fatalf("%s %s lost the original built-in installation identity", source, version)
		}
		c := h.githubExtension()
		if c == nil {
			t.Fatalf("missing %s connector: %+v", source, h.extensions.get(id))
		}
		waitLong(t, source+" account and tools", func() bool {
			return c.Status(ctx).Account == "tester" && h.connectors.Offers("github_search") && h.connectors.Offers("github_comment") != readOnly.Load()
		})
		who, ok := c.ExtensionIdentity()
		if !ok || who.Source != source || who.Version != version {
			t.Fatalf("unexpected worker %+v", who)
		}
		code, out := call(t, h.routes(), "GET", "/api/v1/connectors/github/auth", h.cfg.Token, "")
		if code != 200 || out["source"] != "device" {
			t.Fatalf("auth route: %d, %v", code, out)
		}
		auth, err := c.Auth(ctx)
		must(err)
		if auth.Source != "device" || !bytes.Contains(c.Options(), []byte("example/muted")) {
			t.Fatalf("source=%+v options=%s", auth, c.Options())
		}
		if subID != "" {
			waitLong(t, "Inbox replay", func() bool {
				rows, err := c.Collect(ctx)
				return err == nil && len(rows) == 1 && rows[0].Thread == "example/repo#71" && rows[0].Last != ""
			})
			rows, err := c.Collect(ctx)
			must(err)
			if inboxLast == "" {
				inboxLast = rows[0].Last
			}
			if inboxLast != rows[0].Last || !strings.HasSuffix(inboxLast, "#7") {
				t.Fatalf("replayed Inbox item changed: %q", rows[0].Last)
			}
		}
		raw, err := h.secretsFor(id).Load(ctx)
		must(err)
		if !bytes.Contains(raw, []byte("previous#7")) || !bytes.Contains(raw, []byte("synthetic-grant")) {
			t.Fatal("lost checkpoint")
		}
		s, _, available, err := h.PRChecks(ctx, "example/repo", 12)
		if err != nil || !available || s.Head != head || s.Count != 2 || !s.Pending || len(s.Failures) != 1 {
			t.Fatalf("snapshot=%+v available=%v err=%v", s, available, err)
		}
		text, err := c.Call(ctx, "github_search", json.RawMessage(`{"query":"repo:example/repo"}`))
		must(err)
		if !strings.Contains(text, "Example change") {
			t.Fatal(text)
		}
		want := 0
		if subID == "" {
			want = 1
		}
		archive, err := h.kbArchive(ctx, id)
		must(err)
		batches, next, _, err := archive.Changes(ctx, cursor, 20)
		must(err)
		if !strings.Contains(next, "example/repo#5") || !strings.Contains(next, "example/repo#12") || len(batches) != want {
			t.Fatalf("archive %d batches: %s", len(batches), next)
		}
		cursor = next
		if subID == "" {
			var input subscriptions.CreateRequest
			must(json.Unmarshal([]byte(`{"connector":"github","source":"github","label":"Issues","recipe":{"mode":"items","tool":"search","args":{"query":"repo:example/repo"},"fields":{"id":"$.id","title":"$.title","sender":"$.author","time":"$.time","body":"$.body","link":"$.link"},"kind":"sub_update","group_by":"thread"}}`), &input))
			actor := subscriptions.Actor{ID: "dev_phone"}
			sub, err := h.subs.Create(ctx, input, actor)
			must(err)
			on := true
			_, err = h.subs.Update(ctx, sub.ID, subscriptions.Patch{Revision: sub.Revision, ToInbox: &on}, actor)
			must(err)
			subID = sub.ID
		}
		clock.advance(time.Hour)
		h.subs.RunDue(ctx)
		_, runs, err := h.subs.Get(ctx, subID)
		must(err)
		if len(runs) == 0 || runs[0].New != want || runs[0].Count != 1 || runs[0].Error != nil {
			t.Fatalf("runs: %+v", runs)
		}
		sources, err := h.subs.InboxSources(ctx)
		must(err)
		if len(sources) != 1 || len(sources[0].Things) == 0 || sources[0].ID != subID {
			t.Fatalf("missing subscription %q", subID)
		}
		count := 0
		for _, thing := range sources[0].Things {
			if strings.HasSuffix(thing.Thread, "example/repo#12") {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("got %d copies of the same event", count)
		}
		return c
	}
	first := check(extension.SourceBuiltin, "1.0.0")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("missing in-flight poll")
	}
	dir := t.TempDir()
	must(os.WriteFile(filepath.Join(dir, extension.ManifestFile), githubMarketManifest(), 0644))
	must(os.Mkdir(filepath.Join(dir, "bin"), 0755))
	for _, target := range []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64"} {
		must(os.WriteFile(filepath.Join(dir, "bin", "github-"+target), []byte(fmt.Sprintf("#!/bin/sh\nexec %q github 2.0.0\n", selfExecutable())), 0755))
	}
	if _, err := reg.Preview(ctx, "dir:"+dir, id); err == nil {
		t.Fatal("unsigned handoff")
	}
	mid := stageOfficialVoice(t, h, deviceToken("dev_phone", roleFull), dir)
	rec, entry, err := h.marketEntry(mid, id)
	must(err)
	badSigner := rec
	badSigner.Signature.KeyID = "wrong-key"
	if h.builtinMarketUpgrade(badSigner, entry) {
		t.Fatal("accepted an unverified signature")
	}
	other := rec
	other.Spec = "github:example/unofficial"
	if h.builtinMarketUpgrade(other, entry) {
		t.Fatal("accepted the same name from a private market")
	}
	extra := *entry
	extra.Parsed, err = extension.Parse(githubMarketManifest())
	must(err)
	extra.Parsed.Permissions.HubAPI = true
	if h.builtinMarketUpgrade(rec, &extra) {
		t.Fatal("granted additional API access")
	}
	market, err := h.market(rec)
	must(err)
	upgrade := func() {
		t.Helper()
		if !h.builtinMarketUpgrade(rec, entry) {
			t.Fatal("no official upgrade")
		}
		preview, err := reg.PreviewMarket(ctx, market, mid, entry, id)
		must(err)
		row, err := reg.UpgradePlan(ctx, id, preview.ID, preview.Digest, nil, "test")
		must(err)
		if !row.Record.VerifiedBuiltinPredecessor() {
			t.Fatal("missing verified predecessor")
		}
	}
	upgrade()
	select {
	case <-drained:
	case <-time.After(5 * time.Second):
		t.Fatal("old watcher was not drained")
	}
	second := check(extension.SourceInstalled, "2.0.0")
	checkModuleConnectorCatalog(t, h, id, extension.SourceInstalled)
	installed := reg.SnapshotExact(id)
	attached := installed.Record
	attached.Remote = &extension.Remote{Package: true, RPCSocket: "/run/github.sock"}
	if !officialPackage(attached, h.marketSpec) || h.trustedGitHub(attached, installed.Full) {
		t.Fatal("an attached official package must retain its provenance without receiving GitHub credentials")
	}
	for _, alter := range []func(*extension.Record){
		func(r *extension.Record) { r.MarketKey = "untrusted" },
		func(r *extension.Record) { r.Origin = "dir:github" },
		func(r *extension.Record) { r.Granted.GhLogin = false },
	} {
		r := installed.Record
		alter(&r)
		if h.trustedGitHub(r, installed.Full) {
			t.Fatal("accepted an untrusted or ungranted connector")
		}
	}
	if _, err := first.Auth(ctx); err == nil {
		t.Fatal("retired built-in still served calls")
	}
	var op approval.Operation
	var card proto.Interaction
	h.opts.AskPrepared = func(_ context.Context, ix proto.Interaction, pending approval.Operation) (approval.Outcome, error) {
		card, op = ix, pending
		return approval.Outcome{Clarifying: true, Text: approval.WaitingText}, nil
	}
	approve := func(name string, revoke bool) {
		t.Helper()
		before := posts.Load()
		card, op = proto.Interaction{}, approval.Operation{}
		res := h.callConnector(ctx, asker{machine: "box", session: "conv1"}, name, json.RawMessage(`{"repo":"example/repo","number":12,"body":"Looks good","event":"COMMENT"}`))
		if res.IsError || card.ToolName != name || op.Durable == nil || posts.Load() != before {
			t.Fatalf("gate: %+v, %+v", res, card)
		}
		yes := true
		answer := proto.Resolution{Allow: &yes}
		readOnly.Store(revoke)
		_, err := op.Apply(ctx, answer)
		if revoke {
			if err == nil || posts.Load() != before {
				t.Fatal("approved after write scope revoked")
			}
			readOnly.Store(false)
			return
		}
		if (err == nil) != (name == "github_comment") {
			t.Fatalf("approval: %v", err)
		}
		if _, err = op.Apply(ctx, answer); !errors.Is(err, approval.ErrNotApplied) || posts.Load() != before+1 {
			t.Fatalf("repeated write: %v", err)
		}
	}
	approve("github_comment", false)
	approved := card.ID
	approve("github_review", false)
	approve("github_comment", true)
	// Rebuild both registries and the subscription service over the same sealed store.
	// The manager starts with the module off and restores the installed successor live.
	stop(h)
	fresh := newTestManagerWithModules(t, moduleswitch.Off(id))
	fresh.ctx, fresh.cfg.dir, fresh.secret, fresh.store, fresh.opts.Store = ctx, h.cfg.dir, h.secret, store, store
	h = fresh
	start(h)
	reg = h.extensions.reg
	if h.githubExtension() != nil || !reg.ModuleHeld(id) {
		t.Fatal("dormant installation started a worker")
	}
	if row := capabilityExtensionAt(t, h, id); !row.Dormant || !row.ReadOnly || row.Availability.State != assistantwire.IntegrationStateModuleOff {
		t.Fatalf("expected the dormant package to be read-only: %+v", row)
	}
	h.SyncModules(moduleswitch.Set{})
	check(extension.SourceInstalled, "2.0.0")
	checkModuleConnectorCatalog(t, h, id, extension.SourceInstalled)
	_, err = reg.Rollback(ctx, id, "test")
	must(err)
	check(extension.SourceBuiltin, "1.0.0")
	checkModuleConnectorCatalog(t, h, id, extension.SourceBuiltin)
	if _, err := second.Auth(ctx); err == nil {
		t.Fatal("retired package still served calls")
	}
	rows, _, err := store.SentAsUsers(ctx, 0, 10, id)
	must(err)
	if len(rows) != 1 || rows[0].MessageRef != "3000000001" || objectOf(t, rows[0].LetThrough)["interaction_id"] != approved {
		t.Fatalf("audit: %+v", rows)
	}
	upgrade()
	check(extension.SourceInstalled, "2.0.0")
	must(reg.SetEnabled(ctx, id, false, "test"))
	if h.connectors.Get(id) != nil {
		t.Fatal("disabled installation revived a worker")
	}
	must(reg.SetEnabled(ctx, id, true, "test"))
	check(extension.SourceInstalled, "2.0.0")
	must(reg.Uninstall(ctx, id, true, "test"))
	if h.connectors.Get(id) != nil {
		t.Fatal("retained uninstall revived a worker")
	}
	must(reg.SetEnabled(ctx, id, true, "test"))
	builtin = reg.SnapshotExact(id)
	readOnly.Store(true)
	check(extension.SourceBuiltin, "1.0.0")
	// Switching away from a device grant deletes only the token. A
	// computer's token stays on its side of the sealed checkpoint.
	devices := &mockTokenDevices{online: true, token: "synthetic-grant"}
	m := newMachine(h, MachineConfig{ID: "box", Kind: "local"})
	m.peer, m.online = devicesPeer{d: devices, id: "box"}, true
	h.byID["box"] = m
	code, out := call(t, h.routes(), "PUT", "/api/v1/connectors/github/auth", h.cfg.Token, `{"source":"machine","machine":"box"}`)
	if code != 200 || out["machine"] != "box" {
		t.Fatalf("machine choice: %d %v", code, out)
	}
	upgrade()
	machine := h.githubExtension()
	waitLong(t, "selected computer", func() bool { return machine != nil && machine.Status(ctx).Account == "tester" })
	auth, err := machine.Auth(ctx)
	must(err)
	sealed, err := h.secretsFor(id).Load(ctx)
	must(err)
	if auth.Source != "machine" || auth.Machine != "box" || bytes.Contains(sealed, []byte("synthetic-grant")) || !bytes.Contains(sealed, []byte("previous#7")) || h.connectors.Offers("github_comment") {
		t.Fatal("machine source or read-only access did not survive upgrade")
	}
	if polls.Load() < 2 {
		t.Fatal("the watcher never polled")
	}
	var leaked bool
	must(store.QueryRow(ctx, `SELECT EXISTS (SELECT FROM settings WHERE value::text LIKE $1 UNION ALL SELECT FROM plugins WHERE config::text LIKE $1 UNION ALL SELECT FROM extension_storage_spaces WHERE state::text LIKE $1)`, "%synthetic-grant%").Scan(&leaked))
	if leaked {
		t.Fatal("credential in settings")
	}
}

// A first startup with the module off has no active installation to migrate.
// A live enable must adopt the configured host before it releases the worker.
func TestGitHubFirstEnableAfterDormantStartupPostgres(t *testing.T) {
	ctx := t.Context()
	h := newTestManagerWithModules(t, moduleswitch.Off(githubwire.ID))
	store := isolatedExtensionStore(t)
	h.ctx, h.store, h.opts.Store = ctx, store, store
	h.cfg.GitHub = &githubwire.Config{Auth: githubwire.AuthConfig{Host: "git.example.org"}}
	if err := store.PutSetting(ctx, connectorSettingsKey, connectorSettings{Switch: map[string]bool{githubwire.ID: false}}); err != nil {
		t.Fatal(err)
	}
	h.connectors = h.newConnectors(nil)
	h.extensions = newExtensionsWith(h.cfg.dir, nil, h.logf, h)
	h.startConnectors(ctx)
	t.Cleanup(h.connectors.Stop)
	if h.githubExtension() != nil {
		t.Fatal("dormant module started")
	}
	h.SyncModules(moduleswitch.Set{})
	c := h.githubExtension()
	if c == nil || h.connectors.Enabled(githubwire.ID) {
		t.Fatal("saved connector switch was lost")
	}
	if host, _ := h.githubExtensionSettings(); host != "git.example.org" {
		t.Fatalf("first enable uses host %q", host)
	}
	h.SyncModules(moduleswitch.Off(githubwire.ID))
	if h.connectors.Get(githubwire.ID) != nil {
		t.Fatal("module switch left a worker behind")
	}
}
