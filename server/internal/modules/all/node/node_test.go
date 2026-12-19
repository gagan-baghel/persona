package node

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/node/computerport"
	"github.com/nwverse/persona/server/internal/node/engineport"
	"github.com/nwverse/persona/server/internal/node/imessageport"
	"github.com/nwverse/persona/server/internal/node/iphoneport"
	"github.com/nwverse/persona/server/internal/node/larkgateport"
	"github.com/nwverse/persona/server/internal/node/screenport"
	"github.com/nwverse/persona/server/internal/nodecmd/commandport"
	"github.com/nwverse/persona/server/internal/proto"
)

// want are the node-side modules this build's tags keep (each one's <id>_test.go adds it).
var want []string

// The iMessage module is provided to the node exactly when the build tags keep it. Run with -tags
// persona_without_imessage or persona_core_only as well (scripts/ci/server.sh).
func TestIMessageFollowsTheBuildTags(t *testing.T) {
	if got, want := imessageport.Serve(moduleswitch.Set{}) != nil, slices.Contains(want, "imessage"); got != want {
		t.Fatalf("imessage provided to the node: %v, want %v for this build's tags", got, want)
	}
}

// personad office is a device command exactly when the build tags keep the Office files module.
func TestOfficeFollowsTheBuildTags(t *testing.T) {
	if _, got := commandport.LookupCommand("office"); got != slices.Contains(want, "office") {
		t.Fatalf("personad office provided: %v, want %v for this build's tags", got, !got)
	}
}

// The node's screen sessions and the screen-share media/status/input seams come from the screen-share module exactly
// when the build tags keep it. Run with -tags persona_without_screen_share or persona_core_only as well
// (scripts/ci/server.sh).
func TestScreenShareFollowsTheBuildTags(t *testing.T) {
	built := slices.Contains(want, "screen-share")
	if got := screenport.New() != nil; got != built {
		t.Fatalf("screen sessions provided to the node: %v, want %v for this build's tags", got, built)
	}
	if got := screenport.NewMedia(nil) != nil; got != built {
		t.Fatalf("screen media provided to the node: %v, want %v for this build's tags", got, built)
	}
	if got := screenport.StatusFor(moduleswitch.Set{}) != nil; got != built {
		t.Fatalf("screen status provided to the node: %v, want %v for this build's tags", got, built)
	}
	if got := screenport.InputWrapFor(moduleswitch.Set{}) != nil; got != built {
		t.Fatalf("screen input wrap provided to the node: %v, want %v for this build's tags", got, built)
	}
	// A run-time switch-off hides every screen-share seam even in a full build.
	if built {
		off := moduleswitch.Off("screen-share")
		if screenport.MediaOn(off) || screenport.StatusFor(off) != nil || screenport.InputWrapFor(off) != nil {
			t.Fatal("screen-share switched off still hands out its seams")
		}
	}
}

// The iphone program and `personad iphone` come from the phone-extra module exactly when the build tags keep it.
func TestPhoneExtraFollowsTheBuildTags(t *testing.T) {
	want := slices.Contains(want, "phone-extra")
	if got := iphoneport.Get(moduleswitch.Set{}) != nil; got != want {
		t.Fatalf("the iphone program provided to the node: %v, want %v for this build's tags", got, want)
	}
	if _, got := commandport.LookupCommand("iphone"); got != want {
		t.Fatalf("personad iphone provided: %v, want %v for this build's tags", got, want)
	}
}

// The ego browser program and the cua/LCU program plus its hook gate come from the computer-use module exactly when
// the build tags keep it. Run with -tags persona_without_computer_use or persona_core_only as well (scripts/ci/server.sh).
func TestComputerUseFollowsTheBuildTags(t *testing.T) {
	built := slices.Contains(want, "computer-use")
	if got := computerport.Browser(moduleswitch.Set{}) != nil; got != built {
		t.Fatalf("ego browser bridge provided to the node: %v, want %v for this build's tags", got, built)
	}
	if got := computerport.Cua(moduleswitch.Set{}) != nil; got != built {
		t.Fatalf("cua bridge provided to the node: %v, want %v for this build's tags", got, built)
	}
	if got := computerport.CuaGate(moduleswitch.Set{}) != nil; got != built {
		t.Fatalf("cua gate provided to the node: %v, want %v for this build's tags", got, built)
	}
	// A runtime switch-off hides the bridge and gate even in a full build.
	if built {
		off := moduleswitch.Off("computer-use")
		if computerport.Cua(off) != nil || computerport.CuaGate(off) != nil || computerport.Browser(off) != nil {
			t.Fatal("computer-use switched off still hands out its bridges")
		}
	}
}

// The Lark module's gate rules are provided to the node exactly when the build tags keep it.
func TestLarkFollowsTheBuildTags(t *testing.T) {
	if got, want := larkgateport.Get(moduleswitch.Set{}) != nil, slices.Contains(want, "lark"); got != want {
		t.Fatalf("lark gate rules provided to the node: %v, want %v for this build's tags", got, want)
	}
}

// The extra terminal engines (Tern, Rex) are provided to the node exactly when the build tags keep engines-extra
// and the run-time module switch has it on.
func TestEnginesExtraFollowsTheBuildTags(t *testing.T) {
	built := slices.Contains(want, "engines-extra")
	known := []string{"engines-extra"}
	for _, tc := range []struct {
		name string
		set  moduleswitch.Set
		on   bool
	}{
		{"default", moduleswitch.Set{}, built},
		{"disabled", moduleswitch.Off("engines-extra"), false},
		{"enabled", moduleswitch.FromFeatures([]string{moduleswitch.Marker, "module.engines-extra"}, known), built},
		{"flag omitted", moduleswitch.FromFeatures([]string{moduleswitch.Marker}, known), false},
		{"legacy hub", moduleswitch.FromFeatures(nil, known), built},
	} {
		drivers, on := engineport.Get(tc.set)
		if on != tc.on {
			t.Fatalf("%s: provided=%t, want %t", tc.name, on, tc.on)
		}
		// A single-engine choice from an older node must still resolve its own saved pane.
		for kind, pane := range map[string]string{"tern": "tern:11", "rex": "rex:block:old"} {
			choice := proto.EngineHostsOf(kind)
			opened := drivers.Open(choice.Default, nil)
			h, ref := host.NewRegistry(opened).Pane(pane)
			if ref.Kind != kind || ref.String() != pane || (opened != nil) != tc.on || h != opened {
				t.Errorf("%s: %s opened %T and routed %v to %T", tc.name, kind, opened, ref, h)
			}
		}
	}
}
