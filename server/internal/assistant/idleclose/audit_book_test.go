package idleclose

import (
	"encoding/json"
	"strconv"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func auditEntry(id, outcome string) assistantwire.IdleArchiveAuditEntry {
	return assistantwire.IdleArchiveAuditEntry{
		ID:      assistantwire.IdleArchiveAuditID(id),
		Outcome: outcome,
	}
}

func TestAuditQueuePendingIndexAndUpsert(t *testing.T) {
	q := &AuditQueue{}
	if q.PendingIndex("a") != -1 {
		t.Fatal("empty queue index must be -1")
	}

	q.Upsert(PendingAudit{Entry: auditEntry("a", "one")})
	q.Upsert(PendingAudit{Entry: auditEntry("b", "two"), MirrorOnly: true})
	if idx := q.PendingIndex("a"); idx != 0 {
		t.Fatalf("index a = %d, want 0", idx)
	}
	if idx := q.PendingIndex("b"); idx != 1 {
		t.Fatalf("index b = %d, want 1", idx)
	}

	// Same id replaces in place and keeps position.
	q.Upsert(PendingAudit{Entry: auditEntry("a", "updated")})
	pending := q.Pending()
	if len(pending) != 2 {
		t.Fatalf("len = %d, want 2", len(pending))
	}
	if pending[0].Entry.Outcome != "updated" {
		t.Fatalf("replacement not applied: %+v", pending[0])
	}
	if q.PendingIndex("a") != 0 {
		t.Fatal("replacement must keep original position")
	}
}

func TestAuditQueueFIFOEvictionAtBound(t *testing.T) {
	q := &AuditQueue{}
	for i := 0; i < AuditMaxEntries; i++ {
		q.Upsert(PendingAudit{Entry: auditEntry("id-"+strconv.Itoa(i), "x")})
	}
	if len(q.Pending()) != AuditMaxEntries {
		t.Fatalf("len = %d, want %d", len(q.Pending()), AuditMaxEntries)
	}
	firstID := q.Pending()[0].Entry.ID
	q.Upsert(PendingAudit{Entry: auditEntry("overflow", "x")})
	if len(q.Pending()) != AuditMaxEntries {
		t.Fatalf("after overflow len = %d, want %d", len(q.Pending()), AuditMaxEntries)
	}
	if q.PendingIndex(firstID) != -1 {
		t.Fatal("oldest entry must be evicted FIFO")
	}
	if q.PendingIndex("overflow") != AuditMaxEntries-1 {
		t.Fatal("new entry must land at the tail")
	}
}

func TestAuditQueueSetPendingCompaction(t *testing.T) {
	q := &AuditQueue{}
	q.Upsert(PendingAudit{Entry: auditEntry("a", "x")})
	remaining := []PendingAudit{q.Pending()[0]}
	q.SetPending(remaining)
	if len(q.Pending()) != 1 || q.PendingIndex("a") != 0 {
		t.Fatal("SetPending should replace the slice")
	}
}

func TestAuditQueueAttempts(t *testing.T) {
	q := &AuditQueue{}
	if q.ActiveAttempt("a") {
		t.Fatal("attempt should not start active")
	}
	q.TrackAttempt("a")
	q.TrackAttempt("b")
	if !q.ActiveAttempt("a") || !q.ActiveAttempt("b") {
		t.Fatal("tracked attempts should be active")
	}
	q.UntrackAttempt("a")
	if q.ActiveAttempt("a") || !q.ActiveAttempt("b") {
		t.Fatal("only untracked id should clear")
	}
	// Untracking an unknown id is harmless.
	q.UntrackAttempt("missing")
}

func TestPendingAuditJSONShape(t *testing.T) {
	raw, err := json.Marshal(PendingAudit{Entry: auditEntry("z", "done")})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["entry"]; !ok {
		t.Fatalf("missing entry key in %s", raw)
	}
	if _, ok := m["mirror_only"]; ok {
		t.Fatalf("mirror_only must be omitted when false: %s", raw)
	}

	mirror, err := json.Marshal(PendingAudit{Entry: auditEntry("z", "done"), MirrorOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	var mm map[string]any
	if err := json.Unmarshal(mirror, &mm); err != nil {
		t.Fatal(err)
	}
	if mm["mirror_only"] != true {
		t.Fatalf("mirror_only should serialize true: %s", mirror)
	}
}

func TestMergeAuditEntriesReplacesAndPrepends(t *testing.T) {
	base := []assistantwire.IdleArchiveAuditEntry{auditEntry("1", "old"), auditEntry("2", "base")}
	pending := []assistantwire.IdleArchiveAuditEntry{
		auditEntry("2", "pending"),
		auditEntry("3", "pending-new"),
	}
	upsert := auditEntry("4", "upsert")

	got := MergeAuditEntries(base, pending, &upsert)
	if len(got) != 4 {
		t.Fatalf("len = %d, want 4: %+v", len(got), got)
	}
	if ids := idsOf(got); ids[0] != "4" || ids[1] != "3" || ids[2] != "1" || ids[3] != "2" {
		t.Fatalf("order = %v, want [4 3 1 2]", ids)
	}
	if got[3].Outcome != "pending" {
		t.Fatalf("same-id pending must replace base in place, got %q", got[3].Outcome)
	}
}

func TestMergeAuditEntriesNilUpsert(t *testing.T) {
	base := []assistantwire.IdleArchiveAuditEntry{auditEntry("1", "a")}
	got := MergeAuditEntries(base, nil, nil)
	if len(got) != 1 || got[0].ID != "1" {
		t.Fatalf("nil pending/upsert should return base: %+v", got)
	}
}

func TestMergeAuditEntriesCapsAtBound(t *testing.T) {
	base := make([]assistantwire.IdleArchiveAuditEntry, AuditMaxEntries)
	for i := range base {
		base[i] = auditEntry(strconv.Itoa(i), "base")
	}
	fresh := auditEntry("fresh", "new")
	got := MergeAuditEntries(base, nil, &fresh)
	if len(got) != AuditMaxEntries {
		t.Fatalf("len = %d, want %d", len(got), AuditMaxEntries)
	}
	if got[0].ID != "fresh" {
		t.Fatalf("newest should be first, got %q", got[0].ID)
	}
	if string(got[len(got)-1].ID) != strconv.Itoa(AuditMaxEntries-2) {
		t.Fatalf("oldest tail must be evicted; last = %q", got[len(got)-1].ID)
	}
}

func TestAuditEntrySameOutcome(t *testing.T) {
	a := auditEntry("1", "archived")
	a.CloseOutcome = "closed"
	a.RefusalCode = "not_idle"
	b := a
	if !AuditEntrySameOutcome(a, b) {
		t.Fatal("identical outcome identity must match")
	}
	c := a
	c.Outcome = "refused"
	if AuditEntrySameOutcome(a, c) {
		t.Fatal("different outcome must not match")
	}
	c = a
	c.CloseOutcome = "close_failed"
	if AuditEntrySameOutcome(a, c) {
		t.Fatal("different close outcome must not match")
	}
	c = a
	c.RefusalCode = "other"
	if AuditEntrySameOutcome(a, c) {
		t.Fatal("different refusal code must not match")
	}
	c = a
	c.ID = "2"
	if AuditEntrySameOutcome(a, c) {
		t.Fatal("different id must not match")
	}
	// Non-outcome fields are intentionally ignored.
	d := a
	d.Reason = "a totally different reason"
	d.Actor = "someone-else"
	if !AuditEntrySameOutcome(a, d) {
		t.Fatal("reason/actor differences must not affect outcome identity")
	}
}

// TestAuditQueueConcurrentUnderRootMutex mirrors the root book's contract: the
// AuditQueue itself is lock-free and every call is serialized by the root
// audit mutex.
func TestAuditQueueConcurrentUnderRootMutex(t *testing.T) {
	q := &AuditQueue{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for g := 0; g < 12; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				id := assistantwire.IdleArchiveAuditID("id")
				mu.Lock()
				q.Upsert(PendingAudit{Entry: auditEntry("id-"+strconv.Itoa(g)+"-"+strconv.Itoa(i), "x")})
				_ = q.PendingIndex(id)
				q.TrackAttempt(id)
				_ = q.ActiveAttempt(id)
				q.UntrackAttempt(id)
				mu.Unlock()
			}
		}(g)
	}
	wg.Wait()
}

func idsOf(es []assistantwire.IdleArchiveAuditEntry) []string {
	out := make([]string, len(es))
	for i := range es {
		out[i] = string(es[i].ID)
	}
	return out
}
