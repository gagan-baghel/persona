package schedule

import (
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connector"
)

// Only a one-off waits: the app turning one into a repeat drops the wait.
func TestARepeatDropsItsWait(t *testing.T) {
	now := time.Now()
	task := Task{Prompt: "p", Repeat: RepeatInterval, EveryMinutes: 30, Enabled: true, WakeOn: &TaskWakeOn{Source: "larkx", Chat: "c1", Direct: true, Since: now}}
	if err := CheckTask(&task, now); err != nil || task.WakeOn != nil {
		t.Fatalf("checkTask: %v %+v", err, task.WakeOn)
	}
	once := Task{Prompt: "p", Repeat: RepeatOnce, At: now.Add(time.Hour), Enabled: true, WakeOn: &TaskWakeOn{Source: "larkx", Chat: "c1", Direct: true, Since: now}}
	if err := CheckTask(&once, now); err != nil || once.WakeOn == nil {
		t.Fatalf("a one-off keeps it: %v %+v", err, once.WakeOn)
	}
}

// What counts as a reply: someone else's message (one of from, by id or name), after the user's own message just
// before the wait was set, else after it was set; never one that woke an earlier wait, an event, a recall or the
// user's own.
func TestWakeOnReplies(t *testing.T) {
	since := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	w := &TaskWakeOn{Source: "larkx", Chat: "c1", From: []string{"u-sam", "alex kim"}, Since: since, Seen: []string{"seen"}}
	ids := func(ms []connector.ThreadMessage) []string {
		var out []string
		for _, m := range ms {
			out = append(out, m.ID)
		}
		return out
	}
	event := chatMsg("ev", "u-sam", "Sam", "", since.Add(time.Second))
	event.Event = true
	recalled := chatMsg("recalled", "u-sam", "Sam", "withdrawn text", since.Add(5500*time.Millisecond))
	recalled.Recalled = true // no Event: the explicit state alone must exclude it
	page := connector.ThreadPage{Messages: []connector.ThreadMessage{
		chatMsg("asked", "u-sam", "Sam", "can you check?", since.Add(-5*time.Minute)), // before the user's send
		myMsg("sent", "checking", since.Add(-30*time.Second)),                         // the send the wait is about
		chatMsg("quick", "u-sam", "Sam", "thanks!", since.Add(-10*time.Second)),       // answered before the wait was set
		chatMsg("other", "u-lee", "Lee", "me too", since.Add(5*time.Second)),          // not one of from
		event,
		recalled,
		chatMsg("seen", "u-sam", "Sam", "woke an earlier wait", since.Add(6*time.Second)),
		chatMsg("alex", "u-alex", "Alex Kim", "on it", since.Add(7*time.Second)), // by name, any case
		myMsg("again", "ok", since.Add(8*time.Second)),
		chatMsg("later", "u-sam", "Sam", "done", since.Add(9*time.Second)),
	}}
	if got := ids(w.Replies(page)); !slices.Equal(got, []string{"quick", "alex", "later"}) {
		t.Fatalf("replies = %v", got)
	}
	// The user's own message long before the wait is not the send it waits on: only what came after it was set.
	page.Messages[1].At = since.Add(-time.Hour)
	if got := ids(w.Replies(page)); !slices.Equal(got, []string{"alex", "later"}) {
		t.Fatalf("without the send just before it, replies = %v", got)
	}
	// A direct chat with no from counts anyone but the user; a group with none counts nobody.
	dm := &TaskWakeOn{Source: "larkx", Chat: "c1", Direct: true, Since: since}
	if got := ids(dm.Replies(page)); !slices.Equal(got, []string{"other", "seen", "alex", "later"}) {
		t.Fatalf("a direct chat's replies = %v", got)
	}
	if got := (&TaskWakeOn{Source: "larkx", Chat: "c1", Since: since}).Replies(page); len(got) != 0 {
		t.Fatalf("a group without from: %v", ids(got))
	}
}

func myMsg(id, text string, at time.Time) connector.ThreadMessage {
	m := chatMsg(id, "u-me", "Me", text, at)
	m.Mine = true
	return m
}
