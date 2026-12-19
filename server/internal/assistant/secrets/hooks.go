package secrets

// The secret cards' test hooks: what only the root's tests take of the component, because those tests still run the
// cards through a whole Service (the fleet rig's node and cards, the hand-off rig's claims). Each goes when the last
// root test that uses it moves into this package (docs/server/architecture.md "The assistant root package"). The
// component's own code and tests keep its unexported names; a hook production code could name by accident can never
// be deleted.

// RunOutcome is the password card's outcome, which the secret_run tool answers as JSON.
type RunOutcome = secretRunOutcome

// StoreArgs are the 1Password store's tool arguments, which the secret_store tool reads as JSON.
type StoreArgs = storeToolArgs

// The password card's outcome statuses, and how much of each command's output (its end) the Agent gets.
const (
	StatusRan      = secretRan
	StatusFailed   = secretFailed
	StatusDeclined = secretDeclined
	StatusExpired  = secretExpired
	StatusRefused  = secretRefused
	OutputRunes    = secretRunOutputRunes
)
