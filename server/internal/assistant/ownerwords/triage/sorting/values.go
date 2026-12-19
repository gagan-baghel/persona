package sorting

import (
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// The longest task id, title and reason sorting takes: the queue's own limits (owner_utterances' triage_reason, the
// Task Workspace's task_id), and a title that fits a task list's row.
const (
	taskIDMax = 200
	titleMax  = 120
	reasonMax = 1000
)

// LineID is one of the owner's lines in a batch, as the model was shown it. The zero LineID is no line; ParseLineID
// never makes one, and every function handed it raises a defect.
type LineID struct{ line string }

// ParseLineID is the line raw names; blank text is invalid.
func ParseLineID(raw string) (out outcome.Of[LineID, Fail]) {
	if parts := lineIDRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(LineID{line: raw})
}

// lineIDRule adds what is wrong with raw as a line id to parts.
func lineIDRule(parts []fail.Invalid, raw string) []fail.Invalid {
	return wrong(parts, strings.TrimSpace(raw) != "", "sorting.line.empty", "line")
}

// Wire is the line id as the wire carries it. Adapters only.
func (l LineID) Wire() string { return l.line }

// TaskRef is one of the owner's tasks, by the Task Kernel's id. The zero TaskRef is no task; ParseTaskRef never makes one,
// and every function handed it raises a defect.
type TaskRef struct{ taskRef string }

// ParseTaskRef is the task raw names; blank text, or more than taskIDMax bytes, is invalid.
func ParseTaskRef(raw string) (out outcome.Of[TaskRef, Fail]) {
	if parts := taskIDRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(TaskRef{taskRef: raw})
}

// taskIDRule adds what is wrong with raw as a task id to parts.
func taskIDRule(parts []fail.Invalid, raw string) []fail.Invalid {
	parts = wrong(parts, strings.TrimSpace(raw) != "", "sorting.task.empty", "task")
	return wrong(parts, len(raw) <= taskIDMax, "sorting.task.too_long", "task")
}

// Wire is the task id as the wire carries it. Adapters only.
func (x TaskRef) Wire() string { return x.taskRef }

// Title is a new task's title, in the owner's language. The zero Title is no title; ParseTitle never makes one, and
// every function handed it raises a defect.
type Title struct{ title string }

// ParseTitle is the title raw names; blank text, a line break, or more than titleMax characters is invalid.
func ParseTitle(raw string) (out outcome.Of[Title, Fail]) {
	if parts := titleRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Title{title: raw})
}

// titleRule adds what is wrong with raw as a title to parts.
func titleRule(parts []fail.Invalid, raw string) []fail.Invalid {
	parts = wrong(parts, strings.TrimSpace(raw) != "", "sorting.title.empty", "title")
	parts = wrong(parts, !strings.ContainsAny(raw, "\r\n"), "sorting.title.line_break", "title")
	return wrong(parts, utf8.RuneCountInString(raw) <= titleMax, "sorting.title.too_long", "title")
}

// Wire is the title as the wire carries it. Adapters only.
func (x Title) Wire() string { return x.title }

// Reason is why the model sorted a line as it did, in its own words. The zero Reason is no reason; ParseReason never
// makes one, and every function handed it raises a defect.
type Reason struct{ reason string }

// ParseReason is the reason raw gives; blank text, or more than reasonMax characters, is invalid.
func ParseReason(raw string) (out outcome.Of[Reason, Fail]) {
	if parts := reasonRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Reason{reason: raw})
}

// reasonRule adds what is wrong with raw as a reason to parts.
func reasonRule(parts []fail.Invalid, raw string) []fail.Invalid {
	parts = wrong(parts, strings.TrimSpace(raw) != "", "sorting.reason.empty", "reason")
	return wrong(parts, utf8.RuneCountInString(raw) <= reasonMax, "sorting.reason.too_long", "reason")
}

// Wire is the reason as the wire carries it. Adapters only.
func (x Reason) Wire() string { return x.reason }

// Project is the owner's project a new task belongs to. The zero Project is no project: ParseProject returns it for
// empty text.
type Project struct{ project string }

// ParseProject is the project raw names; empty text is the zero Project.
func ParseProject(raw string) Project { return Project{project: raw} }

// Wire is the project as the wire carries it. Adapters only.
func (p Project) Wire() string { return p.project }

// Lane is where a new task's work goes on: one of the Agents' sessions the batch's lines came from, as the model was
// shown it. The zero Lane is no lane: ParseLane returns it for empty text.
type Lane struct{ lane string }

// ParseLane is the lane raw names; empty text is the zero Lane.
func ParseLane(raw string) Lane { return Lane{lane: raw} }

// Wire is the lane as the wire carries it. Adapters only.
func (l Lane) Wire() string { return l.lane }
