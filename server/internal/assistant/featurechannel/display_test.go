package featurechannel_test

import (
	"testing"

	fc "github.com/nwverse/persona/server/internal/assistant/featurechannel"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
)

// day parses a valid calendar date or fails the test.
func day(t *testing.T, raw string) fc.Day {
	t.Helper()
	return domaintest.Ok(t, fc.ParseDay(raw))
}

var zeroDay fc.Day

func TestParseDayAcceptsCalendarDates(t *testing.T) {
	for _, raw := range []string{"2026-12-31", "2024-02-29", "2026-01-01", "2000-02-29"} {
		if got := day(t, raw); got == zeroDay {
			t.Errorf("ParseDay(%q) made the zero Day", raw)
		}
	}
}

func TestParseDayRefusesMalformedOrImpossibleDates(t *testing.T) {
	for _, raw := range []string{
		"", "2026-12-3", "2026-12-311", "2026/12/31", "2026-13-01", "2026-00-01",
		"2026-02-30", "2026-02-29", // 2026 is not a leap year
		"2024-02-30", "2026-12-00", "2026-12-32", " 2026-12-31", "2026-12-31 ",
		"abcd-12-31", "2026-ab-31", "2026-12-ab",
	} {
		if o := fc.ParseDay(raw); o.IsOk() {
			t.Errorf("ParseDay(%q) = %+v, want a failure", raw, o)
		}
	}
}

// placementWord reads a Placement through its visitor.
func placementWord(p fc.Placement) string {
	var w placementVisitor
	p.Accept(&w)
	return w.word
}

type placementVisitor struct{ word string }

func (v *placementVisitor) VisitLabs()     { v.word = "labs" }
func (v *placementVisitor) VisitAdvanced() { v.word = "advanced" }

// The display boundary is calendar-day based: the day before labs_until stays in Labs, and the expiry day itself and
// every later day settle into advanced. These are the two boundaries the acceptance criteria pin.
func TestProjectPlacementBoundaries(t *testing.T) {
	until := day(t, "2026-12-31")
	cases := []struct {
		name  string
		today string
		want  string
	}{
		{"the day before expiry stays in Labs", "2026-12-30", "labs"},
		{"well inside the window stays in Labs", "2026-12-17", "labs"},
		{"the expiry day settles advanced", "2026-12-31", "advanced"},
		{"the day after expiry settles advanced", "2027-01-01", "advanced"},
		{"long after expiry settles advanced", "2027-06-01", "advanced"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := placementWord(fc.ProjectPlacement(until, day(t, tc.today))); got != tc.want {
				t.Fatalf("ProjectPlacement(%s, %s) = %q, want %q", "2026-12-31", tc.today, got, tc.want)
			}
		})
	}
}

func TestProjectPlacementRaisesOnTheZeroDay(t *testing.T) {
	until := day(t, "2026-12-31")
	raises(t, "featurechannel.ProjectPlacement: the zero Day", func() {
		fc.ProjectPlacement(zeroDay, until)
	})
	raises(t, "featurechannel.ProjectPlacement: the zero Day", func() {
		fc.ProjectPlacement(until, zeroDay)
	})
}

func TestZeroPlacementIsADefect(t *testing.T) {
	raises(t, "featurechannel.Placement.Accept: the zero Placement", func() {
		var p fc.Placement
		p.Accept(&placementVisitor{})
	})
}
