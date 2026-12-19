package prompts

// OwnerWordsTriage is the system prompt that sorts a batch of the owner's own messages into their tasks
// (assistant/owner_words_triage, docs/assistant/owner-utterances.md "Triage"). Its instructions are English; Language
// is the language its reasons and new task titles are written in, the owner's (the language's own name, "English",
// "日本語"; empty for Simplified Chinese).
type OwnerWordsTriage struct {
	Language string
}

// RenderOwnerWordsTriage renders the triage's system prompt.
func RenderOwnerWordsTriage(d OwnerWordsTriage) string {
	return render("assistant/owner_words_triage", d)
}

// OwnerWordsWake is what a task's supervisor is told when the triage attaches the owner's new words to the task while
// it waits on the owner (assistant/owner_words_wake, docs/assistant/owner-utterances.md "Triage", #29394): what the
// task waits on (owner_decision or owner_action) and the lines, oldest first. Language is the owner's, as for the
// triage.
type OwnerWordsWake struct {
	Language string
	Waiting  string
	Lines    []OwnerWordsWakeLine
}

// OwnerWordsWakeLine is one of the owner's lines: when (the owner's time), where (the conversation's title, else the
// terminal tab's or its directory) and what was written; for a standing instruction, why the triage took it for one.
type OwnerWordsWakeLine struct {
	At, Where, Text, Why string
}

// RenderOwnerWordsWake renders what the supervisor is told.
func RenderOwnerWordsWake(w OwnerWordsWake) string {
	return render("assistant/owner_words_wake", w)
}

// OwnerWordsStanding is what a direction's leader conversation is told when the triage finds the owner's standing
// instruction for the direction written outside it (assistant/owner_words_standing, docs/assistant/owner-utterances.md
// "Triage", #29466): the lines, oldest first, each with why the triage took it for one. Language is the owner's.
type OwnerWordsStanding struct {
	Language string
	Lines    []OwnerWordsWakeLine
}

// RenderOwnerWordsStanding renders what the leader is told.
func RenderOwnerWordsStanding(w OwnerWordsStanding) string {
	return render("assistant/owner_words_standing", w)
}

// OwnerWordsTriageInput is one batch as the triage model reads it: the user message, JSON data and never instructions.
// SortedAt is when it is sorted; Lines are the owner's messages, oldest first; Tasks the tasks open while they were written;
// Projects and Lanes what a new task may name; Directions the directions a standing instruction may name (#29466);
// Corrections the owner's latest re-sortings, newest first.
type OwnerWordsTriageInput struct {
	SortedAt    string                       `json:"sorted_at"` // when the batch is sorted (RFC 3339): how old each line is
	Lines       []OwnerWordsTriageLine       `json:"lines"`
	Tasks       []OwnerWordsTriageTask       `json:"tasks"`
	Projects    []string                     `json:"projects"`
	Lanes       []OwnerWordsTriageLane       `json:"lanes"`
	Directions  []OwnerWordsTriageDirection  `json:"directions,omitempty"`
	Corrections []OwnerWordsTriageCorrection `json:"corrections"`
}

// OwnerWordsTriageDirection is one of the owner's directions with a leader conversation: the id the batch gives it, its
// name and its project.
type OwnerWordsTriageDirection struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Project string `json:"project,omitempty"`
}

// OwnerWordsTriageLine is one of the owner's messages: its id, time (RFC 3339), channel (persona or terminal), the
// place it was written (tab, directory, conversation), its text, the turns around it, the lane it was sent to and
// where its session's recent messages went.
type OwnerWordsTriageLine struct {
	ID           string                 `json:"id"`
	At           string                 `json:"at"`
	Channel      string                 `json:"channel"`
	Tab          string                 `json:"tab,omitempty"`
	Directory    string                 `json:"directory,omitempty"`
	Conversation string                 `json:"conversation,omitempty"`
	Text         string                 `json:"text"`
	Before       []OwnerWordsTriageTurn `json:"before,omitempty"`
	After        []OwnerWordsTriageTurn `json:"after,omitempty"`
	Later        []OwnerWordsTriageTurn `json:"later,omitempty"` // how the conversation went on after "after" (#25154)
	Lane         string                 `json:"lane,omitempty"`
	SessionHint  *OwnerWordsTriageHint  `json:"session_hint,omitempty"`
	// Direction is the name of the owner's direction its session is filed under, "" for none (#29256).
	Direction string `json:"direction,omitempty"`
}

// OwnerWordsTriageTurn is one turn around a message: who said it (user or assistant) and what, cut short.
type OwnerWordsTriageTurn struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// OwnerWordsTriageHint is where a session's recent messages went: the task, and how many of them.
type OwnerWordsTriageHint struct {
	Task  string `json:"task"`
	Lines int    `json:"lines"`
}

// OwnerWordsTriageTask is one of the owner's open tasks: its id, title, notes (cut short), project, the owner's latest
// messages already on it (newest first) and the Agents' sessions working on it.
type OwnerWordsTriageTask struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Notes   string `json:"notes,omitempty"`
	Project string `json:"project,omitempty"`
	// Direction is the name of the owner's direction the to-do belongs to, "" for none (#29256).
	Direction string   `json:"direction,omitempty"`
	Created   string   `json:"created,omitempty"` // when the to-do was made (a date), #25154
	Done      string   `json:"done,omitempty"`    // when it was finished, if it is
	Latest    []string `json:"latest,omitempty"`
	// Suggested: an earlier sort suggested this task and the owner has not confirmed it yet; it is not on their list.
	Suggested bool                      `json:"suggested,omitempty"`
	Sessions  []OwnerWordsTriageSession `json:"sessions,omitempty"`
}

// OwnerWordsTriageSession is an Agent's session working on a task: its title and directory.
type OwnerWordsTriageSession struct {
	Title     string `json:"title,omitempty"`
	Directory string `json:"directory,omitempty"`
}

// OwnerWordsTriageLane is an Agent's session a new task may name as its lane: the id the batch gives it, its tab,
// directory and title.
type OwnerWordsTriageLane struct {
	ID        string `json:"id"`
	Tab       string `json:"tab,omitempty"`
	Directory string `json:"directory,omitempty"`
	Title     string `json:"title,omitempty"`
}

// OwnerWordsTriageCorrection is how the owner re-sorted an earlier message: its text, what the triage made of it (was)
// and what the owner says it is (now: attach, new or not_task), with the task's title when known.
type OwnerWordsTriageCorrection struct {
	Text  string `json:"text"`
	Was   string `json:"was"`
	Now   string `json:"now"`
	Title string `json:"title,omitempty"`
}
