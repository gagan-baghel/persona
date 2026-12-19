//go:build !assistant_shard || assistant_task

package assistant

import (
	"strings"
	"testing"
)

// The path words under /api/v1/execution/pools/ are no pool's id. The slots' old address is one of them, so an older
// client's slot change is refused rather than saved as a pool (#18707).
func TestExecutionPoolReservedIDs(t *testing.T) {
	needsPoolsModule(t)
	_, mux := launcherTestService(t)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", testChannel); code != 200 {
		t.Fatalf("seed channel: %d %s", code, raw)
	}
	pool := `{"kind":"node","spec":{"runtime":"codex","channel":"gw","model":"m1"}}`
	for _, id := range []string{"slots", "rollback", "resolve"} {
		if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/pools/"+id, pool); code != 400 {
			t.Errorf("PUT pool %q = %d %s, want 400", id, code, raw)
		}
	}
	if code, raw := launcherCall(t, mux, "GET", "/api/v1/execution/pools", ""); code != 200 || strings.Contains(raw, "default_slots") {
		t.Errorf("GET pools = %d %s, want no default slots", code, raw)
	}
}

// A candidate's speed and permission mode are held where the pool is saved: a start never meets a value no start takes.
func TestExecutionPoolRejectsUnknownSpeedAndPermissionMode(t *testing.T) {
	needsPoolsModule(t)
	_, mux := launcherTestService(t)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", testChannel); code != 200 {
		t.Fatalf("seed channel: %d %s", code, raw)
	}
	for body, want := range map[string]int{
		`{"spec":{"runtime":"codex","channel":"gw","model":"m1"},"permission_mode":"acceptEdits","speed":"fast"}`: 200,
		`{"spec":{"runtime":"codex","channel":"gw","model":"m1"},"permission_mode":"acceptEdit"}`:                 400,
		`{"spec":{"runtime":"codex","channel":"gw","model":"m1"},"speed":"warp"}`:                                 400,
		`{"candidates":[{"spec":{"runtime":"codex","channel":"gw","model":"m1"}},
			{"spec":{"runtime":"claude","channel":"gw","model":"m1"},"permission_mode":"yolo"}]}`: 400,
	} {
		if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/pools/coding", body); code != want {
			t.Errorf("PUT %s = %d %s, want %d", body, code, raw, want)
		}
	}
}
