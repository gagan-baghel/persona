package wire

import "time"

// NoteItem is a point (Text, Who) or a candidate action (Text is what; Who, By
// and DueDate as said) citing Line. Speaker is the aligned anonymous id and
// certainty ("S2" / "S2?") of the cited line, carried to the merge call.
type NoteItem struct {
	Line    int
	Text    string
	Who     string
	By      string
	DueDate string
	Speaker string
}

// NoteEntry is a candidate timeline entry of a chunk's notes. Kind carries the
// model's raw word; the build normalizes it with NormalizeEntryKind.
type NoteEntry struct {
	FromLine int
	ToLine   int
	Kind     EntryKind
	Title    string
	Points   []NoteItem
}

// ChunkNote is one chunk's notes (Noted), or its tries so far. Fails counts
// unusable answers and Timeouts tries that ran out of time on base Base; the
// next retry is not before RetryAt.
type ChunkNote struct {
	Hash     string
	FromN    int
	ToN      int
	Noted    bool
	Summary  string
	Entries  []NoteEntry
	Actions  []NoteItem
	Base     int64
	Fails    int
	Timeouts int
	RetryAt  time.Time
}

// Tries reports how many tries of the chunk on base failed and how many ran out
// of time. A nil note or one made for another base has none.
func (c *ChunkNote) Tries(base int64) (fails, timeouts int) {
	if c == nil || c.Base != base {
		return 0, 0
	}
	return c.Fails, c.Timeouts
}

// GaveUp reports whether the model could not note the chunk on base after the
// minutes' try limits.
func (c *ChunkNote) GaveUp(base int64, failLimit, timeoutLimit int) bool {
	f, t := c.Tries(base)
	return f >= failLimit || t >= timeoutLimit
}

// Waiting reports whether the chunk's next retry on base is still in the future.
func (c *ChunkNote) Waiting(base int64, now time.Time) bool {
	return c != nil && c.Base == base && now.Before(c.RetryAt)
}

// Notes is recap_notes.json's pure shape: the base it was last written for, the
// speaker context hash it was written under and each chunk's note.
type Notes struct {
	Base         int64
	SpeakersHash string
	Chunks       []ChunkNote
}

// Chunk returns the note for hash, or nil when none is kept.
func (n *Notes) Chunk(hash string) *ChunkNote {
	for i := range n.Chunks {
		if n.Chunks[i].Hash == hash {
			return &n.Chunks[i]
		}
	}
	return nil
}

// AnswerPoint is one point of the model's chunk note or recap answer, with its
// cited line number already decoded to an int.
type AnswerPoint struct {
	Text string
	Line int
	Who  string
}

// AnswerEntry is one entry of the model's answer (a chunk note entry or a
// recap timeline entry). Meeting is the model's 1-based known-meeting number
// (0 absent); line numbers are already decoded.
type AnswerEntry struct {
	FromLine int
	ToLine   int
	Kind     EntryKind
	Title    string
	Meeting  int
	Points   []AnswerPoint
}

// AnswerAction is one action of the model's answer.
type AnswerAction struct {
	Who     string
	What    string
	By      string
	DueDate string
	Line    int
}

// Answer is the model's day-recap answer in the strong value shape the
// algorithms read. The host's lenient JSON decoder stays in the writers.
type Answer struct {
	Summary  string
	Entries  []AnswerEntry
	Timeline []AnswerEntry
	Actions  []AnswerAction
}

// NotePart is one chunk's notes trimmed for the merging call: at most a points
// quota over its entries and an actions quota. The host maps it onto
// prompts.KBDayRecapChunk.
type NotePart struct {
	Summary string
	Entries []NoteEntry
	Actions []NoteItem
}

// BuildInput is everything BuildDayRecap reads from the host: the answer, the
// lines actually read, the citations the notes proved and their entry spans,
// the known meetings and the coverage reached. It is a contract value shape so
// the library package declares no exported record of its own.
type BuildInput struct {
	Day          string
	StartedAt    time.Time
	CoverageGaps []Gap
	CoverTo      float64
	Answer       Answer
	Read         []Line
	Noted        map[int]bool
	Bounds       map[int]bool
	Meetings     []Meeting
}

// Labels are the already-translated, layout-independent words the recap
// Markdown needs. Every parameterized sentence is supplied by the host as a
// closure over its i18n lookup, so the algorithm package stays free of
// server/internal/i18n and keeps the host's exact substitution rules.
type Labels struct {
	// Static translated words and suffixes.
	SoFar    string // appended to the covers line while the recap is not final
	ListSep  string
	Meetings string
	Outside  string
	Actions  string
	Partial  string

	// Parameterized sentences, fully resolved by the host.
	Title       func(day string) string
	Covers      func(from, to string) string
	Gap         func(from, to, reason string) string
	NotRecorded func(gaps string) string
	Aside       func(text string) string
	Owner       func(who string) string
	GapReason   func(reason GapReason) string
}

// RenderOptions controls the recap Markdown renderer. Clock formats a seconds
// offset as the "[HH:MM]" style the recap uses; Labels carries every word.
type RenderOptions struct {
	Labels Labels
	Clock  func(sec float64) string
}
