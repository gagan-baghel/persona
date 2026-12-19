package northstar

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
)

// fakeHost is the component's Host in its tests: the platform's fake, a build, and no to-do behind any session. The
// work events it is handed are kept in events.
type fakeHost struct {
	*platformtest.FakeBase
	events *[]string
}

func (fakeHost) Build() string { return "test-build" }

func (fakeHost) HistoryTimeout() time.Duration { return time.Second }

func (fakeHost) SessionTodo(context.Context, string, string) (string, bool) { return "", false }

func (fakeHost) StartEventWrite(write func()) { write() }

func (h fakeHost) WorkEvent(_ string, _ string, kind string, _ map[string]any) {
	*h.events = append(*h.events, kind)
}

func (h fakeHost) WorkEventNow(_ context.Context, _ string, _ string, kind string, _ map[string]any) {
	*h.events = append(*h.events, kind)
}

func TestNewTakesNoService(t *testing.T) {
	base := platformtest.NewBase(t)
	var events []string
	c := New(fakeHost{base, &events})
	if c.host.Store() == nil {
		t.Fatal("the component's Host hands it no store")
	}
	c.Routes()
	if got, want := base.Patterns(), []string{"GET /api/v1/assistant/north-star"}; !slices.Equal(got, want) {
		t.Fatalf("routes %v, want %v", got, want)
	}

	// A notify_user call saves when recording began before it is kept.
	c.RecordNotify(context.Background(), "mac", "s1", "")
	if !slices.Equal(events, []string{notifyEvent}) {
		t.Fatalf("work events %v, want one %s", events, notifyEvent)
	}
	raw, ok := base.MemStore().Raw(northStarSinceKey)
	if !ok || !c.northStarOn.Load() {
		t.Fatalf("recording's start not saved (%v, %v)", ok, c.northStarOn.Load())
	}
	var since northStarSince
	if err := json.Unmarshal(raw, &since); err != nil || since.Build != "test-build" || since.At.IsZero() {
		t.Fatalf("recording's start %s (%v)", raw, err)
	}
}
