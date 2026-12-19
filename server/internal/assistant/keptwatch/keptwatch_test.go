package keptwatch

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

var sent = time.Date(2026, 12, 3, 9, 30, 0, 0, time.UTC)

// A note keeps one line of the message's start and of the relay's reason, and saves and reads back whole.
func TestNoteClipsAndRoundTrips(t *testing.T) {
	n := NewNote(WakeRefused, "lead1", "worker", "Patrol", sent, sent.Add(LookBy), "hop\ncap", strings.Repeat("a", 200)+"\nz")
	if n.reason != "hop cap" || len([]rune(n.excerpt)) != excerptMax+1 || !strings.HasSuffix(n.excerpt, "…") {
		t.Fatalf("note = %+v", n)
	}
	raw, err := json.Marshal([]Note{n})
	if err != nil || !strings.Contains(string(raw), `"why":"wake_refused"`) || !strings.Contains(string(raw), `"from_title":"Patrol"`) {
		t.Fatalf("saved %s, %v", raw, err)
	}
	var back []Note
	if err := json.Unmarshal(raw, &back); err != nil || len(back) != 1 || back[0] != n {
		t.Fatalf("read back %+v, %v", back, err)
	}
	if n.Left() || !NewNote(Expired, "a", "b", "", sent, time.Time{}, "", "").Left() || !NewNote(Overflow, "a", "b", "", sent, time.Time{}, "", "").Left() {
		t.Fatal("Left names the wrong notes")
	}
	if to, d := n.UnreadEvent(); to != "lead1" || d["look_by"] != "2026-12-04T09:30:00Z" {
		t.Fatalf("unread event %s %v", to, d)
	}
}

// Past notesMax the oldest notes go.
func TestAddKeepsTheNewest(t *testing.T) {
	var notes []Note
	for i := range notesMax + 3 {
		notes = Add(notes, NewNote(Expired, "lead1", "worker", "", sent.Add(time.Duration(i)*time.Minute), time.Time{}, "", ""))
	}
	if len(notes) != notesMax || !notes[0].at.Equal(sent.Add(3*time.Minute)) {
		t.Fatalf("kept %d notes from %v", len(notes), notes[0].at)
	}
}

// Notes go to their senders, due messages to the receiver's custodian (else the sender), one notice per conversation
// in the order they first came, and nothing to the receiver itself.
func TestTellRoutesOneNoticePerConversation(t *testing.T) {
	notes := []Note{
		NewNote(Overflow, "lead1", "conv1", "Main", sent, time.Time{}, "", "The oldest update."),
		NewNote(WakeRefused, "lead2", "worker", "Worker", sent, sent.Add(LookBy), "hop cap", "Please rebase."),
		NewNote(Expired, "lead1", "lead1", "", sent, time.Time{}, "", "to itself"),
	}
	due := []Note{
		NewNote(Unread, "lead3", "worker", "Worker", sent, sent.Add(LookBy), "", "Component X is behind."),
		NewNote(Unread, "conv1", "lead2", "Lead", sent, sent.Add(LookBy), "", "For main itself."),
	}
	custodian := func(to string) string { return map[string]string{"lead3": "conv1", "conv1": "conv1"}[to] }
	title := func(to string) string { return map[string]string{"lead3": "Release"}[to] }
	type notice struct{ to, about, text string }
	var got []notice
	Tell(notes, due, time.UTC, "English", custodian, title, func(to, about, text string) { got = append(got, notice{to, about, text}) })
	if !slices.EqualFunc(got, []notice{{"conv1", "lead1", ""}, {"worker", "lead2", ""}, {"lead2", "conv1", ""}},
		func(a, b notice) bool { return a.to == b.to && a.about == b.about }) {
		t.Fatalf("notices %+v", got)
	}
	for i, want := range [][]string{{"The oldest update.", "Component X is behind.", "Release", "12-04 09:30"},
		{"Please rebase.", "hop cap"}, {"For main itself."}} {
		for _, w := range want {
			if !strings.Contains(got[i].text, w) {
				t.Errorf("notice to %s lacks %q:\n%s", got[i].to, w, got[i].text)
			}
		}
	}
}

func TestWatchedSendAndShouldNotifyUnread(t *testing.T) {
	due := sent.Add(LookBy)
	if WatchedSend("conversation_send", "conv-a", true) {
		t.Fatal("explicit wake:false (noWake) message must not be watched")
	}
	if ShouldNotifyUnread("conversation_send", "conv-a", true, due, false, due.Add(time.Minute)) {
		t.Fatal("explicit wake:false message must not notify unread even if lookBy is set and elapsed")
	}
	if !WatchedSend("conversation_send", "conv-a", false) {
		t.Fatal("wake-intended conversation_send must be watched")
	}
	if WatchedSend("external_quiet_note", "conv-a", false) || WatchedSend("conversation_send", "", false) {
		t.Fatal("non-conversation_send or empty-sender message must not be watched")
	}
	if ShouldNotifyUnread("conversation_send", "conv-a", false, due, false, due.Add(-time.Second)) {
		t.Fatal("must not notify before lookBy")
	}
	if !ShouldNotifyUnread("conversation_send", "conv-a", false, due, false, due) {
		t.Fatal("must notify at exact lookBy boundary for wake-intended message")
	}
	if !ShouldNotifyUnread("conversation_send", "conv-a", false, due, false, due.Add(time.Hour)) {
		t.Fatal("must notify past lookBy for wake-intended message")
	}
	if ShouldNotifyUnread("conversation_send", "conv-a", false, due, true, due.Add(time.Hour)) {
		t.Fatal("must not notify again after lookByTold is true")
	}
	if ShouldNotifyUnread("conversation_send", "conv-a", false, time.Time{}, false, due.Add(time.Hour)) {
		t.Fatal("must not notify when lookBy is zero")
	}
}
