// Package autofresh opens a fresh segment for Assistant conversations after a permanent
// compaction refusal or under the optional idle rotation policy for long-lived conversations
// (docs/assistant/assistant.md "Automatic idle fresh-segment rotation"): a loop that once a minute looks at the main
// conversation and the direction leaders the policy names, finds those idle enough, probes their active segment's
// compactions and items, and opens an automatic conversations_switch batch that moves each onto a clean empty physical
// segment under the same logical conversation; what a settled batch leaves (cooldown, backoff, pruning); and the last
// rotation's receipt a conversation shows. It moved out of the root package as one component (#7891): it reaches the
// rest of the assistant only through its Host, and the root reaches it only through its exported names. It holds no
// state of its own: its book is the conversation switch book's (convswitch's Rotations), and the policy it runs under
// stays in the root, read from the owner's settings and the manager's config (autofresh_wire.go,
// auto_fresh_segment_settings.go).
//
//persona:layer application
package autofresh

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/convswitch"
	"github.com/nwverse/persona/server/internal/assistant/logicalhistory"
	"github.com/nwverse/persona/server/internal/assistant/maincompact"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/segmentrotate"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the rotation takes from the rest of the assistant: the platform's base, the books it works with (the
// conversation switches, the logical history, the models, the main conversation's compaction), and what it asks of
// the settings, the directions and the conversations, each in its own words (docs/server/architecture.md "The
// assistant root package"). The root's autofresh_wire.go implements it.
type Host interface {
	platform.Base

	// ConversationSwitchBusy says whether conversation id on machine is too busy to switch: its row (as the machine
	// lists it) shows a start, a turn, a card, background work, queued input or a compaction, or a card of it waits.
	ConversationSwitchBusy(machine string, id string, row proto.Session) bool
	// Convswitch is the conversation switch book, whose batches the rotation opens and settles and whose Rotations
	// keep its cooldowns.
	Convswitch() *convswitch.Component
	// ExecutionNow is what a conversation runs on now: its logical conversation's active segment once it switched,
	// else what its row says (on machine when the row names none).
	ExecutionNow(machine string, row proto.Session, c *db.LogicalConversation) models.ConversationExecution
	// HasPendingMainInteraction says whether a question from conversation sid on machine, or one folded under it, waits
	// for the owner.
	HasPendingMainInteraction(machine string, sid string) bool
	// HistoryTimeout bounds one read of a segment's history.
	HistoryTimeout() time.Duration
	// IsGuest says whether the conversation is a guest's.
	IsGuest(ctx context.Context, machine string, session string) bool
	// IsStopping says whether the assistant is shutting down.
	IsStopping() bool
	// IsZeroTurnPreparedSegment says whether seg is a segment a switch prepared that has taken no model turn yet.
	IsZeroTurnPreparedSegment(ctx context.Context, c *db.LogicalConversation, seg logwire.Segment) bool
	// LogicalHistory is the logical history, whose physical call reads a segment's items from its machine.
	LogicalHistory() *logicalhistory.Component
	// MainAutoCompact is the main conversation's automatic compaction book: whether one runs, and when its last input
	// and turn end were.
	MainAutoCompact() *maincompact.Book
	// MeetingTurnNow says whether the conversation is taking a meeting's turn now.
	MeetingTurnNow(machine string, session string) bool
	// Models is the models, which say whether a launcher is unusable now.
	Models() *models.Component
	// Policy is the rotation policy in force: the owner's saved settings over the manager's config; the zero Policy
	// (off) when they cannot be read or are invalid.
	Policy() segmentrotate.Policy
	// QueuedFor is how many messages wait in the relay queue for conversation id.
	QueuedFor(id string) int
	// Roles is the owner's settings as the rotation reads them.
	Roles(ctx context.Context) Roles
	// Rotates says whether the owner's settings, with the manager's config, rotate conversation sid on machine.
	Rotates(ctx context.Context, machine string, sid string) bool
	// SegmentsEnabled says whether logical segments are switched on (PUT /api/v1/assistant/segments).
	SegmentsEnabled(ctx context.Context) bool
	// TargetMachine is the machine conversation sid runs on, or "" when sid is an outside direction's or one that has
	// ended, which the rotation leaves alone.
	TargetMachine(ctx context.Context, sid string) string
}

// Component is the idle rotation on its Host. It holds no state: a sweep's cooldowns and probes live in the
// conversation switch book's Rotations, and its batches in the switch book's saved state.
type Component struct {
	host Host
}

// New is the component on h.
func New(h Host) *Component { return &Component{host: h} }
