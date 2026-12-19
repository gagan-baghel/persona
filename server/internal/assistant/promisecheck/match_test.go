package promisecheck

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestPromiseCheckMatching(t *testing.T) {
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"我会跟进这份报告的落地。", true}, {"下一步我去实现提醒。", true}, {"我来盯后续结果。", true},
		{"I'll follow up on the report.", true}, {"I will monitor the rollout.", true},
		{"已经完成。", false}, {"我会解释这个概念。", false}, {"我不会跟进。", false},
		{"如果你同意，我会跟进。", false}, {"我会跟进吗？", false}, {"> 我会跟进。", false},
		{"```\n我会跟进。\n```", false}, {"示例：`我会跟进`", false}, {"他说「我会跟进」。", false},
		{"I will monitor if you approve.", false}, {"我会跟进，如果你同意。", false}, {"I will monitoring.", false}, {"我会继续解释。", false}, {"I will not follow up.", false}, {"If approved, I'll follow up.", false},
	} {
		t.Run(tc.text, func(t *testing.T) {
			if got := len(untrackedPromises(tc.text)) > 0; got != tc.want {
				t.Fatalf("match=%v want=%v", got, tc.want)
			}
		})
	}
}

// These observed sentences contain only generic product terminology; session metadata stays out of fixtures.
const observedDeferredDrillPromise = "之后再安排「部署失败自动叫醒 Agent」的实际演练和验收。"
const observedDeferredCardPromise = "白天我把「装不装别名改动」和「采集鉴权怎么修」整理成卡片发给你。"

func TestPromiseCheckDeferredMatching(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		want       bool
	}{
		{"observed arrangement", observedDeferredDrillPromise, true},
		{"observed owner update", observedDeferredCardPromise, true},
		{"daytime tell", "白天我来核对结果并告诉你。", true},
		{"morning send", "明早我把报告发给你。", true},
		{"morning tell", "明早，我来告诉你结果。", true},
		{"later send", "之后我把结论整理好发给你。", true},
		{"later handle", "之后我来把结果发给你。", true},
		{"morning arrangement", "明早再安排一次检查。", true},
		{"quoted owner", "用户原话：" + observedDeferredCardPromise, false},
		{"quoted sentence", "「" + observedDeferredDrillPromise + "」", false},
		{"quoted block", "> " + observedDeferredCardPromise, false},
		{"code example", "```\n" + observedDeferredCardPromise + "\n```", false},
		{"conditional", "如果你同意，明早我把报告发给你。", false},
		{"question", "明早我把报告发给你吗？", false},
		{"someone else", "明早你把报告发给我。", false},
		{"no concrete arrangement", "之后再安排。", false},
		{"no owner update", "白天我把报告整理好。", false},
		{"negated send", "明早我把报告整理好，但不会发给你。", false},
		{"negated tell", "之后我来检查，但不会告诉你结果。", false},
		{"already sent", "白天我把报告发给你了。", false},
		{"already told", "白天我来告诉你了。", false},
		{"already arranged", "之后再安排好了。", false},
		{"casual return", "等会儿我会再回来看一下这个提醒有没有出来。", true},
		{"later check", "稍后我会再看一下结果。", true},
		{"turn back", "回头我再检查一次。", true},
		{"late check", "晚点我会确认。", true},
		{"clock before", "15点我再看一下。", true},
		{"clock after", "我15点再看一下。", true},
		{"bold prefixed", "**测试承诺：等会儿我会再回来看一下。**", true},
		{"list prefixed", "- 后续：我会跟进这份报告。", true},
		{"colon prefixed", "测试用的一句口头承诺：我会跟进这份报告。", true},
		{"quoted someone", "用户原话：等会儿我会再回来看一下。", false},
		{"reported someone", "他说我会跟进这份报告。", false},
		{"quoted example", "示例：我会跟进这份报告。", false},
		{"conditional casual", "如果有空，等会儿我会再看一下。", false},
		{"negated casual", "等会儿我不会再看了。", false},
		{"question casual", "等会儿我会再来看吗？", false},
		{"past check", "我已经看过了。", false},
		{"other person", "你15点再看一下。", false},
		{"generic result update", "有结果我会告诉你。", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := len(untrackedPromises(tc.text)) > 0; got != tc.want {
				t.Fatalf("match=%v want=%v text=%q", got, tc.want, tc.text)
			}
		})
	}
}

const observedTimedReviewPromise = "最晚明天中午我会复查一次，这期间你不用操作。"

func TestPromiseCheckTimedReviewMatching(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		want       bool
	}{
		{"observed review", observedTimedReviewPromise, true},
		{"tomorrow review", "明天我会复查一次。", true},
		{"tomorrow check", "明天我再看一下。", true},
		{"tomorrow clock", "明天下午三点我再查一次。", true},
		{"today clock", "今天15点我会查一次。", true},
		{"today half hour", "今天下午三点半，我再看一下。", true},
		{"latest today", "最晚今天18点我会复查。", true},
		{"latest tomorrow", "最晚明天我再查一次。", true},
		{"quoted owner", "用户原话：" + observedTimedReviewPromise, false},
		{"quoted sentence", "「" + observedTimedReviewPromise + "」", false},
		{"quoted block", "> " + observedTimedReviewPromise, false},
		{"code", "```\n" + observedTimedReviewPromise + "\n```", false},
		{"conditional", "如果有空，明天我会复查一次。", false},
		{"question", "明天我会复查一次吗？", false},
		{"someone else", "明天你再看一下。", false},
		{"generic update", "有结果我告诉你。", false},
		{"generic latest update", "最晚有结果我告诉你。", false},
		{"generic tomorrow update", "明天我会告诉你。", false},
		{"no clock today", "今天我会复查一次。", false},
		{"no deadline", "最晚我会复查一次。", false},
		{"already checked", "今天15点我已经复查过了。", false},
		{"negative", "明天我不会复查。", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := len(untrackedPromises(tc.text)) > 0; got != tc.want {
				t.Fatalf("match=%v want=%v text=%q", got, tc.want, tc.text)
			}
		})
	}
}

func promiseTestItems(name, input string, failed bool) []proto.Item {
	return []proto.Item{{Kind: "tool_use", ToolName: name, ToolUseID: "call-1", ToolInput: json.RawMessage(input)}, {Kind: "tool_result", ToolUseID: "call-1", IsError: failed}}
}

func TestPromiseCheckParkedActions(t *testing.T) {
	for _, tc := range []struct {
		name, tool, input string
		failed, want      bool
	}{
		{"parked until", "task_review", `{"verdict":"parked","until":"2026-12-06T12:00:00+08:00"}`, false, true},
		{"wrapped parked", "mcp__persona__task_review", `{"verdict":"parked","until":"2026-12-06T12:00:00+08:00"}`, false, true},
		{"failed parked", "task_review", `{"verdict":"parked","until":"2026-12-06T12:00:00+08:00"}`, true, false},
		{"missing until", "task_review", `{"verdict":"parked"}`, false, false},
		{"empty until", "task_review", `{"verdict":"parked","until":""}`, false, false},
		{"blank until", "task_review", `{"verdict":"parked","until":"  "}`, false, false},
		{"null until", "task_review", `{"verdict":"parked","until":null}`, false, false},
		{"wrong until type", "task_review", `{"verdict":"parked","until":true}`, false, false},
		{"another verdict", "task_review", `{"verdict":"accepted","until":"2026-12-06T12:00:00+08:00"}`, false, false},
		{"needs user", "task_review", `{"verdict":"needs_user"}`, false, true},
		{"failed needs user", "task_review", `{"verdict":"needs_user"}`, true, false},
		{"malformed input", "task_review", `{`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := promiseActionInTurn(promiseTestItems(tc.tool, tc.input, tc.failed)); got != tc.want {
				t.Fatalf("action=%v want=%v", got, tc.want)
			}
		})
	}
	call := promiseTestItems("task_review", `{"verdict":"parked","until":"2026-12-06T12:00:00+08:00"}`, false)
	if promiseActionInTurn(call[:1]) || promiseActionInTurn(call[1:]) {
		t.Fatal("an unpaired parked call/result is not a successful follow-up")
	}
}

func TestPromiseCheckActions(t *testing.T) {
	for _, name := range []string{"task_create", "todo_create", "task_plan", "schedule_followup", "schedule_routine", "ask_user", "task_spawn", "agent_start", "mcp__persona__task_create", "mcp__persona__todo_create", "agent_send"} {
		input := `{}`
		if name == "agent_send" {
			input = `{"task":{"title":"Follow up"}}`
		}
		t.Run(name, func(t *testing.T) {
			if !promiseActionInTurn(promiseTestItems(name, input, false)) {
				t.Fatal("successful action omitted")
			}
			if promiseActionInTurn(promiseTestItems(name, input, true)) {
				t.Fatal("failed action counted")
			}
		})
	}
	if promiseActionInTurn(promiseTestItems("agent_send", `{"text":"hello"}`, false)) {
		t.Fatal("plain reply counted as task")
	}
}

func TestPromiseCheckFoldedActions(t *testing.T) {
	envelope := func(name, input string) string {
		raw, err := json.Marshal(map[string]json.RawMessage{
			"name":      json.RawMessage(strconv.Quote(name)),
			"arguments": json.RawMessage(input),
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	for _, tc := range []struct {
		name, tool, inner, input string
		failed, want             bool
	}{
		{"folded todo create", "mcp__persona__persona_tool_call", "todo_create", `{"title":"PROMISE-E2E-B"}`, false, true},
		{"legacy folded todo create", "persona_call", "todo_create", `{"title":"PROMISE-E2E-B"}`, false, true},
		{"failed folded todo create", "mcp__persona__persona_tool_call", "todo_create", `{"title":"PROMISE-E2E-B"}`, true, false},
		{"folded task plan", "mcp__persona__persona_tool_call", "task_plan", `{}`, false, true},
		{"folded reminder update", "mcp__persona__persona_tool_call", "todo_update", `{"id":"todo-1","remind":"2h"}`, false, true},
		{"folded due-only update", "mcp__persona__persona_tool_call", "todo_update", `{"id":"todo-1","due":"2026-12-09"}`, false, false},
		{"folded needs-user review", "mcp__persona__persona_tool_call", "task_review", `{"verdict":"needs_user"}`, false, true},
		{"folded task agent send", "mcp__persona__persona_tool_call", "agent_send", `{"task":{"title":"Follow up"}}`, false, true},
		{"folded plain agent send", "mcp__persona__persona_tool_call", "agent_send", `{"text":"read-only check"}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := tc.input
			if tc.inner != "" {
				input = envelope(tc.inner, input)
			}
			if got := promiseActionInTurn(promiseTestItems(tc.tool, input, tc.failed)); got != tc.want {
				t.Fatalf("action=%v want=%v input=%s", got, tc.want, input)
			}
		})
	}
	if got := promiseActionInTurn(promiseTestItems("mcp__persona__persona_tool_call", `{"name":"todo_create","arguments":"bad"}`, false)); got {
		t.Fatal("malformed folded envelope counted as a recorded action")
	}
}

func TestPromiseCheckTodoUpdateOnlyRecordsAReminder(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		failed      bool
		want        bool
	}{
		{"due only", `{"id":"todo-1","due":"2026-12-08T17:00:00+08:00"}`, false, false},
		{"title only", `{"id":"todo-1","title":"renamed"}`, false, false},
		{"empty input", `{}`, false, false},
		{"empty remind clears", `{"id":"todo-1","remind":""}`, false, false},
		{"null remind", `{"id":"todo-1","remind":null}`, false, false},
		{"remind set", `{"id":"todo-1","remind":"2026-12-08T17:00:00+08:00"}`, false, true},
		{"wrapped remind set", `{"id":"todo-1","remind":"2h"}`, false, true},
		{"failed remind set", `{"id":"todo-1","remind":"2h"}`, true, false},
		{"malformed", `{`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := promiseTestItems("mcp__persona__todo_update", tc.input, tc.failed)
			if got := promiseActionInTurn(items); got != tc.want {
				t.Fatalf("action=%v want=%v", got, tc.want)
			}
		})
	}
}
