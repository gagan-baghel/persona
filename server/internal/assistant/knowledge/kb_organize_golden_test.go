package knowledge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
)

// The daily tidy's prompts as the organize lane sends them (kb_organize.go), for each owner language the hub may
// answer: none, en, zh-Hans and ja. They are English single-source (docs/assistant/prompts.md, "Language migration"):
// the owner's language changes only the placement prompt's rule for a renamed subtopic's name (in the language of the
// names around it, or in the owner's when they mix; Chinese for none and for zh-Hans), and the placement input and both
// parent texts are the same bytes for every language. Regenerate after an intended change with
//
//	UPDATE_GOLDEN=1 go test ./internal/assistant/knowledge -run Golden
//
// and read the diff. Every name below is a placeholder.

// organizeGoldenLanguages are the owner languages the goldens cover: "" is none (OwnerLanguage answers no language).
var organizeGoldenLanguages = []i18n.Lang{"", i18n.En, i18n.ZhHans, i18n.Ja}

// organizeGolden compares got with testdata/prompts/<name>.golden, or <name>.<lang>.golden for a language, and
// writes it first with UPDATE_GOLDEN=1.
func organizeGolden(t *testing.T, name string, lang i18n.Lang, got string) {
	t.Helper()
	if lang != "" {
		name += "." + string(lang)
	}
	path := filepath.Join("testdata", "prompts", name+".golden")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v (UPDATE_GOLDEN=1 writes it)", path, err)
	}
	if got != string(want) {
		t.Errorf("%s differs\n--- got ---\n%s", path, got)
	}
}

// organizeLanguageName is how a golden subtest is called: "none" for no language.
func organizeLanguageName(lang i18n.Lang) string {
	if lang == "" {
		return "none"
	}
	return string(lang)
}

func TestGoldenKBOrganizeDailyPrompts(t *testing.T) {
	same := map[string]string{} // what the first language sent, for the texts every language sends alike
	for _, lang := range organizeGoldenLanguages {
		t.Run(organizeLanguageName(lang), func(t *testing.T) {
			g := newOrganizeRig(t)
			g.f.setOwnerLanguage(lang)
			g.f.mu.Lock()
			g.f.hello.Owner = "Sam"
			g.f.mu.Unlock()
			g.baseline(topicSpec{"beds", "Beds", bedsOld()}, topicSpec{"garden", "Garden", []kb.TopicPoint{pt("p1", "Everything outdoors", "Plan")}})
			g.points("beds", bedsNew()...)
			g.topic("greenhouse", "Greenhouse", pt("p1", "Vents open at 25 degrees"))
			g.m.answer = func(_ int, system, _ string) (string, error) {
				if strings.Contains(system, `"parents"`) {
					return `{"parents":[]}`, nil
				}
				return `{"topics":[]}`, nil
			}
			if !g.lane() {
				t.Fatal("the lane did no work")
			}
			var place, parent [2]string
			for _, asked := range g.m.asked {
				if strings.Contains(asked[0], `"parents"`) {
					parent = asked
				} else {
					place = asked
				}
			}
			if place[0] == "" || parent[0] == "" || len(g.m.asked) != 2 {
				t.Fatalf("want one placement call and one parent call, the lane made %d: %q", len(g.m.asked), g.m.asked)
			}
			organizeGolden(t, "kb_organize_place.system", lang, place[0])
			for name, got := range map[string]string{
				"kb_organize_place.user": place[1], "kb_organize_parent.system": parent[0], "kb_organize_parent.user": parent[1],
			} {
				organizeGolden(t, name, "", got)
				if first, ok := same[name]; ok && first != got {
					t.Errorf("%s: the owner language %q sends other bytes than the first language did", name, lang)
				}
				same[name] = got
			}
		})
	}
}
