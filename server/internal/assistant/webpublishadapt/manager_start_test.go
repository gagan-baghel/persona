package webpublishadapt_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistant/webpublishadapt"
	"github.com/nwverse/persona/server/internal/assistant/webpublishadapt/integration"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/proto"
)

// The assistant's own extension manager lists the assistant's tools while it registers its connectors (a connector's
// tool may not shadow one), before it has finished starting. Web publishing's tools are among them, and listing them
// must not wait for that start, or the manager never starts and the assistant never stops.
func TestManagerStartsWhileListingThePublishingTools(test *testing.T) {
	store := integration.Database(test)
	dir, err := os.MkdirTemp("/tmp", "wps")
	integration.Check(test, err)
	test.Cleanup(func() { _ = os.RemoveAll(dir) })
	var off []string
	for _, program := range builtinext.StandardExtensions(moduleswitch.Set{}) {
		if program.Module != webpublishadapt.ID {
			off = append(off, program.Module)
		}
	}
	var manager *extmgr.Manager
	port := webpublishadapt.Bind(newFakeHost(newFakeHubClient()), func() any { return manager }, nil)
	ctx, cancel := context.WithCancel(test.Context())
	defer cancel()
	list := func() []proto.Tool { return port.Tools(ctx) }
	manager = extmgr.New(extmgr.Options{
		Dir: dir, Store: store, Config: &extmgr.Config{}, Modules: moduleswitch.Off(off...),
		BuiltinBootstraps: settings.BuiltinBootstraps(nil),
		AssistantTools:    list,
	})
	done := make(chan error, 1)
	go func() {
		// Exercise the startup dependency even in builds with no default connectors.
		if len(list()) != 0 {
			test.Error("publishing tools were available before the manager started")
		}
		done <- manager.Run(ctx)
	}()
	select {
	case <-manager.Started():
	case <-time.After(15 * time.Second):
		test.Fatal("the manager did not finish starting while it listed the assistant's tools")
	}
	cancel()
	select {
	case err := <-done:
		integration.Check(test, err)
	case <-time.After(15 * time.Second):
		test.Fatal("the manager did not stop")
	}
}
