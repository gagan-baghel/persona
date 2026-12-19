package recovery

import "github.com/nwverse/persona/server/internal/proto"

// The restart recovery's test hooks: what only the root's tests take of the component, because those tests still run
// it through the whole Service. Each goes when the last root test that uses it moves into this package
// (docs/server/architecture.md "The assistant root package"). The component's own code and tests keep its unexported
// names.

// SessionReady says whether the sweep would send to session: it is not waiting for the owner and has no unresolved
// approval or interaction (the delivery's sessionReady, for todo_recovery_test.go).
func (c *Component) SessionReady(session proto.Session) bool {
	return recoveryDelivery{s: c}.sessionReady(session)
}
