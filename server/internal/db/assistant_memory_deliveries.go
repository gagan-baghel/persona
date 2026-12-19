package db

import (
	"context"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// The memory delivery journal (assistant_memory_deliveries): ids and
// assembly metadata only. The assistant's memoryapp component validates the
// query and owns retention; these methods only persist and read rows.

// InsertAssistantMemoryDelivery records one extension's id chunk of a round.
func (d *DB) InsertAssistantMemoryDelivery(ctx context.Context, extensionID string, entryIDs []string, row proto.AssistantMemoryDelivery) error {
	if extensionID == "" || len(entryIDs) == 0 {
		return errors.New("memory delivery: extension and entry ids are required")
	}
	_, err := d.pool.Exec(ctx, `INSERT INTO assistant_memory_deliveries
		(delivered_at, extension_id, entry_ids, conversation_id, role, space, project, scene)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		row.DeliveredAt, extensionID, entryIDs, string(row.ConversationID), string(row.Actor), row.Space, row.Project, row.Scene)
	return err
}

// DeleteAssistantMemoryDeliveriesBefore applies the journal's retention bound.
func (d *DB) DeleteAssistantMemoryDeliveriesBefore(ctx context.Context, before time.Time) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM assistant_memory_deliveries WHERE delivered_at < $1`, before)
	return err
}

// ListAssistantMemoryDeliveries returns the calling extension's rounds in the
// half-open [Since, Until) range whose id array intersects EntryIDs, newest
// first. The extension filter is always the authenticated caller, never a
// request parameter.
func (d *DB) ListAssistantMemoryDeliveries(ctx context.Context, extensionID string, p proto.AssistantMemoryDeliveriesParams) ([]proto.AssistantMemoryDelivery, error) {
	limit := p.Limit
	if limit <= 0 {
		limit = 100
	}
	var until any
	if !p.Until.IsZero() {
		until = p.Until
	}
	entryIDs := make([]string, len(p.EntryIDs))
	for i, id := range p.EntryIDs {
		entryIDs[i] = string(id)
	}
	rows, err := d.pool.Query(ctx, `SELECT delivered_at, entry_ids, conversation_id, role, space, project, scene
		FROM assistant_memory_deliveries
		WHERE extension_id = $1
		  AND delivered_at >= $2
		  AND ($3::timestamptz IS NULL OR delivered_at < $3)
		  AND entry_ids && $4::text[]
		ORDER BY delivered_at DESC
		LIMIT $5`, extensionID, p.Since, until, entryIDs, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []proto.AssistantMemoryDelivery
	for rows.Next() {
		var r proto.AssistantMemoryDelivery
		var ids []string
		var conversation, role string
		if err := rows.Scan(&r.DeliveredAt, &ids, &conversation, &role, &r.Space, &r.Project, &r.Scene); err != nil {
			return nil, err
		}
		r.ConversationID = proto.AssistantMemoryConversationID(conversation)
		r.Actor = proto.AssistantMemoryRole(role)
		r.EntryIDs = make([]proto.AssistantMemoryEntryID, len(ids))
		for i, id := range ids {
			r.EntryIDs[i] = proto.AssistantMemoryEntryID(id)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
