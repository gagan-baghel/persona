package extwire

// RollbackView is the owner-facing rollback affordance on an extension detail (the admin and app
// extension detail responses, JSON field "rollback"). The manager computes it from the registry's
// rollback decision so every client offers Roll back exactly when POST …/rollback accepts the
// request, including the anchored and anchor-less cross-build built-in predecessor states
// (#21926, #21937). It is a pure wire shape; the registry's RollbackTargetFor returns the same
// decision as primitive results and the manager maps them here.
type RollbackView struct {
	// Available says POST …/rollback would accept the request for this snapshot.
	Available bool `json:"available"`
	// Version is the version the rollback restores when Available: the previous package version,
	// or the compiled-in built-in predecessor's version when Target is "builtin".
	Version string `json:"version,omitempty"`
	// Target is "previous" (the package version before the last upgrade) or "builtin" (the
	// build's compiled-in extension that handed the slot to the installed package).
	Target string `json:"target,omitempty"`
}
