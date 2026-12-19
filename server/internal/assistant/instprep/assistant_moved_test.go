package instprep_test

// Tests that lived in the assistant root package although they test only this package's API (#7891).

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/instprep"
)

// A skill granted a built-in's place (#16265) changes what prepareSpaceIf compares, so a grant taken or withdrawn
// reaches the node though the skill did not change; the same skill without the grant keeps the old line byte for byte,
// so the skills of a manager from before do not look changed.
func TestSkillDigestsGranted(t *testing.T) {
	plain := `[{"name": "persona-office", "plugin": "office", "digest": "p2-abc"}, {"name": "notes", "plugin": "kit", "digest": "d1"}]`
	granted := `[{"name": "persona-office", "plugin": "office", "digest": "p2-abc", "granted": true}, {"name": "notes", "plugin": "kit", "digest": "d1"}]`

	before, files := instprep.SkillDigests([]byte(plain))
	if want := "office/persona-office p2-abc\nkit/notes d1\n"; before != want || files {
		t.Fatalf("without a grant: %q, files %v; want %q", before, files, want)
	}
	after, _ := instprep.SkillDigests([]byte(granted))
	if want := "office/persona-office p2-abc granted\nkit/notes d1\n"; after != want {
		t.Fatalf("granted: %q, want %q", after, want)
	}
	if after == before {
		t.Fatal("a grant taken does not change the digests")
	}
	withFalse := `[{"name": "persona-office", "plugin": "office", "digest": "p2-abc", "granted": false}, {"name": "notes", "plugin": "kit", "digest": "d1"}]`
	if got, _ := instprep.SkillDigests([]byte(withFalse)); got != before {
		t.Fatalf("granted false is the old format: %q, want %q", got, before)
	}
	if got, files := instprep.SkillDigests([]byte("null")); got != "" || files {
		t.Fatalf("a manager without plugins: %q, %v", got, files)
	}
}
