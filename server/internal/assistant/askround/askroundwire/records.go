package askroundwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// AskLater is the record of a question asked without waiting, until its conversation was told how it ended.
type AskLater struct {
	Interaction proto.Interaction `json:"interaction"`
	// Message is what the conversation is told, set once the card ended; EndedAt is when.
	Message string    `json:"message,omitempty"`
	EndedAt time.Time `json:"ended_at,omitzero"`
	// SpokeAt is when the owner first wrote in the asking conversation while the card was up (AskLaterSpoke).
	SpokeAt time.Time `json:"spoke_at,omitzero"`
}

// AskTodo is the record of a question that became a to-do.
type AskTodo struct {
	TodoID      wireids.TodoID    `json:"todo_id"`
	Interaction string            `json:"interaction_id"`
	MachineID   wireids.MachineID `json:"machine_id"`
	SessionID   wireids.SessionID `json:"session_id"`
	// Questions are the questions as asked.
	Questions       []string         `json:"questions"`
	QuestionDetails []proto.Question `json:"question_details,omitempty"`
	AskedAt         time.Time        `json:"asked_at"`
	// ClaimedAt is when the owner's call was claimed for the conversation and is being sent; AnsweredAt when it went,
	// DroppedAt when closing the to-do without one was told: each is told once. Zero until then.
	ClaimedAt  time.Time              `json:"claimed_at,omitzero"`
	ClaimedRun *assistantwire.TodoRun `json:"claimed_run,omitempty"`
	AnsweredAt time.Time              `json:"answered_at,omitzero"`
	DroppedAt  time.Time              `json:"dropped_at,omitzero"`
	// Deadline, Reversible and Recommends are the question's deadline, whether it can be undone, and each question's
	// recommended option (#3127).
	Deadline   time.Time `json:"deadline,omitzero"`
	Reversible bool      `json:"reversible,omitempty"`
	Recommends []string  `json:"recommends,omitempty"`
	DueAt      time.Time `json:"due_at,omitzero"`
	// ByDefault reserves recommendation delivery, including recovery after a lost claim.
	ByDefault bool `json:"by_default,omitempty"`
	// CardSource preserves the originating ask_user card's ledger source.
	CardSource string `json:"card_source,omitempty"`
	// AskerClosedAt is when the asking conversation closed the to-do itself with todo_complete, having judged the
	// question answered in the chat or overtaken by later work (#18759): it is not told the question was dropped, and
	// no deadline default goes after it, even if the owner reopens the to-do (a decision of theirs still goes).
	AskerClosedAt time.Time `json:"asker_closed_at,omitzero"`
	// Protected: the question may not be quietly retired or closed on the asker's own judgment (an outward write, an
	// irreversible or outward decision class, a deadline that cannot be undone). Kept on the record because the close
	// path no longer has the interaction's own fields (#18759); records from before it fall back to Irreversible.
	Protected bool `json:"protected,omitempty"`
}
