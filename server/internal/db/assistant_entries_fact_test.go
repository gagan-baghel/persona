package db

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nwverse/persona/server/internal/proto"
)

func factFixture(id, book, slot string) proto.AssistantEntry {
	return proto.AssistantEntry{
		ID:     proto.AssistantEntryID(id),
		Type:   "fact",
		Text:   "Fact for " + slot,
		Scope:  proto.AssistantEntryScope{Executor: "assistant"},
		By:     "example-extension",
		Trust:  "agent",
		Status: "active",
		Fact: &proto.AssistantFactEntry{
			Book: book, Slot: slot, Kind: "state", Value: "value-" + slot,
			Qual: "qualified", Ch: "confirm", Fp: "fp-" + id, Schema: "fact-v1",
			VT: &proto.AssistantFactValidTime{F: "2026-01", P: "month", B: "stated"},
		},
	}
}

func TestAssistantEntryFactNormalizeAndValidate(t *testing.T) {
	e := factFixture("entry-fact", "career", "career.level")
	NormalizeAssistantEntry(&e)
	if !slices.Equal(e.Tag, []string{"factbook:career"}) {
		t.Fatalf("tag = %v", e.Tag)
	}
	NormalizeAssistantEntry(&e)
	if len(e.Tag) != 1 {
		t.Fatalf("factbook tag mirrored twice: %v", e.Tag)
	}
	if err := ValidateAssistantEntry(e); err != nil {
		t.Fatalf("valid fact rejected: %v", err)
	}
	// A rulebook tag already present is kept alongside the factbook tag, and the rule tag path is untouched.
	e.Tag = append(e.Tag, "rulebook:example-book")
	NormalizeAssistantEntry(&e)
	if !slices.Contains(e.Tag, "factbook:career") || !slices.Contains(e.Tag, "rulebook:example-book") || len(e.Tag) != 2 {
		t.Fatalf("tags = %v", e.Tag)
	}

	long := func(n int) string { return strings.Repeat("x", n) }
	cases := map[string]func(*proto.AssistantEntry){
		"bad book path":     func(e *proto.AssistantEntry) { e.Fact.Book = "../career" },
		"bad book upper":    func(e *proto.AssistantEntry) { e.Fact.Book = "Career" },
		"empty book":        func(e *proto.AssistantEntry) { e.Fact.Book = "" },
		"book too long":     func(e *proto.AssistantEntry) { e.Fact.Book = long(65) },
		"slot too long":     func(e *proto.AssistantEntry) { e.Fact.Slot = long(129) },
		"kind too long":     func(e *proto.AssistantEntry) { e.Fact.Kind = proto.AssistantFactKind(long(65)) },
		"value too long":    func(e *proto.AssistantEntry) { e.Fact.Value = long(2049) },
		"qual too long":     func(e *proto.AssistantEntry) { e.Fact.Qual = long(513) },
		"ch too long":       func(e *proto.AssistantEntry) { e.Fact.Ch = long(65) },
		"fp too long":       func(e *proto.AssistantEntry) { e.Fact.Fp = long(129) },
		"schema too long":   func(e *proto.AssistantEntry) { e.Fact.Schema = long(65) },
		"vt f too long":     func(e *proto.AssistantEntry) { e.Fact.VT.F = long(65) },
		"vt t too long":     func(e *proto.AssistantEntry) { e.Fact.VT.T = long(65) },
		"vt p too long":     func(e *proto.AssistantEntry) { e.Fact.VT.P = long(65) },
		"vt b too long":     func(e *proto.AssistantEntry) { e.Fact.VT.B = long(65) },
		"fact on type rule": func(e *proto.AssistantEntry) { e.Type = "rule" },
		"rule and fact":     func(e *proto.AssistantEntry) { e.Rule = &proto.AssistantEntryRule{Rulebook: "example-book", Key: "k"} },
		"bad stored by":     func(e *proto.AssistantEntry) { e.By = "not an id!" },
	}
	for name, mutate := range cases {
		c := factFixture("entry-bad", "career", "career.level")
		mutate(&c)
		if ValidateAssistantEntry(c) == nil {
			t.Errorf("%s: accepted invalid fact entry", name)
		}
	}

	// Boundary lengths exactly at the caps are accepted.
	atCap := factFixture("entry-cap", "b", "s")
	atCap.Fact.Slot = long(128)
	atCap.Fact.Kind = proto.AssistantFactKind(long(64))
	atCap.Fact.Value = long(2048)
	atCap.Fact.Qual = long(512)
	atCap.Fact.Ch = long(64)
	atCap.Fact.Fp = long(128)
	atCap.Fact.Schema = long(64)
	atCap.Fact.VT = &proto.AssistantFactValidTime{F: long(64), T: long(64), P: long(64), B: long(64)}
	if err := ValidateAssistantEntry(atCap); err != nil {
		t.Fatalf("at-cap fields rejected: %v", err)
	}

	// validEntryBy keeps the reserved publishers and accepts extension ids.
	for _, by := range []string{"user", "agent", "enkeep", "import", "example-extension", "ext_a", "a"} {
		if !validEntryBy(by) {
			t.Errorf("validEntryBy(%q) = false", by)
		}
	}
	for _, by := range []string{"", "User", "has space", "bad/id", strings.Repeat("a", 129)} {
		if validEntryBy(by) {
			t.Errorf("validEntryBy(%q) = true", by)
		}
	}
}

func TestValidateAssistantEntriesByFilter(t *testing.T) {
	// Reserved publisher values and authenticated extension ids are valid by filters.
	for _, by := range []string{"user", "agent", "enkeep", "import", "example-extension", "allowed-ext", "ext_a"} {
		p := proto.AssistantEntriesParams{By: by}
		if err := ValidateAssistantEntriesParams(&p); err != nil {
			t.Errorf("by filter %q rejected: %v", by, err)
		}
	}
	// Malformed values stay rejected at the filter boundary.
	for _, by := range []string{"", "Robot", "has space", "bad/id", "robot!"} {
		if by == "" {
			continue // empty means unset and is valid
		}
		p := proto.AssistantEntriesParams{By: by}
		if err := ValidateAssistantEntriesParams(&p); err == nil {
			t.Errorf("by filter %q accepted", by)
		}
	}
}

func TestWriteAssistantManagedFactEntry(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	write := func(w ManagedEntryWrite) (ManagedEntryWritten, error) {
		t.Helper()
		return d.WriteAssistantManagedEntry(ctx, w)
	}

	first, err := write(ManagedEntryWrite{Entry: factFixture("entry-f1", "career", "career.level")})
	if err != nil || first.Deduplicated || first.Entry.At.IsZero() {
		t.Fatalf("first fact write: %+v %v", first, err)
	}
	stored, err := d.AssistantEntry(ctx, "entry-f1")
	if err != nil {
		t.Fatal(err)
	}
	if stored.Fact == nil || stored.Fact.Book != "career" || stored.By != "example-extension" || stored.Trust != "agent" {
		t.Fatalf("stored fact wrong: %+v", stored)
	}
	if !slices.Contains(stored.Tag, "factbook:career") {
		t.Fatalf("stored tags %v", stored.Tag)
	}

	// Idempotent replay returns the stored row deduplicated.
	replay, err := write(ManagedEntryWrite{Entry: factFixture("entry-f1", "career", "career.level")})
	if err != nil || !replay.Deduplicated || !replay.Entry.At.Equal(first.Entry.At) {
		t.Fatalf("fact replay: %+v %v", replay, err)
	}

	// A successor with the expected head succeeds; a stale head conflicts.
	next := factFixture("entry-f2", "career", "career.level")
	next.Supersedes = "entry-f1"
	if _, err := write(ManagedEntryWrite{Entry: next, ExpectedHeadID: "entry-f1"}); err != nil {
		t.Fatalf("supersede fact: %v", err)
	}
	stale := factFixture("entry-f3", "career", "career.level")
	stale.Supersedes = "entry-f1"
	_, err = write(ManagedEntryWrite{Entry: stale, ExpectedHeadID: "entry-f1"})
	var c *EntryConflictError
	if !errors.As(err, &c) || c.CurrentHeadID != "entry-f2" {
		t.Fatalf("stale fact head: %v", err)
	}

	// A merge retires same-book facts in the same transaction, preserving the Fact part and tag.
	for _, id := range []string{"entry-fa", "entry-fb"} {
		if _, err := write(ManagedEntryWrite{Entry: factFixture(id, "career", "slot-"+id)}); err != nil {
			t.Fatal(err)
		}
	}
	merged := factFixture("entry-fm", "career", "slot-merge")
	out, err := write(ManagedEntryWrite{Entry: merged, ReplaceIDs: []string{"entry-fa", "entry-fb", "entry-fa"}})
	if err != nil || !slices.Equal(out.ReplacedIDs, []string{"entry-fa", "entry-fb"}) {
		t.Fatalf("fact merge: %+v %v", out, err)
	}
	for _, id := range []string{"entry-fa", "entry-fb"} {
		r, err := d.AssistantEntry(ctx, RetirementID("entry-fm", id))
		if err != nil {
			t.Fatalf("retirement %s: %v", id, err)
		}
		if r.Status != "superseded" || r.Supersedes != id || r.Type != "fact" || r.Fact == nil || r.Fact.Book != "career" {
			t.Fatalf("fact retirement of %s: %+v", id, r)
		}
		if !slices.Contains(r.Tag, "factbook:career") {
			t.Fatalf("retirement tags %v", r.Tag)
		}
	}

	// A replaced fact of another factbook is refused and nothing is written.
	otherBook := factFixture("entry-other-book", "other-book", "slot-x")
	if _, err := write(ManagedEntryWrite{Entry: otherBook}); err != nil {
		t.Fatal(err)
	}
	cross := factFixture("entry-cross-book", "career", "slot-cross")
	if _, err := write(ManagedEntryWrite{Entry: cross, ReplaceIDs: []string{"entry-other-book"}}); err == nil {
		t.Fatal("cross-factbook replace accepted")
	}
	if _, err := d.AssistantEntry(ctx, "entry-cross-book"); !errors.Is(err, ErrEntryNotFound) {
		t.Fatalf("refused cross-book write left a row: %v", err)
	}

	// A rule entry cannot be merged into a fact write and vice versa (kind boundary).
	ruleOld := ruleFixture("entry-rule-x", "merge.x")
	if _, err := write(ManagedEntryWrite{Entry: ruleOld}); err != nil {
		t.Fatal(err)
	}
	kindCross := factFixture("entry-kind-cross", "example-book", "k")
	if _, err := write(ManagedEntryWrite{Entry: kindCross, ReplaceIDs: []string{"entry-rule-x"}}); err == nil {
		t.Fatal("fact replacing a rule accepted")
	}
	ruleMerge := ruleFixture("entry-rule-merge", "merge.y")
	if _, err := write(ManagedEntryWrite{Entry: ruleMerge, ReplaceIDs: []string{"entry-fa"}}); err == nil {
		t.Fatal("rule replacing a fact accepted")
	}

	// A withdrawal-style successor (status wrong) is written through the same primitive.
	withdraw := factFixture("entry-fw", "career", "career.level")
	withdraw.Supersedes = "entry-f2"
	withdraw.Status = "wrong"
	if _, err := write(ManagedEntryWrite{Entry: withdraw, ExpectedHeadID: "entry-f2"}); err != nil {
		t.Fatalf("fact withdraw write: %v", err)
	}

	// The tag+type list finds exactly the career facts (all statuses), excluding the other book and rules.
	page, err := d.ListAssistantEntries(ctx, proto.AssistantEntriesParams{
		Limit: 200, Status: "all", Type: "fact", Tag: "factbook:career",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range page.Entries {
		if e.Fact == nil || e.Fact.Book != "career" {
			t.Fatalf("list returned non-career fact: %+v", e)
		}
	}
	if len(page.Entries) < 8 {
		t.Fatalf("career fact page has %d entries, want at least the written chain", len(page.Entries))
	}
	other, err := d.ListAssistantEntries(ctx, proto.AssistantEntriesParams{
		Limit: 200, Status: "all", Type: "fact", Tag: "factbook:other-book",
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(other.Entries) != 1 || string(other.Entries[0].ID) != "entry-other-book" {
		t.Fatalf("other book page: %+v", other.Entries)
	}
}

// TestAssistantEntriesByCheckConstraint verifies the widened by CHECK (migration
// 20261206134033_assistant_entries_by_ext.sql): legitimate extension-id slugs and the four historical publishers
// are accepted at the database layer, while malformed publishers are rejected with SQLSTATE 23514. The inserts bypass
// Go validation on purpose so the constraint itself is exercised.
func TestAssistantEntriesByCheckConstraint(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	insertRaw := func(id, by string) error {
		e := factFixture(id, "book", "slot")
		e.By = by
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		_, err = d.pool.Exec(ctx, `INSERT INTO assistant_entries(id, at, body) VALUES($1, now(), $2)`, id, b)
		return err
	}

	if err := insertRaw("entry-by-ext-ok", "example-extension"); err != nil {
		t.Fatalf("extension id rejected by the widened by CHECK: %v", err)
	}
	got, err := d.AssistantEntry(ctx, "entry-by-ext-ok")
	if err != nil || got.By != "example-extension" {
		t.Fatalf("extension by round trip: %+v %v", got, err)
	}
	for i, by := range []string{"automation!", "Robot", ""} {
		id := "entry-by-bad-" + string(rune('a'+i))
		err := insertRaw(id, by)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Errorf("by=%q: want check violation SQLSTATE 23514, got %v", by, err)
		}
	}
	for _, by := range []string{"user", "agent", "enkeep", "import"} {
		if err := insertRaw("entry-by-legacy-"+by, by); err != nil {
			t.Errorf("historical publisher %q rejected by the widened CHECK: %v", by, err)
		}
	}
}
