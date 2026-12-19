package progress

import (
	"context"
	"time"
)

// stateKey is the setting row of the progress's state note.
const stateKey = "assistant.owner_words_progress"

// state is the progress's state note, what lasts between runs: when the owner was last present, how far each linked
// session was read, the last run, the card the owner has (with what its form offers), and the note the last run left
// for the next.
type state struct {
	Seen     time.Time         `json:"seen,omitzero"`
	Sessions map[string]cursor `json:"sessions,omitempty"`
	LastRun  *lastRun          `json:"last_run,omitempty"`
	Card     *cardNote         `json:"card,omitempty"`
	Note     string            `json:"note,omitempty"`
	Sort     *sortNote         `json:"sort,omitempty"`
}

// cursor is how far a run read one session: the last item's seq, the session's rev then (0 when its computer gives
// none) and when.
type cursor struct {
	Seq int       `json:"seq"`
	Rev int64     `json:"rev,omitempty"`
	At  time.Time `json:"at"`
}

// lastRun is the last run that ended: its id, when it started and ended, and its conversation.
type lastRun struct {
	ID           string    `json:"id"`
	Started      time.Time `json:"started"`
	Ended        time.Time `json:"ended,omitzero"`
	Machine      string    `json:"machine,omitempty"`
	Conversation string    `json:"conversation,omitempty"`
}

// sortNote is the latest sort the owner handed to the main chat: its id, the card it was started from, when it started,
// when the main chat last used its tools and when it ended (zero while under way), the conversation it went to, its
// items and the open tasks it offered, and how many of its items it was handed to sort (the rest wait for the owner's
// answers to an earlier sort) (docs/assistant/owner-utterances.md "Sorting with Persona").
type sortNote struct {
	ID           string     `json:"id"`
	Card         string     `json:"card"`
	Started      time.Time  `json:"started"`
	Last         time.Time  `json:"last"`
	Ended        time.Time  `json:"ended,omitzero"`
	Machine      string     `json:"machine,omitempty"`
	Conversation string     `json:"conversation,omitempty"`
	Items        []sortItem `json:"items"`
	Tasks        []sortTask `json:"tasks,omitempty"`
	Count        int        `json:"count"`
}

// sortItem is one item of a sort, by its id there (i1…): its kind (a task the triage opened, a suggested task, an
// unsure line), the task or line it stands for (Ref), its title, whether the main chat asked the owner about it, the
// record entry that settled it ("" while pending), and how many tasks it created were undone (each new one gets an id
// of its own).
type sortItem struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Ref   string `json:"ref"`
	Title string `json:"title"`
	Asked bool   `json:"asked,omitempty"`
	Done  string `json:"done,omitempty"`
	Tries int    `json:"tries,omitempty"`
}

// sortTask is an open task a sort offers its items, by its id there (t1…).
type sortTask struct {
	ID      string `json:"id"`
	Task    string `json:"task"`
	Title   string `json:"title"`
	Project string `json:"project,omitempty"`
}

// sortEntry is one thing a sort settled, as the card's record lists it with Undo: the sort and its item, the item's
// title, what was done (Do, a modapi.OwnerWordsSortDo) and the task it names, the reason, whether it was on the
// owner's answer, the lines it changed as they were before, and when.
type sortEntry struct {
	ID        string      `json:"id"`
	Sort      string      `json:"sort"`
	Item      string      `json:"item"`
	Title     string      `json:"title"`
	Do        string      `json:"do"`
	Task      string      `json:"task,omitempty"`
	TaskTitle string      `json:"task_title,omitempty"`
	Why       string      `json:"why"`
	Owner     bool        `json:"owner,omitempty"`
	Lines     []priorLine `json:"lines,omitempty"`
	At        time.Time   `json:"at"`
}

// priorLine is a line a sort changed as it was before: its triage (verdict, reason, model, prompt version, when), to
// put back when the step is undone.
type priorLine struct {
	ID     int64     `json:"id"`
	Triage string    `json:"triage"`
	Reason string    `json:"reason,omitempty"`
	Model  string    `json:"model,omitempty"`
	Prompt int       `json:"prompt,omitempty"`
	At     time.Time `json:"at,omitzero"`
}

// cardNote is the card in the main chat: where it is, how many times it was drawn, what its form offers (each field's
// name and the values it takes), so a submit is checked against what the card offers now, and the rows the owner settled
// with it (field name → what became of it, in the owner's language); its title and status line, which a redraw after
// its run keeps; the decisions its run put to the owner; and, for whether it still needs the owner's look (#23246), the
// rows it counted as last drawn and as it was when an app last opened it (their keys, builder.mark), with what it showed
// (digest) so a drawing that changes nothing is skipped.
type cardNote struct {
	Machine      string             `json:"machine"`
	Conversation string             `json:"conversation"`
	ID           string             `json:"id"`
	Draws        int                `json:"draws"`
	Offered      map[string]offer   `json:"offered,omitempty"`
	Settled      map[string]settled `json:"settled,omitempty"`
	Title        string             `json:"title,omitempty"`
	Status       string             `json:"status,omitempty"`
	Decisions    []decisionNote     `json:"decisions,omitempty"`
	Rows         []string           `json:"rows,omitempty"`
	Looked       []string           `json:"looked,omitempty"`
	Digest       string             `json:"digest,omitempty"`
	Record       []sortEntry        `json:"record,omitempty"`
}

// decisionNote is a decision the card's run put to the owner: the task, the question and its options, and the run's
// conversation, which holds its question card.
type decisionNote struct {
	Task         string   `json:"task"`
	Question     string   `json:"question"`
	Options      []string `json:"options"`
	Machine      string   `json:"machine"`
	Conversation string   `json:"conversation"`
}

// offer is one field of the card's form: the row it stands for (its title and what it opens) and the values it takes.
type offer struct {
	Title  string   `json:"title"`
	Open   string   `json:"open,omitempty"`
	Values []string `json:"values"`
}

// settled is a row the owner settled with the form: the row, and what became of it in the owner's language.
type settled struct {
	Title string `json:"title"`
	Open  string `json:"open,omitempty"`
	Done  string `json:"done"`
}

// sessionKey names a session in the state note.
func sessionKey(machine, session string) string { return machine + "/" + session }

// loadState reads the state note; a note that cannot be read is an empty one, logged.
func (p *Progress) loadState(ctx context.Context) state {
	var s state
	st := p.store()
	if st == nil {
		return s
	}
	if _, err := withTimeout(ctx, func(ctx context.Context) (bool, error) { return st.Setting(ctx, stateKey, &s) }); err != nil {
		p.host.Logf("assistant: owner words progress: read the state note: %v", err)
	}
	return s
}

// updateState changes the state note with edit, one change at a time in this process; a write that fails is logged.
func (p *Progress) updateState(ctx context.Context, edit func(*state)) state {
	p.writeNote.Lock()
	defer p.writeNote.Unlock()
	s := p.loadState(ctx)
	edit(&s)
	st := p.store()
	if st == nil {
		return s
	}
	if _, err := withTimeout(ctx, func(ctx context.Context) (struct{}, error) { return struct{}{}, st.PutSetting(ctx, stateKey, s) }); err != nil {
		p.host.Logf("assistant: owner words progress: write the state note: %v", err)
	}
	return s
}
