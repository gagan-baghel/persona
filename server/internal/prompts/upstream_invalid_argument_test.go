package prompts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The bare-400 continuation (proto.TurnErrorUpstreamInvalidArgument) is English single-source: every caller language
// renders the same instructions. It says the service refused the turn, names the calls that did not run (names only)
// and the other model when there is one, and asks the model not to repeat what is done. The goldens hold the version
// with both; the variants without either leave no gap.
func TestUpstreamInvalidArgumentContinueGoldens(t *testing.T) {
	rendered := map[string]string{}
	for _, tc := range []struct{ golden, language string }{{"en", "English"}, {"zh-Hans", ""}, {"ja", "日本語"}} {
		t.Run(tc.golden, func(t *testing.T) {
			got := RenderUpstreamInvalidArgumentContinue(tc.language, []string{"run_command", "mcp_github_search"}, "gemini-flash")
			path := filepath.Join("testdata", "upstream_invalid_argument_continue."+tc.golden+".golden")
			if os.Getenv("UPDATE_GOLDEN") == "1" {
				if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Fatalf("%s differs from golden:\n%s", tc.golden, got)
			}
			rendered[tc.golden] = got
			for _, w := range []string{"run_command, mcp_github_search", "gemini-flash", "400"} {
				if !strings.Contains(got, w) {
					t.Fatalf("%s: %q missing", tc.golden, w)
				}
			}
			bare := RenderUpstreamInvalidArgumentContinue(tc.language, nil, "")
			for _, gap := range []string{"run_command", "gemini-flash", "：。", ": .", "；。", "; .", "  "} {
				if strings.Contains(bare, gap) {
					t.Fatalf("%s without tools or model contains %q: %q", tc.golden, gap, bare)
				}
			}
		})
	}
	if rendered["zh-Hans"] != rendered["en"] || rendered["ja"] != rendered["en"] {
		t.Fatalf("caller language changed the English single-source instructions:\nen: %q\nzh-Hans: %q\nja: %q",
			rendered["en"], rendered["zh-Hans"], rendered["ja"])
	}
}
