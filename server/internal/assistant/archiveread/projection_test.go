package archiveread

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func archiveRec(machine, session string, archived bool, changed time.Time) Record {
	return Record{
		Session:   proto.Session{MachineID: machine, SessionID: session, Status: proto.StatusOffline, State: proto.StateOffline},
		Archived:  archived,
		ChangedAt: changed,
	}
}

func TestRowAndRowOf(t *testing.T) {
	changed := time.Date(2026, 12, 19, 1, 0, 0, 0, time.UTC)
	rec := archiveRec("mac", "s1", true, changed)
	row := Row(rec)
	if !row.Archived || row.ArchiveChangedAt == nil || !row.ArchiveChangedAt.Equal(changed) {
		t.Fatalf("Row did not settle archive marks: %+v", row)
	}
	if row.Status != proto.StatusOffline {
		t.Fatalf("Row changed status unexpectedly: %s", row.Status)
	}

	key := RuntimeListID("mac", "s1")
	records := map[string]Record{key: rec}
	got, ok := RowOf("mac", "s1", records)
	if !ok || got.SessionID != "s1" || !got.Archived {
		t.Fatalf("RowOf = (%+v, %v), want the record row", got, ok)
	}
	if _, ok := RowOf("mac", "missing", records); ok {
		t.Fatal("RowOf found a missing session")
	}
	// A key can exist under the machine's id but carry another machine's snapshot; RowOf must reject it.
	foreign := rec
	foreign.Session.MachineID = "box"
	records[key] = foreign
	if _, ok := RowOf("mac", "s1", records); ok {
		t.Fatal("RowOf returned a record whose snapshot belongs to another machine")
	}
}

func TestMarkSessionsMarksRowsAndListsKeys(t *testing.T) {
	now := time.Now().UTC()
	changed := now.Add(-24 * time.Hour)
	list := []proto.Session{{
		MachineID: "mac", SessionID: "live", Agent: "claude",
		Status: proto.StatusOffline, State: proto.StateOffline, UpdatedAt: now.Add(-48 * time.Hour),
	}}
	rec := archiveRec("mac", "live", true, changed)
	records := map[string]Record{RuntimeListID("mac", "live"): rec}

	listed := MarkSessions("mac", list, records, nil, 0)
	if !list[0].Archived {
		t.Fatal("MarkSessions did not archive the idle row")
	}
	if want := RuntimeListID("mac", "live") + "\n"; listed != want {
		t.Fatalf("listed keys = %q, want %q", listed, want)
	}

	// A pending durable restore keeps the row visible even though the record is archived.
	pending := map[string]bool{RuntimeListID("mac", "live"): true}
	visible := []proto.Session{{MachineID: "mac", SessionID: "live", Status: proto.StatusOffline, State: proto.StateOffline,
		UpdatedAt: now.Add(-48 * time.Hour)}}
	MarkSessions("mac", visible, records, pending, 0)
	if visible[0].Archived {
		t.Fatal("pending restore was hidden before its write succeeded")
	}
}

func TestRowRecordUsesAliasesAndNewestWins(t *testing.T) {
	older := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	newer := older.Add(10 * 24 * time.Hour)
	s := proto.Session{MachineID: "mac", SessionID: "new-id"}
	s.SetAliases([]string{"old-id"})
	records := map[string]Record{
		RuntimeListID("mac", "old-id"): archiveRec("mac", "old-id", true, older),
		RuntimeListID("mac", "new-id"): archiveRec("mac", "new-id", true, newer),
	}
	var listed strings.Builder
	rec, ok := RowRecord("mac", &s, records, &listed)
	if !ok || rec.ChangedAt != newer {
		t.Fatalf("RowRecord = %v ok=%v, want the newer own-id record", rec.ChangedAt, ok)
	}
	// Alias keys are listed first, then the own id.
	wantListed := RuntimeListID("mac", "old-id") + "\n" + RuntimeListID("mac", "new-id") + "\n"
	if listed.String() != wantListed {
		t.Fatalf("listed = %q, want %q", listed.String(), wantListed)
	}

	// A strictly newer alias record wins over the own-id record.
	records[RuntimeListID("mac", "old-id")] = archiveRec("mac", "old-id", true, newer.Add(time.Hour))
	rec, ok = RowRecord("mac", &s, records, nil)
	if !ok || !rec.ChangedAt.Equal(newer.Add(time.Hour)) {
		t.Fatalf("newer alias did not win: %v ok=%v", rec.ChangedAt, ok)
	}
}

func TestLookupKeyWritesEveryFoundKey(t *testing.T) {
	records := map[string]Record{
		RuntimeListID("mac", "a"): archiveRec("mac", "a", true, time.Now()),
	}
	var listed strings.Builder
	if _, ok := LookupKey("mac", "a", records, &listed); !ok {
		t.Fatal("LookupKey missed the ASCII fast path")
	}
	if listed.String() != RuntimeListID("mac", "a")+"\n" {
		t.Fatalf("listed = %q", listed.String())
	}
	// A non-ASCII id falls back to JSON marshalling and still round-trips.
	unicode := "会话-😀"
	records[RuntimeListID("mac", unicode)] = archiveRec("mac", unicode, false, time.Now())
	if _, ok := LookupKey("mac", unicode, records, nil); !ok {
		t.Fatal("LookupKey missed the escaped fallback key")
	}
}

func TestTailKeysSortedBoundaryAndMachineFilter(t *testing.T) {
	records := map[string]Record{
		RuntimeListID("mac", "c"): archiveRec("mac", "c", true, time.Now()),
		RuntimeListID("mac", "a"): archiveRec("mac", "a", false, time.Now()),
		RuntimeListID("mac", "b"): archiveRec("mac", "b", true, time.Now()),
		RuntimeListID("box", "d"): archiveRec("box", "d", true, time.Now()),
	}
	// Nothing listed: every mac key, sorted; the other machine is excluded.
	keys := TailKeys("mac", records, "")
	if strings.Join(keys, ",") != strings.Join([]string{
		RuntimeListID("mac", "a"), RuntimeListID("mac", "b"), RuntimeListID("mac", "c"),
	}, ",") {
		t.Fatalf("TailKeys = %v, want sorted mac keys", keys)
	}
	// One listed key is removed from the tail.
	listed := RuntimeListID("mac", "a") + "\n"
	keys = TailKeys("mac", records, listed)
	if strings.Join(keys, ",") != strings.Join([]string{
		RuntimeListID("mac", "b"), RuntimeListID("mac", "c"),
	}, ",") {
		t.Fatalf("TailKeys with listed = %v", keys)
	}
	// A trailing newline / empty lines do not create phantom seen keys.
	keys = TailKeys("mac", records, listed+"\n")
	if len(keys) != 2 {
		t.Fatalf("double newline changed tail: %v", keys)
	}
}

func TestNewTailSplitsInSortedOrder(t *testing.T) {
	records := map[string]Record{
		RuntimeListID("mac", "z-arch"): archiveRec("mac", "z-arch", true, time.Now()),
		RuntimeListID("mac", "a-rest"): archiveRec("mac", "a-rest", false, time.Now()),
		RuntimeListID("mac", "m-arch"): archiveRec("mac", "m-arch", true, time.Now()),
	}
	tail := NewTail("mac", &records, records, "")
	if len(tail.Keys) != 3 {
		t.Fatalf("Keys = %v", tail.Keys)
	}
	if strings.Join(tail.Restored, ",") != RuntimeListID("mac", "a-rest") {
		t.Fatalf("Restored = %v", tail.Restored)
	}
	wantArchived := []string{RuntimeListID("mac", "m-arch"), RuntimeListID("mac", "z-arch")}
	if strings.Join(tail.Archived, ",") != strings.Join(wantArchived, ",") {
		t.Fatalf("Archived = %v, want %v", tail.Archived, wantArchived)
	}
}

func TestAppliedWholeAndApart(t *testing.T) {
	records := map[string]Record{
		RuntimeListID("mac", "tail-rest"): archiveRec("mac", "tail-rest", false, time.Now()),
		RuntimeListID("mac", "tail-arch"): archiveRec("mac", "tail-arch", true, time.Now()),
	}
	applied := Applied{
		List: []proto.Session{
			{SessionID: "visible"},
			{SessionID: "listed-arch", Archived: true},
		},
		Records:  records,
		Tail:     []string{RuntimeListID("mac", "tail-rest"), RuntimeListID("mac", "tail-arch")},
		Restored: []string{RuntimeListID("mac", "tail-rest")},
		Archived: []string{RuntimeListID("mac", "tail-arch")},
	}

	whole := applied.Whole()
	wantWhole := []string{"visible", "listed-arch", "tail-rest", "tail-arch"}
	if got := sessionIDs(whole); strings.Join(got, ",") != strings.Join(wantWhole, ",") {
		t.Fatalf("Whole order = %v, want %v", got, wantWhole)
	}
	// Whole with no tail returns the same underlying list.
	if noTail := (Applied{List: applied.List}).Whole(); len(noTail) != 2 {
		t.Fatalf("empty Tail should return List unchanged, got %d", len(noTail))
	}

	shown, part := applied.Apart()
	if got := sessionIDs(shown); strings.Join(got, ",") != "visible,tail-rest" {
		t.Fatalf("Apart shown = %v, want visible,tail-rest", got)
	}
	if got := sessionIDs(part.Rows); strings.Join(got, ",") != "listed-arch" {
		t.Fatalf("Apart part.Rows = %v, want listed-arch", got)
	}
	if strings.Join(part.Keys, ",") != RuntimeListID("mac", "tail-arch") {
		t.Fatalf("Part.Keys = %v", part.Keys)
	}
	if part.Records == nil || len(part.Records) != 2 {
		t.Fatalf("Part did not carry the record set: %+v", part.Records)
	}
}

func sessionIDs(rows []proto.Session) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.SessionID)
	}
	return out
}
