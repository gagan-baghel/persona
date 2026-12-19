package noderecovery

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestCutOff(t *testing.T) {
	interrupted := func(cause proto.StopCause, caps bool) proto.Session {
		s := proto.Session{Status: proto.StatusInterrupted}
		if caps {
			s.Capabilities = &proto.SessionCapabilities{StopCause: cause}
		}
		return s
	}
	for _, c := range []struct {
		name             string
		rebooted, listed bool
		session          proto.Session
		want             bool
	}{
		{"no reboot", false, true, interrupted(proto.StopRestart, true), false},
		{"no reboot, not listed", false, false, proto.Session{}, false},
		{"not listed again yet", true, false, proto.Session{}, true},
		{"stopped by the restart", true, true, interrupted(proto.StopRestart, true), true},
		{"stop cause unknown", true, true, interrupted(proto.StopUnknown, false), true},
		{"stopped by the user", true, true, interrupted(proto.StopUser, true), false},
		{"idle, not interrupted", true, true, proto.Session{Status: proto.StatusIdle}, false},
	} {
		if got := CutOff(c.rebooted, c.listed, c.session); got != c.want {
			t.Errorf("%s: CutOff = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestReportQueued(t *testing.T) {
	r := NewReport(false)
	r.Queued("running unit tests")
	r.Queued("rebasing branch")
	want := []string{
		"running unit tests (wake queued behind the current turn; delivery not confirmed — do not send it again)",
		"rebasing branch (wake queued behind the current turn; delivery not confirmed — do not send it again)",
	}
	got := r.QueuedNotes()
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("QueuedNotes = %q, want %q", got, want)
	}
	if d, cut := r.Detail("base"); cut || d != "base" {
		t.Fatalf("a queued wake alone adds nothing to the detail: %q, %v", d, cut)
	}
}

func TestReportDetail(t *testing.T) {
	const resumable = "base; these Agents were interrupted by the reboot, not closed by the user or for being idle; " +
		"they can be resumed with agent_send resume: true"
	type note struct{ cutOff, listed bool }
	for _, c := range []struct {
		name     string
		rebooted bool
		notes    []note
		want     string
		cut      bool
	}{
		{"every Agent cut off and listed", true, []note{{true, true}, {true, true}}, resumable, true},
		{"one not listed again yet", true, []note{{true, true}, {true, false}}, resumable + " (a missing one only once its computer lists it again)", true},
		{"one stopped otherwise", true, []note{{true, true}, {false, true}}, "base", false},
		{"a failed wake", true, []note{{false, true}}, "base", false},
		{"no reboot", false, []note{{false, true}}, "base", false},
	} {
		r := NewReport(c.rebooted)
		for _, n := range c.notes {
			r.Unresumable(n.cutOff, n.listed)
		}
		if got, cut := r.Detail("base"); got != c.want || cut != c.cut {
			t.Errorf("%s: Detail = %q, %v; want %q, %v", c.name, got, cut, c.want, c.cut)
		}
	}
}
