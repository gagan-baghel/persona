package hub

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestSessionRowEndClearsLiveText(t *testing.T) {
	for _, mode := range []string{"full", "delta", "list"} {
		for _, status := range []string{"done", "idle"} {
			t.Run(mode+"/"+status, func(t *testing.T) {
				h := newTestHub(t)
				m := newMachine(h, MachineConfig{ID: "box"})
				h.byID[m.cfg.ID] = m
				key := [2]string{"box", "chat"}
				clients := map[string]*client{}
				for name, sub := range map[string][2]string{
					"follower": key, "second": key,
					"other session": {"box", "other"}, "other machine": {"elsewhere", "chat"}, "list only": {},
				} {
					c := &client{out: make(chan []byte, 32), subs: map[[2]string]bool{sub: true}, role: roleFull}
					if mode == "delta" {
						c.delta, c.have = true, map[string]map[string][]byte{}
					}
					c.listMode = mode == "list"
					addTestClient(h, c)
					clients[name] = c
				}
				if mode == "list" {
					h.listCache.machines = map[string]bool{}
				}
				rows := []proto.Session{{SessionID: "chat", Status: "working"}, {SessionID: "other", Status: "working"}}
				h.broadcastSessions(m, rows)
				for _, c := range clients {
					for len(c.out) > 0 {
						<-c.out
					}
				}
				m.onEvent("session.delta", json.RawMessage(`{"session_id":"chat","text":"unfinished reply"}`))
				h.rememberLiveText("box", "other", "another reply")
				for name, c := range clients {
					want := 0
					if name == "follower" || name == "second" {
						want = 1
					}
					if len(c.out) != want {
						t.Fatalf("%s: normal delta count = %d, want %d", name, len(c.out), want)
					}
					if want == 1 {
						var d deltaPush
						if err := json.Unmarshal(<-c.out, &d); err != nil || d.Text != "unfinished reply" {
							t.Fatalf("normal delta = %+v, %v", d, err)
						}
					}
				}
				rows[0].Status = status
				h.broadcastSessions(m, rows)
				for name, c := range clients {
					var types []string
					clears := 0
					for len(c.out) > 0 {
						var d deltaPush
						if err := json.Unmarshal(<-c.out, &d); err != nil {
							t.Fatal(err)
						}
						types = append(types, d.Type)
						if d.Type == "delta" {
							clears++
							if d.MachineID != "box" || d.SessionID != "chat" || d.Text != "" {
								t.Fatalf("unexpected clear: %+v", d)
							}
						}
					}
					want := 0
					if name == "follower" || name == "second" {
						want = 1
						if len(types) != 2 || types[0] == "delta" || types[1] != "delta" {
							t.Errorf("%s: row must precede clear, got %v", name, types)
						}
					}
					if clears != want {
						t.Errorf("%s: clears = %d, want %d", name, clears, want)
					}
				}
				if h.deltas[key] != "" || h.deltas[[2]string{"box", "other"}] != "another reply" {
					t.Errorf("retained deltas = %v", h.deltas)
				}
				h.sendLiveText(clients["follower"], "box", "chat")
				if len(clients["follower"].out) != 0 {
					t.Fatal("replayed stale text after the row ended")
				}
				var wg sync.WaitGroup
				for range 8 {
					wg.Go(func() { h.broadcastSessions(m, rows) })
				}
				wg.Wait()
				for name, c := range clients {
					if len(c.out) != 0 {
						t.Errorf("%s: repeated row sent %d messages", name, len(c.out))
					}
				}
				m.onEvent("session.delta", json.RawMessage(`{"session_id":"chat","text":"next reply"}`))
				if len(clients["follower"].out) != 1 || h.deltas[key] != "next reply" {
					t.Fatal("normal delta after the clear did not start fresh")
				}
			})
		}
	}
}

func TestSessionRowClearNeedsWorkingToFinished(t *testing.T) {
	for _, from := range []string{"", "idle", "done", "blocked", "working"} {
		for _, to := range []string{"working", "blocked", "idle", "done", "error"} {
			t.Run(fmt.Sprintf("%s-to-%s", from, to), func(t *testing.T) {
				h := newTestHub(t)
				m := newMachine(h, MachineConfig{ID: "box"})
				key := [2]string{"box", "chat"}
				c := &client{out: make(chan []byte, 16), subs: map[[2]string]bool{key: true}, role: roleFull}
				addTestClient(h, c)
				if from != "" {
					h.broadcastSessions(m, []proto.Session{{SessionID: "chat", Status: from}})
				}
				h.broadcastSessions(m, []proto.Session{{SessionID: "chat", Status: to}})
				clears := 0
				for len(c.out) > 0 {
					var d deltaPush
					if err := json.Unmarshal(<-c.out, &d); err != nil {
						t.Fatal(err)
					}
					if d.Type == "delta" {
						clears++
					}
				}
				want := 0
				if from == "working" && (to == "done" || to == "idle") {
					want = 1
				}
				if clears != want {
					t.Errorf("clears = %d, want %d", clears, want)
				}
			})
		}
	}
}

func TestSessionRowEndWinsDelayedDelta(t *testing.T) {
	h := newTestHub(t)
	m := newMachine(h, MachineConfig{ID: "box"})
	key := [2]string{"box", "chat"}
	c := &client{out: make(chan []byte, 8), subs: map[[2]string]bool{key: true}, role: roleFull}
	addTestClient(h, c)
	h.broadcastSessions(m, []proto.Session{{SessionID: "chat", Status: "working"}})
	<-c.out
	h.rememberLiveText("box", "chat", "unfinished reply")
	g := h.lockSubscribers(key)
	h.mu.Unlock()
	id := make(chan string, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		id <- goroutineID()
		h.toSubscribers("box", "chat", deltaPush{Type: "delta", MachineID: "box", SessionID: "chat", Text: "unfinished reply"})
	}()
	publisher := <-id
	waitFor(t, "publisher on session order", func() bool { return goroutineWaitsOnLockIn(publisher, "lockSubscribers") })
	h.broadcastSessions(m, []proto.Session{{SessionID: "chat", Status: "done"}})
	g.order.Unlock()
	receiveWithin(t, done, time.Second, "publication")
	requireEqual(t, len(c.out), 2, "row and clearing delta only")
	<-c.out
	var got deltaPush
	requireNoError(t, json.Unmarshal(<-c.out, &got))
	requireEqual(t, got.Type, "delta", "clear type")
	requireEqual(t, got.Text, "", "clear text")
}
