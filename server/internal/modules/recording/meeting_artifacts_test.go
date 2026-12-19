package recording

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/modules/recording/writers"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

func makeTinyArtifactPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			img.Set(x, y, color.RGBA{R: 40, G: 120, B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func artifactSendsOf(r *roomFixture) []map[string]any {
	var out []map[string]any
	for _, m := range r.sentOnce() {
		if id, _ := m["client_msg_id"].(string); strings.HasPrefix(id, "artifact-") {
			out = append(out, m)
		}
	}
	return out
}

// Shared meeting artifacts (magic-share docs and chat images) kick the room feeder promptly,
// deliver on arrival, coalesce rapid repeat content updates within ArtifactRoomCoalesceWindow,
// and deliver again once the coalesce window elapses.
func TestRoomArtifactsDeliveredOnArriveAndUpdate(t *testing.T) {
	r := newRoomFixture(t)
	r.roomUp(meetingRec, recordingwire.AttendanceParticipant)

	capPort := r.s.Capture()
	ctx := context.Background()
	now := time.Now().UTC()

	// 1. Magic-share doc arrives with title + URL + initial text and kicks the room promptly.
	r.forgetLook(meetingRec)
	art, material, err := capPort.UpsertArtifact(ctx, meetingRec, recordingwire.ArtifactUpsert{
		ID:       "share:s1",
		Kind:     recordingwire.ArtifactDoc,
		Source:   recordingwire.ArtifactSourceMagicShare,
		At:       120,
		SharedAt: now,
		Sharer:   "Alex",
		ShareID:  "s1",
		Title:    "Q3 Architecture Review",
		URL:      "https://docs.example.com/docx/arch001",
		Content:  "Section 1: move ingestion to streaming.",
	})
	if err != nil || !material || art.N != 1 {
		t.Fatalf("UpsertArtifact(1): art=%+v material=%v err=%v", art, material, err)
	}
	if at, ok := r.lookDue(meetingRec); !ok || at.After(time.Now().Add(time.Minute)) {
		t.Fatalf("material artifact upsert did not kick the room feeder promptly: at=%v ok=%v", at, ok)
	}

	r.look(meetingRec)
	sends := artifactSendsOf(r)
	if len(sends) != 1 {
		t.Fatalf("expected 1 artifact room message for v1, got %d: %+v", len(sends), sends)
	}
	if sends[0]["client_msg_id"] != "artifact-1-v1" {
		t.Fatalf("client_msg_id = %v, want artifact-1-v1", sends[0]["client_msg_id"])
	}
	text1, _ := sends[0]["text"].(string)
	if !strings.Contains(text1, "Q3 Architecture Review") || !strings.Contains(text1, "Section 1: move ingestion to streaming.") {
		t.Fatalf("artifact v1 message missing content:\n%s", text1)
	}

	// Second look with no update sends nothing more.
	r.look(meetingRec)
	if got := artifactSendsOf(r); len(got) != 1 {
		t.Fatalf("unexpected duplicate artifact delivery: %+v", got)
	}

	// 2a. Rapid content updates within ArtifactRoomCoalesceWindow update stored content
	// (readable via meeting_artifacts) without spawning an immediate second room turn, schedule the next
	// look no later than the coalesce window's end, merge multiple edits inside the window, and deliver
	// the newest version once the window elapses.
	prevCoalesce := writers.ArtifactRoomCoalesceWindow
	writers.ArtifactRoomCoalesceWindow = 120 * time.Millisecond
	t.Cleanup(func() { writers.ArtifactRoomCoalesceWindow = prevCoalesce })

	// Reset LastRoomQueuedAt via an uncoalesced window first by waiting briefly past v1's LastRoomQueuedAt?
	// v1 was just queued right now, so v2 lands inside the 120 ms coalesce window.
	_, material, err = capPort.UpsertArtifact(ctx, meetingRec, recordingwire.ArtifactUpsert{
		ID:      "share:s1",
		Kind:    recordingwire.ArtifactDoc,
		Source:  recordingwire.ArtifactSourceMagicShare,
		ShareID: "s1",
		Content: "Section 1: move ingestion to streaming.\nSection 1b: interim edit.",
	})
	if err != nil || !material {
		t.Fatalf("UpsertArtifact(v2 coalesced): material=%v err=%v", material, err)
	}
	t0 := time.Now()
	nextLook := r.look(meetingRec)
	if got := artifactSendsOf(r); len(got) != 1 {
		t.Fatalf("rapid repeat update should coalesce within window, got %d sends", len(got))
	}
	if nextLook.IsZero() || nextLook.After(t0.Add(writers.ArtifactRoomCoalesceWindow+50*time.Millisecond)) {
		t.Fatalf("nextLook = %v (in %v), want scheduled no later than coalesce window end (%v)", nextLook, nextLook.Sub(t0), writers.ArtifactRoomCoalesceWindow)
	}
	if full := r.s.RoomToolCall(ctx, meetingRec, toolMeetingArtifacts, json.RawMessage(`{"n":1}`)); !strings.Contains(full.Content[0].Text, "interim edit") {
		t.Fatalf("stored content did not update during coalesce window: %+v", full)
	}

	// A third edit inside the same window merges into the pending delivery.
	_, material, err = capPort.UpsertArtifact(ctx, meetingRec, recordingwire.ArtifactUpsert{
		ID:      "share:s1",
		Kind:    recordingwire.ArtifactDoc,
		Source:  recordingwire.ArtifactSourceMagicShare,
		ShareID: "s1",
		Content: "Section 1: move ingestion to streaming.\nSection 1c: merged edit.",
	})
	if err != nil || !material {
		t.Fatalf("UpsertArtifact(v3 coalesced): material=%v err=%v", material, err)
	}

	// 2b. Once the real coalesce window elapses with NO further edit, the coalesced update MUST deliver once.
	waitTimer := time.NewTimer(writers.ArtifactRoomCoalesceWindow + 40*time.Millisecond)
	<-waitTimer.C
	r.look(meetingRec)
	sends = artifactSendsOf(r)
	if len(sends) != 2 || sends[1]["client_msg_id"] != "artifact-1-v3" {
		t.Fatalf("expected coalesced artifact-1-v3 delivery once window elapsed, got %+v", sends)
	}
	text2, _ := sends[1]["text"].(string)
	if !strings.Contains(text2, "Section 1c: merged edit.") {
		t.Fatalf("artifact v3 message missing merged coalesced text:\n%s", text2)
	}
	// A further look sends nothing more.
	r.look(meetingRec)
	if got := artifactSendsOf(r); len(got) != 2 {
		t.Fatalf("unexpected duplicate delivery after coalesce window: %+v", got)
	}

	// 2c. A subsequent material update after the window delivers cleanly as v4.
	writers.ArtifactRoomCoalesceWindow = 0
	_, material, err = capPort.UpsertArtifact(ctx, meetingRec, recordingwire.ArtifactUpsert{
		ID:      "share:s1",
		Kind:    recordingwire.ArtifactDoc,
		Source:  recordingwire.ArtifactSourceMagicShare,
		ShareID: "s1",
		Content: "Section 1: move ingestion to streaming.\nSection 2: cutover Friday.",
	})
	if err != nil || !material {
		t.Fatalf("UpsertArtifact(v4): material=%v err=%v", material, err)
	}
	r.look(meetingRec)
	sends = artifactSendsOf(r)
	if len(sends) != 3 || sends[2]["client_msg_id"] != "artifact-1-v4" {
		t.Fatalf("expected artifact-1-v4 delivery, got %+v", sends)
	}
	text3, _ := sends[2]["text"].(string)
	if !strings.Contains(text3, "Section 2: cutover Friday.") {
		t.Fatalf("artifact v4 message missing updated text:\n%s", text3)
	}

	// 3. Chat image artifact delivers with image attachment.
	_, material, err = capPort.UpsertArtifact(ctx, meetingRec, recordingwire.ArtifactUpsert{
		ID:        "chat_img:m1:k1",
		Kind:      recordingwire.ArtifactImage,
		Source:    recordingwire.ArtifactSourceChat,
		At:        180,
		SharedAt:  now.Add(time.Minute),
		Sharer:    "Bo",
		Title:     "Latency Graph",
		ImageData: makeTinyArtifactPNG(t),
	})
	if err != nil || !material {
		t.Fatalf("UpsertArtifact(image): material=%v err=%v", material, err)
	}
	r.look(meetingRec)
	sends = artifactSendsOf(r)
	if len(sends) != 4 || sends[3]["client_msg_id"] != "artifact-2-v1" {
		t.Fatalf("expected artifact-2-v1 delivery, got %+v", sends)
	}
	if imgs, _ := sends[3]["images"].([]any); len(imgs) != 1 {
		t.Fatalf("expected 1 image attachment on chat image artifact, got %#v", sends[3]["images"])
	}
}

func TestMeetingRoomStartToolNamesNegotiation(t *testing.T) {
	work := []recordingwire.RoomWorkTool{
		{Name: "kb_search", Legacy: true},
		{Name: "kb_list"},
		{Name: "kb_get"},
		{Name: "phone_calendar_events", Legacy: true},
		{Name: "phone_calendar_create_event", Write: true},
	}
	legacy := meetingRoomStartToolNames(0, work)
	if len(legacy) != meetingRoomLegacyMaxTools {
		t.Fatalf("legacy tools count = %d (%v), want %d", len(legacy), legacy, meetingRoomLegacyMaxTools)
	}
	full := meetingRoomStartToolNames(24, work)
	if len(full) != len(meetingRoomToolNames())+len(work) {
		t.Fatalf("full tools count = %d (%v), want %d", len(full), full, len(meetingRoomToolNames())+len(work))
	}
	// When maxTools is between 8 and len(full), write tools are dropped first before any read-only tool.
	capped := meetingRoomStartToolNames(len(full)-1, work)
	if len(capped) != len(full)-1 || slices.Contains(capped, "phone_calendar_create_event") {
		t.Fatalf("capped tools = %v, want phone_calendar_create_event dropped first", capped)
	}
}

func TestMeetingRoomWebReadTogglePassedToNode(t *testing.T) {
	// Fake node advertises web_read:true so both default (off) and opt-in (on) paths exercise the hub setting.
	enableNodeWebRead := func(r *roomFixture) {
		r.f.mu.Lock()
		orig := r.f.nodes[DeviceAssistantGuestPrepare]
		r.f.nodes[DeviceAssistantGuestPrepare] = func(dev string, params json.RawMessage) (any, error) {
			out, err := orig(dev, params)
			if err != nil {
				return out, err
			}
			m := out.(map[string]any)
			m["web_read"] = true
			return m, nil
		}
		r.f.mu.Unlock()
	}

	// 1. Older node (does not advertise web_read) with MeetingRoomWebRead=true: hub sends guest.web_read=false
	// and CLAUDE.md promises neither web search nor web fetch.
	rOld := newRoomFixture(t)
	rOld.s.set.MeetingRoomWebRead = true
	rOld.roomUp(meetingRec, recordingwire.AttendanceParticipant)
	sendsOld := rOld.sends()
	if len(sendsOld) != 1 {
		t.Fatalf("older node sends = %d, want 1", len(sendsOld))
	}
	guestOld, _ := sendsOld[0]["guest"].(map[string]any)
	if guestOld["web_read"] != false {
		t.Fatalf("guest.web_read (older node, setting on) = %v, want false", guestOld["web_read"])
	}
	mdOld, _ := rOld.prepared[len(rOld.prepared)-1]["claude_md"].(string)
	if strings.Contains(mdOld, "web search") || strings.Contains(mdOld, "web fetch") {
		t.Fatalf("older node CLAUDE.md should not promise web tools:\n%s", mdOld)
	}

	// 2. Default (MeetingRoomWebRead unset/false) on capable node: hub sends guest.web_read=false
	// and CLAUDE.md promises web search only (not web fetch).
	rOff := newRoomFixture(t)
	enableNodeWebRead(rOff)
	rOff.roomUp(meetingRec, recordingwire.AttendanceParticipant)
	sendsOff := rOff.sends()
	if len(sendsOff) != 1 {
		t.Fatalf("default sends = %d, want 1", len(sendsOff))
	}
	guestOff, _ := sendsOff[0]["guest"].(map[string]any)
	if guestOff["web_read"] != false {
		t.Fatalf("guest.web_read (default off) = %v, want false", guestOff["web_read"])
	}
	mdOff, _ := rOff.prepared[len(rOff.prepared)-1]["claude_md"].(string)
	if !strings.Contains(mdOff, "web search looks up") || strings.Contains(mdOff, "web fetch") {
		t.Fatalf("default off CLAUDE.md should mention web search only:\n%s", mdOff)
	}

	// 3. Opt-in (MeetingRoomWebRead=true) on capable node: hub sends guest.web_read=true
	// and CLAUDE.md promises web search and web fetch.
	rOn := newRoomFixture(t)
	enableNodeWebRead(rOn)
	rOn.s.set.MeetingRoomWebRead = true
	rOn.roomUp(meetingRec, recordingwire.AttendanceParticipant)
	sendsOn := rOn.sends()
	if len(sendsOn) != 1 {
		t.Fatalf("opt-in sends = %d, want 1", len(sendsOn))
	}
	guestOn, _ := sendsOn[0]["guest"].(map[string]any)
	if guestOn["web_read"] != true {
		t.Fatalf("guest.web_read (opt-in on) = %v, want true", guestOn["web_read"])
	}
	mdOn, _ := rOn.prepared[len(rOn.prepared)-1]["claude_md"].(string)
	if !strings.Contains(mdOn, "web search and web fetch") {
		t.Fatalf("opt-in on CLAUDE.md should mention web search and web fetch:\n%s", mdOn)
	}
}
