package meetingsessionapp_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/meetingsession/meetingsessionapp"
	"github.com/nwverse/persona/server/internal/meetingsessionwire"
)

func putGuest(t *testing.T, s *meetingsessionapp.Service, ctx context.Context, id string, rec meetingsessionwire.GuestRecord) {
	t.Helper()
	if err := s.PutGuest(ctx, id, rec); err != nil {
		t.Fatalf("PutGuest(%s): %v", id, err)
	}
}

// TestDropGuestCascade verifies DropGuest removes the id, its adopted runtime mirror and every placeholder that points
// back at it (both cascade directions), and that an unrelated guest survives.
func TestDropGuestCascade(t *testing.T) {
	ctx := context.Background()
	store, clock := newFakeStore(), newFakeClock(appBase)
	s := newTestService(t, store, clock)

	putGuest(t, s, ctx, "placeholder", meetingsessionwire.GuestRecord{
		MachineID: "m", Tools: []string{"a"}, Kind: meetingsessionwire.GuestKindPlain,
	})
	if err := s.AdoptGuestRuntime(ctx, "m", "placeholder", "runtime-1"); err != nil {
		t.Fatal(err)
	}
	// A second placeholder adopted onto the same runtime through the reverse-pointer shape is unusual but the drop
	// must still clean any record whose RuntimeSession points at the dropped id.
	putGuest(t, s, ctx, "other-placeholder", meetingsessionwire.GuestRecord{
		MachineID: "m", Tools: []string{"b"}, RuntimeSession: "placeholder",
	})
	putGuest(t, s, ctx, "unrelated", meetingsessionwire.GuestRecord{MachineID: "m", Tools: []string{"c"}})

	if err := s.DropGuest(ctx, "placeholder"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"placeholder", "runtime-1", "other-placeholder"} {
		if _, ok, err := s.GuestOf(ctx, "m", id); err != nil || ok {
			t.Fatalf("DropGuest must remove %s (ok=%v err=%v)", id, ok, err)
		}
	}
	if _, ok, err := s.GuestOf(ctx, "m", "unrelated"); err != nil || !ok {
		t.Fatalf("unrelated guest must survive (ok=%v err=%v)", ok, err)
	}
	// Empty id is a no-op and never errors.
	if err := s.DropGuest(ctx, ""); err != nil {
		t.Fatalf("DropGuest(\"\") = %v", err)
	}
}

// TestDropGuestRollbackOnSaveFailure restores every removed record when persisting fails, so restrictions stay enforced.
func TestDropGuestRollbackOnSaveFailure(t *testing.T) {
	ctx := context.Background()
	store, clock := newFakeStore(), newFakeClock(appBase)
	s := newTestService(t, store, clock)

	putGuest(t, s, ctx, "placeholder", meetingsessionwire.GuestRecord{MachineID: "m", Tools: []string{"a"}})
	if err := s.AdoptGuestRuntime(ctx, "m", "placeholder", "runtime-1"); err != nil {
		t.Fatal(err)
	}
	putGuest(t, s, ctx, "keep", meetingsessionwire.GuestRecord{MachineID: "m", Tools: []string{"k"}})

	store.putErr = errors.New("database down")
	if err := s.DropGuest(ctx, "runtime-1"); err == nil {
		t.Fatal("DropGuest must fail when the save fails")
	}
	store.putErr = nil

	for _, id := range []string{"placeholder", "runtime-1"} {
		tools, ok, err := s.GuestOf(ctx, "m", id)
		if err != nil || !ok || len(tools) != 1 {
			t.Fatalf("failed drop must roll back %s (tools=%v ok=%v err=%v)", id, tools, ok, err)
		}
	}
	if got := s.EffectiveGuestSession(ctx, "m", "placeholder"); got != "runtime-1" {
		t.Fatalf("effective session after rolled-back drop = %q, want runtime-1", got)
	}
}

// TestAdoptGuestRuntimeMirrorAndIdempotency covers the happy mirror, the no-write idempotent re-adopt and the security
// refusals.
func TestAdoptGuestRuntimeMirrorAndIdempotency(t *testing.T) {
	ctx := context.Background()
	store, clock := newFakeStore(), newFakeClock(appBase)
	s := newTestService(t, store, clock)

	putGuest(t, s, ctx, "ph", meetingsessionwire.GuestRecord{MachineID: "m", Tools: []string{"a", "b"}})
	if err := s.AdoptGuestRuntime(ctx, "m", "ph", "rt"); err != nil {
		t.Fatal(err)
	}
	// Both halves are queryable with identical tools; the mirror carries no adoption pointer.
	for _, id := range []string{"ph", "rt"} {
		tools, ok, err := s.GuestOf(ctx, "m", id)
		if err != nil || !ok || fmt.Sprint(tools) != "[a b]" {
			t.Fatalf("GuestOf(%s) = %v,%v,%v", id, tools, ok, err)
		}
	}
	rec, ok, err := s.GuestRecord(ctx, "rt")
	if err != nil || !ok || rec.RuntimeSession != "" {
		t.Fatalf("runtime mirror must have empty RuntimeSession: %+v ok=%v err=%v", rec, ok, err)
	}
	if got := s.EffectiveGuestSession(ctx, "m", "ph"); got != "rt" {
		t.Fatalf("EffectiveGuestSession = %q, want rt", got)
	}

	// Idempotent re-adopt writes nothing.
	before := store.puts
	if err := s.AdoptGuestRuntime(ctx, "m", "ph", "rt"); err != nil {
		t.Fatalf("idempotent adopt: %v", err)
	}
	if store.puts != before {
		t.Fatalf("idempotent adopt wrote %d extra settings", store.puts-before)
	}

	// Same placeholder rebinding to another runtime is refused.
	if err := s.AdoptGuestRuntime(ctx, "m", "ph", "rt2"); err == nil {
		t.Fatal("rebind to a different runtime must be refused")
	}
	// A chain off an adopted runtime is refused.
	if err := s.AdoptGuestRuntime(ctx, "m", "rt", "rt3"); err == nil {
		t.Fatal("adopting an already-adopted runtime must be refused")
	}
	// A distinct placeholder cannot claim an already-registered runtime.
	putGuest(t, s, ctx, "ph2", meetingsessionwire.GuestRecord{MachineID: "m", Tools: []string{"c"}})
	if err := s.AdoptGuestRuntime(ctx, "m", "ph2", "rt"); err == nil {
		t.Fatal("claiming an existing runtime id must be refused")
	}
	// Empty ids and equal ids.
	if err := s.AdoptGuestRuntime(ctx, "m", "", "rt"); err == nil {
		t.Fatal("empty placeholder must error")
	}
	if err := s.AdoptGuestRuntime(ctx, "m", "ph", "ph"); err != nil {
		t.Fatalf("placeholder==runtime is a no-op: %v", err)
	}
	// Another machine cannot adopt the placeholder.
	if err := s.AdoptGuestRuntime(ctx, "other", "ph2", "rt9"); err == nil {
		t.Fatal("adopting another machine's placeholder must be refused")
	}
}

// TestAdoptGuestRuntimeRollbackOnSaveFailure restores the placeholder and drops the mirror when the save fails.
func TestAdoptGuestRuntimeRollbackOnSaveFailure(t *testing.T) {
	ctx := context.Background()
	store, clock := newFakeStore(), newFakeClock(appBase)
	s := newTestService(t, store, clock)
	putGuest(t, s, ctx, "ph", meetingsessionwire.GuestRecord{MachineID: "m", Tools: []string{"a"}})

	store.putErr = errors.New("disk full")
	if err := s.AdoptGuestRuntime(ctx, "m", "ph", "rt-fail"); err == nil {
		t.Fatal("adopt must fail when save fails")
	}
	store.putErr = nil

	if got := s.EffectiveGuestSession(ctx, "m", "ph"); got != "ph" {
		t.Fatalf("placeholder after failed adopt = %q, want ph", got)
	}
	if _, ok, err := s.GuestOf(ctx, "m", "rt-fail"); err != nil || ok {
		t.Fatalf("mirror must be rolled back (ok=%v err=%v)", ok, err)
	}
	tools, ok, err := s.GuestOf(ctx, "m", "ph")
	if err != nil || !ok || len(tools) != 1 {
		t.Fatalf("placeholder must remain intact: %v %v %v", tools, ok, err)
	}
}

// TestEffectiveGuestSessionMachineAndReadFailures pins the resolution fallbacks.
func TestEffectiveGuestSessionMachineAndReadFailures(t *testing.T) {
	ctx := context.Background()
	store, clock := newFakeStore(), newFakeClock(appBase)
	s := newTestService(t, store, clock)
	putGuest(t, s, ctx, "ph", meetingsessionwire.GuestRecord{MachineID: "m", RuntimeSession: "rt"})

	if got := s.EffectiveGuestSession(ctx, "m", "ph"); got != "rt" {
		t.Fatalf("same machine resolution = %q, want rt", got)
	}
	if got := s.EffectiveGuestSession(ctx, "other", "ph"); got != "ph" {
		t.Fatalf("other machine must keep placeholder, got %q", got)
	}
	if got := s.EffectiveGuestSession(ctx, "m", "missing"); got != "missing" {
		t.Fatalf("missing record must return session, got %q", got)
	}
	if got := s.EffectiveGuestSession(ctx, "m", ""); got != "" {
		t.Fatalf("empty session must return empty, got %q", got)
	}

	// A book that fails its first read answers the session unchanged (the conservative fallback).
	failStore := newFakeStore()
	failStore.failReads(meetingsessionapp.GuestsKey, errors.New("db down"))
	failS := newTestService(t, failStore, newFakeClock(appBase))
	if got := failS.EffectiveGuestSession(ctx, "m", "ph"); got != "ph" {
		t.Fatalf("unreadable book must return session, got %q", got)
	}
}

// TestGuestKindOfAndTargetOf covers exact-machine kind lookup and the same-machine target queries for every specialized
// kind.
func TestGuestKindOfAndTargetOf(t *testing.T) {
	ctx := context.Background()
	store, clock := newFakeStore(), newFakeClock(appBase)
	s := meetingsessionapp.NewService(store,
		meetingsessionapp.WithClock(clock),
		meetingsessionapp.WithSameMachine(func(a, b string) bool { return a == "m" && b == "m-alias" }),
	)
	records := map[string]meetingsessionwire.GuestRecord{
		"plain":   {MachineID: "m", Tools: []string{"t"}},
		"handoff": {MachineID: "m", Kind: meetingsessionwire.GuestKindBotHandoff, Handoff: "ho"},
		"group":   {MachineID: "m", Kind: meetingsessionwire.GuestKindBotGroup, Group: "oc/om"},
		"larkx":   {MachineID: "m", Kind: meetingsessionwire.GuestKindLarkXDM, LarkxDM: "dm-key"},
		"room":    {MachineID: "m", Kind: meetingsessionwire.GuestKindMeeting, DomainID: "rec"},
	}
	for id, rec := range records {
		putGuest(t, s, ctx, id, rec)
	}

	if kind, ok := s.GuestKindOf(ctx, "m", "plain"); !ok || kind != meetingsessionwire.GuestKindPlain {
		t.Fatalf("plain kind = %q,%v", kind, ok)
	}
	if kind, ok := s.GuestKindOf(ctx, "m", "handoff"); !ok || kind != meetingsessionwire.GuestKindBotHandoff {
		t.Fatalf("handoff kind = %q,%v", kind, ok)
	}
	// GuestKindOf is exact machine: the alias does not match.
	if _, ok := s.GuestKindOf(ctx, "m-alias", "handoff"); ok {
		t.Fatal("GuestKindOf must use exact machine equality")
	}
	if _, ok := s.GuestKindOf(ctx, "m", "missing"); ok {
		t.Fatal("missing session must be false")
	}

	cases := []struct {
		id   string
		kind meetingsessionwire.GuestKind
		want string
	}{
		{"handoff", meetingsessionwire.GuestKindBotHandoff, "ho"},
		{"group", meetingsessionwire.GuestKindBotGroup, "oc/om"},
		{"larkx", meetingsessionwire.GuestKindLarkXDM, "dm-key"},
	}
	for _, tc := range cases {
		// The alias matches through the same-machine predicate.
		got, ok, err := s.GuestTargetOf(ctx, "m-alias", tc.id, tc.kind)
		if err != nil || !ok || got != tc.want {
			t.Fatalf("GuestTargetOf(%s, alias) = %q,%v,%v want %q", tc.id, got, ok, err, tc.want)
		}
		// A wrong kind yields not found rather than the target.
		if _, ok, err := s.GuestTargetOf(ctx, "m", tc.id, meetingsessionwire.GuestKindBotGroup); err != nil || ok {
			t.Fatalf("wrong kind for %s must be not found (ok=%v err=%v)", tc.id, ok, err)
		}
	}
	// A different unrelated machine does not match the same-machine rule.
	if _, ok, _ := s.GuestTargetOf(ctx, "other", "handoff", meetingsessionwire.GuestKindBotHandoff); ok {
		t.Fatal("unrelated machine must not match GuestTargetOf")
	}

	// A first-read failure surfaces an error (a fresh book, as the cached book never re-reads).
	failStore := newFakeStore()
	failStore.failReads(meetingsessionapp.GuestsKey, errors.New("db down"))
	failS := newTestService(t, failStore, newFakeClock(appBase))
	if _, _, err := failS.GuestTargetOf(ctx, "m", "handoff", meetingsessionwire.GuestKindBotHandoff); err == nil {
		t.Fatal("GuestTargetOf must surface read errors")
	}
	if kind, ok := failS.GuestKindOf(ctx, "m", "handoff"); ok || kind != meetingsessionwire.GuestKindPlain {
		t.Fatalf("GuestKindOf on read failure = %q,%v, want plain,false", kind, ok)
	}
}

// TestGuestExistsAndRecord verifies the machine-less existence and record lookups the root adapters use.
func TestGuestExistsAndRecord(t *testing.T) {
	ctx := context.Background()
	store, clock := newFakeStore(), newFakeClock(appBase)
	s := newTestService(t, store, clock)
	putGuest(t, s, ctx, "g", meetingsessionwire.GuestRecord{
		MachineID: "m", Kind: meetingsessionwire.GuestKindLarkXDM, LarkxDM: "k", RuntimeSession: "rt",
	})
	if ok, err := s.GuestExists(ctx, "g"); err != nil || !ok {
		t.Fatalf("GuestExists = %v,%v", ok, err)
	}
	if ok, err := s.GuestExists(ctx, "nope"); err != nil || ok {
		t.Fatalf("GuestExists missing = %v,%v", ok, err)
	}
	tools, ok, err := s.GuestTools(ctx, "g")
	if err != nil || !ok || tools != nil {
		// No tools were stored: the nil slice round-trips as null but the lookup still reports found.
		t.Fatalf("GuestTools = %v,%v,%v", tools, ok, err)
	}
	rec, ok, err := s.GuestRecord(ctx, "g")
	if err != nil || !ok || rec.LarkxDM != "k" || rec.RuntimeSession != "rt" {
		t.Fatalf("GuestRecord = %+v,%v,%v", rec, ok, err)
	}
}

// TestGuestBookConcurrentRoomAndTurns runs the room shortcut, guest ledger and turn flow together under -race. It would
// deadlock if any locked method re-entered the non-reentrant IsRoom.
func TestGuestBookConcurrentRoomAndTurns(t *testing.T) {
	ctx := context.Background()
	store, clock := newFakeStore(), newFakeClock(appBase)
	s := newTestService(t, store, clock)
	putGuest(t, s, ctx, "room", meetingsessionwire.GuestRecord{
		MachineID: "m", Kind: meetingsessionwire.GuestKindMeeting, DomainID: "rec",
	})

	const n = 32
	var wg sync.WaitGroup
	for range n {
		wg.Add(6)
		go func() { defer wg.Done(); _ = s.IsRoom("room") }()
		go func() { defer wg.Done(); _ = s.IsRoom("missing") }()
		go func() { defer wg.Done(); _ = s.TurnStarted("m", "room", false) }()
		go func() { defer wg.Done(); _ = s.TurnEnded("m", "room") }()
		go func() { defer wg.Done(); _ = s.TurnNow("m", "room") }()
		go func() {
			defer wg.Done()
			_, _, _ = s.RoomOf(ctx, "m", "room")
			_, _, _ = s.GuestOf(ctx, "m", "room")
			_ = s.EffectiveGuestSession(ctx, "m", "room")
		}()
	}
	wg.Wait()
}

// TestGuestJSONShapeMatchesHistoricalBook pins the frozen assistant.guests JSON shape: the wire row must marshal with the
// exact historical tag names and field order, and a legacy hub row must load and drive the queries unchanged.
func TestGuestJSONShapeMatchesHistoricalBook(t *testing.T) {
	when := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	row := meetingsessionwire.GuestRecord{
		MachineID:      "server",
		Tools:          []string{"lark_agent_reply", "lark_chats"},
		At:             when,
		Kind:           meetingsessionwire.GuestKindLarkXDM,
		DomainID:       "rec-7",
		Handoff:        "ho-1",
		Group:          "oc_a/om_1",
		LarkxDM:        "dm-key",
		RuntimeSession: "rt-9",
	}
	raw, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"machine_id":"server","tools":["lark_agent_reply","lark_chats"],"at":"2026-12-18T12:00:00Z",` +
		`"kind":"larkx_dm","recording":"rec-7","handoff":"ho-1","group":"oc_a/om_1",` +
		`"larkx_dm":"dm-key","runtime_session":"rt-9"}`
	if string(raw) != want {
		t.Fatalf("guest JSON shape drifted:\n got %s\nwant %s", raw, want)
	}

	// Every persisted key is one of the nine historical guestConv keys.
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"machine_id", "tools", "at", "kind", "recording", "handoff", "group", "larkx_dm", "runtime_session"} {
		if _, ok := keys[key]; !ok {
			t.Errorf("missing historical key %q", key)
		}
	}

	// A legacy row written by the old assistant.guests book decodes and answers every query.
	ctx := context.Background()
	store := newFakeStore()
	store.seed(meetingsessionapp.GuestsKey, `{
		"room-old": {"machine_id":"server","tools":["meeting_lines"],"at":"2026-12-01T00:00:00Z","kind":"meeting","recording":"rec-old"},
		"dm-old":   {"machine_id":"server","tools":["lark_guest_reply"],"at":"2026-12-17T00:00:00Z","kind":"larkx_dm","larkx_dm":"visitor-42","runtime_session":"rt-old"}
	}`)
	s := newTestService(t, store, newFakeClock(appBase))
	if !s.IsRoom("room-old") {
		t.Fatal("legacy meeting row must be recognized as a room")
	}
	if rec, found, err := s.RoomOf(ctx, "server", "room-old"); err != nil || !found || rec != "rec-old" {
		t.Fatalf("legacy room RoomOf = %q,%v,%v", rec, found, err)
	}
	target, found, err := s.GuestTargetOf(ctx, "server", "dm-old", meetingsessionwire.GuestKindLarkXDM)
	if err != nil || !found || target != "visitor-42" {
		t.Fatalf("legacy larkx target = %q,%v,%v", target, found, err)
	}
	if got := s.EffectiveGuestSession(ctx, "server", "dm-old"); got != "rt-old" {
		t.Fatalf("legacy runtime resolution = %q, want rt-old", got)
	}
}
