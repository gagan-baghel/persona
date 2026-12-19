package ownercard

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Owner-action approvals are exact, one-shot capabilities for operations the
// hub itself prepared. They are deliberately separate from standing
// authorizations and from the detached command continuation book.
const (
	ActionBookKey            = "assistant.owner_action_approvals"
	ownerActionSchemaVersion = 1
	ActionPending            = "pending"
	ActionGranted            = "granted"
	ActionDenied             = "denied"
	ownerActionCancelled     = "cancelled"
	ActionConsumed           = "consumed"
	ActionStopped            = "stopped"

	ownerActionMaxItems    = 20
	ownerActionMaxBatch    = 1 << 20
	ownerActionMaxActive   = 128
	ownerActionTerminalFor = 30 * 24 * time.Hour
	ownerActionCASRetries  = 64
)

var (
	ErrOwnerActionProof    = errors.New("owner-action approval proof is not valid for this target")
	ErrOwnerActionConflict = errors.New("owner-action approvals changed concurrently; try again")
)

type ActionStore interface {
	Setting(context.Context, string, any) (bool, error)
	CompareSetting(context.Context, string, int64, any) (bool, error)
}

type ActionBook struct {
	store ActionStore
}

func NewActionBook(store any) (*ActionBook, bool) {
	cas, ok := store.(ActionStore)
	if !ok || store == nil {
		return nil, false
	}
	return &ActionBook{store: cas}, true
}

type ActionDocument struct {
	Revision  int64                          `json:"revision"`
	Version   int                            `json:"version"`
	Batches   []ActionBatch                  `json:"batches,omitempty"`
	Decisions map[string]ownerActionDecision `json:"decisions,omitempty"`
}

type ActionBatch struct {
	ID         string       `json:"id"`
	Version    int          `json:"version"`
	MachineID  string       `json:"machine_id"`
	SessionID  string       `json:"session_id"`
	CreatedAt  time.Time    `json:"created_at"`
	Persistent bool         `json:"persistent,omitempty"`
	FailedItem string       `json:"failed_item,omitempty"`
	Failure    string       `json:"failure,omitempty"`
	Items      []ActionItem `json:"items"`
}

type ActionItem struct {
	ID            string     `json:"id"`
	Tool          string     `json:"tool"`
	Canonical     string     `json:"canonical"`
	Fingerprint   string     `json:"fingerprint"`
	State         string     `json:"state"`
	Display       string     `json:"display,omitempty"`
	DisplayDigest string     `json:"display_digest,omitempty"`
	Revision      *int64     `json:"revision,omitempty"`
	Outcome       string     `json:"outcome,omitempty"`
	DecisionEvent string     `json:"decision_event,omitempty"`
	DecidedAt     *time.Time `json:"decided_at,omitempty"`
	ConsumedAt    *time.Time `json:"consumed_at,omitempty"`
}

// ownerActionDecision binds one authenticated owner event to one target and
// answer. Reusing the event for another batch, item, or answer is not a second
// approval, even if an adapter accidentally hands the proof over twice.
type ownerActionDecision struct {
	BatchID string `json:"batch_id"`
	ItemID  string `json:"item_id,omitempty"`
	Allow   bool   `json:"allow"`
}

type ActionDraft struct {
	Tool          string
	Input         json.RawMessage
	Display       string
	DisplayDigest string
	Revision      *int64
}

// ReplyProof contains only facts established independently by an
// authenticated channel adapter. Model text and request parameters cannot set
// these facts directly. ItemID empty means the batch; non-empty means exactly
// that item in BatchID.
type ReplyProof struct {
	AuthenticatedOwner bool
	DirectParent       bool
	ExactPhrase        bool
	EventID            string
	BatchID            string
	ItemID             string
}

type ActionDecisionResult struct {
	BatchID         string
	ItemIDs         []string // newly granted by this event
	ApprovedItemIDs []string // every granted or already consumed item in the batch
	Complete        bool
	Allow           bool
}

func (book *ActionBook) Read(ctx context.Context) (ActionDocument, error) {
	doc := ActionDocument{Version: ownerActionSchemaVersion}
	if book == nil || book.store == nil {
		return doc, errors.New("owner-action approvals need a persistent revision-aware database")
	}
	if _, err := book.store.Setting(ctx, ActionBookKey, &doc); err != nil {
		return doc, err
	}
	if doc.Version == 0 {
		doc.Version = ownerActionSchemaVersion
	}
	if doc.Version != ownerActionSchemaVersion {
		return doc, fmt.Errorf("unsupported owner-action approval schema %d", doc.Version)
	}
	return doc, nil
}

func (book *ActionBook) Create(ctx context.Context, machine, session string, drafts []ActionDraft) (ActionBatch, error) {
	return book.CreatePersistent(ctx, machine, session, drafts, false)
}

func (book *ActionBook) CreatePersistent(ctx context.Context, machine, session string, drafts []ActionDraft, persistent bool) (ActionBatch, error) {
	if strings.TrimSpace(machine) == "" || strings.TrimSpace(session) == "" {
		return ActionBatch{}, errors.New("owner-action batch needs its machine and conversation")
	}
	if len(drafts) == 0 || len(drafts) > ownerActionMaxItems {
		return ActionBatch{}, fmt.Errorf("owner-action batch must contain 1 to %d items", ownerActionMaxItems)
	}
	batch := ActionBatch{
		ID:         "oab_" + randomHex(12),
		Version:    ownerActionSchemaVersion,
		MachineID:  machine,
		SessionID:  session,
		CreatedAt:  time.Now().UTC(),
		Persistent: persistent,
		Items:      make([]ActionItem, 0, len(drafts)),
	}
	total := 0
	for _, draft := range drafts {
		if strings.TrimSpace(draft.Tool) == "" {
			return ActionBatch{}, errors.New("owner-action item needs a tool")
		}
		canonical, err := CanonicalAction(draft.Input)
		if err != nil {
			return ActionBatch{}, err
		}
		if len(bytes.TrimSpace(canonical)) == 0 || canonical[0] != '{' {
			return ActionBatch{}, errors.New("owner-action input must be a JSON object")
		}
		total += len(canonical)
		if total > ownerActionMaxBatch {
			return ActionBatch{}, errors.New("owner-action batch is too large")
		}
		fingerprint := ActionDigest(canonical)
		var revision *int64
		if draft.Revision != nil {
			value := *draft.Revision
			revision = &value
		}
		batch.Items = append(batch.Items, ActionItem{
			ID:            "oai_" + randomHex(12),
			Tool:          draft.Tool,
			Canonical:     string(canonical),
			Fingerprint:   fingerprint,
			State:         ActionPending,
			Display:       draft.Display,
			DisplayDigest: draft.DisplayDigest,
			Revision:      revision,
		})
	}
	for attempt := 0; attempt < ownerActionCASRetries; attempt++ {
		doc, err := book.Read(ctx)
		if err != nil {
			return ActionBatch{}, err
		}
		pruneOwnerActionDocument(&doc, time.Now().UTC())
		active := 0
		for _, old := range doc.Batches {
			if ownerActionBatchActive(old) {
				active++
			}
		}
		if active >= ownerActionMaxActive {
			return ActionBatch{}, errors.New("too many unanswered owner-action batches")
		}
		doc.Batches = append(doc.Batches, batch)
		doc.Revision++
		saved, err := book.store.CompareSetting(ctx, ActionBookKey, doc.Revision-1, doc)
		if err != nil {
			return ActionBatch{}, err
		}
		if saved {
			return batch, nil
		}
	}
	return ActionBatch{}, ErrOwnerActionConflict
}

func (book *ActionBook) Decide(ctx context.Context, proof ReplyProof, allow bool) (ActionDecisionResult, error) {
	result := ActionDecisionResult{BatchID: proof.BatchID}
	if !proof.AuthenticatedOwner || !proof.DirectParent || !proof.ExactPhrase || strings.TrimSpace(proof.EventID) == "" ||
		strings.TrimSpace(proof.BatchID) == "" {
		return result, ErrOwnerActionProof
	}
	for attempt := 0; attempt < ownerActionCASRetries; attempt++ {
		doc, err := book.Read(ctx)
		if err != nil {
			return result, err
		}
		if previous, ok := doc.Decisions[proof.EventID]; ok {
			if previous.BatchID != proof.BatchID || previous.ItemID != proof.ItemID || previous.Allow != allow {
				return result, ErrOwnerActionProof
			}
			return result, nil // an idempotent redelivery: no new grant
		}
		batchIndex := -1
		for i := range doc.Batches {
			if doc.Batches[i].ID == proof.BatchID {
				batchIndex = i
				break
			}
		}
		if batchIndex < 0 {
			return result, ErrOwnerActionProof
		}
		batch := &doc.Batches[batchIndex]
		itemIndexes := []int{}
		if proof.ItemID != "" {
			for i := range batch.Items {
				if batch.Items[i].ID == proof.ItemID {
					itemIndexes = append(itemIndexes, i)
					break
				}
			}
			if len(itemIndexes) == 0 {
				return result, ErrOwnerActionProof
			}
		} else {
			for i := range batch.Items {
				itemIndexes = append(itemIndexes, i)
			}
		}
		now := time.Now().UTC()
		for _, i := range itemIndexes {
			item := &batch.Items[i]
			if item.State != ActionPending {
				continue // the first terminal decision wins; denial never revokes a grant
			}
			item.State = ActionDenied
			if allow {
				item.State = ActionGranted
				result.ItemIDs = append(result.ItemIDs, item.ID)
			}
			item.DecisionEvent = proof.EventID
			item.DecidedAt = &now
		}
		if doc.Decisions == nil {
			doc.Decisions = map[string]ownerActionDecision{}
		}
		batch.FillResult(&result)
		doc.Decisions[proof.EventID] = ownerActionDecision{BatchID: proof.BatchID, ItemID: proof.ItemID, Allow: allow}
		doc.Revision++
		saved, err := book.store.CompareSetting(ctx, ActionBookKey, doc.Revision-1, doc)
		if err != nil {
			return ActionDecisionResult{BatchID: proof.BatchID}, err
		}
		if saved {
			return result, nil
		}
		result.ItemIDs = nil
		result.ApprovedItemIDs = nil
		result.Complete = false
		result.Allow = false
	}
	return result, ErrOwnerActionConflict
}

func (book *ActionBook) ProposalOutcome(ctx context.Context, batchID, itemID string) (allow, settled bool, err error) {
	doc, err := book.Read(ctx)
	if err != nil {
		return false, false, err
	}
	for _, batch := range doc.Batches {
		if batch.ID != batchID {
			continue
		}
		if itemID != "" {
			for _, item := range batch.Items {
				if item.ID != itemID {
					continue
				}
				switch item.State {
				case ActionPending:
					return false, false, nil
				case ActionGranted, ActionConsumed:
					return true, true, nil
				case ActionDenied, ownerActionCancelled:
					return false, true, nil
				default:
					return false, false, fmt.Errorf("owner-action item %s has unknown state %q", item.ID, item.State)
				}
			}
			return false, false, ErrOwnerActionProof
		}
		var result ActionDecisionResult
		batch.FillResult(&result)
		if !result.Complete {
			return false, false, nil
		}
		return result.Allow, true, nil
	}
	return false, false, ErrOwnerActionProof
}

func (batch ActionBatch) FillResult(result *ActionDecisionResult) {
	result.BatchID = batch.ID
	result.Complete = true
	for _, item := range batch.Items {
		switch item.State {
		case ActionPending:
			result.Complete = false
		case ActionGranted, ActionConsumed:
			result.Allow = true
			result.ApprovedItemIDs = append(result.ApprovedItemIDs, item.ID)
		}
	}
}

func (book *ActionBook) Batch(ctx context.Context, id string) (ActionBatch, bool, error) {
	doc, err := book.Read(ctx)
	if err != nil {
		return ActionBatch{}, false, err
	}
	for _, batch := range doc.Batches {
		if batch.ID == id {
			return batch, true, nil
		}
	}
	return ActionBatch{}, false, nil
}

type ActionTargetOrigin struct {
	MachineID string
	SessionID string
	CreatedAt time.Time
	Terminal  bool
}

// targetOrigin resolves a deterministic batch/item interaction ID back to its
// durable origin and decision state. An existing but still-pending proposal is
// not an idempotent terminal reply: its card may be temporarily unrestored.
func (book *ActionBook) TargetOrigin(ctx context.Context, interactionID string) (ActionTargetOrigin, bool, error) {
	doc, err := book.Read(ctx)
	if err != nil {
		return ActionTargetOrigin{}, false, err
	}
	for _, batch := range doc.Batches {
		origin := ActionTargetOrigin{MachineID: batch.MachineID, SessionID: batch.SessionID, CreatedAt: batch.CreatedAt}
		if ActionInteractionID(batch.ID, "") == interactionID {
			var result ActionDecisionResult
			batch.FillResult(&result)
			origin.Terminal = result.Complete
			return origin, true, nil
		}
		for _, item := range batch.Items {
			if ActionInteractionID(batch.ID, item.ID) == interactionID {
				origin.Terminal = item.State != ActionPending
				return origin, true, nil
			}
		}
	}
	return ActionTargetOrigin{}, false, nil
}

// cancelNonpersistentPending reconciles proposals whose original caller and
// short-lived cards disappeared with the previous manager process. Persistent
// proposals remain answerable, and an existing grant is never revoked or
// replayed: its ordinary connector caller still owns the one consumption.
func (book *ActionBook) CancelNonpersistentPending(ctx context.Context) error {
	for attempt := 0; attempt < ownerActionCASRetries; attempt++ {
		doc, err := book.Read(ctx)
		if err != nil {
			return err
		}
		changed := false
		now := time.Now().UTC()
		for bi := range doc.Batches {
			batch := &doc.Batches[bi]
			if batch.Persistent {
				continue
			}
			for i := range batch.Items {
				if batch.Items[i].State == ActionPending {
					batch.Items[i].State = ownerActionCancelled
					batch.Items[i].DecidedAt = &now
					changed = true
				}
			}
		}
		if !changed {
			return nil
		}
		doc.Revision++
		saved, err := book.store.CompareSetting(ctx, ActionBookKey, doc.Revision-1, doc)
		if err != nil {
			return err
		}
		if saved {
			return nil
		}
	}
	return ErrOwnerActionConflict
}

// cancelPending ends only proposals that have no owner decision yet. Existing
// grants and consumption records deliberately survive a caller going away.
func (book *ActionBook) CancelPending(ctx context.Context, batchID string) error {
	for attempt := 0; attempt < ownerActionCASRetries; attempt++ {
		doc, err := book.Read(ctx)
		if err != nil {
			return err
		}
		changed := false
		for bi := range doc.Batches {
			batch := &doc.Batches[bi]
			if batch.ID != batchID {
				continue
			}
			now := time.Now().UTC()
			for i := range batch.Items {
				if batch.Items[i].State == ActionPending {
					batch.Items[i].State = ownerActionCancelled
					batch.Items[i].DecidedAt = &now
					changed = true
				}
			}
			break
		}
		if !changed {
			return nil
		}
		doc.Revision++
		saved, err := book.store.CompareSetting(ctx, ActionBookKey, doc.Revision-1, doc)
		if err != nil {
			return err
		}
		if saved {
			return nil
		}
	}
	return ErrOwnerActionConflict
}

// consume returns Allow only after the durable state change succeeds. SHA-256
// is an index; equality of the complete canonical bytes is the authority.
func (book *ActionBook) Consume(ctx context.Context, machine, session, tool string, input json.RawMessage) (bool, error) {
	canonical, err := CanonicalAction(input)
	if err != nil {
		return false, nil // not a prepared exact operation: use the ordinary card
	}
	fingerprint := ActionDigest(canonical)
	for attempt := 0; attempt < ownerActionCASRetries; attempt++ {
		doc, err := book.Read(ctx)
		if err != nil {
			return false, err
		}
		found := false
		for bi := range doc.Batches {
			batch := &doc.Batches[bi]
			if batch.MachineID != machine || batch.SessionID != session {
				continue
			}
			for ii := range batch.Items {
				item := &batch.Items[ii]
				if item.State != ActionGranted || item.Tool != tool || item.Fingerprint != fingerprint ||
					!bytes.Equal([]byte(item.Canonical), canonical) {
					continue
				}
				now := time.Now().UTC()
				item.State = ActionConsumed
				item.ConsumedAt = &now
				found = true
				break
			}
			if found {
				break
			}
		}
		if !found {
			return false, nil
		}
		doc.Revision++
		saved, err := book.store.CompareSetting(ctx, ActionBookKey, doc.Revision-1, doc)
		if err != nil {
			return false, err
		}
		if saved {
			return true, nil
		}
	}
	return false, ErrOwnerActionConflict
}

// ActionExecution identifies one granted built-in call and its position in the approved batch.
type ActionExecution struct {
	BatchID  string
	Item     ActionItem
	Position int
	Total    int
}

// consumeBuiltin atomically spends one exact built-in grant. Within a batch, an
// approved built-in item cannot overtake an earlier granted or running built-in.
// A recorded failure blocks every later grant instead of allowing silent progress.
func (book *ActionBook) ConsumeBuiltin(ctx context.Context, machine, session, tool string, input json.RawMessage) (*ActionExecution, error) {
	canonical, err := CanonicalAction(input)
	if err != nil {
		// The built-in decoders historically accepted duplicate object keys. Do
		// not let a non-canonical spelling select a pending/denied operation or
		// execute once here and again through an unconsumed exact grant.
		return nil, fmt.Errorf("built-in owner-action input is not an unambiguous JSON object: %w", err)
	}
	fingerprint := ActionDigest(canonical)
	for attempt := 0; attempt < ownerActionCASRetries; attempt++ {
		doc, err := book.Read(ctx)
		if err != nil {
			return nil, err
		}
		var execution *ActionExecution
		for bi := range doc.Batches {
			batch := &doc.Batches[bi]
			if batch.MachineID != machine || batch.SessionID != session {
				continue
			}
			for ii := range batch.Items {
				item := &batch.Items[ii]
				if item.State != ActionGranted || item.Tool != tool || item.Fingerprint != fingerprint ||
					!bytes.Equal([]byte(item.Canonical), canonical) {
					continue
				}
				if batch.FailedItem != "" {
					return nil, fmt.Errorf("owner-action batch %s already stopped at %s: %s", batch.ID, batch.FailedItem, batch.Failure)
				}
				for earlier := 0; earlier < ii; earlier++ {
					if !BuiltinWrite(batch.Items[earlier].Tool) {
						continue
					}
					state := batch.Items[earlier].State
					if state == ActionGranted || state == ActionConsumed && batch.Items[earlier].Outcome == "running" {
						return nil, fmt.Errorf("owner-action batch %s must execute item %d before item %d", batch.ID, earlier+1, ii+1)
					}
				}
				now := time.Now().UTC()
				item.State = ActionConsumed
				item.Outcome = "running"
				item.ConsumedAt = &now
				execution = &ActionExecution{BatchID: batch.ID, Item: *item, Position: ii + 1, Total: len(batch.Items)}
				break
			}
			if execution != nil {
				break
			}
		}
		if execution == nil {
			// A built-in's ordinary direct path may not itself have a card (switch
			// and rollback). Never let the exact call bypass a pending, denied,
			// stopped or already consumed durable decision. A fresh batch is a new
			// explicit operation and can grant the same canonical bytes again.
			for _, batch := range doc.Batches {
				if batch.MachineID != machine || batch.SessionID != session {
					continue
				}
				for _, item := range batch.Items {
					if BuiltinWrite(item.Tool) && item.Tool == tool && item.Fingerprint == fingerprint &&
						bytes.Equal([]byte(item.Canonical), canonical) {
						return nil, fmt.Errorf("exact built-in call is %s in batch %s; wait for its decision or prepare a fresh batch instead of bypassing it", item.State, batch.ID)
					}
				}
			}
			return nil, nil
		}
		doc.Revision++
		saved, err := book.store.CompareSetting(ctx, ActionBookKey, doc.Revision-1, doc)
		if err != nil {
			return nil, err
		}
		if saved {
			return execution, nil
		}
	}
	return nil, ErrOwnerActionConflict
}

// finishBuiltin records success, or the exact partial stopping point. Later
// unused grants become stopped; a consumed grant is never replayed.
func (book *ActionBook) FinishBuiltin(ctx context.Context, execution ActionExecution, runErr error, completed bool) (string, error) {
	for attempt := 0; attempt < ownerActionCASRetries; attempt++ {
		doc, err := book.Read(ctx)
		if err != nil {
			return "", err
		}
		changed := false
		var report string
		for bi := range doc.Batches {
			batch := &doc.Batches[bi]
			if batch.ID != execution.BatchID {
				continue
			}
			for ii := range batch.Items {
				item := &batch.Items[ii]
				if item.ID != execution.Item.ID {
					continue
				}
				if item.State != ActionConsumed || item.Outcome != "running" {
					return "", ErrOwnerActionConflict
				}
				if runErr == nil {
					item.Outcome = "done"
				} else {
					item.Outcome = "failed"
					if completed {
						item.Outcome = "done"
					}
					batch.FailedItem = item.ID
					batch.Failure = runErr.Error()
					if len(batch.Failure) > 2000 {
						batch.Failure = batch.Failure[:2000]
					}
					for later := ii + 1; later < len(batch.Items); later++ {
						if batch.Items[later].State == ActionGranted {
							batch.Items[later].State = ActionStopped
							batch.Items[later].Outcome = "stopped"
						}
					}
				}
				changed = true
				if runErr != nil {
					doneItems, notExecuted := []int{}, []int{}
					for i, candidate := range batch.Items {
						switch candidate.Outcome {
						case "done":
							doneItems = append(doneItems, i+1)
						case "stopped":
							notExecuted = append(notExecuted, i+1)
						}
					}
					report = fmt.Sprintf("Built-in batch stopped at item %d/%d (%s): %v. Completed items: %v. Items not executed: %v.",
						ii+1, len(batch.Items), item.ID, runErr, doneItems, notExecuted)
					if completed {
						report += " The stopping item completed; its read-back failed."
					}
				}
				break
			}
			break
		}
		if !changed {
			return "", ErrOwnerActionProof
		}
		doc.Revision++
		saved, err := book.store.CompareSetting(ctx, ActionBookKey, doc.Revision-1, doc)
		if err != nil {
			return "", err
		}
		if saved {
			return report, nil
		}
	}
	return "", ErrOwnerActionConflict
}

func ownerActionBatchActive(batch ActionBatch) bool {
	for _, item := range batch.Items {
		if item.State == ActionPending || item.State == ActionGranted {
			return true
		}
	}
	return false
}

// Cleanup can remove only terminal history. Pending and unused grants have no
// TTL: expiring one would silently undo an owner's recorded decision.
func pruneOwnerActionDocument(doc *ActionDocument, now time.Time) {
	kept := doc.Batches[:0]
	liveEvents := map[string]bool{}
	for _, batch := range doc.Batches {
		terminal := !ownerActionBatchActive(batch)
		old := terminal && len(batch.Items) > 0
		for _, item := range batch.Items {
			if item.State == ActionPending || item.State == ActionGranted || item.DecidedAt == nil ||
				now.Sub(*item.DecidedAt) < ownerActionTerminalFor {
				old = false
			}
			if item.DecisionEvent != "" && (item.State == ActionPending || item.State == ActionGranted) {
				liveEvents[item.DecisionEvent] = true
			}
		}
		if !old {
			kept = append(kept, batch)
			for _, item := range batch.Items {
				if item.DecisionEvent != "" {
					liveEvents[item.DecisionEvent] = true
				}
			}
		}
	}
	doc.Batches = kept
	for event := range doc.Decisions {
		if !liveEvents[event] {
			delete(doc.Decisions, event)
		}
	}
}
func ActionInteractionID(batchID, itemID string) string {
	if itemID != "" {
		return "ix_owner_item_" + strings.TrimPrefix(itemID, "oai_")
	}
	return "ix_owner_batch_" + strings.TrimPrefix(batchID, "oab_")
}

// BuiltinWrite is the closed set of built-in writes owner_action_prepare
// can approve. Reads, runtime prompts and capture keep their existing paths.
func BuiltinWrite(tool string) bool {
	switch tool {
	case "persona_settings", "model_profile_switch", "model_profile_rollback", "model_profile_deactivate", "model_profile_clear":
		return true
	default:
		return false
	}
}

func randomHex(size int) string {
	data := make([]byte, size)
	rand.Read(data)
	return hex.EncodeToString(data)
}
