package memoryapp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/proto"
)

// The optional where/who/when applicability triple decodes and
// validates at the entry boundary. Absent blocks decode as nil; a well-formed
// triple maps to the proto contract. A malformed block ignores that one
// dimension while the entry and the other dimensions survive; only an
// entry-base rule violation rejects the whole entry.

// A well-formed triple with every collection and both date and event ends maps
// through with its values intact.
func TestDecodeApplicabilityValidTriple(t *testing.T) {
	w := wire.MemoryEntry{
		ID: "qa-triple", Text: "qa: project rule carrying the full applicability triple", Status: "active", Standing: true,
		Where: &wire.MemoryWhere{Mode: "limited",
			Places: []wire.MemoryPlaceRef{
				{Kind: "project", ID: "qa-project-a", Name: "QA Project A"},
				{Kind: "space", ID: "qa-space-main"},
			},
			Excluded: []wire.MemoryPlaceRef{{Kind: "task", ID: "qa-task-once", Name: "QA one-off task"}},
		},
		Who: &wire.MemoryWho{Mode: "limited", Executors: []string{"main", "leader", "worker", "background"}},
		When: &wire.MemoryWhen{Mode: "limited", Start: "2026-01-15",
			End: &wire.MemoryWhenEnd{Date: "2026-12-31"}},
	}
	where, who, when, ok := Decode(w)
	if !ok || where == nil || who == nil || when == nil {
		t.Fatalf("Decode of a valid triple: ok=%v blocks=%+v %+v %+v", ok, where, who, when)
	}
	if where.Mode != proto.AssistantEntryApplicabilityLimited || len(where.Places) != 2 ||
		where.Places[0].Kind != proto.AssistantEntryPlaceProject || where.Places[0].ID != "qa-project-a" ||
		where.Places[0].Name != "QA Project A" || where.Places[1].Kind != proto.AssistantEntryPlaceSpace ||
		len(where.Excluded) != 1 || where.Excluded[0].Kind != proto.AssistantEntryPlaceTask {
		t.Errorf("where mapped wrong: %+v", where)
	}
	if who.Mode != proto.AssistantEntryApplicabilityLimited ||
		len(who.Executors) != 4 || who.Executors[0] != "main" || who.Executors[3] != "background" {
		t.Errorf("who mapped wrong: %+v", who)
	}
	if when.Mode != proto.AssistantEntryApplicabilityLimited || when.Start != "2026-01-15" ||
		when.End == nil || when.End.Date != "2026-12-31" {
		t.Errorf("when mapped wrong: %+v", when)
	}
	// Validate runs the scalar rules too and returns the same decoded triple.
	vWhere, vWho, vWhen, vOK := Validate(w)
	if !vOK || vWhere == nil || vWho == nil || vWhen == nil ||
		vWhere.Mode != where.Mode || len(vWhere.Places) != len(where.Places) ||
		vWho.Mode != who.Mode || vWhen.End == nil || vWhen.End.Date != when.End.Date {
		t.Errorf("Validate did not return the decoded triple: ok=%v %+v %+v %+v", vOK, vWhere, vWho, vWhen)
	}

	// The event-ended and the two open three-way modes are valid too.
	event := wire.MemoryEntry{ID: "qa-event-end", Text: "qa: ends when the to-do closes", Status: "active",
		When: &wire.MemoryWhen{Mode: "limited", End: &wire.MemoryWhenEnd{Event: "todo_closed", Ref: "qa-todo-1", Label: "QA task done"}}}
	if _, _, when, ok := Decode(event); !ok || when.End == nil || when.End.Event != "todo_closed" || when.End.Ref != "qa-todo-1" {
		t.Errorf("event end not decoded: ok=%v when=%+v", ok, when)
	}
	for _, mode := range []string{"any", "unstated"} {
		w := wire.MemoryEntry{ID: "qa-" + mode, Text: "qa: open mode", Status: "active",
			Where: &wire.MemoryWhere{Mode: mode}, Who: &wire.MemoryWho{Mode: mode}, When: &wire.MemoryWhen{Mode: mode}}
		if _, _, _, ok := Decode(w); !ok {
			t.Errorf("mode %q should be valid", mode)
		}
	}
	// No blocks at all: nil blocks and ok, the byte-compatible legacy path.
	if where, who, when, ok := Decode(wire.MemoryEntry{ID: "qa-plain", Text: "qa: plain", Status: "active"}); !ok ||
		where != nil || who != nil || when != nil {
		t.Errorf("absent blocks must decode to nil with ok: %v %+v %+v %+v", ok, where, who, when)
	}
}

// Every malformed applicability block is ignored as that one dimension: the
// entry stays valid (ok true), the broken block is nil and exactly one
// aggregate reason is recorded.
func TestValidateMalformedApplicability(t *testing.T) {
	tooManyPlaces := make([]wire.MemoryPlaceRef, applicabilityPlacesMost+1)
	for i := range tooManyPlaces {
		tooManyPlaces[i] = wire.MemoryPlaceRef{Kind: "space", ID: wire.MemoryPlaceID(fmt.Sprintf("qa-place-%02d", i))}
	}
	tooManyExecutors := []string{"main", "main", "leader", "worker", "background"} // five against maxItems 4
	cases := map[string]wire.MemoryEntry{
		"where unknown mode": {ID: "qa-bad", Text: "qa: bad where mode", Status: "active",
			Where: &wire.MemoryWhere{Mode: "everywhere"}},
		"where unknown place kind": {ID: "qa-bad", Text: "qa: bad place kind", Status: "active",
			Where: &wire.MemoryWhere{Mode: "limited", Places: []wire.MemoryPlaceRef{{Kind: "continent", ID: "qa-x"}}}},
		"where bad place id": {ID: "qa-bad", Text: "qa: bad place id", Status: "active",
			Where: &wire.MemoryWhere{Mode: "limited", Places: []wire.MemoryPlaceRef{{Kind: "project", ID: "bad\x00id"}}}},
		"where empty place id": {ID: "qa-bad", Text: "qa: empty place id", Status: "active",
			Where: &wire.MemoryWhere{Mode: "limited", Places: []wire.MemoryPlaceRef{{Kind: "project", ID: ""}}}},
		"where overlong place name": {ID: "qa-bad", Text: "qa: long name", Status: "active",
			Where: &wire.MemoryWhere{Mode: "limited", Places: []wire.MemoryPlaceRef{{Kind: "project", ID: "qa-p", Name: strings.Repeat("n", placeNameMost+1)}}}},
		"where too many places": {ID: "qa-bad", Text: "qa: many places", Status: "active",
			Where: &wire.MemoryWhere{Mode: "limited", Places: tooManyPlaces}},
		"where too many excluded": {ID: "qa-bad", Text: "qa: many excluded", Status: "active",
			Where: &wire.MemoryWhere{Mode: "limited", Excluded: tooManyPlaces}},
		"who unknown mode": {ID: "qa-bad", Text: "qa: bad who mode", Status: "active",
			Who: &wire.MemoryWho{Mode: "specific"}},
		"who unknown executor": {ID: "qa-bad", Text: "qa: bad executor", Status: "active",
			Who: &wire.MemoryWho{Mode: "limited", Executors: []string{"admin"}}},
		"who too many executors": {ID: "qa-bad", Text: "qa: many executors", Status: "active",
			Who: &wire.MemoryWho{Mode: "limited", Executors: tooManyExecutors}},
		"when unknown mode": {ID: "qa-bad", Text: "qa: bad when mode", Status: "active",
			When: &wire.MemoryWhen{Mode: "forever"}},
		"when bad start shape": {ID: "qa-bad", Text: "qa: bad start", Status: "active",
			When: &wire.MemoryWhen{Mode: "limited", Start: "2026/12/06"}},
		"when impossible start date": {ID: "qa-bad", Text: "qa: impossible start", Status: "active",
			When: &wire.MemoryWhen{Mode: "limited", Start: "2026-02-30"}},
		"when empty end block": {ID: "qa-bad", Text: "qa: empty end", Status: "active",
			When: &wire.MemoryWhen{Mode: "limited", End: &wire.MemoryWhenEnd{}}},
		"when unknown end event": {ID: "qa-bad", Text: "qa: bad event", Status: "active",
			When: &wire.MemoryWhen{Mode: "limited", End: &wire.MemoryWhenEnd{Event: "task_done"}}},
		"when bad end date": {ID: "qa-bad", Text: "qa: bad end date", Status: "active",
			When: &wire.MemoryWhen{Mode: "limited", End: &wire.MemoryWhenEnd{Date: "2026-13-01"}}},
		"when overlong end ref": {ID: "qa-bad", Text: "qa: long ref", Status: "active",
			When: &wire.MemoryWhen{Mode: "limited", End: &wire.MemoryWhenEnd{Event: "todo_closed", Ref: strings.Repeat("r", whenEndRefMost+1)}}},
		"when overlong end label": {ID: "qa-bad", Text: "qa: long label", Status: "active",
			When: &wire.MemoryWhen{Mode: "limited", End: &wire.MemoryWhenEnd{Label: strings.Repeat("l", whenEndLabelMost+1)}}},
	}
	for name, bad := range cases {
		t.Run(name, func(t *testing.T) {
			where, who, when, ok, drops := ValidateReported(bad)
			if !ok {
				t.Fatal("a malformed dimension must not drop the whole entry")
			}
			if len(drops) != 1 {
				t.Fatalf("drops = %v, want exactly one dimension/reason", drops)
			}
			if where != nil && bad.Where != nil || who != nil && bad.Who != nil || when != nil && bad.When != nil {
				t.Fatalf("the invalid dimension was not nulled: where=%+v who=%+v when=%+v", where, who, when)
			}
		})
	}
}

// The date validator accepts the three precisions and real calendar dates only.
func TestDateOK(t *testing.T) {
	for _, s := range []string{"", "2026", "2026-12", "2026-12-06", "2000-02-29"} {
		if !dateOK(s) {
			t.Errorf("date %q should be valid", s)
		}
	}
	for _, s := range []string{"2026-13", "2026-02-30", "2026-1", "2026-12-6", "2026/12/06", "next week", "2026-12-06T00:00:00Z"} {
		if dateOK(s) {
			t.Errorf("date %q should be invalid", s)
		}
	}
}

// The scalar schema rules still hold after the move: a non-active status or an
// out-of-range bound rejects the entry before the applicability decode.
func TestValidateScalarRules(t *testing.T) {
	for _, w := range []wire.MemoryEntry{
		{ID: "qa-x", Text: "qa: candidate", Status: "candidate"},
		{ID: "", Text: "qa: no id", Status: "active"},
		{ID: "qa bad id", Text: "qa: space id", Status: "active"},
		{ID: "qa-x", Text: "   ", Status: "active"},
		{ID: "qa-x", Text: strings.Repeat("x", EntryTextMost+1), Status: "active"},
		{ID: "qa-x", Text: "qa: rank", Status: "active", Rank: EntryRankMost + 1},
		{ID: "qa-x", Text: "qa: neg rank", Status: "active", Rank: -1},
		{ID: "qa-x", Text: "qa: space", Status: "active", OriginSpace: "QA Finance"},
		{ID: "qa-x", Text: "qa: cats", Status: "active", Categories: make([]string, EntryCategoriesMost+1)},
	} {
		if _, _, _, ok := Validate(w); ok {
			t.Errorf("scalar rule violation accepted: %+v", w)
		}
	}
	valid := wire.MemoryEntry{ID: "qa-ok", Text: "  qa: kept, trimmed  ", Status: "active", OriginSpace: "qa-finance",
		Categories: []string{"finance"}, Facet: "world", Subjects: []string{"budget envelope"}}
	if _, _, _, ok := Validate(valid); !ok {
		t.Fatal("a valid entry was rejected")
	}
}

// Reincluded is an optional third place set with the same bounds and entry-local
// validation as places/excluded: absent or empty is compatible, 33 items or one
// malformed item drops this entry alone.
func TestDecodeWhereReincluded(t *testing.T) {
	valid := wire.MemoryWhere{Mode: "unstated",
		Reincluded: []wire.MemoryPlaceRef{{Kind: "task", ID: "qa-task-y", Name: "QA task Y"}}}
	where, ok := whereOf(&valid)
	if !ok || len(where.Reincluded) != 1 || where.Reincluded[0].ID != "qa-task-y" {
		t.Fatalf("reincluded = %+v, ok %v", where, ok)
	}
	empty := wire.MemoryWhere{Mode: "unstated"}
	if where, ok := whereOf(&empty); !ok || len(where.Reincluded) != 0 {
		t.Fatalf("empty reincluded: %+v, ok %v", where, ok)
	}
	tooMany := wire.MemoryWhere{Mode: "unstated", Reincluded: make([]wire.MemoryPlaceRef, applicabilityPlacesMost+1)}
	for i := range tooMany.Reincluded {
		tooMany.Reincluded[i] = wire.MemoryPlaceRef{Kind: "project", ID: "qa-project"}
	}
	if _, ok := whereOf(&tooMany); ok {
		t.Fatal("33 reincluded places were accepted")
	}
	badItem := wire.MemoryWhere{Mode: "unstated", Reincluded: []wire.MemoryPlaceRef{
		{Kind: "task", ID: "qa-task-ok"}, {Kind: "continent", ID: "qa-place"},
	}}
	if _, ok := whereOf(&badItem); ok {
		t.Fatal("an invalid reincluded item was accepted")
	}
}
