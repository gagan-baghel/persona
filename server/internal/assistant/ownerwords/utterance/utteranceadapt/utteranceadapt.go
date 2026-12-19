package utteranceadapt

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords/utterance"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/wireids"
)

// defaultLimit is a page's size when the reader names none.
const defaultLimit = 100

// The triage's verdicts as owner_utterances stores them: task:<id>, new:<id>, not_task, unsure.
const (
	storedTask    = "task:"
	storedNewTask = "new:"
	storedNotTask = "not_task"
	storedUnsure  = "unsure"
)

// The channels, sources and states as owner_utterances stores them (the port's own words).
const (
	storedPersona  = string(modapi.OwnerUtteranceChannelPersona)
	storedTerminal = string(modapi.OwnerUtteranceChannelTerminal)
	storedOwnerApp = string(modapi.OwnerUtteranceSourceOwnerApp)
	storedTyped    = string(modapi.OwnerUtteranceSourceOwnerTyped)
	storedPending  = string(modapi.OwnerUtteranceStatePending)
	storedSorted   = string(modapi.OwnerUtteranceStateSorted)
	storedNotOwner = string(modapi.OwnerUtteranceStateNotOwner)
)

// Record is one row of owner_utterances as plain data (db.OwnerUtteranceRow holds the same): where and when the line
// arrived, its channel and source, the words (likely secrets masked), the context a triage reads, the evidence as a
// JSON object, and how a triage and the owner sorted it (Triage and Corrected: task:<id>, new:<id>, not_task, unsure).
type Record struct {
	ID                                     int64
	At                                     time.Time
	Channel, Source                        string
	Machine, Session, Item                 string
	TabTitle, Directory, ConversationTitle string
	Text                                   string
	Reply                                  string // a terminal line's: the end of the Agent's reply before it
	Evidence                               json.RawMessage
	State                                  string
	Triage, Reason, Model                  string
	PromptVersion                          int
	TriagedAt                              time.Time
	Corrected                              string
	CorrectedAt                            time.Time
}

// Arrival is the line r as a pending row, with the evidence e the source rule saw, once utterance takes it as a line
// (utterance.Arrival): a place, a time, a known channel and source, and words. Otherwise it says every part utterance
// refuses, as modapi.ErrOwnerUtteranceInvalid. r's ID and triage are not read.
func Arrival(r Record, e modapi.OwnerUtteranceEvidence) (Record, error) {
	b, f := outcome.Unpack(arrival(r))
	if f != nil {
		return Record{}, failError("owner utterance", f)
	}
	a, af := outcome.Unpack(b.Build())
	if af != nil {
		return Record{}, failError("owner utterance", af)
	}
	row := Record{TabTitle: r.TabTitle, Directory: r.Directory, ConversationTitle: r.ConversationTitle, Reply: r.Reply,
		Evidence: evidenceJSON(e), State: storedPending}
	w := arrivalRow{row: &row}
	a.Accept(&w)
	return row, nil
}

// arrival is the builder r fills, up to its last stage.
func arrival(r Record) outcome.Of[utterance.ArrivalBuilder, fail.Fail] {
	return outcome.Then(agentref.ParseRef(r.Machine, r.Session), func(ref agentref.Ref) outcome.Of[utterance.ArrivalBuilder, utterance.Fail] {
		var out outcome.Of[utterance.ArrivalBuilder, utterance.Fail]
		item, itf := outcome.Unpack(utterance.ParseItemID(r.Item))
		if itf != nil {
			return out.Err(itf)
		}
		place, pf := outcome.Unpack(utterance.NewPlace(ref, item))
		if pf != nil {
			return out.Err(pf)
		}
		words, wf := outcome.Unpack(utterance.ParseWords(r.Text))
		if wf != nil {
			return out.Err(wf)
		}
		// an unknown channel or source is left a zero value, which Build refuses with the rest
		return out.Ok(utterance.NewArrivalBuilder(place).At(instant.At(r.At)).
			Channel(channelOf(modapi.OwnerUtteranceChannel(r.Channel))).Source(sourceOf(modapi.OwnerUtteranceSource(r.Source))).
			Words(words))
	})
}

// channelOf is the channel c names; the zero Channel for one this version does not know.
func channelOf(c modapi.OwnerUtteranceChannel) utterance.Channel {
	switch c {
	case modapi.OwnerUtteranceChannelPersona:
		return utterance.ChannelPersona()
	case modapi.OwnerUtteranceChannelTerminal:
		return utterance.ChannelTerminal()
	}
	var none utterance.Channel
	return none
}

// sourceOf is the source s names; the zero Source for one this version does not know.
func sourceOf(s modapi.OwnerUtteranceSource) utterance.Source {
	switch s {
	case modapi.OwnerUtteranceSourceOwnerApp:
		return utterance.SourceOwnerApp()
	case modapi.OwnerUtteranceSourceOwnerTyped:
		return utterance.SourceOwnerTyped()
	}
	var none utterance.Source
	return none
}

// arrivalRow writes the line it is told into row.
type arrivalRow struct{ row *Record }

func (w *arrivalRow) VisitArrival(place utterance.Place, at instant.Instant) {
	place.Accept(w)
	w.row.At = time.Unix(0, at.Wire()).UTC()
}

func (w *arrivalRow) VisitPlace(session agentref.Ref, item utterance.ItemID) {
	session.Accept(w)
	w.row.Item = item.Wire()
}

func (w *arrivalRow) VisitRef(machine agentref.MachineID, session agentref.SessionID) {
	w.row.Machine, w.row.Session = machine.Wire(), session.Wire()
}

func (w *arrivalRow) VisitChannel(c utterance.Channel) { c.Accept(w) }
func (w *arrivalRow) VisitPersona()                    { w.row.Channel = storedPersona }
func (w *arrivalRow) VisitTerminal()                   { w.row.Channel = storedTerminal }
func (w *arrivalRow) VisitSource(s utterance.Source)   { s.Accept(w) }
func (w *arrivalRow) VisitOwnerApp()                   { w.row.Source = storedOwnerApp }
func (w *arrivalRow) VisitOwnerTyped()                 { w.row.Source = storedTyped }
func (w *arrivalRow) VisitWords(words utterance.Words) { w.row.Text = words.Wire() }

// evidenceRecord is the evidence as owner_utterances keeps it (a JSON object).
type evidenceRecord struct {
	Rule        string `json:"rule,omitempty"`
	Route       string `json:"route,omitempty"`
	Principal   string `json:"principal,omitempty"`
	ClientMsgID string `json:"client_msg_id,omitempty"`
	Backfill    bool   `json:"backfill,omitempty"`
}

func evidenceJSON(e modapi.OwnerUtteranceEvidence) json.RawMessage {
	b, _ := json.Marshal(evidenceRecord{Rule: string(e.Rule), Route: e.Route, Principal: e.Principal,
		ClientMsgID: string(e.ClientMsgID), Backfill: e.Backfill})
	return b
}

func evidenceOf(raw json.RawMessage) modapi.OwnerUtteranceEvidence {
	var r evidenceRecord
	_ = json.Unmarshal(raw, &r) // a malformed object reads as none: the table's check keeps it an object
	return modapi.OwnerUtteranceEvidence{Rule: modapi.OwnerUtteranceRule(r.Rule), Route: r.Route, Principal: r.Principal,
		ClientMsgID: wireids.ClientMsgID(r.ClientMsgID), Backfill: r.Backfill}
}

// Query is q once utterance takes it: a window it takes (utterance.NewWindow), a page size of 1 to 500 (100 when q
// names none), and sources and states this version knows; the cursor is the caller's to read. Anything else is
// modapi.ErrOwnerUtteranceInvalid.
func Query(q modapi.OwnerUtteranceQuery) (modapi.OwnerUtteranceQuery, error) {
	if _, f := outcome.Unpack(utterance.NewWindow(instant.At(q.Since), instant.At(q.Until))); f != nil {
		return modapi.OwnerUtteranceQuery{}, failError("window", f)
	}
	size := q.Limit
	if size == 0 {
		size = defaultLimit
	}
	limit, lf := outcome.Unpack(utterance.ParseLimit(size))
	if lf != nil {
		return modapi.OwnerUtteranceQuery{}, failError("limit", lf)
	}
	for _, s := range q.Sources {
		var none utterance.Source
		if sourceOf(s) == none {
			return modapi.OwnerUtteranceQuery{}, fmt.Errorf("%w: unknown source %q", modapi.ErrOwnerUtteranceInvalid, s)
		}
	}
	for _, s := range q.States {
		switch s {
		case modapi.OwnerUtteranceStatePending, modapi.OwnerUtteranceStateSorted, modapi.OwnerUtteranceStateNotOwner:
		default:
			return modapi.OwnerUtteranceQuery{}, fmt.Errorf("%w: unknown state %q", modapi.ErrOwnerUtteranceInvalid, s)
		}
	}
	q.Since, q.Until, q.Limit = q.Since.UTC(), q.Until.UTC(), limit.Wire()
	return q, nil
}

// Utterance is a stored row as the port hands it out.
func Utterance(r Record) modapi.OwnerUtterance {
	u := modapi.OwnerUtterance{
		ID: modapi.OwnerUtteranceID(strconv.FormatInt(r.ID, 10)), At: r.At, Channel: modapi.OwnerUtteranceChannel(r.Channel),
		Machine: wireids.MachineID(r.Machine), Session: wireids.SessionID(r.Session), Item: modapi.OwnerUtteranceItem(r.Item),
		TabTitle: r.TabTitle, Directory: r.Directory, ConversationTitle: r.ConversationTitle, Text: r.Text,
		Source: modapi.OwnerUtteranceSource(r.Source), Evidence: evidenceOf(r.Evidence), State: modapi.OwnerUtteranceState(r.State),
		Reason: r.Reason, Model: r.Model, PromptVersion: r.PromptVersion, TriagedAt: r.TriagedAt, CorrectedAt: r.CorrectedAt,
	}
	u.Verdict, u.Task = verdictOf(r.Triage)
	if r.State == storedNotOwner {
		u.Verdict = modapi.OwnerUtteranceVerdictNotOwner
	}
	u.Correction, u.CorrectionTask = verdictOf(r.Corrected)
	return u
}

// verdictOf is a stored verdict ("" for none).
func verdictOf(stored string) (modapi.OwnerUtteranceVerdict, assistantwire.TaskID) {
	switch {
	case strings.HasPrefix(stored, storedTask):
		return modapi.OwnerUtteranceVerdictTask, assistantwire.TaskID(strings.TrimPrefix(stored, storedTask))
	case strings.HasPrefix(stored, storedNewTask):
		return modapi.OwnerUtteranceVerdictNewTask, assistantwire.TaskID(strings.TrimPrefix(stored, storedNewTask))
	case stored == storedNotTask:
		return modapi.OwnerUtteranceVerdictNotTask, ""
	case stored == storedUnsure:
		return modapi.OwnerUtteranceVerdictUnsure, ""
	}
	return "", ""
}

// Triage is s as owner_utterances stores it, once utterance takes it as a triage (utterance.NewTriage): a verdict this
// version knows (with the task it names for task and new_task), a reason, a model and a prompt version; anything else
// is modapi.ErrOwnerUtteranceInvalid. The record holds the line's ID, its new State, Triage ("" for not_owner), Reason,
// Model and PromptVersion; when it was made is the caller's to set.
func Triage(s modapi.OwnerUtteranceSort) (Record, error) {
	id, err := strconv.ParseInt(string(s.ID), 10, 64)
	if err != nil || id <= 0 {
		return Record{}, fmt.Errorf("%w: not an utterance id %q", modapi.ErrOwnerUtteranceInvalid, s.ID)
	}
	verdict, known, vf := verdictFor(s)
	if !known {
		return Record{}, fmt.Errorf("%w: unknown verdict %q", modapi.ErrOwnerUtteranceInvalid, s.Verdict)
	}
	if vf != nil {
		return Record{}, failError("verdict", vf)
	}
	reason, rf := outcome.Unpack(utterance.ParseReason(s.Reason))
	model, mf := outcome.Unpack(utterance.ParseModel(s.Model))
	prompt, pf := outcome.Unpack(utterance.ParsePromptVersion(s.PromptVersion))
	for _, f := range []utterance.Fail{rf, mf, pf} {
		if f != nil {
			return Record{}, failError("triage", f)
		}
	}
	t, tf := outcome.Unpack(utterance.NewTriage(verdict, reason, model, prompt))
	if tf != nil {
		return Record{}, failError("triage", tf)
	}
	out := Record{ID: id}
	w := triageRow{row: &out}
	t.Accept(&w)
	return out, nil
}

// Correction is the owner's correction c as owner_utterances stores it (Record's ID and Corrected), once utterance
// takes its verdict: task or new_task with the task it names, or not_task without one. Unsure and not_owner are no
// correction (the owner knows where their words go); they and every part utterance refuses are
// modapi.ErrOwnerUtteranceInvalid.
func Correction(c modapi.OwnerUtteranceCorrection) (Record, error) {
	id, err := strconv.ParseInt(string(c.ID), 10, 64)
	if err != nil || id <= 0 {
		return Record{}, fmt.Errorf("%w: not an utterance id %q", modapi.ErrOwnerUtteranceInvalid, c.ID)
	}
	switch {
	case c.Verdict == modapi.OwnerUtteranceVerdictNotTask && c.Task != "":
		return Record{}, fmt.Errorf("%w: not a task names no task", modapi.ErrOwnerUtteranceInvalid)
	case c.Verdict != modapi.OwnerUtteranceVerdictTask && c.Verdict != modapi.OwnerUtteranceVerdictNewTask &&
		c.Verdict != modapi.OwnerUtteranceVerdictNotTask:
		return Record{}, fmt.Errorf("%w: %q is no correction", modapi.ErrOwnerUtteranceInvalid, c.Verdict)
	}
	verdict, _, vf := verdictFor(modapi.OwnerUtteranceSort{Verdict: c.Verdict, Task: c.Task})
	if vf != nil {
		return Record{}, failError("correction", vf)
	}
	out := Record{ID: id}
	verdict.Accept(&correctionRow{row: &out})
	return out, nil
}

// correctionRow writes the verdict it is told into row as the owner's correction.
type correctionRow struct{ row *Record }

func (w *correctionRow) VisitTask(task utterance.TaskRef) { w.row.Corrected = storedTask + task.Wire() }
func (w *correctionRow) VisitNewTask(task utterance.TaskRef) {
	w.row.Corrected = storedNewTask + task.Wire()
}
func (w *correctionRow) VisitNotTask()  { w.row.Corrected = storedNotTask }
func (w *correctionRow) VisitUnsure()   { w.row.Corrected = storedUnsure }
func (w *correctionRow) VisitNotOwner() {}

// verdictFor is the verdict s names, with its task for task and new_task; known is false for a verdict this version
// does not know, and the failure says why a task does not parse.
func verdictFor(s modapi.OwnerUtteranceSort) (verdict utterance.Verdict, known bool, f utterance.Fail) {
	switch s.Verdict {
	case modapi.OwnerUtteranceVerdictTask, modapi.OwnerUtteranceVerdictNewTask:
		task, tf := outcome.Unpack(utterance.ParseTaskRef(string(s.Task)))
		if tf != nil {
			return nil, true, tf
		}
		if s.Verdict == modapi.OwnerUtteranceVerdictTask {
			return utterance.VerdictTask(task), true, nil
		}
		return utterance.VerdictNewTask(task), true, nil
	case modapi.OwnerUtteranceVerdictNotTask:
		return utterance.VerdictNotTask(), true, nil
	case modapi.OwnerUtteranceVerdictUnsure:
		return utterance.VerdictUnsure(), true, nil
	case modapi.OwnerUtteranceVerdictNotOwner:
		return utterance.VerdictNotOwner(), true, nil
	}
	return nil, false, nil
}

// triageRow writes the triage it is told into row.
type triageRow struct{ row *Record }

func (w *triageRow) VisitTriage(verdict utterance.Verdict, reason utterance.Reason, model utterance.Model, prompt utterance.PromptVersion) {
	verdict.Accept(w)
	w.row.Reason, w.row.Model, w.row.PromptVersion = reason.Wire(), model.Wire(), prompt.Wire()
}

func (w *triageRow) VisitState(state utterance.State) { state.Accept(w) }
func (w *triageRow) VisitPending()                    { w.row.State = storedPending }
func (w *triageRow) VisitSorted()                     { w.row.State = storedSorted }
func (w *triageRow) VisitTask(task utterance.TaskRef) { w.row.Triage = storedTask + task.Wire() }
func (w *triageRow) VisitNewTask(task utterance.TaskRef) {
	w.row.Triage = storedNewTask + task.Wire()
}
func (w *triageRow) VisitNotTask() { w.row.Triage = storedNotTask }
func (w *triageRow) VisitUnsure()  { w.row.Triage = storedUnsure }

// VisitNotOwner is both the verdict and the state it leaves: the line keeps no verdict of its own.
func (w *triageRow) VisitNotOwner() { w.row.State, w.row.Triage = storedNotOwner, "" }

// failError is f as an error that says what of what was refused, wrapping modapi.ErrOwnerUtteranceInvalid.
func failError(what string, f fail.Fail) error {
	var parts failParts
	f.Accept(&parts)
	if len(parts.parts) == 0 {
		return fmt.Errorf("%w: %s", modapi.ErrOwnerUtteranceInvalid, what)
	}
	return fmt.Errorf("%w: %s: %s", modapi.ErrOwnerUtteranceInvalid, what, strings.Join(parts.parts, "; "))
}

// failParts collects what a failure says, for an error's text.
type failParts struct{ parts []string }

func (c *failParts) VisitInvalid(code fail.Code, part fail.Part) {
	c.parts = append(c.parts, part.Wire()+": "+code.Wire())
}
func (c *failParts) VisitRefused(code fail.Code)  { c.parts = append(c.parts, code.Wire()) }
func (c *failParts) VisitMissing(code fail.Code)  { c.parts = append(c.parts, code.Wire()) }
func (c *failParts) VisitConflict(code fail.Code) { c.parts = append(c.parts, code.Wire()) }
