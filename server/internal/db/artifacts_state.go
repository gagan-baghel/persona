package db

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

	"github.com/jackc/pgx/v5"
)

// Published page storage (#26565, docs/server/web-publishing.md): a published page keeps JSON values
// under keys in three scopes, "mine" (only the owner reads and writes), "public-read" (the owner writes, anyone with
// the link reads) and "guest-append" (#27556: while the owner has turned it on for the page, anyone with the link adds
// entries under keys the hub chooses, nobody edits them, everyone reads them and the owner deletes them). The data hangs on the stable artifact_id, never on the link token, so new versions, rollback,
// takedown, republishing with a new link and expiry all keep it; permanent deletion removes it in the same
// transaction (ON DELETE CASCADE). Pre-publish previews write to their own temporary table, removed with the preview.
//
// Every artifact call is scoped by (issuer, owner_subject, artifact_id): a page that belongs to another owner reads as
// ErrArtifactNotFound. Callers check who may call (the owner's page session, the owner's devices, the assistant's
// rules); this layer checks keys, values, revisions, the read-only lock and the quotas.

const (
	// ArtifactStateMine is the scope only the page's owner reads and writes.
	ArtifactStateMine = "mine"
	// ArtifactStatePublicRead is the scope the owner writes and anyone with the page's link reads.
	ArtifactStatePublicRead = "public-read"
	// ArtifactStateGuestAppend is the scope anyone with the page's link adds entries to while the owner has turned it
	// on (published_artifacts.guest_append_enabled); entries are never overwritten, and only the owner deletes them.
	ArtifactStateGuestAppend = "guest-append"

	// ArtifactStateByOwnerPage marks a write made by the owner from the published page itself.
	ArtifactStateByOwnerPage = "owner_page"
	// ArtifactStateByOwnerApp marks a change the owner made in a Persona app (the page's data panel).
	ArtifactStateByOwnerApp = "owner_app"
	// ArtifactStateByAssistant marks a write the assistant or an Agent made for the owner.
	ArtifactStateByAssistant = "assistant"
	// ArtifactStateByGuest marks a guest-append entry a visitor added.
	ArtifactStateByGuest = "guest"

	// ArtifactStateMaxKeyBytes is the longest key, in bytes.
	ArtifactStateMaxKeyBytes = 128

	// artifactGuestAppendIDBytes is the length of the id the hub puts after a guest-append entry's prefix: 13 digits of
	// Unix milliseconds, "-" and 12 hex digits, so keys sort in the order the entries were added.
	artifactGuestAppendIDBytes = 26
	// ArtifactGuestAppendMaxPrefixBytes is the longest prefix a page may put before a guest-append entry's id.
	ArtifactGuestAppendMaxPrefixBytes = ArtifactStateMaxKeyBytes - artifactGuestAppendIDBytes
)

var (
	// ErrArtifactStateConflict is an If-Match that did not hold; the returned error is an *ArtifactStateConflictError
	// carrying the current item.
	ErrArtifactStateConflict = errors.New("published page data changed")
	// ErrArtifactStateLocked is a page or assistant write while the owner has made the page's data read-only.
	ErrArtifactStateLocked = errors.New("published page data is read-only")
	// ErrArtifactStateQuotaExceeded is a write past the page, owner or hub limit.
	ErrArtifactStateQuotaExceeded = errors.New("published page data quota exceeded")
	// ErrArtifactStateValueTooLarge is one value past the per-value limit.
	ErrArtifactStateValueTooLarge = errors.New("published page data value too large")
	// ErrArtifactStateInvalidKey is a key outside ^[A-Za-z0-9._:/-]{1,128}$ or one containing "..".
	ErrArtifactStateInvalidKey = errors.New("invalid published page data key")
	// ErrArtifactStateInvalidValue is a value that is not JSON a page may store.
	ErrArtifactStateInvalidValue = errors.New("invalid published page data value")
	// ErrArtifactStateInvalidScope is a scope other than "mine", "public-read" and "guest-append".
	ErrArtifactStateInvalidScope = errors.New("invalid published page data scope")
	// ErrArtifactStateAppendOnly is a set of a key in the guest-append scope, whose entries are only ever added.
	ErrArtifactStateAppendOnly = errors.New("published page guest entries can only be added")
	// ErrArtifactGuestAppendDisabled is an append to a page whose owner has not turned the guest-append scope on.
	ErrArtifactGuestAppendDisabled = errors.New("published page does not accept guest entries")
	// ErrArtifactOwnerSessionInvalid is a claim code or session cookie that is unknown, used, expired, revoked, or
	// whose issuing device is gone.
	ErrArtifactOwnerSessionInvalid = errors.New("published page owner session is not valid")
)

// artifactStateQuotaLock serializes growth checks against the owner and hub totals (see UpsertArtifactBlobWithQuota).
const artifactStateQuotaLock = 781234902

// ArtifactStateConflictError is ErrArtifactStateConflict with the item as it is now (nil when the key does not exist).
type ArtifactStateConflictError struct {
	Current *ArtifactStateItem
}

func (e *ArtifactStateConflictError) Error() string { return ErrArtifactStateConflict.Error() }

// Is makes errors.Is(err, ErrArtifactStateConflict) hold.
func (e *ArtifactStateConflictError) Is(target error) bool { return target == ErrArtifactStateConflict }

// ArtifactStateItem is one stored value. Value is nil when listed without values. UpdatedBy is empty for preview data.
type ArtifactStateItem struct {
	Key       string
	Scope     string
	Value     json.RawMessage
	Revision  int64
	Bytes     int
	UpdatedBy string
	UpdatedAt time.Time
}

// ArtifactStateLimits are the quotas a write checks; a zero limit is not checked. For preview data, MaxPageBytes and
// MaxPageKeys are the preview's limits and the owner and hub totals are not checked. For a guest-append entry,
// MaxValueBytes, MaxPageBytes and MaxPageKeys are the guest scope's own caps (apart from the owner's page quota).
type ArtifactStateLimits struct {
	MaxValueBytes int
	MaxPageBytes  int64
	MaxPageKeys   int
	MaxOwnerBytes int64
	MaxHubBytes   int64
}

// ArtifactStateUsage is what one page stores, by scope.
type ArtifactStateUsage struct {
	MineBytes        int64
	MineKeys         int
	PublicReadBytes  int64
	PublicReadKeys   int
	GuestAppendBytes int64
	GuestAppendKeys  int
}

// Bytes is what the owner's side stores (mine and public-read): the total the page quota checks.
func (u ArtifactStateUsage) Bytes() int64 { return u.MineBytes + u.PublicReadBytes }

// Keys is the owner's side key count (mine and public-read).
func (u ArtifactStateUsage) Keys() int { return u.MineKeys + u.PublicReadKeys }

// TotalBytes is the page's total across every scope, guest entries included.
func (u ArtifactStateUsage) TotalBytes() int64 { return u.Bytes() + u.GuestAppendBytes }

// TotalKeys is the page's key count across every scope, guest entries included.
func (u ArtifactStateUsage) TotalKeys() int { return u.Keys() + u.GuestAppendKeys }

// ArtifactStateListOptions page through one scope in key order. Cursor is the previous page's NextCursor. With
// IncludeValues, MaxValueBytes (when > 0) ends a page before the values it returns pass that many bytes; the first item
// is always returned.
type ArtifactStateListOptions struct {
	Prefix        string
	Limit         int
	Cursor        string
	IncludeValues bool
	MaxValueBytes int
}

// ArtifactStateListPage is one page of a listing; NextCursor is empty after the last item.
type ArtifactStateListPage struct {
	Items      []ArtifactStateItem
	NextCursor string
}

// ArtifactStateWrite sets one key. IfMatch nil writes unconditionally; 0 creates the key only if it does not exist;
// n > 0 writes only if the key's revision is n. Value must already be normalized (NormalizeArtifactStateValue).
type ArtifactStateWrite struct {
	Scope   string
	Key     string
	Value   json.RawMessage
	IfMatch *int64
	By      string
	Limits  ArtifactStateLimits
	Now     time.Time
}

// ArtifactStateDelete deletes one key; IfMatch as in ArtifactStateWrite (0 succeeds only when the key is absent).
type ArtifactStateDelete struct {
	Scope   string
	Key     string
	IfMatch *int64
	By      string
	Now     time.Time
}

// ArtifactStateAppend adds one guest-append entry under Key, a fresh key from NewArtifactGuestAppendKey; an entry is
// never overwritten. By is ArtifactStateByGuest or ArtifactStateByOwnerPage; Limits carry the guest scope's caps.
type ArtifactStateAppend struct {
	Key    string
	Value  json.RawMessage
	By     string
	Limits ArtifactStateLimits
	Now    time.Time
}

// ValidArtifactStateScope reports whether scope is "mine", "public-read" or "guest-append".
func ValidArtifactStateScope(scope string) bool {
	return scope == ArtifactStateMine || scope == ArtifactStatePublicRead || scope == ArtifactStateGuestAppend
}

// NewArtifactGuestAppendKey is a fresh guest-append key: prefix (empty, or up to ArtifactGuestAppendMaxPrefixBytes of
// key characters, chosen by the page to group entries) then the Unix milliseconds of now and 48 random bits, so a
// listing returns entries in the order they were added and nobody can pick another entry's key.
func NewArtifactGuestAppendKey(prefix string, now time.Time) (string, error) {
	if !ValidArtifactStatePrefix(prefix) || len(prefix) > ArtifactGuestAppendMaxPrefixBytes {
		return "", ErrArtifactStateInvalidKey
	}
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	key := fmt.Sprintf("%s%013d-%s", prefix, max(now.UnixMilli(), 0)%1e13, hex.EncodeToString(raw[:]))
	if !ValidArtifactStateKey(key) {
		return "", ErrArtifactStateInvalidKey
	}
	return key, nil
}

// ValidArtifactStateKey reports whether key matches ^[A-Za-z0-9._:/-]{1,128}$ without "..".
func ValidArtifactStateKey(key string) bool {
	return key != "" && validArtifactStateKeyChars(key)
}

// ValidArtifactStatePrefix is ValidArtifactStateKey that also allows the empty prefix.
func ValidArtifactStatePrefix(prefix string) bool {
	return prefix == "" || validArtifactStateKeyChars(prefix)
}

func validArtifactStateKeyChars(s string) bool {
	if len(s) > ArtifactStateMaxKeyBytes || strings.Contains(s, "..") {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == '_', c == ':', c == '/', c == '-':
		default:
			return false
		}
	}
	return true
}

// NormalizeArtifactStateValue checks that raw is one JSON value and returns it compacted; its length is the value's
// size in bytes. Values are stored as written (a JSON column, not JSONB), so object key order survives a round trip.
func NormalizeArtifactStateValue(raw json.RawMessage) (json.RawMessage, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || !json.Valid(raw) {
		return nil, ErrArtifactStateInvalidValue
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return nil, ErrArtifactStateInvalidValue
	}
	return buf.Bytes(), nil
}

func checkArtifactStateTarget(scope, key string) error {
	if !ValidArtifactStateScope(scope) {
		return ErrArtifactStateInvalidScope
	}
	if !ValidArtifactStateKey(key) {
		return ErrArtifactStateInvalidKey
	}
	return nil
}

// likePrefix is prefix as a LIKE pattern: the key charset holds no '\' or '%', but '_' must be escaped.
func likePrefix(prefix string) string {
	return strings.ReplaceAll(prefix, "_", `\_`) + "%"
}

func artifactStateOwned(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, issuer, ownerSubject, artifactID string) error {
	var one int
	err := q.QueryRow(ctx, `SELECT 1 FROM published_artifacts WHERE artifact_id = $1 AND issuer = $2 AND owner_subject = $3`,
		artifactID, issuer, ownerSubject).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrArtifactNotFound
	}
	return err
}

const artifactStateItemCols = `state_key, scope, value_json, revision, size_bytes, updated_by, updated_at`

func scanArtifactStateItem(row pgx.Row) (ArtifactStateItem, error) {
	var it ArtifactStateItem
	var value []byte
	err := row.Scan(&it.Key, &it.Scope, &value, &it.Revision, &it.Bytes, &it.UpdatedBy, &it.UpdatedAt)
	if value != nil {
		it.Value = json.RawMessage(value)
	}
	return it, err
}

// GetArtifactState reads one key of an owner's page; ok is false when the key does not exist.
func (d *DB) GetArtifactState(ctx context.Context, issuer, ownerSubject, artifactID, scope, key string) (ArtifactStateItem, bool, error) {
	if err := checkArtifactStateTarget(scope, key); err != nil {
		return ArtifactStateItem{}, false, err
	}
	if err := artifactStateOwned(ctx, d.pool, issuer, ownerSubject, artifactID); err != nil {
		return ArtifactStateItem{}, false, err
	}
	it, err := scanArtifactStateItem(d.pool.QueryRow(ctx, `SELECT `+artifactStateItemCols+` FROM published_artifact_state
		WHERE artifact_id = $1 AND scope = $2 AND state_key = $3`, artifactID, scope, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return ArtifactStateItem{}, false, nil
	}
	return it, err == nil, err
}

// GetArtifactStateMany reads several keys of one scope; keys that do not exist are absent from the map.
func (d *DB) GetArtifactStateMany(ctx context.Context, issuer, ownerSubject, artifactID, scope string, keys []string) (map[string]ArtifactStateItem, error) {
	for _, k := range keys {
		if err := checkArtifactStateTarget(scope, k); err != nil {
			return nil, err
		}
	}
	if !ValidArtifactStateScope(scope) {
		return nil, ErrArtifactStateInvalidScope
	}
	if err := artifactStateOwned(ctx, d.pool, issuer, ownerSubject, artifactID); err != nil {
		return nil, err
	}
	return queryArtifactStateMap(ctx, d.pool, `SELECT `+artifactStateItemCols+` FROM published_artifact_state
		WHERE artifact_id = $1 AND scope = $2 AND state_key = ANY($3)`, artifactID, scope, keys)
}

func queryArtifactStateMap(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, sql string, args ...any) (map[string]ArtifactStateItem, error) {
	out := map[string]ArtifactStateItem{}
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		it, err := scanArtifactStateItem(rows)
		if err != nil {
			return nil, err
		}
		out[it.Key] = it
	}
	return out, rows.Err()
}

func normalizeArtifactStateList(scope string, opts ArtifactStateListOptions) (ArtifactStateListOptions, error) {
	if !ValidArtifactStateScope(scope) {
		return opts, ErrArtifactStateInvalidScope
	}
	if !ValidArtifactStatePrefix(opts.Prefix) || (opts.Cursor != "" && !ValidArtifactStateKey(opts.Cursor)) {
		return opts, ErrArtifactStateInvalidKey
	}
	if opts.Limit <= 0 {
		opts.Limit = 100
	}
	return opts, nil
}

// listArtifactStateRows runs a key-ordered listing query whose $1 is the owner column, then scope, LIKE pattern,
// cursor, include-values flag and limit.
func listArtifactStateRows(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, table, ownerCol, updatedBy, owner, scope string, opts ArtifactStateListOptions) (ArtifactStateListPage, error) {
	rows, err := q.Query(ctx, `SELECT state_key, scope, CASE WHEN $5 THEN value_json END, revision, size_bytes, `+updatedBy+`, updated_at
		FROM `+table+`
		WHERE `+ownerCol+` = $1 AND scope = $2 AND state_key LIKE $3 ESCAPE '\' AND state_key COLLATE "C" > $4
		ORDER BY state_key COLLATE "C"
		LIMIT $6`, owner, scope, likePrefix(opts.Prefix), opts.Cursor, opts.IncludeValues, opts.Limit+1)
	if err != nil {
		return ArtifactStateListPage{}, err
	}
	defer rows.Close()
	var page ArtifactStateListPage
	valueBytes := 0
	more := false
	for rows.Next() {
		it, err := scanArtifactStateItem(rows)
		if err != nil {
			return ArtifactStateListPage{}, err
		}
		if len(page.Items) == opts.Limit {
			more = true
			break
		}
		if opts.IncludeValues && opts.MaxValueBytes > 0 && len(page.Items) > 0 && valueBytes+len(it.Value) > opts.MaxValueBytes {
			more = true
			break
		}
		valueBytes += len(it.Value)
		page.Items = append(page.Items, it)
	}
	if err := rows.Err(); err != nil {
		return ArtifactStateListPage{}, err
	}
	if more && len(page.Items) > 0 {
		page.NextCursor = page.Items[len(page.Items)-1].Key
	}
	return page, nil
}

// ListArtifactState pages through one scope of an owner's page in byte order of the keys.
func (d *DB) ListArtifactState(ctx context.Context, issuer, ownerSubject, artifactID, scope string, opts ArtifactStateListOptions) (ArtifactStateListPage, error) {
	opts, err := normalizeArtifactStateList(scope, opts)
	if err != nil {
		return ArtifactStateListPage{}, err
	}
	if err := artifactStateOwned(ctx, d.pool, issuer, ownerSubject, artifactID); err != nil {
		return ArtifactStateListPage{}, err
	}
	return listArtifactStateRows(ctx, d.pool, "published_artifact_state", "artifact_id", "updated_by", artifactID, scope, opts)
}

// ExportArtifactState returns every item of an owner's page with its value, in scope then key order; scope "" is
// both scopes. The page quota bounds the result.
func (d *DB) ExportArtifactState(ctx context.Context, issuer, ownerSubject, artifactID, scope string) ([]ArtifactStateItem, error) {
	if scope != "" && !ValidArtifactStateScope(scope) {
		return nil, ErrArtifactStateInvalidScope
	}
	if err := artifactStateOwned(ctx, d.pool, issuer, ownerSubject, artifactID); err != nil {
		return nil, err
	}
	rows, err := d.pool.Query(ctx, `SELECT `+artifactStateItemCols+` FROM published_artifact_state
		WHERE artifact_id = $1 AND ($2 = '' OR scope = $2)
		ORDER BY scope COLLATE "C", state_key COLLATE "C"`, artifactID, scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ArtifactStateItem
	for rows.Next() {
		it, err := scanArtifactStateItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// lockArtifactStatePage checks that the owner's page exists and whether `by` may change it, then locks its usage row
// (creating it) and returns the usage and whether the page takes guest entries. The artifact row is taken FOR KEY
// SHARE: permanent deletion waits for the write, ordinary page updates (view counts, settings) do not.
func lockArtifactStatePage(ctx context.Context, tx pgx.Tx, issuer, ownerSubject, artifactID, by string) (ArtifactStateUsage, bool, error) {
	var locked, guestAppend bool
	err := tx.QueryRow(ctx, `SELECT owner_state_locked, guest_append_enabled FROM published_artifacts
		WHERE artifact_id = $1 AND issuer = $2 AND owner_subject = $3 FOR KEY SHARE`, artifactID, issuer, ownerSubject).Scan(&locked, &guestAppend)
	if errors.Is(err, pgx.ErrNoRows) {
		return ArtifactStateUsage{}, false, ErrArtifactNotFound
	}
	if err != nil {
		return ArtifactStateUsage{}, false, err
	}
	if locked && by != ArtifactStateByOwnerApp {
		return ArtifactStateUsage{}, false, ErrArtifactStateLocked
	}
	if _, err := tx.Exec(ctx, `INSERT INTO published_artifact_state_meta(artifact_id) VALUES ($1) ON CONFLICT (artifact_id) DO NOTHING`, artifactID); err != nil {
		return ArtifactStateUsage{}, false, err
	}
	var u ArtifactStateUsage
	err = tx.QueryRow(ctx, `SELECT `+artifactStateUsageCols+`
		FROM published_artifact_state_meta WHERE artifact_id = $1 FOR UPDATE`, artifactID).Scan(u.dest()...)
	return u, guestAppend, err
}

const artifactStateUsageCols = `mine_bytes, mine_keys, public_read_bytes, public_read_keys, guest_append_bytes, guest_append_keys`

func (u *ArtifactStateUsage) dest() []any {
	return []any{&u.MineBytes, &u.MineKeys, &u.PublicReadBytes, &u.PublicReadKeys, &u.GuestAppendBytes, &u.GuestAppendKeys}
}

// checkArtifactStateTotals checks growth by deltaBytes against the owner and hub totals of every scope, under the
// advisory lock that serializes such checks.
func checkArtifactStateTotals(ctx context.Context, tx pgx.Tx, issuer, ownerSubject string, deltaBytes int64, limits ArtifactStateLimits) error {
	if deltaBytes <= 0 || (limits.MaxOwnerBytes <= 0 && limits.MaxHubBytes <= 0) {
		return nil
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, artifactStateQuotaLock); err != nil {
		return err
	}
	var ownerBytes, hubBytes int64
	if err := tx.QueryRow(ctx, `SELECT
		COALESCE(SUM(`+artifactStateAllBytes+`) FILTER (WHERE a.issuer = $1 AND a.owner_subject = $2), 0),
		COALESCE(SUM(`+artifactStateAllBytes+`), 0)
		FROM published_artifact_state_meta m JOIN published_artifacts a ON a.artifact_id = m.artifact_id`,
		issuer, ownerSubject).Scan(&ownerBytes, &hubBytes); err != nil {
		return err
	}
	if limits.MaxOwnerBytes > 0 && ownerBytes+deltaBytes > limits.MaxOwnerBytes {
		return ErrArtifactStateQuotaExceeded
	}
	if limits.MaxHubBytes > 0 && hubBytes+deltaBytes > limits.MaxHubBytes {
		return ErrArtifactStateQuotaExceeded
	}
	return nil
}

// artifactStateAllBytes is one usage row's bytes across every scope.
const artifactStateAllBytes = `m.mine_bytes + m.public_read_bytes + m.guest_append_bytes`

func checkArtifactStateIfMatch(ifMatch *int64, cur ArtifactStateItem, exists bool) error {
	if ifMatch == nil {
		return nil
	}
	if (*ifMatch == 0 && !exists) || (*ifMatch > 0 && exists && cur.Revision == *ifMatch) {
		return nil
	}
	if !exists {
		return &ArtifactStateConflictError{}
	}
	c := cur
	return &ArtifactStateConflictError{Current: &c}
}

func validArtifactStateWriter(by string) bool {
	return by == ArtifactStateByOwnerPage || by == ArtifactStateByOwnerApp || by == ArtifactStateByAssistant
}

// SetArtifactState writes one key of an owner's page, checking the read-only lock (page and assistant writes), the
// If-Match revision and the value, page, owner and hub quotas in one transaction. The new revision is the old one plus
// one, or 1 for a new key. The guest-append scope is only ever appended to (AppendArtifactState).
func (d *DB) SetArtifactState(ctx context.Context, issuer, ownerSubject, artifactID string, in ArtifactStateWrite) (ArtifactStateItem, error) {
	if err := checkArtifactStateTarget(in.Scope, in.Key); err != nil {
		return ArtifactStateItem{}, err
	}
	if in.Scope == ArtifactStateGuestAppend {
		return ArtifactStateItem{}, ErrArtifactStateAppendOnly
	}
	if !validArtifactStateWriter(in.By) {
		return ArtifactStateItem{}, errors.New("unknown published page data writer")
	}
	value, err := NormalizeArtifactStateValue(in.Value)
	if err != nil {
		return ArtifactStateItem{}, err
	}
	if in.Limits.MaxValueBytes > 0 && len(value) > in.Limits.MaxValueBytes {
		return ArtifactStateItem{}, ErrArtifactStateValueTooLarge
	}
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var out ArtifactStateItem
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		usage, _, err := lockArtifactStatePage(ctx, tx, issuer, ownerSubject, artifactID, in.By)
		if err != nil {
			return err
		}
		cur, err := scanArtifactStateItem(tx.QueryRow(ctx, `SELECT `+artifactStateItemCols+` FROM published_artifact_state
			WHERE artifact_id = $1 AND scope = $2 AND state_key = $3 FOR UPDATE`, artifactID, in.Scope, in.Key))
		exists := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := checkArtifactStateIfMatch(in.IfMatch, cur, exists); err != nil {
			return err
		}
		deltaBytes := int64(len(value))
		deltaKeys := 1
		if exists {
			deltaBytes -= int64(cur.Bytes)
			deltaKeys = 0
		}
		if deltaKeys > 0 && in.Limits.MaxPageKeys > 0 && usage.Keys()+deltaKeys > in.Limits.MaxPageKeys {
			return ErrArtifactStateQuotaExceeded
		}
		if deltaBytes > 0 && in.Limits.MaxPageBytes > 0 && usage.Bytes()+deltaBytes > in.Limits.MaxPageBytes {
			return ErrArtifactStateQuotaExceeded
		}
		if err := checkArtifactStateTotals(ctx, tx, issuer, ownerSubject, deltaBytes, in.Limits); err != nil {
			return err
		}
		out, err = scanArtifactStateItem(tx.QueryRow(ctx, `INSERT INTO published_artifact_state(
				artifact_id, scope, state_key, value_json, size_bytes, revision, updated_by, created_at, updated_at)
			VALUES ($1, $2, $3, $4::json, $5, 1, $6, $7, $7)
			ON CONFLICT (artifact_id, scope, state_key) DO UPDATE SET
				value_json = EXCLUDED.value_json, size_bytes = EXCLUDED.size_bytes,
				revision = published_artifact_state.revision + 1,
				updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at
			RETURNING `+artifactStateItemCols, artifactID, in.Scope, in.Key, string(value), len(value), in.By, now))
		if err != nil {
			return err
		}
		return bumpArtifactStateMeta(ctx, tx, artifactID, in.Scope, deltaBytes, deltaKeys, now)
	})
	if err != nil {
		return ArtifactStateItem{}, err
	}
	return out, nil
}

func bumpArtifactStateMeta(ctx context.Context, tx pgx.Tx, artifactID, scope string, deltaBytes int64, deltaKeys int, now time.Time) error {
	if deltaBytes == 0 && deltaKeys == 0 {
		return nil
	}
	sql := `UPDATE published_artifact_state_meta SET mine_bytes = mine_bytes + $2, mine_keys = mine_keys + $3, updated_at = $4 WHERE artifact_id = $1`
	switch scope {
	case ArtifactStatePublicRead:
		sql = `UPDATE published_artifact_state_meta SET public_read_bytes = public_read_bytes + $2, public_read_keys = public_read_keys + $3, updated_at = $4 WHERE artifact_id = $1`
	case ArtifactStateGuestAppend:
		sql = `UPDATE published_artifact_state_meta SET guest_append_bytes = guest_append_bytes + $2, guest_append_keys = guest_append_keys + $3, updated_at = $4 WHERE artifact_id = $1`
	}
	_, err := tx.Exec(ctx, sql, artifactID, deltaBytes, deltaKeys, now)
	return err
}

func validArtifactStateAppender(by string) bool {
	return by == ArtifactStateByGuest || by == ArtifactStateByOwnerPage
}

// AppendArtifactState adds one entry to the guest-append scope of an owner's page in one transaction: the page must
// take guest entries and not be read-only, the value fits in.Limits.MaxValueBytes, and the scope's entries stay within
// in.Limits.MaxPageKeys and MaxPageBytes and the owner and hub totals. An entry already under in.Key (a duplicate key)
// is an *ArtifactStateConflictError; nothing is overwritten.
func (d *DB) AppendArtifactState(ctx context.Context, issuer, ownerSubject, artifactID string, in ArtifactStateAppend) (ArtifactStateItem, error) {
	value, err := checkArtifactStateAppend(in)
	if err != nil {
		return ArtifactStateItem{}, err
	}
	var out ArtifactStateItem
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		usage, guestAppend, err := lockArtifactStatePage(ctx, tx, issuer, ownerSubject, artifactID, in.By)
		if err != nil {
			return err
		}
		if !guestAppend {
			return ErrArtifactGuestAppendDisabled
		}
		if err := checkArtifactGuestCaps(usage, int64(len(value)), in.Limits); err != nil {
			return err
		}
		if err := checkArtifactStateTotals(ctx, tx, issuer, ownerSubject, int64(len(value)), in.Limits); err != nil {
			return err
		}
		out, err = scanArtifactStateItem(tx.QueryRow(ctx, `INSERT INTO published_artifact_state(
				artifact_id, scope, state_key, value_json, size_bytes, revision, updated_by, created_at, updated_at)
			VALUES ($1, $2, $3, $4::json, $5, 1, $6, $7, $7)
			ON CONFLICT (artifact_id, scope, state_key) DO NOTHING
			RETURNING `+artifactStateItemCols, artifactID, ArtifactStateGuestAppend, in.Key, string(value), len(value), in.By, in.Now))
		if errors.Is(err, pgx.ErrNoRows) {
			return &ArtifactStateConflictError{}
		}
		if err != nil {
			return err
		}
		return bumpArtifactStateMeta(ctx, tx, artifactID, ArtifactStateGuestAppend, int64(len(value)), 1, in.Now)
	})
	if err != nil {
		return ArtifactStateItem{}, err
	}
	return out, nil
}

// checkArtifactStateAppend checks an append's key, writer and value before any query, and returns the value compacted.
func checkArtifactStateAppend(in ArtifactStateAppend) (json.RawMessage, error) {
	if !ValidArtifactStateKey(in.Key) {
		return nil, ErrArtifactStateInvalidKey
	}
	if !validArtifactStateAppender(in.By) {
		return nil, errors.New("unknown published page guest entry writer")
	}
	if in.Now.IsZero() {
		return nil, errors.New("published page guest entry without a time")
	}
	value, err := NormalizeArtifactStateValue(in.Value)
	if err != nil {
		return nil, err
	}
	if in.Limits.MaxValueBytes > 0 && len(value) > in.Limits.MaxValueBytes {
		return nil, ErrArtifactStateValueTooLarge
	}
	return value, nil
}

// checkArtifactGuestCaps checks one more guest entry of size bytes against the guest scope's entry and byte caps.
func checkArtifactGuestCaps(usage ArtifactStateUsage, size int64, limits ArtifactStateLimits) error {
	if limits.MaxPageKeys > 0 && usage.GuestAppendKeys+1 > limits.MaxPageKeys {
		return ErrArtifactStateQuotaExceeded
	}
	if limits.MaxPageBytes > 0 && usage.GuestAppendBytes+size > limits.MaxPageBytes {
		return ErrArtifactStateQuotaExceeded
	}
	return nil
}

// DeleteArtifactState deletes one key of an owner's page; deleted is false when it did not exist. Page and assistant
// deletes respect the read-only lock; the owner's app does not.
func (d *DB) DeleteArtifactState(ctx context.Context, issuer, ownerSubject, artifactID string, in ArtifactStateDelete) (bool, error) {
	if err := checkArtifactStateTarget(in.Scope, in.Key); err != nil {
		return false, err
	}
	if !validArtifactStateWriter(in.By) {
		return false, errors.New("unknown published page data writer")
	}
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	deleted := false
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if _, _, err := lockArtifactStatePage(ctx, tx, issuer, ownerSubject, artifactID, in.By); err != nil {
			return err
		}
		cur, err := scanArtifactStateItem(tx.QueryRow(ctx, `DELETE FROM published_artifact_state
			WHERE artifact_id = $1 AND scope = $2 AND state_key = $3
			RETURNING `+artifactStateItemCols, artifactID, in.Scope, in.Key))
		exists := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := checkArtifactStateIfMatch(in.IfMatch, cur, exists); err != nil {
			return err // the transaction rolls the delete back
		}
		if !exists {
			return nil
		}
		deleted = true
		return bumpArtifactStateMeta(ctx, tx, artifactID, in.Scope, -int64(cur.Bytes), -1, now)
	})
	if err != nil {
		return false, err
	}
	return deleted, nil
}

// ClearArtifactState deletes every key of an owner's page in one scope ("" for all) and returns how many it deleted.
// It is the owner's own action from the app, so the read-only lock does not apply.
func (d *DB) ClearArtifactState(ctx context.Context, issuer, ownerSubject, artifactID, scope string, now time.Time) (int, error) {
	if scope != "" && !ValidArtifactStateScope(scope) {
		return 0, ErrArtifactStateInvalidScope
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	n := 0
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if _, _, err := lockArtifactStatePage(ctx, tx, issuer, ownerSubject, artifactID, ArtifactStateByOwnerApp); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM published_artifact_state WHERE artifact_id = $1 AND ($2 = '' OR scope = $2)`, artifactID, scope)
		if err != nil {
			return err
		}
		n = int(tag.RowsAffected())
		_, err = tx.Exec(ctx, `UPDATE published_artifact_state_meta SET
			mine_bytes = CASE WHEN $2 IN ('', 'mine') THEN 0 ELSE mine_bytes END,
			mine_keys = CASE WHEN $2 IN ('', 'mine') THEN 0 ELSE mine_keys END,
			public_read_bytes = CASE WHEN $2 IN ('', 'public-read') THEN 0 ELSE public_read_bytes END,
			public_read_keys = CASE WHEN $2 IN ('', 'public-read') THEN 0 ELSE public_read_keys END,
			guest_append_bytes = CASE WHEN $2 IN ('', 'guest-append') THEN 0 ELSE guest_append_bytes END,
			guest_append_keys = CASE WHEN $2 IN ('', 'guest-append') THEN 0 ELSE guest_append_keys END,
			updated_at = $3
			WHERE artifact_id = $1`, artifactID, scope, now)
		return err
	})
	return n, err
}

// SetArtifactGuestAppend turns the guest-append scope of an owner's page on or off and returns the page; a change
// bumps its revision. Turning it off keeps the entries (everyone still reads them and the owner can delete them), but
// nobody can add one until it is on again. Callers decide who may turn it on (the owner, or an owner-confirmed card).
func (d *DB) SetArtifactGuestAppend(ctx context.Context, issuer, ownerSubject, artifactID string, enabled bool, now time.Time) (PublishedArtifact, error) {
	return scanPublishedArtifact(d.pool.QueryRow(ctx, `UPDATE published_artifacts SET
			revision = revision + CASE WHEN guest_append_enabled = $4 THEN 0 ELSE 1 END,
			updated_at = CASE WHEN guest_append_enabled = $4 THEN updated_at ELSE $5 END,
			guest_append_enabled = $4
		WHERE artifact_id = $1 AND issuer = $2 AND owner_subject = $3
		RETURNING `+selectArtifactCols, artifactID, issuer, ownerSubject, enabled, now))
}

// ArtifactStateUsageFor is what an owner's page stores.
func (d *DB) ArtifactStateUsageFor(ctx context.Context, issuer, ownerSubject, artifactID string) (ArtifactStateUsage, error) {
	if err := artifactStateOwned(ctx, d.pool, issuer, ownerSubject, artifactID); err != nil {
		return ArtifactStateUsage{}, err
	}
	var u ArtifactStateUsage
	err := d.pool.QueryRow(ctx, `SELECT `+artifactStateUsageCols+`
		FROM published_artifact_state_meta WHERE artifact_id = $1`, artifactID).Scan(u.dest()...)
	if errors.Is(err, pgx.ErrNoRows) {
		return ArtifactStateUsage{}, nil
	}
	return u, err
}

// ArtifactStateUsagesForOwner is every page's usage for an owner, by artifact id; pages that store nothing are absent.
func (d *DB) ArtifactStateUsagesForOwner(ctx context.Context, issuer, ownerSubject string) (map[string]ArtifactStateUsage, error) {
	rows, err := d.pool.Query(ctx, `SELECT m.artifact_id, m.mine_bytes, m.mine_keys, m.public_read_bytes, m.public_read_keys,
		m.guest_append_bytes, m.guest_append_keys
		FROM published_artifact_state_meta m JOIN published_artifacts a ON a.artifact_id = m.artifact_id
		WHERE a.issuer = $1 AND a.owner_subject = $2`, issuer, ownerSubject)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]ArtifactStateUsage{}
	for rows.Next() {
		var id string
		var u ArtifactStateUsage
		if err := rows.Scan(append([]any{&id}, u.dest()...)...); err != nil {
			return nil, err
		}
		if u.TotalKeys() > 0 || u.TotalBytes() > 0 {
			out[id] = u
		}
	}
	return out, rows.Err()
}

// ArtifactStateTotals are the bytes an owner's pages store and the bytes every page on the hub stores, guest entries
// included.
func (d *DB) ArtifactStateTotals(ctx context.Context, issuer, ownerSubject string) (ownerBytes, hubBytes int64, err error) {
	err = d.pool.QueryRow(ctx, `SELECT
		COALESCE(SUM(`+artifactStateAllBytes+`) FILTER (WHERE a.issuer = $1 AND a.owner_subject = $2), 0),
		COALESCE(SUM(`+artifactStateAllBytes+`), 0)
		FROM published_artifact_state_meta m JOIN published_artifacts a ON a.artifact_id = m.artifact_id`,
		issuer, ownerSubject).Scan(&ownerBytes, &hubBytes)
	return ownerBytes, hubBytes, err
}

// ArtifactStateHubTotals are the bytes and keys every page on the hub stores (Hub Admin sees only these and per-page
// totals, never keys or values).
func (d *DB) ArtifactStateHubTotals(ctx context.Context) (totalBytes int64, totalKeys int64, err error) {
	err = d.pool.QueryRow(ctx, `SELECT COALESCE(SUM(`+artifactStateAllBytes+`), 0),
		COALESCE(SUM(m.mine_keys + m.public_read_keys + m.guest_append_keys), 0)
		FROM published_artifact_state_meta m`).Scan(&totalBytes, &totalKeys)
	return totalBytes, totalKeys, err
}

// --- Pre-publish preview data -------------------------------------------------------------------------------------
//
// A preview never reads or writes the page's real data, even when it previews a new version of an existing page.
// Its data lives in published_artifact_preview_state keyed by the preview token's hash and goes when the preview
// expires (SweepArtifactGarbage deletes the preview; ON DELETE CASCADE takes the data). The caller resolves the preview
// first (ResolveArtifactPreview); these calls only check that the preview row still exists.

func artifactPreviewExists(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, previewTokenHash string, now time.Time, lock bool) error {
	sql := `SELECT 1 FROM published_artifact_previews WHERE token_hash = $1 AND expires_at > $2`
	if lock {
		sql += ` FOR UPDATE`
	}
	var one int
	err := q.QueryRow(ctx, sql, previewTokenHash, now).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrArtifactNotFound
	}
	return err
}

const artifactPreviewStateItemCols = `state_key, scope, value_json, revision, size_bytes, '', updated_at`

// GetArtifactPreviewState reads one key of a preview's temporary data.
func (d *DB) GetArtifactPreviewState(ctx context.Context, previewTokenHash, scope, key string, now time.Time) (ArtifactStateItem, bool, error) {
	if err := checkArtifactStateTarget(scope, key); err != nil {
		return ArtifactStateItem{}, false, err
	}
	if err := artifactPreviewExists(ctx, d.pool, previewTokenHash, now, false); err != nil {
		return ArtifactStateItem{}, false, err
	}
	it, err := scanArtifactStateItem(d.pool.QueryRow(ctx, `SELECT `+artifactPreviewStateItemCols+` FROM published_artifact_preview_state
		WHERE preview_token_hash = $1 AND scope = $2 AND state_key = $3`, previewTokenHash, scope, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return ArtifactStateItem{}, false, nil
	}
	return it, err == nil, err
}

// GetArtifactPreviewStateMany reads several keys of a preview's temporary data.
func (d *DB) GetArtifactPreviewStateMany(ctx context.Context, previewTokenHash, scope string, keys []string, now time.Time) (map[string]ArtifactStateItem, error) {
	if !ValidArtifactStateScope(scope) {
		return nil, ErrArtifactStateInvalidScope
	}
	for _, k := range keys {
		if !ValidArtifactStateKey(k) {
			return nil, ErrArtifactStateInvalidKey
		}
	}
	if err := artifactPreviewExists(ctx, d.pool, previewTokenHash, now, false); err != nil {
		return nil, err
	}
	return queryArtifactStateMap(ctx, d.pool, `SELECT `+artifactPreviewStateItemCols+` FROM published_artifact_preview_state
		WHERE preview_token_hash = $1 AND scope = $2 AND state_key = ANY($3)`, previewTokenHash, scope, keys)
}

// ListArtifactPreviewState pages through one scope of a preview's temporary data.
func (d *DB) ListArtifactPreviewState(ctx context.Context, previewTokenHash, scope string, opts ArtifactStateListOptions, now time.Time) (ArtifactStateListPage, error) {
	opts, err := normalizeArtifactStateList(scope, opts)
	if err != nil {
		return ArtifactStateListPage{}, err
	}
	if err := artifactPreviewExists(ctx, d.pool, previewTokenHash, now, false); err != nil {
		return ArtifactStateListPage{}, err
	}
	return listArtifactStateRows(ctx, d.pool, "published_artifact_preview_state", "preview_token_hash", "''", previewTokenHash, scope, opts)
}

// ArtifactPreviewStateUsage is what a preview stores, by scope.
func (d *DB) ArtifactPreviewStateUsage(ctx context.Context, previewTokenHash string, now time.Time) (ArtifactStateUsage, error) {
	if err := artifactPreviewExists(ctx, d.pool, previewTokenHash, now, false); err != nil {
		return ArtifactStateUsage{}, err
	}
	return previewStateUsage(ctx, d.pool, previewTokenHash)
}

func previewStateUsage(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, previewTokenHash string) (ArtifactStateUsage, error) {
	var u ArtifactStateUsage
	err := q.QueryRow(ctx, `SELECT
		COALESCE(SUM(size_bytes) FILTER (WHERE scope = 'mine'), 0), COUNT(*) FILTER (WHERE scope = 'mine'),
		COALESCE(SUM(size_bytes) FILTER (WHERE scope = 'public-read'), 0), COUNT(*) FILTER (WHERE scope = 'public-read'),
		COALESCE(SUM(size_bytes) FILTER (WHERE scope = 'guest-append'), 0), COUNT(*) FILTER (WHERE scope = 'guest-append')
		FROM published_artifact_preview_state WHERE preview_token_hash = $1`, previewTokenHash).Scan(u.dest()...)
	return u, err
}

// SetArtifactPreviewState writes one key of a preview's temporary data; in.By is ignored and in.Limits' page limits
// are the preview's. The guest-append scope is only ever appended to (AppendArtifactPreviewState).
func (d *DB) SetArtifactPreviewState(ctx context.Context, previewTokenHash string, in ArtifactStateWrite) (ArtifactStateItem, error) {
	if err := checkArtifactStateTarget(in.Scope, in.Key); err != nil {
		return ArtifactStateItem{}, err
	}
	if in.Scope == ArtifactStateGuestAppend {
		return ArtifactStateItem{}, ErrArtifactStateAppendOnly
	}
	value, err := NormalizeArtifactStateValue(in.Value)
	if err != nil {
		return ArtifactStateItem{}, err
	}
	if in.Limits.MaxValueBytes > 0 && len(value) > in.Limits.MaxValueBytes {
		return ArtifactStateItem{}, ErrArtifactStateValueTooLarge
	}
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var out ArtifactStateItem
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := artifactPreviewExists(ctx, tx, previewTokenHash, now, true); err != nil {
			return err
		}
		cur, err := scanArtifactStateItem(tx.QueryRow(ctx, `SELECT `+artifactPreviewStateItemCols+` FROM published_artifact_preview_state
			WHERE preview_token_hash = $1 AND scope = $2 AND state_key = $3 FOR UPDATE`, previewTokenHash, in.Scope, in.Key))
		exists := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := checkArtifactStateIfMatch(in.IfMatch, cur, exists); err != nil {
			return err
		}
		usage, err := previewStateUsage(ctx, tx, previewTokenHash)
		if err != nil {
			return err
		}
		deltaBytes := int64(len(value))
		deltaKeys := 1
		if exists {
			deltaBytes -= int64(cur.Bytes)
			deltaKeys = 0
		}
		if deltaKeys > 0 && in.Limits.MaxPageKeys > 0 && usage.Keys()+deltaKeys > in.Limits.MaxPageKeys {
			return ErrArtifactStateQuotaExceeded
		}
		if deltaBytes > 0 && in.Limits.MaxPageBytes > 0 && usage.Bytes()+deltaBytes > in.Limits.MaxPageBytes {
			return ErrArtifactStateQuotaExceeded
		}
		out, err = scanArtifactStateItem(tx.QueryRow(ctx, `INSERT INTO published_artifact_preview_state(
				preview_token_hash, scope, state_key, value_json, size_bytes, revision, updated_at)
			VALUES ($1, $2, $3, $4::json, $5, 1, $6)
			ON CONFLICT (preview_token_hash, scope, state_key) DO UPDATE SET
				value_json = EXCLUDED.value_json, size_bytes = EXCLUDED.size_bytes,
				revision = published_artifact_preview_state.revision + 1, updated_at = EXCLUDED.updated_at
			RETURNING `+artifactPreviewStateItemCols, previewTokenHash, in.Scope, in.Key, string(value), len(value), now))
		return err
	})
	if err != nil {
		return ArtifactStateItem{}, err
	}
	return out, nil
}

// AppendArtifactPreviewState adds one guest-append entry to a preview's temporary data, so the owner can try a page's
// guest input before publishing it: always allowed in a preview, within in.Limits' guest caps.
func (d *DB) AppendArtifactPreviewState(ctx context.Context, previewTokenHash string, in ArtifactStateAppend) (ArtifactStateItem, error) {
	value, err := checkArtifactStateAppend(in)
	if err != nil {
		return ArtifactStateItem{}, err
	}
	var out ArtifactStateItem
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := artifactPreviewExists(ctx, tx, previewTokenHash, in.Now, true); err != nil {
			return err
		}
		usage, err := previewStateUsage(ctx, tx, previewTokenHash)
		if err != nil {
			return err
		}
		if err := checkArtifactGuestCaps(usage, int64(len(value)), in.Limits); err != nil {
			return err
		}
		out, err = scanArtifactStateItem(tx.QueryRow(ctx, `INSERT INTO published_artifact_preview_state(
				preview_token_hash, scope, state_key, value_json, size_bytes, revision, updated_at)
			VALUES ($1, $2, $3, $4::json, $5, 1, $6)
			ON CONFLICT (preview_token_hash, scope, state_key) DO NOTHING
			RETURNING `+artifactPreviewStateItemCols, previewTokenHash, ArtifactStateGuestAppend, in.Key, string(value), len(value), in.Now))
		if errors.Is(err, pgx.ErrNoRows) {
			return &ArtifactStateConflictError{}
		}
		return err
	})
	if err != nil {
		return ArtifactStateItem{}, err
	}
	return out, nil
}

// DeleteArtifactPreviewState deletes one key of a preview's temporary data.
func (d *DB) DeleteArtifactPreviewState(ctx context.Context, previewTokenHash string, in ArtifactStateDelete) (bool, error) {
	if err := checkArtifactStateTarget(in.Scope, in.Key); err != nil {
		return false, err
	}
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	deleted := false
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := artifactPreviewExists(ctx, tx, previewTokenHash, now, true); err != nil {
			return err
		}
		cur, err := scanArtifactStateItem(tx.QueryRow(ctx, `DELETE FROM published_artifact_preview_state
			WHERE preview_token_hash = $1 AND scope = $2 AND state_key = $3
			RETURNING `+artifactPreviewStateItemCols, previewTokenHash, in.Scope, in.Key))
		exists := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := checkArtifactStateIfMatch(in.IfMatch, cur, exists); err != nil {
			return err
		}
		deleted = exists
		return nil
	})
	if err != nil {
		return false, err
	}
	return deleted, nil
}

// --- Owner browser sessions on the publishing origin --------------------------------------------------------------
//
// A session starts as a one-time claim code (60 seconds) minted for an admitted owner device, and is activated when
// the browser opens the claim link on the publishing origin: the hub then sets a cookie holding a new 256-bit session
// id, of which only the hash is stored. Every request re-checks that the session is not revoked or expired and that
// the issuing device is still a live interactive owner device (removing the device ends its sessions at once).

// ArtifactOwnerClaim is a new claim code to store; hashes only.
type ArtifactOwnerClaim struct {
	SessionID      string
	Issuer         string
	OwnerSubject   string
	CredentialID   string
	ClaimCodeHash  string
	ClaimExpiresAt time.Time
	ReturnTo       string
	CreatedAt      time.Time
}

// ArtifactOwnerSession is an active owner session on the publishing origin.
type ArtifactOwnerSession struct {
	SessionID    string
	Issuer       string
	OwnerSubject string
	CredentialID string
	ReturnTo     string
	ExpiresAt    time.Time
}

// CreateArtifactOwnerClaim stores a claim code for an admitted owner device.
func (d *DB) CreateArtifactOwnerClaim(ctx context.Context, c ArtifactOwnerClaim) error {
	if c.SessionID == "" || c.Issuer == "" || c.OwnerSubject == "" || c.CredentialID == "" || c.ClaimCodeHash == "" || c.ReturnTo == "" {
		return errors.New("incomplete published page owner claim")
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = time.Now().UTC()
	}
	_, err := d.pool.Exec(ctx, `INSERT INTO published_artifact_owner_sessions(
		session_id, issuer, owner_subject, credential_id, claim_code_hash, claim_expires_at, return_to, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		c.SessionID, c.Issuer, c.OwnerSubject, c.CredentialID, c.ClaimCodeHash, c.ClaimExpiresAt, c.ReturnTo, c.CreatedAt)
	return err
}

// artifactOwnerCredentialLive is the check the session's issuing device must pass on every use: a live interactive
// human device, still bound to the session's owner (or, on a single-user hub, the hub still has no enrolled owners).
func artifactOwnerCredentialLive(issuer, ownerSubject, role, kind, machineID string, tokenLive bool, bindingSubject string, bindingActive, singleUser bool) bool {
	if !tokenLive || !ArtifactHumanOwnerCredential(role, kind, machineID) {
		return false
	}
	if ownerSubject == artifactSingleUserPrefix+issuer {
		return singleUser
	}
	return bindingActive && bindingSubject == ownerSubject
}

const artifactOwnerSessionJoin = `FROM published_artifact_owner_sessions s
	LEFT JOIN device_tokens t ON t.id = s.credential_id
	LEFT JOIN owner_bindings b ON b.credential_id = s.credential_id AND b.issuer = s.issuer`

const artifactOwnerSessionCols = `s.session_id, s.issuer, s.owner_subject, s.credential_id, s.return_to, s.expires_at,
	COALESCE(t.role, ''), COALESCE(t.kind, ''), COALESCE(t.machine_id, ''),
	COALESCE(t.revoked_at IS NULL AND (t.expires_at IS NULL OR t.expires_at > $2), false),
	COALESCE(b.subject::text, ''), COALESCE(b.retired_at IS NULL, false),
	NOT EXISTS (SELECT 1 FROM owner_subjects o WHERE o.issuer = s.issuer)`

func scanArtifactOwnerSession(row pgx.Row) (ArtifactOwnerSession, bool, error) {
	var s ArtifactOwnerSession
	var expires *time.Time
	var role, kind, machine, bindingSubject string
	var tokenLive, bindingActive, single bool
	err := row.Scan(&s.SessionID, &s.Issuer, &s.OwnerSubject, &s.CredentialID, &s.ReturnTo, &expires,
		&role, &kind, &machine, &tokenLive, &bindingSubject, &bindingActive, &single)
	if errors.Is(err, pgx.ErrNoRows) {
		return ArtifactOwnerSession{}, false, nil
	}
	if err != nil {
		return ArtifactOwnerSession{}, false, err
	}
	if expires != nil {
		s.ExpiresAt = *expires
	}
	return s, artifactOwnerCredentialLive(s.Issuer, s.OwnerSubject, role, kind, machine, tokenLive, bindingSubject, bindingActive, single), nil
}

// ClaimArtifactOwnerSession activates the session of an unused, unexpired claim code whose device is still live,
// storing the new cookie's session id hash; the session then lasts ttl. A used, expired, revoked or unknown code, or
// one whose device is gone, is ErrArtifactOwnerSessionInvalid.
func (d *DB) ClaimArtifactOwnerSession(ctx context.Context, claimCodeHash, cookieSIDHash, userAgent string, ttl time.Duration, now time.Time) (ArtifactOwnerSession, error) {
	if claimCodeHash == "" || cookieSIDHash == "" || ttl <= 0 {
		return ArtifactOwnerSession{}, ErrArtifactOwnerSessionInvalid
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if len(userAgent) > 200 {
		userAgent = strings.ToValidUTF8(userAgent[:200], "")
	}
	var out ArtifactOwnerSession
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		s, live, err := scanArtifactOwnerSession(tx.QueryRow(ctx, `SELECT `+artifactOwnerSessionCols+` `+artifactOwnerSessionJoin+`
			WHERE s.claim_code_hash = $1 AND s.cookie_sid_hash IS NULL AND s.revoked_at IS NULL AND s.claim_expires_at > $2
			FOR UPDATE OF s`, claimCodeHash, now))
		if err != nil {
			return err
		}
		if s.SessionID == "" || !live {
			return ErrArtifactOwnerSessionInvalid
		}
		expires := now.Add(ttl)
		if _, err := tx.Exec(ctx, `UPDATE published_artifact_owner_sessions
			SET cookie_sid_hash = $2, activated_at = $3, expires_at = $4, last_seen_at = $3, user_agent = $5
			WHERE session_id = $1`, s.SessionID, cookieSIDHash, now, expires, userAgent); err != nil {
			return err
		}
		s.ExpiresAt = expires
		out = s
		return nil
	})
	if err != nil {
		return ArtifactOwnerSession{}, err
	}
	return out, nil
}

// LookupArtifactOwnerSession returns the active session for a cookie's session id hash. When less than ttl-renewAfter
// is left of it, it is extended to now+ttl and renewed is true (the caller sends the cookie again).
func (d *DB) LookupArtifactOwnerSession(ctx context.Context, cookieSIDHash string, ttl, renewAfter time.Duration, now time.Time) (ArtifactOwnerSession, bool, error) {
	if cookieSIDHash == "" {
		return ArtifactOwnerSession{}, false, ErrArtifactOwnerSessionInvalid
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	s, live, err := scanArtifactOwnerSession(d.pool.QueryRow(ctx, `SELECT `+artifactOwnerSessionCols+` `+artifactOwnerSessionJoin+`
		WHERE s.cookie_sid_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > $2`, cookieSIDHash, now))
	if err != nil {
		return ArtifactOwnerSession{}, false, err
	}
	if s.SessionID == "" || !live {
		return ArtifactOwnerSession{}, false, ErrArtifactOwnerSessionInvalid
	}
	if ttl <= 0 || !s.ExpiresAt.Before(now.Add(ttl-renewAfter)) {
		return s, false, nil
	}
	expires := now.Add(ttl)
	tag, err := d.pool.Exec(ctx, `UPDATE published_artifact_owner_sessions SET expires_at = $2, last_seen_at = $3
		WHERE session_id = $1 AND revoked_at IS NULL AND expires_at < $2`, s.SessionID, expires, now)
	if err != nil {
		return ArtifactOwnerSession{}, false, err
	}
	if tag.RowsAffected() == 0 {
		return s, false, nil
	}
	s.ExpiresAt = expires
	return s, true, nil
}

// RevokeArtifactOwnerSession ends the session a cookie names (signing out of pages in one browser).
func (d *DB) RevokeArtifactOwnerSession(ctx context.Context, cookieSIDHash string, now time.Time) (bool, error) {
	if cookieSIDHash == "" {
		return false, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	tag, err := d.pool.Exec(ctx, `UPDATE published_artifact_owner_sessions SET revoked_at = $2
		WHERE cookie_sid_hash = $1 AND revoked_at IS NULL`, cookieSIDHash, now)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// RevokeAllArtifactOwnerSessions ends every page session and unused claim code of an owner and returns how many.
func (d *DB) RevokeAllArtifactOwnerSessions(ctx context.Context, issuer, ownerSubject string, now time.Time) (int64, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	tag, err := d.pool.Exec(ctx, `UPDATE published_artifact_owner_sessions SET revoked_at = $3
		WHERE issuer = $1 AND owner_subject = $2 AND revoked_at IS NULL`, issuer, ownerSubject, now)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// artifactOwnerSessionRetention is how long an expired or revoked session row is kept before the sweep removes it.
const artifactOwnerSessionRetention = 7 * 24 * time.Hour

func sweepArtifactOwnerSessions(ctx context.Context, tx pgx.Tx, now time.Time) error {
	_, err := tx.Exec(ctx, `DELETE FROM published_artifact_owner_sessions
		WHERE (cookie_sid_hash IS NULL AND claim_expires_at <= $1)
		   OR expires_at <= $2
		   OR revoked_at <= $2`, now, now.Add(-artifactOwnerSessionRetention))
	return err
}
