package botcard

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// APIError is Feishu's {code, msg} for a failed call.
type APIError struct {
	Op   string
	Code int
	Msg  string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("feishu %s: %d %s", e.Op, e.Code, e.Msg)
}

// Token-related codes: the token expired or is not valid any more; one fresh token and one retry fix it.
func TokenGone(code int) bool { return code == 99991663 || code == 99991664 || code == 99991661 }

// Refused: Feishu will not take this message however often it is sent (the card's content refused, the bot not in
// the chat or not allowed to reach the user, the app missing a permission); sending it again cannot help.
func Refused(err error) bool {
	if RecipientInvalid(err) {
		return true
	}
	switch ErrorCode(err) {
	case 230099, 230025, 200621, 200830, 230002, 230006, 230013, 311176, 99991672, 99991679, codeSensitiveAudit:
		return true
	}
	return false
}

// RateLimited: Feishu refused the call for coming too often (230020: too many messages into one chat, or a message
// updated too often; 230429: the operation's frequency limit; 99991400: the app's rate limit; HTTP 429).
func RateLimited(err error) bool {
	switch ErrorCode(err) {
	case 230020, 230429, 99991400, http.StatusTooManyRequests:
		return true
	}
	return err != nil && strings.Contains(err.Error(), "HTTP 429")
}

// MessageGone: the message to update was withdrawn (230011) or deleted (230110).
func MessageGone(err error) bool {
	c := ErrorCode(err)
	return c == 230011 || c == 230110
}

// Transient: the call failed for a reason that may pass, so trying again later can work: Feishu gave no answer at all
// (the network, a timeout, the connection to the hub), it limited the rate, a server failed (5xx) or the token had to be
// renewed. Any other answer is Feishu's word on that message or chat (deleted, past its edit period, not a card, not
// allowed) and will not change.
func Transient(err error) bool {
	if err == nil || RecipientInvalid(err) {
		return false
	}
	c := ErrorCode(err)
	return c == 0 || RateLimited(err) || c >= 500 && c < 600 || TokenGone(c)
}

// ChatRefused: Feishu said the bot cannot send into that chat: it is not in it (230002) or the chat was dissolved
// (232009). Nothing was sent. Also when the error came over the bus as text.
func ChatRefused(err error) bool {
	c := ErrorCode(err)
	return c == 230002 || c == 232009
}

// recipientInvalidCodeBoundary recognizes only permanent person-recipient failures in non-canonical wrappers. Word
// boundaries keep request/message ids containing these digits from becoming evidence; chat-wide 230002/232009 are not
// included because they do not prove that a person is gone or unreachable.
var recipientInvalidCodeBoundary = lazyre.New(`\b(?:311176|230006|230013)\b`)

// RecipientInvalid reports a permanent Feishu person-recipient failure: 311176 (the recipient is no longer active),
// 230006 or 230013 (the recipient cannot receive this message). Rate limits, 5xx, timeouts and unknown errors are never
// in this class. The classifier has no todo side effects; only the todo-bound Lark delivery path reports it upstream.
func RecipientInvalid(err error) bool { return RecipientInvalidCode(err) != 0 }

// RecipientInvalidCode is the exact permanent recipient code, including one recognized in a non-canonical wrapper.
func RecipientInvalidCode(err error) int {
	if err == nil {
		return 0
	}
	if code := ErrorCode(err); code != 0 {
		if code == 311176 || code == 230006 || code == 230013 {
			return code
		}
		return 0 // a structured non-recipient code wins over digits that happen to occur in its message
	}
	match := recipientInvalidCodeBoundary.FindString(err.Error())
	code, _ := strconv.Atoi(match)
	return code
}

// ErrorCode is an APIError's code, also when it came over the bus as text ("feishu <op>: <code> <msg>"); 0 if none.
func ErrorCode(err error) int {
	var e *APIError
	if errors.As(err, &e) {
		return e.Code
	}
	if err == nil {
		return 0
	}
	msg := err.Error()
	i := strings.Index(msg, "feishu ")
	if i < 0 {
		return 0
	}
	j := strings.Index(msg[i:], ": ")
	if j < 0 {
		return 0
	}
	f := strings.Fields(msg[i+j+2:])
	if len(f) == 0 {
		return 0
	}
	n, _ := strconv.Atoi(f[0])
	return n
}

// nonContentAPIError reports whether e is a Feishu delivery/access/rate-limit/lifecycle error unrelated to the card
// or message body itself (e.g. bot not in chat 230002, message recalled/deleted 230011/230110, rate limit
// 230020/230429/99991400, token expired, or missing permission).
func nonContentAPIError(e *APIError) bool {
	if ChatRefused(e) || MessageGone(e) || RateLimited(e) || TokenGone(e.Code) {
		return true
	}
	switch e.Code {
	case 230006, 230013, 311176, 230027, 99991672, 99991679, codeSensitiveAudit:
		return true
	}
	return false
}

// notCardNeedles are the lower-cased message fragments that prove an update/PATCH target is not an
// interactive card. They cover Feishu's observed 230001 "This message is NOT a card" (a card send that
// degraded to rich text left a post/text message id tracked as the card), the 230001
// "Only interactive messages can be updated" wording and the older 230025 "card is not a card".
// A bare 230001 invalid-parameter answer without one of these is a content/parameter rejection, not
// a target-type one.
var notCardNeedles = []string{"not a card", "only interactive messages"}

// NotCard reports whether err proves the targeted message is not an interactive card, so a card
// PATCH can never succeed for that message id: the tracked id is a text/rich-text fallback. The
// type is fixed for the message, so stripping images or link buttons and retrying the PATCH cannot
// help; callers must not run content/button retries and must instead post a fresh card and rebind
// the new id. Matched on the error text so the classification survives the bus's canonical
// "feishu <op>: <code> <msg>" wrapping.
func NotCard(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range notCardNeedles {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

// isNonContentInvalidParam reports whether a 230001 ("invalid request parameter") error clearly points at the target
// message/chat/recipient or message type rather than the card/post content payload.
func isNonContentInvalidParam(lowerMsg string) bool {
	for _, needle := range append(append([]string{}, notCardNeedles...), "message_id", "receive_id", "chat_id") {
		if strings.Contains(lowerMsg, needle) {
			return true
		}
	}
	return false
}

// CardRejected: Feishu refused a card's content or parameters (a field it does not take, invalid open_url/parameter
// validation, Markdown it cannot read, too large); the hub retries without link buttons or falls back to rich text.
// Non-content failures (not in chat, recalled/deleted, rate-limited, permissions, token expired) are strictly excluded.
func CardRejected(err error) bool {
	var e *APIError
	if !errors.As(err, &e) {
		return false
	}
	if nonContentAPIError(e) || NotCard(e) {
		return false
	}
	lowerMsg := strings.ToLower(e.Msg)
	switch e.Code {
	case 230099, 230025, 200621, 200830, 99992402:
		return true
	case 230001:
		return !isNonContentInvalidParam(lowerMsg)
	}
	return strings.Contains(lowerMsg, "card")
}

// PostRejected: Feishu refused a rich-text (post) fallback payload due to parameter/field validation or size limits,
// so the hub can degrade one last time to plain text. Card-only codes (230099/200621/200830) and non-content errors
// are excluded.
func PostRejected(err error) bool {
	var e *APIError
	if !errors.As(err, &e) {
		return false
	}
	if nonContentAPIError(e) || NotCard(e) {
		return false
	}
	lowerMsg := strings.ToLower(e.Msg)
	switch e.Code {
	case 230025, 99992402:
		return true
	case 230001:
		return !isNonContentInvalidParam(lowerMsg)
	}
	return strings.Contains(lowerMsg, "post") || strings.Contains(lowerMsg, "markdown")
}

// codeSensitiveAudit is Feishu's content-audit rejection: the message/card does not pass the
// audit because it contains sensitive data (the observed 2026-12-03 digest/board storm carried
// "ext=contain sensitive data: EMAIL_ADDRESS"). The same body is refused on every retry and even
// on the rich-text/plain fallbacks (they carry the same text), so callers must switch to a fixed
// content-free fallback card instead of retrying or re-sending the original body.
const codeSensitiveAudit = 230028

// sensitiveCodeBoundary matches 230028 as a standalone code in non-canonical wrapped text
// ("code: 230028", "code=230028", "feishu ... 230028 ..."). Word boundaries keep an occurrence
// inside an opaque id such as "om_xxx230028xxx" or "om_230028_abc" from matching (underscores and
// alphanumerics are word characters), so a message/request id that merely contains the digits
// never triggers the sensitive fallback.
var sensitiveCodeBoundary = lazyre.New(`\b230028\b`)

// SensitiveContentRejected reports whether err is the 230028 content-audit / PII rejection class,
// recognized from a structured APIError code or the canonical "feishu <op>: 230028 ..." text
// (ErrorCode parses both), plus a word-boundary code match for other wrappers. The detector
// markers EMAIL_ADDRESS / "sensitive data" / "do not pass the audit" are matched
// case-insensitively so a future audit subtype with the same shape is still caught. A bare
// substring "230028" is intentionally NOT matched: message_id/request_id values can contain it.
func SensitiveContentRejected(err error) bool {
	if err == nil {
		return false
	}
	if ErrorCode(err) == codeSensitiveAudit {
		return true
	}
	msg := strings.ToLower(err.Error())
	if sensitiveCodeBoundary.MatchString(msg) {
		return true
	}
	return strings.Contains(msg, "email_address") ||
		strings.Contains(msg, "contain sensitive data") ||
		strings.Contains(msg, "do not pass the audit")
}
