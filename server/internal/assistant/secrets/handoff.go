package secrets

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/sharedelegation"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/proto"
)

// What agent_start's answer says of a hand-off of secret values to one Agent run (the root's secret_handoff.go,
// docs/extensions/secret-providers.md "The hand-off to one Agent run"): each variable by its name and status, never a
// value or a reference. The root resolves the values after the approval and notes each one's outcome here before the
// start's to-do is made (#30248); it stages them right before the start. These moved out of the root package with
// their tests (docs/server/architecture.md "The assistant root package").

// The statuses of a variable in agent_start's answer.
const (
	handoffGranted  = "granted"
	handoffDeclined = "declined"
	handoffExpired  = "expired"
	handoffFailed   = "failed"
	// handoffNotHanded: its value was fine, but another variable failed, so nothing was handed over.
	handoffNotHanded = "not_handed"
)

// handoffResult is one variable's outcome, for the model: never a value or a reference.
type handoffResult struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Code   string `json:"code,omitempty"`
}

// handoffAnswer is agent_start's answer when the hand-off stopped the start.
func handoffAnswer(results []handoffResult, why string) string {
	b, _ := json.Marshal(results)
	return why + " No agent was started. secret_env: " + string(b)
}

// HandoffValueCode is why a value resolved for a hand-off cannot be handed over: when its provider could not give it
// (err), the code of its *extmgr.SecretError, else "failed"; else what secret_env cannot carry of it
// (sharedelegation.ValidateSecretValue). "" when it can be handed over.
func HandoffValueCode(val string, err error) string {
	code := sharedelegation.ValidateSecretValue(val)
	if err != nil {
		code = "failed"
		var se *extmgr.SecretError
		if errors.As(err, &se) {
			code = se.Code
		}
	}
	return code
}

// HandoffCheck is what agent_start's answer says of a hand-off's variables as their values are resolved and checked
// after the approval. A variable that fails stops the start: the answer names each one with its cause in words and
// its code, and marks the others not_handed (nothing was handed over), never with a value. The zero HandoffCheck has
// noted no variable.
type HandoffCheck struct {
	results []handoffResult
	why     []string
}

// Note notes variable name's outcome, in the order of the hand-off's variables: code is why its value cannot be
// handed over ("" when it can), provider the name of the provider the card named for it ("" when it has none).
func (c *HandoffCheck) Note(name, code, provider string) {
	if code == "" {
		c.results = append(c.results, handoffResult{Name: name, Status: handoffNotHanded})
		return
	}
	c.why = append(c.why, name+": "+handoffFailureWords(code, provider)+".")
	c.results = append(c.results, handoffResult{Name: name, Status: handoffFailed, Code: code})
}

// Answer is agent_start's answer when a variable failed; "" when none did, and the values may be handed over.
func (c *HandoffCheck) Answer() string {
	if len(c.why) == 0 {
		return ""
	}
	return handoffAnswer(c.results, "The secrets were not handed over. "+strings.Join(c.why, " "))
}

// HandoffGranted is what agent_start's answer adds once the values of the variables names were handed over, approved
// by approvedBy ("rule" or "device:<id>").
func HandoffGranted(names []string, approvedBy string) string {
	results := make([]handoffResult, 0, len(names))
	for _, name := range names {
		results = append(results, handoffResult{Name: name, Status: handoffGranted})
	}
	b, _ := json.Marshal(results)
	return sharedelegation.FormatHandoffGranted(b, approvedBy)
}

// handoffFailureWords is why a variable's value was not handed over, for the model: from code and the provider's name
// alone, never the provider's own words, a reference or a value.
func handoffFailureWords(code, provider string) string {
	provider = cmp.Or(provider, "its secret provider")
	switch code {
	case "too_short":
		return fmt.Sprintf("the value is shorter than %d bytes, so Persona could not hide it in the Agent's output; "+
			"secret_env is only for secrets. Put a non-secret value such as an account name in the prompt instead; "+
			"to sign in to a website, the assistant can fill the field itself with browser_run "+
			`page.fill(target, {secret: "op://…"})`, proto.SecretEnvValueLeast)
	case "too_long":
		return fmt.Sprintf("the value is longer than %d KB, the most a variable can carry; hand over a shorter field of "+
			"the item instead", proto.SecretEnvValueMost>>10)
	case "not_text":
		return "the value is not text (it is not UTF-8 or holds a NUL byte), so no environment variable can carry it; " +
			"hand over a text field of the item instead"
	case "provider_changed":
		return "the provider of its reference was switched off or replaced after the approval, so it is not the one " +
			"the user approved; call agent_start again to ask again"
	case "not_signed_in":
		return provider + " is not signed in; the user signs in to it, then agent_start can be called again"
	default:
		return provider + " could not give the value (" + code + ")"
	}
}
