package inboxtranslate

import "time"

// The translation component's test hooks: what only the root's integration tests take of the component's state,
// because those tests still run it through the whole Service. Each goes when the last root test that uses it moves
// into this package (docs/server/architecture.md "The assistant root package").

// ForgetCachedTranslations empties the translation cache, so the next translation is looked up or asked for again
// (inbox_translate_test.go: an opened mail's translation comes from its item, not from the cache). The name is the
// component's own: a hook production code could name by accident can never be deleted.
func (c *Component) ForgetCachedTranslations() {
	c.translations.mu.Lock()
	defer c.translations.mu.Unlock()
	c.translations.m = nil
}

// ReplyTranslationWaits are a reply's translation waits (inbox_translate_stream.go): the longest a poll is held, which
// the root's poll test shortens, and how long a client may go without a poll, which its cancel test shortens.
func ReplyTranslationWaits() (pollHold, clientIdle *time.Duration) {
	return &translatePollHold, &translateIdle
}
