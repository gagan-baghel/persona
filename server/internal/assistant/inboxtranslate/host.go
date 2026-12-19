// Package inboxtranslate is the manager's translation (docs/apple/ios.md "Translation"): short texts in batches, a
// mail by reference, and a reply block by block as it is written, each through the translation model, with the
// answers kept in memory by model, target and text. It moved out of the root package as one component
// (docs/server/architecture.md "The assistant root package"): it reaches the rest of the assistant only through its
// Host, and the root reaches it only through its exported methods. The inbox's side of translation (the background
// pass that translates new mail into its item, and the translation an item keeps) reads and writes the inbox's book,
// so it stays in the root's inboxtranslate_wire.go.
//
//persona:layer application
package inboxtranslate

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Host is what translation takes from the rest of the assistant: the platform's base and routes, and what it asks of
// the other parts, each the root Service's member it names (docs/server/architecture.md "The assistant root package").
// The root's inboxtranslate_wire.go implements it.
type Host interface {
	platform.Base
	platform.Routes

	// MailBody is Service.inboxMailBody: one mail read in full by the hub (1 uses).
	MailBody(ctx context.Context, ref assistantwire.InboxMailRef) (assistantwire.InboxMailMessage, error)
	// MailGeneration is Service.mailGeneration: the mail folder's generation, which goes up each time the server
	// renumbers its messages, so a translation kept by a message's UID is never another message's (1 uses).
	MailGeneration(folder string) uint32
	// ModelJSON is Service.inboxModelJSON: purpose's model asked for a JSON object into out (2 uses).
	ModelJSON(ctx context.Context, purpose string, system string, input string, maxTokens int, out any) error
	// Models is Service.models (2 uses).
	Models() *models.Component
	// StoredMailTranslation is Service.storedMailTranslation: the translation an inbox item keeps of this mail, made
	// by the model fingerprint names (1 uses).
	StoredMailTranslation(ctx context.Context, ref assistantwire.InboxMailRef, target string, fingerprint string) (MailTranslation, bool)
}

// Component is translation on a Host, with the state the Service held before the move: the replies being translated
// block by block, and the translations made. A Service gets it at its first use (the root's inboxtranslate_wire.go).
type Component struct {
	host Host

	// replyTranslations are the replies being translated block by block, and those just done (inbox_translate_stream.go).
	replyTranslations replyTranslations
	// translations are the translations made, by model, text or mail and language (inbox_translate.go).
	translations translateCache
}

// New is translation on h, with nothing translated yet, as the Service's fields were.
func New(h Host) *Component { return &Component{host: h} }
