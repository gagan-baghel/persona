package archiveread

import (
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestCloseBusy(t *testing.T) {
	busy := func(mut func(*proto.Session)) proto.Session {
		s := proto.Session{Status: proto.StatusIdle, State: proto.StateIdle}
		mut(&s)
		return s
	}
	cases := []struct {
		name string
		s    proto.Session
		want bool
	}{
		{"idle offline", proto.Session{Status: proto.StatusOffline, State: proto.StateOffline}, false},
		{"starting", busy(func(s *proto.Session) { s.Starting = true }), true},
		{"working status", busy(func(s *proto.Session) { s.Status = proto.StatusWorking }), true},
		{"working state", busy(func(s *proto.Session) { s.State = proto.StateWorking }), true},
		{"pending card", busy(func(s *proto.Session) { s.PendingInteractions = 1 }), true},
		{"background working", busy(func(s *proto.Session) { s.BackgroundWorking = true }), true},
		{"blocked", busy(func(s *proto.Session) { s.Status = proto.StatusBlocked }), true},
		{"needs you", busy(func(s *proto.Session) { s.State = proto.StateNeedsYou }), true},
		{"loop", busy(func(s *proto.Session) { s.Loop = &proto.LoopInfo{} }), true},
		{"queued input", busy(func(s *proto.Session) { s.Queued = []string{"next"} }), true},
		{"serving port", busy(func(s *proto.Session) { s.Ports = []proto.Port{{}} }), true},
		// A finished turn that ends in a question is idle, not busy (#5096).
		{"awaits reply only", proto.Session{Status: proto.StatusIdle, State: proto.StateIdle, AwaitsReply: true}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CloseBusy(tc.s); got != tc.want {
				t.Fatalf("CloseBusy = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsUnknownNodeMethod(t *testing.T) {
	if IsUnknownNodeMethod(nil, "session.close") {
		t.Fatal("nil error is not unknown-method")
	}
	if !IsUnknownNodeMethod(&rpc.Error{Code: "unknown_method", Message: "no such method"}, "session.close") {
		t.Fatal("rpc unknown_method code not recognized")
	}
	if !IsUnknownNodeMethod(&rpc.Error{Code: "method_not_found", Message: "x"}, "") {
		t.Fatal("method_not_found with empty method should match")
	}
	if !IsUnknownNodeMethod(errors.New("rpc: unknown method session.retire"), "session.retire") {
		t.Fatal("plain unknown-method message not recognized")
	}
	if IsUnknownNodeMethod(errors.New("something else failed"), "session.close") {
		t.Fatal("unrelated error matched")
	}
	// With a method filter, another method's unknown-method error does not match.
	if IsUnknownNodeMethod(errors.New("unknown method session.other"), "session.close") {
		t.Fatal("method filter did not exclude another method")
	}
}

func TestRetireRefusalKey(t *testing.T) {
	cases := map[string]string{
		"the agent is still running": "hub-agent_archives.close_busy",
		"still starting up":          "hub-agent_archives.close_busy",
		"another tool owns this":     "hub-agent_archives.close_engine",
		"the engine rejected it":     "hub-agent_archives.close_engine",
		"Orca refused the close":     "hub-agent_archives.close_engine",
		"transcript missing":         "hub-agent_archives.close_not_resumable",
		"launcher gone":              "hub-agent_archives.close_not_resumable",
		"cannot resume this session": "hub-agent_archives.close_not_resumable",
		"a node restart happened":    "hub-agent_archives.close_refused",
	}
	for why, want := range cases {
		if got := RetireRefusalKey(why); got != want {
			t.Errorf("RetireRefusalKey(%q) = %q, want %q", why, got, want)
		}
	}
}

func TestConfirmationArchiveSafe(t *testing.T) {
	// A blocked confirmation row whose only busy signal is the card itself is safe to force-cancel.
	safe := proto.Session{
		Status: proto.StatusBlocked, State: proto.StateNeedsYou, PendingInteractions: 1,
	}
	if !ConfirmationArchiveSafe(safe) {
		t.Fatal("blocked confirmation row should be archive-safe after the card is cancelled")
	}
	// The input copy must not mutate the caller.
	if safe.Status != proto.StatusBlocked || safe.PendingInteractions != 1 {
		t.Fatalf("ConfirmationArchiveSafe mutated its input: %+v", safe)
	}
	// Assistant rows are never force-cancelled through this rule.
	if ConfirmationArchiveSafe(proto.Session{Assistant: true, Status: proto.StatusBlocked}) {
		t.Fatal("assistant row must not be confirmation-safe")
	}
	// A non-blocked row is out of scope.
	if ConfirmationArchiveSafe(proto.Session{Status: proto.StatusWorking, State: proto.StateWorking}) {
		t.Fatal("working row must not be confirmation-safe")
	}
	// A blocked row with queued work remains busy even after resetting the card counters.
	if ConfirmationArchiveSafe(proto.Session{Status: proto.StatusBlocked, Queued: []string{"x"}}) {
		t.Fatal("queued input keeps a blocked row unsafe")
	}
}
