package hub

// Browser-only live-stack fixture: the real hub routes, a real assistant.Service on the bus, and a real
// node.Node over a real temporary Git repository. It serves the compiled Web build; Playwright never intercepts
// /api/v1. Conversation rewind and session items are answered at the node boundary because no Claude TUI runs here;
// checkpoint capture/list/restore and every hub/manager route are the production code paths.

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/node"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

var (
	liveMu        sync.Mutex
	liveCalls     []string
	liveSHA1      string
	liveSHA2      string
	liveHead      string
	liveTodo      string
	liveTodoTitle string
	liveLang      = "en"
	livePlan      = "plan_live_release"
	liveMain      = "main-chat"
	liveDir       = "dir_release"
)

func TestWebLiveFixture(t *testing.T) {
	dist, port := os.Getenv("WEB_LIVE_DIST"), os.Getenv("WEB_LIVE_PORT")
	if dist == "" || port == "" {
		t.Skip("live browser fixture requires WEB_LIVE_DIST and WEB_LIVE_PORT")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.com", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	git("config", "user.name", "Fixture")
	git("config", "user.email", "fixture@example.com")
	write("retry.go", "package retry\n\nconst limit = 3\n")
	write("README.md", "Fixture repository for the live Persona demo.\n")
	git("add", ".")
	git("commit", "-qm", "base: retry loop drops its counter")
	// The initial fix and the rework are real commits with real SHAs.
	write("retry.go", "package retry\n\nconst limit = 3\n\nfunc reset() {}\n")
	git("add", ".")
	git("commit", "-qm", "fix: reset the retry counter after a transient failure")
	liveSHA1 = git("rev-parse", "HEAD")
	git("checkout", "-qb", "rework")
	write("retry.go", "package retry\n\nconst limit = 3\n\nfunc reset() {}\nfunc cap() int { return limit }\n")
	git("add", ".")
	git("commit", "-qm", "rework: keep the 3-attempt limit and show the regression test")
	liveSHA2 = git("rev-parse", "HEAD")
	git("checkout", "-qf", "main")
	// The stage-2 working tree: two uncommitted changes, captured as turn 1.
	write("retry.go", "package retry\n\nconst limit = 3\n\nfunc reset() {}\n// stage 2: prove the counter resets on success\n")
	write("retry_test.go", "package retry\n\nimport \"testing\"\n\nfunc TestReset(t *testing.T) { reset() }\n")
	liveHead = git("rev-parse", "HEAD")

	n, err := node.New("live-fixture")
	if err != nil {
		t.Fatal(err)
	}
	captured, err := node.FixtureCapture(context.Background(), n, repo, "demo-session", 1)
	if err != nil {
		t.Fatal(err)
	}
	// After turn 1 the user/agents changed the tree again; the restore must undo exactly this.
	write("retry.go", "package retry\n\nconst limit = 5\n\nfunc reset() {}\n")
	write("debug.log", "transient debug output\n")

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	// The node's real protocol endpoint.
	nodeEnd, callerEnd := net.Pipe()
	go func() { _ = n.Serve(ctx, nodeEnd, nodeEnd) }()
	nodeCaller := rpc.New("hub", callerEnd)
	go func() { _ = nodeCaller.Serve(ctx, callerEnd) }()

	h := newTestHub(t)
	h.cfg.Token = "live-demo-token"
	h.cfg.Name = "Live demo hub"
	if err := os.Symlink(dist, filepath.Join(h.cfg.dir, "web")); err != nil {
		t.Fatal(err)
	}

	// The machine the web sees, connected to the real node through a proxy that adds the checkpoint cwd and
	// answers only the TUI-shaped session calls that need a live Claude process.
	hubEnd, proxyEnd := net.Pipe()
	hubPeer, proxyPeer := rpc.New("h", hubEnd), rpc.New("n", proxyEnd)
	proxyPeer.OnRequest = func(callCtx context.Context, method string, params json.RawMessage) (any, error) {
		liveMu.Lock()
		liveCalls = append(liveCalls, method)
		liveMu.Unlock()
		var in map[string]any
		_ = json.Unmarshal(params, &in)
		switch method {
		case "session.items":
			liveMu.Lock()
			todoID, todoTitle, lang := liveTodo, liveTodoTitle, liveLang
			liveMu.Unlock()
			if todoTitle == "" {
				todoTitle = "Fix the flaky retry loop"
				if lang == "zh-Hans" {
					todoTitle = "修复重试循环偶发失效"
				}
			}
			items := []any{
				map[string]any{"id": "u1#0", "seq": 1, "role": "user", "kind": "text", "text": liveText("Fix the flaky retry loop and prove it with the regression test.", "修复重试循环偶发失效，并补上回归测试证明修复。"), "ts": time.Now().UTC()},
				map[string]any{"id": "a1#0", "seq": 2, "role": "assistant", "kind": "text", "text": liveText("Stage 2: the retry counter now resets on a successful attempt; the regression test passes.", "阶段 2：重试计数器已在成功尝试后重置；回归测试通过。"), "ts": time.Now().UTC()},
				map[string]any{"id": "u2#0", "seq": 3, "role": "user", "kind": "text", "text": liveText("Keep the 3-attempt limit and show me the regression test.", "保持 3 次尝试上限，并展示回归测试。"), "ts": time.Now().UTC()},
				map[string]any{"id": "a2#0", "seq": 4, "role": "assistant", "kind": "text", "text": liveText("The limit is unchanged; the test is in place.", "上限没有改变，测试已经就位。"), "ts": time.Now().UTC()},
			}
			if todoID != "" {
				items = append(items, map[string]any{"id": "n1", "seq": 5, "role": "user", "kind": "text", "text": todoTitle,
					"injected": map[string]any{"kind": "task_notice", "state": "needs", "title": todoTitle, "todo_id": todoID, "line": todoTitle + liveText(" needs you", " 需要你")}})
			}
			return map[string]any{"items": items, "has_more": false, "history": "h1", "to_seq": 5}, nil
		case "session.info":
			sid, _ := in["session_id"].(string)
			return map[string]any{"session": liveSessionFor(sid, repo)}, nil
		case "session.rewind":
			prompt, _ := in["prompt"].(string)
			return map[string]any{"prompt": prompt, "restore": in["restore"], "input_cleared": true, "history": "h0"}, nil
		case "session.start", "session.resume", "session.fork":
			cwd, _ := in["cwd"].(string)
			if cwd == "" {
				cwd = repo
			}
			return map[string]any{"session": map[string]any{"machine_id": "demo", "session_id": fmt.Sprintf("started-%d", time.Now().UnixNano()),
				"cwd": cwd, "agent": "claude", "status": "idle", "title": "Role pipeline stage"}, "terminal": map[string]any{}}, nil
		case "session.send", "session.send_once", "session.attach", "session.watch", "session.unwatch", "session.keys":
			return map[string]any{"ok": true, "queued": true}, nil
		case "checkpoint.list", "checkpoint.restore":
			in["cwd"] = repo
			var out any
			if err := nodeCaller.Call(callCtx, method, in, &out); err != nil {
				return nil, err
			}
			return out, nil
		default:
			return map[string]any{}, nil
		}
	}
	go func() { _ = hubPeer.Serve(ctx, hubEnd) }()
	go func() { _ = proxyPeer.Serve(ctx, proxyEnd) }()
	m := newMachine(h, MachineConfig{ID: "demo", Name: "Demo computer"})
	m.peer, m.online = hubPeer, true
	registerMachine(h, m)

	srv := httptest.NewServer(h.routes())
	defer srv.Close()

	a := connectAssistant(t, h)
	m.setSessions([]proto.Session{liveSession(repo), liveAssistantSession(liveDir, "Release readiness", repo), liveAssistantSession(liveMain, "Main", repo)})
	if err := assistant.FixtureSeedWorkspace(ctx, a.svc, liveMain, "demo", map[string]string{liveDir: "Release readiness"}); err != nil {
		t.Fatal(err)
	}
	// Keep the manager's devices mirror and the hub in step.
	time.Sleep(200 * time.Millisecond)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/__fixture/state":
			liveMu.Lock()
			calls := append([]string(nil), liveCalls...)
			liveMu.Unlock()
			headNow := gitOr(repo, "rev-parse", "HEAD")
			writeJSONFixture(w, map[string]any{"repo": repo, "head": liveHead, "head_now": headNow, "initial_fix": liveSHA1,
				"rework_fix": liveSHA2, "checkpoint": captured.Hash, "checkpoint_ref": captured.Ref,
				"node_calls": calls, "session_id": "demo-session", "machine_id": "demo",
				"plan_id": livePlan, "main": liveMain, "direction": liveDir})
			return
		case "/__fixture/plan":
			q := r.URL.Query()
			id := q.Get("id")
			if id == "" {
				id = livePlan
			}
			title := q.Get("title")
			if title == "" {
				title = liveText("Fix the flaky retry loop", "修复重试循环偶发失效")
			}
			prompt := q.Get("prompt")
			if prompt == "" {
				prompt = liveText("Fix the flaky retry loop without losing the 3-attempt limit, and add the regression test.",
					"在不放宽 3 次尝试上限的前提下修复重试循环，并补上回归测试。")
			}
			pipeline := &assistantwire.RolePipelinePlanSpec{Enabled: true, Stages: []assistantwire.RolePipelineStage{
				{Role: "@codeinsight", Prompt: liveText("Find the failing path read-only and hand on the findings.", "只读定位失败路径，并交接排查结论。"), Contract: assistantwire.RolePipelineStageContract{Artifact: true}},
				{Role: "@dev", Prompt: liveText("Implement the fix, add the regression test, and commit it.", "实现修复、补充回归测试并提交。"), Contract: assistantwire.RolePipelineStageContract{Commit: true}},
				{Role: "@review", Prompt: liveText("Review the exact commit and pass it or send it back.", "复核精确提交，通过或附上问题退回。"), Contract: assistantwire.RolePipelineStageContract{Commit: true, Verdict: true}},
			}}
			if err := assistant.FixtureSeedPlan(r.Context(), a.svc, id, liveMain, title, prompt, "demo", repo, pipeline); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSONFixture(w, map[string]any{"plan": id})
			return
		case "/__fixture/readonly-plan":
			q := r.URL.Query()
			title := q.Get("title")
			if title == "" {
				title = liveText("Research the retry semantics", "研究重试语义")
			}
			prompt := q.Get("prompt")
			if prompt == "" {
				prompt = liveText("Research the retry semantics read-only and shape a design.", "只读研究重试语义，并整理一份设计。")
			}
			args, _ := json.Marshal(map[string]any{"tasks": []map[string]any{{
				"title": title, "prompt": prompt, "machine": "demo", "cwd": repo, "role": "worker",
				"readonly": true, "permission": "plan", "user_requested": true, "why": liveText("read-only pipeline", "只读流水线"),
				"goal": liveText("A design for the retry semantics.", "重试语义的设计稿。"),
				"role_pipeline": map[string]any{"enabled": true, "stages": []map[string]any{
					{"role": "@codeinsight", "prompt": liveText("Research read-only and hand on an artifact.", "只读研究并交接产物。")},
					{"role": "@architect", "prompt": liveText("Shape the design as an artifact.", "整理设计并交接产物。")},
				}},
			}}})
			out, err := assistant.FixtureTaskPlan(r.Context(), a.svc, "demo", liveMain, args)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSONFixture(w, map[string]any{"result": out})
			return
		case "/__fixture/lang":
			lang := r.URL.Query().Get("lang")
			if lang == "" {
				lang = "en"
			}
			liveMu.Lock()
			liveLang = lang
			liveMu.Unlock()
			name := liveDirectionName()
			if err := assistant.FixtureRenameDirection(r.Context(), a.svc, liveDir, name); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			m.setSessions([]proto.Session{liveSession(repo), liveAssistantSession(liveDir, name, repo), liveAssistantSession(liveMain, "Main", repo)})
			writeJSONFixture(w, map[string]any{"lang": lang, "direction": name})
			return
		case "/__fixture/todo":
			q := r.URL.Query()
			liveMu.Lock()
			liveTodo = q.Get("id")
			liveTodoTitle = q.Get("title")
			liveMu.Unlock()
			writeJSONFixture(w, map[string]any{"todo": liveTodo, "title": liveTodoTitle})
			return
		case "/__fixture/dirty":
			write("retry.go", "package retry\n\nconst limit = 5\n\nfunc reset() {}\n")
			write("debug.log", "transient debug output\n")
			writeJSONFixture(w, map[string]any{"ok": true})
			return
		case "/__fixture/proof":
			writeJSONFixture(w, map[string]any{"head": gitOr(repo, "rev-parse", "HEAD"), "branch": gitOr(repo, "rev-parse", "--abbrev-ref", "HEAD"),
				"branches": strings.Split(gitOr(repo, "for-each-ref", "--format=%(refname:short) %(objectname)", "refs/heads"), "\n"),
				"refs":     strings.Split(gitOr(repo, "for-each-ref", "--format=%(refname)", "refs/persona/checkpoints"), "\n"),
				"status":   gitOr(repo, "status", "--porcelain"), "retry": readFixture(repo, "retry.go"), "debug": readFixture(repo, "debug.log")})
			return
		case "/__fixture/stop":
			go func() { time.Sleep(50 * time.Millisecond); os.Exit(0) }()
			w.WriteHeader(204)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if fixtureShellRoute(w, r) {
				return
			}
			srv.Config.Handler.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/" || !strings.Contains(filepath.Base(r.URL.Path), ".") {
			srv.Config.Handler.ServeHTTP(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(dist, filepath.Clean("/"+r.URL.Path)))
	})
	final := httptest.NewUnstartedServer(handler)
	final.Listener.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		t.Fatal(err)
	}
	final.Listener = listener
	final.Start()
	defer final.Close()
	fmt.Printf("WEB_LIVE_READY %s\n", final.URL)
	select {
	case <-ctx.Done():
	case <-time.After(20 * time.Minute):
		t.Fatal("live browser fixture timed out")
	}
}

func liveSession(repo string) proto.Session {
	yes := true
	now := time.Now().UTC()
	return proto.Session{MachineID: "demo", SessionID: "demo-session", Title: liveText("Fix the flaky retry loop", "修复重试循环偶发失效"), Cwd: repo, Worktree: repo,
		Agent: "claude", Status: proto.StatusIdle, StartedByPersona: true, UpdatedAt: now,
		Capabilities: &proto.SessionCapabilities{Read: true, Send: true, Interrupt: true, Approve: true, Rewind: &yes, RewindCode: &yes, EditInPlace: true}}
}

// liveAssistantSession is a Persona side conversation the web opens at /persona/<id>; the direction's own name comes from
// the manager's seeded directions book, and its concurrent pipelines from the real to-dos.
func liveAssistantSession(id, title, repo string) proto.Session {
	now := time.Now().UTC()
	return proto.Session{MachineID: "demo", SessionID: id, Title: title, Cwd: repo, Worktree: repo,
		Agent: "claude", Status: proto.StatusIdle, StartedByPersona: true, Assistant: true, UpdatedAt: now,
		Capabilities: &proto.SessionCapabilities{Read: true, Send: true, Interrupt: true, Approve: true, EditInPlace: true}}
}

func liveSessionFor(id, repo string) proto.Session {
	if id == liveDir {
		return liveAssistantSession(id, liveDirectionName(), repo)
	}
	if id == liveMain {
		return liveAssistantSession(id, "Main", repo)
	}
	return liveSession(repo)
}

// liveText returns the demo's English or Simplified Chinese copy. The language is set per browser variant through
// /__fixture/lang; the transcript, plan tasks and direction names follow it so the Chinese run verifies real Chinese
// content, not English seeded under Chinese chrome.
func liveText(en, zh string) string {
	liveMu.Lock()
	lang := liveLang
	liveMu.Unlock()
	if lang == "zh-Hans" {
		return zh
	}
	return en
}

func liveDirectionName() string {
	return liveText("Release readiness", "发布准备")
}

func gitOr(dir string, args ...string) string {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out))
}

func readFixture(dir, name string) string {
	b, _ := os.ReadFile(filepath.Join(dir, name))
	return string(b)
}

func writeJSONFixture(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// fixtureShellRoute answers the application-shell routes that need the hub's Postgres for state unrelated to this
// demo (the manager roster, optional extension slots, launcher inventories). Everything the demo shows is real.
func fixtureShellRoute(w http.ResponseWriter, r *http.Request) bool {
	path := r.URL.Path
	switch {
	case strings.HasPrefix(path, "/api/v1/assistant/conversations/") && strings.HasSuffix(path, "/topics"):
		writeJSONFixture(w, map[string]any{"capability": "available", "board": map[string]any{
			"logical_conversation_id": "main-chat", "goal": "", "version": 0, "freshness": "unknown",
			"persistent": false, "updated_at": time.Now().UTC(), "counts": map[string]any{"needs_action": 0, "handed_off": 0, "resolved": 0, "total": 0},
			"topics": []any{},
		}})
	case path == "/api/v1/assistant/calls":
		writeJSONFixture(w, map[string]any{"calls": []any{}})
	case path == "/api/v1/managers":
		writeJSONFixture(w, map[string]any{"managers": []any{map[string]any{"id": "assistant", "name": "Persona", "online": true, "builtin": true, "default": true}}, "default": "assistant"})
	case path == "/api/v1/agents":
		writeJSONFixture(w, map[string]any{"sources": []any{}})
	case path == "/api/v1/agents/prefs":
		writeJSONFixture(w, map[string]any{})
	case path == "/api/v1/agents/display-settings":
		writeJSONFixture(w, map[string]any{})
	case path == "/api/v1/agents/sessions":
		writeJSONFixture(w, map[string]any{"sessions": []any{}, "total": 0})
	case path == "/api/v1/workspace-board/settings":
		writeJSONFixture(w, map[string]any{})
	case path == "/api/v1/usage/windows":
		writeJSONFixture(w, map[string]any{"windows": []any{}})
	case path == "/api/v1/machines/demo/herdr":
		writeJSONFixture(w, map[string]any{"tabs": []any{}, "panes": []any{}})
	case path == "/api/v1/extensions/-/web-shells":
		writeJSONFixture(w, map[string]any{"shells": []any{}})
	case path == "/api/v1/extensions/-/ui":
		writeJSONFixture(w, map[string]any{"slots": []any{}})
	case path == "/api/v1/settings/web-fonts":
		writeJSONFixture(w, map[string]any{})
	case path == "/api/v1/text-lookup":
		writeJSONFixture(w, map[string]any{})
	case path == "/api/v1/extensions":
		writeJSONFixture(w, map[string]any{"extensions": []any{}})
	case path == "/api/v1/extensions/-/prompts":
		writeJSONFixture(w, map[string]any{"prompts": []any{}})
	case path == "/api/v1/channels":
		writeJSONFixture(w, map[string]any{"channels": []any{}})
	case path == "/api/v1/agents/turn-changes/settings":
		writeJSONFixture(w, map[string]any{})
	case path == "/api/v1/assistant/saved-prompts":
		writeJSONFixture(w, map[string]any{"prompts": []any{}})
	case strings.HasSuffix(path, "/mode-changes"):
		writeJSONFixture(w, map[string]any{"changes": []any{}})
	case path == "/api/v1/model-profiles":
		writeJSONFixture(w, map[string]any{"profiles": []any{}})
	case path == "/api/v1/kb/selection":
		writeJSONFixture(w, map[string]any{"sources": []any{}, "selection": map[string]any{}})
	case path == "/api/v1/assistant/memory":
		writeJSONFixture(w, map[string]any{"memory": []any{}})
	case path == "/api/v1/machines/demo/herdr/sessions":
		writeJSONFixture(w, map[string]any{"sessions": []any{}})
	case path == "/api/v1/machines/demo/claude-live-replies":
		writeJSONFixture(w, map[string]any{"replies": []any{}})
	case path == "/api/v1/machines/demo/agent-dirs/hidden":
		writeJSONFixture(w, map[string]any{"dirs": []any{}})
	case path == "/api/v1/machines/demo/claude-dirs":
		writeJSONFixture(w, map[string]any{"dirs": []any{}, "blocked": []any{}, "home": "/tmp", "live": false})
	case path == "/api/v1/settings/inbox-twin":
		writeJSONFixture(w, map[string]any{})
	case path == "/api/v1/assistant/standing-authorizations":
		writeJSONFixture(w, map[string]any{"authorizations": []any{}})
	case path == "/api/v1/extensions/-/operations":
		writeJSONFixture(w, map[string]any{"operations": []any{}})
	case path == "/api/v1/connectors":
		writeJSONFixture(w, map[string]any{"connectors": []any{}})
	case path == "/api/v1/mail/accounts":
		writeJSONFixture(w, map[string]any{"accounts": []any{}})
	case path == "/api/v1/bots/feishu":
		writeJSONFixture(w, map[string]any{"bots": []any{}})
	default:
		return false
	}
	return true
}
