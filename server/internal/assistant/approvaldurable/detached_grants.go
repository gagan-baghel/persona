package approvaldurable

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/commandgate"
	"github.com/nwverse/persona/server/internal/proto"
)

// A detached command approval does not make the manager a second shell. Its
// only continuation is a durable, one-time grant for the exact call the node
// already classified. The originating conversation retries that call after the
// result message arrives, and the node executes it through its ordinary hook.

// DetachedGrantSetting is the settings key the detached continuation grant book
// is persisted under. It is a wire value: the key never changes.
const DetachedGrantSetting = "assistant.detached_approval_grants"

var (
	detachedGrantTTL  = 24 * time.Hour
	detachedGrantKeep = 128
)

// detachedGrant is one unused approval continuation for an interaction id. Its
// fields stay exported so the persisted JSON keeps its wire names; the type
// itself is unexported, so it is not an exported-field record.
type detachedGrant struct {
	Fingerprint       string                    `json:"fingerprint"`
	EditedFingerprint string                    `json:"edited_fingerprint,omitempty"`
	EditedText        string                    `json:"edited_text,omitempty"`
	EditedFrom        string                    `json:"edited_from,omitempty"`
	EditReason        proto.VoiceLintEditReason `json:"edit_reason,omitempty"`
	CreatedAt         time.Time                 `json:"created_at"`
	ExpiresAt         time.Time                 `json:"expires_at"`
}

// DetachedGrantBook is the durable, one-time continuation grants keyed by the
// authoritative interaction id. Every field is unexported: the root reaches the
// book only through its behavior, and the mutex stays shared with the result
// delivery handoff (Lock/Unlock).
type DetachedGrantBook struct {
	mu     sync.Mutex
	loaded bool
	grants map[string]detachedGrant // authoritative interaction id -> one unused approval
}

// detachedGrantStore is the two settings reads/writes the book needs. The root's
// platform.Store satisfies it; it is deliberately narrower than the whole store.
type detachedGrantStore interface {
	Setting(ctx context.Context, key string, out any) (bool, error)
	PutSetting(ctx context.Context, key string, v any) error
}

// Lock serializes grant consumption with the approval result handoff. Callers
// that read or rewrite the book across a handoff hold it with Unlock.
func (b *DetachedGrantBook) Lock() { b.mu.Lock() }

// Unlock releases the book lock.
func (b *DetachedGrantBook) Unlock() { b.mu.Unlock() }

func (b *DetachedGrantBook) loadLocked(ctx context.Context, st detachedGrantStore) error {
	if b.loaded {
		return nil
	}
	var grants map[string]detachedGrant
	if st != nil {
		if _, err := st.Setting(ctx, DetachedGrantSetting, &grants); err != nil {
			return fmt.Errorf("read detached approval grants: %w", err)
		}
	}
	if grants == nil {
		grants = map[string]detachedGrant{}
	}
	b.grants, b.loaded = grants, true
	return nil
}

func (b *DetachedGrantBook) saveLocked(ctx context.Context, st detachedGrantStore, grants map[string]detachedGrant) error {
	if st != nil {
		return st.PutSetting(ctx, DetachedGrantSetting, grants)
	}
	return nil
}

// Put persists the grant before the approved result is journalled. A repeated
// Apply of the same card is idempotent; a different grant under the same card
// id is refused rather than replacing an unused owner decision.
func (b *DetachedGrantBook) Put(ctx context.Context, st detachedGrantStore, ix proto.Interaction, r proto.Resolution) error {
	fingerprint, err := commandgate.Fingerprint(ix)
	if err != nil {
		return err
	}
	editedFingerprint := ""
	editedFrom := ""
	if r.EditedText != "" && ix.EditableText != "" {
		if _, canonEdited, ok := commandgate.EditedToolInput(ix.ToolInput, ix.EditableText, r.EditedText); ok {
			if fp, err := commandgate.FingerprintWithInput(ix, canonEdited); err == nil && fp != "" {
				editedFingerprint = fp
			}
		}
		if r.EditedText != ix.EditableText {
			editedFrom = ix.EditableText
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.loadLocked(ctx, st); err != nil {
		return err
	}
	if old, ok := b.grants[ix.ID]; ok {
		sameEditedFP := old.EditedFingerprint == editedFingerprint ||
			old.EditedFingerprint == "" && old.EditedFrom == "" ||
			old.EditedFingerprint != "" && editedFingerprint != "" && commandgate.FingerprintMatches(old.EditedFingerprint, editedFingerprint)
		if commandgate.FingerprintMatches(old.Fingerprint, fingerprint) && old.EditedText == r.EditedText && old.EditReason == r.EditReason && sameEditedFP {
			return nil
		}
		return errors.New("the approval already has a different continuation grant")
	}
	now := time.Now().UTC()
	grants := maps.Clone(b.grants)
	for id, grant := range grants {
		if !grant.ExpiresAt.After(now) {
			delete(grants, id)
		}
	}
	for len(grants) >= detachedGrantKeep {
		oldest := ""
		for id, grant := range grants {
			if oldest == "" || grant.CreatedAt.Before(grants[oldest].CreatedAt) {
				oldest = id
			}
		}
		delete(grants, oldest)
	}
	grants[ix.ID] = detachedGrant{
		Fingerprint:       fingerprint,
		EditedFingerprint: editedFingerprint,
		EditedText:        r.EditedText,
		EditedFrom:        editedFrom,
		EditReason:        r.EditReason,
		CreatedAt:         now,
		ExpiresAt:         now.Add(detachedGrantTTL),
	}
	if err := b.saveLocked(ctx, st, grants); err != nil {
		return fmt.Errorf("save detached approval grant: %w", err)
	}
	b.grants = grants
	return nil
}

// DetachedJournalLookup reads the candidate grant's own approval journal record
// (the root owns the journal). It returns the fields the book decides on and
// whether a record was found.
type DetachedJournalLookup func(ctx context.Context, id, fingerprint string, createdAt time.Time) (status, result string, finalized, found bool, err error)

// DetachedInlineRetire removes the just-consumed inline result from the journal
// and the relay queue; matchContinuation tests a queued relay message against
// the consumed grant.
type DetachedInlineRetire func(ctx context.Context, sessionID, id string, matchContinuation func(digest string, cutoff time.Time) bool)

// Consume removes and persists one matching grant before allowing the retry. If
// that write fails, the in-memory grant remains and the command is not allowed;
// a later attempt cannot execute twice on a partially consumed approval. A
// changed input or a second retry creates no Allow.
func (b *DetachedGrantBook) Consume(
	ctx context.Context,
	st detachedGrantStore,
	ix proto.Interaction,
	lookupJournal DetachedJournalLookup,
	retireInline DetachedInlineRetire,
) (proto.Resolution, bool, error) {
	fingerprint, err := commandgate.Fingerprint(ix)
	if err != nil {
		return proto.Resolution{}, false, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.loadLocked(ctx, st); err != nil {
		return proto.Resolution{}, false, err
	}
	ids := slices.SortedFunc(maps.Keys(b.grants), func(i, j string) int {
		return cmp.Or(b.grants[i].CreatedAt.Compare(b.grants[j].CreatedAt), cmp.Compare(i, j))
	})
	now := time.Now().UTC()
	var (
		candComputed    bool
		candFingerprint string
	)
	for _, id := range ids {
		if ix.ContinueApprovalID != "" && string(ix.ContinueApprovalID) != id {
			continue
		}
		grant := b.grants[id]
		if !grant.ExpiresAt.After(now) {
			continue
		}
		matchedOriginal := commandgate.FingerprintMatches(grant.Fingerprint, fingerprint)
		matchedEdited := false
		if !matchedOriginal && grant.EditedFingerprint != "" {
			if !candComputed {
				candComputed = true
				if canonInput, ok := commandgate.CanonicalEditedCandidate(ix.ToolInput); ok {
					if fp, err := commandgate.FingerprintWithInput(ix, canonInput); err == nil {
						candFingerprint = fp
					}
				}
			}
			if candFingerprint != "" {
				matchedEdited = commandgate.FingerprintMatches(grant.EditedFingerprint, candFingerprint)
			}
		}
		if !matchedOriginal && !matchedEdited {
			continue
		}
		// A normal retry has a fresh interaction ID. Check the candidate grant's
		// own journal, not the new request's ID, before allowing its exact call.
		status, result, finalized, journaled, err := lookupJournal(ctx, id, grant.Fingerprint, grant.CreatedAt)
		if err != nil {
			return proto.Resolution{}, false, fmt.Errorf("check detached approval journal: %w", err)
		}
		if journaled && (status != "approved" || result == "") {
			return proto.Resolution{Dismiss: true, ApprovalID: id,
				Message: "This approval did not complete with an approved outcome; its continuation cannot execute."}, true, nil
		}
		inline := ix.ContinueApprovalID != ""
		if inline && journaled && !finalized {
			// Recovery still needs this record to close the original interaction.
			return proto.Resolution{Dismiss: true, ApprovalID: id}, true, nil
		}
		grants := maps.Clone(b.grants)
		delete(grants, id)
		if err := b.saveLocked(ctx, st, grants); err != nil {
			return proto.Resolution{}, false, fmt.Errorf("consume detached approval grant: %w", err)
		}
		b.grants = grants
		if inline {
			retireInline(ctx, ix.SessionID, id, func(digest string, cutoff time.Time) bool {
				return grant.matchesContinuation(digest, cutoff)
			})
		}
		allow := true
		res := proto.Resolution{
			Allow:      &allow,
			ApprovalID: id,
			EditedText: grant.EditedText,
			EditReason: grant.EditReason,
			Message:    "Allowed once by the earlier approval of this exact call.",
		}
		if matchedEdited {
			res.EditedFrom = grant.EditedFrom
		}
		return res, true, nil
	}
	return proto.Resolution{}, false, nil
}

// DetachedGrantMatchesJournal reports whether a grant and its older journal
// entry describe the same stored call. Older entries have only an update-time
// cutoff; the original node can replay with a fresh display timestamp, so the
// grant's creation time of its exact stored call is the conservative boundary.
func DetachedGrantMatchesJournal(grantFingerprint string, grantCreatedAt time.Time, entryFingerprint string, entryUpdatedAt time.Time, entryStatus string) bool {
	if entryFingerprint == "" {
		if !grantCreatedAt.After(entryUpdatedAt) {
			return true
		}
		switch entryStatus {
		case "denied", "expired", "cancelled", "covered":
			return false
		default:
			return true
		}
	}
	digest, ok := commandgate.StoredFingerprintDigest(grantFingerprint)
	return ok && digest == entryFingerprint
}

// Revoke makes an interrupted or otherwise unsuccessful approval unusable. It
// re-reads the durable book on every attempt so a previous failed delete is
// really retried, not hidden by the in-memory cache. A newer occurrence may
// reuse the interaction ID with a different call fingerprint; an older
// journal must not revoke that newer grant. Legacy denied/expired/cancelled or
// covered entries cannot have created a grant after their last update, while a
// failed or unfinished entry still fails closed across the whole ID.
//
// matches decides whether a candidate grant (its fingerprint and creation time)
// is the same occurrence as the root journal entry the caller holds.
func (b *DetachedGrantBook) Revoke(ctx context.Context, st detachedGrantStore, id string, matches func(fingerprint string, createdAt time.Time) bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	var grants map[string]detachedGrant
	if st != nil {
		if _, err := st.Setting(ctx, DetachedGrantSetting, &grants); err != nil {
			if b.loaded {
				if grant, ok := b.grants[id]; ok && matches(grant.Fingerprint, grant.CreatedAt) {
					delete(b.grants, id)
				}
			}
			return fmt.Errorf("read detached approval grant for revocation: %w", err)
		}
	} else {
		if err := b.loadLocked(ctx, st); err != nil {
			return err
		}
		grants = maps.Clone(b.grants)
	}
	if grants == nil {
		grants = map[string]detachedGrant{}
	}
	grant, ok := grants[id]
	if !ok {
		if b.loaded {
			delete(b.grants, id)
		}
		return nil
	}
	if !matches(grant.Fingerprint, grant.CreatedAt) {
		return nil
	}
	delete(grants, id)
	if err := b.saveLocked(ctx, st, grants); err != nil {
		if b.loaded {
			if cached, exists := b.grants[id]; exists && matches(cached.Fingerprint, cached.CreatedAt) {
				delete(b.grants, id)
			}
		}
		return fmt.Errorf("revoke detached approval grant: %w", err)
	}
	if b.loaded {
		if cached, exists := b.grants[id]; exists && matches(cached.Fingerprint, cached.CreatedAt) {
			delete(b.grants, id)
		}
	}
	return nil
}

// ContinuationPendingLocked reports whether the exact retry is still available.
// The caller holds b.mu across the result handoff too, so a matching call either
// consumes first (and the message becomes a no-retry notice) or the continuation
// reaches the conversation first. New relays carry the journal's canonical
// digest; legacy relays use their result timestamp as a conservative cutoff
// instead of accepting any grant that later reused the ID.
func (b *DetachedGrantBook) ContinuationPendingLocked(ctx context.Context, st detachedGrantStore, id, digest string, cutoff time.Time) (bool, error) {
	if err := b.loadLocked(ctx, st); err != nil {
		return false, err
	}
	grant, ok := b.grants[id]
	return ok && grant.ExpiresAt.After(time.Now()) && grant.matchesContinuation(digest, cutoff), nil
}

func (g detachedGrant) matchesContinuation(digest string, cutoff time.Time) bool {
	if digest != "" {
		candidate, ok := commandgate.StoredFingerprintDigest(g.Fingerprint)
		return ok && candidate == digest
	}
	return !cutoff.IsZero() && !g.CreatedAt.After(cutoff)
}

// Has loads the book and reports whether id has an unused grant.
func (b *DetachedGrantBook) Has(ctx context.Context, st detachedGrantStore, id string) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.loadLocked(ctx, st); err != nil {
		return false, err
	}
	_, ok := b.grants[id]
	return ok, nil
}

// Contains reports whether the in-memory book currently holds id. It does not
// load from the store; callers that need the durable state use Has. It serves
// the root package's white-box assertions after a Service operation.
func (b *DetachedGrantBook) Contains(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.grants[id]
	return ok
}

// EditedFingerprint returns the stored edited-input fingerprint for id ("" when
// absent or unset). It serves the root package's white-box assertions.
func (b *DetachedGrantBook) EditedFingerprint(id string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.grants[id].EditedFingerprint
}
