package botmuxowner

// The BotMux Owner Union ID's test hooks (#7891): what only the root's tests take of the component, because those
// tests still run it through the whole Service (the display settings' PUT, the models' new connection calls, the
// relayed route). Each goes when the last root test that uses it moves into this package (docs/server/architecture.md
// "The assistant root package"). The component's own code and tests keep its unexported names; a hook production code
// could name by accident can never be deleted.

// OwnerCandidate is one suggestion of GET /api/v1/agents/botmux-owner-candidates, which a root test decodes.
type OwnerCandidate = botmuxOwnerCandidate

// OwnerCandidatesWait bounds the suggestions' whole fan-out, which a root test holds the route to.
const OwnerCandidatesWait = botmuxOwnerCandidatesWait
