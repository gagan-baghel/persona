package lark

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/channel"
)

const (
	forwardNoteParentID  = "om_forward"
	shortForwardNoteWait = 50 * time.Millisecond
	forwardNoteHistory   = `{"items":[
		{"message_id":"om_forward","msg_type":"merge_forward"},
		{"message_id":"om_room","upper_message_id":"om_forward","msg_type":"text","create_time":"100000",
			"body":{"content":"{\"text\":\"Book the room\"}"}},
		{"message_id":"om_agenda","upper_message_id":"om_forward","msg_type":"text","create_time":"101000",
			"body":{"content":"{\"text\":\"Send the agenda\"}"}},
		{"message_id":"om_image","upper_message_id":"om_forward","msg_type":"image","create_time":"102000",
			"body":{"content":"{\"image_key\":\"img_example\"}"}}
	]}`
)

func newForwardNoteService(t *testing.T, wait time.Duration, readback string) (*Service, *fakeHub) {
	t.Helper()
	f := newFakeHub()
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		return FeishuStatus{Ready: true, Enabled: true, Owner: "ou_owner", Chats: []string{testChat},
			Features: FeishuFeatures{Main: true, Cards: true}}, nil
	})
	f.answerApp(AppFeishu, FeishuMessages, func(json.RawMessage) (any, error) {
		return json.RawMessage(readback), nil
	})
	f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
		return map[string]string{"message_id": "om_answer"}, nil
	})
	s := newTestService(t, f)
	s.setLarkTiming("forward_note_wait", wait)
	s.ch().hello.Locale = "en"
	s.ch().main = "main"
	return s, f
}

func queueFeishuForwardNoteEvent(t *testing.T, s *Service, id, parent, kind, content string) {
	t.Helper()
	var ev botcard.MessageEvent
	ev.Sender.SenderType, ev.Sender.SenderID.OpenID = "user", "ou_owner"
	ev.Message.ChatID, ev.Message.ChatType = testChat, "p2p"
	ev.Message.MessageID, ev.Message.ParentID = id, parent
	ev.Message.MessageType, ev.Message.Content = kind, content
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.chat().FeishuMessage(ctx, FeishuMessage{Event: raw}); err != nil {
		t.Fatalf("feishu.message %s: %v", id, err)
	}
}

func queueFeishuForward(t *testing.T, s *Service) {
	t.Helper()
	queueFeishuForwardNoteEvent(t, s, forwardNoteParentID, "", "merge_forward", `{"content":"Merged and Forwarded Message"}`)
}

// Each caller runs inside synctest, so the elapsed time measures the timer without wall-clock scheduling delays.
func waitForForwardNoteTurns(t *testing.T, s *Service, wantElapsed time.Duration) {
	t.Helper()
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.layer.Wait(ctx); err != nil {
		t.Fatalf("waiting for Feishu turns: %v", err)
	}
	if elapsed := time.Since(started); elapsed != wantElapsed {
		t.Fatalf("Feishu turns took %v, want %v", elapsed, wantElapsed)
	}
}

func requireFeishuStartedRuns(t *testing.T, s *Service, wantIDs ...string) []startedRun {
	t.Helper()
	runs := s.ch().started
	if len(runs) != len(wantIDs) {
		t.Fatalf("runs %+v, want message IDs %v", runs, wantIDs)
	}
	for i, id := range wantIDs {
		if runs[i].messageID != id {
			t.Fatalf("run %d is for %q, want %q", i, runs[i].messageID, id)
		}
	}
	return runs
}

func requireSilentFeishuForward(t *testing.T, s *Service, f *fakeHub) {
	t.Helper()
	requireFeishuStartedRuns(t, s)
	for _, method := range []string{FeishuReact, FeishuText, FeishuPost, FeishuMessages} {
		if calls := f.appParams(AppFeishu, method); len(calls) != 0 {
			t.Errorf("unexpected %s calls: %v", method, calls)
		}
	}
}

func requireFeishuForwardText(t *testing.T, text string) {
	t.Helper()
	for _, want := range []string{"Book the room\n", "Send the agenda\n", "[image]"} {
		if !strings.Contains(text, want) {
			t.Errorf("forward lacks %q: %s", want, text)
		}
	}
	if strings.Contains(text, "[merge_forward]") || strings.Contains(text, forwardNoteParentID) {
		t.Errorf("forward appeared as a quote: %s", text)
	}
}

func TestFeishuForwardWithNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, f := newForwardNoteService(t, 30*time.Second, forwardNoteHistory)
		queueFeishuForward(t, s)
		synctest.Wait() // The forward is still waiting when the note arrives.
		requireSilentFeishuForward(t, s, f)

		queueFeishuForwardNoteEvent(t, s, "om_note", forwardNoteParentID, "text", `{"text":"<p>请总结</p><p>并列出待办</p>"}`) // i18n-ignore: owner input fixture
		waitForForwardNoteTurns(t, s, 0)
		run := requireFeishuStartedRuns(t, s, "om_note")[0]
		requireFeishuForwardText(t, run.text)
		if stripContext(run.text) != "请总结\n并列出待办" || strings.Contains(run.text, "<p>") || run.probe != "请总结" { // i18n-ignore: owner input fixture
			t.Errorf("note text %q, probe %q", run.text, run.probe)
		}
		if reacts := f.appParams(AppFeishu, FeishuReact); len(reacts) != 1 || reacts[0]["message_id"] != "om_note" {
			t.Errorf("reactions %v", reacts)
		}
		if notes := f.appParams(AppFeishu, FeishuText); len(notes) != 0 {
			t.Errorf("bot notes %v", notes)
		}
		if reads := f.appParams(AppFeishu, FeishuMessages); len(reads) != 1 || reads[0]["message_id"] != forwardNoteParentID {
			t.Errorf("forward reads %v", reads)
		}
	})
}

func TestFeishuForwardWithoutNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newForwardNoteService(t, shortForwardNoteWait, forwardNoteHistory)
		queueFeishuForward(t, s)
		waitForForwardNoteTurns(t, s, shortForwardNoteWait)
		requireFeishuForwardText(t, requireFeishuStartedRuns(t, s, forwardNoteParentID)[0].text)
	})
}

func TestFeishuForwardWithLateNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, f := newForwardNoteService(t, shortForwardNoteWait, forwardNoteHistory)
		queueFeishuForward(t, s)
		waitForForwardNoteTurns(t, s, shortForwardNoteWait)
		started := requireFeishuStartedRuns(t, s, forwardNoteParentID)[0]
		// StartRun records the handoff. Use the fake's channel lifecycle to finish it before delivering the reply.
		forward := &channel.Run{ID: "fb_om_forward", Channel: channel.Feishu, ReplyTo: started.messageID,
			MachineID: started.rt.Machine, SessionID: started.rt.Session.SessionID, Label: started.rt.Label, Started: time.Now()}
		s.startChannelRun(forward)
		s.finishChannelRun(forward, &channel.Result{Answer: "A standalone summary.", End: channel.EndDone})
		if run, _ := s.channelRunByID(forward.ID); run != nil {
			t.Fatalf("forward is still being answered: %+v", run)
		}
		if posts := f.appParams(AppFeishu, FeishuPost); len(posts) != 1 || posts[0]["reply_to"] != forwardNoteParentID {
			t.Fatalf("standalone answer was not posted: %v", posts)
		}

		const request = "Please list the action items. <p>Keep this tag.</p>"
		queueFeishuForwardNoteEvent(t, s, "om_note", forwardNoteParentID, "text", `{"text":"`+request+`"}`)
		waitForForwardNoteTurns(t, s, 0)
		run := requireFeishuStartedRuns(t, s, forwardNoteParentID, "om_note")[1]
		requireFeishuForwardText(t, run.text)
		if stripContext(run.text) != request {
			t.Errorf("late note text %q", run.text)
		}
	})
}

func TestFeishuForwardWithNonNoteReply(t *testing.T) {
	for _, tc := range []struct {
		name, kind, content string
		wantPosts           int
	}{
		{name: "sticker", kind: "sticker", content: `{"file_key":"f1"}`},
		{name: "command", kind: "text", content: `{"text":"/help"}`, wantPosts: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, f := newForwardNoteService(t, shortForwardNoteWait, forwardNoteHistory)
				queueFeishuForward(t, s)
				queueFeishuForwardNoteEvent(t, s, "om_reply", forwardNoteParentID, tc.kind, tc.content)
				waitForForwardNoteTurns(t, s, 0) // it is not the note, so none is coming
				requireFeishuForwardText(t, requireFeishuStartedRuns(t, s, forwardNoteParentID)[0].text)
				if reacts := f.appParams(AppFeishu, FeishuReact); len(reacts) != 1 || reacts[0]["message_id"] != forwardNoteParentID {
					t.Errorf("reactions %v", reacts)
				}
				if posts := f.appParams(AppFeishu, FeishuPost); len(posts) != tc.wantPosts ||
					(len(posts) > 0 && posts[0]["reply_to"] != "om_reply") {
					t.Errorf("bot cards %v", posts)
				}
				if notes := f.appParams(AppFeishu, FeishuText); len(notes) != 0 {
					t.Errorf("bot notes %v", notes)
				}
			})
		})
	}
}

func TestFeishuRecalledForwardDoesNotWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, f := newForwardNoteService(t, 30*time.Second, forwardNoteHistory)
		s.layer.Recalled(FeishuRecalled{MessageID: forwardNoteParentID})
		queueFeishuForward(t, s)
		waitForForwardNoteTurns(t, s, 0)
		requireSilentFeishuForward(t, s, f)
	})
}

func TestFeishuOrdinaryQuoteKeepsParagraphs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const history = `{"items":[{"message_id":"om_parent","msg_type":"text",
			"body":{"content":"{\"text\":\"Original message\"}"}}]}`
		s, _ := newForwardNoteService(t, shortForwardNoteWait, history)
		const reply = "<p>Keep these tags</p>"
		queueFeishuForwardNoteEvent(t, s, "om_reply", "om_parent", "text", `{"text":"`+reply+`"}`)
		waitForForwardNoteTurns(t, s, 0)
		run := requireFeishuStartedRuns(t, s, "om_reply")[0]
		if stripContext(run.text) != reply || !strings.Contains(run.text, "om_parent") || !strings.Contains(run.text, "Original message") {
			t.Errorf("ordinary reply text %q", run.text)
		}
	})
}

// Any other message of the chat ends the wait: the forward is answered at once, and the message after it, in order.
func TestFeishuForwardReleasedByAnotherMessage(t *testing.T) {
	for _, tc := range []struct{ name, parent string }{{name: "message"}, {name: "reply to another message", parent: "om_other_parent"}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, _ := newForwardNoteService(t, 30*time.Second, forwardNoteHistory)
				queueFeishuForward(t, s)
				synctest.Wait()
				queueFeishuForwardNoteEvent(t, s, "om_other", tc.parent, "text", `{"text":"Something else"}`)
				waitForForwardNoteTurns(t, s, 0)
				runs := requireFeishuStartedRuns(t, s, forwardNoteParentID, "om_other")
				requireFeishuForwardText(t, runs[0].text)
			})
		})
	}
}

func TestFeishuForwardReleasedByMenu(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, f := newForwardNoteService(t, 30*time.Second, forwardNoteHistory)
		queueFeishuForward(t, s)
		synctest.Wait()
		if err := s.chat().FeishuMenu(t.Context(), FeishuMenu{Key: "help", EventID: "ev_help"}); err != nil {
			t.Fatal(err)
		}
		waitForForwardNoteTurns(t, s, 0)
		requireFeishuStartedRuns(t, s, forwardNoteParentID)
		if posts := f.appParams(AppFeishu, FeishuPost); len(posts) != 1 {
			t.Errorf("the menu's answer %v", posts)
		}
	})
}

// Two forwards in a row, each with its note, are two runs: each note goes with its own forward.
func TestFeishuForwardsEachWithTheirNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newForwardNoteService(t, 30*time.Second, forwardNoteHistory)
		queueFeishuForward(t, s)
		queueFeishuForwardNoteEvent(t, s, "om_note", forwardNoteParentID, "text", `{"text":"First"}`)
		queueFeishuForwardNoteEvent(t, s, "om_forward_2", "", "merge_forward", `{}`)
		queueFeishuForwardNoteEvent(t, s, "om_note_2", "om_forward_2", "text", `{"text":"Second"}`)
		waitForForwardNoteTurns(t, s, 0)
		requireFeishuStartedRuns(t, s, "om_note", "om_note_2")
	})
}

// The note's event can be delivered before the forward's: its run has the history already.
func TestFeishuForwardAfterItsNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newForwardNoteService(t, 30*time.Second, forwardNoteHistory)
		queueFeishuForwardNoteEvent(t, s, "om_note", forwardNoteParentID, "text", `{"text":"Please summarize"}`)
		queueFeishuForward(t, s)
		waitForForwardNoteTurns(t, s, 0)
		requireFeishuForwardText(t, requireFeishuStartedRuns(t, s, "om_note")[0].text)
	})
}

// A note recalled before the forward's turn carries nothing: the forward, still in the chat, is answered itself.
func TestFeishuForwardWithRecalledNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newForwardNoteService(t, 30*time.Second, forwardNoteHistory)
		before := s.chat().takeFeishuTurn() // a message still being handled
		queueFeishuForward(t, s)
		queueFeishuForwardNoteEvent(t, s, "om_note", forwardNoteParentID, "text", `{"text":"Please summarize"}`)
		s.layer.Recalled(FeishuRecalled{MessageID: "om_note"})
		before.pass()
		waitForForwardNoteTurns(t, s, 0)
		requireFeishuForwardText(t, requireFeishuStartedRuns(t, s, forwardNoteParentID)[0].text)
	})
}

func TestFeishuForwardRecalledWhileWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, f := newForwardNoteService(t, 30*time.Second, forwardNoteHistory)
		queueFeishuForward(t, s)
		synctest.Wait()
		s.layer.Recalled(FeishuRecalled{MessageID: forwardNoteParentID})
		waitForForwardNoteTurns(t, s, 0)
		requireSilentFeishuForward(t, s, f)
		requireStoredForwards(t, s)
	})
}

// The forward's own run was given up for the note's, so the note says when the history could not be read.
func TestFeishuForwardUnreadableForItsNote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, f := newForwardNoteService(t, 30*time.Second, forwardNoteHistory)
		f.answerApp(AppFeishu, FeishuMessages, func(json.RawMessage) (any, error) { return nil, errors.New("rate limited") })
		queueFeishuForward(t, s)
		queueFeishuForwardNoteEvent(t, s, "om_note", forwardNoteParentID, "text", `{"text":"Please summarize"}`)
		waitForForwardNoteTurns(t, s, 0)
		run := requireFeishuStartedRuns(t, s, "om_note")[0]
		if !strings.Contains(run.text, "rate limited") || stripContext(run.text) != "Please summarize" {
			t.Errorf("note text %q", run.text)
		}
	})
}

func requireStoredForwards(t *testing.T, s *Service, wantIDs ...string) {
	t.Helper()
	var st botState
	if _, err := s.Setting(t.Context(), botStateKey, &st); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, ev := range st.Forwards {
		ids = append(ids, ev.Message.MessageID)
	}
	if !slices.Equal(ids, wantIDs) {
		t.Fatalf("forwards kept %v, want %v", ids, wantIDs)
	}
}

// stopWithWaitingForward is the assistant stopped while a forward waits, and the one started after it on its state.
func stopWithWaitingForward(t *testing.T) *Service {
	t.Helper()
	s, f := newForwardNoteService(t, 30*time.Second, forwardNoteHistory)
	ctx, stop := context.WithCancel(s.ctx)
	s.ctx = ctx
	queueFeishuForward(t, s)
	synctest.Wait()
	stop()
	waitForForwardNoteTurns(t, s, 0) // the stop does not wait for the window
	requireSilentFeishuForward(t, s, f)
	requireStoredForwards(t, s, forwardNoteParentID)

	next, _ := newForwardNoteService(t, shortForwardNoteWait, forwardNoteHistory)
	next.ch().settings = s.ch().settings
	return next
}

func TestFeishuForwardWaitingAtStopIsAnsweredAfterRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := stopWithWaitingForward(t)
		for range 2 { // the status is read on every connection: the forward is taken up once
			if _, err := s.layer.Status(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		waitForForwardNoteTurns(t, s, shortForwardNoteWait)
		requireFeishuForwardText(t, requireFeishuStartedRuns(t, s, forwardNoteParentID)[0].text)
		requireStoredForwards(t, s)
		queueFeishuForward(t, s) // delivered again: claimed already
		waitForForwardNoteTurns(t, s, 0)
		requireFeishuStartedRuns(t, s, forwardNoteParentID)
	})
}

// The note came while the assistant was away: the hub hands it over after the restart, before or after the status is
// first read.
func TestFeishuForwardWaitingAtStopGoesWithItsNoteAfterRestart(t *testing.T) {
	for _, connected := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			s := stopWithWaitingForward(t)
			if connected {
				if _, err := s.layer.Status(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			queueFeishuForwardNoteEvent(t, s, "om_note", forwardNoteParentID, "text", `{"text":"Please summarize"}`)
			waitForForwardNoteTurns(t, s, 0)
			requireFeishuForwardText(t, requireFeishuStartedRuns(t, s, "om_note")[0].text)
			requireStoredForwards(t, s)
		})
	}
}

// Whatever comes at the same time, every message is answered once, and a forward at most once on its own.
func TestFeishuForwardConcurrentMessages(t *testing.T) {
	for range 50 {
		synctest.Test(t, func(t *testing.T) {
			s, _ := newForwardNoteService(t, shortForwardNoteWait, forwardNoteHistory)
			queueFeishuForward(t, s)
			var wg sync.WaitGroup
			wg.Go(func() {
				queueFeishuForwardNoteEvent(t, s, "om_note", forwardNoteParentID, "text", `{"text":"Please summarize"}`)
			})
			wg.Go(func() { queueFeishuForwardNoteEvent(t, s, "om_other", "", "text", `{"text":"Something else"}`) })
			wg.Go(func() { s.layer.Recalled(FeishuRecalled{MessageID: "om_unrelated"}) })
			wg.Wait()
			waitForForwardNoteTurns(t, s, 0)
			got := map[string]int{}
			for _, run := range s.ch().started {
				got[run.messageID]++
			}
			if got["om_note"] != 1 || got["om_other"] != 1 || got[forwardNoteParentID] > 1 {
				t.Fatalf("runs %v", got)
			}
			requireStoredForwards(t, s)
		})
	}
}
