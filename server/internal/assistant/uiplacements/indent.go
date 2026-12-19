package uiplacements

import (
	"slices"

	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// HeadingUnits counts heading steps. The zero HeadingUnits is flush.
type HeadingUnits struct{ headingUnits int }

// ParseHeadingUnits enforces the wire range before applying the region's narrower range.
func ParseHeadingUnits(raw int) (out outcome.Of[HeadingUnits, Fail]) {
	if raw < 0 || raw > 12 {
		return out.Err(bad("headingUnits"))
	}
	return out.Ok(HeadingUnits{raw})
}

// Wire returns the heading step count.
func (units HeadingUnits) Wire() int { return units.headingUnits }

// RowUnits counts row steps. The zero RowUnits is flush.
type RowUnits struct{ rowUnits int }

// ParseRowUnits enforces the wire range before applying the region's narrower range.
func ParseRowUnits(raw int) (out outcome.Of[RowUnits, Fail]) {
	if raw < 0 || raw > 16 {
		return out.Err(bad("rowUnits"))
	}
	return out.Ok(RowUnits{raw})
}

// Wire returns the row step count.
func (units RowUnits) Wire() int { return units.rowUnits }

// IndentAnchor is the alignment mark. The zero IndentAnchor is inherited.
type IndentAnchor struct{ indentAnchor string }

// ParseIndentAnchor preserves stored marks from newer clients; only known marks may be offered.
func ParseIndentAnchor(raw string) IndentAnchor { return IndentAnchor{raw} }

// Wire returns the stored alignment mark.
func (anchor IndentAnchor) Wire() string { return anchor.indentAnchor }

// Indent holds independently inherited region offsets and alignment. The zero Indent is entirely inherited.
type Indent struct {
	heading opt.Option[HeadingUnits]
	row     opt.Option[RowUnits]
	anchor  IndentAnchor
}

// NewIndent records only the supplied fields, including explicit zero steps.
func NewIndent(heading opt.Option[HeadingUnits], row opt.Option[RowUnits], anchor IndentAnchor) Indent {
	return Indent{heading, row, anchor}
}

func (base Indent) overlay(next Indent) Indent {
	if !next.heading.IsNone() {
		base.heading = next.heading
	}
	if !next.row.IsNone() {
		base.row = next.row
	}
	if next.anchor != (IndentAnchor{}) {
		base.anchor = next.anchor
	}
	return base
}

// IndentBounds limits both axes of the grid. The zero IndentBounds is a flush-only grid.
type IndentBounds struct {
	minHeading, maxHeading HeadingUnits
	minRow, maxRow         RowUnits
}

// NewIndentBounds pairs the inclusive limits for a region.
func NewIndentBounds(minHeading, maxHeading HeadingUnits, minRow, maxRow RowUnits) IndentBounds {
	return IndentBounds{minHeading, maxHeading, minRow, maxRow}
}

// IndentChoices declares a grid at an exact location. The zero IndentChoices is not a valid declaration.
type IndentChoices struct {
	location Location
	bounds   IndentBounds
	anchors  []IndentAnchor
	defaults Indent
}

// NewIndentChoices binds the grid, alignment options and native defaults together.
func NewIndentChoices(location Location, bounds IndentBounds, anchors []IndentAnchor, defaults Indent) IndentChoices {
	return IndentChoices{location, bounds, slices.Clone(anchors), defaults}
}

func (choices IndentChoices) valid() bool {
	for _, anchor := range choices.anchors {
		if anchor.indentAnchor != "disclosure" && anchor.indentAnchor != "dot" {
			return false
		}
	}
	defaults := choices.defaults
	return !defaults.heading.IsNone() && !defaults.row.IsNone() && defaults.anchor != (IndentAnchor{}) && choices.allows(defaults)
}

func (choices IndentChoices) allows(value Indent) bool {
	if value == (Indent{}) || value.anchor != (IndentAnchor{}) && !slices.Contains(choices.anchors, value.anchor) {
		return false
	}
	bounds := choices.bounds
	return opt.Fold(value.heading, func(units HeadingUnits) bool {
		return bounds.minHeading.headingUnits <= units.headingUnits && units.headingUnits <= bounds.maxHeading.headingUnits
	}, func() bool { return true }) && opt.Fold(value.row, func(units RowUnits) bool {
		return bounds.minRow.rowUnits <= units.rowUnits && units.rowUnits <= bounds.maxRow.rowUnits
	}, func() bool { return true })
}
