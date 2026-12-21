package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ---- the owner's own words as a queue (docs/assistant/owner-utterances.md) ----

// The channels, sources and triage states owner_utterances allows
// (migrations/manager/20261204071619_owner_utterances.sql).
const (
	UtteranceChannelPersona  = "persona"
	UtteranceChannelTerminal = "terminal"

	UtteranceSourceOwnerApp   = "owner_app"
	UtteranceSourceOwnerTyped = "owner_typed"

	UtteranceStatePending  = "pending"
	UtteranceStateSorted   = "sorted"
	UtteranceStateNotOwner = "not_owner"
)

// ErrUtteranceMissing: no utterance has that id. ErrUtteranceCorrected: the owner corrected how it was sorted, and a
// triage does not overwrite their correction.
var (
	ErrUtteranceMissing   = errors.New("no such owner utterance")
	ErrUtteranceCorrected = errors.New("the owner corrected this utterance's sorting")
)

// OwnerUtteranceRow is one row of owner_utterances: a line the owner wrote, where it is (MachineID, SessionID, ItemID:
// unique together), the context a triage reads (for a terminal line, Reply: the end of the Agent's reply before it), the
// words (secrets masked), what says they are the owner's (Source and
// its Evidence, a JSON object), and how a triage sorted it. Triage is task:<id>, new:<id>, not_task or unsure ("" while
// pending and for not_owner); Corrected is the owner's own correction in the same form ("" for none).
type OwnerUtteranceRow struct {
	ID                                     int64
	At                                     time.Time
	Channel                                string
	MachineID, SessionID, ItemID           string
	TabTitle, Directory, ConversationTitle string
	Text                                   string
	Reply                                  string
	Source                                 string
	Evidence                               json.RawMessage
	TriageState                            string
	Triage, TriageReason, TriageModel      string
	TriagePromptVersion                    int
	TriagedAt                              time.Time // zero while pending
	Corrected                              string
	CorrectedAt                            time.Time // zero without a correction
}

const ownerUtteranceColumns = `id, at, channel, machine_id, session_id, item_id, tab_title, directory, conversation_title, text,
	reply, source, evidence, triage_state, triage, triage_reason, triage_model, triage_prompt_version, triaged_at, corrected, corrected_at`

func scanOwnerUtterance(row pgx.Row) (OwnerUtteranceRow, error) {
	var r OwnerUtteranceRow
	var triaged, corrected *time.Time
	if err := row.Scan(&r.ID, &r.At, &r.Channel, &r.MachineID, &r.SessionID, &r.ItemID, &r.TabTitle, &r.Directory,
		&r.ConversationTitle, &r.Text, &r.Reply, &r.Source, &r.Evidence, &r.TriageState, &r.Triage, &r.TriageReason, &r.TriageModel,
		&r.TriagePromptVersion, &triaged, &r.Corrected, &corrected); err != nil {
		return OwnerUtteranceRow{}, err
	}
	if triaged != nil {
		r.TriagedAt = triaged.UTC()
	}
	if corrected != nil {
		r.CorrectedAt = corrected.UTC()
	}
	r.At = r.At.UTC()
	return r, nil
}

// utteranceRuleChatSearch is the evidence rule of a line the chat search index keeps (modapi.OwnerUtteranceRuleChatSearch).
const utteranceRuleChatSearch = "chat_search_index"

// PutOwnerUtterance stores r as a pending line unless a line at its place is stored already, whatever that one holds:
// true when it stored r. Its ID and triage fields are not read. A chat search line whose client message id a chat
// search line of the same conversation already holds at another place moves that line to r's place instead (false): a
// runtime can show a message first as a live projection and then as its exported line under a new item id, and the
// owner wrote it once. The moved line keeps its time, words and sorting.
func (d *DB) PutOwnerUtterance(ctx context.Context, r OwnerUtteranceRow) (bool, error) {
	// A page or backfill can outlive its source. Take the same deletion
	// fence as the search index, through both moves and new inserts.
	var stored bool
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := conversationAvailableTx(ctx, tx, r.MachineID, r.SessionID); err != nil {
			return err
		}
		var err error
		stored, err = putOwnerUtteranceTx(ctx, tx, r)
		return err
	})
	return stored && err == nil, err
}

func putOwnerUtteranceTx(ctx context.Context, tx pgx.Tx, r OwnerUtteranceRow) (bool, error) {
	evidence := r.Evidence
	if len(evidence) == 0 {
		evidence = json.RawMessage(`{}`)
	}
	var ev struct {
		Rule        string `json:"rule"`
		ClientMsgID string `json:"client_msg_id"`
	}
	_ = json.Unmarshal(evidence, &ev) // the table's check refuses what is not an object
	sent := ""
	if ev.Rule == utteranceRuleChatSearch {
		sent = ev.ClientMsgID
	}
	var id int64
	err := tx.QueryRow(ctx, `WITH moved AS (
			UPDATE owner_utterances SET item_id = $5
			WHERE id = (SELECT id FROM owner_utterances
				WHERE $12 <> '' AND machine_id = $3 AND session_id = $4 AND item_id <> $5
				  AND evidence->>'rule' = $13 AND evidence->>'client_msg_id' = $12
				ORDER BY id LIMIT 1)
			  AND NOT EXISTS (SELECT 1 FROM owner_utterances WHERE machine_id = $3 AND session_id = $4 AND item_id = $5)
			RETURNING id)
		INSERT INTO owner_utterances (at, channel, machine_id, session_id, item_id, tab_title,
			directory, conversation_title, text, source, evidence, reply)
		SELECT $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::jsonb, $14 WHERE NOT EXISTS (SELECT 1 FROM moved)
		ON CONFLICT (machine_id, session_id, item_id) DO NOTHING RETURNING id`,
		r.At.UTC(), r.Channel, r.MachineID, r.SessionID, r.ItemID, r.TabTitle, r.Directory, r.ConversationTitle, r.Text,
		r.Source, string(evidence), sent, utteranceRuleChatSearch, r.Reply).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// OwnerUtteranceQuery is a page of owner_utterances: the lines that arrived in [Since, Until), of the Sources and in the
// States named (every one when empty), after the line (AfterAt, AfterID) in (at, id) order (from the start when
// AfterID is 0), at most Limit of them.
type OwnerUtteranceQuery struct {
	Since, Until time.Time
	Sources      []string
	States       []string
	AfterAt      time.Time
	AfterID      int64
	Limit        int
}

// OwnerUtterances is the page q asks for, in (at, id) order.
func (d *DB) OwnerUtterances(ctx context.Context, q OwnerUtteranceQuery) ([]OwnerUtteranceRow, error) {
	sources, states := q.Sources, q.States
	if sources == nil {
		sources = []string{}
	}
	if states == nil {
		states = []string{}
	}
	rows, err := d.pool.Query(ctx, `SELECT `+ownerUtteranceColumns+` FROM owner_utterances
		WHERE at >= $1 AND at < $2
		  AND (cardinality($3::text[]) = 0 OR source = ANY($3::text[]))
		  AND (cardinality($4::text[]) = 0 OR triage_state = ANY($4::text[]))
		  AND ($6 = 0 OR (at, id) > ($5, $6))
		ORDER BY at, id LIMIT $7`, q.Since.UTC(), q.Until.UTC(), sources, states, q.AfterAt.UTC(), q.AfterID, q.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OwnerUtteranceRow
	for rows.Next() {
		r, err := scanOwnerUtterance(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// OwnerUtteranceTriage is a triage's result for the line ID: the state it leaves it in (sorted or not_owner), the verdict
// for a sorted line ("" for not_owner), why, and the model and prompt version that made it, at At.
type OwnerUtteranceTriage struct {
	ID                           int64
	State, Triage, Reason, Model string
	PromptVersion                int
	At                           time.Time
}

// SortOwnerUtterance records t for its utterance, over any triage before it: ErrUtteranceMissing when there is no such
// utterance, ErrUtteranceCorrected when the owner corrected it (their correction stands).
func (d *DB) SortOwnerUtterance(ctx context.Context, t OwnerUtteranceTriage) error {
	var corrected bool
	err := d.pool.QueryRow(ctx, `WITH target AS (SELECT id, corrected <> '' AS corrected FROM owner_utterances WHERE id = $1),
		updated AS (
			UPDATE owner_utterances u SET triage_state = $2, triage = $3, triage_reason = $4, triage_model = $5,
				triage_prompt_version = $6, triaged_at = $7
			FROM target WHERE u.id = target.id AND NOT target.corrected RETURNING u.id)
		SELECT target.corrected FROM target`, t.ID, t.State, t.Triage, t.Reason, t.Model, t.PromptVersion, t.At.UTC()).
		Scan(&corrected)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrUtteranceMissing
	case err != nil:
		return err
	case corrected:
		return ErrUtteranceCorrected
	}
	return nil
}

const dropOwnerUtterancesSQL = `DELETE FROM owner_utterances WHERE machine_id = $1 AND session_id = $2`

// DropOwnerUtterances deletes the lines of the session machine/session: a conversation the owner deleted takes their
// words with it.
func (d *DB) DropOwnerUtterances(ctx context.Context, machine, session string) error {
	_, err := d.pool.Exec(ctx, dropOwnerUtterancesSQL, machine, session)
	return err
}

// PruneOwnerUtterances deletes the lines that arrived before before: they are kept as long as session_work_events
// (PruneSessionWork), until the owner decides otherwise.
func (d *DB) PruneOwnerUtterances(ctx context.Context, before time.Time) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM owner_utterances WHERE at < $1`, before.UTC())
	return err
}

// OwnerInputEventsBetween are the session_work_events of kind in [from, to), oldest first: the owner-input record's
// events the backfill of owner_utterances reads (WorkEvents reads every kind, up to now).
func (d *DB) OwnerInputEventsBetween(ctx context.Context, kind string, from, to time.Time) ([]WorkEvent, error) {
	// Work events survive until age pruning. Exclude deleted sources here
	// so read-only samples and triage previews never receive their words.
	var deleted map[string]struct{}
	if _, err := d.Setting(ctx, ConversationDeletionsKey, &deleted); err != nil {
		return nil, err
	}
	rows, err := d.pool.Query(ctx, `SELECT at, machine_id, session_id, kind, detail FROM session_work_events
		WHERE kind = $1 AND at >= $2 AND at < $3 ORDER BY at, id`, kind, from.UTC(), to.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkEvent
	for rows.Next() {
		var e WorkEvent
		var b []byte
		if err := rows.Scan(&e.At, &e.MachineID, &e.SessionID, &e.Kind, &b); err != nil {
			return nil, err
		}
		if _, gone := deleted[conversationDeletionKey(e.MachineID, e.SessionID)]; gone {
			continue
		}
		_ = json.Unmarshal(b, &e.Detail)
		out = append(out, e)
	}
	return out, rows.Err()
}

// RetainedOwnerUtterances checks a snapshot's line IDs without reading their
// text. For task progress the lines must still be attached to that task too.
func (d *DB) RetainedOwnerUtterances(ctx context.Context, ids []int64, task string) (map[int64]bool, error) {
	rows, err := d.pool.Query(ctx, `SELECT u.id FROM owner_utterances u WHERE u.id = ANY($1)
		AND ($2 = '' OR EXISTS (SELECT 1 FROM task_workspace_utterances WHERE utterance_id = u.id AND task_id = $2))`, ids, task)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	kept := make(map[int64]bool, len(ids))
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		kept[id] = true
	}
	return kept, rows.Err()
}
