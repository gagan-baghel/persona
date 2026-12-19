package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/sessionlist"
)

const (
	featureSessionsList       = "sessions_list"
	featureSessionsLookup     = "sessions_lookup"
	featureSessionsPaneSource = "sessions_pane_source"
	// featureSessionsManager: GET /api/v1/sessions takes ?manager=<id> (sessionsManager). An older hub ignores the
	// key and answers with every manager's sessions, so an app sends it only to a hub that says this.
	featureSessionsManager = "sessions_manager"
	// featureSessionsPageCounts: a paged GET /api/v1/sessions takes with_counts=1 and answers with the page plus the
	// counts ?counts=1 would give for the same filters (sessionlist.PageWithCounts), one read where a refresh took two (#4858).
	featureSessionsPageCounts = "sessions_page_counts"
	// featureAgentsPageCounts: the same for a paged GET /api/v1/agents/sessions, the personal Agents the extension
	// manager serves (extmgr/agents.go, #6496).
	featureAgentsPageCounts = "agents_page_counts"
	// featureAgentsProviderOR: a paged GET /api/v1/agents/sessions takes provider repeatedly (1 to 64 values) for an
	// exact, case-sensitive OR set. Order and duplicates do not change matching, counts or cursor binding. An older hub
	// rejects repetition on a paged request, so clients send it only when this feature is advertised (#994).
	featureAgentsProviderOR = "agents_provider_or"
	// featureSessionsListChanges: an app that lists it in the WebSocket URL's ?features= gets, on a sessions_list hint
	// that follows a change of the index, the revision before the change (`since`) and the ids changed after it
	// (`changed`), so an open chat does not read its row again for another session's change (sessionListHint, #6685).
	featureSessionsListChanges = "sessions_list_changes"
	// featureSessionsHierarchy: a paged GET /api/v1/sessions takes roots=1 (the child sessions folded under a listed
	// parent left out of the rows and counts, the parents counted by their folded state) and parent_session_id=<sid>
	// with machine_id (the children folded under that session), docs/protocol/protocol.md "Session hierarchy" (#5120).
	// An older hub reads neither key, so an app sends them only to a hub that says this.
	featureSessionsHierarchy = "sessions_hierarchy"
	// featureSessionsCrossMachineHierarchy: a paged GET /api/v1/sessions takes parent_machine_id with parent_session_id
	// (and machine_id with parent_session_id) to return both same-machine and cross-machine children folded under that
	// parent, carries folded_under_machine_id / parent_machine_id / a2a_task_id / subagent_origin on rows and
	// folded_under_machine_id on interactions, and excludes orphan is_subagent rows under roots=1.
	featureSessionsCrossMachineHierarchy = "sessions_cross_machine_hierarchy"
	// featureSessionsSideFold: the rows carry the side-session fold (folded_as "side", folded_side, the children's
	// sides rollup; docs/protocol/protocol.md "Session hierarchy", #7944), and a client folds side sessions into their
	// parent's chat. The fold is the managers' (assistant/fleet_fold.go): the hub lists the feature only while every
	// manager that carries Agents names it (sessionsManagerFeatures).
	featureSessionsSideFold = assistantwire.CapabilitySessionsSideFold
	// featureSessionsSpaceOrder: a paged GET /api/v1/sessions takes with_space_order=1 and answers with the page plus
	// the Agents list's spaces in order (space_order, sessions_space_order.go; docs/protocol/agent-states.md "Space
	// order"). The order is the managers' (assistant/spaceorder): the hub lists the feature only while every manager
	// that carries Agents names it (sessionsManagerFeatures).
	featureSessionsSpaceOrder = assistantwire.CapabilitySessionsSpaceOrder
	// featureSessionsCatalog: a paged GET /api/v1/sessions takes catalog=1 (the projects and spaces of the filtered
	// list, a repository's directories on every computer as one project: sessions_catalog.go), and
	// place=["<machine>","<project>"] and space=["<machine>","<group>"], both repeatable (the sessions at those
	// directories, in those spaces), docs/protocol/protocol.md "Projects and spaces". An older hub reads none of the
	// keys, so an app sends them only to a hub that says this.
	featureSessionsCatalog = "sessions_catalog"
	// featureSessionsAgentsOnly scopes pages, counts and deltas to the Agents sidebar view.
	featureSessionsAgentsOnly = "sessions_agents_only"
	// featureSessionsTodo: a paged GET /api/v1/sessions takes todo=<id> (the sessions on that open to-do) and
	// todo=none (on none), and its counts have a todo map (by to-do id, "" for none), docs/protocol/protocol.md
	// "Sessions by to-do" (#6662). An older hub ignores the key and lists every session, so an app sends it only to a
	// hub that says this.
	featureSessionsTodo = "sessions_todo"
	// featureSessionsQuickFilters: a paged GET /api/v1/sessions takes waiting=0|1 (working rows that only wait in the
	// background, or the others) and exclude_pane_source=<origin> (all but that origin's rows): the web sidebar's quick
	// filters on the paged list, docs/protocol/protocol.md "Quick filters" (#6662). An older hub ignores both keys.
	featureSessionsQuickFilters = "sessions_quick_filters"
	// featureSessionsJustFinished: a paged GET /api/v1/sessions takes just_finished=0|1 (seen rows whose done turn
	// nobody had looked at while it is new, or the others), and its counts have just_finished, docs/protocol/protocol.md
	// "Just finished rows" (#9751). An older hub ignores the key and lists every seen row, so an app sends it only to a
	// hub that says this.
	featureSessionsJustFinished = "sessions_just_finished"
	// featureSessionsAgentIntroduced: a paged GET /api/v1/sessions takes agent_introduced=0|1 and counts
	// agent_introduced_unread (#19545). An older hub ignores the key.
	featureSessionsAgentIntroduced = "sessions_agent_introduced"
	// Independent list filter and count, without changing agent_introduced (#34961).
	featureSessionsBackgroundUnread = "sessions_background_unread"
)

// sessionsManagerFeatures are the list features the managers make, each while every manager that carries Agents (the
// default one, each connected one and each computer's owner) is connected and names it, as agent_session_archives is
// (one look at the managers for both): a hub-wide feature cannot promise them for part of the fleet. Until then mixed
// versions keep side sessions as rows (sessions_side_fold) and clients order spaces themselves (sessions_space_order).
func (h *Hub) sessionsManagerFeatures() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ids := h.archiveManagers(ctx)
	if len(ids) == 0 {
		return nil
	}
	side, order := true, true
	for _, id := range ids {
		side = side && h.archiveManagerHas(id, assistantwire.CapabilitySessionsSideFold) == http.StatusOK
		order = order && h.archiveManagerHas(id, assistantwire.CapabilitySessionsSpaceOrder) == http.StatusOK
	}
	switch {
	case side && order:
		return []string{featureSessionsSideFold, featureSessionsSpaceOrder}
	case side:
		return []string{featureSessionsSideFold}
	case order:
		return []string{featureSessionsSpaceOrder}
	}
	return nil
}

// runtimeList is a transport cache of the manager's already-decorated rows. It
// does not derive agent state or store business data. sessionsMu orders updates
// with legacy list pushes, while the index serves readers independently.
type runtimeList struct {
	once     sync.Once
	index    sessionlist.Index
	machines map[string]bool // guarded by sessionsMu
	// unaligned: machines whose last pass had a row not encoded under an id of its own (indexSessionsLocked); guarded
	// by sessionsMu.
	unaligned map[string]bool
	// crossFolded: parentMachine -> set of childMachines carrying rows with FoldedUnderMachineID == parentMachine, so
	// parent machine updates or removals re-evaluate cross-machine children's roots; guarded by sessionsMu.
	crossFolded     map[string]map[string]bool
	reindexingCross bool
}

func (h *Hub) sessionListIndex() *sessionlist.Index {
	h.listCache.once.Do(func() {
		h.sessionsMu.Lock()
		defer h.sessionsMu.Unlock()
		h.listCache.machines = map[string]bool{}
		for _, m := range h.machinesNow() {
			h.indexKeptLocked(m)
		}
	})
	return &h.listCache.index
}

// indexSessionsLocked consumes the same encoded whole rows used by the legacy
// push path. Bounded rows add the scalar origin; summaries encode once per update.
// A row whose encoded bytes the index already holds keeps its indexed payloads
// (indexedRow): usually one row of a list changed since the last update.
func (h *Hub) indexSessionsLocked(mid string, list []proto.Session, encoded []sentSession) {
	h.indexStampedLocked(mid, list, false, "", encoded)
}

// indexKeptLocked indexes m's kept list as the apps get it (shown, stamped with its manager) from the rows a push
// sends: those whose bytes, rev and manager are unchanged are the kept rows themselves (encodeKept), so neither a copy
// of the list nor an encoding of every row is made. sessionsMu is held; encodeKept then takes rowsMu, in the order
// snapshotSessions takes them.
func (h *Hub) indexKeptLocked(m *Machine) {
	kept := m.keptSessions()
	owner := h.machineOwner(m.cfg.ID)
	shown := h.shown(m.cfg.ID, kept)
	h.indexStampedLocked(m.cfg.ID, shown, true, owner, m.encodeKept(shown, owner, m.rawsFor(kept)))
}

// indexStampedLocked is indexSessionsLocked of list as stamped with manager when stamp (stamped), without the copy
// of the list: of what the index reads only a summary has the manager, and indexedRow puts it there.
func (h *Hub) indexStampedLocked(mid string, list []proto.Session, stamp bool, manager string, encoded []sentSession) {
	if h.listCache.machines == nil {
		return // no paginated reader yet; legacy users pay no indexing overhead
	}
	full := make(map[string]json.RawMessage, len(encoded))
	for _, row := range encoded {
		full[row.id] = row.raw
	}
	// A row's summary is read from the row and its full row from the bytes under its id: the same session only while
	// every row encoded under an id of its own. A duplicate id takes the last one's bytes and the first one's summary,
	// so after a pass that is not so, and in the pass after it, every row is computed again.
	aligned := len(encoded) == len(list) && len(full) == len(encoded)
	reuse := aligned && !h.listCache.unaligned[mid]
	if aligned {
		delete(h.listCache.unaligned, mid)
	} else {
		if h.listCache.unaligned == nil {
			h.listCache.unaligned = map[string]bool{}
		}
		h.listCache.unaligned[mid] = true
	}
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
	if reuse {
		items = h.listCache.index.Items(ids) // what each row was indexed as, to compare
	} else {
		items = make([]sessionlist.Item, len(ids))
	}
	var crossParents map[string]bool
	var parentsShown shownSessions // read once per parent machine for this pass (#15899)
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
				if !parentsShown.lists(h, rootMachine, root) {
					root, rootMachine = "", ""
				}
			}
		}
		var local proto.SessionChildren
		if localKids != nil {
			local = localKids[list[i].SessionID]
		}
		items[k] = sessionlist.IndexedRow(mid, ids[k], &list[i], stamp, manager, root, rootMachine, local, full[list[i].SessionID], items[k])
	}
	// The machine's manager goes with its batch (?manager=<id>, sessionsManager): the one a kept list is stamped with,
	// else the one its rows came stamped with (stamped: every row of a machine carries its manager).
	// Premise: all rows of one machine's list share one manager (a machine has one owner), so the first row names it.
	if !stamp && len(list) > 0 {
		manager = list[0].Manager
	}
	h.listCache.index.ReplaceOwned(mid, manager, items)
	h.listCache.machines[mid] = true
	if len(crossParents) > 0 || len(h.listCache.crossFolded) > 0 {
		h.updateCrossFoldedLocked(mid, crossParents)
		h.reindexCrossDependentsLocked(mid)
	}
}

// shownSessions answers, for one index pass, whether the hub lists a session of another machine as a shown session:
// each machine's shown session ids are read once, on first use, so the pass walks a parent machine's list once rather
// than once for every row folded under it (#15899). The zero value is ready. It lives for one pass and is never kept:
// a parent machine's update re-indexes the machines folded under it (reindexCrossDependentsLocked), whose passes read
// the parent's list again. Caller holds h.sessionsMu.
type shownSessions map[string]map[string]struct{}

// lists reports whether the hub lists (mid, sid) as a shown session (Hub.shown of mid's kept list).
func (p *shownSessions) lists(h *Hub, mid, sid string) bool {
	if mid == "" || sid == "" {
		return false
	}
	ids, read := (*p)[mid]
	if !read {
		if m := h.localMachine(mid); m != nil {
			shown := h.shown(mid, m.keptSessions())
			ids = make(map[string]struct{}, len(shown))
			for i := range shown {
				ids[shown[i].SessionID] = struct{}{}
			}
		}
		if *p == nil {
			*p = shownSessions{}
		}
		(*p)[mid] = ids // nil when the hub has no such machine: it lists none of its sessions
	}
	_, ok := ids[sid]
	return ok
}

// updateCrossFoldedLocked tracks which parent machines child machine mid references across machine boundaries.
// Caller holds h.sessionsMu.
func (h *Hub) updateCrossFoldedLocked(childMid string, parentMachines map[string]bool) {
	for pm, children := range h.listCache.crossFolded {
		if !parentMachines[pm] {
			delete(children, childMid)
			if len(children) == 0 {
				delete(h.listCache.crossFolded, pm)
			}
		}
	}
	if len(parentMachines) == 0 {
		return
	}
	if h.listCache.crossFolded == nil {
		h.listCache.crossFolded = map[string]map[string]bool{}
	}
	for pm := range parentMachines {
		if h.listCache.crossFolded[pm] == nil {
			h.listCache.crossFolded[pm] = map[string]bool{}
		}
		h.listCache.crossFolded[pm][childMid] = true
	}
}

// reindexCrossDependentsLocked refreshes machines whose rows fold under sessions on parentMid.
// Caller holds h.sessionsMu.
func (h *Hub) reindexCrossDependentsLocked(parentMid string) {
	if h.listCache.reindexingCross {
		return
	}
	dependents := h.listCache.crossFolded[parentMid]
	if len(dependents) == 0 {
		return
	}
	h.listCache.reindexingCross = true
	defer func() { h.listCache.reindexingCross = false }()
	var mids []string
	for childMid := range dependents {
		if childMid != parentMid && h.listCache.machines[childMid] {
			mids = append(mids, childMid)
		}
	}
	for _, childMid := range mids {
		if m := h.localMachine(childMid); m != nil {
			h.indexKeptLocked(m)
		}
	}
}

// sessionsManager is the manager GET /api/v1/sessions is asked for with ?manager=<id> (featureSessionsManager): only
// the sessions on that manager's computers are listed and counted. "" when the request has no such key: every
// manager's, as before. Only the query names it here, not the X-Persona-Manager header an app may send with every
// request: this list was never routed by it. False once it answered: the key given twice or empty (400
// invalid_query), a manager the roster does not have (404 no_manager), an extension's token naming another manager
// than its own (403 other_manager).
func (h *Hub) sessionsManager(w http.ResponseWriter, r *http.Request) (string, bool) {
	values, asked := r.URL.Query()[ManagerQuery]
	if !asked {
		return "", true
	}
	if len(values) != 1 || strings.TrimSpace(values[0]) == "" {
		sessionListErr(w, errors.New("manager must have exactly one nonempty value"))
		return "", false
	}
	named := strings.TrimSpace(values[0])
	if em := extensionManager(r); em != "" && named != em {
		writeErrCode(w, http.StatusForbidden, codeOtherManager, errOtherManager)
		return "", false
	}
	if !h.knownManager(r.Context(), named) {
		writeErrCode(w, http.StatusNotFound, "no_manager", fmt.Errorf("%w: %q", errUnknownManager, clip(named, 64)))
		return "", false
	}
	return named, true
}

func (h *Hub) pagedSessions(w http.ResponseWriter, r *http.Request, manager string) {
	opts, err := sessionlist.Parse(r.URL.Query())
	if err != nil {
		sessionListErr(w, err)
		return
	}
	withSpaceOrder, err := spaceOrderAsked(r.URL.Query()) // a page's only: counts, a catalog and a search leave it out
	if err != nil {
		sessionListErr(w, err)
		return
	}
	// Paged Agents clients use agents_only, a folded summary, or a complete
	// list with space order. Keep ordinary inventory and explicit background
	// queries canonical. Bind this choice to the cursor and the count cache.
	opts.ProjectUnread = !restrictedAgentData(r) && opts.Search == "" && opts.Under == "" &&
		opts.BackgroundUnread == "" && !r.URL.Query().Has("session_id") &&
		(opts.AgentsOnly || opts.Roots && opts.Summary || withSpaceOrder)
	opts.Manager = manager
	opts.NoPrivate = h.spacesHidden(r) // external Agent clients cannot see a space's conversations, but the user's own extension (#13246)
	if values, lookup := r.URL.Query()["session_id"]; lookup {
		if len(values) != 1 || values[0] == "" || opts.Machine == "" || opts.Since != "" || opts.Cursor != "" {
			sessionListErr(w, errors.New("exact session lookup requires one nonempty session_id and machine_id, without since or cursor"))
			return
		}
		opts.ID = sessionlist.ListID(opts.Machine, values[0])
		// Match the legacy machine-specific ownership check before initializing
		// the index; missing/foreign machines must not weaken token boundaries.
		if em := extensionManager(r); em != "" && h.machineOwner(opts.Machine) != em {
			writeErrCode(w, http.StatusForbidden, codeOtherManager, errOtherManager)
			return
		}
	}
	index := h.sessionListIndex()
	// Machine disappearance does not always carry a final sessions event.
	h.pruneSessionListMachines()
	// An extension's token: its manager's machines only (ownership.go), as if it had asked for those.
	own, limited := h.extensionMachines(r)
	if limited {
		if opts.Machine != "" && !slices.Contains(own, opts.Machine) {
			writeErrCode(w, http.StatusForbidden, codeOtherManager, errOtherManager)
			return
		}
		if opts.UnderMachine != "" && !slices.Contains(own, opts.UnderMachine) {
			writeErrCode(w, http.StatusForbidden, codeOtherManager, errOtherManager)
			return
		}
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
		limited = childMachine == ""
	}
	if opts.Search != "" {
		// Search authorizes before matching and freezing totals/evidence. Never
		// apply ownPage after pagination: foreign hits would already be counted.
		if em := extensionManager(r); em != "" {
			opts.Manager = em
			opts.AllowedMachines = append([]string{}, own...)
		}
		if opts.Cursor == "" {
			opts.SearchContext, err = h.runtimeSearchContext(r, opts)
			if err != nil {
				writeErr(w, http.StatusServiceUnavailable, err)
				return
			}
		}
		page, err := index.Query(opts)
		if err != nil {
			sessionListErr(w, err)
			return
		}
		// A successful empty search still identifies this contract to new clients.
		writeJSON(w, struct {
			sessionlist.Page
			Hits map[string]sessionlist.SearchHit `json:"search_hits"`
		}{page, page.SearchHits})
		return
	}
	if limited && opts.PaneSource != "" {
		// The legacy ownership projection recomputes totals outside the frozen view.
		// Require one authorized machine for this stricter origin contract.
		sessionListErr(w, errors.New("pane_source requires machine_id for a manager-scoped aggregate"))
		return
	}
	if catalogAsked(r) {
		catalog, err := h.sessionCatalogOf(r.Context(), index, opts, own, limited, !restrictedAgentData(r))
		if err != nil {
			sessionListErr(w, err)
			return
		}
		writeJSON(w, catalog)
		return
	}
	if counts := r.URL.Query().Get("counts"); counts == "1" || counts == "true" {
		counts, err := h.countsWithHeld(index, opts, own, limited)
		if err != nil {
			sessionListErr(w, err)
			return
		}
		writeJSON(w, counts)
		return
	}
	page, err := index.Query(opts)
	if err != nil {
		sessionListErr(w, err)
		return
	}
	if opts.ID != "" && opts.IncludeArchived && len(page.Sessions) == 0 {
		if row, ok := h.archivedExactRow(opts, r.URL.Query().Get("session_id")); ok {
			page.Sessions = []any{row}
			page.Total = 1
		}
	}
	if limited {
		if page, err = sessionlist.OwnPage(index, opts, own, page); err != nil {
			sessionListErr(w, err)
			return
		}
	}
	var counts *sessionlist.Counts
	if with := r.URL.Query().Get("with_counts"); with == "1" || with == "true" {
		o := opts
		o.Since, o.Cursor = "", "" // current membership, as the separate counts read asks for it
		c, err := h.countsWithHeld(index, o, own, limited)
		if err != nil {
			sessionListErr(w, err)
			return
		}
		counts = &c
	}
	switch {
	case withSpaceOrder:
		writeJSON(w, spaceOrderedPage{Page: page, Counts: counts, SpaceOrder: h.spaceOrder(opts, own, limited)})
	case counts != nil:
		writeJSON(w, sessionlist.PageWithCounts{Page: page, Counts: *counts})
	default:
		writeJSON(w, page)
	}
}

// extensionMachines are the machines of the manager whose extension's token r carries, and whether that limits what
// it is shown: not for any other credential, nor while every machine is that manager's (one manager: as before).
func (h *Hub) extensionMachines(r *http.Request) (own []string, limited bool) {
	em := extensionManager(r)
	if em == "" {
		return nil, false
	}
	for _, m := range h.machinesNow() {
		if h.machineOwner(m.cfg.ID) == em {
			own = append(own, m.cfg.ID)
		} else {
			limited = true
		}
	}
	return own, limited
}

// heldNeedsIDs are the list ids of the sessions whose pending cards are all held: held, only P1/P2 cards for push
// grading (no supervisor's among them counted either way); supervised, only cards their supervisor holds.
// When crossMachine is false (legacy client without cross_machine_hierarchy=1), cross-machine folded children stay
// listed on their own machine, so their cards are credited to their own row rather than a parent on another machine.
func (h *Hub) heldNeedsIDs(crossMachine bool) (held, supervised []string) {
	interactions := h.pendingInteractions()
	if len(interactions) == 0 {
		return nil, nil
	}
	type flags struct {
		hasP0      bool
		hasHeld    bool
		supervisor bool // a card its supervisor holds
		other      bool // any card that is not
	}
	byHome := map[[2]string]flags{}
	for _, ix := range interactions {
		if ix.MirrorOf != "" {
			continue
		}
		home := ix.FoldedUnder
		homeMachine := ix.FoldedUnderMachineID
		if home == "" || (!crossMachine && homeMachine != "" && homeMachine != ix.MachineID) {
			home = ix.SessionID
			homeMachine = ix.MachineID
		} else if homeMachine == "" {
			homeMachine = ix.MachineID
		}
		if home == "" {
			continue
		}
		k := [2]string{homeMachine, home}
		st := byHome[k]
		switch {
		case sessionlist.SupervisorHeldCard(ix):
			st.supervisor = true
		case ix.Delegating:
			st.other = true
		case ix.PushLevel == assistantwire.LevelP1 || ix.PushLevel == assistantwire.LevelP2:
			st.hasHeld, st.other = true, true
		default:
			st.hasP0, st.other = true, true
		}
		byHome[k] = st
	}
	for k, st := range byHome {
		switch {
		case st.supervisor && !st.other:
			supervised = append(supervised, sessionlist.ListID(k[0], k[1]))
		case st.hasHeld && !st.hasP0:
			held = append(held, sessionlist.ListID(k[0], k[1]))
		}
	}
	return held, supervised
}

func (h *Hub) countsWithHeld(index *sessionlist.Index, opts sessionlist.Options, own []string, limited bool) (sessionlist.Counts, error) {
	var (
		counts sessionlist.Counts
		err    error
	)
	if limited {
		counts, err = sessionlist.OwnCounts(index, opts, own)
	} else {
		counts, err = index.Counts(opts)
	}
	if err != nil {
		return sessionlist.Counts{}, err
	}
	held, supervised := h.heldNeedsIDs(opts.CrossMachineHierarchy)
	if counts.State[proto.StateNeedsYou] == 0 {
		return counts, nil
	}
	count := func(ids []string) (int, error) {
		if len(ids) == 0 {
			return 0, nil
		}
		if !limited {
			return index.CountMatchingState(opts, proto.StateNeedsYou, ids)
		}
		n := 0
		for _, mid := range own {
			o := opts
			if o.Under != "" && o.UnderMachine == "" && o.CrossMachineHierarchy {
				o.UnderMachine = o.Machine
			}
			o.Machine, o.Cursor = mid, ""
			c, err := index.CountMatchingState(o, proto.StateNeedsYou, ids)
			if err != nil {
				return 0, err
			}
			n += c
		}
		return n, nil
	}
	if counts.HeldNeeds, err = count(held); err != nil {
		return sessionlist.Counts{}, err
	}
	if counts.SupervisorHeld, err = count(supervised); err != nil {
		return sessionlist.Counts{}, err
	}
	return counts, nil
}

// pruneSessionListMachines scans only machine ids, never session rows. Called
// before machine broadcasts as well as requests, so removals wake list clients.
func (h *Hub) pruneSessionListMachines() bool {
	h.sessionsMu.Lock()
	defer h.sessionsMu.Unlock()
	if h.listCache.machines == nil {
		return false
	}
	present := map[string]bool{}
	for _, m := range h.machinesNow() {
		present[m.cfg.ID] = true
	}
	changed := false
	for mid := range h.listCache.machines {
		if !present[mid] {
			h.listCache.index.RemoveSource(mid)
			delete(h.listCache.machines, mid)
			delete(h.listCache.unaligned, mid)
			if len(h.listCache.crossFolded) > 0 {
				h.updateCrossFoldedLocked(mid, nil)
				h.reindexCrossDependentsLocked(mid)
				delete(h.listCache.crossFolded, mid)
			}
			changed = true
		}
	}
	return changed
}

// reindexSessions refreshes m's paged rows after a change that sends no legacy
// list (sessions.revs): the "revs" broadcast updates whole-list apps, but paged
// readers only ever see what the index holds.
func (h *Hub) reindexSessions(m *Machine) {
	h.sessionsMu.Lock()
	defer h.sessionsMu.Unlock()
	if !h.listCache.machines[m.cfg.ID] {
		return // no paginated reader yet, or the machine was pruned
	}
	before := h.listCache.index.Revision()
	h.indexKeptLocked(m)
	revision := h.listCache.index.Revision()
	if revision == before {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	var hint *listHint // worked out for the first app that lists, as broadcastSessions does: none may
	for c := range h.clients {
		if c.listMode {
			if hint == nil {
				x := h.sessionListHint(before, revision)
				hint = &x
			}
			hint.send(c)
		}
	}
}

// sessionListChangedMax bounds a hint's `changed`: past it the hint goes without, and an app reads as if it did not
// know which rows changed.
const sessionListChangedMax = 64

// listHint is one sessions_list hint, encoded once for every app it goes to: plain, and with `since` and `changed`
// (nil when the index's journal cannot say which ids changed, or there are too many).
type listHint struct{ plain, detailed []byte }

// sessionListHint is the hint for the index's change from revision before to revision: `changed` holds the ids changed
// after before up to revision, the ["<machine>","<session>"] tuples a page's `remove` holds. A change made by
// another pass in between is in it too, which only makes an app read once more.
func (h *Hub) sessionListHint(before, revision string) listHint {
	// Written by hand, keys in json.Marshal's order for a map: no encoder state to set up for each hint (#2809's
	// allocation ceilings, TestReindexOneRevAllocation).
	plain := appendJSONID(append(make([]byte, 0, 64), `{"revision":`...), revision)
	hint := listHint{plain: append(plain, `,"type":"sessions_list"}`...)}
	ids, ok := h.listCache.index.Changed(before, revision, sessionListChangedMax)
	if !ok {
		return hint
	}
	detailed := []byte(`{"changed":[`)
	for i, id := range ids {
		if !json.Valid([]byte(id)) {
			return hint
		}
		if i > 0 {
			detailed = append(detailed, ',')
		}
		detailed = append(detailed, id...)
	}
	detailed = appendJSONID(append(detailed, `],"revision":`...), revision)
	detailed = appendJSONID(append(detailed, `,"since":`...), before)
	hint.detailed = append(detailed, `,"type":"sessions_list"}`...)
	return hint
}

// send queues the hint for c: with since and changed when c asked for them in its URL and is not restricted from
// space conversations (which must not see a space conversation's id change either).
func (hint listHint) send(c *client) {
	if hint.detailed != nil && c.urlFeatures[featureSessionsListChanges] && c.role != roleExtension && c.role != roleReadOnly && c.role != roleScoped {
		c.queue(hint.detailed)
		return
	}
	c.queue(hint.plain)
}

func (h *Hub) broadcastSessionListNotice() {
	revision := h.listCache.index.Revision()
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if c.listMode {
			c.sendJSON(proto.NewSessionsListEvent(revision))
		}
	}
}

func sessionListErr(w http.ResponseWriter, err error) {
	code, status := "invalid_query", http.StatusBadRequest
	var typed *sessionlist.Error
	if errors.As(err, &typed) {
		code = typed.Code
		if code == "cursor_expired" || code == "revision_expired" {
			status = http.StatusConflict
		}
	}
	writeErrCode(w, status, code, i18n.Err("session-list."+code))
}

// A paginated subscriber gets no whole list, including on reconnect. The HTTP
// page/revision is authoritative; this event only wakes a delta/count request.
func (h *Hub) sessionListNotice(c *client) {
	c.sendJSON(proto.NewSessionsListEvent(h.sessionListIndex().Revision()))
}
