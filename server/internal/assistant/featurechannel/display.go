package featurechannel

import (
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Placement is where a Labs trial is presented for one calendar day: in the Labs showcase while its discovery window
// is open, or settled into its named advanced settings destination once the window has ended. It says nothing about
// whether the feature is on: that stays the Decide answer (Effective, Source and Stage). The zero Placement is no
// placement; only its constructors make one, and Accept raises a defect on it.
type Placement struct{ placement uint8 }

// PlacementLabs is the Labs showcase placement, before the discovery window's end day.
func PlacementLabs() Placement { return Placement{placement: 1} }

// PlacementAdvanced is the settled advanced-settings placement, on and after the window's end day.
func PlacementAdvanced() Placement { return Placement{placement: 2} }

// PlacementVisitor is told which placement it is.
type PlacementVisitor interface {
	VisitLabs()
	VisitAdvanced()
}

// Accept tells v which placement it is; the zero Placement is a defect.
func (p Placement) Accept(v PlacementVisitor) {
	switch p.placement {
	case 1:
		v.VisitLabs()
	case 2:
		v.VisitAdvanced()
	default:
		defect.Raise("featurechannel.Placement.Accept", "the zero Placement")
	}
}

// Day is a calendar date with no time of day or zone, stored as a yyyymmdd ordinal so valid days compare
// chronologically. The zero Day is no date; ParseDay never makes one, and ProjectPlacement raises a defect on it.
type Day struct{ day int }

// ParseDay parses a calendar date written "YYYY-MM-DD"; an empty, malformed or impossible date is invalid.
func ParseDay(raw string) (out outcome.Of[Day, Fail]) {
	if parts := dayRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Day{day: digits(raw[0:4])*10000 + digits(raw[5:7])*100 + digits(raw[8:10])})
}

// digits parses an all-digit run the way dayRule already proved it is; it has no error to discard.
func digits(raw string) int {
	n := 0
	for _, r := range raw {
		n = n*10 + int(r-'0')
	}
	return n
}

// dayRule adds what is wrong with raw as a calendar date to parts.
func dayRule(parts []fail.Invalid, raw string) []fail.Invalid {
	if len(raw) != 10 || raw[4] != '-' || raw[7] != '-' ||
		!allDigits(raw[0:4]) || !allDigits(raw[5:7]) || !allDigits(raw[8:10]) {
		return wrong(parts, false, "featurechannel.day.format", "day")
	}
	year, month, day := digits(raw[0:4]), digits(raw[5:7]), digits(raw[8:10])
	monthOK := month >= 1 && month <= 12
	parts = wrong(parts, monthOK, "featurechannel.day.month", "day")
	dayOK := false
	if monthOK {
		dayOK = day >= 1 && day <= daysInMonth(year, month)
	}
	return wrong(parts, dayOK, "featurechannel.day.day", "day")
}

// allDigits says every rune of raw is an ASCII digit.
func allDigits(raw string) bool {
	for _, r := range raw {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// daysInMonth is the number of days in month (1-12) of year, using the Gregorian leap-year rule.
func daysInMonth(year, month int) int {
	switch month {
	case 1, 3, 5, 7, 8, 10, 12:
		return 31
	case 4, 6, 9, 11:
		return 30
	default:
		if year%400 == 0 || (year%4 == 0 && year%100 != 0) {
			return 29
		}
		return 28
	}
}

// ProjectPlacement is the single display-lifecycle rule shared by every client projection. labsUntil is the calendar
// day the Labs showcase ends (spec/features.yaml labs_window.labs_until) and today is the injectable calendar day the
// manager projects for. Before labsUntil the trial stays in Labs; on labsUntil itself and every later day it settles
// into its advanced settings target. It is pure: the caller supplies both days and never reads the clock or sleeps.
func ProjectPlacement(labsUntil, today Day) Placement {
	if labsUntil.day == 0 || today.day == 0 {
		defect.Raise("featurechannel.ProjectPlacement", "the zero Day")
	}
	if today.day < labsUntil.day {
		return PlacementLabs()
	}
	return PlacementAdvanced()
}
