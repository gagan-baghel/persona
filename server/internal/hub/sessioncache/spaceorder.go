package sessioncache

import (
	"cmp"
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/sessionlist"
)

// SpaceRef is one space of the order: its computer, and the group attribute (space_id, else workspace_id) that the
// list's space= filter and the catalog's spaces name it by, "" for the computer's Agents in no space.
type spaceRef struct {
	MachineID string `json:"machine_id"`
	ID        string `json:"id"`
}

// SpaceRef is the exported alias the hub root names.
type SpaceRef = spaceRef

// SpaceOrderedPage is a page with the space order beside it, and its counts when with_counts=1 asked for them too.
type spaceOrderedPage struct {
	sessionlist.Page
	Counts     *sessionlist.Counts `json:"counts,omitempty"`
	SpaceOrder []SpaceRef          `json:"space_order"`
}

// SpaceOrderedPage is the exported alias.
type SpaceOrderedPage = spaceOrderedPage

// ParseSpaceOrderAsked says whether a page read asks for the space order: with_space_order once, 1 or true; 0, false and
// no key are no; the key repeated or another value is invalid_query.
func ParseSpaceOrderAsked(q url.Values) (bool, error) {
	values, asked := q["with_space_order"]
	if !asked {
		return false, nil
	}
	if len(values) != 1 {
		return false, errors.New("with_space_order must have exactly one value")
	}
	switch values[0] {
	case "1", "true":
		return true, nil
	case "0", "false":
		return false, nil
	}
	return false, errors.New("with_space_order must be true, false, 1, or 0")
}

// toldSpace is one manager-reported space on one computer.
type toldSpace struct {
	Machine string
	Space   assistantwire.FleetSpace
}

// ToldSpace is the exported alias.
type ToldSpace = toldSpace

// OrderSpaces merges the managers' reported spaces across the computers a page covers and orders them by the keys
// their managers told: byte by byte key, then machine, then group. The hub decides nothing of the order. A computer
// outside cover is dropped; cover reports whether a machine belongs to the page's machine/manager/extension scope
// (and still exists). Never nil.
func OrderSpaces(all []ToldSpace, cover func(mid string) bool) []SpaceRef {
	all = slices.DeleteFunc(all, func(t ToldSpace) bool { return !cover(t.Machine) })
	slices.SortFunc(all, func(a, b ToldSpace) int {
		return cmp.Or(strings.Compare(a.Space.Key, b.Space.Key), strings.Compare(a.Machine, b.Machine),
			strings.Compare(a.Space.Group, b.Space.Group))
	})
	out := make([]SpaceRef, 0, len(all))
	for _, t := range all {
		out = append(out, SpaceRef{MachineID: t.Machine, ID: t.Space.Group})
	}
	return out
}
