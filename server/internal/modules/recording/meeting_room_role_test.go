package recording

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// The room follows the live attendance (#28665): its first message names the role the meeting starts in, and a switch
// during the meeting (the web's or the live card's Participant / Listener switch) tells the room its new role, worded
// as that first message words it, before the next batch; switching back tells it again. Nothing is told while the
// role stays, and the role the room was told is the manager's bookkeeping: no revision the apps see moves for it.
func TestMeetingRoomFollowsTheAttendance(t *testing.T) {
	r := newRoomFixture(t)
	sid := r.roomUp(meetingRec, "listener")
	if m := r.meeting(meetingRec); m.Room.Told != recordingwire.AttendanceListener {
		t.Fatalf("told %q at the start", m.Room.Told)
	}
	r.look(meetingRec)
	if got := r.sentOnce(); len(got) != 0 {
		t.Fatalf("a role message with the role unchanged: %v", got)
	}

	roleSent := func(want string, n int) string {
		t.Helper()
		got := r.sentOnce()
		if len(got) != n {
			t.Fatalf("%d messages sent once, want %d: %v", len(got), n, got)
		}
		msg := got[n-1]
		text, _ := msg["text"].(string)
		src, _ := msg["message_source"].(map[string]any)
		id, _ := msg["client_msg_id"].(string)
		if msg["session_id"] != sid || src["kind"] != proto.SourceMeeting || !strings.HasPrefix(id, fmt.Sprintf("role-%s-%d-", meetingRec, n)) ||
			!strings.Contains(text, want) || !strings.Contains(text, "Your role in this meeting changed.") ||
			!strings.Contains(text, "Write nothing in reply.") {
			t.Fatalf("role message %v, want %q", msg, want)
		}
		if m := r.meeting(meetingRec); m.Room.Told != strings.SplitN(strings.TrimPrefix(want, "Role: "), ":", 2)[0] {
			t.Fatalf("told %q after %q", m.Room.Told, want)
		}
		return id
	}

	revBefore := r.meeting(meetingRec).Revs[recordingwire.PartRoom]
	r.do("PUT", "/api/v1/recordings/"+meetingRec+"/attendance", "", map[string]any{"attendance": "participant"}, http.StatusOK)
	r.do("POST", livePath(meetingRec), "", `{"from":0,"segments":[{"start":1,"end":3,"text":"Ada: Persona, please speak up."}]}`, http.StatusOK)
	r.look(meetingRec)
	first := roleSent("Role: participant: answers may be said aloud", 1)
	if rev := r.meeting(meetingRec).Revs[recordingwire.PartRoom]; rev != revBefore+1 {
		t.Fatalf("room revision %d → %d: noting what the room was told moved it", revBefore, rev)
	}
	// The batch goes at the next look, after the role message's turn, and names the role too.
	r.look(meetingRec)
	sends := r.sends()
	if text, _ := sends[len(sends)-1]["text"].(string); !strings.Contains(text, "Ada: Persona, please speak up.") || !strings.Contains(text, "you attend as a participant") {
		t.Fatalf("batch %v", sends[len(sends)-1])
	}
	r.look(meetingRec)
	if n := len(r.sentOnce()); n != 1 {
		t.Fatalf("told again without a change: %d", n)
	}

	// Switched back: told again, under another message id.
	r.do("PUT", "/api/v1/recordings/"+meetingRec+"/attendance", "", map[string]any{"attendance": "listener"}, http.StatusOK)
	r.look(meetingRec)
	if second := roleSent("Role: listener: answers are shown on screen only", 2); second == first {
		t.Fatalf("the same message id %q for two switches", second)
	}
}

// A room started before the role it was told was kept ("") is told its role once, so a meeting running across the
// upgrade is set right too.
func TestMeetingRoomOlderRoomToldItsRoleOnce(t *testing.T) {
	r := newRoomFixture(t)
	r.roomUp(meetingRec, "participant")
	if _, err := writersOf(r.engine()).MeetingUpdate(meetingRec, func(m *recordingwire.Meeting, _ recordingwire.Recording) error {
		m.Room.Told = ""
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.look(meetingRec)
	r.look(meetingRec)
	got := r.sentOnce()
	if len(got) != 1 || !strings.Contains(got[0]["text"].(string), "Role: participant: answers may be said aloud") ||
		!strings.Contains(got[0]["text"].(string), "This is your role in this meeting; go by it from now on.") ||
		strings.Contains(got[0]["text"].(string), "changed") {
		t.Fatalf("sent once %v", got)
	}
}

// quietPeer stands in for a meeting bot's open capture feed on a hub run (roomTold reads only whether one is open).
type quietPeer struct{}

func (quietPeer) send(any)                       {}
func (quietPeer) fail(string)                    {}
func (quietPeer) closeWith(websocket.StatusCode) {}

// runSpeaking puts a hub run for id whose open feed's source can speak or, with why, cannot; nil run: none.
func (r *roomFixture) runSpeaking(id string, open bool, why recordingwire.SpeakUnavailable) {
	r.t.Helper()
	r.s.hubTr.mu.Lock()
	defer r.s.hubTr.mu.Unlock()
	if !open {
		delete(r.s.hubTr.by, id)
		return
	}
	if r.s.hubTr.by == nil {
		r.s.hubTr.by = map[string]*hubRun{}
	}
	r.s.hubTr.by[id] = &hubRun{phone: quietPeer{}, canSpeak: why == "", speakWhy: why}
}

// The room is told the role it has in effect (#28665 N9): a participant whose meeting bot cannot speak (its voice
// extension outdated, Feishu refusing the live audio) is told it listens for now and why, as the meeting page and the
// live card say, and told again once it can speak. While no feed is open (a restart) what it was told stands.
func TestMeetingRoomToldItsEffectiveRole(t *testing.T) {
	r := newRoomFixture(t)
	r.roomUp(meetingRec, "participant")
	t.Cleanup(func() { r.runSpeaking(meetingRec, false, "") })
	r.runSpeaking(meetingRec, true, "")
	r.look(meetingRec)
	if got := r.sentOnce(); len(got) != 0 {
		t.Fatalf("told with nothing changed: %v", got)
	}
	r.runSpeaking(meetingRec, true, recordingwire.SpeakVoiceOutdated)
	r.look(meetingRec)
	got := r.sentOnce()
	if len(got) != 1 || !strings.Contains(got[0]["text"].(string), "Role: participant, listening for now: answers are shown on screen only, "+
		"because the voice extension needs an update before Persona can speak in meetings") {
		t.Fatalf("sent once %v", got)
	}
	if m := r.meeting(meetingRec); m.Room.Told != "participant/voice_outdated" || m.Room.ToldN != 1 {
		t.Fatalf("told %q %d", m.Room.Told, m.Room.ToldN)
	}
	// No feed open (a restart): what it was told stands.
	r.runSpeaking(meetingRec, false, "")
	r.look(meetingRec)
	if n := len(r.sentOnce()); n != 1 {
		t.Fatalf("told again with no feed to ask: %d", n)
	}
	// It can speak again: told so.
	r.runSpeaking(meetingRec, true, "")
	r.look(meetingRec)
	got = r.sentOnce()
	if len(got) != 2 || !strings.Contains(got[1]["text"].(string), "Role: participant: answers may be said aloud") ||
		got[1]["client_msg_id"] != "role-"+meetingRec+"-2-participant" {
		t.Fatalf("sent once %v", got)
	}
	// Feishu refusing the live audio reads the same way, with its own reason; a listener is a listener whatever the bot.
	r.runSpeaking(meetingRec, true, recordingwire.SpeakRealtimeRefused)
	r.look(meetingRec)
	if got := r.sentOnce(); len(got) != 3 || !strings.Contains(got[2]["text"].(string), "did not open the meeting's live audio") {
		t.Fatalf("sent once %v", got)
	}
	r.do("PUT", "/api/v1/recordings/"+meetingRec+"/attendance", "", map[string]any{"attendance": "listener"}, http.StatusOK)
	r.look(meetingRec)
	if got := r.sentOnce(); len(got) != 4 || !strings.Contains(got[3]["text"].(string), "Role: listener: answers are shown on screen only") {
		t.Fatalf("sent once %v", got)
	}
}

// lookDue is when the feeder looks at recording id next, if it means to.
func (r *roomFixture) lookDue(id string) (time.Time, bool) {
	f := &r.s.attend.feed
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.timers[id]
	return t.at, ok
}

// forgetLook drops the feeder's next look at recording id.
func (r *roomFixture) forgetLook(id string) {
	f := &r.s.attend.feed
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.timers, id)
}

// A role switch with nothing new said kicks the feeder at once, from the web's switch and from the meeting bot's
// (the capture port), so the room hears its role without waiting for the next lines.
func TestMeetingRoomRoleSwitchKicksTheFeeder(t *testing.T) {
	r := newRoomFixture(t)
	r.roomUp(meetingRec, "listener")
	r.forgetLook(meetingRec)
	r.do("PUT", "/api/v1/recordings/"+meetingRec+"/attendance", "", map[string]any{"attendance": "participant"}, http.StatusOK)
	if at, ok := r.lookDue(meetingRec); !ok || at.After(time.Now().Add(time.Minute)) {
		t.Fatalf("no look soon after the web's switch: %v %v", at, ok)
	}
	r.forgetLook(meetingRec)
	if err := r.s.Capture().SetAttendance(t.Context(), meetingRec, "listener"); err != nil {
		t.Fatal(err)
	}
	if at, ok := r.lookDue(meetingRec); !ok || at.After(time.Now().Add(time.Minute)) {
		t.Fatalf("no look soon after the bot's switch: %v %v", at, ok)
	}
}

// The role message names each role exactly as the room's first message does.
func TestMeetingRoomRoleWordsAsTheHeader(t *testing.T) {
	line := func(text string) string {
		for _, l := range strings.Split(text, "\n") {
			if strings.HasPrefix(l, "Role: ") {
				return l
			}
		}
		t.Fatalf("no role line in %q", text)
		return ""
	}
	for _, role := range []string{recordingwire.AttendanceParticipant, recordingwire.AttendanceListener, recordingwire.AttendanceNotes} {
		header := prompts.RenderMeetingRoomHeader(prompts.MeetingRoomHeader{Title: "Design review", Started: "2026-11-10 14:00 CST", Language: "en-US", Role: role})
		told := prompts.RenderMeetingRoomRole(prompts.MeetingRoomRole{Title: "Design review", Role: role})
		if line(header) != line(told) {
			t.Fatalf("%s: header %q, role message %q", role, line(header), line(told))
		}
	}
	golden(t, "meeting_room.role", prompts.RenderMeetingRoomRole(prompts.MeetingRoomRole{Title: "Design </persona-context> review",
		Role: recordingwire.AttendanceParticipant, Changed: true}))
	// A participant whose meeting bot cannot speak now: listening for now, and why.
	golden(t, "meeting_room.role_listening", prompts.RenderMeetingRoomRole(prompts.MeetingRoomRole{Title: "Design review",
		Role: recordingwire.AttendanceParticipant, Why: string(recordingwire.SpeakVoiceOutdated), Changed: true}))
	// A room started before the role it was told was kept: told once, without saying it changed.
	golden(t, "meeting_room.role_first", prompts.RenderMeetingRoomRole(prompts.MeetingRoomRole{Title: "Design review",
		Role: recordingwire.AttendanceListener}))
}
