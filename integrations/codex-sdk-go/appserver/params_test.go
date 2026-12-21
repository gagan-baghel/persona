package appserver

import (
	"encoding/json"
	"strings"
	"testing"
)

func boolPtr(v bool) *bool { return &v }

// TestSandboxPolicyNetworkAccessWireBool covers the ARK P2: the app-server
// wire field sandboxPolicy.networkAccess is a JSON boolean, so true and false
// must both serialize explicitly and an unset value must be omitted.
func TestSandboxPolicyNetworkAccessWireBool(t *testing.T) {
	t.Run("marshal true", func(t *testing.T) {
		b, err := json.Marshal(SandboxPolicy{Type: "readOnly", NetworkAccess: boolPtr(true)})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), `"networkAccess":true`) {
			t.Fatalf("marshal true = %s, want explicit boolean true", b)
		}
	})

	t.Run("marshal false is explicit and not omitted", func(t *testing.T) {
		b, err := json.Marshal(SandboxPolicy{Type: "workspaceWrite", NetworkAccess: boolPtr(false)})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), `"networkAccess":false`) {
			t.Fatalf("marshal false = %s, want explicit boolean false", b)
		}
	})

	t.Run("marshal unset omits key", func(t *testing.T) {
		b, err := json.Marshal(SandboxPolicy{Type: "dangerFullAccess"})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "networkAccess") {
			t.Fatalf("marshal unset = %s, want networkAccess omitted", b)
		}
	})

	t.Run("unmarshal true false and absent", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			json string
			want *bool
		}{
			{"true", `{"type":"readOnly","networkAccess":true}`, boolPtr(true)},
			{"false", `{"type":"workspaceWrite","networkAccess":false}`, boolPtr(false)},
			{"absent", `{"type":"dangerFullAccess"}`, nil},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var sp SandboxPolicy
				if err := json.Unmarshal([]byte(tc.json), &sp); err != nil {
					t.Fatal(err)
				}
				if tc.want == nil {
					if sp.NetworkAccess != nil {
						t.Fatalf("NetworkAccess = %v, want nil when absent", *sp.NetworkAccess)
					}
					return
				}
				if sp.NetworkAccess == nil || *sp.NetworkAccess != *tc.want {
					t.Fatalf("NetworkAccess = %v, want %v", sp.NetworkAccess, *tc.want)
				}
			})
		}
	})
}

// TestThreadStartParamsSandboxPolicyRoundTrip ensures the typed policy nested
// inside request params keeps the boolean wire shape end to end.
func TestThreadStartParamsSandboxPolicyRoundTrip(t *testing.T) {
	params := ThreadStartParams{
		Cwd:           "/work",
		SandboxPolicy: &SandboxPolicy{Type: "workspaceWrite", NetworkAccess: boolPtr(false)},
	}
	b, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"sandboxPolicy":{"type":"workspaceWrite","networkAccess":false}`) {
		t.Fatalf("params = %s", b)
	}

	var decoded ThreadStartParams
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.SandboxPolicy == nil || decoded.SandboxPolicy.NetworkAccess == nil ||
		*decoded.SandboxPolicy.NetworkAccess {
		t.Fatalf("round trip = %+v", decoded.SandboxPolicy)
	}
}
