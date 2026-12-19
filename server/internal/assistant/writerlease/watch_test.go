package writerlease

import "testing"

// One reclaim check at a time, the loss handler at most once, and a handler that can be taken away.
func TestWatch(t *testing.T) {
	var w Watch
	if w.OnLost() != nil {
		t.Fatal("the zero Watch has a handler")
	}
	if !w.BeginReclaim() || w.BeginReclaim() {
		t.Fatal("a second reclaim check started while one ran")
	}
	w.EndReclaim()
	if !w.BeginReclaim() {
		t.Fatal("no reclaim check after the last one ended")
	}
	calls := 0
	w.SetOnLost(func() { calls++ })
	for range 3 {
		w.LostOnce(w.OnLost())
	}
	if calls != 1 {
		t.Fatalf("the loss handler ran %d times, want once", calls)
	}
	w.SetOnLost(nil)
	if w.OnLost() != nil {
		t.Fatal("SetOnLost(nil) kept the handler")
	}
}
