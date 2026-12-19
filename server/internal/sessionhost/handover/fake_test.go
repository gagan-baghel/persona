package handover_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/sessionhost"
	"github.com/nwverse/persona/server/internal/sessionhost/handover"
)

// fakeSession is one session a fakeHost holds: its facts and what its child received.
type fakeSession struct {
	hosted   sessionhost.Hosted
	alive    bool
	exited   bool
	attached bool
	received []uint64 // the input sequences the child got, in order
}

// fakeHost holds sessions in memory the way a real host does: they outlive every client, Detach only lets go, and
// the host writes each input sequence to a child at most once.
type fakeHost struct {
	kind  sessionhost.Kind
	impl  sessionhost.HostImpl
	inseq *handover.InSeqTracker

	mu         sync.Mutex
	order      []sessionhost.ConvID
	sessions   map[sessionhost.ConvID]*fakeSession
	nextPID    int
	attachFail map[sessionhost.ConvID]int
	detachFail map[sessionhost.ConvID]error
	detaches   int
}

func newFakeHost(kind sessionhost.Kind, impl sessionhost.HostImpl, firstPID int) *fakeHost {
	return &fakeHost{
		kind: kind, impl: impl, inseq: handover.NewInSeqTracker(),
		sessions: map[sessionhost.ConvID]*fakeSession{}, nextPID: firstPID,
		attachFail: map[sessionhost.ConvID]int{}, detachFail: map[sessionhost.ConvID]error{},
	}
}

func (h *fakeHost) Kind() sessionhost.Kind { return h.kind }

func (h *fakeHost) add(conv sessionhost.ConvID, runtime string, companion bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextPID += 2
	h.order = append(h.order, conv)
	h.sessions[conv] = &fakeSession{alive: true, attached: true, hosted: sessionhost.Hosted{
		Conv: conv, Runtime: runtime, HostImpl: h.impl,
		HostPID: h.nextPID, HostStart: fmt.Sprintf("start-%d", h.nextPID),
		ChildPID: h.nextPID + 1, ChildStart: fmt.Sprintf("start-%d", h.nextPID+1),
		OutSeq: uint64(len(conv)), Phase: sessionhost.PhaseRunning, Companion: companion,
	}}
}

func (h *fakeHost) Launch(_ context.Context, spec sessionhost.LaunchSpec) (sessionhost.Ref, error) {
	h.add(spec.Conv, spec.Runtime, false)
	return sessionhost.Ref{Conv: spec.Conv, Impl: h.impl}, nil
}

func (h *fakeHost) List(context.Context) ([]sessionhost.Hosted, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []sessionhost.Hosted
	for _, conv := range h.order {
		s := h.sessions[conv]
		if s == nil || (!s.alive && !s.exited) {
			continue // a host that lost a session cannot list it
		}
		hosted := s.hosted
		if s.exited {
			hosted.Phase = sessionhost.PhaseFinished
		}
		out = append(out, hosted)
	}
	return out, nil
}

func (h *fakeHost) Attach(_ context.Context, ref sessionhost.Ref, cursor sessionhost.Cursor) (sessionhost.Stream, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[ref.Conv]
	if s == nil || !s.alive {
		return nil, fmt.Errorf("no running session %s", ref.Conv)
	}
	if h.attachFail[ref.Conv] > 0 {
		h.attachFail[ref.Conv]--
		return nil, errors.New("attach refused")
	}
	if cursor.OutSeq > s.hosted.OutSeq {
		return nil, fmt.Errorf("cursor %d is past the output %d", cursor.OutSeq, s.hosted.OutSeq)
	}
	s.attached = true
	return &fakeStream{host: h, conv: ref.Conv, out: cursor.OutSeq}, nil
}

func (h *fakeHost) Detach(ref sessionhost.Ref) (sessionhost.Cursor, error) {
	written := h.inseq.Written(ref.Conv)
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.detachFail[ref.Conv]; err != nil {
		return sessionhost.Cursor{}, err
	}
	s := h.sessions[ref.Conv]
	if s == nil {
		return sessionhost.Cursor{}, fmt.Errorf("no session %s", ref.Conv)
	}
	h.detaches++
	s.attached = false
	return sessionhost.Cursor{OutSeq: s.hosted.OutSeq, InSeq: written}, nil
}

func (h *fakeHost) Probe(_ context.Context, ref sessionhost.Ref) (sessionhost.Health, error) {
	written := h.inseq.Written(ref.Conv)
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[ref.Conv]
	if s == nil {
		return sessionhost.Health{}, fmt.Errorf("no session %s", ref.Conv)
	}
	return sessionhost.Health{
		Alive: s.alive, Exited: s.exited, ChildPID: s.hosted.ChildPID, ChildStart: s.hosted.ChildStart,
		OutSeq: s.hosted.OutSeq, InSeq: written,
	}, nil
}

func (h *fakeHost) Release(_ context.Context, ref sessionhost.Ref, _ string) error {
	h.mu.Lock()
	if h.sessions[ref.Conv] == nil {
		h.mu.Unlock()
		return fmt.Errorf("no session %s", ref.Conv)
	}
	delete(h.sessions, ref.Conv)
	h.order = slices.DeleteFunc(h.order, func(c sessionhost.ConvID) bool { return c == ref.Conv })
	h.mu.Unlock()
	h.inseq.Forget(ref.Conv) // outside h.mu: a write holds the tracker, then h.mu
	return nil
}

// exit ends a session's child with exit evidence.
func (h *fakeHost) exit(conv sessionhost.ConvID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sessions[conv].alive, h.sessions[conv].exited = false, true
}

// vanish loses a session without exit evidence.
func (h *fakeHost) vanish(conv sessionhost.ConvID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sessions[conv].alive = false
}

// replace puts another process under the same session.
func (h *fakeHost) replace(conv sessionhost.ConvID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sessions[conv].hosted.ChildPID += 1000
}

func (h *fakeHost) failAttach(conv sessionhost.ConvID, times int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.attachFail[conv] = times
}

func (h *fakeHost) failDetach(conv sessionhost.ConvID, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.detachFail[conv] = err
}

func (h *fakeHost) received(conv sessionhost.ConvID) []uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.sessions[conv].received)
}

func (h *fakeHost) detachCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.detaches
}

// fakeStream is a client's view of a fakeHost session.
type fakeStream struct {
	host *fakeHost
	conv sessionhost.ConvID
	out  uint64
}

func (s *fakeStream) Next(context.Context) (sessionhost.Frame, error) {
	s.host.mu.Lock()
	defer s.host.mu.Unlock()
	sess := s.host.sessions[s.conv]
	if sess == nil {
		return sessionhost.Frame{}, errors.New("released")
	}
	if s.out >= sess.hosted.OutSeq {
		return sessionhost.Frame{Seq: s.out, Ended: sess.exited}, nil
	}
	s.out++
	return sessionhost.Frame{Seq: s.out, Data: []byte("out")}, nil
}

func (s *fakeStream) Write(_ context.Context, in sessionhost.Input) error {
	_, err := s.host.inseq.Deliver(s.conv, in, func(in sessionhost.Input) error {
		s.host.mu.Lock()
		defer s.host.mu.Unlock()
		sess := s.host.sessions[s.conv]
		if sess == nil || !sess.alive {
			return errors.New("child is gone")
		}
		sess.received = append(sess.received, in.Seq)
		return nil
	})
	return err
}

func (s *fakeStream) Close() error { return nil }

// fakeSpawner records what it was asked and runs the test's hooks.
type fakeSpawner struct {
	mu        sync.Mutex
	spawned   []sessionhost.Snapshot
	rollbacks []sessionhost.Report
	snaps     []sessionhost.Snapshot
	spawn     func(ctx context.Context, snap sessionhost.Snapshot) error
	rollback  func(ctx context.Context, snap sessionhost.Snapshot) error
}

func (f *fakeSpawner) Spawn(ctx context.Context, snap sessionhost.Snapshot) error {
	f.mu.Lock()
	f.spawned = append(f.spawned, snap)
	hook := f.spawn
	f.mu.Unlock()
	if hook != nil {
		return hook(ctx, snap)
	}
	return nil
}

func (f *fakeSpawner) Rollback(ctx context.Context, snap sessionhost.Snapshot, report sessionhost.Report) error {
	f.mu.Lock()
	f.rollbacks = append(f.rollbacks, report)
	f.snaps = append(f.snaps, snap)
	hook := f.rollback
	f.mu.Unlock()
	if hook != nil {
		return hook(ctx, snap)
	}
	return nil
}

func (f *fakeSpawner) counts() (spawned, rolledBack int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.spawned), len(f.rollbacks)
}

// fakeLocker counts freezes and thaws and runs the test's freeze hook.
type fakeLocker struct {
	mu      sync.Mutex
	freezes int
	thaws   int
	freeze  func(ctx context.Context) error
}

func (l *fakeLocker) Freeze(ctx context.Context) error {
	l.mu.Lock()
	l.freezes++
	hook := l.freeze
	l.mu.Unlock()
	if hook != nil {
		return hook(ctx)
	}
	return nil
}

func (l *fakeLocker) Thaw() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.thaws++
}

func (l *fakeLocker) counts() (freezes, thaws int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.freezes, l.thaws
}

// rig is a node with a stdio host (two sessions and an agy companion) and a pty host (one terminal Agent).
type rig struct {
	dir     string
	store   handover.Store
	stdio   *fakeHost
	pty     *fakeHost
	spawner *fakeSpawner
	locker  *fakeLocker
	c       *handover.Coordinator
}

var clock = time.Date(2026, 12, 4, 8, 0, 0, 123456789, time.UTC)

func newRig(t *testing.T, opts ...handover.Option) *rig {
	t.Helper()
	r := &rig{
		dir:     t.TempDir(),
		stdio:   newFakeHost(sessionhost.KindStdio, sessionhost.ImplNodeRunner, 100),
		pty:     newFakeHost(sessionhost.KindPTY, sessionhost.ImplHerdr, 500),
		spawner: &fakeSpawner{},
		locker:  &fakeLocker{},
	}
	r.store = handover.NewStore(r.dir)
	r.stdio.add("conv-a", "claude", false)
	r.stdio.add("conv-b", "codex", false)
	r.stdio.add("agy-companion", "agy", true)
	r.pty.add("conv-t", "terminal:claude", false)
	all := append([]handover.Option{
		handover.WithClock(func() time.Time { return clock }),
		handover.WithInstance("node-old"),
	}, opts...)
	c, err := handover.New(r.store, []sessionhost.Host{r.stdio, r.pty}, r.spawner, r.locker, all...)
	if err != nil {
		t.Fatal(err)
	}
	r.c = c
	return r
}

// convs is the conversations of the attached sessions, sorted.
func convs(attached []sessionhost.Attached) []sessionhost.ConvID {
	var out []sessionhost.ConvID
	for _, a := range attached {
		out = append(out, a.Entry.Conv)
	}
	slices.Sort(out)
	return out
}

var everyone = []sessionhost.ConvID{"agy-companion", "conv-a", "conv-b", "conv-t"}

func committed(t *testing.T, st handover.Store) uint64 {
	t.Helper()
	gen, err := st.Committed()
	if err != nil {
		t.Fatal(err)
	}
	return gen
}
