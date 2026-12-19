package node

import (
	"context"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Events a replaced connection's manager never read (hot handover; rpc/replay.go, devices/replay.go). When a manager
// stops for a restart or a slot switch, the next one connects anew and the resident node's new connection replaces the
// old one (attach.go). The events this node wrote on the old one that the old manager never read are taken from its
// writer first (unreadCarry), and written again on the new one when its manager asks with the point the old one read
// to (nodeproto.NodeInfoQuery.Replay): before node.info's answer, so they come before what the new connection writes
// after the handshake. Taken once, and kept only as long as the old connection would have been for a resume.

// unreadKeep: how long a replaced connection's unread events wait for the next manager to ask for them.
var unreadKeep = nodeproto.ResumeKeepSeconds * time.Second

// unreadCarry is a replaced connection's unread events, for the next connection's manager.
type unreadCarry struct {
	mu sync.Mutex
	u  *rpc.Unread
}

// newUnreadCarry keeps u until unreadKeep elapses (the frames can be up to rpc's resume bound) then drops it.
func newUnreadCarry(u *rpc.Unread) *unreadCarry {
	c := &unreadCarry{u: u}
	time.AfterFunc(unreadKeep, c.drop)
	return c
}

// unreadOf takes what a's connection wrote that its manager may not have read, before it is let go (end); nil when
// it has no peer, or no resumable connection.
func (a *attached) unreadOf() *unreadCarry {
	a.mu.Lock()
	p := a.peer
	a.mu.Unlock()
	if p == nil {
		return nil
	}
	u, ok := p.Unread()
	if !ok {
		return nil
	}
	return newUnreadCarry(&u)
}

// take is the events written after the frame read on the connection token names, once; ok false when there is none,
// it was taken, it is too old, or the point is not that connection's.
func (c *unreadCarry) take(token string, read uint64) ([]rpc.UnreadEvent, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	u := c.u
	c.u = nil
	c.mu.Unlock()
	if u == nil {
		return nil, false
	}
	return u.Events(token, read)
}

func (c *unreadCarry) drop() {
	c.mu.Lock()
	c.u = nil
	c.mu.Unlock()
}

// writeUnread writes again the events the last manager never read, when it handed over where it read to (p) and this
// node has them. The token is never logged.
func (n *Node) writeUnread(ctx context.Context, p *nodeproto.ReplayPoint) {
	if p == nil {
		return
	}
	events, ok := n.unread.take(p.Token, p.Read)
	if !ok {
		n.logger.Printf("handover: the last manager's unread events are not here (no such connection, or too old)")
		return
	}
	for i, e := range events {
		if err := n.peer.NotifyUnread(ctx, e); err != nil {
			n.logger.Printf("handover: wrote %d of %d unread events again: %v", i, len(events), err)
			return
		}
	}
	if len(events) > 0 {
		n.logger.Printf("handover: wrote %d events the last manager never read again", len(events))
	}
}
