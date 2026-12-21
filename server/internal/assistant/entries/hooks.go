package entries

import "context"

// The ledger API's test hooks (#7891): what only the root's tests take of the component, because those tests still
// run it through the whole Service (the manager database, the extension trust store, the categories). Each goes when
// the last root test that uses it moves into this package (docs/server/architecture.md "The assistant root package").
// The component's own code and tests keep its unexported names; a hook production code could name by accident can
// never be deleted.

// SetNodeDialForTest makes the same-machine proof reach the node through dial instead of the same user's socket; nil
// goes back to the socket. The root's ledger tests answer the node's ping with it (entries_test.go).
func (c *Component) SetNodeDialForTest(dial func(context.Context, any) ([]byte, error)) {
	c.dial = dial
}
