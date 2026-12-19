package sorting

import (
	"slices"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
)

// Answer is what the model answered for one line, as the triage read it: the line belongs to an open task, it opens a
// new task, it joins the new task another line of the batch opens, it is not a task, the model is not sure, or the row
// for the line did not hold (an unknown outcome, a part that is no value). The zero Answer is nil; only its
// constructors make one.
type Answer interface {
	answer()
	line() LineID
}

type answerAttach struct {
	at     LineID
	task   TaskRef
	reason Reason
}

type answerOpen struct {
	at      LineID
	opening Opening
	reason  Reason
}

type answerJoin struct {
	at     LineID
	opener LineID
	reason Reason
}

type answerNotTask struct {
	at     LineID
	reason Reason
}

type answerUnsure struct {
	at     LineID
	reason Reason
}

type answerInvalid struct{ at LineID }

// AnswerAttach: the model says line belongs to task, for reason. A zero part is a defect.
func AnswerAttach(line LineID, task TaskRef, reason Reason) Answer {
	var noTask TaskRef
	if task == noTask {
		defect.Raise("sorting.AnswerAttach", "the zero TaskRef")
	}
	return answerAttach{at: lineOf("sorting.AnswerAttach", line), task: task, reason: reasonOf("sorting.AnswerAttach", reason)}
}

// AnswerOpen: the model says line opens the new task opening, for reason. A zero part is a defect.
func AnswerOpen(line LineID, opening Opening, reason Reason) Answer {
	if opening == (Opening{}) {
		defect.Raise("sorting.AnswerOpen", "the zero Opening")
	}
	return answerOpen{at: lineOf("sorting.AnswerOpen", line), opening: opening, reason: reasonOf("sorting.AnswerOpen", reason)}
}

// AnswerJoin: the model says line belongs to the new task the batch's line opener opens, for reason. A zero part is a
// defect.
func AnswerJoin(line, opener LineID, reason Reason) Answer {
	return answerJoin{at: lineOf("sorting.AnswerJoin", line), opener: lineOf("sorting.AnswerJoin", opener),
		reason: reasonOf("sorting.AnswerJoin", reason)}
}

// AnswerNotTask: the model says line asks for no work, for reason. A zero part is a defect.
func AnswerNotTask(line LineID, reason Reason) Answer {
	return answerNotTask{at: lineOf("sorting.AnswerNotTask", line), reason: reasonOf("sorting.AnswerNotTask", reason)}
}

// AnswerUnsure: the model is not sure where line goes, and says why. A zero part is a defect.
func AnswerUnsure(line LineID, reason Reason) Answer {
	return answerUnsure{at: lineOf("sorting.AnswerUnsure", line), reason: reasonOf("sorting.AnswerUnsure", reason)}
}

// AnswerInvalid: the model's row for line did not hold. The zero LineID is a defect.
func AnswerInvalid(line LineID) Answer {
	return answerInvalid{at: lineOf("sorting.AnswerInvalid", line)}
}

func lineOf(op string, line LineID) LineID {
	var noLine LineID
	if line == noLine {
		defect.Raise(op, "the zero LineID")
	}
	return line
}

func reasonOf(op string, reason Reason) Reason {
	var noReason Reason
	if reason == noReason {
		defect.Raise(op, "the zero Reason")
	}
	return reason
}

func (answerAttach) answer()  {}
func (answerOpen) answer()    {}
func (answerJoin) answer()    {}
func (answerNotTask) answer() {}
func (answerUnsure) answer()  {}
func (answerInvalid) answer() {}

func (a answerAttach) line() LineID  { return a.at }
func (a answerOpen) line() LineID    { return a.at }
func (a answerJoin) line() LineID    { return a.at }
func (a answerNotTask) line() LineID { return a.at }
func (a answerUnsure) line() LineID  { return a.at }
func (a answerInvalid) line() LineID { return a.at }

// Answers are the rows of one model answer, in the order it gave them. The zero Answers is no answer at all: every
// offered line is then not sure.
type Answers struct{ answers []Answer }

// NewAnswers is the rows of one answer; a nil row is a defect.
func NewAnswers(list []Answer) Answers {
	if slices.Contains(list, nil) {
		defect.Raise("sorting.NewAnswers", "a nil Answer")
	}
	return Answers{answers: slices.Clone(list)}
}

// Doubt is why a line is not sure: the model said so (with its reason), or what it answered for the line does not
// hold: no row for it, two rows, a row that is no answer, or one that names a task, project or lane the batch did not
// offer (a join names a task the batch did not offer when the line it names opens none). The zero Doubt is nil; only
// Sort makes one.
type Doubt interface {
	Accept(v DoubtVisitor)
	doubt()
}

// DoubtVisitor is told why a line is not sure.
type DoubtVisitor interface {
	VisitModel(reason Reason)
	VisitMissing()
	VisitRepeated()
	VisitInvalid()
	VisitTaskNotOffered()
	VisitProjectNotOffered()
	VisitLaneNotOffered()
}

type doubtModel struct{ reason Reason }

// doubtKind is a doubt that holds nothing but its kind.
type doubtKind uint8

const (
	doubtMissing doubtKind = iota + 1
	doubtRepeated
	doubtInvalid
	doubtTask
	doubtProject
	doubtLane
)

func (d doubtModel) Accept(v DoubtVisitor) { v.VisitModel(d.reason) }

func (d doubtKind) Accept(v DoubtVisitor) {
	switch d {
	case doubtMissing:
		v.VisitMissing()
	case doubtRepeated:
		v.VisitRepeated()
	case doubtInvalid:
		v.VisitInvalid()
	case doubtTask:
		v.VisitTaskNotOffered()
	case doubtProject:
		v.VisitProjectNotOffered()
	case doubtLane:
		v.VisitLaneNotOffered()
	default:
		defect.Raise("sorting.Doubt.Accept", "an unknown doubt")
	}
}

func (doubtModel) doubt() {}
func (doubtKind) doubt()  {}

// SortingVisitor is told what one line became: attached to an open task, a new task, joined to the new task another
// line opens (which Sorted tells first), not a task, or not sure and why.
type SortingVisitor interface {
	VisitAttach(line LineID, task TaskRef, reason Reason)
	VisitOpen(line LineID, opening Opening, reason Reason)
	VisitJoin(line, opener LineID, reason Reason)
	VisitNotTask(line LineID, reason Reason)
	VisitUnsure(line LineID, doubt Doubt)
}

// Sorted is what every offered line became, in the offer's order. The zero Sorted is no sorting; only Sort makes one,
// and Accept raises a defect on it.
type Sorted struct{ sorted []lineSorting }

// lineSorting is one line's sorting: the answer that held for it, or the doubt it is not sure for.
type lineSorting struct {
	at     LineID
	answer Answer
	doubt  Doubt
}

// Sort decides what each line of offer becomes from answers. A line gets what its one row says when that row holds
// against the offer: a task it was offered, a new task in no project or an offered one and in no lane or an offered
// one, the new task another offered line opens, not a task, or the model's own doubt. Anything else is not sure, never
// dropped: no row for the line, two rows, a row that is no answer, a row naming a task, project or lane the batch did
// not offer, and a join to a line that opens no new task. Rows for lines the batch did not offer are ignored. The zero
// Offer is a defect.
func Sort(offer Offer, answers Answers) Sorted {
	offer.known("sorting.Sort")
	out := Sorted{sorted: make([]lineSorting, 0, len(offer.lines))}
	for _, line := range offer.lines {
		var rows []Answer
		for _, a := range answers.answers {
			if a.line() == line {
				rows = append(rows, a)
			}
		}
		switch len(rows) {
		case 0:
			out.sorted = append(out.sorted, lineSorting{at: line, doubt: doubtMissing})
		case 1:
			out.sorted = append(out.sorted, decide(offer, line, rows[0]))
		default:
			out.sorted = append(out.sorted, lineSorting{at: line, doubt: doubtRepeated})
		}
	}
	for i, l := range out.sorted {
		if j, ok := l.answer.(answerJoin); ok && !out.opens(j.opener) {
			out.sorted[i] = lineSorting{at: l.at, doubt: doubtTask}
		}
	}
	return out
}

// opens says the line opens a new task in s.
func (s Sorted) opens(line LineID) bool {
	return slices.ContainsFunc(s.sorted, func(l lineSorting) bool {
		_, open := l.answer.(answerOpen)
		return open && l.at == line
	})
}

// decide is line's sorting from its one row a.
func decide(offer Offer, line LineID, a Answer) lineSorting {
	var noProject Project
	var noLane Lane
	switch a := a.(type) {
	case answerAttach:
		if !slices.Contains(offer.tasks, a.task) {
			return lineSorting{at: line, doubt: doubtTask}
		}
	case answerOpen:
		if a.opening.project != noProject && !slices.Contains(offer.projects, a.opening.project) {
			return lineSorting{at: line, doubt: doubtProject}
		}
		if a.opening.lane != noLane && !slices.Contains(offer.lanes, a.opening.lane) {
			return lineSorting{at: line, doubt: doubtLane}
		}
	case answerUnsure:
		return lineSorting{at: line, doubt: doubtModel{reason: a.reason}}
	case answerInvalid:
		return lineSorting{at: line, doubt: doubtInvalid}
	}
	return lineSorting{at: line, answer: a}
}

// Accept tells v what each line became, in the offer's order but each new task before the lines that join it; the zero
// Sorted is a defect.
func (s Sorted) Accept(v SortingVisitor) {
	if s.sorted == nil {
		defect.Raise("sorting.Sorted.Accept", "the zero Sorted")
	}
	for _, l := range s.sorted {
		if _, join := l.answer.(answerJoin); !join {
			s.tell(v, l)
		}
	}
	for _, l := range s.sorted {
		if _, join := l.answer.(answerJoin); join {
			s.tell(v, l)
		}
	}
}

// tell tells v what the line l became.
func (Sorted) tell(v SortingVisitor, l lineSorting) {
	switch a := l.answer.(type) {
	case answerAttach:
		v.VisitAttach(l.at, a.task, a.reason)
	case answerOpen:
		v.VisitOpen(l.at, a.opening, a.reason)
	case answerJoin:
		v.VisitJoin(l.at, a.opener, a.reason)
	case answerNotTask:
		v.VisitNotTask(l.at, a.reason)
	case nil:
		v.VisitUnsure(l.at, l.doubt)
	default:
		defect.Raise("sorting.Sorted.Accept", "a line decided on an answer that is no sorting")
	}
}
