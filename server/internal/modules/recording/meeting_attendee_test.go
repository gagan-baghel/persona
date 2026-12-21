package recording

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// Which sessions never attend, which cannot take a batch now and which are busy, from the fields every client sees
// (docs/assistant/meeting-minutes.md "Feeding the attending session").
func TestAttendeeVerdict(t *testing.T) {
	ok := attendeeFacts{ours: true, online: true, found: true}
	chat := proto.Session{Assistant: true, Status: proto.StatusIdle, State: proto.StateIdle}
	agent := proto.Session{Status: proto.StatusDone, State: proto.StateUnread, PermissionMode: "acceptEdits"}
	with := func(s proto.Session, fn func(*proto.Session)) proto.Session { fn(&s); return s }
	facts := func(fn func(*attendeeFacts)) attendeeFacts { f := ok; fn(&f); return f }
	for _, c := range []struct {
		name string
		sess proto.Session
		f    attendeeFacts
		want string
	}{
		{"an idle Persona chat", chat, ok, ""},
		{"a done Agent", agent, ok, ""},
		{"a stopped Persona chat is resumed", with(chat, func(s *proto.Session) { s.Status, s.State = proto.StatusOffline, proto.StateOffline }), ok, ""},
		{"an interrupted Persona chat is resumed", with(chat, func(s *proto.Session) { s.Status = proto.StatusInterrupted }), ok, ""},

		{"another manager's computer", agent, facts(func(f *attendeeFacts) { f.ours = false }), attendeeNotAllowed},
		{"the health space", with(chat, func(s *proto.Session) { s.Space = SpaceHealth }), ok, attendeeNotAllowed},
		{"a Lark agent conversation", with(chat, func(s *proto.Session) { s.Origin = OriginLarkAgent }), ok, attendeeNotAllowed},
		{"a channel's conversation", with(chat, func(s *proto.Session) { s.Origin = OriginChannel }), ok, attendeeNotAllowed},
		{"an extension's conversation", with(chat, func(s *proto.Session) { s.Origin = OriginExtension }), ok, attendeeNotAllowed},
		{"the inbox's AI twin", with(chat, func(s *proto.Session) { s.Origin = OriginInbox }), ok, attendeeNotAllowed},
		{"opened by an extension", with(chat, func(s *proto.Session) { s.OpenedBy = "ext-example" }), ok, attendeeNotAllowed},
		{"a guest conversation", chat, facts(func(f *attendeeFacts) { f.guest = true }), attendeeNotAllowed},
		{"a task's own conversation may attend", with(chat, func(s *proto.Session) { s.Origin = OriginTask }), ok, ""},
		{"a chat that never asks", with(chat, func(s *proto.Session) { s.PermissionMode = proto.ModeBypass }), ok, attendeeNotAllowed},
		{"an Agent that never asks", with(agent, func(s *proto.Session) { s.PermissionMode = proto.ModeBypass }), ok, attendeeNotAllowed},
		{"not allowed before busy", with(agent, func(s *proto.Session) { s.PermissionMode, s.Status = proto.ModeBypass, proto.StatusWorking }), ok, attendeeNotAllowed},

		{"its computer offline", agent, facts(func(f *attendeeFacts) { f.online = false }), attendeeUnavailable},
		{"gone", agent, facts(func(f *attendeeFacts) { f.found = false }), attendeeUnavailable},
		{"a closed Agent is not resumed", with(agent, func(s *proto.Session) { s.Status, s.State = proto.StatusOffline, proto.StateOffline }), ok, attendeeUnavailable},
		{"an interrupted Agent", with(agent, func(s *proto.Session) { s.Status = proto.StatusInterrupted }), ok, attendeeUnavailable},
		{"an Agent that takes no messages", with(agent, func(s *proto.Session) { s.SourceKind, s.Capabilities = "codex_app", &proto.SessionCapabilities{} }), ok, attendeeUnavailable},
		{"a subagent", with(agent, func(s *proto.Session) { s.IsSubagent = true }), ok, attendeeUnavailable},
		{"where a chat comes from cannot be told", chat, facts(func(f *attendeeFacts) { f.unknown = true }), attendeeUnavailable},

		{"working", with(agent, func(s *proto.Session) { s.Status, s.State = proto.StatusWorking, proto.StateWorking }), ok, attendeeBusy},
		{"starting", with(chat, func(s *proto.Session) { s.Starting = true }), ok, attendeeBusy},
		{"waiting on a card", with(agent, func(s *proto.Session) { s.PendingInteractions = 1 }), ok, attendeeBusy},
		{"blocked on a dialog", with(agent, func(s *proto.Session) { s.Status, s.State = proto.StatusBlocked, proto.StateNeedsYou }), ok, attendeeBusy},
		{"background work", with(agent, func(s *proto.Session) { s.State, s.BackgroundWorking = proto.StateWorking, true }), ok, attendeeBusy},
		{"waiting for a usage limit", with(agent, func(s *proto.Session) { s.TurnErrorResumes = true }), ok, attendeeBusy},
		{"status unknown", with(agent, func(s *proto.Session) { s.Status = proto.StatusUnknown }), ok, attendeeBusy},
		{"a turn just ended", agent, facts(func(f *attendeeFacts) { f.settling = true }), attendeeBusy},
		{"a batch's turn under way", chat, facts(func(f *attendeeFacts) { f.running = true }), attendeeBusy},
	} {
		if got := attendeeVerdict(c.sess, c.f); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestAttendeeCheckForRefusesUnverifiedOrForeignMeetingRoom(t *testing.T) {
	r := newRoomFixture(t)
	sid := r.roomUp(meetingRec, "listener")

	// Verified own room is allowed for its own recording.
	if _, got := r.s.attendeeCheckFor(context.Background(), recordingwire.SessionRef{MachineID: "server", SessionID: sid}, time.Now(), meetingRec); got != "" {
		t.Fatalf("own verified room verdict = %q, want empty", got)
	}

	// Another meeting's room whose guest entry is missing on this machine (e.g., dropped or stored under a
	// pre-canonical machine id) must still be refused when checking for meetingRec.
	foreignSID := "room-foreign-session"
	otherRec := "22222222-2222-4222-8222-222222222222"
	r.s.originSet(context.Background(), "server", foreignSID, OriginMeeting, otherRec, "")
	r.f.mu.Lock()
	r.f.sessions["server"] = append(r.f.sessions["server"], proto.Session{
		SessionID: foreignSID,
		Assistant: true,
		Status:    proto.StatusIdle,
		State:     proto.StateIdle,
		Origin:    OriginMeeting,
	})
	r.f.mu.Unlock()
	if _, got := r.s.attendeeCheckFor(context.Background(), recordingwire.SessionRef{MachineID: "server", SessionID: foreignSID}, time.Now(), meetingRec); got != attendeeNotAllowed {
		t.Fatalf("foreign room without guest entry verdict = %q, want %q", got, attendeeNotAllowed)
	}

	// Even when the session claims OriginMeeting for meetingRec, dropping its guest entry means guest restrictions
	// are not verified; attendeeCheckFor must fail closed instead of allowing it.
	if err := r.s.guestDrop(context.Background(), sid); err != nil {
		t.Fatal(err)
	}
	if _, got := r.s.attendeeCheckFor(context.Background(), recordingwire.SessionRef{MachineID: "server", SessionID: sid}, time.Now(), meetingRec); got != attendeeNotAllowed {
		t.Fatalf("unverified room after guestDrop verdict = %q, want %q", got, attendeeNotAllowed)
	}
}
