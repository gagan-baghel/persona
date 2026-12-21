package ternhost

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/extensions/engines-extra/terncli"
	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/proto"
)

// fakeTern answers the Tern host's tern commands from canned layouts (by window) and processes (by block), and
// records every call.
type fakeTern struct {
	mu      sync.Mutex
	inspect map[string]string
	procs   map[string]string
	capture string
	errs    map[string]error // by the command's first word
	calls   [][]string
}

func (f *fakeTern) client() *terncli.Client {
	return terncli.NewWith(func() string { return "tern" }, f.run)
}

func (f *fakeTern) run(_ context.Context, _ string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, args)
	if args[0] == "--version" {
		return []byte("tern 0.9.13 (8c6dfbd)\n"), nil
	}
	if err := f.errs[args[0]]; err != nil {
		return nil, err
	}
	window, rest := args[2], args[3:]
	switch args[0] {
	case "inspect":
		return []byte(f.inspect[window]), nil
	case "process":
		if p, ok := f.procs[rest[0]]; ok {
			return []byte(p), nil
		}
		return nil, fmt.Errorf("exit status 1: tern process: no block is called `%s`", rest[0])
	case "capture":
		return []byte(f.capture), nil
	case "new":
		return []byte(`{"session":7,"tab":8,"block":9}`), nil
	}
	return nil, nil
}

// called are the calls whose first word is cmd.
func (f *fakeTern) called(cmd string) [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out [][]string
	for _, c := range f.calls {
		if c[0] == cmd {
			out = append(out, c)
		}
	}
	return out
}

// ternLayout: the first window's session with a claude, a browser block, a shell, a codex behind node, classic
// herdr's client and a dead block; a second window's own session, and the first one again.
var ternLayout = map[string]string{
	"": `{"sessions":[{"id":4,"name":"Default","shown":true,"tabs":[
		{"id":10,"name":null,"number":1,"blocks":[
			{"id":11,"program":"/bin/zsh","cwd":"/home/me/app","title":"✳ Fix the build","live":true,"browser":null},
			{"id":12,"program":"","live":false,"browser":"https://example.com"}]},
		{"id":20,"name":"api","number":2,"blocks":[
			{"id":21,"program":"/bin/zsh","cwd":"/home/me/api","title":"zsh","live":true,"browser":null},
			{"id":22,"program":"/bin/zsh","cwd":"/home/me/api","title":"codex","live":true,"browser":null},
			{"id":23,"program":"/bin/zsh","cwd":"/home/me","title":"herdr","live":true,"browser":null},
			{"id":24,"program":"/bin/zsh","cwd":"/home/me","live":false,"browser":null}]}]}],
		"clients":[{"kind":"window","window":""},{"kind":"window","window":"w2"},{"kind":"cli","window":""}]}`,
	"w2": `{"sessions":[{"id":5,"name":"notes","tabs":[{"id":30,"number":1,"blocks":[
			{"id":31,"program":"/bin/zsh","cwd":"/home/me/notes","live":true,"browser":null}]}]},
		{"id":4,"name":"Default","tabs":[]}],"clients":[]}`,
}

var ternProcs = map[string]string{
	"11": `{"pane":11,"child":{"pid":100,"name":"zsh","argv":["/bin/zsh","-l"]},
		"foreground":{"pid":101,"name":"2.1.316","argv":["claude","--model","x"],"cwd":"/home/me/app"}}`,
	"21": `{"pane":21,"child":{"pid":200,"name":"zsh","argv":["/bin/zsh","-l"]},"foreground":{"pid":200,"name":"zsh","argv":["/bin/zsh","-l"]}}`,
	"22": `{"pane":22,"foreground":{"pid":301,"name":"node","argv":["node","/usr/lib/node_modules/@openai/codex/bin/codex.js"]}}`,
	"23": `{"pane":23,"foreground":{"pid":401,"name":"herdr","argv":["herdr"]}}`,
	"31": `{"pane":31,"foreground":{"pid":501,"name":"codex","argv":["codex"]}}`,
}

func TestTernSnapshot(t *testing.T) {
	f := &fakeTern{inspect: ternLayout, procs: ternProcs}
	h := New(f.client())
	l, err := h.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var spaces, slots, panes []string
	for _, s := range l.Spaces {
		spaces = append(spaces, fmt.Sprintf("%s:%s:%d", s.ID, s.Label, s.Number))
	}
	for _, s := range l.Slots {
		slots = append(slots, fmt.Sprintf("%s/%s:%s:%d", s.SpaceID, s.ID, s.Label, s.Number))
	}
	for _, p := range l.Panes {
		panes = append(panes, p.PaneID+"="+p.Agent)
	}
	// Session 4 counts once (the second window shows it too); the browser and the dead block are no panes; a shell
	// and herdr's client run no agent of Tern's.
	if !slices.Equal(spaces, []string{"4:Default:1", "5:notes:2"}) ||
		!slices.Equal(slots, []string{"4/10:1:1", "4/20:api:2", "5/30:1:1"}) ||
		!slices.Equal(panes, []string{"tern:11=claude", "tern:21=", "tern:22=codex", "tern:23=", "tern:31=codex"}) {
		t.Fatalf("spaces %q\nslots %q\npanes %q", spaces, slots, panes)
	}
	if len(l.Agents) != 3 {
		t.Fatalf("agents %+v", l.Agents)
	}
	a := l.Agents[0]
	if a.Title != "Fix the build" || a.RawTitle != "✳ Fix the build" || a.WorkspaceID != "4" || a.TabID != "10" ||
		a.Cwd != "/home/me/app" || a.ForegroundCwd != "/home/me/app" || a.AgentStatus != proto.StatusUnknown {
		t.Errorf("claude pane %+v", a)
	}
	// A block of the second window is addressed in it.
	if err := h.SendKeys(context.Background(), host.PaneRef{Kind: host.Tern, ID: "31"}, "enter"); err != nil {
		t.Fatal(err)
	}
	if got := f.called("send"); len(got) != 1 || !slices.Equal(got[0], []string{"send", "--window", "w2", "31", "keys", "enter"}) {
		t.Errorf("send %q", got)
	}
	if pids, err := h.PaneProcesses(context.Background(), host.PaneRef{Kind: host.Tern, ID: "11"}); err != nil || !slices.Equal(pids, []int{101, 100}) {
		t.Errorf("processes %v %v", pids, err)
	}
}

func TestTernNotRunning(t *testing.T) {
	f := &fakeTern{errs: map[string]error{"inspect": fmt.Errorf("exit status 1: tern inspect: no Tern is running (no session daemon)")}}
	if _, err := New(f.client()).Snapshot(context.Background()); !errors.Is(err, host.ErrNotRunning) {
		t.Errorf("snapshot: %v", err)
	}
}

func TestTernRead(t *testing.T) {
	f := &fakeTern{capture: "one\n\x1b[31mred\x1b[0m\n\n  \n\x1b[0m\n"}
	h := New(f.client())
	pane := host.PaneRef{Kind: host.Tern, ID: "11"}
	// Colors: rows end in \r\n; the blank rows at the bottom are dropped.
	got, err := h.Read(context.Background(), pane, host.ReadOpts{Source: "visible", ANSI: true})
	if err != nil || got != "one\r\n\x1b[31mred\x1b[0m\r\n" {
		t.Errorf("ansi read %q %v", got, err)
	}
	got, _ = h.Read(context.Background(), pane, host.ReadOpts{Source: "recent", Lines: 1})
	if got != "\x1b[31mred\x1b[0m\n" {
		t.Errorf("last line %q", got)
	}
	c := f.called("capture")
	if len(c) != 2 || !slices.Contains(c[0], "--ansi") || slices.Contains(c[0], "--scrollback") ||
		slices.Contains(c[1], "--ansi") || !slices.Contains(c[1], "--scrollback") {
		t.Errorf("captures %q", c)
	}
}

func TestTernPrompt(t *testing.T) {
	f := &fakeTern{inspect: ternLayout, procs: ternProcs}
	h := New(f.client())
	ctx := context.Background()
	// A shell in front: the text would run as a command, so nothing is typed.
	if err := h.Prompt(ctx, host.PaneRef{Kind: host.Tern, ID: "21"}, "fix it"); !errors.Is(err, host.ErrNotDelivered) {
		t.Fatalf("prompt to a shell: %v", err)
	}
	if got := f.called("send"); len(got) != 0 {
		t.Fatalf("typed into a shell: %q", got)
	}
	if err := h.Prompt(ctx, host.PaneRef{Kind: host.Tern, ID: "11"}, "fix it\x1b[201~"); err != nil {
		t.Fatal(err)
	}
	got := f.called("send")
	if len(got) != 2 || got[0][4] != "paste" || strings.Contains(got[0][5], "\x1b") || !strings.HasPrefix(got[0][5], "fix it") ||
		!slices.Equal(got[1], []string{"send", "--window", "", "11", "keys", "enter"}) {
		t.Errorf("sends %q", got)
	}
}

func TestTernStartRenameClose(t *testing.T) {
	f := &fakeTern{inspect: ternLayout, procs: ternProcs}
	h := New(f.client())
	ctx := context.Background()
	cr, err := h.CreateSpace(ctx, "/home/me/app", "")
	if err != nil || cr.SpaceID != "7" || cr.SlotID != "8" || cr.Pane != (host.PaneRef{Kind: host.Tern, ID: "9"}) {
		t.Fatalf("space %+v %v", cr, err)
	}
	if _, err := h.CreateSlot(ctx, "4", "/home/me", "build"); err != nil {
		t.Fatal(err)
	}
	if err := h.RenameSlot(ctx, "20", "backend"); err != nil { // through the tab's first block
		t.Fatal(err)
	}
	if err := h.RenameSpace(ctx, "4", "work"); err != nil {
		t.Fatal(err)
	}
	if got := f.called("new"); len(got) != 2 ||
		!slices.Equal(got[0], []string{"new", "--window", "", "session", "app", "--cwd", "/home/me/app", "--json"}) ||
		!slices.Equal(got[1], []string{"new", "--window", "", "tab", "4", "--cwd", "/home/me", "--json"}) {
		t.Errorf("new %q", got)
	}
	if got := f.called("rename"); len(got) != 3 || !slices.Equal(got[0][3:], []string{"9", "build"}) ||
		!slices.Equal(got[1][3:], []string{"21", "backend"}) || !slices.Equal(got[2][3:], []string{"4", "work"}) {
		t.Errorf("renames %q", got)
	}
	// Closing the last block of a session no window shows ends the session; one a window shows stays.
	for _, shown := range []bool{false, true} {
		f.inspect = map[string]string{"": fmt.Sprintf(`{"sessions":[{"id":7,"name":"app","shown":%v,"tabs":[]}],"clients":[]}`, shown)}
		f.calls = nil
		if err := h.Close(ctx, host.PaneRef{Kind: host.Tern, ID: "9"}, "7", "8"); err != nil {
			t.Fatal(err)
		}
		kills := f.called("kill")
		if shown && len(kills) != 0 || !shown && (len(kills) != 1 || !slices.Equal(kills[0], []string{"kill", "--window", "", "session", "7"})) {
			t.Errorf("shown=%v: kills %q", shown, kills)
		}
	}
}

// node.info: Tern is available when its binary is there and its daemon answers; the version is the binary's.
func TestTernProbe(t *testing.T) {
	missing := terncli.NewWith(func() string { return "" }, nil)
	if available, version := probe(t.Context(), missing); available || version != "" {
		t.Errorf("not installed: available=%t version=%q", available, version)
	}
	running := &fakeTern{inspect: map[string]string{"": `{"sessions":[]}`}}
	if available, version := probe(t.Context(), running.client()); !available || version != "0.9.13" {
		t.Errorf("running: available=%t version=%q", available, version)
	}
	stopped := &fakeTern{errs: map[string]error{"inspect": fmt.Errorf("exit status 1: no Tern is running")}}
	if available, version := probe(t.Context(), stopped.client()); available || version != "0.9.13" {
		t.Errorf("stopped: available=%t version=%q", available, version)
	}
}

func TestTernLookCancellationDoesNotPoisonCacheOrReturnPartial(t *testing.T) {
	t.Run("first call canceled does not cache failErr", func(t *testing.T) {
		f := &fakeTern{inspect: ternLayout, procs: ternProcs}
		var cancelInFirst sync.Once
		cctx, cancel := context.WithCancel(context.Background())
		client := terncli.NewWith(func() string { return "tern" }, func(ctx context.Context, bin string, args ...string) ([]byte, error) {
			if args[0] == "inspect" && ctx.Err() != nil {
				return nil, ctx.Err()
			}
			// Cancel caller ctx during the first inspect to mimic exec.CommandContext aborting a command.
			if args[0] == "inspect" {
				hit := false
				cancelInFirst.Do(func() {
					hit = true
					cancel()
				})
				if hit {
					return nil, errors.New("signal: killed")
				}
			}
			return f.run(ctx, bin, args...)
		})
		h := New(client)

		// Pre-canceled context returns context.Canceled without caching failErr.
		preCanceled, preCancel := context.WithCancel(context.Background())
		preCancel()
		if _, err := h.Snapshot(preCanceled); !errors.Is(err, context.Canceled) {
			t.Fatalf("pre-canceled Snapshot = %v, want context.Canceled", err)
		}

		// Mid-first-inspect cancellation returns context.Canceled without caching failErr.
		if _, err := h.Snapshot(cctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled first inspect Snapshot = %v, want context.Canceled", err)
		}

		// Immediate healthy call must succeed (failErr was not cached).
		l, err := h.Snapshot(context.Background())
		if err != nil {
			t.Fatalf("healthy Snapshot after canceled call failed: %v", err)
		}
		if len(l.Agents) != 3 {
			t.Fatalf("agents = %d, want 3", len(l.Agents))
		}
	})

	t.Run("mid-window cancel preserves existing view and remembered mappings", func(t *testing.T) {
		f := &fakeTern{inspect: ternLayout, procs: ternProcs}
		cctx, cancel := context.WithCancel(context.Background())
		var armed bool
		var armMu sync.Mutex
		h := New(terncli.NewWith(func() string { return "tern" }, func(ctx context.Context, bin string, args ...string) ([]byte, error) {
			armMu.Lock()
			isArmed := armed
			armMu.Unlock()
			if isArmed && args[0] == "inspect" && len(args) > 2 && args[2] == "w2" {
				cancel()
				return nil, context.Canceled
			}
			return f.run(ctx, bin, args...)
		}))
		if _, err := h.Snapshot(context.Background()); err != nil {
			t.Fatal(err)
		}
		h.remember("w2", "5", "32", "33")
		h.mu.Lock()
		prevView := h.view
		prevViewAt := time.Now()
		h.viewAt = prevViewAt
		h.mu.Unlock()

		armMu.Lock()
		armed = true
		armMu.Unlock()
		if v, err := h.Snapshot(cctx); !errors.Is(err, context.Canceled) || v != nil {
			t.Fatalf("mid-window canceled Snapshot = (%v, %v), want (nil, context.Canceled)", v, err)
		}

		// Existing cached view, remembered mapping, and healthy subsequent calls remain intact.
		h.mu.Lock()
		gotView := h.view
		gotViewAt := h.viewAt
		gotRem := h.remembered["33"]
		gotFail := h.failErr
		h.mu.Unlock()
		if gotView != prevView || !gotViewAt.Equal(prevViewAt) {
			t.Fatalf("existing cached view was overwritten by canceled Snapshot")
		}
		if gotRem != "w2" {
			t.Fatalf("remembered[33] = %q, want w2", gotRem)
		}
		if gotFail != nil {
			t.Fatalf("failErr = %v, want nil", gotFail)
		}
		armMu.Lock()
		armed = false
		armMu.Unlock()
		agents, err := h.Agents(context.Background())
		if err != nil || len(agents) != 3 {
			t.Fatalf("Agents after canceled Snapshot = (%d, %v), want (3, nil)", len(agents), err)
		}
	})

	t.Run("mid-process-query cancel returns ctx.Err and preserves cache", func(t *testing.T) {
		f := &fakeTern{inspect: ternLayout, procs: ternProcs}
		cctx, cancel := context.WithCancel(context.Background())
		var armMu sync.Mutex
		var armed bool
		var cancelOnce sync.Once
		h := New(terncli.NewWith(func() string { return "tern" }, func(ctx context.Context, bin string, args ...string) ([]byte, error) {
			armMu.Lock()
			isArmed := armed
			armMu.Unlock()
			if isArmed && args[0] == "process" {
				cancelOnce.Do(cancel)
				return nil, context.Canceled
			}
			return f.run(ctx, bin, args...)
		}))
		if _, err := h.Snapshot(context.Background()); err != nil {
			t.Fatal(err)
		}
		h.remember("w2", "5", "32", "33")
		h.mu.Lock()
		prevView := h.view
		h.viewAt = time.Now()
		h.mu.Unlock()

		armMu.Lock()
		armed = true
		armMu.Unlock()
		if l, err := h.Snapshot(cctx); !errors.Is(err, context.Canceled) || l != nil {
			t.Fatalf("mid-process canceled Snapshot = (%v, %v), want (nil, context.Canceled)", l, err)
		}
		h.mu.Lock()
		gotView := h.view
		gotRem := h.remembered["33"]
		gotFail := h.failErr
		h.mu.Unlock()
		if gotView != prevView || gotRem != "w2" || gotFail != nil {
			t.Fatalf("cache mutated after mid-process cancel: sameView=%v rem=%q failErr=%v", gotView == prevView, gotRem, gotFail)
		}
	})
}

func TestTernCrossWindowCreateAndGenGuard(t *testing.T) {
	ctx := context.Background()

	t.Run("CreateSlot in secondary window routes Run/Read/SendKeys and invalidates view for Agent", func(t *testing.T) {
		inspectCopy := map[string]string{"": ternLayout[""], "w2": ternLayout["w2"]}
		procsCopy := map[string]string{}
		for k, v := range ternProcs {
			procsCopy[k] = v
		}
		f := &fakeTern{inspect: inspectCopy, procs: procsCopy, capture: "hello\n"}
		client := terncli.NewWith(func() string { return "tern" }, func(ctx context.Context, bin string, args ...string) ([]byte, error) {
			if args[0] == "new" && len(args) > 4 && args[3] == "tab" && args[2] == "w2" {
				f.mu.Lock()
				f.calls = append(f.calls, args)
				f.mu.Unlock()
				return []byte(`{"session":5,"tab":32,"block":33}`), nil
			}
			return f.run(ctx, bin, args...)
		})
		h := New(client)
		if _, err := h.Snapshot(ctx); err != nil {
			t.Fatal(err)
		}

		// After CreateSlot opens tab 32 / block 33 in session 5 (window w2), Tern reports it in w2.
		f.mu.Lock()
		f.inspect["w2"] = `{"sessions":[{"id":5,"name":"notes","tabs":[
			{"id":30,"number":1,"blocks":[{"id":31,"program":"/bin/zsh","cwd":"/home/me/notes","live":true,"browser":null}]},
			{"id":32,"name":"agent","number":2,"blocks":[{"id":33,"program":"/bin/zsh","cwd":"/home/me/notes","title":"claude","live":true,"browser":null}]}
		]},{"id":4,"name":"Default","tabs":[]}],"clients":[]}`
		f.procs["33"] = `{"pane":33,"foreground":{"pid":601,"name":"claude","argv":["claude"],"cwd":"/home/me/notes"}}`
		f.mu.Unlock()

		cr, err := h.CreateSlot(ctx, "5", "/home/me/notes", "agent")
		if err != nil {
			t.Fatal(err)
		}
		if cr.SpaceID != "5" || cr.SlotID != "32" || cr.Pane != (host.PaneRef{Kind: host.Tern, ID: "33"}) {
			t.Fatalf("CreateSlot = %+v", cr)
		}

		// Immediate Run, Read, SendKeys must address --window w2 without a prior Snapshot.
		if err := h.Run(ctx, cr.Pane, "claude"); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if got, err := h.Read(ctx, cr.Pane, host.ReadOpts{Source: "visible"}); err != nil || got != "hello\n" {
			t.Fatalf("Read = (%q, %v)", got, err)
		}
		if err := h.SendKeys(ctx, cr.Pane, "enter"); err != nil {
			t.Fatalf("SendKeys: %v", err)
		}
		if got := f.called("run"); len(got) != 1 || !slices.Equal(got[0], []string{"run", "--window", "w2", "33", "claude"}) {
			t.Fatalf("run calls = %q", got)
		}
		if got := f.called("capture"); len(got) != 1 || !slices.Equal(got[0], []string{"capture", "--window", "w2", "33"}) {
			t.Fatalf("capture calls = %q", got)
		}
		if got := f.called("send"); len(got) != 1 || !slices.Equal(got[0], []string{"send", "--window", "w2", "33", "keys", "enter"}) {
			t.Fatalf("send calls = %q", got)
		}

		// Immediate Agent within ternViewReuse must refresh (viewAt invalidated) and find block 33 in w2.
		a, err := h.Agent(ctx, cr.Pane)
		if err != nil {
			t.Fatalf("Agent right after CreateSlot failed: %v", err)
		}
		if a.PaneID != "tern:33" || a.Agent != "claude" || a.WorkspaceID != "5" || a.TabID != "32" {
			t.Fatalf("Agent = %+v", a)
		}
	})

	t.Run("CreateSpace invalidates cached failErr and viewAt for immediate Agent", func(t *testing.T) {
		inspectCopy := map[string]string{
			"": `{"sessions":[{"id":7,"name":"app","shown":false,"tabs":[
				{"id":8,"number":1,"blocks":[{"id":9,"program":"/bin/zsh","cwd":"/home/me/app","title":"claude","live":true,"browser":null}]}
			]}],"clients":[{"kind":"window","window":""}]}`,
		}
		procsCopy := map[string]string{
			"9": `{"pane":9,"foreground":{"pid":701,"name":"claude","argv":["claude"],"cwd":"/home/me/app"}}`,
		}
		f := &fakeTern{inspect: inspectCopy, procs: procsCopy, errs: map[string]error{"inspect": errors.New("exit status 1: no Tern is running")}}
		h := New(f.client())
		if _, err := h.Snapshot(ctx); !errors.Is(err, host.ErrNotRunning) {
			t.Fatalf("initial failed Snapshot = %v", err)
		}
		// Daemon recovers before CreateSpace.
		f.mu.Lock()
		delete(f.errs, "inspect")
		f.mu.Unlock()

		cr, err := h.CreateSpace(ctx, "/home/me/app", "")
		if err != nil {
			t.Fatal(err)
		}
		a, err := h.Agent(ctx, cr.Pane)
		if err != nil {
			t.Fatalf("Agent right after CreateSpace failed: %v", err)
		}
		if a.PaneID != "tern:9" || a.Agent != "claude" {
			t.Fatalf("Agent = %+v", a)
		}
	})

	t.Run("CreateSpace primary window empty string overrides stale secondary window mapping", func(t *testing.T) {
		f := &fakeTern{inspect: ternLayout, procs: ternProcs}
		h := New(f.client())
		if _, err := h.Snapshot(ctx); err != nil {
			t.Fatal(err)
		}
		// Simulate a cached view that previously mapped block "9" to secondary window "w2".
		h.mu.Lock()
		h.view.window["9"] = "w2"
		h.mu.Unlock()

		cr, err := h.CreateSpace(ctx, "/home/me/app", "")
		if err != nil {
			t.Fatal(err)
		}
		if got := h.windowOf(cr.Pane.ID); got != "" {
			t.Fatalf("windowOf(%s) = %q, want primary window \"\"", cr.Pane.ID, got)
		}
		if err := h.Run(ctx, cr.Pane, "echo ok"); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if got := f.called("run"); len(got) != 1 || !slices.Equal(got[0], []string{"run", "--window", "", "9", "echo ok"}) {
			t.Fatalf("run calls = %q, want --window \"\"", got)
		}
	})

	t.Run("inflight stale look does not discard newer cross-window remembered mapping", func(t *testing.T) {
		inspectCopy := map[string]string{"": ternLayout[""], "w2": ternLayout["w2"]}
		procsCopy := map[string]string{}
		for k, v := range ternProcs {
			procsCopy[k] = v
		}
		f := &fakeTern{inspect: inspectCopy, procs: procsCopy, capture: "ok\n"}
		inLook := make(chan struct{})
		releaseLook := make(chan struct{})
		var gateArmed bool
		var gateMu sync.Mutex
		var gateOnce sync.Once
		client := terncli.NewWith(func() string { return "tern" }, func(ctx context.Context, bin string, args ...string) ([]byte, error) {
			if args[0] == "new" && len(args) > 4 && args[3] == "tab" && args[2] == "w2" {
				f.mu.Lock()
				f.calls = append(f.calls, args)
				f.mu.Unlock()
				return []byte(`{"session":5,"tab":32,"block":33}`), nil
			}
			if args[0] == "inspect" && len(args) > 2 && args[2] == "w2" {
				gateMu.Lock()
				armed := gateArmed
				gateMu.Unlock()
				if armed {
					gateOnce.Do(func() {
						close(inLook)
						<-releaseLook
					})
				}
			}
			return f.run(ctx, bin, args...)
		})
		h := New(client)
		// Initial Snapshot populates session 5 -> w2.
		if _, err := h.Snapshot(ctx); err != nil {
			t.Fatal(err)
		}

		// Start a second Snapshot and pause it mid-flight before CreateSlot.
		gateMu.Lock()
		gateArmed = true
		gateMu.Unlock()
		snapDone := make(chan error, 1)
		go func() {
			_, err := h.Snapshot(ctx)
			snapDone <- err
		}()
		<-inLook

		cr, err := h.CreateSlot(ctx, "5", "/home/me/notes", "agent")
		if err != nil {
			t.Fatal(err)
		}
		// Release the stale Snapshot while w2 still lacks block 33.
		close(releaseLook)
		if err := <-snapDone; err != nil {
			t.Fatal(err)
		}

		// Update Tern state so subsequent fresh look sees block 33.
		f.mu.Lock()
		f.inspect["w2"] = `{"sessions":[{"id":5,"name":"notes","tabs":[
			{"id":30,"number":1,"blocks":[{"id":31,"program":"/bin/zsh","cwd":"/home/me/notes","live":true,"browser":null}]},
			{"id":32,"name":"agent","number":2,"blocks":[{"id":33,"program":"/bin/zsh","cwd":"/home/me/notes","title":"claude","live":true,"browser":null}]}
		]},{"id":4,"name":"Default","tabs":[]}],"clients":[]}`
		f.procs["33"] = `{"pane":33,"foreground":{"pid":601,"name":"claude","argv":["claude"],"cwd":"/home/me/notes"}}`
		f.mu.Unlock()

		// Remembered mapping for block 33 -> w2 must survive the stale Snapshot.
		if err := h.Run(ctx, cr.Pane, "echo hi"); err != nil {
			t.Fatalf("Run after stale Snapshot: %v", err)
		}
		if got := f.called("run"); len(got) != 1 || !slices.Equal(got[0], []string{"run", "--window", "w2", "33", "echo hi"}) {
			t.Fatalf("run calls = %q, want --window w2", got)
		}
		// Agent must not reuse the stale Snapshot's view.
		a, err := h.Agent(ctx, cr.Pane)
		if err != nil {
			t.Fatalf("Agent after stale Snapshot: %v", err)
		}
		if a.PaneID != "tern:33" || a.Agent != "claude" {
			t.Fatalf("Agent = %+v", a)
		}
	})

	t.Run("inflight stale look does not clear newer generation failErr", func(t *testing.T) {
		f := &fakeTern{inspect: ternLayout, procs: ternProcs}
		inLook := make(chan struct{})
		releaseLook := make(chan struct{})
		var gateOnce sync.Once
		client := terncli.NewWith(func() string { return "tern" }, func(ctx context.Context, bin string, args ...string) ([]byte, error) {
			if args[0] == "inspect" && len(args) > 2 && args[2] == "w2" {
				gateOnce.Do(func() {
					close(inLook)
					<-releaseLook
				})
			}
			return f.run(ctx, bin, args...)
		})
		h := New(client)

		snapDone := make(chan error, 1)
		go func() {
			_, err := h.Snapshot(ctx)
			snapDone <- err
		}()
		<-inLook

		// Advance generation via remember, then record a newer generation failure.
		h.remember("w2", "5", "32", "33")
		f.mu.Lock()
		f.errs = map[string]error{"inspect": errors.New("exit status 1: no Tern is running")}
		f.mu.Unlock()
		if _, err := h.Snapshot(ctx); !errors.Is(err, host.ErrNotRunning) {
			t.Fatalf("newer generation Snapshot = %v, want host.ErrNotRunning", err)
		}

		// Finish stale gen-0 Snapshot; it must not clear gen-1's cached failErr.
		close(releaseLook)
		if err := <-snapDone; err != nil {
			t.Fatalf("stale Snapshot = %v", err)
		}
		h.mu.Lock()
		gotFail := h.failErr
		h.mu.Unlock()
		if !errors.Is(gotFail, host.ErrNotRunning) {
			t.Fatalf("failErr = %v, want host.ErrNotRunning preserved", gotFail)
		}
	})
}

func TestTernHostRememberWindowOfConcurrentRace(t *testing.T) {
	f := &fakeTern{inspect: ternLayout, procs: ternProcs}
	h := New(f.client())
	ctx := context.Background()

	done := make(chan struct{})
	var writers sync.WaitGroup
	for w := range 4 {
		writers.Add(1)
		go func(w int) {
			defer writers.Done()
			for i := 0; ; i++ {
				select {
				case <-done:
					return
				default:
					h.remember("w2", fmt.Sprintf("s-%d-%d", w, i%32), fmt.Sprintf("t-%d-%d", w, i%32), fmt.Sprintf("b-%d-%d", w, i%32))
				}
			}
		}(w)
	}

	var readers sync.WaitGroup
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for range 100 {
				_ = h.windowOf("b-0-1")
				_, _ = h.Agents(ctx)
			}
		}()
	}
	readers.Wait()
	close(done)
	writers.Wait()
}

func TestTernSecondaryWindowRefreshOnNotFound(t *testing.T) {
	ctx := context.Background()
	pane31 := host.PaneRef{Kind: host.Tern, ID: "31"}

	// newWindowScopedTern builds a fake Tern where each block and session belongs strictly to one window:
	// addressing it in the wrong window returns Tern's "no block/session is called" error.
	newWindowScopedTern := func() (*fakeTern, *terncli.Client, map[string]string) {
		inspectCopy := map[string]string{"": ternLayout[""], "w2": ternLayout["w2"]}
		procsCopy := map[string]string{}
		for k, v := range ternProcs {
			procsCopy[k] = v
		}
		owner := map[string]string{
			"4": "", "10": "", "11": "", "20": "", "21": "", "22": "", "23": "",
			"5": "w2", "30": "w2", "31": "w2",
		}
		f := &fakeTern{inspect: inspectCopy, procs: procsCopy, capture: "from w2\n"}
		client := terncli.NewWith(func() string { return "tern" }, func(ctx context.Context, bin string, args ...string) ([]byte, error) {
			if len(args) >= 4 && args[0] != "--version" && args[0] != "inspect" {
				window := args[2]
				target := args[3]
				if args[0] == "new" && len(args) >= 5 && args[3] == "tab" {
					target = args[4]
				}
				f.mu.Lock()
				wantWin, known := owner[target]
				f.mu.Unlock()
				if !known || wantWin != window {
					f.mu.Lock()
					f.calls = append(f.calls, args)
					f.mu.Unlock()
					if args[0] == "new" && len(args) >= 5 && args[3] == "tab" {
						return nil, fmt.Errorf("exit status 1: tern new: no session is called `%s`", target)
					}
					return nil, fmt.Errorf("exit status 1: tern %s: no block is called `%s`", args[0], target)
				}
				if args[0] == "new" && len(args) >= 5 && args[3] == "tab" {
					f.mu.Lock()
					f.calls = append(f.calls, args)
					owner["32"] = window
					owner["33"] = window
					f.mu.Unlock()
					return []byte(`{"session":5,"tab":32,"block":33}`), nil
				}
			}
			return f.run(ctx, bin, args...)
		})
		return f, client, owner
	}

	t.Run("cold Close closes secondary-window block instead of silently succeeding", func(t *testing.T) {
		f, client, _ := newWindowScopedTern()
		h := New(client)
		if err := h.Close(ctx, pane31, "", ""); err != nil {
			t.Fatalf("Close = %v", err)
		}
		closes := f.called("close")
		closedW2 := slices.ContainsFunc(closes, func(c []string) bool {
			return slices.Equal(c, []string{"close", "--window", "w2", "31"})
		})
		if !closedW2 {
			t.Fatalf("Close never closed block 31 in window w2; close calls = %q", closes)
		}
	})

	t.Run("cold window-scoped operations discover secondary window w2", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			run  func(t *testing.T, f *fakeTern, h *Host)
		}{
			{"Read", func(t *testing.T, f *fakeTern, h *Host) {
				got, err := h.Read(ctx, pane31, host.ReadOpts{Source: "visible"})
				if err != nil || got != "from w2\n" {
					t.Fatalf("Read = (%q, %v)", got, err)
				}
			}},
			{"SendText", func(t *testing.T, f *fakeTern, h *Host) {
				if err := h.SendText(ctx, pane31, "hi"); err != nil {
					t.Fatalf("SendText = %v", err)
				}
			}},
			{"SendKeys", func(t *testing.T, f *fakeTern, h *Host) {
				if err := h.SendKeys(ctx, pane31, "enter"); err != nil {
					t.Fatalf("SendKeys = %v", err)
				}
			}},
			{"Prompt", func(t *testing.T, f *fakeTern, h *Host) {
				if err := h.Prompt(ctx, pane31, "hello"); err != nil {
					t.Fatalf("Prompt = %v", err)
				}
				sends := f.called("send")
				if len(sends) != 2 || sends[0][2] != "w2" || sends[1][2] != "w2" {
					t.Fatalf("Prompt sends = %q, want both in w2", sends)
				}
			}},
			{"Run", func(t *testing.T, f *fakeTern, h *Host) {
				if err := h.Run(ctx, pane31, "echo hi"); err != nil {
					t.Fatalf("Run = %v", err)
				}
			}},
			{"PaneProcesses", func(t *testing.T, f *fakeTern, h *Host) {
				pids, err := h.PaneProcesses(ctx, pane31)
				if err != nil || !slices.Equal(pids, []int{501}) {
					t.Fatalf("PaneProcesses = (%v, %v)", pids, err)
				}
			}},
			{"PaneForeground", func(t *testing.T, f *fakeTern, h *Host) {
				fg, err := h.PaneForeground(ctx, pane31)
				if err != nil || !slices.Equal(fg, []string{"codex"}) {
					t.Fatalf("PaneForeground = (%v, %v)", fg, err)
				}
			}},
			{"CreateSlot", func(t *testing.T, f *fakeTern, h *Host) {
				cr, err := h.CreateSlot(ctx, "5", "/home/me/notes", "agent")
				if err != nil || cr.Pane.ID != "33" {
					t.Fatalf("CreateSlot = (%+v, %v)", cr, err)
				}
				renames := f.called("rename")
				if len(renames) != 1 || !slices.Equal(renames[0], []string{"rename", "--window", "w2", "33", "agent"}) {
					t.Fatalf("CreateSlot rename = %q, want --window w2", renames)
				}
				if got := h.windowOf("33"); got != "w2" {
					t.Fatalf("windowOf(33) = %q, want w2", got)
				}
			}},
			{"RenameSpace", func(t *testing.T, f *fakeTern, h *Host) {
				if err := h.RenameSpace(ctx, "5", "renamed"); err != nil {
					t.Fatalf("RenameSpace = %v", err)
				}
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f, client, _ := newWindowScopedTern()
				h := New(client)
				tc.run(t, f, h)
			})
		}
	})

	t.Run("block moved from secondary window to primary window retries with primary window", func(t *testing.T) {
		f, client, owner := newWindowScopedTern()
		h := New(client)
		if _, err := h.Snapshot(ctx); err != nil {
			t.Fatal(err)
		}
		// Move session 5 / block 31 from w2 to primary window "".
		f.mu.Lock()
		owner["5"], owner["30"], owner["31"] = "", "", ""
		f.inspect[""] = `{"sessions":[{"id":5,"name":"notes","tabs":[{"id":30,"number":1,"blocks":[
			{"id":31,"program":"/bin/zsh","cwd":"/home/me/notes","live":true,"browser":null}]}]}],
			"clients":[{"kind":"window","window":""},{"kind":"window","window":"w2"}]}`
		f.inspect["w2"] = `{"sessions":[],"clients":[]}`
		f.mu.Unlock()

		if err := h.SendKeys(ctx, pane31, "enter"); err != nil {
			t.Fatalf("SendKeys after move to primary window = %v", err)
		}
		sends := f.called("send")
		if len(sends) != 2 || sends[0][2] != "w2" || sends[1][2] != "" {
			t.Fatalf("send calls = %q, want retry from w2 to primary window \"\"", sends)
		}
	})

	t.Run("Close still succeeds for genuinely absent block and surfaces ErrNotRunning on refresh failure", func(t *testing.T) {
		_, client, _ := newWindowScopedTern()
		h := New(client)
		if err := h.Close(ctx, host.PaneRef{Kind: host.Tern, ID: "999"}, "", ""); err != nil {
			t.Fatalf("Close absent block = %v, want nil", err)
		}

		f2, client2, _ := newWindowScopedTern()
		f2.errs = map[string]error{"inspect": errors.New("exit status 1: no Tern is running")}
		h2 := New(client2)
		if err := h2.Close(ctx, pane31, "", ""); !errors.Is(err, host.ErrNotRunning) {
			t.Fatalf("Close with failing refresh = %v, want host.ErrNotRunning", err)
		}
	})
}

func TestTernHostAgentAndRenameSlotRefresh(t *testing.T) {
	ctx := context.Background()

	newStrictTern := func() (*fakeTern, *terncli.Client, map[string]string) {
		inspectCopy := map[string]string{"": ternLayout[""], "w2": ternLayout["w2"]}
		procsCopy := map[string]string{}
		for k, v := range ternProcs {
			procsCopy[k] = v
		}
		owner := map[string]string{
			"4": "", "10": "", "11": "", "20": "", "21": "", "22": "", "23": "",
			"5": "w2", "30": "w2", "31": "w2",
		}
		f := &fakeTern{inspect: inspectCopy, procs: procsCopy}
		client := terncli.NewWith(func() string { return "tern" }, func(ctx context.Context, bin string, args ...string) ([]byte, error) {
			if len(args) >= 4 && args[0] != "--version" && args[0] != "inspect" {
				window := args[2]
				target := args[3]
				f.mu.Lock()
				wantWin, known := owner[target]
				f.mu.Unlock()
				if !known || wantWin != window {
					f.mu.Lock()
					f.calls = append(f.calls, args)
					f.mu.Unlock()
					return nil, fmt.Errorf("exit status 1: tern %s: no block is called `%s`", args[0], target)
				}
			}
			return f.run(ctx, bin, args...)
		})
		return f, client, owner
	}

	t.Run("Agent refreshes cached view for externally opened block", func(t *testing.T) {
		f, client, owner := newStrictTern()
		h := New(client)
		if _, err := h.Snapshot(ctx); err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		owner["34"] = "w2"
		f.inspect["w2"] = `{"sessions":[{"id":5,"name":"notes","tabs":[{"id":30,"number":1,"blocks":[
			{"id":31,"program":"/bin/zsh","cwd":"/home/me/notes","live":true,"browser":null},
			{"id":34,"program":"/bin/zsh","cwd":"/home/me/notes","title":"claude","live":true,"browser":null}
		]}]}],"clients":[]}`
		f.procs["34"] = `{"pane":34,"foreground":{"pid":604,"name":"claude","argv":["claude"],"cwd":"/home/me/notes"}}`
		f.mu.Unlock()

		a, err := h.Agent(ctx, host.PaneRef{Kind: host.Tern, ID: "34"})
		if err != nil {
			t.Fatalf("Agent for newly opened external block = %v", err)
		}
		if a.PaneID != "tern:34" || a.Agent != "claude" || a.WorkspaceID != "5" {
			t.Fatalf("Agent = %+v, want tern:34 claude in workspace 5", a)
		}
	})

	t.Run("Agent refreshes and retries when cached block moved windows", func(t *testing.T) {
		f, client, owner := newStrictTern()
		h := New(client)
		if _, err := h.Snapshot(ctx); err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		owner["5"], owner["30"], owner["31"] = "", "", ""
		f.inspect[""] = `{"sessions":[{"id":5,"name":"notes","tabs":[{"id":30,"number":1,"blocks":[
			{"id":31,"program":"/bin/zsh","cwd":"/home/me/notes","live":true,"browser":null}]}]}],
			"clients":[{"kind":"window","window":""},{"kind":"window","window":"w2"}]}`
		f.inspect["w2"] = `{"sessions":[],"clients":[]}`
		f.mu.Unlock()

		a, err := h.Agent(ctx, host.PaneRef{Kind: host.Tern, ID: "31"})
		if err != nil {
			t.Fatalf("Agent after move to primary window = %v", err)
		}
		if a.PaneID != "tern:31" || a.Agent != "codex" {
			t.Fatalf("Agent = %+v, want tern:31 codex", a)
		}
	})

	t.Run("RenameSlot refreshes when cached first block of multi-pane tab was closed", func(t *testing.T) {
		f, client, owner := newStrictTern()
		h := New(client)
		if _, err := h.Snapshot(ctx); err != nil {
			t.Fatal(err)
		}
		// Close block 21 (the cached tabBlock for tab 20) while block 22 remains open in tab 20.
		f.mu.Lock()
		delete(owner, "21")
		f.inspect[""] = `{"sessions":[{"id":4,"name":"Default","shown":true,"tabs":[
			{"id":10,"name":null,"number":1,"blocks":[{"id":11,"program":"/bin/zsh","cwd":"/home/me/app","live":true,"browser":null}]},
			{"id":20,"name":"api","number":2,"blocks":[
				{"id":22,"program":"/bin/zsh","cwd":"/home/me/api","title":"codex","live":true,"browser":null},
				{"id":23,"program":"/bin/zsh","cwd":"/home/me","title":"herdr","live":true,"browser":null}]}]}],
			"clients":[{"kind":"window","window":""},{"kind":"window","window":"w2"}]}`
		f.mu.Unlock()

		if err := h.RenameSlot(ctx, "20", "renamed-api"); err != nil {
			t.Fatalf("RenameSlot after first block closed = %v", err)
		}
		renames := f.called("rename")
		if len(renames) != 2 || !slices.Equal(renames[0], []string{"rename", "--window", "", "21", "renamed-api"}) ||
			!slices.Equal(renames[1], []string{"rename", "--window", "", "22", "renamed-api"}) {
			t.Fatalf("rename calls = %q, want retry from closed block 21 to block 22", renames)
		}
	})

	t.Run("RenameSlot refreshes when cached tab moved windows and propagates ErrNotRunning", func(t *testing.T) {
		f, client, owner := newStrictTern()
		h := New(client)
		if _, err := h.Snapshot(ctx); err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		owner["5"], owner["30"], owner["31"] = "", "", ""
		f.inspect[""] = `{"sessions":[{"id":5,"name":"notes","tabs":[{"id":30,"number":1,"blocks":[
			{"id":31,"program":"/bin/zsh","cwd":"/home/me/notes","live":true,"browser":null}]}]}],
			"clients":[{"kind":"window","window":""},{"kind":"window","window":"w2"}]}`
		f.inspect["w2"] = `{"sessions":[],"clients":[]}`
		f.mu.Unlock()

		if err := h.RenameSlot(ctx, "30", "moved-notes"); err != nil {
			t.Fatalf("RenameSlot after tab moved windows = %v", err)
		}
		renames := f.called("rename")
		if len(renames) != 2 || !slices.Equal(renames[0], []string{"rename", "--window", "w2", "31", "moved-notes"}) ||
			!slices.Equal(renames[1], []string{"rename", "--window", "", "31", "moved-notes"}) {
			t.Fatalf("rename calls = %q, want retry from w2 to primary window \"\"", renames)
		}

		// When refresh fails because Tern is not running, RenameSlot surfaces host.ErrNotRunning.
		f.mu.Lock()
		delete(owner, "31")
		f.errs = map[string]error{"inspect": errors.New("exit status 1: no Tern is running")}
		f.mu.Unlock()
		if err := h.RenameSlot(ctx, "30", "fail-rename"); !errors.Is(err, host.ErrNotRunning) {
			t.Fatalf("RenameSlot with failing refresh = %v, want host.ErrNotRunning", err)
		}
	})
}
