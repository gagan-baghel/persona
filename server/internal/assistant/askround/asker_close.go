package askround

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// This file is the asking conversation's side of #18759, as pure decisions over values the root reads: which question
// a close may claim, whether the owner must confirm first, what a close that ran comes to, and the context mark that
// tells the root's edit path the close was the asker's own. No type here is a record: an exported struct with exported
// fields would count against the domain rules, and the root already owns the ask_todos record.

// Asker-close card sources: the ledger sources that make a question one the asking conversation may never close on its
// own judgment (the same strings card_layers.go keeps, named here so this package reads no root code).
const (
	cardSourceIrreversible = "decision_irreversible"
	cardSourcePlanMoney    = "plan_money"
	cardSourceOutward      = "decision_outward"
)

// Irreversible: the question was asked as one that cannot be undone (its deadline said so, or why it needs the owner:
// irreversible, money spent, something others see). The asking conversation never closes such a to-do on its own
// judgment; the owner confirms (#18759). A question that said nothing either way is not counted as one.
func Irreversible(deadline time.Time, reversible bool, cardSource string) bool {
	if !deadline.IsZero() && !reversible {
		return true
	}
	switch cardSource {
	case cardSourceIrreversible, cardSourcePlanMoney, cardSourceOutward:
		return true
	}
	return false
}

// AskerToJudge is the session whose snapshot marks a question its own to judge: none once its asker closed it and the
// owner reopened it (the owner wants it back; an old answer in the chat no longer closes it on its own).
func AskerToJudge(sessionID string, askerClosedAt time.Time) string {
	if !askerClosedAt.IsZero() {
		return ""
	}
	return sessionID
}

// CloseMark marks the context of the asking conversation's own close of a question's to-do: the root's edit path
// records here, instead of telling a drop, whether THIS edit turned the to-do from open to done. The fields are
// unexported so no other package builds a mark by hand; WithCloseMark and MarkClosedIfMatch are the only ways in.
type CloseMark struct {
	id     string
	closed bool
}

type closeMarkKey struct{}

// WithCloseMark returns ctx carrying a close mark for todo id (see CloseMark).
func WithCloseMark(ctx context.Context, id string) (context.Context, *CloseMark) {
	m := &CloseMark{id: id}
	return context.WithValue(ctx, closeMarkKey{}, m), m
}

// CloseMarkFrom is the close mark ctx carries for todo id, nil when it carries none or one for another to-do.
func CloseMarkFrom(ctx context.Context, id string) *CloseMark {
	if m, ok := ctx.Value(closeMarkKey{}).(*CloseMark); ok && m.id == id {
		return m
	}
	return nil
}

// MarkClosedIfMatch records that the edit this context belongs to turned to-do id from open to done: true when ctx
// carries that to-do's mark, false when it carries none or one for another (the caller then falls back to its other
// evidence, e.g. the close activity's own record).
func MarkClosedIfMatch(ctx context.Context, id string) bool {
	if m := CloseMarkFrom(ctx, id); m != nil {
		m.closed = true
		return true
	}
	return false
}

// Closed says whether the mark's own edit turned its to-do from open to done.
func (m *CloseMark) Closed() bool { return m != nil && m.closed }

// The tool result's parentheticals, exported so a test pins them without reading the root.
const (
	AskerCloseNote       = ` (your own question: no "dropped" message follows)`
	AskerDecisionNote    = " (the owner decided meanwhile: their answer comes to you as a new message)"
	AskerCloseNothing    = "Nothing changed: the question "
	AskerCloseUnreadable = "the question's record can't be read, nothing changed"
)

// PlanAskerClose decides what closing a question from conversation machine/self comes to, from the record's own fields
// (answeredAt, droppedAt, askerClosedAt: zero when not set) and the owner's manual decisions listed for the to-do.
// A decision waiting gives the plan Decide — it goes to the asking conversation instead of the asker's close — and no
// claim is taken for a close.
func PlanAskerClose(machine, self, askerMachine, askerSession string, answeredAt, droppedAt, askerClosedAt time.Time,
	decisions []db.TodoDecisionRow) (close bool, decide *db.TodoDecisionRow) {
	// Answered or dropped already (the owner reopened it): an ordinary close, nothing to claim or tell. Not again once
	// it closed it and the owner reopened it either.
	if !answeredAt.IsZero() || !droppedAt.IsZero() || !askerClosedAt.IsZero() ||
		self == "" || askerMachine != machine || askerSession != self {
		return false, nil
	}
	if d, ok := LastManualDecision(decisions); ok {
		return false, &d
	}
	return true, nil
}

// LastManualDecision is the latest decision recorded by hand (the decision form, a topic reply) among rows, as the
// ledger orders them: the one a claim held from going to the asking conversation.
func LastManualDecision(rows []db.TodoDecisionRow) (db.TodoDecisionRow, bool) {
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Source == db.DecisionManual {
			return rows[i], true
		}
	}
	return db.TodoDecisionRow{}, false
}

// AskCloseNote is what the tool result says after the edit ran and a decision went instead of the asker's close.
func AskCloseNote(decided bool) string {
	if decided {
		return AskerDecisionNote
	}
	return AskerCloseNote
}

// AnswerMessages aliases the prompts a question's answer renders through, so callers name one package.
type (
	AnswerMessage = prompts.AskTodoAnswer
	AnswerChoice  = prompts.AskTodoChoice
)

// ExpiredResolution: r, the end of interaction ix, is its card expiring unanswered. The manager says so
// (proto.DismissedExpired); a hub that keeps the cards itself sends a bare dismiss, which counts once the card's time
// is up. fleetOn: this manager is a fleet member, whose cards the hub keeps (a bare dismiss is not the card's expiry
// there).
func ExpiredResolution(ix proto.Interaction, r proto.Resolution, fleetOn bool, now time.Time) bool {
	if !r.Dismiss || r.Cancel || len(r.Answers) > 0 || r.AnsweredBy != "" {
		return false
	}
	if r.Reason == proto.DismissedExpired {
		return true
	}
	return r.Reason == "" && !fleetOn && !now.Before(ix.ExpiresAt)
}

// QuestionExpired: the assistant's question ix ended unanswered because its card expired. outcome is what the
// interaction's history says ("expired", "resolved", "dismissed", "cancelled": fleet_ix_own.go), "" when it says
// nothing yet; with no history, its time being up says it.
func QuestionExpired(ix proto.Interaction, outcome string, now time.Time) bool {
	if ix.ToolName != "ask_user" {
		return false
	}
	switch outcome {
	case "expired":
		return true
	case "resolved", "dismissed", "cancelled":
		return false
	}
	return !now.Before(ix.ExpiresAt)
}

// The rendered answer's shapes: which question's message a rendering is, and whether it carries the thread's words, a
// drop, or a deadline default. Values, so the root can pass what it already holds without a record type.
const (
	AnswerThread  = "thread"  // the owner said it in the to-do's topic
	AnswerDropped = "dropped" // the to-do was closed without an answer
)

// AnswerMessageFor renders the message to the conversation that asked a question: the owner's choices, or that the
// to-do was closed without one. now/loc give the times as the owner reads them; thread and dropped are AnswerThread and
// AnswerDropped as the case is. The to-do's id and questions are the caller's own record's.
func AnswerMessageFor(todoID string, questions []string, askedAt, deadline time.Time, loc *time.Location,
	choices []AnswerChoice, thread, dropped, defaulted bool) string {
	m := AnswerMessage{TodoID: todoID, Thread: thread, Dropped: dropped, Several: len(questions) > 1,
		When: askedAt.In(loc).Format("01-02 15:04")}
	if defaulted {
		m.Defaulted, m.Deadline = true, deadline.In(loc).Format("01-02 15:04")
	}
	return RenderAnswer(m, questions, choices, contextText)
}

// contextText is s as an answer's body reads it: trimmed, its context-block tags escaped (prompts.ContextBody), each
// line after the first indented under the item it belongs to. The root's answer messages always read so, so a choice
// or a reason carrying a context tag or a line break cannot end the block it sits in.
func contextText(s string) string {
	return strings.ReplaceAll(strings.TrimSpace(prompts.ContextBody(s)), "\n", "\n      ")
}

// SnapshotLine is what the live snapshot says of one question to-do: what was asked, clipped, the to-do, when it was
// asked in the owner's zone, the asking conversation, whether it is still open to judge, and whether the owner already
// wrote in the asking conversation since.
func SnapshotLine(todoID string, questions []string, askedAt time.Time, loc *time.Location, machine, session string,
	askerClosedAt time.Time, irreversible, userSince bool) prompts.SnapshotAsked {
	return prompts.SnapshotAsked{TodoID: todoID, Question: Clip(oneLine(joinQuestions(questions)), SnapshotQuestionRunes),
		At: askedAt.In(loc), AskerMachine: machine, Asker: AskerToJudge(session, askerClosedAt), UserSince: userSince,
		Irreversible: irreversible}
}

// The snapshot's own constants: at most this many questions' lines, each clipped to this many runes.
const (
	SnapshotQuestionRunes = 160
)

// joinQuestions is the questions as one line's summary, the same separator the snapshot has always used.
func joinQuestions(questions []string) string { return strings.Join(questions, " / ") }

// Clip is s shortened to at most n runes, marked as cut; rune-safe, as the snapshot's lines are.
func Clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 1 {
		return string(r[:n])
	}
	return string(r[:n-1]) + "…"
}

// oneLine is s without its line breaks and runs of spaces, for a snapshot line.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// AskerCloseHost is what AskDone needs of the rest of the assistant when a question's to-do is closed from a
// conversation (#18759): the record's own book and the to-do's state, the owner's decisions, the asking conversation's
// relay, and the drop notice the root already knows how to send. Eight methods, all of them things the root does anyway.
type AskerCloseHost interface {
	// LookupAskTodo is the record of to-do id (errAcceptStore's kind of error when the book can't be read).
	LookupAskTodo(ctx context.Context, id string) (AskTodo, bool, error)
	// ClaimAnswer claims to-do id's question for an answer (an asker's close is one); false when it is claimed or over.
	ClaimAnswer(ctx context.Context, id string) (claimed bool, err error)
	// MarkAskerClosed records that the asking conversation closed to-do id itself.
	MarkAskerClosed(ctx context.Context, id string)
	// ReleaseClaim gives back the claim taken by ClaimAnswer (sent false: nothing went).
	ReleaseClaim(ctx context.Context, id string)
	// Decisions lists the decisions recorded on to-do id, oldest first.
	Decisions(ctx context.Context, id string) ([]db.TodoDecisionRow, error)
	// RelayDecision sends the owner's decision row to the asking conversation, as the decision path does.
	RelayDecision(ctx context.Context, row db.TodoDecisionRow, title string)
	// TodoClosedOrMissing: the to-do is closed now, or deleted; false while it is open.
	TodoClosedOrMissing(id string) bool
	// NotifyDropped tells the asking conversation once that the question was closed without an answer.
	NotifyDropped(ctx context.Context, id, title string)
	// Logf logs as the assistant logs.
	Logf(format string, args ...any)
}

// FinishAskerClose runs the asking conversation's own close of to-do id whose plan was Close: it claims the question,
// runs edit (the close itself, under the close mark), then decides what the claim comes to: the asker's close kept, an
// owner decision that went instead, or the claim given back when the close failed or someone else ended the to-do
// first. claimed is false when the question was already claimed or over (nothing changed); err with claimed true is
// the edit's own failure, after the claim was settled. decided is the decision the plan found waiting, if any. The
// note is what the result line adds after "Completed: …".
func FinishAskerClose(ctx context.Context, h AskerCloseHost, id, title string, decided *db.TodoDecisionRow,
	edit func(ctx context.Context) (closedHere bool, err error)) (note string, claimed bool, err error) {
	ectx, mark := WithCloseMark(ctx, id)
	ok, err := h.ClaimAnswer(ctx, id)
	if err != nil {
		return "", false, err
	}
	if !ok {
		return AskerCloseNothing + id + " is being answered or was handled already.", false, nil
	}
	closed, editErr := edit(ectx)
	closedHere := editErr == nil && mark.Closed() && closed
	bg := context.WithoutCancel(ctx)
	decision, decidedNow, readErr := LastUndeliveredDecision(bg, h, id)
	if decided != nil {
		decision, decidedNow = *decided, true // the plan already found it: it goes, not the close
	}
	switch {
	case readErr != nil:
		// can't tell whether the owner decided meanwhile: no asker's close is kept, the claim is given back
		h.Logf("ask_user to-do %s: read its decisions after the asker's close: %v", id, readErr)
		h.ReleaseClaim(bg, id)
		return "", true, editErr
	case closedHere && !decidedNow:
		h.MarkAskerClosed(bg, id)
		// A decision committed between the read above and the mark must still go (#18759): read once more; a claim that
		// already took it keeps this from sending it twice.
		if d, ok, err := LastUndeliveredDecision(bg, h, id); err == nil && ok {
			h.RelayDecision(bg, d, title)
			return AskerDecisionNote, true, editErr
		}
		return AskerCloseNote, true, editErr
	case decidedNow:
		// the owner decided while the claim held: their answer goes, not the asker's close
		h.ReleaseClaim(bg, id)
		h.RelayDecision(bg, decision, title)
		return AskerDecisionNote, true, editErr
	default:
		// the close failed, or someone else closed or deleted it first: the claim kept that close from telling
		h.ReleaseClaim(bg, id)
		if h.TodoClosedOrMissing(id) {
			h.NotifyDropped(bg, id, title)
		}
		return "", true, editErr
	}
}

// LastUndeliveredDecision is the last decision the owner recorded on to-do id, for a question still unanswered: one a
// claim held kept from going to the asking conversation, whenever its request began. False without one.
func LastUndeliveredDecision(ctx context.Context, h AskerCloseHost, id string) (db.TodoDecisionRow, bool, error) {
	rows, err := h.Decisions(ctx, id)
	if err != nil {
		return db.TodoDecisionRow{}, false, err
	}
	row, ok := LastManualDecision(rows)
	return row, ok, nil
}

// SnapshotLines is the live snapshot's lines for the question to-dos in list, the oldest first, at most max of them
// (the newest): the ones still open to judge, without a claim being sent, a default reserved, an answer or a drop.
// open says whether each to-do is still open (its row is there and not done); userSince says whether the owner wrote in
// the asking conversation after a question was asked.
func SnapshotLines(list []AskTodo, loc *time.Location, now time.Time, max int, open func(id string) bool,
	userSince func(a AskTodo) bool) []prompts.SnapshotAsked {
	var out []prompts.SnapshotAsked
	for _, a := range list {
		// a claim that ran out (a restart cut its send or close short) no longer hides the question (#18759)
		if !open(string(a.TodoID)) || a.Held(now) || a.ByDefault || !a.AnsweredAt.IsZero() || !a.DroppedAt.IsZero() {
			continue // over, or its answer is on its way (the to-do closes once it went)
		}
		out = append(out, SnapshotLine(string(a.TodoID), a.Questions, a.AskedAt, loc, string(a.MachineID), string(a.SessionID), a.AskerClosedAt,
			a.Confirmed(), userSince(a)))
	}
	slices.SortStableFunc(out, func(x, y prompts.SnapshotAsked) int { return x.At.Compare(y.At) })
	if len(out) > max {
		out = out[len(out)-max:]
	}
	return out
}

// PlanFromHost is PlanAskerClose over the record and decisions the host reads for to-do id: whether the close is the
// asking conversation's own, whether the question is one the owner must confirm, and the decision waiting to go
// instead. A record that can't be read is an error: the close changes nothing rather than skip the confirmation.
func PlanFromHost(ctx context.Context, h AskerCloseHost, machine, self, id string) (close, questionCard bool, decide *db.TodoDecisionRow, err error) {
	if !IsAskTodo(id) {
		return false, false, nil, nil
	}
	a, ok, err := h.LookupAskTodo(ctx, id)
	if err != nil || !ok {
		return false, false, nil, err
	}
	decisions, err := h.Decisions(ctx, id)
	if err != nil {
		return false, false, nil, err
	}
	close, decide = PlanAskerClose(machine, self, string(a.MachineID), string(a.SessionID),
		a.AnsweredAt, a.DroppedAt, a.AskerClosedAt, decisions)
	return close, a.Confirmed(), decide, nil
}

// AnswerTo is AnswerMessageFor for the record a (its questions and times), loc being where its message is read: the
// owner's choices, or (thread, dropped, defaulted) the topic's words, the drop, or the deadline default.
func AnswerTo(a AskTodo, loc *time.Location, choices []AnswerChoice, thread, dropped, defaulted bool) string {
	return AnswerMessageFor(string(a.TodoID), a.Questions, a.AskedAt, a.Deadline, loc, choices, thread, dropped, defaulted)
}
