package commandgate

import (
	"github.com/nwverse/persona/server/internal/proto"
	"testing"
)

func TestAssistantLarkForOtherMachinePreservesPreviewWithoutCredentials(t *testing.T) {
	cfg := proto.AssistantLark{
		ApprovalInlinePreview: proto.ApprovalInlinePreviewOff, ApprovalInlinePreviewMaxChars: 200,
		CLI: &proto.LarkCLI{Bin: "/opt/tools/lark-cli"},
		Gates: []proto.CommandGate{
			{Command: "local"},
			{Command: "relay", Auth: &proto.GateAuth{Header: "Authorization", Value: "fixture"}, Relay: true, BaseEnv: "GATE_BASE", SocketEnv: "GATE_SOCKET", Env: map[string]string{"PRIVATE": "fixture"}},
		},
	}
	got := ForOtherMachine(cfg)
	if got.ApprovalInlinePreview != proto.ApprovalInlinePreviewOff || got.ApprovalInlinePreviewMaxChars != 200 {
		t.Fatal("another computer must receive the preview preference")
	}
	if got.CLI == nil || got.CLI.Bin != "lark-cli" || cfg.CLI.Bin != "/opt/tools/lark-cli" {
		t.Fatal("another computer must resolve its own CLI without mutating the source")
	}
	if len(got.Gates) != 1 || got.Gates[0].Command != "relay" || got.Gates[0].Env != nil || got.Gates[0].Auth != nil || cfg.Gates[1].Env == nil {
		t.Fatal("only credential-free relay gates may leave the manager")
	}
}

// The assistant's memory switch (#31570) reaches another computer too: a conversation the manager starts there in the
// assistant's directory must not get the memory the owner turned off.
func TestAssistantLarkForOtherMachineKeepsTheMemorySwitch(t *testing.T) {
	if !ForOtherMachine(proto.AssistantLark{AutoMemoryOff: true}).AutoMemoryOff {
		t.Fatal("another computer lost assistant.auto_memory: false")
	}
	if ForOtherMachine(proto.AssistantLark{}).AutoMemoryOff {
		t.Fatal("another computer turned the memory off on its own")
	}
}
