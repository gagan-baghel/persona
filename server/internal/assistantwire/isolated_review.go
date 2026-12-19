package assistantwire

import "github.com/nwverse/persona/server/internal/wireids"

// IsolatedReviewSessionID identifies one isolated zero-tool review call so upstream
// gateways never share prompt-cache state with a main conversation or Task Leader session.
type IsolatedReviewSessionID string

// IsolatedReviewRequest is one zero-tool isolated review prompt dispatched through isolatedreview.
type IsolatedReviewRequest struct {
	System          string                  `json:"system"`
	User            string                  `json:"user"`
	MaxTokens       int                     `json:"max_tokens,omitempty"`
	FallbackTokens  int                     `json:"fallback_tokens,omitempty"`
	CeilingTokens   int                     `json:"ceiling_tokens,omitempty"`
	BoundOutput     bool                    `json:"bound_output,omitempty"`
	DisableThinking bool                    `json:"disable_thinking,omitempty"`
	SessionID       IsolatedReviewSessionID `json:"session_id,omitempty"`
}

// IsolatedReviewReply is the raw text reply returned by an isolated zero-tool reviewer.
type IsolatedReviewReply struct {
	Text      string                  `json:"text"`
	Truncated bool                    `json:"truncated,omitempty"`
	Model     string                  `json:"model,omitempty"`
	SessionID IsolatedReviewSessionID `json:"session_id,omitempty"`
	MachineID wireids.MachineID       `json:"machine_id,omitempty"`
}
