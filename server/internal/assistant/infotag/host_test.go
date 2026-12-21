package infotag

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/infotagcap"
	"github.com/nwverse/persona/server/internal/assistant/infotagwait"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/db"
)

// The categories the fake Host knows, in order.
var fakeCategories = []string{"finance", "health", "work"}

// fakeHost is the tagging's Host in its tests: the platform's fake (on a fakeStore), the categories above, and the
// tracks a test gives it: each conversation's track, each track's floor and focus. A track it is not given is not
// registered.
type fakeHost struct {
	*platformtest.FakeBase
	answers infotagcap.Cache
	waiting infotagwait.Book
	spaces  map[string]string   // conversation → its track
	floors  map[string][]string // registered track → its default categories
	focus   map[string][]string // registered track → its tag_focus
	store   *fakeStore
	mc      *models.Component // optional real model component (terminal-cooldown tests)
	// noCatalogue makes Categories answer none.
	noCatalogue bool
}

var _ Host = (*fakeHost)(nil)

func (h *fakeHost) Answers() *infotagcap.Cache { return &h.answers }

func (h *fakeHost) Categories() ([]string, int) {
	if h.noCatalogue {
		return nil, 1
	}
	return fakeCategories, 1
}

func (h *fakeHost) ConversationSpace(_ context.Context, sid string) (string, bool) {
	space, ok := h.spaces[sid]
	return space, ok
}

func (h *fakeHost) Models() *models.Component {
	if h.mc != nil {
		return h.mc
	}
	return models.New(nil)
}

func (h *fakeHost) TrackFloor(_ context.Context, space string) ([]string, bool) {
	floor, ok := h.floors[space]
	return floor, ok
}

func (h *fakeHost) TrackFocus(_ context.Context, space string) ([]string, []string, bool) {
	floor, ok := h.floors[space]
	return floor, h.focus[space], ok && space != ""
}

func (h *fakeHost) Waiting() *infotagwait.Book { return &h.waiting }

// fakeStore keeps the categories in memory, beside the platform's MemStore: the rows of each conversation, a category
// the user took away kept as such.
type fakeStore struct {
	*platformtest.MemStore
	rows map[string][]db.InfoCategory
	fail error // what InfoCategories fails with, when set
}

var _ CategoryStore = (*fakeStore)(nil)

func (s *fakeStore) AddInfoCategories(_ context.Context, kind, ref string, cats []string, by, model string) error {
	if kind != db.InfoCategoryConversation {
		return fmt.Errorf("kind %q", kind)
	}
	for _, c := range cats {
		i := slices.IndexFunc(s.rows[ref], func(r db.InfoCategory) bool { return r.Category == c })
		switch {
		case i < 0:
			s.rows[ref] = append(s.rows[ref], db.InfoCategory{Ref: ref, Category: c, By: by, Model: model})
		case by == ByUser:
			s.rows[ref][i].RemovedByUser = false
		}
	}
	return nil
}

func (s *fakeStore) RemoveInfoCategories(_ context.Context, _, ref string, cats []string) error {
	for i, r := range s.rows[ref] {
		if slices.Contains(cats, r.Category) {
			s.rows[ref][i].RemovedByUser = true
		}
	}
	return nil
}

func (s *fakeStore) InfoCategories(_ context.Context, _ string, refs []string) (map[string][]db.InfoCategory, error) {
	out := map[string][]db.InfoCategory{}
	for _, ref := range refs {
		out[ref] = slices.Clone(s.rows[ref])
	}
	return out, s.fail
}

// newFake is the tagging on a fake Host with a durable store: conversation "c-health" runs in the registered track
// health (floor health, focus finance), "c-main" in the main space, "c-gone" in a track the registry does not know.
func newFake(t *testing.T) (*Component, *fakeHost) {
	t.Helper()
	h := &fakeHost{
		FakeBase: platformtest.NewBase(t),
		spaces:   map[string]string{"c-health": "health", "c-main": "", "c-gone": "gone"},
		floors:   map[string][]string{"health": {"health"}, "": nil},
		focus:    map[string][]string{"health": {"finance", "unknown"}},
		store:    &fakeStore{MemStore: &platformtest.MemStore{}, rows: map[string][]db.InfoCategory{}},
	}
	h.SetStore(h.store)
	return New(h), h
}

// New builds the tagging on a fake Host alone, so its tests compile and run without the assistant's root package,
// which is what a component is for (docs/server/architecture.md "The assistant root package"). A conversation carries
// its track's floor, and its categories are known only when its track is registered.
func TestNewTakesNoService(t *testing.T) {
	c, _ := newFake(t)
	for _, tc := range []struct {
		sid    string
		want   []string
		wantOK bool
	}{
		{"c-health", []string{"health"}, true},
		{"c-main", nil, true},
		{"c-gone", nil, false},
		{"c-nowhere", nil, false}, // its track could not be told
	} {
		cats, tagged, ok := c.CategoryState(t.Context(), tc.sid)
		if !slices.Equal(cats, tc.want) || tagged || ok != tc.wantOK {
			t.Errorf("CategoryState(%s) = %q, tagged %v, ok %v; want %q, untagged, ok %v", tc.sid, cats, tagged, ok, tc.want, tc.wantOK)
		}
	}
}

// A tagging keeps the known categories only, each once; the user's taking one away holds against any other tagger
// and only the user adds it back. A conversation tagged with none is tagged all the same.
func TestTaggingKeepsKnownCategoriesAndTheUsersRemovals(t *testing.T) {
	c, h := newFake(t)
	ctx := t.Context()
	if err := c.tagConversation(ctx, "c-main", []string{"work", "unknown", "finance", "work"}, ByModel, "m"); err != nil {
		t.Fatal(err)
	}
	var stored []string
	for _, r := range h.store.rows["c-main"] {
		stored = append(stored, r.Category)
	}
	if slices.Sort(stored); !slices.Equal(stored, []string{"finance", "work"}) {
		t.Fatalf("the store keeps %q, want the known categories only", stored)
	}
	if cats, tagged, ok := c.CategoryState(ctx, "c-main"); !slices.Equal(cats, []string{"finance", "work"}) || !tagged || !ok {
		t.Fatalf("after the model tagged = %q, tagged %v, ok %v", cats, tagged, ok)
	}
	if err := h.store.RemoveInfoCategories(ctx, db.InfoCategoryConversation, "c-main", []string{"work"}); err != nil {
		t.Fatal(err)
	}
	if err := c.tagConversation(ctx, "c-main", []string{"work"}, "agent", ""); err != nil {
		t.Fatal(err)
	}
	if cats, _, _ := c.CategoryState(ctx, "c-main"); !slices.Equal(cats, []string{"finance"}) {
		t.Fatalf("an agent added back what the user took away: %q", cats)
	}
	if err := c.tagConversation(ctx, "c-main", []string{"work"}, ByUser, ""); err != nil {
		t.Fatal(err)
	}
	if cats, _, _ := c.CategoryState(ctx, "c-main"); !slices.Equal(cats, []string{"finance", "work"}) {
		t.Fatalf("the user did not add back what they took away: %q", cats)
	}
	if err := c.keepTurnTags(ctx, "c-health", []string{"unknown"}); err != nil {
		t.Fatal(err)
	}
	if cats, tagged, ok := c.CategoryState(ctx, "c-health"); !slices.Equal(cats, []string{"health"}) || !tagged || !ok {
		t.Fatalf("tagged with none = %q, tagged %v, ok %v; want the floor, tagged", cats, tagged, ok)
	}
	h.store.fail = errors.New("store down")
	if _, _, ok := c.CategoryState(ctx, "c-main"); ok {
		t.Fatal("categories read from a failing store were taken for known")
	}
}

// A track's tagging leans toward its known tag_focus and its floor; the main space and a track the registry does not
// know lean toward nothing.
func TestFocusIsTheTracksKnownFocusAndFloor(t *testing.T) {
	c, _ := newFake(t)
	if got := c.Focus(t.Context(), "health"); !slices.Equal(got, []string{"finance", "health"}) {
		t.Errorf("Focus(health) = %q, want finance and health", got)
	}
	for _, space := range []string{"", "gone"} {
		if got := c.Focus(t.Context(), space); got != nil {
			t.Errorf("Focus(%q) = %q, want none", space, got)
		}
	}
}

// A turn's tagging runs in the background with a minute (the send gate's budget is its own); Failure says why a tagging
// failed in a few words and never with the text.
func TestTurnBudgetAndFailures(t *testing.T) {
	if turnTimeout != time.Minute {
		t.Fatalf("turnTimeout = %s, want 1m for asynchronous turn tagging", turnTimeout)
	}
	_, unconfigured := ai.New(ai.Config{}).Chat(t.Context(), ai.Request{})
	for err, want := range map[error]string{
		unconfigured:             "no model set up",
		context.DeadlineExceeded: "timed out",
		fmt.Errorf("call: %w", context.DeadlineExceeded):  "timed out",
		&ai.PausedError{Pause: ai.Pause{Reason: "quota"}}: "model paused",
		errors.New("bad answer"):                          "bad answer",
	} {
		if got := Failure(err); got != want {
			t.Errorf("Failure(%v) = %q, want %q", err, got, want)
		}
	}
}
