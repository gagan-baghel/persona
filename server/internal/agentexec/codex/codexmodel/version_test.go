package codexmodel_test

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/agentexec/codex/codexmodel"
)

// What `codex --version` prints: the version read from it, whether that Codex reads a model catalog, and the
// client_version sent for it.
func TestCodexVersionWords(t *testing.T) {
	for _, c := range []struct {
		out, version string
		reads        bool
	}{
		{"codex-cli 0.167.0\n", "0.167.0", true},
		{"codex-cli 0.161.0", "0.161.0", true},
		{"codex-cli 1.0.0", "1.0.0", true},
		{"codex-cli 0.160.9", "0.160.9", false},
		{"codex-cli 0.161.0-alpha.2", "0.161.0-", false},
		{"codex-cli 0.170.0-alpha.1", "0.170.0-", true},
		{"codex-cli 0.167.0+build.5", "0.167.0", true},
		{"codex-cli", "", false},
		{"", "", false},
		{"codex-cli 0.167", "", false},
		{"codex-cli v0.167.0", "", false},
		{"codex-cli 0.167.0\nnote: a newer version is out\n", "0.167.0", true},
	} {
		v := codexmodel.ParseVersion(c.out)
		if v != c.version || codexmodel.ReadsCatalog(v) != c.reads {
			t.Errorf("%q: version %q reads %v, want %q %v", c.out, v, codexmodel.ReadsCatalog(v), c.version, c.reads)
		}
	}
	if got := codexmodel.ClientVersion("0.170.0-"); got != "0.170.0" {
		t.Errorf("client_version %q", got)
	}
	if strings.Contains(codexmodel.ClientVersion("0.167.0"), "-") {
		t.Error("a release's client_version")
	}
}
