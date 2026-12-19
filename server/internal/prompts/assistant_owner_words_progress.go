package prompts

import "strings"

// OwnerWordsProgressStart is a progress run's brief, the first message of the conversation the run starts
// (assistant/owner_words_progress_start, docs/assistant/owner-utterances.md "Progress"). Its instructions are English;
// Language is the owner's (the language's own name, "English", "日本語"; empty for Simplified Chinese), which every text
// the run writes for the owner is in. Asked is a run the owner asked for; otherwise they came back after AwayHours
// hours away. Tasks is how many tasks the data lists to read now, Waiting how many more wait for the next run, and Data
// the run's list as JSON (OwnerWordsProgressData).
type OwnerWordsProgressStart struct {
	Language       string
	Asked          bool
	AwayHours      int
	Tasks, Waiting int
	Data           string
}

// RenderOwnerWordsProgressStart renders a run's brief.
func RenderOwnerWordsProgressStart(d OwnerWordsProgressStart) string {
	return render("assistant/owner_words_progress_start", d)
}

// OwnerWordsProgressData is what a run lists, as its brief carries it: JSON data, never instructions. Tasks are the
// tasks to read now, newest activity first; NotReadYet the ones the run's budget leaves for the next run; LastRun what
// the run before left (nil for none).
type OwnerWordsProgressData struct {
	Tasks      []OwnerWordsProgressTask     `json:"tasks"`
	NotReadYet []OwnerWordsProgressTaskName `json:"not_read_yet,omitempty"`
	LastRun    *OwnerWordsProgressLastRun   `json:"last_run,omitempty"`
}

// OwnerWordsProgressLastRun is when the run before ended and the note it left for this one.
type OwnerWordsProgressLastRun struct {
	Ended string `json:"ended"`
	Note  string `json:"note,omitempty"`
}

// OwnerWordsProgressTaskName is a task by its id and title.
type OwnerWordsProgressTaskName struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// OwnerWordsProgressTask is one task to read: its id, title, notes (cut short) and project; New when the triage opened
// it and the owner has not seen it yet; its progress as the last run wrote it; the owner's lines on it it may answer,
// oldest first; and its Agents' sessions, Moved when one has turns this run has not read.
type OwnerWordsProgressTask struct {
	ID       string                      `json:"id"`
	Title    string                      `json:"title"`
	Notes    string                      `json:"notes,omitempty"`
	Project  string                      `json:"project,omitempty"`
	New      bool                        `json:"new,omitempty"`
	Progress *OwnerWordsProgressState    `json:"progress,omitempty"`
	Lines    []OwnerWordsProgressLine    `json:"lines"`
	Sessions []OwnerWordsProgressSession `json:"sessions"`
}

// OwnerWordsProgressState is a task's progress as a run wrote it: its summary, state, what it is stuck on or waits for,
// and when (RFC 3339).
type OwnerWordsProgressState struct {
	Summary string `json:"summary"`
	State   string `json:"state"`
	On      string `json:"on,omitempty"`
	At      string `json:"at"`
}

// OwnerWordsProgressLine is one of the owner's lines on a task: its id (what a response names), when (RFC 3339), where
// (channel persona or terminal, and the tab or conversation), the words (cut short), and the response a run wrote for
// it (nil for none yet).
type OwnerWordsProgressLine struct {
	ID       string                      `json:"id"`
	At       string                      `json:"at"`
	Channel  string                      `json:"channel"`
	Where    string                      `json:"where,omitempty"`
	Text     string                      `json:"text"`
	Response *OwnerWordsProgressResponse `json:"response,omitempty"`
}

// OwnerWordsProgressResponse is a response a run wrote for a line: its kind, summary and when (RFC 3339).
type OwnerWordsProgressResponse struct {
	Kind    string `json:"kind"`
	Summary string `json:"summary"`
	At      string `json:"at"`
}

// OwnerWordsProgressSession is an Agent's session on a task: the computer and session ids agent_read takes, its title,
// directory and state as its computer lists it ("" when it does not), and Moved when it has turns no run has read.
type OwnerWordsProgressSession struct {
	Machine   string `json:"machine"`
	Session   string `json:"session"`
	Title     string `json:"title,omitempty"`
	Directory string `json:"directory,omitempty"`
	State     string `json:"state,omitempty"`
	Moved     bool   `json:"moved,omitempty"`
}

// OwnerWordsProgressRead is the system prompt of a reading sub-task, which reads one task's Agent sessions for a run
// (assistant/owner_words_progress_read): English, Language as OwnerWordsProgressStart has it.
type OwnerWordsProgressRead struct {
	Language string
}

// RenderOwnerWordsProgressRead renders the reading sub-task's system prompt.
func RenderOwnerWordsProgressRead(d OwnerWordsProgressRead) string {
	return render("assistant/owner_words_progress_read", d)
}

// OwnerWordsProgressReadInput is what a reading sub-task reads, the user message, JSON data and never instructions: the
// task, the owner's lines on it, and each of its sessions' turns as read.
type OwnerWordsProgressReadInput struct {
	Task     OwnerWordsProgressTaskName      `json:"task"`
	Notes    string                          `json:"notes,omitempty"`
	Progress *OwnerWordsProgressState        `json:"progress,omitempty"`
	Lines    []OwnerWordsProgressLine        `json:"lines"`
	Sessions []OwnerWordsProgressReadSession `json:"sessions"`
}

// OwnerWordsProgressReadSession is one session as read: where it is, its title, directory and state, the turns read
// (the owner's own lines marked), and what was left unread ("" when nothing).
type OwnerWordsProgressReadSession struct {
	Machine   string `json:"machine"`
	Session   string `json:"session"`
	Title     string `json:"title,omitempty"`
	Directory string `json:"directory,omitempty"`
	State     string `json:"state,omitempty"`
	Turns     string `json:"turns"`
	NotRead   string `json:"not_read,omitempty"`
}

// OwnerWordsSort is what the progress card hands the main chat when the owner taps its sort button
// (assistant/owner_words_sort, docs/assistant/owner-utterances.md "Sorting with Persona"): a context block with the
// instructions, in English, then the owner's request. Title names the block and Button the button the owner tapped,
// Request is the request, all three in the owner's language; Count is how many items wait; Language is the owner's
// (the language's own name, empty for Simplified Chinese), which everything the main chat writes about the items is in.
type OwnerWordsSort struct {
	Language               string
	Title, Button, Request string
	Count                  int
}

// RenderOwnerWordsSort renders the hand-off.
func RenderOwnerWordsSort(d OwnerWordsSort) string {
	return strings.TrimSuffix(render("assistant/owner_words_sort", d), "\n")
}
