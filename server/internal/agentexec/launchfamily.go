package agentexec

import (
	"fmt"
)

// Canonical launcher families beyond the headless model.run keys in
// modelinvoke.go. The string values are the stable agent vocabulary carried on
// the wire and pinned by the node's golden launcher decisions; do not rename
// them. FamilyTraex is declared with the driver descriptor in descriptor.go.
const (
	FamilyCursor Family = "cursor"
	FamilyPi     Family = "pi"
	FamilyOmp    Family = "omp"
)

// UnknownFamilyError names an explicitly declared agent that no known adapter
// family implements. It wraps ErrUnknownLauncher so callers can errors.Is the
// typed miss and refuse instead of silently selecting a default driver.
type UnknownFamilyError struct {
	Agent string
}

func (e *UnknownFamilyError) Error() string {
	return fmt.Sprintf("%s: %q", ErrUnknownLauncher, e.Agent)
}

func (e *UnknownFamilyError) Unwrap() error { return ErrUnknownLauncher }

// ParseFamily maps an explicitly declared agent name to the closed family set.
// It never applies a default: an empty or unknown declaration is a typed miss.
// The name-only compatibility rule lives in FamilyForName.
func ParseFamily(agent string) (Family, error) {
	switch Family(agent) {
	case FamilyClaude, FamilyCodex, FamilyAgy, FamilyCursor, FamilyPi, FamilyTraex, FamilyOmp:
		return Family(agent), nil
	default:
		return "", &UnknownFamilyError{Agent: agent}
	}
}

// FamilyForName is the name-only heuristic for a launcher with no explicit
// agent declaration. An agent's own CLI name identifies it (codex, traex, pi,
// cursor, agy or omp); every other shell launcher is Claude-Code-compatible.
// The Claude result is an explicit compatibility policy for unrecognized shell
// names, not a parser default for an explicit agent.
func FamilyForName(name string) Family {
	switch Family(name) {
	case FamilyCodex, FamilyTraex, FamilyPi, FamilyCursor, FamilyAgy, FamilyOmp:
		return Family(name)
	default:
		return FamilyClaude
	}
}

// FamilyForDeclaration applies the node's read-only precedence: an explicit
// declaration wins and must name a known family; only an empty declaration
// falls back to the launcher name heuristic.
func FamilyForDeclaration(declared, name string) (Family, error) {
	if declared != "" {
		return ParseFamily(declared)
	}
	return FamilyForName(name), nil
}

// AsAdapterKey returns the read-only headless-CLI key for a family. W5-6a uses
// it for the read-only agent decision; the interactive transport protocol is
// selected when the launch path consumes the plan (W5-6b).
func AsAdapterKey(family Family) AdapterKey {
	return AdapterKey{Family: family, Protocol: ProtocolHeadlessCLI}
}
