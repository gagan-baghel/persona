package exttools

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
)

// Changes is the process-local MCP tool-list revision cursor. Rebuilding it after
// a manager restart invalidates old watches. A caller takes the cursor before
// listing tools so a concurrent change cannot be missed. The root assistant
// Service holds one as Service.mcpChanges and rotates it on every tool-list
// change (membership, visibility, language, profile and the extension
// manager's MCPToolsChanged callback).
type Changes struct {
	mu      sync.Mutex
	cursor  string
	changed chan struct{}
}

// Snapshot returns the current revision cursor and a channel closed when the
// next change rotates the cursor. The first call lazily mints the initial
// cursor and watch channel.
func (c *Changes) Snapshot() (string, <-chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.changed == nil {
		c.cursor, c.changed = randomHex(16), make(chan struct{})
	}
	return c.cursor, c.changed
}

// MatchesRevision checks a discovery revision that may append a scenario-
// specific suffix to the base cursor.
func (c *Changes) MatchesRevision(revision string) bool {
	base, _ := c.Snapshot()
	return revision == base || strings.HasPrefix(revision, base+":")
}

// Notify closes the current watch channel and rotates to a fresh cursor, waking
// every discovery watcher to re-list.
func (c *Changes) Notify() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.changed != nil {
		close(c.changed)
	}
	c.cursor, c.changed = randomHex(16), make(chan struct{})
}

// randomHex returns n random bytes encoded as lowercase hex (2n characters).
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
