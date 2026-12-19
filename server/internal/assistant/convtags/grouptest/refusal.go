package grouptest

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/convtags"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/db"
)

// UnchangedRows snapshots complete row contents and, when the store exposes them, revisions.
func UnchangedRows(t *testing.T, st platform.Store) func() {
	t.Helper()
	read := func() [2]Row {
		if rev, ok := st.(settings.RevisionStore); ok {
			return Pair(t, rev)
		}
		return [2]Row{{JSON: string(Read[json.RawMessage](t, st, settings.ProfileKey))}, {JSON: string(Read[json.RawMessage](t, st, convtags.BookKey))}}
	}
	before := read()
	return func() {
		t.Helper()
		if after := read(); after != before {
			t.Fatalf("refusal changed durable rows: before %v, after %v", before, after)
		}
	}
}

func ProfileEchoes(t *testing.T, loser http.Handler, old string) {
	t.Helper()
	for _, method := range []string{http.MethodPut, http.MethodPatch} {
		for _, echo := range []string{old, "null", "[]"} {
			p := new(Trace)
			p.Refusal(t, loser, method, Root, `{"notes":"not saved","conversation_groups":`+echo+`}`)
			p.WantCAS(t, 0, nil)
		}
	}
}

func coldFailures(t *testing.T, st *Store, s http.Handler) {
	t.Helper()
	Edit{http.MethodPut, Move, `{"group":"trip","expected_conversation_groups":[]}`, 409}.Refused(t, s)
	st.FailPuts(errors.New("cannot save"))
	defer st.FailPuts(nil)
	new(Trace).Edit(t, s, http.MethodPut, Move, Trip, 500, false)
	new(Trace).Edit(t, s, http.MethodPut, Tags, `{"tags":["new"]}`, 500, false)
}

func Tombstoned() []Edit {
	return []Edit{{http.MethodPut, Move, Trip, 410}, {http.MethodPut, Tags, `{"tags":["personal"]}`, 410}}
}

// DeletionWins commits the ledger row between capture and CAS, not before the handler starts.
func DeletionWins(t *testing.T, st *Store, s http.Handler, machine string, tags bool) {
	t.Helper()
	before := Pair(t, st)
	var won Row
	p := &Trace{BeforeCAS: func() {
		Tombstone(t, st, machine)
		won = ReadRow(t, st, db.ConversationDeletionsKey)
	}}
	path, body, writes := Move, Trip, []string{settings.ProfileKey, convtags.BookKey}
	if tags {
		path, body, writes = Tags, `{"tags":["personal"]}`, []string{convtags.BookKey}
	}
	p.Edit(t, s, http.MethodPut, path, body, 409, false)
	p.WantCAS(t, 1, map[string]int64{settings.ProfileKey: before[0].Rev, convtags.BookKey: before[1].Rev, db.ConversationDeletionsKey: 0}, writes...)
	if before != Pair(t, st) || won != ReadRow(t, st, db.ConversationDeletionsKey) || len(Read[map[string]json.RawMessage](t, st, db.ConversationDeletionsKey)) != 1 {
		t.Fatal("deletion race lost a row or the winning tombstone")
	}
}

// RefusalSchedule describes the cache precondition separately from the request. Preparation may
// legitimately commit an edit; the caller observes its own Service only once preparation is complete.
type RefusalSchedule struct {
	Name                               string
	PrimeProfile, PrimeTags, BatchOnly bool
	Alias                              string
}

func RefusalSchedules() []RefusalSchedule {
	return []RefusalSchedule{
		{Name: "cold"}, {Name: "expired", PrimeProfile: true},
		{Name: "no-op and invalid", PrimeProfile: true, PrimeTags: true},
		{Name: "explicit empty", PrimeProfile: true, PrimeTags: true},
		{Name: "echo", PrimeProfile: true, PrimeTags: true},
		{Name: "batch only", PrimeProfile: true, PrimeTags: true, BatchOnly: true},
		{Name: "existing tombstone", PrimeProfile: true, PrimeTags: true},
		{Name: "physical alias", PrimeProfile: true, PrimeTags: true, Alias: "old-server"},
		{Name: "racing deletion: move", PrimeProfile: true, PrimeTags: true},
		{Name: "racing deletion: tags", PrimeProfile: true, PrimeTags: true},
	}
}

func (run RefusalSchedule) Prepare(t *testing.T, st *Store, s, winner http.Handler, machine string) func() {
	t.Helper()
	var edits []Edit
	switch run.Name {
	case "cold", "expired":
		return func() { coldFailures(t, st, s) }
	case "no-op and invalid":
		new(Trace).Edit(t, s, http.MethodPut, Tags, JSON(t, map[string]any{"tags": FullTags}), 200, true)
		edits = NoOpAndInvalid()
	case "explicit empty":
		new(Trace).Edit(t, s, http.MethodPut, Groups, Clear, 200, true)
		edits = AfterExplicitEmpty()
	case "echo":
		new(Trace).Edit(t, winner, http.MethodPut, Move, Trip, 200, true)
		return func() { ProfileEchoes(t, s, Planning) }
	case "batch only":
		edits = BatchOnly()
	case "existing tombstone", "physical alias":
		if run.Alias != "" {
			machine = run.Alias
		}
		Tombstone(t, st, machine)
		edits = Tombstoned()
	case "racing deletion: move", "racing deletion: tags":
		return func() { DeletionWins(t, st, s, machine, run.Name == "racing deletion: tags") }
	default:
		t.Fatalf("unknown refusal schedule %q", run.Name)
	}
	return func() {
		t.Helper()
		for _, e := range edits {
			e.Refused(t, s)
		}
	}
}
