package screenlink

import (
	"sync"
	"testing"
)

func directTransportOf(t *testing.T, s *Session) *transport {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	for tr := range s.ts {
		if !tr.relay && !tr.dead && tr.tls != nil {
			return tr
		}
	}
	t.Fatal("expected an active direct TLS transport")
	return nil
}

func flowCount(d *Direct) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.flows)
}

func TestOpenFlowDoesNotLeakAfterEndOrLose(t *testing.T) {
	t.Run("after_session_end_with_peer_session_alive", func(t *testing.T) {
		r := newDirectRig(t)
		local1, _ := screenSharing(t)
		s1, relay1 := r.reg.Open("pair1", local1)
		t.Cleanup(s1.End)
		p1 := newPhone(t, true)
		p1.carry(relay1)
		paths1 := readPaths(t, p1.next(TypePaths))

		// Second session keeps Direct's UDP sockets open after s1 ends.
		local2, _ := screenSharing(t)
		s2, relay2 := r.reg.Open("pair2", local2)
		t.Cleanup(s2.End)
		p2 := newPhone(t, true)
		p2.carry(relay2)
		readPaths(t, p2.next(TypePaths))

		dc, err := dialDirect(t, paths1, []string{ALPN})
		if err != nil {
			t.Fatal(err)
		}
		c := p1.carry(dc)
		c.send(TypeAttach, attachBody(paths1.Token))
		p1.next(TypeAttached)
		parent := directTransportOf(t, s1)

		s1.End()
		if ready := r.d.openFlow(s1, parent); ready.Flow != "" || ready.Port != 0 || ready.Unavailable == "" {
			t.Fatalf("openFlow after session end returned %+v, want unavailable", ready)
		}
		if got := flowCount(r.d); got != 0 {
			t.Fatalf("leaked %d flow(s) in Direct.flows after session end", got)
		}
		s2.End()
		if got := flowCount(r.d); got != 0 {
			t.Fatalf("leaked %d flow(s) in Direct.flows after all sessions ended", got)
		}
	})

	t.Run("after_parent_transport_lost", func(t *testing.T) {
		r := newDirectRig(t)
		local, _ := screenSharing(t)
		s, relay := r.reg.Open("pair1", local)
		t.Cleanup(s.End)
		p := newPhone(t, true)
		p.carry(relay)
		paths := readPaths(t, p.next(TypePaths))

		// Lose more than udpFlowsPerSession direct parents and simulate late openFlow on each.
		for i := range udpFlowsPerSession + 1 {
			dc, err := dialDirect(t, paths, []string{ALPN})
			if err != nil {
				t.Fatalf("dial %d: %v", i, err)
			}
			c := p.carry(dc)
			c.send(TypeAttach, attachBody(paths.Token))
			p.next(TypeAttached)
			parent := directTransportOf(t, s)

			s.lose(parent)
			if ready := r.d.openFlow(s, parent); ready.Flow != "" || ready.Port != 0 || ready.Unavailable == "" {
				t.Fatalf("iter %d: openFlow on lost parent returned %+v, want unavailable", i, ready)
			}
			if got := flowCount(r.d); got != 0 {
				t.Fatalf("iter %d: leaked %d flow(s) after parent loss", i, got)
			}
		}

		// A fresh live direct transport must not be blocked with "busy".
		dc, err := dialDirect(t, paths, []string{ALPN})
		if err != nil {
			t.Fatal(err)
		}
		c := p.carry(dc)
		c.send(TypeAttach, attachBody(paths.Token))
		p.next(TypeAttached)
		live := directTransportOf(t, s)
		if ready := r.d.openFlow(s, live); ready.Port == 0 || ready.Flow == "" || ready.Unavailable != "" {
			t.Fatalf("openFlow on live transport after lost parents = %+v, want active flow", ready)
		}
	})

	t.Run("concurrent_lose_and_openFlow_leaves_no_leaked_flows", func(t *testing.T) {
		r := newDirectRig(t)
		local, _ := screenSharing(t)
		s, relay := r.reg.Open("pair1", local)
		t.Cleanup(s.End)
		p := newPhone(t, true)
		p.carry(relay)
		paths := readPaths(t, p.next(TypePaths))

		for i := range 20 {
			dc, err := dialDirect(t, paths, []string{ALPN})
			if err != nil {
				t.Fatalf("dial %d: %v", i, err)
			}
			c := p.carry(dc)
			c.send(TypeAttach, attachBody(paths.Token))
			p.next(TypeAttached)
			parent := directTransportOf(t, s)

			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-start
				s.lose(parent)
			}()
			go func() {
				defer wg.Done()
				<-start
				_ = r.d.openFlow(s, parent)
			}()
			close(start)
			wg.Wait()

			if got := flowCount(r.d); got != 0 {
				t.Fatalf("iter %d: leaked %d flow(s) after concurrent lose and openFlow", i, got)
			}
		}
	})
}
