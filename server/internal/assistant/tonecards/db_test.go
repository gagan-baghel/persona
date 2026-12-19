package tonecards_test

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/tonecards"
	"github.com/nwverse/persona/server/internal/assistant/tonecardstore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

func openStore(t *testing.T) *tonecardstore.Store {
	t.Helper()
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip(dbtest.Env + " not set")
	}
	database, err := db.Open(t.Context(), dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	return tonecardstore.New(database)
}

// On Postgres: a proposal adds a card under an id it chose and binds it in one go; the commit saves the next
// revision, the same ask again is tone_conflict, and a component made afresh (a restart) rebuilds the set from the
// database and resolves with it.
func TestOnPostgres(t *testing.T) {
	store := openStore(t)
	c := tonecards.New(newHost(store))
	cur, err := c.Current(t.Context(), 0) // the binary's tests share one database: start from its head
	if err != nil {
		t.Fatal(err)
	}
	var b [8]byte
	_, _ = rand.Read(b[:])
	id := assistantwire.ToneCardID("tc_" + hex.EncodeToString(b[:]))
	draft := ownerDraft()
	draft.ID = id
	p := assistantwire.ToneProposal{Base: cur.Revision, Cards: []assistantwire.ToneCardDraft{draft},
		Bindings: &assistantwire.ToneBindingsChange{Bindings: []assistantwire.ToneBinding{{Audience: assistantwire.ToneAudienceOwner, Card: id}}}}
	for _, old := range cur.Cards {
		p.Retire = append(p.Retire, old.ID)
	}
	ask, err := c.Plan(t.Context(), "persona.example", p)
	if err != nil {
		t.Fatal(err)
	}
	approval := assistantwire.ToneApprovalID("ix_tone_proposal_db_" + hex.EncodeToString(b[:]))
	saved, err := c.Commit(t.Context(), ask, approval)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Revision != cur.Revision+1 || len(saved.Cards) != 1 || saved.Cards[0].ID != id || saved.Cards[0].Version != 1 {
		t.Fatalf("commit = %+v, want revision %d with card %s at version 1", saved, cur.Revision+1, id)
	}
	// The same card again (an Allow whose card was not finished): it stays saved, once, and reads as applied.
	if again, err := c.Commit(t.Context(), ask, approval); err != nil || again.Revision != saved.Revision {
		t.Fatalf("the same card again: %+v, %v, want revision %d applied once", again, err, saved.Revision)
	}
	if rev, ok := c.Applied(t.Context(), approval); !ok || rev != saved.Revision {
		t.Fatalf("Applied(%s) = %d, %v; want revision %d", approval, rev, ok, saved.Revision)
	}
	restarted := tonecards.New(newHost(store))
	res := restarted.Resolve(t.Context(), ownerPlace)
	if res.Revision != saved.Revision || res.Card == nil || res.Card.ID != id || res.Block == "" {
		t.Fatalf("after a restart: %+v, want revision %d's card", res, saved.Revision)
	}
	back, err := restarted.Current(t.Context(), saved.Revision)
	if err != nil || back.Revision != saved.Revision || len(back.Cards) != 1 {
		t.Fatalf("Current(%d) = %+v, %v", saved.Revision, back, err)
	}
	// Retire it, then try to bring it back as new under the same id: versions would go back.
	retire := assistantwire.ToneProposal{Base: saved.Revision, Retire: []assistantwire.ToneCardID{id},
		Bindings: &assistantwire.ToneBindingsChange{}}
	if _, err := restarted.Commit(t.Context(), mustPlan(t, restarted, retire), ""); err != nil {
		t.Fatal(err)
	}
	again := assistantwire.ToneProposal{Base: saved.Revision + 1, Cards: []assistantwire.ToneCardDraft{draft}}
	if _, err := restarted.Plan(t.Context(), "", again); code(err) != assistantwire.CodeToneInvalid {
		t.Fatalf("a retired id as a new card: %v, want tone_invalid", err)
	}
}

func mustPlan(t *testing.T, c *tonecards.Component, p assistantwire.ToneProposal) tonecards.Ask {
	t.Helper()
	ask, err := c.Plan(t.Context(), "", p)
	if err != nil {
		t.Fatal(err)
	}
	return ask
}
