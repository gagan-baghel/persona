// Package launcherkey owns the selection of a managed launcher's sealed key material for the computer that will use
// it. The assistant root package stores and opens the material; this package keeps routing, precedence, scope, and
// fallback decisions independent of secret values.
//
//persona:layer library
package launcherkey

import (
	"slices"
	"sort"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const (
	ShareAll      = "all"
	ShareSelected = "selected"
	ShareNone     = "none"
)

// selection is the effective sealed key and trimmed destination computer for one routed call.
type selection struct {
	sealed string
	via    string
}

// Sealed returns the selected sealed material without exposing it as a mutable record field.
func (s selection) Sealed() string { return s.sealed }

// Via returns the trimmed destination computer.
func (s selection) Via() string { return s.via }

// SameMachine reports whether two machine identifiers name the same physical computer.
type SameMachine func(a, b string) bool

// Resolve selects the key for via, loading computers' keys only for a nonempty routed destination. An empty via is
// the manager's own call and always uses the provider's global key. A load failure is returned rather than silently
// falling back to the global account.
func Resolve(global, launcher, via string, load func() ([]assistantwire.LauncherMachineKey, error), same SameMachine) (selection, error) {
	selected := selection{sealed: global, via: strings.TrimSpace(via)}
	if selected.via == "" {
		return selected, nil
	}
	keys, err := load()
	if err != nil {
		return selected, err
	}
	selected.sealed = Sealed(global, launcher, selected.via, keys, same)
	return selected, nil
}

// Sealed is the key that machine uses: its own when it has one, else the provider's.
func Sealed(global, launcher, machine string, keys []assistantwire.LauncherMachineKey, same SameMachine) string {
	machine = strings.TrimSpace(machine)
	if machine == "" {
		return global
	}
	for _, k := range keys {
		if k.Launcher == launcher && k.KeySealed != "" &&
			(k.Machine == machine || same != nil && same(k.Machine, machine)) {
			return k.KeySealed
		}
	}
	return global
}

// candidate is one sealed key the manager may read for a launcher: its own, or one a computer holds.
type candidate struct {
	sealed  string
	machine string // "" for the launcher's own key
}

// Sealed returns the candidate's sealed material.
func (c candidate) Sealed() string { return c.sealed }

// Machine returns the candidate's computer, or "" for the launcher's global key.
func (c candidate) Machine() string { return c.machine }

// provider is the key-routing portion of a stored managed launcher.
type provider struct {
	name          string
	keySealed     string
	viaMachine    string
	share         string
	scopeMachines []string
}

// NewProvider captures the routing attributes Candidates reads; the returned implementation record is opaque.
func NewProvider(name, keySealed, viaMachine, share string, scopeMachines []string) provider {
	return provider{name: name, keySealed: keySealed, viaMachine: viaMachine, share: share, scopeMachines: scopeMachines}
}

// Candidates returns the sealed key(s) to try for l, honoring Sealed's precedence (a computer's own key overrides the
// launcher's global key):
//   - When ViaMachine names a routed machine, Sealed selects that machine's effective key (its per-computer key when
//     present, falling back to the provider's global key only when that machine has none); if empty, returns nil so the launcher is
//     skipped instead of borrowing another computer's key.
//   - When the launcher is not shared to any computer (ShareNone), only the launcher's own global key applies.
//   - When the launcher is scoped to selected computers (ShareSelected), only in-scope computers' keys are considered
//     via Sealed, with per-computer overrides ordered before the global fallback.
//   - Otherwise, per-computer keys are tried first in sorted machine-name order, with the provider's global key as fallback.
func Candidates(l provider, machineKeys []assistantwire.LauncherMachineKey, same SameMachine) []candidate {
	if via := strings.TrimSpace(l.viaMachine); via != "" {
		sealed := Sealed(l.keySealed, l.name, via, machineKeys, same)
		if sealed == "" {
			return nil
		}
		return []candidate{{sealed: sealed, machine: via}}
	}
	if l.share == ShareNone {
		if l.keySealed == "" {
			return nil
		}
		return []candidate{{sealed: l.keySealed}}
	}
	if l.share == ShareSelected {
		machines := slices.Clone(l.scopeMachines)
		sort.Strings(machines)
		var overrides, fallbacks []candidate
		seen := map[string]bool{}
		for _, m := range machines {
			sealed := Sealed(l.keySealed, l.name, m, machineKeys, same)
			if sealed == "" || seen[sealed] {
				continue
			}
			seen[sealed] = true
			if l.keySealed != "" && sealed == l.keySealed {
				fallbacks = append(fallbacks, candidate{sealed: sealed, machine: m})
			} else {
				overrides = append(overrides, candidate{sealed: sealed, machine: m})
			}
		}
		return append(overrides, fallbacks...)
	}
	keys := slices.Clone(machineKeys)
	sort.Slice(keys, func(i, j int) bool { return keys[i].Machine < keys[j].Machine })
	out := make([]candidate, 0, len(keys)+1)
	seen := map[string]bool{}
	for _, k := range keys {
		if k.KeySealed == "" || seen[k.KeySealed] {
			continue
		}
		seen[k.KeySealed] = true
		out = append(out, candidate{sealed: k.KeySealed, machine: k.Machine})
	}
	if l.keySealed != "" && !seen[l.keySealed] {
		out = append(out, candidate{sealed: l.keySealed})
	}
	return out
}
