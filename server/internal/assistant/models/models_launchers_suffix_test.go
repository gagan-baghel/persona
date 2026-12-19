package models

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// The per-launcher "[1m]" capability flows from the API input through the stored record to the read view, and an
// omitted pointer on an update keeps the stored choice (the same omission rule as the other provider fields).
func TestLauncherDisableOneMillionSuffixFieldMapping(t *testing.T) {
	off := true
	in := LauncherInput{DisableOneMillionSuffix: &off}
	var stored StoredLauncher
	in.applyProvider(&stored)
	if !stored.DisableOneMillionSuffix {
		t.Fatal("applyProvider did not store disable_one_million_suffix=true")
	}
	view := launcherView(stored)
	if !view.DisableOneMillionSuffix {
		t.Fatal("LauncherView did not expose disable_one_million_suffix=true")
	}

	// An update request that omits the field (an older app) leaves the stored capability untouched.
	kept := StoredLauncher{ManagedLauncher: proto.ManagedLauncher{DisableOneMillionSuffix: true}}
	var omitted LauncherInput
	omitted.applyProvider(&kept)
	if !kept.DisableOneMillionSuffix {
		t.Fatal("an omitted disable_one_million_suffix on update cleared the stored value")
	}

	// An explicit false turns the marker back on.
	on := false
	explicitOn := LauncherInput{DisableOneMillionSuffix: &on}
	explicitOn.applyProvider(&kept)
	if kept.DisableOneMillionSuffix {
		t.Fatal("explicit disable_one_million_suffix=false did not re-enable the marker")
	}
	if launcherView(kept).DisableOneMillionSuffix {
		t.Fatal("LauncherView still reports the opt-out after an explicit false")
	}
}
