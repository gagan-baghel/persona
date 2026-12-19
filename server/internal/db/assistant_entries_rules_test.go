package db

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func ruleFixture(id, key string) proto.AssistantEntry {
	return proto.AssistantEntry{ID: proto.AssistantEntryID(id), Type: "rule", Text: "Reply in the configured language.",
		Scope: proto.AssistantEntryScope{Executor: "assistant"}, By: "enkeep", Trust: "agent", Status: "active",
		Rule: &proto.AssistantEntryRule{Rulebook: "example-book", Key: key, Group: "style", Priority: 10}}
}

func TestAssistantEntryRuleNormalizeAndValidate(t *testing.T) {
	e := ruleFixture("entry-rule", "reply.language")
	NormalizeAssistantEntry(&e)
	if !slices.Equal(e.Tag, []string{"rulebook:example-book"}) {
		t.Fatalf("tag = %v", e.Tag)
	}
	NormalizeAssistantEntry(&e)
	if len(e.Tag) != 1 {
		t.Fatalf("tag mirrored twice: %v", e.Tag)
	}
	if err := ValidateAssistantEntry(e); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*proto.AssistantEntry){
		"no rulebook":    func(e *proto.AssistantEntry) { e.Rule.Rulebook = " " },
		"bad key":        func(e *proto.AssistantEntry) { e.Rule.Key = "Bad Key" },
		"one-char key":   func(e *proto.AssistantEntry) { e.Rule.Key = "a" },
		"priority high":  func(e *proto.AssistantEntry) { e.Rule.Priority = 101 },
		"priority low":   func(e *proto.AssistantEntry) { e.Rule.Priority = -1 },
		"bad review_by":  func(e *proto.AssistantEntry) { e.Rule.ReviewBy = "2026-13-01" },
		"rule on a fact": func(e *proto.AssistantEntry) { e.Type = "fact" },
	} {
		c := ruleFixture("entry-rule", "reply.language")
		mutate(&c)
		if ValidateAssistantEntry(c) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	ok := ruleFixture("entry-rule", "")
	ok.Rule.ReviewBy = "2026-12-31"
	if err := ValidateAssistantEntry(ok); err != nil {
		t.Fatalf("empty key and a review date: %v", err)
	}
	owner := ruleFixture("entry-owner", "reply.language")
	owner.By, owner.Trust, owner.Quote = "user", "user_verbatim", owner.Text
	if ValidateAssistantEntry(owner) == nil {
		t.Fatal("a user entry without any source was accepted")
	}
	owner.Source = proto.AssistantEntrySource{UI: "example-extension"}
	if err := ValidateAssistantEntry(owner); err != nil {
		t.Fatalf("an owner write on an app screen: %v", err)
	}
}

func TestWriteAssistantManagedRuleEntry(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	write := func(w ManagedEntryWrite) (ManagedEntryWritten, error) {
		t.Helper()
		return d.WriteAssistantManagedEntry(ctx, w)
	}
	first, err := write(ManagedEntryWrite{Entry: ruleFixture("entry-1", "reply.language")})
	if err != nil || first.Deduplicated || first.Entry.At.IsZero() {
		t.Fatalf("first: %+v %v", first, err)
	}
	// One active entry per key: a second one is a conflict naming the holder.
	_, err = write(ManagedEntryWrite{Entry: ruleFixture("entry-2", "reply.language")})
	var c *EntryConflictError
	if !errors.As(err, &c) || c.ExistingID != "entry-1" || c.CurrentHeadID != "entry-1" {
		t.Fatalf("duplicate key: %v", err)
	}
	// Another rulebook may use the same key.
	other := ruleFixture("entry-other", "reply.language")
	other.Rule.Rulebook = "other-book"
	if _, err := write(ManagedEntryWrite{Entry: other}); err != nil {
		t.Fatalf("other rulebook: %v", err)
	}
	// Replay with the same id: deduplicated, nothing written.
	replay, err := write(ManagedEntryWrite{Entry: ruleFixture("entry-1", "reply.language")})
	if err != nil || !replay.Deduplicated || !replay.Entry.At.Equal(first.Entry.At) {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	// Superseding the head with the expected head succeeds.
	next := ruleFixture("entry-3", "reply.language")
	next.Supersedes = "entry-1"
	if _, err := write(ManagedEntryWrite{Entry: next, ExpectedHeadID: "entry-1"}); err != nil {
		t.Fatalf("supersede: %v", err)
	}
	// A stale writer still expects entry-1: conflict with the current head.
	stale := ruleFixture("entry-4", "reply.language")
	stale.Supersedes = "entry-1"
	_, err = write(ManagedEntryWrite{Entry: stale, ExpectedHeadID: "entry-1"})
	if !errors.As(err, &c) || c.CurrentHeadID != "entry-3" {
		t.Fatalf("stale head: %v", err)
	}
	_, err = write(ManagedEntryWrite{Entry: stale})
	if !errors.As(err, &c) || c.CurrentHeadID != "entry-3" {
		t.Fatalf("stale supersedes: %v", err)
	}
	// A merge retires the entries it replaces in the same transaction.
	for _, id := range []string{"entry-a", "entry-b"} {
		if _, err := write(ManagedEntryWrite{Entry: ruleFixture(id, "merge."+id[len(id)-1:])}); err != nil {
			t.Fatal(err)
		}
	}
	merged := ruleFixture("entry-merged", "merge.ab")
	out, err := write(ManagedEntryWrite{Entry: merged, ReplaceIDs: []string{"entry-a", "entry-b", "entry-a"}})
	if err != nil || !slices.Equal(out.ReplacedIDs, []string{"entry-a", "entry-b"}) {
		t.Fatalf("merge: %+v %v", out, err)
	}
	for _, id := range []string{"entry-a", "entry-b"} {
		r, err := d.AssistantEntry(ctx, RetirementID("entry-merged", id))
		if err != nil || r.Status != "superseded" || r.Supersedes != id || r.Rule == nil || r.Rule.Rulebook != "example-book" {
			t.Fatalf("retirement of %s: %+v %v", id, r, err)
		}
	}
	again, err := write(ManagedEntryWrite{Entry: merged, ReplaceIDs: []string{"entry-a", "entry-b"}})
	if err != nil || !again.Deduplicated || len(again.ReplacedIDs) != 2 {
		t.Fatalf("merge replay: %+v %v", again, err)
	}
	// A replaced entry of another rulebook is refused, and nothing is written.
	if _, err := write(ManagedEntryWrite{Entry: ruleFixture("entry-cross", "merge.cross"), ReplaceIDs: []string{"entry-other"}}); err == nil {
		t.Fatal("cross-rulebook replace accepted")
	}
	if _, err := d.AssistantEntry(ctx, "entry-cross"); !errors.Is(err, ErrEntryNotFound) {
		t.Fatalf("a refused write left an entry: %v", err)
	}
	// An expired entry does not hold its key.
	expired := ruleFixture("entry-expired", "expiry.key")
	expiredAt := time.Now().Add(-time.Second)
	expired.ExpiresAt = expiredAt
	if _, err := write(ManagedEntryWrite{Entry: expired}); err != nil {
		t.Fatal(err)
	}
	if _, err := write(ManagedEntryWrite{Entry: ruleFixture("entry-after-expiry", "expiry.key")}); err != nil {
		t.Fatalf("key held by an expired entry: %v", err)
	}
	// A withdrawal record is not active, so it never conflicts on its key.
	withdraw := ruleFixture("entry-withdraw", "reply.language")
	withdraw.Supersedes, withdraw.Status = "entry-3", "wrong"
	if _, err := write(ManagedEntryWrite{Entry: withdraw, ExpectedHeadID: "entry-3"}); err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	page, err := d.ListAssistantEntries(ctx, proto.AssistantEntriesParams{Tag: "rulebook:example-book", Status: "active", Limit: 200}, true)
	if err != nil {
		t.Fatal(err)
	}
	var active []string
	for _, e := range page.Entries {
		active = append(active, string(e.ID))
	}
	if !slices.Equal(active, []string{"entry-merged", "entry-after-expiry"}) {
		t.Fatalf("active = %v", active)
	}
}
