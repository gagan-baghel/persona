package extension

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/extwire"
)

// style.write (tone card proposals) is granted by name only; style.read is also in the legacy full-hub grant (for
// style.resolve, which reads less than assistant.read; the built-in voice program reads its card with that grant, and
// style.current asks for the named grant: extmgr). Each has a title, and only style.read opens the resolve route.
func TestStyleScopesAreGrantedByName(t *testing.T) {
	for _, scope := range []string{ScopeStyleRead, ScopeStyleWrite} {
		if !slices.Contains(HubScopes, scope) {
			t.Fatalf("%s is not a hub scope", scope)
		}
		full := scope == ScopeStyleRead
		if InEveryScope(scope) != full || slices.Contains(EveryScope(), scope) != full {
			t.Fatalf("the legacy full-hub grant covers %s: want %v", scope, full)
		}
		if _, ok := ScopeTitle(scope); !ok {
			t.Fatalf("%s has no title", scope)
		}
		if (Permissions{HubAPI: true}).coversScopeConsent(scope) != full {
			t.Fatalf("a full-hub grant consents to %s: want %v", scope, full)
		}
		if !(Permissions{Hub: []string{scope}}).coversScopeConsent(scope) {
			t.Fatalf("a named grant does not consent to %s", scope)
		}
	}
	if got := extwire.RouteScopes["GET /api/v1/style/resolve"]; got != ScopeStyleRead {
		t.Fatalf("GET /api/v1/style/resolve needs %q, want style.read", got)
	}
	for route, scope := range extwire.RouteScopes {
		if scope == ScopeStyleWrite {
			t.Fatalf("style.write opens %s; proposals go through the RPC only", route)
		}
	}
	if !slices.Contains(HubCapabilities(), HubStyleCards) {
		t.Fatal("the hub does not say it answers the style calls")
	}
}
