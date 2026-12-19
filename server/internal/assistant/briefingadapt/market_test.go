package briefingadapt_test

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/extensions/briefing"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/briefingadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/modapi"
)

const briefingAdmin = "/api/v1/extensions/" + briefingadapt.ID + "/-/"

func briefingPackage(test *testing.T) string {
	test.Helper()
	root, bundle := test.TempDir(), test.TempDir()
	// Build the shipped module with just its command and the public SDK.
	source := filepath.Join(root, "server/extensions/briefing")
	check(test, os.CopyFS(source, os.DirFS("../../../extensions/briefing")))
	check(test, os.CopyFS(filepath.Join(source, "cmd/briefing"), os.DirFS("../../../cmd/briefing")))
	check(test, os.CopyFS(filepath.Join(root, "sdk/go"), os.DirFS("../../../../sdk/go")))
	binary := filepath.Join(bundle, briefingadapt.ID)
	args := []string{"build"}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, option := range info.Settings {
			if option.Key == "-race" && option.Value == "true" {
				args = append(args, "-race")
			}
		}
	}
	build := exec.CommandContext(test.Context(), "go", append(args, "-o", binary, "./cmd/briefing")...)
	build.Dir, build.Env = source, append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	if output, err := build.CombinedOutput(); err != nil {
		test.Fatalf("standalone build: %v: %s", err, output)
	}
	manifest, err := exec.CommandContext(test.Context(), binary, "manifest").Output()
	check(test, err)
	if !bytes.Equal(manifest, briefing.Manifest) {
		test.Fatal("standalone manifest differs from the built-in")
	}
	manifest, err = extension.PackagedManifest(manifest, false)
	check(test, err)
	check(test, os.WriteFile(filepath.Join(bundle, extension.ManifestFile), manifest, 0600))
	locales := filepath.Join(bundle, extension.L10nDir)
	check(test, os.Mkdir(locales, 0700))
	for lang, raw := range briefing.Locales {
		check(test, os.WriteFile(filepath.Join(locales, lang+".json"), raw, 0600))
	}
	return bundle
}

func briefingMarket(test *testing.T, database *db.DB, bundle string) string {
	test.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	check(test, err)
	previous := extension.Official
	test.Cleanup(func() { extension.Official = previous })
	extension.Official = extension.OfficialMarket{Spec: "github:example/briefings", SigningKey: extension.FormatSigningKey(public)}
	assets := test.TempDir()
	server := httptest.NewTLSServer(http.FileServer(http.Dir(assets)))
	test.Cleanup(server.Close)
	ca := filepath.Join(test.TempDir(), "ca.pem")
	check(test, os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600))
	const id = "official"
	manifest, err := os.ReadFile(filepath.Join(bundle, extension.ManifestFile))
	check(test, err)
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	writer.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(out, flate.BestSpeed)
	})
	check(test, writer.AddFS(os.DirFS(bundle)))
	check(test, writer.Close())
	check(test, os.WriteFile(filepath.Join(assets, id+".zip"), archive.Bytes(), 0600))
	pkg := extension.MarketPackage{Platforms: []string{extension.Platform()}, URL: server.URL + "/" + id + ".zip", SHA256: fmt.Sprintf("%x", sha256.Sum256(archive.Bytes())), Size: int64(archive.Len())}
	payload, err := json.Marshal(extension.MarketIndex{MarketVersion: 1, Name: id, Extensions: []extension.MarketEntry{{Manifest: manifest, Packages: []extension.MarketPackage{pkg}}}})
	check(test, err)
	index, err := extension.SignCatalog(payload, private)
	check(test, err)
	verified, err := extension.ParseCatalog(index, extension.Official.SigningKey)
	check(test, err)
	if len(verified.Index.Extensions) != 1 || verified.SignedBy != extension.Official.SigningKey {
		test.Fatalf("invalid %s catalog: %v", id, verified.Warnings)
	}
	now := time.Now()
	check(test, database.PutExtensionMarket(test.Context(), extension.MarketRecord{ID: id, Spec: extension.Official.Spec + "@" + id, SigningKey: extension.Official.SigningKey, Index: index, FetchedAt: &now, AddedAt: now}))
	// The same archive from a different publisher must never serve the alias.
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	check(test, err)
	other, err := extension.SignCatalog(payload, priv)
	check(test, err)
	check(test, database.PutExtensionMarket(test.Context(), extension.MarketRecord{ID: "community", Spec: "github:example/community", TrustedKeys: []string{extension.FormatSigningKey(pub)}, Index: other, FetchedAt: &now, AddedAt: now}))
	return ca
}

type marketClient struct{ host *extmgr.Manager }

func (client *marketClient) admin(test *testing.T, method, path, body string, status int) []byte {
	test.Helper()
	req := httptest.NewRequestWithContext(test.Context(), method, path, strings.NewReader(body))
	req.Header.Set(extwire.HeaderOwner, "1")
	req.Header.Set(extwire.HeaderRole, "full")
	reply := httptest.NewRecorder()
	client.host.ServeHTTP(reply, req)
	if reply.Code != status {
		test.Fatalf("%s %s: %d want %d: %.500s", method, path, reply.Code, status, reply.Body.String())
	}
	return reply.Body.Bytes()
}

func (client *marketClient) preview(test *testing.T, market string, status int) extension.Preview {
	test.Helper()
	var preview extension.Preview
	raw := client.admin(test, "POST", "/api/v1/extensions/-/catalog/preview", fmt.Sprintf(`{"market":%q,"extension":%q}`, market, briefingadapt.ID), status)
	if status == 200 {
		check(test, json.Unmarshal(raw, &preview))
		if preview.ID == "" || preview.Digest == "" || preview.Market != market {
			test.Fatalf("invalid market preview: %.500s", raw)
		}
	}
	return preview
}

func (client *marketClient) install(test *testing.T, market string) {
	test.Helper()
	preview := client.preview(test, market, 200)
	if preview.Upgrade {
		test.Fatal("fresh install offered a handoff")
	}
	client.admin(test, "POST", "/api/v1/extensions/-/install", fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, preview.ID, preview.Digest), 200)
}

func (client *marketClient) handoff(test *testing.T) {
	test.Helper()
	preview := client.preview(test, "official", 200)
	if !preview.Upgrade || preview.MorePermissions || preview.Manifest.ID != briefingadapt.ID || !preview.Manifest.Runtime.HTTP {
		test.Fatal("same-source package changed permissions or runtime shape")
	}
	client.admin(test, "POST", briefingAdmin+"upgrade", fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, preview.ID, preview.Digest), 200)
}

// Switch while the host decodes a successful response, before it accepts the plan.
type switchOnDecode func()

func (f switchOnDecode) UnmarshalJSON([]byte) error {
	f()
	return nil
}

func TestBriefingHandoffAndRestart(test *testing.T) {
	if _, compiled := builtinext.LookupProgram(briefingadapt.ID); compiled {
		testBriefingProvider(test, "")
	} else {
		test.Run("FreshOfficial", func(t *testing.T) { testBriefingProvider(t, "official") })
		test.Run("Untrusted", func(t *testing.T) { testBriefingProvider(t, "community") })
	}
}

func testBriefingProvider(test *testing.T, marketID string) {
	const id = briefingadapt.ID
	ctx := test.Context()
	if os.Getenv(dbtest.Env) == "" {
		test.Skip(dbtest.Env + " not set")
	}
	store, err := db.Open(ctx, os.Getenv(dbtest.Env), db.ManagerSet)
	check(test, err)
	test.Cleanup(store.Close)
	check(test, store.TruncateForTest(ctx))
	lease, err := store.AcquireManagerWriterLease(ctx, "briefing-test", 5*time.Minute)
	check(test, err)
	store.SetWriterLease(lease)
	check(test, store.PutSetting(ctx, "extension_sandbox", json.RawMessage(`{"seeded":true,"on":{"briefing":false}}`)))
	ca := briefingMarket(test, store, briefingPackage(test))
	dir, err := os.MkdirTemp("", "br-")
	check(test, err)
	test.Cleanup(func() { os.RemoveAll(dir) })
	var market marketClient
	var stop func()
	resolve := briefingadapt.Installed(func() any { return market.host })
	start := func() {
		test.Helper()
		if stop != nil {
			stop()
		}
		config := &extmgr.Config{Listen: ":18660", Token: rand.Text(), PublicURL: "http://hub.example:18660"}
		config.ExtensionMarket.CAFile = ca
		manager := extmgr.New(extmgr.Options{Dir: dir, Config: config, Store: store,
			BuiltinBootstraps: map[string]extension.BuiltinBootstrap{id: db.BootstrapDefaultOnBuiltin}, BuiltinModuleAliases: []string{id}})
		market.host = manager
		run, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- manager.Run(run) }()
		stop = sync.OnceFunc(func() { cancel(); check(test, <-done) })
		test.Cleanup(stop)
		select {
		case <-manager.Started():
		case <-time.After(15 * time.Second):
			test.Fatal("manager failed to start")
		}
	}
	data := json.RawMessage(`{"At":"2026-12-01T00:00:00Z","Waiting":31,"Failed":1}`)
	verify := func(on bool, source string) {
		test.Helper()
		call := resolve(ctx)
		if (call != nil) != on {
			test.Fatalf("resolve: want enabled=%t", on)
		}
		if on {
			var plan struct {
				Summary     []string
				WaitingRows int
				Checkpoint  bool
			}
			check(test, call(ctx, data, &plan))
			if !slices.Equal(plan.Summary, []string{"waiting", "failed"}) || plan.WaitingRows != 30 || !plan.Checkpoint {
				test.Fatalf("wrong plan: %+v", plan)
			}
		}
		var view assistantwire.ModuleSwitchView
		check(test, market.host.ProjectModuleAliases(ctx, &view))
		if slices.Contains(view.Disabled, id) == on || slices.Contains(view.Loaded, id) != on || !slices.Contains(view.HotReload, id) {
			test.Fatalf("on=%t: %+v", on, view)
		}
		rows, err := store.Extensions(ctx)
		check(test, err)
		index := slices.IndexFunc(rows, func(row extension.Record) bool { return row.ID == id })
		if index < 0 || rows[index].Source != source || rows[index].Enabled != on || rows[index].StorageKey() != id || (source == extension.SourceInstalled) != rows[index].VerifiedBuiltinPredecessor() || rows[index].Granted.FullHub() || len(rows[index].Granted.Hub) != 0 {
			test.Fatalf("wrong installation: want source=%s enabled=%t", source, on)
		}
	}
	change := func(state assistantwire.ModuleSwitchState) {
		test.Helper()
		check(test, market.host.SwitchModuleAlias(ctx, assistantwire.ModuleSwitchUpdate{Module: id, State: state}, "test"))
	}
	start()
	if marketID != "" {
		hub := assistant.NewBusHub(assistant.BusOptions{ConfigFile: filepath.Join(test.TempDir(), "config.json")})
		service := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Logf: test.Logf})
		service.SetExtensions(market.host)
		runner := briefingadapt.NewInstalledTestRunner(test, resolve)
		task := modapi.BriefTaskInfo{ID: "morning", Facts: true}
		checkRoutine := func(enabled bool) {
			test.Helper()
			waits := service.Tool(ctx, assistant.ToolCall{Name: "persona_settings", MachineID: "server", SessionID: "conversation", Arguments: json.RawMessage(`{"action":"get","key":"assistant.briefing_waits"}`)})
			if waits.IsError == enabled || runner.Enabled(ctx) != enabled {
				test.Fatalf("runner enabled=%t, want %t, Assistant setting: %+v", runner.Enabled(ctx), enabled, waits)
			}
			at := time.Now().UTC()
			text, skipped, prepared := runner.Prepare(ctx, task, at, nil)
			if skipped || prepared != enabled || (text != "") != enabled {
				test.Fatalf("routine facts: prepared=%t skipped=%t text=%q", prepared, skipped, text)
			}
			if enabled {
				runner.Sent(modapi.BriefScheduleRun{RefID: task.ID, SessionID: "chat", Due: at})
				run := runner.SessionRun("chat")
				if run == nil || !run.Facts.At.Equal(at) || len(run.Facts.SummarySections) == 0 {
					test.Fatalf("missing prepared snapshot: %+v", run)
				}
			}
		}
		checkRoutine(false)
		market.install(test, marketID)
		slot, err := market.host.BuiltinInstallation(ctx, id)
		if marketID == "community" {
			if !errors.Is(err, extension.ErrIdentity) {
				test.Fatalf("community package resolved as a provider: %v", err)
			}
			checkRoutine(false)
			return
		}
		if err != nil || !slot.FreshOfficial() {
			test.Fatalf("expected independent installation: %v", err)
		}
		checkRoutine(true)
		change("disabled")
		checkRoutine(false)
		change("enabled")
		checkRoutine(true)
		market.admin(test, "DELETE", briefingAdmin+"?keep_data=false", "", 200)
		checkRoutine(false)
		return
	}
	verify(true, extension.SourceBuiltin)
	revoke := switchOnDecode(func() {
		change("disabled")
		change("enabled")
	})
	err = resolve(ctx)(ctx, data, &revoke)
	if !errors.Is(err, extension.ErrSettingsMoved) {
		test.Fatalf("accepted a plan across disable and re-enable: %v", err)
	}
	start()
	verify(true, extension.SourceBuiltin)
	change("disabled")
	verify(false, extension.SourceBuiltin)
	start()
	verify(false, extension.SourceBuiltin)
	change("enabled")
	verify(true, extension.SourceBuiltin)
	previous := resolve(ctx)
	market.handoff(test)
	verify(true, extension.SourceInstalled)
	if previous(ctx, data, new(any)) == nil {
		test.Fatal("retired installation reached the replacement runtime")
	}
	start()
	verify(true, extension.SourceInstalled)
	market.admin(test, "PUT", briefingAdmin+"contributions/api/"+id, `{"enabled":false}`, 200)
	if resolve(ctx) != nil {
		test.Fatal("offered preparation with its API switched off")
	}
	market.admin(test, "PUT", briefingAdmin+"contributions/api/"+id, `{"enabled":true}`, 200)
	market.admin(test, "POST", briefingAdmin+"rollback", "{}", 200)
	verify(true, extension.SourceBuiltin)
	for _, keep := range []bool{true, false} {
		market.handoff(test)
		verify(true, extension.SourceInstalled)
		market.admin(test, "DELETE", fmt.Sprintf("%s?keep_data=%t", briefingAdmin, keep), "", 200)
		verify(false, extension.SourceBuiltin)
		start()
		verify(false, extension.SourceBuiltin)
		change("enabled")
		verify(true, extension.SourceBuiltin)
	}
}

func TestMain(main *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == briefingadapt.ID {
		if err := briefing.Run(context.Background(), "dev"); err != nil {
			panic(err)
		}
		return
	}
	os.Exit(dbtest.Main(main))
}

func check(test *testing.T, err error) {
	test.Helper()
	if err != nil {
		test.Fatal(err)
	}
}
