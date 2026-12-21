package nativearchive

import "context"

// The native archive's test hooks (#7891): what only the root's tests take of the component, because those tests
// still run it through the whole Service (the fleet rig's node, the archive routes, a restart, the read receipts).
// Each goes when the last root test that uses it moves into this package (docs/server/architecture.md "The assistant
// root package"). The component's own code and tests keep its unexported names; a hook production code could name by
// accident can never be deleted.

// RecordsSettingKey is the setting the records are kept in, which a root test writes an old record under.
func (c *Component) RecordsSettingKey() string { return agentNativeArchivesKey }

// LoadBook reads the book's records from the store once, as the first archive does, which the root's archive tests do
// after a restart (their loadNativeArchives).
func (c *Component) LoadBook(ctx context.Context) error { return c.load(ctx) }

// LoadOnePendingArchive makes the book read with key's record alone in it: a pending archive of machine's session,
// the first wish, never tried.
func (c *Component) LoadOnePendingArchive(key, machine, session string) {
	c.book.mu.Lock()
	c.book.loaded = true
	c.book.records = map[string]agentNativeArchive{key: {MachineID: machine, SessionID: session, Archived: true, State: Pending, wish: 1}}
	c.book.mu.Unlock()
}

// TryOnce is one call of key's worker for its wish; true when another wish came in meanwhile.
func (c *Component) TryOnce(ctx context.Context, key string) bool {
	return c.nativeArchiveOnce(ctx, key)
}
