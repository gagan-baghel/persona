package sortingadapt

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords/triage/sorting"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/modapi"
)

// The outcomes a model's row names (the triage prompt's words): attach to an open task, a new task, not a task, not
// sure.
const (
	outcomeAttach  = "attach"
	outcomeNew     = "new"
	outcomeNotTask = "not_task"
	outcomeUnsure  = "unsure"
	// joinPrefix starts an attach's task that names the new task another line of the batch opens: "new:<line>".
	joinPrefix = "new:"
)

// Why a line is not sure, as Result.Doubt names it ("" when its answer held).
const (
	doubtModel      = "model"
	doubtMissing    = "missing"
	doubtRepeated   = "repeated"
	doubtInvalid    = "invalid"
	doubtTask       = "task_not_offered"
	doubtProject    = "project_not_offered"
	doubtLane       = "lane_not_offered"
	errInvalidBatch = "the triage batch is not one sorting takes"
)

// Record is one line's row of a triage answer, as plain data. Sort reads what the model answered for the line: Line,
// Outcome (attach, new, not_task or unsure), Task for attach (an open task's id, or "new:<line>" for the new task
// another line of the batch opens), Title, Project and Lane for new, and Reason. It hands back what the line became:
// Verdict is task (Task names the open task, or Opener the line whose new task it joins, which Sort hands back
// first), new_task (Title, Project and Lane say the task to open, Project and Lane "" for none), not_task or unsure.
// Reason is then the model's reason, "" when the line is not sure for a reason of the triage's own, which Doubt names
// (missing, repeated, invalid, task_not_offered, project_not_offered, lane_not_offered); Doubt is model when the model
// itself was not sure, "" when the answer held.
type Record struct {
	Line, Outcome, Task, Title, Project, Lane, Reason string
	Verdict                                           modapi.OwnerUtteranceVerdict
	Opener, Doubt                                     string
}

// Batch is what one batch offered the model, as the triage adds it: its lines (each once), the open tasks' ids, the
// projects and the lanes (by the ids the batch gave them). The zero Batch offers nothing, and Sort refuses it.
type Batch struct {
	lines    []sorting.LineID
	tasks    []sorting.TaskRef
	projects []sorting.Project
	lanes    []sorting.Lane
	err      error
}

// Line adds a line of the batch, by the id the model is shown.
func (b *Batch) Line(id string) {
	line, f := outcome.Unpack(sorting.ParseLineID(id))
	b.keep(f)
	b.lines = append(b.lines, line)
}

// Task adds an open task the batch offered, by its id.
func (b *Batch) Task(id string) {
	task, f := outcome.Unpack(sorting.ParseTaskRef(id))
	b.keep(f)
	b.tasks = append(b.tasks, task)
}

// Project adds a project a new task may name.
func (b *Batch) Project(name string) { b.projects = append(b.projects, sorting.ParseProject(name)) }

// Lane adds a lane a new task may name, by the id the batch gave it.
func (b *Batch) Lane(id string) { b.lanes = append(b.lanes, sorting.ParseLane(id)) }

// keep keeps the first failure among what was added.
func (b *Batch) keep(f sorting.Fail) {
	if f != nil && b.err == nil {
		b.err = failError(f)
	}
}

// Sort is what each line of b became from the model's rows, in b's order but each new task before the lines that join
// it (sorting.Sort): a row that holds against what b offered gives its line's verdict; a line with no row, two rows, a
// row that does not hold, or one naming a task, project or lane b did not offer (or joining a line that opens no task)
// is not sure, never dropped. A row whose line is not in b is ignored. It fails only when b is no batch (no line, a
// line twice or blank, a blank task, project or lane id): the caller's mistake.
func (b *Batch) Sort(rows []Record) ([]Record, error) {
	if b.err != nil {
		return nil, b.err
	}
	offer, f := outcome.Unpack(sorting.NewOffer(b.lines, b.tasks, b.projects, b.lanes))
	if f != nil {
		return nil, failError(f)
	}
	var answers []sorting.Answer
	for _, r := range rows {
		line, lf := outcome.Unpack(sorting.ParseLineID(strings.TrimSpace(r.Line)))
		if lf != nil {
			continue // names no line: the line it meant, if any, has no row
		}
		answers = append(answers, answerOf(line, r))
	}
	out := results{list: make([]Record, 0, len(b.lines))}
	sorting.Sort(offer, sorting.NewAnswers(answers)).Accept(&out)
	return out.list, nil
}

// answerOf is r as an answer for line: what it says when every part it needs is a value, else invalid.
func answerOf(line sorting.LineID, r Record) sorting.Answer {
	reason, rf := outcome.Unpack(sorting.ParseReason(strings.TrimSpace(r.Reason)))
	if rf != nil {
		return sorting.AnswerInvalid(line)
	}
	switch strings.TrimSpace(r.Outcome) {
	case outcomeAttach:
		if opener, isJoin := strings.CutPrefix(strings.TrimSpace(r.Task), joinPrefix); isJoin {
			o, of := outcome.Unpack(sorting.ParseLineID(strings.TrimSpace(opener)))
			if of != nil {
				return sorting.AnswerInvalid(line)
			}
			return sorting.AnswerJoin(line, o, reason)
		}
		task, tf := outcome.Unpack(sorting.ParseTaskRef(strings.TrimSpace(r.Task)))
		if tf != nil {
			return sorting.AnswerInvalid(line)
		}
		return sorting.AnswerAttach(line, task, reason)
	case outcomeNew:
		title, tf := outcome.Unpack(sorting.ParseTitle(strings.TrimSpace(r.Title)))
		if tf != nil {
			return sorting.AnswerInvalid(line)
		}
		opening, of := outcome.Unpack(sorting.NewOpening(title, sorting.ParseProject(strings.TrimSpace(r.Project)),
			sorting.ParseLane(strings.TrimSpace(r.Lane))))
		if of != nil {
			return sorting.AnswerInvalid(line)
		}
		return sorting.AnswerOpen(line, opening, reason)
	case outcomeNotTask:
		return sorting.AnswerNotTask(line, reason)
	case outcomeUnsure:
		return sorting.AnswerUnsure(line, reason)
	}
	return sorting.AnswerInvalid(line)
}

// results collects what Sorted tells it.
type results struct{ list []Record }

func (r *results) VisitAttach(line sorting.LineID, task sorting.TaskRef, reason sorting.Reason) {
	r.list = append(r.list, Record{Line: line.Wire(), Verdict: modapi.OwnerUtteranceVerdictTask, Task: task.Wire(),
		Reason: reason.Wire()})
}

func (r *results) VisitOpen(line sorting.LineID, opening sorting.Opening, reason sorting.Reason) {
	res := Record{Line: line.Wire(), Verdict: modapi.OwnerUtteranceVerdictNewTask, Reason: reason.Wire()}
	opening.Accept(openingResult{res: &res})
	r.list = append(r.list, res)
}

func (r *results) VisitJoin(line, opener sorting.LineID, reason sorting.Reason) {
	r.list = append(r.list, Record{Line: line.Wire(), Verdict: modapi.OwnerUtteranceVerdictTask, Opener: opener.Wire(),
		Reason: reason.Wire()})
}

func (r *results) VisitNotTask(line sorting.LineID, reason sorting.Reason) {
	r.list = append(r.list, Record{Line: line.Wire(), Verdict: modapi.OwnerUtteranceVerdictNotTask, Reason: reason.Wire()})
}

func (r *results) VisitUnsure(line sorting.LineID, doubt sorting.Doubt) {
	res := Record{Line: line.Wire(), Verdict: modapi.OwnerUtteranceVerdictUnsure}
	doubt.Accept(doubtResult{res: &res})
	r.list = append(r.list, res)
}

// openingResult fills a record with the new task's title, project and lane.
type openingResult struct{ res *Record }

func (o openingResult) VisitOpening(title sorting.Title, project sorting.Project, lane sorting.Lane) {
	o.res.Title, o.res.Project, o.res.Lane = title.Wire(), project.Wire(), lane.Wire()
}

// doubtResult fills a record with why its line is not sure.
type doubtResult struct{ res *Record }

func (d doubtResult) VisitModel(reason sorting.Reason) {
	d.res.Doubt, d.res.Reason = doubtModel, reason.Wire()
}
func (d doubtResult) VisitMissing()           { d.res.Doubt = doubtMissing }
func (d doubtResult) VisitRepeated()          { d.res.Doubt = doubtRepeated }
func (d doubtResult) VisitInvalid()           { d.res.Doubt = doubtInvalid }
func (d doubtResult) VisitTaskNotOffered()    { d.res.Doubt = doubtTask }
func (d doubtResult) VisitProjectNotOffered() { d.res.Doubt = doubtProject }
func (d doubtResult) VisitLaneNotOffered()    { d.res.Doubt = doubtLane }

// failError is f as an error that says every part sorting refused.
func failError(f fail.Fail) error {
	var parts failParts
	f.Accept(&parts)
	return fmt.Errorf("%w: %s", errors.New(errInvalidBatch), strings.Join(parts.parts, "; "))
}

// failParts collects what a failure says, for an error's text.
type failParts struct{ parts []string }

func (c *failParts) VisitInvalid(code fail.Code, part fail.Part) {
	c.parts = append(c.parts, part.Wire()+": "+code.Wire())
}
func (c *failParts) VisitRefused(code fail.Code)  { c.parts = append(c.parts, code.Wire()) }
func (c *failParts) VisitMissing(code fail.Code)  { c.parts = append(c.parts, code.Wire()) }
func (c *failParts) VisitConflict(code fail.Code) { c.parts = append(c.parts, code.Wire()) }
