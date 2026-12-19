package sessionhost_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/sessionhost"
)

func TestKindsPhasesAndImplementations(t *testing.T) {
	for _, k := range []sessionhost.Kind{sessionhost.KindStdio, sessionhost.KindPTY} {
		if !k.Valid() {
			t.Errorf("%q is not valid", k)
		}
	}
	if sessionhost.Kind("socket").Valid() || sessionhost.Kind("").Valid() {
		t.Error("an unknown kind is valid")
	}
	for _, p := range []sessionhost.Phase{sessionhost.PhaseStarting, sessionhost.PhaseRunning, sessionhost.PhaseFinished} {
		if !p.Valid() {
			t.Errorf("%q is not valid", p)
		}
	}
	if sessionhost.Phase("paused").Valid() {
		t.Error("an unknown phase is valid")
	}
	if got := sessionhost.ImplNodeRunner.Kind(); got != sessionhost.KindStdio {
		t.Errorf("noderunner is %q, want stdio", got)
	}
	if got := sessionhost.ImplHerdr.Kind(); got != sessionhost.KindPTY {
		t.Errorf("herdr is %q, want pty", got)
	}
	if got := sessionhost.HostImpl("future").Kind(); got != "" {
		t.Errorf("an unknown implementation is %q, want none", got)
	}
}

func TestHostedNamesItsRefAndCursor(t *testing.T) {
	h := sessionhost.Hosted{Conv: "c1", HostImpl: sessionhost.ImplHerdr, OutSeq: 7, InSeq: 3}
	if got := h.Ref(); got != (sessionhost.Ref{Conv: "c1", Impl: sessionhost.ImplHerdr}) {
		t.Errorf("Ref = %+v", got)
	}
	if got := h.Cursor(); got != (sessionhost.Cursor{OutSeq: 7, InSeq: 3}) {
		t.Errorf("Cursor = %+v", got)
	}
	if !(sessionhost.Report{Outcome: sessionhost.OutcomeCommitted}).Committed() {
		t.Error("a committed report is not committed")
	}
	if (sessionhost.Report{Outcome: sessionhost.OutcomeRolledBack}).Committed() {
		t.Error("a rolled back report is committed")
	}
}

func sample() sessionhost.Snapshot {
	return sessionhost.Snapshot{
		SchemaVersion: sessionhost.SchemaHandoverV2,
		Update:        "update-1",
		Generation:    4,
		FromInstance:  "node-a",
		CreatedAt:     time.Date(2026, 12, 4, 8, 0, 0, 123456789, time.UTC),
		Entries: []sessionhost.Hosted{
			{Conv: "b", Runtime: "codex", HostImpl: sessionhost.ImplNodeRunner, HostPID: 10, HostStart: "s10",
				ChildPID: 11, ChildStart: "s11", OutSeq: 5, InSeq: 2, Phase: sessionhost.PhaseRunning},
			{Conv: "a", Runtime: "claude", HostImpl: sessionhost.ImplNodeRunner, HostPID: 20, HostStart: "s20",
				ChildPID: 21, ChildStart: "s21", OutSeq: 9, InSeq: 4, Phase: sessionhost.PhaseRunning,
				AdapterBlob: []byte(`{"model":"m"}`)},
			{Conv: "t", Runtime: "terminal:claude", HostImpl: sessionhost.ImplHerdr, Phase: sessionhost.PhaseStarting},
		},
		Companions: []sessionhost.Hosted{
			{Conv: "agy-1", Runtime: "agy", HostImpl: sessionhost.ImplNodeRunner, HostPID: 30, ChildPID: 31,
				Phase: sessionhost.PhaseRunning, Companion: true},
		},
	}
}

func TestDigestIsCanonical(t *testing.T) {
	base := sample()
	want := base.ComputeDigest()
	if !strings.HasPrefix(want, sessionhost.DigestPrefix) || len(want) != len(sessionhost.DigestPrefix)+64 {
		t.Fatalf("digest %q is not sha256:<64 hex>", want)
	}

	reordered := sample()
	reordered.Entries[0], reordered.Entries[2] = reordered.Entries[2], reordered.Entries[0]
	if got := reordered.ComputeDigest(); got != want {
		t.Errorf("entry order changed the digest: %s, want %s", got, want)
	}

	elsewhere := sample()
	elsewhere.CreatedAt = elsewhere.CreatedAt.In(time.FixedZone("UTC-8", -8*3600))
	if got := elsewhere.ComputeDigest(); got != want {
		t.Errorf("the same instant in another zone changed the digest: %s", got)
	}

	emptyBlob := sample()
	emptyBlob.Entries[0].AdapterBlob = []byte{}
	if got := emptyBlob.ComputeDigest(); got != want {
		t.Errorf("an empty blob digests differently from none: %s", got)
	}

	sealed := sample()
	sealed.Digest = "sha256:anything"
	if got := sealed.ComputeDigest(); got != want {
		t.Errorf("the carried digest changed the digest: %s", got)
	}

	for name, change := range map[string]func(*sessionhost.Snapshot){
		"generation": func(s *sessionhost.Snapshot) { s.Generation++ },
		"update":     func(s *sessionhost.Snapshot) { s.Update = "update-2" },
		"out seq":    func(s *sessionhost.Snapshot) { s.Entries[1].OutSeq++ },
		"in seq":     func(s *sessionhost.Snapshot) { s.Entries[1].InSeq++ },
		"child":      func(s *sessionhost.Snapshot) { s.Entries[1].ChildStart = "other" },
		"phase":      func(s *sessionhost.Snapshot) { s.Entries[1].Phase = sessionhost.PhaseFinished },
		"blob":       func(s *sessionhost.Snapshot) { s.Entries[1].AdapterBlob = []byte(`{}`) },
		"companion":  func(s *sessionhost.Snapshot) { s.Companions = nil },
		"moved": func(s *sessionhost.Snapshot) {
			s.Companions = append(s.Companions, s.Entries[2])
			s.Entries = s.Entries[:2]
		},
		"created": func(s *sessionhost.Snapshot) { s.CreatedAt = s.CreatedAt.Add(time.Nanosecond) },
	} {
		s := sample()
		change(&s)
		if s.ComputeDigest() == want {
			t.Errorf("changing the %s left the digest as it was", name)
		}
	}
}
