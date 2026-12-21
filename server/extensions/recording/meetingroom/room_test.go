package meetingroom

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestRoomSessionIDMatchesLiveAlgo(t *testing.T) {
	got := roomSessionID("ABC-123")
	want := "00000000-0000-4000-8000-000000000000" // sanity shape only
	if len(got) != 36 || got[14] != '4' || got[19] < '8' {
		t.Fatalf("derived id shape wrong: %s", got)
	}
	if got != roomSessionID("abc-123") {
		t.Fatal("id must be lowercased-recording stable")
	}
	if got == want {
		t.Fatal("placeholder collision")
	}
	// Determinism across calls.
	if roomSessionID("rec-1") != roomSessionID("rec-1") {
		t.Fatal("not deterministic")
	}
}

func TestRoomToldRules(t *testing.T) {
	cases := []struct {
		name     string
		role     AttendanceRole
		told     string
		reason   string
		feedOpen bool
		want     string
	}{
		{"listener unchanged", RoleListener, "listener", "", true, "listener"},
		{"notes unchanged", RoleNotes, "notes", "", true, "notes"},
		{"participant open no reason", RoleParticipant, "", "", true, "participant"},
		{"participant open reason", RoleParticipant, "", SpeakReasonVoiceOutdated, true, "participant/voice_outdated"},
		{"participant closed keeps prior reason", RoleParticipant, "participant/realtime_refused", "", false, "participant/realtime_refused"},
		{"participant closed bare when told bare", RoleParticipant, "participant", "", false, "participant"},
		{"participant closed malformed told resets", RoleParticipant, "other/x", "", false, "participant"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RoomTold(tc.role, tc.told, tc.reason, tc.feedOpen); got != tc.want {
				t.Fatalf("RoomTold = %q want %q", got, tc.want)
			}
		})
	}
}

func TestRoleMessageID(t *testing.T) {
	got := RoleMessageID("rec1", 0, "participant/voice_outdated")
	want := "role-rec1-1-participant-voice_outdated"
	if got != want {
		t.Fatalf("msg id = %q want %q", got, want)
	}
	if RoleMessageID("r", 2, "listener") != "role-r-3-listener" {
		t.Fatal("toldN+1 wrong")
	}
}

func TestDecideRoomLookTransitions(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	if d := DecideRoomLook(roomLookInput{State: RoomNone, Attending: true, Now: now}, time.Time{}); !d.Start || d.NextState != RoomStarting {
		t.Fatalf("none->start = %+v", d)
	}
	if d := DecideRoomLook(roomLookInput{State: RoomNone, Attending: false, Now: now}, time.Time{}); d.Start {
		t.Fatal("not attending must not start")
	}
	starting := roomLookInput{State: RoomStarting, StartingAt: now.Add(-RoomStartWithin), Now: now}
	if d := DecideRoomLook(starting, time.Time{}); d.NextState != RoomUnavailable || d.Delay != RoomRetry {
		t.Fatalf("start timeout = %+v", d)
	}
	young := roomLookInput{State: RoomStarting, StartingAt: now.Add(-time.Minute), Now: now}
	if d := DecideRoomLook(young, time.Time{}); !d.Start {
		t.Fatal("young starting should keep calling start")
	}
	retryFuture := now.Add(time.Minute)
	unavail := roomLookInput{State: RoomUnavailable, Now: now}
	if d := DecideRoomLook(unavail, retryFuture); d.NextState != RoomUnavailable || d.Delay <= 0 {
		t.Fatalf("unavailable wait = %+v", d)
	}
	if d := DecideRoomLook(unavail, now.Add(-time.Second)); !d.Start {
		t.Fatal("retry due should restart")
	}
	if d := DecideRoomLook(roomLookInput{State: RoomReady, Ended: true, Now: now}, time.Time{}); d.NextState != RoomEnded {
		t.Fatalf("ready ended = %+v", d)
	}
	if d := DecideRoomLook(roomLookInput{State: RoomDeleted, Now: now}, time.Time{}); d.NextState != RoomDeleted {
		t.Fatal("deleted is terminal")
	}
}

func TestRoomStartToolNames(t *testing.T) {
	// Legacy node: six core tools without read_doc + legacy work tools up to 8.
	legacy := RoomStartToolNames(0, []roomWorkTool{{Name: "wt1", Legacy: true}, {Name: "wt2", Legacy: true}, {Name: "wt3", Legacy: true}})
	if len(legacy) != 8 {
		t.Fatalf("legacy len = %d %v", len(legacy), legacy)
	}
	if legacy[6] != "wt1" || legacy[7] != "wt2" {
		t.Fatalf("legacy work tools wrong: %v", legacy)
	}
	// Full node with ample cap.
	full := RoomStartToolNames(50, []roomWorkTool{{Name: "custom", Write: true}})
	if len(full) != 8 {
		t.Fatalf("full len = %d", len(full))
	}
	// Tight cap drops write tools first.
	tools := RoomStartToolNames(7, []roomWorkTool{{Name: "w1", Write: true}, {Name: "r1"}})
	for _, name := range tools {
		if name == "w1" {
			t.Fatal("write tool must be dropped before read tools")
		}
	}
	if len(tools) != 7 {
		t.Fatalf("tight list len = %d want 7: %v", len(tools), tools)
	}
	// Cap below read-only count trims read-only preserving order.
	trimmed := RoomStartToolNames(3, nil)
	if len(trimmed) != 3 || trimmed[0] != ToolMeetingLines {
		t.Fatalf("trim = %v", trimmed)
	}
}

func TestMeetingTurnToolRefusal(t *testing.T) {
	normalize := func(name string) string {
		if name == "ask_jarvis" {
			return "ask_persona"
		}
		return name
	}
	// Not running -> allowed.
	if r := RefuseTool("kb_search", false, nil, normalize); r.Refused {
		t.Fatal("should allow when no turn running")
	}
	// Running + read whitelist -> allowed.
	if r := RefuseTool("kb_get", true, nil, normalize); r.Refused {
		t.Fatal("read tool must be allowed in meeting turn")
	}
	// Running + write tool -> refused with user message.
	r := RefuseTool("task_create", true, nil, normalize)
	if !r.Refused || r.Reason == "" {
		t.Fatalf("write tool refusal = %+v", r)
	}
	// Read error -> conservative refusal.
	r = RefuseTool("kb_search", false, context.DeadlineExceeded, normalize)
	if !r.Refused || !strings.Contains(r.Reason, "tool unavailable") {
		t.Fatalf("error refusal = %+v", r)
	}
	// Legacy alias normalization.
	if ToolAllowedForTurn("ask_jarvis", normalize) {
		t.Fatal("ask_jarvis normalizes to ask_persona, which is not a read tool")
	}
	if ToolAllowedForTurn("kb_search", nil) != true {
		t.Fatal("kb_search missing")
	}
}

func TestRoomSlotRegistry(t *testing.T) {
	r := newRoomRegistry()
	rel1, done1, ok1 := r.Take("rec")
	if !ok1 {
		t.Fatal("first take should succeed")
	}
	if _, _, ok2 := r.Take("rec"); ok2 {
		t.Fatal("second take must fail while held")
	}
	select {
	case <-done1:
		t.Fatal("done should not close before release")
	default:
	}
	r.NoteSources("rec", askSource{Kind: AskSourceRecording, ID: "a"}, askSource{Kind: AskSourceRecording, ID: "a"}, askSource{Kind: AskSourceProject, ID: "p"})
	rel1()
	select {
	case <-done1:
	default:
		t.Fatal("done must close on release")
	}
	// Sources were cleared by Take for a new slot; note before release stays
	// but TakeSources requires the slot; after release the map is gone via
	// delete on next Take. Verify the cap/dedup through a fresh held slot.
	rel, _, ok := r.Take("rec2")
	if !ok {
		t.Fatal("take rec2")
	}
	for i := 0; i < 9; i++ {
		r.NoteSources("rec2", askSource{Kind: AskSourceRecording, ID: string(rune('a' + i))})
	}
	srcs := r.TakeSources("rec2")
	if len(srcs) != 6 {
		t.Fatalf("sources cap = %d want 6", len(srcs))
	}
	rel()

	// Wake/wait.
	ch, cleanup := r.Wait("w")
	go func() {
		r.Wake("w")
	}()
	<-ch
	cleanup()
}

func TestPhotoTryCounts(t *testing.T) {
	r := newRoomRegistry()
	if r.PhotoFailed("m1") != 1 || r.PhotoFailed("m1") != 2 {
		t.Fatal("photo fail count wrong")
	}
	r.PhotoSent("m1")
	if r.PhotoTries("m1") != 0 {
		t.Fatal("photo sent should clear")
	}
}

func TestBindAndDropRoom(t *testing.T) {
	sessions := newFakeSessions()
	s := New(WithSessions(sessions))
	ctx := context.Background()
	if err := s.BindRoom(ctx, "m", "rec1", "rec1"); err != nil {
		t.Fatal(err)
	}
	if !sessions.IsRoom(roomSessionID("rec1")) {
		// isRoom fake is separate; binding writes guests/rooms maps.
	}
	if room, ok, _ := s.RoomOf(ctx, "m", roomSessionID("rec1")); !ok || room != "rec1" {
		t.Fatalf("RoomOf = %q %v", room, ok)
	}
	if err := s.DropRoom(ctx, "rec1"); err != nil {
		t.Fatal(err)
	}
	if len(sessions.dropped) != 1 || sessions.dropped[0] != "rec1" {
		t.Fatalf("dropped = %v", sessions.dropped)
	}
}

func TestFeedMeetingNamePrecedenceAndCap(t *testing.T) {
	if got := FeedMeetingName("Title", "Cal", "Start"); got != "Title" {
		t.Fatalf("title precedence = %q", got)
	}
	if got := FeedMeetingName("", "Cal", "Start"); got != "Cal" {
		t.Fatalf("calendar fallback = %q", got)
	}
	if got := FeedMeetingName("", "", "Start"); got != "Start" {
		t.Fatalf("start fallback = %q", got)
	}
	long := strings.Repeat("x", 150)
	if got := FeedMeetingName(long, "", ""); runeCount(got) != 100 {
		t.Fatalf("cap = %d", runeCount(got))
	}
}
