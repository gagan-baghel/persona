package nodekit

import "testing"

func TestRestartWhyWords(t *testing.T) {
	var w RestartWhy
	if got := w.String(); got != "none running" {
		t.Fatalf("no reason: %q", got)
	}
	w.When(false, "dead")
	w.When(true, "categories")
	w.Add("tools")
	w.Add("categories")
	if got := w.String(); got != "categories,tools" {
		t.Fatalf("reasons: %q", got)
	}
}
