package fleetstate_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/fleetstate"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestMarkStates(t *testing.T) {
	var book fleetstate.Book
	t0 := time.Now()
	list := []proto.Session{{SessionID: "a", State: proto.StateWorking}}
	book.Fill("mac", list, t0, fleetstate.FillPublishComplete(), nil)
	if !list[0].StateSince.Equal(t0) {
		t.Fatalf("first sight: %v", list[0].StateSince)
	}
	list = []proto.Session{{SessionID: "a", State: proto.StateWorking}}
	book.Fill("mac", list, t0.Add(time.Minute), fleetstate.FillPublishComplete(), nil)
	if !list[0].StateSince.Equal(t0) {
		t.Fatalf("same state moved: %v", list[0].StateSince)
	}
	list = []proto.Session{{SessionID: "a", State: proto.StateNeedsYou}}
	book.Fill("mac", list, t0.Add(2*time.Minute), fleetstate.FillPublishComplete(), nil)
	if !list[0].StateSince.Equal(t0.Add(2 * time.Minute)) {
		t.Fatalf("state change kept old time: %v", list[0].StateSince)
	}
}

// A complete publish forgets ended sessions without touching another machine or
// a hook that arrived before the session's first list.
func TestMarkStatesForgetsEndedSessions(t *testing.T) {
	var book fleetstate.Book
	hooked := map[[2]string]bool{}
	forget := func(key [2]string) { delete(hooked, key) }
	t0 := time.Now()
	book.Fill("other", []proto.Session{{SessionID: "o", State: proto.StateWorking}}, t0, fleetstate.FillPublishComplete(), forget)
	list := []proto.Session{{SessionID: "keep", State: proto.StateWorking}}
	book.Fill("mac", list, t0, fleetstate.FillPublishComplete(), forget)
	for i := range 500 {
		id := fmt.Sprintf("s%d", i)
		book.Fill("mac", append(list, proto.Session{SessionID: id, State: proto.StateWorking}), t0.Add(time.Second), fleetstate.FillPublishComplete(), forget)
		hooked[[2]string{"mac", id}] = true
	}
	hooked[[2]string{"other", "o"}] = true
	hooked[[2]string{"mac", "early"}] = true
	book.Fill("mac", list, t0.Add(time.Minute), fleetstate.FillPublishComplete(), forget)
	if !list[0].StateSince.Equal(t0) {
		t.Fatalf("a listed session's mark moved: %v", list[0].StateSince)
	}
	if n := book.Len(); n != 2 {
		t.Fatalf("book keeps %d marks, want 2 (mac/keep, other/o)", n)
	}
	if _, ok := book.Get("other", "o"); !ok {
		t.Fatal("another machine's mark was dropped")
	}
	for key := range hooked {
		if key[0] == "mac" && strings.HasPrefix(key[1], "s") {
			t.Fatalf("hooked keeps ended session %v", key)
		}
	}
	if !hooked[[2]string{"other", "o"}] || !hooked[[2]string{"mac", "early"}] {
		t.Fatalf("hooked dropped a live flag: %v", hooked)
	}
	for _, machine := range []string{"mac", "other"} {
		deleted := 0
		book.Fill(machine, nil, t0.Add(2*time.Minute), fleetstate.FillPublishComplete(), func([2]string) { deleted++ })
		if deleted != 1 {
			t.Fatalf("empty publish for %s removed %d marks, want one", machine, deleted)
		}
	}
}

func TestPartialStateMarksKeepOtherSessions(t *testing.T) {
	var book fleetstate.Book
	start := time.Now()
	book.Fill("mac", []proto.Session{{SessionID: "coding", State: proto.StateWorking}}, start, fleetstate.FillPublishComplete(), nil)
	key := [2]string{"mac", "coding"}
	hooked := map[[2]string]bool{key: true}
	forget := func(key [2]string) { delete(hooked, key) }
	rows := []proto.Session{{SessionID: "main", State: proto.StateWorking}}
	book.Fill("mac", rows, start.Add(time.Minute), fleetstate.FillReadOnly(), forget)
	if mark, ok := book.Get(key[0], key[1]); !ok || !mark.At().Equal(start) || !hooked[key] || !rows[0].StateSince.Equal(start.Add(time.Minute)) {
		t.Fatal("partial decoration lost state continuity")
	}
	if _, ok := book.Get("mac", "main"); ok {
		t.Fatal("partial decoration created a mark")
	}
	book.Fill("mac", rows, start.Add(2*time.Minute), fleetstate.FillPublishComplete(), forget)
	if !rows[0].StateSince.Equal(start.Add(2 * time.Minute)) {
		t.Fatalf("first publish reused the read's time: %v", rows[0].StateSince)
	}
	if _, ok := book.Get(key[0], key[1]); ok || hooked[key] {
		t.Fatal("a complete publish must still forget removed sessions")
	}
}

func TestIncompletePublishUpdatesListedWithoutPruning(t *testing.T) {
	var book fleetstate.Book
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	hooked := map[[2]string]bool{{"mac", "unlisted"}: true}
	forget := func(key [2]string) { delete(hooked, key) }

	base := []proto.Session{
		{SessionID: "keep", State: proto.StateIdle},
		{SessionID: "move", State: proto.StateIdle},
		{SessionID: "unlisted", State: proto.StateOffline},
	}
	book.Fill("mac", base, t0, fleetstate.FillPublishComplete(), forget)

	partial := []proto.Session{
		{SessionID: "keep", State: proto.StateIdle},
		{SessionID: "move", State: proto.StateWorking},
		{SessionID: "added", State: proto.StateIdle},
	}
	t1 := t0.Add(time.Minute)
	counts := book.Fill("mac", partial, t1, fleetstate.FillPublish(), forget)
	if !partial[0].StateSince.Equal(t0) || !partial[1].StateSince.Equal(t1) || !partial[2].StateSince.Equal(t1) {
		t.Fatalf("incomplete publish StateSince: %+v", partial)
	}
	if mark, ok := book.Get("mac", "unlisted"); !ok || mark.State() != proto.StateOffline || !mark.At().Equal(t0) {
		t.Fatalf("incomplete publish dropped or moved unlisted mark: %+v ok=%v", mark, ok)
	}
	if !hooked[[2]string{"mac", "unlisted"}] {
		t.Fatal("incomplete publish cleared unlisted hook flag")
	}
	var logs []string
	counts.Log("mac", len(partial), func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) })
	if want := "fleet state marks: machine=mac rows=3 moved=1 created=1 deleted=0"; len(logs) != 1 || logs[0] != want {
		t.Fatalf("incomplete publish counts = %q, want %q", logs, want)
	}

	// Recovering with a complete list keeps unlisted's original StateSince and only prunes genuinely absent rows.
	recovered := []proto.Session{
		{SessionID: "keep", State: proto.StateIdle},
		{SessionID: "move", State: proto.StateWorking},
		{SessionID: "unlisted", State: proto.StateOffline},
	}
	t2 := t0.Add(2 * time.Minute)
	book.Fill("mac", recovered, t2, fleetstate.FillPublishComplete(), forget)
	if !recovered[2].StateSince.Equal(t0) {
		t.Fatalf("recovered unlisted session lost original StateSince: %v, want %v", recovered[2].StateSince, t0)
	}
	if _, ok := book.Get("mac", "added"); ok {
		t.Fatal("complete publish did not prune session removed since incomplete publish")
	}
}

func TestPublishedStateMarkLog(t *testing.T) {
	var book fleetstate.Book
	var logs []string
	logf := func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
	fill := func(machine string, rows []proto.Session, now time.Time, publishing bool) {
		counts := book.Fill(machine, rows, now, fleetstate.PublishMode(publishing, true), nil)
		if book.AllowLog(machine, now, counts) {
			counts.Log(machine, len(rows), logf)
		}
	}
	appendRows := func(rows []proto.Session, prefix, state string, count int) []proto.Session {
		for i := range count {
			rows = append(rows, proto.Session{SessionID: fmt.Sprintf("%s%d", prefix, i), State: state})
		}
		return rows
	}
	stable := appendRows(nil, "same", proto.StateIdle, 4)
	base := appendRows(slices.Clone(stable), "move", proto.StateIdle, 7)
	base = appendRows(base, "gone", proto.StateIdle, 8)
	next := appendRows(slices.Clone(stable), "move", proto.StateWorking, 7)
	next = appendRows(next, "new", proto.StateIdle, 5)
	burst := appendRows(nil, "burst", proto.StateIdle, 20)
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	fill("mac", base, at.Add(-time.Second), true)                // 19 changes are below the threshold
	fill("mac", burst, at.Add(-time.Second), false)              // a large internal read is silent
	fill("mac", next, at, true)                                  // exactly 20 changes in total
	fill("mac", base, at.Add(30*time.Second), true)              // suppressed for this machine
	fill("other", burst, at.Add(30*time.Second), true)           // rate limit is per machine
	fill("mac", next, at.Add(time.Minute-time.Nanosecond), true) // still suppressed
	fill("mac", base, at.Add(time.Minute), true)                 // exactly one minute since the last log
	fill("other", nil, at.Add(90*time.Second), true)             // a complete empty list can delete a whole batch
	want := []string{
		"fleet state marks: machine=mac rows=16 moved=7 created=5 deleted=8",
		"fleet state marks: machine=other rows=20 moved=0 created=20 deleted=0",
		"fleet state marks: machine=mac rows=19 moved=7 created=8 deleted=5",
		"fleet state marks: machine=other rows=0 moved=0 created=0 deleted=20",
	}
	if !slices.Equal(logs, want) {
		t.Fatalf("logged %q, want %q", logs, want)
	}
}
