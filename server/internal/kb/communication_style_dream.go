package kb

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
)

const (
	styleDreamRevisionKey     = "communication_style_revision"
	styleDreamReceiptKey      = "communication_style_dream"
	styleDreamPriorUndosLimit = 64 // caps the superseded undo receipts kept per entity
)

// CommunicationStyleDreamState is the receipt of an automatic style mutation.
type CommunicationStyleDreamState struct{ state string }

var (
	CommunicationStyleDreamMissing  = CommunicationStyleDreamState{}
	CommunicationStyleDreamApplied  = CommunicationStyleDreamState{state: "applied"}
	CommunicationStyleDreamUndone   = CommunicationStyleDreamState{state: "undone"}
	CommunicationStyleDreamConflict = CommunicationStyleDreamState{state: "conflict"}
)

type styleDreamReceipt struct {
	ID           string                `json:"id"`
	Change       string                `json:"change"`
	BaseRevision string                `json:"base_revision"`
	Revision     string                `json:"revision"`
	Undone       bool                  `json:"undone,omitempty"`
	PriorUndos   []styleDreamPriorUndo `json:"prior_undos,omitempty"`
}

// styleDreamPriorUndo is a completed operation whose manager may still be waiting for its undo receipt.
// It only answers a replay and cannot restore any bytes after a later style mutation.
type styleDreamPriorUndo struct {
	ID           string `json:"id"`
	Change       string `json:"change"`
	BaseRevision string `json:"base_revision"`
}

func (r styleDreamReceipt) priorUndo(id string) (styleDreamPriorUndo, bool) {
	for _, prior := range r.PriorUndos {
		if prior.ID == id {
			return prior, true
		}
	}
	return styleDreamPriorUndo{}, false
}

func (r styleDreamReceipt) priorUndosAfter(nextID string) []styleDreamPriorUndo {
	undos := r.PriorUndos
	if r.Undone && r.ID != "" && r.ID != nextID {
		undos = append(undos, styleDreamPriorUndo{ID: r.ID, Change: r.Change, BaseRevision: r.BaseRevision})
	}
	if excess := len(undos) - styleDreamPriorUndosLimit; excess > 0 {
		undos = undos[excess:]
	}
	return undos
}

type styleDreamMeta struct {
	ID      string            `json:"id"`
	Status  string            `json:"status"`
	Style   string            `json:"communication_style"`
	Version string            `json:"communication_style_revision"`
	Receipt styleDreamReceipt `json:"communication_style_dream"`
	Tagging
}

func styleDreamDigest(value any) string {
	encoded, _ := json.Marshal(value)
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

func (m styleDreamMeta) revision(fields map[string]json.RawMessage) string {
	if m.Version == "" {
		// Old entities have no generation. Compare their original metadata until the first style write.
		return styleDreamDigest(fields)
	}
	return styleDreamDigest([3]string{m.ID, m.Version, m.Style})
}

func readStyleDreamMeta(s *Store, kind, id string) (styleDreamMeta, map[string]json.RawMessage, error) {
	var meta styleDreamMeta
	if SafeID(id) == "" || (kind != KindChat && kind != KindPerson) {
		return meta, nil, ErrNotFound
	}
	raw, ok, err := readRegularFileStrict(s.entityPath(kind, id))
	if err != nil {
		return meta, nil, err
	}
	if !ok {
		return meta, nil, ErrNotFound
	}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return meta, nil, err
	}
	if meta.ID != id || meta.Status == "ignored" || meta.Status == "self" {
		return meta, nil, ErrNotFound
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return meta, nil, err
	}
	return meta, fields, nil
}

// preserveStyleDream carries the receipt through normal metadata writes. A later update can leave
// the receipt available for recovery while advancing the generation that guarded its undo.
func preserveStyleDream(incoming, current map[string]json.RawMessage) {
	if receipt, ok := current[styleDreamReceiptKey]; ok {
		incoming[styleDreamReceiptKey] = receipt
	}
	const style = "communication_style"
	const locks = "locked_fields"
	if !bytes.Equal(current[style], incoming[style]) || styleDreamLockChanged(current[locks], incoming[locks]) {
		incoming[styleDreamRevisionKey], _ = json.Marshal(rand.Text())
	} else if rev, ok := current[styleDreamRevisionKey]; ok {
		incoming[styleDreamRevisionKey] = rev
	}
}

func styleDreamLockChanged(before, after json.RawMessage) bool {
	if bytes.Equal(before, after) {
		return false
	}
	var previous, next Tagging
	_ = json.Unmarshal(before, &previous.LockedFields)
	_ = json.Unmarshal(after, &next.LockedFields)
	return taggingFieldLocked(&previous, "communication_style") != taggingFieldLocked(&next, "communication_style")
}

// CommunicationStyleDreamRevision captures an exact comparison point before the model runs.
func (e *Engine) CommunicationStyleDreamRevision(kind, id, current string) (string, error) {
	if e == nil || e.Store == nil {
		return "", ErrNotFound
	}
	meta, fields, err := readStyleDreamMeta(e.Store, kind, id)
	if err != nil {
		return "", err
	}
	if taggingFieldLocked(&meta.Tagging, "communication_style") {
		return "", ErrFieldLocked
	}
	if meta.Style != current {
		return "", ErrStyleConflict
	}
	return meta.revision(fields), nil
}

// CommunicationStyleDreamReceipt recovers a prepared operation without performing another style write.
func (e *Engine) CommunicationStyleDreamReceipt(kind, id, opID string) (CommunicationStyleDreamState, error) {
	if e == nil || e.Store == nil || opID == "" {
		return CommunicationStyleDreamMissing, ErrNotFound
	}
	e.Store.applyMu.Lock()
	defer e.Store.applyMu.Unlock()
	meta, _, err := readStyleDreamMeta(e.Store, kind, id)
	if errors.Is(err, ErrNotFound) {
		return CommunicationStyleDreamMissing, nil
	}
	if err != nil {
		return CommunicationStyleDreamMissing, err
	}
	if meta.Receipt.ID != opID {
		if _, ok := meta.Receipt.priorUndo(opID); ok {
			return CommunicationStyleDreamUndone, nil
		}
		return CommunicationStyleDreamMissing, nil
	}
	return e.refreshStyleDream(kind, id, meta.Receipt)
}

func (e *Engine) ApplyCommunicationStyleDream(kind, id, opID, revision, before, after string) (CommunicationStyleDreamState, error) {
	return e.mutateStyleDream(kind, id, opID, revision, before, after, false)
}

func (e *Engine) UndoCommunicationStyleDream(kind, id, opID, before, after string) (CommunicationStyleDreamState, error) {
	return e.mutateStyleDream(kind, id, opID, "", before, after, true)
}

func (e *Engine) mutateStyleDream(kind, id, opID, revision, before, after string, undo bool) (CommunicationStyleDreamState, error) {
	if e == nil || e.Store == nil || SafeID(id) == "" || (kind != KindChat && kind != KindPerson) {
		return CommunicationStyleDreamMissing, nil
	}
	if e.Store.ReadOnly() {
		return CommunicationStyleDreamMissing, ErrReadOnly
	}
	if opID == "" || len(opID) > 128 || before == after || after == "" || SanitizeCommunicationStyle(before) != before || SanitizeCommunicationStyle(after) != after {
		return CommunicationStyleDreamConflict, nil
	}
	e.Store.applyMu.Lock()
	defer e.Store.applyMu.Unlock()
	receipt, state, written, err := e.Store.writeStyleDream(kind, id, opID, revision, before, after, undo)
	if err != nil || receipt.ID == "" || state == CommunicationStyleDreamMissing || state == CommunicationStyleDreamConflict {
		return state, err
	}
	if written {
		e.Store.notify(kind, id, "metadata")
	}
	return e.refreshStyleDream(kind, id, receipt)
}

func (s *Store) writeStyleDream(kind, id, opID, revision, before, after string, undo bool) (styleDreamReceipt, CommunicationStyleDreamState, bool, error) {
	if kind == KindChat {
		s.chatMu.Lock()
		defer s.chatMu.Unlock()
		if err := s.recoverIngest(id); err != nil {
			return styleDreamReceipt{}, CommunicationStyleDreamMissing, false, err
		}
		s.lockArchive()
		defer s.unlockArchive()
	} else {
		s.personMu.Lock()
		defer s.personMu.Unlock()
		s.metaMu.Lock()
		defer s.metaMu.Unlock()
	}
	meta, fields, err := readStyleDreamMeta(s, kind, id)
	if errors.Is(err, ErrNotFound) {
		return styleDreamReceipt{}, CommunicationStyleDreamMissing, false, nil
	}
	if err != nil {
		return styleDreamReceipt{}, CommunicationStyleDreamMissing, false, err
	}
	receipt := meta.Receipt
	change := styleDreamDigest([2]string{before, after})
	if receipt.ID == opID {
		if receipt.Change != change || (!undo && receipt.BaseRevision != revision) {
			return receipt, CommunicationStyleDreamConflict, false, nil
		}
		if receipt.Undone {
			return receipt, CommunicationStyleDreamUndone, false, nil
		}
		if !undo {
			return receipt, CommunicationStyleDreamApplied, false, nil
		}
	} else {
		if prior, found := receipt.priorUndo(opID); found {
			if prior.Change != change || (!undo && prior.BaseRevision != revision) {
				return styleDreamReceipt{}, CommunicationStyleDreamConflict, false, nil
			}
			// A later mutation owns the current receipt and derived summary. An older undo only confirms its result.
			return styleDreamReceipt{}, CommunicationStyleDreamUndone, false, nil
		}
		if undo {
			return receipt, CommunicationStyleDreamConflict, false, nil
		}
	}
	if taggingFieldLocked(&meta.Tagging, "communication_style") ||
		(undo && (meta.Style != after || meta.Version != receipt.Revision)) ||
		(!undo && (meta.Style != before || meta.revision(fields) != revision)) {
		return receipt, CommunicationStyleDreamConflict, false, nil
	}
	if kind == KindChat {
		if err := s.pendingIngestLocked(id); err != nil {
			return receipt, CommunicationStyleDreamMissing, false, err
		}
	}
	// The style and its receipt become visible together. The summary is rebuilt from the
	// authoritative metadata on replay if the process stops after the file replacement.
	next := after
	state := CommunicationStyleDreamApplied
	if undo {
		next = before
		state = CommunicationStyleDreamUndone
	}
	receipt = styleDreamReceipt{ID: opID, Change: change, BaseRevision: revision, Revision: rand.Text(), Undone: undo,
		PriorUndos: receipt.priorUndosAfter(opID)}
	if undo {
		receipt.BaseRevision = meta.Receipt.BaseRevision
	}
	fields[styleDreamRevisionKey], _ = json.Marshal(receipt.Revision)
	fields[styleDreamReceiptKey], _ = json.Marshal(receipt)
	if next == "" {
		delete(fields, "communication_style")
	} else {
		fields["communication_style"], _ = json.Marshal(next)
	}
	raw, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return receipt, state, false, err
	}
	if err := archiveWrite(s.entityPath(kind, id), append(raw, '\n')); err != nil {
		return receipt, state, false, err
	}
	s.noteCommunicationStyle(kind, id, next != "")
	return receipt, state, true, nil
}

func (e *Engine) refreshStyleDream(kind, id string, receipt styleDreamReceipt) (CommunicationStyleDreamState, error) {
	state := CommunicationStyleDreamApplied
	if receipt.Undone {
		state = CommunicationStyleDreamUndone
	}
	if kind == KindChat {
		if c, ok := e.Store.Chat(id); ok {
			e.index(kind, c.ID, c.Name, c.Tagging, c.OneLine, c.LastAt)
		}
	} else if p, ok := e.Store.Person(id); ok {
		if err := e.writePersonSummary(id); err != nil {
			return state, err
		}
		e.index(kind, p.ID, p.Name, p.Tagging, p.Note, p.LastSeen)
	}
	return state, nil
}

func omitStyleDreamMetadata(raw []byte) []byte {
	if !bytes.Contains(raw, []byte(styleDreamReceiptKey)) && !bytes.Contains(raw, []byte(styleDreamRevisionKey)) {
		return raw
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return raw
	}
	delete(fields, styleDreamReceiptKey)
	delete(fields, styleDreamRevisionKey)
	out, _ := json.MarshalIndent(fields, "", "  ")
	return append(out, '\n')
}
