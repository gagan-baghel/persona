//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
)

// New Inbox messages about a supervised task reach its supervisor (#4293, supervise_inbox.go).

// A linked message raises one signal: the supervisor's message names the item (its id, title, who wrote it, a line of
// it) and says how many came; the same message taken again is not told again.
func TestInboxSignalOnLink(t *testing.T) {
	s, f := newQuietService(t)
	turnInboxSignalsOn(t, s)
	todo := supervisedTodo(t, s, "修登录崩溃")
	it := linkedItem(s, "lark:f1:12", todo.ID, "12", "登录那个崩溃今天能修好吗？\n下午要发版", 2)
	s.superviseInbox(context.Background(), []*InboxItem{it}, map[*InboxItem]bool{it: true})
	waitFor(t, "the message", func() bool { return len(f.notices()) == 1 })
	n := f.notices()[0]
	for _, want := range []string{"📋 督办", "任务「修登录崩溃」", "收件箱里有别人发来的新消息说到它（2 条）",
		"收件箱事件 lark:f1:12「客户端发版群」，最新一条是 陈晓 发的：「登录那个崩溃今天能修好吗？ 下午要发版」",
		"signal=inbox"} {
		if !strings.Contains(n, want) {
			t.Errorf("message lacks %q:\n%s", want, n)
		}
	}
	s.superviseInbox(context.Background(), []*InboxItem{it}, nil)
	if g, ok := pendingInbox(s, todo.ID); ok {
		t.Fatalf("the same message raised again: %+v", g.Inbox)
	}

	// The next message is news again, counted from the last one told.
	s.inbox.mu.Lock()
	receive(&s.inbox, it, "13", "好的，那我等你", 1)
	s.inbox.mu.Unlock()
	s.superviseInbox(context.Background(), []*InboxItem{it}, nil)
	waitFor(t, "the second message", func() bool { return len(f.notices()) == 2 })
	if n := f.notices()[1]; !strings.Contains(n, "收件箱里有别人发来的新消息说到它\n") || !strings.Contains(n, "「好的，那我等你」") {
		t.Fatalf("second message:\n%s", n)
	}
}

func TestInboxSignalAfterJudgeMatchStales(t *testing.T) {
	s, _ := newQuietService(t)
	s.superviseTimes.gather = time.Hour
	turnInboxSignalsOn(t, s)
	turnInboxTodoForwardOn(t, s)
	todo := supervisedTodo(t, s, "Follow up on the release")
	it := linkedItem(s, "lark:f1:12", todo.ID, "12", "Release in progress", 1)
	s.inbox.mu.Lock()
	it.Agent.TaskMatchOf = it.Last
	s.inbox.mu.Unlock()

	s.superviseInbox(t.Context(), []*InboxItem{it}, nil)
	if _, ok := pendingInbox(s, todo.ID); ok {
		t.Fatal("a hint for the current version raised a supervisor signal")
	}

	s.inbox.mu.Lock()
	receive(&s.inbox, it, "13", "Release needs approval", 1)
	s.inbox.mu.Unlock()
	// Re-judging did not produce a new match. The old marker must not silence this version.
	s.superviseInbox(t.Context(), []*InboxItem{it}, nil)
	g, ok := pendingInbox(s, todo.ID)
	if !ok || g.Key != it.ID+"@13" || g.Inbox == nil || g.Inbox.Preview != "Release needs approval" {
		t.Fatalf("expected the new version in the supervisor's signal, got %+v", g)
	}
}

// Several messages about one task before the supervisor's message goes out are one entry: the newest item, with how
// many came from all of them.
func TestInboxSignalsCollapse(t *testing.T) {
	s, f := newQuietService(t)
	s.superviseTimes.gather = time.Second // all three come before it goes
	turnInboxSignalsOn(t, s)
	todo := supervisedTodo(t, s, "修登录崩溃")
	ctx := context.Background()
	a := linkedItem(s, "lark:f1:12", todo.ID, "12", "今天能修好吗？", 1)
	s.superviseInbox(ctx, []*InboxItem{a}, map[*InboxItem]bool{a: true})
	s.inbox.mu.Lock()
	receive(&s.inbox, a, "13", "急，下午要发版", 2)
	s.inbox.mu.Unlock()
	s.superviseInbox(ctx, []*InboxItem{a}, nil)
	other := linkedItem(s, "mail:acc:x:7", todo.ID, "7", "崩溃日志附上了", 1)
	other.Title, other.Sender = "登录崩溃复现", "李雷"
	s.superviseInbox(ctx, []*InboxItem{other}, map[*InboxItem]bool{other: true})
	if g, ok := pendingInbox(s, todo.ID); !ok || g.Inbox.Count != 4 || g.Inbox.Item != other.ID {
		t.Fatalf("pending = %+v", g.Inbox)
	}
	waitFor(t, "the message", func() bool { return len(f.notices()) == 1 })
	n := f.notices()[0]
	if !strings.Contains(n, "有 1 个要你处理") || !strings.Contains(n, "（4 条）") || !strings.Contains(n, "收件箱事件 mail:acc:x:7「登录崩溃复现」，最新一条是 李雷 发的") ||
		strings.Contains(n, "急，下午要发版") {
		t.Fatalf("message:\n%s", n)
	}
}

// Nothing is raised for a task nobody supervises, Persona's own reply, a bot chat, or with the switch off (the default).
func TestInboxSignalsLeftOut(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		set  func(t *testing.T, s *Service, todo *Todo, it *InboxItem)
	}{
		{"switch off", func(t *testing.T, s *Service, _ *Todo, _ *InboxItem) {
			setSettings(t, s, func(v *Settings) { v.InboxSignals = nil })
		}},
		{"unsupervised task", func(t *testing.T, s *Service, todo *Todo, it *InboxItem) {
			plain, err := s.createTodo(ctx, "写周报", "写周报", "conv1", "")
			if err != nil {
				t.Fatal(err)
			}
			*todo, it.Agent.TodoID = plain, plain.ID
		}},
		{"Persona's own send", func(_ *testing.T, _ *Service, _ *Todo, it *InboxItem) { it.Agent.SentOf = it.Last }},
		{"bot chat", func(_ *testing.T, _ *Service, _ *Todo, it *InboxItem) { it.Kind = KindBot }},
		{"linked to no task", func(_ *testing.T, _ *Service, _ *Todo, it *InboxItem) { it.Agent.TodoID = "" }},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, f := newQuietService(t)
			turnInboxSignalsOn(t, s)
			todo := supervisedTodo(t, s, "修登录崩溃")
			it := linkedItem(s, "lark:f1:12", todo.ID, "12", "今天能修好吗？", 1)
			c.set(t, s, &todo, it)
			s.superviseInbox(ctx, []*InboxItem{it}, map[*InboxItem]bool{it: true})
			if g, ok := pendingInbox(s, todo.ID); ok { // nothing waits, so no message can carry one
				t.Fatalf("raised: %+v", g)
			}
			if n := f.notices(); len(n) != 0 {
				t.Fatalf("told: %q", n)
			}
		})
	}
}

// A signal still waiting is left out of the message when the switch goes off; if the task enters reviewNeedsUser
// meanwhile, it is delivered as non-destructive needs_user_external_info instead of being silently dropped (#13112).
func TestInboxSignalDroppedMeanwhile(t *testing.T) {
	ctx := context.Background()
	s, _ := newQuietService(t)
	s.superviseTimes.gather = time.Hour // the message does not go out during the test
	turnInboxSignalsOn(t, s)
	todo := supervisedTodo(t, s, "修登录崩溃")
	it := linkedItem(s, "lark:f1:12", todo.ID, "12", "今天能修好吗？", 1)
	s.superviseInbox(ctx, []*InboxItem{it}, map[*InboxItem]bool{it: true})
	g, ok := pendingInbox(s, todo.ID)
	if !ok {
		t.Fatal("not raised")
	}
	if e, ok := s.digestEntry(ctx, g, ""); !ok || e.Inbox == nil || e.Inbox.Item != it.ID {
		t.Fatalf("entry while on: %+v %v", e.Inbox, ok)
	}
	setSettings(t, s, func(v *Settings) { off := false; v.InboxSignals = &off })
	if _, ok := s.digestEntry(ctx, g, ""); ok {
		t.Fatal("told after the switch went off")
	}
	turnInboxSignalsOn(t, s)
	if _, _, err := s.updateSupervision(ctx, todo.ID, func(v *Supervision) bool { v.State = reviewNeedsUser; return true }); err != nil {
		t.Fatal(err)
	}
	e, ok := s.digestEntry(ctx, g, "")
	if !ok || e.Kind != sigNeedsUserExternalInfo || e.ExternalInfo == nil {
		t.Fatalf("expected non-destructive needs_user_external_info entry while waiting for owner, got %+v ok=%v", e, ok)
	}
}

// End to end through the AI twin's pass: a new Needs you message, the judge links it to the supervised task, and the
// task's supervisor hears of it; off, the same pass tells nobody.
func TestInboxSignalFromTheTwinsPass(t *testing.T) {
	for _, on := range []bool{false, true} {
		t.Run(map[bool]string{false: "off", true: "on"}[on], func(t *testing.T) {
			ctx := context.Background()
			s, f := newQuietService(t)
			in := newFakeInbox() // before anything runs in the background that reads the hub
			f.inbox, in.svc = in, s
			h := &inboxHub{Service: s, f: f, in: in}
			if err := h.Service.inboxReady(ctx); err != nil {
				t.Fatal(err)
			}
			if on {
				turnInboxSignalsOn(t, s)
			}
			todo := supervisedTodo(t, s, "修登录崩溃")
			h.setConfig(func(c *assistantwire.InboxConfig) { c.Agent.Enabled = true })
			model, _ := captureModel(t, `{"task_id":"`+todo.ID+`","evidence":"修登录崩溃"}`)
			in.setModel(model)
			it := actionItem("lark:f1:12", time.Now())
			it.Source, it.Title, it.Sender, it.Preview = "lark", "客户端发版群", "陈晓", "登录那个崩溃今天能修好吗？"
			h.Service.inbox.mu.Lock()
			h.Service.inbox.items[it.ID] = it
			h.Service.inbox.mu.Unlock()
			h.Service.handPass(ctx)
			h.Service.inbox.mu.Lock()
			cleanSuggested := it.Agent != nil && it.Agent.TodoID == ""
			h.Service.inbox.mu.Unlock()
			if !cleanSuggested {
				t.Fatalf("suggested judge link polluted TodoID: %+v", it.Agent)
			}
			if g, ok := pendingInbox(s, todo.ID); ok || len(f.notices()) != 0 {
				t.Fatalf("suggested judge link woke supervisor: %+v %v", g.Inbox, f.notices())
			}
			h.Service.inbox.mu.Lock()
			it.Agent.TodoID = todo.ID
			h.Service.inbox.mu.Unlock()
			s.superviseInbox(ctx, []*InboxItem{it}, map[*InboxItem]bool{it: true})
			if !on {
				if g, ok := pendingInbox(s, todo.ID); ok {
					t.Fatalf("raised with the switch off: %+v", g.Inbox)
				}
				return
			}
			waitFor(t, "the message", func() bool {
				return strings.Contains(strings.Join(f.notices(), "\n"), "收件箱事件 lark:f1:12「客户端发版群」")
			})
		})
	}
}

// The setting is off until changed, and the apps read and change it with the other assistant settings.
func TestInboxSignalsSetting(t *testing.T) {
	s, _ := newQuietService(t)
	if code, out := inboxCall(t, s, "GET", "/api/v1/assistant", ""); code != http.StatusOK || out["inbox_signals"] != false {
		t.Fatalf("GET: %d %v", code, out["inbox_signals"])
	}
	if code, out := inboxCall(t, s, "PUT", "/api/v1/assistant", `{"inbox_signals":true}`); code != http.StatusOK || out["inbox_signals"] != true {
		t.Fatalf("PUT on: %d %v", code, out["inbox_signals"])
	}
	if !s.inboxSignalsOn(context.Background()) {
		t.Fatal("not on after the PUT")
	}
	if code, out := inboxCall(t, s, "PUT", "/api/v1/assistant", `{"agent_tasks":true}`); code != http.StatusOK || out["inbox_signals"] != true {
		t.Fatalf("another field's PUT changed it: %d %v", code, out["inbox_signals"])
	}
	if code, out := inboxCall(t, s, "PUT", "/api/v1/assistant", `{"inbox_signals":false}`); code != http.StatusOK || out["inbox_signals"] != false {
		t.Fatalf("PUT off: %d %v", code, out["inbox_signals"])
	}
}

// The messages counted use the item's Count as the watermark: every message of an item linked just now, those after
// the last count for one counted before, and only the newest received entry when nothing was counted in this run.
func TestReceivedSince(t *testing.T) {
	it := &InboxItem{Count: 6, Chain: []InboxChainEntry{{ID: "c1", Kind: ChainReceived, Count: 2}, {ID: "c2", Kind: ChainTriaged},
		{ID: "c3", Kind: ChainReceived, Count: 3}, {ID: "c4", Kind: ChainReceived}}}
	for _, c := range []struct {
		name          string
		since         int
		linked        bool
		wantN, wantAt int
	}{
		{"linked now", 0, true, 6, 6},
		{"unknown", 0, false, 1, 6},
		{"after count 2", 2, false, 4, 6},
		{"after count 6", 6, false, 1, 6},
	} {
		if n, at := receivedSince(it, c.since, c.linked); n != c.wantN || at != c.wantAt {
			t.Errorf("%s: %d, %d; want %d, %d", c.name, n, at, c.wantN, c.wantAt)
		}
	}
}

// The note a task's agent gets for a new comment on its GitHub thread (#7346).
func TestGoldenInboxToAgent(t *testing.T) {
	golden(t, "inbox_to_agent", prompts.RenderInboxToAgent(prompts.InboxToAgent{Sender: "maintainer",
		Preview: "Please merge current main into this branch", URL: "https://github.com/example/repo/pull/12", Count: 2}))
}

func TestDigestRecheckUsesInboxInterface(t *testing.T) {
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, "supervise_digest.go", nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "digestEntryRecheck" {
			continue
		}
		for call := range ast.Preorder(fn.Body) {
			expr, ok := call.(*ast.CallExpr)
			if !ok {
				continue
			}
			sel, ok := expr.Fun.(*ast.SelectorExpr)
			if !ok {
				continue
			}
			switch sel.Sel.Name {
			case "inboxSignalsOn", "inboxSignalHolds", "acceptedFeedbackHolds", "taskInboxUnhandled":
				t.Errorf("%s: use the supervision Inbox interface for %s", fs.Position(sel.Pos()), sel.Sel.Name)
			}
		}
		return
	}
	t.Fatal("digestEntryRecheck not found")
}

func TestFollowContinuationsRespectsRejectedTombstone(t *testing.T) {
	e, st := topologyPostgres(t)
	ctx := t.Context()
	turnInboxSignalsOn(t, e.s)
	prev := supervisedTodo(t, e.s, "Old rollout")
	next := supervisedTodo(t, e.s, "Next rollout")
	closeTodo(t, e.s, prev.ID)
	continuesTask(e.s, next.ID, prev.ID)
	it := linkedItem(e.s, "lark:cont:1", prev.ID, "1", "follow-up", 1)
	if _, err := st.TaskLinks().RejectInboxTaskLink(ctx, next.ID, "link-cont-rej", it.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	e.s.superviseInbox(ctx, []*InboxItem{it}, nil)
	if it.Agent.TodoID != prev.ID {
		t.Fatalf("continuation migrated past rejected tombstone to %q", it.Agent.TodoID)
	}
	if g, ok := pendingInbox(e.s, next.ID); ok || len(e.f.notices()) != 0 {
		t.Fatalf("continuation woke rejected target: %+v notices=%v", g.Inbox, e.f.notices())
	}
}
