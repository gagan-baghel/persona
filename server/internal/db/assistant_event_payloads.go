package db

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

const (
	systemEventRowsPerConversation = 32
	systemEventRowsPerManager      = 256
	systemEventBytesPerManager     = 64 << 20
	systemEventRetentionLock       = "SELECT pg_advisory_xact_lock(hashtext('assistant_event_payloads'))"
)

// PutSystemEventPayload saves the complete payload before its reference can be
// delivered. All writers share the same retention transaction, including when
// two Manager processes have pools open on the database during an upgrade.
func (d *DB) PutSystemEventPayload(ctx context.Context, machine, session, id string, payload []byte) error {
	if session == "" {
		return errors.New("a system event requires a recipient")
	}
	return d.putSystemEventPayload(ctx, machine, session, id, payload)
}

// ReserveSystemEventLaunch retains the payload of a new conversation before
// the node allocates its session ID. A reserved payload cannot be read.
func (d *DB) ReserveSystemEventLaunch(ctx context.Context, machine, id string, payload []byte) error {
	return d.putSystemEventPayload(ctx, machine, "", id, payload)
}

func (d *DB) putSystemEventPayload(ctx context.Context, machine, session, id string, payload []byte) error {
	if machine == "" || id == "" || len(payload) == 0 || len(payload) > systemEventBytesPerManager {
		return errors.New("invalid system event payload or recipient")
	}
	return d.Transaction(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, systemEventRetentionLock); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM assistant_event_payloads WHERE expires_at <= now()"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO assistant_event_payloads (machine_id, session_id, id, expires_at, payload)
			VALUES ($1, $2, $3, now() + interval '7 days', $4)
			ON CONFLICT (machine_id, id) DO NOTHING`, machine, session, id, payload); err != nil {
			return err
		}
		if err := trimSystemEventRecipient(ctx, tx, machine, session); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM assistant_event_payloads WHERE (machine_id, session_id, id) IN (
			SELECT machine_id, session_id, id FROM (
				SELECT machine_id, session_id, id, row_number() OVER newest AS rows,
					sum(payload_bytes) OVER newest AS bytes
				FROM assistant_event_payloads WINDOW newest AS (ORDER BY seq DESC)
			) AS ranked WHERE rows > $1 OR bytes > $2
		)`, systemEventRowsPerManager, systemEventBytesPerManager)
		return err
	})
}

// BindSystemEventLaunch publishes a reservation only to the session returned
// by the node. Repeating the same acknowledgment cannot move the payload.
func (d *DB) BindSystemEventLaunch(ctx context.Context, machine, session, id string) error {
	if machine == "" || session == "" || id == "" {
		return errors.New("invalid system event launch recipient")
	}
	return d.Transaction(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, systemEventRetentionLock); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE assistant_event_payloads SET session_id = $2
			WHERE machine_id = $1 AND session_id = '' AND id = $3 AND expires_at > now()`, machine, session, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var bound bool
			err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM assistant_event_payloads
				WHERE machine_id = $1 AND session_id = $2 AND id = $3 AND expires_at > now())`, machine, session, id).Scan(&bound)
			if err != nil {
				return err
			}
			if !bound {
				return errors.New("system event launch reservation is unavailable")
			}
			return nil
		}
		return trimSystemEventRecipient(ctx, tx, machine, session)
	})
}

func trimSystemEventRecipient(ctx context.Context, tx pgx.Tx, machine, session string) error {
	_, err := tx.Exec(ctx, `DELETE FROM assistant_event_payloads WHERE (machine_id, session_id, id) IN (
		SELECT machine_id, session_id, id FROM assistant_event_payloads
		WHERE machine_id = $1 AND session_id = $2 ORDER BY seq DESC OFFSET $3
	)`, machine, session, systemEventRowsPerConversation)
	return err
}

// SystemEventPayloadPage reads bytes under the caller's exact recipient key.
// Missing, expired and foreign payloads all return no row.
func (d *DB) SystemEventPayloadPage(ctx context.Context, machine, session, id string, offset, limit int) ([]byte, error) {
	var body []byte
	if session == "" || offset < 0 || offset >= systemEventBytesPerManager {
		return nil, nil
	}
	err := d.QueryRow(ctx, `SELECT substring(payload FROM $4::integer + 1 FOR $5)
		FROM assistant_event_payloads
		WHERE machine_id = $1 AND session_id = $2 AND id = $3
		  AND expires_at > now() AND payload_bytes > $4`, machine, session, id, offset, limit).Scan(&body)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return body, err
}

// PruneSystemEventPayloads also removes expired rows on an idle Manager.
func (d *DB) PruneSystemEventPayloads(ctx context.Context) error {
	_, err := d.pool.Exec(ctx, "DELETE FROM assistant_event_payloads WHERE expires_at <= now()")
	return err
}
