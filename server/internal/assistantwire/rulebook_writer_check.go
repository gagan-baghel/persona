package assistantwire

import "github.com/nwverse/persona/server/internal/buswire"

// MethodRulebookWriterCheck asks the assistant whether a conversation holds one of a managed rulebook's writer roles
// (docs/assistant/rulebooks.md "Who may write"). The extension manager's write gate asks it before letting a
// connector action whose declared only effect is that rulebook's ledger run without a card
// (docs/extensions/connectors.md "Write policies"). Internal to the hub and its manager: no extension calls it.
const MethodRulebookWriterCheck = "rulebooks.writer_check"

var RulebookWriterCheckMethod = buswire.Method[RulebookWriterCheckParams, RulebookWriterCheckResult]{Name: MethodRulebookWriterCheck}

// RulebookWriterCheckParams name the rulebook (its slug) and the calling conversation (its id).
type RulebookWriterCheckParams struct {
	Rulebook     string `json:"rulebook"`
	Conversation string `json:"conversation"`
}

// RulebookWriterCheckResult: Allowed when the rulebook is set up and the conversation holds one of its writer roles.
type RulebookWriterCheckResult struct {
	Allowed bool `json:"allowed"`
}
