// Package peercount classifies a paired member hub's computers as separate relayed (derived)
// machines versus folded into computers already reached directly on this hub, and formats
// the summary for `personad hub peer list`.
//
//persona:layer library
package peercount

import (
	"slices"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const viaHub = "hub"

type memberEntry struct{ member, entry string }

// Index maps each (memberHubID, memberMachineID) observed in this hub's machine paths to
// whether that computer is already reached directly on this hub (true) or only relayed as
// a separate derived machine (false).
type Index struct {
	direct map[memberEntry]bool
}

// NewIndex creates an empty classification index.
func NewIndex() *Index {
	return &Index{direct: map[memberEntry]bool{}}
}

// Record ingests one machine on this hub with its derived flag and reported paths.
func (x *Index) Record(derived bool, paths []devicewire.PathInfo) {
	isDirect := !derived || slices.ContainsFunc(paths, func(p devicewire.PathInfo) bool { return p.Via != viaHub })
	for _, p := range paths {
		if p.Via != viaHub || p.HubID == "" || p.ID == "" {
			continue
		}
		k := memberEntry{member: p.HubID, entry: p.ID}
		if isDirect {
			x.direct[k] = true
		} else if _, seen := x.direct[k]; !seen {
			x.direct[k] = false
		}
	}
}

// Count returns how many of memberHub's n computers (identified by idAt(i)) are separate
// relayed machines versus already reached directly on this hub.
func (x *Index) Count(memberHub string, n int, idAt func(int) string) (relayed, direct int) {
	if x == nil || len(x.direct) == 0 {
		return 0, 0
	}
	for i := range n {
		isDirect, ok := x.direct[memberEntry{member: memberHub, entry: idAt(i)}]
		if !ok {
			continue
		}
		if isDirect {
			direct++
		} else {
			relayed++
		}
	}
	return relayed, direct
}

// FormatMachines renders the localized computer count summary for `personad hub peer list`.
func FormatMachines(l i18n.Lang, total, relayed, direct int) string {
	if total == 0 || (relayed == 0 && direct == 0) {
		return i18n.T(l, "hub-cli.peer_machines", i18n.Args{"count": total})
	}
	if direct == total && relayed == 0 {
		return i18n.T(l, "hub-cli.peer_machines_direct", i18n.Args{"count": total})
	}
	if relayed == total && direct == 0 {
		return i18n.T(l, "hub-cli.peer_machines_relayed", i18n.Args{"count": total})
	}
	return i18n.T(l, "hub-cli.peer_machines_split", i18n.Args{"count": total, "relayed": relayed, "direct": direct})
}
