package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/proto"
)

// Managed book writes (docs/assistant/rulebooks.md, docs/assistant/factbooks.md): one atomic append under the ledger's
// advisory lock that also holds the optimistic head check, the one-active-entry-per-rule-key rule (rulebooks only) and
// the retirement of merged entries. The same transaction serves managed rulebook entries (type rule, Rule part, tag
// rulebook:<slug>) and managed factbook entries (type fact, Fact part, tag factbook:<book>); nothing here needs a new
// column: the entries stay in assistant_entries.body.

// EntryConflictError is a managed write that lost a race or broke the one-active-entry-per-key rule (HTTP/RPC 409).
// CurrentHeadID is the newest entry of the chain the caller expected to extend; ExistingID the active entry that
// already holds the key.
type EntryConflictError struct {
	CurrentHeadID string
	ExistingID    string
	Reason        string
}

func (e *EntryConflictError) Error() string {
	return "ledger conflict: " + e.Reason
}

// ManagedEntryWrite is one managed book write: Entry is appended; each of ReplaceIDs (active entries Entry merges) gets
// a superseded record in the same transaction; ExpectedHeadID, when set, must still be the newest entry of its chain.
// The managed book (rulebook slug or factbook slug) is derived from Entry's structured part.
type ManagedEntryWrite struct {
	Entry          proto.AssistantEntry
	ReplaceIDs     []string
	ExpectedHeadID string
}

// ManagedEntryWritten is what a managed write stored. Deduplicated: Entry.ID was already stored (an idempotent replay),
// nothing was written and Entry is the stored one.
type ManagedEntryWritten struct {
	Entry        proto.AssistantEntry
	ReplacedIDs  []string
	Deduplicated bool
}

// managedBook names the managed book an entry belongs to: its kind ("rule" or "fact") and slug. An entry without a
// managed structured part is not a managed-book write.
func managedBook(e proto.AssistantEntry) (kind, slug string, ok bool) {
	switch {
	case e.Rule != nil && e.Rule.Rulebook != "":
		return "rule", e.Rule.Rulebook, true
	case e.Fact != nil && e.Fact.Book != "":
		return "fact", e.Fact.Book, true
	default:
		return "", "", false
	}
}

// RetirementID is the id of the superseded record that retires replaced on behalf of the write by: stable, so a
// replayed write never retires twice.
func RetirementID(by, replaced string) string {
	b, _ := json.Marshal([]string{"retire", by, replaced})
	sum := sha256.Sum256(b)
	return "entry_" + hex.EncodeToString(sum[:16])
}

// maxChain bounds how far a head lookup follows successors.
const maxChain = 256

// WriteAssistantManagedEntry appends a managed rulebook or factbook entry atomically (see ManagedEntryWrite).
func (d *DB) WriteAssistantManagedEntry(ctx context.Context, w ManagedEntryWrite) (ManagedEntryWritten, error) {
	e := w.Entry
	NormalizeAssistantEntry(&e)
	if err := ValidateAssistantEntry(e); err != nil {
		return ManagedEntryWritten{Entry: e}, err
	}
	bookKind, bookSlug, ok := managedBook(e)
	if !ok {
		return ManagedEntryWritten{Entry: e}, errors.New("a managed write requires a rule or fact entry")
	}
	var replace []string
	for _, id := range w.ReplaceIDs {
		if id != "" && id != e.Supersedes && !slices.Contains(replace, id) {
			replace = append(replace, id)
		}
	}
	out := ManagedEntryWritten{Entry: e, ReplacedIDs: []string{}}
	err := d.Transaction(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('assistant_entries'))`); err != nil {
			return err
		}
		// An idempotent replay: the id was derived from the same key, so the stored entry is the answer.
		if prev, found, err := entryIn(ctx, tx, string(e.ID)); err != nil {
			return err
		} else if found {
			out = ManagedEntryWritten{Entry: prev, ReplacedIDs: []string{}, Deduplicated: true}
			for _, id := range replace {
				if _, done, err := entryIn(ctx, tx, RetirementID(string(e.ID), id)); err != nil {
					return err
				} else if done {
					out.ReplacedIDs = append(out.ReplacedIDs, id)
				}
			}
			return nil
		}
		if w.ExpectedHeadID != "" {
			head, err := chainHead(ctx, tx, w.ExpectedHeadID)
			if err != nil {
				return err
			}
			if head != w.ExpectedHeadID {
				return &EntryConflictError{CurrentHeadID: head, Reason: "the entry was changed since it was read"}
			}
		}
		if e.Supersedes != "" {
			target, found, err := entryIn(ctx, tx, e.Supersedes)
			if err != nil {
				return err
			}
			if !found {
				return ErrEntryNotFound
			}
			if target.Scope.Personal && !e.Scope.Personal {
				return errors.New("a personal entry requires a personal successor")
			}
			if head, err := chainHead(ctx, tx, e.Supersedes); err != nil {
				return err
			} else if head != e.Supersedes {
				return &EntryConflictError{CurrentHeadID: head, Reason: "the entry already has a successor"}
			}
		}
		retire := make([]proto.AssistantEntry, 0, len(replace))
		for _, id := range replace {
			old, found, err := entryIn(ctx, tx, id)
			if err != nil {
				return err
			}
			if !found {
				return ErrEntryNotFound
			}
			oldKind, oldSlug, oldOK := managedBook(old)
			if !oldOK || oldKind != bookKind || oldSlug != bookSlug {
				return errors.New("a replaced entry must belong to the same managed book")
			}
			if head, err := chainHead(ctx, tx, id); err != nil {
				return err
			} else if head != id {
				return &EntryConflictError{CurrentHeadID: head, ExistingID: id, Reason: "a replaced entry already has a successor"}
			}
			retire = append(retire, retirement(e, old))
		}
		// The one-active-entry-per-stable-key rule is specific to rulebooks; factbooks keep the extension's event
		// union semantics and deduplicate through the write idempotency key / event fingerprint instead.
		if bookKind == "rule" && e.Status == "active" && e.Rule != nil && e.Rule.Key != "" {
			skip := append([]string{e.Supersedes}, replace...)
			existing, err := activeRuleKey(ctx, tx, bookSlug, e.Rule.Key, skip)
			if err != nil {
				return err
			}
			if existing != "" {
				return &EntryConflictError{CurrentHeadID: existing, ExistingID: existing, Reason: fmt.Sprintf("rule key %q already has an active entry", e.Rule.Key)}
			}
		}
		for _, r := range append([]proto.AssistantEntry{e}, retire...) {
			stored, err := insertEntry(ctx, tx, r)
			if err != nil {
				return err
			}
			if r.ID == e.ID {
				out.Entry = stored
			} else {
				out.ReplacedIDs = append(out.ReplacedIDs, r.Supersedes)
			}
		}
		return nil
	})
	return out, err
}

// retirement is the superseded record a managed write appends for an entry it merged. It keeps the predecessor's
// structured part (rule or fact) and type so the retirement stays inside the same managed book.
func retirement(by, old proto.AssistantEntry) proto.AssistantEntry {
	r := proto.AssistantEntry{
		OriginSpace: old.OriginSpace, Category: old.Category,
		ID:   proto.AssistantEntryID(RetirementID(string(by.ID), string(old.ID))),
		Type: old.Type,
		Text: "Merged into " + string(by.ID), Quote: by.Quote, Source: by.Source, RelayedVia: []string{}, Scope: old.Scope,
		Supersedes: string(old.ID), Trust: by.Trust, Status: "superseded", By: by.By, Tag: old.Tag,
	}
	if old.Rule != nil {
		rule := *old.Rule
		r.Rule = &rule
	}
	if old.Fact != nil {
		fact := *old.Fact
		if fact.VT != nil {
			vt := *fact.VT
			fact.VT = &vt
		}
		r.Fact = &fact
	}
	if r.By == "user" && r.Quote == "" {
		r.Quote = by.Text
	}
	NormalizeAssistantEntry(&r)
	return r
}

func entryIn(ctx context.Context, tx pgx.Tx, id string) (proto.AssistantEntry, bool, error) {
	var b []byte
	var e proto.AssistantEntry
	err := tx.QueryRow(ctx, `SELECT body FROM assistant_entries WHERE id=$1`, id).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return e, false, nil
	}
	if err != nil {
		return e, false, err
	}
	return e, true, json.Unmarshal(b, &e)
}

// chainHead follows successors from id to the newest entry of its chain (id itself when nothing supersedes it).
func chainHead(ctx context.Context, tx pgx.Tx, id string) (string, error) {
	head := id
	for range maxChain {
		var next string
		err := tx.QueryRow(ctx, `SELECT id FROM assistant_entries WHERE supersedes=$1`, head).Scan(&next)
		if errors.Is(err, pgx.ErrNoRows) {
			return head, nil
		}
		if err != nil {
			return "", err
		}
		head = next
	}
	return head, nil
}

// activeRuleKey is an active entry (own status active, not superseded or marked wrong, not expired) of rulebook with
// key, other than the ids in skip; "" when there is none.
func activeRuleKey(ctx context.Context, tx pgx.Tx, rulebook, key string, skip []string) (string, error) {
	skipJSON, _ := json.Marshal(slices.DeleteFunc(slices.Clone(skip), func(s string) bool { return s == "" }))
	var id string
	err := tx.QueryRow(ctx, `SELECT e.id FROM assistant_entries e
 WHERE e.body @> jsonb_build_object('type','rule','status','active','rule',jsonb_build_object('rulebook',$1::text,'key',$2::text))
 AND NOT EXISTS (SELECT 1 FROM assistant_entries n WHERE n.supersedes=e.id)
 AND (NULLIF(e.body->>'expires_at','') IS NULL OR (e.body->>'expires_at')::timestamptz > clock_timestamp())
 AND NOT ($3::jsonb ? e.id)
 ORDER BY e.at, e.id LIMIT 1`, rulebook, key, string(skipJSON)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// insertEntry stamps e with the ledger's next publication time and inserts it; the caller holds the advisory lock.
func insertEntry(ctx context.Context, tx pgx.Tx, e proto.AssistantEntry) (proto.AssistantEntry, error) {
	if err := tx.QueryRow(ctx, `SELECT GREATEST(clock_timestamp(),COALESCE(MAX(at)+interval '1 microsecond', '-infinity'::timestamptz)) FROM assistant_entries`).Scan(&e.At); err != nil {
		return e, err
	}
	e.At = e.At.UTC()
	b, err := json.Marshal(e)
	if err != nil {
		return e, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO assistant_entries(id,at,supersedes,body) VALUES($1,$2,NULLIF($3,''),$4)`, e.ID, e.At, e.Supersedes, b)
	if err != nil {
		return e, err
	}
	return e, recordEntryBehavior(ctx, tx, e)
}
