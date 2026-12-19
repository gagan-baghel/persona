package assistant

import (
	"context"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/supervisors/supervisionstore"
	"github.com/nwverse/persona/server/internal/assistant/trackapi"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The tracks and track kinds API's side of the root package (#13472, #7891, internal/assistant/trackapi): the routes
// service.go binds, the names other root files read under their old names, a registered track and a kind as the
// components read them, and the Host.

// trackRoutes binds the tracks and kinds routes and a space's supervisor (service.go calls it), on a component that
// holds only its Host, then the tracks' other routes.
func (s *Service) trackRoutes() {
	trackapi.New(&trackAPIHost{s}).Routes()
	s.trackSpaceMDRoutes()      // track_space_md.go
	s.trackConversationRoutes() // track_conversations.go
	s.trackMessageRoutes()      // track_messages.go
}

// trackTitleMax bounds a track's title, in characters (space_context.go reads it).
const trackTitleMax = trackapi.TitleMax

// trackRhythmCreatedBy marks a scheduled task made from a track's rhythm (Task.CreatedBy). Only the root's tests read
// it under this name (track_settings_test.go).
const trackRhythmCreatedBy = trackapi.RhythmCreatedBy

// wireTrack is e as the apps see it. Only the root's tests call it (custody_ledger_test.go).
func wireTrack(e trackEntry) assistantwire.Track { return trackapi.WireTrack(&trackRow{e}) }

// trackRow is a registered track as the components read it (trackapi.Track, captures.Track, notifygate.Track):
// track_registry.go's trackEntry, as it is.
type trackRow struct{ e trackEntry }

func (r *trackRow) Supervisor() string                    { return r.e.Supervisor }
func (r *trackRow) Slug() string                          { return r.e.Slug }
func (r *trackRow) Kind() string                          { return r.e.Kind }
func (r *trackRow) Title() string                         { return r.e.Title }
func (r *trackRow) Icon() string                          { return r.e.Icon }
func (r *trackRow) Description() string                   { return r.e.Description }
func (r *trackRow) DefaultCategories() []string           { return r.e.DefaultCategories }
func (r *trackRow) Template() string                      { return r.e.Template }
func (r *trackRow) Builtin() bool                         { return r.e.Builtin }
func (r *trackRow) Archived() bool                        { return r.e.Archived }
func (r *trackRow) ArchivedAt() *time.Time                { return r.e.ArchivedAt }
func (r *trackRow) Revision() int64                       { return r.e.Revision }
func (r *trackRow) Config() assistantwire.TrackKindConfig { return r.e.Config }
func (r *trackRow) Override() []byte                      { return r.e.Override }
func (r *trackRow) CaptureTarget() bool                   { return r.e.Config.CaptureTarget }
func (r *trackRow) Dir() string                           { return trackRel(r.e) }

// trackAPIHost is the tracks API's Host: the Service it forwards to, held in a field (platform_host.go says why).
type trackAPIHost struct{ s *Service }

var _ trackapi.Host = (*trackAPIHost)(nil)

func (h *trackAPIHost) Handle(pattern string, fn http.HandlerFunc)  { h.s.handle(pattern, fn) }
func (h *trackAPIHost) Store() platform.Store                       { return h.s.store() }
func (h *trackAPIHost) Logf(format string, args ...any)             { h.s.logf(format, args...) }
func (h *trackAPIHost) Location(ctx context.Context) *time.Location { return h.s.location(ctx) }

func (h *trackAPIHost) Tracks(ctx context.Context) []trackapi.Track {
	list := h.s.tracks(ctx)
	out := make([]trackapi.Track, len(list))
	for i := range list {
		out[i] = &trackRow{list[i]}
	}
	return out
}

func (h *trackAPIHost) Track(ctx context.Context, slug string) (trackapi.Track, bool) {
	e, ok := h.s.trackEntryOf(ctx, slug)
	if !ok {
		return nil, false
	}
	return &trackRow{e}, true
}

func (h *trackAPIHost) Kinds(ctx context.Context) []trackapi.Kind {
	list := h.s.trackKinds(ctx)
	out := make([]trackapi.Kind, len(list))
	for i := range list {
		out[i] = list[i]
	}
	return out
}

func (h *trackAPIHost) Kind(ctx context.Context, slug string) (trackapi.Kind, bool) {
	k, ok := h.s.trackKinds(ctx).Find(slug)
	if !ok {
		return nil, false
	}
	return k, true
}

func (h *trackAPIHost) TracksChanged(slug, kind string) {
	h.s.invalidateTracks(slug, kind)
}

func (h *trackAPIHost) DefaultTrackDir(slug string) string { return h.s.defaultTrackDir(slug) }
func (h *trackAPIHost) PrepareTrackSoon(slug string)       { h.s.prepareTrackSoon(slug) }

func (h *trackAPIHost) EffectiveTrackConfig(kind assistantwire.TrackKindConfig, template string, cats []string, override []byte) (assistantwire.TrackKindConfig, error) {
	return effectiveTrackConfig(kind, template, cats, override)
}
func (h *trackAPIHost) NormalKindConfig(c assistantwire.TrackKindConfig) (assistantwire.TrackKindConfig, error) {
	return normalKindConfig(c)
}
func (h *trackAPIHost) KindWarnings(c assistantwire.TrackKindConfig) []string { return nil }
func (h *trackAPIHost) ValidKindSlug(slug string) bool                        { return validKindSlug(slug) }
func (h *trackAPIHost) ValidTrackIcon(icon string) bool                       { return validTrackIcon(icon) }
func (h *trackAPIHost) NormalCategories(cats []string) ([]string, bool) {
	return normalCategories(cats)
}
func (h *trackAPIHost) SpacesWriter(w http.ResponseWriter, r *http.Request) bool {
	return spacesWriter(w, r)
}

func (h *trackAPIHost) Supervisors(ctx context.Context) supervisionstore.Directory {
	return h.s.supervisors(ctx)
}
func (h *trackAPIHost) Schedule() *schedule.Component { return h.s.schedule() }
