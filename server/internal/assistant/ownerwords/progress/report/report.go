package report

import (
	"slices"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// decisionsMost is the most decisions one write may put to the owner for a task; optionsLeast and optionsMost bound a
// decision's options (as a question card offers them).
const (
	decisionsMost = 3
	optionsLeast  = 2
	optionsMost   = 4
)

// Listing is what a run listed for one task: the owner's lines it may answer, each once (none when only the task's
// sessions moved). The zero Listing is a listing of no line, as NewListing makes for none.
type Listing struct{ listing []LineID }

// NewListing is the run's listing of lines; a zero line, or a line twice, is invalid.
func NewListing(lines []LineID) (out outcome.Of[Listing, Fail]) {
	var noLine LineID
	var parts []fail.Invalid
	parts = wrong(parts, !slices.Contains(lines, noLine), "report.listing.zero_line", "lines")
	parts = wrong(parts, len(slices.Compact(slices.SortedFunc(slices.Values(lines), lineOrder))) == len(lines),
		"report.listing.line_twice", "lines")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Listing{listing: slices.Clone(lines)})
}

// lineOrder orders lines by id.
func lineOrder(a, b LineID) int {
	switch {
	case a.line < b.line:
		return -1
	case a.line > b.line:
		return 1
	}
	return 0
}

// Response is what an Agent did with one line, and its kind. The zero Response is none; NewResponse never makes one.
type Response struct {
	line    LineID
	summary Summary
	kind    Kind
}

// NewResponse is line's response; a zero part is a defect.
func NewResponse(line LineID, summary Summary, kind Kind) Response {
	var noLine LineID
	var noSummary Summary
	var noKind Kind
	if line == noLine || summary == noSummary || kind == noKind {
		defect.Raise("report.NewResponse", "a zero part")
	}
	return Response{line: line, summary: summary, kind: kind}
}

// Progress is a task's rolling summary, its state, and what it is stuck on or waits for (the zero Blocker for nothing).
// The zero Progress is none; NewProgress never makes one.
type Progress struct {
	summary ProgressSummary
	state   State
	blocker Blocker
}

// NewProgress is a task's progress; a task stuck on nothing named is invalid, and a zero summary or state is a defect.
func NewProgress(summary ProgressSummary, state State, blocker Blocker) (out outcome.Of[Progress, Fail]) {
	var noSummary ProgressSummary
	var noState State
	if summary == noSummary || state == noState {
		defect.Raise("report.NewProgress", "a zero part")
	}
	if parts := wrong(nil, state != StateStuck() || blocker != (Blocker{}), "report.progress.stuck_on_nothing", "blocker"); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Progress{summary: summary, state: state, blocker: blocker})
}

// Decision is a decision put to the owner: the question and its options, each once. The zero Decision is none;
// NewDecision never makes one.
type Decision struct {
	question Question
	options  Options
}

// NewDecision is question with options; fewer than two options, more than four, or one twice, is invalid, and a zero
// question or option is a defect.
func NewDecision(question Question, options []Option) (out outcome.Of[Decision, Fail]) {
	var noQuestion Question
	var noOption Option
	if question == noQuestion || slices.Contains(options, noOption) {
		defect.Raise("report.NewDecision", "a zero part")
	}
	var parts []fail.Invalid
	parts = wrong(parts, len(options) >= optionsLeast, "report.decision.too_few_options", "options")
	parts = wrong(parts, len(options) <= optionsMost, "report.decision.too_many_options", "options")
	parts = wrong(parts, len(slices.Compact(slices.SortedFunc(slices.Values(options), optionOrder))) == len(options),
		"report.decision.option_twice", "options")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Decision{question: question, options: Options{options: slices.Clone(options)}})
}

// optionOrder orders options by their text.
func optionOrder(a, b Option) int {
	switch {
	case a.option < b.option:
		return -1
	case a.option > b.option:
		return 1
	}
	return 0
}

// Responses are a write's responses, in the model's order. The zero Responses is none.
type Responses struct{ responses []Response }

// NewResponses is the responses in list; it copies list, and a zero Response in it is a defect.
func NewResponses(list []Response) Responses {
	if slices.Contains(list, Response{}) {
		defect.Raise("report.NewResponses", "the zero Response")
	}
	return Responses{responses: slices.Clone(list)}
}

// Decisions are a write's decisions, in the model's order. The zero Decisions is none.
type Decisions struct{ decisions []Decision }

// NewDecisions is the decisions in list; it copies list, and a zero Decision in it is a defect.
func NewDecisions(list []Decision) Decisions {
	if slices.ContainsFunc(list, func(d Decision) bool { return d.options.options == nil }) {
		defect.Raise("report.NewDecisions", "the zero Decision")
	}
	return Decisions{decisions: slices.Clone(list)}
}

// Options are a decision's options, in the model's order, each once. The zero Options is none.
type Options struct{ options []Option }

// OptionsVisitor is told each option, in order.
type OptionsVisitor interface {
	VisitOption(option Option)
}

// Accept tells v each option, in order.
func (o Options) Accept(v OptionsVisitor) {
	for _, x := range o.options {
		v.VisitOption(x)
	}
}

// Report is one write that holds: the responses, the task's progress (none when not written) and the decisions, at least
// one of them. The zero Report is none; only Check makes one, and Accept raises a defect on it.
type Report struct {
	responses Responses
	progress  opt.Option[Progress]
	decisions Decisions
}

// ReportVisitor is told each response, the progress when there is one, and each decision, in that order.
type ReportVisitor interface {
	VisitResponse(line LineID, summary Summary, kind Kind)
	VisitProgress(summary ProgressSummary, state State, blocker Blocker)
	VisitDecision(question Question, options Options)
}

// Check is the write of responses, progress and decisions for a task the run listed as listing. It is invalid when it
// writes nothing at all, answers a line the listing does not have or one line twice, or puts more than three decisions.
func Check(listing Listing, responses Responses, progress opt.Option[Progress], decisions Decisions) (out outcome.Of[Report, Fail]) {
	answered := make([]LineID, 0, len(responses.responses))
	listed := true
	for _, r := range responses.responses {
		listed = listed && slices.Contains(listing.listing, r.line)
		answered = append(answered, r.line)
	}
	var parts []fail.Invalid
	parts = wrong(parts, len(responses.responses) > 0 || !progress.IsNone() || len(decisions.decisions) > 0, "report.empty", "write")
	parts = wrong(parts, listed, "report.response.not_listed", "responses")
	parts = wrong(parts, len(slices.Compact(slices.SortedFunc(slices.Values(answered), lineOrder))) == len(answered),
		"report.response.line_twice", "responses")
	parts = wrong(parts, len(decisions.decisions) <= decisionsMost, "report.decisions.too_many", "decisions")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Report{responses: responses, progress: progress, decisions: decisions})
}

// Accept tells v each response, the progress when there is one, and each decision; the zero Report is a defect.
func (r Report) Accept(v ReportVisitor) {
	if r.responses.responses == nil && r.progress.IsNone() && r.decisions.decisions == nil {
		defect.Raise("report.Report.Accept", "the zero Report")
	}
	for _, x := range r.responses.responses {
		v.VisitResponse(x.line, x.summary, x.kind)
	}
	r.progress.Match(func(p Progress) { v.VisitProgress(p.summary, p.state, p.blocker) }, func() {})
	for _, d := range r.decisions.decisions {
		v.VisitDecision(d.question, d.options)
	}
}
