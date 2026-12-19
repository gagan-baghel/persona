package shellread

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestPermissionCard(t *testing.T) {
	read := json.RawMessage(`{"command":"find ~/example -maxdepth 2 | sort | head; du -sh ~/example/*"}`)
	card := proto.Interaction{Kind: proto.IxPermission, ToolName: "Bash", ToolInput: read}
	if !PermissionCard(card) {
		t.Fatal("a read-only Bash card was not proven")
	}
	for _, tool := range []string{"exec_command", "shell"} {
		c := card
		c.ToolName = tool
		if !PermissionCard(c) {
			t.Errorf("a read-only %s card was not proven", tool)
		}
	}
	for name, change := range map[string]func(*proto.Interaction){
		"a question":   func(ix *proto.Interaction) { ix.Kind = proto.IxQuestion },
		"a screen":     func(ix *proto.Interaction) { ix.Kind = proto.IxScreen },
		"another tool": func(ix *proto.Interaction) { ix.ToolName = "Read" },
		"a gated command": func(ix *proto.Interaction) {
			ix.GatedCommand = &proto.GatedCommandSummary{Risk: proto.GatedCommandRead}
		},
		"an outward write":     func(ix *proto.Interaction) { ix.OutwardWrite = true },
		"a secret":             func(ix *proto.Interaction) { ix.Secret = true },
		"a form":               func(ix *proto.Interaction) { ix.Fields = []proto.Field{{Key: "password"}} },
		"an editable send":     func(ix *proto.Interaction) { ix.EditableText = "hello" },
		"an owner proposal":    func(ix *proto.Interaction) { ix.OwnerProposal = true },
		"a proposal batch":     func(ix *proto.Interaction) { ix.ApprovalBatchID = "oab_1" },
		"a writing command":    func(ix *proto.Interaction) { ix.ToolInput = json.RawMessage(`{"command":"ls > out.txt"}`) },
		"no input":             func(ix *proto.Interaction) { ix.ToolInput = nil },
		"a replaced env":       func(ix *proto.Interaction) { ix.ToolInput = json.RawMessage(`{"cmd":"ls","env":{"PATH":"/tmp"}}`) },
		"an elicitation":       func(ix *proto.Interaction) { ix.Elicitation = &proto.Elicitation{} },
		"sender options":       func(ix *proto.Interaction) { ix.SenderOptions = []proto.SenderOption{{Key: "k"}} },
		"a deleting tool card": func(ix *proto.Interaction) { ix.ToolInput = json.RawMessage(`{"command":"find . -delete"}`) },
	} {
		c := card
		change(&c)
		if PermissionCard(c) {
			t.Errorf("%s was proven read-only", name)
		}
	}
}
