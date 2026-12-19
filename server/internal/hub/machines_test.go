package hub

import (
	"os"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extwire"
)

// registerMachine adds m to the machines the apps see, under h.fleet.mu: a connected assistant reads them from its
// own goroutine (FleetUp lists the fleet through machinesNow), so a test that adds a machine after connectAssistant
// must not write h.machines and h.byID bare.
func registerMachine(h *Hub, m *Machine) {
	h.fleet.mu.Lock()
	defer h.fleet.mu.Unlock()
	h.machines = append(h.machines, m)
	h.byID[m.cfg.ID] = m
}

func TestMachineDiagnosticRoutesRequireFullCredentials(t *testing.T) {
	data, err := os.ReadFile("testdata/route_scopes.txt")
	if err != nil {
		t.Fatal(err)
	}
	concrete := strings.NewReplacer("{mid}", "m1", "{pid}", "4321")
	for _, route := range []string{
		"GET /api/v1/machines/{mid}/network",
		"GET /api/v1/machines/{mid}/ports",
		"GET /api/v1/machines/{mid}/processes",
		"GET /api/v1/machines/{mid}/services",
		"GET /api/v1/machines/{mid}/services/logs",
		"GET /api/v1/machines/{mid}/storage",
		"GET /api/v1/machines/{mid}/storage/hotspots",
		"GET /api/v1/machines/{mid}/toolchain",
		"POST /api/v1/machines/{mid}/processes/{pid}/kill",
		"POST /api/v1/machines/{mid}/services/action",
		"POST /api/v1/machines/{mid}/storage/cleanup",
	} {
		if scope, ok := extwire.RouteScopes[route]; ok {
			t.Errorf("%s must not grant extension scope %q", route, scope)
		}
		method, path, _ := strings.Cut(route, " ")
		for _, p := range []principal{{ID: "dev_watch", Role: roleAnswer}, {ID: "dev_link", Role: roleLink}} {
			if allowed(p, method, concrete.Replace(path)) {
				t.Errorf("%s may access %s", p.Role, route)
			}
		}
		if !strings.Contains(string(data), "-                    "+route+"\n") {
			t.Errorf("route_scopes.txt missing full-credentials-only entry for %s", route)
		}
	}
}
