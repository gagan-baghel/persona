package nodekit

import (
	"strconv"
	"sync"
	"testing"
)

// Folded-call grants (#23568): the in-memory session × original-tool grant table must be
// concurrency-safe, scope grants to (session, inner name), and clean up per
// session. It is memory-only by construction (no file or rule writes).

func TestFoldGrantTableScopingAndCleanup(t *testing.T) {
	var g FoldGrantTable
	const s1, s2 = "session-1", "session-2"

	if g.Allow(s1, "mail_send") {
		t.Fatal("empty table must not allow")
	}
	g.Grant(s1, "mail_send")
	g.Grant(s1, "todo_list")
	g.Grant(s2, "mail_send") // same inner name, different session

	if !g.Allow(s1, "mail_send") || !g.Allow(s1, "todo_list") {
		t.Fatal("s1 grants missing")
	}
	if !g.Allow(s2, "mail_send") {
		t.Fatal("s2 grant missing")
	}
	if g.Allow(s1, "kb_search") {
		t.Fatal("ungranted inner name must not be allowed")
	}
	if g.Len() != 2 {
		t.Fatalf("sessions = %d, want 2", g.Len())
	}
	if names := g.Names(s1); len(names) != 2 {
		t.Fatalf("s1 names = %v, want 2", names)
	}

	// Clearing one session leaves the other intact.
	g.ClearSession(s1)
	if g.Allow(s1, "mail_send") || g.Allow(s1, "todo_list") {
		t.Fatal("ClearSession must drop every grant of the session")
	}
	if !g.Allow(s2, "mail_send") {
		t.Fatal("ClearSession of s1 must not touch s2")
	}
	if g.Len() != 1 {
		t.Fatalf("sessions after clear = %d, want 1", g.Len())
	}

	// Clearing an unknown session and the whole table are safe.
	g.ClearSession("does-not-exist")
	g.Clear()
	if g.Len() != 0 || g.Allow(s2, "mail_send") {
		t.Fatal("Clear must empty the table")
	}

	// Nil receiver and empty keys never panic.
	var nilTable *FoldGrantTable
	nilTable.Grant(s1, "mail_send")
	if nilTable.Allow(s1, "mail_send") || nilTable.Len() != 0 || len(nilTable.Names(s1)) != 0 {
		t.Fatal("nil table must be a safe no-op")
	}
	g.Grant("", "mail_send")
	g.Grant(s1, "")
	if g.Len() != 0 {
		t.Fatal("empty keys must not create records")
	}
}

func TestFoldGrantTableConcurrent(t *testing.T) {
	var g FoldGrantTable
	const sessions, goroutines, grants = 16, 8, 64
	var wg sync.WaitGroup
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := 0; j < grants; j++ {
				session := "s-" + strconv.Itoa(j%sessions)
				inner := "tool_" + strconv.Itoa(j)
				g.Grant(session, inner)
				_ = g.Allow(session, inner)
				if j%17 == 0 {
					g.ClearSession(session)
				}
			}
		}(i)
	}
	wg.Wait()
	// The table must remain usable and internally consistent after the race.
	g.Grant("final", "mail_send")
	if !g.Allow("final", "mail_send") {
		t.Fatal("grant after concurrent use failed")
	}
}

func TestFoldGrantTableBounds(t *testing.T) {
	var g FoldGrantTable
	// Per-session name cap fails closed: beyond foldGrantMaxNames new names are
	// not stored (existing grants still work).
	session := "bounded"
	for i := 0; i < foldGrantMaxNames+10; i++ {
		g.Grant(session, "tool_"+strconv.Itoa(i))
	}
	if got := len(g.Names(session)); got != foldGrantMaxNames {
		t.Fatalf("names per session = %d, want cap %d", got, foldGrantMaxNames)
	}
	if !g.Allow(session, "tool_0") {
		t.Fatal("first grant must survive the cap")
	}
	// Session cap evicts rather than growing without bound.
	for s := 0; s < foldGrantMaxSessions+50; s++ {
		g.Grant("session-"+strconv.Itoa(s), "tool")
	}
	if g.Len() > foldGrantMaxSessions {
		t.Fatalf("sessions = %d, must be bounded by %d", g.Len(), foldGrantMaxSessions)
	}
}
