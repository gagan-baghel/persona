package assistant

import (
	"strconv"
	"testing"
	"time"
)

func TestClosedTurnLogKeepsRecentEntriesWithinBound(t *testing.T) {
	var tasks tasksState
	done := time.Now()
	todo := Todo{ID: "todo_recent", DoneAt: &done}
	first := func(session string) bool {
		return tasks.firstClosedTurnLog(&todo, "box", session, ignoredClosedStart)
	}
	for i := range maxClosedTurnLogs {
		if !first(strconv.Itoa(i)) {
			t.Fatalf("new session %d was suppressed", i)
		}
	}
	if first("0") {
		t.Fatal("logged a repeated start")
	}
	if !first("new") || first("0") || !first("1") {
		t.Fatal("adding a new entry should evict the least recently seen diagnostic")
	}
	if n := len(tasks.closedTurnLogs); n != maxClosedTurnLogs {
		t.Fatalf("retained %d diagnostics, want %d", n, maxClosedTurnLogs)
	}
	todo.ID = "todo_other"
	if !first("0") {
		t.Fatal("suppressed a different task closed at the same instant")
	}
}
