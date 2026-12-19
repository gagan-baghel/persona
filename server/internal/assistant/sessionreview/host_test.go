package sessionreview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/codereview"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// fakeHost is the component's Host in its tests: the platform's fake, whether the assistant has a store accessor at
// all, and the cards the card queue lists. The rest answers as an assistant with nothing to say would.
type fakeHost struct {
	*platformtest.FakeBase
	noStore bool
	pending map[string]proto.Interaction
}

var _ Host = (*fakeHost)(nil)

func newFake(t *testing.T) (*Component, *fakeHost) {
	h := &fakeHost{FakeBase: platformtest.NewBase(t), pending: map[string]proto.Interaction{}}
	return New(h), h
}

func (h *fakeHost) AnswerRefusal(proto.Resolution) error                       { return nil }
func (h *fakeHost) AwaitListed(context.Context, string) error                  { return nil }
func (h *fakeHost) CodeReviewCoord() *codereview.Coordinator                   { return nil }
func (h *fakeHost) CodeReviewHost() codereview.RunnerHost                      { return nil }
func (h *fakeHost) FleetMachine(id string) (string, bool)                      { return id, true }
func (h *fakeHost) HasPendingSessionInteraction(string, string) bool           { return false }
func (h *fakeHost) IsHiddenReviewerBlocked(string, string, proto.Session) bool { return false }
func (h *fakeHost) Models() *models.Component                                  { return nil }
func (h *fakeHost) PublishSoon()                                               {}
func (h *fakeHost) StoppedAgent(proto.Session) bool                            { return false }
func (h *fakeHost) StoreInstalled() bool                                       { return !h.noStore }

func (h *fakeHost) PendingIx(id string) (proto.Interaction, bool) {
	ix, ok := h.pending[id]
	return ix, ok
}

func (h *fakeHost) ResolveAnswer(context.Context, string, proto.Resolution, *assistantwire.HandoffApprover) error {
	return nil
}

func (h *fakeHost) ReviewChange(context.Context, string, string) (*proto.GitReview, string, error) {
	return nil, "", errors.New("no change here")
}

func (h *fakeHost) ReviewConfig(context.Context) assistantwire.ReviewConfig {
	return assistantwire.ReviewConfig{}
}

func (h *fakeHost) StartResolved(context.Context, assistantwire.ResolvedLaunchWire, map[string]any, string,
	string) (proto.Session, error) {
	return proto.Session{}, errors.New("no reviewer starts here")
}

// stored is the book as the store keeps it now.
func stored(t *testing.T, h *fakeHost) sessionReviewDocument {
	t.Helper()
	raw, ok := h.MemStore().Raw(sessionReviewSetting)
	if !ok {
		t.Fatal("the book was never written")
	}
	var doc sessionReviewDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

// seed writes doc as the book's setting, as another manager would.
func seed(t *testing.T, h *fakeHost, doc sessionReviewDocument) {
	t.Helper()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	h.MemStore().SetRaw(sessionReviewSetting, raw)
}

// New builds the component on a fake Host alone, so the component's tests compile and run without the assistant's root
// package, which is what a component is for (docs/server/architecture.md "The assistant root package").
func TestNewTakesNoService(t *testing.T) {
	c, _ := newFake(t)
	if c.host.Store() == nil {
		t.Fatal("the component's Host hands it no store")
	}
	reviews, err := c.Records(t.Context())
	if err != nil || len(reviews) != 0 {
		t.Fatalf("a new book = %v, %v; want empty", reviews, err)
	}
}

// Without a store accessor the book is unavailable, both to read and to write, rather than empty.
func TestTheBookNeedsAStore(t *testing.T) {
	c, h := newFake(t)
	h.noStore = true
	if _, err := c.Records(t.Context()); !errors.Is(err, ErrStore) {
		t.Fatalf("Records without a store = %v; want ErrStore", err)
	}
	if err := c.AddForTest(t.Context(), Review{ID: "review_a", State: Running}); !errors.Is(err, ErrStore) {
		t.Fatalf("a write without a store = %v; want ErrStore", err)
	}
}

// A failed read is never taken for an empty book: the next write fails too and the stored reviews survive.
func TestAFailedReadErasesNothing(t *testing.T) {
	c, h := newFake(t)
	seed(t, h, sessionReviewDocument{Revision: 3, Reviews: []Review{{ID: "review_kept", State: Pending}}})
	readFailed := errors.New("the database is away")
	h.MemStore().FailSettings(readFailed)
	if _, err := c.Records(t.Context()); !errors.Is(err, readFailed) {
		t.Fatalf("Records while reads fail = %v; want the read's error", err)
	}
	if err := c.AddForTest(t.Context(), Review{ID: "review_new", State: Running}); !errors.Is(err, readFailed) {
		t.Fatalf("a write while reads fail = %v; want the read's error", err)
	}
	h.MemStore().FailSettings(nil)
	reviews, err := c.Records(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(reviews) != 1 || reviews[0].ID != "review_kept" {
		t.Fatalf("the book after reads came back = %+v; want only review_kept", reviews)
	}
}

// A write that lost to another manager's fails with ErrBookConflict and leaves the store as the other wrote it; the book
// reads it again, so the next write builds on it.
func TestALostWriteConflictsAndReloads(t *testing.T) {
	c, h := newFake(t)
	ctx := t.Context()
	if err := c.AddForTest(ctx, Review{ID: "review_a", State: Running}); err != nil {
		t.Fatal(err)
	}
	if doc := stored(t, h); doc.Revision != 1 {
		t.Fatalf("revision after the first write = %d; want 1", doc.Revision)
	}
	seed(t, h, sessionReviewDocument{Revision: 5, Reviews: []Review{{ID: "review_theirs", State: Pending}}})

	if err := c.AddForTest(ctx, Review{ID: "review_b", State: Running}); !errors.Is(err, ErrBookConflict) {
		t.Fatalf("a write over another manager's = %v; want ErrBookConflict", err)
	}
	if doc := stored(t, h); doc.Revision != 5 || len(doc.Reviews) != 1 || doc.Reviews[0].ID != "review_theirs" {
		t.Fatalf("the store after the lost write = %+v; want the other manager's book", doc)
	}
	if err := c.AddForTest(ctx, Review{ID: "review_b", State: Running}); err != nil {
		t.Fatalf("the write after reloading = %v", err)
	}
	doc := stored(t, h)
	if doc.Revision != 6 || len(doc.Reviews) != 2 || doc.Reviews[0].ID != "review_theirs" || doc.Reviews[1].ID != "review_b" {
		t.Fatalf("the store after the retry = %+v; want review_theirs then review_b at revision 6", doc)
	}
}

// Once the book holds more than twice its bound, a write keeps only the newest finished reviews, and every running or
// pending one however old, in the order they were written.
func TestTrimmingKeepsLiveReviews(t *testing.T) {
	c, h := newFake(t)
	doc := sessionReviewDocument{Revision: 1, Reviews: []Review{
		{ID: "review_old_running", State: Running},
		{ID: "review_old_pending", State: Pending},
	}}
	for i := range sessionReviewKeepDone * 2 {
		doc.Reviews = append(doc.Reviews, Review{ID: fmt.Sprintf("review_done_%03d", i), State: sessionReviewSent})
	}
	seed(t, h, doc)
	if err := c.AddForTest(t.Context(), Review{ID: "review_new_running", State: Running}); err != nil {
		t.Fatal(err)
	}
	var want []string
	want = append(want, "review_old_running", "review_old_pending")
	for i := sessionReviewKeepDone; i < sessionReviewKeepDone*2; i++ {
		want = append(want, fmt.Sprintf("review_done_%03d", i))
	}
	want = append(want, "review_new_running")
	var got []string
	for _, e := range stored(t, h).Reviews {
		got = append(got, e.ID)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("the trimmed book = %v; want %v", got, want)
	}
}

// A card may be a review's when the card queue lists it under the review's tool, or, when the queue does not know it,
// when its id has the reviews' prefix.
func TestPossible(t *testing.T) {
	c, h := newFake(t)
	h.pending["review_listed"] = proto.Interaction{ID: "review_listed", ToolName: Tool}
	h.pending["review_other_tool"] = proto.Interaction{ID: "review_other_tool", ToolName: "ask_user"}
	for id, want := range map[string]bool{
		"review_listed":     true,
		"review_other_tool": false,
		"review_unlisted":   true,
		"ix_unlisted":       false,
	} {
		if got := c.Possible(id); got != want {
			t.Errorf("Possible(%q) = %v; want %v", id, got, want)
		}
	}
}

// An answer to a review the book does not have is gone, final for the hub; one it has comes with the review's card.
func TestForAnswer(t *testing.T) {
	c, _ := newFake(t)
	ctx := t.Context()
	_, _, err := c.ForAnswer(ctx, "review_missing")
	var rerr *rpc.Error
	if !errors.As(err, &rerr) || rerr.Code != assistantwire.CodeGone {
		t.Fatalf("ForAnswer of a missing review = %v; want a gone error", err)
	}
	ended := time.Now()
	e := Review{ID: "review_here", MachineID: "m1", SessionID: "s1", State: Pending, Findings: "one finding",
		StartedAt: ended.Add(-time.Minute), EndedAt: &ended}
	if err := c.AddForTest(ctx, e); err != nil {
		t.Fatal(err)
	}
	got, ix, err := c.ForAnswer(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != e.ID || string(ix.ID) != e.ID || ix.ToolName != Tool {
		t.Fatalf("ForAnswer = %+v, card %s %s; want review_here and its card", got, ix.ID, ix.ToolName)
	}
}

// A turn end that holds a run keeps a second one off it until it lets go.
func TestTakeHoldsARunForOneTurnEnd(t *testing.T) {
	c, _ := newFake(t)
	b := &c.sessionReviews
	if !b.take("review_a") {
		t.Fatal("the first turn end could not take the run")
	}
	if b.take("review_a") {
		t.Fatal("a second turn end took a run already held")
	}
	if c.TakingCountForTest() != 1 {
		t.Fatalf("runs held = %d; want 1", c.TakingCountForTest())
	}
	b.release("review_a")
	if !b.take("review_a") {
		t.Fatal("the run could not be taken again after it was let go")
	}
}
