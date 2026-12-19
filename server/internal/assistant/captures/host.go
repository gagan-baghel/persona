// Package captures is quick capture (#13502, docs/assistant/health.md "Quick capture"): what the user jots down from
// the share sheet, the watch, Siri or the web (GET and POST /api/v1/assistant/captures) goes into a list of its own,
// never into a conversation. A work loop sorts each capture into a track that takes captures and tags its information
// categories in one model call, files the ones it is sure of into that track's inbox/ on the assistant's computer and
// tells the owner quietly; the briefings get its lines. It moved out of the root package as one component
// (docs/server/architecture.md "The assistant root package"): it reaches the rest of the assistant only through its
// Host, and the root reaches it only through its exported names.
//
//persona:layer application
package captures

import (
	"context"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Host is what quick capture takes from the rest of the assistant: the routes, the six methods of platform.Base it
// uses (named here rather than embedding the whole base), and what it asks of the models, the settings, the tracks,
// the nodes and the pushes in its own words (docs/server/architecture.md "The assistant root package"). The root's
// capture_sort.go implements it.
type Host interface {
	platform.Routes

	// Store is the assistant's durable state; nil when it runs without a database (platform.Base's).
	Store() platform.Store
	// Lang is the user's language (platform.Base's).
	Lang(ctx context.Context) i18n.Lang
	// Location is the user's time zone (platform.Base's).
	Location(ctx context.Context) *time.Location
	// Call is a device.call to one of the user's machines, its answer read into out (platform.Base's).
	Call(ctx context.Context, device, method string, params, out any) error
	// Device is the user's machine by id; false when the hub has none (platform.Base's).
	Device(ctx context.Context, id string) (assistantwire.Device, bool)
	// Logf writes to the assistant's log (platform.Base's).
	Logf(format string, args ...any)

	// Models are the assistant's models, of which quick capture calls the capture.sort use's.
	Models() *models.Component
	// OwnMachine is the assistant's computer as the settings name it; "" when none is set.
	OwnMachine(ctx context.Context) string
	// SpaceTracks are the slugs of the tracks with a directory of their own here (SpaceTrack), sorted.
	SpaceTracks(ctx context.Context) []string
	// SpaceTrack is registered track slug when it has a directory of its own here: not the health space, not
	// archived, its template space, its directory in this manager's tracks directory.
	SpaceTrack(ctx context.Context, slug string) (Track, bool)
	// Track is registered track slug; false for "" and for a slug no track has.
	Track(ctx context.Context, slug string) (Track, bool)
	// NormalCategories are cats as the manager keeps them: known ones only, each once, in order. ok is false when one
	// was not a known category (it is left out).
	NormalCategories(cats []string) (out []string, ok bool)
	// UserOnly is whether r came from a full-access client (the user's own devices); it answers 403 when not.
	UserOnly(w http.ResponseWriter, r *http.Request) bool
	// TrackInboxNode is whether machine's node writes into a track's inbox/ (nodeproto.TrackInbox).
	TrackInboxNode(machine string) bool
	// PushCaptureSorted pushes n to the owner under the card source of a capture sorted and filed.
	PushCaptureSorted(ctx context.Context, n assistantwire.Notification)
}

// Track is a registered track as quick capture reads it.
type Track interface {
	Slug() string
	Title() string
	Description() string
	// DefaultCategories are the information categories everything produced in the track carries at least.
	DefaultCategories() []string
	// CaptureTarget is whether the track's effective config takes captures.
	CaptureTarget() bool
	// Dir is the track's directory relative to the home, as on assistant.prepare.
	Dir() string
}

// Component is quick capture on a Host. Its only state is the Service's Work, which wakes the loop, so the root makes
// one on each use.
type Component struct {
	host Host
	work *Work
}

// New is quick capture on h, its loop woken through w.
func New(h Host, w *Work) *Component { return &Component{host: h, work: w} }
