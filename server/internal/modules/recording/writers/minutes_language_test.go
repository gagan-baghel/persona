package writers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

// The minutes' and the recap's Markdown name their sections as the web's recording page does in every language, so
// minutes copied from it read like the screen (web/src/i18n/locales/<lang>/recording.json, the web recording module's strings).
func TestMinutesHeadingsAreTheWebsSections(t *testing.T) {
	for _, l := range i18n.Langs {
		raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "web", "src", "i18n", "locales", string(l), "recording.json"))
		if err != nil {
			t.Fatal(err)
		}
		var web map[string]string
		if err := json.Unmarshal(raw, &web); err != nil {
			t.Fatal(err)
		}
		for hub, page := range map[string]string{"kb-minutes.points": "minutes_points", "kb-minutes.decisions": "minutes_decisions",
			"kb-minutes.actions": "minutes_actions", "kb-minutes.open": "minutes_open", "kb-day-recap.actions": "recap_actions",
			"kb-minutes.conclusions": "minutes_conclusions", "kb-minutes.ai_note": "minutes_ai_note",
			"kb-minutes.references": "minutes_references",
			"kb-minutes.debates":    "minutes_debates", "kb-minutes.debate_open": "minutes_debate_open", "kb-minutes.debate_settled": "minutes_debate_settled"} {
			if got := i18n.T(l, hub); got != web[page] {
				t.Errorf("%s: %s is %q, the web's %s %q", l, hub, got, page, web[page])
			}
		}
	}
}
