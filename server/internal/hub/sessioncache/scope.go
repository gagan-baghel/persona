package sessioncache

import (
	"slices"

	"github.com/nwverse/persona/server/internal/sessionlist"
)

// ResolveLimitedScope applies an extension token's single-manager machine scope to a paged list options. It is the
// pure planning core of pagedSessions' limited branch: a machine/under-machine outside the owned set is rejected by
// the caller; with exactly one owned machine the unconstrained cross-machine hierarchy query is bound to it. It
// returns the possibly-mutated options and whether the scope still limits the query (more than one candidate machine
// and no machine selected).
func ResolveLimitedScope(opts sessionlist.Options, own []string) (sessionlist.Options, bool) {
	childMachine := opts.Machine
	if opts.Under != "" && opts.UnderMachine == "" && opts.CrossMachineHierarchy {
		childMachine = ""
	}
	if childMachine == "" && len(own) == 1 {
		if opts.Under != "" && opts.UnderMachine == "" && opts.CrossMachineHierarchy {
			opts.UnderMachine = opts.Machine
		}
		opts.Machine = own[0]
		childMachine = own[0]
	}
	return opts, childMachine == ""
}

// AllowedMachine reports whether mid is inside the extension's owned machine set.
func AllowedMachine(own []string, mid string) bool { return slices.Contains(own, mid) }
