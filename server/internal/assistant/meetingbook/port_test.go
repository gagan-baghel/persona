package meetingbook

import (
	"context"
	"reflect"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/meetingsession/meetingsessionapp"
)

// newGuestPort builds a Port over a real in-memory resident service (nil settings store) with a scripted default room
// tool list. The authoritative guest/room behaviour is covered by meetingsessionapp; these tests pin the Port's
// delegation and its default-tool/explicit-tool handling.
func newGuestPort(defaultTools []string) (Port, *meetingsessionapp.Service) {
	svc := meetingsessionapp.NewService(nil)
	return NewPort(func() *meetingsessionapp.Service { return svc }, func() []string { return defaultTools }), svc
}

func TestPortGuestRoomDelegation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	defaultTools := []string{"meeting_lines", "meeting_photo_note", "work_note"}
	p, _ := newGuestPort(defaultTools)

	// A room registered without tools gets the callback's default list.
	if err := p.GuestSetRoom(ctx, "machine-1", "room-default", "rec-1"); err != nil {
		t.Fatalf("GuestSetRoom default: %v", err)
	}
	if got, ok, err := p.GuestOf(ctx, "machine-1", "room-default"); err != nil || !ok {
		t.Fatalf("GuestOf default = %v, %v, %v", got, ok, err)
	} else if !reflect.DeepEqual(got, defaultTools) {
		t.Fatalf("GuestOf default tools = %v, want %v", got, defaultTools)
	}
	if rec, ok, err := p.RoomOf(ctx, "machine-1", "room-default"); err != nil || !ok || rec != "rec-1" {
		t.Fatalf("RoomOf = %q, %v, %v, want rec-1/true/nil", rec, ok, err)
	}
	if !p.IsRoom("room-default") {
		t.Fatal("IsRoom(room-default) = false, want true")
	}
	// GuestOf is an exact machine match; RoomOf uses the same-machine rule (exact in this service).
	if got, ok, err := p.GuestOf(ctx, "machine-2", "room-default"); err != nil || ok || got != nil {
		t.Fatalf("GuestOf other machine = %v, %v, %v", got, ok, err)
	}
	if rec, ok, err := p.RoomOf(ctx, "machine-2", "room-default"); err != nil || ok || rec != "" {
		t.Fatalf("RoomOf other machine = %q, %v, %v", rec, ok, err)
	}

	// Explicit tools pass through untouched and are not replaced by the default list.
	explicit := []string{"meeting_topics_set", "custom_tool"}
	if err := p.GuestSetRoom(ctx, "machine-1", "room-explicit", "rec-2", explicit...); err != nil {
		t.Fatalf("GuestSetRoom explicit: %v", err)
	}
	if got, ok, err := p.GuestOf(ctx, "machine-1", "room-explicit"); err != nil || !ok {
		t.Fatalf("GuestOf explicit = %v, %v, %v", got, ok, err)
	} else if !reflect.DeepEqual(got, explicit) {
		t.Fatalf("GuestOf explicit tools = %v, want %v", got, explicit)
	}

	// Unknown sessions are neither guests nor rooms.
	if got, ok, err := p.GuestOf(ctx, "machine-1", "missing"); err != nil || ok || got != nil {
		t.Fatalf("GuestOf missing = %v, %v, %v", got, ok, err)
	}
	if rec, ok, err := p.RoomOf(ctx, "machine-1", "missing"); err != nil || ok || rec != "" {
		t.Fatalf("RoomOf missing = %q, %v, %v", rec, ok, err)
	}
	if p.IsRoom("missing") {
		t.Fatal("IsRoom(missing) = true, want false")
	}

	// GuestDrop forgets the room; dropping an unknown id is success.
	if err := p.GuestDrop(ctx, "room-default"); err != nil {
		t.Fatalf("GuestDrop: %v", err)
	}
	if p.IsRoom("room-default") {
		t.Fatal("IsRoom after GuestDrop = true, want false")
	}
	if _, ok, err := p.RoomOf(ctx, "machine-1", "room-default"); err != nil || ok {
		t.Fatalf("RoomOf after drop = ok=%v err=%v", ok, err)
	}
	if err := p.GuestDrop(ctx, "never-existed"); err != nil {
		t.Fatalf("GuestDrop unknown: %v", err)
	}
}

// TestPortGuestRoomConcurrent exercises the delegation under -race: the resident service owns the mutex.
func TestPortGuestRoomConcurrent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	p, _ := newGuestPort([]string{"meeting_lines"})

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := "room-concurrent"
			_ = p.GuestSetRoom(ctx, "machine", id, "rec", "tool")
			_, _, _ = p.GuestOf(ctx, "machine", id)
			_, _, _ = p.RoomOf(ctx, "machine", id)
			_ = p.IsRoom(id)
			_ = p.GuestDrop(ctx, id)
		}(i)
	}
	wg.Wait()
}
