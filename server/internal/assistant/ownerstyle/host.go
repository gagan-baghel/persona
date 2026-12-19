// Package ownerstyle is the owner's writing style for the assistant's drafts: the recent messages the owner typed in a
// conversation, never one an Agent or the assistant sent in their name (the sent-as-user ledger), as style samples for
// a reply draft, with the knowledge base's communication style of the chat or contact as a cold start; and the
// outbound tone adaptation, which rewrites a draft between the owner's voice and the bot's and refuses a rewrite that
// loses or adds a number, link, mention or code span. It moved out of the root package as one component
// (docs/server/architecture.md "The assistant root package"): it reaches the rest of the assistant only through its
// Host, and the root reaches it only through its exported names. The inbox's side (the target an inbox item names,
// and the inbox's visibility rules the Host answers) reads the inbox's book, so it stays in the root.
//
//persona:layer application
package ownerstyle

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
)

// Host is what owner style takes from the rest of the assistant: the platform's base and routes, and what it asks of
// the other parts, each the root Service's member it names (docs/server/architecture.md "The assistant root package").
// The root's ownerstyle_wire.go implements it.
type Host interface {
	platform.Base
	platform.Routes

	// ConversationVisibilityExcluded is Service.inboxConversationVisibilityExcluded: the inbox's visibility rules hide
	// the target's conversation (or one of the chats it resolves to) from the assistant.
	ConversationVisibilityExcluded(ctx context.Context, target Target, chats []*kb.Chat, targetIDs map[string]bool, visCfg *assistantwire.InboxVisibilityConfig) bool
	// InboxConfigFresh is Service.inboxConfigFresh: the inbox's settings, read now rather than from the cache.
	InboxConfigFresh(ctx context.Context) (assistantwire.InboxConfig, error)
	// Knowledge is Service.knowledge: the knowledge base the samples and the cold-start style are read from.
	Knowledge() *knowledge.Component
	// Models is Service.models: the tone adaptation's model, through its purpose.
	Models() *models.Component
	// RepositoryConfig is Service.repositoryConfig: the manager's config file, which says how long the sent-as-user
	// ledger keeps its rows ("" none).
	RepositoryConfig() string
	// VisibilityProviderAllowed is Service.inboxVisibilityProviderAllowed: the inbox's visibility settings let the
	// assistant read the source's messages.
	VisibilityProviderAllowed(cfg *assistantwire.InboxVisibilityConfig, source string) bool
}

// Component is owner style on a Host, with the state the Service held before the move: the tone adaptation's model
// (nil: the inbox.triage purpose's direct API client) and its cap on adaptations in flight; and the tone cards'
// resolver (tone.go; nil: no card applies). A Service gets it at its first use (the root's ownerstyle_wire.go).
type Component struct {
	host             Host
	toneAdaptLimiter outboundToneLimiter
	toneAdaptModel   outboundToneChatModel
	tone             func(context.Context, assistantwire.TonePlace) assistantwire.ToneResolution
	adaptedCards     adaptedCards // the cards recent tone adaptations wrote with (adapted.go)
}

// New is owner style on h, with no adaptation in flight and the purpose's model, as the Service's fields were.
func New(h Host) *Component { return &Component{host: h} }
