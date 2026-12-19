package authrelay

// The auth relay's test hooks (#7891): what only the root's tests take of the component, because those tests still
// triage a stopped turn on the whole Service (the fake hub's sessions and devices, the work cards and an extension of
// their own). Each goes when the last root test that uses it moves into this package (docs/server/architecture.md "The
// assistant root package"). The component's own code and tests keep its unexported names; a hook production code
// could name by accident can never be deleted.

// MemberHubKind is the package's constant memberKind, the kind the devices give a computer only a member hub has,
// which the root's TestAuthRelayNotAMembersComputer gives the computer whose link is not handed on.
const MemberHubKind = memberKind
