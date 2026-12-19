//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// stableContextRe masks what the fixture varies between runs: the time, random to-do ids and the computers' map order.
var stableContextRe = []*regexp.Regexp{regexp.MustCompile(`(?m)^- (现在|Now|現在)[：:].*$`), regexp.MustCompile(`todo_[0-9a-f]{16}`),
	regexp.MustCompile(`(?m)^- 在线的电脑：(.*)$`)}

func stableContext(text string) string {
	text = stableContextRe[1].ReplaceAllString(stableContextRe[0].ReplaceAllString(text, "- <now>"), "todo_<id>")
	return stableContextRe[2].ReplaceAllStringFunc(text, func(line string) string {
		names := strings.Split(strings.TrimPrefix(line, "- 在线的电脑："), "、")
		slices.Sort(names)
		return "- 在线的电脑：" + strings.Join(names, "、")
	})
}

// standardUnderAutonomous keeps the standard prompt profile under the autonomous tier.
func standardUnderAutonomous(v *Settings) { off := false; v.PromptDirect = &off }

// The standard prompt profile is byte for byte the build before the direct profile (docs/assistant/assistant.md
// "Prompt profiles"): under guided, and under autonomous with the direct profile switched off, the main conversation's,
// a direction leader's and another leader's per-turn context and supervision policy equal the bytes recorded in
// testdata/prompt_profile from that build (UPDATE_GOLDEN=1 rewrites them; only ever from a build without the profile).
func TestStandardPromptProfileParity(t *testing.T) {
	for _, policy := range []string{orchestrationGuided, orchestrationAutonomous} {
		s, _ := notesEnv(t)
		ctx := context.Background()
		setSettings(t, s, func(v *Settings) {
			v.Main, v.MachineID, v.OrchestrationPolicy = "conv1", "server", policy
			standardUnderAutonomous(v)
		})
		if _, _, err := s.setDirectionNotes(ctx, "conv_lead", "Readings: the store build number.\n- Never deploy on Fridays.", nil); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"conv1", "conv_lead", "conv_other"} {
			text := s.Context(ctx, ContextParams{MachineID: "server", SessionID: id}).Text
			got := stableContext(text) + "\n---- supervision_instructions ----\n" + mustSupervisionInstructions(t, s, ctx, "server", id)
			if id == "conv_lead" {
				got += "\n---- dispatched policy ----\n" + dispatchedPolicy(t, s, id)
			}
			path := filepath.Join("testdata", "prompt_profile", policy+"."+id+".golden")
			if os.Getenv("UPDATE_GOLDEN") == "1" {
				_ = os.MkdirAll(filepath.Dir(path), 0o755)
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if want, err := os.ReadFile(path); err != nil || got != string(want) {
				t.Fatalf("%s %s differs from the standard profile's bytes in %s (%v):\n%s", policy, id, path, err, got)
			}
		}
	}
}
