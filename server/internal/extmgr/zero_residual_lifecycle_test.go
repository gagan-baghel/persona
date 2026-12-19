package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/proto"
)

func lifecyclePackage(t *testing.T) string {
	t.Helper()
	dir, calls := schedulePackageDir(t, "lifecycle", "1.0.0", `[]`)
	mustWrite(t, filepath.Join(dir, extension.ManifestFile), fmt.Sprintf(`{
		"manifest_version":1,"id":"lifecycle","name":"Lifecycle","version":"1.0.0",
		"engines":{"extension_protocol":1},"activation_events":["on_startup","on_call"],
		"runtime":{"command":{%q:"schedule"},"env":{"SCHEDULE_FIXTURE_ID":"lifecycle","SCHEDULE_FIXTURE_CALLS":%q}},
		"node":{"command":{"linux-amd64":"schedule"},"machines":"computers","secrets":["api_key"]},
		"configuration":{"type":"object","properties":{"label":{"type":"string"},
			"computers":{"type":"array","items":{"type":"string","format":"machine","x-os":["linux"]}}}},
		"secrets":[{"name":"api_key","title":"Key"}],
		"contributes":{
			"ui":[{"id":"home","title":"Home","placement":"nav_page"},
				{"id":"today","title":"Today","placement":"widget","families":["small"],"opens":"home"}],
			"mcp_tools":[{"id":"lifecycle_read","description":"Read notes.","access":"read","input_schema":{"type":"object","properties":{}}}],
			"prompt_sections":[{"id":"notes","files":{"en":"notes.md"},"tools":["lifecycle_read"]}],
			"schedules":[{"id":"daily","title":"Daily","every_minutes":15}]
		}}`, runtime.GOOS+"-"+runtime.GOARCH, calls))
	mustWrite(t, filepath.Join(dir, "notes.md"), "Lifecycle instructions.\n")
	return dir
}

func TestZeroResidualLifecycle(t *testing.T) {
	t.Run("uninstall", func(t *testing.T) { checkZeroResidualLifecycle(t, false) })
	t.Run("purge", func(t *testing.T) { checkZeroResidualLifecycle(t, true) })
}

func TestZeroResidualManagedSecretsPostgres(t *testing.T) {
	for _, keep := range []bool{true, false} {
		t.Run(fmt.Sprintf("keep=%t", keep), func(t *testing.T) {
			ctx := t.Context()
			database := isolatedExtensionStore(t)
			manager, process := managedProcess(t, database)
			if _, err := manager.secret.Key(); err != nil {
				t.Fatal(err)
			}
			if err := storageProcessCall(t, process, "secrets.put", wire.SecretsPutParams{Key: "vault_key", Value: "lifecycle-fixture"}, nil); err != nil {
				t.Fatal(err)
			}
			const id = "fixture-storage"
			check := func(active, retained int) {
				t.Helper()
				var live, kept int
				if err := database.QueryRow(ctx, `SELECT (SELECT count(*) FROM extension_secrets WHERE plugin=$1),
					(SELECT count(*) FROM extension_retained_secrets WHERE plugin=$1)`, id).Scan(&live, &kept); err != nil || live != active || kept != retained {
					t.Fatalf("managed rows active=%d, retained=%d: %v", live, kept, err)
				}
			}
			registry := manager.extensions.reg
			if err := registry.SetEnabled(ctx, id, false, "owner"); err != nil {
				t.Fatal(err)
			}
			if process.Ready() {
				t.Fatal("disabled program still ready")
			}
			check(1, 0)
			if err := registry.Uninstall(ctx, id, keep, "owner"); err != nil {
				t.Fatal(err)
			}
			if keep {
				check(0, 1)
				if err := registry.PurgeRetained(ctx, id, "owner"); err != nil {
					t.Fatal(err)
				}
			}
			check(0, 0)
		})
	}
}

func checkZeroResidualLifecycle(t *testing.T, purge bool) {
	t.Helper()
	ctx := t.Context()
	manager, store := extensionTestHub(t)
	var refresh atomic.Int32
	manager.opts.MCPToolsChanged = func() { refresh.Add(1) }
	scheduler, schedules, clock := newTestScheduleScheduler(t, manager)
	key := scheduleKey("lifecycle", "daily")
	_, seen := extensionNodeMachine(t, manager, "box", "linux", "amd64", false)
	plugins := manager.extensions
	reg := plugins.reg
	const id = "lifecycle"
	dir := lifecyclePackage(t)
	installForTest(t, manager, dir)
	if err := plugins.allowHost(ctx, reg.Snapshot(id), "feeds.example.org", "test"); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetSecret(ctx, id, "api_key", "fixture", "test"); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetConfig(ctx, id, []byte(`{"label":"Notes","computers":["box"]}`), "test"); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(reg.DataDir(id), "notes")
	mustWrite(t, file, "saved")
	before := reg.Snapshot(id).Record
	check := func(active, installed bool, offset int) {
		t.Helper()
		if active {
			if err := plugins.get(id).proc.Wait(ctx); err != nil {
				t.Fatal(err)
			}
			scheduler.reconcile(ctx)
		} else {
			if current := plugins.get(id); current != nil && current.proc != nil {
				t.Fatal("program still published")
			}
			clock.advance(time.Hour)
			scheduler.runDue(ctx)
			scheduler.waitRuns()
			if _, err := os.Stat(filepath.Join(dir, "schedule-calls")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("inactive schedule dispatched: %v", err)
			}
		}
		row, exists := scheduleRowMap(t, schedules)[key]
		if exists != installed || (exists && row.PausedAt.IsZero()) != active {
			t.Fatalf("schedule: active=%v installed=%v row=%+v", active, installed, row)
		}
		nav := slices.ContainsFunc(plugins.uiPlaces("nav_page", "", "", ""), func(place UIPlace) bool { return place.Extension == id })
		widget := slices.ContainsFunc(plugins.widgetPlaces(""), func(place WidgetPlace) bool { return place.Extension == id })
		tool := manager.ExtensionAssistantTool("lifecycle_read")
		prompt := strings.Contains(plugins.extensionInstructions(ctx, ""), "Lifecycle instructions.")
		if nav != active || widget != active || tool != active || prompt != active || refresh.Swap(0) == 0 {
			t.Fatalf("active=%v navigation=%v widget=%v tool=%v prompt=%v", active, nav, widget, tool, prompt)
		}
		waitLong(t, "registry-triggered node sync", func() bool {
			for _, call := range seen()[offset:] {
				if call.Method != "plugin.node.sync" {
					continue
				}
				var sync proto.PluginNodeSync
				if err := json.Unmarshal(must(json.Marshal(call.Params)), &sync); err != nil {
					t.Fatal(err)
				}
				runs := slices.ContainsFunc(sync.Programs, func(program proto.PluginNodeProgram) bool { return program.ID == id })
				if runs == active && slices.Contains(sync.Installed, id) == installed {
					return true
				}
			}
			return false
		})
		if active {
			waitLong(t, "node program started", func() bool {
				states := plugins.nodes.views(id)
				return len(states) == 1 && states[0].State == "running"
			})
		} else {
			manager.NodeEvent("box", "plugin.node.state", json.RawMessage(`{"id":"lifecycle","version":"1.0.0","state":"running"}`))
			if got := plugins.nodes.views(id); len(got) != 0 {
				t.Fatalf("inactive node states=%+v", got)
			}
		}
		data, err := os.ReadFile(file)
		if purge && !installed {
			if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("business data after purge: %v", err)
			}
		} else if err != nil || string(data) != "saved" {
			t.Fatalf("business data: %q %v", data, err)
		}
		secrets, err := store.ExtensionSecrets(ctx, id)
		if (len(plugins.ownerHosts(id)) != 0) != installed {
			t.Fatalf("installed=%v owner-approved destinations=%v", installed, plugins.ownerHosts(id))
		}
		if err != nil || (len(secrets) != 0) != installed {
			t.Fatalf("installed=%v secret count=%d err=%v", installed, len(secrets), err)
		}
	}
	check(true, true, 0)
	for _, enabled := range []bool{false, true} {
		offset := len(seen())
		withNodeSyncsHeld(manager, "box", func() {
			previous := plugins.get(id).proc
			if err := reg.SetEnabled(ctx, id, enabled, "test"); err != nil {
				t.Fatal(err)
			}
			if !enabled && (previous.Ready() || len(plugins.nodes.views(id)) != 0) {
				t.Fatal("runtime or node state still active before sync")
			}
		})
		check(enabled, true, offset)
		if current := reg.Snapshot(id).Record; current.GrantedDigest != before.GrantedDigest || !sameValue(current.Config, before.Config) {
			t.Fatal("switch changed consent or preferences")
		}
	}
	offset := len(seen())
	path := "/api/v1/extensions/lifecycle/-/"
	if purge {
		path += "?keep_data=0"
	}
	previous := plugins.get(id).proc
	if code, out := call(t, manager.routes(), "DELETE", path, manager.cfg.Token, ""); code != 200 {
		t.Fatal(code, out)
	}
	if previous.Ready() || len(plugins.nodes.views(id)) != 0 {
		t.Fatal("runtime or node state still active after uninstall")
	}
	check(false, false, offset)
	if reg.Get(id) != nil || len(store.rows) != 0 {
		t.Fatal("installation grants survived removal")
	}
}

func TestUninstallDataIntent(t *testing.T) {
	for _, test := range []struct {
		name, query, adminBody string
		status                 int
		purge                  bool
	}{
		{"default", "", "", 200, false},
		{"keep", "?keep_data=true", "", 200, false},
		{"purge", "?keep_data=0", "", 200, true},
		{"invalid", "?keep_data=no", "", 400, false},
		{"ambiguous", "?keep_data=0&keep_data=1", "", 400, false},
		{"admin-default", "", `{}`, 200, false},
		{"admin-null", "", `{"keep_data":null}`, 200, false},
		{"admin-purge", "", `{"keep_data":false}`, 200, true},
		{"admin-invalid", "", `{"keep_data":"false"}`, 400, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			manager, _ := extensionTestHub(t)
			installForTest(t, manager, bundleGraphPackage(t, "intent", "1.0.0"))
			reg := manager.extensions.reg
			file := filepath.Join(reg.DataDir("intent"), "notes")
			mustWrite(t, file, "saved")
			var code int
			if test.adminBody != "" {
				code, _ = adminCall(t, adminRoutes(manager), "DELETE", "/api/v1/admin/extensions/intent", test.adminBody)
			} else {
				code, _ = call(t, manager.routes(), "DELETE", "/api/v1/extensions/intent/-/"+test.query, manager.cfg.Token, "")
			}
			if code != test.status || (reg.Get("intent") == nil) != (code == 200) {
				t.Fatalf("HTTP %d, expected %d and matching installation state", code, test.status)
			}
			if _, err := os.Stat(file); test.purge && !errors.Is(err, os.ErrNotExist) || !test.purge && err != nil {
				t.Fatalf("purge=%v, file stat: %v", test.purge, err)
			}
		})
	}
}

func isolatedExtensionStore(t *testing.T) *db.DB {
	t.Helper()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip(dbtest.Env + " not set")
	}
	ctx := t.Context()
	address, cleanup, err := dbtest.Own(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	store, err := db.Open(ctx, address, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	return store
}

// recycledExtensionStore is a store like isolatedExtensionStore's for a test that changes rows but not the schema: a
// copy of a template migrated once per test binary (dbtest.Copy), given back when the test ends (dbtest.Return), which
// reuses it only once it finds it the same as a fresh copy. TestRetainedRecoveryPostgres's 20 subtests each created and
// migrated a database of their own, 18-27 s in all on the test machine (#31015).
func recycledExtensionStore(t *testing.T) *db.DB {
	t.Helper()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip(dbtest.Env + " not set")
	}
	ctx := t.Context()
	extensionTemplate.Lock()
	if extensionTemplate.name == "" {
		address, err := dbtest.Template(ctx, base)
		if err != nil {
			extensionTemplate.Unlock()
			t.Fatal(err)
		}
		migrated, err := db.Open(ctx, address, db.ManagerSet)
		if err != nil {
			extensionTemplate.Unlock()
			t.Fatal(err)
		}
		migrated.Close()
		extensionTemplate.name = db.DatabaseName(address)
	}
	template := extensionTemplate.name
	extensionTemplate.Unlock()
	address, err := dbtest.Copy(ctx, base, template)
	if err != nil {
		t.Fatal(err)
	}
	store, err := db.Open(ctx, address, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	// Cleanups run last-registered first: the store closes before the database goes back.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := dbtest.Return(dbtest.ForTest(ctx, t.Name()), base, address); err != nil {
			t.Logf("dbtest: database not reused: %v", err)
		}
	})
	t.Cleanup(store.Close)
	return store
}

// extensionTemplate is recycledExtensionStore's template, migrated by the binary's first test that asks for it.
var extensionTemplate struct {
	sync.Mutex
	name string
}

func runRetentionCLI(t *testing.T, manager *Manager, args ...string) {
	t.Helper()
	server := httptest.NewServer(manager.routes())
	defer server.Close()
	home := t.TempDir()
	t.Setenv("PERSONA_HOME", home)
	t.Setenv("PERSONA_LISTEN", "")
	config, _ := json.Marshal(map[string]string{"listen": server.Listener.Addr().String(), "token": manager.cfg.Token})
	if err := os.WriteFile(filepath.Join(home, "hub.json"), config, 0600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := ExtensionCommand(t.Context(), args, strings.NewReader(""), &output, &output); err != nil {
		t.Fatalf("%v: %v: %s", args, err, &output)
	}
}

func TestRetainedRecoveryPostgres(t *testing.T) {
	for _, cohort := range []string{"disk", "minor", "major", "rebuilt"} {
		for _, action := range []string{"purge", "admin", "cli", "discard", "admin-discard"} {
			t.Run(cohort+"/"+action, func(t *testing.T) {
				testRetainedRecovery(t, cohort, action)
			})
		}
	}
}

func TestRetainedRecoveryBoundariesPostgres(t *testing.T) {
	ctx := t.Context()
	store := isolatedExtensionStore(t)
	manager := newTestManager(t)
	manager.store, manager.opts.Store = store, store
	startTestExtensions(t, manager)
	reg := manager.extensions.reg
	const id = "protected"
	dir := bundleGraphPackage(t, id, "1.0.0")
	installForTest(t, manager, dir)
	file := filepath.Join(reg.BackupDir(id), "snapshot")
	mustWrite(t, file, "kept")
	if err := reg.PurgeRetained(ctx, id, "owner"); !errors.Is(err, extension.ErrIdentity) {
		t.Fatalf("purged an installed extension: %v", err)
	}
	if err := reg.Uninstall(ctx, id, true, "owner"); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", ".", "..", "../backups/" + id, "other/../" + id, `..\protected`, "/" + id} {
		if err := reg.PurgeRetained(ctx, invalid, "owner"); !errors.Is(err, extension.ErrIdentity) {
			t.Fatalf("unsafe id %q: %v", invalid, err)
		}
	}
	mustWrite(t, filepath.Join(dir, "rebuilt"), "new")
	preview, err := reg.Preview(ctx, "dir:"+dir, "")
	if err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/extensions/-/install"
	body := fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, preview.ID, preview.Digest)
	stale := extension.WithInstallConsent(ctx, extension.PreviewRef{PreviewID: "other", Digest: preview.Digest, DiscardRetained: true})
	if _, err := reg.InstallPlan(stale, preview.ID, preview.Digest, nil, "owner"); err == nil {
		t.Fatal("accepted discard consent for another preview")
	}
	for _, query := range []string{"?discard_retained=0&discard_retained=1", "?discard_retained=yes"} {
		if code, _ := call(t, manager.routes(), "POST", path+query, manager.cfg.Token, body); code != 400 {
			t.Fatalf("ambiguous discard %s: %d", query, code)
		}
	}
	guard := func(query string) {
		t.Helper()
		if err := store.Transaction(ctx, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, query)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	guard(`ALTER TABLE plugins ADD CONSTRAINT refuse_reinstall CHECK (id <> 'protected')`)
	if code, out := adminCall(t, adminRoutes(manager), "POST", "/api/v1/admin/extensions/install?discard_retained=1", body); code != 400 || reg.Get(id) != nil {
		t.Fatalf("rejected write: %d %v", code, out)
	}
	guard(`ALTER TABLE plugins DROP CONSTRAINT refuse_reinstall`)
	var found bool
	if err := store.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM extension_retained_settings WHERE extension_key=$1)`, id).Scan(&found); err != nil || !found {
		t.Fatal("rejected install lost settings", err)
	}
	if raw, err := os.ReadFile(file); err != nil || string(raw) != "kept" {
		t.Fatal("rejected install lost backup", err)
	}
	runRetentionCLI(t, manager, "install", dir, "--yes", "--discard-retained")
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) || reg.Get(id) == nil {
		t.Fatalf("CLI clean install: %v", err)
	}
	mustWrite(t, filepath.Join(reg.BackupDir("orphan"), "old"), "snapshot")
	if code, out := adminCall(t, adminRoutes(manager), "DELETE", "/api/v1/admin/extensions/orphan?keep_data=0", ""); code != 200 {
		t.Fatal(code, out)
	}
}

func testRetainedRecovery(t *testing.T, cohort, action string) {
	ctx := t.Context()
	store := recycledExtensionStore(t)
	manager := newTestManager(t)
	manager.store, manager.opts.Store = store, store
	startTestExtensions(t, manager)
	reg := manager.extensions.reg
	const id = "recoverable"
	const remove = "/api/v1/extensions/" + id + "/-/"
	dir := bundleGraphPackage(t, id, "1.0.0")
	file := filepath.Join(reg.DataDir(id), "notes")
	backup := filepath.Join(reg.BackupDir(id), "snapshot")
	if cohort == "disk" || cohort == "major" {
		mustWrite(t, file, "saved")
		mustWrite(t, backup, "saved")
	}
	var preview *extension.Preview
	var err error
	if cohort == "major" || cohort == "minor" {
		old, next := "1.0.0", "2.0.0"
		if cohort == "minor" {
			old, next = "0.1.0", "0.2.0"
		}
		setVersion(t, dir, next)
		marketID := stageOfficialVoice(t, manager, deviceToken("dev_phone", roleFull), dir)
		record, entry, err := manager.marketEntry(marketID, id)
		if err != nil {
			t.Fatal(err)
		}
		market, err := manager.market(record)
		if err != nil {
			t.Fatal(err)
		}
		at := time.Now().UTC().Add(-time.Hour)
		previous := extension.Record{ID: id, Source: extension.SourceInstalled, Version: old, InstalledAt: at, UpdatedAt: at, Manifest: json.RawMessage(`{}`),
			Enabled: true, Granted: extension.Permissions{Storage: &extension.StoragePermission{Keys: []string{"state"}}},
			Origin: "market:" + marketID + "/" + id, MarketKey: extension.Official.SigningKey, Config: json.RawMessage(`{"label":"old"}`)}
		if err := store.PutExtension(ctx, previous); err != nil {
			t.Fatal(err)
		}
		if cohort == "major" {
			scope := extension.StorageScope{Plugin: id, PublicID: id, InstalledAt: at, UpdatedAt: at, Run: "old", Start: true, Granted: previous.Granted.Storage}
			if _, err := store.ExtensionStorage(ctx, scope, json.RawMessage(`{}`), func(data json.RawMessage, _ string) (json.RawMessage, any, bool, error) {
				return data, nil, false, nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		if err := store.DeleteExtensionRecordRetainingData(ctx, previous, true); err != nil {
			t.Fatal(err)
		}
		preview, err = reg.PreviewMarket(ctx, market, marketID, entry, "")
		if err != nil {
			t.Fatal(err)
		}
	} else {
		if cohort == "rebuilt" {
			installForTest(t, manager, dir)
			mustWrite(t, file, "saved")
			mustWrite(t, backup, "saved")
			if err := reg.Uninstall(ctx, id, true, "owner"); err != nil {
				t.Fatal(err)
			}
			mustWrite(t, filepath.Join(dir, "readme.txt"), "rebuilt")
		}
		preview, err = reg.Preview(ctx, "dir:"+dir, "")
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := reg.Install(ctx, preview.ID, preview.Digest, "owner"); !errors.Is(err, extension.ErrIdentity) || reg.Snapshot(id) != nil {
		t.Fatalf("unconfirmed install: %v", err)
	}
	if code, _ := call(t, manager.routes(), "DELETE", remove, manager.cfg.Token, ""); code != 404 {
		t.Fatalf("implicit purge: %d", code)
	}
	if cohort != "minor" {
		if raw, err := os.ReadFile(file); err != nil || string(raw) != "saved" {
			t.Fatal("failed install lost retained files", err)
		}
	}
	body := fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, preview.ID, preview.Digest)
	switch action {
	case "admin":
		if code, out := adminCall(t, adminRoutes(manager), "DELETE", "/api/v1/admin/extensions/"+id, `{"keep_data":false}`); code != 200 {
			t.Fatal(code, out)
		}
	case "purge":
		if code, out := call(t, manager.routes(), "DELETE", remove+"?keep_data=0", manager.cfg.Token, ""); code != 200 {
			t.Fatal(code, out)
		}
	case "cli":
		runRetentionCLI(t, manager, "uninstall", id, "--purge")
	case "admin-discard":
		confirmed := fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q,"discard_retained":true}`, preview.ID, preview.Digest)
		if code, out := adminCall(t, adminRoutes(manager), "POST", "/api/v1/admin/extensions/install", confirmed); code != 200 {
			t.Fatal(code, out)
		}
	case "discard":
		if code, _ := call(t, manager.routes(), "POST", "/api/v1/extensions/-/install?discard_retained=1", deviceToken("dev_phone", roleFull), body); code != 403 {
			t.Fatalf("device discard: %d", code)
		}
		if code, out := call(t, manager.routes(), "POST", "/api/v1/extensions/-/install?discard_retained=1", manager.cfg.Token, body); code != 200 {
			t.Fatal(code, out)
		}
	}
	if action != "discard" && action != "admin-discard" {
		if code, _ := call(t, manager.routes(), "DELETE", remove+"?keep_data=0", manager.cfg.Token, ""); code != 404 {
			t.Fatalf("second purge: %d", code)
		}
		if _, err := reg.Install(ctx, preview.ID, preview.Digest, "owner"); err != nil {
			t.Fatal(err)
		}
	}
	var retained int
	if err := store.QueryRow(ctx, `SELECT (SELECT count(*) FROM extension_retained_settings WHERE extension_key=$1) +
		(SELECT count(*) FROM extension_storage_spaces WHERE retained AND extension_key=$1)`, id).Scan(&retained); err != nil || retained != 0 {
		t.Fatal("retained database rows", retained, err)
	}
	for _, name := range []string{file, backup} {
		if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("retained file %s: %v", name, err)
		}
	}
	if fresh := reg.Snapshot(id); fresh == nil || !sameValue(fresh.Record.Config, []byte(`{}`)) {
		t.Fatal("fresh install inherited settings")
	}
}

func TestLifecycleReinstallPostgres(t *testing.T) {
	ctx := t.Context()
	store := isolatedExtensionStore(t)
	manager := newTestManager(t)
	manager.store = store
	startTestExtensions(t, manager)
	reg := manager.extensions.reg
	const id = "lifecycle"
	dir := lifecyclePackage(t)
	manifest, err := os.ReadFile(filepath.Join(dir, extension.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	installForTest(t, manager, dir)
	if err := reg.SetConfig(ctx, id, []byte(`{"label":"Notes","computers":["box"]}`), "test"); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetSecret(ctx, id, "api_key", "fixture", "test"); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(reg.DataDir(id), "notes")
	mustWrite(t, file, "saved")
	backup, _, err := reg.BackupData(id, "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	revision := db.DefaultExtensionTrustRevision
	if _, err := store.ReplaceExtensionTrust(ctx, id, "owner", []string{"health"}, "user", &revision); err != nil {
		t.Fatal(err)
	}
	checkTrust := func(granted bool) {
		t.Helper()
		all, err := store.ExtensionTrusts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		trust, exists := all[id]
		if exists != granted || granted && (trust.Trust != "owner" || !slices.Contains(trust.Categories, "health")) {
			t.Fatalf("granted=%v, trust=%+v", granted, trust)
		}
	}
	if err := reg.SetEnabled(ctx, id, false, "test"); err != nil {
		t.Fatal(err)
	}
	checkTrust(true)
	if code, out := adminCall(t, adminRoutes(manager), "DELETE", "/api/v1/admin/extensions/lifecycle", `{}`); code != 200 {
		t.Fatal(code, out)
	}
	checkTrust(false)
	if secrets, err := store.ExtensionSecrets(ctx, id); err != nil || len(secrets) != 0 {
		t.Fatalf("secrets after removal: %d, %v", len(secrets), err)
	}
	reinstall := func(source string, consent bool) error {
		preview, err := reg.Preview(ctx, "dir:"+source, "")
		if err != nil {
			return err
		}
		digest := preview.Digest
		if !consent {
			digest = ""
		}
		_, err = reg.Install(ctx, preview.ID, digest, "test")
		return err
	}
	if err := reinstall(lifecyclePackage(t), true); !errors.Is(err, extension.ErrIdentity) {
		t.Fatalf("changed origin: %v", err)
	}
	setVersion(t, dir, "2.0.0")
	if err := reinstall(dir, true); !errors.Is(err, extension.ErrIdentity) {
		t.Fatalf("incompatible version: %v", err)
	}
	mustWrite(t, filepath.Join(dir, extension.ManifestFile), string(manifest))
	mustWrite(t, filepath.Join(dir, "notes.md"), "Different package.")
	if err := reinstall(dir, true); !errors.Is(err, extension.ErrIdentity) {
		t.Fatalf("replaced unsigned package: %v", err)
	}
	mustWrite(t, filepath.Join(dir, "notes.md"), "Lifecycle instructions.\n")
	if err := reinstall(dir, false); err == nil {
		t.Fatal("reused consent")
	}
	if err := reinstall(dir, true); err != nil {
		t.Fatal(err)
	}
	checkTrust(false)
	if data, err := os.ReadFile(file); err != nil || string(data) != "saved" {
		t.Fatalf("business data: %q %v", data, err)
	}
	if got := reg.Snapshot(id).Record.Config; !sameValue(got, []byte(`{"label":"Notes"}`)) {
		t.Fatalf("restored unsafe choices or lost preference: %s", got)
	}
	if secrets, err := store.ExtensionSecrets(ctx, id); err != nil || len(secrets) != 0 {
		t.Fatalf("secrets after reinstall: %d, %v", len(secrets), err)
	}
	if code, out := call(t, manager.routes(), "DELETE", "/api/v1/extensions/lifecycle/-/?keep_data=false", manager.cfg.Token, ""); code != 200 {
		t.Fatal(code, out)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("purged file: %v", err)
	}
	if _, err := os.Stat(backup); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("purged backup: %v", err)
	}
	if err := reinstall(lifecyclePackage(t), true); err != nil {
		t.Fatal(err)
	}
	if got := reg.Snapshot(id).Record.Config; !sameValue(got, []byte(`{}`)) {
		t.Fatalf("purged preferences: %s", got)
	}
}

func TestPurgeRetainedFailuresPostgres(t *testing.T) {
	ctx := t.Context()
	store := isolatedExtensionStore(t)
	manager, process := managedProcess(t, store)
	if _, err := manager.secret.Key(); err != nil {
		t.Fatal(err)
	}
	if err := storageProcessCall(t, process, "secrets.put", wire.SecretsPutParams{Key: "vault_key", Value: "history"}, nil); err != nil {
		t.Fatal(err)
	}
	const id = "fixture-storage"
	const path = "/api/v1/extensions/" + id + "/-/storage/purge"
	reg := manager.extensions.reg
	data := filepath.Join(reg.DataDir(id), "notes")
	backup := filepath.Join(reg.BackupDir(id), "locked", "snapshot")
	for _, name := range []string{data, backup} {
		mustWrite(t, name, "kept")
	}
	if err := reg.Uninstall(ctx, id, true, "owner"); err != nil {
		t.Fatal(err)
	}
	items, err := store.RetainedExtensionStorage(ctx, extension.StorageScope{Owner: true, PublicID: id})
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	body := fmt.Sprintf(`{"source":%q,"generation":%q}`, items[0].ID, items[0].Generation.Format(time.RFC3339Nano))
	purge := func(want int) map[string]any {
		t.Helper()
		code, out := call(t, manager.routes(), "POST", path, manager.cfg.Token, body)
		if code != want {
			t.Fatalf("purge returned %d, want %d: %v", code, want, out)
		}
		return out
	}
	check := func(want int) {
		t.Helper()
		var spaces, settings, sealed int
		if err := store.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM extension_storage_spaces WHERE id=$1 AND retained),
			(SELECT count(*) FROM extension_retained_settings WHERE extension_key=$2),
			(SELECT count(*) FROM extension_retained_secrets WHERE space_id=$1)`, items[0].ID, id).Scan(&spaces, &settings, &sealed); err != nil || spaces != want || settings != want || sealed != want {
			t.Fatalf("spaces=%d settings=%d sealed=%d want %d: %v", spaces, settings, sealed, want, err)
		}
		if want != 0 {
			for _, name := range []string{data, backup} {
				if b, err := os.ReadFile(name); err != nil || string(b) != "kept" {
					t.Fatal("retained files changed", name, err)
				}
			}
		}
	}
	ddl := func(query string) {
		t.Helper()
		if err := store.Transaction(ctx, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, query)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Reject COMMIT after both directories have moved.
	ddl(`CREATE FUNCTION refuse_purge() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture failure'; END $$;
		CREATE CONSTRAINT TRIGGER refuse_purge AFTER DELETE ON extension_retained_settings
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse_purge()`)
	purge(503)
	check(1)
	ddl(`DROP TRIGGER refuse_purge ON extension_retained_settings`)

	// Refuse the second rename. The first directory must move back.
	parent := filepath.Dir(reg.BackupDir(id))
	if err := os.Chmod(parent, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(parent, 0700)
	purge(503)
	check(1)
	if err := os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}

	// A read-only backup moves successfully but removal after commit fails.
	locked, err := os.Open(filepath.Dir(backup))
	if err != nil {
		t.Fatal(err)
	}
	defer locked.Close()
	defer locked.Chmod(0700)
	if err = locked.Chmod(0500); err != nil {
		t.Fatal(err)
	}
	out := purge(500)
	check(0)
	if out["code"] != "cleanup_failed" || !strings.Contains(fmt.Sprint(out), "uninstall-"+id) {
		t.Fatal("lost the path for manual cleanup", out)
	}
	left, err := locked.ReadDir(-1)
	if err != nil || len(left) != 1 || left[0].Name() != "snapshot" {
		t.Fatal("unremovable backup missing", err)
	}
}
