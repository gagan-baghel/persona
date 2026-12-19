//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// #24951: gateway context-overflow text is classified into the stable context_too_long code with TurnErrorKind
// user, suppresses Continue and automatic provider recovery, and never puts main-chat readiness into setup mode.
// The precedence chain is ToolSearchRefused -> ImageLimitErrorText -> ContextTooLongErrorText -> AccountExhausted
// -> ClassifyLauncherError (fleet.go turnErrorCode).
func TestContextTooLongTurnErrorCodeAndContinueSuppression(t *testing.T) {
	samples := []string{
		"Prompt is too long",
		"Prompt is too long · automatic compaction failed: no assistant message in summarization response",
		"API Error: 400 Prompt is too long",
		"API Error: 400 prompt length 1202961 exceeds max length 1040384",
		"prompt length 1202961 exceeds max length 1040384",
		"input length 500000 exceeds max tokens 200000",
		"context_length_exceeded",
		"This model's maximum context length is 200000 tokens.",
		"context window exceeded by the request",
		"input is too long",
	}
	for _, text := range samples {
		if got := turnErrorCode(text); got != proto.TurnErrorContextTooLong {
			t.Errorf("turnErrorCode(%q) = %q, want %q", text, got, proto.TurnErrorContextTooLong)
		}
		// Even a generic transient kind from a runtime must not auto-continue a context-overflow failure.
		sess := apiErrorTurn("s1", text)
		sess.TurnErrorKind = proto.TurnErrorTransient
		if turnErrorTransient(sess) {
			t.Errorf("turnErrorTransient(%q) = true, want false", text)
		}
		// Triage blocks the turn and waits for the user by rule, exactly as for images_too_large.
		w, by, skip := triageRules(apiErrorTurn("s1", text), time.UTC, i18n.En)
		if skip || w == nil || w.Phase != proto.WorkBlocked || w.On != proto.WaitUser || by != "rule" {
			t.Errorf("triageRules(%q) = %+v %q %v, want blocked/user by rule", text, w, by, skip)
		}
	}
	if !userTurnError(proto.TurnErrorContextTooLong) {
		t.Error("context_too_long must be a user turn error")
	}

	// The bare classic line is an API error marker now, so the raw-text fallback (CutOff) maps it for older hubs.
	if !assistantwire.CutOff("Prompt is too long") {
		t.Fatal("CutOff did not recognize the bare Prompt is too long line")
	}
	if assistantwire.CutOff("I saw a \"Prompt is too long\" error and compacted the chat.") {
		t.Fatal("CutOff misclassified a reply discussing the marker as an error line")
	}

	// The scheduled-run provider recovery path must not defer an automatic retry for this user error.
	for _, text := range samples {
		sess := apiErrorTurn("s1", text)
		if providerRecoveryEligible(sess, text) {
			t.Errorf("providerRecoveryEligible(%q) = true, want false", text)
		}
	}
}

// Listed fleet rows stamp TurnErrorCode=context_too_long and TurnErrorKind=user through the same decoration as
// images_too_large, including the CutOff-recognized raw lines an older node may list as LastText.
func TestContextTooLongListedStampsCodeAndUserKind(t *testing.T) {
	ft := newFleetTestNoStore(t)
	ft.d.setSessions("mac", []proto.Session{
		stopped("c1", "Prompt is too long"),
		stopped("c2", "API Error: 400 prompt length 1202961 exceeds max length 1040384"),
	})
	for _, id := range []string{"c1", "c2"} {
		sess := listed(t, ft.s, "mac", id)
		if sess.TurnErrorCode != proto.TurnErrorContextTooLong || sess.TurnErrorKind != proto.TurnErrorUser {
			t.Fatalf("%s: TurnError=%q kind=%q code=%q", id, sess.TurnError, sess.TurnErrorKind, sess.TurnErrorCode)
		}
	}
}

// A context-overflow turn is neither an upstream streak nor a gateway/upstream failure to count.
func TestContextTooLongIsNotUpstreamTurnFailure(t *testing.T) {
	for _, text := range []string{
		"Prompt is too long",
		"prompt length 1202961 exceeds max length 1040384",
		"context_length_exceeded",
	} {
		c := apiErrorTurn("s1", text)
		if _, ok := gatewayOrUpstreamTurnFailure(c); ok {
			t.Errorf("gatewayOrUpstreamTurnFailure(%q) = true, want false", text)
		}
	}
}
