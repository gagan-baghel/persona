package prompts

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// injectedFixtures is shared with the apps (web, Android, Apple read the same cases for their fallback):
//
//	UPDATE_GOLDEN=1 go test ./internal/prompts -run Injected
const injectedFixtures = "../../../spec/fixtures/injected/cases.json"

// injectedSplit names the cases reworded after their shared copy froze, each with the file under split/ that holds its
// current form (spec/fixtures/injected/README.md, "split/"). cases.json keeps the frozen copy as it is, so a reader
// that does not load split/ keeps passing; the hub, the web and Apple read split/ and take its cases instead. A shared
// expectation would otherwise stop any one client from changing the wording.
var injectedSplit = map[string]string{"system_lost_tasks": "split/lost_tasks.json"}

type injectedCase struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Source      string          `json:"source"`
	Input       injectedInput   `json:"input"`
	Expected    *proto.Injected `json:"expected"`
}

type injectedInput struct {
	Text string `json:"text"`
}

func injectedCases() []injectedCase {
	due := time.Date(2026, 11, 5, 9, 0, 0, 0, time.UTC)
	c := func(name, desc, source, text string, want *proto.Injected) injectedCase {
		return injectedCase{Name: name, Description: desc, Source: source, Input: injectedInput{text}, Expected: want}
	}
	notice := "server/internal/prompts/assistant/task_notice.md"
	run := "server/internal/prompts/assistant/task_run.md"
	return []injectedCase{
		c("task_done", "任务做完的通知：只留标题、电脑和一句话。", notice,
			RenderTaskNotice(TaskNotice{Title: "README 去掉扩展列表", Machine: "公司电脑", State: "done", Text: "改好了，PR 在这里。"}),
			&proto.Injected{Kind: "task_notice", State: "done", Title: "README 去掉扩展列表", Machine: "公司电脑", Line: "任务「README 去掉扩展列表」做完了"}),
		c("task_needs", "任务在等用户：带着提问也只显示一句话。", notice,
			RenderTaskNotice(TaskNotice{Title: "升级依赖", Machine: "家里的 Mac", State: "needs", Ask: "- 要不要一起升级测试框架？（选项：要 / 不要）"}),
			&proto.Injected{Kind: "task_notice", State: "needs", Title: "升级依赖", Machine: "家里的 Mac", Line: "任务「升级依赖」在等你"}),
		c("task_interrupted_after_needs", "先等过用户、后被打断：以最后的状态为准。", notice,
			RenderTaskNotice(TaskNotice{Title: "修登录页", State: "interrupted", Earlier: []string{"等过用户"}, Text: "API Error: overloaded"}),
			&proto.Injected{Kind: "task_notice", State: "interrupted", Title: "修登录页", Line: "任务「修登录页」被打断了"}),
		c("task_done_reporting", "从 /agent 这类对话派出的任务做完：说法不同，也只显示一句话。", notice,
			RenderTaskNotice(TaskNotice{Title: "提 MR 修掉它", Machine: "公司电脑", State: "done", Text: "MR 提好了。", Reporting: true}),
			&proto.Injected{Kind: "task_notice", State: "done", Title: "提 MR 修掉它", Machine: "公司电脑", Line: "任务「提 MR 修掉它」做完了"}),
		c("task_failed", "任务没开起来，没有电脑名。", notice,
			RenderTaskNotice(TaskNotice{Title: "整理周报", State: "failed", Text: "rpc: connection closed"}),
			&proto.Injected{Kind: "task_notice", State: "failed", Title: "整理周报", Line: "任务「整理周报」没开起来"}),
		c("task_title_with_brackets", "标题里有括号和书名号也能取对。", notice,
			RenderTaskNotice(TaskNotice{Title: "改「设置（外观）」页", Machine: "公司电脑", State: "done"}),
			&proto.Injected{Kind: "task_notice", State: "done", Title: "改「设置（外观）」页", Machine: "公司电脑", Line: "任务「改「设置（外观）」页」做完了"}),
		c("followup_once_late", "晚到的一次性跟进：说明行不进 detail。", run,
			RenderTaskRun(TaskRun{Label: "看看 CI", Once: true, Late: "25 分钟", Due: due, Prompt: "看一下 CI 有没有过，过了就合并。"}),
			&proto.Injected{Kind: "followup", State: "once", Title: "看看 CI", Line: "跟进「看看 CI」到时间了", Detail: "看一下 CI 有没有过，过了就合并。"}),
		c("followup_daily_kb", "每天的定时任务：去掉末尾的知识库提示。", run,
			RenderTaskRun(TaskRun{Label: "早报", Due: due, Prompt: "整理今天的日程。\n\n再看看邮件。", KBHint: true}),
			&proto.Injected{Kind: "followup", State: "daily", Title: "早报", Line: "定时任务「早报」开始运行", Detail: "整理今天的日程。\n\n再看看邮件。"}),
		c("followup_interval_continued", "按间隔运行、接着自己的对话。", run,
			RenderTaskRun(TaskRun{Label: "盯部署", Interval: true, Every: "30 分钟", Due: due, Prompt: "看部署好了没有。", Continued: true}),
			&proto.Injected{Kind: "followup", State: "interval", Title: "盯部署", Line: "定时任务「盯部署」开始运行", Detail: "看部署好了没有。"}),
		c("followup_interval_push_asked", "只在它自己提醒时推送的任务：那句说明在首段，不进 detail（#2396）。", run,
			RenderTaskRun(TaskRun{Label: "新邮件", Interval: true, Every: "5 分钟", Due: due, Prompt: "看看邮箱有没有新邮件，有就告诉我。", PushAsked: true}),
			&proto.Injected{Kind: "followup", State: "interval", Title: "新邮件", Line: "定时任务「新邮件」开始运行", Detail: "看看邮箱有没有新邮件，有就告诉我。"}),
		c("followup_wake", "叫醒等待中的 Agent。", "server/internal/prompts/agents/wake.md",
			RenderAgentWake(AgentWake{Attempt: 2, Wait: "CI 跑完", Then: "合并", Agent: "构建", AgentLine: "好了"}),
			&proto.Injected{Kind: "followup", State: "wake", Title: "CI 跑完", Line: "Persona 叫醒了它：看看「CI 跑完」好了没有"}),
		c("system_lost_tasks", "助手所在电脑上的 Persona 重启，丢了后台任务：数出几个。", "server/internal/prompts/assistant/lost_tasks.md",
			RenderLostTasks([]string{"npm test", "监控 CI"}),
			&proto.Injected{Kind: "system", State: "lost_tasks", Line: "助手所在电脑上的 Persona 重启过，2 个后台任务停了"}),
		c("snapshot_before", "前面带着实时快照块的也认。", notice,
			RenderTurnContext(TurnContext{Sections: []TurnSection{{Text: "- 现在：……"}}})+"\n"+RenderTaskNotice(TaskNotice{Title: "跑测试", State: "done"}),
			&proto.Injected{Kind: "task_notice", State: "done", Title: "跑测试", Line: "任务「跑测试」做完了"}),
		c("snapshot_before_persona", "旧名字 <persona-context> 的快照块也认（历史消息、旧 node，#3182）。", notice,
			"<persona-context>\n实时快照：……\n</persona-context>\n"+RenderTaskNotice(TaskNotice{Title: "跑测试", State: "done"}),
			&proto.Injected{Kind: "task_notice", State: "done", Title: "跑测试", Line: "任务「跑测试」做完了"}),
		c("contexts_before_persona", "前面带着有属性的 <persona-context> 块的也认。", notice,
			`<persona-context kind="context" title="引用的消息" url="">`+"\n引用\n</persona-context>\n"+RenderTaskNotice(TaskNotice{Title: "跑测试", State: "done"}),
			&proto.Injected{Kind: "task_notice", State: "done", Title: "跑测试", Line: "任务「跑测试」做完了"}),
		c("user_bell_without_marker", "用户自己打的「🔔 任务…」没有通知的说明行：不认。", notice,
			"🔔 任务「买菜」做完了\n帮我记一下", nil),
		c("user_alarm_plain", "用户自己打的「⏰ 明天提醒我」：不认。", run, "⏰ 明天八点提醒我开会", nil),
		c("plain_text", "普通的话不认。", "docs/protocol/protocol.md「Messages injected by Persona」", "帮我看看这个 PR", nil),
	}
}

func TestParseInjected(t *testing.T) {
	cases := injectedCases()
	for _, c := range cases {
		got := ParseInjected(c.Input.Text)
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(c.Expected)
		if !bytes.Equal(g, w) {
			t.Errorf("%s: got %s, want %s", c.Name, g, w)
		}
	}
	// cases.json keeps each split case's frozen copy as it is on disk; its current form goes to its split/ file.
	frozen := map[string]injectedCase{}
	if raw, err := os.ReadFile(injectedFixtures); err == nil {
		var f struct {
			Cases []injectedCase `json:"cases"`
		}
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Fatal(err)
		}
		for _, c := range f.Cases {
			if _, ok := injectedSplit[c.Name]; ok {
				frozen[c.Name] = c
			}
		}
	}
	var shared []injectedCase
	split := map[string][]injectedCase{}
	for _, c := range cases {
		file, ok := injectedSplit[c.Name]
		if !ok {
			shared = append(shared, c)
			continue
		}
		old, ok := frozen[c.Name]
		if !ok {
			t.Fatalf("%s has no frozen copy of %s to keep", injectedFixtures, c.Name)
		}
		shared = append(shared, old)
		split[file] = append(split[file], c)
	}
	// The shape every spec/fixtures domain has (spec/README.md "夹具约定"); a split file also names what it replaces.
	golden := map[string]any{injectedFixtures: struct {
		Version int            `json:"version"`
		Cases   []injectedCase `json:"cases"`
	}{1, shared}}
	for file, cs := range split {
		var names []string
		for _, c := range cs {
			names = append(names, c.Name)
		}
		golden[filepath.Join(filepath.Dir(injectedFixtures), file)] = struct {
			Version  int            `json:"version"`
			Replaces []string       `json:"replaces"`
			Cases    []injectedCase `json:"cases"`
		}{1, names, cs}
	}
	for file, v := range golden {
		b, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		b = append(b, '\n')
		if os.Getenv("UPDATE_GOLDEN") != "" {
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, b, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		have, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("%v (UPDATE_GOLDEN=1 writes it)", err)
		}
		if !bytes.Equal(have, b) {
			t.Errorf("%s is out of date (UPDATE_GOLDEN=1 rewrites it)", file)
		}
	}
}

// The notice's first line comes first whatever else the template grows: what the apps key on.
func TestInjectedTemplatesKeepTheirHead(t *testing.T) {
	for _, s := range []string{"done", "needs", "interrupted", "failed"} {
		if ParseInjected(RenderTaskNotice(TaskNotice{Title: "x", State: s, Ask: "a", Text: "b", Earlier: []string{"做完过一次"}})) == nil {
			t.Errorf("task notice %s not recognised", s)
		}
	}
}

// The continue after a usage limit reset (#1710) is one line, as a wake is.
func TestParseInjectedLimitContinue(t *testing.T) {
	got := ParseInjected(RenderAgentLimitContinue(""))
	if got == nil || got.Kind != proto.InjectedFollowup || got.State != "limit_continue" || got.Line != "用量额度重置了，Persona 让它接着做" {
		t.Fatalf("ParseInjected = %+v", got)
	}
	if ParseInjected("⏰（Persona 叫你接着做）") != nil {
		t.Fatal("a bare head taken for the continue")
	}
}

// A follow-up (supervision) message (#3124) is a system line, read off its head and marker; a user's line that looks like its head is not.
func TestParseInjectedSupervisionLevels(t *testing.T) {
	for _, level := range []string{"info", "triage", "user"} {
		text := RenderSupervise(Supervise{Level: level, Entries: []SuperviseEntry{{ID: "todo_example", Title: "Example task", Kind: "idle"}}})
		if got := ParseInjected(text); got == nil || got.Level != level {
			t.Fatalf("level %s: %+v", level, got)
		}
	}
	legacy := "📋 督办：你派出去的任务有 1 个要你处理\n（这是 Persona 的督办消息，不是用户发的。）"
	if got := ParseInjected(legacy); got == nil || got.Level != "triage" {
		t.Fatalf("legacy default: %+v", got)
	}
}

func TestParseInjectedSupervise(t *testing.T) {
	text := RenderSupervise(Supervise{Entries: []SuperviseEntry{{ID: "todo_1", Title: "部署", Kind: "review"}, {ID: "todo_2", Title: "修崩溃", Kind: "idle"}}})
	got := ParseInjected("<persona-context>快照</persona-context>\n" + text)
	if got == nil || got.Kind != proto.InjectedSystem || got.State != "supervise" || got.Line != "督办：2 个派出去的任务要处理" {
		t.Fatalf("ParseInjected = %+v", got)
	}
	if ParseInjected("📋 督办：你派出去的任务有 2 个要你处理\n我自己写的") != nil {
		t.Fatal("a user's text taken for a 督办 message")
	}
}

// An inbox note for a conversation an item was handed to (#1194) is a system line, read off its head and marker; a
// user's line that looks like its head is not.
func TestParseInjectedInboxHandoff(t *testing.T) {
	text := RenderInboxHandoffNote(InboxHandoffNote{ID: "lark:f1:100", Title: "改「报价（周五）」", Note: "示例用户驳回了你的建议。"})
	got := ParseInjected(text)
	if got == nil || got.Kind != proto.InjectedSystem || got.State != "inbox" || got.Title != "改「报价（周五）」" ||
		got.Line != "收件箱「改「报价（周五）」」有了下文" {
		t.Fatalf("ParseInjected = %+v", got)
	}
	if ParseInjected("📥 收件箱事件「报价」有了下文\n我自己写的") != nil {
		t.Fatal("a user's text taken for an inbox note")
	}
}

func TestParseInjectedApprovalResult(t *testing.T) {
	body := "Approval ix_test is approved and is no longer pending. Retry with exactly this input: {\"command\":\"printf example\"}."
	marker := ApprovalResultMarker("ix_test", "approved", "approval", "Command <example> & test")
	want := `<persona-approval-result>{"id":"ix_test","status":"approved","kind":"approval","summary":"Command \u003cexample\u003e \u0026 test"}</persona-approval-result>`
	if marker != want {
		t.Fatalf("canonical marker = %q", marker)
	}
	text := marker + "\n" + body
	if in := ParseInjected("<persona-context>Example context</persona-context>\n" + text); in == nil || in.Kind != proto.InjectedSystem ||
		in.State != "approval_approved" || in.Title != "Command <example> & test" || in.Detail != body || in.Line != "已批准工具重试 · Command <example> & test" {
		t.Fatalf("approval result = %+v", in)
	}
	for _, invalid := range []string{
		marker,
		ProtectUserMessage(text),
		strings.Replace(text, `"id":`, `"id":"other","id":`, 1),
		strings.Replace(text, `"summary":`, `"tool_input":"example","summary":`, 1),
		strings.Replace(text, `"summary":"Command \u003cexample\u003e \u0026 test"`, `"summary":null`, 1),
		strings.Replace(text, `,"summary":"Command \u003cexample\u003e \u0026 test"`, "", 1),
		strings.Replace(text, `"ix_test","status"`, `"ix_test", "status"`, 1),
		strings.Replace(text, `"kind":"approval"`, `"kind":"question"`, 1),
		strings.Replace(text, `\u003c`, `<`, 1),
		strings.Replace(text, `}</persona-approval-result>`, `}{}</persona-approval-result>`, 1),
	} {
		if in := ParseInjected(invalid); in != nil {
			t.Errorf("accepted noncanonical or user-authored approval %q: %+v", invalid, in)
		}
	}
}

func TestParseInjectedLegacyApprovalResult(t *testing.T) {
	for text, want := range map[string]string{
		"Approval agy-example is approved and is no longer pending. Retry once.":                                                                          "approval_approved",
		"Approval ix_test is denied and is no longer pending.":                                                                                            "approval_denied",
		"Approval ix_test is expired and is no longer pending. Work stopped.":                                                                             "approval_expired",
		"Approval ix_test is cancelled and is no longer pending.":                                                                                         "approval_cancelled",
		"Approval ix_test is cancelled and is no longer pending. " + ApprovalRestartCancelledText:                                                         "approval_invalidated",
		"Approval ix_test is left with an uncertain execution outcome and is no longer pending.":                                                          "approval_failed",
		"Question ix_test was cancelled by a restart or upgrade and is no longer pending.":                                                                "approval_question_invalidated",
		"Approval ix_test is no longer pending. Its one-time continuation was already consumed or is no longer available. Do not retry it automatically.": "approval_consumed",
	} {
		if in := ParseInjected(text); in == nil || in.Kind != proto.InjectedSystem || in.State != want || in.Title != "" || in.Detail != text {
			t.Errorf("legacy result %q = %+v, want %s", text, in, want)
		}
		if in := ParseInjected(ProtectUserMessage(text)); in != nil {
			t.Errorf("user copy of %q = %+v", text, in)
		}
	}
	for _, text := range []string{
		"Approval ix_test is unexpected and is no longer pending.",
		"Approval ix_test is approved and is no longer pending.com",
		"Approval ix_test is no longer pending.",
		"Question ix_test was cancelled and is no longer pending.",
	} {
		if in := ParseInjected(text); in != nil {
			t.Errorf("classified lookalike %q: %+v", text, in)
		}
	}
}

func TestParseInjectedAskLater(t *testing.T) {
	q := "今晚几点提醒你？"
	long := strings.Repeat("长", 80)
	for _, c := range []struct {
		name         string
		later        AskLater
		state, title string
		line         string
	}{
		{"answered", AskLater{Questions: []string{q}, Answers: []AskTodoChoice{{Question: q, Choice: "到家时"}}},
			"ask_answered", "到家时", "你回答了：到家时"},
		{"some answered, one over two lines", AskLater{Questions: []string{"A？", "B → C？", "D？"}, Missing: true,
			Answers: []AskTodoChoice{{Question: "A？", Choice: "好"}, {Question: "B → C？", Choice: "第一行\n      第二行"}}},
			"ask_answered", "好 · 第一行 第二行", "你回答了：好 · 第一行 第二行"},
		{"a long answer", AskLater{Questions: []string{q}, Answers: []AskTodoChoice{{Question: q, Choice: long}}},
			"ask_answered", strings.Repeat("长", 59) + "…", "你回答了：" + strings.Repeat("长", 59) + "…"},
		{"expired", AskLater{Questions: []string{q}, Expired: "已经记成待办了。"}, "ask_expired", "", "问题到时间了，卡片上没有回答"},
		{"expired after the user wrote", AskLater{Questions: []string{q}, Spoke: true}, "ask_expired", "", "问题到时间了，卡片上没有回答"},
		{"closed", AskLater{Questions: []string{q}}, "ask_closed", "", "问题卡片关掉了，没有回答"},
	} {
		c.later.When = "11-13 12:48"
		got := ParseInjected(RenderAskLater(c.later))
		if got == nil || got.Kind != proto.InjectedSystem || got.State != c.state || got.Title != c.title || got.Line != c.line {
			t.Errorf("%s: ParseInjected = %+v", c.name, got)
		}
	}
	// Behind the turn's context, as the node sends it.
	if got := ParseInjected(RenderTurnContext(TurnContext{Sections: []TurnSection{{Text: "- 现在：……"}}}) + "\n" + RenderAskLater(AskLater{When: "11-13 12:48", Questions: []string{q}})); got == nil || got.State != "ask_closed" {
		t.Errorf("behind a context: %+v", got)
	}
	if ParseInjected("🔔 你 11-13 12:48 用 ask_user 问过用户（wait: false，当时没有等回答）：\n- 我自己写的") != nil {
		t.Fatal("a user's text taken for an ask_later message")
	}
}

// The message telling a conversation how the to-do its question became ended (assistant/ask_answer) is Persona's,
// in each of its forms; the owner's own words that only start like it are not (#24324).
func TestParseInjectedAskTodoAnswer(t *testing.T) {
	q := []string{"出发前要提醒你带伞吗？", "几点出发？"}
	choices := []AskTodoChoice{{Question: q[0], Choice: "要"}, {Question: q[1], Choice: "八点", Reason: "赶车"}}
	for _, c := range []struct {
		name  string
		a     AskTodoAnswer
		state string
	}{
		{"answered in the to-do", AskTodoAnswer{Questions: q, Choices: choices, Several: true}, "ask_todo_answered"},
		{"answered in its topic", AskTodoAnswer{Questions: q[:1], Choices: []AskTodoChoice{{Choice: "要"}}, Thread: true}, "ask_todo_answered"},
		{"taken by default", AskTodoAnswer{Questions: q, Choices: choices, Defaulted: true, Deadline: "12-02 21:00"}, "ask_todo_defaulted"},
		{"closed without an answer", AskTodoAnswer{Questions: q, Dropped: true}, "ask_todo_dropped"},
	} {
		c.a.When, c.a.TodoID = "12-02 20:30", "todo_ask_0a1b2c"
		text := RenderAskTodoAnswer(c.a)
		got := ParseInjected(text)
		if got == nil || got.Kind != proto.InjectedSystem || got.State != c.state || got.Line == "" {
			t.Errorf("%s: ParseInjected = %+v\n%s", c.name, got, text)
		}
	}
	head := "🔔 你 12-02 20:30 用 ask_user 问过用户，到点没人回，转成了待办 todo_ask_0a1b2c。当时问的是：\n"
	if ParseInjected(head+"- 我自己写的") != nil {
		t.Fatal("the owner's text with the notice's first line taken for the notice")
	}
}

func TestParseAskLaterAnswers(t *testing.T) {
	raw := RenderAskLater(AskLater{
		When:      "12-03 21:00",
		Questions: []string{"Add tomorrow's event to reminders?", "Notify me later?", "Deploy?", "Deploy? → stage"},
		Answers: []AskTodoChoice{
			{Question: "Add tomorrow's event to reminders?", Choice: "Don't add"},
			{Question: "Notify me later?", Choice: "No\n  thanks"},
			{Question: "Deploy?", Choice: "Yes → staging → canary"},
			{Question: "Deploy? → stage", Choice: "Skip → keep current"},
		},
	})
	wrapped := RenderCardWakeRetry(CardWakeRetry{Language: "English", Original: raw, OwnerAnswer: true})
	for _, sample := range []struct {
		name, text string
	}{
		{"raw", raw},
		{"retry_wrapped", wrapped},
	} {
		t.Run(sample.name, func(t *testing.T) {
			got := ParseAskLaterAnswers(sample.text)
			if len(got) != 4 ||
				got[0].Question != "Add tomorrow's event to reminders?" || got[0].Choice != "Don't add" ||
				got[1].Question != "Notify me later?" || got[1].Choice != "No thanks" ||
				got[2].Question != "Deploy?" || got[2].Choice != "Yes → staging → canary" ||
				got[3].Question != "Deploy? → stage" || got[3].Choice != "Skip → keep current" {
				t.Fatalf("ParseAskLaterAnswers(%s) = %+v", sample.name, got)
			}
		})
	}
	if got := ParseAskLaterAnswers("用户在卡片上回答了：\n- Q → A"); len(got) != 0 {
		t.Fatalf("ParseAskLaterAnswers accepted text without ask_later marker: %+v", got)
	}
	expired := RenderAskLater(AskLater{When: "12-03 21:00", Questions: []string{"Q?"}, Expired: "Moved to to-do."})
	if got := ParseAskLaterAnswers(expired); len(got) != 0 {
		t.Fatalf("ParseAskLaterAnswers returned answers for expired card: %+v", got)
	}
}

func TestParseInjectedRoutedCard(t *testing.T) {
	for _, tc := range []struct {
		name      string
		data      RoutedCard
		src       *proto.MessageSource
		retryLang string
	}{
		{"zh-Hans supervision", RoutedCard{Language: "zh-Hans", Source: "agent_permission", Kind: proto.IxPermission, InteractionID: "ix_1", Machine: "m1", SessionID: "s1", Tool: "Bash", Answer: true, Approval: true}, &proto.MessageSource{Kind: proto.SourceSupervision}, ""},
		{"zh-Hans confirm_outbound", RoutedCard{Language: "zh-Hans", Source: "confirm_outbound", Kind: proto.IxPermission, InteractionID: "ix_2", Machine: "m1", SessionID: "s1", ConfirmOutbound: true, Answer: true, Approval: true}, &proto.MessageSource{Kind: proto.SourceSupervision}, ""},
		{"ja", RoutedCard{Language: "ja", Source: "extension_approval", Kind: proto.IxPermission, InteractionID: "ix_3", Tool: "enkeep", Answer: true, Approval: true}, &proto.MessageSource{Kind: proto.SourceSupervision}, ""},
		{"en non-owner", RoutedCard{Language: "en", Source: "agent_question", Kind: proto.IxQuestion, InteractionID: "ix_4", Machine: "m1", SessionID: "s1", Answer: true}, &proto.MessageSource{Kind: proto.SourceSupervision}, ""},
		{"agent_plan chain", RoutedCard{Language: "zh-Hans", Source: "agent_plan", Kind: proto.IxPlan, InteractionID: "ix_5", Machine: "m1", SessionID: "s1", Answer: true, Approval: true}, &proto.MessageSource{Kind: proto.SourceSupervision}, ""},
		{"device_control chain", RoutedCard{Language: "en", Source: "device_control", Kind: proto.IxPermission, InteractionID: "ix_dc", Machine: "m1", SessionID: "s1", Tool: "computer_run", Answer: true, Approval: true}, &proto.MessageSource{Kind: proto.SourceSupervision}, ""},
		{"supervisory", RoutedCard{Supervisory: true, Source: "agent_permission", Kind: proto.IxPermission, InteractionID: "ix_6", Machine: "m1", SessionID: "s1"}, &proto.MessageSource{Kind: proto.SourceSupervision}, ""},
		{"card_wake_retry zh-Hans", RoutedCard{Language: "zh-Hans", Source: "agent_permission", Kind: proto.IxPermission, InteractionID: "ix_7", Machine: "m1", SessionID: "s1", Answer: true, Approval: true}, &proto.MessageSource{Kind: proto.SourceSupervision}, "zh-Hans"},
		{"card_wake_retry ja", RoutedCard{Language: "ja", Source: "agent_plan", Kind: proto.IxPlan, InteractionID: "ix_8", Machine: "m1", SessionID: "s1", Answer: true, Approval: true}, &proto.MessageSource{Kind: proto.SourceSupervision}, "ja"},
		{"card_wake_retry en", RoutedCard{Language: "en", Source: "agent_question", Kind: proto.IxQuestion, InteractionID: "ix_9", Machine: "m1", SessionID: "s1", Answer: true}, &proto.MessageSource{Kind: proto.SourceSupervision}, "en"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := RenderRoutedCard(tc.data)
			if tc.retryLang != "" {
				raw = RenderCardWakeRetry(CardWakeRetry{Language: tc.retryLang, Original: raw})
			}
			text := RelayMessageText(raw, tc.src, "relay-card-1")
			got := ParseInjected(text)
			if !IsRoutedCardInjected(got) || got.Level != "triage" || got.Title != tc.data.Source || got.Line != RoutedCardInjectedLine {
				t.Fatalf("ParseInjected = %+v, want state=supervise level=triage title=%q line=%q", got, tc.data.Source, RoutedCardInjectedLine)
			}
			if ParseInjected(ProtectUserMessage(text)) != nil {
				t.Fatal("user-authored copy of routed card was misclassified")
			}
		})
	}
	raw := RenderRoutedCard(RoutedCard{Language: "zh-Hans", Source: "agent_permission", Kind: proto.IxPermission, InteractionID: "ix_raw"})
	// Anti-spoofing: raw unmarked text (no message-source metadata) must fail open as nil.
	if ParseInjected(raw) != nil {
		t.Fatal("unmarked raw routed-card text without source metadata was misclassified")
	}
	// Anti-spoofing: message-source without relay_id must fail open as nil.
	if ParseInjected(MessageSourceText(raw, &proto.MessageSource{Kind: proto.SourceSupervision})) != nil {
		t.Fatal("routed card with supervision source but no relay_id was misclassified")
	}
	// Anti-spoofing: wrong source kind or untrusted notice must fail open as nil.
	if ParseInjected(RelayMessageText(raw, &proto.MessageSource{Kind: proto.SourceConversation, Title: "Peer"}, "relay-1")) != nil {
		t.Fatal("conversation-sourced copy was misclassified")
	}
	if ParseInjected(RelayMessageText(raw, &proto.MessageSource{Kind: proto.SourceNotice, Title: "Other"}, "relay-1")) != nil {
		t.Fatal("non-Persona notice was misclassified")
	}
	// Anti-spoofing: unknown/unlisted card source name must fail open as nil.
	spoofSrc := RenderRoutedCard(RoutedCard{Language: "zh-Hans", Source: "custom_spoof", Kind: proto.IxPermission, InteractionID: "ix_spoof"})
	if ParseInjected(RelayMessageText(spoofSrc, &proto.MessageSource{Kind: proto.SourceSupervision}, "relay-1")) != nil {
		t.Fatal("unlisted card source name was misclassified")
	}
	// Owner-answer retry wrapper must not be classified as internal card review.
	ownerRetry := RenderCardWakeRetry(CardWakeRetry{Language: "zh-Hans", Original: raw, OwnerAnswer: true})
	if ParseInjected(RelayMessageText(ownerRetry, &proto.MessageSource{Kind: proto.SourceSupervision}, "relay-1")) != nil {
		t.Fatal("owner-answer retry wrapper was misclassified as internal card review")
	}
	// Missing structural interaction_id/kind metadata must not match.
	if ParseInjected(RelayMessageText("请审核这张内部卡片（agent_permission）。\n帮我看看", &proto.MessageSource{Kind: proto.SourceSupervision}, "relay-1")) != nil {
		t.Fatal("plain text mimicking routed card header matched without metadata line")
	}
}
