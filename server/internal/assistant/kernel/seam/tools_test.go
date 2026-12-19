package seam_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/kernel/seam"
)

func say(_ context.Context, args json.RawMessage) (string, error) { return "got " + string(args), nil }

func TestToolNames(t *testing.T) {
	for _, name := range []string{"owner_messages", "kb_search", "page", "a2a_send"} {
		seam.NewTool(name, say)
	}
	raises(t, "seam.NewTool: a tool name is not empty", func() { seam.NewTool("", say) })
	for _, name := range []string{"Owner_messages", "owner-messages", "owner__messages", "_owner", "owner_", "2fa",
		"owner messages", "owner.messages", "ownér"} {
		raises(t, "is no tool name", func() { seam.NewTool(name, say) })
	}
	raises(t, `seam.NewTool: "owner_messages" has no function`, func() { seam.NewTool("owner_messages", nil) })
}

func TestAToolIsRegisteredOnceAndRunsUntilThen(t *testing.T) {
	reg := newPorts().registry()
	reg.Register(named("owner-words", func(k seam.Kernel) {
		k.Tool(seam.NewTool("owner_messages", say))
		raises(t, `seam.Kernel.Tool: "owner_messages" is registered twice, by "owner-words" and "owner-words"`, func() {
			k.Tool(seam.NewTool("owner_messages", say))
		})
		raises(t, "seam.Kernel.Tool: a Tool comes from NewTool", func() { k.Tool(seam.Tool{}) })
	}))
	reg.Register(named("other", func(k seam.Kernel) {
		raises(t, `seam.Kernel.Tool: "owner_messages" is registered twice, by "owner-words" and "other"`, func() {
			k.Tool(seam.NewTool("owner_messages", say))
		})
		k.Tool(seam.NewTool("fails", func(context.Context, json.RawMessage) (string, error) {
			return "", errors.New("no")
		}))
	}))
	reg.Seal()
	out, ok, err := reg.RunTool(context.Background(), "owner_messages", json.RawMessage(`{"since":"2026-11-20"}`))
	if !ok || err != nil || out != `got {"since":"2026-11-20"}` {
		t.Fatalf("RunTool = %q, %v, %v", out, ok, err)
	}
	if _, ok, err := reg.RunTool(context.Background(), "fails", nil); !ok || err == nil {
		t.Fatalf("a failing tool: %v, %v", ok, err)
	}
	if out, ok, err := reg.RunTool(context.Background(), "agents_list", nil); ok || err != nil || out != "" {
		t.Fatalf("an unregistered tool is the caller's: %q, %v, %v", out, ok, err)
	}
	var k seam.Kernel
	raises(t, "seam.Kernel.Tool: a Kernel comes from Registry.Register", func() { k.Tool(seam.NewTool("x", say)) })
	var zero *seam.Registry
	raises(t, "seam.Registry.RunTool: a Registry comes from NewRegistry", func() {
		_, _, _ = zero.RunTool(context.Background(), "x", nil)
	})
}
