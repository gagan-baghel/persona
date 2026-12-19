package extwire

// ScopeStyleRead lets an extension read tone cards (docs/extensions/extensions.md "Tone cards (style.*)"): the card that
// speaks at a place (style.resolve, also GET /api/v1/style/resolve), which the legacy full-hub grant also covers, and
// the cards and bindings of a revision (style.current), which only a grant of style.read by name opens. Read only.
const ScopeStyleRead = "style.read"

// ScopeStyleWrite lets an extension propose a change to tone cards and their bindings (style.propose) and follow its
// proposal (style.proposal). Nothing changes until the owner allows it on the phone; granted by name only.
const ScopeStyleWrite = "style.write"

func init() {
	addRouteScopes(map[string]string{"GET /api/v1/style/resolve": ScopeStyleRead})
}
