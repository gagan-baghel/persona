package upgrade

import (
	"testing"
)

func TestProjectReleaseNotesForHub(t *testing.T) {
	// The changelog keeps its own paragraphs and internal blank lines.
	const changes = "Faster update checks.\n\nThe update history is now easier to read."
	intent := releaseIntent{bridgeTag: recommendedBridgeVersion}
	bridged, err := RenderReleaseNotes(intent, changes)
	if err != nil {
		t.Fatal(err)
	}
	opening := bridgeOpening(recommendedBridgeVersion)
	plain := "## What's new\n\n" + changes

	otherTag := bridgeOpening("v0.19.0") + "\n\n" + changes

	for _, tc := range []struct {
		name    string
		notes   string
		current string
		blocked bool
		want    string
	}{
		{name: "at bridge baseline strips", notes: bridged, current: "v0.20.0", want: changes},
		{name: "newer stable strips", notes: bridged, current: "v0.22.0", want: changes},
		{name: "newer stable without v prefix strips", notes: bridged, current: "0.22.0", want: changes},
		{name: "newer patch strips", notes: bridged, current: "v0.20.7", want: changes},
		{name: "older hub keeps bridge", notes: bridged, current: "v0.19.9", want: bridged},
		{name: "bridge hard block keeps bridge", notes: bridged, current: "v0.22.0", blocked: true, want: bridged},
		{name: "dev version keeps bridge", notes: bridged, current: "dev", want: bridged},
		{name: "git describe build keeps bridge", notes: bridged, current: "v0.22.0-12-gabc1234", want: bridged},
		{name: "master build keeps bridge", notes: bridged, current: "master-abc1234-5", want: bridged},
		{name: "unparseable version keeps bridge", notes: bridged, current: "edge", want: bridged},
		{name: "empty version keeps bridge", notes: bridged, current: "", want: bridged},
		{name: "ordinary notes pass through for newer hub", notes: plain, current: "v0.22.0", want: plain},
		{name: "ordinary notes pass through for older hub", notes: plain, current: "v0.19.0", want: plain},
		{name: "empty changelog collapses to empty", notes: opening, current: "v0.22.0", want: ""},
		{name: "bridge opening for another tag is not stripped", notes: otherTag, current: "v0.22.0", want: otherTag},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ProjectReleaseNotesForHub(tc.notes, tc.current, tc.blocked)
			if got != tc.want {
				t.Fatalf("ProjectReleaseNotesForHub() = %q, want %q", got, tc.want)
			}
		})
	}
}

// The projection must never modify the published notes it is given: the same
// bytes keep reaching older Hubs and the release artifact.
func TestProjectReleaseNotesForHubDoesNotMutateInput(t *testing.T) {
	notes, err := RenderReleaseNotes(releaseIntent{bridgeTag: recommendedBridgeVersion}, "clean changelog")
	if err != nil {
		t.Fatal(err)
	}
	before := notes
	_ = ProjectReleaseNotesForHub(notes, "v0.22.0", false)
	if notes != before {
		t.Fatal("ProjectReleaseNotesForHub mutated its input")
	}
}
