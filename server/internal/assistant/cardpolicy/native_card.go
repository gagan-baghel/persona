package cardpolicy

import "github.com/nwverse/persona/server/internal/proto"

// CodexDispatchAncestor finds the nearest recorded dispatch above session in a single node's inventory.
// Native Codex metadata supplies the mapped public parent ID, including when the parent's live writer is a runtime
// wrapper. Workspace paths, raw thread IDs, and manager-added subagent links cannot establish that parent edge.
func CodexDispatchAncestor(session, reportedParent string, depth int, lookup func(string) (proto.Session, bool), dispatched func(string) bool) string {
	seen := map[string]bool{session: true}
	for range depth {
		row, ok := lookup(session)
		parent := reportedParent
		reportedParent = "" // A live request may attest only its own edge.
		if ok {
			if row.SessionID != session || row.IsDeleted() || row.SourceKind == "identity_conflict" || row.ParentMachineID() != "" {
				return ""
			}
			if (row.SourceKind == "codex_app_server" || row.SourceKind == "codex_history") &&
				row.Agent == "codex" && row.IsSubagent && row.ParentThreadID != "" && row.ParentSessionID != "" {
				parent = row.ParentSessionID // Use the inventory's runtime-wrapper mapping when known.
			}
		}
		if parent == "" || seen[parent] {
			return ""
		}
		if dispatched(parent) {
			return parent
		}
		seen[parent], session = true, parent
	}
	return ""
}
