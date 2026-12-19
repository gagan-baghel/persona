package wire

import (
	"encoding/json"
	"testing"
)

func TestDescribeReadOnlyOptional(t *testing.T) {
	old := MCPToolDescribeResult{Summary: "Query"}
	b, _ := json.Marshal(old)
	if string(b) != `{"summary":"Query"}` {
		t.Fatal(string(b))
	}
	if json.Unmarshal([]byte(`{"summary":"Query","read_only":true}`), &old) != nil || !old.ReadOnly {
		t.Fatal("missing read attestation")
	}
}
