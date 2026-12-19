package textlang

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// fixtureCase is one case of spec/fixtures/reply-language/cases.json, which the hub's item marking, the web and the
// iPhone read too.
type fixtureCase struct {
	Name  string `json:"name"`
	Input struct {
		Text     string `json:"text"`
		FullSize int    `json:"full_size"`
	} `json:"input"`
	Expected struct {
		Lang *string `json:"lang"`
	} `json:"expected"`
}

func readCases(t *testing.T) []fixtureCase {
	t.Helper()
	raw, err := os.ReadFile("../../../spec/fixtures/reply-language/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []fixtureCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Cases) == 0 {
		t.Fatal("no cases")
	}
	return doc.Cases
}

func TestFixtureLanguages(t *testing.T) {
	for _, c := range readCases(t) {
		if c.Input.FullSize > 0 {
			continue // the hub reads a clipped reply without its note (hub/text_lang.go); Of reads what it is given
		}
		want := ""
		if c.Expected.Lang != nil {
			want = *c.Expected.Lang
		}
		if got := Of(c.Input.Text); got != want {
			t.Errorf("%s: Of = %q, want %q", c.Name, got, want)
		}
	}
}

func TestProseLeavesOutWhatIsNotRead(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"see `a b c` here", "see here"},
		{"``code with ` inside`` after", "after"},
		{"an unmatched ` tick stays text", "an unmatched tick stays text"},
		{"[guide](https://example.com/a b) and ![x](y.png)", "[guide and ![x"},
		{"<details><summary>more</summary> words</details>", "more words"},
		{"<https://example.com> mail me@example.com path a/b C:\\x file.go v1.2.3", "mail path"},
		{"中文server/a.go中文", "中文 中文"},
		{"> ```\n> quoted code\n> ```\nafter", "after"},
		{"- ```go\n  code\n  ```\nafter", "after"},
		{"~~~\n```\nstill code\n~~~\nafter", "after"},
		{"```inline``` stays a line", "stays a line"},
		{"open fence\n```\nnever closed", "open fence"},
	} {
		if got := strings.Join(strings.Fields(prose(c.in)), " "); got != c.want {
			t.Errorf("prose(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCountWords(t *testing.T) {
	c := count("I'm sure it’s iter1000 and snake_case, 2026 中文かな")
	if c.latinWords != 6 || c.englishWords != 3 || c.han != 2 || c.kana != 2 {
		t.Errorf("count = %+v", c)
	}
}

// A long reply is read from its start; a cut inside a character is not a letter.
func TestLongTextIsSampled(t *testing.T) {
	zh := strings.Repeat("我把设置页的布局重新整理了一遍。", 2000)
	if got := Of(zh); got != Chinese {
		t.Errorf("long Chinese: %q", got)
	}
	if got := Of(strings.Repeat("a", sampleBytes-1) + "中文"); got != "" {
		t.Errorf("cut inside a character: %q", got)
	}
}
