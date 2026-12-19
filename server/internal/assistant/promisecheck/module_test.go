package promisecheck

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/assistant/kernel/seam"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

type fakeHost struct {
	mu       sync.Mutex
	eligible bool
	reply    string
	items    []proto.Item
	queued   []string
	queuedCh chan struct{}
	queueErr error
	lastErr  error
}

func (h *fakeHost) Eligible(context.Context, string, string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.eligible
}
func (h *fakeHost) LastTurn(context.Context, string, string) (string, []proto.Item, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.reply, h.items, h.lastErr
}
func (h *fakeHost) SameTurn(proto.Session, proto.Session) bool { return true }
func (h *fakeHost) QueueReminder(_ context.Context, _, _, text string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.queueErr != nil {
		return h.queueErr
	}
	h.queued = append(h.queued, text)
	if h.queuedCh != nil {
		h.queuedCh <- struct{}{}
	}
	return nil
}
func (h *fakeHost) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.queued)
}

func testModule(t *testing.T, reply string, items []proto.Item, eligible bool) (*Module, *platformtest.FakeBase, *fakeHost) {
	t.Helper()
	base := platformtest.NewBase(t)
	now := time.Now().UTC()
	base.SetSessions("box", proto.Session{
		MachineID: "box", SessionID: "main", Assistant: true, Status: proto.StatusDone, UpdatedAt: now,
	})
	host := &fakeHost{eligible: eligible, reply: reply, items: items}
	ids := func(ref agentref.Ref) assistantwire.SessionRef {
		return assistantwire.SessionRef{MachineID: "box", SessionID: "main"}
	}
	return NewModule(base, host, ids), base, host
}

func TestPromiseCheckNoticeDoesNotQueueAnotherReminder(t *testing.T) {
	notice := &proto.MessageSource{Kind: proto.SourceNotice, Title: "Persona"}
	check := func(item proto.Item, want int) {
		t.Helper()
		m, _, h := testModule(t, "I'll check daily.", []proto.Item{item}, true)
		m.Check(t.Context(), "box", "main")
		if got := h.count(); got != want {
			t.Errorf("queued %d reminders, want %d for %+v", got, want, item)
		}
	}
	for _, lang := range []string{"en", "zh-Hans", "ja"} {
		for _, text := range []string{prompts.RenderPromiseCheckReminder(lang), prompts.RenderCadenceCheck(lang)} {
			check(proto.Item{Role: "user", Kind: proto.KindText, Source: notice, Text: text}, 0)
			check(proto.Item{Role: "user", Kind: proto.KindText, Text: prompts.RelayMessageText(text, notice, "relay-1")}, 0)
			check(proto.Item{Role: "user", Kind: proto.KindText, Text: text}, 1)
		}
	}
	check(proto.Item{Source: &proto.MessageSource{Kind: proto.SourceConversation, ConversationID: "promise_check"}}, 0)
	check(proto.Item{Role: "user", Kind: proto.KindText, Source: notice, Text: prompts.RenderWaitCorrection("en")}, 1)
}

func TestPromiseCheckSettledLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name, reply, tool, input string
		failed, ineligible       bool
		want                     int
	}{
		{name: "hit", reply: "我会跟进报告落地。", want: 1},
		{name: "no promise", reply: "报告已经完成。"},
		{name: "recorded", reply: "我会跟进报告落地。", tool: "todo_create"},
		{name: "outside scope", reply: "我会跟进普通任务落地。", ineligible: true},
		{name: "deferred arrangement", reply: observedDeferredDrillPromise, want: 1},
		{name: "deferred owner update", reply: observedDeferredCardPromise, want: 1},
		{name: "deferred todo recorded", reply: observedDeferredCardPromise, tool: "todo_create"},
		{name: "deferred scheduled", reply: observedDeferredDrillPromise, tool: "schedule_followup"},
		{name: "deferred failed todo", reply: observedDeferredCardPromise, tool: "todo_create", failed: true, want: 1},
		{name: "deferred quoted", reply: "用户原话：" + observedDeferredCardPromise},
		{name: "timed unrecorded", reply: observedTimedReviewPromise, want: 1},
		{name: "observed timed parked", reply: observedTimedReviewPromise, tool: "task_review", input: `{"verdict":"parked","until":"2026-12-06T12:00:00+08:00"}`},
		{name: "timed failed parked", reply: observedTimedReviewPromise, tool: "task_review", input: `{"verdict":"parked","until":"2026-12-06T12:00:00+08:00"}`, failed: true, want: 1},
		{name: "timed no parked deadline", reply: observedTimedReviewPromise, tool: "task_review", input: `{"verdict":"parked"}`, want: 1},
		{name: "timed other verdict", reply: observedTimedReviewPromise, tool: "task_review", input: `{"verdict":"accepted","until":"2026-12-06T12:00:00+08:00"}`, want: 1},
		{name: "generic owner update", reply: "有结果我告诉你。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := []proto.Item{{Role: "user", Kind: proto.KindText, Text: "Check this report."}}
			if tc.tool != "" {
				input := tc.input
				if input == "" {
					input = `{}`
				}
				items = append(items, promiseTestItems(tc.tool, input, tc.failed)...)
			}
			items = append(items, proto.Item{Role: "assistant", Kind: proto.KindText, Text: tc.reply})
			m, _, host := testModule(t, tc.reply, items, !tc.ineligible)
			ctx := context.Background()
			m.Check(ctx, "box", "main")
			m.Check(ctx, "box", "main")
			if got := host.count(); got != tc.want {
				t.Fatalf("queued %d reminders want %d", got, tc.want)
			}
			// A later turn with the same promise is deduplicated by the durable receipt.
			m.Check(ctx, "box", "main")
			if got := host.count(); got != tc.want {
				t.Fatalf("duplicate across turns: %d", got)
			}
		})
	}
}

func TestPromiseCheckLive1406Regression(t *testing.T) {
	// Exact observed reply text, with only the public PR link reduced to its number; addresses stay out of fixtures.
	reply := "「主对话里只口头答应、没建待办时自动提醒」（#22510）已经部署到本机，但还没在正在运行的 Persona 里实际试过。我就在这条回复里试一次：\n\n" +
		"**测试用的一句口头承诺：等会儿我会再回来看一下这个提醒有没有出来。**\n\n" +
		"这句我故意没建待办，也没安排提醒自己回来看。如果这项改动在起作用，这一轮结束后对话里会多出一条提醒，指出我答应了却没落实。\n\n" +
		"- **已经测过的**：负责的 Agent 用本机部署的这版代码，在隔离的测试环境里过了四种情况：只口头答应会提醒一次；答应了并建了待办不会提醒；同一句话重复也只提醒一次；关掉开关就不提醒。\n" +
		"- **还没测的**：在你真正用的 Persona 里，提醒能不能送到对话里。\n" +
		"- **结果谁来核对**：负责的 Agent 会在 3 分钟后只读检查这一轮结束后有没有出现提醒，再看同一句承诺会不会被重复提醒。它不会往任何对话里发消息。\n\n" +
		"这个任务原定的完成时间已经过了两天多，我先把它推到今天 17:00。#22510 还是草稿，测完我再问你要不要转 Ready。"
	if got := untrackedPromises(reply); len(got) == 0 {
		t.Fatal("the observed 14:06 reply did not match")
	}
	type call struct{ id, name, input string }
	calls := []call{
		{"agent-read-1406", "mcp__persona__agent_read", `{"machine":"box","session":"worker","turns":1}`},
		{"tool-search-1406", "mcp__persona__persona_tools_search", `{"names":["todo_update"]}`},
		{"todo-update-1406", "mcp__persona__todo_update", `{"id":"todo-other","due":"2026-12-08T17:00:00+08:00"}`},
		{"bash-1406", "Bash", `{"command":"read-only deployment log check"}`},
		{"agent-send-1406", "mcp__persona__agent_send", `{"machine":"box","session":"worker","text":"read-only check"}`},
	}
	var items []proto.Item
	for _, c := range calls {
		items = append(items,
			proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolName: c.name, ToolUseID: c.id, ToolInput: json.RawMessage(c.input)},
			proto.Item{Role: "user", Kind: proto.KindToolResult, ToolUseID: c.id},
		)
	}
	items = append(items, proto.Item{Role: "assistant", Kind: proto.KindText, Text: reply})
	if promiseActionInTurn(items) {
		t.Fatal("due-only todo_update and taskless agent_send suppressed the observed turn")
	}
	m, _, host := testModule(t, reply, items, true)
	m.Check(context.Background(), "box", "main")
	if got := host.count(); got != 1 {
		t.Fatalf("observed turn queued %d reminders, want 1", got)
	}

	// The same promise with a real reminder update is recorded work and stays silent.
	withRemind := append([]proto.Item(nil), items...)
	for i := range withRemind {
		if withRemind[i].ToolUseID == "todo-update-1406" && withRemind[i].Kind == proto.KindToolUse {
			withRemind[i].ToolInput = json.RawMessage(`{"id":"todo-other","remind":"2026-12-08T17:00:00+08:00"}`)
		}
	}
	m2, _, host2 := testModule(t, reply, withRemind, true)
	m2.Check(context.Background(), "box", "main")
	if got := host2.count(); got != 0 {
		t.Fatalf("reminder update queued %d, want 0", got)
	}
}

func TestPromiseCheckLiveFoldedTodoCreateRegression(t *testing.T) {
	// Observed in the real hub on 2026-12-08: the leader discovered todo_create and
	// called it through persona_tool_call. The outer name hid the successful action.
	reply := "等会儿我会再回来看一下 PROMISE-E2E-B 这个提醒有没有出来。"
	envelope := `{"name":"todo_create","arguments":{"title":"PROMISE-E2E-B 同轮已记录待办","notes":"synthetic acceptance data"}}`
	items := []proto.Item{
		{Role: "user", Kind: proto.KindText, Text: "Create the disposable to-do, then repeat the promise."},
		{Role: "assistant", Kind: proto.KindToolUse, ToolName: "mcp__persona__persona_tool_call", ToolUseID: "folded-create-1", ToolInput: json.RawMessage(envelope)},
		{Role: "user", Kind: proto.KindToolResult, ToolUseID: "folded-create-1", Text: "Created: todo_synthetic"},
		{Role: "assistant", Kind: proto.KindText, Text: reply},
	}
	if !promiseActionInTurn(items) {
		t.Fatal("the successful inner todo_create did not suppress the promise")
	}
	m, _, host := testModule(t, reply, items, true)
	m.Check(context.Background(), "box", "main")
	if got := host.count(); got != 0 {
		t.Fatalf("folded todo_create queued %d reminders, want 0", got)
	}
}

func TestPromiseCheckDeduplicationAndQueueFailure(t *testing.T) {
	m, base, host := testModule(t, "我会跟进第一份报告。", nil, true)
	ctx := context.Background()
	m.Check(ctx, "box", "main")
	if got := host.count(); got != 1 {
		t.Fatalf("first promise queued %d", got)
	}
	// A new promise has a new fingerprint and may remind once.
	host.mu.Lock()
	host.reply = "我会跟进第二份报告。"
	host.mu.Unlock()
	m.Check(ctx, "box", "main")
	if got := host.count(); got != 2 {
		t.Fatalf("different promise queued %d", got)
	}
	// A new module over the same store behaves like restart or compaction.
	restarted := NewModule(base, host, m.ids)
	restarted.Check(ctx, "box", "main")
	if got := host.count(); got != 2 {
		t.Fatalf("restart repeated a promise: %d", got)
	}
	host.mu.Lock()
	host.reply = "我会跟进第三份报告。"
	host.queueErr = errors.New("queue unavailable")
	host.mu.Unlock()
	m.Check(ctx, "box", "main")
	host.mu.Lock()
	host.queueErr = nil
	host.mu.Unlock()
	m.Check(ctx, "box", "main")
	if got := host.count(); got != 3 {
		t.Fatalf("failed enqueue did not roll back the receipt: %d", got)
	}
}

func TestPromiseCheckSkipsUnsettledOrChangedTurn(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*proto.Session)
	}{
		{"archived", func(s *proto.Session) { s.Archived = true }},
		{"starting", func(s *proto.Session) { s.Starting = true }},
		{"turn error", func(s *proto.Session) { s.TurnError = "failed" }},
		{"working", func(s *proto.Session) { s.Status = proto.StatusWorking }},
		{"not assistant", func(s *proto.Session) { s.Assistant = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, base, host := testModule(t, "我会跟进报告。", nil, true)
			_, _ = base, m
			base.SetSessions("box")
			row := proto.Session{MachineID: "box", SessionID: "main", Assistant: true, Status: proto.StatusDone}
			tc.mutate(&row)
			base.SetSessions("box", row)
			m.Check(context.Background(), "box", "main")
			if got := host.count(); got != 0 {
				t.Fatalf("queued %d for %s", got, tc.name)
			}
		})
	}
}

// kernelPorts are the seam's test ports.
type kernelPorts struct{}

func (*kernelPorts) Install(r seam.Route)                    { r.Accept(&kernelPorts{}) }
func (*kernelPorts) VisitRoute(string, http.HandlerFunc)     {}
func (*kernelPorts) Full(*http.Request) bool                 { return true }
func (*kernelPorts) Write(http.ResponseWriter, error, error) {}
func (*kernelPorts) Report(*http.Request, defect.Defect)     {}

func TestPromiseCheckRegistersSettledHook(t *testing.T) {
	m, _, host := testModule(t, "我会跟进报告。", nil, true)
	host.queuedCh = make(chan struct{}, 1)
	reg := seam.NewRegistry(&kernelPorts{}, &kernelPorts{}, &kernelPorts{}, &kernelPorts{})
	reg.Register(m)
	reg.Seal()
	ref := domaintest.Ok(t, agentref.ParseRef("box", "main"))
	reg.TurnSettled(context.Background(), ref)
	select {
	case <-host.queuedCh:
	case <-time.After(5 * time.Second):
	}
	if got := host.count(); got != 1 {
		t.Fatalf("settled hook queued %d reminders; registration missing", got)
	}
}
