package assistantwire

import (
	"context"

	"github.com/nwverse/persona/server/internal/proto"
)

// Managed rulebooks (docs/assistant/rulebooks.md): the extension calls the extension manager relays to the
// assistant. The JSON names are the extensions' contract (schema/extension/assistant.schema.json).
const (
	MethodAssistantRulebooksList   = "assistant.rulebooks.list"
	MethodAssistantEntriesWrite    = "assistant.entries.write"
	MethodAssistantEntriesWithdraw = "assistant.entries.withdraw"
	// CodeConflict answers a managed write that lost a race or would make a second active entry for a rule key:
	// data {current_head_id, existing_id}.
	CodeConflict = "conflict"
)

// LedgerEntryID is an entry of the unified ledger (proto.AssistantEntry.ID).
type LedgerEntryID string

// RulebookComputerID is a computer's id (a node's machine id) a rulebook names.
type RulebookComputerID string

// RulebookScope is the scope a rulebook's entries are written with.
type RulebookScope struct {
	Executor string   `json:"executor,omitempty"`
	Machine  []string `json:"machine,omitempty"`
	Project  []string `json:"project,omitempty"`
	Personal bool     `json:"personal,omitempty"`
}

// RulebookAudience is who reads a rulebook: conversation roles (main, leader, leader:<slug>), a project, and whether
// its snapshot goes into their context.
type RulebookAudience struct {
	Roles          []string `json:"roles,omitempty"`
	Project        string   `json:"project,omitempty"`
	InjectSnapshot bool     `json:"inject_snapshot,omitempty"`
}

// RulebookWriters is who may write a rulebook: conversation roles and the owner on the extension's app screen.
type RulebookWriters struct {
	Roles []string `json:"roles,omitempty"`
	AppUI bool     `json:"app_ui,omitempty"`
}

// RulebookMaterialize is an optional read-only copy on one computer, named by a slug, never a path.
type RulebookMaterialize struct {
	Enabled    bool               `json:"enabled,omitempty"`
	MachineID  RulebookComputerID `json:"machine_id,omitempty"`
	TargetSlug string             `json:"target_slug,omitempty"`
}

// RulebookConfig is one managed rulebook the owner set up (the assistant setting assistant.rulebooks).
type RulebookConfig struct {
	Slug             string              `json:"slug"`
	Title            string              `json:"title"`
	Description      string              `json:"description,omitempty"`
	Groups           []string            `json:"groups,omitempty"`
	MaxLines         int                 `json:"max_lines,omitempty"`
	MaxBytes         int                 `json:"max_bytes,omitempty"`
	SnapshotMaxBytes int                 `json:"snapshot_max_bytes,omitempty"`
	Scope            RulebookScope       `json:"scope,omitempty"`
	Audience         RulebookAudience    `json:"audience,omitempty"`
	Writers          RulebookWriters     `json:"writers,omitempty"`
	HeaderNotice     string              `json:"header_notice,omitempty"`
	Materialize      RulebookMaterialize `json:"materialize,omitempty"`
}

type RulebooksListParams struct{}

type RulebooksListResult struct {
	Rulebooks []RulebookConfig `json:"rulebooks"`
	// Factbooks are the managed factbooks the owner set up (assistant.factbooks); additive for extensions that mirror
	// fact entries. Empty when none are configured.
	Factbooks []FactbookConfig `json:"factbooks,omitempty"`
}

type EntriesWriteParams struct {
	Entry          proto.AssistantEntry `json:"entry"`
	OwnerUIToken   string               `json:"owner_ui_token,omitempty"`
	CallerSession  string               `json:"caller_session,omitempty"`
	ReplaceIDs     []LedgerEntryID      `json:"replace_ids,omitempty"`
	ExpectedHeadID LedgerEntryID        `json:"expected_head_id,omitempty"`
	IdempotencyKey string               `json:"idempotency_key,omitempty"`
}

type EntriesWriteResult struct {
	Entry        proto.AssistantEntry `json:"entry"`
	ID           LedgerEntryID        `json:"id"`
	HeadID       LedgerEntryID        `json:"head_id"`
	ReplacedIDs  []LedgerEntryID      `json:"replaced_ids,omitempty"`
	Deduplicated bool                 `json:"deduplicated,omitempty"`
}

// EntryWithdrawStatus is what assistant.entries.withdraw makes of an active rule: retired (superseded) or marked wrong.
type EntryWithdrawStatus string

const (
	EntryWithdrawSuperseded EntryWithdrawStatus = "superseded"
	EntryWithdrawWrong      EntryWithdrawStatus = "wrong"
)

// Valid reports whether st is one of the two.
func (st EntryWithdrawStatus) Valid() bool {
	return st == EntryWithdrawSuperseded || st == EntryWithdrawWrong
}

type EntriesWithdrawParams struct {
	ID             LedgerEntryID       `json:"id"`
	Status         EntryWithdrawStatus `json:"status"`
	Reason         string              `json:"reason"`
	OwnerUIToken   string              `json:"owner_ui_token,omitempty"`
	CallerSession  string              `json:"caller_session,omitempty"`
	ExpectedHeadID LedgerEntryID       `json:"expected_head_id,omitempty"`
	IdempotencyKey string              `json:"idempotency_key,omitempty"`
}

type EntriesWithdrawResult struct {
	Entry  proto.AssistantEntry `json:"entry"`
	ID     LedgerEntryID        `json:"id"`
	HeadID LedgerEntryID        `json:"head_id"`
}

// EntriesConflict is the data of a conflict answer.
type EntriesConflict struct {
	CurrentHeadID LedgerEntryID `json:"current_head_id,omitempty"`
	ExistingID    LedgerEntryID `json:"existing_id,omitempty"`
}

type entriesWriterKey struct{}

type entriesWriter struct {
	id    string
	owner bool
}

// WithEntriesWriter is transport-only identity, as WithEntriesReader: the extension manager sets it after checking
// the caller's live assistant.entries.write grant, and owner only after it consumed a valid owner_ui_token it issued
// to that extension. Request JSON cannot assert either.
func WithEntriesWriter(ctx context.Context, id string, owner bool) context.Context {
	return context.WithValue(ctx, entriesWriterKey{}, entriesWriter{id: id, owner: owner})
}

// EntriesWriter is the extension WithEntriesWriter named ("" for none) and whether the owner made the write.
func EntriesWriter(ctx context.Context) (id string, owner bool) {
	w, _ := ctx.Value(entriesWriterKey{}).(entriesWriter)
	return w.id, w.owner
}

// RulebookRender is a rulebook rendered from its entries (rulebooks.Render): the active rules as Markdown, in
// the rulebook's group order, and the rest (superseded, expired, marked wrong) as a history; the active text's size
// and digest, and which active rules expire within RulebookExpiringSoon or are due for review.
type RulebookRender struct {
	ActiveMarkdown  string   `json:"active_markdown"`
	HistoryMarkdown string   `json:"history_markdown"`
	ActiveLines     int      `json:"active_lines"`
	ActiveBytes     int      `json:"active_bytes"`
	ActiveSHA256    string   `json:"active_sha256"`
	ActiveCount     int      `json:"active_count"`
	ExpiringSoon    []string `json:"expiring_soon"`
	ReviewDue       []string `json:"review_due"`
}
