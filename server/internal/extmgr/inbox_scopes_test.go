package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	pserve "github.com/nwverse/persona/server/internal/extension/serve"
	"github.com/nwverse/persona/server/internal/modapi"
)

// The fixture offers one scope and records what it was asked. "slow" holds its answers past the host's deadline;
// "bad" names a scope with a slash in its id.
func serveInboxScopesForTest() {
	id := os.Getenv("SCOPE_FIXTURE_ID")
	_ = pserve.Serve(context.Background(), os.Stdin, os.Stdout, pserve.Program{
		ID: id, Version: "1.0.0",
		Namespaces: map[string]pserve.Handler{"inbox_scope": func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			if id == "slow" {
				select {
				case <-time.After(5 * time.Second):
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			switch method {
			case "list":
				scope := wire.InboxScopeLocalID("reviewer")
				if id == "bad" {
					scope = "a/b"
				}
				return wire.InboxScopeListResult{Scopes: []wire.InboxScope{{ID: scope, Name: "Reviewer",
					Session: &wire.InboxScopeSession{MachineID: "m1", SessionID: "s1"}}}}, nil
			case "channels":
				if err := os.WriteFile(os.Getenv("SCOPE_FIXTURE_LOG"), params, 0o600); err != nil {
					return nil, err
				}
				return wire.InboxScopeChannelsResult{Channels: []wire.InboxScopeChannel{{Source: "example", ID: "room-1"}, {Source: "mail"}}}, nil
			}
			return nil, pserve.UnknownMethod(method)
		}},
	})
}

func installInboxScopesForTest(t *testing.T, h *Manager, id string) string {
	t.Helper()
	calls := filepath.Join(t.TempDir(), "last-request")
	manifest := fmt.Sprintf(`{"manifest_version":1,"id":%q,"name":"Scopes","version":"1.0.0","engines":{"extension_protocol":1},
		"activation_events":["on_call"],"runtime":{"command":{%q:"scopes"},"env":{"SCOPE_FIXTURE_ID":%q,"SCOPE_FIXTURE_LOG":%q}},
		"contributes":{"inbox_scopes":[{"id":%q,"name":"Agents"}]}}`,
		id, runtime.GOOS+"-"+runtime.GOARCH, id, calls, id+"-agents")
	dir := declarativePackage(t, manifest)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scopes"), []byte(fmt.Sprintf("#!/bin/sh\nPERSONA_TEST_PLUGIN=inbox_scopes exec %q\n", self)), 0o755); err != nil {
		t.Fatal(err)
	}
	installForTest(t, h, dir)
	return calls
}

func TestInboxScopes(t *testing.T) {
	h, _ := extensionTestHub(t)
	logPath := installInboxScopesForTest(t, h, "router")
	want := modapi.InboxScope{ID: "router/router-agents/reviewer", Name: "Reviewer", Provider: "Agents", ProviderID: "router/router-agents",
		Session: &wire.InboxScopeSession{MachineID: "m1", SessionID: "s1"}}
	if got, unavailable := h.InboxScopes(t.Context()); !reflect.DeepEqual(got, []modapi.InboxScope{want}) || len(unavailable) != 0 {
		t.Fatalf("scopes: %+v, unavailable %+v", got, unavailable)
	}
	scope, channels, err := h.InboxScopeChannels(t.Context(), want.ID)
	if err != nil || !reflect.DeepEqual(scope, want) ||
		!reflect.DeepEqual(channels, []modapi.InboxScopeChannel{{Source: "example", ID: "room-1"}, {Source: "mail"}}) {
		t.Fatalf("channels: %+v %+v %v", scope, channels, err)
	}
	// The provider is given its contribution and the scope's own id, nothing else.
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]string
	if err := json.Unmarshal(raw, &fields); err != nil || !reflect.DeepEqual(fields, map[string]string{"contribution": "router-agents", "scope": "reviewer"}) {
		t.Fatalf("fields delivered to provider: %s", raw)
	}
	for _, id := range []modapi.InboxScopeID{"router/router-agents/gone", "router/other/reviewer", "nobody/router-agents/reviewer", "router/router-agents", "", "router/router-agents/"} {
		if _, _, err := h.InboxScopeChannels(t.Context(), id); !errors.Is(err, modapi.ErrInboxScopeUnknown) {
			t.Errorf("scope %q: %v", id, err)
		}
	}
	code, body := call(t, h.routes(), "PUT", "/api/v1/extensions/router/-/contributions/inbox_scopes/router-agents", h.cfg.Token, `{"enabled":false}`)
	if got, unavailable := h.InboxScopes(t.Context()); code != 200 || len(got) != 0 || len(unavailable) != 0 {
		t.Fatalf("switching off: %d %v", code, body)
	}
	if _, _, err := h.InboxScopeChannels(t.Context(), want.ID); !errors.Is(err, modapi.ErrInboxScopeUnknown) {
		t.Fatalf("a switched-off provider's scope: %v", err)
	}
}

// A slow provider and one whose answer does not hold are left out of the list within the deadline; asked for a
// scope's channels they are an error that is not "unknown", so the Inbox says the scope is unavailable.
func TestInboxScopesUnavailable(t *testing.T) {
	h, _ := extensionTestHub(t)
	installInboxScopesForTest(t, h, "router")
	installInboxScopesForTest(t, h, "slow")
	installInboxScopesForTest(t, h, "bad")
	start := time.Now()
	got, unavailable := h.InboxScopes(t.Context())
	if elapsed := time.Since(start); elapsed > 4*time.Second || len(got) != 1 || got[0].ID != "router/router-agents/reviewer" {
		t.Fatalf("got %+v in %v", got, elapsed)
	}
	want := []modapi.InboxScopeProvider{{ProviderID: "bad/bad-agents", Provider: "Agents"}, {ProviderID: "slow/slow-agents", Provider: "Agents"}}
	if !reflect.DeepEqual(unavailable, want) {
		t.Fatalf("unavailable providers: %+v", unavailable)
	}
	for _, id := range []modapi.InboxScopeID{"slow/slow-agents/reviewer", "bad/bad-agents/reviewer"} {
		if _, _, err := h.InboxScopeChannels(t.Context(), id); err == nil || errors.Is(err, modapi.ErrInboxScopeUnknown) {
			t.Errorf("scope %q: %v", id, err)
		}
	}
}
