package resident

import "slices"

// askToolName is Claude Code's AskUserQuestion tool name. It is duplicated here
// from the node root package so the process-long ledger stays node-free; the
// wire value is a stable Claude Code identifier.
const askToolName = "AskUserQuestion"

// validPermReqID matches the plugin bridge's req_id format: 1..128 ASCII
// letters, digits, '_' or '-'.
func validPermReqID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// sortPermsByCreated orders matched receipts oldest first, matching the former
// registry completion ordering.
func sortPermsByCreated(perms []*Perm) {
	slices.SortFunc(perms, func(a, b *Perm) int { return a.createdAt.Compare(b.createdAt) })
}
