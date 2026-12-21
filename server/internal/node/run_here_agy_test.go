//go:build !node_shard || node_agy

package node

import (
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/agentexec/runtimereg"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Run Agent Here with an Antigravity CLI (agy) launcher (#37993): agy starts in the shell pane the user picked, with
// no first message, keeping the pane open if the start fails.

const agyHereHistory = "$ ls\nnotes.txt  src\n$ git status\nOn branch main\n$ "

func agyHereNode(t *testing.T) (*Node, *fakeHerdr, string) {
	t.Helper()
	withAgyLauncher(t)
	n, f, cwd := actionNode(t)
	name, argv0 := "zsh", "-zsh"
	if runtime.GOOS == "windows" {
		name, argv0 = "pwsh.exe", "pwsh.exe"
	}
	f.reply("pane.process_info", map[string]any{"process_info": map[string]any{"foreground_processes": []any{
		map[string]any{"pid": 1, "name": name, "argv0": argv0}}}})
	f.setScreen("w1:p2", agyHereHistory)
	return n, f, cwd
}

func agyHereLayout(cwd string) map[string]any {
	shell := func(pane, tab string) map[string]any {
		return map[string]any{"pane_id": pane, "tab_id": tab, "workspace_id": "w1", "cwd": cwd, "terminal_title": "zsh", "terminal_title_stripped": "zsh"}
	}
	agent := claudeAgent(actionSession, proto.StatusIdle, "w1:p1", "w1:t1", "w1", cwd, "fix it")
	agy := agentOf(agyAgent, "", proto.StatusIdle, "w1:p2", "w1:t2", "w1", cwd, "Antigravity CLI")
	return snapshot(
		[]any{map[string]any{"workspace_id": "w1", "label": "proj", "number": 1, "cwd": cwd, "branch": "main"}},
		[]any{map[string]any{"tab_id": "w1:t1", "workspace_id": "w1", "label": "agent-1", "number": 1},
			map[string]any{"tab_id": "w1:t2", "workspace_id": "w1", "label": "shell", "number": 2},
			map[string]any{"tab_id": "w1:t3", "workspace_id": "w1", "label": "split", "number": 3}},
		[]any{agent, agy},
		[]any{agent, agy, shell("w1:p3", "w1:t3"), shell("w1:p4", "w1:t3")},
	)
}

func TestRunAgyInAShellPane(t *testing.T) {
	n, f, cwd := agyHereNode(t)
	var typed string
	f.after(func(c herdrCall) {
		if c.Method != "pane.send_input" || str(c.Params["pane_id"]) != "w1:p2" {
			return
		}
		text := str(c.Params["text"])
		if !strings.Contains(text, "HERDR_AGENT=agy") {
			return
		}
		typed = text
		f.setScreens("w1:p2", agyIdleScreen, agyIdleScreen)
		f.reply("session.snapshot", agyHereLayout(cwd))
	})

	res, err := request(t, n, "panes.agent", map[string]any{"pane": "w1:p2", "launcher": agyAgent})
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res["session_id"].(string)
	if id == "" || !strings.HasPrefix(id, "agy-") {
		t.Fatalf("panes.agent answered %+v, want an agy session_id", res)
	}
	if typed == "" {
		t.Fatal("expected agy start command to be typed into w1:p2")
	}
	if got := f.trace("tab.create", "workspace.create", "pane.close", "tab.close"); len(got) != 0 {
		t.Errorf("a tab was opened or closed: %v", got)
	}
	if st, ok := n.state.get(id); !ok || st.Pane != "w1:p2" || st.Launcher != agyAgent || st.Cwd != cwd {
		t.Errorf("recorded state = %+v (ok=%v)", st, ok)
	}
	var rows []proto.Session
	for _, x := range listSessions(t, n) {
		if x.PaneID == "w1:p2" {
			rows = append(rows, x)
		}
	}
	if len(rows) != 1 || rows[0].SessionID != id || rows[0].Agent != agyAgent || rows[0].Cwd != cwd {
		t.Fatalf("rows for the pane = %+v", rows)
	}
}

func TestRunAgyInAShellPaneKeepsItWhenTheStartFails(t *testing.T) {
	for _, tc := range []struct{ name, screen, wantCode, wantSub string }{
		{"startup error", agyHereHistory + "CLI error: bad config\n$ ", "", "CLI error: bad config"},
		{"registration timeout", agyHereHistory + "agy\n", proto.CodeAgyStartTimeout, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, f, _ := agyHereNode(t)
			oldWait := workAgentRegisterWait
			workAgentRegisterWait = 150 * time.Millisecond
			t.Cleanup(func() { workAgentRegisterWait = oldWait })
			f.after(func(c herdrCall) {
				if c.Method == "pane.send_input" && str(c.Params["pane_id"]) == "w1:p2" {
					f.setScreen("w1:p2", tc.screen)
				}
			})

			_, err := request(t, n, "panes.agent", map[string]any{"pane": "w1:p2", "launcher": agyAgent})
			if err == nil {
				t.Fatal("expected failed start error")
			}
			var coded *rpc.Error
			if tc.wantCode != "" && !(errors.As(err, &coded) && coded.Code == tc.wantCode) {
				t.Fatalf("error = %v, want code %q", err, tc.wantCode)
			}
			if tc.wantSub != "" && !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error = %v, want substring %q", err, tc.wantSub)
			}
			if got := f.trace("pane.close", "tab.close", "tab.create", "workspace.create"); len(got) != 0 {
				t.Errorf("the user's pane was closed or a tab opened: %v", got)
			}
			if keys := f.trace("pane.send_keys"); len(keys) != 0 {
				t.Errorf("keys pressed in the user's shell: %v", keys)
			}
		})
	}
}

func TestRunAgyProfileInAShellPaneRefused(t *testing.T) {
	n, f, _ := agyHereNode(t)
	_, err := request(t, n, "panes.agent", map[string]any{"pane": "w1:p2", "launcher": "agy@work"})
	if err == nil || !strings.Contains(err.Error(), "agy-profile") {
		t.Fatalf("panes.agent(agy@work) error = %v, want agy-profile refusal", err)
	}
	if got := f.trace("pane.send_input", "pane.close", "tab.close", "tab.create"); len(got) != 0 {
		t.Errorf("refused agy profile touched herdr: %v", got)
	}
}

func TestAgyLaunchersRunHere(t *testing.T) {
	parts := []string{"", "myagy\x1fagy\x1f--model\x1fgemini-4-neon-high\x1f\x1e", "", "", "", "", "", "/usr/local/bin/agy", "", ""}
	list, _, _, _ := mergeLaunchers(launcherBegin + strings.Join(parts, "\x1d") + launcherEnd)
	rows := byName(list)
	for _, name := range []string{agyAgent, "myagy", agyRemoteCLILauncher} {
		l, ok := rows[name]
		if !ok {
			t.Fatalf("missing launcher %q in %+v", name, list)
		}
		if !l.RunHere {
			t.Errorf("%s: RunHere = false, want true (%+v)", name, l)
		}
	}

	// Merging the connected Antigravity companion over the shell fallback preserves RunHere,
	// while a runtime-only launcher with no shell CLI keeps RunHere=false.
	merged := runtimereg.MergeShellLaunchers([]proto.Launcher{
		{Name: agyAgent, Agent: agyAgent, Source: agyAgent, Assistant: true},
		{Name: "agy-remote-only", Agent: agyAgent, Source: "other-runtime"},
	}, list)
	mergedRows := byName(merged)
	if got := mergedRows[agyAgent]; got.Source != agyAgent || !got.RunHere {
		t.Fatalf("merged agy = %+v, want Source=%q and RunHere=true", got, agyAgent)
	}
	if got := mergedRows["agy-remote-only"]; got.RunHere {
		t.Fatalf("runtime-only agy = %+v, want RunHere=false", got)
	}

	// Managed isolated agy@<id> profiles run through the companion and must stay RunHere=false.
	home := t.TempDir()
	if err := AddAgyProfile(home, "work", "Work", 0); err != nil {
		t.Fatal(err)
	}
	n := &Node{home: home}
	withProfiles := byName(n.withAgyProfileLaunchers(merged))
	if got, ok := withProfiles["agy@work"]; !ok || got.RunHere {
		t.Fatalf("agy@work = %+v (ok=%v), want RunHere=false", got, ok)
	}
}
