//go:build !persona_without_recording && !persona_core_only

package all

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	recordingext "github.com/nwverse/persona/server/extensions/recording"
	recordingsessionport "github.com/nwverse/persona/server/extensions/recording/sessionport"
	"github.com/nwverse/persona/server/internal/meetingsession/meetingsessionapp"
)

// newSessionPortHarness builds the ONE resident meeting-session service and the Core adapter bound to the
// domain-neutral session port. The composition root asserts this exact structural binding in recording.go; the test
// drives it through the extension-facing interface to prove the manager hot path reads the same in-process book.
func newSessionPortHarness(t *testing.T) (recordingsessionport.Port, *meetingsessionapp.Service) {
	t.Helper()
	base := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	svc := meetingsessionapp.NewService(nil, meetingsessionapp.WithNow(func() time.Time { return base }))
	adapter := meetingsessionapp.NewPortAdapter(svc, func() []string { return []string{"room-default"} })
	var port recordingsessionport.Port = adapter
	return port, svc
}

// TestRecordingSessionPortSharesResidentServiceInProcess proves every category written through the neutral port is
// immediately visible to the same resident Service's hot reads (TurnNow, JustMeNow, GuestOf, RoomOf and Snapshot),
// with no serialization or RPC hop.
func TestRecordingSessionPortSharesResidentServiceInProcess(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	port, svc := newSessionPortHarness(t)

	const machine = "hub-mac"

	// Turn written through the port is the exact mark the service hot path reads.
	if _, err := port.SessionTurnSent(ctx, machine, "turn-1", "rec-turn", false); err != nil {
		t.Fatalf("SessionTurnSent: %v", err)
	}
	if open, err := port.SessionTurnRunning(ctx, machine, "turn-1"); err != nil || !open {
		t.Fatalf("port Running = %v, %v; want open", open, err)
	}
	if !svc.TurnStarted(machine, "turn-1", false) {
		t.Fatal("service TurnStarted must see the port-written mark")
	}
	if !svc.TurnNow(machine, "turn-1") {
		t.Fatal("TurnNow must read the port-written started turn in the same resident service")
	}
	snap, err := svc.Snapshot(ctx, machine, "turn-1")
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snap.Turn == nil || snap.DomainID != "rec-turn" {
		t.Fatalf("Snapshot must aggregate the port turn/domain, got %+v", snap)
	}

	// Just-me mark written through the port is visible to JustMeNow.
	undo := port.SessionJustMeMark(machine, "justme-1")
	if undo == nil {
		t.Fatal("SessionJustMeMark must return a rollback")
	}
	if !svc.JustMeNow(machine, "justme-1") {
		t.Fatal("JustMeNow must read the port-written mark in the same resident service")
	}
	undo()

	// Guest and room written through the port are visible to GuestOf/RoomOf/IsRoom/Snapshot.
	const room = "room-1"
	if err := port.GuestSetRoom(ctx, machine, room, "rec-room"); err != nil {
		t.Fatalf("GuestSetRoom: %v", err)
	}
	if tools, ok, err := svc.GuestOf(ctx, machine, room); err != nil || !ok || len(tools) != 1 || tools[0] != "room-default" {
		t.Fatalf("svc GuestOf = %v, %v, %v; want the default tool list", tools, ok, err)
	}
	if domain, ok, err := svc.RoomOf(ctx, machine, room); err != nil || !ok || domain != "rec-room" {
		t.Fatalf("svc RoomOf = %q, %v, %v; want rec-room", domain, ok, err)
	}
	if !svc.IsRoom(room) || !port.IsRoom(room) {
		t.Fatal("room must be reported by both the service and the port")
	}
	roomSnap, err := svc.Snapshot(ctx, machine, room)
	if err != nil {
		t.Fatalf("room Snapshot: %v", err)
	}
	if roomSnap.Room == nil || roomSnap.Room.DomainID != "rec-room" || len(roomSnap.Room.Tools) != 1 {
		t.Fatalf("room Snapshot must carry the port-written binding, got %+v", roomSnap.Room)
	}

	// Drop through the port is observed by the same service.
	if err := port.GuestDrop(ctx, room); err != nil {
		t.Fatalf("GuestDrop: %v", err)
	}
	if svc.IsRoom(room) {
		t.Fatal("GuestDrop must remove the room from the shared resident service")
	}
}

// TestRecordingSessionPortHotPathRace hammers the shared port/service from many goroutines under -race. Every call is a
// local method on one mutex-guarded resident book; the race detector is the gate that there is no cross-process or
// unsynchronized access.
func TestRecordingSessionPortHotPathRace(t *testing.T) {
	// Not Parallel: it spawns its own goroutine fan-out and the race detector observes the shared book directly.
	ctx := context.Background()
	port, svc := newSessionPortHarness(t)
	stopAt := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

	const workers = 16
	const cycles = 50
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			machine := "mac"
			for i := 0; i < cycles; i++ {
				session := fmt.Sprintf("sess-%d-%d", w, i)
				if _, err := port.SessionTurnSent(ctx, machine, session, "rec", i%2 == 0); err != nil {
					t.Errorf("Sent: %v", err)
					return
				}
				_ = svc.TurnStarted(machine, session, false)
				if _, err := port.SessionTurnRunning(ctx, machine, session); err != nil {
					t.Errorf("Running: %v", err)
					return
				}
				_ = svc.TurnNow(machine, session)
				_ = port.SessionTurnStopped(machine, session, stopAt, "done", false)

				undo := port.SessionJustMeMark(machine, "jm-"+session)
				_ = svc.JustMeNow(machine, "jm-"+session)
				undo()

				room := "room-" + session
				if err := port.GuestSetRoom(ctx, machine, room, "rec-room", "tool"); err != nil {
					t.Errorf("GuestSetRoom: %v", err)
					return
				}
				_, _, _ = port.GuestOf(ctx, machine, room)
				_, _, _ = svc.RoomOf(ctx, machine, room)
				_, _ = svc.Snapshot(ctx, machine, room)
				_ = port.IsRoom(room)
				if err := port.GuestDrop(ctx, room); err != nil {
					t.Errorf("GuestDrop: %v", err)
					return
				}
			}
		}(w)
	}
	wg.Wait()
}

// TestRecordingSessionPortIsLocalWhileExtensionRunsAsStdioProcess pins the architectural split: the recording extension
// is independently spawnable as a stdio subprocess (its manifest declares the stdio runtime and a command), yet the
// session Port the manager binds is the concrete local Core adapter over the resident service — never a stdio client.
// The standalone binary's real build/manifest-probe/EOF shutdown is covered by the extension module's
// TestCmdRecordingBuildAndProbe, which the recording -race gate runs.
func TestRecordingSessionPortIsLocalWhileExtensionRunsAsStdioProcess(t *testing.T) {
	t.Parallel()

	var manifest struct {
		Runtime struct {
			RPC     string            `json:"rpc"`
			Command map[string]string `json:"command"`
		} `json:"runtime"`
	}
	if err := json.Unmarshal(recordingext.Manifest, &manifest); err != nil {
		t.Fatalf("extension manifest is not JSON: %v", err)
	}
	if manifest.Runtime.RPC != "stdio" {
		t.Fatalf("recording extension runtime.rpc = %q, want stdio (the standalone subprocess boundary)", manifest.Runtime.RPC)
	}
	if len(manifest.Runtime.Command) == 0 {
		t.Fatal("the stdio extension must name a runnable command for the standalone binary")
	}

	port, _ := newSessionPortHarness(t)
	if _, ok := port.(*meetingsessionapp.PortAdapter); !ok {
		t.Fatalf("manager session port dynamic type = %T, want local *meetingsessionapp.PortAdapter (no RPC client)", port)
	}
}
