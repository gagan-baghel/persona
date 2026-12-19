// Machine-name resolution turns the computer names a person or Agent types into the stable device id the hub uses.
// An id wins, then display names, then ssh aliases (case-insensitive). Ambiguous names are refused rather than
// resolved to the first row in inventory. Keeping this small rule outside the assistant root lets every entrypoint
// accept the same names without growing the root package.

package assistantwire

import (
	"errors"
	"strings"
)

var (
	// ErrUnknownMachine names a query no machine row matches.
	ErrUnknownMachine = errors.New("unknown machine")
	// ErrAmbiguousMachine names a query that matches more than one machine at the same precedence level.
	ErrAmbiguousMachine = errors.New("ambiguous machine name")
)

// ResolveMachine returns the single machine identified by id, display name or ssh alias. Ids are exact; names and aliases
// ignore case. Every display name precedes every ssh alias, so an alias cannot win over another machine's name.
// On ErrAmbiguousMachine, matches holds the competing rows; on ErrUnknownMachine it is nil.
func ResolveMachine(devices []Device, query string) (match Device, matches []Device, err error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return Device{}, nil, ErrUnknownMachine
	}
	passes := []func(Device) bool{
		func(d Device) bool { return d.ID == query },
		func(d Device) bool { return d.Name != "" && strings.EqualFold(d.Name, query) },
		func(d Device) bool { return d.SSHHost != "" && strings.EqualFold(d.SSHHost, query) },
	}
	for _, same := range passes {
		var found []Device
		for _, d := range devices {
			if same(d) {
				found = append(found, d)
			}
		}
		switch len(found) {
		case 0:
			continue
		case 1:
			return found[0], nil, nil
		default:
			return Device{}, found, ErrAmbiguousMachine
		}
	}
	return Device{}, nil, ErrUnknownMachine
}

// FindMachine is ResolveMachine's boolean form for callers that only need the row. An ambiguous name matches nothing; callers
// that can explain the problem use ResolveMachine directly.
func FindMachine(devices []Device, query string) (Device, bool) {
	d, _, err := ResolveMachine(devices, query)
	return d, err == nil
}

// MachineIDs joins stable ids for the unknown-machine hints. Names are left to MachineCandidates, which can show
// both forms without changing the id-only list used by task errors.
func MachineIDs(devices []Device) string {
	ids := make([]string, 0, len(devices))
	for _, d := range devices {
		ids = append(ids, d.ID)
	}
	return strings.Join(ids, ", ")
}

// MachineCandidates describes the listed machines as "name (id)", or just the id when there is no separate name. The
// conversation switch uses it in unknown and ambiguous-machine errors so the caller can correct the request without
// another lookup.
func MachineCandidates(devices []Device) []string {
	out := make([]string, 0, len(devices))
	for _, d := range devices {
		id := strings.TrimSpace(d.ID)
		if id == "" {
			continue
		}
		name := strings.TrimSpace(d.Name)
		if name == "" || strings.EqualFold(name, id) {
			out = append(out, id)
			continue
		}
		out = append(out, name+" ("+id+")")
	}
	return out
}
