//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// 待你回复 (#5096): which stopped agents wait on the user's answer, and the manager's one reminder of those the user
// looked at and left. The pure AwaitsReply/closeout tables live in fleetstate (awaits_closeout_test.go); this file
// keeps the root reminder wiring.

func TestReplyReminder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) { // the windows that see no reminder pass on the bubble's clock
		ft := newFleetTest(t)
		endFleetQueue(t, ft.s)
		ended := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)
		asks := func(id string) proto.Session {
			return proto.Session{SessionID: id, Title: "修登录", Cwd: "/code/app", Status: proto.StatusDone, UpdatedAt: ended,
				LastText: "改好了，要推到 beta 吗？", Asks: "要推到 beta 吗？"}
		}
		done := asks("s3")
		done.Asks, done.LastText = "", "改好了，测试都过了。很长很长……" // asks nothing
		ft.sessions("mac", asks("s1"), asks("s2"), done)
		ctx := context.Background()
		seenAgo := func(id string, ago time.Duration) {
			ft.s.markSeen(ctx, "mac", id)
			ft.s.fleet.mu.Lock()
			ft.s.fleet.seen[[2]string{"mac", id}] = time.Now().Add(-ago)
			ft.s.fleet.mu.Unlock()
		}
		// s1 was looked at long ago: the first look after a start takes it as reminded (no burst after a restart).
		seenAgo("s1", 40*time.Minute)
		seenAgo("s3", 40*time.Minute)
		ft.s.replyTick(time.Now(), replyAfter)
		if got := ft.pushesOf(assistantwire.NotifyReply, 1, 50*time.Millisecond); len(got) != 0 {
			t.Fatalf("first look pushed %d", len(got))
		}
		// s2 is looked at now: nothing before its 30 minutes, one reminder after them.
		seenAgo("s2", time.Minute)
		ft.s.replyTick(time.Now(), replyAfter)
		if got := ft.pushesOf(assistantwire.NotifyReply, 1, 50*time.Millisecond); len(got) != 0 {
			t.Fatalf("reminded before the time: %d", len(got))
		}
		seenAgo("s2", 31*time.Minute)
		ft.s.replyTick(time.Now(), replyAfter)
		got := ft.pushesOf(assistantwire.NotifyReply, 1, time.Second)
		if len(got) != 1 || got[0].SessionID != "s2" || got[0].Body != "要推到 beta 吗？" || got[0].DeviceID != "mac" {
			t.Fatalf("reminders = %+v, want one for s2 with its question", got)
		}
		if got[0].Title != "修登录 还在等你回复" {
			t.Fatalf("title = %q", got[0].Title)
		}

		// Once per question: also when its transcript was touched after the turn (UpdatedAt moved, the same words).
		ft.s.replyTick(time.Now(), replyAfter)
		touched := asks("s2")
		touched.UpdatedAt = ended.Add(30 * time.Second)
		ft.sessions("mac", asks("s1"), touched, done)
		seenAgo("s2", 31*time.Minute)
		ft.s.replyTick(time.Now(), replyAfter)
		if got := ft.pushesOf(assistantwire.NotifyReply, 2, 100*time.Millisecond); len(got) != 1 {
			t.Fatalf("reminded again: %d", len(got))
		}
		// Muted: no reminder, even of a new turn.
		s1 := asks("s1")
		s1.UpdatedAt = ended.Add(time.Minute)
		ft.sessions("mac", s1, asks("s2"), done)
		seenAgo("s1", 31*time.Minute)
		ft.s.fleet.mutesMu.Lock()
		ft.s.fleet.mutes = &Pins{Sessions: []string{"mac/s1"}}
		ft.s.fleet.mutesMu.Unlock()
		ft.s.replyTick(time.Now(), replyAfter)
		if got := ft.pushesOf(assistantwire.NotifyReply, 2, 100*time.Millisecond); len(got) != 1 {
			t.Fatalf("a muted agent was reminded of: %d", len(got))
		}
	})
}

func TestReplyReminderSwitch(t *testing.T) {
	off := false
	for _, c := range []struct {
		sw    TriageSwitches
		on    bool
		after time.Duration
	}{
		{TriageSwitches{}, true, 30 * time.Minute},
		{TriageSwitches{ReplyReminder: &off}, false, 30 * time.Minute},
		{TriageSwitches{ReplyReminderMinutes: 90}, true, 90 * time.Minute},
	} {
		if on, after := c.sw.replyOn(); on != c.on || after != c.after {
			t.Errorf("%+v: replyOn = %v %v", c.sw, on, after)
		}
	}
	// An app that does not know the switch leaves it as it was.
	s, _ := workService(t)
	if w := serve(s, "PUT", "/api/v1/agents/triage", `{"enabled":true,"reply_reminder":false,"reply_reminder_minutes":60}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := serve(s, "PUT", "/api/v1/agents/triage", `{"enabled":false}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	sw := s.triageSwitches(context.Background())
	if sw.ReplyReminder == nil || *sw.ReplyReminder || sw.ReplyReminderMinutes != 60 || sw.Enabled {
		t.Fatalf("switches = %+v", sw)
	}
}

// Turned off and on again, what waited meanwhile is not pushed at once; a session that worked and asks the same words
// again is a new question.
func TestReplyReminderAfterTheSwitchAndANewTurn(t *testing.T) {
	ft := newFleetTest(t)
	ended := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)
	q := proto.Session{SessionID: "s1", Title: "修登录", Cwd: "/code/app", Status: proto.StatusDone, UpdatedAt: ended,
		Asks: "要推到 beta 吗？", AsksRead: true}
	ft.sessions("mac", q)
	ctx := context.Background()
	seenAgo := func(ago time.Duration) {
		ft.s.markSeen(ctx, "mac", "s1")
		ft.s.fleet.mu.Lock()
		ft.s.fleet.seen[[2]string{"mac", "s1"}] = time.Now().Add(-ago)
		ft.s.fleet.mu.Unlock()
	}
	seenAgo(time.Minute)
	ft.s.replyTick(time.Now(), replyAfter) // primes
	ft.s.replyOff()
	seenAgo(40 * time.Minute)
	ft.s.replyTick(time.Now(), replyAfter) // on again: primes again
	if got := ft.pushesOf(assistantwire.NotifyReply, 1, 50*time.Millisecond); len(got) != 0 {
		t.Fatalf("turned on again, pushed %d at once", len(got))
	}
	// It works (the user answered), then asks the same words again in a new turn.
	w := q
	w.Status = proto.StatusWorking
	ft.sessions("mac", w)
	ft.s.replyTick(time.Now(), replyAfter)
	again := q
	again.UpdatedAt = time.Now().Add(-time.Hour).UTC()
	ft.sessions("mac", again)
	seenAgo(31 * time.Minute)
	ft.s.replyTick(time.Now(), replyAfter)
	if got := ft.pushesOf(assistantwire.NotifyReply, 1, time.Second); len(got) != 1 {
		t.Fatalf("the new turn's question was not reminded of: %d", len(got))
	}
}
