package meetingsessionapp_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/meetingsession/meetingsessionapp"
	"github.com/nwverse/persona/server/internal/meetingsessionwire"
)

func newCaptureService(t *testing.T) (*meetingsessionapp.Service, *fakeClock) {
	t.Helper()
	clock := newFakeClock(appBase)
	s := meetingsessionapp.NewService(newFakeStore(), meetingsessionapp.WithClock(clock))
	return s, clock
}

func TestProjectCaptureUpsertMergesAndPreservesLiveFields(t *testing.T) {
	t.Parallel()
	s, clock := newCaptureService(t)

	s.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{
		DomainID:   "rec-1",
		Source:     "source-a",
		ExternalID: "ext-1",
		Title:      "First",
		Attendance: meetingsessionwire.AttendanceParticipant,
		State:      meetingsessionwire.CaptureStateActive,
	})
	clock.Advance(time.Minute)
	s.ProjectCaptureLive("rec-1", 12)
	s.ProjectCaptureSnapshot("rec-1", 3, 4, []int{1, 2, 3, 4, 5}, false)

	// A later partial Put carries identity and attendance but no counts; the live counters must survive.
	clock.Advance(time.Minute)
	s.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{
		DomainID:   "rec-1",
		Title:      "Renamed",
		Attendance: meetingsessionwire.AttendanceListener,
	})
	got, ok := s.CaptureOf("rec-1")
	if !ok {
		t.Fatal("capture must exist")
	}
	if got.Title != "Renamed" {
		t.Fatalf("title = %q, want Renamed", got.Title)
	}
	if got.Source != "source-a" || got.ExternalID != "ext-1" {
		t.Fatalf("identity lost: source=%q external=%q", got.Source, got.ExternalID)
	}
	if got.Attendance != meetingsessionwire.AttendanceListener {
		t.Fatalf("attendance = %q, want listener", got.Attendance)
	}
	if got.LiveLineCount != 12 || got.TopicCount != 3 || got.HighlightCount != 4 || got.ArtifactCount != 5 {
		t.Fatalf("live counts wiped: %+v", got)
	}
	if got.State != meetingsessionwire.CaptureStateActive {
		t.Fatalf("state = %q, want active", got.State)
	}
	if !got.UpdatedAt.After(appBase.Add(time.Minute)) {
		t.Fatalf("UpdatedAt = %v, want refreshed", got.UpdatedAt)
	}
	if got.Revision < 3 {
		t.Fatalf("Revision = %d, want monotonic advance", got.Revision)
	}
}

func TestProjectCaptureCommands(t *testing.T) {
	t.Parallel()
	s, _ := newCaptureService(t)

	// Attendance creates the projection if missing and ignores invalid roles.
	s.ProjectCaptureAttendance("rec-a", meetingsessionwire.AttendanceListener)
	if _, ok := s.CaptureOf("rec-a"); !ok {
		t.Fatal("attendance command must create the projection")
	}
	s.ProjectCaptureAttendance("rec-a", meetingsessionwire.AttendanceRole("off"))
	got, _ := s.CaptureOf("rec-a")
	if got.Attendance != meetingsessionwire.AttendanceListener {
		t.Fatalf("invalid role changed attendance to %q", got.Attendance)
	}

	// Live position is monotonic: an older value never regresses the counter.
	s.ProjectCaptureLive("rec-a", 5)
	s.ProjectCaptureLive("rec-a", 3)
	got, _ = s.CaptureOf("rec-a")
	if got.LiveLineCount != 5 {
		t.Fatalf("live count = %d, want monotonic 5", got.LiveLineCount)
	}
	s.ProjectCaptureLive("rec-a", 9)
	got, _ = s.CaptureOf("rec-a")
	if got.LiveLineCount != 9 {
		t.Fatalf("live count = %d, want 9", got.LiveLineCount)
	}

	// Artifact identity dedup: the same stable number counts once even on a repeated material update; a new number
	// counts again.
	s.ProjectCaptureArtifact("rec-a", 7)
	s.ProjectCaptureArtifact("rec-a", 7)
	s.ProjectCaptureArtifact("rec-a", 8)
	got, _ = s.CaptureOf("rec-a")
	if got.ArtifactCount != 2 {
		t.Fatalf("artifact count = %d, want 2", got.ArtifactCount)
	}

	// A later snapshot realigns the seen set to its authoritative numbers and sets the absolute count.
	s.ProjectCaptureSnapshot("rec-a", 1, 2, []int{10, 11, 12}, false)
	got, _ = s.CaptureOf("rec-a")
	if got.TopicCount != 1 || got.HighlightCount != 2 || got.ArtifactCount != 3 {
		t.Fatalf("snapshot counts = %+v", got)
	}
	// An upsert of an artifact already listed by the snapshot is a material update, not a new one.
	s.ProjectCaptureArtifact("rec-a", 11)
	got, _ = s.CaptureOf("rec-a")
	if got.ArtifactCount != 3 {
		t.Fatalf("material update after snapshot must not grow count, got %d", got.ArtifactCount)
	}
	s.ProjectCaptureSnapshot("rec-a", 1, 2, nil, true)
	if _, ok := s.CaptureOf("rec-a"); ok {
		t.Fatal("ended snapshot must remove the projection")
	}

	// End is idempotent.
	s.ProjectCaptureEnd("rec-a")
	s.ProjectCaptureEnd("rec-a")
	if _, ok := s.CaptureOf("rec-a"); ok {
		t.Fatal("end must remove the projection")
	}

	// Snapshot on a fresh domain inserts then ended removes without error.
	s.ProjectCaptureSnapshot("rec-b", 0, 0, nil, true)
	if _, ok := s.CaptureOf("rec-b"); ok {
		t.Fatal("ended unknown snapshot must not leave a projection")
	}
}

func TestActiveCapturesSortedAndSourceFiltered(t *testing.T) {
	t.Parallel()
	s, _ := newCaptureService(t)
	for _, id := range []string{"rec-c", "rec-a", "rec-b"} {
		s.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{
			DomainID: meetingsessionwire.DomainID(id),
			Source:   meetingsessionwire.CaptureSource("src-" + id),
			State:    meetingsessionwire.CaptureStateActive,
		})
	}
	s.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{
		DomainID: "rec-lark", Source: "lark", State: meetingsessionwire.CaptureStateActive,
	})

	all := s.ActiveCaptures("")
	if len(all) != 4 {
		t.Fatalf("all = %d, want 4", len(all))
	}
	wantOrder := []meetingsessionwire.DomainID{"rec-a", "rec-b", "rec-c", "rec-lark"}
	for i, want := range wantOrder {
		if all[i].DomainID != want {
			t.Fatalf("order[%d] = %q, want %q (full %v)", i, all[i].DomainID, want, all)
		}
	}

	lark := s.ActiveCaptures("lark")
	if len(lark) != 1 || lark[0].DomainID != "rec-lark" {
		t.Fatalf("lark filter = %+v", lark)
	}
	if got := s.ActiveCaptures("missing-source"); len(got) != 0 {
		t.Fatalf("unknown source = %d, want 0", len(got))
	}

	// Returned slices and values are copies: mutating them does not touch the book.
	all[0].Title = "mutated"
	all[0].DomainID = "mutated"
	again, _ := s.CaptureOf("rec-a")
	if again.Title == "mutated" || again.DomainID == "mutated" {
		t.Fatal("ActiveCaptures must return copies")
	}
}

func TestSyncActiveCapturesAlignsAndPreservesCounts(t *testing.T) {
	t.Parallel()
	s, _ := newCaptureService(t)

	// Existing live projections, including counts the authoritative list does not carry.
	s.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{DomainID: "a", Source: "lark", Title: "Old A"})
	s.ProjectCaptureLive("a", 20)
	s.ProjectCaptureSnapshot("a", 2, 3, []int{1, 2, 3, 4}, false)
	s.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{DomainID: "b", Source: "lark"})
	s.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{DomainID: "other", Source: "web"})

	// Restart recovery's authoritative Lark list: a (refreshed title), c (new); b is gone.
	active := []meetingsessionwire.CaptureProjection{
		{DomainID: "a", Source: "lark", ExternalID: "ext-a", Title: "New A", Attendance: meetingsessionwire.AttendanceParticipant, State: meetingsessionwire.CaptureStateActive},
		{DomainID: "c", Source: "lark", ExternalID: "ext-c", Title: "C", State: meetingsessionwire.CaptureStateActive},
	}
	s.SyncActiveCaptures("lark", active)

	if _, ok := s.CaptureOf("b"); ok {
		t.Fatal("stale lark entry b must be removed")
	}
	a, ok := s.CaptureOf("a")
	if !ok {
		t.Fatal("a must remain")
	}
	if a.Title != "New A" || a.ExternalID != "ext-a" || a.Attendance != meetingsessionwire.AttendanceParticipant {
		t.Fatalf("a identity not refreshed: %+v", a)
	}
	if a.LiveLineCount != 20 || a.TopicCount != 2 || a.HighlightCount != 3 || a.ArtifactCount != 4 {
		t.Fatalf("a projected counts must survive sync: %+v", a)
	}
	c, ok := s.CaptureOf("c")
	if !ok || c.Title != "C" {
		t.Fatalf("c must be inserted from authoritative list: %+v ok=%v", c, ok)
	}
	if other, ok := s.CaptureOf("other"); !ok || other.Source != "web" {
		t.Fatalf("other-source entry must be untouched by a source-scoped sync: %+v %v", other, ok)
	}

	// A full sync (source "") aligns every source and drops the web entry absent from the list.
	s.SyncActiveCaptures("", []meetingsessionwire.CaptureProjection{
		{DomainID: "a", Source: "lark", State: meetingsessionwire.CaptureStateActive},
		{DomainID: "c", Source: "lark", State: meetingsessionwire.CaptureStateActive},
	})
	if _, ok := s.CaptureOf("other"); ok {
		t.Fatal("full sync must remove entries absent from the authoritative list")
	}
	if got := s.ActiveCaptures(""); len(got) != 2 {
		t.Fatalf("after full sync active = %d, want 2", len(got))
	}

	// An empty authoritative list clears the scope.
	s.SyncActiveCaptures("lark", nil)
	if got := s.ActiveCaptures("lark"); len(got) != 0 {
		t.Fatalf("empty sync must clear lark scope, got %+v", got)
	}
}

func TestSnapshotAggregatesRoomDomainAndCapture(t *testing.T) {
	t.Parallel()
	s, _ := newCaptureService(t)
	ctx := context.Background()

	// A meeting room binds session "room-1" to domain "rec-room".
	if err := s.PutGuest(ctx, "room-1", meetingsessionwire.GuestRecord{
		MachineID: "m1",
		Kind:      meetingsessionwire.GuestKindMeeting,
		DomainID:  "rec-room",
		Tools:     []string{"meeting_lines"},
	}); err != nil {
		t.Fatal(err)
	}
	s.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{
		DomainID:   "rec-room",
		Source:     "lark",
		Title:      "Room meeting",
		Attendance: meetingsessionwire.AttendanceListener,
		State:      meetingsessionwire.CaptureStateActive,
	})
	s.ProjectCaptureLive("rec-room", 11)

	snap, err := s.Snapshot(ctx, "m1", "room-1")
	if err != nil {
		t.Fatal(err)
	}
	if snap.DomainID != "rec-room" {
		t.Fatalf("DomainID = %q, want rec-room", snap.DomainID)
	}
	if snap.Room == nil || snap.Room.DomainID != "rec-room" || snap.Room.Kind != meetingsessionwire.RoomKindMeeting {
		t.Fatalf("Room not aggregated: %+v", snap.Room)
	}
	if snap.Attendance != meetingsessionwire.AttendanceListener {
		t.Fatalf("Attendance = %q, want listener", snap.Attendance)
	}
	if snap.Capture == nil {
		t.Fatal("Capture must be aggregated")
	}
	if snap.Capture.LiveLineCount != 11 || snap.Capture.Title != "Room meeting" {
		t.Fatalf("Capture = %+v", snap.Capture)
	}
	if snap.Revision != snap.Capture.Revision || snap.Revision == 0 {
		t.Fatalf("Snapshot.Revision = %d must incorporate capture revision %d", snap.Revision, snap.Capture.Revision)
	}

	// The returned capture is a value copy: mutating the snapshot does not change the book.
	snap.Capture.Title = "mutated"
	again, _ := s.CaptureOf("rec-room")
	if again.Title == "mutated" {
		t.Fatal("Snapshot.Capture must be a copy")
	}

	// A session with a room but no projection still reports the domain without a capture.
	if err := s.PutGuest(ctx, "room-2", meetingsessionwire.GuestRecord{
		MachineID: "m1", Kind: meetingsessionwire.GuestKindMeeting, DomainID: "rec-empty",
	}); err != nil {
		t.Fatal(err)
	}
	empty, err := s.Snapshot(ctx, "m1", "room-2")
	if err != nil {
		t.Fatal(err)
	}
	if empty.DomainID != "rec-empty" || empty.Capture != nil || empty.Attendance != "" {
		t.Fatalf("empty capture aggregation wrong: %+v", empty)
	}

	// The turn binding wins over the room when both name a domain, and drives the phase.
	if _, err := s.TurnSent(ctx, "m1", "turn-1", "rec-turn", false); err != nil {
		t.Fatal(err)
	}
	turnSnap, err := s.Snapshot(ctx, "m1", "turn-1")
	if err != nil {
		t.Fatal(err)
	}
	if turnSnap.DomainID != "rec-turn" || turnSnap.Phase != meetingsessionwire.PhaseSending || turnSnap.Turn == nil {
		t.Fatalf("turn snapshot wrong: %+v", turnSnap)
	}
	if ok := s.TurnStarted("m1", "turn-1", false); !ok {
		t.Fatal("TurnStarted failed")
	}
	running, err := s.Snapshot(ctx, "m1", "turn-1")
	if err != nil {
		t.Fatal(err)
	}
	if running.Phase != meetingsessionwire.PhaseRunning {
		t.Fatalf("phase = %q, want running", running.Phase)
	}
}

func TestSnapshotRoomMachineRule(t *testing.T) {
	t.Parallel()
	// A same-machine predicate that rejects the room's machine must not fall back to the room domain, matching RoomOf.
	clock := newFakeClock(appBase)
	s := meetingsessionapp.NewService(newFakeStore(),
		meetingsessionapp.WithClock(clock),
		meetingsessionapp.WithSameMachine(func(a, b string) bool { return a == b }))
	ctx := context.Background()
	if err := s.PutGuest(ctx, "room-x", meetingsessionwire.GuestRecord{
		MachineID: "other-machine", Kind: meetingsessionwire.GuestKindMeeting, DomainID: "rec-x",
	}); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Snapshot(ctx, "m1", "room-x")
	if err != nil {
		t.Fatal(err)
	}
	if snap.Room == nil {
		t.Fatal("the room binding is still reported for the session")
	}
	if snap.DomainID != "" {
		t.Fatalf("foreign-machine room must not bind DomainID, got %q", snap.DomainID)
	}
}

func TestCaptureProjectionConcurrent(t *testing.T) {
	t.Parallel()
	s, _ := newCaptureService(t)
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := meetingsessionwire.DomainID("rec-conc")
			s.ProjectCaptureUpsert(meetingsessionwire.CaptureProjection{DomainID: id, Source: "src", Title: "t"})
			s.ProjectCaptureAttendance(id, meetingsessionwire.AttendanceParticipant)
			s.ProjectCaptureLive(id, i)
			s.ProjectCaptureSnapshot(id, i, i, nil, false)
			s.ProjectCaptureArtifact(id, i)
			_, _ = s.CaptureOf(id)
			_ = s.ActiveCaptures("")
			_ = s.ActiveCaptures("src")
			_, _ = s.Snapshot(context.Background(), "m", "s")
		}(i)
	}
	wg.Wait()
}
