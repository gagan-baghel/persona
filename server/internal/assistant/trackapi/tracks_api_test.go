package trackapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/infotagcap"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/supervisors/supervisionstore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/identity"
)

// fakeTrack is a registered track as the fake registry holds it.
type fakeTrack struct {
	supervisor, slug, kind, title, icon, description, template string
	cats                                                       []string
	builtin, archived                                          bool
	archivedAt                                                 *time.Time
	revision                                                   int64
	config                                                     assistantwire.TrackKindConfig
	override                                                   []byte
}

func (t *fakeTrack) Supervisor() string                    { return t.supervisor }
func (t *fakeTrack) Slug() string                          { return t.slug }
func (t *fakeTrack) Kind() string                          { return t.kind }
func (t *fakeTrack) Title() string                         { return t.title }
func (t *fakeTrack) Icon() string                          { return t.icon }
func (t *fakeTrack) Description() string                   { return t.description }
func (t *fakeTrack) DefaultCategories() []string           { return t.cats }
func (t *fakeTrack) Template() string                      { return t.template }
func (t *fakeTrack) Builtin() bool                         { return t.builtin }
func (t *fakeTrack) Archived() bool                        { return t.archived }
func (t *fakeTrack) ArchivedAt() *time.Time                { return t.archivedAt }
func (t *fakeTrack) Revision() int64                       { return t.revision }
func (t *fakeTrack) Config() assistantwire.TrackKindConfig { return t.config }
func (t *fakeTrack) Override() []byte                      { return t.override }

// fakeKind is a kind as the fake registry holds it.
type fakeKind struct {
	slug, title        string
	config             assistantwire.TrackKindConfig
	builtin, extension bool
	revision           int64
	disabled           string
}

func (k *fakeKind) Slug() string                          { return k.slug }
func (k *fakeKind) Title() string                         { return k.title }
func (k *fakeKind) Config() assistantwire.TrackKindConfig { return k.config }
func (k *fakeKind) Builtin() bool                         { return k.builtin }
func (k *fakeKind) Extension() bool                       { return k.extension }
func (k *fakeKind) Revision() int64                       { return k.revision }
func (k *fakeKind) Disabled() string                      { return k.disabled }

// write is one write the fake store took, with everything it was given.
type write struct {
	op       string // insert-track, update-track, insert-kind or update-kind
	track    db.Track
	kind     db.TrackKind
	revision int64
}

// kept is everything the fake Host records: the store's writes, the registry's invalidations, the commits, the tracks
// prepared, how many times the supervision directory was asked for, its rollbacks, and the log. The full supervisor
// transaction with a database is covered by trackdispatch/integration's TestSupervisorRoutes.
// Its lookups (the tracks, the kinds, the rules, the default directory, the writer check, the location) answer from
// the fake's rows and are not recorded. Every test compares all of it, and all of each log line but one: the line of
// rhythms that could not be made is compared up to the schedule's error, which follows it.
type kept struct {
	writes      []write
	changed     int
	commits     []string
	prepared    []string
	supervisors int
	rollbacks   int
	logs        []string
}

// fakeHost is the tracks API's Host over a fake registry that a write changes at once, as the root's does once the
// write invalidated what it read.
type fakeHost struct {
	mu       sync.Mutex
	store    platform.Store
	tracks   []*fakeTrack
	fallback *fakeTrack // simulate a registry returning a different track on a miss
	kinds    []*fakeKind
	reader   bool // SpacesWriter refuses (403)
	mux      *http.ServeMux
	routes   []string
	sched    *schedule.Component
	kept     kept
}

var _ Host = (*fakeHost)(nil)

func newFakeHost(t *testing.T) (*fakeHost, *schedHost) {
	t.Helper()
	h := &fakeHost{mux: http.NewServeMux()}
	h.store = &writeStore{h: h}
	sh := &schedHost{}
	h.sched = schedule.New(sh)
	h.kinds = []*fakeKind{
		{slug: "orchestration", title: "Orchestration", builtin: true, revision: 1, config: assistantwire.TrackKindConfig{Schema: 1, Template: "assistant"}},
		{slug: "trip", title: "Trip", revision: 2, config: assistantwire.TrackKindConfig{Schema: 1, Template: "space", DefaultCategories: []string{"finance"}}},
	}
	h.tracks = []*fakeTrack{
		{slug: "health", kind: "health", builtin: true, revision: 1, template: "health", cats: []string{"health"}},
	}
	New(h).Routes()
	return h, sh
}

func (h *fakeHost) Handle(pattern string, fn http.HandlerFunc) {
	h.routes = append(h.routes, pattern)
	h.mux.HandleFunc(pattern, fn)
}
func (h *fakeHost) Store() platform.Store                   { return h.store }
func (h *fakeHost) Location(context.Context) *time.Location { return time.UTC }
func (h *fakeHost) Logf(format string, args ...any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.kept.logs = append(h.kept.logs, fmt.Sprintf(format, args...))
}

func (h *fakeHost) Tracks(context.Context) []Track {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Track, 0, len(h.tracks))
	for _, t := range h.tracks {
		out = append(out, t)
	}
	return out
}

func (h *fakeHost) Track(_ context.Context, slug string) (Track, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if t := h.track(slug); t != nil {
		return t, true
	}
	if h.fallback != nil {
		return h.fallback, true
	}
	return nil, false
}

func (h *fakeHost) track(slug string) *fakeTrack {
	for _, t := range h.tracks {
		if t.slug == slug {
			return t
		}
	}
	return nil
}

func (h *fakeHost) Kinds(context.Context) []Kind {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Kind, 0, len(h.kinds))
	for _, k := range h.kinds {
		out = append(out, k)
	}
	return out
}

func (h *fakeHost) Kind(_ context.Context, slug string) (Kind, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if k := h.kind(slug); k != nil {
		return k, true
	}
	return nil, false
}

func (h *fakeHost) kind(slug string) *fakeKind {
	for _, k := range h.kinds {
		if k.slug == slug {
			return k
		}
	}
	return nil
}

func (h *fakeHost) TracksChanged(slug, kind string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.kept.changed++
	if kind != "" {
		h.kept.commits = append(h.kept.commits, "kind:"+kind)
	}
	if slug != "" {
		h.kept.commits = append(h.kept.commits, slug)
	}
}

func (h *fakeHost) DefaultTrackDir(slug string) string { return "tracks/" + slug }

func (h *fakeHost) PrepareTrackSoon(slug string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.kept.prepared = append(h.kept.prepared, slug)
}

// EffectiveTrackConfig is the kind's config with the track's template and categories; a "broken" template or an
// override that sets "bad" is not a valid one.
func (h *fakeHost) EffectiveTrackConfig(kind assistantwire.TrackKindConfig, template string, cats []string, override []byte) (assistantwire.TrackKindConfig, error) {
	if template == "broken" || strings.Contains(string(override), `"bad"`) {
		return assistantwire.TrackKindConfig{}, errors.New("not a valid track config")
	}
	kind.Template, kind.DefaultCategories = template, cats
	return kind, nil
}

// NormalKindConfig refuses a "broken" template and a schema above 1.
func (h *fakeHost) NormalKindConfig(c assistantwire.TrackKindConfig) (assistantwire.TrackKindConfig, error) {
	if c.Template == "broken" || c.Schema > 1 {
		return assistantwire.TrackKindConfig{}, errors.New("not a valid kind config")
	}
	c.Schema = 1
	return c, nil
}

func (h *fakeHost) KindWarnings(c assistantwire.TrackKindConfig) []string {
	if c.Supervision == "leaders" {
		return []string{"supervision_leaders"}
	}
	return nil
}

func (h *fakeHost) ValidKindSlug(slug string) bool {
	return identity.ValidTrackSlug(slug) && slug != "orchestration" && slug != "health"
}

var iconPattern = regexp.MustCompile(`^[a-z][a-zA-Z0-9_]{0,63}$`)

func (h *fakeHost) ValidTrackIcon(icon string) bool {
	return icon == "" || iconPattern.MatchString(icon)
}

func (h *fakeHost) NormalCategories(cats []string) ([]string, bool) {
	return infotagcap.Normalize(cats, []string{"finance", "health"})
}

func (h *fakeHost) SpacesWriter(w http.ResponseWriter, _ *http.Request) bool {
	if h.reader {
		apierr.Write(w, http.StatusForbidden, errors.New("only the user changes this"))
		return false
	}
	return true
}

// Supervisors is a directory over the fake's store. Only persistentStore reaches a transaction.
func (h *fakeHost) Supervisors(context.Context) supervisionstore.Directory {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.kept.supervisors++
	return supervisionstore.Open(h.store, "main", "background", nil)
}

func (h *fakeHost) Schedule() *schedule.Component { return h.sched }

// take is what the fake recorded since the last take.
func (h *fakeHost) take() kept {
	h.mu.Lock()
	defer h.mu.Unlock()
	k := h.kept
	h.kept = kept{}
	return k
}

func (h *fakeHost) sameKept(t *testing.T, want kept) {
	t.Helper()
	if got := h.take(); !reflect.DeepEqual(got, want) {
		t.Fatalf("the Host recorded\n%#v\nwant\n%#v", got, want)
	}
}

// writeStore is a store the tracks API writes to: platformtest's MemStore, and the four writes, recorded and applied
// to the fake registry. err fails every write; lost takes every write without applying it (in neither case is the
// registry changed).
type writeStore struct {
	platformtest.MemStore
	h    *fakeHost
	err  error
	lost bool
}

func (s *writeStore) InsertTrack(_ context.Context, t db.Track) error {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	s.h.kept.writes = append(s.h.kept.writes, write{op: "insert-track", track: t})
	if s.err != nil || s.lost {
		return s.err
	}
	k := s.h.kind(t.Kind)
	cfg := k.config
	cfg.Template, cfg.DefaultCategories = t.Template, t.DefaultCategories
	s.h.tracks = append(s.h.tracks, &fakeTrack{slug: t.Slug, kind: t.Kind, title: t.Title, icon: t.Icon, description: t.Description,
		template: t.Template, cats: t.DefaultCategories, revision: 1, config: cfg, override: t.ConfigOverride})
	return nil
}

func (s *writeStore) UpdateTrack(_ context.Context, t db.Track, revision int64) (int64, error) {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	s.h.kept.writes = append(s.h.kept.writes, write{op: "update-track", track: t, revision: revision})
	if s.err != nil || s.lost {
		return revision + 1, s.err
	}
	e := s.h.track(t.Slug)
	e.title, e.icon, e.description, e.template, e.cats, e.override = t.Title, t.Icon, t.Description, t.Template, t.DefaultCategories, t.ConfigOverride
	e.archivedAt, e.archived = t.ArchivedAt, t.ArchivedAt != nil
	e.revision = revision + 1
	return e.revision, nil
}

func (s *writeStore) InsertTrackKind(_ context.Context, k db.TrackKind) error {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	s.h.kept.writes = append(s.h.kept.writes, write{op: "insert-kind", kind: k})
	if s.err != nil || s.lost {
		return s.err
	}
	var cfg assistantwire.TrackKindConfig
	_ = json.Unmarshal(k.Config, &cfg)
	s.h.kinds = append(s.h.kinds, &fakeKind{slug: k.Slug, title: k.Title, config: cfg, revision: 1})
	return nil
}

func (s *writeStore) UpdateTrackKind(_ context.Context, k db.TrackKind, revision int64) (int64, error) {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	s.h.kept.writes = append(s.h.kept.writes, write{op: "update-kind", kind: k, revision: revision})
	if s.err != nil || s.lost {
		return revision + 1, s.err
	}
	e := s.h.kind(k.Slug)
	_ = json.Unmarshal(k.Config, &e.config)
	e.title, e.revision, e.disabled = k.Title, revision+1, ""
	return e.revision, nil
}

// persistentStore is a writeStore supervisionstore takes for a database (Persistent): an archive then clears the
// space's supervisor through the supervisors. Simulate a rollback at the transaction boundary.
type persistentStore struct{ writeStore }

func (s *persistentStore) Transaction(context.Context, func(pgx.Tx) error) error {
	s.h.mu.Lock()
	defer s.h.mu.Unlock()
	s.h.kept.rollbacks++
	return pgx.ErrTxCommitRollback
}
func (s *persistentStore) Tracks(context.Context) ([]db.Track, error) {
	return nil, errors.New("not reached")
}

// schedHost is the schedule's Host with no store (the schedule then starts from its default routines and keeps what it
// saves in memory). It answers only what reading, saving and announcing the schedule ask; anything else panics.
type schedHost struct {
	schedule.Host
	store     platform.Store // nil unless a test sets it before the schedule is first read
	mu        sync.Mutex
	publishes int
	events    []map[string]any
}

func (h *schedHost) Store() platform.Store                   { return h.store }
func (h *schedHost) Lang(context.Context) i18n.Lang          { return i18n.En }
func (h *schedHost) Location(context.Context) *time.Location { return time.UTC }
func (h *schedHost) Logf(string, ...any)                     {}
func (h *schedHost) ObserveStoreWriteErr(error)              {}
func (h *schedHost) Publish(context.Context) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.publishes++
}
func (h *schedHost) Event(_ context.Context, ev map[string]any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, ev)
}

// serve answers method path with body on h's routes.
func serve(h *fakeHost, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

// errorOf is the message of an error answer.
func errorOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var out struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%d %q: %v", w.Code, w.Body, err)
	}
	return out.Error
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%d %q: %v", w.Code, w.Body, err)
	}
	return out
}

func TestRoutesBindTheTracksTheKindsAndASpacesSupervisor(t *testing.T) {
	h, _ := newFakeHost(t)
	want := []string{
		"PUT /api/v1/assistant/spaces/{slug}/supervisor",
		"DELETE /api/v1/assistant/spaces/{slug}/supervisor",
		"GET /api/v1/assistant/tracks",
		"POST /api/v1/assistant/tracks",
		"PUT /api/v1/assistant/tracks/{slug}",
		"GET /api/v1/assistant/track-kinds",
		"POST /api/v1/assistant/track-kinds",
		"PUT /api/v1/assistant/track-kinds/{slug}",
		"GET /api/v1/assistant/tracks/{slug}/anchors",
		"PUT /api/v1/assistant/tracks/{slug}/anchors/{id}",
		"DELETE /api/v1/assistant/tracks/{slug}/anchors/{id}",
	}
	if !slices.Equal(h.routes, want) {
		t.Fatalf("routes %q, want %q", h.routes, want)
	}
	h.sameKept(t, kept{})
}

func TestTheListAnswersEachTrackAsTheAppsSeeIt(t *testing.T) {
	h, _ := newFakeHost(t)
	at := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	h.tracks = append(h.tracks,
		&fakeTrack{supervisor: "lead1", slug: "trip", kind: "trip", title: "Trip", icon: "airplane", description: "Lisbon",
			template: "space", revision: 3, config: assistantwire.TrackKindConfig{Schema: 1, Template: "space"}},
		&fakeTrack{supervisor: "lead2", slug: "untitled", kind: "trip", cats: []string{"finance"}, archived: true, archivedAt: &at, revision: 7})
	w := serve(h, http.MethodGet, "/api/v1/assistant/tracks", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"slug":"trip","kind":"trip","title":"Trip","icon":"airplane","description":"Lisbon","default_categories":[]`) {
		t.Fatalf("%d %s: a track with no categories of its own is listed with []", w.Code, w.Body)
	}
	want := assistantwire.Tracks{Tracks: []assistantwire.Track{
		{Slug: "health", Kind: "health", DefaultCategories: []string{"health"}, Template: "health", Builtin: true, Revision: 1, DispatchEditable: true},
		{Supervisor: assistantwire.ActiveTrackSupervisor("lead1", "Trip"), Slug: "trip", Kind: "trip", Title: "Trip", Icon: "airplane",
			Description: "Lisbon", DefaultCategories: []string{}, Template: "space", Config: assistantwire.TrackKindConfig{Schema: 1, Template: "space"},
			Revision: 3, DispatchEditable: true},
		{Supervisor: assistantwire.ActiveTrackSupervisor("lead2", "untitled"), Slug: "untitled", Kind: "trip", DefaultCategories: []string{"finance"},
			Archived: true, Revision: 7},
	}}
	if got := decode[assistantwire.Tracks](t, w); !reflect.DeepEqual(got, want) {
		t.Fatalf("list\n%#v\nwant\n%#v", got, want)
	}
	if got := WireTrack(h.tracks[1]); got.DefaultCategories == nil || len(got.DefaultCategories) != 0 {
		t.Fatalf("WireTrack: categories %#v, want []", got.DefaultCategories)
	}
	h.sameKept(t, kept{})
}

func TestTheKindListSaysWhatAnEnabledKindAsksForThatIsNotDoneYet(t *testing.T) {
	h, _ := newFakeHost(t)
	leaders := assistantwire.TrackKindConfig{Schema: 1, Template: "space", Supervision: "leaders"}
	h.kinds = append(h.kinds,
		&fakeKind{slug: "lead", title: "Led", config: leaders, revision: 4},
		&fakeKind{slug: "newer", title: "Newer", config: leaders, revision: 5, disabled: "schema"},
		&fakeKind{slug: "ext", title: "Ext", config: leaders, extension: true, revision: 6})
	w := serve(h, http.MethodGet, "/api/v1/assistant/track-kinds", "")
	want := assistantwire.TrackKinds{Kinds: []assistantwire.TrackKind{
		{Slug: "orchestration", Title: "Orchestration", Config: assistantwire.TrackKindConfig{Schema: 1, Template: "assistant"}, Builtin: true, Revision: 1},
		{Slug: "trip", Title: "Trip", Config: assistantwire.TrackKindConfig{Schema: 1, Template: "space", DefaultCategories: []string{"finance"}}, Revision: 2},
		{Slug: "lead", Title: "Led", Config: leaders, Revision: 4, Warnings: []string{"supervision_leaders"}},
		{Slug: "newer", Title: "Newer", Config: leaders, Revision: 5, Disabled: "schema"},
		{Slug: "ext", Title: "Ext", Config: leaders, Revision: 6, Warnings: []string{"supervision_leaders"}},
	}}
	if got := decode[assistantwire.TrackKinds](t, w); w.Code != http.StatusOK || !reflect.DeepEqual(got, want) {
		t.Fatalf("%d\n%#v\nwant\n%#v", w.Code, got, want)
	}
	h.sameKept(t, kept{})
}

func TestCreateWritesTheTrackAndMakesItsRhythmsScheduledTasks(t *testing.T) {
	h, sh := newFakeHost(t)
	trip := h.kind("trip")
	trip.config.Rhythms = []assistantwire.TrackRhythm{
		{Title: "Daily check-in", Cron: "0 9 * * *", Prompt: "Ask how the day went", TopicPolicy: "new", Enabled: true},
		{Title: "Weekly review", Cron: "0 18 * * 5", TZ: "Europe/Lisbon", Prompt: "Review the week", TopicPolicy: "continue"},
	}
	before := time.Now().UTC()
	w := serve(h, http.MethodPost, "/api/v1/assistant/tracks", `{"slug":"lisbon","kind":"trip","title":"  Lisbon  ","icon":"airplane","description":"May"}`)
	after := time.Now().UTC()
	wantTrack := assistantwire.Track{Slug: "lisbon", Kind: "trip", Title: "Lisbon", Icon: "airplane", Description: "May",
		DefaultCategories: []string{"finance"}, Template: "space", Revision: 1, DispatchEditable: true,
		Config: assistantwire.TrackKindConfig{Schema: 1, Template: "space", DefaultCategories: []string{"finance"}, Rhythms: trip.config.Rhythms}}
	if got := decode[assistantwire.Track](t, w); w.Code != http.StatusCreated || !reflect.DeepEqual(got, wantTrack) {
		t.Fatalf("%d\n%#v\nwant\n%#v", w.Code, got, wantTrack)
	}
	h.sameKept(t, kept{
		writes: []write{{op: "insert-track", track: db.Track{Slug: "lisbon", Kind: "trip", Title: "Lisbon", Icon: "airplane", Description: "May",
			DefaultCategories: []string{"finance"}, Template: "space", ConfigOverride: []byte("{}"), DirName: "tracks/lisbon"}}},
		changed:  1,
		prepared: []string{"lisbon"},
		logs:     []string{`tracks: "lisbon": rhythm "Weekly review" asks for Europe/Lisbon; it runs in the user's time zone (UTC)`},
	})

	sc, err := h.sched.LockedSchedule(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	tasks := slices.Clone(sc.Tasks)
	sc.Mu.Unlock()
	var made []schedule.Task
	for _, task := range tasks {
		if task.Space == "lisbon" {
			made = append(made, task)
		}
	}
	if len(made) != 2 || tasks[len(tasks)-2].ID != made[0].ID || tasks[len(tasks)-1].ID != made[1].ID {
		t.Fatalf("the rhythms' tasks %+v are not the last two of %d", made, len(tasks))
	}
	id := regexp.MustCompile(`^rt_[0-9a-f]{8}$`)
	for i, r := range trip.config.Rhythms {
		task := made[i]
		if !id.MatchString(task.ID) || task.Title != r.Title || task.Repeat != schedule.RepeatCron || task.Cron != r.Cron ||
			task.Enabled != r.Enabled || task.Prompt != r.Prompt || task.PromptSelections || task.FreshEachRun != (r.TopicPolicy == "new") ||
			task.CreatedBy != "track" || task.CreatedAt.Before(before) || task.CreatedAt.After(after) ||
			task.CreatedAt.Location() != time.UTC {
			t.Fatalf("rhythm %d became %+v", i, task)
		}
	}
	if made[0].ID == made[1].ID {
		t.Fatalf("two tasks share id %s", made[0].ID)
	}
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if sh.publishes != 1 || !reflect.DeepEqual(sh.events, []map[string]any{{"type": "assistant_schedule"}}) {
		t.Fatalf("the schedule was announced %d times, events %v", sh.publishes, sh.events)
	}
}

func TestCreateTakesTheKindsDefaultsUnlessTheRequestSetsItsOwn(t *testing.T) {
	h, sh := newFakeHost(t)
	h.kinds = append(h.kinds, &fakeKind{slug: "bare", title: "Bare", revision: 1, config: assistantwire.TrackKindConfig{Schema: 1, Template: "space"}})
	w := serve(h, http.MethodPost, "/api/v1/assistant/tracks",
		`{"slug":"own","kind":"trip","title":"Own","default_categories":["Health","bogus","health"],"template":"assistant","config_override":{"icon":"star"}}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	w = serve(h, http.MethodPost, "/api/v1/assistant/tracks", `{"slug":"bare-one","kind":"bare","title":"Bare one"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	got := h.take()
	want := kept{
		writes: []write{
			{op: "insert-track", track: db.Track{Slug: "own", Kind: "trip", Title: "Own", DefaultCategories: []string{"health"}, Template: "assistant",
				ConfigOverride: []byte(`{"icon":"star"}`), DirName: "tracks/own"}},
			{op: "insert-track", track: db.Track{Slug: "bare-one", Kind: "bare", Title: "Bare one", Template: "space",
				ConfigOverride: []byte("{}"), DirName: "tracks/bare-one"}},
		},
		changed:  2,
		prepared: []string{"own", "bare-one"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the Host recorded\n%#v\nwant\n%#v", got, want)
	}
	if got.writes[1].track.DefaultCategories != nil {
		t.Fatalf("a kind with no default categories wrote %#v, want nil", got.writes[1].track.DefaultCategories)
	}
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if sh.publishes != 0 || sh.events != nil {
		t.Fatalf("tracks with no rhythms announced the schedule: %d, %v", sh.publishes, sh.events)
	}
}

func TestCreateStandsWhenItsRhythmsCannotBeMade(t *testing.T) {
	h, sh := newFakeHost(t)
	trip := h.kind("trip")
	trip.config.Rhythms = []assistantwire.TrackRhythm{
		{Title: "Fine", Cron: "0 9 * * *", Prompt: "p", TopicPolicy: "new", Enabled: true},
		{Title: "Broken", Cron: "every day", Prompt: "p", TopicPolicy: "new", Enabled: true},
	}
	w := serve(h, http.MethodPost, "/api/v1/assistant/tracks", `{"slug":"lisbon","kind":"trip","title":"Lisbon"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	got := h.take()
	if len(got.logs) != 1 || !strings.HasPrefix(got.logs[0], `tracks: "lisbon": rhythms: `) {
		t.Fatalf("logs %q", got.logs)
	}
	got.logs = nil
	want := kept{
		writes: []write{{op: "insert-track", track: db.Track{Slug: "lisbon", Kind: "trip", Title: "Lisbon", DefaultCategories: []string{"finance"},
			Template: "space", ConfigOverride: []byte("{}"), DirName: "tracks/lisbon"}}},
		changed:  1,
		prepared: []string{"lisbon"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the Host recorded\n%#v\nwant\n%#v", got, want)
	}
	sc, err := h.sched.LockedSchedule(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Mu.Unlock()
	for _, task := range sc.Tasks {
		if task.Space == "lisbon" {
			t.Fatalf("a rhythm became %+v although another was not a valid task", task)
		}
	}
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if sh.publishes != 0 || sh.events != nil {
		t.Fatalf("the schedule was announced: %d, %v", sh.publishes, sh.events)
	}
}

func TestCreateRefusesWhatItCannotTake(t *testing.T) {
	long := strings.Repeat("é", TitleMax+1)
	for _, c := range []struct {
		name, body string
		reader     bool
		taken      bool
		store      func(h *fakeHost) platform.Store
		code       int
		msg        string
		kept       kept
	}{
		{name: "reader", body: `{"slug":"lisbon","kind":"trip","title":"Lisbon"}`, reader: true, code: 403, msg: "only the user changes this"},
		{name: "unknown field", body: `{"slug":"lisbon","kind":"trip","title":"Lisbon","color":"red"}`, code: 400, msg: `json: unknown field "color"`},
		{name: "slug", body: `{"slug":"Lisbon","kind":"trip","title":"Lisbon"}`, code: 400,
			msg: "slug: 2-32 lowercase letters, digits or dashes, starting with a letter, and not a reserved name"},
		{name: "no title", body: `{"slug":"lisbon","kind":"trip","title":"  "}`, code: 400, msg: "title: empty or longer than 80 characters"},
		{name: "long title", body: `{"slug":"lisbon","kind":"trip","title":"` + long + `"}`, code: 400, msg: "title: empty or longer than 80 characters"},
		{name: "long description", body: `{"slug":"lisbon","kind":"trip","title":"Lisbon","description":"` + strings.Repeat("d", 501) + `"}`,
			code: 400, msg: "description: longer than 500 characters"},
		{name: "icon", body: `{"slug":"lisbon","kind":"trip","title":"Lisbon","icon":"Air plane"}`, code: 400, msg: "icon: not an icon token's name"},
		{name: "too large", body: `{"slug":"lisbon","kind":"trip","title":"Lisbon","description":"` + strings.Repeat("d", 64<<10) + `"}`,
			code: 400, msg: "http: request body too large"},
		{name: "unknown kind", body: `{"slug":"lisbon","kind":"cruise","title":"Lisbon"}`, code: 400, msg: `kind: "cruise" is not an enabled kind`},
		{name: "disabled kind", body: `{"slug":"lisbon","kind":"newer","title":"Lisbon"}`, code: 400, msg: `kind: "newer" is not an enabled kind`},
		{name: "taken", body: `{"slug":"lisbon","kind":"trip","title":"Lisbon"}`, taken: true, code: 409, msg: db.ErrTrackExists.Error()},
		{name: "supervisor", body: `{"slug":"lisbon","kind":"trip","title":"Lisbon","config_override":{"supervisor":"lead1"}}`, code: 400,
			msg: supervisionstore.ErrAssignment.Error()},
		{name: "override not an object", body: `{"slug":"lisbon","kind":"trip","title":"Lisbon","config_override":[1]}`, code: 400,
			msg: "config_override: not a JSON object"},
		{name: "config", body: `{"slug":"lisbon","kind":"trip","title":"Lisbon","template":"broken"}`, code: 400, msg: "not a valid track config"},
		{name: "no store", body: `{"slug":"lisbon","kind":"trip","title":"Lisbon"}`, store: func(*fakeHost) platform.Store { return &platformtest.MemStore{} },
			code: 503, msg: "track store unavailable"},
		{name: "write fails", body: `{"slug":"lisbon","kind":"trip","title":"Lisbon"}`,
			store: func(h *fakeHost) platform.Store { return &writeStore{h: h, err: db.ErrTrackExists} }, code: 409, msg: db.ErrTrackExists.Error(),
			kept: kept{writes: []write{{op: "insert-track", track: db.Track{Slug: "lisbon", Kind: "trip", Title: "Lisbon", DefaultCategories: []string{"finance"},
				Template: "space", ConfigOverride: []byte("{}"), DirName: "tracks/lisbon"}}}, changed: 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, _ := newFakeHost(t)
			h.kinds = append(h.kinds, &fakeKind{slug: "newer", title: "Newer", revision: 1, disabled: "schema"})
			if c.taken {
				h.tracks = append(h.tracks, trip())
			}
			n := len(h.tracks)
			h.reader = c.reader
			if c.store != nil {
				h.store = c.store(h)
			}
			w := serve(h, http.MethodPost, "/api/v1/assistant/tracks", c.body)
			if w.Code != c.code || errorOf(t, w) != c.msg {
				t.Fatalf("%d %s, want %d %q", w.Code, w.Body, c.code, c.msg)
			}
			h.sameKept(t, c.kept)
			if len(h.tracks) != n {
				t.Fatalf("a refused creation registered %d tracks, want %d", len(h.tracks), n)
			}
		})
	}
}

// trip is a user's track of kind trip with no categories of its own.
func trip() *fakeTrack {
	return &fakeTrack{slug: "lisbon", kind: "trip", title: "Lisbon", icon: "airplane", description: "May", template: "space", revision: 3,
		config: assistantwire.TrackKindConfig{Schema: 1, Template: "space"}, override: []byte(`{"rhythms":[{"title":"Daily"}]}`)}
}

func TestChangeWritesTheTrackAsTheRegistryHasIt(t *testing.T) {
	h, _ := newFakeHost(t)
	h.tracks = append(h.tracks, trip())
	w := serve(h, http.MethodPut, "/api/v1/assistant/tracks/lisbon", `{"revision":3,"title":"  Porto  "}`)
	want := assistantwire.Track{Slug: "lisbon", Kind: "trip", Title: "Porto", Icon: "airplane", Description: "May", DefaultCategories: []string{},
		Template: "space", Config: assistantwire.TrackKindConfig{Schema: 1, Template: "space"}, Revision: 4, DispatchEditable: true}
	if got := decode[assistantwire.Track](t, w); w.Code != http.StatusOK || !reflect.DeepEqual(got, want) {
		t.Fatalf("%d\n%#v\nwant\n%#v", w.Code, got, want)
	}
	got := h.take()
	wantKept := kept{
		writes: []write{{op: "update-track", revision: 3, track: db.Track{Slug: "lisbon", Title: "Porto", Icon: "airplane", Description: "May",
			Template: "space", ConfigOverride: []byte(`{"rhythms":[{"title":"Daily"}]}`)}}},
		changed: 1,
		commits: []string{"lisbon"},
	}
	if !reflect.DeepEqual(got, wantKept) {
		t.Fatalf("the Host recorded\n%#v\nwant\n%#v", got, wantKept)
	}
	if got.writes[0].track.DefaultCategories != nil {
		t.Fatalf("a track with no categories of its own was written with %#v, want nil", got.writes[0].track.DefaultCategories)
	}

	// Archived: the time is set once and kept on later changes; the store is no database, so no supervisor is touched.
	w = serve(h, http.MethodPut, "/api/v1/assistant/tracks/lisbon", `{"revision":4,"archived":true,"default_categories":["finance","nope"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	got = h.take()
	at := got.writes[0].track.ArchivedAt
	if at == nil || at.Location() != time.UTC || time.Since(*at) > time.Minute {
		t.Fatalf("archived at %v", at)
	}
	wantKept = kept{
		writes: []write{{op: "update-track", revision: 4, track: db.Track{Slug: "lisbon", Title: "Porto", Icon: "airplane", Description: "May",
			DefaultCategories: []string{"finance"}, Template: "space", ConfigOverride: []byte(`{"rhythms":[{"title":"Daily"}]}`), ArchivedAt: at}}},
		changed: 1,
		commits: []string{"lisbon"},
	}
	if !reflect.DeepEqual(got, wantKept) {
		t.Fatalf("the Host recorded\n%#v\nwant\n%#v", got, wantKept)
	}
	w = serve(h, http.MethodPut, "/api/v1/assistant/tracks/lisbon", `{"revision":5,"icon":"sun"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	wantKept = kept{
		writes: []write{{op: "update-track", revision: 5, track: db.Track{Slug: "lisbon", Title: "Porto", Icon: "sun", Description: "May",
			DefaultCategories: []string{"finance"}, Template: "space", ConfigOverride: []byte(`{"rhythms":[{"title":"Daily"}]}`), ArchivedAt: at}}},
		changed: 1,
		commits: []string{"lisbon"},
	}
	h.sameKept(t, wantKept)
	w = serve(h, http.MethodPut, "/api/v1/assistant/tracks/lisbon", `{"revision":6,"archived":false}`)
	if w.Code != http.StatusOK || decode[assistantwire.Track](t, w).Archived {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	wantKept.writes[0].revision = 6
	wantKept.writes[0].track.ArchivedAt = nil
	h.sameKept(t, wantKept)
}

func TestChangeRefusesUnboundTrackBeforeWritingOrNotifying(t *testing.T) {
	for _, c := range []struct{ requested, registered string }{
		{"porto", "lisbon"},
		{"porto", ""},
		{"main", "main"},
		{"Lisbon", "Lisbon"},
	} {
		t.Run(c.requested+"-to-"+c.registered, func(t *testing.T) {
			h, _ := newFakeHost(t)
			h.fallback = trip()
			h.fallback.slug = c.registered
			h.tracks = append(h.tracks, h.fallback)
			w := serve(h, http.MethodPut, "/api/v1/assistant/tracks/"+c.requested, `{"revision":3,"title":"Renamed"}`)
			if w.Code != http.StatusNotFound || errorOf(t, w) != db.ErrTrackNotFound.Error() {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			h.sameKept(t, kept{})
		})
	}
}

func TestChangeSetsASpacesSupervisorThroughTheSupervisors(t *testing.T) {
	for _, c := range []struct{ name, body string }{
		{"supervisor", `{"revision":3,"config_override":{"rhythms":[{"title":"Daily"}],"supervisor":"lead1"}}`},
		{"archived in a database", `{"revision":3,"archived":true}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, _ := newFakeHost(t)
			h.tracks = append(h.tracks, trip())
			want := kept{supervisors: 1, changed: 1}
			if c.name == "archived in a database" {
				h.store = &persistentStore{writeStore{h: h}}
				want.rollbacks = 1
			}
			w := serve(h, http.MethodPut, "/api/v1/assistant/tracks/lisbon", c.body)
			// An unavailable directory and a rolled back transaction both invalidate the registry only.
			if w.Code != http.StatusServiceUnavailable || errorOf(t, w) != i18n.Err("http-status.unavailable").Error() {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			h.sameKept(t, want)
		})
	}
}

func TestChangeRefusesWhatItCannotTake(t *testing.T) {
	for _, c := range []struct {
		name, slug, body string
		reader           bool
		store            func(h *fakeHost) platform.Store
		code             int
		msg              string
		kept             kept
	}{
		{name: "reader", slug: "lisbon", body: `{"revision":3}`, reader: true, code: 403, msg: "only the user changes this"},
		{name: "unknown field", slug: "lisbon", body: `{"revision":3,"kind":"x"}`, code: 400, msg: `json: unknown field "kind"`},
		{name: "unknown track", slug: "porto", body: `{"revision":3}`, code: 404, msg: db.ErrTrackNotFound.Error()},
		{name: "a built-in track", slug: "main-builtin", body: `{"revision":1}`, code: 403, msg: "a built-in track is not changed"},
		{name: "the health space's title", slug: "health", body: `{"revision":1,"title":"Mine"}`, code: 403,
			msg: "built-in health track only allows editing config_override.dispatch"},
		{name: "revision", slug: "lisbon", body: `{"revision":2}`, code: 409, msg: db.ErrTrackRevision.Error()},
		{name: "no title", slug: "lisbon", body: `{"revision":3,"title":" "}`, code: 400, msg: "title: empty or longer than 80 characters"},
		{name: "icon", slug: "lisbon", body: `{"revision":3,"icon":"9"}`, code: 400, msg: "icon: not an icon token's name"},
		{name: "supervisor", slug: "lisbon", body: `{"revision":3,"config_override":{"supervisor":7}}`, code: 400,
			msg: supervisionstore.ErrAssignment.Error()},
		{name: "override not an object", slug: "lisbon", body: `{"revision":3,"config_override":"x"}`, code: 400, msg: "config_override: not a JSON object"},
		{name: "rhythms", slug: "lisbon", body: `{"revision":3,"config_override":{"rhythms":[]}}`, code: 400,
			msg: "config_override.rhythms: set only when the track is created; change its scheduled tasks instead"},
		{name: "kind disabled", slug: "old", body: `{"revision":1}`, code: 409, msg: `kind: "newer" is not enabled`},
		{name: "config", slug: "lisbon", body: `{"revision":3,"template":"broken"}`, code: 400, msg: "not a valid track config"},
		{name: "no store", slug: "lisbon", body: `{"revision":3}`, store: func(*fakeHost) platform.Store { return &platformtest.MemStore{} },
			code: 503, msg: "track store unavailable"},
		{name: "write fails", slug: "lisbon", body: `{"revision":3}`,
			store: func(h *fakeHost) platform.Store { return &writeStore{h: h, err: db.ErrTrackRevision} }, code: 409, msg: db.ErrTrackRevision.Error(),
			kept: kept{writes: []write{{op: "update-track", revision: 3, track: db.Track{Slug: "lisbon", Title: "Lisbon", Icon: "airplane", Description: "May",
				Template: "space", ConfigOverride: []byte(`{"rhythms":[{"title":"Daily"}]}`)}}}, changed: 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, _ := newFakeHost(t)
			h.kinds = append(h.kinds, &fakeKind{slug: "newer", title: "Newer", revision: 1, disabled: "schema"})
			h.tracks = append(h.tracks, trip(), &fakeTrack{slug: "main-builtin", kind: "orchestration", builtin: true, revision: 1},
				&fakeTrack{slug: "old", kind: "newer", title: "Old", revision: 1})
			h.reader = c.reader
			if c.store != nil {
				h.store = c.store(h)
			}
			w := serve(h, http.MethodPut, "/api/v1/assistant/tracks/"+c.slug, c.body)
			if w.Code != c.code || errorOf(t, w) != c.msg {
				t.Fatalf("%d %s, want %d %q", w.Code, w.Body, c.code, c.msg)
			}
			h.sameKept(t, c.kept)
		})
	}
}

func TestKindCreateAndChange(t *testing.T) {
	h, _ := newFakeHost(t)
	w := serve(h, http.MethodPost, "/api/v1/assistant/track-kinds", `{"slug":"hike","title":"  Hike ","config":{"template":"space","supervision":"leaders"}}`)
	want := assistantwire.TrackKind{Slug: "hike", Title: "Hike", Config: assistantwire.TrackKindConfig{Schema: 1, Template: "space", Supervision: "leaders"},
		Revision: 1, Warnings: []string{"supervision_leaders"}}
	if got := decode[assistantwire.TrackKind](t, w); w.Code != http.StatusCreated || !reflect.DeepEqual(got, want) {
		t.Fatalf("%d\n%#v\nwant\n%#v", w.Code, got, want)
	}
	raw, _ := json.Marshal(assistantwire.TrackKindConfig{Schema: 1, Template: "space", Supervision: "leaders"})
	h.sameKept(t, kept{writes: []write{{op: "insert-kind", kind: db.TrackKind{Slug: "hike", Title: "Hike", Config: raw}}}, changed: 1})

	w = serve(h, http.MethodPut, "/api/v1/assistant/track-kinds/hike", `{"revision":1,"title":" Long hike ","config":{"template":"assistant"}}`)
	want = assistantwire.TrackKind{Slug: "hike", Title: "Long hike", Config: assistantwire.TrackKindConfig{Schema: 1, Template: "assistant"}, Revision: 2}
	if got := decode[assistantwire.TrackKind](t, w); w.Code != http.StatusOK || !reflect.DeepEqual(got, want) {
		t.Fatalf("%d\n%#v\nwant\n%#v", w.Code, got, want)
	}
	raw, _ = json.Marshal(assistantwire.TrackKindConfig{Schema: 1, Template: "assistant"})
	h.sameKept(t, kept{writes: []write{{op: "update-kind", revision: 1, kind: db.TrackKind{Slug: "hike", Title: "Long hike", Config: raw}}}, changed: 1, commits: []string{"kind:hike"}})

	// A title alone keeps the kind's config.
	w = serve(h, http.MethodPut, "/api/v1/assistant/track-kinds/hike", `{"revision":2,"title":"Hike"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	h.sameKept(t, kept{writes: []write{{op: "update-kind", revision: 2, kind: db.TrackKind{Slug: "hike", Title: "Hike", Config: raw}}}, changed: 1, commits: []string{"kind:hike"}})
}

func TestKindCreateRefusesWhatItCannotTake(t *testing.T) {
	space, err := json.Marshal(assistantwire.TrackKindConfig{Schema: 1, Template: "space"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, body string
		reader     bool
		store      func(h *fakeHost) platform.Store
		code       int
		msg        string
		kept       kept
	}{
		{name: "reader", body: `{"slug":"hike","title":"Hike","config":{"template":"space"}}`, reader: true, code: 403, msg: "only the user changes this"},
		{name: "unknown field", body: `{"slug":"hike","title":"Hike","builtin":true}`, code: 400, msg: `json: unknown field "builtin"`},
		{name: "a built-in kind's slug", body: `{"slug":"orchestration","title":"Hike","config":{"template":"space"}}`, code: 400,
			msg: "slug: 2-32 lowercase letters, digits or dashes, starting with a letter, and not a built-in kind or a reserved name"},
		{name: "provided", body: `{"slug":"trip","title":"Hike","config":{"template":"space"}}`, code: 409, msg: `kind "trip" is already provided`},
		{name: "no title", body: `{"slug":"hike","title":"","config":{"template":"space"}}`, code: 400, msg: "title: empty or longer than 80 characters"},
		{name: "config", body: `{"slug":"hike","title":"Hike","config":{"template":"broken"}}`, code: 400, msg: "not a valid kind config"},
		{name: "no store", body: `{"slug":"hike","title":"Hike","config":{"template":"space"}}`,
			store: func(*fakeHost) platform.Store { return &platformtest.MemStore{} }, code: 503, msg: "track store unavailable"},
		{name: "write fails", body: `{"slug":"hike","title":"Hike","config":{"template":"space"}}`,
			store: func(h *fakeHost) platform.Store { return &writeStore{h: h, err: errors.New("disk")} }, code: 503,
			msg:  i18n.Err("http-status.unavailable").Error(),
			kept: kept{writes: []write{{op: "insert-kind", kind: db.TrackKind{Slug: "hike", Title: "Hike", Config: space}}}, changed: 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, _ := newFakeHost(t)
			h.reader = c.reader
			if c.store != nil {
				h.store = c.store(h)
			}
			w := serve(h, http.MethodPost, "/api/v1/assistant/track-kinds", c.body)
			if w.Code != c.code || errorOf(t, w) != c.msg {
				t.Fatalf("%d %s, want %d %q", w.Code, w.Body, c.code, c.msg)
			}
			h.sameKept(t, c.kept)
		})
	}
}

func TestKindChangeRefusesWhatItCannotTake(t *testing.T) {
	for _, c := range []struct {
		name, slug, body string
		reader, breaks   bool
		store            func(h *fakeHost) platform.Store
		code             int
		msg              string
	}{
		{name: "reader", slug: "trip", body: `{"revision":2}`, reader: true, code: 403, msg: "only the user changes this"},
		{name: "unknown field", slug: "trip", body: `{"revision":2,"slug":"x"}`, code: 400, msg: `json: unknown field "slug"`},
		{name: "unknown kind", slug: "cruise", body: `{"revision":2}`, code: 404, msg: db.ErrTrackNotFound.Error()},
		{name: "built-in", slug: "orchestration", body: `{"revision":1}`, code: 403, msg: "a built-in kind is not changed"},
		{name: "an extension's", slug: "ext", body: `{"revision":1}`, code: 403, msg: "a built-in kind is not changed"},
		{name: "revision", slug: "trip", body: `{"revision":1}`, code: 409, msg: db.ErrTrackRevision.Error()},
		{name: "no title", slug: "trip", body: `{"revision":2,"title":"  "}`, code: 400, msg: "title: empty or longer than 80 characters"},
		{name: "disabled without a config", slug: "newer", body: `{"revision":1,"title":"Newer"}`, code: 409,
			msg: "the kind is not enabled here: give it a config this assistant knows"},
		{name: "config", slug: "trip", body: `{"revision":2,"config":{"template":"broken"}}`, code: 400, msg: "not a valid kind config"},
		{name: "a track it would break", slug: "trip", body: `{"revision":2,"config":{"template":"space"}}`, breaks: true, code: 409,
			msg: `track "lisbon" would not be valid with this config: not a valid track config`},
		{name: "no store", slug: "trip", body: `{"revision":2}`, store: func(*fakeHost) platform.Store { return &platformtest.MemStore{} },
			code: 503, msg: "track store unavailable"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, _ := newFakeHost(t)
			h.kinds = append(h.kinds, &fakeKind{slug: "newer", title: "Newer", revision: 1, disabled: "schema"},
				&fakeKind{slug: "ext", title: "Ext", extension: true, revision: 1})
			// porto is of another kind and would break any config: only lisbon's own kind is checked against it.
			h.tracks = append(h.tracks, &fakeTrack{slug: "porto", kind: "other", template: "broken", revision: 1})
			if c.breaks {
				bad := trip()
				bad.override = []byte(`{"sidebar":"bad"}`)
				h.tracks = append(h.tracks, bad)
			}
			h.reader = c.reader
			if c.store != nil {
				h.store = c.store(h)
			}
			w := serve(h, http.MethodPut, "/api/v1/assistant/track-kinds/"+c.slug, c.body)
			if w.Code != c.code || errorOf(t, w) != c.msg {
				t.Fatalf("%d %s, want %d %q", w.Code, w.Body, c.code, c.msg)
			}
			h.sameKept(t, kept{})
		})
	}
}

func TestASpacesSupervisorIsSetOnlyOnAUsersTrack(t *testing.T) {
	for _, c := range []struct {
		name, method, slug string
		reader             bool
		code               int
		msg                string
		kept               kept
	}{
		{name: "reader", method: http.MethodDelete, slug: "lisbon", reader: true, code: 403, msg: "only the user changes this"},
		{name: "built-in", method: http.MethodDelete, slug: "health", code: 404, msg: db.ErrTrackNotFound.Error()},
		{name: "unknown", method: http.MethodPut, slug: "porto", code: 404, msg: db.ErrTrackNotFound.Error()},
		// The fake's directory has no database, so the change it is handed fails as unavailable.
		{name: "delete", method: http.MethodDelete, slug: "lisbon", code: 503, msg: i18n.Err("http-status.unavailable").Error(),
			kept: kept{supervisors: 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, _ := newFakeHost(t)
			h.tracks = append(h.tracks, trip())
			h.reader = c.reader
			w := serve(h, c.method, "/api/v1/assistant/spaces/"+c.slug+"/supervisor", `{"conversation_id":"lead1"}`)
			if w.Code != c.code || errorOf(t, w) != c.msg {
				t.Fatalf("%d %s, want %d %q", w.Code, w.Body, c.code, c.msg)
			}
			h.sameKept(t, c.kept)
		})
	}
}

func TestAWriteTheRegistryCannotReadBackIsAnError(t *testing.T) {
	h, _ := newFakeHost(t)
	h.kind("trip").config.Rhythms = []assistantwire.TrackRhythm{{Title: "Daily", Cron: "0 9 * * *", Prompt: "p", TopicPolicy: "new", Enabled: true}}
	h.tracks = append(h.tracks, trip())
	h.store = &writeStore{h: h, lost: true}
	for _, c := range []struct {
		method, path, body, msg string
		kept                    kept
	}{
		{http.MethodPost, "/api/v1/assistant/tracks", `{"slug":"porto","kind":"trip","title":"Porto"}`, "the track was written but cannot be read back",
			kept{writes: []write{{op: "insert-track", track: db.Track{Slug: "porto", Kind: "trip", Title: "Porto", DefaultCategories: []string{"finance"},
				Template: "space", ConfigOverride: []byte("{}"), DirName: "tracks/porto"}}}, changed: 1, prepared: []string{"porto"}}},
		{http.MethodPost, "/api/v1/assistant/track-kinds", `{"slug":"hike","title":"Hike","config":{"template":"space"}}`,
			"the kind was written but cannot be read back", kept{}},
	} {
		w := serve(h, c.method, c.path, c.body)
		if w.Code != http.StatusInternalServerError || errorOf(t, w) != c.msg {
			t.Fatalf("%s %s: %d %s", c.method, c.path, w.Code, w.Body)
		}
		got := h.take()
		if c.kept.writes == nil {
			// The kind's config as NormalKindConfig gives it.
			raw, _ := json.Marshal(assistantwire.TrackKindConfig{Schema: 1, Template: "space"})
			c.kept = kept{writes: []write{{op: "insert-kind", kind: db.TrackKind{Slug: "hike", Title: "Hike", Config: raw}}}, changed: 1}
		}
		if !reflect.DeepEqual(got, c.kept) {
			t.Fatalf("%s %s: the Host recorded\n%#v\nwant\n%#v", c.method, c.path, got, c.kept)
		}
	}
}

func TestTheHealthSpaceIsChangedOnlyThroughItsDispatch(t *testing.T) {
	h, _ := newFakeHost(t)
	w := serve(h, http.MethodPut, "/api/v1/assistant/tracks/health", `{"revision":1}`)
	want := assistantwire.Track{Slug: "health", Kind: "health", DefaultCategories: []string{"health"}, Template: "health", Builtin: true, Revision: 1,
		DispatchEditable: true}
	if got := decode[assistantwire.Track](t, w); w.Code != http.StatusOK || !reflect.DeepEqual(got, want) {
		t.Fatalf("%d\n%#v\nwant\n%#v", w.Code, got, want)
	}
	h.sameKept(t, kept{changed: 1})
	w = serve(h, http.MethodPut, "/api/v1/assistant/tracks/health", `{"revision":2}`)
	if w.Code != http.StatusConflict || errorOf(t, w) != db.ErrTrackRevision.Error() {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	h.sameKept(t, kept{})
}

func TestKindChangeAnswersAFailedWrite(t *testing.T) {
	h, _ := newFakeHost(t)
	h.store = &writeStore{h: h, err: db.ErrTrackRevision}
	w := serve(h, http.MethodPut, "/api/v1/assistant/track-kinds/trip", `{"revision":2,"title":"Trips"}`)
	if w.Code != http.StatusConflict || errorOf(t, w) != db.ErrTrackRevision.Error() {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	raw, _ := json.Marshal(assistantwire.TrackKindConfig{Schema: 1, Template: "space", DefaultCategories: []string{"finance"}})
	h.sameKept(t, kept{writes: []write{{op: "update-kind", revision: 2, kind: db.TrackKind{Slug: "trip", Title: "Trips", Config: raw}}}, changed: 1})
	h.store = &writeStore{h: h, lost: true}
	w = serve(h, http.MethodPut, "/api/v1/assistant/track-kinds/trip", `{"revision":2,"title":"Trips"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s: a kind still registered answers as it is", w.Code, w.Body)
	}
	h.sameKept(t, kept{writes: []write{{op: "update-kind", revision: 2, kind: db.TrackKind{Slug: "trip", Title: "Trips", Config: raw}}}, changed: 1, commits: []string{"kind:trip"}})
}

func TestRhythmsAreNotMadeWhenTheScheduleCannotBeReadOrSaved(t *testing.T) {
	for _, c := range []struct {
		name string
		fail func(t *testing.T, st *platformtest.MemStore, sched *schedule.Component)
	}{
		{"read", func(_ *testing.T, st *platformtest.MemStore, _ *schedule.Component) {
			st.FailSettings(errors.New("read"))
		}},
		{"save", func(t *testing.T, st *platformtest.MemStore, sched *schedule.Component) {
			sc, err := sched.LockedSchedule(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			sc.Mu.Unlock()
			st.FailPuts(errors.New("write"))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, sh := newFakeHost(t)
			st := &platformtest.MemStore{}
			sh.store = st
			c.fail(t, st, h.sched)
			h.kind("trip").config.Rhythms = []assistantwire.TrackRhythm{{Title: "Daily", Cron: "0 9 * * *", Prompt: "p", TopicPolicy: "new", Enabled: true}}
			w := serve(h, http.MethodPost, "/api/v1/assistant/tracks", `{"slug":"lisbon","kind":"trip","title":"Lisbon"}`)
			if w.Code != http.StatusCreated {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			got := h.take()
			if len(got.logs) != 1 || !strings.HasPrefix(got.logs[0], `tracks: "lisbon": rhythms: `) {
				t.Fatalf("logs %q", got.logs)
			}
			got.logs = nil
			want := kept{
				writes: []write{{op: "insert-track", track: db.Track{Slug: "lisbon", Kind: "trip", Title: "Lisbon", DefaultCategories: []string{"finance"},
					Template: "space", ConfigOverride: []byte("{}"), DirName: "tracks/lisbon"}}},
				changed:  1,
				prepared: []string{"lisbon"},
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("the Host recorded\n%#v\nwant\n%#v", got, want)
			}
			if raw, ok := st.Raw(schedule.TasksKey); ok && strings.Contains(string(raw), `"space":"lisbon"`) {
				t.Fatalf("the rhythm's task was stored: %s", raw)
			}
			sh.mu.Lock()
			defer sh.mu.Unlock()
			if sh.publishes != 0 || sh.events != nil {
				t.Fatalf("the schedule was announced: %d, %v", sh.publishes, sh.events)
			}
		})
	}
}

func TestCreateTakesATitleAndADescriptionUpToTheirLimits(t *testing.T) {
	h, _ := newFakeHost(t)
	title, description := strings.Repeat("é", TitleMax), strings.Repeat("d", 500)
	w := serve(h, http.MethodPost, "/api/v1/assistant/tracks", `{"slug":"lisbon","kind":"trip","title":"`+title+`","description":"`+description+`"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	h.sameKept(t, kept{
		writes: []write{{op: "insert-track", track: db.Track{Slug: "lisbon", Kind: "trip", Title: title, Description: description,
			DefaultCategories: []string{"finance"}, Template: "space", ConfigOverride: []byte("{}"), DirName: "tracks/lisbon"}}},
		changed:  1,
		prepared: []string{"lisbon"},
	})
}
