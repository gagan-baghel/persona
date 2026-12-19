package tonecardstore_test

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nwverse/persona/server/internal/assistant/tonecardstore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

func open(t *testing.T) (*tonecardstore.Store, *db.DB) {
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
	return tonecardstore.New(database), database
}

func sampleSet(name string) assistantwire.ToneSet {
	return assistantwire.ToneSet{
		At: time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC),
		Cards: []assistantwire.ToneCard{{
			ID: "tc_0123456789abcdef", Version: 1, Name: name, Rules: "Short sentences. Key points first.",
			Examples: []assistantwire.ToneExample{{Lang: assistantwire.ToneLangEN, Text: "Done. Two things left."}},
			Source:   assistantwire.ToneCardSourceHandWritten, DefaultUse: assistantwire.ToneDefaultUseOwner,
		}},
		Bindings: []assistantwire.ToneBinding{
			{Audience: assistantwire.ToneAudienceOwner, Card: "tc_0123456789abcdef"},
			{Audience: assistantwire.ToneAudienceAgent},
		},
	}
}

func head(t *testing.T, s *tonecardstore.Store) assistantwire.ToneRevision {
	t.Helper()
	cur, err := s.Current(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if cur.Cards == nil || cur.Bindings == nil {
		t.Fatalf("current = %+v, want non-nil cards and bindings", cur)
	}
	return cur.Revision
}

// The binary's tests share one database and revisions are never removed, so each test starts from the head it finds.

// Revision 0 is the empty set, and each save on the head makes the next revision, which reads back as saved.
func TestSaveAppendsRevisionsAndReadsThemBack(t *testing.T) {
	s, _ := open(t)
	ctx := t.Context()
	if zero, err := s.At(ctx, 0); err != nil || zero.Revision != 0 || len(zero.Cards) != 0 || zero.Bindings == nil {
		t.Fatalf("At(0) = %+v, %v; want the empty set", zero, err)
	}
	base := head(t, s)
	first, err := s.Save(ctx, base, sampleSet("Mine"), "", "first", "")
	if err != nil {
		t.Fatal(err)
	}
	if first.Revision != base+1 {
		t.Fatalf("first save revision = %d, want %d", first.Revision, base+1)
	}
	second, err := s.Save(ctx, base+1, sampleSet("Mine, shorter"), "persona.example", "second", "")
	if err != nil {
		t.Fatal(err)
	}
	if second.Revision != base+2 {
		t.Fatalf("second save revision = %d, want %d", second.Revision, base+2)
	}
	cur, err := s.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cur.Revision != base+2 || cur.Cards[0].Name != "Mine, shorter" || !cur.At.Equal(second.At) {
		t.Fatalf("current = %+v, want revision %d", cur, base+2)
	}
	old, err := s.At(ctx, base+1)
	if err != nil {
		t.Fatal(err)
	}
	if !old.At.Equal(first.At) {
		t.Fatalf("At(%d).At = %v, want %v", base+1, old.At, first.At)
	}
	old.At, first.At = time.Time{}, time.Time{}
	if !reflect.DeepEqual(old, first) {
		t.Fatalf("At(%d) = %+v, want %+v", base+1, old, first)
	}
	if _, err := s.At(ctx, base+50); !errors.Is(err, tonecardstore.ErrNotFound) {
		t.Fatalf("At(%d) error = %v, want ErrNotFound", base+50, err)
	}
}

// A save names the owner's card it comes from: SavedBy finds its revision, the same card cannot save a second one, and
// CardVersion is a card's highest version over every revision, after it was retired too.
func TestSavedByAndCardVersion(t *testing.T) {
	s, _ := open(t)
	ctx := t.Context()
	suffix := strconv.FormatInt(time.Now().UnixNano(), 16)
	approval := assistantwire.ToneApprovalID("ix_tone_proposal_store_" + suffix)
	id := assistantwire.ToneCardID("tc_" + fmt.Sprintf("%016x", time.Now().UnixNano()))
	if rev, err := s.SavedBy(ctx, approval); err != nil || rev != 0 {
		t.Fatalf("SavedBy before the save = %d, %v; want 0", rev, err)
	}
	if v, err := s.CardVersion(ctx, id); err != nil || v != 0 {
		t.Fatalf("CardVersion of a card never saved = %d, %v; want 0", v, err)
	}
	set := sampleSet("Versioned")
	set.Cards[0].ID, set.Cards[0].Version, set.Bindings = id, 3, nil
	saved, err := s.Save(ctx, head(t, s), set, "persona.example", "", approval)
	if err != nil {
		t.Fatal(err)
	}
	if rev, err := s.SavedBy(ctx, approval); err != nil || rev != saved.Revision {
		t.Fatalf("SavedBy = %d, %v; want %d", rev, err, saved.Revision)
	}
	if _, err := s.Save(ctx, saved.Revision, sampleSet("Again"), "", "", approval); !errors.Is(err, tonecardstore.ErrStale) {
		t.Fatalf("a second save from one card: %v, want ErrStale", err)
	}
	if _, err := s.Save(ctx, saved.Revision, sampleSet("Without it"), "", "", ""); err != nil {
		t.Fatal(err)
	}
	if v, err := s.CardVersion(ctx, id); err != nil || v != 3 {
		t.Fatalf("CardVersion after its card was retired = %d, %v; want 3", v, err)
	}
}

// A save whose base is not the current revision is stale, whether behind it or ahead of it, and saves nothing.
func TestSaveRefusesAStaleBase(t *testing.T) {
	s, _ := open(t)
	ctx := t.Context()
	base := head(t, s)
	if _, err := s.Save(ctx, base, sampleSet("A"), "", "", ""); err != nil {
		t.Fatal(err)
	}
	for _, stale := range []assistantwire.ToneRevision{base, base + 2, base + 7} {
		if _, err := s.Save(ctx, stale, sampleSet("B"), "", "", ""); !errors.Is(err, tonecardstore.ErrStale) {
			t.Fatalf("Save on base %d (head %d) error = %v, want ErrStale", stale, base+1, err)
		}
	}
	if _, err := s.Save(ctx, -1, sampleSet("B"), "", "", ""); err == nil || errors.Is(err, tonecardstore.ErrStale) {
		t.Fatalf("Save on base -1 error = %v, want an out-of-range error", err)
	}
	cur, err := s.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cur.Revision != base+1 || cur.Cards[0].Name != "A" {
		t.Fatalf("current after stale saves = %+v, want revision %d unchanged", cur, base+1)
	}
}

// Two saves on one base at once: exactly one makes the next revision, the other is stale.
func TestConcurrentSavesOnOneBaseOneWins(t *testing.T) {
	s, _ := open(t)
	ctx := t.Context()
	const n = 6
	base := head(t, s)
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		won   int
		stale int
	)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Save(ctx, base, sampleSet("racer"), "", string(rune('a'+i)), "")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				won++
			case errors.Is(err, tonecardstore.ErrStale):
				stale++
			default:
				t.Errorf("Save error = %v", err)
			}
		}()
	}
	wg.Wait()
	if won != 1 || stale != n-1 {
		t.Fatalf("won %d, stale %d; want 1 and %d", won, stale, n-1)
	}
}

// A saved revision never changes: an update or a delete of a row fails with 55000.
func TestRevisionsAreAppendOnly(t *testing.T) {
	s, database := open(t)
	ctx := t.Context()
	if _, err := s.Save(ctx, head(t, s), sampleSet("A"), "", "", ""); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`UPDATE assistant_tone_sets SET reason = 'changed' RETURNING revision`,
		`DELETE FROM assistant_tone_sets RETURNING revision`,
	} {
		var rev int64
		err := database.QueryRow(ctx, q).Scan(&rev)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "55000" {
			t.Fatalf("%s: error = %v, want 55000", q, err)
		}
	}
}
