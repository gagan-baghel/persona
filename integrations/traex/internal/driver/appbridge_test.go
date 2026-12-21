package driver

import (
	"context"
	"io"
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/integrations/codex-sdk-go/appserver"

	"github.com/nwverse/persona/integrations/traex/internal/apprun"
	"github.com/nwverse/persona/integrations/traex/internal/fakeapp"
)

const driverFakeAppEnv = "TRAEX_DRIVER_FAKE_APP"

// TestAppBridgeFakeAppHelper serves the in-repo fake app-server when re-execed
// by TestEnsureAppRejectsAndClosesOnConcurrentOrPostClose.
func TestAppBridgeFakeAppHelper(t *testing.T) {
	if os.Getenv(driverFakeAppEnv) != "1" {
		return
	}
	os.Exit(fakeapp.ServeProcess([]string{"app-server", "--stdio"}, os.Stdin, os.Stdout, os.Stderr))
}

func startTestFakeApp(t *testing.T, ctx context.Context, home string, events appserver.EventHandler, approval appserver.ApprovalHandler) (*apprun.Server, error) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return apprun.Start(ctx, apprun.Config{
		Bin:          exe,
		Args:         []string{"-test.run=^TestAppBridgeFakeAppHelper$"},
		Home:         home,
		Env:          []string{driverFakeAppEnv + "=1"},
		Stderr:       io.Discard,
		StartTimeout: 10 * time.Second,
		NewClient: func(tr appserver.Transport) *appserver.Client {
			return appserver.NewClient(tr,
				appserver.WithEventHandler(events),
				appserver.WithApprovalHandler(approval))
		},
	})
}

func TestEnsureAppRejectsAndClosesOnConcurrentOrPostClose(t *testing.T) {
	home := t.TempDir()
	inFactory := make(chan struct{})
	releaseFactory := make(chan struct{})

	var spawned *apprun.Server
	var factoryCalls int

	d, err := New(Config{
		Home: home,
		NewAppServer: func(ctx context.Context, events appserver.EventHandler, approval appserver.ApprovalHandler) (*apprun.Server, error) {
			factoryCalls++
			app, err := startTestFakeApp(t, ctx, home, events, approval)
			if err != nil {
				return nil, err
			}
			spawned = app
			close(inFactory)
			<-releaseFactory
			return app, nil
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() {
		if spawned != nil {
			_ = spawned.Close()
		}
	})

	type ensureResult struct {
		app *apprun.Server
		err error
	}
	done := make(chan ensureResult, 1)
	go func() {
		app, err := d.ensureApp(context.Background())
		done <- ensureResult{app: app, err: err}
	}()

	<-inFactory
	// Close completes while ensureApp is still inside NewAppServer.
	if err := d.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	close(releaseFactory)

	res := <-done
	if res.err == nil {
		t.Fatalf("ensureApp returned nil error after concurrent Close (app=%v)", res.app)
	}
	if d.currentApp() != nil {
		t.Fatal("closed driver retained app handle after concurrent ensureApp")
	}
	if spawned == nil || !spawned.Exited() {
		t.Fatal("app-server subprocess spawned during Close was leaked instead of closed")
	}

	// Calling ensureApp after Close must fail without invoking the factory again.
	before := factoryCalls
	if app, err := d.ensureApp(context.Background()); err == nil || app != nil {
		t.Fatalf("post-Close ensureApp succeeded: app=%v err=%v", app, err)
	}
	if factoryCalls != before {
		t.Fatalf("post-Close ensureApp invoked factory (%d -> %d)", before, factoryCalls)
	}
}
