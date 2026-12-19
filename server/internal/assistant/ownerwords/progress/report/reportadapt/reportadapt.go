package reportadapt

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords/progress/report"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/modapi"
)

// errInvalid is a write that does not hold: the error's text names every part, for the model to write it again.
var errInvalid = errors.New("the write does not hold")

// Check reads w, the model's write for a task the run listed with the lines listed, through report: the write as it held
// as a whole (line ids as the queue's numbers, the kinds and states as stored), or an error that names every part that
// did not. Nothing of a write that does not hold is handed back.
func Check(listed []modapi.OwnerUtteranceID, w modapi.OwnerWordsProgressWrite) (modapi.OwnerWordsProgressWrite, error) {
	var c collect
	lines := make([]report.LineID, 0, len(listed))
	for _, id := range listed {
		lines = append(lines, keep(&c, "listing", report.ParseLineID(utteranceID(id))))
	}
	listing := keep(&c, "listing", report.NewListing(lines))
	responses := make([]report.Response, 0, len(w.Responses))
	for i, r := range w.Responses {
		at := fmt.Sprintf("responses[%d]", i)
		line := keep(&c, at+".utterance", report.ParseLineID(utteranceID(r.Utterance)))
		summary := keep(&c, at+".summary", report.ParseSummary(r.Summary))
		kind, ok := kindOf(r.Kind)
		if !ok {
			c.add(at+".kind", "not one of waiting_on_you, working, answered, no_answer, settled")
		}
		if c.ok() {
			responses = append(responses, report.NewResponse(line, summary, kind))
		}
	}
	progress := opt.None[report.Progress]()
	if p := w.Progress; p != nil {
		summary := keep(&c, "progress.summary", report.ParseProgressSummary(p.Summary))
		state, ok := stateOf(p.State)
		if !ok {
			c.add("progress.state", "not one of working, waiting_on_you, done_for_review, stuck")
		}
		blocker := keep(&c, "progress.on", report.ParseBlocker(p.On))
		if c.ok() {
			progress = opt.Some(keep(&c, "progress", report.NewProgress(summary, state, blocker)))
		}
	}
	decisions := make([]report.Decision, 0, len(w.Decisions))
	for i, d := range w.Decisions {
		at := fmt.Sprintf("decisions[%d]", i)
		question := keep(&c, at+".question", report.ParseQuestion(d.Question))
		options := make([]report.Option, 0, len(d.Options))
		for j, o := range d.Options {
			options = append(options, keep(&c, fmt.Sprintf("%s.options[%d]", at, j), report.ParseOption(o)))
		}
		if c.ok() {
			decisions = append(decisions, keep(&c, at, report.NewDecision(question, options)))
		}
	}
	if !c.ok() {
		return modapi.OwnerWordsProgressWrite{}, c.err()
	}
	checked := keep(&c, "write", report.Check(listing, report.NewResponses(responses), progress, report.NewDecisions(decisions)))
	if !c.ok() {
		return modapi.OwnerWordsProgressWrite{}, c.err()
	}
	out := result{w: modapi.OwnerWordsProgressWrite{Task: w.Task, Read: w.Read}}
	checked.Accept(&out)
	return out.w, nil
}

// utteranceID is the id the model named, 0 for one that is no number.
func utteranceID(id modapi.OwnerUtteranceID) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(string(id)), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func kindOf(k modapi.OwnerWordsResponseKind) (report.Kind, bool) {
	switch k {
	case modapi.OwnerWordsResponseWaitingOnYou:
		return report.KindWaitingOnYou(), true
	case modapi.OwnerWordsResponseWorking:
		return report.KindWorking(), true
	case modapi.OwnerWordsResponseAnswered:
		return report.KindAnswered(), true
	case modapi.OwnerWordsResponseNoAnswer:
		return report.KindNoAnswer(), true
	case modapi.OwnerWordsResponseSettled:
		return report.KindSettled(), true
	}
	var none report.Kind
	return none, false
}

func stateOf(s modapi.OwnerWordsTaskState) (report.State, bool) {
	switch s {
	case modapi.OwnerWordsTaskWorking:
		return report.StateWorking(), true
	case modapi.OwnerWordsTaskWaitingOnYou:
		return report.StateWaitingOnYou(), true
	case modapi.OwnerWordsTaskDoneForReview:
		return report.StateDoneForReview(), true
	case modapi.OwnerWordsTaskStuck:
		return report.StateStuck(), true
	}
	var none report.State
	return none, false
}

// collect gathers every part of a write that did not hold, named where it is in the write.
type collect struct{ parts []string }

func (c *collect) add(at, why string) { c.parts = append(c.parts, at+": "+why) }
func (c *collect) ok() bool           { return len(c.parts) == 0 }
func (c *collect) err() error         { return fmt.Errorf("%w: %s", errInvalid, strings.Join(c.parts, "; ")) }

// keep is the value o holds, else the zero T with every part of its failure added to c at at.
func keep[T any](c *collect, at string, o outcome.Of[T, report.Fail]) T {
	v, f := outcome.Unpack(o)
	if f != nil {
		parts := failParts{at: at, c: c}
		f.Accept(&parts)
	}
	return v
}

// failParts adds what a failure says to c.
type failParts struct {
	at string
	c  *collect
}

func (p *failParts) VisitInvalid(code fail.Code, part fail.Part) {
	p.c.add(p.at, part.Wire()+" "+code.Wire())
}
func (p *failParts) VisitRefused(code fail.Code)  { p.c.add(p.at, code.Wire()) }
func (p *failParts) VisitMissing(code fail.Code)  { p.c.add(p.at, code.Wire()) }
func (p *failParts) VisitConflict(code fail.Code) { p.c.add(p.at, code.Wire()) }

// result is a checked write read into the contract.
type result struct {
	w modapi.OwnerWordsProgressWrite
}

func (r *result) VisitResponse(line report.LineID, summary report.Summary, kind report.Kind) {
	var k kindName
	kind.Accept(&k)
	r.w.Responses = append(r.w.Responses, modapi.OwnerWordsResponse{Utterance: modapi.OwnerUtteranceID(strconv.FormatInt(line.Wire(), 10)),
		Summary: summary.Wire(), Kind: k.kind})
}

func (r *result) VisitProgress(summary report.ProgressSummary, state report.State, blocker report.Blocker) {
	var s stateName
	state.Accept(&s)
	r.w.Progress = &modapi.OwnerWordsTaskProgress{Summary: summary.Wire(), State: s.state, On: blocker.Wire()}
}

func (r *result) VisitDecision(question report.Question, options report.Options) {
	var o optionTexts
	options.Accept(&o)
	r.w.Decisions = append(r.w.Decisions, modapi.OwnerWordsDecision{Question: question.Wire(), Options: o.texts})
}

type optionTexts struct{ texts []string }

func (o *optionTexts) VisitOption(option report.Option) { o.texts = append(o.texts, option.Wire()) }

// kindName is a kind's stored word (utterance_responses.kind).
type kindName struct{ kind modapi.OwnerWordsResponseKind }

func (k *kindName) VisitWaitingOnYou() { k.kind = modapi.OwnerWordsResponseWaitingOnYou }
func (k *kindName) VisitWorking()      { k.kind = modapi.OwnerWordsResponseWorking }
func (k *kindName) VisitAnswered()     { k.kind = modapi.OwnerWordsResponseAnswered }
func (k *kindName) VisitNoAnswer()     { k.kind = modapi.OwnerWordsResponseNoAnswer }
func (k *kindName) VisitSettled()      { k.kind = modapi.OwnerWordsResponseSettled }

// stateName is a state's stored word (task_workspace_tasks.progress_state).
type stateName struct{ state modapi.OwnerWordsTaskState }

func (s *stateName) VisitWorking()       { s.state = modapi.OwnerWordsTaskWorking }
func (s *stateName) VisitWaitingOnYou()  { s.state = modapi.OwnerWordsTaskWaitingOnYou }
func (s *stateName) VisitDoneForReview() { s.state = modapi.OwnerWordsTaskDoneForReview }
func (s *stateName) VisitStuck()         { s.state = modapi.OwnerWordsTaskStuck }
