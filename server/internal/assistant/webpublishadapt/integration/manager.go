//persona:layer testkit
package integration

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

const id = "web-publishing"

// RunChild runs the built-in program the test binary was started as, as personad does for `personad <program>`. In a
// test the extension manager starts a built-in (web-publishing, and the other default-on standard extensions such as
// second-opinion and briefing) with os.Executable, the test binary; one it did not run here would be a copy of the
// package's tests that never reads its stdin, so stopping the manager would wait out the host's StopGrace.
func RunChild() {
	if len(os.Args) < 2 {
		return
	}
	if run, ok := builtinext.LookupProgram(os.Args[1]); ok {
		if err := run(context.Background(), "dev"); err != nil {
			panic(err)
		}
		os.Exit(0)
	}
}

func Check(test *testing.T, err error) {
	test.Helper()
	if err != nil {
		test.Fatal(err)
	}
}

func Database(test *testing.T) *db.DB {
	test.Helper()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		test.Skip(dbtest.Env + " not set")
	}
	ctx := test.Context()
	url, drop, err := dbtest.Own(ctx, base)
	Check(test, err)
	test.Cleanup(drop)
	store, err := db.Open(ctx, url, db.ManagerSet)
	Check(test, err)
	test.Cleanup(store.Close)
	lease, err := store.AcquireManagerWriterLease(ctx, "publishing-test", 5*time.Minute)
	Check(test, err)
	store.SetWriterLease(lease)
	Check(test, store.PutSetting(ctx, "extension_sandbox", json.RawMessage(`{"seeded":true,"on":{"web-publishing":false}}`)))
	return store
}

func Start(test *testing.T, store *db.DB, dir, ca string) (*extmgr.Manager, func()) {
	test.Helper()
	return StartPackage(test, store, dir, ca, id, nil)
}

func StartPackage(test *testing.T, store *db.DB, dir, ca, program string, call func(context.Context, string, json.RawMessage) (json.RawMessage, error)) (*extmgr.Manager, func()) {
	test.Helper()
	config := &extmgr.Config{Listen: ":18660", Token: rand.Text(), PublicURL: "http://hub.example:18660"}
	config.ExtensionMarket.CAFile = ca
	var off []string
	for _, compiled := range builtinext.StandardExtensions(moduleswitch.Set{}) {
		if compiled.Module != program {
			off = append(off, compiled.Module)
		}
	}
	manager := extmgr.New(extmgr.Options{
		Dir: dir, Store: store, Config: config, Lang: func() i18n.Lang { return i18n.En },
		Modules: moduleswitch.Off(off...), BuiltinBootstraps: settings.BuiltinBootstraps(nil),
		BuiltinModuleAliases: []string{program}, Assistant: call, Timezone: time.UTC.String,
	})
	ctx, cancel := context.WithCancel(test.Context())
	done := make(chan error, 1)
	go func() { done <- manager.Run(ctx) }()
	stop := sync.OnceFunc(func() { cancel(); Check(test, <-done) })
	test.Cleanup(stop)
	select {
	case <-manager.Started():
	case <-time.After(15 * time.Second):
		test.Fatal("extension manager did not start")
	}
	return manager, stop
}

func Ready(test *testing.T, manager *extmgr.Manager) {
	test.Helper()
	ctx, cancel := context.WithTimeout(test.Context(), 15*time.Second)
	defer cancel()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		slot, err := manager.BuiltinInstallation(ctx, id)
		if err == nil {
			if _, ok := slot.ReadTool(ctx, "webpublishing_publish"); ok {
				return
			}
		}
		select {
		case <-ctx.Done():
			test.Fatalf("publishing not ready: %v (%v)", ctx.Err(), err)
		case <-ticker.C:
		}
	}
}

func Manager(test *testing.T) *extmgr.Manager {
	test.Helper()
	store := Database(test)
	_, compiled := builtinext.LookupProgram(id)
	var ca string
	if !compiled {
		_, file, _, _ := runtime.Caller(0)
		ca = SignedMarket(test, store, filepath.Join(filepath.Dir(file), "../../../.."), id)
	}
	manager, _ := Start(test, store, ShortTempDir(test), ca)
	if !compiled {
		Install(test, manager, id, "official")
	}
	Ready(test, manager)
	return manager
}

// ShortTempDir is a temporary directory short enough for the Unix socket the manager makes under it
// (<dir>/extensions/web-publishing.sock). sun_path holds 107 bytes on Linux and 103 on macOS; test.TempDir() under the
// test runner's TMPDIR (/tmp/pst-…/tmp, or /var/folders/…/T/) plus a long test name takes more, and web publishing
// then never starts.
func ShortTempDir(test *testing.T) string {
	test.Helper()
	if runtime.GOOS == "windows" {
		return test.TempDir()
	}
	dir, err := os.MkdirTemp("/tmp", "wp")
	Check(test, err)
	test.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}
