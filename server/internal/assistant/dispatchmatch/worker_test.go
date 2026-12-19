package dispatchmatch

import (
	"slices"
	"testing"
)

func TestUniqueWorkerCoverage(t *testing.T) {
	a := NewWorker("parent", "one", "/reports", "").WithBrief("Review report", "Check totals", "", []string{"correct"})
	b := a
	b.title += " for the current quarter"
	live := map[string]Worker{"a": a, "b": b}
	if ids := UniqueCoverage([]Worker{b, a}, live); !slices.Equal(ids, []string{"b", "a"}) {
		t.Fatalf("full titles: %v", ids)
	}
	if UniqueCoverage([]Worker{a, a}, live) != nil {
		t.Fatal("same to-do consumed twice")
	}
	for _, change := range []func(*Worker){
		func(w *Worker) { w.parent = "other" }, func(w *Worker) { w.machine = "two" }, func(w *Worker) { w.directory = "/other" },
		func(w *Worker) { w.prompt = "Check spelling" }, func(w *Worker) { w.readonly = true }, func(w *Worker) { w.doneWhen = nil },
		func(w *Worker) { w.permission = "plan" }, func(w *Worker) { w.model = "other" }, func(w *Worker) { w.project = "other" },
	} {
		c := a
		change(&c)
		if UniqueCoverage([]Worker{b, c}, live) != nil {
			t.Fatal("partial or unrelated coverage")
		}
	}
	live["duplicate"] = a
	if UniqueCoverage([]Worker{a}, live) != nil {
		t.Fatal("ambiguous coverage")
	}
}
