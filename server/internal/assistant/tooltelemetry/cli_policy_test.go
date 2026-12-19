package tooltelemetry

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestCLIInventoryProjectsMainWritePolicy(t *testing.T) {
	policy := proto.AssistantWriteBoundary{
		Mode: proto.AssistantWriteConfirm, OSSandbox: true, WritableRoots: []string{"/example/private-root"},
	}
	reportedEngine := assistantwire.CLICodex
	inventory := Inventory{
		profile: func(context.Context) assistantwire.Profile {
			return assistantwire.Profile{MachineID: "local", MainMachineID: "local", Main: "main"}
		},
		device: func(context.Context, string) (assistantwire.Device, bool) {
			return assistantwire.Device{Online: true}, true
		},
		cwd:     func(assistantwire.Device) string { return "/example" },
		isGuest: func(context.Context, string, string) bool { return false },
		session: func(_ context.Context, _, _ string) (proto.Session, bool) {
			return proto.Session{Assistant: true}, true
		},
		pins: func(context.Context, bool) assistantwire.PinnedSkillSelection {
			return assistantwire.PinnedSkillSelection{}
		},
		call: func(_ context.Context, _, _ string, _, reply any) error {
			out := reply.(*assistantwire.CLICapabilities)
			*out = assistantwire.CLICapabilities{Engine: reportedEngine, Status: assistantwire.CLICapabilitiesReady}
			return nil
		},
		writeBoundary: func() proto.AssistantWriteBoundary { return policy },
	}
	out := inventory.localCLICapabilities(t.Context(), "local", "", "codex")
	if out.WriteBoundary == nil || out.WriteBoundary.Mode != proto.AssistantWriteConfirm || !out.WriteBoundary.OSSandbox {
		t.Fatalf("main inventory did not show the configured policy: %+v", out)
	}
	body, err := json.Marshal(out)
	if err != nil || strings.Contains(string(body), "private-root") {
		t.Fatalf("CLI inventory must redact writable roots: %s, %v", body, err)
	}
	out = inventory.localCLICapabilities(t.Context(), "local", "ordinary", "codex")
	if out.WriteBoundary != nil {
		t.Fatal("ordinary conversation inventory showed main-chat write policy")
	}
	policy.Mode = proto.AssistantWriteOff
	out = inventory.localCLICapabilities(t.Context(), "local", "main", "codex")
	if out.WriteBoundary == nil || out.WriteBoundary.Mode != proto.AssistantWriteOff || out.WriteBoundary.OSSandbox {
		t.Fatalf("off policy reported active options: %+v", out)
	}
	reportedEngine = ""
	out = inventory.localCLICapabilities(t.Context(), "local", "", "unrecognized")
	if out.WriteBoundary != nil {
		t.Fatal("unrecognized CLI inventory claimed support for the policy")
	}
}
