package keptwatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	// ConsumedKeep and ConsumedMax bound the in-memory short-window deduplication cache
	// for recently settled external quiet notes that carried an idempotency_key.
	ConsumedKeep = 10 * time.Minute
	ConsumedMax  = 512

	// OwnerDegradedMax and OwnerWait bound the in-memory guards for owner sends that are
	// actively in flight carrying Later or that degraded during a transient relay-state read outage.
	OwnerDegradedMax = 64
	OwnerWait        = 10 * time.Minute

	// WriteTimeout bounds one database write to the dedicated relay-later tables.
	WriteTimeout = 5 * time.Second
)

// LaterStore is the dedicated per-item persistence interface for quiet relay queues (assistant_relay_later)
// and per-delivery carry reservations (assistant_relay_later_sends), implemented by *db.DB.
type LaterStore interface {
	LoadRelayLater(ctx context.Context) ([]db.RelayLaterRow, []db.RelayLaterSendRow, error)
	AppendRelayLater(ctx context.Context, row db.RelayLaterRow, evictIDs []int64) (int64, error)
	PutRelayLaterSend(ctx context.Context, row db.RelayLaterSendRow) error
	SettleRelayLater(ctx context.Context, conversationID string, deleteItemIDs []int64, dropCarryKey string) error
	UpdateRelayLaterItems(ctx context.Context, updates []db.RelayLaterRow) error
	DeleteRelayLaterItems(ctx context.Context, deleteItemIDs []int64, dropCarryKeys []string) error
	ImportLegacyRelayLater(ctx context.Context, items []db.RelayLaterRow, sends []db.RelayLaterSendRow) ([]db.RelayLaterRow, error)
}

// CarryConversation extracts the target conversation ID from a CarryKey (["<to>","<once>"]).
func CarryConversation(carryKey string) string {
	var pair [2]string
	if json.Unmarshal([]byte(carryKey), &pair) == nil && pair[0] != "" {
		return pair[0]
	}
	return carryKey
}

// LegacyItemKey derives a deterministic unique key for an item migrated out of the legacy
// settings['assistant.relay'] JSON blob so interrupted migrations retry idempotently.
func LegacyItemKey(conversationID string, index int, payload []byte) string {
	h := sha256.New()
	_, _ = h.Write([]byte(conversationID))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(strconv.Itoa(index)))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(payload)
	return "legacy:" + hex.EncodeToString(h.Sum(nil))
}

// EncodeLaterRow marshals msg into a db.RelayLaterRow targeting conversationID.
func EncodeLaterRow(id int64, conversationID, tool, onceID string, deferredWake bool, queuedAt, lookBy time.Time, lookByTold bool, legacyKey string, msg any) (db.RelayLaterRow, error) {
	raw, err := json.Marshal(msg)
	if err != nil {
		return db.RelayLaterRow{}, err
	}
	return db.RelayLaterRow{
		ID:             id,
		ConversationID: conversationID,
		Tool:           tool,
		OnceID:         onceID,
		DeferredWake:   deferredWake,
		QueuedAt:       queuedAt.UTC(),
		LookBy:         lookBy.UTC(),
		LookByTold:     lookByTold,
		LegacyKey:      legacyKey,
		Payload:        raw,
	}, nil
}

// EncodeLaterSendRow marshals send into a db.RelayLaterSendRow keyed by carryKey.
func EncodeLaterSendRow(carryKey string, reservedAt, expiresAt time.Time, send any) (db.RelayLaterSendRow, error) {
	raw, err := json.Marshal(send)
	if err != nil {
		return db.RelayLaterSendRow{}, err
	}
	return db.RelayLaterSendRow{
		CarryKey:       carryKey,
		ConversationID: CarryConversation(carryKey),
		OwnerScoped:    IsOwnerCarryKey(carryKey),
		ReservedAt:     reservedAt.UTC(),
		ExpiresAt:      expiresAt.UTC(),
		Payload:        raw,
	}, nil
}

// EncodeSendWithTTL encodes a carry reservation using ownerKeep for owner-scoped keys and managerKeep otherwise.
func EncodeSendWithTTL[S any](carryKey string, send S, reservedAt time.Time, ownerKeep, managerKeep time.Duration) (db.RelayLaterSendRow, error) {
	at := reservedAt.UTC()
	if at.IsZero() {
		at = time.Now().UTC()
	}
	keep := managerKeep
	if IsOwnerCarryKey(carryKey) {
		keep = ownerKeep
	}
	return EncodeLaterSendRow(carryKey, at, at.Add(keep), send)
}

// MergeLoadedLater merges already-imported items (deduplicated by positive row ID) and carry reservations
// (preserving existing keys) from extraLater/extraSends into laterMap/sendsMap without mutating the input maps.
func MergeLoadedLater[M any, S any](
	laterMap map[string][]M,
	sendsMap map[string]S,
	extraLater map[string][]M,
	extraSends map[string]S,
	idOf func(M) int64,
) (map[string][]M, map[string]S) {
	if len(extraLater) == 0 && len(extraSends) == 0 {
		return laterMap, sendsMap
	}
	outLater := make(map[string][]M, len(laterMap)+len(extraLater))
	seenIDs := make(map[int64]bool)
	for conv, q := range laterMap {
		outLater[conv] = slices.Clone(q)
		for _, m := range q {
			if id := idOf(m); id > 0 {
				seenIDs[id] = true
			}
		}
	}
	for _, conv := range slices.Sorted(maps.Keys(extraLater)) {
		for _, m := range extraLater[conv] {
			id := idOf(m)
			if id > 0 && seenIDs[id] {
				continue
			}
			outLater[conv] = append(outLater[conv], m)
			if id > 0 {
				seenIDs[id] = true
			}
		}
	}
	if len(outLater) == 0 {
		outLater = nil
	}
	var outSends map[string]S
	if len(sendsMap) > 0 || len(extraSends) > 0 {
		outSends = make(map[string]S, len(sendsMap)+len(extraSends))
		maps.Copy(outSends, sendsMap)
		for k, v := range extraSends {
			if _, exists := outSends[k]; !exists {
				outSends[k] = v
			}
		}
	}
	return outLater, outSends
}

func importLegacyRows[M any, S any](
	ctx context.Context,
	ls LaterStore,
	legacyLater map[string][]M,
	legacySends map[string]S,
	encodeItem func(conv string, msg M, legacyKey string) (db.RelayLaterRow, error),
	sendAt func(S) time.Time,
	ownerKeep, managerKeep time.Duration,
	onWriteErr func(error),
	logf func(string, ...any),
) ([]db.RelayLaterRow, int, int, error) {
	var items []db.RelayLaterRow
	for _, conv := range slices.Sorted(maps.Keys(legacyLater)) {
		for idx, m := range legacyLater[conv] {
			raw, err := json.Marshal(m)
			if err != nil {
				if logf != nil {
					logf("encode legacy relay later: %v", err)
				}
				return nil, 0, 0, err
			}
			row, err := encodeItem(conv, m, LegacyItemKey(conv, idx, raw))
			if err != nil {
				if logf != nil {
					logf("encode legacy relay later row: %v", err)
				}
				return nil, 0, 0, err
			}
			items = append(items, row)
		}
	}
	var sends []db.RelayLaterSendRow
	for _, key := range slices.Sorted(maps.Keys(legacySends)) {
		row, err := EncodeSendWithTTL(key, legacySends[key], sendAt(legacySends[key]), ownerKeep, managerKeep)
		if err != nil {
			if logf != nil {
				logf("encode legacy relay later send: %v", err)
			}
			return nil, 0, 0, err
		}
		sends = append(sends, row)
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), WriteTimeout)
	imported, err := ls.ImportLegacyRelayLater(wctx, items, sends)
	cancel()
	if err != nil {
		if onWriteErr != nil {
			onWriteErr(err)
		}
		if logf != nil {
			logf("migrate legacy relay later: %v", err)
		}
		return nil, 0, 0, err
	}
	return imported, len(items), len(sends), nil
}

// ImportLegacy idempotently imports legacy Later and LaterSends entries into ls and merges any newly imported rows
// (deduplicated by row ID and carry key) into laterMap and sendsMap without mutating the input maps.
// Fails closed by returning an error if encoding, persisting, or decoding fails.
func ImportLegacy[M any, S any](
	ctx context.Context,
	ls LaterStore,
	legacyLater map[string][]M,
	legacySends map[string]S,
	laterMap map[string][]M,
	sendsMap map[string]S,
	idOf func(M) int64,
	decodeItem func(db.RelayLaterRow) (M, error),
	encodeItem func(conv string, msg M, legacyKey string) (db.RelayLaterRow, error),
	sendAt func(S) time.Time,
	ownerKeep, managerKeep time.Duration,
	onWriteErr func(error),
	logf func(string, ...any),
) (map[string][]M, map[string]S, error) {
	if len(legacyLater) == 0 && len(legacySends) == 0 {
		return laterMap, sendsMap, nil
	}
	imported, itemCount, sendCount, err := importLegacyRows(ctx, ls, legacyLater, legacySends,
		encodeItem, sendAt, ownerKeep, managerKeep, onWriteErr, logf)
	if err != nil {
		return nil, nil, err
	}
	extraLater := make(map[string][]M)
	for _, r := range imported {
		m, err := decodeItem(r)
		if err != nil {
			if logf != nil {
				logf("decode migrated relay later %d: %v", r.ID, err)
			}
			return nil, nil, err
		}
		extraLater[r.ConversationID] = append(extraLater[r.ConversationID], m)
	}
	outLater, outSends := MergeLoadedLater(laterMap, sendsMap, extraLater, legacySends, idOf)
	if logf != nil {
		logf("migrated %d quiet relay(s) and %d carry reservation(s) out of assistant.relay", itemCount, sendCount)
	}
	return outLater, outSends, nil
}

// LoadAndMigrate hydrates quiet relays and carry reservations from ls and performs an idempotent, crash-safe online
// migration of any legacy entries still stored in settings['assistant.relay'].
//
// clearSettings persists the cleared settings row and returns any concurrent legacy entries that appeared during a CAS
// conflict (empty maps when settings is completely clean).
func LoadAndMigrate[M any, S any](
	ctx context.Context,
	ls LaterStore,
	legacyLater map[string][]M,
	legacySends map[string]S,
	decodeItem func(db.RelayLaterRow) (M, error),
	encodeItem func(conv string, msg M, legacyKey string) (db.RelayLaterRow, error),
	sendAt func(S) time.Time,
	ownerKeep, managerKeep time.Duration,
	clearSettings func(context.Context) (map[string][]M, map[string]S, error),
	onWriteErr func(error),
	logf func(string, ...any),
) (map[string][]M, map[string]S, bool) {
	laterRows, sendRows, err := ls.LoadRelayLater(ctx)
	if err != nil {
		if logf != nil {
			logf("load conversation relay later: %v", err)
		}
		return nil, nil, false
	}
	laterMap := make(map[string][]M)
	seenIDs := make(map[int64]bool, len(laterRows))
	for _, r := range laterRows {
		m, err := decodeItem(r)
		if err != nil {
			if logf != nil {
				logf("decode relay later row %d: %v", r.ID, err)
			}
			return nil, nil, false
		}
		laterMap[r.ConversationID] = append(laterMap[r.ConversationID], m)
		seenIDs[r.ID] = true
	}
	sendsMap := make(map[string]S, len(sendRows))
	for _, r := range sendRows {
		var c S
		if err := json.Unmarshal(r.Payload, &c); err != nil {
			if logf != nil {
				logf("decode relay later send %s: %v", r.CarryKey, err)
			}
			return nil, nil, false
		}
		sendsMap[r.CarryKey] = c
	}
	curLater, curSends := legacyLater, legacySends
	for range 4 {
		if len(curLater) == 0 && len(curSends) == 0 {
			break
		}
		imported, itemCount, sendCount, err := importLegacyRows(ctx, ls, curLater, curSends,
			encodeItem, sendAt, ownerKeep, managerKeep, onWriteErr, logf)
		if err != nil {
			return nil, nil, false
		}
		for _, r := range imported {
			if seenIDs[r.ID] {
				continue
			}
			m, err := decodeItem(r)
			if err != nil {
				if logf != nil {
					logf("decode migrated relay later %d: %v", r.ID, err)
				}
				return nil, nil, false
			}
			laterMap[r.ConversationID] = append(laterMap[r.ConversationID], m)
			seenIDs[r.ID] = true
		}
		for k, v := range curSends {
			if _, exists := sendsMap[k]; !exists {
				sendsMap[k] = v
			}
		}
		cctx, ccancel := context.WithTimeout(context.WithoutCancel(ctx), WriteTimeout)
		nextLater, nextSends, err := clearSettings(cctx)
		ccancel()
		if err != nil {
			if logf != nil {
				logf("clear legacy relay later from settings: %v", err)
			}
			return nil, nil, false
		}
		if logf != nil {
			logf("migrated %d quiet relay(s) and %d carry reservation(s) out of assistant.relay", itemCount, sendCount)
		}
		curLater, curSends = nextLater, nextSends
	}
	if len(laterMap) == 0 {
		laterMap = nil
	}
	if len(sendsMap) == 0 {
		sendsMap = nil
	}
	return laterMap, sendsMap, true
}

// ApplyQuota appends msg into a cloned conversation queue while enforcing maxTotal and external sub-quota maxExternal.
// External items only evict older external items (returning full=true if all maxTotal slots hold internal items);
// internal items evict the oldest external item first before falling back to FIFO eviction (calling onOverflow).
func ApplyQuota[M any](
	q []M,
	msg M,
	maxTotal, maxExternal int,
	isExternal func(M) bool,
	idOf func(M) int64,
	onOverflow func(M),
) (next []M, evictIDs []int64, full bool) {
	q = slices.Clone(q)
	if isExternal(msg) {
		extCount := 0
		for _, old := range q {
			if isExternal(old) {
				extCount++
			}
		}
		for extCount >= maxExternal || (len(q) >= maxTotal && extCount > 0) {
			idx := slices.IndexFunc(q, isExternal)
			if idx < 0 {
				break
			}
			if id := idOf(q[idx]); id > 0 {
				evictIDs = append(evictIDs, id)
			}
			q = slices.Delete(q, idx, idx+1)
			extCount--
		}
		if len(q) >= maxTotal {
			return q, evictIDs, true
		}
		return append(q, msg), evictIDs, false
	}
	q = append(q, msg)
	for len(q) > maxTotal {
		if idx := slices.IndexFunc(q, isExternal); idx >= 0 {
			if id := idOf(q[idx]); id > 0 {
				evictIDs = append(evictIDs, id)
			}
			q = slices.Delete(q, idx, idx+1)
			continue
		}
		if id := idOf(q[0]); id > 0 {
			evictIDs = append(evictIDs, id)
		}
		if onOverflow != nil {
			onOverflow(q[0])
		}
		q = q[1:]
	}
	return slices.Clone(q), evictIDs, false
}

// PruneSendKey deletes sends[key] if it exceeded its TTL (ownerKeep for owner-scoped keys, managerKeep otherwise).
func PruneSendKey[S any](sends map[string]S, key string, now time.Time, atOf func(S) time.Time, ownerKeep, managerKeep time.Duration) bool {
	sent, ok := sends[key]
	if !ok {
		return false
	}
	keep := managerKeep
	if IsOwnerCarryKey(key) {
		keep = ownerKeep
	}
	if now.Sub(atOf(sent)) <= keep {
		return false
	}
	delete(sends, key)
	return true
}

// PruneConv removes items in later[conv] older than keep, returning their positive row IDs and whether onExpired
// returned true for any removed item.
func PruneConv[M any](
	later map[string][]M,
	conv string,
	now time.Time,
	keep time.Duration,
	queuedAt func(M) time.Time,
	idOf func(M) int64,
	onExpired func(M) bool,
) ([]int64, bool) {
	q := later[conv]
	if len(q) == 0 {
		return nil, false
	}
	var expiredIDs []int64
	noted := false
	q = slices.DeleteFunc(q, func(m M) bool {
		if now.Sub(queuedAt(m)) <= keep {
			return false
		}
		if id := idOf(m); id > 0 {
			expiredIDs = append(expiredIDs, id)
		}
		if onExpired != nil && onExpired(m) {
			noted = true
		}
		return true
	})
	if len(q) == 0 {
		delete(later, conv)
	} else {
		later[conv] = q
	}
	return expiredIDs, noted
}

// PruneAll removes all expired carry reservations and quiet relays across every conversation.
func PruneAll[M any, S any](
	later map[string][]M,
	sends map[string]S,
	now time.Time,
	itemKeep, ownerKeep, managerKeep time.Duration,
	queuedAt func(M) time.Time,
	idOf func(M) int64,
	atOf func(S) time.Time,
	onExpired func(conv string, m M) bool,
) ([]int64, []string, bool) {
	var expiredKeys []string
	for key := range sends {
		if PruneSendKey(sends, key, now, atOf, ownerKeep, managerKeep) {
			expiredKeys = append(expiredKeys, key)
		}
	}
	var expiredIDs []int64
	noted := false
	for conv := range later {
		ids, n := PruneConv(later, conv, now, itemKeep, queuedAt, idOf, func(m M) bool {
			return onExpired != nil && onExpired(conv, m)
		})
		expiredIDs = append(expiredIDs, ids...)
		noted = noted || n
	}
	return expiredIDs, expiredKeys, noted
}

// SettleQueue removes items matching items (via same) from q, returning the remaining slice, the removed items,
// their positive row IDs, and any DeferredWake senders whose deferred items for the conversation are now all gone.
func SettleQueue[M any](
	q, items []M,
	same func(a, b M) bool,
	idOf func(M) int64,
	wakeSender func(M) string,
) (rest, taken []M, deleteIDs []int64, dropWakeSenders []string, changed bool) {
	if len(items) == 0 || len(q) == 0 {
		return q, nil, nil, nil, false
	}
	rest = slices.DeleteFunc(slices.Clone(q), func(m M) bool {
		if slices.ContainsFunc(items, func(i M) bool { return same(i, m) }) {
			taken = append(taken, m)
			if id := idOf(m); id > 0 {
				deleteIDs = append(deleteIDs, id)
			}
			return true
		}
		return false
	})
	if len(rest) == len(q) {
		return q, nil, nil, nil, false
	}
	seen := map[string]bool{}
	for _, m := range items {
		sender := wakeSender(m)
		if sender == "" || seen[sender] {
			continue
		}
		seen[sender] = true
		if !slices.ContainsFunc(rest, func(r M) bool { return wakeSender(r) == sender }) {
			dropWakeSenders = append(dropWakeSenders, sender)
		}
	}
	return rest, taken, deleteIDs, dropWakeSenders, true
}

// FindExternalDup reports whether an external quiet note with onceID is already queued in q or was recently consumed.
func FindExternalDup[M any](
	q []M,
	to, onceID string,
	now time.Time,
	keep time.Duration,
	isExt func(M) bool,
	onceOf func(M) string,
	queuedAt func(M) time.Time,
	track *CarryTrack,
) (time.Time, bool) {
	if onceID == "" {
		return time.Time{}, false
	}
	if idx := slices.IndexFunc(q, func(old M) bool {
		return isExt(old) && onceOf(old) == onceID
	}); idx >= 0 {
		qa := queuedAt(q[idx])
		if qa.IsZero() {
			return now.Add(keep), true
		}
		return qa.Add(keep), true
	}
	if track != nil && track.WasConsumed(to, onceID, now) {
		return time.Time{}, true
	}
	return time.Time{}, false
}

// PersistSweep writes expired deletions and updated rows to ls during a kept-relay sweep.
func PersistSweep(
	ctx context.Context,
	ls LaterStore,
	expiredIDs []int64,
	expiredKeys []string,
	updates []db.RelayLaterRow,
	onWriteErr func(error),
) bool {
	if len(expiredIDs) > 0 || len(expiredKeys) > 0 {
		wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), WriteTimeout)
		err := ls.DeleteRelayLaterItems(wctx, expiredIDs, expiredKeys)
		cancel()
		if err != nil {
			if onWriteErr != nil {
				onWriteErr(err)
			}
			return false
		}
	}
	if len(updates) > 0 {
		wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), WriteTimeout)
		err := ls.UpdateRelayLaterItems(wctx, updates)
		cancel()
		if err != nil {
			if onWriteErr != nil {
				onWriteErr(err)
			}
			return false
		}
	}
	return true
}

// CanCarryOwner reports whether owner send params p represent a turn that reads messages (non-empty user text or
// images, not a slash command, not a meeting batch, and not a public channel turn).
func CanCarryOwner(p map[string]any, meeting bool) bool {
	if p == nil || meeting || p["public"] == true {
		return false
	}
	text, _ := p["text"].(string)
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "/") {
		return false
	}
	if trimmed != "" {
		return true
	}
	switch imgs := p["images"].(type) {
	case []any:
		return len(imgs) > 0
	case []proto.Image:
		return len(imgs) > 0
	}
	return false
}

// CarryTrack holds bounded in-memory tracking for recently consumed external quiet note keys,
// active owner sends carrying Later, and owner sends degraded during a transient read outage.
// Callers synchronize access under their relay mutex.
type CarryTrack struct {
	ownerInFlight map[string]map[string]time.Time
	ownerDegraded map[[2]string]time.Time
	consumed      map[[2]string]time.Time
}

// PruneConsumed drops expired post-consumption deduplication entries.
func (t *CarryTrack) PruneConsumed(now time.Time) {
	for k, at := range t.consumed {
		if now.Sub(at) >= ConsumedKeep {
			delete(t.consumed, k)
		}
	}
}

// WasConsumed reports whether (to, onceID) was settled within ConsumedKeep.
func (t *CarryTrack) WasConsumed(to, onceID string, now time.Time) bool {
	t.PruneConsumed(now)
	at, ok := t.consumed[[2]string{to, onceID}]
	return ok && now.Sub(at) < ConsumedKeep
}

// MarkConsumed records that an external quiet note (to, onceID) was settled at now.
func (t *CarryTrack) MarkConsumed(to, onceID string, now time.Time) {
	if to == "" || onceID == "" {
		return
	}
	t.PruneConsumed(now)
	if t.consumed == nil {
		t.consumed = map[[2]string]time.Time{}
	}
	k := [2]string{to, onceID}
	if _, exists := t.consumed[k]; !exists && len(t.consumed) >= ConsumedMax {
		var oldestKey [2]string
		var oldestAt time.Time
		for dk, at := range t.consumed {
			if oldestAt.IsZero() || at.Before(oldestAt) {
				oldestKey, oldestAt = dk, at
			}
		}
		delete(t.consumed, oldestKey)
	}
	t.consumed[k] = now
}

// MarkOwnerInFlight records that clientMsgID is actively in flight carrying Later[sid].
func (t *CarryTrack) MarkOwnerInFlight(sid, clientMsgID string, now time.Time) {
	t.HasOwnerInFlight(sid, now)
	if t.ownerInFlight == nil {
		t.ownerInFlight = map[string]map[string]time.Time{}
	}
	if t.ownerInFlight[sid] == nil {
		t.ownerInFlight[sid] = map[string]time.Time{}
	}
	t.ownerInFlight[sid][clientMsgID] = now
}

// ClearOwnerInFlight removes clientMsgID from sid's active in-flight carry set.
func (t *CarryTrack) ClearOwnerInFlight(sid, clientMsgID string) {
	m := t.ownerInFlight[sid]
	if m == nil {
		return
	}
	delete(m, clientMsgID)
	if len(m) == 0 {
		delete(t.ownerInFlight, sid)
	}
}

// HasOwnerInFlight prunes expired marks for sid and reports whether any owner send carrying Later[sid] is in flight.
func (t *CarryTrack) HasOwnerInFlight(sid string, now time.Time) bool {
	m := t.ownerInFlight[sid]
	if len(m) == 0 {
		return false
	}
	for id, at := range m {
		if now.Sub(at) >= OwnerWait {
			delete(m, id)
		}
	}
	if len(m) == 0 {
		delete(t.ownerInFlight, sid)
		return false
	}
	return true
}

// PruneOwnerDegraded drops expired relay-read-outage marks.
func (t *CarryTrack) PruneOwnerDegraded(now time.Time) {
	for k, at := range t.ownerDegraded {
		if now.Sub(at) >= OwnerWait {
			delete(t.ownerDegraded, k)
		}
	}
}

// MarkOwnerDegraded records that (sid, clientMsgID) proceeded without quiet relays during a read outage.
func (t *CarryTrack) MarkOwnerDegraded(sid, clientMsgID string, now time.Time) {
	t.PruneOwnerDegraded(now)
	if t.ownerDegraded == nil {
		t.ownerDegraded = map[[2]string]time.Time{}
	}
	k := [2]string{sid, clientMsgID}
	if _, exists := t.ownerDegraded[k]; !exists && len(t.ownerDegraded) >= OwnerDegradedMax {
		var oldestKey [2]string
		var oldestAt time.Time
		for dk, at := range t.ownerDegraded {
			if oldestAt.IsZero() || at.Before(oldestAt) {
				oldestKey, oldestAt = dk, at
			}
		}
		delete(t.ownerDegraded, oldestKey)
	}
	t.ownerDegraded[k] = now
}

// ClearOwnerDegraded removes any degraded mark for (sid, clientMsgID).
func (t *CarryTrack) ClearOwnerDegraded(sid, clientMsgID string) {
	delete(t.ownerDegraded, [2]string{sid, clientMsgID})
}

// TakeOwnerDegraded prunes expired marks and reports whether (sid, clientMsgID) had degraded, clearing it.
func (t *CarryTrack) TakeOwnerDegraded(sid, clientMsgID string, now time.Time) bool {
	t.PruneOwnerDegraded(now)
	k := [2]string{sid, clientMsgID}
	_, degraded := t.ownerDegraded[k]
	delete(t.ownerDegraded, k)
	return degraded
}
