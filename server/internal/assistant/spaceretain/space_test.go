package spaceretain

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

func TestSelectPerSpaceAndTotalBounds(t *testing.T) {
	now := time.Now()
	var rows []db.SpaceConversation
	for i := 0; i < 60; i++ {
		rows = append(rows, db.SpaceConversation{MachineID: "m", SessionID: fmt.Sprintf("a-%02d", i), Space: "a", Activity: now.Add(time.Duration(i) * time.Minute)})
	}
	for i := 0; i < 5; i++ {
		rows = append(rows, db.SpaceConversation{MachineID: "m", SessionID: fmt.Sprintf("b-%02d", i), Space: "b", Activity: now.Add(time.Duration(i) * time.Minute)})
	}
	got := Select(rows, nil)
	if len(got) != PerSpace+5 {
		t.Fatalf("selected %d, want %d", len(got), PerSpace+5)
	}
	a := 0
	for _, row := range got {
		if row.Space == "a" {
			a++
		}
	}
	if a != PerSpace {
		t.Fatalf("space a contributed %d, want %d", a, PerSpace)
	}
	if got[0].SessionID != "a-59" && got[0].SessionID != "b-04" {
		t.Fatalf("newest rank order starts at %s", got[0].SessionID)
	}

	// Archived rows are excluded before the per-space cap, so they do not consume it.
	got = Select(rows, func(row db.SpaceConversation) bool { return row.Space == "a" && row.SessionID >= "a-10" })
	for _, row := range got {
		if row.Space == "a" && row.SessionID >= "a-10" {
			t.Fatalf("skipped row selected: %+v", row)
		}
	}
}

func TestSelectTotalCapSharesRanksAcrossSpaces(t *testing.T) {
	var rows []db.SpaceConversation
	for space := 0; space < 7; space++ {
		for i := 0; i < PerSpace; i++ {
			rows = append(rows, db.SpaceConversation{MachineID: "m", SessionID: fmt.Sprintf("s%d-%02d", space, i), Space: fmt.Sprintf("space-%d", space)})
		}
	}
	got := Select(rows, nil)
	if len(got) != Total {
		t.Fatalf("selected %d, want total cap %d", len(got), Total)
	}
	counts := map[string]int{}
	for _, row := range got {
		counts[row.Space]++
	}
	if len(counts) != 7 {
		t.Fatalf("spaces represented = %v, want all seven", counts)
	}
	for space, count := range counts {
		if count < Total/7-1 || count > Total/7+1 {
			t.Fatalf("space %s got %d, want a fair share of %d", space, count, Total/7)
		}
	}
}

func TestSessionsProjectRegisteredOfflineRows(t *testing.T) {
	rows := []db.SpaceConversation{
		{MachineID: "old-name", SessionID: "keep", Space: "qa", Title: "title-keep", Activity: time.Unix(100, 0), Revision: 9, Archived: true},
		{MachineID: "old-name", SessionID: "gone", Space: "qa", Deleted: true},
	}
	got := Sessions(rows, func(m string) string { return "canonical" })
	if len(got) != 1 {
		t.Fatalf("sessions = %+v, want only the non-deleted row", got)
	}
	c := got[0]
	if !c.Assistant || !c.LogicalPlaceholder || !c.Archived || c.MachineID != "canonical" || c.Space != "qa" ||
		c.Title != "title-keep" || c.Rev != 9 || !c.UpdatedAt.Equal(time.Unix(100, 0)) {
		t.Fatalf("projected row = %+v", c)
	}
}

type fakeAdoptionStore struct {
	mu       sync.Mutex
	logical  map[string]*db.LogicalConversation
	history  map[string]*db.ConversationHistory
	adopted  []string
	segments int
}

func (f *fakeAdoptionStore) key(machine, session string) string { return machine + "/" + session }

func (f *fakeAdoptionStore) LogicalConversation(_ context.Context, machine, session string) (*db.LogicalConversation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.logical[f.key(machine, session)], nil
}

func (f *fakeAdoptionStore) ConversationHistory(_ context.Context, machine, session string) (*db.ConversationHistory, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.history[f.key(machine, session)], nil
}

func (f *fakeAdoptionStore) AdoptConversationAliases(_ context.Context, machine, session, segment, _, history string, _ []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := f.key(machine, session)
	f.adopted = append(f.adopted, key+":"+segment+":"+history)
	f.segments++
	if f.logical == nil {
		f.logical = map[string]*db.LogicalConversation{}
	}
	f.logical[key] = &db.LogicalConversation{MachineID: machine, SessionID: session}
	return nil
}

func TestAdoptUsesKnownHistoryOnlyOnce(t *testing.T) {
	ctx := context.Background()
	st := &fakeAdoptionStore{history: map[string]*db.ConversationHistory{
		"m/known": {History: "generation-1"},
	}}
	rows := []db.ConversationSpace{
		{MachineID: "m", SessionID: "known", Space: "qa"},
		{MachineID: "m", SessionID: "not-ready", Space: "qa"},
		{MachineID: "m", SessionID: "main", Space: ""},
	}
	changes := 0
	segment := 0
	adopt := func() {
		Adopt(ctx, st, rows, func() string { segment++; return fmt.Sprintf("seg-%d", segment) },
			nil, nil, nil, func() { changes++ })
	}
	adopt()
	adopt()
	if len(st.adopted) != 1 || st.adopted[0] != "m/known:seg-1:generation-1" {
		t.Fatalf("adoptions = %v", st.adopted)
	}
	if changes != 1 {
		t.Fatalf("changed callback = %d, want 1", changes)
	}
}

func TestRefsCanonicalize(t *testing.T) {
	got := Refs([]db.SpaceConversation{{MachineID: "old", SessionID: "s"}}, func(string) string { return "new" })
	if len(got) != 1 || got[0].MachineID != "new" || got[0].SessionID != "s" {
		t.Fatalf("refs = %+v", got)
	}
}

type fakeCatalogStore struct {
	rows []db.SpaceConversation
	err  error
}

func (f *fakeCatalogStore) SpaceConversations(context.Context) ([]db.SpaceConversation, error) {
	return f.rows, f.err
}

func TestCatalogKeepsLastGoodSnapshot(t *testing.T) {
	ctx := context.Background()
	catalog := &Catalog{}
	if _, ok := catalog.Rows(ctx, &fakeCatalogStore{err: errors.New("database unavailable")}, nil); ok {
		t.Fatal("a first failed read must not claim a usable catalog")
	}
	good := []db.SpaceConversation{{MachineID: "m", SessionID: "s", Space: "qa"}}
	if rows, ok := catalog.Rows(ctx, &fakeCatalogStore{rows: good}, nil); !ok || len(rows) != 1 {
		t.Fatalf("good read = %+v, %v", rows, ok)
	}
	catalog.Invalidate() // a fresh note/archive change must not discard the fallback
	if rows, ok := catalog.Rows(ctx, &fakeCatalogStore{err: errors.New("database unavailable")}, nil); !ok || len(rows) != 1 {
		t.Fatalf("failed refresh should reuse the last good rows, got %+v, %v", rows, ok)
	}
}
