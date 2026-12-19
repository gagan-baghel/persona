// Package minutesalgo is the pure, IO-free meeting-minutes algorithm extracted
// from the recording module's writers for Wave B2-3b (Tracking #34719): long-
// meeting part coverage, tail re-ask, wording similarity, the summary-card build
// and normalization, bold spans and Markdown rendering.
//
// The strong value shapes live in the pure wire contract subpackage and are
// aliased here under their short names, so the algorithm reads and returns
// minutesalgo.Line / Answer / Overview while the host maps its JSON decoding
// models and wire card types to and from the same contract. There is no
// server/internal import, no IO and no clock; the caller supplies times and the
// zone for the log text.
//
//persona:layer library
package minutesalgo

import minuteswire "github.com/nwverse/persona/server/extensions/recording/minutesalgo/wire"

// Coverage windows and the wording threshold, copied verbatim from the writers'
// minutes_cover.go so the rule has one home.
const (
	// CoverWindow is the stretch of a meeting (seconds from its start) the merged
	// minutes must cite something of whenever a part's answer does.
	CoverWindow = 5 * 60
	// PartTailSeconds: a part's answer citing nothing of its last this many seconds
	// or more, holding at least 1/PartTailShare of the part's text, is asked again.
	PartTailSeconds = 10 * 60
	PartTailShare   = 4
	// SameTextThreshold: a decision, action or open question kept back is left out
	// when the merged answer has one in the same section this close in wording.
	SameTextThreshold = 0.6
)

// Summary-card limits, copied verbatim from minutes_overview.go.
const (
	Topics          = 12 // topics of one overview, after same-titled ones merge; more leaves it out
	Conclusions     = 4  // kept in the model's order
	HeadlineRunes   = 120
	ConclusionRunes = 200
	TopicRunes      = 40
	GroupRunes      = 24
	StrongRunes     = 20
	StrongMax       = 2
	// Named groups only with at least this many topics, in 2 to GroupsMax groups.
	GroupedTopics = 4
	GroupsMax     = 4
	// PlainLineRunes caps the short fields (title, place, name, deadline) on one line.
	PlainLineRunes = 200
)

// TopicIcons is what a topic's icon may be; anything else is General (clients do
// the same, so the list can grow).
var TopicIcons = []string{"progress", "schedule", "release", "performance", "metrics", "tooling", "quality", "design",
	"people", "customer", "budget", "risk", "general"}

// The algorithm's value shapes are the wire contract types, aliased so callers
// name them as minutesalgo.Line and friends.
type (
	Line           = minuteswire.Line
	Citation       = minuteswire.Citation
	Point          = minuteswire.Point
	Item           = minuteswire.Item
	Action         = minuteswire.Action
	Topic          = minuteswire.Topic
	Conclusion     = minuteswire.Conclusion
	DebateAlso     = minuteswire.DebateAlso
	DebatePosition = minuteswire.DebatePosition
	DebateOutcome  = minuteswire.DebateOutcome
	DebateStatus   = minuteswire.DebateStatus
	Debate         = minuteswire.Debate
	Answer         = minuteswire.Answer
	Part           = minuteswire.Part
	Gap            = minuteswire.Gap
	PlacedPoint    = minuteswire.PlacedPoint
	PlacedItem     = minuteswire.PlacedItem
	CardBullet     = minuteswire.CardBullet
	CardTopic      = minuteswire.CardTopic
	CardGroup      = minuteswire.CardGroup
	CardConclusion = minuteswire.CardConclusion
	Overview       = minuteswire.Overview
	TopicDraft     = minuteswire.TopicDraft

	// Built/stored debate shapes and the merge-note citation contracts
	// (Wave B2-3c).
	SpeakerID           = minuteswire.SpeakerID
	Span                = minuteswire.Span
	StoredAlso          = minuteswire.StoredAlso
	StoredPosition      = minuteswire.StoredPosition
	StoredOutcome       = minuteswire.StoredOutcome
	StoredDebate        = minuteswire.StoredDebate
	MergeDebateAlso     = minuteswire.MergeDebateAlso
	MergeDebatePosition = minuteswire.MergeDebatePosition
	MergeDebate         = minuteswire.MergeDebate
	NotedCitation       = minuteswire.NotedCitation
	NotedAlso           = minuteswire.NotedAlso
	NotedPosition       = minuteswire.NotedPosition
	NotedDebate         = minuteswire.NotedDebate
	NotedPart           = minuteswire.NotedPart
	CalendarItem        = minuteswire.CalendarItem
	CalendarWindow      = minuteswire.CalendarWindow
	PeopleInput         = minuteswire.PeopleInput
	TodoID              = minuteswire.TodoID
	TodoAction          = minuteswire.TodoAction
	DebateLabels        = minuteswire.DebateLabels
	DebateRenderOptions = minuteswire.DebateRenderOptions

	// Merge-notes and the B2-4b build/render contracts.
	MergeNote        = minuteswire.MergeNote
	MergePart        = minuteswire.MergePart
	ActionID         = minuteswire.ActionID
	ArtifactKind     = minuteswire.ArtifactKind
	BuiltPoint       = minuteswire.BuiltPoint
	BuiltItem        = minuteswire.BuiltItem
	BuiltAction      = minuteswire.BuiltAction
	ReferenceSource  = minuteswire.ReferenceSource
	MinutesReference = minuteswire.MinutesReference
	Minutes          = minuteswire.Minutes
	BuildInput       = minuteswire.BuildInput
	RenderLabels     = minuteswire.RenderLabels
	RenderOptions    = minuteswire.RenderOptions
)

// Debate statuses re-export the wire contract's closed vocabulary under the
// package's short names.
const (
	DebateOpen    = minuteswire.DebateOpen
	DebateSettled = minuteswire.DebateSettled
)

// Shared-material kinds re-export the wire contract's closed vocabulary.
const (
	ArtifactDoc   = minuteswire.ArtifactDoc
	ArtifactImage = minuteswire.ArtifactImage
	ArtifactFile  = minuteswire.ArtifactFile
	ArtifactLink  = minuteswire.ArtifactLink
)

// Merge-note and minutes-build limits, copied verbatim from the writers.
const (
	// MergeNoteRunes caps a merge-call note's text (writers minutesNoteRunes).
	MergeNoteRunes = 160
	// MaxItems is the per-section cap after spreading (writers minutesMaxItems).
	MaxItems = 100
)
