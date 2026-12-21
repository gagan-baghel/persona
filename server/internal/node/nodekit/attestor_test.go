package nodekit

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestAttestorsUseNearestOwner(t *testing.T) {
	mode, mark, row := proto.ModeBypass, "live", ""
	valid, inbox := true, false
	owners := Owners{}
	owners.Bind(10, Claude("parent", nil, func() string { return mode }, func() string { return mark }, nil))
	owners.Bind(20, Antigravity("child", "worker", 0, func() (string, string, bool, bool) { return mode, row, inbox, valid }))
	args := json.RawMessage(`{"title":"work"}`)
	check := func(line []int, session, want string) {
		t.Helper()
		got := owners.Proof(line, session, "task_spawn", args)
		if got.Class != want || got.Matches(session, "task_spawn", args) != (want != "") || got.Matches(session, "task_plan", args) {
			t.Fatalf("%v/%s: %+v, want %q", line, session, got, want)
		}
	}
	parent, child := []int{11, 10}, []int{21, 20, 10}
	for _, tc := range []struct{ mode, want string }{{proto.ModeBypass, "bypass"}, {"default", "prompting"}, {"auto", "prompting"}, {"plan", ""}, {"unknown", ""}} {
		mode = tc.mode
		check(parent, "parent", tc.want)
		check(child, "child", tc.want)
		check(child, "parent", "")
	}
	mode = proto.ModeBypass
	row = "default"
	check(child, "child", "")
	row, inbox = "", true
	check(child, "child", "")
	inbox, valid = false, false
	check(child, "child", "")
	check(child, "parent", "")
	mark = ""
	check(parent, "parent", "")
	mark = "live"
	owners.Bind(10, nil)
	check(parent, "parent", "")
}

func TestCodexAttestor(t *testing.T) {
	for _, tc := range []struct{ mode, approval, sandbox, want string }{
		{proto.ModeBypass, "never", "dangerFullAccess", "bypass"},
		{"default", "untrusted", "workspaceWrite", "prompting"},
		{"auto", "on-request", "workspaceWrite", "prompting"},
		{"plan", "never", "readOnly", ""},
		{"unknown", "untrusted", "workspaceWrite", ""},
		{"full", "never", "workspaceWrite", ""},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			reply, _ := json.Marshal(tc.approval)
			confirm := func(raw json.RawMessage) CodexPolicy {
				return ConfirmThread("chat", "thread", tc.mode, tc.approval, tc.sandbox, raw, tc.sandbox)
			}
			policy := confirm(reply)
			params := map[string]any{"approvalPolicy": tc.approval, "sandboxPolicy": map[string]any{"type": tc.sandbox}}
			thread, turn, mode, mark, ok := "thread", "turn", tc.mode, "start", true
			owners := Owners{42: Codex("start", func(int) string { return mark }, func() (CodexPolicy, string, string, string, bool) { return policy, thread, turn, mode, ok })}
			check := func(pid int, session, want string) {
				t.Helper()
				got := owners.Proof([]int{7, pid}, session, "a2a_send", json.RawMessage(`{}`))
				if got.Class != want || got.Valid() != (want != "") {
					t.Fatalf("pid %d session %s: %+v, want %q", pid, session, got, want)
				}
			}
			check(42, "chat", "")
			for _, status := range []string{"", "failed", "completed", "unrecognized"} {
				policy.StartTurn(thread, turn, status, mode, params)
				check(42, "chat", "")
			}
			policy.StartTurn(thread, turn, "inProgress", mode, params)
			check(42, "chat", tc.want)
			check(43, "chat", "")
			check(42, "other", "")
			for _, field := range []*string{&thread, &turn, &mode, &mark} {
				old := *field
				for _, bad := range []string{"", "changed"} {
					*field = bad
					check(42, "chat", "")
				}
				*field = old
			}
			ok = false
			check(42, "chat", "")
			ok = true
			params["approvalPolicy"] = "other"
			policy.StartTurn(thread, turn, "inProgress", mode, params)
			check(42, "chat", "")
			params["approvalPolicy"] = tc.approval
			for _, raw := range []json.RawMessage{nil, json.RawMessage(`"other"`), json.RawMessage(`{}`)} {
				policy = confirm(raw)
				policy.StartTurn(thread, turn, "inProgress", mode, params)
				check(42, "chat", "")
			}
		})
	}
}
