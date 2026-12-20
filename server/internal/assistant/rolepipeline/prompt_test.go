package rolepipeline

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Exercise the manager's locale boundary, including source text and protocol fields.
func TestStagePromptLanguages(t *testing.T) {
	for _, locale := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		t.Run(string(locale), func(t *testing.T) {
			p := testPipeline(t, 2)
			head := strings.Repeat("a", 40)
			p.StageHeads = []string{"", head, ""}
			p.Current = 2
			message := func() string {
				return StageMessage(p, p.Current, string(locale), "Review the retry", "Keep the identifier RetryV2.")
			}
			review := message()
			p.HotSwaps = []assistantwire.RolePipelineHotSwap{{StageIndex: 2, FromRole: "@peer", ToRole: "@review", Reason: "Independent check"}}
			swap := message()
			p.HotSwaps[0].HandoffSent = true
			p.Stages[2].PersonalAgent = &assistantwire.RolePersonalAgent{AccountID: "example"}
			p.PersonalTurn = &assistantwire.RolePersonalTurn{ID: "turn-1"}
			personal := message()
			seat := VerifySeatMessage(p, 2, "review", "@peer", head, string(locale))
			got := strings.Join([]string{review, swap, personal, seat}, "\n\n") + "\n"
			path := filepath.Join("testdata", "prompts", "stage."+string(locale)+".golden")
			if os.Getenv("UPDATE_GOLDEN") == "1" {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Fatalf("%s differs (UPDATE_GOLDEN=1 rewrites it):\n%s", path, got)
			}
		})
	}
}
