package lark

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
)

func TestAgentDoneState(t *testing.T) {
	for _, c := range []struct {
		v      assistantwire.LarkAgentDone
		title  string
		color  string
		tagKey string
	}{
		{assistantwire.LarkAgentDone{Head: "修登录"}, "修登录", "green", "agent_tag_done"},
		{assistantwire.LarkAgentDone{Head: "⚠️ Fix flaky test"}, "⚠️ Fix flaky test", "green", "agent_tag_done"},
		{assistantwire.LarkAgentDone{Head: "⏳ Wait for CI"}, "⏳ Wait for CI", "green", "agent_tag_done"},
		{assistantwire.LarkAgentDone{Head: "修登录", AwaitsReply: true}, "修登录", "orange", "agent_tag_asks"},
		{assistantwire.LarkAgentDone{Head: "⏳ 修登录", Blocked: true}, "修登录", "orange", "agent_tag_blocked"},
		{assistantwire.LarkAgentDone{Head: "修登录", Blocked: true}, "修登录", "orange", "agent_tag_blocked"},
		{assistantwire.LarkAgentDone{Head: "⚠️ 修登录", Failed: true}, "修登录", "red", "agent_tag_failed"},
		{assistantwire.LarkAgentDone{Head: "修登录", Failed: true}, "修登录", "red", "agent_tag_failed"},
	} {
		title, color, tag := agentDoneState(c.v)
		if title != c.title || color != c.color || tag != "assistant-feishu_cards."+c.tagKey {
			t.Errorf("%+v: %q %q %q", c.v, title, color, tag)
		}
	}
}

func TestPostPushReportsOnlyBoundPermanentRecipientFailures(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		bound bool
		code  int
	}{
		{name: "inactive", err: &botcard.APIError{Op: "send", Code: 311176}, bound: true, code: 311176},
		{name: "owner DM unreachable is not external evidence", err: errors.New("upstream code=230006"), bound: true},
		{name: "owner DM refusal is not external evidence", err: &botcard.APIError{Op: "send", Code: 230013}, bound: true},
		{name: "rate limited", err: &botcard.APIError{Op: "send", Code: 429}, bound: true},
		{name: "server failure", err: &botcard.APIError{Op: "send", Code: 503}, bound: true},
		{name: "timeout", err: errors.New("context deadline exceeded"), bound: true},
		{name: "chat refusal is not recipient", err: &botcard.APIError{Op: "send", Code: 230002}, bound: true},
		{name: "unbound permanent failure", err: &botcard.APIError{Op: "send", Code: 311176}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHub()
			f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
				return FeishuStatus{Ready: true, Owner: "ou_owner", PairedAt: time.Unix(100, 0),
					Features: FeishuFeatures{Pushes: true}}, nil
			})
			f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) { return nil, tc.err })
			s := newTestService(t, f)
			var reminder *todoReminderSend
			if tc.bound {
				reminder = &todoReminderSend{todo: "todo_bound", private: true}
			}
			_ = s.chat().postPush(context.Background(), assistantwire.SessionRef{MachineID: "server", SessionID: "s1"},
				"Reminder", "Please review", "key", assistantwire.LarkPushCopy{}, reminder)
			if len(s.recipientInvalid) != 0 && tc.code == 0 {
				t.Fatalf("unexpected recipient report: %+v", s.recipientInvalid)
			}
			if tc.code != 0 && (len(s.recipientInvalid) != 1 || s.recipientInvalid[0].todo != "todo_bound" || s.recipientInvalid[0].code != tc.code) {
				t.Fatalf("recipient reports = %+v, want todo_bound/%d", s.recipientInvalid, tc.code)
			}
		})
	}
}

// Layering between high-priority pushes and routine AgentDone cards:
//   - With Pushes=true and AgentDone=false (default / legacy config): ordinary normal completions
//     stay off the Feishu bot DM, while failed, blocked, needs-reply AgentDone cards and explicit
//     PushKeyed (notify_user) pushes still deliver immediately.
//   - With Pushes=false and AgentDone=true: nothing posts (master pushes gate stays authoritative).
//   - Turning AgentDone off while a digest flush timer is pending cancels the trailing summary post.
func TestTodoReminderPermanentRecipientFailureDoesNotRetry(t *testing.T) {
	f := newFakeHub()
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		return FeishuStatus{Ready: true, Owner: "ou_owner", PairedAt: time.Unix(100, 0),
			Features: FeishuFeatures{Pushes: true}}, nil
	})
	f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
		return nil, &botcard.APIError{Op: "send", Code: 311176, Msg: "recipient inactive"}
	})
	s := newTestService(t, f)
	s.layer.TodoReminder(assistantwire.SessionRef{MachineID: "server", SessionID: "s1"}, assistantwire.LarkReminder{
		Todo: "todo_bound", Schedule: assistantwire.LarkReminderAt(time.Now()), Current: func() bool { return true },
		Copy: func(context.Context) (string, string, bool) { return "Reminder", "Please review", true },
	})
	if posts := len(f.appParams(AppFeishu, FeishuPost)); posts != 1 {
		t.Fatalf("permanent recipient failure made %d send attempts, want 1", posts)
	}
	if len(s.recipientInvalid) != 1 || s.recipientInvalid[0].code != 311176 {
		t.Fatalf("recipient reports = %+v", s.recipientInvalid)
	}
}

func TestAgentDoneLayering(t *testing.T) {
	setup := func(t *testing.T, features *FeishuFeatures, now *time.Time) (*Service, *fakeHub) {
		t.Helper()
		f := newFakeHub()
		f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
			return FeishuStatus{
				Ready: true, Enabled: true, Owner: "ou_a", PairedAt: time.Unix(100, 0),
				PublicURL: "https://hub.example", Features: *features,
			}, nil
		})
		n := 0
		f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
			n++
			return map[string]any{"message_id": "om_layer_" + strconv.Itoa(n)}, nil
		})
		f.answerApp(AppFeishu, FeishuUpdateCard, func(json.RawMessage) (any, error) { return map[string]any{}, nil })
		s := newTestService(t, f)
		s.chans.now = func() time.Time { return *now }
		return s, f
	}

	t.Run("default pushes on with agent_done off suppresses routine completions but delivers interruptions", func(t *testing.T) {
		now := time.Unix(70_000, 0)
		features := FeishuFeatures{Main: true, Cards: true, Pushes: true}
		s, f := setup(t, &features, &now)
		layer := s.layer
		ref := assistantwire.SessionRef{MachineID: "mac", SessionID: "s1"}

		// Ordinary normal completions are suppressed, even if the task title starts with an alert emoji.
		layer.AgentDone(ref, func(context.Context) (assistantwire.LarkAgentDone, bool) {
			return assistantwire.LarkAgentDone{Head: "Build service", Text: "Done.", Place: "Mac"}, true
		})
		layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s2"}, func(context.Context) (assistantwire.LarkAgentDone, bool) {
			return assistantwire.LarkAgentDone{Head: "⚠️ Fix flaky test", Text: "All clean.", Place: "Mac"}, true
		})
		if got := len(f.appParams(AppFeishu, FeishuPost)); got != 0 {
			t.Fatalf("routine completions posted %d cards, want 0", got)
		}
		if got := len(f.appParams(AppFeishu, FeishuUpdateCard)); got != 0 {
			t.Fatalf("routine completions updated %d cards, want 0", got)
		}

		// Failed, blocked, and needs-reply turns still deliver immediately via structured flags.
		layer.AgentDone(ref, func(context.Context) (assistantwire.LarkAgentDone, bool) {
			return assistantwire.LarkAgentDone{Head: "⚠️ Build service", Text: "Upstream 503", Place: "Mac", Failed: true}, true
		})
		layer.AgentDone(ref, func(context.Context) (assistantwire.LarkAgentDone, bool) {
			return assistantwire.LarkAgentDone{Head: "⏳ Build service", Text: "Waiting on approval", Place: "Mac", Blocked: true}, true
		})
		layer.AgentDone(ref, func(context.Context) (assistantwire.LarkAgentDone, bool) {
			return assistantwire.LarkAgentDone{Head: "Build service", Text: "Which branch?", Place: "Mac", AwaitsReply: true}, true
		})
		// Explicit notify_user push still delivers.
		if err := layer.PushKeyed(context.Background(), ref, "Release ready", "Checks passed", "k1", assistantwire.LarkPushCopy{}); err != nil {
			t.Fatalf("PushKeyed: %v", err)
		}

		posts := f.appParams(AppFeishu, FeishuPost)
		if len(posts) != 4 {
			t.Fatalf("high-priority notifications posted %d cards, want 4", len(posts))
		}
		if card, _ := posts[0]["card"].(string); !strings.Contains(card, `"template":"red"`) {
			t.Fatalf("failed card missing red template: %s", card)
		}
		if card, _ := posts[1]["card"].(string); !strings.Contains(card, `"template":"orange"`) {
			t.Fatalf("blocked card missing orange template: %s", card)
		}
		if card, _ := posts[2]["card"].(string); !strings.Contains(card, `"template":"orange"`) {
			t.Fatalf("needs-reply card missing orange template: %s", card)
		}
		if card, _ := posts[3]["card"].(string); !strings.Contains(card, "Release ready") {
			t.Fatalf("explicit push card missing title: %s", card)
		}
	})

	t.Run("pushes off suppresses all agent_done cards even if agent_done is true", func(t *testing.T) {
		now := time.Unix(71_000, 0)
		features := FeishuFeatures{Main: true, Cards: true, Pushes: false, AgentDone: true}
		s, f := setup(t, &features, &now)
		layer := s.layer
		ref := assistantwire.SessionRef{MachineID: "mac", SessionID: "s1"}

		layer.AgentDone(ref, func(context.Context) (assistantwire.LarkAgentDone, bool) {
			return assistantwire.LarkAgentDone{Head: "Build service", Text: "Done.", Place: "Mac"}, true
		})
		layer.AgentDone(ref, func(context.Context) (assistantwire.LarkAgentDone, bool) {
			return assistantwire.LarkAgentDone{Head: "⚠️ Build service", Text: "Failed", Place: "Mac", Failed: true}, true
		})
		if got := len(f.appParams(AppFeishu, FeishuPost)); got != 0 {
			t.Fatalf("pushes=false posted %d cards, want 0", got)
		}
	})

	t.Run("turning agent_done off stops a pending trailing digest flush", func(t *testing.T) {
		now := time.Unix(72_000, 0)
		features := FeishuFeatures{Main: true, Cards: true, Pushes: true, AgentDone: true}
		s, f := setup(t, &features, &now)
		layer := s.layer

		layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s1"}, digestView("job 1", "done 1", "s1"))
		now = now.Add(time.Minute)
		layer.AgentDone(assistantwire.SessionRef{MachineID: "mac", SessionID: "s2"}, digestView("job 2", "done 2", "s2"))
		if got := len(f.appParams(AppFeishu, FeishuPost)); got != 1 {
			t.Fatalf("before flush posted %d cards, want 1", got)
		}

		features.AgentDone = false
		now = now.Add(agentDigestRenotify)
		s.fireLater()
		if got := len(f.appParams(AppFeishu, FeishuPost)); got != 1 {
			t.Fatalf("trailing flush posted after agent_done was turned off: got %d, want 1", got)
		}
	})
}
