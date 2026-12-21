package assistant

import (
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/memoryapp"
)

// memory.entries answers (schema/extension/memory.schema.json, docs/extensions/extensions.md
// "Memory sources") are mapped to the assembler's input here. Entry-base and applicability validation,
// subject normalization and the other pure rules live in memoryapp; this keeps page bounds and ordering.

// Bounds of reading one complete memory_sources contribution into the shared cache.
const (
	memoryExtensionPageLimit = 200
	memoryExtensionMaxPages  = 250
	// Time and byte limits fail the read rather than caching a prefix that hides later targeted-recall entries.
	memoryExtensionReadTimeout = 2 * time.Minute
	memoryExtensionTotalMost   = 128 << 20
	memoryExtensionCallTimeout = 10 * time.Second
	// Answer bytes; limit only caps entries, and the extension ends a page early to stay within it.
	memoryExtensionAnswerMost = 1 << 20
)

// memoryExtensionBatchOf maps one source's pages. Tagged is true only when every page promised origin_space
// and categories. Base-invalid entries and duplicate ids (the first wins) are dropped; unknown categories stay
// for memoryExtensionUses; standing/rank only order entries. The assembler reads oldest first and spends
// newest-first, so the extension's important-first order is kept among alike entries and the whole reversed.
func memoryExtensionBatchOf(pages []wire.MemoryEntriesResult) memoryExtensionBatch {
	entries, tagged, budget, _ := memoryapp.BatchOf(pages)
	return memoryExtensionBatch{Entries: entries, Tagged: tagged, StandingBytes: budget}
}
