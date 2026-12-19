package report

import (
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// The longest texts report takes, in characters: the stored limits (utterance_responses.summary, task_workspace_tasks'
// progress_summary and progress_on), and a question and an option that fit a card's row.
const (
	summaryMax         = 600
	progressSummaryMax = 1000
	blockerMax         = 300
	questionMax        = 300
	optionMax          = 80
)

// LineID is one of the owner's lines, by its id in the queue. The zero LineID is no line; ParseLineID never makes one,
// and every function handed it raises a defect.
type LineID struct{ line int64 }

// ParseLineID is the line raw names; an id below 1 is invalid.
func ParseLineID(raw int64) (out outcome.Of[LineID, Fail]) {
	if parts := wrong(nil, raw > 0, "report.line.not_positive", "line"); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(LineID{line: raw})
}

// Wire is the line's id as the queue keeps it. Adapters only.
func (l LineID) Wire() int64 { return l.line }

// Summary is what an Agent did with one of the owner's lines, in a sentence or two. The zero Summary is no summary;
// ParseSummary never makes one, and every function handed it raises a defect.
type Summary struct{ summary string }

// ParseSummary is the summary raw says; blank text, or more than summaryMax characters, is invalid.
func ParseSummary(raw string) (out outcome.Of[Summary, Fail]) {
	if parts := textRule(nil, raw, summaryMax, "report.summary", "summary"); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Summary{summary: raw})
}

// Wire is the summary as the wire carries it. Adapters only.
func (x Summary) Wire() string { return x.summary }

// ProgressSummary is how far a task got, as a rolling summary. The zero ProgressSummary is no summary;
// ParseProgressSummary never makes one, and every function handed it raises a defect.
type ProgressSummary struct{ progressSummary string }

// ParseProgressSummary is the summary raw says; blank text, or more than progressSummaryMax characters, is invalid.
func ParseProgressSummary(raw string) (out outcome.Of[ProgressSummary, Fail]) {
	if parts := textRule(nil, raw, progressSummaryMax, "report.task_summary", "task summary"); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(ProgressSummary{progressSummary: raw})
}

// Wire is the summary as the wire carries it. Adapters only.
func (x ProgressSummary) Wire() string { return x.progressSummary }

// Blocker is what a task is stuck on or waits for. The zero Blocker is none: ParseBlocker returns it for empty text.
type Blocker struct{ blocker string }

// ParseBlocker is the blocker raw says, the zero Blocker for empty text; blank text that is not empty, or more than
// blockerMax characters, is invalid.
func ParseBlocker(raw string) (out outcome.Of[Blocker, Fail]) {
	if raw == "" {
		return out.Ok(Blocker{})
	}
	if parts := textRule(nil, raw, blockerMax, "report.blocker", "blocker"); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Blocker{blocker: raw})
}

// Wire is the blocker as the wire carries it, "" for none. Adapters only.
func (x Blocker) Wire() string { return x.blocker }

// Question is a decision the run put to the owner. The zero Question is no question; ParseQuestion never makes one, and
// every function handed it raises a defect.
type Question struct{ question string }

// ParseQuestion is the question raw asks; blank text, or more than questionMax characters, is invalid.
func ParseQuestion(raw string) (out outcome.Of[Question, Fail]) {
	if parts := textRule(nil, raw, questionMax, "report.question", "question"); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Question{question: raw})
}

// Wire is the question as the wire carries it. Adapters only.
func (x Question) Wire() string { return x.question }

// Option is one answer a decision offers. The zero Option is no option; ParseOption never makes one, and every function
// handed it raises a defect.
type Option struct{ option string }

// ParseOption is the option raw offers; blank text, a line break, or more than optionMax characters, is invalid.
func ParseOption(raw string) (out outcome.Of[Option, Fail]) {
	parts := textRule(nil, raw, optionMax, "report.option", "option")
	parts = wrong(parts, !strings.ContainsAny(raw, "\r\n"), "report.option.line_break", "option")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Option{option: raw})
}

// Wire is the option as the wire carries it. Adapters only.
func (x Option) Wire() string { return x.option }

// textRule adds what is wrong with raw as a text of at most most characters to parts: blank, or too long.
func textRule(parts []fail.Invalid, raw string, most int, code, part string) []fail.Invalid {
	parts = wrong(parts, strings.TrimSpace(raw) != "", code+".empty", part)
	return wrong(parts, utf8.RuneCountInString(raw) <= most, code+".too_long", part)
}
