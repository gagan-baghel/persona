package rpc

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/netshape"
)

// The bounds of what a writer keeps for a resume hold what a node writes while the hub switches slots: a busy node
// can write a substantial burst of events in that time, so a connection lost for the switch stays resumable, and its
// unread events can be handed over, with room to spare.
// Lowering either bound below this breaks the handover; the test holds them.
func TestResumeKeepBoundsHoldAHubSwitch(t *testing.T) {
	if resumeKeepMax < 16<<20 {
		t.Fatalf("resumeKeepMax = %d, want at least 16 MiB", resumeKeepMax)
	}
	if resumeKeepAge < time.Minute {
		t.Fatalf("resumeKeepAge = %s, want at least a minute", resumeKeepAge)
	}
	lw := newLaneWriter(io.Discard, make(chan struct{}), func(error) {}, nil)
	lw.keep = true
	start := time.Now()
	frame := make([]byte, 7<<10)
	const frames = 100 // 700 KiB, written over 2.5 s and never acknowledged
	for seq := uint64(1); seq <= frames; seq++ {
		lw.seq = seq
		lw.keepLocked(seq, frame, start.Add(time.Duration(seq)*25*time.Millisecond))
	}
	if !lw.resumable() || !lw.canResume(0) || lw.keptBytes != frames*len(frame) {
		t.Fatalf("a hub switch's worth kept: resumable %t, %d bytes kept", lw.resumable(), lw.keptBytes)
	}
}

// keptLine is a kept data frame carrying payload.
func keptLine(seq uint64, lane Lane, slot uint16, start, fin bool, payload string) keptFrame {
	b := make([]byte, frameHeader+len(payload))
	putHead(b, frameHead{kind: frameData, lane: lane, fin: fin, slot: slot, size: len(payload), seq: seq})
	copy(b[frameHeader:], payload)
	return keptFrame{seq: seq, b: b, start: start}
}

func unreadNames(t *testing.T, evs []UnreadEvent) string {
	t.Helper()
	names := make([]string, 0, len(evs))
	for _, e := range evs {
		names = append(names, e.Event+string(e.Params))
	}
	return strings.Join(names, " ")
}

// Events puts the lines back together from their frames, lane by lane and slot by slot, and keeps the events finished
// after what the other side read: not calls or answers, not the protocol's own events, not a line it cannot put back
// together, then the lines begun but not finished.
func TestUnreadEventsPutsLinesBackTogether(t *testing.T) {
	u := Unread{token: "t", prev: "p", keep: true, acked: 2, seq: 9, frames: []keptFrame{
		keptLine(3, LaneEvents, 0, true, true, `{"event":"a","params":{"i":1}}`), // read already
		keptLine(4, LaneEvents, 1, true, false, `{"event":"long","params":{"s":"ab`),
		keptLine(5, LaneInteractive, 0, true, true, `{"id":"n1","result":{}}`),
		keptLine(6, LaneEvents, 1, false, true, `cd"}}`),
		keptLine(7, LaneEvents, 2, false, true, `"}}`), // its first frame not kept
		keptLine(8, LaneBulk, 0, true, true, `{"event":"rpc.cancel","params":{"id":"h1"}}`),
		keptLine(9, LaneEvents, 0, true, true, `{"event":"b","params":{"i":2}}`),
	}, started: [][]byte{[]byte(`{"event":"c","params":{"i":3}}`), []byte(`{"id":"n2","method":"x"}`)}}
	evs, ok := u.Events("t", 4)
	if want := `long{"s":"abcd"} b{"i":2} c{"i":3}`; !ok || unreadNames(t, evs) != want {
		t.Fatalf("events after 4 = %q, %t; want %q", unreadNames(t, evs), ok, want)
	}
	if evs, ok := u.Events("p", 4); !ok || len(evs) != 3 {
		t.Fatalf("the token before the last resume: %q, %t", unreadNames(t, evs), ok)
	}
	for _, tc := range []struct {
		name  string
		token string
		read  uint64
	}{
		{"another connection's token", "other", 4},
		{"no token", "", 4},
		{"before what the other side acknowledged", "t", 1},
		{"after the last frame written", "t", 10},
	} {
		if evs, ok := u.Events(tc.token, tc.read); ok {
			t.Errorf("%s: %q, want refused", tc.name, unreadNames(t, evs))
		}
	}
	u.gap = 5
	if _, ok := u.Events("t", 4); ok {
		t.Error("frames after the read not all kept: not refused")
	}
	if _, ok := (Unread{}).Events("", 0); ok {
		t.Error("nothing taken: not refused")
	}
}

// The asking side's process goes away with events on their way to it: the answering side takes them from the old
// connection (Unread) by where the asking side's reading stopped (ResumePoint), and writes them again on a new
// connection, each once and in order, a line longer than a frame whole.
func TestUnreadEventsHandOverWhatTheOtherSideNeverRead(t *testing.T) {
	type ev struct {
		I   int    `json:"i"`
		Pad string `json:"pad,omitempty"`
	}
	var mu sync.Mutex
	var got []int
	l := newResumeLink(t, netshape.Config{}, time.Hour, true, true, func(h, n *Peer) {
		h.OnEvent = func(_ string, params json.RawMessage) {
			var e ev
			_ = json.Unmarshal(params, &e)
			mu.Lock()
			defer mu.Unlock()
			got = append(got, e.I)
		}
	})
	for i := 1; i <= 5; i++ {
		if err := l.n.Notify("ev", ev{I: i}); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 5 })
	l.silence() // the asking side's process stops reading: what the node writes now goes nowhere
	long := strings.Repeat("x", 40<<10)
	for i := 6; i <= 10; i++ {
		e := ev{I: i}
		if i == 8 {
			e.Pad = long
		}
		if err := l.n.Notify("ev", e); err != nil {
			t.Fatal(err)
		}
	}
	token, read, ok := l.h.ResumePoint()
	if !ok || token == "" || read == 0 {
		t.Fatalf("resume point: ok %t, read %d", ok, read)
	}
	u, ok := l.n.Unread()
	if !ok {
		t.Fatal("the node's connection: nothing to take")
	}
	if _, ok := u.Events("another", read); ok {
		t.Fatal("another connection's token took the events")
	}
	evs, ok := u.Events(token, read)
	if !ok || len(evs) != 5 {
		t.Fatalf("unread: %d events, %t; want 5", len(evs), ok)
	}

	// The next process's connection.
	a, b := net.Pipe()
	h2, n2 := New("h2", a), New("n2", b)
	var replayed []ev
	h2.OnEvent = func(_ string, params json.RawMessage) {
		var e ev
		_ = json.Unmarshal(params, &e)
		mu.Lock()
		defer mu.Unlock()
		replayed = append(replayed, e)
	}
	go func() { _ = h2.Serve(context.Background(), a) }()
	go func() { _ = n2.Serve(context.Background(), b) }()
	t.Cleanup(func() { h2.Close(ErrClosed); n2.Close(ErrClosed); a.Close(); b.Close() })
	for _, e := range evs {
		if err := n2.NotifyUnread(context.Background(), e); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(replayed) == 5 })
	mu.Lock()
	defer mu.Unlock()
	for k, e := range replayed {
		if e.I != 6+k || (e.I == 8) != (e.Pad == long) {
			t.Fatalf("replayed %d: i %d, pad %d bytes", k, e.I, len(e.Pad))
		}
	}
	if len(got) != 5 {
		t.Fatalf("the old process read %d events after it stopped reading", len(got))
	}
}
