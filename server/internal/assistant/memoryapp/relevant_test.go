package memoryapp

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestEntryRelevantSharesTwoTerms(t *testing.T) {
	e := proto.AssistantEntry{Text: "qa review the quarterly budget envelope", Tag: []string{"finance"}}
	if !EntryRelevant(e, "review the budget envelope this week") {
		t.Fatal("two shared significant terms should bear on the query")
	}
	if EntryRelevant(e, "unrelated quarterly") {
		t.Fatal("one shared term is not enough")
	}
	if EntryRelevant(e, "the and for") {
		t.Fatal("stopwords alone must not match")
	}
}

func TestMostImportantWithin(t *testing.T) {
	entries := []proto.AssistantEntry{{ID: "qa-1", Text: "aaaa"}, {ID: "qa-2", Text: "bb"}, {ID: "qa-3", Text: "cc"}}
	got := MostImportantWithin(entries, 5)
	if len(got) != 2 || got[0].ID != "qa-2" || got[1].ID != "qa-3" {
		t.Fatalf("got %+v, want qa-2, qa-3", got)
	}
	if got := MostImportantWithin(entries, 1); len(got) != 0 {
		t.Fatalf("one-byte bound kept %d entries", len(got))
	}
}
