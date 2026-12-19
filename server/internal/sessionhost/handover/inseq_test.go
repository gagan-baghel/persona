package handover_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/sessionhost"
	"github.com/nwverse/persona/server/internal/sessionhost/handover"
)

// child is the inputs a child process received, by sequence.
type child struct{ got []uint64 }

func (c *child) write(in sessionhost.Input) error {
	c.got = append(c.got, in.Seq)
	return nil
}

func in(seq uint64) sessionhost.Input { return sessionhost.Input{Seq: seq, Data: []byte("x")} }

func TestDeliverWritesEachSequenceOnce(t *testing.T) {
	tr := handover.NewInSeqTracker()
	var c child
	for _, step := range []struct {
		seq   uint64
		wrote bool
		err   error
	}{
		{1, true, nil}, {1, false, nil}, {2, true, nil}, {4, false, handover.ErrInSeq}, {0, false, handover.ErrInSeq},
		{3, true, nil}, {2, false, nil},
	} {
		wrote, err := tr.Deliver("c", in(step.seq), c.write)
		if wrote != step.wrote || !errors.Is(err, step.err) {
			t.Errorf("Deliver(%d) = %v, %v; want %v, %v", step.seq, wrote, err, step.wrote, step.err)
		}
	}
	if !slices.Equal(c.got, []uint64{1, 2, 3}) || tr.Written("c") != 3 {
		t.Errorf("the child got %v, watermark %d; want 1 2 3", c.got, tr.Written("c"))
	}
	if tr.Written("other") != 0 {
		t.Error("another session has a watermark")
	}
}

func TestAFailedWriteCanBeRetried(t *testing.T) {
	tr := handover.NewInSeqTracker()
	broken := errors.New("pipe closed")
	if wrote, err := tr.Deliver("c", in(1), func(sessionhost.Input) error { return broken }); wrote || !errors.Is(err, broken) {
		t.Fatalf("Deliver through a broken pipe = %v, %v", wrote, err)
	}
	if tr.Written("c") != 0 {
		t.Fatalf("a failed write moved the watermark to %d", tr.Written("c"))
	}
	var c child
	if wrote, err := tr.Deliver("c", in(1), c.write); !wrote || err != nil {
		t.Fatalf("retry = %v, %v", wrote, err)
	}
}

func TestReplaySkipsWhatTheChildHadAndKeepsOrder(t *testing.T) {
	tr := handover.NewInSeqTracker()
	tr.Restore("c", 2)
	tr.Restore("c", 1) // a lower report never lowers the watermark
	var c child
	wrote, err := tr.Replay("c", []sessionhost.Input{in(5), in(2), in(3), in(1), in(4), in(3)}, c.write)
	if err != nil || wrote != 3 || !slices.Equal(c.got, []uint64{3, 4, 5}) {
		t.Errorf("Replay wrote %d %v (%v), want 3 4 5", wrote, c.got, err)
	}
	again, err := tr.Replay("c", []sessionhost.Input{in(3), in(4), in(5)}, c.write)
	if err != nil || again != 0 || len(c.got) != 3 {
		t.Errorf("a second replay wrote %d, want nothing", again)
	}

	fails := 0
	stopped, err := tr.Replay("c", []sessionhost.Input{in(6), in(7), in(8)}, func(in sessionhost.Input) error {
		if in.Seq == 7 {
			fails++
			return errors.New("child busy")
		}
		return c.write(in)
	})
	if err == nil || stopped != 1 || fails != 1 || tr.Written("c") != 6 {
		t.Errorf("Replay past a failure wrote %d, watermark %d (%v); want it to stop after 6", stopped, tr.Written("c"), err)
	}
}

func TestAssignNumbersAboveEverythingSeen(t *testing.T) {
	tr := handover.NewInSeqTracker()
	if got := tr.Assign("c"); got != 1 {
		t.Errorf("first Assign = %d, want 1", got)
	}
	tr.Restore("c", 5)
	if got := tr.Assign("c"); got != 6 {
		t.Errorf("Assign after a restore to 5 = %d, want 6", got)
	}
	if got := tr.Assign("c"); got != 7 {
		t.Errorf("next Assign = %d, want 7", got)
	}
	tr.Forget("c")
	if got := tr.Assign("c"); got != 1 || tr.Written("c") != 0 {
		t.Errorf("Assign after Forget = %d, want 1", got)
	}
}
