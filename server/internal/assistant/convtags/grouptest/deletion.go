package grouptest

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/archiveread"
	"github.com/nwverse/persona/server/internal/assistant/convtags"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/db"
)

type DeleteAttempt struct {
	profile, book, tombstone Row
	survivor                 json.RawMessage
	machine                  string
}

// FailCleanup interleaves at the tag CAS, after this DELETE has actually persisted its tombstone.
// The other Service uses its ordinary tag route; a failure injects an error only after tombstoning.
func FailCleanup(t *testing.T, st *Store, deleting, other http.Handler, machine string, siblingWrite bool) DeleteAttempt {
	t.Helper()
	before := Pair(t, st)
	a := DeleteAttempt{profile: before[0], book: before[1], machine: machine}
	p := new(Trace)
	p.BeforeCAS = func() {
		a.tombstone = ReadRow(t, st, db.ConversationDeletionsKey)
		rows := Read[map[string]struct {
			ID string `json:"session_id"`
		}](t, st, db.ConversationDeletionsKey)
		if rows[archiveread.RuntimeListID(machine, Other)].ID != Other {
			t.Fatal("tag cleanup preceded its tombstone")
		}
		if siblingWrite {
			new(Trace).Edit(t, other, http.MethodPut, Root+"/conversations/"+Main+"/tags", `{"tags":["on another device"]}`, 200, true)
			a.book = ReadRow(t, st, convtags.BookKey)
		} else {
			st.FailPuts(errors.New("cannot save tags"))
		}
	}
	defer st.FailPuts(nil)
	status := http.StatusBadGateway
	if siblingWrite {
		status = http.StatusConflict
	}
	p.Do(t, deleting, http.MethodDelete, Root+"/conversations/"+Other, `{"machine_id":"`+machine+`"}`, status)
	p.WantEvents(t, 0)
	p.WantCAS(t, 1, map[string]int64{settings.ProfileKey: a.profile.Rev, convtags.BookKey: before[1].Rev}, convtags.BookKey)
	if Pair(t, st) != [2]Row{a.profile, a.book} {
		t.Fatal("failed cleanup lost a row or revision")
	}
	tags := Read[map[string]json.RawMessage](t, st, convtags.BookKey)
	a.survivor = tags[Main]
	if a.survivor == nil || tags[Other] == nil {
		t.Fatalf("unexpected book before retry: %v", tags)
	}
	return a
}

func (a DeleteAttempt) Retry(t *testing.T, st *Store, deleting http.Handler) Row {
	t.Helper()
	p := new(Trace)
	out := p.Do(t, deleting, http.MethodDelete, Root+"/conversations/"+Other, `{"machine_id":"`+a.machine+`"}`, 200)
	var answer struct {
		Deleted bool `json:"deleted"`
	}
	if json.Unmarshal(out.Body.Bytes(), &answer) != nil || !answer.Deleted {
		t.Fatalf("retry DELETE: %s", out.Body)
	}
	p.WantEvents(t, 1)
	p.WantCAS(t, 1, map[string]int64{settings.ProfileKey: a.profile.Rev, convtags.BookKey: a.book.Rev}, convtags.BookKey)
	after := Pair(t, st)
	tags := Read[map[string]json.RawMessage](t, st, convtags.BookKey)
	if after[0] != a.profile || after[1].Rev != a.book.Rev+1 || ReadRow(t, st, db.ConversationDeletionsKey) != a.tombstone || len(tags) != 1 || !reflect.DeepEqual(a.survivor, tags[Main]) {
		t.Fatal("retry must preserve the whole sibling record and original tombstone and remove only the target")
	}
	return after[1]
}
