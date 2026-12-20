package sessioncache

import "github.com/nwverse/persona/server/internal/assistantwire"

// Sessions list feature flags advertised by the hub. The string literals are the wire contract clients key on; they
// live with the session-list projection they describe.
const (
	FeatureSessionsList       = "sessions_list"
	FeatureSessionsLookup     = "sessions_lookup"
	FeatureSessionsPaneSource = "sessions_pane_source"
	// FeatureSessionsManager: GET /api/v1/sessions takes ?manager=<id> (sessionsManager). An older hub ignores the
	// key and answers with every manager's sessions, so an app sends it only to a hub that says this.
	FeatureSessionsManager = "sessions_manager"
	// FeatureSessionsPageCounts: a paged GET /api/v1/sessions takes with_counts=1 and answers with the page plus the
	// counts ?counts=1 would give for the same filters (sessionlist.PageWithCounts), one read where a refresh took two (#4858).
	FeatureSessionsPageCounts = "sessions_page_counts"
	// FeatureAgentsPageCounts: the same for a paged GET /api/v1/agents/sessions, the personal Agents the extension
	// manager serves (extmgr/agents.go, #6496).
	FeatureAgentsPageCounts = "agents_page_counts"
	// FeatureAgentsProviderOR: a paged GET /api/v1/agents/sessions takes provider repeatedly (1 to 64 values) for an
	// exact, case-sensitive OR set. Order and duplicates do not change matching, counts or cursor binding. An older hub
	// rejects repetition on a paged request, so clients send it only when this feature is advertised (#994).
	FeatureAgentsProviderOR = "agents_provider_or"
	// FeatureSessionsListChanges: an app that lists it in the WebSocket URL's ?features= gets, on a sessions_list hint
	// that follows a change of the index, the revision before the change (`since`) and the ids changed after it
	// (`changed`), so an open chat does not read its row again for another session's change (sessionListHint, #6685).
	FeatureSessionsListChanges = "sessions_list_changes"
	// FeatureSessionsHierarchy: a paged GET /api/v1/sessions takes roots=1 (the child sessions folded under a listed
	// parent left out of the rows and counts, the parents counted by their folded state) and parent_session_id=<sid>
	// with machine_id (the children folded under that session), docs/protocol/protocol.md "Session hierarchy" (#5120).
	// An older hub reads neither key, so an app sends them only to a hub that says this.
	FeatureSessionsHierarchy = "sessions_hierarchy"
	// FeatureSessionsCrossMachineHierarchy: a paged GET /api/v1/sessions takes parent_machine_id with parent_session_id
	// (and machine_id with parent_session_id) to return both same-machine and cross-machine children folded under that
	// parent, carries folded_under_machine_id / parent_machine_id / a2a_task_id / subagent_origin on rows and
	// folded_under_machine_id on interactions, and excludes orphan is_subagent rows under roots=1.
	FeatureSessionsCrossMachineHierarchy = "sessions_cross_machine_hierarchy"
	// FeatureSessionsSideFold: the rows carry the side-session fold (folded_as "side", folded_side, the children's
	// sides rollup; docs/protocol/protocol.md "Session hierarchy", #7944), and a client folds side sessions into their
	// parent's chat. The fold is the managers' (assistant/fleet_fold.go): the hub lists the feature only while every
	// manager that carries Agents names it (sessionsManagerFeatures).
	FeatureSessionsSideFold = assistantwire.CapabilitySessionsSideFold
	// FeatureSessionsSpaceOrder: a paged GET /api/v1/sessions takes with_space_order=1 and answers with the page plus
	// the Agents list's spaces in order (space_order, sessions_space_order.go; docs/protocol/agent-states.md "Space
	// order"). The order is the managers' (assistant/spaceorder): the hub lists the feature only while every manager
	// that carries Agents names it (sessionsManagerFeatures).
	FeatureSessionsSpaceOrder = assistantwire.CapabilitySessionsSpaceOrder
	// FeatureSessionsCatalog: a paged GET /api/v1/sessions takes catalog=1 (the projects and spaces of the filtered
	// list, a repository's directories on every computer as one project: sessions_catalog.go), and
	// place=["<machine>","<project>"] and space=["<machine>","<group>"], both repeatable (the sessions at those
	// directories, in those spaces), docs/protocol/protocol.md "Projects and spaces". An older hub reads none of the
	// keys, so an app sends them only to a hub that says this.
	FeatureSessionsCatalog = "sessions_catalog"
	// FeatureSessionsAgentsOnly scopes pages, counts and deltas to the Agents sidebar view.
	FeatureSessionsAgentsOnly = "sessions_agents_only"
	// FeatureSessionsTodo: a paged GET /api/v1/sessions takes todo=<id> (the sessions on that open to-do) and
	// todo=none (on none), and its counts have a todo map (by to-do id, "" for none), docs/protocol/protocol.md
	// "Sessions by to-do" (#6662). An older hub ignores the key and lists every session, so an app sends it only to a
	// hub that says this.
	FeatureSessionsTodo = "sessions_todo"
	// FeatureSessionsQuickFilters: a paged GET /api/v1/sessions takes waiting=0|1 (working rows that only wait in the
	// background, or the others) and exclude_pane_source=<origin> (all but that origin's rows): the web sidebar's quick
	// filters on the paged list, docs/protocol/protocol.md "Quick filters" (#6662). An older hub ignores both keys.
	FeatureSessionsQuickFilters = "sessions_quick_filters"
	// FeatureSessionsJustFinished: a paged GET /api/v1/sessions takes just_finished=0|1 (seen rows whose done turn
	// nobody had looked at while it is new, or the others), and its counts have just_finished, docs/protocol/protocol.md
	// "Just finished rows" (#9751). An older hub ignores the key and lists every seen row, so an app sends it only to a
	// hub that says this.
	FeatureSessionsJustFinished = "sessions_just_finished"
	// FeatureSessionsAgentIntroduced: a paged GET /api/v1/sessions takes agent_introduced=0|1 and counts
	// agent_introduced_unread (#19545). An older hub ignores the key.
	FeatureSessionsAgentIntroduced = "sessions_agent_introduced"
	// FeatureSessionsBackgroundUnread is an independent list filter and count, without changing agent_introduced (#34961).
	FeatureSessionsBackgroundUnread = "sessions_background_unread"
)

// ManagerFeatures combines the two manager-reported capability bits into the advertised list-feature set. The hub
// polls every manager carrying Agents; a mixed fleet advertises only the capabilities every manager names.
func ManagerFeatures(side, order bool) []string {
	switch {
	case side && order:
		return []string{FeatureSessionsSideFold, FeatureSessionsSpaceOrder}
	case side:
		return []string{FeatureSessionsSideFold}
	case order:
		return []string{FeatureSessionsSpaceOrder}
	}
	return nil
}
