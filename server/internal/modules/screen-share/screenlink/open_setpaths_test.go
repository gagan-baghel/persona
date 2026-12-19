package screenlink

import (
	"encoding/binary"
	"sync"
	"testing"
	"time"
)

func TestOpenWithConcurrentSetPathsDoesNotPanicOrOverwrite(t *testing.T) {
	r := newDirectRig(t)
	r.d.recheck = time.Hour

	origPick := r.d.pick
	injected := false
	wantCandidates := []Candidate{
		{Kind: "lan", Addr: "127.0.0.1", Prefix: 8},
		{Kind: "tailscale", Addr: "::1"},
	}
	const wantPort = 54321

	r.d.pick = func(ifs []Iface) []Candidate {
		cands := origPick(ifs)
		if !injected {
			injected = true
			if got := r.reg.Get("pair1"); got != nil {
				t.Errorf("session published in registry before Open completed initialization")
			}
			for _, s := range r.d.sessions {
				s.setPaths(Paths{
					Version:    1,
					Token:      s.token,
					Cert:       r.d.pin,
					Port:       wantPort,
					Candidates: wantCandidates,
				})
			}
		}
		return cands
	}

	local, _ := screenSharing(t)
	s, relay := r.reg.Open("pair1", local)
	defer s.End()

	if !injected {
		t.Fatal("expected direct.join to invoke pick hook")
	}
	if r.reg.Get("pair1") != s {
		t.Fatal("opened session not registered in registry")
	}

	p := newPhone(t, true)
	relayPeer := p.carry(relay)
	first := readPaths(t, p.next(TypePaths))
	if first.Port != wantPort || len(first.Candidates) != len(wantCandidates) || first.Token != s.token {
		t.Fatalf("first TypePaths = %+v, want port %d with %d candidates", first, wantPort, len(wantCandidates))
	}

	// Verify Open did not append a stale initial TypePaths frame behind the newer update.
	var stamp [8]byte
	binary.BigEndian.PutUint64(stamp[:], 7)
	relayPeer.send(TypePing, stamp[:])
	p.next(TypePong)
}

func TestSetPathsWithoutRFBChannelDoesNotPanic(t *testing.T) {
	s := &Session{
		chans: map[byte]*channel{},
		ts:    map[*transport]bool{},
		done:  make(chan struct{}),
	}
	s.cond = sync.NewCond(&s.mu)
	s.setPaths(Paths{Version: 1, Token: "tok", Candidates: []Candidate{}})
}
