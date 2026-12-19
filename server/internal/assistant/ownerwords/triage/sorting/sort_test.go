package sorting_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords/triage/sorting"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
)

func line(t *testing.T, id string) sorting.LineID {
	t.Helper()
	return domaintest.Ok(t, sorting.ParseLineID(id))
}

func task(t *testing.T, id string) sorting.TaskRef {
	t.Helper()
	return domaintest.Ok(t, sorting.ParseTaskRef(id))
}

func reason(t *testing.T, why string) sorting.Reason {
	t.Helper()
	return domaintest.Ok(t, sorting.ParseReason(why))
}

func opening(t *testing.T, title, project, lane string) sorting.Opening {
	t.Helper()
	return domaintest.Ok(t, sorting.NewOpening(domaintest.Ok(t, sorting.ParseTitle(title)), sorting.ParseProject(project),
		sorting.ParseLane(lane)))
}

// offer is a batch of lines m1, m2, m3 offering the tasks t1 and t2, the project p1 and the lane s1.
func offer(t *testing.T) sorting.Offer {
	t.Helper()
	return domaintest.Ok(t, sorting.NewOffer(
		[]sorting.LineID{line(t, "m1"), line(t, "m2"), line(t, "m3")},
		[]sorting.TaskRef{task(t, "t1"), task(t, "t2")},
		[]sorting.Project{sorting.ParseProject("p1")},
		[]sorting.Lane{sorting.ParseLane("s1")}))
}

// told is what a Sorted tells, one entry a line, in the order told.
type told struct{ lines []entry }

// entry is one line's sorting: its kind and what it holds (the doubt's kind for a line not sure).
type entry struct {
	kind    string
	line    sorting.LineID
	task    sorting.TaskRef
	opener  sorting.LineID
	opening sorting.Opening
	reason  sorting.Reason
	doubt   string
}

func (w *told) VisitAttach(l sorting.LineID, x sorting.TaskRef, r sorting.Reason) {
	w.lines = append(w.lines, entry{kind: "attach", line: l, task: x, reason: r})
}

func (w *told) VisitOpen(l sorting.LineID, o sorting.Opening, r sorting.Reason) {
	w.lines = append(w.lines, entry{kind: "open", line: l, opening: o, reason: r})
}

func (w *told) VisitJoin(l, opener sorting.LineID, r sorting.Reason) {
	w.lines = append(w.lines, entry{kind: "join", line: l, opener: opener, reason: r})
}

func (w *told) VisitNotTask(l sorting.LineID, r sorting.Reason) {
	w.lines = append(w.lines, entry{kind: "not_task", line: l, reason: r})
}

func (w *told) VisitUnsure(l sorting.LineID, d sorting.Doubt) {
	why := doubtText{}
	d.Accept(&why)
	w.lines = append(w.lines, entry{kind: "unsure", line: l, doubt: why.text, reason: why.reason})
}

// openingParts is told an opening's parts, to check a defect.
type openingParts struct{}

func (openingParts) VisitOpening(sorting.Title, sorting.Project, sorting.Lane) {}

type doubtText struct {
	text   string
	reason sorting.Reason
}

func (d *doubtText) VisitModel(r sorting.Reason) { d.text, d.reason = "model", r }
func (d *doubtText) VisitMissing()               { d.text = "missing" }
func (d *doubtText) VisitRepeated()              { d.text = "repeated" }
func (d *doubtText) VisitInvalid()               { d.text = "invalid" }
func (d *doubtText) VisitTaskNotOffered()        { d.text = "task_not_offered" }
func (d *doubtText) VisitProjectNotOffered()     { d.text = "project_not_offered" }
func (d *doubtText) VisitLaneNotOffered()        { d.text = "lane_not_offered" }

// Every line of the offer gets exactly one sorting: what its one row says when that row holds against the offer, and
// not sure for every way it does not.
func TestSortDecidesEachLineFromItsOneRow(t *testing.T) {
	why, noContext := reason(t, "why"), reason(t, "no context")
	m1, m2, m3, m9 := line(t, "m1"), line(t, "m2"), line(t, "m3"), line(t, "m9")
	newWork, plain := opening(t, "New work", "p1", "s1"), opening(t, "New work", "", "")
	unsure := func(l sorting.LineID, doubt string) entry { return entry{kind: "unsure", line: l, doubt: doubt} }
	for _, tc := range []struct {
		name    string
		answers []sorting.Answer
		want    []entry
	}{
		{"each outcome that holds", []sorting.Answer{
			sorting.AnswerAttach(m1, task(t, "t2"), why),
			sorting.AnswerOpen(m2, newWork, why),
			sorting.AnswerNotTask(m3, why),
		}, []entry{{kind: "attach", line: m1, task: task(t, "t2"), reason: why}, {kind: "open", line: m2, opening: newWork, reason: why},
			{kind: "not_task", line: m3, reason: why}}},
		{"a new task in no project and no lane", []sorting.Answer{
			sorting.AnswerOpen(m1, plain, why), sorting.AnswerNotTask(m2, why), sorting.AnswerNotTask(m3, why),
		}, []entry{{kind: "open", line: m1, opening: plain, reason: why}, {kind: "not_task", line: m2, reason: why},
			{kind: "not_task", line: m3, reason: why}}},
		{"the model's own doubt keeps its reason", []sorting.Answer{
			sorting.AnswerUnsure(m1, noContext), sorting.AnswerNotTask(m2, why), sorting.AnswerNotTask(m3, why),
		}, []entry{{kind: "unsure", line: m1, doubt: "model", reason: noContext}, {kind: "not_task", line: m2, reason: why},
			{kind: "not_task", line: m3, reason: why}}},
		{"what does not hold is not sure, never dropped", []sorting.Answer{
			sorting.AnswerAttach(m1, task(t, "t9"), why),                  // a task not offered
			sorting.AnswerOpen(m2, opening(t, "New work", "p9", ""), why), // a project not offered
			sorting.AnswerOpen(m3, opening(t, "New work", "", "s9"), why), // a lane not offered
			sorting.AnswerAttach(m9, task(t, "t1"), why),                  // a line not offered: ignored
		}, []entry{unsure(m1, "task_not_offered"), unsure(m2, "project_not_offered"), unsure(m3, "lane_not_offered")}},
		{"no row, two rows, a row that is no answer", []sorting.Answer{
			sorting.AnswerNotTask(m2, why), sorting.AnswerAttach(m2, task(t, "t1"), why), sorting.AnswerInvalid(m3),
		}, []entry{unsure(m1, "missing"), unsure(m2, "repeated"), unsure(m3, "invalid")}},
		{"a line joins the new task an earlier line opens, told after it", []sorting.Answer{
			sorting.AnswerJoin(m1, m2, why), sorting.AnswerOpen(m2, plain, why), sorting.AnswerJoin(m3, m2, why),
		}, []entry{{kind: "open", line: m2, opening: plain, reason: why}, {kind: "join", line: m1, opener: m2, reason: why},
			{kind: "join", line: m3, opener: m2, reason: why}}},
		{"a join to a line that opens no task is not sure", []sorting.Answer{
			sorting.AnswerAttach(m1, task(t, "t1"), why),
			sorting.AnswerJoin(m2, m1, why), // m1 attaches: no new task
			sorting.AnswerJoin(m3, m3, why), // itself
		}, []entry{{kind: "attach", line: m1, task: task(t, "t1"), reason: why}, unsure(m2, "task_not_offered"), unsure(m3, "task_not_offered")}},
		{"no answer at all", nil, []entry{unsure(m1, "missing"), unsure(m2, "missing"), unsure(m3, "missing")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got told
			sorting.Sort(offer(t), sorting.NewAnswers(tc.answers)).Accept(&got)
			if !slices.Equal(got.lines, tc.want) {
				t.Errorf("got\n%+v\nwant\n%+v", got.lines, tc.want)
			}
		})
	}
}

func TestNewOfferRefusesWhatIsNoBatch(t *testing.T) {
	var noTask sorting.TaskRef
	var noLine sorting.LineID
	for _, tc := range []struct {
		name  string
		lines []sorting.LineID
		tasks []sorting.TaskRef
		lanes []sorting.Lane
		want  string
	}{
		{"no line", nil, nil, nil, "invalid sorting.offer.no_line lines"},
		{"a line twice", []sorting.LineID{line(t, "m1"), line(t, "m2"), line(t, "m1")}, nil, nil, "invalid sorting.offer.line_twice lines"},
		{"the zero line", []sorting.LineID{line(t, "m1"), noLine}, nil, nil, "invalid sorting.offer.zero_line lines"},
		{"the zero task", []sorting.LineID{line(t, "m1")}, []sorting.TaskRef{noTask}, nil, "invalid sorting.offer.zero_task tasks"},
		{"no lane named as one", []sorting.LineID{line(t, "m1")}, nil, []sorting.Lane{sorting.ParseLane("")}, "invalid sorting.offer.zero_lane lanes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := domaintest.Fails(t, sorting.NewOffer(tc.lines, tc.tasks, nil, tc.lanes)); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTheValuesHoldTheirLimits(t *testing.T) {
	for _, tc := range []struct {
		name, got, want string
	}{
		{"a title with a line break", domaintest.Fails(t, sorting.ParseTitle("one\ntwo")), "invalid sorting.title.line_break title"},
		{"a title too long", domaintest.Fails(t, sorting.ParseTitle(strings.Repeat("字", 121))), "invalid sorting.title.too_long title"},
		{"a reason too long", domaintest.Fails(t, sorting.ParseReason(strings.Repeat("x", 1001))), "invalid sorting.reason.too_long reason"},
		{"a task id too long", domaintest.Fails(t, sorting.ParseTaskRef(strings.Repeat("x", 201))), "invalid sorting.task.too_long task"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, tc.got, tc.want)
		}
	}
	domaintest.Ok(t, sorting.ParseTitle(strings.Repeat("字", 120)))
	domaintest.Ok(t, sorting.ParseReason(strings.Repeat("x", 1000)))
	domaintest.Ok(t, sorting.ParseTaskRef(strings.Repeat("x", 200)))
}

func TestTheZeroValuesAreDefects(t *testing.T) {
	var noOffer sorting.Offer
	var noTask sorting.TaskRef
	var noOpening sorting.Opening
	var noSorted sorting.Sorted
	var noLine sorting.LineID
	why := reason(t, "why")
	for name, call := range map[string]func(){
		"Sort of the zero Offer":       func() { sorting.Sort(noOffer, sorting.NewAnswers(nil)) },
		"AnswerAttach of no task":      func() { sorting.AnswerAttach(line(t, "m1"), noTask, why) },
		"AnswerOpen of no opening":     func() { sorting.AnswerOpen(line(t, "m1"), noOpening, why) },
		"AnswerJoin of no opener":      func() { sorting.AnswerJoin(line(t, "m1"), noLine, why) },
		"AnswerNotTask of no line":     func() { sorting.AnswerNotTask(noLine, why) },
		"NewAnswers with a nil answer": func() { sorting.NewAnswers([]sorting.Answer{nil}) },
		"Accept of the zero Sorted":    func() { noSorted.Accept(&told{}) },
		"Accept of the zero Opening":   func() { noOpening.Accept(openingParts{}) },
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("no defect")
				}
			}()
			call()
		})
	}
}
