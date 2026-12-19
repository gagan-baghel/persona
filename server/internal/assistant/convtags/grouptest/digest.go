package grouptest

import (
	"errors"
	"net/http"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/convtags"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/db"
)

type DigestOrder string

const (
	SameService  DigestOrder = "same Service saves after move reads"
	AlreadySaved DigestOrder = "durable digest leads local cache"
	RemoteSave   DigestOrder = "remote digest before commit"
	Unreadable   DigestOrder = "remote digest unreadable"
)

func DigestOrders() []DigestOrder {
	return []DigestOrder{SameService, AlreadySaved, RemoteSave, Unreadable}
}

// Arm places the digest save on the specified side of the move's capture/commit boundaries.
// checkRead observes the losing/stale manager without refreshing its cache; save uses a real writer.
func (order DigestOrder) Arm(t *testing.T, st *CompositeStore, checkRead func(), save func(local bool)) (*Trace, func()) {
	t.Helper()
	before := Pair(t, st)
	digest := ReadRow(t, st, DigestRow)
	p := new(Trace)
	captured := false
	if order == AlreadySaved {
		Put(t, st, DigestRow, 120)
	}
	p.AfterBookRead = func() {
		if captured || p.Calls != 0 {
			t.Fatal("expected one book read before committing")
		}
		captured = true
		if checkRead != nil {
			checkRead()
		}
		if order == SameService {
			save(true)
		}
		if Pair(t, st) != before {
			t.Fatal("standalone digest save changed profile/book values or revisions")
		}
	}
	p.BeforeCAS = func() {
		if order == RemoteSave || order == Unreadable {
			save(false)
			if order == Unreadable {
				st.FailSettings(errors.New("temporary read failure"))
			}
		}
	}
	t.Cleanup(func() { st.FailSettings(nil) })
	return p, func() {
		t.Helper()
		p.WantCAS(t, 1, map[string]int64{settings.ProfileKey: before[0].Rev, convtags.BookKey: before[1].Rev, db.ConversationDeletionsKey: 0}, settings.ProfileKey, convtags.BookKey)
		after := Pair(t, st)
		if !captured || after[0].Rev != before[0].Rev+1 || after[1].Rev != before[1].Rev+1 || ReadRow(t, st, DigestRow) != (Row{JSON: "120", Rev: digest.Rev + 1}) {
			t.Fatal("move must advance the group pair once without rewriting the independent digest")
		}
		WantTrip(t, st, "server")
	}
}

const (
	createdTrip = `[{"tag":"planning","color":"blue"},{"tag":"trip","color":"green"}]`
	pinkTrip    = `[{"tag":"trip","color":"pink"}]`
)

type HeldRead struct {
	Name            string
	Rounds, Minutes int
	Groups          string
	Recovered       bool
}

func HeldReads() []HeldRead {
	return []HeldRead{
		{"one move during outage", 1, 120, createdTrip, false},
		{"three edits during outage", 3, 0, pinkTrip, false},
		{"three edits then recovery", 3, 0, pinkTrip, true},
	}
}

// Pause after each snapshot is read but before the reader can install it. The same Service
// commits an edit with the digest unavailable; only the reader may eventually refresh it.
func (run HeldRead) Arm(t *testing.T, st *CompositeStore, s http.Handler) *Trace {
	t.Helper()
	steps := []struct {
		path, body string
		minutes    int
	}{
		{Move, Trip, 120},
		{Groups, `{"expected_conversation_groups":` + createdTrip + `,"conversation_groups":` + Planning + `}`, 30},
		{Groups, `{"expected_conversation_groups":` + Planning + `,"conversation_groups":` + pinkTrip + `}`, 0},
	}
	round := 0
	t.Cleanup(func() {
		st.FailKey(DigestRow, nil)
		if round != run.Rounds {
			t.Errorf("reader raced %d group commits, want %d", round, run.Rounds)
		}
	})
	return &Trace{AfterDigestRead: func() {
		if round == run.Rounds {
			return
		}
		step := steps[round]
		round++
		Put(t, st, DigestRow, step.minutes)
		st.FailKey(DigestRow, errors.New("temporary digest read failure"))
		new(Trace).Edit(t, s, http.MethodPut, step.path, step.body, http.StatusOK, true)
		if run.Recovered || round < run.Rounds {
			st.FailKey(DigestRow, nil)
		}
	}}
}
