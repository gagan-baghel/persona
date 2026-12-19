package compaction_test

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/compaction"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

func TestCompactRecoveryHiddenFromDisplay(t *testing.T) {
	block := compaction.Restore(`{"Question":["<tag> Scope"],"Evidence":["plan.md:42"]}`, compaction.Discussion())
	if block == "" {
		t.Fatal("empty evidence")
	}
	for _, lang := range []string{"en", "ja", "zh-Hans"} {
		recovery := prompts.RenderCompactRecovery(prompts.CompactRecovery{ID: "example", Language: lang, Evidence: block})
		msg := recovery + "\nnext"
		if !strings.HasPrefix(recovery, `<persona-context kind="compaction-recovery"`) || !strings.Contains(recovery, block) || strings.TrimSpace(compat.StripContextBlocks(msg, "", true)) != "next" || transcript.DisplayUserPrompt(proto.Item{Text: msg}) != "next" {
			t.Fatal(lang, recovery)
		}
	}
}
