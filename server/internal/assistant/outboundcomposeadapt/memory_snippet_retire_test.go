package outboundcomposeadapt

import (
	"testing"

	"github.com/nwverse/persona/server/internal/kb"
)

// A memory_retired tombstone carries the retired text as an audit snapshot; it must never be formatted as an outbound
// snippet, just like a lesson_retired tombstone.
func TestFormatProjectMemorySnippetSkipsRetiredTombstones(t *testing.T) {
	if got := formatProjectMemorySnippet(kb.ProjectMemoryRecord{
		ID: "memory-retired-abc", Type: kb.ProjectMemoryRetired, Conclusion: "the retired original text",
	}); got != "" {
		t.Fatalf("memory_retired tombstone formatted as snippet %q", got)
	}
	if got := formatProjectMemorySnippet(kb.ProjectMemoryRecord{
		ID: "les-tomb", Type: kb.ProjectMemoryLessonRetired, Conclusion: "old lesson",
	}); got != "" {
		t.Fatalf("lesson_retired tombstone formatted as snippet %q", got)
	}
	if got := formatProjectMemorySnippet(kb.ProjectMemoryRecord{
		ID: "pit-1", Type: kb.ProjectMemoryPitfall, Conclusion: "live pitfall",
	}); got != "live pitfall" {
		t.Fatalf("live pitfall snippet = %q", got)
	}
}
