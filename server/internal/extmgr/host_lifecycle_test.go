package extmgr

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/proto"
)

type failedStartupRules struct{ userRuleStore }

func (failedStartupRules) List(context.Context) ([]connector.UserRule, error) {
	panic("rule store unavailable")
}

func assertConversationIndependent(t *testing.T, host *Manager) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if agents, assistant := host.AgentTools(ctx, true); len(agents)+len(assistant) != 0 {
		t.Error("unavailable host advertised tools")
	}
	if _, handled := host.CallTool(ctx, "node", "session", "conversation_read", nil, true); handled {
		t.Error("unavailable host intercepted a core tool")
	}
	if _, handled, err := host.AppCall(ctx, assistantwire.AppCall{AppID: assistantwire.AppPhone}); handled || err != nil {
		t.Error("phone call did not fall through")
	}
	if _, handled, err := host.AppCall(ctx, assistantwire.AppCall{AppID: assistantwire.AppPlugins}); !handled || err == nil {
		t.Error("extension call did not fail closed")
	}
	if _, err := host.LauncherSecret(ctx, "example://key", "launcher", "node"); err == nil {
		t.Error("unavailable provider supplied a key")
	}
	if ctx.Err() != nil {
		t.Error("conversation waited for host readiness")
	}
}

func TestConversationDuringHostStartupAndAfterExit(t *testing.T) {
	host := newRunOrderTestManager(t)
	assertConversationIndependent(t, host)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- host.Run(ctx) }()
	select {
	case <-host.Started():
	case <-time.After(30 * time.Second):
		t.Fatal("host did not start")
	}
	if _, tools := host.AgentTools(ctx, true); len(tools) == 0 {
		t.Fatal("healthy host lost its tools")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	assertConversationIndependent(t, host)
}

func TestFailedHostStartupReleasesWaiters(t *testing.T) {
	host := newRunOrderTestManager(t)
	host.ruleStore = failedStartupRules{}
	returned := make(chan struct{})
	go func() {
		host.BusUp()
		host.NodeConnected("node")
		close(returned)
	}()
	func() {
		defer func() {
			if recover() == nil {
				t.Error("startup did not reach the failing collaborator")
			}
		}()
		_ = host.Run(t.Context())
	}()
	select {
	case <-returned:
	case <-time.After(3 * time.Second):
		t.Fatal("failed startup held the outbox report barrier")
	}
	assertConversationIndependent(t, host)
}

func TestCatalogPanicDoesNotInterceptCoreTool(t *testing.T) {
	host, _ := extensionTestHub(t)
	var fail atomic.Bool
	host.opts.AssistantTools = func() []proto.Tool {
		if fail.Load() {
			panic("catalog unavailable")
		}
		return nil
	}
	installMCPToolsExtension(t, host)
	fail.Store(true)
	if host.ExtensionAssistantTool("mcptest_find") {
		t.Fatal("failed catalog advertised a tool")
	}
	if _, handled := host.CallTool(t.Context(), "node", "session", "conversation_read", nil, true); handled {
		t.Fatal("failed catalog intercepted a core tool")
	}
	fail.Store(false)
	if !host.ExtensionAssistantTool("mcptest_find") {
		t.Fatal("healthy catalog did not recover")
	}
}

func TestExtensionWorkerPanicIsLocal(t *testing.T) {
	host := newRunOrderTestManager(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		host.runLoop(t.Context(), func(context.Context) { panic("worker failed") })
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("failed worker did not exit")
	}
	assertConversationIndependent(t, host)
}
