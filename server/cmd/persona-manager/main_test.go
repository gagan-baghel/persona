package main

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/depguard"
)

// The manager's program links none of the hub's own packages (its server, its edge, its command line and the web app
// it serves, push and the relay's), on every platform the guards check (docs/server/server.md "Programs"). The
// manager talks to the hub over the bus only. HubOwn is prefix-matched, so an extracted internal/hub subpackage is
// rejected here as well without being listed separately.
func TestPersonaManagerDoesNotLinkTheHub(t *testing.T) {
	for _, target := range depguard.Platforms {
		goos, goarch, _ := strings.Cut(target, "/")
		for _, dep := range depguard.Deps(t, ".", goos, goarch) {
			if depguard.IsHubOwn(dep) {
				t.Errorf("persona-manager (%s) links %s, the hub's", target, dep)
			}
		}
	}
}
