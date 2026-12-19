// Package healthtell is Tell Health (docs/assistant/health.md): the owner's sentence from the Shortcut or the watch
// (POST /api/v1/assistant/health/tell) is kept as a receipt before any model work, and one worker delivers the
// receipts in order into the Health space, continuing the day's training chat when it is still there and starting a
// new Health conversation otherwise, while the assistant's computer is offline or a send is in doubt too. It moved out
// of the root package as one component (docs/server/architecture.md "The assistant root package"): it reaches the rest
// of the assistant only through its Host, and the root reaches it only through its exported names.
//
//persona:layer application
package healthtell

import (
	"context"
	"net/http"
	"sync"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what Tell Health takes from the rest of the assistant: the platform's base and its routes, and what it asks
// of the settings, the conversations and the starts in its own words (docs/server/architecture.md "The assistant root
// package"). The root's healthtell_wire.go implements it.
type Host interface {
	platform.Base
	platform.Routes

	// AnswerOnly is whether r came with the watch's answer-only device credential, which may tell Health too.
	AnswerOnly(r *http.Request) bool
	// ClaudeHealthStart is whether a new Health conversation on machine starts in Claude Code, which takes the
	// reserved conversation id, so an uncertain start there may be tried again under it (other launchers choose their
	// own ids, so an uncertain start of theirs is given up).
	ClaudeHealthStart(ctx context.Context, machine string) bool
	// MachineID is the assistant's computer as the settings name it; "" when none is set.
	MachineID(ctx context.Context) string
	// NoteReportTurn notes that a sentence was just sent into conversation session, so the turn it starts is pushed
	// whatever its length.
	NoteReportTurn(session string)
	// SendText sends text into the conversation ref once, under clientMsgID, as a user turn the owner did not type: not
	// vouched as the owner's and never an approval reply.
	SendText(ctx context.Context, ref assistantwire.SessionRef, text, clientMsgID string) error
	// SendUnknown is whether a failed node write may have taken effect.
	SendUnknown(err error) bool
	// StartUserSignedIn starts a conversation with the user's words in the background, with Start's protection and
	// naming, in the profile the assistant's conversations have.
	StartUserSignedIn(ctx context.Context, p assistantwire.StartParams) (proto.Session, error)
	// TellUnconfirmed tells the owner, in fixed words that never quote a sentence, that a sentence could not be
	// confirmed in Health.
	TellUnconfirmed(ctx context.Context)
	// TrainingChatOpen is whether machine's conversation session is still there and is the Health space's.
	TrainingChatOpen(ctx context.Context, machine, session string, ongoing bool) bool
	// UserSpoke notes that the user talks in the conversation ref again.
	UserSpoke(ctx context.Context, ref assistantwire.SessionRef)
}

// Component is Tell Health on a Host, with the delivery loop's wake and the training chat's lock the Service held
// before the move.
type Component struct {
	host Host

	healthTells wake // wakes the delivery loop when a sentence comes in
	// mainChatLock is a one-token semaphore serializing main-chat selection, delivery and adoption. A channel lets
	// waiters stop as soon as their context ends, unlike a blocking Mutex.Lock.
	mainChatLock   chan struct{}
	trainingChatMu sync.Mutex // KeepTrainingChat's read and write of the training chat, one at a time
}

// New is Tell Health on h.
func New(h Host) *Component {
	return &Component{host: h, healthTells: make(wake, 1), mainChatLock: make(chan struct{}, 1)}
}

// wake wakes the delivery loop: buffered, so a kick never waits and the kicks that come while a round runs fold into
// one (the quick captures' Work, internal/assistant/captures, which they keep).
type wake chan struct{}

func (w wake) wakeup() <-chan struct{} { return w }

// kick wakes the loop, without waiting.
func (w wake) kick() {
	select {
	case w <- struct{}{}:
	default:
	}
}
