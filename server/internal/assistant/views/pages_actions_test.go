package views

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
)

type pageTurnHost struct {
	*fakeHub
}

func (pageTurnHost) CanonicalMachine(machine string) string { return machine }

type stubPageTurnStore struct {
	PageStore
	fn func(ctx context.Context) ([]db.AssistantPageTurnTarget, error)
}

func (s *stubPageTurnStore) AssistantPageTurnTargets(ctx context.Context) ([]db.AssistantPageTurnTarget, error) {
	return s.fn(ctx)
}

func TestLoadPageTurnsPreservesConcurrentAwaitPageTurn(t *testing.T) {
	c := New(pageTurnHost{fakeHub: newFakeHub()})

	// Register a stale target that existed before the reload starts and is no longer in the DB.
	c.awaitPageTurn("mac-old", "conv-old")

	entered := make(chan struct{})
	release := make(chan struct{})
	st := &stubPageTurnStore{
		fn: func(ctx context.Context) ([]db.AssistantPageTurnTarget, error) {
			close(entered)
			<-release
			return []db.AssistantPageTurnTarget{
				{Machine: "mac-db", Conversation: "conv-db"},
			}, nil
		},
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		c.loadPageTurns(context.Background(), st)
	}()

	// Wait until AssistantPageTurnTargets is in flight, then register a newly delivered tap.
	<-entered
	c.awaitPageTurn("mac-live", "conv-live")
	close(release)
	<-done

	if got, ok := c.PageTurnMachine("mac-db", "conv-db"); !ok || got != "mac-db" {
		t.Fatalf("PageTurnMachine(mac-db, conv-db) = (%q, %v), want (mac-db, true)", got, ok)
	}
	if got, ok := c.PageTurnMachine("mac-live", "conv-live"); !ok || got != "mac-live" {
		t.Fatalf("concurrent awaitPageTurn was wiped by loadPageTurns: got (%q, %v), want (mac-live, true)", got, ok)
	}
	if got, ok := c.PageTurnMachine("mac-old", "conv-old"); ok {
		t.Fatalf("stale target before reload should be pruned, got (%q, true)", got)
	}

	// A subsequent reload when the store has no targets prunes conv-live cleanly.
	emptyStore := &stubPageTurnStore{
		fn: func(ctx context.Context) ([]db.AssistantPageTurnTarget, error) {
			return nil, nil
		},
	}
	c.loadPageTurns(context.Background(), emptyStore)
	if got, ok := c.PageTurnMachine("mac-live", "conv-live"); ok {
		t.Fatalf("completed target should be pruned on subsequent reload, got (%q, true)", got)
	}
}
