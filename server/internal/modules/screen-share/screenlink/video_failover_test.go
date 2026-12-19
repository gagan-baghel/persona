package screenlink

import (
	"testing"
	"time"
)

// Replacing a video stream closes the previous stream's relay. If RFB had failed over onto that relay after its own
// relay dropped, closing it must move RFB onto the replacement video relay instead of leaving RFB stranded on a dead
// transport.
func TestNewVideoStreamFailsOverRFBFromStaleVideoRelay(t *testing.T) {
	reg := NewRegistry(testLimits, nil)
	local, ss := screenSharing(t)
	s, rfbRelay := reg.Open("pair1", local)
	defer s.End()
	p := newPhone(t, true)
	cRFB := p.carry(rfbRelay)
	p.next(TypePaths)

	hl1, _ := screenSharing(t)
	vrelay1, ok := s.Video(hl1)
	if !ok {
		t.Fatal("first video")
	}
	cv1 := p.carry(vrelay1)
	p.next(TypeResumed)

	// Drop RFB's own relay so RFB fails over onto vrelay1.
	_ = cRFB.conn.Close()
	select {
	case <-cRFB.gone:
	case <-time.After(time.Second):
		t.Fatal("rfb relay did not close")
	}
	first := []byte("before-video-restart")
	go ss.Write(first)
	p.waitReceived(RFB, first)

	// Start a replacement video stream: vrelay1 closes and RFB must move onto vrelay2.
	hl2, _ := screenSharing(t)
	vrelay2, ok := s.Video(hl2)
	if !ok {
		t.Fatal("second video")
	}
	select {
	case <-cv1.gone:
	case <-time.After(time.Second):
		t.Fatal("stale video relay did not close")
	}
	p.carry(vrelay2)
	p.next(TypeResumed)

	s.mu.Lock()
	active := s.chans[RFB].active
	dead := active == nil || active.dead
	s.mu.Unlock()
	if dead {
		t.Fatal("RFB channel remained on a dead or nil transport after replacing video stream")
	}

	second := []byte("-after-video-restart")
	go ss.Write(second)
	p.waitReceived(RFB, append(append([]byte(nil), first...), second...))
}
