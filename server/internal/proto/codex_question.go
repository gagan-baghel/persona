package proto

import "time"

const (
	CodexQuestionTurnAborted = "turn_aborted"
	CodexQuestionSuperseded  = "user_message"
	CodexQuestionRejected    = "call_rejected"
)

// CodexQuestionFact is native evidence for one index of a question.
// Machine identity comes from the authenticated node connection.
// CodexSessionID identifies a Codex session on a node.
type CodexSessionID string

// CodexCallID identifies a native Codex question tool call.
type CodexCallID string

// CodexQuestionID identifies a node-reported Codex question card.
type CodexQuestionID string

type CodexQuestionFact struct {
	SessionID        CodexSessionID `json:"session_id"`
	CallID           CodexCallID    `json:"call_id"`
	CreatedAt        time.Time      `json:"created_at"`
	Index            int            `json:"index"`
	Answer           *string        `json:"answer,omitempty"`
	Withdrawn        bool           `json:"withdrawn,omitempty"`
	WithdrawalReason string         `json:"withdrawal_reason,omitempty"`
}

// CodexInteractions is the params of a node's codex.interactions notification: the Codex questions and approvals
// open on its machine. A node that reads native question evidence sets NativeEvidence and sends that evidence in Facts.
type CodexInteractions struct {
	Interactions   []Interaction       `json:"interactions"`
	NativeEvidence bool                `json:"native_evidence"`
	Facts          []CodexQuestionFact `json:"question_facts"`
	// SkippableQuestions names native calls with a stable rollout timestamp. A manager can remember a skip for
	// those calls without writing to Codex. Older managers ignore this list and never advertise the action.
	SkippableQuestions []CodexQuestionID `json:"skippable_questions,omitempty"`
}

func (ix Interaction) IsNativeCodexQuestion() bool {
	if ix.Kind != IxQuestion || ix.Agent != "codex" || ix.ToolName != "request_user_input_async" ||
		ix.ToolUseID == "" || len(ix.NativeQuestionIndices) == 0 || len(ix.NativeQuestionIndices) != len(ix.Questions) {
		return false
	}
	previous := -1
	for _, index := range ix.NativeQuestionIndices {
		if index <= previous {
			return false
		}
		previous = index
	}
	return true
}

// NeedsAnswer excludes submissions that can only be observed, and unknown sources.
func (ix Interaction) NeedsAnswer() bool {
	return !ix.QuestionSourceUnavailable && !ix.AnswerState.IsQueued() && !ix.AnswerState.IsUnconfirmed()
}
