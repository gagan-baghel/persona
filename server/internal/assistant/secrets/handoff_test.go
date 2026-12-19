package secrets

import (
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extmgr"
)

// What agent_start's answer says of a hand-off's variables (handoff.go). The root's secret_handoff_test.go runs a
// hand-off through a whole Service (the hand-off rig: its card, its node and the to-do it must not leave behind).

// A value too short for secret_env (an account name, say), read after the approval, stops the start. The answer names
// the variable, the floor and what to do instead (the prompt, or a browser fill), marks the variable that was fine
// not_handed rather than granted, and carries no value or reference.
func TestHandoffCheckNamesEachFailureAndTheRestNotHanded(t *testing.T) {
	var check HandoffCheck
	if answer := check.Answer(); answer != "" {
		t.Fatalf("no variable noted, yet an answer: %q", answer)
	}
	check.Note("GITHUB_TOKEN", HandoffValueCode("HANDOFF-VALUE-x", nil), "Example Vault") // one byte under the floor
	check.Note("NPM_TOKEN", HandoffValueCode("ghp-HANDOFF-VALUE-0123456789", nil), "Example Vault")
	answer := check.Answer()
	for _, want := range []string{
		"GITHUB_TOKEN: the value is shorter than 16 bytes, so Persona could not hide it in the Agent's output; secret_env is only for secrets.",
		"Put a non-secret value such as an account name in the prompt instead",
		`browser_run page.fill(target, {secret: "op://…"})`,
		`{"name":"GITHUB_TOKEN","status":"failed","code":"too_short"}`,
		`{"name":"NPM_TOKEN","status":"not_handed"}`,
		"No agent was started.",
	} {
		if !strings.Contains(answer, want) {
			t.Fatalf("the answer lacks %q:\n%s", want, answer)
		}
	}
	if strings.Contains(answer, "granted") || strings.Contains(answer, "NPM_TOKEN:") || strings.Contains(answer, "op://Dev") ||
		strings.Contains(answer, "HANDOFF-VALUE") {
		t.Fatalf("the answer reports a grant, blames the fine variable, names a reference or carries a value:\n%s", answer)
	}
}

// A value the provider could not give fails with its provider's code (any other error: failed); one it gave is
// checked for what secret_env can carry.
func TestHandoffValueCode(t *testing.T) {
	for _, c := range []struct {
		val  string
		err  error
		want string
	}{
		{"ghp-HANDOFF-VALUE-0123456789", nil, ""},
		{"HANDOFF-VALUE-x", nil, "too_short"},
		{strings.Repeat("x", 16<<10+1), nil, "too_long"},
		{"HANDOFF-VALUE-\x00-0123456789", nil, "not_text"},
		{"", &extmgr.SecretError{Code: "not_signed_in"}, "not_signed_in"},
		{"", errors.New("the provider went away"), "failed"},
	} {
		if got := HandoffValueCode(c.val, c.err); got != c.want {
			t.Errorf("%.20q, %v: %q, want %q", c.val, c.err, got, c.want)
		}
	}
}

// The values handed over are granted, by the device that approved them or the user's Always rule.
func TestHandoffGranted(t *testing.T) {
	got := HandoffGranted([]string{"GITHUB_TOKEN", "NPM_TOKEN"}, "rule")
	if !strings.Contains(got, `secret_env: [{"name":"GITHUB_TOKEN","status":"granted"},{"name":"NPM_TOKEN","status":"granted"}]`) ||
		!strings.Contains(got, "by the user's Always rule") {
		t.Fatalf("%q", got)
	}
}

// Each failure code reads as its cause, with the limits secret_env holds values to.
func TestHandoffFailureWords(t *testing.T) {
	for code, want := range map[string]string{
		"too_short":        "shorter than 16 bytes",
		"too_long":         "longer than 16 KB",
		"not_text":         "not text",
		"provider_changed": "not the one the user approved",
		"not_signed_in":    "Example Vault is not signed in",
		"rate_limited":     "Example Vault could not give the value (rate_limited)",
	} {
		if got := handoffFailureWords(code, "Example Vault"); !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q in it", code, got, want)
		}
	}
	if got := handoffFailureWords("failed", ""); !strings.HasPrefix(got, "its secret provider could not") {
		t.Errorf("a provider with no name: %q", got)
	}
}
