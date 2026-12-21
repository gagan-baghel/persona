package sessioncache

import (
	"encoding/json"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/sessionlist"
)

// IndexPass is one machine's encoded list about to be replaced in the paginated sessionlist index. It is the pure
// planning core of the hub's indexStampedLocked pass: alignment, row selection, local fold counts, cross-machine
// root resolution and the IndexedRow projection. The hub keeps the index itself, the alignment/cross-fold state and
// the locks; ParentShown answers whether another machine currently lists a root session.
type indexPass struct {
	Mid     string
	List    []proto.Session
	Encoded []SentRow
	Stamp   bool
	Manager string
	// AllowReuse is the hub's per-machine "not previously unaligned" bit. ReuseItems is called only when the pass is
	// aligned (every encoded row matched its own id) and AllowReuse is true.
	AllowReuse bool
	// ReuseItems returns the previous indexed items for the selected composite ids, used to preserve payloads on a
	// reused encoded row. The hub supplies sessionlist.Index.Items; nil means fresh zero items.
	ReuseItems func(ids []string) []sessionlist.Item
	// ParentShown reports whether (mid, sid) is a shown session on another machine for this pass.
	ParentShown func(mid, sid string) bool
}

// IndexPassResult is the planned replacement. Items aligns with IDs; Rows are the selected list indexes; Aligned
// reports every encoded row matched its own id; CrossParents names the parent machines this pass references.
type indexPassResult struct {
	Items        []sessionlist.Item
	IDs          []string
	Rows         []int
	Aligned      bool
	CrossParents map[string]bool
	Manager      string
}

// IndexPass is the exported alias for the pass input.
type IndexPass = indexPass

// IndexPassResult is the exported alias for the planned replacement.
type IndexPassResult = indexPassResult

// PlanIndexPass computes the index replacement for one machine list without touching the index or any Hub state.
func PlanIndexPass(in IndexPass) IndexPassResult {
	mid, list, encoded := in.Mid, in.List, in.Encoded
	full := make(map[string]json.RawMessage, len(encoded))
	for _, row := range encoded {
		full[row.ID] = row.Raw
	}
	// A row's summary is read from the row and its full row from the bytes under its id: the same session only while
	// every row encoded under an id of its own. A duplicate id takes the last one's bytes and the first one's summary,
	// so after a pass that is not so, and in the pass after it, every row is computed again.
	aligned := len(encoded) == len(list) && len(full) == len(encoded)
	rows := make([]int, 0, len(list))
	ids := make([]string, 0, len(list))
	seen := make(map[string]bool, len(list))
	for i := range list {
		sid := list[i].SessionID
		if sid == "" || seen[sid] || len(full[sid]) == 0 {
			continue
		}
		seen[sid] = true
		rows = append(rows, i)
		ids = append(ids, sessionlist.ListID(mid, sid))
	}
	var items []sessionlist.Item
	if aligned && in.AllowReuse && in.ReuseItems != nil {
		items = in.ReuseItems(ids) // what each row was indexed as, to compare
	} else {
		items = make([]sessionlist.Item, len(ids))
	}
	var crossParents map[string]bool
	var localKids map[string]proto.SessionChildren
	for _, i := range rows {
		if list[i].Children().Total > 0 {
			localKids = map[string]proto.SessionChildren{}
			break
		}
	}
	if localKids != nil {
		for _, i := range rows {
			r := list[i].FoldedUnder()
			rm := list[i].FoldedUnderMachineID()
			if r == "" || (rm != "" && rm != mid) || !seen[r] {
				continue
			}
			c := localKids[r]
			c.Total++
			switch list[i].State {
			case proto.StateWorking:
				c.Working++
			case proto.StateNeedsYou:
				c.NeedsYou++
			}
			if list[i].FoldedAs() == proto.FoldedAsSide && list[i].State == proto.StateUnread {
				c.SidesUnread++
			}
			localKids[r] = c
		}
	}
	for k, i := range rows {
		root := list[i].FoldedUnder() // the paged list folds it only under a row it lists (roots, parent_session_id)
		rootMachine := list[i].FoldedUnderMachineID()
		if rootMachine == mid {
			rootMachine = ""
		}
		if root != "" {
			if rootMachine == "" {
				if !seen[root] {
					root = ""
				}
			} else {
				if crossParents == nil {
					crossParents = map[string]bool{}
				}
				crossParents[rootMachine] = true
				if in.ParentShown != nil && !in.ParentShown(rootMachine, root) {
					root, rootMachine = "", ""
				}
			}
		}
		var local proto.SessionChildren
		if localKids != nil {
			local = localKids[list[i].SessionID]
		}
		items[k] = sessionlist.IndexedRow(mid, ids[k], &list[i], in.Stamp, in.Manager, root, rootMachine, local, full[list[i].SessionID], items[k])
	}
	// The machine's manager goes with its batch (?manager=<id>, sessionsManager): the one a kept list is stamped with,
	// else the one its rows came stamped with (stamped: every row of a machine carries its manager).
	// Premise: all rows of one machine's list share one manager (a machine has one owner), so the first row names it.
	manager := in.Manager
	if !in.Stamp && len(list) > 0 {
		manager = list[0].Manager
	}
	return indexPassResult{Items: items, IDs: ids, Rows: rows, Aligned: aligned, CrossParents: crossParents, Manager: manager}
}
