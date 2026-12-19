package utterance

import (
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Triage is what a triage made of a line: its verdict, why, and the model and prompt version that made it, so a later
// run or the owner can tell which judgement they look at. A verdict of not owner moves the line to that state; every
// other verdict sorts it. The zero Triage is no triage; NewTriage never makes one, and Accept raises a defect on it.
type Triage struct {
	verdict Verdict
	reason  Reason
	model   Model
	prompt  PromptVersion
}

// TriageVisitor is told the verdict with its reason, model and prompt version, then the state it leaves the line in.
type TriageVisitor interface {
	VisitTriage(verdict Verdict, reason Reason, model Model, prompt PromptVersion)
	VisitState(state State)
}

// NewTriage is verdict with its reason, model and prompt version; a part that is no value is invalid.
func NewTriage(verdict Verdict, reason Reason, model Model, prompt PromptVersion) (out outcome.Of[Triage, Fail]) {
	var noReason Reason
	var noModel Model
	var noPrompt PromptVersion
	var parts []fail.Invalid
	parts = wrong(parts, verdict != nil, "utterance.triage.no_verdict", "verdict")
	parts = wrong(parts, reason != noReason, "utterance.triage.no_reason", "reason")
	parts = wrong(parts, model != noModel, "utterance.triage.no_model", "model")
	parts = wrong(parts, prompt != noPrompt, "utterance.triage.no_prompt", "prompt")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Triage{verdict: verdict, reason: reason, model: model, prompt: prompt})
}

// Accept tells v the verdict with its reason, model and prompt version, then the state it leaves the line in: not
// owner for that verdict, sorted for every other; the zero Triage is a defect.
func (t Triage) Accept(v TriageVisitor) {
	if t.verdict == nil {
		defect.Raise("utterance.Triage.Accept", "the zero Triage")
	}
	v.VisitTriage(t.verdict, t.reason, t.model, t.prompt)
	if _, notOwner := t.verdict.(verdictNotOwner); notOwner {
		v.VisitState(StateNotOwner())
		return
	}
	v.VisitState(StateSorted())
}

// Window is the stretch of time a reader asks for: from since, up to but not including until. The zero Window is no
// window; NewWindow never makes one, and Accept raises a defect on it.
type Window struct {
	since instant.Instant
	until instant.Instant
}

// WindowVisitor is told where a window starts and where it ends.
type WindowVisitor interface {
	VisitWindow(since, until instant.Instant)
}

// NewWindow is [since, until); an unknown end, or an until not after since, is invalid. A reader names both ends, so
// the same question reads the same lines again.
func NewWindow(since, until instant.Instant) (out outcome.Of[Window, Fail]) {
	var parts []fail.Invalid
	parts = wrong(parts, since.Known(), "utterance.window.no_since", "since")
	parts = wrong(parts, until.Known(), "utterance.window.no_until", "until")
	if len(parts) == 0 {
		parts = wrong(parts, since.Before(until), "utterance.window.empty", "until")
	}
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Window{since: since, until: until})
}

// Accept tells v where the window starts and ends; the zero Window is a defect.
func (w Window) Accept(v WindowVisitor) {
	if w == (Window{}) {
		defect.Raise("utterance.Window.Accept", "the zero Window")
	}
	v.VisitWindow(w.since, w.until)
}
