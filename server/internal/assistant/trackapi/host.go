// Package trackapi is the tracks and track kinds API (#13472, docs/assistant/health.md "Tracks and kinds"): the list
// of the tracks and of the kinds, the creation and the change of a track or a kind by the user (a full-access client)
// or an extension granted the spaces scope, a space's supervisor (PUT and DELETE, through supervisionstore), and a new
// track's rhythms, which become its scheduled tasks once, when it is created. It moved out of the root package as one
// component (docs/server/architecture.md "The assistant root package"): it reaches the rest of the assistant only
// through its Host, and the root reaches it only through its exported names. The registry itself, the kinds' rules and
// the effective config stay in the root (track_registry.go, track_kinds.go).
//
//persona:layer application
package trackapi

import (
	"context"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/supervisors/supervisionstore"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Host is what the tracks API takes from the rest of the assistant (docs/server/architecture.md "The assistant root
// package"): the routes, the platform.Base methods it uses (Store, Logf, Location), named here rather than embedding
// the whole base, the registry's tracks and kinds as it reads them, the registry's and the kinds' rules, the
// supervisors and the schedule. The root's tracks_api.go implements it.
type Host interface {
	// Handle binds an HTTP route on the assistant's mux.
	Handle(pattern string, fn http.HandlerFunc)
	// Store is the assistant's durable state; nil when it runs without a database (platform.Base's).
	Store() platform.Store
	// Logf writes to the assistant's log (platform.Base's).
	Logf(format string, args ...any)
	// Location is the user's time zone (platform.Base's).
	Location(ctx context.Context) *time.Location

	// Tracks are the registered tracks, archived ones included, the built-in ones first.
	Tracks(ctx context.Context) []Track
	// Track is registered track slug, archived or not; false for "" and for a slug no track has.
	Track(ctx context.Context, slug string) (Track, bool)
	// Kinds are the kinds: the built-in ones, then the user's (disabled ones included).
	Kinds(ctx context.Context) []Kind
	// Kind is kind slug among Kinds; false when there is none.
	Kind(ctx context.Context, slug string) (Kind, bool)
	// TracksChanged drops what the assistant read of the registry, so the next lookup reads it again.
	// Pass the committed track slug or kind slug to wake affected readers.
	// Failed writes and cache-only invalidations pass two empty strings.
	TracksChanged(slug, kind string)
	// DefaultTrackDir is a new track's directory, relative to the state directory.
	DefaultTrackDir(slug string) string
	// PrepareTrackSoon prepares track slug's directory on the assistant's computer, in the background.
	PrepareTrackSoon(slug string)

	// EffectiveTrackConfig is a track's effective config: its kind's config with its template, default categories and
	// override; an error when they do not make a valid config.
	EffectiveTrackConfig(kind assistantwire.TrackKindConfig, template string, cats []string, override []byte) (assistantwire.TrackKindConfig, error)
	// NormalKindConfig is c as the assistant keeps a kind's config; an error when it is not a valid one.
	NormalKindConfig(c assistantwire.TrackKindConfig) (assistantwire.TrackKindConfig, error)
	// KindWarnings are what config c asks that the assistant does not do yet.
	KindWarnings(c assistantwire.TrackKindConfig) []string
	// ValidKindSlug is whether slug may name a user's kind.
	ValidKindSlug(slug string) bool
	// ValidTrackIcon is whether icon is empty or an icon token's name.
	ValidTrackIcon(icon string) bool
	// NormalCategories are cats as the assistant keeps them: known ones only, each once, in order. ok is false when one
	// was not a known category (it is left out).
	NormalCategories(cats []string) (out []string, ok bool)
	// SpacesWriter is whether r may change the spaces (the user, or an extension granted the spaces scope); it answers
	// 403 when not.
	SpacesWriter(w http.ResponseWriter, r *http.Request) bool

	// Supervisors are the supervisors' directory a space's supervisor is set in.
	Supervisors(ctx context.Context) supervisionstore.Directory
	// Schedule is the assistant's schedule, which a new track's rhythms are added to.
	Schedule() *schedule.Component
}

// Track is a registered track as the tracks API reads it: each field as the registry has it, nil slices left nil.
type Track interface {
	// Supervisor is the id of the conversation that supervises the space; "" when none does.
	Supervisor() string
	Slug() string
	Kind() string
	Title() string
	Icon() string
	Description() string
	// DefaultCategories are the information categories everything produced in the track carries at least.
	DefaultCategories() []string
	Template() string
	Builtin() bool
	Archived() bool
	// ArchivedAt is when it was archived (nil: it is not).
	ArchivedAt() *time.Time
	Revision() int64
	// Config is the track's effective config: its kind's, with what the track sets.
	Config() assistantwire.TrackKindConfig
	// Override is what the track sets apart from its kind (config_override), as stored.
	Override() []byte
}

// Kind is a track kind as the tracks API reads it.
type Kind interface {
	Slug() string
	Title() string
	Config() assistantwire.TrackKindConfig
	Builtin() bool
	// Extension marks a kind an extension contributes: like a built-in one, it is not changed through this API.
	Extension() bool
	Revision() int64
	// Disabled says why the kind is not enabled ("" when it is).
	Disabled() string
}

// Component is the tracks API on a Host. It keeps no state of its own: the root makes one when it binds the routes.
type Component struct {
	host Host
}

// New is the tracks API on h.
func New(h Host) *Component { return &Component{host: h} }
