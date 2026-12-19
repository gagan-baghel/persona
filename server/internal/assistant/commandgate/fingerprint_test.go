package commandgate

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func fingerprintTestCard(id string) proto.Interaction {
	return proto.Interaction{ID: id, MachineID: "node", SessionID: "s1", ExecutionCwd: "/workspace",
		Kind: proto.IxPermission, ToolName: "Bash", ToolInput: json.RawMessage(`{"command":"printf approved"}`)}
}

func TestFingerprintUsesTheExecutionDirectory(t *testing.T) {
	a := fingerprintTestCard("ix_cwd_a")
	b := a
	b.ID, b.ExecutionCwd = "ix_cwd_b", "/workspace/subdir"
	fa, err := Fingerprint(a)
	if err != nil {
		t.Fatal(err)
	}
	fb, err := Fingerprint(b)
	if err != nil {
		t.Fatal(err)
	}
	if fa == fb {
		t.Fatal("identical command text in different execution directories has the same grant fingerprint")
	}
}

func TestFingerprintCanonicalizesJSONKeyOrder(t *testing.T) {
	first := fingerprintTestCard("ix_canonical_fingerprint")
	first.ToolInput = json.RawMessage(`{"command":"pwd","x":1,"nested":{"z":2,"a":3}}`)
	second := first
	second.ToolInput = json.RawMessage(`{"nested":{"a":3,"z":2},"x":1,"command":"pwd"}`)
	a, err := Fingerprint(first)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Fingerprint(second)
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatal("JSON object key order changed the detached occurrence identity")
	}
	second.ToolInput = json.RawMessage(`{"nested":{"a":3,"z":2},"x":1,"command":"printf changed"}`)
	b, err = Fingerprint(second)
	if err != nil || a == b {
		t.Fatalf("a changed command kept the same fingerprint: err=%v", err)
	}
}

func TestFingerprintCanonicalizesJSONBNumbers(t *testing.T) {
	for _, tc := range []struct{ name, before, after string }{
		{"exponent", `{"command":"pwd","x":1e2}`, `{"x":100,"command":"pwd"}`},
		{"decimal scale", `{"command":"pwd","x":1.00}`, `{"x":1,"command":"pwd"}`},
		{"nested signed zero", `{"command":"pwd","x":[-0.0,0.01]}`, `{"x":[0,1e-2],"command":"pwd"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := fingerprintTestCard("ix_jsonb_number")
			first.ToolInput = json.RawMessage(tc.before)
			second := first
			second.ToolInput = json.RawMessage(tc.after)
			a, err := Fingerprint(first)
			if err != nil {
				t.Fatal(err)
			}
			b, err := Fingerprint(second)
			if err != nil || a != b {
				t.Fatalf("a JSONB numeric round trip changed identity: err=%v\nfirst  %s\nsecond %s", err, a, b)
			}
		})
	}
}
