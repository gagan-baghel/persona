//go:build !assistant_shard || assistant_channels_ext

package assistant

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func waitAgentDonePosts(ft *fleetTest, n int) []map[string]any {
	deadline := time.Now().Add(2 * time.Second)
	for {
		got := ft.f.appParams(AppFeishu, FeishuPost)
		if len(got) >= n || time.Now().After(deadline) {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A background agent's completed, failed and cut-off turn each gets exactly one Feishu card with the same decision as
// the phone's push: green for done, orange with ⚠️ for a turn error or a model-service cut-off, the result text, the
// machine in the note, the open button, and a reply routes back to that agent (#4674).
func TestFeishuAgentDoneCard(t *testing.T) {
	needsLarkLayer(t) // the chat is the lark module's
	for _, tc := range []struct {
		name      string
		lastText  string
		turnErr   string
		wantColor string
		wantBody  string
	}{
		{"completed", "改好了", "", "green", "改好了"},
		{"failed", "改了一半", "exit status 1", "red", "模型服务出错，中断了"},
		{"cut off", "API Error: 529 overloaded", "", "red", "模型服务出错，中断了"},
	} {
		runAgentDoneBubble(t, tc.name, func(t *testing.T, ft *fleetTest) {
			answerAgentDoneBot(ft, true)
			sess := agentSession()
			sess.LastText = tc.lastText
			sess.TurnError = tc.turnErr
			driveAgentDone(ft, sess)

			posts := waitAgentDonePosts(ft, 1)
			if len(posts) != 1 {
				t.Fatalf("posted %d cards, want 1", len(posts))
			}
			card, _ := posts[0]["card"].(string)
			for _, want := range []string{`"template":"` + tc.wantColor + `"`, tc.wantBody, "后台 Agent", "Mac", "https://hub.example/s/mac/s1"} {
				if !strings.Contains(card, want) {
					t.Fatalf("card missing %q:\n%s", want, card)
				}
			}
			// The title is the agent's, the state is the header's colour and its tag (no ⚠️), the place the subtitle.
			if !strings.Contains(card, `"title":{"tag":"plain_text","content":"修登录"}`) || strings.Contains(card, "⚠️") ||
				!strings.Contains(card, `"subtitle":{"tag":"plain_text","content":"后台 Agent · Mac"}`) {
				t.Fatalf("card header: %s", card)
			}
			wantTag := map[string]string{"completed": "完成", "failed": "中断", "cut off": "中断"}[tc.name]
			if !strings.Contains(card, `"text":{"tag":"plain_text","content":"`+wantTag+`"}`) {
				t.Fatalf("card lacks the tag %s: %s", wantTag, card)
			}
			fallback, _ := posts[0]["fallback"].(string)
			for _, want := range []string{"修登录", tc.wantBody, "后台 Agent"} {
				if !strings.Contains(fallback, want) {
					t.Fatalf("fallback missing %q: %q", want, fallback)
				}
			}
			// A grey hint says a reply continues the work with this agent (#5438).
			hint := i18n.T("", "assistant-feishu_cards.agent_done_reply_hint")
			if !strings.Contains(card, hint) {
				t.Fatalf("done card missing reply hint %q:\n%s", hint, card)
			}
			if !strings.Contains(fallback, hint) {
				t.Fatalf("done fallback missing reply hint %q: %q", hint, fallback)
			}
			if got := ft.pushesOf(assistantwire.NotifyDone, 1, time.Second); len(got) != 1 {
				t.Fatalf("the phone push changed: %+v", got)
			}
			time.Sleep(50 * time.Millisecond) // rememberBotThread runs right after the post
			// A reply to the card goes to the agent: the card is bound to it.
			if th := ft.s.larkModule().Route("", "om_done"); th.Kind != targetAgent || th.MachineID != "mac" || th.SessionID != "s1" {
				t.Fatalf("the card is not bound to the agent: %+v", th)
			}
			time.Sleep(200 * time.Millisecond) // the same completion settles once: no second card
			if got := ft.f.appParams(AppFeishu, FeishuPost); len(got) != 1 {
				t.Fatalf("posted %d cards, want still 1", len(got))
			}
		})
	}
}

// Nothing is posted when the pushes switch is off, the session is muted, or another Feishu path owns the turn (the
// main conversation, a scheduled task's own conversation, health), or the turn was asked and answered in Feishu.
func TestFeishuAgentDoneGated(t *testing.T) {
	needsLarkLayer(t) // the chat is the lark module's
	for _, tc := range []struct {
		name     string
		pushes   bool
		setup    func(ft *fleetTest)
		sess     func() proto.Session
		wantDone int // the phone's NotifyDone pushes still go (or not) as before
	}{
		{"pushes switch off", false, func(ft *fleetTest) {}, agentSession, 1},
		{"muted session", true, func(ft *fleetTest) {
			ft.mutes(Pins{Sessions: []string{"mac/s1"}})
		}, agentSession, 0},
		{"main conversation", true, func(ft *fleetTest) {
			ft.s.fleetTakeSnapshot(Snapshot{Profile: &Profile{MachineID: "mac", Main: "s1"}})
		}, agentSession, 1},
		{"scheduled task conversation", true, func(ft *fleetTest) {
			ft.s.fleetTakeSnapshot(Snapshot{Tasks: []TaskView{{ID: "fu1", Label: "日报", RunMachineID: "mac", RunSessionID: "s1"}}})
		}, agentSession, 1},
		{"health conversation", true, func(ft *fleetTest) {}, func() proto.Session {
			sess := agentSession()
			sess.Space = SpaceHealth
			return sess
		}, 1},
		{"turn asked from Feishu", true, func(ft *fleetTest) {
			ft.s.fleetTakeSnapshot(Snapshot{Channels: &ChannelsReport{Turns: []ChannelTurn{{MachineID: "mac", SessionID: "s1"}}}})
		}, agentSession, 0},
	} {
		runAgentDoneBubble(t, tc.name, func(t *testing.T, ft *fleetTest) {
			answerAgentDoneBot(ft, tc.pushes)
			tc.setup(ft)
			driveAgentDone(ft, tc.sess())
			time.Sleep(400 * time.Millisecond) // the finished delay is 50 ms; a card would have landed by now
			if got := ft.f.appParams(AppFeishu, FeishuPost); len(got) != 0 {
				t.Fatalf("posted %d cards, want none: %+v", len(got), got)
			}
			if got := ft.pushesOf(assistantwire.NotifyDone, 1, 0); len(got) != tc.wantDone {
				t.Fatalf("phone pushes %d, want %d", len(got), tc.wantDone)
			}
		})
	}
}

// A finished agent's result goes out as one card: a long one shows its beginning with the rest folded and the one
// button, primary, opening its conversation; one longer than the card's budget is marked as cut short.
func TestFeishuAgentDoneLooks(t *testing.T) {
	needsLarkLayer(t) // the chat is the lark module's
	for _, tc := range []struct {
		name, text string
		looks      func(card string) bool
	}{
		{"folded", strings.Repeat("第一段说明。", 60) + "\n\n" + strings.Repeat("第二段细节。", 60), func(card string) bool {
			return strings.Contains(card, `"tag":"collapsible_panel"`) && strings.Contains(card, "第二段细节") &&
				strings.Count(card, `"tag":"button"`) == 1 && strings.Contains(card, `"type":"primary"`)
		}},
		{"over the budget", strings.Repeat("很长的结果。", 500), func(card string) bool { return strings.Contains(card, "只发了开头") }},
	} {
		runAgentDoneBubble(t, tc.name, func(t *testing.T, ft *fleetTest) {
			answerAgentDoneBot(ft, true)
			sess := agentSession()
			sess.LastText = tc.text
			driveAgentDone(ft, sess)
			posts := waitAgentDonePosts(ft, 1)
			if len(posts) != 1 {
				t.Fatalf("posted %d cards, want 1", len(posts))
			}
			if card, _ := posts[0]["card"].(string); !tc.looks(card) {
				t.Fatalf("card %s", card)
			}
		})
	}
}

// When the card's JSON size exceeds answerCardMaxBytes and gets halved, the note and fallback
// must mark it as cut short even if the original text was <= agentDoneClip (#4944).
func TestFeishuAgentDoneHalvedCardMarksClipped(t *testing.T) {
	needsLarkLayer(t) // the chat is the lark module's
	ft := newFleetTest(t)
	fastDone(ft)
	answerAgentDoneBot(ft, true)
	sess := agentSession()
	sess.Title = strings.Repeat("A", 27000)
	// 600 runes <= agentDoneClip (1000), but with wide title it exceeds answerCardMaxBytes
	// on the first iteration and limit is halved to 500 runes.
	sess.LastText = strings.Repeat("字", 600)
	driveAgentDone(ft, sess)
	posts := waitAgentDonePosts(ft, 1)
	if len(posts) != 1 {
		t.Fatalf("posted %d cards, want 1", len(posts))
	}
	card, _ := posts[0]["card"].(string)
	if !strings.Contains(card, "只发了开头") {
		t.Fatalf("halved card is missing cut short notice:\n%s", card)
	}
	fallback, _ := posts[0]["fallback"].(string)
	if !strings.Contains(fallback, "只发了开头") {
		t.Fatalf("halved fallback is missing cut short notice:\n%s", fallback)
	}
}

// With pushes on and agent_done off (the default), ordinary background-agent completions stay off
// the Feishu bot DM (even if the title starts with an alert emoji), while failures (TurnError,
// FailureReason, TurnErrorKind-only, cut-off), blocked runs (with or without Line), and needs-reply
// turns still deliver.
func TestFeishuAgentDoneLayeringDefaultOff(t *testing.T) {
	needsLarkLayer(t)
	runAgentDoneBubble(t, "ordinary completion stays off Feishu DM by default", func(t *testing.T, ft *fleetTest) {
		answerAgentDoneBotFeatures(ft, FeishuFeatures{Main: true, Cards: true, Sync: true, Pushes: true})
		sess := agentSession()
		sess.Agent = "agy"
		head, text := doneAlertIn(i18n.ZhHans, sess, false)
		ft.s.feishuAgentDone("mac", sess, head, text, "Mac", false)
		if got := ft.f.appParams(AppFeishu, FeishuStatusGet); len(got) == 0 {
			t.Fatal("feishuAgentDone did not check bot features")
		}
		if got := ft.f.appParams(AppFeishu, FeishuPost); len(got) != 0 {
			t.Fatalf("ordinary completion posted %d cards with agent_done=false, want 0: %+v", len(got), got)
		}
	})

	runAgentDoneBubble(t, "normal completion titled with alert emoji stays green and suppressed by default", func(t *testing.T, ft *fleetTest) {
		answerAgentDoneBotFeatures(ft, FeishuFeatures{Main: true, Cards: true, Sync: true, Pushes: true})
		sess := agentSession()
		sess.Title = "⚠️ Fix flaky test"
		sess.LastText = "All tests green."
		head, text := doneAlertIn(i18n.En, sess, false)
		ft.s.feishuAgentDone("mac", sess, head, text, "Mac", false)
		if got := ft.f.appParams(AppFeishu, FeishuPost); len(got) != 0 {
			t.Fatalf("alert-titled normal completion posted %d cards with agent_done=false, want 0: %+v", len(got), got)
		}

		// When opted in via agent_done=true, it renders green and keeps its full title intact.
		answerAgentDoneBotFeatures(ft, FeishuFeatures{Main: true, Cards: true, Sync: true, Pushes: true, AgentDone: true})
		ft.s.feishuAgentDone("mac", sess, head, text, "Mac", false)
		posts := ft.f.appParams(AppFeishu, FeishuPost)
		if len(posts) != 1 {
			t.Fatalf("alert-titled normal completion with agent_done=true posted %d cards, want 1", len(posts))
		}
		card, _ := posts[0]["card"].(string)
		if !strings.Contains(card, `"template":"green"`) || !strings.Contains(card, `"title":{"tag":"plain_text","content":"⚠️ Fix flaky test"}`) {
			t.Fatalf("alert-titled normal completion misclassified or stripped:\n%s", card)
		}
	})

	for _, tc := range []struct {
		name      string
		edit      func(*proto.Session)
		wantColor string
		wantBody  string
	}{
		{"failed", func(s *proto.Session) { s.Agent, s.TurnError = "agy", "exit status 1" }, "red", "exit status 1"},
		{"failure reason", func(s *proto.Session) { s.Agent, s.FailureReason = "agy", "Host stopped turn on fatal error" }, "red", "Host stopped turn on fatal error"},
		{"turn error kind only", func(s *proto.Session) {
			s.Agent, s.TurnError, s.TurnErrorKind, s.LastText = "agy", "", proto.TurnErrorTransient, ""
		}, "red", interruptedSummary},
		{"cut off", func(s *proto.Session) { s.LastText = "API Error: 529 overloaded" }, "red", "529 overloaded"},
		{"blocked", func(s *proto.Session) { s.Work = &proto.WorkState{Phase: proto.WorkBlocked, Line: "等待审批"} }, "orange", "等待审批"},
		{"blocked without line", func(s *proto.Session) {
			s.Work = &proto.WorkState{Phase: proto.WorkBlocked}
			s.LastText = "需要确认发布窗口"
		}, "orange", "需要确认发布窗口"},
		{"awaits reply", func(s *proto.Session) { s.Agent, s.AwaitsReply, s.LastText = "agy", true, "继续合入吗？" }, "orange", "继续合入吗？"},
	} {
		runAgentDoneBubble(t, tc.name, func(t *testing.T, ft *fleetTest) {
			answerAgentDoneBotFeatures(ft, FeishuFeatures{Main: true, Cards: true, Sync: true, Pushes: true})
			sess := agentSession()
			tc.edit(&sess)
			driveAgentDone(ft, sess)
			posts := waitAgentDonePosts(ft, 1)
			if len(posts) != 1 {
				t.Fatalf("%s posted %d cards with agent_done=false, want 1", tc.name, len(posts))
			}
			card, _ := posts[0]["card"].(string)
			if !strings.Contains(card, `"template":"`+tc.wantColor+`"`) {
				t.Fatalf("%s card missing template %s:\n%s", tc.name, tc.wantColor, card)
			}
			if tc.wantBody != "" && !strings.Contains(card, tc.wantBody) {
				t.Fatalf("%s card missing body %q:\n%s", tc.name, tc.wantBody, card)
			}
		})
	}
}
