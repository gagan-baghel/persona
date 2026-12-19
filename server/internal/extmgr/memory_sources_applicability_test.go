package extmgr

import (
	"encoding/json"
	"testing"
)

// Applicability page layer: where/who/when are first taken as raw JSON, so one wrong
// JSON type nulls that dimension alone and never drops the entry. Valid
// siblings and the rest of the malformed entry's dimensions survive, and the
// aggregate counters carry only dimension/reason counts.
func TestMemoryPageOfApplicabilityPerDimensionTolerant(t *testing.T) {
	raw := json.RawMessage(`{
	  "entries": [
	    {"id":"qa-good","text":"qa: good entry with the full triple","status":"active","standing":true,
	     "where":{"mode":"limited","places":[{"kind":"project","id":"qa-project-a","name":"QA Project A"}],"excluded":[{"kind":"task","id":"qa-task-once"}]},
	     "who":{"mode":"limited","executors":["main","worker"]},
	     "when":{"mode":"limited","start":"2026-01-15","end":{"date":"2026-12-31"}}},
	    {"id":"qa-where-string","text":"qa: where is the wrong type","status":"active","where":"limited",
	     "who":{"mode":"any"},"when":{"mode":"unstated"}},
	    {"id":"qa-who-mode-number","text":"qa: who.mode is the wrong type","status":"active","who":{"mode":7},
	     "where":{"mode":"any"},"when":{"mode":"any"}},
	    {"id":"qa-when-end-array","text":"qa: when.end is the wrong type","status":"active","when":{"mode":"limited","end":[]},
	     "where":{"mode":"unstated"},"who":{"mode":"limited","executors":["leader"]}}
	  ],
	  "tagged": true,
	  "has_more": false
	}`)
	var drops map[string]int
	page, err := memoryPageOfCollect(raw, memoryTestBounds().AnswerMost, &drops)
	if err != nil {
		t.Fatalf("a page with one bad dimension per item must not fail the page: %v", err)
	}
	if len(page.Entries) != 4 {
		t.Fatalf("decoded %d entries %+v, want all four", len(page.Entries), page.Entries)
	}
	if drops["where/json_type"] != 1 || drops["who/json_type"] != 1 || drops["when/json_type"] != 1 || len(drops) != 3 {
		t.Fatalf("aggregate drops = %v, want one of each dimension", drops)
	}
	byID := map[string]int{}
	for i, w := range page.Entries {
		byID[w.ID] = i
	}
	w := page.Entries[byID["qa-good"]]
	if w.Where == nil || w.Where.Mode != "limited" || len(w.Where.Places) != 1 || w.Where.Places[0].Kind != "project" ||
		w.Where.Places[0].ID != "qa-project-a" || len(w.Where.Excluded) != 1 || w.Where.Excluded[0].Kind != "task" {
		t.Errorf("where block not decoded: %+v", w.Where)
	}
	if w.Who == nil || w.Who.Mode != "limited" || len(w.Who.Executors) != 2 || w.Who.Executors[0] != "main" {
		t.Errorf("who block not decoded: %+v", w.Who)
	}
	if w.When == nil || w.When.Mode != "limited" || w.When.Start != "2026-01-15" ||
		w.When.End == nil || w.When.End.Date != "2026-12-31" {
		t.Errorf("when block not decoded: %+v", w.When)
	}
	badWhere := page.Entries[byID["qa-where-string"]]
	if badWhere.Where != nil || badWhere.Who == nil || badWhere.When == nil || badWhere.Text == "" {
		t.Errorf("bad where must null only where: %+v", badWhere)
	}
	badWho := page.Entries[byID["qa-who-mode-number"]]
	if badWho.Who != nil || badWho.Where == nil || badWho.When == nil {
		t.Errorf("bad who must null only who: %+v", badWho)
	}
	badWhen := page.Entries[byID["qa-when-end-array"]]
	if badWhen.When != nil || badWhen.Where == nil || badWhen.Who == nil {
		t.Errorf("bad when must null only when: %+v", badWhen)
	}
}

// A wrong JSON type in a nested collection (places is not an array, an executor
// is a number) is the same per-dimension decode failure, not an entry drop.
func TestMemoryPageOfNestedDimensionTypeErrorsKeepEntry(t *testing.T) {
	raw := json.RawMessage(`{"entries":[
	  {"id":"qa-places-object","text":"qa: places is an object","status":"active",
	   "where":{"mode":"limited","places":{"kind":"space","id":"qa-space"}}},
	  {"id":"qa-executor-number","text":"qa: an executor is a number","status":"active",
	   "who":{"mode":"limited","executors":["main",7]}},
	  {"id":"qa-ok","text":"qa: plain sibling","status":"active"}
	],"tagged":true,"has_more":false}`)
	var drops map[string]int
	page, err := memoryPageOfCollect(raw, memoryTestBounds().AnswerMost, &drops)
	if err != nil {
		t.Fatalf("page refused: %v", err)
	}
	if len(page.Entries) != 3 {
		t.Fatalf("all three entries must survive, got %d", len(page.Entries))
	}
	if page.Entries[0].Where != nil || page.Entries[0].Who != nil || page.Entries[1].Who != nil ||
		page.Entries[1].Where != nil || page.Entries[2].ID != "qa-ok" {
		t.Errorf("unexpected decoded blocks: %+v", page.Entries)
	}
	if drops["where/json_type"] != 1 || drops["who/json_type"] != 1 {
		t.Errorf("drops = %v, want where and who counts", drops)
	}
}

// The page layer is lenient about enum strings: an unknown applicability mode
// decodes as a plain string and reaches the assistant's independent dimension
// validation, which nulls that dimension but keeps the entry.
func TestMemoryPageOfApplicabilityUnknownEnumReachesEntryCheck(t *testing.T) {
	raw := json.RawMessage(`{"entries":[
	  {"id":"qa-enum","text":"qa: unknown mode string","status":"active","where":{"mode":"future"}},
	  {"id":"qa-ok","text":"qa: plain sibling","status":"active"}
	],"tagged":true,"has_more":false}`)
	page, err := memoryPageOf(raw, memoryTestBounds().AnswerMost)
	if err != nil {
		t.Fatalf("page refused: %v", err)
	}
	if len(page.Entries) != 2 {
		t.Fatalf("page layer must keep both entries for the entry rule check, got %d", len(page.Entries))
	}
	if page.Entries[0].Where == nil || page.Entries[0].Where.Mode != "future" {
		t.Errorf("unknown enum should decode as a string for the entry check: %+v", page.Entries[0].Where)
	}
}
