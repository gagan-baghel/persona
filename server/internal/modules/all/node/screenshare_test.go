//go:build !persona_without_screen_share && !persona_core_only

package node

import (
	"net"
	"testing"

	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/node/screenport"
)

func init() { want = append(want, "screen-share") }

// Default build: every screen-share seam the node reads is present with the zero (all-on) switch and hidden when the
// hub switched screen-share off. The build-tag matrix (persona_without_screen_share, persona_core_only) is asserted
// by TestScreenShareFollowsTheBuildTags in node_test.go, which compiles under every tag.
func TestScreenSharePortsFollowSwitch(t *testing.T) {
	if screenport.New() == nil {
		t.Fatal("screen links factory missing in the default build")
	}
	if screenport.NewMedia(nil) == nil {
		t.Fatal("media factory missing in the default build")
	}
	if screenport.StatusFor(moduleswitch.Set{}) == nil {
		t.Fatal("status provider missing in the default build")
	}
	wrap := screenport.InputWrapFor(moduleswitch.Set{})
	if wrap == nil {
		t.Fatal("input wrap constructor missing in the default build")
	}
	if !screenport.MediaOn(moduleswitch.Set{}) {
		t.Fatal("media seam not on with the all-on switch")
	}

	off := moduleswitch.Off("screen-share")
	if screenport.MediaOn(off) {
		t.Fatal("media seam still on while screen-share is switched off")
	}
	if screenport.StatusFor(off) != nil {
		t.Fatal("status provider handed out while screen-share is switched off")
	}
	if screenport.InputWrapFor(off) != nil {
		t.Fatal("input wrap handed out while screen-share is switched off")
	}

	// The provided wrapper is the module's RFB record parser, not the raw connection.
	a, b := net.Pipe()
	t.Cleanup(func() { _ = a.Close(); _ = b.Close() })
	if got := wrap(a, nil); got == nil || got == a {
		t.Fatalf("InputWrap returned %v, want the module's wrapper", got)
	}
}
