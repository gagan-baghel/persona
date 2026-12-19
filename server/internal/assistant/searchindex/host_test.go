package searchindex

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// fakeHost is the component's Host in its tests: the platform's fake, and a conversation list of its own. Nothing is
// deleted and the store is no database, so the index holds nothing and a search answers the titles alone.
type fakeHost struct {
	*platformtest.FakeBase
	list  []proto.Session
	fence sync.RWMutex
}

func (*fakeHost) ConversationAvailable(context.Context, string, string) error { return nil }

func (*fakeHost) ConversationDeleted(context.Context, string, string) (bool, error) {
	return false, nil
}

func (h *fakeHost) Conversations(context.Context) ([]proto.Session, string) {
	return slices.Clone(h.list), "main"
}

func (h *fakeHost) DeletionFence() sync.Locker { return h.fence.RLocker() }

func (*fakeHost) DeletionLedger(context.Context) func(string, string) bool { return nil }

func (*fakeHost) MachineID(context.Context) string { return "server" }

func (*fakeHost) OwnerLines(context.Context, proto.Session, []db.SearchItemRow, []proto.Item) {}

func (*fakeHost) StoreDurable() bool { return false }

// New builds the component on a fake Host alone, so the component's tests compile and run without the assistant's root
// package, which is what a component is for (docs/server/architecture.md "The assistant root package"); its route is
// the one the apps call.
func TestNewTakesNoService(t *testing.T) {
	base := platformtest.NewBase(t)
	c := New(&fakeHost{FakeBase: base})
	if c.host.Store() == nil {
		t.Fatal("the component's Host hands it no store")
	}
	c.Routes()
	if got, want := base.Patterns(), []string{"GET /api/v1/assistant/search"}; !slices.Equal(got, want) {
		t.Fatalf("routes %v, want %v", got, want)
	}
}

// Without a database there is no index: a search finds conversations by their titles alone and says it is partial,
// the sweep has nothing to read, and the loop ends at once.
func TestSearchWithoutAnIndexAnswersTitles(t *testing.T) {
	base := platformtest.NewBase(t)
	c := New(&fakeHost{FakeBase: base, list: []proto.Session{
		{SessionID: "trip", Title: "Weekend trip", Assistant: true, Rev: 1},
		{SessionID: "notes", Title: "Notes", Assistant: true, Rev: 1},
	}})
	c.Routes()
	if next := c.searchSweep(context.Background()); next != searchRetryAfter {
		t.Fatalf("a sweep without a store comes back in %v, want %v", next, searchRetryAfter)
	}
	c.Loop(context.Background()) // returns at once: nothing to keep current
	w := httptest.NewRecorder()
	base.Route("GET /api/v1/assistant/search")(w, httptest.NewRequest(http.MethodGet, "/api/v1/assistant/search?q=trip", nil))
	var answer searchAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil || w.Code != http.StatusOK {
		t.Fatalf("answer %d %s: %v", w.Code, w.Body.String(), err)
	}
	if !answer.Partial || answer.Indexed.Total != 2 || answer.Indexed.Done != 0 || len(answer.Results) != 1 ||
		answer.Results[0].SessionID != "trip" || answer.Results[0].MachineID != "server" || !answer.Results[0].TitleMatch {
		t.Fatalf("answer %+v: want the trip by its title, partial, none indexed", answer)
	}
}
