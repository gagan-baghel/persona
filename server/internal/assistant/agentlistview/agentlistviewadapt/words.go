package agentlistviewadapt

import (
	"errors"

	"github.com/nwverse/persona/server/internal/assistant/agentlistview"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

var (
	errGrouping = errors.New("grouping must be one of repo, space, todo, state, machine, app, recent or direction")
	errOrder    = errors.New("sort must be one of priority, updated or structural")
	errRowStyle = errors.New("row_style must be one of avatar, compact, cards or list")
)

// Grouping is raw written back as the grouping it names; an error for any other word, "" included.
func Grouping(raw assistantwire.AgentsGrouping) (assistantwire.AgentsGrouping, error) {
	g, f := outcome.Unpack(agentlistview.ParseGrouping(string(raw)))
	if f != nil {
		return "", errGrouping
	}
	var w words
	g.Accept(&w)
	return assistantwire.AgentsGrouping(w.word), nil
}

// Order is the sort raw names, with the older switch on for the updated sort only; an error for any other word, ""
// included.
func Order(raw assistantwire.AgentsSort) (assistantwire.AgentsOrder, error) {
	o, f := outcome.Unpack(agentlistview.ParseOrder(string(raw)))
	if f != nil {
		return assistantwire.AgentsOrder{}, errOrder
	}
	return orderOf(o), nil
}

// RowStyle is raw written back as the row style it names; an error for any other word, "" included.
func RowStyle(raw assistantwire.AgentsRowStyle) (assistantwire.AgentsRowStyle, error) {
	r, f := outcome.Unpack(agentlistview.ParseRowStyle(string(raw)))
	if f != nil {
		return "", errRowStyle
	}
	var w words
	r.Accept(&w)
	return assistantwire.AgentsRowStyle(w.word), nil
}

// OrderOfActivity is the sort the older sort_by_activity switch stands for: updated when on, the default priority when
// off. Off is not structural (#21940): a web on a hub without a sort wrote off when its user picked Priority, and
// priority is what anyone who never chose sees, so structural is only ever an explicit choice.
func OrderOfActivity(on bool) assistantwire.AgentsOrder {
	if on {
		return orderOf(agentlistview.OrderUpdated())
	}
	return orderOf(agentlistview.OrderPriority())
}

func orderOf(o agentlistview.Order) assistantwire.AgentsOrder {
	var w words
	o.Accept(&w)
	return assistantwire.AgentsOrder{Sort: assistantwire.AgentsSort(w.word), SortByActivity: o.ReadsAsActivity()}
}

// words is told a grouping or an order and keeps its word.
type words struct{ word string }

func (w *words) VisitRepo()       { w.word = "repo" }
func (w *words) VisitSpace()      { w.word = "space" }
func (w *words) VisitTodo()       { w.word = "todo" }
func (w *words) VisitState()      { w.word = "state" }
func (w *words) VisitMachine()    { w.word = "machine" }
func (w *words) VisitApp()        { w.word = "app" }
func (w *words) VisitRecent()     { w.word = "recent" }
func (w *words) VisitDirection()  { w.word = "direction" }
func (w *words) VisitPriority()   { w.word = "priority" }
func (w *words) VisitUpdated()    { w.word = "updated" }
func (w *words) VisitStructural() { w.word = "structural" }
func (w *words) VisitAvatar()     { w.word = "avatar" }
func (w *words) VisitCompact()    { w.word = "compact" }
func (w *words) VisitCards()      { w.word = "cards" }
func (w *words) VisitList()       { w.word = "list" }
