package recording

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/recordingwire"
)

// coveredHeld keeps the parts of the windows within the audio held, joining what touches.
func TestCoveredHeld(t *testing.T) {
	got := coveredHeld([][2]float64{{0, 3}, {3, 6}, {6, 9}}, [][2]float64{{0, 2}, {4, 7.5}, {8, 20}})
	want := []recordingwire.SpeakerSpan{{0, 2}, {4, 7.5}, {8, 9}}
	if !slices.Equal(got, want) {
		t.Fatalf("covered %v, want %v", got, want)
	}
	if got := coveredHeld(nil, [][2]float64{{0, 2}}); got != nil {
		t.Fatalf("no window: %v", got)
	}
}
