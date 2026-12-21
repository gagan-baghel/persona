//go:build !persona_core_only && !persona_without_cache_monitor && !persona_without_second_opinion

package integration_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

func TestModuleReplacementApprovalPostgres(t *testing.T) {
	aliases := []string{"cache-monitor", "second-opinion"}
	const mixed = `{"disabled":["glasses"],"enabled":["cache-monitor"]}`
	check := func(service *assistant.Service, want string) {
		t.Helper()
		result := callSettingsTool(t.Context(), service, "conversation", map[string]string{"action": "get", "key": "assistant.modules"})
		if result.IsError || len(result.Content) != 1 || result.Content[0].Text != want {
			t.Fatalf("read back %+v, want %s", result, want)
		}
	}
	service, hub, store, stop := startBuiltinSettings(t, db.ModuleSwitch{Disabled: aliases}, aliases)
	result := approveModules(t, service, hub, db.ModuleSwitch{Disabled: []string{"glasses"}, Enabled: []string{"cache-monitor"}}, nil)
	if result.IsError || len(result.Content) != 1 || !strings.Contains(result.Content[0].Text, mixed) {
		t.Fatalf("approved replacement: %+v", result)
	}
	check(service, mixed)
	stop()
	store.Close()
	ctx := t.Context()
	reopened, err := db.Open(ctx, os.Getenv(dbtest.Env), db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.Close)
	lease, err := reopened.TakeoverManagerWriterLease(ctx, "restart", time.Minute)
	if err != nil || lease == nil {
		t.Fatalf("restart lease: %v", err)
	}
	reopened.SetWriterLease(lease)
	service, hub, _, _ = runBuiltinSettings(t, reopened, aliases)
	check(service, mixed)
	// Omitting the opt-in turns it off. Both the confirmation and the next
	// read must show the same explicit disabled entry.
	const off = `{"disabled":["cache-monitor","second-opinion"]}`
	result = approveModules(t, service, hub, db.ModuleSwitch{Disabled: []string{"second-opinion"}}, nil)
	if result.IsError || len(result.Content) != 1 || !strings.Contains(result.Content[0].Text, off) {
		t.Fatalf("approved disable: %+v", result)
	}
	check(service, off)
}
