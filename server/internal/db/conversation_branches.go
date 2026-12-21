package db

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/server/internal/conversationlog/logread"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	// MaxConversationBranches bounds retained committed historical branch snapshots per conversation (#18238).
	MaxConversationBranches = 50
	// MaxBranchSnapshotItems bounds items stored per branch snapshot (retaining head + tail with partial=true).
	MaxBranchSnapshotItems = 2000
	// stalePendingBranchAge is how long an uncommitted pending branch snapshot is kept before cleanup on next commit.
	stalePendingBranchAge = 10 * time.Minute
	// maxBranchPreviewRunes caps the single-line branch preview stored in conversation_branches.
	maxBranchPreviewRunes = 160
)

// ConversationBranch is one persisted pre-rewind historical branch snapshot (#18238).
type ConversationBranch struct {
	ID                 proto.BranchID
	GroupID            proto.BranchGroupID
	MachineID          wireids.MachineID
	SessionID          wireids.SessionID
	AnchorItemID       proto.ItemID
	ReplacedItemID     proto.ItemID
	SupersededByItemID proto.ItemID
	VersionIndex       int
	Kind               proto.BranchKind
	Preview            string
	ItemCount          int
	FeedIDs            []proto.FeedID
	SourceHistory      string
	State              proto.BranchState
	Partial            bool
	CreatedAt          time.Time
}

// ConversationBranchSnapshot carries the inputs for CreatePendingBranch.
type ConversationBranchSnapshot struct {
	ID             proto.BranchID
	GroupID        proto.BranchGroupID
	MachineID      wireids.MachineID
	SessionID      wireids.SessionID
	AnchorItemID   proto.ItemID
	ReplacedItemID proto.ItemID
	Kind           proto.BranchKind
	Preview        string
	FeedIDs        []proto.FeedID
	SourceHistory  string
	Items          []proto.Item
	CreatedAt      time.Time
}

// ArchivedBranchItem locates a historical item recovered via session.item fallback (#18238).
type ArchivedBranchItem struct {
	Item proto.Item
	Ref  proto.BranchRef
}

// CreatePendingBranch writes a pre-rewind snapshot in state='pending', bounding item count to
// MaxBranchSnapshotItems (head + tail with partial=true) and each item payload via logread.Bound.
func (d *DB) CreatePendingBranch(ctx context.Context, snap ConversationBranchSnapshot) (ConversationBranch, error) {
	if snap.ID == "" || snap.GroupID == "" || snap.MachineID == "" || snap.SessionID == "" || snap.ReplacedItemID == "" {
		return ConversationBranch{}, errors.New("invalid conversation branch snapshot")
	}
	if !snap.Kind.Valid() {
		snap.Kind = proto.BranchKindRewind
	}
	if len(snap.SourceHistory) > 512 {
		snap.SourceHistory = snap.SourceHistory[:512]
	}
	createdAt := snap.CreatedAt.UTC()
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}

	items := snap.Items
	partial := false
	totalCount := len(items)
	if len(items) > MaxBranchSnapshotItems {
		half := MaxBranchSnapshotItems / 2
		trimmed := make([]proto.Item, 0, MaxBranchSnapshotItems)
		trimmed = append(trimmed, items[:half]...)
		trimmed = append(trimmed, items[len(items)-half:]...)
		items = trimmed
		partial = true
	}

	bounded := make([]logwire.Item, 0, len(items))
	nextSeq := 1
	for _, it := range items {
		if it.Fold != nil {
			continue
		}
		if it.Seq <= 0 {
			it.Seq = nextSeq
		}
		if it.Seq >= nextSeq {
			nextSeq = it.Seq + 1
		}
		if it.ID == "" {
			continue
		}
		row, err := logread.Bound(it)
		if err != nil {
			return ConversationBranch{}, err
		}
		bounded = append(bounded, row)
	}

	feedIDs := snap.FeedIDs
	if feedIDs == nil {
		feedIDs = []proto.FeedID{}
	}
	feedRaw, err := json.Marshal(feedIDs)
	if err != nil {
		return ConversationBranch{}, err
	}
	preview := clipBranchPreview(snap.Preview)

	var out ConversationBranch
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := conversationAvailableTx(ctx, tx, string(snap.MachineID), string(snap.SessionID)); err != nil {
			return err
		}
		var nextVersion int
		if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(version_index), 0) + 1
			FROM conversation_branches
			WHERE machine_id = $1 AND session_id = $2 AND group_id = $3 AND state = 'committed'`,
			string(snap.MachineID), string(snap.SessionID), string(snap.GroupID)).Scan(&nextVersion); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO conversation_branches
			(id, group_id, machine_id, session_id, anchor_item_id, replaced_item_id, superseded_by_item_id,
			 version_index, kind, preview, item_count, feed_ids, source_history, state, partial, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, '', $7, $8, $9, $10, $11, $12, 'pending', $13, $14)`,
			string(snap.ID), string(snap.GroupID), string(snap.MachineID), string(snap.SessionID),
			string(snap.AnchorItemID), string(snap.ReplacedItemID),
			nextVersion, string(snap.Kind), preview, totalCount, feedRaw, snap.SourceHistory, partial, createdAt); err != nil {
			return err
		}
		if len(bounded) > 0 {
			b := &pgx.Batch{}
			positions := map[int]int{}
			for _, row := range bounded {
				raw, err := json.Marshal(row.Item)
				if err != nil {
					return err
				}
				pos := positions[row.Item.Seq]
				positions[row.Item.Seq] = pos + 1
				b.Queue(`INSERT INTO conversation_branch_items
					(branch_id, seq, position, item_id, payload, complete, source_bytes)
					VALUES ($1, $2, $3, $4, $5, $6, $7)`,
					string(snap.ID), row.Item.Seq, pos, row.Item.ID, raw, row.Complete, row.SourceBytes)
			}
			if err := tx.SendBatch(ctx, b).Close(); err != nil {
				return err
			}
		}
		out = ConversationBranch{
			ID:             snap.ID,
			GroupID:        snap.GroupID,
			MachineID:      snap.MachineID,
			SessionID:      snap.SessionID,
			AnchorItemID:   snap.AnchorItemID,
			ReplacedItemID: snap.ReplacedItemID,
			VersionIndex:   nextVersion,
			Kind:           snap.Kind,
			Preview:        preview,
			ItemCount:      totalCount,
			FeedIDs:        feedIDs,
			SourceHistory:  snap.SourceHistory,
			State:          proto.BranchStatePending,
			Partial:        partial,
			CreatedAt:      createdAt,
		}
		return nil
	})
	return out, err
}

// CommitBranch transitions a pending snapshot to committed, prunes oldest committed branches for the
// conversation beyond MaxConversationBranches, and sweeps stale uncommitted pending rows.
func (d *DB) CommitBranch(ctx context.Context, branchID proto.BranchID) (ConversationBranch, error) {
	if branchID == "" {
		return ConversationBranch{}, errors.New("branch id is required")
	}
	var out ConversationBranch
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		var feedRaw []byte
		var kind, state, mid, sid, id, gid, anchor, replaced, superseded string
		err := tx.QueryRow(ctx, `UPDATE conversation_branches
			SET state = 'committed'
			WHERE id = $1 AND state = 'pending'
			RETURNING id, group_id, machine_id, session_id, anchor_item_id, replaced_item_id, superseded_by_item_id,
			          version_index, kind, preview, item_count, feed_ids, source_history, state, partial, created_at`,
			string(branchID)).Scan(
			&id, &gid, &mid, &sid, &anchor, &replaced, &superseded,
			&out.VersionIndex, &kind, &out.Preview, &out.ItemCount, &feedRaw, &out.SourceHistory, &state, &out.Partial, &out.CreatedAt)
		if err != nil {
			return err
		}
		out.ID = proto.BranchID(id)
		out.GroupID = proto.BranchGroupID(gid)
		out.MachineID = wireids.MachineID(mid)
		out.SessionID = wireids.SessionID(sid)
		out.AnchorItemID = proto.ItemID(anchor)
		out.ReplacedItemID = proto.ItemID(replaced)
		out.SupersededByItemID = proto.ItemID(superseded)
		out.Kind = proto.BranchKind(kind)
		out.State = proto.BranchState(state)
		if len(feedRaw) > 0 {
			if err := json.Unmarshal(feedRaw, &out.FeedIDs); err != nil {
				return err
			}
		}
		// Keep at most MaxConversationBranches committed branches per conversation (oldest pruned first; CASCADE deletes items).
		if _, err := tx.Exec(ctx, `DELETE FROM conversation_branches
			WHERE id IN (
				SELECT id FROM conversation_branches
				WHERE machine_id = $1 AND session_id = $2 AND state = 'committed'
				ORDER BY created_at DESC, id DESC
				OFFSET $3
			)`, mid, sid, MaxConversationBranches); err != nil {
			return err
		}
		// Sweep stale uncommitted pending rows from crashed rewind attempts.
		cutoff := time.Now().UTC().Add(-stalePendingBranchAge)
		if _, err := tx.Exec(ctx, `DELETE FROM conversation_branches
			WHERE machine_id = $1 AND session_id = $2 AND state = 'pending' AND created_at < $3`,
			mid, sid, cutoff); err != nil {
			return err
		}
		_, err = pauseConversationSharesTx(ctx, tx, mid, sid, "source_changed")
		return err
	})
	return out, err
}

// DeletePendingBranch discards an uncommitted pre-rewind snapshot when the node rewind fails.
func (d *DB) DeletePendingBranch(ctx context.Context, branchID proto.BranchID) error {
	if branchID == "" {
		return nil
	}
	_, err := d.pool.Exec(ctx, `DELETE FROM conversation_branches WHERE id = $1 AND state = 'pending'`, string(branchID))
	return err
}

// BindBranchReplacement records the replacement active user item ID for unbound committed branches
// in (machine, session, groupID).
func (d *DB) BindBranchReplacement(ctx context.Context, machine wireids.MachineID, session wireids.SessionID, groupID proto.BranchGroupID, supersededBy proto.ItemID) (int64, error) {
	if machine == "" || session == "" || groupID == "" || supersededBy == "" {
		return 0, nil
	}
	tag, err := d.pool.Exec(ctx, `UPDATE conversation_branches
		SET superseded_by_item_id = $4
		WHERE machine_id = $1 AND session_id = $2 AND group_id = $3
		  AND state = 'committed' AND superseded_by_item_id = ''`,
		string(machine), string(session), string(groupID), string(supersededBy))
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// ListCommittedBranches returns committed historical branches for (machine, session), oldest first.
func (d *DB) ListCommittedBranches(ctx context.Context, machine wireids.MachineID, session wireids.SessionID) ([]ConversationBranch, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, group_id, machine_id, session_id, anchor_item_id, replaced_item_id,
		superseded_by_item_id, version_index, kind, preview, item_count, feed_ids, source_history, state, partial, created_at
		FROM conversation_branches
		WHERE machine_id = $1 AND session_id = $2 AND state = 'committed'
		ORDER BY created_at ASC, version_index ASC, id ASC`,
		string(machine), string(session))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ConversationBranch
	for rows.Next() {
		b, err := scanConversationBranch(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// GetCommittedBranch loads one committed historical branch and its ordered items for (machine, session).
// Returns (nil, nil, nil) when not found or not committed.
func (d *DB) GetCommittedBranch(ctx context.Context, machine wireids.MachineID, session wireids.SessionID, branchID proto.BranchID) (*ConversationBranch, []proto.Item, error) {
	var branch ConversationBranch
	var items []proto.Item
	found := false
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, group_id, machine_id, session_id, anchor_item_id, replaced_item_id,
			superseded_by_item_id, version_index, kind, preview, item_count, feed_ids, source_history, state, partial, created_at
			FROM conversation_branches
			WHERE machine_id = $1 AND session_id = $2 AND id = $3 AND state = 'committed'`,
			string(machine), string(session), string(branchID))
		if err != nil {
			return err
		}
		if rows.Next() {
			b, err := scanConversationBranch(rows)
			rows.Close()
			if err != nil {
				return err
			}
			branch = b
			found = true
		} else {
			err := rows.Err()
			rows.Close()
			return err
		}

		itemRows, err := tx.Query(ctx, `SELECT payload, complete, source_bytes
			FROM conversation_branch_items
			WHERE branch_id = $1
			ORDER BY seq ASC, position ASC`, string(branchID))
		if err != nil {
			return err
		}
		defer itemRows.Close()
		for itemRows.Next() {
			var raw []byte
			var complete bool
			var sourceBytes int
			if err := itemRows.Scan(&raw, &complete, &sourceBytes); err != nil {
				return err
			}
			var it proto.Item
			if err := json.Unmarshal(raw, &it); err != nil {
				return err
			}
			if !complete {
				it.Stored = &proto.StoredItem{
					Complete:    false,
					SourceBytes: sourceBytes,
					MachineID:   string(branch.MachineID),
					SessionID:   string(branch.SessionID),
					History:     branch.SourceHistory,
					ItemID:      it.ID,
				}
			}
			items = append(items, it)
		}
		return itemRows.Err()
	})
	if err != nil || !found {
		return nil, nil, err
	}
	return &branch, items, nil
}

// FindArchivedBranchItem looks up itemID across committed historical branches of (machine, session),
// preferring the most recently created matching branch. Returns (nil, nil) if absent.
func (d *DB) FindArchivedBranchItem(ctx context.Context, machine wireids.MachineID, session wireids.SessionID, itemID proto.ItemID) (*ArchivedBranchItem, error) {
	if machine == "" || session == "" || itemID == "" {
		return nil, nil
	}
	var raw []byte
	var complete bool
	var sourceBytes int
	var branchID, groupID, sourceHistory string
	var versionIndex, total int
	err := d.pool.QueryRow(ctx, `SELECT i.payload, i.complete, i.source_bytes, b.id, b.group_id, b.source_history, b.version_index,
		(SELECT COUNT(*) + CASE WHEN COALESCE(BOOL_OR(g.superseded_by_item_id <> ''), false) THEN 1 ELSE 0 END
		 FROM conversation_branches g
		 WHERE g.machine_id = b.machine_id AND g.session_id = b.session_id
		   AND g.group_id = b.group_id AND g.state = 'committed') AS total
		FROM conversation_branch_items i
		JOIN conversation_branches b ON b.id = i.branch_id
		WHERE b.machine_id = $1 AND b.session_id = $2 AND b.state = 'committed' AND i.item_id = $3
		ORDER BY b.created_at DESC, b.version_index DESC, b.id DESC
		LIMIT 1`,
		string(machine), string(session), string(itemID)).Scan(
		&raw, &complete, &sourceBytes, &branchID, &groupID, &sourceHistory, &versionIndex, &total)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var it proto.Item
	if err := json.Unmarshal(raw, &it); err != nil {
		return nil, err
	}
	if !complete {
		it.Stored = &proto.StoredItem{
			Complete:    false,
			SourceBytes: sourceBytes,
			MachineID:   string(machine),
			SessionID:   string(session),
			History:     sourceHistory,
			ItemID:      it.ID,
		}
	}
	return &ArchivedBranchItem{
		Item: it,
		Ref: proto.BranchRef{
			BranchID:     proto.BranchID(branchID),
			GroupID:      proto.BranchGroupID(groupID),
			VersionIndex: versionIndex,
			Total:        total,
		},
	}, nil
}

// ArchivedFeedIDs returns the set of assistant_feed IDs attributed to committed historical branches
// for a conversation session (across all machines for that conversation ID).
func (d *DB) ArchivedFeedIDs(ctx context.Context, session wireids.SessionID) (map[proto.FeedID]bool, error) {
	if session == "" {
		return nil, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT feed_ids FROM conversation_branches
		WHERE session_id = $1 AND state = 'committed' AND jsonb_array_length(feed_ids) > 0`,
		string(session))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out map[proto.FeedID]bool
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var ids []proto.FeedID
		if err := json.Unmarshal(raw, &ids); err != nil {
			return nil, err
		}
		for _, id := range ids {
			if id == "" {
				continue
			}
			if out == nil {
				out = map[proto.FeedID]bool{}
			}
			out[id] = true
		}
	}
	return out, rows.Err()
}

// FeedRowsByIDs returns the assistant_feed rows for conversation matching ids, ordered by (at, id).
func (d *DB) FeedRowsByIDs(ctx context.Context, conversation string, ids []proto.FeedID) ([]FeedRow, error) {
	if conversation == "" || len(ids) == 0 {
		return nil, nil
	}
	rawIDs := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != "" {
			rawIDs = append(rawIDs, string(id))
		}
	}
	if len(rawIDs) == 0 {
		return nil, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT id, conversation, at, kind, ref, body
		FROM assistant_feed
		WHERE conversation = $1 AND id = ANY($2)
		ORDER BY at ASC, id ASC`, conversation, rawIDs)
	if err != nil {
		return nil, err
	}
	return scanFeed(rows)
}

func scanConversationBranch(rows pgx.Rows) (ConversationBranch, error) {
	var b ConversationBranch
	var id, gid, mid, sid, anchor, replaced, superseded, kind, state string
	var feedRaw []byte
	if err := rows.Scan(
		&id, &gid, &mid, &sid, &anchor, &replaced, &superseded,
		&b.VersionIndex, &kind, &b.Preview, &b.ItemCount, &feedRaw, &b.SourceHistory, &state, &b.Partial, &b.CreatedAt,
	); err != nil {
		return ConversationBranch{}, err
	}
	b.ID = proto.BranchID(id)
	b.GroupID = proto.BranchGroupID(gid)
	b.MachineID = wireids.MachineID(mid)
	b.SessionID = wireids.SessionID(sid)
	b.AnchorItemID = proto.ItemID(anchor)
	b.ReplacedItemID = proto.ItemID(replaced)
	b.SupersededByItemID = proto.ItemID(superseded)
	b.Kind = proto.BranchKind(kind)
	b.State = proto.BranchState(state)
	if len(feedRaw) > 0 {
		if err := json.Unmarshal(feedRaw, &b.FeedIDs); err != nil {
			return ConversationBranch{}, err
		}
	}
	return b, nil
}

func clipBranchPreview(text string) string {
	s := strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(s) <= maxBranchPreviewRunes {
		return s
	}
	return string([]rune(s)[:maxBranchPreviewRunes])
}
