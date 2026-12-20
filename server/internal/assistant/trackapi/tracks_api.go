package trackapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/infoaccess"
	"github.com/nwverse/persona/server/internal/assistant/spaceanchor"
	"github.com/nwverse/persona/server/internal/assistant/spaceprofile/spaceprofileadapt"
	"github.com/nwverse/persona/server/internal/assistant/supervisors/supervisionstore"
	"github.com/nwverse/persona/server/internal/assistant/trackdispatch"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/identity"
)

// The tracks and track kinds API (#13472, docs/assistant/health.md "Tracks and kinds"): reads list everything, the
// built-in ones and archived ones included; only the user (a full-access client) creates or changes a track or a kind,
// and never a built-in one. A change is made against the revision it was read at (409 when another came first).

// trackWriteStore writes the registry.
type trackWriteStore interface {
	InsertTrack(ctx context.Context, t db.Track) error
	UpdateTrack(ctx context.Context, t db.Track, revision int64) (int64, error)
	InsertTrackKind(ctx context.Context, k db.TrackKind) error
	UpdateTrackKind(ctx context.Context, k db.TrackKind, revision int64) (int64, error)
}

var _ trackWriteStore = (*db.DB)(nil)

// Limits of what a track or a kind is called.
const (
	TitleMax            = 80
	trackDescriptionMax = 500
	trackBodyMax        = 64 << 10
)

// Routes binds the tracks and kinds routes and a space's supervisor (PUT and DELETE, supervisionstore.Routes) on the
// Host's mux. The root binds the rest of the tracks' routes after them (track_space_md.go, track_conversations.go,
// track_messages.go).
func (c *Component) Routes() {
	supervisionstore.Routes(c.host.Handle, c.host.Supervisors, c.host.SpacesWriter, func(ctx context.Context, slug string) bool {
		e, ok := c.host.Track(ctx, slug)
		return ok && !e.Builtin()
	})
	c.host.Handle("GET /api/v1/assistant/tracks", c.trackList)
	c.host.Handle("POST /api/v1/assistant/tracks", c.trackCreate)
	c.host.Handle("PUT /api/v1/assistant/tracks/{slug}", c.trackChange)
	c.host.Handle("GET /api/v1/assistant/track-kinds", c.trackKindList)
	c.host.Handle("POST /api/v1/assistant/track-kinds", c.trackKindCreate)
	c.host.Handle("PUT /api/v1/assistant/track-kinds/{slug}", c.trackKindChange)
	c.messageRoutes()

	// Discussion anchors are user-only even for extensions holding the spaces scope: extwire/spaces_scopes.go
	// deliberately does not name these routes.
	anchors := spaceanchor.NewHTTP(
		func() any { return c.host.Store() },
		func(ctx context.Context, slug string) (spaceanchor.Space, bool) {
			e, ok := c.host.Track(ctx, slug)
			if !ok || e.Archived() || e.Builtin() {
				return spaceanchor.Space{}, false
			}
			p := spaceprofileadapt.FromConfig(e.Slug(), "", e.Config(), "")
			return spaceanchor.Space{Slug: e.Slug(), Title: cmp.Or(e.Title(), e.Slug()),
				Projects: p.Projects, ContextMode: p.ContextMode}, true
		},
		infoaccess.UserOnly, c.host.Logf)
	c.host.Handle("GET /api/v1/assistant/tracks/{slug}/anchors", anchors.ServeHTTP)
	c.host.Handle("PUT /api/v1/assistant/tracks/{slug}/anchors/{id}", anchors.ServeHTTP)
	c.host.Handle("DELETE /api/v1/assistant/tracks/{slug}/anchors/{id}", anchors.ServeHTTP)
}

// WireTrack is e as the apps see it.
func WireTrack(e Track) assistantwire.Track {
	cats := e.DefaultCategories()
	if cats == nil {
		cats = []string{}
	}
	return assistantwire.Track{Supervisor: assistantwire.ActiveTrackSupervisor(e.Supervisor(), cmp.Or(e.Title(), e.Slug())), Slug: e.Slug(), Kind: e.Kind(), Title: e.Title(), Icon: e.Icon(), Description: e.Description(),
		DefaultCategories: cats, Template: e.Template(), Config: e.Config(), Builtin: e.Builtin(), Archived: e.Archived(), Revision: e.Revision(),
		DispatchEditable: trackdispatch.Editable(e.Slug(), e.Builtin(), e.Archived())}
}

// wireKind is k as the apps see it.
func (c *Component) wireKind(k Kind) assistantwire.TrackKind {
	out := assistantwire.TrackKind{Slug: k.Slug(), Title: k.Title(), Config: k.Config(), Builtin: k.Builtin(), Revision: k.Revision(), Disabled: k.Disabled()}
	if k.Disabled() == "" {
		out.Warnings = c.host.KindWarnings(k.Config())
	}
	return out
}

// checkTrackText checks a title (required) and a description and an icon.
func (c *Component) checkTrackText(title, description, icon string) error {
	if strings.TrimSpace(title) == "" || utf8.RuneCountInString(title) > TitleMax {
		return fmt.Errorf("title: empty or longer than %d characters", TitleMax)
	}
	if utf8.RuneCountInString(description) > trackDescriptionMax {
		return fmt.Errorf("description: longer than %d characters", trackDescriptionMax)
	}
	if !c.host.ValidTrackIcon(icon) {
		return errors.New("icon: not an icon token's name")
	}
	return nil
}

// trackWriter is the store a write goes to, or answers 503.
func (c *Component) trackWriter(w http.ResponseWriter) (trackWriteStore, bool) {
	st, ok := c.host.Store().(trackWriteStore)
	if !ok {
		apierr.Write(w, http.StatusServiceUnavailable, errors.New("track store unavailable"))
	}
	return st, ok
}

// decodeTrackBody reads r's JSON body into v, refusing fields it does not know.
func decodeTrackBody(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, trackBodyMax))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return false
	}
	return true
}

func (c *Component) trackList(w http.ResponseWriter, r *http.Request) {
	out := assistantwire.Tracks{Tracks: []assistantwire.Track{}}
	for _, e := range c.host.Tracks(r.Context()) {
		out.Tracks = append(out.Tracks, WireTrack(e))
	}
	apierr.WriteJSON(w, out)
}

func (c *Component) trackCreate(w http.ResponseWriter, r *http.Request) {
	if !c.host.SpacesWriter(w, r) {
		return
	}
	var in assistantwire.TrackCreate
	if !decodeTrackBody(w, r, &in) {
		return
	}
	if !identity.ValidTrackSlug(in.Slug) {
		apierr.Write(w, http.StatusBadRequest, errors.New("slug: 2-32 lowercase letters, digits or dashes, starting with a letter, and not a reserved name"))
		return
	}
	if err := c.checkTrackText(in.Title, in.Description, in.Icon); err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return
	}
	ctx := r.Context()
	kind, ok := c.host.Kind(ctx, in.Kind)
	if !ok || kind.Disabled() != "" {
		apierr.Write(w, http.StatusBadRequest, fmt.Errorf("kind: %q is not an enabled kind", in.Kind))
		return
	}
	if _, taken := c.host.Track(ctx, in.Slug); taken {
		apierr.Write(w, http.StatusConflict, db.ErrTrackExists)
		return
	}
	template, cats := kind.Config().Template, kind.Config().DefaultCategories
	if in.Template != "" {
		template = in.Template
	}
	if in.DefaultCategories != nil {
		cats = in.DefaultCategories
	}
	if _, id, err := supervisionstore.SplitOverride(in.ConfigOverride); err != nil || id != nil {
		apierr.Write(w, http.StatusBadRequest, supervisionstore.ErrAssignment)
		return
	}
	override, err := trackdispatch.NormalOverride(in.ConfigOverride)
	if err == nil {
		_, err = c.host.EffectiveTrackConfig(kind.Config(), template, cats, override)
	}
	if err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return
	}
	cats, _ = c.host.NormalCategories(cats)
	st, ok := c.trackWriter(w)
	if !ok {
		return
	}
	row := db.Track{Slug: in.Slug, Kind: kind.Slug(), Title: strings.TrimSpace(in.Title), Icon: in.Icon, Description: in.Description,
		DefaultCategories: cats, Template: template, ConfigOverride: override, DirName: c.host.DefaultTrackDir(in.Slug)}
	err = st.InsertTrack(ctx, row)
	c.host.TracksChanged("", "")
	if err != nil {
		supervisionstore.WriteError(w, err)
		return
	}
	c.host.PrepareTrackSoon(in.Slug)
	if e, ok := c.host.Track(ctx, in.Slug); ok {
		// Its rhythms become its scheduled tasks once, now (track_rhythms.go); the track stands either way.
		if err := c.createTrackRhythms(ctx, e); err != nil {
			c.host.Logf("tracks: %q: rhythms: %v", in.Slug, err)
		}
	}
	c.answerTrack(ctx, w, in.Slug, http.StatusCreated)
}

func (c *Component) trackChange(w http.ResponseWriter, r *http.Request) {
	if !c.host.SpacesWriter(w, r) {
		return
	}
	requested := r.PathValue("slug")
	var in assistantwire.TrackChange
	if !decodeTrackBody(w, r, &in) {
		return
	}
	ctx := r.Context()
	e, ok := c.host.Track(ctx, requested)
	if !ok || e == nil {
		// A row left out (its kind not enabled, or not valid here) is not changed through this API either.
		apierr.Write(w, http.StatusNotFound, db.ErrTrackNotFound)
		return
	}
	// Use one registry identity for the write and its notification. Never accept a fallback or an alias.
	slug := e.Slug()
	if slug == "" || slug != requested || (!e.Builtin() && !identity.ValidTrackSlug(slug)) {
		apierr.Write(w, http.StatusNotFound, db.ErrTrackNotFound)
		return
	}
	if e.Builtin() {
		if status, err := trackdispatch.UpdateBuiltin(ctx, c.host.Store(), slug, e.Revision(), in); err != nil {
			apierr.Write(w, status, err)
			return
		}
		c.host.TracksChanged("", "")
		c.answerTrack(ctx, w, slug, http.StatusOK)
		return
	}
	if in.Revision != e.Revision() {
		apierr.Write(w, http.StatusConflict, db.ErrTrackRevision)
		return
	}
	row := db.Track{Slug: slug, Title: e.Title(), Icon: e.Icon(), Description: e.Description(), DefaultCategories: e.DefaultCategories(),
		Template: e.Template(), ConfigOverride: e.Override(), ArchivedAt: e.ArchivedAt()}
	row = trackdispatch.ApplyEdit(row, in)
	if err := c.checkTrackText(row.Title, row.Description, row.Icon); err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return
	}
	raw, lead, err := supervisionstore.SplitOverride(in.ConfigOverride)
	if err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return
	}
	if raw != nil {
		if row.ConfigOverride, err = trackdispatch.NormalOverride(raw); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		if err = trackdispatch.RhythmsUnchanged(e.Override(), row.ConfigOverride); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
	}
	kind, ok := c.host.Kind(ctx, e.Kind())
	if !ok || kind.Disabled() != "" {
		apierr.Write(w, http.StatusConflict, fmt.Errorf("kind: %q is not enabled", e.Kind()))
		return
	}
	if _, err = c.host.EffectiveTrackConfig(kind.Config(), row.Template, row.DefaultCategories, row.ConfigOverride); err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return
	}
	row.DefaultCategories, _ = c.host.NormalCategories(row.DefaultCategories)
	st, ok := c.trackWriter(w)
	if !ok {
		return
	}
	if row.ArchivedAt != nil && lead == nil && supervisionstore.Persistent(st) {
		lead = new(string)
	}
	if lead != nil {
		row.Revision = in.Revision
		err = c.host.Supervisors(ctx).SetSpaceSupervisor(ctx, slug, *lead, &row)
	} else {
		_, err = st.UpdateTrack(ctx, row, in.Revision)
	}
	if err != nil {
		c.host.TracksChanged("", "")
		supervisionstore.WriteError(w, err)
		return
	}
	c.host.TracksChanged(e.Slug(), "")
	c.answerTrack(ctx, w, slug, http.StatusOK)
}

// answerTrack answers with track slug as the registry has it now.
func (c *Component) answerTrack(ctx context.Context, w http.ResponseWriter, slug string, status int) {
	e, ok := c.host.Track(ctx, slug)
	if !ok {
		apierr.Write(w, http.StatusInternalServerError, errors.New("the track was written but cannot be read back"))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(WireTrack(e))
}

func (c *Component) trackKindList(w http.ResponseWriter, r *http.Request) {
	out := assistantwire.TrackKinds{Kinds: []assistantwire.TrackKind{}}
	for _, k := range c.host.Kinds(r.Context()) {
		out.Kinds = append(out.Kinds, c.wireKind(k))
	}
	apierr.WriteJSON(w, out)
}

func (c *Component) trackKindCreate(w http.ResponseWriter, r *http.Request) {
	if !c.host.SpacesWriter(w, r) {
		return
	}
	var in assistantwire.TrackKindCreate
	if !decodeTrackBody(w, r, &in) {
		return
	}
	if !c.host.ValidKindSlug(in.Slug) {
		apierr.Write(w, http.StatusBadRequest, errors.New("slug: 2-32 lowercase letters, digits or dashes, starting with a letter, and not a built-in kind or a reserved name"))
		return
	}
	if _, ok := c.host.Kind(r.Context(), in.Slug); ok {
		apierr.Write(w, http.StatusConflict, fmt.Errorf("kind %q is already provided", in.Slug))
		return
	}
	if err := c.checkTrackText(in.Title, "", ""); err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return
	}
	cfg, err := c.host.NormalKindConfig(in.Config)
	if err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		apierr.Write(w, http.StatusInternalServerError, err)
		return
	}
	st, ok := c.trackWriter(w)
	if !ok {
		return
	}
	ctx := r.Context()
	err = st.InsertTrackKind(ctx, db.TrackKind{Slug: in.Slug, Title: strings.TrimSpace(in.Title), Config: raw})
	c.host.TracksChanged("", "")
	if err != nil {
		supervisionstore.WriteError(w, err)
		return
	}
	c.answerKind(ctx, w, in.Slug, http.StatusCreated)
}

func (c *Component) trackKindChange(w http.ResponseWriter, r *http.Request) {
	if !c.host.SpacesWriter(w, r) {
		return
	}
	slug := r.PathValue("slug")
	var in assistantwire.TrackKindChange
	if !decodeTrackBody(w, r, &in) {
		return
	}
	ctx := r.Context()
	k, ok := c.host.Kind(ctx, slug)
	if !ok {
		apierr.Write(w, http.StatusNotFound, db.ErrTrackNotFound)
		return
	}
	if k.Builtin() || k.Extension() {
		apierr.Write(w, http.StatusForbidden, errors.New("a built-in kind is not changed"))
		return
	}
	if in.Revision != k.Revision() {
		apierr.Write(w, http.StatusConflict, db.ErrTrackRevision)
		return
	}
	title, cfg := k.Title(), k.Config()
	if in.Title != nil {
		title = strings.TrimSpace(*in.Title)
	}
	if err := c.checkTrackText(title, "", ""); err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return
	}
	if in.Config != nil {
		cfg = *in.Config
	} else if k.Disabled() != "" {
		apierr.Write(w, http.StatusConflict, errors.New("the kind is not enabled here: give it a config this assistant knows"))
		return
	}
	cfg, err := c.host.NormalKindConfig(cfg)
	if err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return
	}
	if err := c.kindFitsTracks(ctx, slug, cfg); err != nil {
		apierr.Write(w, http.StatusConflict, err)
		return
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		apierr.Write(w, http.StatusInternalServerError, err)
		return
	}
	st, ok := c.trackWriter(w)
	if !ok {
		return
	}
	_, err = st.UpdateTrackKind(ctx, db.TrackKind{Slug: slug, Title: title, Config: raw}, in.Revision)
	if err != nil {
		c.host.TracksChanged("", "")
		supervisionstore.WriteError(w, err)
		return
	}
	c.host.TracksChanged("", slug)
	c.answerKind(ctx, w, slug, http.StatusOK)
}

// kindFitsTracks: config cfg for kind slug leaves every one of its tracks valid (a track's override over it), so a
// kind change never drops a track.
func (c *Component) kindFitsTracks(ctx context.Context, slug string, cfg assistantwire.TrackKindConfig) error {
	for _, e := range c.host.Tracks(ctx) {
		if e.Kind() != slug {
			continue
		}
		if _, err := c.host.EffectiveTrackConfig(cfg, e.Template(), e.DefaultCategories(), e.Override()); err != nil {
			return fmt.Errorf("track %q would not be valid with this config: %w", e.Slug(), err)
		}
	}
	return nil
}

// answerKind answers with kind slug as the registry has it now.
func (c *Component) answerKind(ctx context.Context, w http.ResponseWriter, slug string, status int) {
	k, ok := c.host.Kind(ctx, slug)
	if !ok {
		apierr.Write(w, http.StatusInternalServerError, errors.New("the kind was written but cannot be read back"))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(c.wireKind(k))
}
