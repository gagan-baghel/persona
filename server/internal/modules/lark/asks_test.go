package lark

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/dialogwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// The agents' cards on a fake core (asks.go, ask_cards.go): what the module does with what the core says of an
// interaction (Host.AskView, AskRoute, AskSensitive, AskState). What the core says, and the cards end to end, are the
// assistant's tests (lark_asks_test.go there). All ids are placeholders.

func askQuestion(id string) proto.Interaction {
	return proto.Interaction{ID: id, Kind: proto.IxQuestion, MachineID: "server", SessionID: "a1",
		Questions: []proto.Question{{Question: "Ship it?", Options: []proto.QuestionOption{{Label: "Yes"}, {Label: "No"}}}}}
}

// A card is wanted with the cards switch on, for a conversation the chat drives; "all cards" takes the others, but not
// one that says something sensitive, and the core is asked about that only then.
func TestAskWantedFollowsTheSwitchesAndTheRoute(t *testing.T) {
	for _, c := range []struct {
		name               string
		cards, all         bool
		private, driven    bool
		direct, sensitive  bool
		want, askSensitive bool
	}{
		{name: "cards off", driven: true},
		{name: "direct approval with cards off", direct: true},
		{name: "a Just me card", cards: true, driven: true, private: true},
		{name: "a private direct approval", cards: true, direct: true, private: true},
		{name: "driven", cards: true, driven: true, sensitive: true, want: true},
		{name: "not driven", cards: true},
		{name: "direct approval", cards: true, direct: true, want: true, askSensitive: true},
		{name: "direct sensitive approval", cards: true, direct: true, sensitive: true, askSensitive: true},
		{name: "all cards", cards: true, all: true, want: true, askSensitive: true},
		{name: "all cards, sensitive", cards: true, all: true, sensitive: true, askSensitive: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeHub()
			f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
				return FeishuStatus{Ready: true, Enabled: true, Owner: "ou_a", PairedAt: time.Unix(100, 0),
					Features: FeishuFeatures{Main: true, Cards: c.cards, AllCards: c.all}}, nil
			})
			s := newTestService(t, f)
			s.chat().setBotCurrent(botTarget{Kind: targetAgent, MachineID: "server", SessionID: "other"})
			asked := false
			s.ch().route = func(proto.Interaction) assistantwire.AskRoute { return assistantwire.AskRoute{Driven: c.driven} }
			s.ch().direct = func(proto.Interaction) bool { return c.direct }
			s.ch().sensitive = func(proto.Interaction) bool { asked = true; return c.sensitive }
			ix := askQuestion("ix_q")
			ix.Private = c.private
			if got := s.layer.AskWanted(context.Background(), ix); got != c.want || asked != c.askSensitive {
				t.Fatalf("wanted %v (want %v), the core asked whether it is sensitive: %v (want %v)", got, c.want, asked, c.askSensitive)
			}
		})
	}
}

// The chat's own target drives its conversation: the main conversation by what the core says is main, an agent by
// its ids.
func TestAskWantedForTheChatsTarget(t *testing.T) {
	f, _ := feishuHub("ou_a", time.Unix(100, 0))
	s := newTestService(t, f)
	ctx := context.Background()
	main := false
	s.ch().route = func(proto.Interaction) assistantwire.AskRoute { return assistantwire.AskRoute{Main: main} }
	if s.layer.AskWanted(ctx, askQuestion("ix_1")) {
		t.Fatal("a card of a conversation that is not the main one was wanted")
	}
	main = true
	if !s.layer.AskWanted(ctx, askQuestion("ix_1")) {
		t.Fatal("the main conversation's card was not wanted")
	}
	main = false
	s.chat().setBotCurrent(botTarget{Kind: targetAgent, MachineID: "server", SessionID: "a1"})
	if !s.layer.AskWanted(ctx, askQuestion("ix_1")) {
		t.Fatal("the card of the agent the chat talks to was not wanted")
	}
}

// The card goes under the run it answers: the private chat's wins and the topic is told, a topic's alone goes into
// the topic and never detours into the group.
func TestAskCardGoesWhereItsRunsAre(t *testing.T) {
	topic := &assistantwire.AskRun{ReplyTo: "om_topic", To: feishuTarget{ChatID: "oc_g", InThread: true}}
	private := &assistantwire.AskRun{ReplyTo: "om_dm"}
	for _, c := range []struct {
		name          string
		route         assistantwire.AskRoute
		direct        bool
		reply, chat   string
		noDetour      bool
		note, noteMsg string
	}{
		{name: "no run"},
		{name: "private", route: assistantwire.AskRoute{Private: private}, reply: "om_dm"},
		{name: "topic", route: assistantwire.AskRoute{Topic: topic}, reply: "om_topic", chat: "oc_g", noDetour: true},
		{name: "direct approval from a topic", route: assistantwire.AskRoute{Topic: topic}, direct: true, note: "oc_g", noteMsg: "om_topic"},
		{name: "both", route: assistantwire.AskRoute{Private: private, Topic: topic}, reply: "om_dm", note: "oc_g", noteMsg: "om_topic"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, posts := feishuHub("ou_a", time.Unix(100, 0))
			s := newTestService(t, f)
			s.ch().route = func(proto.Interaction) assistantwire.AskRoute { return c.route }
			s.ch().direct = func(proto.Interaction) bool { return c.direct }
			s.layer.AskPost(context.Background(), askQuestion("ix_q"))
			if len(*posts) != 1 {
				t.Fatalf("posts %v", *posts)
			}
			p := (*posts)[0]
			chat, _ := p["chat_id"].(string)
			noDetour, _ := p["no_detour"].(bool)
			if p["reply_to"] != c.reply || chat != c.chat || noDetour != c.noDetour {
				t.Fatalf("posted %v", p)
			}
			notes := f.appParams(AppFeishu, FeishuText)
			if c.note == "" {
				if len(notes) != 0 {
					t.Fatalf("notes %v", notes)
				}
				return
			}
			if len(notes) != 1 || notes[0]["chat_id"] != c.note || notes[0]["reply_to"] != c.noteMsg {
				t.Fatalf("notes %v", notes)
			}
		})
	}
}

// A card whose interaction ended before it was posted is not posted, and one that ended while it was being posted is
// closed at once.
func TestAskCardThatEndedIsNotLeftOpen(t *testing.T) {
	f, posts := feishuHub("ou_a", time.Unix(100, 0))
	s := newTestService(t, f)
	ended := true
	s.ch().state = func(string) (bool, bool) { return ended, !ended }
	s.layer.AskPost(context.Background(), askQuestion("ix_q"))
	if len(*posts) != 0 {
		t.Fatalf("an ended question was asked: %v", *posts)
	}
	ended = false
	f.answerApp(AppFeishu, FeishuPost, func(p json.RawMessage) (any, error) {
		var m map[string]any
		_ = json.Unmarshal(p, &m)
		*posts = append(*posts, m)
		ended = true // answered while it is being posted
		return map[string]any{"message_id": "om_card"}, nil
	})
	s.layer.AskPost(context.Background(), askQuestion("ix_q2"))
	if len(*posts) != 2 || (*posts)[1]["update"] != true || (*posts)[1]["message_id"] != "om_card" {
		t.Fatalf("posts %v", *posts)
	}
	if s.layer.CardsWaiting() != 0 {
		t.Fatal("the ended card is still kept")
	}
}

// The card is laid out from what the core says of the interaction: the task before the agent in the header, the
// agent's place under it, the conversation's page as the button, and the tool by the core's name for it.
func TestAskCardIsLaidOutFromTheView(t *testing.T) {
	ix := proto.Interaction{ID: "ix_p", Kind: proto.IxPermission, MachineID: "mac", SessionID: "a1", ToolName: "Bash", Summary: "ls"}
	v := assistantwire.AskView{Agent: "worker", Machine: "Mac", Secondary: "tab", Task: "[Docs] Fix the guide", Tool: "Shell",
		OpenLabel: "Open the conversation", OpenURL: "https://hub.example/s/mac/a1", OpenInline: true}
	js := interactionCard(i18n.Lang("en"), ix, v).JSON()
	for _, want := range []string{"[Docs] Fix the guide", "worker · Mac · tab", "**Shell**", "https://hub.example/s/mac/a1"} {
		if !strings.Contains(js, want) {
			t.Errorf("the card lacks %q: %s", want, js)
		}
	}
	same := v
	same.Task, same.TaskSame = "[Docs] ", true
	if title, sub := ixWho(same); title != "[Docs] worker" || sub != "Mac · tab" {
		t.Errorf("an agent named after its task: %q / %q", title, sub)
	}
	if where := ixWhere(v); where != "[Docs] Fix the guide · worker · Mac" {
		t.Errorf("where %q", where)
	}
	done := answeredCardOf(i18n.Lang("en"), ix, v, "Allowed").JSON()
	if !strings.Contains(done, "](https://hub.example/s/mac/a1)") || !strings.Contains(done, "Shell ls") || strings.Contains(done, `"callback"`) {
		t.Errorf("the answered card: %s", done)
	}
	v.OpenInline = false
	if done := answeredCardOf(i18n.Lang("en"), ix, v, "Allowed").JSON(); strings.Contains(done, "](https://hub.example/s/mac/a1)") {
		t.Errorf("an address a Markdown link cannot hold is linked: %s", done)
	}
	v.OpenLabel, v.OpenURL = "", ""
	open, _ := openPage(i18n.En, v)
	if js := interactionCard(i18n.Lang("en"), ix, v).JSON(); strings.Contains(js, "hub.example") || open != nil {
		t.Errorf("a card without a page has a link: %s", js)
	}
}

// The chat-list / notification summary is what remains visible when the card is folded. It keeps its existing action
// phrase at the start and names the task after it, with room reserved so the 60-rune card summary does not clip the
// context away. Permission summaries still carry only the tool, never the command, path or arguments.
func TestAskCardSummaryNamesTheTask(t *testing.T) {
	const task = "[Docs] Fix the guide"
	v := assistantwire.AskView{Agent: "worker", Machine: "machine", Task: task, Tool: "Bash"}
	permission := proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", Summary: "SECRET-COMMAND-MARKUP",
		Reason: "SECRET-REASON-MARKER", ToolInput: []byte(`{"command":"SECRET-ARG-MARKER"}`)}
	for _, tc := range []struct {
		name string
		ix   proto.Interaction
		want string
	}{
		{"permission", permission, "Needs approval: Bash"},
		{"question", proto.Interaction{Kind: proto.IxQuestion, Questions: []proto.Question{{Question: "Choose the release window"}}}, "Asks:"},
		{"plan", proto.Interaction{Kind: proto.IxPlan, Plan: "Ship the release"}, "Plan needs your approval"},
		{"screen", proto.Interaction{Kind: proto.IxScreen, Dialog: &dialogwire.Dialog{Question: "Continue?"}}, "Waiting in the terminal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			card := interactionCard(i18n.En, tc.ix, v)
			if card.Config == nil || card.Config.Summary == nil {
				t.Fatal("the card has no chat-list summary")
			}
			got := card.Config.Summary.Content
			for _, want := range []string{tc.want, task} {
				if !strings.Contains(got, want) {
					t.Errorf("summary %q lacks %q", got, want)
				}
			}
			if strings.Contains(got, "\n") || len([]rune(got)) > 60 {
				t.Errorf("summary is not one short line: %q", got)
			}
			for _, secret := range []string{"SECRET-COMMAND-MARKUP", "SECRET-REASON-MARKER", "SECRET-ARG-MARKER"} {
				if strings.Contains(got, secret) {
					t.Errorf("permission summary leaked %q: %q", secret, got)
				}
			}
		})
	}
}

func TestAskCardSummaryWithoutTaskKeepsOriginal(t *testing.T) {
	ix := proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash"}
	for _, v := range []assistantwire.AskView{{Tool: "Bash"}, {Agent: "Persona", Tool: "Bash"}} {
		card := interactionCard(i18n.En, ix, v)
		if card.Config == nil || card.Config.Summary == nil {
			t.Fatal("the card has no summary")
		}
		got := card.Config.Summary.Content
		want := i18n.T(i18n.En, "assistant-feishu_cards.permission_summary", i18n.Args{"tool": "Bash"})
		if got != want {
			t.Errorf("summary = %q, want original %q", got, want)
		}
	}
}

func TestAskCardSummaryKeepsLongTaskAndTerminalPlace(t *testing.T) {
	v := assistantwire.AskView{Agent: "worker", Machine: "machine", Task: "TASK-" + strings.Repeat("x", 200), Tool: "Bash"}
	permission := proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash"}
	card := interactionCard(i18n.En, permission, v)
	got := card.Config.Summary.Content
	if !strings.Contains(got, "TASK-") || len([]rune(got)) > 60 {
		t.Errorf("long task was clipped out or the summary is too long: %q", got)
	}

	// A terminal dialog's summary already includes the task and agent place; the shared helper must not add it twice.
	// Cover tasks just over the 20-rune summary-title budget: the clipped title ends in an ellipsis and is not a
	// substring of the full place, so the duplicate check must use the unclipped prefix.
	terminal := proto.Interaction{Kind: proto.IxScreen, Dialog: &dialogwire.Dialog{Question: "Continue?"}}
	v.Terminal = true
	for _, task := range []string{
		"[Docs] Fix the guide",
		"[Docs] Fix the guide!",
		"整理第三季度差旅报销数据并生成部门汇总表格",
	} {
		v.Task = task
		card = interactionCard(i18n.En, terminal, v)
		got = card.Config.Summary.Content
		if n := strings.Count(got, task); n != 1 {
			t.Errorf("terminal summary names %q %d times: %q", task, n, got)
		}
		if !strings.Contains(got, "worker") || !strings.Contains(got, "machine") {
			t.Errorf("terminal summary lost its agent/machine place for %q: %q", task, got)
		}
	}

	// A long terminal question can push that place past the 60-rune cut; reserve room and add the title once.
	v.Task = "[Docs] Fix the guide"
	terminal.Dialog.Question = strings.Repeat("Q", 200)
	card = interactionCard(i18n.En, terminal, v)
	got = card.Config.Summary.Content
	if !strings.Contains(got, v.Task) || strings.Count(got, v.Task) != 1 || len([]rune(got)) > 60 {
		t.Errorf("long terminal summary lost or repeated the task: %q", got)
	}
}

// Every interaction card variant must render its conversation link as a real open_url PageBtn (never inside a callback
// overflow with multi_url/"_open"), keep Dismiss in a callback-only overflow on question cards, and omit invalid URLs.
func TestInteractionCardsNeverPutURLsInOverflow(t *testing.T) {
	const pageURL = "https://example.invalid/s/box/s1"
	validView := assistantwire.AskView{
		Agent: "worker", Machine: "Box", Tool: "Shell",
		OpenLabel: "Open the conversation", OpenURL: pageURL, OpenInline: true,
	}
	manyQs := make([]proto.Question, maxFormQuestions+1)
	for i := range manyQs {
		manyQs[i] = proto.Question{Question: "Q"}
	}
	cases := []struct {
		name         string
		ix           proto.Interaction
		wantOverflow bool
	}{
		{
			name:         "question_single_short",
			ix:           proto.Interaction{ID: "ix_q1", Kind: proto.IxQuestion, Questions: []proto.Question{{Question: "Ship?", Options: []proto.QuestionOption{{Label: "Yes"}, {Label: "No"}}}}},
			wantOverflow: true,
		},
		{
			name:         "question_many_in_app",
			ix:           proto.Interaction{ID: "ix_q2", Kind: proto.IxQuestion, Questions: manyQs},
			wantOverflow: true,
		},
		{
			name:         "question_multi_form",
			ix:           proto.Interaction{ID: "ix_q3", Kind: proto.IxQuestion, Questions: []proto.Question{{Question: "A?"}, {Question: "B?"}}},
			wantOverflow: true,
		},
		{
			name:         "plan",
			ix:           proto.Interaction{ID: "ix_plan", Kind: proto.IxPlan, Plan: "1. Edit\n2. Test"},
			wantOverflow: false,
		},
		{
			name:         "permission",
			ix:           proto.Interaction{ID: "ix_perm", Kind: proto.IxPermission, ToolName: "Bash", Summary: "ls"},
			wantOverflow: false,
		},
		{
			name:         "permission_with_fields",
			ix:           proto.Interaction{ID: "ix_perm_f", Kind: proto.IxPermission, ToolName: "Auth", Fields: []proto.Field{{Key: "tok", Label: "Token"}}},
			wantOverflow: false,
		},
		{
			name:         "screen_dialog",
			ix:           proto.Interaction{ID: "ix_scr_d", Kind: proto.IxScreen, Dialog: &dialogwire.Dialog{Question: "Run?", Options: []dialogwire.Option{{Key: "1", Label: "Yes"}}}},
			wantOverflow: false,
		},
		{
			name:         "screen_raw",
			ix:           proto.Interaction{ID: "ix_scr_r", Kind: proto.IxScreen, Screen: "$ prompt"},
			wantOverflow: false,
		},
		{
			name:         "elicitation_url",
			ix:           proto.Interaction{ID: "ix_el_u", Kind: proto.IxElicitation, Elicitation: &proto.Elicitation{Message: "Sign in", URL: "https://auth.example.invalid/oauth"}},
			wantOverflow: false,
		},
		{
			name:         "elicitation_form",
			ix:           proto.Interaction{ID: "ix_el_f", Kind: proto.IxElicitation, Elicitation: &proto.Elicitation{Message: "Enter key", RequestedSchema: json.RawMessage(`{"properties":{"key":{"title":"API Key"}}}`)}},
			wantOverflow: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			js := interactionCard(i18n.En, tc.ix, validView).JSON()
			if err := botcard.ValidateOverflowActions(js); err != nil {
				t.Fatalf("card failed overflow invariant: %v\n%s", err, js)
			}
			if strings.Contains(js, `"multi_url"`) || strings.Contains(js, `"_open"`) {
				t.Fatalf("card emitted dead overflow URL payload:\n%s", js)
			}
			if got := strings.Contains(js, `"tag":"overflow"`); got != tc.wantOverflow {
				t.Errorf("has overflow = %v, want %v:\n%s", got, tc.wantOverflow, js)
			}
			if !strings.Contains(js, `"type":"open_url"`) || !strings.Contains(js, `"default_url":"`+pageURL+`"`) {
				t.Errorf("card missing open_url PageBtn for %s:\n%s", pageURL, js)
			}
			if !strings.Contains(js, `"pc_url":"`+botcard.SidebarURL(pageURL)+`"`) {
				t.Errorf("card missing SidebarURL pc_url for %s:\n%s", pageURL, js)
			}
		})
	}

	// Non-http(s), port-only empty-hostname, and whitespace OpenURLs are rejected cleanly by openPage.
	for _, bad := range []string{
		"",
		"persona://open/s/box/s1",
		"javascript:alert(1)",
		"example.invalid/no-scheme",
		"https://:443/s/box/s1",
		"https://example.invalid/s/box/s 1",
		" https://example.invalid/s/box/s1 ",
		"https://example.invalid/s/box/s1\n",
	} {
		badView := validView
		badView.OpenURL = bad
		if open, _ := openPage(i18n.En, badView); open != nil {
			t.Errorf("openPage accepted invalid URL %q", bad)
		}
		js := interactionCard(i18n.En, proto.Interaction{ID: "ix_p", Kind: proto.IxPermission, ToolName: "Bash"}, badView).JSON()
		if strings.Contains(js, `"type":"open_url"`) {
			t.Errorf("invalid URL %q leaked open_url button:\n%s", bad, js)
		}
	}
}

// The link an elicitation opens is the one given, exactly; one that reads as one site and opens another is none.
func TestElicitationTargetIsExact(t *testing.T) {
	if lk, host := elicitationTarget(" https://example.com/a?b=c%20d "); lk != "https://example.com/a?b=c%20d" || host != "example.com" {
		t.Fatalf("target %q %q", lk, host)
	}
	for _, bad := range []string{"https://github.com@evil.example/login", "https://user:pw@example.com/", "https:///example.com", "https:example.com", "javascript:alert(1)"} {
		if lk, host := elicitationTarget(bad); lk != "" || host != "" {
			t.Errorf("%q: %q %q", bad, lk, host)
		}
	}
}

// A card closed because its node went away asks again, in the same message, when the same interaction is back within
// the core's grace; past it, or never detached, it stays as it is.
func TestAskDetachedCardComesBack(t *testing.T) {
	f, posts := feishuHub("ou_a", time.Unix(100, 0))
	s := newTestService(t, f)
	now := time.Unix(1000, 0)
	s.ch().now = func() time.Time { return now }
	ix := askQuestion("ix_q")
	s.layer.AskPost(context.Background(), ix)
	s.layer.AskDetached([]string{"ix_q", "ix_unknown"}, time.Minute)
	updates := func() []map[string]any {
		var out []map[string]any
		for _, p := range f.appParams(AppFeishu, FeishuUpdateCard) {
			out = append(out, p)
		}
		return out
	}
	waitFor(t, "the card to close", func() bool { return len(updates()) == 1 })
	if card, _ := updates()[0]["card"].(string); strings.Contains(card, `"callback"`) || s.layer.CardsWaiting() != 0 {
		t.Fatalf("the detached card still asks: %s", card)
	}
	s.layer.AskBack(ix, time.Minute)
	if got := updates(); len(got) != 2 || got[1]["message_id"] != "om_card" || !strings.Contains(got[1]["card"].(string), `"callback"`) {
		t.Fatalf("the card did not ask again: %v", got)
	}
	if s.layer.CardsWaiting() != 1 || len(*posts) != 3 {
		t.Fatalf("cards %d, posts %v", s.layer.CardsWaiting(), *posts)
	}
	// Away past the grace: the card stays closed.
	s.layer.AskDetached([]string{"ix_q"}, time.Minute)
	waitFor(t, "the card to close again", func() bool { return len(updates()) == 3 })
	now = now.Add(2 * time.Minute)
	s.layer.AskBack(ix, time.Minute)
	if len(updates()) != 3 || s.layer.CardsWaiting() != 0 {
		t.Fatalf("a card away past the grace asked again: %v", updates())
	}
}

// A card whose node went away while Feishu had its post but had not answered the message id yet is closed once the id
// comes, and comes back only for the same interaction still up: a card back for another session or an earlier
// generation, or one no longer up, does not take the message (the core's TestFeishuReconnectWhileFirstCardPostAwaitsAcknowledgement drives
// the same path through the fleet).
func TestAskDetachedWhilePostingComesBackForTheSameGeneration(t *testing.T) {
	for _, c := range []struct {
		name string
		up   bool // the interaction is still up when the card comes back
	}{{"still up", true}, {"no longer up", false}} {
		t.Run(c.name, func(t *testing.T) {
			f, _ := feishuHub("ou_a", time.Unix(100, 0))
			received, release := make(chan struct{}), make(chan struct{})
			f.answerAppBlocking(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
				close(received)
				<-release
				return map[string]any{"message_id": "om_card"}, nil
			})
			s := newTestService(t, f)
			now := time.Unix(1000, 0)
			s.ch().now = func() time.Time { return now }
			first := askQuestion("ix_q")
			first.CreatedAt = time.Unix(900, 0)
			next := first
			next.CreatedAt = time.Unix(950, 0) // the same card asked again once the node is back
			other := next
			other.SessionID = "a2" // the same id up for another session
			up := other
			s.ch().pendingIx = func(string) (proto.Interaction, bool) { return up, c.up }
			posted := make(chan struct{})
			go func() {
				defer close(posted)
				s.layer.AskPost(context.Background(), first)
			}()
			<-received
			s.layer.AskDetached([]string{"ix_q"}, time.Minute)
			close(release)
			<-posted
			updates := func() []map[string]any { return f.appParams(AppFeishu, FeishuUpdateCard) }
			waitFor(t, "the card to close", func() bool { return len(updates()) == 1 })
			if got := updates()[0]; got["message_id"] != "om_card" || strings.Contains(got["card"].(string), `"callback"`) {
				t.Fatalf("the card was not closed: %v", got)
			}
			s.layer.AskBack(other, time.Minute)
			if len(updates()) != 1 || s.layer.CardsWaiting() != 0 {
				t.Fatalf("another session took the card: %v", updates())
			}
			s.layer.AskBack(next, time.Minute) // while the id is up for the other session
			if len(updates()) != 1 || s.layer.CardsWaiting() != 0 {
				t.Fatalf("the card came back while its id is up for another session: %v", updates())
			}
			up = next
			s.layer.AskBack(first, time.Minute) // an earlier generation's
			if len(updates()) != 1 || s.layer.CardsWaiting() != 0 {
				t.Fatalf("an earlier generation took the card: %v", updates())
			}
			s.layer.AskBack(next, time.Minute)
			want := 1
			if c.up {
				want = 2
			}
			if got := updates(); len(got) != want || (c.up && !strings.Contains(got[1]["card"].(string), `"callback"`)) {
				t.Fatalf("updates %v, want %d", got, want)
			}
			if posts := f.appParams(AppFeishu, FeishuPost); len(posts) != 1 {
				t.Fatalf("posted %d cards", len(posts))
			}
		})
	}
}

func TestAskCardBackOccurrenceAndSessionSafety(t *testing.T) {
	t.Run("replacement_posted_while_reopen_in_flight", func(t *testing.T) {
		f, _ := feishuHub("ou_a", time.Unix(100, 0))
		s := newTestService(t, f)
		now := time.Unix(1000, 0)
		s.ch().now = func() time.Time { return now }

		ix1 := askQuestion("ix_q")
		ix1.CreatedAt = time.Unix(900, 0)
		ix2 := askQuestion("ix_q")
		ix2.CreatedAt = time.Unix(950, 0)

		var mu sync.Mutex
		nextMsgID := "om_1"
		currentPending := ix1
		var om1Completed []string
		f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
			mu.Lock()
			id := nextMsgID
			mu.Unlock()
			return map[string]any{"message_id": id}, nil
		})
		s.ch().pendingIx = func(string) (proto.Interaction, bool) {
			mu.Lock()
			defer mu.Unlock()
			return currentPending, true
		}

		detachClosed := make(chan struct{})
		reopenStarted := make(chan struct{})
		releaseReopen := make(chan struct{})
		replacedClosed := make(chan struct{})
		var detachOnce, reopenOnce, replacedOnce sync.Once

		f.answerAppBlocking(AppFeishu, FeishuUpdateCard, func(p json.RawMessage) (any, error) {
			var m map[string]any
			_ = json.Unmarshal(p, &m)
			mid, _ := m["message_id"].(string)
			card, _ := m["card"].(string)
			isOpen := strings.Contains(card, `"callback"`)
			if mid == "om_1" && isOpen {
				reopenOnce.Do(func() { close(reopenStarted) })
				<-releaseReopen
			}
			mu.Lock()
			if mid == "om_1" {
				om1Completed = append(om1Completed, card)
				n := len(om1Completed)
				mu.Unlock()
				if n == 1 && !isOpen {
					detachOnce.Do(func() { close(detachClosed) })
				}
				if n == 2 && !isOpen {
					replacedOnce.Do(func() { close(replacedClosed) })
				}
			} else {
				mu.Unlock()
			}
			return map[string]any{}, nil
		})

		s.layer.AskPost(context.Background(), ix1)
		s.layer.AskDetached([]string{"ix_q"}, time.Minute)
		<-detachClosed

		backDone := make(chan struct{})
		go func() {
			defer close(backDone)
			s.layer.AskBack(ix1, time.Minute)
		}()
		<-reopenStarted

		// While ix1's reopen update is in flight, a newer same-ID occurrence ix2 is
		// posted and closes om_1 before ix1's stale reopen finishes.
		mu.Lock()
		nextMsgID = "om_2"
		currentPending = ix2
		mu.Unlock()
		s.layer.AskPost(context.Background(), ix2)
		<-replacedClosed

		close(releaseReopen)
		<-backDone

		mu.Lock()
		last := om1Completed[len(om1Completed)-1]
		mu.Unlock()
		if strings.Contains(last, `"callback"`) {
			t.Fatalf("superseded detached card om_1 was left open with active buttons: %s", last)
		}
		var kept botCard
		var ok bool
		s.chat().book(context.Background(), func(b chatBook) { kept, ok = b.Card("ix_q") })
		if !ok || kept.MessageID != "om_2" || !kept.Ix.CreatedAt.Equal(ix2.CreatedAt) {
			t.Fatalf("replacement card entry was clobbered: ok=%v card=%+v", ok, kept)
		}
	})

	t.Run("replacement_preserved_when_old_state_not_pending", func(t *testing.T) {
		f, _ := feishuHub("ou_a", time.Unix(100, 0))
		s := newTestService(t, f)
		now := time.Unix(1000, 0)
		s.ch().now = func() time.Time { return now }

		ix1 := askQuestion("ix_q")
		ix1.CreatedAt = time.Unix(900, 0)
		ix2 := askQuestion("ix_q")
		ix2.CreatedAt = time.Unix(950, 0)

		var mu sync.Mutex
		nextMsgID := "om_1"
		pending := true
		f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
			mu.Lock()
			id := nextMsgID
			mu.Unlock()
			return map[string]any{"message_id": id}, nil
		})
		s.ch().state = func(string) (bool, bool) {
			mu.Lock()
			defer mu.Unlock()
			return !pending, pending
		}

		detachClosed := make(chan struct{})
		reopenStarted := make(chan struct{})
		releaseReopen := make(chan struct{})
		var detachOnce, reopenOnce sync.Once
		f.answerAppBlocking(AppFeishu, FeishuUpdateCard, func(p json.RawMessage) (any, error) {
			var m map[string]any
			_ = json.Unmarshal(p, &m)
			card, _ := m["card"].(string)
			if strings.Contains(card, `"callback"`) {
				reopenOnce.Do(func() { close(reopenStarted) })
				<-releaseReopen
			} else {
				detachOnce.Do(func() { close(detachClosed) })
			}
			return map[string]any{}, nil
		})

		s.layer.AskPost(context.Background(), ix1)
		s.layer.AskDetached([]string{"ix_q"}, time.Minute)
		<-detachClosed

		backDone := make(chan struct{})
		go func() {
			defer close(backDone)
			s.layer.AskBack(ix1, time.Minute)
		}()
		<-reopenStarted

		// Post replacement ix2 as om_2, then make AskState report not pending so
		// feishuCardBack enters its post-update cleanup branch.
		mu.Lock()
		nextMsgID = "om_2"
		mu.Unlock()
		s.layer.AskPost(context.Background(), ix2)
		mu.Lock()
		pending = false
		mu.Unlock()

		close(releaseReopen)
		<-backDone

		var kept botCard
		var ok bool
		s.chat().book(context.Background(), func(b chatBook) { kept, ok = b.Card("ix_q") })
		if !ok || kept.MessageID != "om_2" || !kept.Ix.CreatedAt.Equal(ix2.CreatedAt) {
			t.Fatalf("cleanup for om_1 clobbered live replacement om_2: ok=%v card=%+v", ok, kept)
		}
	})

	t.Run("superseded_on_hub_without_feishu_replacement", func(t *testing.T) {
		f, _ := feishuHub("ou_a", time.Unix(100, 0))
		s := newTestService(t, f)
		now := time.Unix(1000, 0)
		s.ch().now = func() time.Time { return now }

		ix1 := askQuestion("ix_q")
		ix1.CreatedAt = time.Unix(900, 0)
		ix2 := askQuestion("ix_q")
		ix2.CreatedAt = time.Unix(950, 0)

		var mu sync.Mutex
		currentPending := ix1
		var om1Completed []string
		s.ch().pendingIx = func(string) (proto.Interaction, bool) {
			mu.Lock()
			defer mu.Unlock()
			return currentPending, true
		}

		detachClosed := make(chan struct{})
		reopenStarted := make(chan struct{})
		releaseReopen := make(chan struct{})
		var detachOnce, reopenOnce sync.Once
		f.answerAppBlocking(AppFeishu, FeishuUpdateCard, func(p json.RawMessage) (any, error) {
			var m map[string]any
			_ = json.Unmarshal(p, &m)
			card, _ := m["card"].(string)
			isOpen := strings.Contains(card, `"callback"`)
			if isOpen {
				reopenOnce.Do(func() { close(reopenStarted) })
				<-releaseReopen
			}
			mu.Lock()
			om1Completed = append(om1Completed, card)
			n := len(om1Completed)
			mu.Unlock()
			if n == 1 && !isOpen {
				detachOnce.Do(func() { close(detachClosed) })
			}
			return map[string]any{}, nil
		})

		s.layer.AskPost(context.Background(), ix1)
		s.layer.AskDetached([]string{"ix_q"}, time.Minute)
		<-detachClosed

		backDone := make(chan struct{})
		go func() {
			defer close(backDone)
			s.layer.AskBack(ix1, time.Minute)
		}()
		<-reopenStarted

		// Hub moved to a newer same-ID occurrence ix2 while ID-only AskState still
		// reports pending=true and no replacement card was posted to Feishu.
		mu.Lock()
		currentPending = ix2
		mu.Unlock()

		close(releaseReopen)
		<-backDone

		mu.Lock()
		last := om1Completed[len(om1Completed)-1]
		mu.Unlock()
		if strings.Contains(last, `"callback"`) {
			t.Fatalf("superseded card remained open after hub moved to newer occurrence: %s", last)
		}
		if s.layer.CardsWaiting() != 0 {
			t.Fatalf("superseded card stayed in ledger: waiting=%d", s.layer.CardsWaiting())
		}
	})

	t.Run("foreign_session_cannot_hijack_posted_detached_card", func(t *testing.T) {
		f, _ := feishuHub("ou_a", time.Unix(100, 0))
		s := newTestService(t, f)
		now := time.Unix(1000, 0)
		s.ch().now = func() time.Time { return now }

		ix1 := askQuestion("ix_q")
		ix1.CreatedAt = time.Unix(900, 0)
		foreign := ix1
		foreign.SessionID = "a2"
		foreign.CreatedAt = time.Unix(950, 0)
		older := ix1
		older.CreatedAt = time.Unix(800, 0)
		reconnected := ix1
		reconnected.CreatedAt = time.Unix(950, 0)

		s.layer.AskPost(context.Background(), ix1)
		s.layer.AskDetached([]string{"ix_q"}, time.Minute)
		updates := func() []map[string]any { return f.appParams(AppFeishu, FeishuUpdateCard) }
		waitFor(t, "detached card to close", func() bool { return len(updates()) == 1 })

		s.layer.AskBack(foreign, time.Minute)
		if len(updates()) != 1 || s.layer.CardsWaiting() != 0 {
			t.Fatalf("foreign session hijacked detached card: updates=%d waiting=%d", len(updates()), s.layer.CardsWaiting())
		}
		s.layer.AskBack(older, time.Minute)
		if len(updates()) != 1 || s.layer.CardsWaiting() != 0 {
			t.Fatalf("older generation hijacked detached card: updates=%d waiting=%d", len(updates()), s.layer.CardsWaiting())
		}

		// The detached card must still be preserved for its real owner session.
		s.layer.AskBack(reconnected, time.Minute)
		if got := updates(); len(got) != 2 || !strings.Contains(got[1]["card"].(string), `"callback"`) || s.layer.CardsWaiting() != 1 {
			t.Fatalf("owner session could not reopen its detached card: updates=%v waiting=%d", got, s.layer.CardsWaiting())
		}
	})
}

func TestAskBackPreservesDeadlineNudge(t *testing.T) {
	f, _ := feishuHub("ou_a", time.Unix(100, 0))
	f.answerApp(assistantwire.AppNotify, NotifyQuietGet, func(json.RawMessage) (any, error) {
		return map[string]any{"quiet": false}, nil
	})
	s := newTestService(t, f)

	var clockMu sync.Mutex
	now := time.Date(2027, time.January, 2, 10, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	setNow := func(v time.Time) {
		clockMu.Lock()
		now = v
		clockMu.Unlock()
	}
	s.ch().now = getNow
	s.chat().fbot().now = getNow

	ix := askQuestion("ix_deadline")
	ix.CreatedAt = getNow()
	ix.ExpiresAt = ix.CreatedAt.Add(20 * time.Minute)
	f.answerApp(assistantwire.AppInteractions, InteractionsGet, func(json.RawMessage) (any, error) {
		return map[string]any{"ok": true, "interaction": ix}, nil
	})
	s.ch().pendingIx = func(id string) (proto.Interaction, bool) {
		if id == ix.ID {
			return ix, true
		}
		return proto.Interaction{}, false
	}

	ctx := context.Background()
	s.layer.AskPost(ctx, ix)

	// Halfway through the 20m lifetime (10:10), deadline nudge fires once (before 60m ordinary nudge_after).
	setNow(ix.CreatedAt.Add(11 * time.Minute))
	s.layer.NudgeTick(ctx)
	if texts := f.appParams(AppFeishu, FeishuText); len(texts) != 1 {
		t.Fatalf("deadline nudge sends = %d, want 1", len(texts))
	}
	if !s.layer.CardNudged(ix.ID) {
		t.Fatal("CardNudged = false after deadline nudge, want true")
	}

	// Brief node disconnect + reconnect within resumeGrace reopens the detached card.
	s.layer.AskDetached([]string{ix.ID}, time.Minute)
	updates := func() []map[string]any { return f.appParams(AppFeishu, FeishuUpdateCard) }
	waitFor(t, "detached card to close", func() bool { return len(updates()) == 1 })

	setNow(ix.CreatedAt.Add(11*time.Minute + 30*time.Second))
	s.layer.AskBack(ix, time.Minute)
	if len(updates()) != 2 {
		t.Fatalf("reopen updates = %d, want 2", len(updates()))
	}
	if !s.layer.CardNudged(ix.ID) {
		t.Error("CardNudged dropped after AskBack, want true")
	}

	// Advance past half of remaining lifetime after reopen (still before expiry & ordinary nudge): must not nudge again.
	setNow(ix.CreatedAt.Add(17 * time.Minute))
	s.layer.NudgeTick(ctx)
	if texts := f.appParams(AppFeishu, FeishuText); len(texts) != 1 {
		t.Fatalf("duplicate deadline nudge after AskBack: sends = %d, want 1", len(texts))
	}
}
