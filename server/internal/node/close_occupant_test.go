package node

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// The stopped Agent's terminal holds something else now (#22965). The refusal says what, with a token that closes
// exactly that once the user confirms; nothing is closed without it.

func occupiedRefusalOf(t *testing.T, err error) map[string]any {
	t.Helper()
	if err == nil {
		t.Fatal("an occupied terminal was closed without confirmation")
	}
	code, data := refusalOf(t, err)
	if code != "agent_busy" || data["reason"] != "terminal_changed" {
		t.Fatalf("wrong refusal: %v %v", code, data)
	}
	return data
}

func herdrForeground(procs ...map[string]any) map[string]any {
	list := make([]any, len(procs))
	for i, p := range procs {
		list[i] = p
	}
	return map[string]any{"process_info": map[string]any{"shell_pid": 1, "foreground_processes": list}}
}

func TestCloseAfterExitSaysWhatTheTerminalHolds(t *testing.T) {
	zsh := map[string]any{"pid": 1, "name": "zsh", "argv0": "-zsh"}
	for _, tc := range []struct {
		name  string
		setup func(n *Node, f *fakeHerdr, cwd string)
		want  map[string]any // data fields; close_token is checked separately
	}{
		{"another conversation", func(n *Node, f *fakeHerdr, cwd string) {
			f.reply("session.snapshot", snapshot(nil, nil,
				[]any{claudeAgent(sidB, proto.StatusIdle, "w1:p1", "w1:t1", "w1", cwd, "Crash analysis")},
				[]any{shellPane("w1:p1", "w1:t1", "w1", cwd, sidA)}))
		}, map[string]any{"occupant": "agent", "program": "Claude Code", "title": "Crash analysis", "occupant_session_id": sidB,
			"working": false, "folder": "proj"}},
		{"another conversation working", func(n *Node, f *fakeHerdr, cwd string) {
			f.reply("session.snapshot", snapshot(nil, nil,
				[]any{claudeAgent(sidB, proto.StatusWorking, "w1:p1", "w1:t1", "w1", cwd, "")},
				[]any{shellPane("w1:p1", "w1:t1", "w1", cwd, sidA)}))
		}, map[string]any{"occupant": "agent", "title": "proj", "working": true}},
		{"a program in its own shell", func(n *Node, f *fakeHerdr, cwd string) {
			f.reply("pane.process_info", herdrForeground(zsh, map[string]any{"pid": 2, "name": "vim", "argv0": "vim"}))
		}, map[string]any{"occupant": "command", "program": "vim", "folder": "proj"}},
		{"an unmarked idle shell", func(n *Node, f *fakeHerdr, cwd string) {
			p := shellPane("w1:p1", "w1:t1", "w1", cwd, "")
			f.reply("session.snapshot", snapshot(nil, nil, nil, []any{p}))
			f.reply("pane.process_info", herdrForeground(zsh))
		}, map[string]any{"occupant": "shell", "folder": "proj"}},
		{"an idle shell in another folder", func(n *Node, f *fakeHerdr, cwd string) {
			other := mkdir(t, filepath.Join(filepath.Dir(cwd), "elsewhere"))
			f.reply("session.snapshot", snapshot(nil, nil, nil, []any{shellPane("w1:p1", "w1:t1", "w1", other, sidA)}))
			f.reply("pane.process_info", herdrForeground(zsh))
		}, map[string]any{"occupant": "shell", "folder": "elsewhere"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, f, cwd := closeAfterExitFixture(t)
			tc.setup(n, f, cwd)
			_, err := request(t, n, "session.close", map[string]any{"session_id": sidA})
			data := occupiedRefusalOf(t, err)
			for k, v := range tc.want {
				if data[k] != v {
					t.Errorf("%s = %v, want %v (data %v)", k, data[k], v, data)
				}
			}
			if token, _ := data["close_token"].(string); len(token) != 32 {
				t.Errorf("no close_token: %v", data)
			}
			closesNothing(t, f)
			if got := f.trace("pane.send_keys"); len(got) != 0 {
				t.Errorf("pressed keys in an occupied terminal: %v", got)
			}
		})
	}
}

// What the node cannot tell exactly stays the plain refusal, with nothing to confirm.
func TestCloseAfterExitOffersNoTokenForUncertainTerminals(t *testing.T) {
	for _, scenario := range []string{"assistant conversation", "node binding only", "marked for another session",
		"unnamed command", "same session by engine report only"} {
		t.Run(scenario, func(t *testing.T) {
			n, f, cwd := closeAfterExitFixture(t)
			switch scenario {
			case "assistant conversation":
				n.state.put(sidB, sessionState{Launcher: "claude", Cwd: cwd, RuntimeAssistant: true})
				f.reply("session.snapshot", snapshot(nil, nil,
					[]any{claudeAgent(sidB, proto.StatusIdle, "w1:p1", "w1:t1", "w1", cwd, "")},
					[]any{shellPane("w1:p1", "w1:t1", "w1", cwd, sidA)}))
			case "node binding only":
				n.bindPane("w1:p1", sidB)
			case "marked for another session":
				f.reply("session.snapshot", snapshot(nil, nil, nil, []any{shellPane("w1:p1", "w1:t1", "w1", cwd, sidB)}))
			case "unnamed command":
				f.reply("pane.process_info", herdrForeground(map[string]any{"pid": 1, "name": "zsh", "argv": []any{"zsh", "-c", "make"}}))
			case "same session by engine report only":
				f.reply("session.snapshot", snapshot(nil, nil,
					[]any{claudeAgent(sidA, proto.StatusIdle, "w1:p1", "w1:t1", "w1", cwd, "")},
					[]any{shellPane("w1:p1", "w1:t1", "w1", cwd, sidA)}))
			}
			_, err := request(t, n, "session.close", map[string]any{"session_id": sidA})
			data := occupiedRefusalOf(t, err)
			if _, ok := data["close_token"]; ok {
				t.Errorf("offered to close an uncertain terminal: %v", data)
			}
			closesNothing(t, f)
		})
	}
}

func TestCloseAfterExitClosesAConfirmedOccupant(t *testing.T) {
	zsh := map[string]any{"pid": 1, "name": "zsh", "argv0": "-zsh"}
	for _, tc := range []struct {
		name  string
		setup func(f *fakeHerdr, cwd string)
		keys  int // Ctrl+C presses before the close
	}{
		{"another conversation", func(f *fakeHerdr, cwd string) {
			f.reply("session.snapshot", snapshot(nil, nil,
				[]any{claudeAgent(sidB, proto.StatusIdle, "w1:p1", "w1:t1", "w1", cwd, "Crash analysis")},
				[]any{shellPane("w1:p1", "w1:t1", "w1", cwd, sidA)}))
		}, 2},
		{"a program", func(f *fakeHerdr, cwd string) {
			f.reply("pane.process_info", herdrForeground(zsh, map[string]any{"pid": 2, "name": "vim", "argv0": "vim"}))
		}, 0},
		{"an unmarked idle shell", func(f *fakeHerdr, cwd string) {
			f.reply("session.snapshot", snapshot(nil, nil, nil, []any{shellPane("w1:p1", "w1:t1", "w1", cwd, "")}))
		}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, f, cwd := closeAfterExitFixture(t)
			tc.setup(f, cwd)
			_, err := request(t, n, "session.close", map[string]any{"session_id": sidA})
			token, _ := occupiedRefusalOf(t, err)["close_token"].(string)
			f.reset()
			if _, err := request(t, n, "session.close", map[string]any{"session_id": sidA, "terminal_token": token}); err != nil {
				t.Fatalf("confirmed close refused: %v", err)
			}
			want := []string{}
			for range tc.keys {
				want = append(want, `pane.send_keys {"keys":["ctrl+c"],"pane_id":"w1:p1"}`)
			}
			want = append(want, `pane.close {"pane_id":"w1:p1"}`)
			assertTrace(t, f.trace("pane.send_keys", "pane.close", "tab.close"), want)
			if st, _ := n.state.get(sidA); st.StopCause != proto.StopUser {
				t.Errorf("stop cause = %q", st.StopCause)
			}
		})
	}
}

// A token closes only what it described: a wrong one, or a terminal that changed since, is refused again with what
// it holds now.
func TestCloseAfterExitRefusesAStaleConfirmation(t *testing.T) {
	for _, scenario := range []string{"wrong token", "started working", "another conversation came", "changed while confirming"} {
		t.Run(scenario, func(t *testing.T) {
			n, f, cwd := closeAfterExitFixture(t)
			idle := snapshot(nil, nil,
				[]any{claudeAgent(sidB, proto.StatusIdle, "w1:p1", "w1:t1", "w1", cwd, "Crash analysis")},
				[]any{shellPane("w1:p1", "w1:t1", "w1", cwd, sidA)})
			f.reply("session.snapshot", idle)
			_, err := request(t, n, "session.close", map[string]any{"session_id": sidA})
			token, _ := occupiedRefusalOf(t, err)["close_token"].(string)
			var changed map[string]any
			switch scenario {
			case "wrong token":
				token = "0123456789abcdef0123456789abcdef"
			case "started working":
				changed = snapshot(nil, nil,
					[]any{claudeAgent(sidB, proto.StatusWorking, "w1:p1", "w1:t1", "w1", cwd, "Crash analysis")},
					[]any{shellPane("w1:p1", "w1:t1", "w1", cwd, sidA)})
			case "another conversation came", "changed while confirming":
				changed = snapshot(nil, nil,
					[]any{claudeAgent(sidC, proto.StatusIdle, "w1:p1", "w1:t1", "w1", cwd, "Other work")},
					[]any{shellPane("w1:p1", "w1:t1", "w1", cwd, sidA)})
			}
			if scenario == "changed while confirming" {
				reads := 0
				f.after(func(c herdrCall) {
					if c.Method == "session.snapshot" {
						if reads++; reads == 1 {
							f.reply("session.snapshot", changed)
						}
					}
				})
			} else if changed != nil {
				f.reply("session.snapshot", changed)
			}
			f.reset()
			_, err = request(t, n, "session.close", map[string]any{"session_id": sidA, "terminal_token": token})
			data := occupiedRefusalOf(t, err)
			if fresh, _ := data["close_token"].(string); fresh == "" || fresh == token {
				t.Errorf("refusal does not describe the terminal anew: %v", data)
			}
			switch scenario {
			case "started working":
				if data["working"] != true {
					t.Errorf("working not said: %v", data)
				}
			case "another conversation came", "changed while confirming":
				if data["occupant_session_id"] != sidC {
					t.Errorf("new conversation not named: %v", data)
				}
			}
			closesNothing(t, f)
			if got := f.trace("pane.send_keys"); len(got) != 0 {
				t.Errorf("pressed keys: %v", got)
			}
		})
	}
}

// The conversation still running in the recorded pane is this Agent's own, by its process's session file: Stop and
// Close closes it as a running Agent's does, with no confirmation (#22965).
func TestCloseAfterExitClosesTheSameConversationStillThere(t *testing.T) {
	n, f, cwd := closeAfterExitFixture(t)
	sessions := mkdir(t, filepath.Join(n.home, ".claude", "sessions"))
	b, _ := json.Marshal(map[string]any{"pid": os.Getpid(), "sessionId": sidA, "kind": "interactive"})
	writeFile(t, filepath.Join(sessions, strconv.Itoa(os.Getpid())+".json"), string(b))
	f.reply("session.snapshot", snapshot(nil, nil,
		[]any{claudeAgent("", proto.StatusIdle, "w1:p1", "w1:t1", "w1", cwd, "")},
		[]any{shellPane("w1:p1", "w1:t1", "w1", cwd, sidA)}))
	f.reply("pane.process_info", herdrForeground(map[string]any{"pid": os.Getpid(), "name": "2.1.300", "argv0": "claude"}))
	if _, err := request(t, n, "session.close", map[string]any{"session_id": sidA}); err != nil {
		t.Fatalf("the same conversation was refused: %v", err)
	}
	assertTrace(t, f.trace("pane.send_keys", "pane.close", "tab.close"), []string{
		`pane.send_keys {"keys":["ctrl+c"],"pane_id":"w1:p1"}`,
		`pane.send_keys {"keys":["ctrl+c"],"pane_id":"w1:p1"}`,
		`pane.close {"pane_id":"w1:p1"}`,
	})
}
