//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/durablehistory"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// countedHistoryStore counts the stored-history reads (ConversationHistory), the last of the reads a sweep made for a
// conversation with nothing new (#21969).
type countedHistoryStore struct {
	DB    *db.DB
	reads atomic.Int32
}

func (st *countedHistoryStore) ConversationHistory(ctx context.Context, machine, session string) (*db.ConversationHistory, error) {
	st.reads.Add(1)
	return st.DB.ConversationHistory(ctx, machine, session)
}

// A conversation whose stored history was found complete at its revision is not read from the database again (#21969:
// the switch, the deletion ledger and the stored history, once a second each) until something is told of it, its
// revision moves or its probe is due; each of those reads it again.
func TestDurableHistorySettledConversationIsNotReadAgain(t *testing.T) {
	s, _, database, rt := historyFixture(t)
	st := &countedHistoryStore{DB: database}
	ctx := t.Context()
	now := time.Now()
	durablehistory.UseClock(s.durableHistory(), func() time.Time { return now })
	c := proto.Session{SessionID: "main-chat", Assistant: true, Rev: 100}
	sync := func(what string) (stored, source int32) {
		t.Helper()
		st0 := st.reads.Load()
		rt.mu.Lock()
		rt0 := rt.reads
		rt.mu.Unlock()
		if err := s.historySync(ctx, overrideDB(st.DB, st), "server", c); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		rt.mu.Lock()
		defer rt.mu.Unlock()
		return st.reads.Load() - st0, int32(rt.reads - rt0)
	}
	if stored, source := sync("first"); stored == 0 || source == 0 {
		t.Fatalf("first sync read the store %d time(s) and the source %d; want both", stored, source)
	}
	if stored, source := sync("complete"); stored != 1 || source != 0 {
		t.Fatalf("a complete history was read %d time(s), the source %d; want 1, 0", stored, source)
	}
	if stored, source := sync("settled"); stored != 0 || source != 0 {
		t.Fatalf("a settled conversation was read again: store %d, source %d", stored, source)
	}

	s.NodeEvent("server", "session.items", json.RawMessage(`{"session_id":"main-chat","history":"h1","items":[]}`))
	if stored, _ := sync("told"); stored == 0 {
		t.Fatal("an event told of it and it was not read again")
	}
	sync("complete after the event") // settles again
	if stored, _ := sync("settled after the event"); stored != 0 {
		t.Fatalf("settled again, read %d time(s)", stored)
	}

	c.Rev = 101
	if stored, _ := sync("new revision"); stored == 0 {
		t.Fatal("its revision moved and it was not read again")
	}
	sync("complete at the new revision")
	if stored, _ := sync("settled at the new revision"); stored != 0 {
		t.Fatalf("settled at the new revision, read %d time(s)", stored)
	}

	durablehistory.WithBookLocked(s.durableHistory(), func() { now = now.Add(historyProbeInterval) })
	if stored, source := sync("probe due"); stored == 0 || source == 0 {
		t.Fatalf("its probe was due: store %d, source %d; want both read", stored, source)
	}
}
