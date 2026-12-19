// Package wire holds the pure data contracts of the minutes coverage and overview
// algorithms. It is a contract package (listed in
// server/internal/archguard/testdata/contracts.txt): exported shapes only, no
// logic and no non-standard-library dependency, so the hub module can map its own
// JSON decoding models and recording wire card types to and from these values.
//
// The algorithms themselves live in the parent minutesalgo package, which aliases
// these types under their short names.
//
//persona:layer contract
package wire

// Line is one transcript line, or a photo/artifact line the model cites, as the
// coverage and tail algorithms read it. N is the transcript number; Photo and
// Artifact are the shared-material numbers when the line stands for one.
type Line struct {
	N                int
	Photo            int
	Artifact         int
	At               float64
	End              float64
	Text             string
	Speaker          string
	Unsure           bool
	Persona          bool
	UnreliableTiming bool
}

// Citation is the line/photo/artifact number an item cites; zero means absent.
type Citation struct {
	Line     int
	Photo    int
	Artifact int
}

// Point is a discussed point of the model's answer.
type Point struct {
	Text string
	Citation
	Who string
}

// Item is a decision or an open question of the model's answer.
type Item struct {
	Text string
	Citation
}

// Action is an action item of the model's answer.
type Action struct {
	Who     string
	What    string
	By      string
	DueDate string
	Citation
}

// Topic is a titled group of a model answer; its title, group and icon are
// lenient strings the host already coerced from the model's JSON.
type Topic struct {
	Title     string
	Group     string
	Icon      string
	Points    []Point
	Decisions []Item
}

// Conclusion is a conclusion of the model's answer, with the citation it gives.
type Conclusion struct {
	Text string
	Citation
}

// DebateAlso is an additional supporting transcript line of a debate position.
type DebateAlso struct {
	Line   int
	Holder string
}

// DebatePosition is one side of a disagreement.
type DebatePosition struct {
	Stance string
	Line   int
	Who    string
	Holder string
	Also   []DebateAlso
}

// DebateOutcome is a settled disagreement's ending. A nil pointer means the model
// gave no object (the host's lenient decoder turns malformed/absent outcomes into nil).
type DebateOutcome struct {
	Text string
	Line int
}

// DebateStatus is whether a disagreement of the model's answer was settled or
// left open. It is a closed set: the host's JSON decoder only produces these
// two values (the same "open"/"settled" wire vocabulary as the hub's
// recordingwire.DebateStatus), and the algorithms only carry it through.
type DebateStatus string

const (
	// DebateOpen means the meeting ended without deciding the disagreement.
	DebateOpen DebateStatus = "open"
	// DebateSettled means the disagreement was decided during the meeting.
	DebateSettled DebateStatus = "settled"
)

// Valid reports whether s is one of the two statuses the host writes.
func (s DebateStatus) Valid() bool { return s == DebateOpen || s == DebateSettled }

// Debate is one disagreement of the model's answer.
type Debate struct {
	Question  string
	Topic     string
	Status    DebateStatus
	Positions []DebatePosition
	Outcome   *DebateOutcome
}

// Answer is the model's minutes answer in the algorithm's strong value shape.
// The host maps its lenient JSON models onto this before calling the algorithms.
type Answer struct {
	Title       string
	Where       string
	Attendees   []string
	Headline    string
	Conclusions []Conclusion
	Topics      []Topic
	Points      []Point
	Decisions   []Item
	Actions     []Action
	Open        []Item
	Debates     []Debate
}

// Part is one long-meeting part's transcript lines with its own answer.
type Part struct {
	Lines  []Line
	Answer Answer
}

// Gap is a stretch of the meeting the merged answer left out and CoverParts kept
// the parts' items of: From/To are the first and last item kept (seconds).
type Gap struct {
	From  float64
	To    float64
	Items int
}

// PlacedPoint is a point BuildMinutes kept with the answer topic it came from
// (-1: outside topics), its bold places and its resolved time/citation.
type PlacedPoint struct {
	Text     string
	At       float64
	Photo    int
	Artifact int
	Who      string
	Topic    int
	Strong   []string
}

// PlacedItem is a decision BuildMinutes kept with its topic, bold places and
// resolved time/citation.
type PlacedItem struct {
	Text     string
	At       float64
	Photo    int
	Artifact int
	Topic    int
	Strong   []string
}

// CardBullet is one summary-card bullet.
type CardBullet struct {
	Text     string
	Strong   []string
	At       float64
	Photo    int
	Artifact int
	Who      string
	Decision bool
}

// CardTopic is a summary-card topic.
type CardTopic struct {
	Title   string
	Icon    string
	Bullets []CardBullet
}

// CardGroup is a heading over topics; Title is "" for the single untitled group.
type CardGroup struct {
	Title  string
	Topics []CardTopic
}

// CardConclusion is a summary-card conclusion.
type CardConclusion struct {
	Text     string
	Strong   []string
	At       float64
	Photo    int
	Artifact int
}

// Overview is the summary card the host stores on the minutes.
type Overview struct {
	Headline    string
	Conclusions []CardConclusion
	Groups      []CardGroup
}

// TopicDraft is a topic of an overview being arranged, with the group it names.
type TopicDraft struct {
	Topic CardTopic
	Group string
}
