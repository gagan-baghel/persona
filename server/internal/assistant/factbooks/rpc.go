package factbooks

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The managed factbook RPC orchestration (docs/assistant/factbooks.md). The assistant root package keeps only thin
// wiring: it adapts the Service's ledger store and event bus to the Host seam and dispatches the existing
// assistant.entries.write / assistant.entries.withdraw methods here. The atomic transaction itself is the shared
// db.WriteAssistantManagedEntry primitive; this package owns the factbook authorization matrix, publisher stamping,
// scope defaults and event payload.

// CodeInvalidParams mirrors bus.CodeInvalidParams (the bus package is not part of this component's contract surface).
const CodeInvalidParams = "invalid_params"

// MaxWithdrawReason bounds the withdrawal reason stored on the fact withdrawal record's text.
const MaxWithdrawReason = 2000

// ErrNotFound is the store seam's not-found sentinel; the root adapter maps db.ErrEntryNotFound to it.
var ErrNotFound = errors.New("ledger entry not found")

// Store is the ledger seam the root Service adapts to server/internal/db. The seam DTOs live in assistantwire so the
// component package declares no exported record types (the domain layer ratchet keeps library packages free of them).
type Store interface {
	Entry(ctx context.Context, id string) (proto.AssistantEntry, error)
	WriteManaged(ctx context.Context, w assistantwire.FactbookStoreWrite) (assistantwire.FactbookStoreWritten, error)
}

// Host is what the component needs from the assistant root: the saved book configs, the ledger store and the change
// event bus. Implementations must be safe to call from the RPC goroutine.
type Host interface {
	Configs(ctx context.Context) []assistantwire.FactbookConfig
	Store() Store
	EmitChange(ctx context.Context, ev assistantwire.AssistantEntriesChanged)
}

// FindConfig returns the configured factbook named slug.
func FindConfig(configs []assistantwire.FactbookConfig, slug string) (assistantwire.FactbookConfig, bool) {
	for _, c := range configs {
		if c.Slug == slug {
			return c, true
		}
	}
	return assistantwire.FactbookConfig{}, false
}

// RecordID derives a factbook entry id from the operation kind, the writing extension and the idempotency key, so a
// repeat finds the first write; without a key it returns a random id. The derived form matches the ledger's managed
// record id scheme (internal/assistant/entrysources' entrySourceID over the parts).
func RecordID(kind, extension, key string) string {
	if key = strings.TrimSpace(key); key != "" {
		b, _ := json.Marshal([]string{"factbook", kind, extension, key})
		sum := sha256.Sum256(b)
		return "entry_" + hex.EncodeToString(sum[:16])
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "entry_" + hex.EncodeToString(b)
}

// RetirementID is the stable id of the superseded record a merge appends for a replaced entry; it must match
// db.RetirementID so change events correlate with the stored retirement row.
func RetirementID(by, replaced string) string {
	b, _ := json.Marshal([]string{"retire", by, replaced})
	sum := sha256.Sum256(b)
	return "entry_" + hex.EncodeToString(sum[:16])
}

// WriteEntry handles assistant.entries.write for a type=fact entry of a managed factbook the owner set up and opened
// to extension self-writes.
func WriteEntry(ctx context.Context, h Host, p assistantwire.EntriesWriteParams, now time.Time) (assistantwire.EntriesWriteResult, error) {
	const method = assistantwire.MethodAssistantEntriesWrite
	st := h.Store()
	e := p.Entry
	e.Type = proto.AssistantEntryType(strings.TrimSpace(string(e.Type)))
	e.Text = strings.TrimSpace(e.Text)
	if e.Fact == nil {
		return assistantwire.EntriesWriteResult{}, invalidParams(method, "a fact write requires a fact part")
	}
	if e.Rule != nil {
		return assistantwire.EntriesWriteResult{}, invalidParams(method, "a fact entry has no rule fields")
	}
	if e.Decision != nil {
		return assistantwire.EntriesWriteResult{}, invalidParams(method, "a fact entry has no decision fields")
	}
	fact := *e.Fact
	fact.Book = strings.TrimSpace(fact.Book)
	e.Fact = &fact
	if e.Type != proto.AssistantEntryTypeFact {
		return assistantwire.EntriesWriteResult{}, invalidParams(method, "the fact part requires type fact")
	}
	cfg, ok := FindConfig(h.Configs(ctx), fact.Book)
	if !ok {
		return assistantwire.EntriesWriteResult{}, Denied(method, fact.Book)
	}
	ext, _ := assistantwire.EntriesWriter(ctx)
	if ext == "" || !SelfWriteAllowed(cfg, ext) {
		return assistantwire.EntriesWriteResult{}, Denied(method, cfg.Slug)
	}
	if e.Status == "" {
		e.Status = "active"
	}
	if e.Status != "active" {
		return assistantwire.EntriesWriteResult{}, invalidParams(method, "a write is active; withdraw with assistant.entries.withdraw")
	}
	if !e.ExpiresAt.IsZero() && !e.ExpiresAt.After(now) {
		return assistantwire.EntriesWriteResult{}, invalidParams(method, "expires_at is in the past")
	}
	// Every predecessor or merged entry must be an active-shape fact of the same book: the write scope reaches no
	// other entry (and never a rule or a legacy fact without a Fact part).
	personal := false
	replace := ledgerIDs(p.ReplaceIDs)
	for _, id := range append([]string{e.Supersedes}, replace...) {
		if id == "" {
			continue
		}
		old, err := st.Entry(ctx, id)
		if errors.Is(err, ErrNotFound) {
			return assistantwire.EntriesWriteResult{}, &rpc.Error{Code: "not_found", Message: method + ": no entry " + id}
		}
		if err != nil {
			return assistantwire.EntriesWriteResult{}, err
		}
		if old.Type != proto.AssistantEntryTypeFact || old.Fact == nil || old.Fact.Book != cfg.Slug {
			return assistantwire.EntriesWriteResult{}, Denied(method, cfg.Slug)
		}
		personal = personal || id == e.Supersedes && old.Scope.Personal // a personal fact's successor stays personal
	}
	e.ID = proto.AssistantEntryID(RecordID("write", ext, p.IdempotencyKey))
	e.At = time.Time{}
	e.Scope = ScopeFor(cfg, e.Scope)
	e.Scope.Personal = e.Scope.Personal || personal
	// The hub decides the publisher: the authenticated extension id, agent trust. The request's own by/trust can
	// never claim the owner or another publisher, and an owner UI token has no factbook writer meaning.
	e.By = ext
	e.Trust = "agent"
	e.Source.UI = ""
	if session := strings.TrimSpace(p.CallerSession); session != "" {
		e.Source.Session = session
	}
	if err := ValidateEntry(e); err != nil {
		return assistantwire.EntriesWriteResult{}, invalidParams(method, err.Error())
	}
	out, err := st.WriteManaged(ctx, assistantwire.FactbookStoreWrite{
		Entry:          e,
		ReplaceIDs:     WireLedgerIDs(replace),
		ExpectedHeadID: assistantwire.LedgerEntryID(strings.TrimSpace(string(p.ExpectedHeadID))),
	})
	if err != nil {
		return assistantwire.EntriesWriteResult{}, WriteErr(method, err)
	}
	if out.Deduplicated && (out.Entry.Fact == nil || out.Entry.Fact.Book != cfg.Slug) {
		return assistantwire.EntriesWriteResult{}, &rpc.Error{Code: assistantwire.CodeConflict, Message: method + ": idempotency_key was used for another factbook"}
	}
	if !out.Deduplicated {
		h.EmitChange(ctx, assistantwire.AssistantEntriesChanged{ID: string(out.Entry.ID), RecordID: string(out.Entry.ID), Status: "active", Factbook: cfg.Slug, Personal: out.Entry.Scope.Personal})
		for _, id := range out.ReplacedIDs {
			h.EmitChange(ctx, assistantwire.AssistantEntriesChanged{ID: string(id), RecordID: RetirementID(string(out.Entry.ID), string(id)), Status: "superseded", Factbook: cfg.Slug, Personal: out.Entry.Scope.Personal})
		}
	}
	id := assistantwire.LedgerEntryID(out.Entry.ID)
	return assistantwire.EntriesWriteResult{Entry: out.Entry, ID: id, HeadID: id, ReplacedIDs: out.ReplacedIDs, Deduplicated: out.Deduplicated}, nil
}

// WithdrawEntry appends a superseded or wrong record for one fact of a managed factbook, under the same book, grant
// and self-write policy as a write. The reason is kept on the withdrawal record's text.
func WithdrawEntry(ctx context.Context, h Host, p assistantwire.EntriesWithdrawParams, target proto.AssistantEntry) (assistantwire.EntriesWithdrawResult, error) {
	const method = assistantwire.MethodAssistantEntriesWithdraw
	st := h.Store()
	reason := strings.TrimSpace(p.Reason)
	if len(reason) > MaxWithdrawReason {
		return assistantwire.EntriesWithdrawResult{}, invalidParams(method, "withdraw reason is too long")
	}
	cfg, ok := FindConfig(h.Configs(ctx), target.Fact.Book)
	if !ok {
		return assistantwire.EntriesWithdrawResult{}, Denied(method, target.Fact.Book)
	}
	ext, _ := assistantwire.EntriesWriter(ctx)
	if ext == "" || !SelfWriteAllowed(cfg, ext) {
		return assistantwire.EntriesWithdrawResult{}, Denied(method, cfg.Slug)
	}
	rec := target
	fact := *target.Fact
	if fact.VT != nil { // deep-copy the nested time block so the records never share the pointer
		vt := *fact.VT
		fact.VT = &vt
	}
	rec.Fact = &fact
	rec.Text = reason
	rec.ID = proto.AssistantEntryID(RecordID("withdraw", ext, p.IdempotencyKey))
	rec.Supersedes = string(target.ID)
	rec.Status = proto.AssistantEntryStatus(p.Status)
	rec.At = time.Time{}
	rec.ExpiresAt = time.Time{}
	rec.ExtID = ""
	rec.By = ext
	rec.Trust = "agent"
	rec.Source.UI = ""
	if session := strings.TrimSpace(p.CallerSession); session != "" {
		rec.Source.Session = session
	}
	if err := ValidateEntry(rec); err != nil {
		return assistantwire.EntriesWithdrawResult{}, invalidParams(method, err.Error())
	}
	out, err := st.WriteManaged(ctx, assistantwire.FactbookStoreWrite{
		Entry:          rec,
		ExpectedHeadID: assistantwire.LedgerEntryID(strings.TrimSpace(string(p.ExpectedHeadID))),
	})
	if err != nil {
		return assistantwire.EntriesWithdrawResult{}, WriteErr(method, err)
	}
	if out.Deduplicated && out.Entry.Supersedes != string(target.ID) {
		return assistantwire.EntriesWithdrawResult{}, &rpc.Error{Code: assistantwire.CodeConflict, Message: method + ": idempotency_key was used for another entry"}
	}
	if !out.Deduplicated {
		h.EmitChange(ctx, assistantwire.AssistantEntriesChanged{ID: string(target.ID), RecordID: string(out.Entry.ID), Status: string(p.Status), Factbook: cfg.Slug, Personal: out.Entry.Scope.Personal})
	}
	rid := assistantwire.LedgerEntryID(out.Entry.ID)
	return assistantwire.EntriesWithdrawResult{Entry: out.Entry, ID: rid, HeadID: rid}, nil
}

// ScopeFor is the scope a factbook's entries are stored with: the entry's own where it names one, else the
// factbook's, executor assistant by default. Personal is kept when either says so.
func ScopeFor(cfg assistantwire.FactbookConfig, in proto.AssistantEntryScope) proto.AssistantEntryScope {
	out := in
	if out.Executor == "" {
		out.Executor = cfg.Scope.Executor
	}
	if out.Executor == "" {
		out.Executor = "assistant"
	}
	if len(out.Machine) == 0 {
		out.Machine = slices.Clone(cfg.Scope.Machine)
	}
	if len(out.Project) == 0 {
		out.Project = slices.Clone(cfg.Scope.Project)
	}
	out.Personal = out.Personal || cfg.Scope.Personal
	return out
}

// Denied is the permission_denied answer for a fact write outside an established, self-write-enabled book. Its data
// keeps the same {scope} shape the rulebook denial uses so extension error handling stays uniform.
func Denied(method, book string) error {
	data, _ := json.Marshal(map[string]string{"scope": extwire.ScopeAssistantEntriesWrite})
	return &rpc.Error{Code: "permission_denied", Message: method + ": factbook " + book + " is not set up or does not allow extension self-writes (" + extwire.ScopeAssistantEntriesWrite + ")", Data: data}
}

// WriteErr codes a ledger failure for the extension: conflict with the current head, not_found, or a context error.
func WriteErr(method string, err error) error {
	var c *assistantwire.FactbookConflict
	switch {
	case errors.As(err, &c):
		data, _ := json.Marshal(assistantwire.EntriesConflict{CurrentHeadID: c.CurrentHeadID, ExistingID: c.ExistingID})
		return &rpc.Error{Code: assistantwire.CodeConflict, Message: method + ": " + c.Reason, Data: data}
	case errors.Is(err, ErrNotFound):
		return &rpc.Error{Code: "not_found", Message: method + ": " + err.Error()}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	return err
}

func invalidParams(method, message string) error {
	return &rpc.Error{Code: CodeInvalidParams, Message: method + ": " + message}
}

func ledgerIDs(in []assistantwire.LedgerEntryID) []string {
	out := make([]string, 0, len(in))
	for _, id := range in {
		out = append(out, strings.TrimSpace(string(id)))
	}
	return out
}

// WireLedgerIDs converts stored ids to the wire id type.
func WireLedgerIDs(in []string) []assistantwire.LedgerEntryID {
	out := make([]assistantwire.LedgerEntryID, 0, len(in))
	for _, id := range in {
		out = append(out, assistantwire.LedgerEntryID(id))
	}
	return out
}

// ValidateEntry normalizes and validates one entry through the shared ledger rules before the write so a refusal is
// the caller's invalid_params rather than a storage failure.
func ValidateEntry(e proto.AssistantEntry) error {
	db.NormalizeAssistantEntry(&e)
	return db.ValidateAssistantEntry(e)
}
