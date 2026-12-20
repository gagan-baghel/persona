package meetingsessionapp_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/meetingsession/meetingsessionapp"
)

// TestPortAdapterNilServiceFailClosed pins the explicit empty-service guard: a nil resident book must never panic and
// every call answers the conservative zero value or an unavailable error.
func TestPortAdapterNilServiceFailClosed(t *testing.T) {
	t.Parallel()
	p := meetingsessionapp.NewPortAdapter(nil, nil)
	ctx := context.Background()

	if at, err := p.SessionTurnSent(ctx, "m", "s", "d", false); err == nil || !at.IsZero() {
		t.Fatalf("nil Sent = %v, %v; want zero time and error", at, err)
	}
	p.SessionTurnUnsent("m", "s", time.Now()) // must not panic
	if got := p.SessionTurnStopped("m", "s", time.Now(), "done", false); got {
		t.Fatal("nil Stopped = true; want false")
	}
	if ok, err := p.SessionTurnRunning(ctx, "m", "s"); err == nil || ok {
		t.Fatalf("nil Running = %v, %v; want false and error", ok, err)
	}
	if ok, err := p.SessionTurnAgentRunning(ctx, "m"); err == nil || ok {
		t.Fatalf("nil AgentRunning = %v, %v; want false and error", ok, err)
	}
	if undo := p.SessionJustMeMark("m", "s"); undo == nil {
		t.Fatal("nil JustMeMark must return a no-op rollback")
	} else {
		undo() // must not panic
	}
	if tools, ok, err := p.GuestOf(ctx, "m", "s"); err == nil || ok || tools != nil {
		t.Fatalf("nil GuestOf = %v, %v, %v; want nil, false, error", tools, ok, err)
	}
	if room, ok, err := p.RoomOf(ctx, "m", "s"); err == nil || ok || room != "" {
		t.Fatalf("nil RoomOf = %q, %v, %v; want empty, false, error", room, ok, err)
	}
	if err := p.GuestSetRoom(ctx, "m", "r", "d"); err == nil {
		t.Fatal("nil GuestSetRoom must error")
	}
	if err := p.GuestDrop(ctx, "r"); err == nil {
		t.Fatal("nil GuestDrop must error")
	}
	if p.IsRoom("r") {
		t.Fatal("nil IsRoom = true; want false")
	}
}

// TestPortAdapterDelegatesToResidentService drives the scalar port through the same Service the hot readers use, so a
// write through the adapter is immediately visible to TurnNow/JustMeNow/GuestOf/RoomOf/Snapshot.
func TestPortAdapterDelegatesToResidentService(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	svc := meetingsessionapp.NewService(nil, meetingsessionapp.WithNow(func() time.Time { return base }))
	p := meetingsessionapp.NewPortAdapter(svc, func() []string { return []string{"default-tool"} })

	const machine, session, domain = "mac-a", "sess-1", "rec-100"

	// Turn: Sent creates the open mark in the shared book.
	sentAt, err := p.SessionTurnSent(ctx, machine, session, domain, false)
	if err != nil {
		t.Fatalf("SessionTurnSent: %v", err)
	}
	if !sentAt.Equal(base) {
		t.Fatalf("sentAt = %v, want %v", sentAt, base)
	}
	if open, err := p.SessionTurnRunning(ctx, machine, session); err != nil || !open {
		t.Fatalf("Running after sent = %v, %v; want true", open, err)
	}
	if !svc.TurnStarted(machine, session, false) {
		t.Fatal("TurnStarted must transition the adapter-written mark")
	}
	if !svc.TurnNow(machine, session) {
		t.Fatal("TurnNow must read the adapter-written, started turn in the same resident service")
	}
	snap, err := svc.Snapshot(ctx, machine, session)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snap.DomainID != domain || snap.Turn == nil {
		t.Fatalf("Snapshot must carry the adapter turn domain %q, got %+v", domain, snap)
	}

	// A terminal status after the send ends the open turn through the scalar status string.
	if ended := p.SessionTurnStopped(machine, session, base.Add(time.Minute), "done", false); !ended {
		t.Fatal("SessionTurnStopped(done) must end the started turn")
	}
	if open, err := svc.TurnRunning(ctx, machine, session); err != nil || open {
		t.Fatalf("TurnRunning after stop = %v, %v; want false", open, err)
	}
	if ended := p.SessionTurnStopped(machine, session, base.Add(2*time.Minute), "done", false); ended {
		t.Fatal("a repeated stop must be idempotent and report false")
	}
	// An unrecognised status is not a stop.
	if ended := p.SessionTurnStopped(machine, "other", base.Add(time.Minute), "something-else", false); ended {
		t.Fatal("an unknown status must not end a turn")
	}

	// Agent running scans the same book for an open non-Persona turn on the machine.
	if running, err := p.SessionTurnAgentRunning(ctx, machine); err != nil || running {
		t.Fatalf("AgentRunning after the turn ended = %v, %v; want false", running, err)
	}

	// Just-me mark is immediately visible to the resident JustMeNow hot read.
	undo := p.SessionJustMeMark(machine, "justme-1")
	if undo == nil {
		t.Fatal("JustMeMark must return an undo")
	}
	if !svc.JustMeNow(machine, "justme-1") {
		t.Fatal("JustMeNow must read the adapter-written Just-me mark")
	}
	undo()

	// Guest/room registration with the default tool list is visible to every guest/room reader.
	room := "room-9"
	if err := p.GuestSetRoom(ctx, machine, room, domain); err != nil {
		t.Fatalf("GuestSetRoom: %v", err)
	}
	if tools, ok, err := p.GuestOf(ctx, machine, room); err != nil || !ok || len(tools) != 1 || tools[0] != "default-tool" {
		t.Fatalf("GuestOf = %v, %v, %v; want [default-tool], true, nil", tools, ok, err)
	}
	if got, ok, err := p.RoomOf(ctx, machine, room); err != nil || !ok || got != domain {
		t.Fatalf("RoomOf = %q, %v, %v; want %q, true, nil", got, ok, err, domain)
	}
	if !p.IsRoom(room) || !svc.IsRoom(room) {
		t.Fatal("IsRoom must be true through both the port and the resident service")
	}
	roomSnap, err := svc.Snapshot(ctx, machine, room)
	if err != nil {
		t.Fatalf("room Snapshot: %v", err)
	}
	if roomSnap.Room == nil || roomSnap.Room.DomainID != domain || len(roomSnap.Room.Tools) != 1 {
		t.Fatalf("room Snapshot must carry binding %q with tools, got %+v", domain, roomSnap.Room)
	}

	// Explicit tools override the default list.
	if err := p.GuestSetRoom(ctx, machine, "room-10", "rec-101", "a", "b"); err != nil {
		t.Fatalf("GuestSetRoom explicit: %v", err)
	}
	if tools, _, _ := p.GuestOf(ctx, machine, "room-10"); len(tools) != 2 {
		t.Fatalf("explicit tools = %v; want [a b]", tools)
	}

	// Drop removes the room from the shared book.
	if err := p.GuestDrop(ctx, room); err != nil {
		t.Fatalf("GuestDrop: %v", err)
	}
	if p.IsRoom(room) {
		t.Fatal("GuestDrop must remove the room")
	}
}

// TestPortAdapterUnavailableIsError confirms the nil-book answer is the exported sentinel so callers can classify it.
func TestPortAdapterUnavailableIsError(t *testing.T) {
	t.Parallel()
	p := meetingsessionapp.NewPortAdapter(nil, nil)
	_, err := p.SessionTurnRunning(context.Background(), "m", "s")
	if !errors.Is(err, meetingsessionapp.ErrPortServiceUnavailable) {
		t.Fatalf("error %v does not wrap ErrPortServiceUnavailable", err)
	}
}
