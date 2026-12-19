package dispatchguard

import (
	"strings"
	"testing"
)

func TestDuplicateSignalKeyStableForQueueEpisode(t *testing.T) {
	at := "2026-12-10T12:00:00Z"
	first := DuplicateSignalKey("plan_1", 2, at)
	second := DuplicateSignalKey("plan_1", 2, at)
	if first != second || !strings.HasPrefix(first, "duplicate-start:plan_1/2@") {
		t.Fatalf("key = %q, second = %q", first, second)
	}
	if other := DuplicateSignalKey("plan_1", 2, "2026-12-10T12:01:00Z"); other == first {
		t.Fatal("a new queue episode must have a new key")
	}
}

func TestDuplicateStartDetailNamesExistingAgent(t *testing.T) {
	detail := DuplicateStartDetail("todo_123", "box", "s1")
	for _, want := range []string{"someone is already working", "todo_123", "box/s1", "not sent", "left running"} {
		if !strings.Contains(detail, want) {
			t.Fatalf("detail %q lacks %q", detail, want)
		}
	}
	unknown := DuplicateStartDetail("todo_123", "", "")
	if !strings.Contains(unknown, "could not be confirmed") {
		t.Fatalf("unknown live state must be explicit: %q", unknown)
	}
}
