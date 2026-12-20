package localext

import (
	"maps"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const (
	TTL        = 5 * time.Minute
	MaxEntries = 64
)

// Snapshots is guarded by the node's visibility lock together with outstanding requests.
type Snapshots struct{ entries map[Key]*entry }

func (c *Snapshots) Len() int { return len(c.entries) }
func (c *Snapshots) Prepare(id, digest string) {
	maps.DeleteFunc(c.entries, func(k Key, e *entry) bool { return k.ForAssistant(id) && e.reply.CatalogDigest != digest })
}
func (k Key) ForSession(id string) bool   { return k.session == id }
func (k Key) ForAssistant(id string) bool { return k.assistant && k.session == id }
func (k Key) CompactFor(id string) bool   { return k.sota && k.session == id }

type Key struct {
	session   string
	assistant bool
	guest     bool
	toolSet   string
	callerCwd string
	sota      bool
	sotaScene bool
	client    assistantwire.CapabilityBudgetClient
	budget    int
}

type entry struct {
	transport uint64
	epoch     uint64
	reply     assistantwire.MCPToolsReply
	lastUsed  time.Time
	expiresAt time.Time
}

func (c *Snapshots) Get(key Key, transport, epoch uint64, now time.Time) (assistantwire.MCPToolsReply, bool) {
	entry, ok := c.entries[key]
	if !ok {
		return assistantwire.MCPToolsReply{}, false
	}
	if entry.transport != transport || entry.epoch != epoch || !now.Before(entry.expiresAt) {
		delete(c.entries, key)
		return assistantwire.MCPToolsReply{}, false
	}
	entry.lastUsed = now
	return Clone(entry.reply), true
}

func (c *Snapshots) Put(key Key, transport, epoch uint64, res assistantwire.MCPToolsReply, now time.Time) {
	if c.entries == nil {
		c.entries = make(map[Key]*entry)
	}
	for k, e := range c.entries {
		if e.transport != transport || e.epoch != epoch || !now.Before(e.expiresAt) {
			delete(c.entries, k)
		}
	}
	if _, exists := c.entries[key]; !exists && len(c.entries) >= MaxEntries {
		var oldestKey Key
		var oldestTime time.Time
		first := true
		for k, e := range c.entries {
			if first || e.lastUsed.Before(oldestTime) {
				oldestKey, oldestTime, first = k, e.lastUsed, false
			}
		}
		if !first {
			delete(c.entries, oldestKey)
		}
	}
	c.entries[key] = &entry{
		transport: transport,
		epoch:     epoch,
		reply:     Clone(res),
		lastUsed:  now,
		expiresAt: now.Add(TTL),
	}
}

func (c *Snapshots) Evict(session string) {
	if session == "" || len(c.entries) == 0 {
		return
	}
	for k := range c.entries {
		if k.ForSession(session) {
			delete(c.entries, k)
		}
	}
}

func CacheKey(params assistantwire.MCPToolsQuery) (Key, bool) {
	session := params.SessionID.String()
	if session == "" || params.Revision != "" || params.CatalogOnly || params.VisibilityOnly || params.LeaderOnly || params.Guest {
		return Key{}, false
	}
	key := Key{
		session:   session,
		assistant: params.Assistant,
		guest:     params.Guest,
		toolSet:   params.ToolSet,
		callerCwd: params.CallerCwd,
		sota:      params.WithSOTASurface,
		sotaScene: params.WithSOTASurfaceScene,
	}
	if params.SOTAClient != nil {
		key.client, key.budget = params.SOTAClient.Client, params.SOTAClient.BudgetBytes
	}
	return key, true
}

func Cacheable(res assistantwire.MCPToolsReply) bool {
	if res.Error != "" || res.Revision == "" || res.Unchanged || len(res.Tools) == 0 {
		return false
	}
	if res.ToolVisibility != nil && res.ToolVisibility.Mode == assistantwire.ToolVisibilityFailClosed {
		return false
	}
	return true
}
