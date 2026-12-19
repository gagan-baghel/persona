package convattention

// The conversation attention's test hooks (#7891): what only the root's tests that run the scan through the whole
// Service's session lists read of the cache (conversation_attention_readloop_test.go,
// conversation_attention_scope_test.go). Each goes when the last test that uses it moves into the component. The
// names are the component's own: a hook production code could name by accident can never be deleted.

// VerdictEntry is a revision's cached verdict as CachedVerdict returns it.
type VerdictEntry = conversationAttentionEntry

// CachedVerdict is the verdict the cache holds for machine's session at revision rev, reading the store first if the
// cache has not been read; false when it holds none.
func (c *Component) CachedVerdict(machine, session string, rev int64) (VerdictEntry, bool) {
	return c.conversationAttentionCached(machine, session, rev)
}
