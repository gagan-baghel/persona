package db

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

const AssistantConversationTopicProgressMost = assistantwire.ConversationTopicProgressBriefingMost

// AssistantConversationTopicProgressPayload is the bounded informational payload, never lifecycle or reconcile authority.
type AssistantConversationTopicProgressPayload = assistantwire.ConversationTopicProgress

// AssistantConversationTopicProgressRow is the durable latest/last-briefed semantic sidecar for one automatic topic.
type AssistantConversationTopicProgressRow struct {
	LogicalConversationID  string
	MachineID              string
	TopicID                string
	BoardVersion           int64
	History                string
	Epoch                  int64
	ProjectionVersion      int64
	LatestFingerprint      string
	LastBriefedFingerprint string
	Payload                AssistantConversationTopicProgressPayload
	ReopenedAt             *time.Time
	LastBriefedAt          *time.Time
	UpdatedAt              time.Time
}

// AssistantConversationTopicProgressBriefRef acknowledges the exact semantic fingerprint collected into one briefing.
type AssistantConversationTopicProgressBriefRef struct {
	LogicalConversationID string
	TopicID               string
	Fingerprint           string
}

// ApplyAssistantConversationTopicsAutomaticWithProgress shares the board's expected-version transaction with the
// additive sidecar. The existing ApplyAssistantConversationTopicsAutomatic method remains unchanged for older callers.
func (d *DB) ApplyAssistantConversationTopicsAutomaticWithProgress(ctx context.Context, key AssistantConversationTopicKey, expected int64,
	board AssistantConversationTopicBoardRow, topics []AssistantConversationTopicRow, pruneIDs ...string) (*AssistantConversationTopicSnapshot, error) {
	updated, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, key, expected, board, topics, pruneIDs...)
	if err != nil {
		return nil, err
	}
	// Informational progress is deliberately subordinate to board authority. A bad/oversized payload or sidecar write
	// failure is skipped after the successful board commit and can be retried by a later organizer pass.
	if err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		return applyAssistantConversationTopicProgressTx(ctx, tx, key, updated.Board.Version, updated.Board, topics)
	}); err != nil && d.pool != nil && d.pool.guard != nil && d.pool.guard.logf != nil {
		d.pool.guard.logf("conversation topics: sidecar write failed after board commit: %v", err)
	}
	return updated, nil
}

func validConversationTopicFingerprint(value string, empty bool) bool {
	if value == "" {
		return empty
	}
	if len(value) != 64 || value != strings.ToLower(value) {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validAssistantConversationTopicProgress(topic AssistantConversationTopicRow, key AssistantConversationTopicKey,
	boardVersion int64, at time.Time) error {
	p := topic.Progress
	if p == nil {
		return nil
	}
	if boardVersion <= 0 || at.IsZero() || p.ConversationID != wireids.ConversationID(key.LogicalConversationID) ||
		p.MachineID != "" && p.MachineID != wireids.MachineID(key.MachineID) || utf8.RuneCountInString(string(p.ManagerID)) > 512 ||
		p.TopicID != assistantwire.ConversationTopicID(topic.ID) || p.Title != topic.Title || p.Status != assistantwire.ConversationTopicStatus(topic.Status) ||
		p.Resolution != topic.Resolution || string(p.TodoID) != topic.TodoID || string(p.TargetConversationID) != topic.TargetConversationID ||
		string(p.SourceItemID) != topic.SourceItemID || utf8.RuneCountInString(p.Changed) > assistantwire.ConversationTopicProgressChangedMax ||
		utf8.RuneCountInString(p.Why) > assistantwire.ConversationTopicProgressWhyMax ||
		utf8.RuneCountInString(p.Next) > assistantwire.ConversationTopicProgressNextMax ||
		len(p.EvidenceItemIDs) > assistantwire.ConversationTopicProgressEvidenceMax || len(p.Blockers) > assistantwire.ConversationTopicProgressBlockersMax ||
		len(p.Milestones) > assistantwire.ConversationTopicProgressMilestonesMax || utf8.RuneCountInString(p.ReopenGeneration) > 64 {
		return errors.New("invalid assistant conversation topic progress")
	}
	for _, id := range p.EvidenceItemIDs {
		if id == "" || utf8.RuneCountInString(string(id)) > 512 {
			return errors.New("invalid assistant conversation topic evidence")
		}
	}
	for _, blocker := range p.Blockers {
		if blocker.ID == "" || utf8.RuneCountInString(string(blocker.ID)) > 512 || utf8.RuneCountInString(blocker.TargetRef) > 2000 {
			return errors.New("invalid assistant conversation topic blocker")
		}
	}
	if p.NextAction != nil && (p.NextAction.Action == "" || p.NextAction.Reason == "" || p.TodoID == "") {
		return errors.New("invalid canonical conversation topic next action")
	}
	if p.TodoID != "" && p.NextAction == nil {
		return errors.New("linked conversation topic progress needs canonical next action")
	}
	if p.ReopenGeneration != "" {
		if p.TodoID == "" {
			return errors.New("conversation reopen generation needs a linked to-do")
		}
		if _, err := time.Parse(time.RFC3339Nano, p.ReopenGeneration); err != nil {
			return errors.New("invalid conversation topic reopen generation")
		}
	}
	if p.TodoID != "" && p.Next != "" {
		return errors.New("linked conversation topic progress must use canonical next action")
	}
	return nil
}

const assistantConversationTopicCurrentPayload = `t.title=p.payload->>'title' AND t.status=p.payload->>'status'
	AND t.resolution=COALESCE(p.payload->>'resolution','') AND t.todo_id=COALESCE(p.payload->>'todo_id','')
	AND t.target_conversation_id=COALESCE(p.payload->>'target_conversation_id','') AND t.source_item_id=COALESCE(p.payload->>'source_item_id','')`

func applyAssistantConversationTopicProgressTx(ctx context.Context, tx pgx.Tx, key AssistantConversationTopicKey,
	boardVersion int64, board AssistantConversationTopicBoardRow, topics []AssistantConversationTopicRow) error {
	at := board.UpdatedAt
	// Carry still-current pending rows across unrelated optimistic board revisions. A history/epoch/projection change
	// deliberately does not refresh them; only a new organizer result can establish progress for that generation.
	if _, err := tx.Exec(ctx, `UPDATE assistant_conversation_topic_progress p SET board_version=$2
		FROM assistant_conversation_topic_boards b,assistant_conversation_topics t
		WHERE p.logical_conversation_id=$1 AND b.logical_conversation_id=$1 AND b.version=$2
		AND t.logical_conversation_id=$1 AND t.id=p.topic_id AND t.user_override=false AND t.deleted_at IS NULL
		AND p.board_version<>$2 AND p.history=b.history AND p.epoch=b.epoch AND p.projection_version=b.projection_version
		AND `+assistantConversationTopicCurrentPayload,
		key.LogicalConversationID, boardVersion); err != nil {
		return err
	}
	for _, topic := range topics {
		if topic.ProgressSuppressed {
			if topic.Progress != nil {
				continue
			}
			if _, err := tx.Exec(ctx, `DELETE FROM assistant_conversation_topic_progress p
				WHERE p.logical_conversation_id=$1 AND p.topic_id=$2 AND EXISTS (
				SELECT 1 FROM assistant_conversation_topics t WHERE t.logical_conversation_id=p.logical_conversation_id
				AND t.id=p.topic_id AND t.user_override=false AND t.deleted_at IS NULL)`, key.LogicalConversationID, topic.ID); err != nil {
				return err
			}
			continue
		}
		if topic.Progress == nil {
			continue
		}
		if err := validAssistantConversationTopicProgress(topic, key, boardVersion, at); err != nil {
			continue
		}
		payload := *topic.Progress
		payload.Fingerprint = ""
		raw, err := json.Marshal(payload)
		if err != nil || len(raw) > 16384 {
			continue
		}
		fingerprint := topic.Progress.Fingerprint
		if !validConversationTopicFingerprint(fingerprint, false) {
			continue
		}
		var reopenedAt *time.Time
		if generation := topic.Progress.ReopenGeneration; generation != "" {
			parsed, err := time.Parse(time.RFC3339Nano, generation)
			if err != nil {
				continue
			}
			reopenedAt = &parsed
		}
		// The SELECT rechecks owner/tombstone authority and the expected board version in the same transaction.
		// ON CONFLICT preserves last_briefed_* while replacing pending prose and semantic facts with the newer version.
		if _, err := tx.Exec(ctx, `INSERT INTO assistant_conversation_topic_progress
			(logical_conversation_id,topic_id,board_version,history,epoch,projection_version,latest_fingerprint,payload,reopened_at,updated_at)
			SELECT $1,$2,$3,$4,$5,$6,$7,$8::jsonb,$9,$10
			FROM assistant_conversation_topics t
			JOIN assistant_conversation_topic_boards b ON b.logical_conversation_id=t.logical_conversation_id
			WHERE t.logical_conversation_id=$1 AND t.id=$2 AND t.user_override=false AND t.deleted_at IS NULL AND b.version=$3
			ON CONFLICT(logical_conversation_id,topic_id) DO UPDATE SET
			board_version=EXCLUDED.board_version,history=EXCLUDED.history,epoch=EXCLUDED.epoch,projection_version=EXCLUDED.projection_version,
			latest_fingerprint=EXCLUDED.latest_fingerprint,payload=EXCLUDED.payload,reopened_at=EXCLUDED.reopened_at,updated_at=EXCLUDED.updated_at
			WHERE assistant_conversation_topic_progress.board_version <= EXCLUDED.board_version`,
			key.LogicalConversationID, topic.ID, boardVersion, board.History, board.Epoch, board.ProjectionVersion, fingerprint, raw, reopenedAt, at); err != nil {
			return err
		}
	}
	return nil
}

// AssistantConversationTopicProgressForBriefing reads only current, live, automatic, unbriefed rows in the requested space.
// Fresh and incomplete coverage are eligible because the exact evidence and generation fences still apply; incomplete
// never becomes fresh for coverage or archive decisions. Deleted conversations, owner edits, tombstones, stale/error
// boards and old fingerprints are excluded in SQL, so a caller cannot mistake unavailable state for a new claim.
func (d *DB) AssistantConversationTopicProgressForBriefing(ctx context.Context, space string, limit int) ([]AssistantConversationTopicProgressRow, error) {
	if d.sets&ManagerSet == 0 || limit <= 0 || limit > AssistantConversationTopicProgressMost || utf8.RuneCountInString(space) > 512 {
		return nil, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT p.logical_conversation_id,b.machine_id,p.topic_id,p.board_version,p.history,p.epoch,p.projection_version,
		p.latest_fingerprint,p.last_briefed_fingerprint,p.payload,p.reopened_at,p.last_briefed_at,p.updated_at
		FROM assistant_conversation_topic_progress p
		JOIN assistant_conversation_topic_boards b ON b.logical_conversation_id=p.logical_conversation_id
		JOIN assistant_conversation_topics t ON t.logical_conversation_id=p.logical_conversation_id AND t.id=p.topic_id
		JOIN logical_conversations c ON c.machine_id=b.machine_id AND c.session_id=b.logical_conversation_id
		LEFT JOIN todos td ON td.id=t.todo_id
		WHERE b.space=$1 AND b.freshness IN ('fresh','incomplete') AND b.version=p.board_version
		AND b.history=p.history AND b.epoch=p.epoch AND b.projection_version=p.projection_version
		AND c.deleted_at IS NULL AND t.deleted_at IS NULL AND t.user_override=false
		AND c.history=p.history AND c.epoch=p.epoch AND c.projection_version=p.projection_version
		AND `+assistantConversationTopicCurrentPayload+`
		AND (t.todo_id='' OR td.id IS NOT NULL AND td.reopened_at IS NOT DISTINCT FROM p.reopened_at)
		AND p.latest_fingerprint<>p.last_briefed_fingerprint
		ORDER BY p.updated_at DESC,p.logical_conversation_id,p.topic_id LIMIT $2`, space, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AssistantConversationTopicProgressRow{}
	for rows.Next() {
		var row AssistantConversationTopicProgressRow
		var raw []byte
		if err := rows.Scan(&row.LogicalConversationID, &row.MachineID, &row.TopicID, &row.BoardVersion, &row.History, &row.Epoch, &row.ProjectionVersion,
			&row.LatestFingerprint, &row.LastBriefedFingerprint, &raw, &row.ReopenedAt, &row.LastBriefedAt, &row.UpdatedAt); err != nil {
			return nil, err
		}
		if !validConversationTopicFingerprint(row.LatestFingerprint, false) || json.Unmarshal(raw, &row.Payload) != nil ||
			row.Payload.ConversationID != wireids.ConversationID(row.LogicalConversationID) ||
			row.Payload.TopicID != assistantwire.ConversationTopicID(row.TopicID) {
			return nil, errors.New("invalid stored assistant conversation topic progress")
		}
		row.Payload.Fingerprint = row.LatestFingerprint
		out = append(out, row)
	}
	return out, rows.Err()
}

// RefreshAssistantConversationTopicProgress conditionally replaces an unbriefed row with current canonical Journey facts.
// It revalidates topic content, board generation, live conversation generation and the expected previous fingerprint.
func (d *DB) RefreshAssistantConversationTopicProgress(ctx context.Context, key AssistantConversationTopicKey, expectedFingerprint string,
	board AssistantConversationTopicBoardRow, payload AssistantConversationTopicProgressPayload) error {
	if !validConversationTopicFingerprint(expectedFingerprint, false) || !validConversationTopicFingerprint(payload.Fingerprint, false) {
		return errors.New("invalid topic progress refresh fingerprint")
	}
	topic := AssistantConversationTopicRow{LogicalConversationID: key.LogicalConversationID, ID: string(payload.TopicID), Title: payload.Title,
		Status: string(payload.Status), Resolution: payload.Resolution, TodoID: string(payload.TodoID),
		TargetConversationID: string(payload.TargetConversationID), SourceItemID: string(payload.SourceItemID), Progress: &payload}
	if err := validAssistantConversationTopicProgress(topic, key, board.Version, board.UpdatedAt); err != nil {
		return err
	}
	nextFingerprint := payload.Fingerprint
	payload.Fingerprint = ""
	raw, err := json.Marshal(payload)
	if err != nil || len(raw) > 16384 {
		return errors.New("oversized topic progress refresh")
	}
	var reopenedAt *time.Time
	if generation := payload.ReopenGeneration; generation != "" {
		parsed, err := time.Parse(time.RFC3339Nano, generation)
		if err != nil {
			return err
		}
		reopenedAt = &parsed
	}
	tag, err := d.pool.Exec(ctx, `UPDATE assistant_conversation_topic_progress p
		SET latest_fingerprint=$11,payload=$4::jsonb,reopened_at=$5,updated_at=$6
		FROM assistant_conversation_topic_boards b,assistant_conversation_topics t,logical_conversations c
		WHERE p.logical_conversation_id=$1 AND p.topic_id=$2 AND p.latest_fingerprint=$3
		AND b.logical_conversation_id=$1 AND b.version=p.board_version AND b.version=$7
		AND b.history=$8 AND b.epoch=$9 AND b.projection_version=$10
		AND t.logical_conversation_id=$1 AND t.id=$2 AND t.user_override=false AND t.deleted_at IS NULL
		AND c.machine_id=b.machine_id AND c.session_id=$1 AND c.deleted_at IS NULL
		AND c.history=$8 AND c.epoch=$9 AND c.projection_version=$10
		AND `+assistantConversationTopicCurrentPayload,
		key.LogicalConversationID, string(payload.TopicID), expectedFingerprint, raw, reopenedAt, board.UpdatedAt, board.Version,
		board.History, board.Epoch, board.ProjectionVersion, nextFingerprint)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrAssistantConversationTopicVersion
	}
	return nil
}

func markAssistantConversationTopicProgressBriefedTx(ctx context.Context, tx pgx.Tx,
	refs []AssistantConversationTopicProgressBriefRef, at time.Time) error {
	seen := map[string]bool{}
	for _, ref := range refs {
		key := ref.LogicalConversationID + "\x00" + ref.TopicID
		if seen[key] {
			continue
		}
		seen[key] = true
		if ref.LogicalConversationID == "" || ref.TopicID == "" || !validConversationTopicFingerprint(ref.Fingerprint, false) {
			return errors.New("invalid briefed topic progress reference")
		}
		if _, err := tx.Exec(ctx, `UPDATE assistant_conversation_topic_progress
			SET last_briefed_fingerprint=$3,last_briefed_at=$4
			WHERE logical_conversation_id=$1 AND topic_id=$2 AND latest_fingerprint=$3 AND last_briefed_fingerprint<>$3`,
			ref.LogicalConversationID, ref.TopicID, ref.Fingerprint, at); err != nil {
			return err
		}
	}
	return nil
}

// MarkAssistantConversationTopicProgressBriefed persists every collected fingerprint once. A newer latest fingerprint
// wins over a late acknowledgement, so newer pending prose is never consumed by an older briefing.
func (d *DB) MarkAssistantConversationTopicProgressBriefed(ctx context.Context, refs []AssistantConversationTopicProgressBriefRef, at time.Time) error {
	if d.sets&ManagerSet == 0 || len(refs) == 0 {
		return nil
	}
	if at.IsZero() {
		return errors.New("briefed topic progress needs a time")
	}
	return d.pool.txFunc(ctx, pgx.TxOptions{}, func(txContext context.Context, tx pgx.Tx) error {
		return markAssistantConversationTopicProgressBriefedTx(txContext, tx, refs, at)
	})
}

// AppendFeedWithTopicProgress atomically inserts one briefing feed row and acknowledges its exact topic fingerprints.
// Any feed or acknowledgement failure rolls both back, so a restart cannot repeat an already-committed briefing row.
func (d *DB) AppendFeedWithTopicProgress(ctx context.Context, f FeedRow, refs []AssistantConversationTopicProgressBriefRef, at time.Time) error {
	if len(refs) == 0 {
		return d.AppendFeed(ctx, f)
	}
	if at.IsZero() {
		return errors.New("briefing feed progress needs a time")
	}
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := lockFeedRef(ctx, tx, f.Kind, f.Ref); err != nil {
			return err
		}
		if err := insertFeed(ctx, tx, f); err != nil {
			return err
		}
		return markAssistantConversationTopicProgressBriefedTx(ctx, tx, refs, at)
	})
}
