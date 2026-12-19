package db

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/repositorywire"
)

// PersonalTodoFields is the stored personal checklist membership and details.
type PersonalTodoFields struct {
	Section          string
	Checklist        json.RawMessage
	Handoffs         json.RawMessage
	MaterialReceipts json.RawMessage
}

// PersonalTodoFieldsEdit holds the supplied checklist fields. Nil leaves a field unchanged.
type PersonalTodoFieldsEdit struct {
	Section          *string
	Checklist        json.RawMessage
	MaterialReceipts json.RawMessage
}

// CreatePersonalTodo commits the to-do and its personal checklist details together.
func (d *DB) CreatePersonalTodo(ctx context.Context, t TodoRow, edit PersonalTodoFieldsEdit) error {
	return d.Transaction(ctx, func(tx pgx.Tx) error {
		if err := CreateTodoTx(ctx, tx, t); err != nil {
			return err
		}
		return upsertPersonalTodoFieldsTx(ctx, tx, t.ID, edit)
	})
}

// upsertPersonalTodoFieldsTx saves the supplied details, creating membership for an eligible legacy to-do.
func upsertPersonalTodoFieldsTx(ctx context.Context, tx pgx.Tx, id string, edit PersonalTodoFieldsEdit) error {
	if edit.MaterialReceipts != nil {
		stored, err := PersonalTodoMaterialReceiptsTx(ctx, tx, id)
		if err != nil {
			return err
		}
		merged, err := mergePersonalTodoMaterialReceipts(stored, edit.MaterialReceipts)
		if err != nil {
			return err
		}
		edit.MaterialReceipts = merged
	}
	_, err := tx.Exec(ctx, `INSERT INTO pt_items (todo_id, section, checklist, material_receipts)
		VALUES ($1, COALESCE($2, ''), COALESCE($3, '[]'::jsonb), COALESCE($4, '{}'::jsonb))
		ON CONFLICT (todo_id) DO UPDATE SET section = COALESCE($2, pt_items.section),
			checklist = COALESCE($3, pt_items.checklist),
			material_receipts = COALESCE($4, pt_items.material_receipts)
		WHERE (pt_items.section, pt_items.checklist, pt_items.material_receipts) IS DISTINCT FROM
			(COALESCE($2, pt_items.section), COALESCE($3, pt_items.checklist), COALESCE($4, pt_items.material_receipts))`,
		id, edit.Section, edit.Checklist, edit.MaterialReceipts)
	return err
}

// personalTodoMaterialReceipt is the recorded evidence for one source URL.
type personalTodoMaterialReceipt struct {
	URL          string     `json:"url"`
	CanonicalRef string     `json:"canonical_ref,omitempty"`
	ReadRevision string     `json:"read_revision,omitempty"`
	DigestID     string     `json:"digest_id,omitempty"`
	VerifiedAt   *time.Time `json:"verified_at,omitempty"`
	URLAliases   []string   `json:"url_aliases,omitempty"`
}

func mergePersonalTodoMaterialReceipts(stored, incoming json.RawMessage) (json.RawMessage, error) {
	merged := make(map[string]json.RawMessage)
	decoded := make(map[string]personalTodoMaterialReceipt)
	for _, batch := range []json.RawMessage{stored, incoming} {
		if len(batch) == 0 {
			continue
		}
		receipts, err := materialReceiptObject(batch)
		if err != nil {
			return nil, err
		}
		for _, oldKey := range slices.Sorted(maps.Keys(receipts)) {
			fields, err := materialReceiptObject(receipts[oldKey])
			if err != nil {
				return nil, err
			}
			var next personalTodoMaterialReceipt
			if err := json.Unmarshal(receipts[oldKey], &next); err != nil {
				return nil, fmt.Errorf("personal todo material receipts: %w", err)
			}
			next.URL = strings.TrimSpace(next.URL)
			next.ReadRevision = strings.TrimSpace(next.ReadRevision)
			next.DigestID = strings.TrimSpace(next.DigestID)
			for field, value := range fields {
				fields[field], err = json.Marshal(value)
				if err != nil {
					return nil, err
				}
			}
			key, rekeyed := personalTodoMaterialReceiptKey(oldKey, next)
			if key == "" {
				return nil, errors.New("personal todo material receipt requires a URL or canonical reference")
			}
			if rekeyed {
				next.DigestID = ""
			}
			previous, exists := decoded[key]
			if exists {
				priorFields, err := materialReceiptObject(merged[key])
				if err != nil {
					return nil, err
				}
				if !personalTodoMaterialReceiptNewer(next, previous) {
					next, previous = previous, next
					fields, priorFields = priorFields, fields
				}
				if samePersonalTodoMaterialRevision(next, previous) {
					if next.DigestID == "" || previous.DigestID != "" && previous.DigestID < next.DigestID {
						next.DigestID = previous.DigestID
					}
					preserveMaterialReceiptFields(fields, priorFields)
				}
			}
			next.CanonicalRef = key
			if next.VerifiedAt != nil {
				next.VerifiedAt = new(next.VerifiedAt.UTC())
			}
			next.URLAliases = materialReceiptAliases(next, previous)
			for field := range fields {
				if isPersonalTodoMaterialReceiptField(field) {
					delete(fields, field)
				}
			}
			header, err := json.Marshal(next)
			if err != nil {
				return nil, err
			}
			normalizedHeader, err := materialReceiptObject(header)
			if err != nil {
				return nil, err
			}
			maps.Copy(fields, normalizedHeader)
			raw, err := json.Marshal(fields)
			if err != nil {
				return nil, err
			}
			decoded[key], merged[key] = next, raw
		}
	}
	return json.Marshal(merged)
}

func isPersonalTodoMaterialReceiptField(field string) bool {
	for _, known := range [...]string{"url", "canonical_ref", "read_revision", "verified_at", "digest_id", "url_aliases"} {
		if strings.EqualFold(field, known) {
			return true
		}
	}
	return false
}

func preserveMaterialReceiptFields(fields, prior map[string]json.RawMessage) {
	for field, value := range prior {
		if isPersonalTodoMaterialReceiptField(field) {
			continue
		}
		current := fields[field]
		if len(current) == 0 || lessMaterialReceiptValue(value, current) {
			fields[field] = value
		}
	}
}

func lessMaterialReceiptValue(first, second json.RawMessage) bool {
	empty := func(value json.RawMessage) bool { return string(value) == `null` || string(value) == `""` }
	if empty(first) != empty(second) {
		return !empty(first)
	}
	return bytes.Compare(first, second) < 0
}

func materialReceiptAliases(current, other personalTodoMaterialReceipt) []string {
	canonicalURL := NormalizePersonalTodoMaterialRef(current.URL)
	aliases := make([]string, 0, len(current.URLAliases)+len(other.URLAliases)+1)
	for _, urls := range [][]string{current.URLAliases, other.URLAliases, {other.URL}} {
		for _, ref := range urls {
			if normalized := NormalizePersonalTodoMaterialRef(ref); normalized != "" && normalized != canonicalURL {
				aliases = append(aliases, normalized)
			}
		}
	}
	slices.Sort(aliases)
	return slices.Compact(aliases)
}

// NormalizePersonalTodoMaterialReceipts projects old URL-keyed records by canonical reference.
func NormalizePersonalTodoMaterialReceipts(raw json.RawMessage) (json.RawMessage, error) {
	return mergePersonalTodoMaterialReceipts(raw, nil)
}

func materialReceiptObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, fmt.Errorf("personal todo material receipts require JSON objects: %w", err)
	}
	if fields == nil {
		return nil, errors.New("personal todo material receipts require JSON objects")
	}
	return fields, nil
}

func personalTodoMaterialReceiptKey(oldKey string, receipt personalTodoMaterialReceipt) (string, bool) {
	explicit := NormalizePersonalTodoMaterialRef(receipt.CanonicalRef)
	legacy := explicit
	if legacy == "" {
		legacy = NormalizePersonalTodoMaterialRef(oldKey)
	}
	target := personalTodoMaterialTarget(explicit, receipt.URL)
	return target, legacy != "" && legacy != target
}

// NormalizePersonalTodoMaterialReceiptRef resolves the key for a newly submitted receipt.
func NormalizePersonalTodoMaterialReceiptRef(ref, link string) string {
	return personalTodoMaterialTarget(NormalizePersonalTodoMaterialRef(ref), link)
}

func personalTodoMaterialTarget(explicit, link string) string {
	linkKey := NormalizePersonalTodoMaterialRef(link)
	if explicit == "" || explicit == linkKey {
		return linkKey
	}
	parsed, err := url.Parse(strings.TrimSpace(link))
	if err != nil || !personalTodoHTTPURL(parsed) {
		return explicit
	}
	if explicit == personalTodoOldURLKey(*parsed) {
		return linkKey
	}
	root, _, ok := repositorywire.NormalizeTaskLinkURL(link)
	otherRoot, _, otherOK := repositorywire.NormalizeTaskLinkURL(explicit)
	if !ok || !otherOK {
		return explicit
	}
	if root == otherRoot {
		return linkKey
	}
	if port := parsed.Port(); port != "" {
		parsed.Host = strings.TrimSuffix(parsed.Host, ":"+port)
		if oldRoot, _, ok := repositorywire.NormalizeTaskLinkURL(parsed.String()); ok && oldRoot == otherRoot {
			return linkKey
		}
	}
	return explicit
}

func personalTodoOldURLKey(parsed url.URL) string {
	parsed.Host = strings.ToLower(parsed.Host)
	parsed.RawQuery, parsed.ForceQuery, parsed.Fragment, parsed.RawFragment = "", false, "", ""
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	parsed.RawPath = strings.TrimRight(parsed.RawPath, "/")
	return NormalizePersonalTodoMaterialRef(parsed.String())
}

func personalTodoHTTPURL(parsed *url.URL) bool {
	return parsed.Hostname() != "" && (parsed.Scheme == "https" || parsed.Scheme == "http")
}

// NormalizePersonalTodoMaterialRef normalizes URL references and trims opaque source identifiers.
func NormalizePersonalTodoMaterialRef(ref string) string {
	ref = strings.TrimSpace(ref)
	parsed, err := url.Parse(ref)
	if err != nil || !personalTodoHTTPURL(parsed) {
		return ref
	}
	parsed.Host = strings.ToLower(parsed.Host)
	if port := parsed.Port(); parsed.Scheme == "https" && port == "443" || parsed.Scheme == "http" && port == "80" {
		parsed.Host = strings.TrimSuffix(parsed.Host, ":"+port)
	}
	parsed.ForceQuery, parsed.Fragment, parsed.RawFragment = false, "", ""
	path := parsed.EscapedPath()
	if trimmed := strings.TrimRight(path, "/"); trimmed != path {
		parsed.Path, _ = url.PathUnescape(trimmed)
		parsed.RawPath = trimmed
	}
	if PersonalTodoLarkMaterial(parsed) {
		parsed.RawQuery = ""
	} else if parsed.RawQuery != "" {
		parsed.RawQuery = personalTodoMaterialQuery(parsed.RawQuery)
	}
	if root, _, purePath := repositorywire.GitHubTaskRoot(parsed); purePath && parsed.RawQuery == "" {
		return root
	}
	return parsed.String()
}

// PersonalTodoLarkMaterial reports whether the URL path identifies a Feishu or Lark document.
func PersonalTodoLarkMaterial(parsed *url.URL) bool {
	host := strings.ToLower(parsed.Hostname())
	path, token, found := strings.Cut(strings.TrimPrefix(strings.TrimRight(parsed.Path, "/"), "/"), "/")
	if !found || token == "" || strings.Contains(token, "/") {
		return false
	}
	switch path {
	case "wiki":
		if strings.EqualFold(token, "space") || strings.EqualFold(token, "settings") {
			return false
		}
	case "doc", "docs", "docx", "minutes":
	default:
		return false
	}
	for _, domain := range []string{"feishu.cn", "larksuite.com", "larkoffice.com"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

func personalTodoMaterialQuery(raw string) string {
	values := make(url.Values)
	for pair := range strings.SplitSeq(raw, "&") {
		if pair == "" {
			continue
		}
		rawKey, rawValue, _ := strings.Cut(pair, "=")
		key := personalTodoUnescapeQuery(rawKey)
		lowerKey := strings.ToLower(key)
		switch lowerKey {
		case "from", "spm", "fbclid", "gclid":
			continue
		}
		if strings.HasPrefix(lowerKey, "utm_") {
			continue
		}
		values.Add(key, personalTodoUnescapeQuery(rawValue))
	}
	for _, list := range values {
		slices.Sort(list)
	}
	return values.Encode()
}

func personalTodoUnescapeQuery(raw string) string {
	if decoded, err := url.QueryUnescape(raw); err == nil {
		return decoded
	}
	var escaped strings.Builder
	isHex := func(char byte) bool {
		return char >= '0' && char <= '9' || char >= 'a' && char <= 'f' || char >= 'A' && char <= 'F'
	}
	for index := 0; index < len(raw); index++ {
		if raw[index] == '%' && (index+2 >= len(raw) || !isHex(raw[index+1]) || !isHex(raw[index+2])) {
			escaped.WriteString("%25")
		} else {
			escaped.WriteByte(raw[index])
		}
	}
	decoded, _ := url.QueryUnescape(escaped.String())
	return decoded
}

// personalTodoMaterialReceiptNewer orders verified evidence first, then comparable revisions
// and timestamps. Stable tie breakers choose the same receipt regardless of input order.
func personalTodoMaterialReceiptNewer(next, previous personalTodoMaterialReceipt) bool {
	nextVerified, previousVerified := next.VerifiedAt, previous.VerifiedAt
	if (nextVerified != nil) != (previousVerified != nil) {
		return nextVerified != nil
	}
	nextOrder, nextNumeric := personalTodoMaterialRevisionOrder(next.ReadRevision)
	previousOrder, previousNumeric := personalTodoMaterialRevisionOrder(previous.ReadRevision)
	if nextNumeric != previousNumeric {
		return nextNumeric
	}
	if nextNumeric {
		if len(nextOrder) != len(previousOrder) {
			return len(nextOrder) > len(previousOrder)
		}
		if nextOrder != previousOrder {
			return nextOrder > previousOrder
		}
	}
	switch {
	case nextVerified != nil && !nextVerified.Equal(*previousVerified):
		return nextVerified.After(*previousVerified)
	case next.ReadRevision != previous.ReadRevision:
		return next.ReadRevision > previous.ReadRevision
	case next.URL != previous.URL:
		return next.URL > previous.URL
	default:
		return next.DigestID > previous.DigestID
	}
}

func samePersonalTodoMaterialRevision(first, second personalTodoMaterialReceipt) bool {
	if (first.VerifiedAt == nil) != (second.VerifiedAt == nil) {
		return false
	}
	firstOrder, firstNumeric := personalTodoMaterialRevisionOrder(first.ReadRevision)
	secondOrder, secondNumeric := personalTodoMaterialRevisionOrder(second.ReadRevision)
	if firstNumeric && secondNumeric {
		return firstOrder == secondOrder
	}
	return !firstNumeric && !secondNumeric && first.ReadRevision == second.ReadRevision &&
		(first.VerifiedAt == nil || first.VerifiedAt.Equal(*second.VerifiedAt))
}

// personalTodoMaterialRevisionOrder parses the revision forms written by the checklist tools (r1, rev:12). It returns
// false for empty or opaque revisions, which then fall back to the timestamp/evidence comparison.
func personalTodoMaterialRevisionOrder(rev string) (string, bool) {
	digits := strings.ToLower(strings.TrimSpace(rev))
	for _, prefix := range []string{"rev:", "rev-", "rev", "r", "v"} {
		if rest, ok := strings.CutPrefix(digits, prefix); ok {
			digits = rest
			break
		}
	}
	if digits == "" {
		return "", false
	}
	for _, char := range digits {
		if char < '0' || char > '9' {
			return "", false
		}
	}
	return strings.TrimLeft(digits, "0"), true
}

// PersonalTodoDetails reads membership and details in a batch. Eligible legacy to-dos may have no details row yet.
func (d *DB) PersonalTodoDetails(ctx context.Context, ids []string) (map[string]PersonalTodoFields, error) {
	rows, err := d.pool.Query(ctx, `SELECT todo_id, section, checklist, handoffs, material_receipts FROM pt_items WHERE todo_id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]PersonalTodoFields)
	for rows.Next() {
		var id string
		var fields PersonalTodoFields
		if err := rows.Scan(&id, &fields.Section, &fields.Checklist, &fields.Handoffs, &fields.MaterialReceipts); err != nil {
			return nil, err
		}
		out[id] = fields
	}
	return out, rows.Err()
}

// PersonalTodoMaterialReceiptsTx reads the evidence attached to a source to-do in the caller's transaction.
func PersonalTodoMaterialReceiptsTx(ctx context.Context, tx pgx.Tx, id string) (json.RawMessage, error) {
	var raw json.RawMessage
	err := tx.QueryRow(ctx, `SELECT material_receipts FROM pt_items WHERE todo_id = $1`, id).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return raw, err
}

// PersonalTodoLinkKind identifies a task's reference to a personal checklist item.
const PersonalTodoLinkKind = "personal_todo"

// PersonalTodoTaskIDs returns the task IDs linked to each requested personal to-do, ordered by task ID.
func (d *DB) PersonalTodoTaskIDs(ctx context.Context, ids []string) (map[string][]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT external_ref, task_id FROM task_links
		WHERE kind = $1 AND external_ref = ANY($2) ORDER BY external_ref, task_id`, PersonalTodoLinkKind, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][]string)
	for rows.Next() {
		var todo, task string
		if err := rows.Scan(&todo, &task); err != nil {
			return nil, err
		}
		out[todo] = append(out[todo], task)
	}
	return out, rows.Err()
}

// PersonalTodoHandoff is a hand-off destination and its recording time, which is nil until delivery is recorded.
type PersonalTodoHandoff struct {
	MachineID string     `json:"machine_id"`
	SessionID string     `json:"session_id"`
	Kind      string     `json:"kind"`
	Title     string     `json:"title,omitempty"`
	At        *time.Time `json:"at"`
}

const readPersonalTodoHandoff = `SELECT machine_id, session_id, kind, title, recorded_at
	FROM pt_handoff_receipts WHERE todo_id = $1 AND op = $2`

func scanPersonalTodoHandoff(row pgx.Row) (*PersonalTodoHandoff, error) {
	var h PersonalTodoHandoff
	err := row.Scan(&h.MachineID, &h.SessionID, &h.Kind, &h.Title, &h.At)
	if err != nil {
		return nil, err
	}
	return &h, nil
}

// PersonalTodoHandoffReceipt reads the destination and receipt for one operation, or nil if it has never been used.
func (d *DB) PersonalTodoHandoffReceipt(ctx context.Context, id, op string) (*PersonalTodoHandoff, error) {
	h, err := scanPersonalTodoHandoff(d.pool.QueryRow(ctx, readPersonalTodoHandoff, id, op))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return h, err
}

// ReservePersonalTodoHandoff binds the operation to its first destination. The caller can retry delivery there.
func (d *DB) ReservePersonalTodoHandoff(ctx context.Context, id, op string, to PersonalTodoHandoff) (h *PersonalTodoHandoff, err error) {
	err = d.Transaction(ctx, func(tx pgx.Tx) error {
		if _, err := LockTodoTx(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO pt_handoff_receipts (todo_id, op, machine_id, session_id, kind, title)
			VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (todo_id, op) DO NOTHING`,
			id, op, to.MachineID, to.SessionID, to.Kind, to.Title); err != nil {
			return err
		}
		h, err = scanPersonalTodoHandoff(tx.QueryRow(ctx, readPersonalTodoHandoff, id, op))
		return err
	})
	return h, err
}

// RecordPersonalTodoHandoff commits a successful receipt and appends to the bounded display history only once.
func (d *DB) RecordPersonalTodoHandoff(ctx context.Context, id, op string, at time.Time, limit int) (recorded bool, err error) {
	err = d.Transaction(ctx, func(tx pgx.Tx) error {
		if _, err := LockTodoTx(ctx, tx, id); err != nil {
			return err
		}
		to, err := scanPersonalTodoHandoff(tx.QueryRow(ctx, `UPDATE pt_handoff_receipts SET recorded_at = $3
			WHERE todo_id = $1 AND op = $2 AND recorded_at IS NULL
			RETURNING machine_id, session_id, kind, title, recorded_at`, id, op, at))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // an overlapping request has already recorded the hand-off
		}
		if err != nil {
			return err
		}
		to.At = &at
		_, err = tx.Exec(ctx, `INSERT INTO pt_items (todo_id, handoffs) VALUES ($1, $2)
			ON CONFLICT (todo_id) DO UPDATE SET handoffs =
				(CASE WHEN jsonb_array_length(pt_items.handoffs) >= $3 THEN pt_items.handoffs - 0
				 ELSE pt_items.handoffs END) || EXCLUDED.handoffs`,
			id, []PersonalTodoHandoff{*to}, limit)
		recorded = err == nil
		return err
	})
	return recorded && err == nil, err
}
