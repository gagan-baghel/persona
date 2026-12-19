package db

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// RelayLaterRow is one quiet message queued in assistant_relay_later for ConversationID.
// Payload holds the serialized relayMsg JSON object so fields stay forward-compatible across upgrades.
type RelayLaterRow struct {
	ID             int64
	ConversationID string
	Tool           string
	OnceID         string
	DeferredWake   bool
	QueuedAt       time.Time
	LookBy         time.Time
	LookByTold     bool
	LegacyKey      string
	Payload        json.RawMessage
}

// RelayLaterSendRow is one delivery carry reservation stored in assistant_relay_later_sends.
// Payload holds the serialized relayLaterSend JSON object.
type RelayLaterSendRow struct {
	CarryKey       string
	ConversationID string
	OwnerScoped    bool
	ReservedAt     time.Time
	ExpiresAt      time.Time
	Payload        json.RawMessage
}

const (
	relayLaterColumns     = `id, conversation_id, tool, once_id, deferred_wake, queued_at, look_by, look_by_told, COALESCE(legacy_key, ''), payload`
	relayLaterSendColumns = `carry_key, conversation_id, owner_scoped, reserved_at, expires_at, payload`
)

func isJSONObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) >= 2 && trimmed[0] == '{' && trimmed[len(trimmed)-1] == '}' && json.Valid(trimmed)
}

func validateRelayLaterRow(r RelayLaterRow) error {
	if r.ConversationID == "" {
		return errors.New("relay later: conversation_id is required")
	}
	if !isJSONObject(r.Payload) {
		return errors.New("relay later: payload must be a valid JSON object")
	}
	return nil
}

func validateRelayLaterSendRow(r RelayLaterSendRow) error {
	if r.CarryKey == "" || r.ConversationID == "" {
		return errors.New("relay later send: carry_key and conversation_id are required")
	}
	if !isJSONObject(r.Payload) {
		return errors.New("relay later send: payload must be a valid JSON object")
	}
	return nil
}

func nullableTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC()
}

func nullableString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func scanRelayLaterRow(row pgx.Row) (RelayLaterRow, error) {
	var r RelayLaterRow
	var lookBy *time.Time
	err := row.Scan(&r.ID, &r.ConversationID, &r.Tool, &r.OnceID, &r.DeferredWake,
		&r.QueuedAt, &lookBy, &r.LookByTold, &r.LegacyKey, &r.Payload)
	if err != nil {
		return RelayLaterRow{}, err
	}
	r.QueuedAt = r.QueuedAt.UTC()
	if lookBy != nil {
		r.LookBy = lookBy.UTC()
	}
	return r, nil
}

func scanRelayLaterSendRow(row pgx.Row) (RelayLaterSendRow, error) {
	var r RelayLaterSendRow
	err := row.Scan(&r.CarryKey, &r.ConversationID, &r.OwnerScoped, &r.ReservedAt, &r.ExpiresAt, &r.Payload)
	if err != nil {
		return RelayLaterSendRow{}, err
	}
	r.ReservedAt = r.ReservedAt.UTC()
	r.ExpiresAt = r.ExpiresAt.UTC()
	return r, nil
}

func (d *DB) checkRelayLaterLeaseTx(ctx context.Context, tx pgx.Tx) error {
	if d.sets == HubSet {
		return errors.New("relay later requires a manager database")
	}
	if l := d.writerLease.Load(); l != nil {
		return d.checkWriterLeaseTx(ctx, tx, l)
	}
	return nil
}

// LoadRelayLater loads all queued quiet relays in FIFO order per conversation and all active carry reservations.
func (d *DB) LoadRelayLater(ctx context.Context) ([]RelayLaterRow, []RelayLaterSendRow, error) {
	if d.sets == HubSet {
		return nil, nil, errors.New("relay later requires a manager database")
	}
	laterRows, err := d.pool.Query(ctx, `SELECT `+relayLaterColumns+` FROM assistant_relay_later ORDER BY conversation_id, id`)
	if err != nil {
		return nil, nil, err
	}
	defer laterRows.Close()
	var items []RelayLaterRow
	for laterRows.Next() {
		r, err := scanRelayLaterRow(laterRows)
		if err != nil {
			return nil, nil, err
		}
		items = append(items, r)
	}
	if err := laterRows.Err(); err != nil {
		return nil, nil, err
	}
	sendRows, err := d.pool.Query(ctx, `SELECT `+relayLaterSendColumns+` FROM assistant_relay_later_sends ORDER BY carry_key`)
	if err != nil {
		return nil, nil, err
	}
	defer sendRows.Close()
	var sends []RelayLaterSendRow
	for sendRows.Next() {
		r, err := scanRelayLaterSendRow(sendRows)
		if err != nil {
			return nil, nil, err
		}
		sends = append(sends, r)
	}
	if err := sendRows.Err(); err != nil {
		return nil, nil, err
	}
	return items, sends, nil
}

// RelayLaterByConversation returns the quiet messages currently queued for conversationID in FIFO order.
func (d *DB) RelayLaterByConversation(ctx context.Context, conversationID string) ([]RelayLaterRow, error) {
	if d.sets == HubSet {
		return nil, errors.New("relay later requires a manager database")
	}
	if conversationID == "" {
		return nil, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT `+relayLaterColumns+` FROM assistant_relay_later
		WHERE conversation_id = $1 ORDER BY id`, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []RelayLaterRow
	for rows.Next() {
		r, err := scanRelayLaterRow(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, r)
	}
	return items, rows.Err()
}

// RelayLaterSendByKey reads one carry reservation by carryKey, returning nil when absent.
func (d *DB) RelayLaterSendByKey(ctx context.Context, carryKey string) (*RelayLaterSendRow, error) {
	if d.sets == HubSet {
		return nil, errors.New("relay later requires a manager database")
	}
	if carryKey == "" {
		return nil, nil
	}
	r, err := scanRelayLaterSendRow(d.pool.QueryRow(ctx, `SELECT `+relayLaterSendColumns+`
		FROM assistant_relay_later_sends WHERE carry_key = $1`, carryKey))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// AppendRelayLater inserts one quiet message for row.ConversationID and deletes any evicted/expired row IDs
// belonging to that same conversation in a single transaction, never touching unrelated conversations or settings.
func (d *DB) AppendRelayLater(ctx context.Context, row RelayLaterRow, evictIDs []int64) (int64, error) {
	if err := validateRelayLaterRow(row); err != nil {
		return 0, err
	}
	var id int64
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := d.checkRelayLaterLeaseTx(ctx, tx); err != nil {
			return err
		}
		if len(evictIDs) > 0 {
			if _, err := tx.Exec(ctx, `DELETE FROM assistant_relay_later
				WHERE conversation_id = $1 AND id = ANY($2)`, row.ConversationID, evictIDs); err != nil {
				return err
			}
		}
		return tx.QueryRow(ctx, `INSERT INTO assistant_relay_later
			(conversation_id, tool, once_id, deferred_wake, queued_at, look_by, look_by_told, payload)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb)
			RETURNING id`,
			row.ConversationID, row.Tool, row.OnceID, row.DeferredWake,
			row.QueuedAt.UTC(), nullableTime(row.LookBy), row.LookByTold, row.Payload).Scan(&id)
	})
	return id, err
}

// PutRelayLaterSend writes or replaces a single carry reservation row keyed by row.CarryKey.
func (d *DB) PutRelayLaterSend(ctx context.Context, row RelayLaterSendRow) error {
	if err := validateRelayLaterSendRow(row); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := d.checkRelayLaterLeaseTx(ctx, tx); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO assistant_relay_later_sends
			(carry_key, conversation_id, owner_scoped, reserved_at, expires_at, payload)
			VALUES ($1, $2, $3, $4, $5, $6::jsonb)
			ON CONFLICT (carry_key) DO UPDATE SET
				conversation_id = EXCLUDED.conversation_id,
				owner_scoped = EXCLUDED.owner_scoped,
				reserved_at = EXCLUDED.reserved_at,
				expires_at = EXCLUDED.expires_at,
				payload = EXCLUDED.payload`,
			row.CarryKey, row.ConversationID, row.OwnerScoped,
			row.ReservedAt.UTC(), row.ExpiresAt.UTC(), row.Payload)
		return err
	})
}

// SettleRelayLater atomically deletes consumed quiet messages for conversationID and removes dropCarryKey
// (when non-empty) in a single transaction, leaving all other conversations and settings untouched.
func (d *DB) SettleRelayLater(ctx context.Context, conversationID string, deleteItemIDs []int64, dropCarryKey string) error {
	if len(deleteItemIDs) == 0 && dropCarryKey == "" {
		return nil
	}
	if len(deleteItemIDs) > 0 && conversationID == "" {
		return errors.New("relay later settle: conversation_id is required when deleting items")
	}
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := d.checkRelayLaterLeaseTx(ctx, tx); err != nil {
			return err
		}
		if len(deleteItemIDs) > 0 {
			if _, err := tx.Exec(ctx, `DELETE FROM assistant_relay_later
				WHERE conversation_id = $1 AND id = ANY($2)`, conversationID, deleteItemIDs); err != nil {
				return err
			}
		}
		if dropCarryKey != "" {
			if _, err := tx.Exec(ctx, `DELETE FROM assistant_relay_later_sends WHERE carry_key = $1`, dropCarryKey); err != nil {
				return err
			}
		}
		return nil
	})
}

// UpdateRelayLaterItems updates only the targeted rows (for example marking look_by_told or clearing deferred_wake).
func (d *DB) UpdateRelayLaterItems(ctx context.Context, updates []RelayLaterRow) error {
	if len(updates) == 0 {
		return nil
	}
	for _, r := range updates {
		if r.ID <= 0 {
			return errors.New("relay later update: row id must be positive")
		}
		if err := validateRelayLaterRow(r); err != nil {
			return err
		}
	}
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := d.checkRelayLaterLeaseTx(ctx, tx); err != nil {
			return err
		}
		for _, r := range updates {
			if _, err := tx.Exec(ctx, `UPDATE assistant_relay_later
				SET deferred_wake = $3, look_by = $4, look_by_told = $5, payload = $6::jsonb
				WHERE id = $1 AND conversation_id = $2`,
				r.ID, r.ConversationID, r.DeferredWake, nullableTime(r.LookBy), r.LookByTold, r.Payload); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeleteRelayLaterItems removes targeted quiet relay item IDs and/or carry reservation keys in one transaction.
func (d *DB) DeleteRelayLaterItems(ctx context.Context, deleteItemIDs []int64, dropCarryKeys []string) error {
	if len(deleteItemIDs) == 0 && len(dropCarryKeys) == 0 {
		return nil
	}
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := d.checkRelayLaterLeaseTx(ctx, tx); err != nil {
			return err
		}
		if len(deleteItemIDs) > 0 {
			if _, err := tx.Exec(ctx, `DELETE FROM assistant_relay_later WHERE id = ANY($1)`, deleteItemIDs); err != nil {
				return err
			}
		}
		if len(dropCarryKeys) > 0 {
			if _, err := tx.Exec(ctx, `DELETE FROM assistant_relay_later_sends WHERE carry_key = ANY($1)`, dropCarryKeys); err != nil {
				return err
			}
		}
		return nil
	})
}

// ImportLegacyRelayLater idempotently imports legacy quiet relays and carry reservations from settings['assistant.relay']
// into the dedicated tables, returning the imported rows with their assigned IDs. Repeating the call after a crash before
// settings cleanup inserts no duplicates.
func (d *DB) ImportLegacyRelayLater(ctx context.Context, items []RelayLaterRow, sends []RelayLaterSendRow) ([]RelayLaterRow, error) {
	if len(items) == 0 && len(sends) == 0 {
		return nil, nil
	}
	for _, r := range items {
		if err := validateRelayLaterRow(r); err != nil {
			return nil, err
		}
	}
	for _, r := range sends {
		if err := validateRelayLaterSendRow(r); err != nil {
			return nil, err
		}
	}
	out := make([]RelayLaterRow, 0, len(items))
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := d.checkRelayLaterLeaseTx(ctx, tx); err != nil {
			return err
		}
		for _, r := range items {
			var id int64
			err := tx.QueryRow(ctx, `INSERT INTO assistant_relay_later
				(conversation_id, tool, once_id, deferred_wake, queued_at, look_by, look_by_told, legacy_key, payload)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb)
				ON CONFLICT (legacy_key) WHERE legacy_key IS NOT NULL DO NOTHING
				RETURNING id`,
				r.ConversationID, r.Tool, r.OnceID, r.DeferredWake,
				r.QueuedAt.UTC(), nullableTime(r.LookBy), r.LookByTold, nullableString(r.LegacyKey), r.Payload).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) && r.LegacyKey != "" {
				err = tx.QueryRow(ctx, `SELECT id FROM assistant_relay_later WHERE legacy_key = $1`, r.LegacyKey).Scan(&id)
			}
			if err != nil {
				return err
			}
			r.ID = id
			out = append(out, r)
		}
		for _, r := range sends {
			if _, err := tx.Exec(ctx, `INSERT INTO assistant_relay_later_sends
				(carry_key, conversation_id, owner_scoped, reserved_at, expires_at, payload)
				VALUES ($1, $2, $3, $4, $5, $6::jsonb)
				ON CONFLICT (carry_key) DO NOTHING`,
				r.CarryKey, r.ConversationID, r.OwnerScoped,
				r.ReservedAt.UTC(), r.ExpiresAt.UTC(), r.Payload); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
