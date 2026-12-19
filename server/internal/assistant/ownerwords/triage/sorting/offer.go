package sorting

import (
	"slices"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Offer is what one batch put before the model: its lines, each once, and what an answer may name, the open tasks,
// their projects and the lanes the lines came from. The zero Offer is no offer; NewOffer never makes one, and Sort
// raises a defect on it.
type Offer struct {
	lines    []LineID
	tasks    []TaskRef
	projects []Project
	lanes    []Lane
}

// NewOffer is the batch of lines with the tasks, projects and lanes it offered. No line, a line twice, and a zero
// line, task, project or lane among them are invalid (no project and no lane need no offer: an answer may always
// name none).
func NewOffer(lines []LineID, tasks []TaskRef, projects []Project, lanes []Lane) (out outcome.Of[Offer, Fail]) {
	var noLine LineID
	var noTask TaskRef
	var noProject Project
	var noLane Lane
	var parts []fail.Invalid
	parts = wrong(parts, len(lines) > 0, "sorting.offer.no_line", "lines")
	parts = wrong(parts, !slices.Contains(lines, noLine), "sorting.offer.zero_line", "lines")
	parts = wrong(parts, len(slices.Compact(slices.SortedFunc(slices.Values(lines), lineOrder))) == len(lines),
		"sorting.offer.line_twice", "lines")
	parts = wrong(parts, !slices.Contains(tasks, noTask), "sorting.offer.zero_task", "tasks")
	parts = wrong(parts, !slices.Contains(projects, noProject), "sorting.offer.zero_project", "projects")
	parts = wrong(parts, !slices.Contains(lanes, noLane), "sorting.offer.zero_lane", "lanes")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Offer{lines: slices.Clone(lines), tasks: slices.Clone(tasks), projects: slices.Clone(projects),
		lanes: slices.Clone(lanes)})
}

// lineOrder orders lines by their text, to find one offered twice.
func lineOrder(a, b LineID) int {
	switch {
	case a.line < b.line:
		return -1
	case a.line > b.line:
		return 1
	}
	return 0
}

// known says the offer is one NewOffer made; the zero Offer is a defect.
func (o Offer) known(op string) {
	if len(o.lines) == 0 {
		defect.Raise(op, "the zero Offer")
	}
}

// Opening is the new task an answer asks for: its title, and the project and lane it names (each may be none).
// The zero Opening is no new task; NewOpening never makes one, and every function handed it raises a defect.
type Opening struct {
	title   Title
	project Project
	lane    Lane
}

// OpeningVisitor is told a new task's title, project and lane.
type OpeningVisitor interface {
	VisitOpening(title Title, project Project, lane Lane)
}

// NewOpening is a new task titled title, in project and lane (the zero Project and Lane for none); no title is
// invalid.
func NewOpening(title Title, project Project, lane Lane) (out outcome.Of[Opening, Fail]) {
	var noTitle Title
	if parts := wrong(nil, title != noTitle, "sorting.opening.no_title", "title"); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Opening{title: title, project: project, lane: lane})
}

// Accept tells v the new task's title, project and lane; the zero Opening is a defect.
func (o Opening) Accept(v OpeningVisitor) {
	if o == (Opening{}) {
		defect.Raise("sorting.Opening.Accept", "the zero Opening")
	}
	v.VisitOpening(o.title, o.project, o.lane)
}
