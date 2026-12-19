package rexhost

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/extensions/engines-extra/rexcli"
	"github.com/nwverse/persona/server/internal/dialogwire"
	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestRexNativeProgramStatus(t *testing.T) {
	for _, tc := range []struct {
		name, program, argv0, record, agent, state, attention string
		reportState                                           dialogwire.OSC7501State
		reportKind                                            dialogwire.OSC7501Kind
		authoritative                                         bool
	}{
		{"idle", "2.1.329", "claude", `"app":"claude-code","state":"idle"`, "claude", proto.StatusIdle, "", dialogwire.OSC7501Idle, dialogwire.OSC7501KindUnknown, true},
		{"working", "node", "node", `"app":"pi","state":"working"`, "pi", proto.StatusWorking, "", dialogwire.OSC7501Working, dialogwire.OSC7501KindUnknown, false},
		{"blocked message", "opencode", "opencode", `"app":"opencode","state":"blocked","kind":"permission","msg":"Approve?\nAnother line"`, "opencode", proto.StatusBlocked, "Approve?", dialogwire.OSC7501Blocked, dialogwire.OSC7501Permission, false},
		{"blocked kind", "amp", "amp", `"app":"amp","state":"blocked","kind":"auth"`, "amp", proto.StatusBlocked, "auth", dialogwire.OSC7501Blocked, dialogwire.OSC7501Auth, false},
		{"done", "droid", "droid", `"app":"droid","state":"done"`, "droid", proto.StatusDone, "", dialogwire.OSC7501Done, dialogwire.OSC7501KindUnknown, false},
		{"error", "claude", "claude", `"app":"claude-code","state":"error","msg":"failed"`, "claude", proto.StatusUnknown, "", dialogwire.OSC7501Error, dialogwire.OSC7501KindUnknown, false},
		{"TRAE reports as Codex", "traex", "traex", `"app":"codex","state":"working"`, "traex", proto.StatusWorking, "", dialogwire.OSC7501Working, dialogwire.OSC7501KindUnknown, false},
		{"app omitted", "codex", "codex", `"state":"done"`, "codex", proto.StatusDone, "", dialogwire.OSC7501Done, dialogwire.OSC7501KindUnknown, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := sampleRex()
			f.procs["block:b1"] = fmt.Sprintf(`{"foreground":{"pid":42,"name":%q,"argv0":%q}}`, tc.program, tc.argv0)
			f.statuses = map[string]string{
				"block:b1": fmt.Sprintf(`{"records":[{%s,"owner":{"pid":42,"name":%q}}]}`, tc.record, tc.program),
			}
			h := New(f.client())
			layout, err := h.Snapshot(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			pane := host.PaneRef{Kind: host.Rex, ID: "block:b1"}
			one, err := h.Agent(t.Context(), pane)
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range []host.Agent{layout.Panes[0], *one} {
				if a.Agent != tc.agent || a.AgentStatus != tc.state || a.Attention != tc.attention || a.ForegroundPID != 42 {
					t.Errorf("agent = %+v, want %s/%s (%q)", a, tc.agent, tc.state, tc.attention)
				}
				if report := a.OSC7501; report == nil || report.State != tc.reportState ||
					report.Kind != tc.reportKind || report.Authoritative != tc.authoritative {
					t.Errorf("OSC report = %+v, want %q/%q, authoritative=%v", report, tc.reportState, tc.reportKind, tc.authoritative)
				}
			}
		})
	}
}

func TestRexNativeProgramStatusGuardsAndFallback(t *testing.T) {
	const (
		claude = `{"foreground":{"pid":42,"name":"claude","argv0":"claude","cwd":"/tmp/project"}}`
		live   = `{"records":[{"app":"claude-code","state":"blocked","owner":{"pid":42,"name":"claude"}}]}`
	)
	for _, tc := range []struct {
		name, process, reply, agent string
		wantLookup                  bool
	}{
		{"foreground shell", `{"foreground":{"pid":42,"name":"bash","argv0":"-bash"}}`, strings.ReplaceAll(live, `"name":"claude"`, `"name":"bash"`), "", false},
		{"shell executable path", `{"foreground":{"pid":42,"name":"wrapper","path":"/bin/bash"}}`, strings.ReplaceAll(live, `"name":"claude"`, `"name":"wrapper"`), "", false},
		{"PowerShell", `{"foreground":{"pid":42,"name":"powershell"}}`, strings.ReplaceAll(live, `"name":"claude"`, `"name":"powershell"`), "", false},
		{"nested herdr", `{"foreground":{"pid":42,"name":"wrapper","argv0":"/bin/herdr"}}`, strings.ReplaceAll(live, `"name":"claude"`, `"name":"wrapper"`), "", false},
		{"exited program", `{"last_exit":{"exit_code":0},"foreground":null}`, live, "", false},
		{"old PID", claude, strings.ReplaceAll(live, `"pid":42`, `"pid":41`), "claude", true},
		{"reused PID", claude, strings.ReplaceAll(live, `"name":"claude"`, `"name":"node"`), "claude", true},
		{"unattributed", claude, `{"records":[{"app":"codex","state":"blocked"}]}`, "claude", true},
		{"conflicting app", claude, strings.ReplaceAll(live, `"claude-code"`, `"codex"`), "claude", true},
		{"non-agent app", `{"foreground":{"pid":42,"name":"make","argv0":"make"}}`, `{"records":[{"app":"make","state":"blocked","owner":{"pid":42,"name":"make"}}]}`, "", true},
		{"no report", claude, `{"records":[]}`, "claude", true},
		{"unavailable method", claude, "", "claude", true},
		{"invalid response", claude, `{"records":{}}`, "claude", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := sampleRex()
			f.procs["block:b1"] = tc.process
			f.statuses = map[string]string{"block:b1": tc.reply}
			if tc.reply == "" {
				f.errs = map[string]error{"program_status": errors.New("unknown block method program_status")}
			}
			h := New(f.client())
			layout, err := h.Snapshot(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			a := layout.Panes[0]
			wantState := ""
			if tc.agent != "" {
				wantState = proto.StatusUnknown
			}
			if a.Agent != tc.agent || a.AgentStatus != wantState || a.Attention != "" || a.ForegroundPID != 0 || a.OSC7501 != nil {
				t.Errorf("agent = %+v, want fallback %q/%q", a, tc.agent, wantState)
			}
			calls := f.calledMethod("program_status")
			lookedUp := slices.ContainsFunc(calls, func(c fakeRexCall) bool { return slices.Contains(c.args, "block:b1") })
			if lookedUp != tc.wantLookup {
				t.Errorf("program_status called = %v, want %v", lookedUp, tc.wantLookup)
			}
		})
	}
}

func TestRexBlockedChildProgramStatus(t *testing.T) {
	f := sampleRex()
	f.statuses = map[string]string{"block:b1": `{"records":[
		{"state":"working","app":"claude-code","owner":{"pid":101,"name":"2.1.329"}},
		{"id":"old","state":"blocked","kind":"permission","effective_app":"claude-code","owner":{"pid":22,"name":"2.1.329"}},
		{"id":"other","state":"blocked","app":"codex","owner":{"pid":101,"name":"2.1.329"}},
		{"id":"task","state":"blocked","kind":"question","effective_app":"claude-code","owner":{"pid":101,"name":"2.1.329"}}
	]}`}
	a, err := New(f.client()).Agent(t.Context(), host.PaneRef{Kind: host.Rex, ID: "block:b1"})
	if err != nil || a.Agent != "claude" || a.AgentStatus != proto.StatusBlocked || a.Attention != "question" {
		t.Fatalf("agent = %+v, %v", a, err)
	}
	want := dialogwire.OSC7501Status{App: "claude-code", State: dialogwire.OSC7501Blocked, Kind: dialogwire.OSC7501Question, Authoritative: true}
	if a.OSC7501 == nil || *a.OSC7501 != want {
		t.Fatalf("OSC report = %+v, want %+v", a.OSC7501, want)
	}
}

func TestRexWatchProgramStatusUrgency(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a shell executable")
	}
	blockEvent := func(block, name, payload string) string {
		return fmt.Sprintf(`{"type":"session_event","payload":{"session_id":"session:1","event":{"type":"block_event","payload":{"block_id":%q,"creator_name":"com.superlogical.terminal","name":%q,"payload":%s}}}}`, block, name, payload)
	}
	report := func(block, id, state string) string {
		return blockEvent(block, "program_status_changed", fmt.Sprintf(`{"id":%q,"record":{"state":%q},"reason":"report"}`, id, state))
	}
	events := []string{
		report("block:1", "", "working"), // First report may replace a pre-subscription block.
		report("block:1", "", "done"),
		report("block:1", "", "blocked"),
		report("block:1", "", "blocked"),
		report("block:2", "", "working"),
		report("block:2", "", "done"),
		report("block:1", "task", "working"),
		blockEvent("block:1", "program_status_removed", `{"ids":["task"],"reason":"clear"}`),
		report("block:1", "", "working"),
		report("block:1", "", "blocked"),
		blockEvent("block:1", "process_changed", `{}`),
		blockEvent("block:1", "program_status_removed", `{"ids":[""],"reason":"foreground"}`),
		report("block:1", "", "working"),
		blockEvent("block:1", "program_status_removed", `{"ids":[""],"reason":"clear"}`),
	}
	bin := filepath.Join(t.TempDir(), "rex")
	script := "#!/bin/sh\ncat <<'EVENTS'\n" + strings.Join(events, "\n") + "\nEVENTS\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	h := New(rexcli.NewWith(func() string { return bin }, nil))
	var got []bool
	if err := h.Watch(t.Context(), nil, func(urgent bool) { got = append(got, urgent) }); err != nil {
		t.Fatal(err)
	}
	want := []bool{false, true, false, true, false, true, false, true, false, true, true, true, true, true, false}
	if !slices.Equal(got, want) {
		t.Fatalf("Watch urgency = %v, want %v", got, want)
	}
}

func TestRexPromptProgramStatusAgents(t *testing.T) {
	pane := host.PaneRef{Kind: host.Rex, ID: "block:b1"}

	for _, tc := range []struct {
		name, program, argv0, app string
	}{
		{"pi under node", "node", "node", "pi"},
		{"opencode", "opencode", "opencode", "opencode"},
		{"amp", "amp", "amp", "amp"},
		{"droid", "droid", "droid", "droid"},
		{"antigravity", "antigravity", "antigravity", "antigravity"},
	} {
		t.Run("accepts "+tc.name, func(t *testing.T) {
			f := sampleRex()
			f.procs["block:b1"] = fmt.Sprintf(`{"foreground":{"pid":42,"name":%q,"argv0":%q}}`, tc.program, tc.argv0)
			f.statuses = map[string]string{
				"block:b1": fmt.Sprintf(`{"records":[{"app":%q,"state":"idle","owner":{"pid":42,"name":%q}}]}`, tc.app, tc.program),
			}
			h := New(f.client())
			if err := h.Prompt(t.Context(), pane, "hello\x1bworld"); err != nil {
				t.Fatalf("Prompt(%s) = %v, want nil", tc.name, err)
			}
			events := f.calledMethod("block.event")
			if len(events) != 1 || strings.Contains(events[0].stdin, "\x1b") {
				t.Fatalf("paste calls = %+v", events)
			}
			if keys := f.calledMethod("send-key"); len(keys) != 1 {
				t.Fatalf("send-key calls = %+v, want 1", keys)
			}
		})
	}

	for _, tc := range []struct {
		name, process, statuses string
		wantLookup              bool
	}{
		{"shell with stale record", `{"foreground":{"pid":42,"name":"bash","argv0":"-bash"}}`, `{"records":[{"app":"pi","state":"idle","owner":{"pid":42,"name":"bash"}}]}`, false},
		{"exited foreground", `{"last_exit":{"exit_code":0},"foreground":null}`, `{"records":[{"app":"pi","state":"idle","owner":{"pid":42,"name":"node"}}]}`, false},
		{"stale PID", `{"foreground":{"pid":42,"name":"node","argv0":"node"}}`, `{"records":[{"app":"pi","state":"idle","owner":{"pid":41,"name":"node"}}]}`, true},
		{"reused PID", `{"foreground":{"pid":42,"name":"python3","argv0":"python3"}}`, `{"records":[{"app":"pi","state":"idle","owner":{"pid":42,"name":"node"}}]}`, true},
		{"unattributed record", `{"foreground":{"pid":42,"name":"node","argv0":"node"}}`, `{"records":[{"app":"pi","state":"idle"}]}`, true},
		{"non-agent app", `{"foreground":{"pid":42,"name":"make","argv0":"make"}}`, `{"records":[{"app":"make","state":"working","owner":{"pid":42,"name":"make"}}]}`, true},
	} {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			f := sampleRex()
			f.procs["block:b1"] = tc.process
			f.statuses = map[string]string{"block:b1": tc.statuses}
			h := New(f.client())
			if _, err := h.Snapshot(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.mu.Lock()
			f.calls = nil
			f.mu.Unlock()
			if err := h.Prompt(t.Context(), pane, "hi"); !errors.Is(err, host.ErrNotDelivered) {
				t.Fatalf("Prompt(%s) = %v, want ErrNotDelivered", tc.name, err)
			}
			if len(f.calledMethod("block.event")) != 0 || len(f.calledMethod("send-key")) != 0 {
				t.Fatalf("Prompt(%s) sent input despite rejection", tc.name)
			}
			lookedUp := slices.ContainsFunc(f.calledMethod("program_status"), func(c fakeRexCall) bool {
				return slices.Contains(c.args, "block:b1")
			})
			if lookedUp != tc.wantLookup {
				t.Errorf("program_status called = %v, want %v", lookedUp, tc.wantLookup)
			}
		})
	}

	t.Run("does not submit if OSC-7501 agent exits before enter", func(t *testing.T) {
		f := sampleRex()
		f.procs["block:b1"] = `{"foreground":{"pid":42,"name":"opencode","argv0":"opencode"}}`
		f.statuses = map[string]string{
			"block:b1": `{"records":[{"app":"opencode","state":"idle","owner":{"pid":42,"name":"opencode"}}]}`,
		}
		h := New(rexcli.NewWith(func() string { return "rex" }, func(ctx context.Context, bin string, stdin []byte, args ...string) ([]byte, error) {
			out, err := f.run(ctx, bin, stdin, args...)
			if slices.Contains(args, "block.event") {
				f.mu.Lock()
				f.procs["block:b1"] = `{"foreground":{"pid":42,"name":"zsh","argv0":"-zsh"}}`
				f.mu.Unlock()
			}
			return out, err
		}))
		err := h.Prompt(t.Context(), pane, "hi")
		if err == nil {
			t.Fatal("Prompt succeeded after agent exited mid-paste")
		}
		if errors.Is(err, host.ErrNotDelivered) {
			t.Fatalf("mid-paste exit should not claim ErrNotDelivered: %v", err)
		}
		if len(f.calledMethod("block.event")) != 1 {
			t.Fatalf("paste calls = %d, want 1", len(f.calledMethod("block.event")))
		}
		if len(f.calledMethod("send-key")) != 0 {
			t.Fatalf("send-key was called after agent exited to shell")
		}
	})
}
