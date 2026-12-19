package nodekit

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// SentList tracks what the manager holds of this node's session list: the params of the last
// sessions.changed written, or the state produced by sessions.patch events written since.
// Lists with identical wire bytes are not written again. Whatever may leave the manager holding
// something else (a sessions.list answer, an engine switch, another peer, a failed write, or a
// sessions.resync) invalidates the cached base so the next list goes whole; sessions.revs keeps
// the patch base but forces the next list to go out even if its bytes match last.
// Incomplete lists never establish or consume a patch base so returning to a complete list always
// goes whole.
type SentList struct {
	mu   sync.Mutex // held while encoding and writing so wire order matches last
	peer *rpc.Peer  // connection last was written to
	last []byte     // nil when the manager's copy is unknown
	at   uint64     // epoch when last was written
	// revs: a sessions.revs went since last, so the manager's copy has revs last does not have.
	// The next list goes even with last's bytes; last stays the patch base because a patch carries
	// the rows whose revs moved.
	revs bool
	// scratch holds the next encoded list for comparison with last; a sent list swaps scratch and
	// last so identical lists are encoded and dropped without allocating.
	scratch []byte

	// Patch base against last: slices of last by session id, ids in order, and patch count since
	// the last full send. rows is nil when patching is disabled or a list had an empty/duplicate id.
	rows    map[string][]byte
	order   []string
	patches int
	// Reusable per-send scratch buffers for row offsets, indexed rows, order, and encoded patch.
	offs      []int
	next      map[string][]byte
	nextOrder []string
	patch     []byte

	// epoch advances after any out-of-band write applied by the manager (sessions.list answer,
	// engine switch); pending counts in-flight sessions.list answers, blocking dedupe while non-zero.
	epoch   atomic.Uint64
	pending atomic.Int32
}

// Send writes list as sessions.changed unless the manager already holds these exact bytes,
// or as sessions.patch when the manager supports patches and both sides share a complete base.
func (s *SentList) Send(peer *rpc.Peer, list []proto.Session, incomplete, allowPatch, checkGen bool, outsideGen *atomic.Uint64, gen uint64) {
	if peer == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if checkGen && outsideGen != nil && outsideGen.Load() != gen {
		return
	}
	b, offs, err := AppendSessionsRowsWithCompleteness(s.scratch[:0], s.offs[:0], list, incomplete)
	if err != nil {
		s.unknown()
		return
	}
	s.scratch, s.offs = b, offs // kept for the next list unless this one goes and becomes last
	// Read pending before epoch, never the reverse: the skip is decided as of the pending read.
	// An answer that starts after it lists sessions later than list was built, and one that ends
	// between the two reads advances the epoch read below. Reading epoch first could miss an answer
	// that starts and finishes in between, wrongly skipping list behind it on the wire.
	idle := s.pending.Load() == 0
	epoch := s.epoch.Load()
	held := s.last != nil && s.peer == peer && s.at == epoch && idle
	if held && !s.revs && bytes.Equal(s.last, b) {
		return
	}
	// Incomplete lists never establish or consume a patch base, so the transition back to a complete list always goes whole.
	// While a source stays persistently unavailable, incremental patching remains paused until a complete list succeeds.
	indexed := !incomplete && allowPatch && s.index(list, b, offs)
	if held && indexed && s.rows != nil {
		if p := s.encodePatch(len(b)); p != nil {
			if err := peer.Notify(nodeproto.EventSessionsPatch, rpc.Marshaled(p)); err != nil {
				s.unknown()
				return
			}
			s.patches++
			s.wrote(peer, epoch, b, true)
			return
		}
	}
	if err := peer.Notify("sessions.changed", rpc.Marshaled(b)); err != nil {
		s.unknown()
		return
	}
	s.patches = 0
	s.wrote(peer, epoch, b, indexed)
}

// SendRevs writes revs as sessions.revs and marks the manager's copy diverged from last.
func (s *SentList) SendRevs(peer *rpc.Peer, revs map[string]int64) {
	if peer == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revs = true
	_ = peer.Notify("sessions.revs", map[string]any{"revs": revs})
}

// Forget advances the epoch so the next list goes out even if its bytes match last.
func (s *SentList) Forget() { s.epoch.Add(1) }

// Reset clears the cached last list and patch base so the next list goes whole.
func (s *SentList) Reset() {
	s.mu.Lock()
	s.unknown()
	s.mu.Unlock()
}

// Answering marks a sessions.list answer in flight until ctx ends (after the reply is written on
// the wire or the request/connection cancels). It advances epoch before decrementing pending so
// concurrent comparisons never skip a list behind the answer; a ctx that never ends disables skips.
func (s *SentList) Answering(ctx context.Context) {
	s.pending.Add(1)
	context.AfterFunc(ctx, func() {
		s.epoch.Add(1) // before the count drops: a list compared after it sees the new epoch
		s.pending.Add(-1)
	})
}

// PendingCounter exposes the in-flight sessions.list answer counter for tests.
func (s *SentList) PendingCounter() *atomic.Int32 { return &s.pending }

// wrote installs b as last (swapping the old last into scratch) and swaps the patch index maps
// when indexed is true. Notify has already copied b onto the wire.
func (s *SentList) wrote(peer *rpc.Peer, epoch uint64, b []byte, indexed bool) {
	s.peer, s.at, s.revs = peer, epoch, false
	s.last, s.scratch = b, s.last[:0]
	if cap(s.scratch) > 1<<20 { // avoid retaining two oversized buffers
		s.scratch = nil
	}
	if !indexed {
		s.rows = nil
		return
	}
	// Old rows slice into the buffer that just became scratch and are overwritten on the next index.
	s.rows, s.next = s.next, s.rows
	s.order, s.nextOrder = s.nextOrder, s.order
}

func (s *SentList) unknown() {
	s.last, s.rows = nil, nil
}

func (s *SentList) index(list []proto.Session, b []byte, offs []int) bool {
	if offs == nil || len(offs) != 2*len(list) {
		return false
	}
	if s.next == nil {
		s.next = make(map[string][]byte, len(list))
	}
	clear(s.next)
	s.nextOrder = s.nextOrder[:0]
	for i := range list {
		id := list[i].SessionID
		if _, twice := s.next[id]; twice || id == "" {
			return false
		}
		s.next[id] = b[offs[2*i]:offs[2*i+1]]
		s.nextOrder = append(s.nextOrder, id)
	}
	return true
}

func (s *SentList) encodePatch(size int) []byte {
	p := append(s.patch[:0], `{"base":`...)
	p = strconv.AppendInt(p, int64(s.patches), 10)
	p = append(p, `,"rows":{`...)
	changed := 0
	for _, id := range s.nextOrder {
		row := s.next[id]
		if old, ok := s.rows[id]; ok && bytes.Equal(old, row) {
			continue
		}
		if changed > 0 {
			p = append(p, ',')
		}
		changed++
		p = append(AppendJSONString(p, id), ':')
		p = append(p, row...)
		if 2*len(p) >= size {
			s.patch = p
			return nil
		}
	}
	p = append(p, '}')
	reordered := !slices.Equal(s.order, s.nextOrder)
	if reordered {
		p = append(p, `,"order":[`...)
		for i, id := range s.nextOrder {
			if i > 0 {
				p = append(p, ',')
			}
			p = AppendJSONString(p, id)
		}
		p = append(p, ']')
	}
	p = append(p, '}')
	s.patch = p
	if changed == 0 && !reordered || 2*len(p) >= size {
		return nil
	}
	return p
}

// AppendJSONString appends s as a JSON string, falling back to json.Marshal when escaping is needed.
func AppendJSONString(b []byte, s string) []byte {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c >= 0x7f || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			q, _ := json.Marshal(s)
			return append(b, q...)
		}
	}
	b = append(b, '"')
	b = append(b, s...)
	return append(b, '"')
}

// AppendSessionsParams appends json.Marshal-compatible bytes for {"sessions": list}.
func AppendSessionsParams(b []byte, list []proto.Session) ([]byte, error) {
	b, _, err := AppendSessionsRows(b, nil, list)
	return b, err
}

// AppendSessionsRows appends {"sessions": list} and row byte offsets (two ints per row) to offs.
func AppendSessionsRows(b []byte, offs []int, list []proto.Session) ([]byte, []int, error) {
	return AppendSessionsRowsWithCompleteness(b, offs, list, false)
}

// AppendSessionsRowsWithCompleteness appends {"sessions": list} (plus "incomplete":true when incomplete)
// and returns row offsets when the encoded list is eligible for incremental patching.
func AppendSessionsRowsWithCompleteness(b []byte, offs []int, list []proto.Session, incomplete bool) ([]byte, []int, error) {
	if list == nil {
		if incomplete {
			return append(b, `{"sessions":null,"incomplete":true}`...), nil, nil
		}
		return append(b, `{"sessions":null}`...), nil, nil
	}
	b = append(b, `{"sessions":[`...)
	if offs == nil {
		offs = make([]int, 0, 2*len(list))
	}
	for i := range list {
		if i > 0 {
			b = append(b, ',')
		}
		start := len(b)
		var ok bool
		if b, ok = proto.AppendSession(b, &list[i]); !ok {
			payload := map[string]any{"sessions": list}
			if incomplete {
				payload["incomplete"] = true
			}
			whole, err := json.Marshal(payload)
			return whole, nil, err
		}
		offs = append(offs, start, len(b))
	}
	if incomplete {
		return append(b, `],"incomplete":true}`...), nil, nil
	}
	return append(b, "]}"...), offs, nil
}
