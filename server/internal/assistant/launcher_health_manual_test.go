//go:build !assistant_shard || assistant_launcher

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
)

// Test availability (the apps' button) runs the same check as a health check: once it passes on a machine, a record of
// the launcher failing there no longer moves starts off it, with the periodic checks off as by default (#1838). A failed
// Test records nothing, nor does a passing one of a launcher without a record; not_in_terminal waits for a start.
func TestLauncherTestAvailabilityClearsAFailure(t *testing.T) {
	s, f := launcherHealthHub(t)
	f.hello.Agents.LauncherHealth.Enabled = nil
	ctx := context.Background()
	s.models().RecordHealth(ctx, "l4", "work", models.HealthResult{Err: `API Error: 401 {"error":"invalid or missing API key"}`, Source: models.HealthSourceStart})
	if r := healthState(s, "l4", "work"); !r.Unusable() || r.Kind != models.ErrKindAuth {
		t.Fatalf("before: %+v", r)
	}

	if body := postJSON(t, s, "/api/v1/launchers/work/check?machine=l4"); strings.Contains(string(body), `"ok":true`) {
		t.Fatalf("still broken, the Test passed: %s", body)
	}
	if r := healthState(s, "l4", "work"); r.State != models.HealthFailing || r.Source != models.HealthSourceStart || r.Fails != 1 {
		t.Fatalf("a failed Test changed the record: %+v", r)
	}

	f.mu.Lock()
	delete(f.checks, "l4/work") // the key fixed
	f.mu.Unlock()
	if body := postJSON(t, s, "/api/v1/launchers/work/check?machine=l4"); !strings.Contains(string(body), `"ok":true`) {
		t.Fatalf("Test: %s", body)
	}
	if r := healthState(s, "l4", "work"); r.State != models.HealthOK || r.Kind != "" || r.Fails != 0 || r.Source != models.HealthSourceCheck || r.Model != "m" {
		t.Fatalf("after a passing Test: %+v", r)
	}
	res, err := s.runTool(ctx, "server", "conv9", "agent_start", json.RawMessage(`{"machine":"l4","cwd":"/home/me/code/app","prompt":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.starts) != 1 || f.starts[0]["cwd"] != "/home/me/code/app" || strings.Contains(res, "instead") || strings.Contains(res, "health check") {
		t.Fatalf("start %v: %s", f.starts, res)
	}

	postJSON(t, s, "/api/v1/launchers/work/check?machine=box")
	if r, ok := s.models().LauncherHealth(ctx, "box", "work"); ok {
		t.Fatalf("a Test with no record kept one: %+v", r)
	}

	s.models().RecordHealth(ctx, "box", "work", models.HealthResult{Err: "launcher missing in the terminal", Source: models.HealthSourceStart, Kind: models.ErrKindNotInTerminal})
	postJSON(t, s, "/api/v1/launchers/work/check?machine=box")
	if r := healthState(s, "box", "work"); r.Kind != models.ErrKindNotInTerminal || !r.Unusable() {
		t.Fatalf("a passing Test cleared not_in_terminal: %+v", r)
	}
}
