package nodescreen

import (
	"testing"
	"time"
)

// recCloser records Close calls for the EndAll video teardown test.
type recCloser struct {
	closes int
}

func (c *recCloser) Close() error { c.closes++; return nil }

// TestServiceEndAllClosesVideoStreams pins P2 #2's video half: a run-time switch-off closes every bound video stream
// without waiting for the RFB 5900 connection to disconnect, and is idempotent.
func TestServiceEndAllClosesVideoStreams(t *testing.T) {
	screens := newScreenLogins()
	first, second := &recCloser{}, &recCloser{}
	screens.mu.Lock()
	screens.byID["P"] = &screenPair{result: rfbLoginSignedIn, open: true}
	screens.mu.Unlock()
	if !screens.attach("P", first) || !screens.attach("P", second) {
		t.Fatal("attach the two video streams")
	}

	svc := &Service{screens: screens}
	svc.EndAll()
	if first.closes != 1 || second.closes != 1 {
		t.Fatalf("video closers closed %d/%d times, want 1/1", first.closes, second.closes)
	}
	if got := screens.signedIn("P"); got {
		t.Fatal("the pair still reports signed in after EndAll")
	}

	// A second EndAll must not close anything twice.
	svc.EndAll()
	if first.closes != 1 || second.closes != 1 {
		t.Fatalf("EndAll not idempotent: %d/%d closes", first.closes, second.closes)
	}
}

// TestServiceEndAllClosesPhoneSessionWithoutRFB pins the Phone Screen half: EndAll ends the active helper session and
// closes its socket even though the pair's RFB stream is still open (the raw 5900 relay case the switch-off missed).
func TestServiceEndAllClosesPhoneSessionWithoutRFB(t *testing.T) {
	w := newPhoneWorld(t, "post_event: granted\nphone_screen: 1 granted\n")
	if _, err := w.ask(t, map[string]any{"pair": "P", "op": "start", "width": 402, "height": 760}); err != nil {
		t.Fatal(err)
	}
	if w.node.phones.session("P") == nil {
		t.Fatal("phone session did not start")
	}

	w.node.EndAll() // no endStream("P"): the RFB connection stays open on purpose.
	eventually(t, "the phone helper socket closed by EndAll", func() bool { return w.eofs.Load() == 1 })
	if s := w.node.phones.session("P"); s != nil {
		t.Fatal("the phone session survived EndAll")
	}
}

// TestServiceEndAllWithNoSessionsIsSafe covers a service that never ran on macOS or has nothing active.
func TestServiceEndAllWithNoSessionsIsSafe(t *testing.T) {
	(&Service{}).EndAll()
	(&Service{screens: newScreenLogins()}).EndAll()
	p := &phoneScreens{restoreAfter: time.Millisecond}
	(&Service{phones: p}).EndAll()
}
