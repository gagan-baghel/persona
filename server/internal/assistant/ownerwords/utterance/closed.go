package utterance

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// Channel is where the owner wrote a line: persona (a Persona conversation, or a message the app sent an Agent) or
// terminal (typed into an Agent's session at a computer). The zero Channel is no channel; only its constructors make
// one, and Accept raises a defect on it.
type Channel struct{ channel uint8 }

// ChannelPersona is a Persona conversation, or a message the owner's app sent an Agent.
func ChannelPersona() Channel { return Channel{channel: 1} }

// ChannelTerminal is a line typed into an Agent's session at a computer.
func ChannelTerminal() Channel { return Channel{channel: 2} }

// ChannelVisitor is told which channel it is.
type ChannelVisitor interface {
	VisitPersona()
	VisitTerminal()
}

// Accept tells v which channel it is; the zero Channel is a defect.
func (c Channel) Accept(v ChannelVisitor) {
	switch c.channel {
	case 1:
		v.VisitPersona()
	case 2:
		v.VisitTerminal()
	default:
		defect.Raise("utterance.Channel.Accept", "the zero Channel")
	}
}

// Source is what says a line is the owner's (the categories of #22324's source rule that are the owner's own): owner
// app (their own app sent it, by the hub's record of the sending device) or owner typed (typed at a computer, with no
// evidence of another sender). The zero Source is no source; only its constructors make one, and Accept raises a
// defect on it.
type Source struct{ source uint8 }

// SourceOwnerApp is a line the owner's own app sent.
func SourceOwnerApp() Source { return Source{source: 1} }

// SourceOwnerTyped is a line typed at a computer that no record gives another sender.
func SourceOwnerTyped() Source { return Source{source: 2} }

// SourceVisitor is told which source it is.
type SourceVisitor interface {
	VisitOwnerApp()
	VisitOwnerTyped()
}

// Accept tells v which source it is; the zero Source is a defect.
func (x Source) Accept(v SourceVisitor) {
	switch x.source {
	case 1:
		v.VisitOwnerApp()
	case 2:
		v.VisitOwnerTyped()
	default:
		defect.Raise("utterance.Source.Accept", "the zero Source")
	}
}

// Verdict is what a triage made of a line: it belongs to a task, it opened a new task, it is not a task, the triage is
// not sure, or it is not the owner's words after all. The zero Verdict is nil; only its constructors make one.
type Verdict interface {
	Accept(v VerdictVisitor)
	verdict()
}

// VerdictVisitor is told which verdict it is, with what it holds.
type VerdictVisitor interface {
	VisitTask(task TaskRef)
	VisitNewTask(task TaskRef)
	VisitNotTask()
	VisitUnsure()
	VisitNotOwner()
}

// verdictTask is the task verdict, with its task.
type verdictTask struct{ task TaskRef }

// verdictNewTask is the new task verdict, with its task.
type verdictNewTask struct{ task TaskRef }

// verdictNotTask is the not task verdict.
type verdictNotTask struct{}

// verdictUnsure is the unsure verdict.
type verdictUnsure struct{}

// verdictNotOwner is the not owner verdict.
type verdictNotOwner struct{}

// VerdictTask: the line belongs to task; no task is a defect.
func VerdictTask(task TaskRef) Verdict {
	var noTaskRef TaskRef
	if task == noTaskRef {
		defect.Raise("utterance.VerdictTask", "the zero TaskRef")
	}
	return verdictTask{task: task}
}

// VerdictNewTask: the line opened task, new until the owner has seen it; no task is a defect.
func VerdictNewTask(task TaskRef) Verdict {
	var noTaskRef TaskRef
	if task == noTaskRef {
		defect.Raise("utterance.VerdictNewTask", "the zero TaskRef")
	}
	return verdictNewTask{task: task}
}

// VerdictNotTask: the line asks for no work.
func VerdictNotTask() Verdict { return verdictNotTask{} }

// VerdictUnsure: the triage could not tell; the owner is asked.
func VerdictUnsure() Verdict { return verdictUnsure{} }

// VerdictNotOwner: the line reads as another sender's after all, which the source rule did not see.
func VerdictNotOwner() Verdict { return verdictNotOwner{} }

func (x verdictTask) Accept(v VerdictVisitor)    { v.VisitTask(x.task) }
func (x verdictNewTask) Accept(v VerdictVisitor) { v.VisitNewTask(x.task) }
func (verdictNotTask) Accept(v VerdictVisitor)   { v.VisitNotTask() }
func (verdictUnsure) Accept(v VerdictVisitor)    { v.VisitUnsure() }
func (verdictNotOwner) Accept(v VerdictVisitor)  { v.VisitNotOwner() }
func (verdictTask) verdict()                     {}
func (verdictNewTask) verdict()                  {}
func (verdictNotTask) verdict()                  {}
func (verdictUnsure) verdict()                   {}
func (verdictNotOwner) verdict()                 {}

// State is where a line stands in the queue: pending (no triage yet), sorted (a triage gave it a verdict) or not owner
// (a triage found it is not the owner's words). The zero State is no state; only its constructors make one, and Accept
// raises a defect on it.
type State struct{ state uint8 }

// StatePending is a line no triage has sorted yet.
func StatePending() State { return State{state: 1} }

// StateSorted is a line a triage gave a verdict.
func StateSorted() State { return State{state: 2} }

// StateNotOwner is a line a triage found is not the owner's words.
func StateNotOwner() State { return State{state: 3} }

// StateVisitor is told which state it is.
type StateVisitor interface {
	VisitPending()
	VisitSorted()
	VisitNotOwner()
}

// Accept tells v which state it is; the zero State is a defect.
func (x State) Accept(v StateVisitor) {
	switch x.state {
	case 1:
		v.VisitPending()
	case 2:
		v.VisitSorted()
	case 3:
		v.VisitNotOwner()
	default:
		defect.Raise("utterance.State.Accept", "the zero State")
	}
}
