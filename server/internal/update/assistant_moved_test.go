package update_test

// Tests that lived in the assistant root package although they test only this package's API (#7891).

import (
	"testing"

	"github.com/nwverse/persona/server/internal/update"
)

// The hub's commit: the build's (without -dirty), else the -g<hash> of its version; nothing when neither says.
func TestHubCommitOf(t *testing.T) {
	for _, tc := range []struct{ version, commit, want string }{
		{"v0.3.0-12-gabc1234-202611101200", "abc1234def5678abc1234def5678abc1234def56-dirty", "abc1234def5678abc1234def5678abc1234def56"},
		{"v0.3.0-12-gabc1234-202611101200", "", "abc1234"},
		{"v0.3.0-12-gabc1234-dirty-202611101200", "", "abc1234"},
		{"4420a9d0c-202611100810", "", "4420a9d0c"}, // deploy.sh with no tag: git describe --always
		{"4420a9d0c-dirty-202611100810", "", "4420a9d0c"},
		{"v0.3.0-202611100810", "", ""}, // a tag alone names no commit
		{"cafe-202611100810", "", ""},   // too short to be a commit

		{"dev", "", ""},
		{"1.2.3", "not-a-commit", ""},
	} {
		if got := update.DeployedHead(tc.version, tc.commit); got != tc.want {
			t.Errorf("DeployedHead(%q, %q) = %q, want %q", tc.version, tc.commit, got, tc.want)
		}
	}
}
