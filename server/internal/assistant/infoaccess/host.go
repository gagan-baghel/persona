// Package infoaccess is who may read the assistant's sensitive information, as the user sets it in the app (#13246,
// scene 6 of docs/assistant/health.md "Using information by scene"): the extensions' trust and category grants (GET,
// PUT and PATCH /api/v1/assistant/extension-trust), which only the user's own full-access client lists or changes; the
// extensions the user marked as their own, which the profile carries and the hub reads, kept between writes; what a
// removed extension was let read, forgotten (assistant.extension_trust_forget); and a conversation's information
// categories (GET and PUT /api/v1/assistant/conversations/{id}/categories). It moved out of the root package as one
// component (docs/server/architecture.md "The assistant root package"): it reaches the rest of the assistant only
// through its Host, and the root reaches it only through its exported names. The read gate itself, what the extension
// reading a request or an RPC is shown, stays in the root (extension_trust.go).
//
//persona:layer application
package infoaccess

import (
	"context"
	"net/http"

	"github.com/nwverse/persona/server/internal/assistant/platform"
)

// Host is what the extension trust's routes take from the rest of the assistant (docs/server/architecture.md "The
// assistant root package"): the routes, the platform.Base methods they use (Store, Logf, Publish), named here rather
// than embedding the whole base, a conversation's space and a track's own categories, the categories' rule, the read
// gate and the spaces' writer rule. The root's extension_trust.go implements it.
type Host interface {
	// Handle binds an HTTP route on the assistant's mux.
	Handle(pattern string, fn http.HandlerFunc)
	// Store is the assistant's durable state; nil when it runs without a database (platform.Base's).
	Store() platform.Store
	// Logf writes to the assistant's log (platform.Base's).
	Logf(format string, args ...any)
	// Publish reports the assistant's whole snapshot to the hub after a change (platform.Base's), the profile's
	// extension owners among it.
	Publish(ctx context.Context)

	// ConversationSpace is the space of conversation id ("" the assistant's own, as for no conversation), and whether
	// it could be told.
	ConversationSpace(ctx context.Context, id string) (string, bool)
	// TrackFloor is what everything from track space carries at least: its default categories (none for the main
	// space), and whether the track is one the registry knows.
	TrackFloor(ctx context.Context, space string) ([]string, bool)
	// NormalCategories are cats as the assistant keeps them: known ones only, each once, in order. ok is false when one
	// was not a known category (it is left out).
	NormalCategories(cats []string) (out []string, ok bool)
	// ExtensionHides is whether the extension reading in ctx is not shown what comes from track space (the root's
	// read gate, by the reader's grant and the track's default categories).
	ExtensionHides(ctx context.Context, space string) bool
	// SpacesWriter is whether r may change the spaces (the user, or an extension granted the spaces scope); it answers
	// 403 when not.
	SpacesWriter(w http.ResponseWriter, r *http.Request) bool
}

// Component is the extension trust's routes on a Host. Its only state is the owners cache, which the Service holds,
// so the root makes one on each use.
type Component struct {
	host   Host
	owners *OwnerCache
}

// New is the extension trust's routes on h, the owners kept between writes in owners.
func New(h Host, owners *OwnerCache) *Component { return &Component{host: h, owners: owners} }
