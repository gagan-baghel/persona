package db

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

func TestBehaviorManagedWithdrawalAndMerge(t *testing.T) {
	database, ctx := pagesDB(t)
	rule := ruleFixture("rule-first", "reply.language")
	withdraw := ruleFixture("rule-next", "reply.language")
	withdraw.By, withdraw.Trust, withdraw.Source.UI, withdraw.Quote = "user", "user_verbatim", "editor", "private reason"
	withdraw.Status, withdraw.Supersedes = "superseded", string(rule.ID)
	fact := factFixture("fact-first", "profile", "profile.color")
	merge := factFixture("fact-next", "profile", "profile.color")
	for _, write := range []ManagedEntryWrite{
		{Entry: rule}, {Entry: withdraw, ExpectedHeadID: string(rule.ID)},
		{Entry: fact}, {Entry: merge, ReplaceIDs: []string{string(fact.ID)}},
	} {
		for attempt := range 2 {
			result, err := database.WriteAssistantManagedEntry(ctx, write)
			if err != nil || result.Deduplicated != (attempt == 1) {
				t.Fatalf("%s attempt %d: %v", write.Entry.ID, attempt, err)
			}
		}
	}
	raw, err := database.AssistantBehavior(ctx, 0, 10)
	var result struct{ Events []behaviorEvent }
	if err != nil || json.Unmarshal(raw, &result) != nil || len(result.Events) != 5 || bytes.Contains(raw, []byte("private reason")) {
		t.Fatalf("managed events: %s %v", raw, err)
	}
	for index, want := range []struct{ actor, event, id string }{
		{"agent", "record", "rule-first"}, {"owner", "superseded", "rule-first"},
		{"agent", "record", "fact-first"}, {"agent", "record", "fact-next"}, {"agent", "superseded", "fact-first"},
	} {
		got := result.Events[index]
		if got.Actor != want.actor || got.Event != want.event || got.Target != behaviorID("entry", want.id) {
			t.Fatalf("event %d: %+v", index, got)
		}
	}
}

func TestBehaviorReversals(t *testing.T) {
	database, ctx := pagesDB(t)
	page := mustKeep(t, database, mustCreate(t, database, draft(1, "conversation", "Example", pagesBase)), pagesBase)
	cursor, err := database.RecordPageExposure(ctx, page.ID, page.Version)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.RemoveAssistantPage(ctx, page.ID, AssistantPageRemovedByOwner, pagesBase.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.RestoreAssistantPage(ctx, page.ID, pagesBase.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	for index, id := range []string{"original", "replacement", "rejected"} {
		entry := ledgerFixture(id)
		if index == 1 {
			entry.Supersedes = "original"
		}
		if index == 2 {
			entry.Supersedes = "replacement"
			entry.Status = "wrong"
		}
		if _, err := database.AppendAssistantEntry(ctx, entry); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := database.AssistantBehavior(ctx, cursor, 10)
	if err != nil {
		t.Fatal(err)
	}
	var result struct{ Events []behaviorEvent }
	if err := json.Unmarshal(raw, &result); err != nil || len(result.Events) != 4 {
		t.Fatalf("%s %v", raw, err)
	}
	for index, want := range []string{"undo", "record", "superseded", "wrong"} {
		if result.Events[index].Event != want {
			t.Fatalf("%s", raw)
		}
	}
	if result.Events[1].Target != result.Events[2].Target {
		t.Fatal("lost superseded target")
	}
}

func TestBehaviorCursorExposurePrivacy(t *testing.T) {
	database, ctx := pagesDB(t)
	page := mustKeep(t, database, mustCreate(t, database, draft(1, "private-session", "private-title", pagesBase)), pagesBase)
	cursor, err := database.RecordPageExposure(ctx, page.ID, page.Version)
	if err != nil {
		t.Fatal(err)
	}
	tap := pageTap(page, page.Version, "private-action", map[string]string{"note": "private-value"}, pagesBase.Add(time.Minute))
	tap.Exposure = cursor
	for range 2 {
		if _, _, err := database.BeginAssistantPageAction(ctx, tap); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := database.RecordPageExposure(ctx, page.ID, page.Version); err != nil {
		t.Fatal(err)
	}
	read := func(after int64) []byte {
		raw, err := database.AssistantBehavior(ctx, after, 1)
		if err != nil || bytes.Contains(raw, []byte("private-")) || bytes.Contains(raw, []byte(page.ID)) {
			t.Fatalf("%s %v", raw, err)
		}
		return raw
	}
	first := read(cursor)
	if !bytes.Equal(first, read(cursor)) {
		t.Fatal("replay changed")
	}
	var result struct {
		Events []behaviorEvent
		After  int64
		More   bool `json:"has_more"`
	}
	if err := json.Unmarshal(first, &result); err != nil || len(result.Events) != 1 || !result.More || result.After <= cursor || result.Events[0].Exposure != cursor || result.Events[0].Event != "tap" {
		t.Fatalf("%s %v", first, err)
	}
	if next := read(result.After); !bytes.Contains(next, []byte(`"event":"exposure"`)) {
		t.Fatalf("second page %s", next)
	}
}
