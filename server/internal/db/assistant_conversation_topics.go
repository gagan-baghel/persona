package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

const AssistantConversationTopicsMost = 30

var (
	ErrAssistantConversationTopicNotFound = errors.New("assistant conversation topic board not found")
	ErrAssistantConversationTopicVersion  = errors.New("assistant conversation topic board version changed")
	ErrAssistantConversationTopicLimit    = errors.New("assistant conversation has reached its topic limit")
)

// AssistantConversationTopicKey is the public logical conversation and its owning space.
type AssistantConversationTopicKey struct {
	MachineID             string
	Space                 string
	LogicalConversationID string
}

// AssistantConversationTopicBoardRow is the durable coverage and revision of one board.
type AssistantConversationTopicBoardRow struct {
	LogicalConversationID string    `json:"logical_conversation_id"`
	MachineID             string    `json:"machine_id"`
	Space                 string    `json:"space"`
	Goal                  string    `json:"goal"`
	Version               int64     `json:"version"`
	CoveredThroughItemID  string    `json:"covered_through_item_id"`
	CoveredThroughSeq     int       `json:"covered_through_seq"`
	History               string    `json:"-"`
	Epoch                 int64     `json:"-"`
	ProjectionVersion     int64     `json:"-"`
	Freshness             string    `json:"freshness"`
	LastError             string    `json:"last_error,omitempty"`
	UpdatedAt             time.Time `json:"updated_at"`
}

// AssistantConversationTopicRow is one stored topic. Tombstones stay in snapshots so automatic merges cannot revive them.
type AssistantConversationTopicRow struct {
	LogicalConversationID string     `json:"logical_conversation_id"`
	ID                    string     `json:"id"`
	Title                 string     `json:"title"`
	Status                string     `json:"status"`
	Resolution            string     `json:"resolution,omitempty"`
	TodoID                string     `json:"todo_id,omitempty"`
	TargetConversationID  string     `json:"target_conversation_id,omitempty"`
	SourceItemID          string     `json:"source_item_id,omitempty"`
	UserOverride          bool       `json:"user_override"`
	DeletedAt             *time.Time `json:"deleted_at,omitempty"`
	UpdatedAt             time.Time  `json:"updated_at"`
	// Progress is manager-only organizer output persisted by the progress-aware additive apply. It is not topic authority.
	Progress           *AssistantConversationTopicProgressPayload `json:"-"`
	ProgressSuppressed bool                                       `json:"-"`
}

// AssistantConversationTopicSnapshot is a board and every topic, including deletion tombstones.
type AssistantConversationTopicSnapshot struct {
	Board  AssistantConversationTopicBoardRow `json:"board"`
	Topics []AssistantConversationTopicRow    `json:"topics"`
}

// AssistantConversationTopicSummaryRow is the lightweight per-board rollup for conversation lists.
// Only durable boards belonging to non-deleted logical conversations are returned; conversations without a board
// produce no row so callers never confuse "no board" with "0 needs_action".
type AssistantConversationTopicSummaryRow struct {
	LogicalConversationID string
	MachineID             string
	Space                 string
	Version               int64
	Freshness             string
	NeedsAction           int
	HandedOff             int
	Resolved              int
	Total                 int
	UpdatedAt             time.Time
}

const assistantConversationTopicBoardColumns = `logical_conversation_id,machine_id,space,goal,version,covered_through_item_id,covered_through_seq,history,epoch,projection_version,freshness,last_error,updated_at`

func validAssistantConversationTopicKey(key AssistantConversationTopicKey) bool {
	return strings.TrimSpace(key.MachineID) != "" && strings.TrimSpace(key.LogicalConversationID) != "" && utf8.RuneCountInString(key.Space) <= 512
}

func validAssistantConversationTopicExpected(expected int64) bool {
	return expected >= 0 && expected < 9007199254740990
}

func scanAssistantConversationTopicBoard(row pgx.Row) (AssistantConversationTopicBoardRow, error) {
	var b AssistantConversationTopicBoardRow
	err := row.Scan(&b.LogicalConversationID, &b.MachineID, &b.Space, &b.Goal, &b.Version, &b.CoveredThroughItemID,
		&b.CoveredThroughSeq, &b.History, &b.Epoch, &b.ProjectionVersion, &b.Freshness, &b.LastError, &b.UpdatedAt)
	return b, err
}

func readAssistantConversationTopicBoardTx(ctx context.Context, tx pgx.Tx, key AssistantConversationTopicKey, lock bool) (*AssistantConversationTopicBoardRow, error) {
	suffix := ""
	if lock {
		suffix = " FOR UPDATE"
	}
	b, err := scanAssistantConversationTopicBoard(tx.QueryRow(ctx, `SELECT `+assistantConversationTopicBoardColumns+`
		FROM assistant_conversation_topic_boards WHERE logical_conversation_id=$1 AND machine_id=$2 AND space=$3`+suffix,
		key.LogicalConversationID, key.MachineID, key.Space))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func readAssistantConversationTopicsTx(ctx context.Context, tx pgx.Tx, key AssistantConversationTopicKey) (*AssistantConversationTopicSnapshot, error) {
	b, err := readAssistantConversationTopicBoardTx(ctx, tx, key, false)
	if err != nil || b == nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT logical_conversation_id,id,title,status,resolution,todo_id,target_conversation_id,source_item_id,user_override,deleted_at,updated_at
		FROM assistant_conversation_topics WHERE logical_conversation_id=$1 ORDER BY id`, key.LogicalConversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &AssistantConversationTopicSnapshot{Board: *b, Topics: []AssistantConversationTopicRow{}}
	for rows.Next() {
		var t AssistantConversationTopicRow
		if err := rows.Scan(&t.LogicalConversationID, &t.ID, &t.Title, &t.Status, &t.Resolution, &t.TodoID,
			&t.TargetConversationID, &t.SourceItemID, &t.UserOverride, &t.DeletedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		out.Topics = append(out.Topics, t)
	}
	return out, rows.Err()
}

// AssistantConversationTopics reads only the requested machine and space; another conversation's id grants nothing.
func (d *DB) AssistantConversationTopics(ctx context.Context, key AssistantConversationTopicKey) (*AssistantConversationTopicSnapshot, error) {
	if d.sets&ManagerSet == 0 || !validAssistantConversationTopicKey(key) {
		return nil, nil
	}
	var out *AssistantConversationTopicSnapshot
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM logical_conversations WHERE machine_id=$1 AND session_id=$2 AND deleted_at IS NULL)`,
			key.MachineID, key.LogicalConversationID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return nil
		}
		var err error
		out, err = readAssistantConversationTopicsTx(ctx, tx, key)
		return err
	})
	return out, err
}

// AssistantConversationTopicSummaries loads lightweight per-board topic counts and freshness in a single batched
// read for the requested machines, space, and logical conversation IDs. Conversations with no board, deleted logical
// conversations, and boards belonging to another machine or space are omitted; tombstoned topics are excluded from
// all counts.
func (d *DB) AssistantConversationTopicSummaries(ctx context.Context, machineIDs []string, space string, conversationIDs []string) ([]AssistantConversationTopicSummaryRow, error) {
	if d.sets&ManagerSet == 0 || len(machineIDs) == 0 || len(conversationIDs) == 0 || utf8.RuneCountInString(space) > 512 {
		return nil, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT
		b.logical_conversation_id,
		b.machine_id,
		b.space,
		b.version,
		b.freshness,
		COUNT(t.id) FILTER (WHERE t.deleted_at IS NULL AND t.status = 'needs_action')::int,
		COUNT(t.id) FILTER (WHERE t.deleted_at IS NULL AND t.status = 'handed_off')::int,
		COUNT(t.id) FILTER (WHERE t.deleted_at IS NULL AND t.status = 'resolved')::int,
		COUNT(t.id) FILTER (WHERE t.deleted_at IS NULL)::int,
		b.updated_at
	FROM assistant_conversation_topic_boards b
	JOIN logical_conversations c
		ON c.machine_id = b.machine_id
		AND c.session_id = b.logical_conversation_id
		AND c.deleted_at IS NULL
	LEFT JOIN assistant_conversation_topics t
		ON t.logical_conversation_id = b.logical_conversation_id
		AND t.deleted_at IS NULL
	WHERE b.machine_id = ANY($1)
		AND b.space = $2
		AND b.logical_conversation_id = ANY($3)
	GROUP BY b.logical_conversation_id, b.machine_id, b.space, b.version, b.freshness, b.updated_at
	ORDER BY b.logical_conversation_id`, machineIDs, space, conversationIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AssistantConversationTopicSummaryRow
	for rows.Next() {
		var r AssistantConversationTopicSummaryRow
		if err := rows.Scan(&r.LogicalConversationID, &r.MachineID, &r.Space, &r.Version, &r.Freshness,
			&r.NeedsAction, &r.HandedOff, &r.Resolved, &r.Total, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func assistantConversationTopicTransaction(ctx context.Context, d *DB, key AssistantConversationTopicKey, expected int64,
	fn func(context.Context, pgx.Tx, *AssistantConversationTopicBoardRow) error) error {
	if d.sets&ManagerSet == 0 || !validAssistantConversationTopicKey(key) || !validAssistantConversationTopicExpected(expected) {
		return ErrAssistantConversationTopicNotFound
	}
	return d.pool.txFunc(ctx, pgx.TxOptions{}, func(txContext context.Context, tx pgx.Tx) error {
		ctx := txContext
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "assistant_conversation_topics:"+key.LogicalConversationID); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM logical_conversations WHERE machine_id=$1 AND session_id=$2 AND deleted_at IS NULL)`,
			key.MachineID, key.LogicalConversationID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrAssistantConversationTopicNotFound
		}
		board, err := readAssistantConversationTopicBoardTx(ctx, tx, key, true)
		if err != nil {
			return err
		}
		if board == nil && expected != 0 {
			return ErrAssistantConversationTopicNotFound
		}
		if board != nil {
			if expected == 0 {
				return ErrAssistantConversationTopicVersion
			}
			if board.Version != expected {
				return ErrAssistantConversationTopicVersion
			}
		}
		return fn(ctx, tx, board)
	})
}

func validAssistantConversationTopicBoard(board AssistantConversationTopicBoardRow, key AssistantConversationTopicKey) error {
	if board.UpdatedAt.IsZero() || board.CoveredThroughSeq < 0 || board.Epoch < 0 || board.ProjectionVersion < 0 ||
		utf8.RuneCountInString(board.Goal) > 500 || utf8.RuneCountInString(board.CoveredThroughItemID) > 512 || utf8.RuneCountInString(board.LastError) > 2000 {
		return errors.New("invalid assistant conversation topic board")
	}
	switch board.Freshness {
	case "fresh", "stale", "incomplete", "error":
	default:
		return errors.New("invalid assistant conversation topic freshness")
	}
	if board.Freshness == "fresh" && board.CoveredThroughItemID == "" {
		return errors.New("fresh topic coverage needs an item")
	}
	if board.LogicalConversationID != "" && board.LogicalConversationID != key.LogicalConversationID ||
		board.MachineID != "" && board.MachineID != key.MachineID || board.Space != "" && board.Space != key.Space {
		return ErrAssistantConversationTopicNotFound
	}
	return nil
}

func validAssistantConversationTopicRow(topic AssistantConversationTopicRow, key AssistantConversationTopicKey) error {
	if topic.LogicalConversationID != key.LogicalConversationID || topic.ID == "" || utf8.RuneCountInString(topic.ID) > 64 ||
		strings.TrimSpace(topic.Title) == "" || utf8.RuneCountInString(topic.Title) > 160 || utf8.RuneCountInString(topic.Resolution) > 1000 ||
		utf8.RuneCountInString(topic.TodoID) > 512 || utf8.RuneCountInString(topic.TargetConversationID) > 512 || utf8.RuneCountInString(topic.SourceItemID) > 512 || topic.UpdatedAt.IsZero() {
		return errors.New("invalid assistant conversation topic")
	}
	switch topic.Status {
	case "needs_action":
	case "resolved":
		if strings.TrimSpace(topic.Resolution) == "" {
			return errors.New("resolved assistant conversation topic needs a resolution")
		}
	case "handed_off":
		if topic.TodoID == "" && topic.TargetConversationID == "" {
			return errors.New("handed off topic needs verifiable handoff evidence")
		}
	default:
		return errors.New("invalid assistant conversation topic status")
	}
	return nil
}

func updateAssistantConversationTopicBoardTx(ctx context.Context, tx pgx.Tx, key AssistantConversationTopicKey,
	expected int64, board AssistantConversationTopicBoardRow) error {
	tag, err := tx.Exec(ctx, `UPDATE assistant_conversation_topic_boards SET goal=$4,version=version+1,covered_through_item_id=$5,
		covered_through_seq=$6,history=$7,epoch=$8,projection_version=$9,freshness=$10,last_error=$11,updated_at=$12
		WHERE logical_conversation_id=$1 AND machine_id=$2 AND space=$3 AND version=$13`,
		key.LogicalConversationID, key.MachineID, key.Space, board.Goal, board.CoveredThroughItemID, board.CoveredThroughSeq,
		board.History, board.Epoch, board.ProjectionVersion, board.Freshness, board.LastError, board.UpdatedAt, expected)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrAssistantConversationTopicVersion
	}
	return nil
}

func insertAssistantConversationTopicBoardTx(ctx context.Context, tx pgx.Tx, key AssistantConversationTopicKey,
	board AssistantConversationTopicBoardRow) error {
	_, err := tx.Exec(ctx, `INSERT INTO assistant_conversation_topic_boards
		(logical_conversation_id,machine_id,space,goal,version,covered_through_item_id,covered_through_seq,history,epoch,projection_version,freshness,last_error,updated_at)
		VALUES($1,$2,$3,$4,1,$5,$6,$7,$8,$9,$10,$11,$12)`, key.LogicalConversationID, key.MachineID, key.Space, board.Goal,
		board.CoveredThroughItemID, board.CoveredThroughSeq, board.History, board.Epoch, board.ProjectionVersion,
		board.Freshness, board.LastError, board.UpdatedAt)
	return err
}

// ApplyAssistantConversationTopicsAutomatic commits one incremental organization at expected. Protected rows and tombstones
// are checked again in each SQL delete and upsert, so an application mistake cannot turn into an owner-data overwrite or deletion.
func (d *DB) ApplyAssistantConversationTopicsAutomatic(ctx context.Context, key AssistantConversationTopicKey, expected int64,
	board AssistantConversationTopicBoardRow, topics []AssistantConversationTopicRow, pruneIDs ...string) (out *AssistantConversationTopicSnapshot, result error) {
	return d.applyAssistantConversationTopicsAutomatic(ctx, key, expected, board, topics, pruneIDs...)
}

func (d *DB) applyAssistantConversationTopicsAutomatic(ctx context.Context, key AssistantConversationTopicKey, expected int64,
	board AssistantConversationTopicBoardRow, topics []AssistantConversationTopicRow, pruneIDs ...string) (out *AssistantConversationTopicSnapshot, result error) {
	if err := validAssistantConversationTopicBoard(board, key); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, topic := range topics {
		if err := validAssistantConversationTopicRow(topic, key); err != nil || seen[topic.ID] {
			return nil, fmt.Errorf("invalid or repeated automatic topic %q", topic.ID)
		}
		seen[topic.ID] = true
	}
	result = assistantConversationTopicTransaction(ctx, d, key, expected, func(ctx context.Context, tx pgx.Tx, current *AssistantConversationTopicBoardRow) error {
		type existingTopicMeta struct {
			userOverride bool
			deleted      bool
		}
		existing := map[string]existingTopicMeta{}
		liveCount := 0
		if current != nil {
			rows, err := tx.Query(ctx, `SELECT id,user_override,deleted_at IS NOT NULL FROM assistant_conversation_topics WHERE logical_conversation_id=$1`, key.LogicalConversationID)
			if err != nil {
				return err
			}
			for rows.Next() {
				var id string
				var override, deleted bool
				if err := rows.Scan(&id, &override, &deleted); err != nil {
					rows.Close()
					return err
				}
				existing[id] = existingTopicMeta{userOverride: override, deleted: deleted}
				if !deleted {
					liveCount++
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
		}
		effectivePrune := make([]string, 0, len(pruneIDs))
		pruneSeen := map[string]bool{}
		for _, rawID := range pruneIDs {
			id := strings.TrimSpace(rawID)
			if id == "" || pruneSeen[id] || seen[id] {
				continue
			}
			pruneSeen[id] = true
			old, ok := existing[id]
			if !ok || old.userOverride || old.deleted {
				continue
			}
			effectivePrune = append(effectivePrune, id)
		}
		newLiveRows := 0
		for _, topic := range topics {
			if _, ok := existing[topic.ID]; !ok {
				newLiveRows++
			}
		}
		if liveCount-len(effectivePrune)+newLiveRows > AssistantConversationTopicsMost {
			return ErrAssistantConversationTopicLimit
		}
		if current == nil {
			if err := insertAssistantConversationTopicBoardTx(ctx, tx, key, board); err != nil {
				return err
			}
		}
		if len(effectivePrune) > 0 {
			if _, err := tx.Exec(ctx, `DELETE FROM assistant_conversation_topics
				WHERE logical_conversation_id=$1 AND id = ANY($2) AND user_override=false AND deleted_at IS NULL`,
				key.LogicalConversationID, effectivePrune); err != nil {
				return err
			}
		}
		for _, topic := range topics {
			if old, ok := existing[topic.ID]; ok && (old.userOverride || old.deleted) {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO assistant_conversation_topics
				(logical_conversation_id,id,title,status,resolution,todo_id,target_conversation_id,source_item_id,user_override,deleted_at,updated_at)
				VALUES($1,$2,$3,$4,$5,$6,$7,$8,false,NULL,$9)
				ON CONFLICT(logical_conversation_id,id) DO UPDATE SET title=EXCLUDED.title,status=EXCLUDED.status,resolution=EXCLUDED.resolution,
				todo_id=EXCLUDED.todo_id,target_conversation_id=EXCLUDED.target_conversation_id,source_item_id=EXCLUDED.source_item_id,updated_at=EXCLUDED.updated_at
				WHERE assistant_conversation_topics.user_override=false AND assistant_conversation_topics.deleted_at IS NULL`,
				key.LogicalConversationID, topic.ID, topic.Title, topic.Status, topic.Resolution, topic.TodoID,
				topic.TargetConversationID, topic.SourceItemID, topic.UpdatedAt); err != nil {
				return err
			}
		}
		if current != nil {
			if err := updateAssistantConversationTopicBoardTx(ctx, tx, key, expected, board); err != nil {
				return err
			}
		}
		var err error
		out, err = readAssistantConversationTopicsTx(ctx, tx, key)
		return err
	})
	if result != nil {
		return nil, result
	}
	return out, nil
}

// ApplyAssistantConversationTopicUserAdd creates a missing board or adds one owner-authored topic synchronously.
func (d *DB) ApplyAssistantConversationTopicUserAdd(ctx context.Context, key AssistantConversationTopicKey, expected int64,
	topic AssistantConversationTopicRow) (out *AssistantConversationTopicSnapshot, result error) {
	if err := validAssistantConversationTopicRow(topic, key); err != nil {
		return nil, err
	}
	result = assistantConversationTopicTransaction(ctx, d, key, expected, func(ctx context.Context, tx pgx.Tx, current *AssistantConversationTopicBoardRow) error {
		var count int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM assistant_conversation_topics WHERE logical_conversation_id=$1 AND deleted_at IS NULL`, key.LogicalConversationID).Scan(&count); err != nil {
			return err
		}
		if count >= AssistantConversationTopicsMost {
			return ErrAssistantConversationTopicLimit
		}
		if current == nil {
			board := AssistantConversationTopicBoardRow{Freshness: "stale", UpdatedAt: topic.UpdatedAt}
			if err := insertAssistantConversationTopicBoardTx(ctx, tx, key, board); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO assistant_conversation_topics
			(logical_conversation_id,id,title,status,resolution,todo_id,target_conversation_id,source_item_id,user_override,deleted_at,updated_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,true,NULL,$9)`, key.LogicalConversationID, topic.ID, topic.Title, topic.Status,
			topic.Resolution, topic.TodoID, topic.TargetConversationID, topic.SourceItemID, topic.UpdatedAt); err != nil {
			return err
		}
		if current != nil {
			board := *current
			board.UpdatedAt = topic.UpdatedAt
			if err := updateAssistantConversationTopicBoardTx(ctx, tx, key, expected, board); err != nil {
				return err
			}
		}
		var err error
		out, err = readAssistantConversationTopicsTx(ctx, tx, key)
		return err
	})
	if result != nil {
		return nil, result
	}
	return out, nil
}

// ApplyAssistantConversationTopicUserPatch makes the owner's complete correction authoritative at expected.
func (d *DB) ApplyAssistantConversationTopicUserPatch(ctx context.Context, key AssistantConversationTopicKey, expected int64,
	topic AssistantConversationTopicRow) (out *AssistantConversationTopicSnapshot, result error) {
	if expected == 0 {
		return nil, ErrAssistantConversationTopicNotFound
	}
	if err := validAssistantConversationTopicRow(topic, key); err != nil {
		return nil, err
	}
	result = assistantConversationTopicTransaction(ctx, d, key, expected, func(ctx context.Context, tx pgx.Tx, current *AssistantConversationTopicBoardRow) error {
		// The cap counts live rows only, so a board may hold 30 live topics plus tombstones. A restore is the one
		// patch that turns a tombstone into a live row and therefore is a capacity event; an ordinary PATCH of an
		// already-live row carries DeletedAt == nil too, but the live count already includes it. Read the old mark
		// inside this transaction so the guard fires only on a real tombstone->live transition.
		var oldDeletedAt *time.Time
		if err := tx.QueryRow(ctx, `SELECT deleted_at FROM assistant_conversation_topics
			WHERE logical_conversation_id=$1 AND id=$2`, key.LogicalConversationID, topic.ID).Scan(&oldDeletedAt); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrAssistantConversationTopicNotFound
			}
			return err
		}
		if topic.DeletedAt == nil && oldDeletedAt != nil {
			var live int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM assistant_conversation_topics
				WHERE logical_conversation_id=$1 AND deleted_at IS NULL`, key.LogicalConversationID).Scan(&live); err != nil {
				return err
			}
			if live >= AssistantConversationTopicsMost {
				return ErrAssistantConversationTopicLimit
			}
		}
		tag, err := tx.Exec(ctx, `UPDATE assistant_conversation_topics SET title=$3,status=$4,resolution=$5,todo_id=$6,
			target_conversation_id=$7,source_item_id=$8,user_override=true,deleted_at=$9,updated_at=$10
			WHERE logical_conversation_id=$1 AND id=$2`, key.LogicalConversationID, topic.ID, topic.Title, topic.Status,
			topic.Resolution, topic.TodoID, topic.TargetConversationID, topic.SourceItemID, topic.DeletedAt, topic.UpdatedAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrAssistantConversationTopicNotFound
		}
		// Owner edits, restores and tombstones are authoritative and never become a new owner-facing progress claim.
		if _, err := tx.Exec(ctx, `DELETE FROM assistant_conversation_topic_progress WHERE logical_conversation_id=$1 AND topic_id=$2`,
			key.LogicalConversationID, topic.ID); err != nil {
			return err
		}
		board := *current
		board.UpdatedAt = topic.UpdatedAt
		if err := updateAssistantConversationTopicBoardTx(ctx, tx, key, expected, board); err != nil {
			return err
		}
		out, err = readAssistantConversationTopicsTx(ctx, tx, key)
		return err
	})
	if result != nil {
		return nil, result
	}
	return out, nil
}

// MarkAssistantConversationTopicsStale fences in-flight organization as soon as a new runtime item arrives. The
// transition also clears a stale last_error diagnostic, so a board that moves back to stale no longer carries the
// previous failure (clients treat a stale empty board as zero presence).
func (d *DB) MarkAssistantConversationTopicsStale(ctx context.Context, key AssistantConversationTopicKey, expected int64,
	at time.Time) (out *AssistantConversationTopicSnapshot, result error) {
	if expected == 0 || at.IsZero() {
		return nil, ErrAssistantConversationTopicNotFound
	}
	result = assistantConversationTopicTransaction(ctx, d, key, expected, func(ctx context.Context, tx pgx.Tx, current *AssistantConversationTopicBoardRow) error {
		if assistantConversationTopicStaleNeedsWrite(current) {
			board := assistantConversationTopicStaleBoard(*current, at)
			if err := updateAssistantConversationTopicBoardTx(ctx, tx, key, expected, board); err != nil {
				return err
			}
		}
		var err error
		out, err = readAssistantConversationTopicsTx(ctx, tx, key)
		return err
	})
	if result != nil {
		return nil, result
	}
	return out, nil
}

// assistantConversationTopicStaleNeedsWrite reports whether marking the board stale must issue an update: either
// its freshness is not already stale, or a leftover last_error still has to be cleared.
func assistantConversationTopicStaleNeedsWrite(current *AssistantConversationTopicBoardRow) bool {
	return current != nil && (current.Freshness != "stale" || current.LastError != "")
}

// assistantConversationTopicStaleBoard returns the board row written by the stale transition: freshness stale, the
// error diagnostic cleared, and the update timestamp advanced; all coverage and goal fields are preserved.
func assistantConversationTopicStaleBoard(current AssistantConversationTopicBoardRow, at time.Time) AssistantConversationTopicBoardRow {
	board := current
	board.Freshness = "stale"
	board.LastError = ""
	board.UpdatedAt = at
	return board
}
