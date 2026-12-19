package inboxsend

import (
	"context"
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/assistant/callerror"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Strong send-failure codes that are not assistantwire constants.
const (
	CodeReplyTargetChanged      = "reply_target_changed"
	CodeApprovedPayloadMismatch = "approved_payload_mismatch"
	CodeCannotReply             = assistantwire.CodeInboxCannotReply
	CodeAssistantInDoubt        = assistantwire.CodeAssistantInDoubt
)

// Failure is the typed reason a send known not to have gone out returns to the apps
// (#9125). Fields are unexported: the root renders HTTP/i18n from the accessors and
// the package keeps the table's shape closed.
type Failure struct {
	status    int
	retryable bool
	key       string
}

// Status is the HTTP status to write.
func (f Failure) Status() int { return f.status }

// Retryable reports whether sending the same reply again can work as it is.
func (f Failure) Retryable() bool { return f.retryable }

// Key is the i18n sentence key for the reason.
func (f Failure) Key() string { return f.key }

// Failures is the coded reason table for sends known not to have gone out. The i18n
// keys remain root-owned sentence resources; this package names and classifies them so
// HTTP answers and attempt retention share one table.
var Failures = map[string]Failure{
	CodeReplyTargetChanged:                   {http.StatusConflict, false, "assistant-inbox.reply_target_changed"},
	CodeApprovedPayloadMismatch:              {http.StatusConflict, false, "assistant-outbound.approved_text_mismatch"},
	CodeCannotReply:                          {http.StatusConflict, false, "inbox-errors.send_cannot_reply"},
	assistantwire.CodeInboxSourceUnavailable: {http.StatusServiceUnavailable, false, "inbox-errors.send_source_unavailable"},
	assistantwire.CodeInboxSourceSignedOut:   {http.StatusServiceUnavailable, false, "inbox-errors.send_signed_out"},
	assistantwire.CodeInboxSendDenied:        {http.StatusBadGateway, false, "inbox-errors.send_denied"},
	assistantwire.CodeInboxBotNotInChat:      {http.StatusBadGateway, false, "inbox-errors.bot_not_in_chat"},
	assistantwire.CodeInboxSendRateLimited:   {http.StatusTooManyRequests, true, "inbox-errors.send_rate_limited"},
	assistantwire.CodeInboxSendFailed:        {http.StatusBadGateway, true, "inbox-errors.send_failed"},
	assistantwire.CodeInboxSendUnrecorded:    {http.StatusServiceUnavailable, true, "inbox-errors.send_unrecorded"},
}

// Sentinels are the root package's typed refusal errors the classifier maps to stable
// codes. They are injected so the library never imports the assistant root.
type Sentinels struct {
	cannotReply        error
	replyTargetChanged error
	approvedMismatch   error
}

// NewSentinels captures the root error values for code classification.
func NewSentinels(cannotReply, replyTargetChanged, approvedMismatch error) Sentinels {
	return Sentinels{cannotReply: cannotReply, replyTargetChanged: replyTargetChanged, approvedMismatch: approvedMismatch}
}

// Doubt reports whether the reply may have gone out though no answer said so: the
// link to the hub dropped while it was out, the time ran out, or the hub says a send
// under its id was cut off before.
func Doubt(err error) bool {
	var re *rpc.Error
	return errors.Is(err, rpc.ErrDropped) || errors.Is(err, context.DeadlineExceeded) ||
		errors.As(err, &re) && (re.Code == assistantwire.CodeAssistantInDoubt ||
			re.Code == assistantwire.CodeChannelSendInDoubt || re.Code == "delivery_unknown" ||
			callerror.Delivered(err) == "unknown")
}

// CodeOf maps a send error to its stable failure code, or "" when it is not a coded
// send refusal. Root sentinels take precedence over a *rpc.Error code.
func CodeOf(err error, s Sentinels) string {
	switch {
	case s.cannotReply != nil && errors.Is(err, s.cannotReply):
		return CodeCannotReply
	case s.replyTargetChanged != nil && errors.Is(err, s.replyTargetChanged):
		return CodeReplyTargetChanged
	case s.approvedMismatch != nil && errors.Is(err, s.approvedMismatch):
		return CodeApprovedPayloadMismatch
	}
	var re *rpc.Error
	if errors.As(err, &re) {
		return re.Code
	}
	return ""
}
