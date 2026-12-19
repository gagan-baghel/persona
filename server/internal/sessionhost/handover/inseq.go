package handover

import (
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/nwverse/persona/server/internal/sessionhost"
)

// ErrInSeq: an input whose sequence is zero or skips one; inputs of a session are numbered from 1 without gaps.
var ErrInSeq = errors.New("handover: input sequence out of order")

// InSeqTracker keeps, per session, the last input sequence written to the child, so that inputs queued during a
// freeze and replayed after a handover or a rollback reach the child exactly once. A host keeps one and reports its
// watermark as Cursor.InSeq; a node restores it from there after attaching and numbers new inputs above it.
//
// Deliver and Replay hold the tracker while they write, so one session's inputs are written one at a time and in
// order. The zero InSeqTracker is not ready; NewInSeqTracker makes one.
type InSeqTracker struct {
	mu       sync.Mutex
	written  map[sessionhost.ConvID]uint64 // the last sequence written to the child
	assigned map[sessionhost.ConvID]uint64 // the last sequence Assign handed out
}

// NewInSeqTracker is an empty tracker.
func NewInSeqTracker() *InSeqTracker {
	return &InSeqTracker{written: map[sessionhost.ConvID]uint64{}, assigned: map[sessionhost.ConvID]uint64{}}
}

// Restore raises conv's watermark to written, the InSeq its host reported; it never lowers it.
func (t *InSeqTracker) Restore(conv sessionhost.ConvID, written uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if written > t.written[conv] {
		t.written[conv] = written
	}
}

// Written is conv's watermark: the last input sequence written to its child.
func (t *InSeqTracker) Written(conv sessionhost.ConvID) uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.written[conv]
}

// Assign numbers conv's next input: one above every sequence assigned or written so far.
func (t *InSeqTracker) Assign(conv sessionhost.ConvID) uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	next := max(t.assigned[conv], t.written[conv]) + 1
	t.assigned[conv] = next
	return next
}

// Forget drops conv, once its session is released.
func (t *InSeqTracker) Forget(conv sessionhost.ConvID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.written, conv)
	delete(t.assigned, conv)
}

// Deliver writes in to conv's child through write, unless the child already had it: an input at or below the
// watermark is dropped and Deliver reports false. The watermark moves only once write succeeded, so a failed write
// can be retried. An input that skips a sequence is refused with ErrInSeq.
func (t *InSeqTracker) Deliver(conv sessionhost.ConvID, in sessionhost.Input, write func(sessionhost.Input) error) (bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.deliver(conv, in, write)
}

// Replay delivers queued to conv's child in sequence order, skipping what the child already had, and stops at the
// first failure. It returns how many inputs it wrote.
func (t *InSeqTracker) Replay(conv sessionhost.ConvID, queued []sessionhost.Input, write func(sessionhost.Input) error) (int, error) {
	ordered := slices.Clone(queued)
	slices.SortStableFunc(ordered, func(a, b sessionhost.Input) int {
		switch {
		case a.Seq < b.Seq:
			return -1
		case a.Seq > b.Seq:
			return 1
		}
		return 0
	})
	t.mu.Lock()
	defer t.mu.Unlock()
	wrote := 0
	for _, in := range ordered {
		ok, err := t.deliver(conv, in, write)
		if err != nil {
			return wrote, err
		}
		if ok {
			wrote++
		}
	}
	return wrote, nil
}

func (t *InSeqTracker) deliver(conv sessionhost.ConvID, in sessionhost.Input, write func(sessionhost.Input) error) (bool, error) {
	last := t.written[conv]
	switch {
	case in.Seq == 0:
		return false, fmt.Errorf("%w: %s input has sequence 0", ErrInSeq, conv)
	case in.Seq <= last:
		return false, nil
	case in.Seq != last+1:
		return false, fmt.Errorf("%w: %s input %d after %d", ErrInSeq, conv, in.Seq, last)
	}
	if err := write(in); err != nil {
		return false, err
	}
	t.written[conv] = in.Seq
	if in.Seq > t.assigned[conv] {
		t.assigned[conv] = in.Seq
	}
	return true, nil
}
