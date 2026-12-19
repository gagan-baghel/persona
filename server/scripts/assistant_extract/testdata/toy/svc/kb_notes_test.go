package svc

import "testing"

// A test of the set's own code: it moves with the set, and what it names is renamed with it.
func TestKBDays(t *testing.T) {
	if got := kbDays([]string{"a", "b"}); got != "a,b" {
		t.Fatalf("days: %q", got)
	}
	if got := clip("abcdef", 3); got != "abc" {
		t.Fatalf("clip: %q", got)
	}
}
