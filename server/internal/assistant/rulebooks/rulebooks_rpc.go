package rulebooks

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/factbooks"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The managed rulebook calls an extension makes (docs/assistant/rulebooks.md), relayed by the extension manager after
// it checked the extension's live grant (assistantwire.EntriesReader / EntriesWriter). The assistant holds the rest:
// only type rule entries of a rulebook the owner set up (no other memory), the writer (the owner on the extension's
// app screen, or a conversation of the rulebook's writer roles) and the atomic ledger write.

// entriesWriteRawEntry carries an entry's wire bytes untouched until the
// write boundary decodes them through AssistantEntry.UnmarshalJSONStrict.
// It is a named opaque type instead of a json.RawMessage struct field, which
// the wire-type ratchet counts as a raw-json weak type.
type entriesWriteRawEntry json.RawMessage

// UnmarshalJSON keeps the entry's bytes verbatim for the separate strict pass.
func (e *entriesWriteRawEntry) UnmarshalJSON(data []byte) error {
	*e = entriesWriteRawEntry(append([]byte(nil), data...))
	return nil
}

// entriesWriteRawParams is the strict-decoding shape of the entries.write
// envelope: Entry stays raw so AssistantEntry.UnmarshalJSONStrict can vet it on
// its own, because the outer decoder's DisallowUnknownFields cannot cross the
// custom UnmarshalJSON.
//
// keep in sync with assistantwire.EntriesWriteParams
type entriesWriteRawParams struct {
	Entry          entriesWriteRawEntry          `json:"entry"`
	OwnerUIToken   string                        `json:"owner_ui_token,omitempty"`
	CallerSession  string                        `json:"caller_session,omitempty"`
	ReplaceIDs     []assistantwire.LedgerEntryID `json:"replace_ids,omitempty"`
	ExpectedHeadID assistantwire.LedgerEntryID   `json:"expected_head_id,omitempty"`
	IdempotencyKey string                        `json:"idempotency_key,omitempty"`
}

// Request answers the managed rulebook calls; false for any other method.
func (c *Component) Request(ctx context.Context, method string, params json.RawMessage) (any, bool, error) {
	switch method {
	case assistantwire.MethodAssistantRulebooksList:
		var p assistantwire.RulebooksListParams
		if err := strictParams(method, params, &p); err != nil {
			return nil, true, err
		}
		if id := assistantwire.EntriesReader(ctx); id != "" {
			if allowed, _ := c.host.EntriesReadAccess(id); !allowed {
				return nil, true, rulebookDenied(method, extwire.ScopeAssistantEntriesRead)
			}
		}
		return assistantwire.RulebooksListResult{Rulebooks: c.LoadRulebooks(ctx), Factbooks: c.loadFactbooks(ctx)}, true, nil
	case assistantwire.MethodAssistantEntriesWrite:
		// The entry bytes are decoded apart from the envelope: the outer
		// decoder's DisallowUnknownFields cannot cross AssistantEntry's custom
		// UnmarshalJSON, so the entry gets its own strict decode and an unknown
		// field inside it fails the write instead of being silently dropped.
		var raw entriesWriteRawParams
		if err := strictParams(method, params, &raw); err != nil {
			return nil, true, err
		}
		p := assistantwire.EntriesWriteParams{
			OwnerUIToken:   raw.OwnerUIToken,
			CallerSession:  raw.CallerSession,
			ReplaceIDs:     raw.ReplaceIDs,
			ExpectedHeadID: raw.ExpectedHeadID,
			IdempotencyKey: raw.IdempotencyKey,
		}
		if len(raw.Entry) > 0 {
			if err := p.Entry.UnmarshalJSONStrict([]byte(raw.Entry)); err != nil {
				return nil, true, conversationsInvalid(method, err.Error())
			}
		}
		out, err := c.writeRulebookEntry(ctx, p, time.Now())
		return out, true, err
	case assistantwire.MethodAssistantEntriesWithdraw:
		var p assistantwire.EntriesWithdrawParams
		if err := strictParams(method, params, &p); err != nil {
			return nil, true, err
		}
		out, err := c.withdrawRulebookEntry(ctx, p)
		return out, true, err
	}
	return nil, false, nil
}

type managedEntriesStore interface {
	AssistantEntry(context.Context, string) (proto.AssistantEntry, error)
	WriteAssistantManagedEntry(context.Context, db.ManagedEntryWrite) (db.ManagedEntryWritten, error)
}

func (c *Component) managedEntriesDB() managedEntriesStore {
	st, _ := c.host.Store().(managedEntriesStore)
	return st
}

// rulebookWriter is who makes a managed write: the extension, and whether the owner made it on its app screen, or the
// conversation whose writer role the hub checked (session).
type rulebookWriter struct {
	extension string
	owner     bool
	session   string
}

// rulebookWriterFor checks that the write may be made to cfg: by the owner on the extension's app screen (the
// extension manager spent the owner token, and the rulebook takes writes from the app), or for a conversation of one
// of cfg's writer roles.
func (c *Component) rulebookWriterFor(ctx context.Context, method string, cfg assistantwire.RulebookConfig, callerSession string) (rulebookWriter, error) {
	ext, owner := assistantwire.EntriesWriter(ctx)
	if ext == "" {
		return rulebookWriter{}, rulebookDenied(method, extwire.ScopeAssistantEntriesWrite)
	}
	if owner && cfg.Writers.AppUI {
		return rulebookWriter{extension: ext, owner: true}, nil
	}
	if c.rulebookWriterRole(ctx, cfg, callerSession) {
		return rulebookWriter{extension: ext, session: strings.TrimSpace(callerSession)}, nil
	}
	return rulebookWriter{}, &rpc.Error{Code: "permission_denied", Message: method + ": rulebook " + cfg.Slug + " takes this write only from the owner on the app screen or a conversation of its writer roles"}
}

// rulebookWriterRole says whether conversation session (its id, or machine/id) holds one of cfg's writer roles: main is
// the main conversation; leader any leader; leader:<x> the leader whose conversation id or direction project is x.
func (c *Component) rulebookWriterRole(ctx context.Context, cfg assistantwire.RulebookConfig, session string) bool {
	session = strings.TrimSpace(session)
	if i := strings.LastIndex(session, "/"); i >= 0 {
		session = session[i+1:]
	}
	if session == "" {
		return false
	}
	main := c.host.MainConversation(ctx)
	leader := c.host.IsLeader(ctx, session)
	for _, role := range cfg.Writers.Roles {
		switch {
		case role == "main":
			if main != "" && session == main {
				return true
			}
		case role == "leader":
			if leader {
				return true
			}
		case strings.HasPrefix(role, "leader:") && leader:
			want := strings.TrimPrefix(role, "leader:")
			if want == session {
				return true
			}
			if p, _ := c.host.DirectionProject(ctx, session); p != "" && p == want {
				return true
			}
		}
	}
	return false
}

// WriterCheck says whether conversation holds one of the writer roles of the rulebook slug names, which the
// owner set up (assistantwire.MethodRulebookWriterCheck). The extension manager's write gate asks it before letting a
// connector action whose only effect is that rulebook's ledger run without a card; the write itself is checked again
// when the extension relays it (rulebookWriterFor). Fails closed.
func (c *Component) WriterCheck(ctx context.Context, slug, conversation string) bool {
	slug, conversation = strings.TrimSpace(slug), strings.TrimSpace(conversation)
	if slug == "" || conversation == "" {
		return false
	}
	cfg, ok := c.rulebook(ctx, slug)
	return ok && c.rulebookWriterRole(ctx, cfg, conversation)
}

// managedRule is the rulebook e belongs to, when it is a rule of a rulebook the owner set up (the write scope
// reaches no other entry).
func (c *Component) managedRule(ctx context.Context, method string, e proto.AssistantEntry) (assistantwire.RulebookConfig, error) {
	if e.Type != "rule" || e.Rule == nil || strings.TrimSpace(e.Rule.Rulebook) == "" {
		return assistantwire.RulebookConfig{}, rulebookDenied(method, extwire.ScopeAssistantEntriesWrite)
	}
	cfg, ok := c.rulebook(ctx, e.Rule.Rulebook)
	if !ok {
		return cfg, &rpc.Error{Code: "permission_denied", Message: method + ": rulebook " + e.Rule.Rulebook + " is not set up (assistant.rulebooks)"}
	}
	return cfg, nil
}

func (c *Component) writeRulebookEntry(ctx context.Context, p assistantwire.EntriesWriteParams, now time.Time) (assistantwire.EntriesWriteResult, error) {
	const method = assistantwire.MethodAssistantEntriesWrite
	st := c.managedEntriesDB()
	if st == nil {
		return assistantwire.EntriesWriteResult{}, errors.New("entries require the manager database")
	}
	e := p.Entry
	e.Type = proto.AssistantEntryType(strings.TrimSpace(string(e.Type)))
	e.Text = strings.TrimSpace(e.Text)
	// A typed fact part is the managed factbook path (factbooks_rpc.go); the rule path below keeps the rulebook
	// writer-role and owner-screen authorization unchanged.
	if e.Fact != nil {
		return c.writeFactbookEntry(ctx, p, now)
	}
	if e.Rule != nil {
		rule := *e.Rule
		rule.Rulebook, rule.Key, rule.Group = strings.TrimSpace(rule.Rulebook), strings.TrimSpace(rule.Key), strings.TrimSpace(rule.Group)
		e.Rule = &rule
	}
	cfg, err := c.managedRule(ctx, method, e)
	if err != nil {
		return assistantwire.EntriesWriteResult{}, err
	}
	w, err := c.rulebookWriterFor(ctx, method, cfg, p.CallerSession)
	if err != nil {
		return assistantwire.EntriesWriteResult{}, err
	}
	if e.Status == "" {
		e.Status = "active"
	}
	if e.Status != "active" {
		return assistantwire.EntriesWriteResult{}, conversationsInvalid(method, "a write is active; withdraw with assistant.entries.withdraw")
	}
	if e.Decision != nil {
		return assistantwire.EntriesWriteResult{}, conversationsInvalid(method, "a rule has no decision fields")
	}
	if !e.ExpiresAt.IsZero() && !e.ExpiresAt.After(now) {
		return assistantwire.EntriesWriteResult{}, conversationsInvalid(method, "expires_at is in the past")
	}
	personal := false
	replace := ledgerIDs(p.ReplaceIDs)
	for _, id := range append([]string{e.Supersedes}, replace...) {
		if id == "" {
			continue
		}
		old, err := st.AssistantEntry(ctx, id)
		if errors.Is(err, db.ErrEntryNotFound) {
			return assistantwire.EntriesWriteResult{}, &rpc.Error{Code: "not_found", Message: method + ": no entry " + id}
		}
		if err != nil {
			return assistantwire.EntriesWriteResult{}, err
		}
		if old.Type != "rule" || old.Rule == nil || old.Rule.Rulebook != cfg.Slug {
			return assistantwire.EntriesWriteResult{}, rulebookDenied(method, extwire.ScopeAssistantEntriesWrite)
		}
		personal = personal || id == e.Supersedes && old.Scope.Personal // a personal rule's successor stays personal
	}
	e.ID = proto.AssistantEntryID(rulebookRecordID("write", w.extension, p.IdempotencyKey))
	e.At = time.Time{}
	e.Scope = rulebookScope(cfg, e.Scope)
	e.Scope.Personal = e.Scope.Personal || personal
	c.stampRulebookWriter(&e, w, e.Text)
	if err := validManagedEntry(e); err != nil {
		return assistantwire.EntriesWriteResult{}, conversationsInvalid(method, err.Error())
	}
	out, err := st.WriteAssistantManagedEntry(ctx, db.ManagedEntryWrite{Entry: e, ReplaceIDs: replace, ExpectedHeadID: strings.TrimSpace(string(p.ExpectedHeadID))})
	if err != nil {
		return assistantwire.EntriesWriteResult{}, managedEntryWriteErr(method, err)
	}
	if out.Deduplicated && (out.Entry.Rule == nil || out.Entry.Rule.Rulebook != cfg.Slug) {
		return assistantwire.EntriesWriteResult{}, &rpc.Error{Code: assistantwire.CodeConflict, Message: method + ": idempotency_key was used for another rulebook"}
	}
	if !out.Deduplicated {
		c.rulebookChanged(string(out.Entry.ID), string(out.Entry.ID), "active", cfg.Slug, out.Entry.Scope.Personal)
		for _, id := range out.ReplacedIDs {
			c.rulebookChanged(id, db.RetirementID(string(out.Entry.ID), id), "superseded", cfg.Slug, out.Entry.Scope.Personal)
		}
	}
	id := assistantwire.LedgerEntryID(out.Entry.ID)
	return assistantwire.EntriesWriteResult{Entry: out.Entry, ID: id, HeadID: id, ReplacedIDs: wireLedgerIDs(out.ReplacedIDs), Deduplicated: out.Deduplicated}, nil
}

func (c *Component) withdrawRulebookEntry(ctx context.Context, p assistantwire.EntriesWithdrawParams) (assistantwire.EntriesWithdrawResult, error) {
	const method = assistantwire.MethodAssistantEntriesWithdraw
	st := c.managedEntriesDB()
	if st == nil {
		return assistantwire.EntriesWithdrawResult{}, errors.New("entries require the manager database")
	}
	id := strings.TrimSpace(string(p.ID))
	p.Status, p.Reason = assistantwire.EntryWithdrawStatus(strings.TrimSpace(string(p.Status))), strings.TrimSpace(p.Reason)
	if id == "" || p.Reason == "" || !p.Status.Valid() {
		return assistantwire.EntriesWithdrawResult{}, conversationsInvalid(method, "id, reason and status superseded or wrong are required")
	}
	target, err := st.AssistantEntry(ctx, id)
	if errors.Is(err, db.ErrEntryNotFound) {
		return assistantwire.EntriesWithdrawResult{}, &rpc.Error{Code: "not_found", Message: method + ": no entry " + id}
	}
	if err != nil {
		return assistantwire.EntriesWithdrawResult{}, err
	}
	// A managed factbook entry follows the fact withdrawal policy (factbooks_rpc.go); legacy type=fact entries
	// without a Fact part fall through to managedRule and are refused as before.
	if target.Fact != nil {
		return c.withdrawFactbookEntry(ctx, p, target)
	}
	cfg, err := c.managedRule(ctx, method, target)
	if err != nil {
		return assistantwire.EntriesWithdrawResult{}, err
	}
	w, err := c.rulebookWriterFor(ctx, method, cfg, p.CallerSession)
	if err != nil {
		return assistantwire.EntriesWithdrawResult{}, err
	}
	rule := *target.Rule
	rule.SupersedeNote = p.Reason
	rec := target
	rec.Rule = &rule
	rec.ID = proto.AssistantEntryID(rulebookRecordID("withdraw", w.extension, p.IdempotencyKey))
	rec.Supersedes = string(target.ID)
	rec.Status = proto.AssistantEntryStatus(p.Status)
	rec.At = time.Time{}
	rec.ExpiresAt = time.Time{}
	rec.ExtID = ""
	c.stampRulebookWriter(&rec, w, p.Reason)
	if err := validManagedEntry(rec); err != nil {
		return assistantwire.EntriesWithdrawResult{}, conversationsInvalid(method, err.Error())
	}
	out, err := st.WriteAssistantManagedEntry(ctx, db.ManagedEntryWrite{Entry: rec, ExpectedHeadID: strings.TrimSpace(string(p.ExpectedHeadID))})
	if err != nil {
		return assistantwire.EntriesWithdrawResult{}, managedEntryWriteErr(method, err)
	}
	if out.Deduplicated && out.Entry.Supersedes != string(target.ID) {
		return assistantwire.EntriesWithdrawResult{}, &rpc.Error{Code: assistantwire.CodeConflict, Message: method + ": idempotency_key was used for another entry"}
	}
	if !out.Deduplicated {
		c.rulebookChanged(string(target.ID), string(out.Entry.ID), string(p.Status), cfg.Slug, out.Entry.Scope.Personal)
	}
	rid := assistantwire.LedgerEntryID(out.Entry.ID)
	return assistantwire.EntriesWithdrawResult{Entry: out.Entry, ID: rid, HeadID: rid}, nil
}

// stampRulebookWriter sets who wrote e: the owner's own words on the extension's screen (user, verbatim, its source the
// screen), or the extension's curation (enkeep, agent trust) that can never claim the owner's.
func (c *Component) stampRulebookWriter(e *proto.AssistantEntry, w rulebookWriter, words string) {
	if w.owner {
		e.By, e.Trust = "user", "user_verbatim"
		e.Source = proto.AssistantEntrySource{UI: w.extension}
		e.Quote = words
		e.RelayedVia = []string{}
		return
	}
	e.By, e.Trust = "enkeep", "agent"
	e.Source.UI = ""
	if w.session != "" { // the conversation whose writer role the hub checked: who wrote it, kept with the entry
		e.Source.Session = w.session
	}
}

// rulebookScope is the scope a rulebook's entry is stored with: the entry's own where it names one, else the rulebook's,
// executor assistant by default. Personal is kept when either says so.
func rulebookScope(cfg assistantwire.RulebookConfig, in proto.AssistantEntryScope) proto.AssistantEntryScope {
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

// rulebookRecordID is a new rulebook entry's id: derived from the writing extension and its idempotency key, so a
// repeat finds the first write; random without a key.
func rulebookRecordID(kind, extension, key string) string {
	return managedRecordID("rulebook", kind, extension, key)
}

// managedRecordID is a new managed-book entry's id: derived from the book family (rulebook or factbook), the
// operation kind, the writing extension and its idempotency key, so a repeat finds the first write; random without a
// key. Distinct family/kind prefixes keep rule and fact idempotency namespaces apart.
func managedRecordID(family, kind, extension, key string) string {
	if key = strings.TrimSpace(key); key != "" {
		return entrySourceID(family, kind, extension, key)
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "entry_" + hex.EncodeToString(b)
}

// rulebookChanged tells subscribed extensions that entry id changed (record is the appended entry).
func (c *Component) rulebookChanged(id, record, status, rulebook string, personal bool) {
	c.rulebookViewChanged(rulebook) // its copy on a computer follows, debounced (rulebook_materialize.go)
	if err := c.host.EntriesChanged(assistantwire.AssistantEntriesChanged{ID: id, RecordID: record, Status: status, Rulebook: rulebook, Personal: personal}); err != nil {
		c.host.Logf("entries: change notification could not be delivered")
	}
}

func rulebookDenied(method, scope string) error {
	data, _ := json.Marshal(map[string]string{"scope": scope})
	return &rpc.Error{Code: "permission_denied", Message: method + " is limited to rules of a managed rulebook (" + scope + ")", Data: data}
}

// managedEntryWriteErr codes a ledger failure for the extension: conflict with the current head, not_found, or
// invalid_params for an entry the ledger refuses.
func managedEntryWriteErr(method string, err error) error {
	var c *db.EntryConflictError
	switch {
	case errors.As(err, &c):
		data, _ := json.Marshal(assistantwire.EntriesConflict{CurrentHeadID: assistantwire.LedgerEntryID(c.CurrentHeadID), ExistingID: assistantwire.LedgerEntryID(c.ExistingID)})
		return &rpc.Error{Code: assistantwire.CodeConflict, Message: method + ": " + c.Reason, Data: data}
	case errors.Is(err, db.ErrEntryNotFound):
		return &rpc.Error{Code: "not_found", Message: method + ": " + err.Error()}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	return err
}

// validManagedEntry is the ledger's own check of e, made before the write so a refusal is the caller's invalid_params.
func validManagedEntry(e proto.AssistantEntry) error {
	db.NormalizeAssistantEntry(&e)
	return db.ValidateAssistantEntry(e)
}

func ledgerIDs(in []assistantwire.LedgerEntryID) []string {
	out := make([]string, 0, len(in))
	for _, id := range in {
		out = append(out, strings.TrimSpace(string(id)))
	}
	return out
}

func wireLedgerIDs(in []string) []assistantwire.LedgerEntryID {
	out := make([]assistantwire.LedgerEntryID, 0, len(in))
	for _, id := range in {
		out = append(out, assistantwire.LedgerEntryID(id))
	}
	return out
}

// --- Managed factbook thin wiring (component package internal/assistant/factbooks) ---
//
// The factbooks component owns the authorization matrix and write/withdraw orchestration. This package keeps only
// these dispatch methods and the Host adapter that bridges the settings, the db ledger store and the change-event bus
// to the component's seams.

// factbookHost adapts *Component to factbooks.Host.
type factbookHost struct{ s *Component }

func (h factbookHost) Configs(ctx context.Context) []assistantwire.FactbookConfig {
	return h.s.loadFactbooks(ctx)
}

func (h factbookHost) Store() factbooks.Store {
	return factbookStoreAdapter{st: h.s.managedEntriesDB()}
}

func (h factbookHost) EmitChange(_ context.Context, ev assistantwire.AssistantEntriesChanged) {
	if err := h.s.host.EntriesChanged(ev); err != nil {
		h.s.host.Logf("entries: change notification could not be delivered")
	}
}

// factbookStoreAdapter maps the managed-store interface and db error types to the component's seam.
type factbookStoreAdapter struct{ st managedEntriesStore }

func (a factbookStoreAdapter) Entry(ctx context.Context, id string) (proto.AssistantEntry, error) {
	e, err := a.st.AssistantEntry(ctx, id)
	if errors.Is(err, db.ErrEntryNotFound) {
		return e, factbooks.ErrNotFound
	}
	return e, err
}

func (a factbookStoreAdapter) WriteManaged(ctx context.Context, w assistantwire.FactbookStoreWrite) (assistantwire.FactbookStoreWritten, error) {
	out, err := a.st.WriteAssistantManagedEntry(ctx, db.ManagedEntryWrite{
		Entry:          w.Entry,
		ReplaceIDs:     ledgerIDs(w.ReplaceIDs),
		ExpectedHeadID: strings.TrimSpace(string(w.ExpectedHeadID)),
	})
	if err != nil {
		var c *db.EntryConflictError
		if errors.As(err, &c) {
			return assistantwire.FactbookStoreWritten{}, &assistantwire.FactbookConflict{
				CurrentHeadID: assistantwire.LedgerEntryID(c.CurrentHeadID),
				ExistingID:    assistantwire.LedgerEntryID(c.ExistingID),
				Reason:        c.Reason,
			}
		}
		if errors.Is(err, db.ErrEntryNotFound) {
			return assistantwire.FactbookStoreWritten{}, factbooks.ErrNotFound
		}
		return assistantwire.FactbookStoreWritten{}, err
	}
	return assistantwire.FactbookStoreWritten{Entry: out.Entry, ReplacedIDs: wireLedgerIDs(out.ReplacedIDs), Deduplicated: out.Deduplicated}, nil
}

// writeFactbookEntry is the dispatch entry for assistant.entries.write fact entries; the orchestration lives in
// the factbooks component.
func (c *Component) writeFactbookEntry(ctx context.Context, p assistantwire.EntriesWriteParams, now time.Time) (assistantwire.EntriesWriteResult, error) {
	if c.managedEntriesDB() == nil {
		return assistantwire.EntriesWriteResult{}, errors.New("entries require the manager database")
	}
	return factbooks.WriteEntry(ctx, factbookHost{s: c}, p, now)
}

// withdrawFactbookEntry is the dispatch entry for assistant.entries.withdraw fact entries.
func (c *Component) withdrawFactbookEntry(ctx context.Context, p assistantwire.EntriesWithdrawParams, target proto.AssistantEntry) (assistantwire.EntriesWithdrawResult, error) {
	if c.managedEntriesDB() == nil {
		return assistantwire.EntriesWithdrawResult{}, errors.New("entries require the manager database")
	}
	return factbooks.WithdrawEntry(ctx, factbookHost{s: c}, p, target)
}
