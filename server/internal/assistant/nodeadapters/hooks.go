package nodeadapters

import "time"

// ExpireInventory is for the root's tests (node_repo_adapters_test.go): it makes machine's cached inventory expired,
// as if its TTL had run out, so the next listing asks the computer again.
func (c *Cache) ExpireInventory(machine string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.byMachine[machine]
	entry.expires = time.Now().Add(-time.Second)
	c.byMachine[machine] = entry
}
