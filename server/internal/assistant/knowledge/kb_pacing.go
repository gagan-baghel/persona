package knowledge

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/kb"
)

// The rewrite pacing (kb/pacing.go; docs/assistant/knowledge.md "Rewrite pacing") is one settings document,
// assistant.kb_rewrite_pacing, which the owner or the assistant sets through persona_settings. The lanes ask for it at
// every scan; it is read from the settings table at most every pacingFresh, so a change applies within minutes. A
// document that is missing is the defaults; one that cannot be read keeps the pacing read last (the defaults before
// any), so a database hiccup never turns the waits off.

// pacingFresh is how long a read of the document is used; pacingRetry how soon a read that failed is tried again.
const (
	pacingFresh = 5 * time.Minute
	pacingRetry = time.Minute
)

// kbPacingState is the pacing's part of the component.
type kbPacingState struct {
	mu  sync.Mutex // one read of the database at a time
	cur atomic.Pointer[pacingCached]
}

type pacingCached struct {
	pace kb.Pacing
	next time.Time // when it is read again
}

// kbPacingNow is the pacing the lanes go by (kb.Engine.Pacing).
func (c *Component) kbPacingNow() kb.Pacing {
	k := &c.kb.pacing
	if cur := k.cur.Load(); cur != nil && time.Now().Before(cur.next) {
		return cur.pace
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	cur := k.cur.Load()
	if cur != nil && time.Now().Before(cur.next) {
		return cur.pace
	}
	pace := kb.DefaultPacing()
	if cur != nil {
		pace = cur.pace
	}
	pace, ok := c.kbPacingRead(pace)
	next := time.Now().Add(pacingFresh)
	if !ok {
		next = time.Now().Add(pacingRetry)
	}
	k.cur.Store(&pacingCached{pace: pace, next: next})
	return pace
}

// kbPacingRead reads the document: the defaults when there is none, last (and false) when it cannot be read or is not
// valid.
func (c *Component) kbPacingRead(last kb.Pacing) (kb.Pacing, bool) {
	st := c.host.Store()
	if st == nil {
		return last, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var raw json.RawMessage
	found, err := st.Setting(ctx, kb.PacingSettingKey, &raw)
	if err != nil {
		c.host.Logf("kb: the rewrite pacing does not read, the last one stays: %v", err)
		return last, false
	}
	if !found {
		return kb.DefaultPacing(), true
	}
	pace, err := kb.ParsePacing(raw)
	if err != nil {
		c.host.Logf("kb: the rewrite pacing is not valid, the last one stays: %v", err)
		return last, false
	}
	return pace, true
}
