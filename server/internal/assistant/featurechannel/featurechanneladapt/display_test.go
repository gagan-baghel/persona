package featurechanneladapt

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The two pilots declare a window ending 2026-12-31. Fixed days, never the clock: the day before, the expiry day and
// the day after.
var (
	dayBeforeExpiry = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	expiryDay       = time.Date(2026, 12, 31, 0, 30, 0, 0, time.UTC)
	dayAfterExpiry  = time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
)

func pilotView(t *testing.T, now time.Time, labs assistantwire.UILabs, r Record) assistantwire.FeatureChannels {
	t.Helper()
	return channelsAt(now, labs, r, false)
}

// Before the expiry day a windowed feature is presented in Labs and carries its named target; on and after the expiry
// day it settles to advanced while still carrying the same target.
func TestDisplayProjectionMovesOnlyThePlacementAtTheBoundary(t *testing.T) {
	cases := []struct {
		id     string
		target string
	}{
		{"sidebar_keep_place", "appearance.sidebar-keep-place"},
		{"agents_highlights", "agents.highlights"},
	}
	for _, tc := range cases {
		before := decision(t, pilotView(t, dayBeforeExpiry, assistantwire.UILabs{}, Record{}), tc.id)
		if before.DisplayPlacement != "labs" || before.SettingsTarget != tc.target {
			t.Errorf("%s before expiry: %+v, want labs placement with target %s", tc.id, before, tc.target)
		}
		atExpiry := decision(t, pilotView(t, expiryDay, assistantwire.UILabs{}, Record{}), tc.id)
		if atExpiry.DisplayPlacement != "advanced" || atExpiry.SettingsTarget != tc.target {
			t.Errorf("%s on expiry day: %+v, want advanced placement with target %s", tc.id, atExpiry, tc.target)
		}
		after := decision(t, pilotView(t, dayAfterExpiry, assistantwire.UILabs{}, Record{}), tc.id)
		if after.DisplayPlacement != "advanced" || after.SettingsTarget != tc.target {
			t.Errorf("%s after expiry: %+v, want advanced placement with target %s", tc.id, after, tc.target)
		}
	}
}

// The boundary is a UTC calendar day: a time on 2026-12-31 in UTC+9 is still 2026-12-30 in UTC and stays in Labs.
func TestDisplayProjectionUsesTheUtcCalendarDay(t *testing.T) {
	inTokyo := time.Date(2026, 12, 31, 1, 0, 0, 0, time.FixedZone("UTC+9", 9*60*60))
	d := decision(t, pilotView(t, inTokyo, assistantwire.UILabs{}, Record{}), "sidebar_keep_place")
	if d.DisplayPlacement != "labs" {
		t.Fatalf("UTC day of %v is 2026-12-30, got placement %q, want labs", inTokyo, d.DisplayPlacement)
	}
}

// A feature with no labs_window keeps the old projection: neither new field is set on any day.
func TestAFeatureWithoutAWindowHasNoDisplayFields(t *testing.T) {
	for _, now := range []time.Time{dayBeforeExpiry, expiryDay, dayAfterExpiry} {
		d := decision(t, pilotView(t, now, assistantwire.UILabs{}, Record{}), "verify_drawer")
		if d.DisplayPlacement != "" || d.SettingsTarget != "" {
			t.Errorf("verify_drawer at %s: %+v, want empty display fields", now.Format("2006-01-02"), d)
		}
	}
}

// Display expiry never changes the decision: for an explicit on, explicit off and an unset choice alike, Effective,
// Source and Stage are identical before, on and after expiry. Only DisplayPlacement moves.
func TestDisplayExpiryPreservesEveryChoiceState(t *testing.T) {
	for _, id := range []string{"sidebar_keep_place", "agents_highlights"} {
		for _, state := range []string{"unset", "on", "off"} {
			var labs assistantwire.UILabs
			var r Record
			if state != "unset" {
				choice := "false"
				if state == "on" {
					choice = "true"
				}
				// settingsWith decodes the choice into whichever store holds the field: UILabs for
				// sidebar_keep_place and Record for agents_highlights.
				labs, r = settingsWith(t, id, choice)
			}
			before := decision(t, pilotView(t, dayBeforeExpiry, labs, r), id)
			atExpiry := decision(t, pilotView(t, expiryDay, labs, r), id)
			after := decision(t, pilotView(t, dayAfterExpiry, labs, r), id)
			for label, got := range map[string]assistantwire.FeatureDecision{"expiry": atExpiry, "after": after} {
				if got.Effective != before.Effective || got.Source != before.Source || got.Stage != before.Stage {
					t.Errorf("%s %s: decision changed across expiry: before=%+v %s=%+v", id, state,
						before, label, got)
				}
			}
			// The three choice states keep their expected decision on the stable channel (beta defaults off).
			switch state {
			case "on":
				if !before.Effective || before.Source != "override" {
					t.Errorf("%s explicit on: %+v, want effective override", id, before)
				}
			case "off":
				if before.Effective || before.Source != "override" {
					t.Errorf("%s explicit off: %+v, want off override", id, before)
				}
			case "unset":
				if before.Effective || before.Source != "channel" {
					t.Errorf("%s unset on stable: %+v, want off by the channel", id, before)
				}
			}
		}
	}
}

// The channel decision is independent of the display date too: an unset beta feature is on under beta on every day.
func TestDisplayDateDoesNotMoveTheChannelDecision(t *testing.T) {
	r := Record{FeatureChannel: "beta"}
	for _, now := range []time.Time{dayBeforeExpiry, expiryDay, dayAfterExpiry} {
		d := decision(t, pilotView(t, now, assistantwire.UILabs{}, r), "agents_highlights")
		if !d.Effective || d.Source != "channel" || d.Stage != "beta" {
			t.Errorf("agents_highlights beta at %s: %+v, want on by the beta channel", now.Format("2006-01-02"), d)
		}
	}
}
