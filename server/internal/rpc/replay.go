package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
)

// Handing the events the other side never read over to the next process (hot handover, docs/protocol/protocol.md
// "Resuming"). A resume takes a lost connection back only within the process that held it: its token and the frames
// it read live in memory. When the asking side's process itself is replaced (the hub's manager in a slot switch), the
// answering side (the node) is connected anew, and what it wrote that the old process never read would be lost with
// the old connection. Instead the old process records where its reading stopped (ResumePoint) and hands it to the
// next one; the next one's connection tells the node, which takes the events it wrote after that point out of the old
// connection's writer (Unread, Events) and writes them again on the new one (NotifyUnread). Only events go again:
// calls and their answers belong to the process that made them, which is gone.

// ResumePoint is where this side's reading of a resumable connection stopped: the token the other side granted it and
// the last frame it read. ok false: the connection was never agreed resumable. Read it once the transport is gone, so
// nothing more is read after it. The token is a credential for this connection: never log it.
func (p *Peer) ResumePoint() (token string, read uint64, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	rs := p.resume
	if rs != nil && rs.finalPoint.Token != "" {
		return rs.finalPoint.Token, rs.finalPoint.Read, true
	}
	if rs == nil || !rs.on || rs.fr == nil || rs.token == "" {
		return "", 0, false
	}
	return rs.token, rs.fr.lastRead.Load(), true
}

// Unread is what this side wrote on a resumable connection that the other side may not have read, taken when the
// connection is about to be replaced (Peer.Unread): the frames kept for a resume and the lines whose writing had
// begun. Events says which events of it came after a ResumePoint of the other side's.
type Unread struct {
	token, prev     string
	keep            bool
	gap, acked, seq uint64
	frames          []keptFrame
	started         [][]byte // lines begun but not finished, filtered and without their newline, in queue order
}

// UnreadEvent is one event the other side never read: its name and its params, encoded as they were written.
type UnreadEvent struct {
	Event  string
	Params Marshaled
}

// Unread takes what this side wrote that the other side may not have read; ok false when the connection was never
// agreed resumable (nothing is kept). Take it before the peer closes: closing tells the lines still queued they were
// dropped and forgets them. Lines not begun are not in it: their writers are told they were not sent (NotSent) and
// own them.
func (p *Peer) Unread() (Unread, bool) {
	p.mu.Lock()
	rs, lw := p.resume, p.lw
	var u Unread
	if rs != nil && rs.on {
		u.token, u.prev = rs.token, rs.prev
	}
	p.mu.Unlock()
	if lw == nil || u.token == "" {
		return Unread{}, false
	}
	lw.mu.Lock()
	defer lw.mu.Unlock()
	u.keep, u.gap, u.acked, u.seq = lw.keep, lw.gapThrough, lw.ackedThrough, lw.seq
	u.frames = append([]keptFrame(nil), lw.kept...) // a kept frame's bytes never change once kept
	for i := range lw.lanes {
		for _, l := range lw.lanes[i].lines {
			if l.started {
				u.started = append(u.started, bytes.Clone(l.b))
			}
		}
	}
	return u, true
}

// Events is the events written after frame read, which the other side read last on the connection token names (its
// ResumePoint), in the order it would have read them. ok false: token is not this connection's, or frames written
// after read are no longer kept (a gap: more than resumeKeepMax unacknowledged, or for longer than resumeKeepAge), so
// what came after read cannot be told; the events are then lost, as without a handover. A line longer than a frame
// whose first frames the other side had read and acknowledged cannot be put back together and is left out.
func (u Unread) Events(token string, read uint64) ([]UnreadEvent, bool) {
	if !tokenIs(token, u.token) && !tokenIs(token, u.prev) {
		return nil, false
	}
	if !u.keep || read < max(u.gap, u.acked) || read > u.seq {
		return nil, false
	}
	type part struct {
		b     []byte
		whole bool // its first frame was kept
	}
	parts := map[uint32]*part{}
	var out []UnreadEvent
	for _, f := range u.frames {
		if len(f.b) < frameHeader {
			continue
		}
		h, err := parseHead(f.b)
		if err != nil || h.kind != frameData {
			continue
		}
		key := uint32(h.lane)<<16 | uint32(h.slot)
		pt := parts[key]
		if f.start || pt == nil {
			pt = &part{whole: f.start}
			parts[key] = pt
		}
		pt.b = append(pt.b, f.b[frameHeader:]...)
		if !h.fin {
			continue
		}
		delete(parts, key)
		if pt.whole && h.seq > read {
			if e, ok := unreadEvent(pt.b); ok {
				out = append(out, e)
			}
		}
	}
	for _, line := range u.started {
		if e, ok := unreadEvent(line); ok {
			out = append(out, e)
		}
	}
	return out, true
}

// unreadEvent is line as an event to write again; ok false for a call, an answer, or the protocol's own events.
func unreadEvent(line []byte) (UnreadEvent, bool) {
	var m struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Event  string          `json:"event"`
		Params json.RawMessage `json:"params"`
	}
	if json.Unmarshal(bytes.TrimSuffix(line, newline), &m) != nil {
		return UnreadEvent{}, false
	}
	if m.Event == "" || m.Method != "" || len(m.ID) > 0 || strings.HasPrefix(m.Event, "rpc.") {
		return UnreadEvent{}, false
	}
	return UnreadEvent{Event: m.Event, Params: Marshaled(bytes.Clone(m.Params))}, true
}

// NotifyUnread writes e again, as it was written on the old connection, on the lane its name takes here.
func (p *Peer) NotifyUnread(ctx context.Context, e UnreadEvent) error {
	_, err := p.writeMessage(ctx, message{Event: e.Event, Params: e.Params}, p.lanes.eventRoute(e.Event))
	return err
}
