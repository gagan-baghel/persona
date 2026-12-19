package extmgr

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/proc"
	"github.com/nwverse/persona/server/internal/githubwire"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

type drainingGitHubWatcher struct {
	extensionGitHub
	started, stopping, release chan struct{}
}

func (*drainingGitHubWatcher) Manifest() connector.Manifest {
	return connector.Manifest{Capabilities: []connector.Capability{
		connector.CapStatus, connector.CapEvents,
	}}
}

func (c *drainingGitHubWatcher) Watch(ctx context.Context, _ func(connector.Scope)) error {
	close(c.started)
	<-ctx.Done()
	close(c.stopping)
	<-c.release
	return nil
}

func TestGitHubModuleJoinsWatcherBeforeRapidReenable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestManager(t)
		h.ctx = t.Context()
		h.connectors = connector.NewRegistry(nil)
		old := &drainingGitHubWatcher{
			started:  make(chan struct{}),
			stopping: make(chan struct{}),
			release:  make(chan struct{}),
		}
		if err := h.addConnector(old); err != nil {
			t.Fatal(err)
		}
		h.connectors.Start(h.ctx, h.connectorChanged, h.logf)
		defer h.connectors.Stop()
		release := sync.OnceFunc(func() { close(old.release) })
		defer release()
		<-old.started

		disabled, reenabled := make(chan struct{}), make(chan struct{})
		go func() { h.removeExtensionConnector(githubwire.ID); close(disabled) }()
		<-old.stopping
		synctest.Wait()
		if c := h.connectors.Get(githubwire.ID); c != nil {
			t.Fatalf("registered %T while the previous watcher was still exiting", c)
		}
		select {
		case <-disabled:
			t.Fatal("disable returned before the watcher exited")
		default:
		}
		if h.connectorChange(githubwire.ID).mu.TryLock() {
			h.connectorChange(githubwire.ID).mu.Unlock()
			t.Fatal("connector lock was released while the watcher was exiting")
		}
		next := proc.New(proc.Config{ID: githubwire.ID, Name: "GitHub", Manifest: connector.Manifest{Capabilities: []connector.Capability{connector.CapStatus}}})
		requested := make(chan struct{})
		go func() {
			close(requested)
			if err := h.addExtensionConnector(t.Context(), next, false); err != nil {
				t.Error(err)
			}
			close(reenabled)
		}()
		<-requested
		if h.connectors.Get(githubwire.ID) != nil {
			t.Fatal("successor started before drain")
		}
		release()
		<-disabled
		<-reenabled
		if h.githubExtension() != next || !h.connectors.Enabled(githubwire.ID) {
			t.Fatal("successor was not registered")
		}
		h.removeExtensionConnector(githubwire.ID)
		if h.connectors.Get(githubwire.ID) != nil {
			t.Fatal("unexpected fallback")
		}
	})
}

func TestGitHubModuleLeavesInstalledConnectorInPlace(t *testing.T) {
	for _, fixture := range []struct {
		name    string
		startOn bool
	}{
		{name: "withdrawn builtin", startOn: true},
		{name: "standalone", startOn: false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			h := newTestManager(t)
			h.ctx = t.Context()
			h.connectors = connector.NewRegistry(nil)
			id := githubwire.ID
			off, on := moduleswitch.Off(id), moduleswitch.Set{}
			if fixture.startOn {
				h.SyncModules(on)
			} else {
				h.SyncModules(off)
			}
			thirdParty := proc.New(proc.Config{ID: id, Name: "GitHub extension", Manifest: connector.Manifest{
				Capabilities: []connector.Capability{connector.CapStatus}, Hosts: []string{"github.com"},
			}})
			if err := h.addExtensionConnector(h.ctx, thirdParty, false); err != nil {
				t.Fatal(err)
			}
			for _, choice := range []moduleswitch.Set{off, on, off} {
				h.SyncModules(choice)
				if c := h.connectors.Get(id); c != thirdParty || !h.connectors.Enabled(id) {
					t.Fatalf("toggle changed the installed connector: %T, enabled %t", c, h.connectors.Enabled(id))
				}
			}
			if fixture.startOn {
				h.removeExtensionConnector(id)
				if c := h.connectors.Get(id); c != nil {
					t.Fatalf("the handback restored %T while the module was off", c)
				}
				h.SyncModules(on)
			} else {
				h.SyncModules(on)
				h.removeExtensionConnector(id)
			}
			if h.connectors.Get(id) != nil {
				t.Fatal("handback instantiated a second worker")
			}
		})
	}
}
