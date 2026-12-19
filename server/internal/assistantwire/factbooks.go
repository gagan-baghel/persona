package assistantwire

import (
	"github.com/nwverse/persona/server/internal/proto"
)

// Managed factbooks (docs/assistant/factbooks.md): the generic mirror envelope for managed fact entries. The owner
// creates a factbook in the assistant setting assistant.factbooks and opts in to extension self-writes; an extension
// granted assistant.entries.write then mirrors its fact events as type "fact" ledger entries carrying a Fact part
// (proto.AssistantFactEntry) and the tag factbook:<slug>. The hub validates shape and authorization only; it holds no
// fact ontology, slot semantics or settlement rules.

// FactbookConfig is one managed factbook the owner set up (the assistant setting assistant.factbooks).
type FactbookConfig struct {
	// Slug is the factbook's stable slug, same shape as a rulebook slug: lowercase letters, digits, "-" or "_", at most 64.
	Slug string `json:"slug"`
	// Title is the owner-facing name; defaults to the slug when empty.
	Title string `json:"title,omitempty"`
	// Description is an optional owner-facing note.
	Description string `json:"description,omitempty"`
	// Scope is the scope fact entries are stored with; executor defaults to "assistant".
	Scope RulebookScope `json:"scope,omitempty"`
	// ExtensionSelfWrite is the owner's explicit opt-in for extensions holding the live assistant.entries.write grant
	// to append and withdraw this factbook's entries. Default false: every fact write to the book is refused.
	ExtensionSelfWrite bool `json:"extension_self_write,omitempty"`
	// AllowedExtensions optionally names the extension ids allowed to self-write this book. Empty means every
	// extension with the live grant may write (the grant itself is checked by the extension manager and the assistant).
	AllowedExtensions []string `json:"allowed_extensions,omitempty"`
}

// FactbookStoreWrite is the ledger write seam the factbooks component uses; the assistant root adapter maps it to
// db.ManagedEntryWrite. It is an internal seam, not an extension wire message (no JSON tags).
type FactbookStoreWrite struct {
	Entry          proto.AssistantEntry
	ReplaceIDs     []LedgerEntryID
	ExpectedHeadID LedgerEntryID
}

// FactbookStoreWritten is the stored result of a FactbookStoreWrite.
type FactbookStoreWritten struct {
	Entry        proto.AssistantEntry
	ReplacedIDs  []LedgerEntryID
	Deduplicated bool
}

// FactbookConflict is the component-level conflict the root adapter maps from *db.EntryConflictError. It implements
// error so it can cross the Store seam as the write failure; the component's WriteErr maps it to the RPC conflict.
type FactbookConflict struct {
	CurrentHeadID LedgerEntryID
	ExistingID    LedgerEntryID
	Reason        string
}

func (e *FactbookConflict) Error() string { return "ledger conflict: " + e.Reason }
