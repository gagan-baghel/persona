package secgate

import "testing"

func TestGateVerdict(t *testing.T) {
	root := t.TempDir()
	for _, allow := range []bool{true, false} {
		v := Evaluate("Bash", []byte(`{"command":"example --help"}`), root, func(cmd string, args []string, cwd string) (bool, bool) { return cmd == "example", allow })
		if v.Allowed != allow || !allow && (v.Subject != "example" || v.Code != "deny_gate_not_readonly") {
			t.Fatal(v)
		}
	}
	v := Evaluate("Bash", []byte(`{"command":"cat .env"}`), root, nil)
	if v.Code != "deny_protected_path" || v.Subject != "cat" {
		t.Fatal(v)
	}
}

func TestGateUsageRequiresCurrentConfig(t *testing.T) {
	for _, tc := range []struct {
		valid, local              bool
		origin, fallback, wrapper string
		want                      bool
	}{
		{true, false, "launch", "work", "launch", true},
		{true, false, "", "work", "work", true},
		{true, false, "launch", "work", "work", false},
		{true, true, "", "work", "", true},
		{false, true, "launch", "work", "launch", false},
		{false, false, "launch", "work", "launch", false},
		{true, false, "", "", "", false},
	} {
		got := GateUsageAllowed(tc.valid, tc.local, tc.origin, tc.fallback, func(dir string) bool {
			if !tc.valid || tc.local {
				t.Error("unexpected filesystem lookup")
			}
			return dir == tc.wrapper
		})
		if got != tc.want {
			t.Errorf("%+v got %t", tc, got)
		}
	}
}
