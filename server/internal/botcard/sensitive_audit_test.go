package botcard

import (
	"errors"
	"testing"
)

// TestSensitiveContentRejected reproduces the observed Feishu 230028 content-audit /
// EMAIL_ADDRESS rejection class (personad 2026-12-03 digest/board storm) in both the structured
// APIError form and the canonical text form the error carries across the app bus.
func TestSensitiveContentRejected(t *testing.T) {
	productionMsg := "The messages do NOT pass the audit, ext=contain sensitive data: EMAIL_ADDRESS"
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"structured api error", &APIError{Op: "send", Code: 230028, Msg: productionMsg}, true},
		{"update api error", &APIError{Op: "update card", Code: 230028, Msg: productionMsg}, true},
		{"canonical send text", errors.New("feishu send: 230028 " + productionMsg), true},
		{"canonical update text", errors.New("feishu update card: 230028 " + productionMsg), true},
		{"code equals wrapper", errors.New("upstream rejected code=230028"), true},
		{"code colon wrapper", errors.New("audit failed code: 230028 for message"), true},
		{"email marker only", errors.New("feishu send: 230001 invalid: EMAIL_ADDRESS field"), true},
		{"nil", nil, false},
		{"plain error", errors.New("network timeout"), false},
		{"rate limited 230020", &APIError{Op: "send", Code: 230020, Msg: "too many messages"}, false},
		{"not in chat 230002", &APIError{Op: "send", Code: 230002, Msg: "bot not in chat"}, false},
		{"card refused 230099", &APIError{Op: "send", Code: 230099, Msg: "invalid card"}, false},
		{"card refused text", errors.New("feishu send: 230099 card content invalid"), false},
		// B3①: an opaque id that merely contains the digits must not trigger the fallback.
		{"message id contains digits", errors.New("send failed for message om_xxx230028xxx"), false},
		{"underscore id contains digits", &APIError{Op: "send", Code: 12345, Msg: "bad message om_230028_abc"}, false},
		{"request id trailing digits", errors.New("request req-2300289 rejected"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SensitiveContentRejected(tc.err); got != tc.want {
				t.Fatalf("SensitiveContentRejected(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// TestSensitiveAuditIsDefinitiveAndNotCardRejected pins B3②: 230028 is a definitive refusal
// (Refused) and a non-content audit error so CardRejected/PostRejected do not drag the card
// through the strip-buttons/rich-text retry chain with the same PII body.
func TestSensitiveAuditIsDefinitiveAndNotCardRejected(t *testing.T) {
	audit := &APIError{Op: "send", Code: 230028,
		Msg: "The messages do NOT pass the audit, ext=contain sensitive data: EMAIL_ADDRESS"}
	if !Refused(audit) {
		t.Fatal("230028 must be classified Refused (no same-body retry)")
	}
	if CardRejected(audit) {
		t.Fatal("230028 must be excluded from CardRejected via nonContentAPIError")
	}
	if PostRejected(audit) {
		t.Fatal("230028 must be excluded from PostRejected via nonContentAPIError")
	}
	// Even an audit message that happens to mention "card" must not be reclassified as a card
	// content rejection by the substring fallback.
	cardMention := &APIError{Op: "update card", Code: 230028, Msg: "card content fails audit: sensitive data: EMAIL_ADDRESS"}
	if CardRejected(cardMention) {
		t.Fatal("230028 with 'card' in msg must still be a non-content audit error")
	}
	if !SensitiveContentRejected(cardMention) {
		t.Fatal("230028 card-mention error must still be detected as sensitive")
	}
}

func TestRecipientInvalid(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		code int
	}{
		{name: "inactive recipient", err: &APIError{Op: "send", Code: 311176}, code: 311176},
		{name: "unreachable recipient", err: &APIError{Op: "send", Code: 230006}, code: 230006},
		{name: "recipient refused", err: errors.New("feishu send: 230013 user unavailable"), code: 230013},
		{name: "wrapped code", err: errors.New("upstream rejected code=230006"), code: 230006},
		{name: "nil", err: nil},
		{name: "rate limited", err: &APIError{Op: "send", Code: 429}},
		{name: "feishu rate limited", err: &APIError{Op: "send", Code: 230020}},
		{name: "server failure", err: &APIError{Op: "send", Code: 503}},
		{name: "structured code overrides message digits", err: &APIError{Op: "send", Code: 503, Msg: "temporary upstream code=230006"}},
		{name: "timeout", err: errors.New("context deadline exceeded")},
		{name: "chat not person", err: &APIError{Op: "send", Code: 230002}},
		{name: "dissolved chat not person", err: &APIError{Op: "send", Code: 232009}},
		{name: "opaque id", err: errors.New("message om_230006_failed")},
		{name: "longer number", err: errors.New("request 3111769")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := RecipientInvalid(tc.err); got != (tc.code != 0) {
				t.Fatalf("RecipientInvalid(%v) = %v, code=%d", tc.err, got, tc.code)
			}
			if got := RecipientInvalidCode(tc.err); got != tc.code {
				t.Fatalf("RecipientInvalidCode(%v) = %d, want %d", tc.err, got, tc.code)
			}
			if tc.code != 0 && (!Refused(tc.err) || Transient(tc.err)) {
				t.Fatalf("permanent recipient code %d must be refused, never transient", tc.code)
			}
		})
	}
}
