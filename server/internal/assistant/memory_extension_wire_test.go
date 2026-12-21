package assistant

import (
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

func TestMemoryExtensionBatchUnknownCategory(t *testing.T) {
	s, _ := memoryExtensionService(t, true)
	b := memoryExtensionBatchOf(qaMemoryPage(wire.MemoryEntry{ID: "qa", Text: "sample", Status: "active", Categories: []string{"qa-not-a-category"}}))
	if u := s.memoryExtensionUses(t.Context(), b.Tagged)(b.assistantEntries()[0]); u.Known {
		t.Errorf("an unknown category: %+v, want not known", u)
	}
}
