package privacy_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/privacy"
)

func TestDecide(t *testing.T) {
	generalSource := privacy.NewSource(privacy.TrackRegistered(), privacy.ConfirmNone())
	sensitiveSource := privacy.NewSource(privacy.TrackRegistered(), privacy.ConfirmRequired())
	unknownSource := privacy.NewSource(privacy.TrackUnknown(), privacy.ConfirmNone())

	generalText := privacy.NewText(privacy.TagTagged(), privacy.ConfirmNone())
	sensitiveText := privacy.NewText(privacy.TagTagged(), privacy.ConfirmRequired())
	timedOutText := privacy.NewText(privacy.TagTimedOut(), privacy.ConfirmNone())
	timedOutEvenIfMarked := privacy.NewText(privacy.TagTimedOut(), privacy.ConfirmRequired())

	cases := []struct {
		name     string
		text     privacy.Text
		source   privacy.Source
		boundary privacy.Boundary
		allow    bool
	}{
		{"general text outside general space", generalText, generalSource, privacy.BoundaryOutside(), true},
		{"general text inside general space", generalText, generalSource, privacy.BoundaryInside(), true},
		{"timeout in general space outside uses default", timedOutText, generalSource, privacy.BoundaryOutside(), true},
		{"timeout in general space inside uses default", timedOutText, generalSource, privacy.BoundaryInside(), true},
		{"timeout ignores stale tag confirm", timedOutEvenIfMarked, generalSource, privacy.BoundaryOutside(), true},
		{"sensitive text inside custody boundary allowed", sensitiveText, generalSource, privacy.BoundaryInside(), true},
		{"sensitive text outside custody boundary confirms", sensitiveText, generalSource, privacy.BoundaryOutside(), false},
		{"sensitive source confirms outside", generalText, sensitiveSource, privacy.BoundaryOutside(), false},
		{"sensitive source confirms inside custody boundary too", generalText, sensitiveSource, privacy.BoundaryInside(), false},
		{"sensitive source timeout still confirms", timedOutText, sensitiveSource, privacy.BoundaryInside(), false},
		{"unknown source fails closed inside", generalText, unknownSource, privacy.BoundaryInside(), false},
		{"unknown source fails closed outside", generalText, unknownSource, privacy.BoundaryOutside(), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := privacy.Decide(tc.text, tc.source, tc.boundary)
			if got.Allows() != tc.allow || got.RequiresOwnerConfirmation() == tc.allow {
				t.Fatalf("Decide = %v, want allow=%t", got, tc.allow)
			}
		})
	}
}
