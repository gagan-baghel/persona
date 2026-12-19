//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestFormerMainListAfterClear(t *testing.T) {
	ft := newFleetTest(t)
	ft.f.hello.Assistant.MachineID = "mac"
	ft.f.hello.Assistant.Machines = []string{"mac"}
	s := ft.s
	ctx := t.Context()
	const current = "conv-current"
	const prev = "conv-a-0001"
	const older = "conv-b-0002"
	row := func(id string) proto.Session {
		return proto.Session{MachineID: "mac", SessionID: id, Cwd: "/home/u/.persona/assistant", Assistant: true, Title: "renamed", LastText: "private preview"}
	}
	ft.listed("mac", row(prev), row(older))
	setSettings(t, s, func(v *Settings) {
		v.MachineID, v.Main = "mac", prev
		v.Former = []FormerMain{
			{MachineID: "mac", SessionID: "removed"},
			{MachineID: "elsewhere", SessionID: "wrong-machine"},
			{MachineID: "mac", SessionID: older, Until: time.Unix(100, 0)},
		}
	})
	if _, err := s.clearMain(ctx, prev); err != nil {
		t.Fatal(err)
	}
	if h := s.loadHandoff(ctx); h.From != "" || h.Summary != "" || len(h.Recent) != 0 {
		t.Fatal("clear should not inject history")
	}
	setSettings(t, s, func(v *Settings) { v.Main = current })
	last, resumed, removed := row(prev), row(older), row("removed")
	last.Archived = true
	resumed.UpdatedAt = time.Now()
	removed.SetDeleted(true)
	ft.listed("mac", row(current), row("unrelated"), last, resumed, removed, row("wrong-machine"))
	list := func(self, args string) proto.ToolResult {
		return s.Tool(ctx, ToolCall{MachineID: "mac", SessionID: self, Name: "conversations_list", Arguments: json.RawMessage(args)})
	}
	const args = `{"former_main":true}`
	result := list(current, args)
	if result.IsError {
		t.Fatalf("former_main: %+v", result)
	}
	lines := strings.Split(result.Content[0].Text, "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "- "+prev+" · main until ") || !strings.HasPrefix(lines[1], "- "+older+" · main until ") {
		t.Fatalf("unexpected former chats: %q", lines)
	}
	for _, line := range lines {
		if _, err := time.Parse(time.RFC3339, strings.SplitN(line, " until ", 2)[1]); err != nil {
			t.Fatalf("expected only id and time: %q", line)
		}
	}
	if got := list(current, `{"former_main":true,"limit":1}`); got.IsError || got.Content[0].Text != lines[0] {
		t.Fatalf("latest former main: %+v", got)
	}
	if got := list(older, args); !got.IsError {
		t.Fatalf("side chat accessed former main index: %+v", got)
	}
}
