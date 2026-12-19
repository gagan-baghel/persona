package prompts

import (
	"strings"
	"testing"
)

func TestRenderExtensionGuidesIndex(t *testing.T) {
	if got := RenderExtensionGuidesIndex(nil); got != "" {
		t.Fatalf("empty entries = %q, want empty", got)
	}
	entries := []ExtensionGuideEntry{
		{
			Extension:   "calendar-sync",
			DisplayName: "Calendar Sync",
			Summary:     "Sync team calendars and schedule reminders",
			Path:        ".claude/skills/persona-ext-guides/references/calendar-sync.md",
		},
		{
			Extension:   "docs-helper",
			DisplayName: "docs-helper",
			Summary:     "Search and format internal markdown docs",
			Path:        ".claude/skills/persona-ext-guides/references/docs-helper.md",
		},
	}
	got := RenderExtensionGuidesIndex(entries)
	if !strings.Contains(got, "<!-- persona extension guides index -->") {
		t.Fatalf("missing index marker: %s", got)
	}
	if !strings.Contains(got, "- `calendar-sync` (Calendar Sync): Sync team calendars and schedule reminders -> `.claude/skills/persona-ext-guides/references/calendar-sync.md`") {
		t.Fatalf("unexpected first entry: %s", got)
	}
	// DisplayName equal to Extension should not duplicate "(docs-helper)".
	if strings.Contains(got, "`docs-helper` (docs-helper)") {
		t.Fatalf("duplicate display name should be omitted: %s", got)
	}
	for _, line := range strings.Split(strings.TrimSpace(got), "\n") {
		if strings.HasPrefix(line, "- ") {
			if len(line) < 70 || len(line) > 220 {
				t.Fatalf("index line length %d outside compact range: %s", len(line), line)
			}
		}
	}
}

func TestRenderExtensionGuideFile(t *testing.T) {
	got := RenderExtensionGuideFile("Calendar Sync", "calendar-sync", "\n## Usage\nRun tool.\n")
	want := "# Calendar Sync (`calendar-sync`)\n\n## Usage\nRun tool.\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}
