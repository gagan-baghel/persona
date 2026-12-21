package rexhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/extensions/engines-extra/rexcli"
	"github.com/nwverse/persona/server/internal/dialogwire"
	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/proto"
)

type fakeRex struct {
	mu       sync.Mutex
	ls       string
	views    map[string]string
	procs    map[string]string
	titles   map[string]string
	statuses map[string]string
	clients  map[string]string
	capture  string
	errs     map[string]error
	calls    []fakeRexCall
}

type fakeRexCall struct {
	args  []string
	stdin string
}

func (f *fakeRex) client() *rexcli.Client {
	return rexcli.NewWith(func() string { return "rex" }, f.run)
}

func (f *fakeRex) run(_ context.Context, _ string, stdin []byte, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fakeRexCall{args: append([]string(nil), args...), stdin: string(stdin)})
	if len(args) > 0 && args[0] == "version" {
		return []byte("rex 0.1.0-preview.21\ncommit: 202b1b3\n"), nil
	}
	rest := args
	if len(rest) > 0 && rest[0] == "--autostart=false" {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return nil, errors.New("empty args")
	}
	if err := f.errs[rest[0]]; err != nil {
		return nil, err
	}
	switch rest[0] {
	case "ls":
		return []byte(f.ls), nil
	case "capture":
		return []byte(f.capture), nil
	case "send", "send-key":
		return nil, nil
	case "block":
		// block call [-s S] -b B METHOD
		var bid, method string
		for i := 2; i < len(rest); i++ {
			if rest[i] == "-b" && i+1 < len(rest) {
				bid = rest[i+1]
				i++
			} else if rest[i] == "-s" && i+1 < len(rest) {
				i++
			} else {
				method = rest[i]
			}
		}
		if err := f.errs[method]; err != nil {
			return nil, err
		}
		switch method {
		case "process":
			if p, ok := f.procs[bid]; ok {
				return []byte(p), nil
			}
			return nil, fmt.Errorf(`exit status 1: Error: block target %q not found`, bid)
		case "title":
			if t, ok := f.titles[bid]; ok {
				return []byte(t), nil
			}
			return []byte(`{"title":""}`), nil
		case "program_status":
			if statuses, ok := f.statuses[bid]; ok {
				return []byte(statuses), nil
			}
			return []byte(`{"records":[]}`), nil
		}
	case "api":
		// api call [-s S] METHOD [-]
		var sid, method string
		for i := 2; i < len(rest); i++ {
			if rest[i] == "-s" && i+1 < len(rest) {
				sid = rest[i+1]
				i++
			} else if rest[i] != "-" {
				method = rest[i]
			}
		}
		if err := f.errs[method]; err != nil {
			return nil, err
		}
		switch method {
		case "server.status":
			return []byte(`{"pid":123,"api_revision":18}`), nil
		case "session.view":
			if v, ok := f.views[sid]; ok {
				return []byte(v), nil
			}
			return nil, fmt.Errorf("exit status 1: session_not_found")
		case "session.create":
			return []byte(`{"session_id":"session:new","initial_windows":[{"window_id":"window:new","block_ids":["block:new"],"revision":1}]}`), nil
		case "session.new_window":
			return []byte(`{"window_id":"window:tab2","block_ids":["block:tab2"],"revision":2}`), nil
		case "session.new_split":
			return []byte(`{"block_ids":["block:split1"],"revision":3}`), nil
		case "session.list_clients":
			if c, ok := f.clients[sid]; ok {
				return []byte(c), nil
			}
			return []byte(`{"clients":[]}`), nil
		default:
			return []byte(`{}`), nil
		}
	}
	return nil, nil
}

func (f *fakeRex) calledMethod(method string) []fakeRexCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []fakeRexCall
	for _, c := range f.calls {
		if slices.Contains(c.args, method) {
			out = append(out, c)
		}
	}
	return out
}

func sampleRex() *fakeRex {
	return &fakeRex{
		ls: `{"sessions":[{"session_id":"session:s1","label":"workspace-1"}]}`,
		views: map[string]string{
			"session:s1": `{"revision":1,"session_id":"session:s1","label":"workspace-1","active_window_id":"window:w1","windows":[
				{"window_id":"window:w1","label":"Window 1","focused_block_id":"block:b1","layers":[
					{"layer_id":"layer:l1","kind":"tiled","blocks":[
						{"block_id":"block:b1","label":"shell","creator_name":"com.superlogical.terminal","flavor":"com.superlogical.terminal.shell"},
						{"block_id":"block:onb","label":"welcome","creator_name":"com.superlogical.onboarding","flavor":"com.superlogical.onboarding.onboarding"}
					]}
				]},
				{"window_id":"window:w2","label":"api","focused_block_id":"block:b2","layers":[
					{"layer_id":"layer:l2","kind":"tiled","blocks":[
						{"block_id":"block:b2","label":"shell","creator_name":"com.superlogical.terminal","flavor":"com.superlogical.terminal.shell"},
						{"block_id":"block:b3","label":"shell","creator_name":"com.superlogical.terminal","flavor":"com.superlogical.terminal.shell"},
						{"block_id":"block:b4","label":"shell","creator_name":"com.superlogical.terminal","flavor":"com.superlogical.terminal.shell"}
					]}
				]}
			]}`,
		},
		procs: map[string]string{
			"block:b1": `{"child":{"pid":100,"name":"login","path":"/usr/bin/login"},
				"foreground":{"pid":101,"name":"2.1.329","path":"/home/me/.local/share/claude/versions/2.1.329","argv0":"claude","cwd":"/home/me/app"},
				"ancestors":[{"pid":102,"name":"zsh","path":"/bin/zsh","argv0":"-zsh","cwd":"/home/me/app"}]}`,
			"block:b2": `{"child":{"pid":200,"name":"login"},
				"foreground":{"pid":201,"name":"zsh","argv0":"-zsh","cwd":"/home/me/api"}}`,
			"block:b3": `{"foreground":{"pid":301,"name":"node","argv0":"node","cwd":"/home/me/api"}}`,
			"block:b4": `{"foreground":{"pid":401,"name":"herdr","argv0":"herdr","cwd":"/home/me"}}`,
		},
		titles: map[string]string{
			"block:b1": `{"title":"✳ Fix the build"}`,
			"block:b2": `{"title":"zsh"}`,
			"block:b3": `{"title":"codex"}`,
			"block:b4": `{"title":"herdr"}`,
		},
	}
}

func TestRexHostSnapshotAndProcesses(t *testing.T) {
	oldRead := readRexProcArgv
	readRexProcArgv = func(pid int) []string {
		if pid == 301 {
			return []string{"node", "/usr/lib/node_modules/@openai/codex/bin/codex.js"}
		}
		return nil
	}
	defer func() { readRexProcArgv = oldRead }()

	f := sampleRex()
	h := New(f.client())
	ctx := context.Background()

	if v := h.Version(ctx); v != "0.1.0-preview.21" {
		t.Fatalf("version = %q", v)
	}
	layout, err := h.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(layout.Spaces) != 1 || layout.Spaces[0].ID != "session:s1" || layout.Spaces[0].Label != "workspace-1" {
		t.Fatalf("spaces = %+v", layout.Spaces)
	}
	if len(layout.Slots) != 2 || layout.Slots[0].ID != "window:w1" || layout.Slots[1].Label != "api" {
		t.Fatalf("slots = %+v", layout.Slots)
	}
	// Onboarding block is skipped: 4 terminal blocks total.
	if len(layout.Panes) != 4 {
		t.Fatalf("panes = %d, want 4", len(layout.Panes))
	}
	// b1 (claude) and b3 (codex behind node) are agents; b2 (zsh) and b4 (herdr) are not.
	if len(layout.Agents) != 2 {
		t.Fatalf("agents = %+v, want 2", layout.Agents)
	}
	if layout.Agents[0].PaneID != "rex:block:b1" || layout.Agents[0].Agent != "claude" || layout.Agents[0].AgentStatus != proto.StatusUnknown || layout.Agents[0].Title != "Fix the build" {
		t.Errorf("agent[0] = %+v", layout.Agents[0])
	}
	if layout.Agents[1].PaneID != "rex:block:b3" || layout.Agents[1].Agent != "codex" {
		t.Errorf("agent[1] = %+v", layout.Agents[1])
	}

	pids, err := h.PaneProcesses(ctx, host.PaneRef{Kind: host.Rex, ID: "block:b1"})
	if err != nil || !slices.Equal(pids, []int{101, 102, 100}) {
		t.Errorf("PaneProcesses = %v, %v", pids, err)
	}
	fg, err := h.PaneForeground(ctx, host.PaneRef{Kind: host.Rex, ID: "block:b1"})
	if err != nil || !slices.Equal(fg, []string{"2.1.329", "claude"}) {
		t.Errorf("PaneForeground = %v, %v", fg, err)
	}
}

func TestRexHostReadPromptAndNotDelivered(t *testing.T) {
	f := sampleRex()
	f.capture = "line 1\n\x1b[32mline 2\x1b[0m\n\x1b[0m   \n\n"
	h := New(f.client())
	ctx := context.Background()
	if _, err := h.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}

	pane := host.PaneRef{Kind: host.Rex, ID: "block:b1"}
	got, err := h.Read(ctx, pane, host.ReadOpts{ANSI: true, Lines: 1})
	if err != nil || got != "\x1b[32mline 2\x1b[0m\r\n" {
		t.Fatalf("Read ANSI = %q, %v", got, err)
	}

	// Prompt into shell pane (block:b2) is refused with ErrNotDelivered, nothing pasted.
	shellPane := host.PaneRef{Kind: host.Rex, ID: "block:b2"}
	if err := h.Prompt(ctx, shellPane, "hi"); !errors.Is(err, host.ErrNotDelivered) {
		t.Fatalf("Prompt into shell = %v, want ErrNotDelivered", err)
	}
	if len(f.calledMethod("block.event")) != 0 {
		t.Fatalf("block.event was called for shell pane")
	}

	// Prompt into claude pane pastes via block.event then presses enter.
	if err := h.Prompt(ctx, pane, "hello\x1bworld"); err != nil {
		t.Fatalf("Prompt into claude = %v", err)
	}
	events := f.calledMethod("block.event")
	if len(events) != 1 || strings.Contains(events[0].stdin, "\x1b") {
		t.Fatalf("paste calls = %+v", events)
	}
	if len(f.calledMethod("send-key")) != 1 {
		t.Fatalf("send-key calls = %+v", f.calledMethod("send-key"))
	}
}

func TestRexHostLaunchRenameSplitClose(t *testing.T) {
	f := sampleRex()
	h := New(f.client())
	ctx := context.Background()

	cr, err := h.CreateSpace(ctx, "/tmp/demo", "")
	if err != nil {
		t.Fatal(err)
	}
	if cr.SpaceID != "session:new" || cr.SlotID != "window:new" || cr.Pane.String() != "rex:block:new" {
		t.Fatalf("CreateSpace = %+v", cr)
	}
	if err := h.Run(ctx, cr.Pane, "claude"); err != nil {
		t.Fatalf("Run = %v", err)
	}

	slot, err := h.CreateSlot(ctx, "session:s1", "/tmp/demo", "tests")
	if err != nil {
		t.Fatal(err)
	}
	if slot.SlotID != "window:tab2" || slot.Pane.String() != "rex:block:tab2" {
		t.Fatalf("CreateSlot = %+v", slot)
	}

	splitPane, err := h.Split(ctx, slot.Pane, "down", "/tmp/demo")
	if err != nil {
		t.Fatal(err)
	}
	if splitPane.String() != "rex:block:split1" {
		t.Fatalf("Split = %s", splitPane)
	}
	splits := f.calledMethod("session.new_split")
	var splitReq map[string]any
	if err := json.Unmarshal([]byte(splits[0].stdin), &splitReq); err != nil || splitReq["direction"] != "vertical" || splitReq["focus"] != false {
		t.Fatalf("split req = %s", splits[0].stdin)
	}

	if err := h.RenameSpace(ctx, "session:s1", "renamed-space"); err != nil {
		t.Fatal(err)
	}
	if err := h.RenameSlot(ctx, "window:tab2", "renamed-tab"); err != nil {
		t.Fatal(err)
	}

	// Close last block in an unattached empty session destroys the session.
	f.views["session:empty"] = `{"revision":2,"session_id":"session:empty","windows":[]}`
	if err := h.Close(ctx, host.PaneRef{Kind: host.Rex, ID: "block:last"}, "session:empty", "window:last"); err != nil {
		t.Fatal(err)
	}
	if len(f.calledMethod("session.destroy")) != 1 {
		t.Fatalf("expected session.destroy for empty unattached session")
	}

	if err := h.CloseSlot(ctx, "window:tab2"); err != nil {
		t.Fatal(err)
	}
	if len(f.calledMethod("session.close_window")) != 1 {
		t.Fatalf("expected session.close_window")
	}
}

func TestRexMissingBinary(t *testing.T) {
	client := rexcli.NewWith(func() string { return "" }, nil)
	if available, version := probe(t.Context(), client); available || version != "" {
		t.Fatalf("missing binary: available=%t version=%q", available, version)
	}
	h := New(client)
	if _, err := h.CreateSpace(t.Context(), "/work", "app"); !errors.Is(err, host.ErrNotRunning) {
		t.Fatalf("start without Rex: %v", err)
	}
	err := h.SendText(t.Context(), host.ParsePane("rex:block:old"), "input")
	if !errors.Is(err, host.ErrNotRunning) || !errors.Is(err, host.ErrNotDelivered) {
		t.Fatalf("input without Rex: %v", err)
	}
}

func TestRexProbe(t *testing.T) {
	f := sampleRex()
	if available, version := probe(t.Context(), f.client()); !available || version != "0.1.0-preview.21" {
		t.Fatalf("running: available=%t version=%q", available, version)
	}

	f.errs = map[string]error{"server.status": errors.New("exit status 1: Error: no Rex server is running, and autostart is disabled")}
	if available, version := probe(t.Context(), f.client()); available || version != "0.1.0-preview.21" {
		t.Fatalf("stopped: available=%t version=%q", available, version)
	}
}

// TestRexEventChange: the host's own rex calls (each a client of its own) never set off a new look, or every look would
// set off the next; blocks, windows and sessions changing do, and a bell or desktop notification is urgent.
func TestRexEventChange(t *testing.T) {
	for _, c := range []struct {
		ev              rexcli.Event
		refresh, urgent bool
	}{
		{rexcli.NewEvent("client_joined", "", "", "", ""), false, false},
		{rexcli.NewEvent("client_left", "", "", "", ""), false, false},
		{rexcli.NewEvent("tailscale_status_changed", "", "", "", ""), false, false},
		{rexcli.NewEvent("session_event", "", "client_connected", "", ""), false, false},
		{rexcli.NewEvent("session_event", "", "client_disconnected", "", ""), false, false},
		{rexcli.NewEvent("session_event", "", "block_owner_changed", "", ""), false, false},
		{rexcli.NewEvent("session_event", "", "block_event", "", "size_changed"), false, false},
		{rexcli.NewEvent("session_event", "", "block_event", "", "selection_copied"), false, false},
		{rexcli.NewEvent("session_created", "", "", "", ""), true, false},
		{rexcli.NewEvent("session_destroyed", "", "", "", ""), true, false},
		{rexcli.NewEvent("session_event", "", "window_created", "", ""), true, false},
		{rexcli.NewEvent("session_event", "", "block_closed", "", ""), true, false},
		{rexcli.NewEvent("session_event", "", "session_label_changed", "", ""), true, false},
		{rexcli.NewEvent("session_event", "", "block_event", "", "process_changed"), true, false},
		{rexcli.NewEvent("session_event", "", "block_event", "", "title_changed"), true, false},
		{rexcli.NewEvent("session_event", "", "block_event", "", "bell"), true, true},
		{rexcli.NewEvent("session_event", "", "block_event", "", "desktop_notification"), true, true},
	} {
		if refresh, urgent := rexEventChange(c.ev); refresh != c.refresh || urgent != c.urgent {
			t.Errorf("%+v: refresh %v urgent %v, want %v %v", c.ev, refresh, urgent, c.refresh, c.urgent)
		}
	}
}

func TestRexHostRememberSessionOfConcurrentRace(t *testing.T) {
	f := &fakeRex{ls: `{"sessions":[]}`}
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
					h.remember("session:new", fmt.Sprintf("window:w-%d-%d", w, i%64), fmt.Sprintf("block:b-%d-%d", w, i%64))
				}
			}
		}(w)
	}

	var readers sync.WaitGroup
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for range 200 {
				_, _ = h.sessionOf(ctx, "block:missing")
			}
		}()
	}
	readers.Wait()
	close(done)
	writers.Wait()
}

func TestRexHostRememberInvalidatesStaleViewAndPreservesMappingAcrossInflightLook(t *testing.T) {
	ctx := context.Background()

	t.Run("create invalidates cached view for Agent", func(t *testing.T) {
		f := sampleRex()
		h := New(f.client())
		if _, err := h.Snapshot(ctx); err != nil {
			t.Fatal(err)
		}

		// After CreateSlot adds block:tab2, Rex reports it in session.view and block process.
		f.mu.Lock()
		f.views["session:s1"] = `{"revision":2,"session_id":"session:s1","label":"workspace-1","active_window_id":"window:tab2","windows":[
			{"window_id":"window:w1","label":"Window 1","focused_block_id":"block:b1","layers":[
				{"layer_id":"layer:l1","kind":"tiled","blocks":[
					{"block_id":"block:b1","label":"shell","creator_name":"com.superlogical.terminal","flavor":"com.superlogical.terminal.shell"}
				]}
			]},
			{"window_id":"window:tab2","label":"tests","focused_block_id":"block:tab2","layers":[
				{"layer_id":"layer:l3","kind":"tiled","blocks":[
					{"block_id":"block:tab2","label":"shell","creator_name":"com.superlogical.terminal","flavor":"com.superlogical.terminal.shell"}
				]}
			]}
		]}`
		f.procs["block:tab2"] = `{"foreground":{"pid":501,"name":"claude","argv0":"claude","cwd":"/tmp/demo"}}`
		f.titles["block:tab2"] = `{"title":"tests"}`
		f.mu.Unlock()

		slot, err := h.CreateSlot(ctx, "session:s1", "/tmp/demo", "tests")
		if err != nil {
			t.Fatal(err)
		}
		a, err := h.Agent(ctx, slot.Pane)
		if err != nil {
			t.Fatalf("Agent right after CreateSlot failed: %v", err)
		}
		if a.PaneID != "rex:block:tab2" || a.Agent != "claude" {
			t.Fatalf("Agent = %+v, want rex:block:tab2 claude", a)
		}
	})

	t.Run("inflight look does not discard newer remembered mapping or cache stale view", func(t *testing.T) {
		f := sampleRex()
		inLook := make(chan struct{})
		releaseLook := make(chan struct{})
		var gateOnce sync.Once
		client := rexcli.NewWith(func() string { return "rex" }, func(ctx context.Context, bin string, stdin []byte, args ...string) ([]byte, error) {
			if slices.Contains(args, "session.view") {
				gateOnce.Do(func() {
					close(inLook)
					<-releaseLook
				})
			}
			return f.run(ctx, bin, stdin, args...)
		})
		h := New(client)

		snapDone := make(chan error, 1)
		go func() {
			_, err := h.Snapshot(ctx)
			snapDone <- err
		}()
		<-inLook

		cr, err := h.CreateSpace(ctx, "/tmp/demo", "")
		if err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		f.ls = `{"sessions":[{"session_id":"session:s1","label":"workspace-1"},{"session_id":"session:new","label":"demo"}]}`
		f.views["session:new"] = `{"revision":1,"session_id":"session:new","label":"demo","active_window_id":"window:new","windows":[
			{"window_id":"window:new","label":"Window 1","focused_block_id":"block:new","layers":[
				{"layer_id":"layer:new","kind":"tiled","blocks":[
					{"block_id":"block:new","label":"shell","creator_name":"com.superlogical.terminal","flavor":"com.superlogical.terminal.shell"}
				]}
			]}
		]}`
		f.procs["block:new"] = `{"foreground":{"pid":601,"name":"claude","argv0":"claude","cwd":"/tmp/demo"}}`
		f.titles["block:new"] = `{"title":"demo"}`
		f.mu.Unlock()

		close(releaseLook)
		if err := <-snapDone; err != nil {
			t.Fatal(err)
		}

		lsBefore := len(f.calledMethod("ls"))
		if err := h.Run(ctx, cr.Pane, "echo hi"); err != nil {
			t.Fatalf("Run after inflight look: %v", err)
		}
		if got := len(f.calledMethod("ls")); got != lsBefore {
			t.Fatalf("Run triggered %d extra ls call(s); remembered mapping was lost", got-lsBefore)
		}

		a, err := h.Agent(ctx, cr.Pane)
		if err != nil {
			t.Fatalf("Agent after inflight look failed: %v", err)
		}
		if a.PaneID != "rex:block:new" || a.Agent != "claude" {
			t.Fatalf("Agent = %+v, want rex:block:new claude", a)
		}
	})
}

func TestRexLookCancellationDoesNotPoisonCacheOrReturnPartial(t *testing.T) {
	oldRead := readRexProcArgv
	readRexProcArgv = func(int) []string { return nil }
	defer func() { readRexProcArgv = oldRead }()

	t.Run("first call canceled does not cache failErr", func(t *testing.T) {
		f := sampleRex()
		cctx, cancel := context.WithCancel(context.Background())
		var cancelFirst sync.Once
		client := rexcli.NewWith(func() string { return "rex" }, func(ctx context.Context, bin string, stdin []byte, args ...string) ([]byte, error) {
			if slices.Contains(args, "ls") {
				hit := false
				cancelFirst.Do(func() {
					hit = true
					cancel()
				})
				if hit {
					return nil, errors.New("signal: killed")
				}
			}
			return f.run(ctx, bin, stdin, args...)
		})
		h := New(client)

		// Pre-canceled context returns context.Canceled without caching failErr.
		preCtx, preCancel := context.WithCancel(context.Background())
		preCancel()
		if _, err := h.Snapshot(preCtx); !errors.Is(err, context.Canceled) {
			t.Fatalf("pre-canceled Snapshot = %v, want context.Canceled", err)
		}

		// Mid-Sessions cancellation returns context.Canceled without caching failErr.
		if _, err := h.Snapshot(cctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled Sessions Snapshot = %v, want context.Canceled", err)
		}

		// Immediate healthy call succeeds (failErr was not cached).
		l, err := h.Snapshot(context.Background())
		if err != nil {
			t.Fatalf("healthy Snapshot after canceled call failed: %v", err)
		}
		if len(l.Panes) != 4 {
			t.Fatalf("panes = %d, want 4", len(l.Panes))
		}
	})

	t.Run("mid-session-view cancel returns ctx.Err and preserves cache and remembered", func(t *testing.T) {
		f := sampleRex()
		f.ls = `{"sessions":[{"session_id":"session:s1","label":"workspace-1"},{"session_id":"session:s2","label":"workspace-2"}]}`
		f.views["session:s2"] = `{"revision":1,"session_id":"session:s2","label":"workspace-2","windows":[
			{"window_id":"window:w3","label":"w3","layers":[{"layer_id":"layer:l3","kind":"tiled","blocks":[
				{"block_id":"block:b5","label":"shell","creator_name":"com.superlogical.terminal","flavor":"com.superlogical.terminal.shell"}
			]}]}
		]}`
		f.procs["block:b5"] = `{"foreground":{"pid":501,"name":"claude","argv0":"claude","cwd":"/home/me/s2"}}`
		f.titles["block:b5"] = `{"title":"s2"}`

		cctx, cancel := context.WithCancel(context.Background())
		var armMu sync.Mutex
		var armed bool
		h := New(rexcli.NewWith(func() string { return "rex" }, func(ctx context.Context, bin string, stdin []byte, args ...string) ([]byte, error) {
			armMu.Lock()
			isArmed := armed
			armMu.Unlock()
			if isArmed && slices.Contains(args, "session.view") && slices.Contains(args, "session:s2") {
				cancel()
				return nil, context.Canceled
			}
			return f.run(ctx, bin, stdin, args...)
		}))

		if _, err := h.Snapshot(context.Background()); err != nil {
			t.Fatal(err)
		}
		h.remember("session:s2", "window:new", "block:new")
		h.mu.Lock()
		prevView := h.view
		prevViewAt := time.Now()
		h.viewAt = prevViewAt
		h.mu.Unlock()

		armMu.Lock()
		armed = true
		armMu.Unlock()
		if l, err := h.Snapshot(cctx); !errors.Is(err, context.Canceled) || l != nil {
			t.Fatalf("mid-session canceled Snapshot = (%v, %v), want (nil, context.Canceled)", l, err)
		}

		h.mu.Lock()
		gotView := h.view
		gotViewAt := h.viewAt
		gotRem := h.remembered["block:new"]
		gotFail := h.failErr
		h.mu.Unlock()
		if gotView != prevView || !gotViewAt.Equal(prevViewAt) {
			t.Fatalf("existing cached view was overwritten by canceled Snapshot")
		}
		if gotRem != "session:s2" {
			t.Fatalf("remembered[block:new] = %q, want session:s2", gotRem)
		}
		if gotFail != nil {
			t.Fatalf("failErr = %v, want nil", gotFail)
		}
		armMu.Lock()
		armed = false
		armMu.Unlock()
		agents, err := h.Agents(context.Background())
		if err != nil || len(agents) != 2 {
			t.Fatalf("Agents after canceled Snapshot = (%d, %v), want (2, nil)", len(agents), err)
		}
	})

	t.Run("mid-process-query cancel returns ctx.Err and preserves cache and remembered", func(t *testing.T) {
		f := sampleRex()
		cctx, cancel := context.WithCancel(context.Background())
		var armMu sync.Mutex
		var armed bool
		var cancelOnce sync.Once
		h := New(rexcli.NewWith(func() string { return "rex" }, func(ctx context.Context, bin string, stdin []byte, args ...string) ([]byte, error) {
			armMu.Lock()
			isArmed := armed
			armMu.Unlock()
			if isArmed && slices.Contains(args, "process") {
				cancelOnce.Do(cancel)
				return nil, context.Canceled
			}
			return f.run(ctx, bin, stdin, args...)
		}))

		if _, err := h.Snapshot(context.Background()); err != nil {
			t.Fatal(err)
		}
		h.remember("session:s1", "window:tab2", "block:tab2")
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
		gotRem := h.remembered["block:tab2"]
		gotFail := h.failErr
		h.mu.Unlock()
		if gotView != prevView || gotRem != "session:s1" || gotFail != nil {
			t.Fatalf("cache mutated after mid-process cancel: sameView=%v rem=%q failErr=%v", gotView == prevView, gotRem, gotFail)
		}
	})

	t.Run("mid-title cancel skips program_status and preserves cache and remembered", func(t *testing.T) {
		f := sampleRex()
		f.statuses = map[string]string{
			"block:b1": `{"records":[{"app":"claude-code","state":"working","owner":{"pid":101,"name":"2.1.329"}}]}`,
		}
		cctx, cancel := context.WithCancel(context.Background())
		var armMu sync.Mutex
		var armed bool
		var cancelOnce sync.Once
		h := New(rexcli.NewWith(func() string { return "rex" }, func(ctx context.Context, bin string, stdin []byte, args ...string) ([]byte, error) {
			armMu.Lock()
			isArmed := armed
			armMu.Unlock()
			if isArmed && slices.Contains(args, "title") && slices.Contains(args, "block:b1") {
				cancelOnce.Do(cancel)
				return nil, context.Canceled
			}
			return f.run(ctx, bin, stdin, args...)
		}))

		if _, err := h.Snapshot(context.Background()); err != nil {
			t.Fatal(err)
		}
		h.remember("session:s1", "window:tab2", "block:tab2")
		h.mu.Lock()
		prevView := h.view
		h.viewAt = time.Now()
		h.mu.Unlock()
		statusBefore := len(f.calledMethod("program_status"))

		armMu.Lock()
		armed = true
		armMu.Unlock()
		if l, err := h.Snapshot(cctx); !errors.Is(err, context.Canceled) || l != nil {
			t.Fatalf("mid-title canceled Snapshot = (%v, %v), want (nil, context.Canceled)", l, err)
		}

		// Canceled block:b1 must not issue a redundant program_status call after title cancellation.
		for _, call := range f.calledMethod("program_status")[statusBefore:] {
			if slices.Contains(call.args, "block:b1") {
				t.Fatalf("program_status called for block:b1 after title cancellation: %v", call.args)
			}
		}
		h.mu.Lock()
		gotView := h.view
		gotRem := h.remembered["block:tab2"]
		gotFail := h.failErr
		h.mu.Unlock()
		if gotView != prevView || gotRem != "session:s1" || gotFail != nil {
			t.Fatalf("cache mutated after mid-title cancel: sameView=%v rem=%q failErr=%v", gotView == prevView, gotRem, gotFail)
		}
	})

	t.Run("mid-program-status cancel preserves cached OSC7501 view and remembered", func(t *testing.T) {
		f := sampleRex()
		f.statuses = map[string]string{
			"block:b1": `{"records":[{"app":"claude-code","state":"blocked","kind":"permission","msg":"Approve?","owner":{"pid":101,"name":"2.1.329"}}]}`,
		}
		cctx, cancel := context.WithCancel(context.Background())
		var armMu sync.Mutex
		var armed bool
		var cancelOnce sync.Once
		h := New(rexcli.NewWith(func() string { return "rex" }, func(ctx context.Context, bin string, stdin []byte, args ...string) ([]byte, error) {
			armMu.Lock()
			isArmed := armed
			armMu.Unlock()
			if isArmed && slices.Contains(args, "program_status") && slices.Contains(args, "block:b1") {
				cancelOnce.Do(cancel)
				return nil, context.Canceled
			}
			return f.run(ctx, bin, stdin, args...)
		}))

		l0, err := h.Snapshot(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if l0.Panes[0].OSC7501 == nil || l0.Panes[0].OSC7501.State != dialogwire.OSC7501Blocked {
			t.Fatalf("initial OSC7501 = %+v, want blocked", l0.Panes[0].OSC7501)
		}
		h.remember("session:s1", "window:tab2", "block:tab2")
		h.mu.Lock()
		prevView := h.view
		prevViewAt := time.Now()
		h.viewAt = prevViewAt
		h.mu.Unlock()

		armMu.Lock()
		armed = true
		armMu.Unlock()
		if l, err := h.Snapshot(cctx); !errors.Is(err, context.Canceled) || l != nil {
			t.Fatalf("mid-program-status canceled Snapshot = (%v, %v), want (nil, context.Canceled)", l, err)
		}

		h.mu.Lock()
		gotView := h.view
		gotViewAt := h.viewAt
		gotRem := h.remembered["block:tab2"]
		gotFail := h.failErr
		h.mu.Unlock()
		if gotView != prevView || !gotViewAt.Equal(prevViewAt) || gotRem != "session:s1" || gotFail != nil {
			t.Fatalf("cache mutated after mid-program-status cancel: sameView=%v sameViewAt=%v rem=%q failErr=%v", gotView == prevView, gotViewAt.Equal(prevViewAt), gotRem, gotFail)
		}
		armMu.Lock()
		armed = false
		armMu.Unlock()
		agents, err := h.Agents(context.Background())
		if err != nil || len(agents) != 1 || agents[0].OSC7501 == nil || agents[0].OSC7501.State != dialogwire.OSC7501Blocked {
			t.Fatalf("cached Agents after canceled Snapshot = (%+v, %v), want preserved OSC7501 blocked", agents, err)
		}
	})

	t.Run("Agent mid-program-status cancel returns ctx.Err instead of degraded row", func(t *testing.T) {
		f := sampleRex()
		f.statuses = map[string]string{
			"block:b1": `{"records":[{"app":"claude-code","state":"blocked","kind":"permission","msg":"Approve?","owner":{"pid":101,"name":"2.1.329"}}]}`,
		}
		actx, acancel := context.WithCancel(context.Background())
		var agentArmMu sync.Mutex
		var agentArmed bool
		h := New(rexcli.NewWith(func() string { return "rex" }, func(ctx context.Context, bin string, stdin []byte, args ...string) ([]byte, error) {
			agentArmMu.Lock()
			isAgentArmed := agentArmed
			agentArmMu.Unlock()
			if isAgentArmed && slices.Contains(args, "program_status") && slices.Contains(args, "block:b1") {
				acancel()
				return nil, context.Canceled
			}
			return f.run(ctx, bin, stdin, args...)
		}))
		if _, err := h.Snapshot(context.Background()); err != nil {
			t.Fatal(err)
		}
		agentArmMu.Lock()
		agentArmed = true
		agentArmMu.Unlock()
		if a, err := h.Agent(actx, host.PaneRef{Kind: host.Rex, ID: "block:b1"}); !errors.Is(err, context.Canceled) || a != nil {
			t.Fatalf("mid-program-status canceled Agent = (%+v, %v), want (nil, context.Canceled)", a, err)
		}
	})

	t.Run("inflight stale look does not clear newer generation failErr", func(t *testing.T) {
		f := sampleRex()
		inLook := make(chan struct{})
		releaseLook := make(chan struct{})
		var gateOnce sync.Once
		client := rexcli.NewWith(func() string { return "rex" }, func(ctx context.Context, bin string, stdin []byte, args ...string) ([]byte, error) {
			if slices.Contains(args, "session.view") {
				gateOnce.Do(func() {
					close(inLook)
					<-releaseLook
				})
			}
			return f.run(ctx, bin, stdin, args...)
		})
		h := New(client)

		snapDone := make(chan error, 1)
		go func() {
			_, err := h.Snapshot(context.Background())
			snapDone <- err
		}()
		<-inLook

		// Advance generation via remember, then record a newer generation failure.
		h.remember("session:s1", "window:tab2", "block:tab2")
		f.mu.Lock()
		f.errs = map[string]error{"ls": errors.New("exit status 1: Error: no Rex server is running, and autostart is disabled")}
		f.mu.Unlock()
		if _, err := h.Snapshot(context.Background()); !errors.Is(err, host.ErrNotRunning) {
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

func TestRexHostStaleSessionAndAgentRefresh(t *testing.T) {
	ctx := context.Background()
	paneB1 := host.PaneRef{Kind: host.Rex, ID: "block:b1"}

	// newSessionScopedRex builds a fake Rex where every session-scoped CLI/API call verifies that
	// the target block or window belongs to the session passed in -s.
	newSessionScopedRex := func() (*fakeRex, *rexcli.Client, map[string]string) {
		f := sampleRex()
		f.capture = "from session\n"
		owner := map[string]string{
			"window:w1": "session:s1",
			"block:b1":  "session:s1",
			"window:w2": "session:s1",
			"block:b2":  "session:s1",
			"block:b3":  "session:s1",
			"block:b4":  "session:s1",
		}
		client := rexcli.NewWith(func() string { return "rex" }, func(ctx context.Context, bin string, stdin []byte, args ...string) ([]byte, error) {
			rest := args
			if len(rest) > 0 && rest[0] == "--autostart=false" {
				rest = rest[1:]
			}
			var sid, bid string
			for i := 0; i < len(rest); i++ {
				if rest[i] == "-s" && i+1 < len(rest) {
					sid = rest[i+1]
					i++
				} else if rest[i] == "-b" && i+1 < len(rest) {
					bid = rest[i+1]
					i++
				}
			}
			checkTarget := func(target string) error {
				if target == "" {
					return nil
				}
				f.mu.Lock()
				want, ok := owner[target]
				f.mu.Unlock()
				if !ok || want != sid {
					f.mu.Lock()
					f.calls = append(f.calls, fakeRexCall{args: append([]string(nil), args...), stdin: string(stdin)})
					f.mu.Unlock()
					return fmt.Errorf(`exit status 1: Error: target %q not found in session %q`, target, sid)
				}
				return nil
			}
			if len(rest) > 0 {
				switch rest[0] {
				case "capture", "send", "send-key", "block":
					if err := checkTarget(bid); err != nil {
						return nil, err
					}
				case "api":
					if len(stdin) > 0 {
						var body map[string]any
						if json.Unmarshal(stdin, &body) == nil {
							for _, key := range []string{"block_id", "anchor_id", "window_id"} {
								if target, _ := body[key].(string); target != "" {
									if err := checkTarget(target); err != nil {
										return nil, err
									}
								}
							}
						}
					}
				}
			}
			return f.run(ctx, bin, stdin, args...)
		})
		return f, client, owner
	}

	moveW1ToS2 := func(f *fakeRex, owner map[string]string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		owner["window:w1"] = "session:s2"
		owner["block:b1"] = "session:s2"
		f.ls = `{"sessions":[{"session_id":"session:s1","label":"workspace-1"},{"session_id":"session:s2","label":"workspace-2"}]}`
		f.views["session:s1"] = `{"revision":2,"session_id":"session:s1","label":"workspace-1","active_window_id":"window:w2","windows":[
			{"window_id":"window:w2","label":"api","focused_block_id":"block:b2","layers":[
				{"layer_id":"layer:l2","kind":"tiled","blocks":[
					{"block_id":"block:b2","label":"shell","creator_name":"com.superlogical.terminal","flavor":"com.superlogical.terminal.shell"}
				]}
			]}
		]}`
		f.views["session:s2"] = `{"revision":1,"session_id":"session:s2","label":"workspace-2","active_window_id":"window:w1","windows":[
			{"window_id":"window:w1","label":"Window 1","focused_block_id":"block:b1","layers":[
				{"layer_id":"layer:l1","kind":"tiled","blocks":[
					{"block_id":"block:b1","label":"shell","creator_name":"com.superlogical.terminal","flavor":"com.superlogical.terminal.shell"}
				]}
			]}
		]}`
	}

	t.Run("Agent refreshes cached view for externally opened block", func(t *testing.T) {
		f, client, owner := newSessionScopedRex()
		h := New(client)
		if _, err := h.Snapshot(ctx); err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		owner["block:ext"] = "session:s1"
		f.views["session:s1"] = `{"revision":2,"session_id":"session:s1","label":"workspace-1","active_window_id":"window:w1","windows":[
			{"window_id":"window:w1","label":"Window 1","focused_block_id":"block:ext","layers":[
				{"layer_id":"layer:l1","kind":"tiled","blocks":[
					{"block_id":"block:b1","label":"shell","creator_name":"com.superlogical.terminal","flavor":"com.superlogical.terminal.shell"},
					{"block_id":"block:ext","label":"shell","creator_name":"com.superlogical.terminal","flavor":"com.superlogical.terminal.shell"}
				]}
			]}
		]}`
		f.procs["block:ext"] = `{"foreground":{"pid":701,"name":"claude","argv0":"claude","cwd":"/home/me/ext"}}`
		f.titles["block:ext"] = `{"title":"ext"}`
		f.mu.Unlock()

		a, err := h.Agent(ctx, host.PaneRef{Kind: host.Rex, ID: "block:ext"})
		if err != nil {
			t.Fatalf("Agent for newly opened external block = %v", err)
		}
		if a.PaneID != "rex:block:ext" || a.Agent != "claude" {
			t.Fatalf("Agent = %+v, want rex:block:ext claude", a)
		}
	})

	t.Run("Agent refreshes and retries when cached block moved sessions", func(t *testing.T) {
		f, client, owner := newSessionScopedRex()
		h := New(client)
		if _, err := h.Snapshot(ctx); err != nil {
			t.Fatal(err)
		}
		moveW1ToS2(f, owner)

		a, err := h.Agent(ctx, paneB1)
		if err != nil {
			t.Fatalf("Agent after block moved to session:s2 = %v", err)
		}
		if a.WorkspaceID != "session:s2" || a.Agent != "claude" {
			t.Fatalf("Agent = %+v, want WorkspaceID=session:s2 claude", a)
		}
	})

	t.Run("session-scoped operations refresh and retry after move", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			run  func(t *testing.T, f *fakeRex, h *Host)
		}{
			{"Read", func(t *testing.T, f *fakeRex, h *Host) {
				got, err := h.Read(ctx, paneB1, host.ReadOpts{})
				if err != nil || got != "from session\n" {
					t.Fatalf("Read = (%q, %v)", got, err)
				}
			}},
			{"SendText", func(t *testing.T, f *fakeRex, h *Host) {
				if err := h.SendText(ctx, paneB1, "hi"); err != nil {
					t.Fatalf("SendText = %v", err)
				}
			}},
			{"SendKeys", func(t *testing.T, f *fakeRex, h *Host) {
				if err := h.SendKeys(ctx, paneB1, "enter"); err != nil {
					t.Fatalf("SendKeys = %v", err)
				}
			}},
			{"Prompt", func(t *testing.T, f *fakeRex, h *Host) {
				if err := h.Prompt(ctx, paneB1, "hello"); err != nil {
					t.Fatalf("Prompt = %v", err)
				}
				events := f.calledMethod("block.event")
				if len(events) != 1 || !slices.Contains(events[0].args, "session:s2") {
					t.Fatalf("block.event calls = %+v, want session:s2", events)
				}
			}},
			{"Run", func(t *testing.T, f *fakeRex, h *Host) {
				if err := h.Run(ctx, paneB1, "echo hi"); err != nil {
					t.Fatalf("Run = %v", err)
				}
				keys := f.calledMethod("send-key")
				if len(keys) != 1 || !slices.Contains(keys[0].args, "session:s2") {
					t.Fatalf("send-key calls = %+v, want session:s2", keys)
				}
			}},
			{"RenameSlot", func(t *testing.T, f *fakeRex, h *Host) {
				if err := h.RenameSlot(ctx, "window:w1", "moved-tab"); err != nil {
					t.Fatalf("RenameSlot = %v", err)
				}
			}},
			{"Split", func(t *testing.T, f *fakeRex, h *Host) {
				pane, err := h.Split(ctx, paneB1, "down", "/tmp/demo")
				if err != nil || pane.ID != "block:split1" {
					t.Fatalf("Split = (%+v, %v)", pane, err)
				}
				sid, err := h.sessionOf(ctx, pane.ID)
				if err != nil || sid != "session:s2" {
					t.Fatalf("remembered session for split = (%q, %v), want session:s2", sid, err)
				}
			}},
			{"PaneProcesses", func(t *testing.T, f *fakeRex, h *Host) {
				pids, err := h.PaneProcesses(ctx, paneB1)
				if err != nil || !slices.Equal(pids, []int{101, 102, 100}) {
					t.Fatalf("PaneProcesses = (%v, %v)", pids, err)
				}
			}},
			{"PaneForeground", func(t *testing.T, f *fakeRex, h *Host) {
				fg, err := h.PaneForeground(ctx, paneB1)
				if err != nil || !slices.Equal(fg, []string{"2.1.329", "claude"}) {
					t.Fatalf("PaneForeground = (%v, %v)", fg, err)
				}
			}},
			{"Close_cached_session", func(t *testing.T, f *fakeRex, h *Host) {
				if err := h.Close(ctx, paneB1, "", ""); err != nil {
					t.Fatalf("Close = %v", err)
				}
				closedS2 := slices.ContainsFunc(f.calledMethod("block.close"), func(c fakeRexCall) bool {
					return slices.Contains(c.args, "session:s2")
				})
				if !closedS2 {
					t.Fatalf("Close never closed block:b1 in session:s2; calls = %+v", f.calledMethod("block.close"))
				}
			}},
			{"Close_stale_space_arg", func(t *testing.T, f *fakeRex, h *Host) {
				if err := h.Close(ctx, paneB1, "session:s1", "window:w1"); err != nil {
					t.Fatalf("Close with stale space = %v", err)
				}
				closedS2 := slices.ContainsFunc(f.calledMethod("block.close"), func(c fakeRexCall) bool {
					return slices.Contains(c.args, "session:s2")
				})
				if !closedS2 {
					t.Fatalf("Close with stale space never closed block:b1 in session:s2; calls = %+v", f.calledMethod("block.close"))
				}
			}},
			{"CloseSlot", func(t *testing.T, f *fakeRex, h *Host) {
				if err := h.CloseSlot(ctx, "window:w1"); err != nil {
					t.Fatalf("CloseSlot = %v", err)
				}
				closedS2 := slices.ContainsFunc(f.calledMethod("session.close_window"), func(c fakeRexCall) bool {
					return slices.Contains(c.args, "session:s2")
				})
				if !closedS2 {
					t.Fatalf("CloseSlot never closed window:w1 in session:s2; calls = %+v", f.calledMethod("session.close_window"))
				}
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f, client, owner := newSessionScopedRex()
				h := New(client)
				if _, err := h.Snapshot(ctx); err != nil {
					t.Fatal(err)
				}
				moveW1ToS2(f, owner)
				tc.run(t, f, h)
			})
		}
	})

	t.Run("Close and CloseSlot succeed for absent target and surface ErrNotRunning on refresh failure", func(t *testing.T) {
		f, client, owner := newSessionScopedRex()
		h := New(client)
		if _, err := h.Snapshot(ctx); err != nil {
			t.Fatal(err)
		}
		if err := h.Close(ctx, host.PaneRef{Kind: host.Rex, ID: "block:gone"}, "", ""); err != nil {
			t.Fatalf("Close absent block = %v, want nil", err)
		}
		if err := h.CloseSlot(ctx, "window:gone"); err != nil {
			t.Fatalf("CloseSlot absent window = %v, want nil", err)
		}

		// Stale cached session + Rex server down during refresh must return ErrNotRunning, not nil.
		moveW1ToS2(f, owner)
		f.mu.Lock()
		f.errs = map[string]error{"ls": errors.New("exit status 1: Error: no Rex server is running, and autostart is disabled")}
		f.mu.Unlock()
		if err := h.Close(ctx, paneB1, "", ""); !errors.Is(err, host.ErrNotRunning) {
			t.Fatalf("Close with failing refresh = %v, want host.ErrNotRunning", err)
		}
		if err := h.CloseSlot(ctx, "window:w1"); !errors.Is(err, host.ErrNotRunning) {
			t.Fatalf("CloseSlot with failing refresh = %v, want host.ErrNotRunning", err)
		}
	})
}
