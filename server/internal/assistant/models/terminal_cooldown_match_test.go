package models

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/server/internal/ai"
)

// classifiedCooldownError drives a real ai.Client against a mock gateway answering the given status/body, so the
// returned error carries the production FailureModelUnavailable kind (including redaction and envelope parsing).
func classifiedCooldownError(t *testing.T, status int, body string) error {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	client := ai.New(ai.Config{BaseURL: srv.URL, APIKey: "fixture-key", Model: "fixture-model"})
	_, err := client.Complete(context.Background(), "", "hello", 16)
	if err == nil {
		t.Fatal("mock gateway answer must produce an error")
	}
	if !ai.IsModelUnavailable(err) {
		t.Fatalf("mock answer %d %s classified as %v, want FailureModelUnavailable", status, body, ai.FailureKindOf(err))
	}
	return err
}

// The strict trigger must admit only explicit missing / unsupported / key-unauthorized shapes. The broad wording
// the shipped classifier accepts is pinned too, including the false-positive "model output was invalid".
func TestTerminalCooldownStrictTriggerTable(t *testing.T) {
	const codexFreeAccount = "Codex: The 'gpt-6.1-sol' model is not supported when using Codex with a ChatGPT account."
	strong := []string{
		"model_not_found",
		"Model not found",
		"The model example-model does not exist",
		"unknown model example-model",
		"invalid model id",
		"unsupported model 'foo-bar'",
		"The 'gpt-6.1-sol' model is not supported when using Codex with a ChatGPT account.",
		codexFreeAccount,
		"The 'foo-bar' model is not supported by this endpoint.",
		"model example-model is unavailable to this API key",
		"model is not available to this key",
		"The selected model is unavailable to this API key",
		"example-gateway knows no model example-model",
		"no such model: example-model",
		"not_found_error", // machine type appended by ai.LogReason for the Anthropic native shape
	}
	for _, text := range strong {
		if !strictTerminalCooldownText(text) {
			t.Errorf("strict text %q must match", text)
		}
	}
	weak := []string{
		// The reported false positive: invalid describes the model's output, not the model itself.
		"model output was invalid",
		"The model response contained an invalid JSON payload",
		"model produced an invalid completion",
		// Parameter/effort refusals the classifier keeps as FailureOther in production; the predicate is also
		// gated on ai.IsModelUnavailable, but these must not match the strong wording either.
		"Unsupported parameter: 'max_tokens' is not supported with this model.",
		"thinking is not supported for this model",
		"Unsupported value: 'none' is not supported with the 'gpt-6-astra' model.",
		"upstream model service unavailable",
		"model service is unavailable",
		"",
	}
	for _, text := range weak {
		if strictTerminalCooldownText(text) {
			t.Errorf("strict text %q must NOT match", text)
		}
	}
}

// triggerAllowed combines the classifier kind with the mode: broad accepts every classified answer, strict
// additionally requires the strong wording. The tests build kinded errors through the exported classifier result
// for real gateway bodies, so the gate is exercised with production-shaped errors rather than a hand-made kind.
func TestTerminalCooldownTriggerAllowedModes(t *testing.T) {
	strictTripBody := `{"error":{"message":"The 'gpt-6.1-sol' model is not supported when using Codex with a ChatGPT account."}}`
	weakBody := `{"error":{"message":"model output was invalid"}}`
	codeBody := `{"error":{"code":"model_not_found","message":"request rejected"}}`

	strictErr := ai.FailureKindFor(400, []byte(strictTripBody))
	if strictErr != ai.FailureModelUnavailable {
		t.Fatalf("strict fixture classified as %v, want ModelUnavailable", strictErr)
	}
	nativeBody := `{"type":"error","error":{"type":"not_found_error","message":"model: example-model"}}`
	if k := ai.FailureKindFor(404, []byte(nativeBody)); k != ai.FailureModelUnavailable {
		t.Fatalf("native anthropic fixture classified as %v, want ModelUnavailable", k)
	}
	weakKind := ai.FailureKindFor(400, []byte(weakBody))
	if weakKind != ai.FailureModelUnavailable {
		t.Fatalf("weak fixture classified as %v, want ModelUnavailable (the broad classifier must keep it)", weakKind)
	}
	codeKind := ai.FailureKindFor(404, []byte(codeBody))
	if codeKind != ai.FailureModelUnavailable {
		t.Fatalf("code fixture classified as %v, want ModelUnavailable", codeKind)
	}

	// Build errors carrying the production kind the same way the transport does.
	strongErr := classifiedCooldownError(t, 400, strictTripBody)
	weakErr := classifiedCooldownError(t, 400, weakBody)
	codeErr := classifiedCooldownError(t, 404, codeBody)
	nativeErr := classifiedCooldownError(t, 404, nativeBody)

	for _, tc := range []struct {
		name  string
		err   error
		mode  string
		allow bool
	}{
		{"strict strong wording", strongErr, terminalCooldownMatchStrict, true},
		{"strict machine code", codeErr, terminalCooldownMatchStrict, true},
		{"strict anthropic not_found type", nativeErr, terminalCooldownMatchStrict, true},
		{"strict weak output invalid", weakErr, terminalCooldownMatchStrict, false},
		{"broad weak output invalid", weakErr, terminalCooldownMatchBroad, true},
		{"broad strong wording", strongErr, terminalCooldownMatchBroad, true},
		{"nil error never trips", nil, terminalCooldownMatchBroad, false},
		{"unclassified error never trips", errors.New("transport broken"), terminalCooldownMatchBroad, false},
		{"unknown mode normalizes to strict", weakErr, "nonsense", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := terminalCooldownTriggerAllowed(tc.err, tc.mode); got != tc.allow {
				t.Fatalf("allowed = %v, want %v", got, tc.allow)
			}
		})
	}
}

// normalizeTerminalCooldownMatch pins the default and the accepted vocabulary.
func TestNormalizeTerminalCooldownMatch(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"", terminalCooldownMatchStrict},
		{"strict", terminalCooldownMatchStrict},
		{"STRICT", terminalCooldownMatchStrict},
		{" broad ", terminalCooldownMatchBroad},
		{"bogus", terminalCooldownMatchStrict},
	} {
		if got := normalizeTerminalCooldownMatch(tc.in); got != tc.want {
			t.Errorf("normalize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// The book gate honors enabled=false: trips are inert, routing serves primary, and disabling drops open entries so
// pairs already cooling down are released immediately.
func TestTerminalCooldownBookDisabledReleasesEntries(t *testing.T) {
	book := terminalCooldownBook{}
	key := terminalCooldownKey{Provider: "p", Model: "m"}
	if !book.Trip(key) {
		t.Fatal("zero-value book must start enabled and report a new period")
	}
	if !book.CoolingDown(key) {
		t.Fatal("book should cool after Trip")
	}
	book.SetEnabled(false)
	if book.Enabled() {
		t.Fatal("Enabled must report false after SetEnabled(false)")
	}
	if book.CoolingDown(key) {
		t.Fatal("disabled book must not report cooling down")
	}
	if d, _ := book.Acquire(key); d != purposeRoutePrimary {
		t.Fatalf("disabled acquire = %v, want primary", d)
	}
	if err := book.CooldownError(key); err != nil {
		t.Fatalf("disabled CooldownError = %v, want nil", err)
	}
	if book.Trip(key) {
		t.Fatal("Trip while disabled must not start a period")
	}
	// Re-enabling starts clean.
	book.SetEnabled(true)
	if book.CoolingDown(key) {
		t.Fatal("re-enabled book must start empty")
	}
	if !book.Trip(key) {
		t.Fatal("Trip after re-enable must report a new period")
	}
}

// Trip reports a new period only on the closed/half-open -> open transition: repeated trips inside one open period
// extend the term but must not ask for another owner reminder.
func TestTerminalCooldownBookTripReportsPeriodOnce(t *testing.T) {
	book := terminalCooldownBook{}
	key := terminalCooldownKey{Provider: "p", Model: "m"}
	if !book.Trip(key) {
		t.Fatal("first Trip must report the new period")
	}
	if book.Trip(key) {
		t.Fatal("second Trip while open must not report a new period")
	}
	if book.Trip(key) {
		t.Fatal("third Trip while open must not report a new period")
	}
}
