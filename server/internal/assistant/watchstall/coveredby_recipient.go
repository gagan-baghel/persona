package watchstall

// Recipient resolves the conversation that registered a cover from neutral root-derived facts:
// the source ledger's supervisor (unless it is the background supervisor), then the origin,
// then main. A leader Agent reference routes to it via an empty To (the root's leader routing).
// The root's role/direction lookups only distinguish a leader reference, which the root resolves
// before calling this; every other non-background supervisor is the recipient.
func Recipient(supervisor, origin, background, main string, leaderRef bool) string {
	if supervisor != "" && supervisor != background {
		if leaderRef {
			return ""
		}
		return supervisor
	}
	if origin != "" && origin != background {
		return origin
	}
	return main
}
