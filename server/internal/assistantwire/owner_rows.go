package assistantwire

// ListedTaskRow is the single membership rule for a projected row in
// GET /api/v1/tasks. It is the pure form of the root projection's `listed`
// predicate and adds the W2-S4 owner_rows opt-in for standalone concerns and
// expired ask questions (#34745, option A: the default page stays pure).
//
// hasChildren and hasTaskWork always keep a row (it owns children or real
// workspace work). Without the opt-in the remainder is exactly the historical
// rule: a personal item is listed only when the personal-todos module is absent
// (checklistLoaded false), and concerns/asks are never Core tasks. With the
// opt-in, standalone concerns and asks are additionally listed so a cross-domain
// reader can obtain the complete owner ledger from Core plus the personal domain.
func ListedTaskRow(hasChildren, hasTaskWork, checklistLoaded, concern, ask, ownerRows bool) bool {
	if hasChildren || hasTaskWork {
		return true
	}
	if ownerRows && (concern || ask) {
		return true
	}
	return !checklistLoaded && !concern && !ask
}
