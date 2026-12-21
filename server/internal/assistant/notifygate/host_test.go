package notifygate

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// The card sources and run lead the tests hand to New, as the root hands card_layers.go's and fleet_push.go's.
const (
	testScheduledCard  = "test_scheduled"
	testOwnerAskedCard = "test_owner_asked"
	testRunLead        = 30 * time.Second
)

// fakeHost is the gate's Host for its tests: the platform's fake base, a schedule on no store, and what the root
// answers set field by field. It records each conversation whose space the gate asked for, in order.
type fakeHost struct {
	*platformtest.FakeBase
	sched *schedule.Component
	quiet Quiet // the Service's low-distraction switch, as the root hands it to New

	mu            sync.Mutex
	tracks        []fakeTrack       // the registry's tracks
	spaces        map[string]string // session -> the space it runs in ("" the assistant's own)
	spaceUnknown  map[string]bool   // sessions whose space cannot be told
	spacesAsked   []string          // the sessions ConversationSpace was asked for, in order
	attention     assistantwire.Attention
	inbox         map[string]bool // session -> opened for the Inbox's AI twin
	originsUnread bool
	main          string
	supervisor    string
	watching      map[string]bool   // session -> running an owner-created external watch's wake
	taskOrigins   map[string]string // session -> the task it was opened for
	consumed      map[string]bool   // owner quote tokens used up
}

var _ Host = (*fakeHost)(nil)

func newFakeHost(t *testing.T) *fakeHost {
	return &fakeHost{
		FakeBase:     platformtest.NewBase(t),
		sched:        schedule.New(scheduleOnly{}),
		spaces:       map[string]string{},
		spaceUnknown: map[string]bool{},
		inbox:        map[string]bool{},
		watching:     map[string]bool{},
		taskOrigins:  map[string]string{},
		consumed:     map[string]bool{},
	}
}

func (h *fakeHost) gate() *Component {
	return New(h, &h.quiet, testScheduledCard, testOwnerAskedCard, testRunLead)
}

// fakeTrack is a registered track: its slug, whether it is archived, and its push_cap.
type fakeTrack struct {
	slug     string
	archived bool
	pushCap  string
}

func (t fakeTrack) Slug() string   { return t.slug }
func (t fakeTrack) Archived() bool { return t.archived }
func (t fakeTrack) Config() assistantwire.TrackKindConfig {
	return assistantwire.TrackKindConfig{Attention: assistantwire.TrackAttention{PushCap: t.pushCap}}
}

// track registers a track of that push_cap, and conversation session in it.
func (h *fakeHost) track(slug, pushCap string, archived bool, session string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.tracks = append(h.tracks, fakeTrack{slug: slug, archived: archived, pushCap: pushCap})
	h.spaces[session] = slug
}

// asked are the sessions ConversationSpace was asked for so far, and forgets them.
func (h *fakeHost) asked() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.spacesAsked
	h.spacesAsked = nil
	return out
}

func (h *fakeHost) AttentionNow(context.Context) assistantwire.Attention {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.attention
}

func (h *fakeHost) ConversationSpace(_ context.Context, id string) (space string, known bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.spacesAsked = append(h.spacesAsked, id)
	return h.spaces[id], !h.spaceUnknown[id]
}

func (h *fakeHost) InboxOrigin(_ context.Context, _, id string) (inbox, known bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.inbox[id], !h.originsUnread
}

func (h *fakeHost) IsMain(_ context.Context, id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return id != "" && id == h.main
}

func (h *fakeHost) MainAndSupervisor(context.Context) (main, supervisor string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.main, h.supervisor
}

func (h *fakeHost) OwnerSubscribedExternalWatch(_ context.Context, _, session string, _ time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.watching[session]
}

func (h *fakeHost) QuoteConsumed(_ context.Context, token string, _ time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.consumed[token]
}

func (h *fakeHost) consume(token string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.consumed[token] = true
}

func (h *fakeHost) Schedule() *schedule.Component { return h.sched }

func (h *fakeHost) TaskOrigin(_, session string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.taskOrigins[session]
}

func (h *fakeHost) Tracks(context.Context) []Track {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Track, len(h.tracks))
	for i, t := range h.tracks {
		out[i] = t
	}
	return out
}

// scheduleOnly is the schedule's Host for the gate's tests: no store, so the schedule reads as its default routines,
// which a test replaces. The gate reads only the schedule's tasks, live rounds and runs; any other method the embedded
// nil Host would answer panics.
type scheduleOnly struct{ schedule.Host }

func (scheduleOnly) Store() platform.Store { return nil }

func (scheduleOnly) Lang(context.Context) i18n.Lang { return i18n.En }

// setTasks replaces the schedule's tasks and runs.
func (h *fakeHost) setTasks(t *testing.T, tasks []schedule.Task, runs []schedule.ScheduleRun) {
	t.Helper()
	sc, err := h.sched.LockedSchedule(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sc.Tasks, sc.Runs = tasks, runs
	sc.Mu.Unlock()
}
