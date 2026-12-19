package knowledge

import (
	"sync"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
)

type kbNotice struct {
	event   string
	changed assistantwire.KBChanged
	source  string
}

type kbEventQueue struct {
	mu      sync.Mutex
	pending []kbNotice
	running bool
}

const kbEventLimit = 512

func (c *Component) kbChanged(change kb.Change) {
	c.kbQueueEvent(kbNotice{event: assistantwire.EventKBChanged,
		changed: assistantwire.KBChanged{Kind: change.Kind, ID: change.ID, What: change.What}})
}

func (c *Component) kbForgotten(source string) {
	c.kbQueueEvent(kbNotice{event: assistantwire.EventKBForgotten, source: source})
}

// kbQueueEvent keeps writes independent of a slow or disconnected bus. Identical pending invalidations coalesce;
// overload drops an older hint. These notifications are best effort, like the existing extension events.
func (c *Component) kbQueueEvent(n kbNotice) {
	if c.host.EventPublisher() == nil {
		return
	}
	q := &c.kb.events
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, old := range q.pending {
		if old == n {
			return
		}
	}
	if len(q.pending) >= kbEventLimit {
		q.pending = q.pending[1:]
	}
	q.pending = append(q.pending, n)
	if !q.running {
		q.running = true
		go c.kbSendEvents()
	}
}

func (c *Component) kbSendEvents() {
	publisher := c.host.EventPublisher()
	q := &c.kb.events
	for {
		q.mu.Lock()
		if len(q.pending) == 0 {
			q.running = false
			q.mu.Unlock()
			return
		}
		n := q.pending[0]
		q.pending = q.pending[1:]
		q.mu.Unlock()
		var params any = n.changed
		if n.event == assistantwire.EventKBForgotten {
			params = assistantwire.KBForgottenEvent{Source: n.source}
		}
		if publisher.KBEvent(n.event, params) != nil {
			c.host.Logf("kb: change notification could not be delivered")
		}
	}
}
