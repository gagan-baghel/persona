package fleetinventory

import (
	"maps"
	"slices"

	"github.com/nwverse/persona/server/internal/proto"
)

// ---- children folded into their parent (#5120), a tab's workers into its lead (#5180), side sessions into the
// session they were started from (#7944), and cross-machine A2A / dispatch subagents across the fleet ----
// docs/protocol/protocol.md "Session hierarchy"

// Fold is what folding says of one machine's list: the session each folded row folds under (its topmost
// listed ancestor, with underMachine set when that ancestor lives on another computer), why for a row that is no child
// (as: proto.FoldedAsWorker or proto.FoldedAsSide), the side session a row folded through one belongs to (side, not
// set on that side itself), and the rollup each such ancestor carries of all the rows folded under it (including
// cross-machine children).
type Fold struct {
	under        map[string]string
	underMachine map[string]string
	as           map[string]string
	side         map[string]string
	children     map[string]*proto.SessionChildren
	todoLinked   map[string]proto.SessionChildren
}

// TodoLinked returns the subset of each root's folded children already represented by an origin todo of that root.
// The counts use the same listed-row and working/needs-you conditions as Children and include cross-machine rows.
func (f Fold) TodoLinked() map[string]proto.SessionChildren { return f.todoLinked }

// addTodoLinked records one actually folded child whose origin todo belongs to the same root. Its state conditions
// are exactly the Children.Working/NeedsYou conditions at each fold site.
func addTodoLinked(f *Fold, root, origin, state string) {
	if origin == "" || origin != root || state != proto.StateWorking && state != proto.StateNeedsYou {
		return
	}
	if f.todoLinked == nil {
		f.todoLinked = map[string]proto.SessionChildren{}
	}
	c := f.todoLinked[root]
	if state == proto.StateWorking {
		c.Working++
	} else {
		c.NeedsYou++
	}
	f.todoLinked[root] = c
}

// tabKey is a host tab of one machine's list (a herdr tab): its space kind, space and slot.
type tabKey struct{ kind, space, slot string }

// Entry holds only the lightweight hierarchy metadata needed to fold across machines without retaining full
// ~1.5 KB proto.Session copies. All fields are comparable so slices.Equal detects unchanged fold inputs cheaply.
type Entry struct {
	sessionID             string
	state                 string
	isSubagent            bool
	parentMachineID       string
	parentSessionID       string
	askingParentSessionID string
	rootSessionID         string
	parentAgentID         string
	assistant             bool
	archived              bool
	hiddenByDirectory     bool
	hidden                bool
	spaceKind             string
	spaceID               string
	slotID                string
	todoOrigin            string
	hasPaneIndex          bool
	paneIndex             int
}

func (e *Entry) listed() bool {
	return (!e.archived || e.assistant) && !e.hiddenByDirectory && !e.hidden
}

func (e *Entry) isChild() bool {
	return e.isSubagent || e.parentSessionID != "" || e.askingParentSessionID != "" ||
		(e.rootSessionID != "" && e.rootSessionID != e.sessionID)
}

func (e *Entry) tabSeat() bool {
	return !e.assistant && e.sessionID != "" && e.spaceID != "" && e.slotID != "" && !e.isChild() && e.state != proto.StateOffline
}

// Entries copies the comparable hierarchy fields needed for cross-machine folding.
func Entries(list []proto.Session, hidden map[string]bool) []Entry {
	return EntriesWithTodos(list, hidden, nil)
}

// EntriesWithTodos also records each row's origin todo conversation for todo/child deduplication during folding.
func EntriesWithTodos(list []proto.Session, hidden map[string]bool, todoOrigins map[string]string) []Entry {
	out := make([]Entry, len(list))
	for i := range list {
		s := &list[i]
		e := Entry{
			sessionID:             s.SessionID,
			state:                 s.State,
			isSubagent:            s.IsSubagent,
			parentMachineID:       s.ParentMachineID(),
			parentSessionID:       s.ParentSessionID,
			askingParentSessionID: s.AskingParentSessionID(),
			rootSessionID:         s.RootSessionID,
			parentAgentID:         s.ParentAgentID(),
			assistant:             s.Assistant,
			archived:              s.Archived,
			hiddenByDirectory:     s.HiddenByDirectory(),
			hidden:                hidden[s.SessionID],
			spaceKind:             s.SpaceKind,
			spaceID:               s.SpaceID,
			slotID:                s.SlotID,
		}
		if s.PaneIndex != nil {
			e.hasPaneIndex, e.paneIndex = true, *s.PaneIndex
		}
		if s.Todo != nil {
			e.todoOrigin = todoOrigins[s.Todo.ID]
		}
		out[i] = e
	}
	return out
}

// FoldSessions folds a machine's complete list (its rows as decorated, their states computed). Only the rows the apps
// are shown are listed: not an archived Agent (the hub leaves those out, deleted_sessions.go), nor one in hidden (a
// review's reviewer, which publishList leaves out). A child (a subagent, or a session that names a parent or another
// root, proto.Session.IsChild) has as its parent the listed row its parent_session_id names, else the one its
// asking_parent_session_id names, else its root_session_id's; it folds under the topmost listed ancestor that parent
// leads to. A side session (sideParents, #7944) has as its parent the row its parent_agent_id names and is marked
// proto.FoldedAsSide; a row that folds through a side further up names the nearest one (folded_side). A tab's worker
// (tabLeads, #5180) has its tab's lead as its parent and is marked proto.FoldedAsWorker; a side is in no tab team. An
// orphan (no listed parent) and a row whose ancestors go round in a cycle fold under nothing. Each ancestor that rows
// fold under counts them all, whatever their depth, by their own states, how many of them are its workers, and how
// many are side sessions, by their own states.
func FoldSessions(list []proto.Session, hidden map[string]bool) Fold {
	return foldSessions(list, hidden, nil)
}

// FoldSessionsWithTodos is FoldSessions with the todo-id -> origin-conversation map used for duplicate counts.
func FoldSessionsWithTodos(list []proto.Session, hidden map[string]bool, todoOrigins map[string]string) Fold {
	return foldSessions(list, hidden, todoOrigins)
}

func foldSessions(list []proto.Session, hidden map[string]bool, todoOrigins map[string]string) Fold {
	listed := func(s *proto.Session) bool {
		return (!s.Archived || s.Assistant) && !s.HiddenByDirectory() && !hidden[s.SessionID]
	}
	if !mayFold(list, listed) {
		return Fold{} // what the walk below finds for such a list, without the index it builds
	}
	at := make(map[string]int, len(list))
	for i := range list {
		if _, dup := at[list[i].SessionID]; !dup && listed(&list[i]) {
			at[list[i].SessionID] = i
		}
	}
	counted := func(i int) bool { j, ok := at[list[i].SessionID]; return ok && j == i }
	sides := sideParents(list, at, counted)
	lead := tabLeads(list, func(i int) bool { _, side := sides[i]; return counted(i) && !side })
	parent := func(i int) int {
		s := &list[i]
		if !s.IsChild() {
			if j, ok := sides[i]; ok {
				return j
			}
			if j, ok := lead[i]; ok {
				return j
			}
			return -1
		}
		// A row whose parent lives on another computer cannot fold inside a single-machine list.
		if pm := s.ParentMachineID(); pm != "" && (s.MachineID == "" || pm != s.MachineID) {
			return -1
		}
		root := s.RootSessionID
		if root == s.SessionID {
			root = ""
		}
		for _, id := range [...]string{s.ParentSessionID, s.AskingParentSessionID(), root} {
			if j, ok := at[id]; ok && id != "" && j != i {
				return j
			}
		}
		return -1
	}
	var f Fold
	var path []int // the rows walked up from one child, to find a cycle
	for i := range list {
		if at[list[i].SessionID] != i || !listed(&list[i]) {
			continue
		}
		top := i
		path = append(path[:0], i)
		for {
			p := parent(top)
			if p < 0 {
				break
			}
			if slices.Contains(path, p) {
				top = i // a cycle: no topmost ancestor
				break
			}
			path = append(path, p)
			top = p
		}
		if top == i {
			continue
		}
		if f.under == nil {
			f.under, f.children = map[string]string{}, map[string]*proto.SessionChildren{}
		}
		id, root := list[i].SessionID, list[top].SessionID
		f.under[id] = root
		c := f.children[root]
		if c == nil {
			c = &proto.SessionChildren{}
			f.children[root] = c
		}
		c.Total++
		switch list[i].State {
		case proto.StateWorking:
			c.Working++
		case proto.StateNeedsYou:
			c.NeedsYou++
		}
		if list[i].Todo != nil {
			addTodoLinked(&f, root, todoOrigins[list[i].Todo.ID], list[i].State)
		}
		_, side := sides[i]
		if _, worker := lead[i]; worker || side { // a worker or a side itself, not a row folded through one
			if f.as == nil {
				f.as = map[string]string{}
			}
			if side {
				f.as[id] = proto.FoldedAsSide
				c.Sides++
				switch list[i].State {
				case proto.StateWorking:
					c.SidesWorking++
				case proto.StateNeedsYou:
					c.SidesNeedsYou++
				case proto.StateUnread:
					c.SidesUnread++
				}
			} else {
				f.as[id] = proto.FoldedAsWorker
				c.Workers++
			}
			continue
		}
		// The nearest side on the way up, the topmost row aside (it folds under nothing, so it is no side here).
		for _, p := range path[1 : len(path)-1] {
			if _, ok := sides[p]; ok {
				if f.side == nil {
					f.side = map[string]string{}
				}
				f.side[id] = list[p].SessionID
				break
			}
		}
	}
	return f
}

// FoldFleet folds decorated lists across every machine in lists: same-machine children, tab teams and side sessions
// fold identically to FoldSessions, and cross-machine children (ParentMachineID != machine) walk up to their topmost
// listed ancestor across machines, setting underMachine on the child's fold and rolling their state into the
// ancestor's SessionChildren on the parent machine.
func FoldFleet(lists map[string][]proto.Session, hidden map[string]map[string]bool) map[string]Fold {
	entries := make(map[string][]Entry, len(lists))
	for m, list := range lists {
		entries[m] = Entries(list, hidden[m])
	}
	return FoldFleetEntries(entries)
}

// FoldFleetEntries computes cross-machine folds from the cached hierarchy entries.
func FoldFleetEntries(machines map[string][]Entry) map[string]Fold {
	type nodeRef struct {
		machine string
		idx     int
	}
	at := make(map[string]map[string]int, len(machines))
	sides := make(map[string]map[int]int, len(machines))
	leads := make(map[string]map[int]int, len(machines))
	// Use *Fold entries during the walk so same-machine child and root mutations (mf and rf when
	// top.machine == m) update the exact same struct and never overwrite folded_as or children.
	foldsPtr := make(map[string]*Fold, len(machines))
	for m, list := range machines {
		foldsPtr[m] = &Fold{}
		idxMap := make(map[string]int, len(list))
		for i := range list {
			if _, dup := idxMap[list[i].sessionID]; !dup && list[i].listed() {
				idxMap[list[i].sessionID] = i
			}
		}
		at[m] = idxMap
		counted := func(i int) bool { j, ok := idxMap[list[i].sessionID]; return ok && j == i }
		sides[m] = sideParentsEntries(list, idxMap, counted)
		leads[m] = tabLeadsEntries(list, func(i int) bool { _, side := sides[m][i]; return counted(i) && !side })
	}
	parentOf := func(ref nodeRef) (nodeRef, bool) {
		list := machines[ref.machine]
		e := &list[ref.idx]
		if !e.isChild() {
			if j, ok := sides[ref.machine][ref.idx]; ok {
				return nodeRef{ref.machine, j}, true
			}
			if j, ok := leads[ref.machine][ref.idx]; ok {
				return nodeRef{ref.machine, j}, true
			}
			return nodeRef{}, false
		}
		pm := e.parentMachineID
		if pm == "" {
			pm = ref.machine
		}
		if e.parentSessionID != "" {
			if j, ok := at[pm][e.parentSessionID]; ok && (pm != ref.machine || j != ref.idx) {
				return nodeRef{pm, j}, true
			}
		}
		if e.askingParentSessionID != "" {
			if j, ok := at[pm][e.askingParentSessionID]; ok && (pm != ref.machine || j != ref.idx) {
				return nodeRef{pm, j}, true
			}
		}
		if pm == ref.machine {
			root := e.rootSessionID
			if root == e.sessionID {
				root = ""
			}
			if root != "" {
				if j, ok := at[ref.machine][root]; ok && j != ref.idx {
					return nodeRef{ref.machine, j}, true
				}
			}
		}
		return nodeRef{}, false
	}

	var path []nodeRef
	for m, list := range machines {
		mf := foldsPtr[m]
		for i := range list {
			if at[m][list[i].sessionID] != i || !list[i].listed() {
				continue
			}
			start := nodeRef{m, i}
			top := start
			path = append(path[:0], start)
			for {
				p, ok := parentOf(top)
				if !ok {
					break
				}
				if slices.Contains(path, p) {
					top = start // a cycle: no topmost ancestor
					break
				}
				path = append(path, p)
				top = p
			}
			if top == start {
				continue
			}
			id := list[i].sessionID
			rootID := machines[top.machine][top.idx].sessionID

			if mf.under == nil {
				mf.under = map[string]string{}
			}
			mf.under[id] = rootID
			if top.machine != m {
				if mf.underMachine == nil {
					mf.underMachine = map[string]string{}
				}
				mf.underMachine[id] = top.machine
			}

			rf := foldsPtr[top.machine]
			if rf.children == nil {
				rf.children = map[string]*proto.SessionChildren{}
			}
			c := rf.children[rootID]
			if c == nil {
				c = &proto.SessionChildren{}
				rf.children[rootID] = c
			}
			c.Total++
			switch list[i].state {
			case proto.StateWorking:
				c.Working++
			case proto.StateNeedsYou:
				c.NeedsYou++
			}
			addTodoLinked(rf, rootID, list[i].todoOrigin, list[i].state)
			_, side := sides[m][i]
			if _, worker := leads[m][i]; worker || side {
				if mf.as == nil {
					mf.as = map[string]string{}
				}
				if side {
					mf.as[id] = proto.FoldedAsSide
					c.Sides++
					switch list[i].state {
					case proto.StateWorking:
						c.SidesWorking++
					case proto.StateNeedsYou:
						c.SidesNeedsYou++
					case proto.StateUnread:
						c.SidesUnread++
					}
				} else {
					mf.as[id] = proto.FoldedAsWorker
					c.Workers++
				}
				continue
			}
			if top.machine == m {
				for _, p := range path[1 : len(path)-1] {
					if p.machine == m {
						if _, ok := sides[m][p.idx]; ok {
							if mf.side == nil {
								mf.side = map[string]string{}
							}
							mf.side[id] = machines[m][p.idx].sessionID
							break
						}
					}
				}
			}
		}
	}
	folds := make(map[string]Fold, len(foldsPtr))
	for m, f := range foldsPtr {
		folds[m] = *f
	}
	return folds
}

func sideParentsEntries(list []Entry, at map[string]int, counted func(int) bool) map[int]int {
	var out map[int]int
	for i := range list {
		e := &list[i]
		id := e.parentAgentID
		if id == "" || id == e.sessionID || e.isChild() || !counted(i) {
			continue
		}
		if j, ok := at[id]; ok && j != i && sidePair(e.assistant, list[j].assistant) {
			if out == nil {
				out = map[int]int{}
			}
			out[i] = j
		}
	}
	return out
}

func tabLeadsEntries(list []Entry, counted func(int) bool) map[int]int {
	member := func(i int) (tabKey, bool) {
		e := &list[i]
		if !e.tabSeat() || !counted(i) {
			return tabKey{}, false
		}
		return tabKey{e.spaceKind, e.spaceID, e.slotID}, true
	}
	var leads map[tabKey]int
	for i := range list {
		if !list[i].hasPaneIndex || list[i].paneIndex != 0 {
			continue
		}
		if k, ok := member(i); ok {
			if leads == nil {
				leads = map[tabKey]int{}
			}
			if _, two := leads[k]; two {
				leads[k] = -1
			} else {
				leads[k] = i
			}
		}
	}
	var out map[int]int
	for i := range list {
		k, ok := member(i)
		if !ok {
			continue
		}
		if j, has := leads[k]; has && j >= 0 && j != i {
			if out == nil {
				out = map[int]int{}
			}
			out[i] = j
		}
	}
	return out
}

// mayFold: a row of list may fold, so FoldSessions has to walk it: a listed row is a child, a listed row may be a side
// (sideSeat), or listed rows that can be of a tab's team (tabSeat) sit in a first pane (a lead) and in another pane (a
// worker; a second row in its tab's first pane would leave it without a lead). None of these, and no row has a parent,
// so nothing folds. Each test asks less than FoldSessions does (a side's parent_agent_id need name no listed row here),
// and rows listed twice count each time: that can only say a fold is possible where FoldSessions finds none.
func mayFold(list []proto.Session, listed func(*proto.Session) bool) bool {
	var first, other bool
	for i := range list {
		s := &list[i]
		switch {
		case !listed(s):
		case s.IsChild(), sideSeat(s):
			return true
		case tabSeat(s):
			if p := s.PaneIndex; p != nil && *p == 0 {
				first = true
			} else {
				other = true
			}
			if first && other {
				return true
			}
		}
	}
	return false
}

// sideSeat: s can be a side session as far as the row alone tells (sideParents): no child, naming a
// parent_agent_id other than itself.
func sideSeat(s *proto.Session) bool {
	id := s.ParentAgentID()
	return id != "" && id != s.SessionID && !s.IsChild()
}

// sidePair: a row folds as a side under a row of its own kind only. An Agent's side chat folds under the Agent session
// (#7944, #19005), an assistant side chat (assistant/aside, whose node names its conversation as its parent_agent_id)
// under that assistant conversation; an Agent never folds under an assistant conversation, nor the other way round.
func sidePair(child, parent bool) bool { return child == parent }

// tabSeat: s can be of a tab's team as far as the row alone tells (tabLeads): a session, not the assistant's, in a
// named space and slot, no child and not offline.
func tabSeat(s *proto.Session) bool {
	return !s.Assistant && s.SessionID != "" && s.SpaceID != "" && s.SlotID != "" && !s.IsChild() && s.State != proto.StateOffline
}

// sideParents finds the side sessions of a machine's list (#7944): for each, by its index, the index of the row its
// parent_agent_id names. A side is a counted row (the listed rows, each id once) that is no child and names another
// counted row of its own kind (sidePair: Agent under Agent, an assistant side chat under its assistant conversation);
// that row need not run. A child keeps folding by its
// own parent fields.
func sideParents(list []proto.Session, at map[string]int, counted func(int) bool) map[int]int {
	var out map[int]int
	for i := range list {
		s := &list[i]
		id := s.ParentAgentID()
		if id == "" || id == s.SessionID || s.IsChild() || !counted(i) {
			continue
		}
		if j, ok := at[id]; ok && j != i && sidePair(s.Assistant, list[j].Assistant) {
			if out == nil {
				out = map[int]int{}
			}
			out[i] = j
		}
	}
	return out
}

// tabLeads finds the tab teams of a machine's list (#5180): for each worker, by its index, its lead's index. A tab is
// the rows of one space kind, space and slot, both named; a row of the assistant's is in none. Its lead is the one row
// counted (the listed rows, each id once) in its first pane (pane_index 0) that is no child and not offline; a tab with
// none or more than one such row has no lead, its Agents peers. Every other counted row of a tab with a lead that is
// no child (a child folds by its own parent) and not offline (a stopped pane has left the team) is its worker.
func tabLeads(list []proto.Session, counted func(int) bool) map[int]int {
	member := func(i int) (tabKey, bool) {
		s := &list[i]
		if !tabSeat(s) || !counted(i) {
			return tabKey{}, false
		}
		return tabKey{s.SpaceKind, s.SpaceID, s.SlotID}, true
	}
	var leads map[tabKey]int // the lead's index; -1 for a tab with more than one row in its first pane
	for i := range list {
		if p := list[i].PaneIndex; p == nil || *p != 0 {
			continue
		}
		if k, ok := member(i); ok {
			if leads == nil {
				leads = map[tabKey]int{}
			}
			if _, two := leads[k]; two {
				leads[k] = -1
			} else {
				leads[k] = i
			}
		}
	}
	var out map[int]int
	for i := range list {
		k, ok := member(i)
		if !ok {
			continue
		}
		if j, has := leads[k]; has && j >= 0 && j != i {
			if out == nil {
				out = map[int]int{}
			}
			out[i] = j
		}
	}
	return out
}

// Apply puts the fold on the rows: what each folds under (including cross-machine parent machine), why, and the rollup
// it carries, nothing on the others. A row is given a new hierarchy only where it changes.
func (f Fold) Apply(list []proto.Session) {
	for i := range list {
		id := list[i].SessionID
		list[i].SetFoldWithMachine(f.underMachine[id], f.under[id], f.as[id], f.side[id], f.children[id])
	}
}

// SamePlacement reports whether the two folds place every session and its cards the same way.
func SamePlacement(a, b Fold) bool {
	return maps.Equal(a.under, b.under) && maps.Equal(a.underMachine, b.underMachine) &&
		maps.Equal(a.as, b.as) && maps.Equal(a.side, b.side)
}

// SameRows compares the fold placements and the resulting child rollups.
func SameRows(a, b Fold) bool {
	if !SamePlacement(a, b) || len(a.children) != len(b.children) {
		return false
	}
	for k, va := range a.children {
		vb, ok := b.children[k]
		if !ok || (va == nil) != (vb == nil) || (va != nil && *va != *vb) {
			return false
		}
	}
	return true
}

// CrossParentMachines returns the other machines named as parents by rows in the list.
func CrossParentMachines(machine string, list []proto.Session) map[string]bool {
	var out map[string]bool
	for i := range list {
		if pm := list[i].ParentMachineID(); pm != "" && pm != machine {
			if out == nil {
				out = map[string]bool{}
			}
			out[pm] = true
		}
	}
	return out
}

// Placement reports where a session folds, with empty strings when it has no placement.
func (f Fold) Placement(id string) (machine, under, as, side string) {
	return f.underMachine[id], f.under[id], f.as[id], f.side[id]
}
