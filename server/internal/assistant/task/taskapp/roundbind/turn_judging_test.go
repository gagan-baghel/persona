package roundbind

import "testing"

// TestJudgingWaitsForTheLastTurnEnd: Wait returns at once with no turn end handled, and otherwise once the last of
// them, of any task, is done; Stopped says whether Stop was called.
func TestJudgingWaitsForTheLastTurnEnd(t *testing.T) {
	var j Judging
	j.Wait()
	j.Add("a", 1)
	j.Add("b", 1)
	waited := make(chan struct{})
	go func() { j.Wait(); close(waited) }()
	j.Add("a", -1)
	if j.Has("a") || !j.Has("b") {
		t.Fatalf("handled: a=%v b=%v, want b alone", j.Has("a"), j.Has("b"))
	}
	select {
	case <-waited:
		t.Fatal("Wait returned while a turn end of b was still handled")
	default:
	}
	j.Add("b", -1)
	<-waited
	j.Wait()
	if j.Stopped() {
		t.Fatal("stopped before Stop")
	}
	if j.Stop(); !j.Stopped() {
		t.Fatal("not stopped after Stop")
	}
}
