package writers

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/modules/recording/writers/writerstest"
	"github.com/nwverse/persona/server/internal/prompts"
)

// TestMinutesPersonaPromptGoldens pins the PersonaSpoke prompt guidance in zh-Hans (default), en, and ja
// for both single-pass and chunk-merge prompts.
func TestMinutesPersonaPromptGoldens(t *testing.T) {
	writerstest.Golden(t, ".", "minutes.persona.system", prompts.RenderKBMinutes(prompts.KBOwner{Owner: "示例用户", Online: true, PersonaSpoke: true}))
	writerstest.Golden(t, ".", "minutes.persona.system.en", prompts.RenderKBMinutes(prompts.KBOwner{Owner: "示例用户", Language: "English", Online: true, PersonaSpoke: true}))
	writerstest.Golden(t, ".", "minutes.persona.system.ja", prompts.RenderKBMinutes(prompts.KBOwner{Owner: "示例用户", Language: "日本語", Online: true, PersonaSpoke: true}))
	writerstest.Golden(t, ".", "minutes_merge.persona.system", prompts.RenderKBMinutesMerge(prompts.KBOwner{Owner: "示例用户", Online: true, PersonaSpoke: true}))
	writerstest.Golden(t, ".", "minutes_merge.persona.system.en", prompts.RenderKBMinutesMerge(prompts.KBOwner{Owner: "示例用户", Language: "English", Online: true, PersonaSpoke: true}))
	writerstest.Golden(t, ".", "minutes_merge.persona.system.ja", prompts.RenderKBMinutesMerge(prompts.KBOwner{Owner: "示例用户", Language: "日本語", Online: true, PersonaSpoke: true}))
}

// TestNotesForMergeCarriesPersonaSpeaker verifies chunked merge preserves 〔Persona〕 speaker tags.
func TestNotesForMergeCarriesPersonaSpeaker(t *testing.T) {
	start := time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC)
	chunk := []minutesLine{
		{N: 1, At: 5, End: 10, Text: "Ada: What is our current status?"},
		{N: 2, At: 12, End: 16, Text: "All checks are green.", Persona: true},
	}
	ans := minutesAnswer{
		Points: []answerPoint{
			{Text: "All checks are green.", Line: 2, Who: "Persona"},
		},
	}
	part := notesForMerge(1, ans, chunk, start, time.UTC, 10)
	if len(part.Points) != 1 || part.Points[0].Speaker != "Persona" || part.Points[0].Who != "Persona" {
		t.Fatalf("notesForMerge part.Points = %+v, want Speaker=Persona Who=Persona", part.Points)
	}
	rendered := prompts.RenderKBMinutesMergeInput(prompts.KBMinutesMergeInput{
		Meeting: prompts.KBMinutesInput{Title: "Sync", Start: start, End: start.Add(time.Hour)},
		Parts:   []prompts.KBMinutesPart{part},
	})
	if !strings.Contains(rendered, "〔Persona〕") || !strings.Contains(rendered, "（Persona）") {
		t.Fatalf("rendered merge input missing Persona markers:\n%s", rendered)
	}
}
