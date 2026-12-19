package screen

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestCodex175RateLimitPicker(t *testing.T) {
	b, err := os.ReadFile("testdata/codex-0.175-rate-limit-picker.txt")
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	d := ParseDialog(text)
	if ReadCodex(text).View != CodexDialog || d == nil || d.Question != "Approaching rate limits" || len(d.Options) != 3 {
		t.Fatalf("picker not recognized: %+v", d)
	}
	if !strings.Contains(d.Detail, "example-mini") || strings.Contains(d.Detail, "Checked the example") ||
		d.Options[2].Detail != "Hide future rate limit reminders about switching models" {
		t.Fatalf("picker text lost or contaminated: %+v", d)
	}
	for _, o := range d.Options {
		if !slices.Equal(o.Keys, []string{o.Key}) {
			t.Fatalf("option keys: %+v", o)
		}
	}
	changed := ParseDialog(strings.ReplaceAll(text, "example-mini", "another-model"))
	if changed == nil || changed.Rev == d.Rev || changed.LegacyRev == d.LegacyRev {
		t.Fatal("model change did not change revision")
	}
	moved := strings.Replace(strings.Replace(text, "› 1.", "  1.", 1), "  2.", "› 2.", 1)
	if got := ParseDialog(moved); got == nil || got.Rev != d.Rev {
		t.Fatal("cursor movement changed the question")
	}
	for name, input := range map[string]string{
		"composer":   text + "\n› Ask Codex to do anything\n\n  ? for shortcuts\n",
		"quoted":     "> " + strings.ReplaceAll(text, "\n", "\n> "),
		"incomplete": strings.Replace(text, "Keep current model (never show again)", "Other choice", 1),
	} {
		if CodexRateLimitPicker(input) != nil {
			t.Errorf("recognized %s as live picker", name)
		}
	}
}
