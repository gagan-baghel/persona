package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

// #26986: the current-place triplet is sparse Hierarchy state flattened to top-level wire keys, and absent (not
// null) on an ordinary row, so old peers see no change and the size class is untouched.
func TestCurrentPlaceWireKeys(t *testing.T) {
	s := Session{SessionID: "s1", Cwd: "/repo"}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"current_cwd", "current_worktree", "current_branch"} {
		if strings.Contains(string(b), key) {
			t.Fatalf("ordinary row must omit %s: %s", key, b)
		}
	}

	s.SetCurrentGitPlace("/repo/.worktrees/feat", "/repo/.worktrees/feat", "me/feat")
	b, err = json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(b)
	for _, want := range []string{
		`"current_cwd":"/repo/.worktrees/feat"`,
		`"current_worktree":"/repo/.worktrees/feat"`,
		`"current_branch":"me/feat"`,
	} {
		if !strings.Contains(raw, want) {
			t.Fatalf("wire missing %s in %s", want, raw)
		}
	}

	var decoded Session
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	if cwd, wt, branch := decoded.CurrentGitPlace(); cwd != "/repo/.worktrees/feat" || wt != "/repo/.worktrees/feat" || branch != "me/feat" {
		t.Fatalf("round trip = %q %q %q", cwd, wt, branch)
	}

	// Clearing the place drops the hierarchy back to nil (empty() includes the triplet).
	s.SetCurrentGitPlace("", "", "")
	if s.Hierarchy != nil {
		t.Fatalf("cleared place left hierarchy: %+v", s.Hierarchy)
	}
}
