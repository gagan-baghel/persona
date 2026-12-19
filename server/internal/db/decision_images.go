package db

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
)

// DecisionImage is one private screenshot byte blob belonging to a task. EvidenceID identifies
// an imported pending row; AskKey/Position identify a committed decision slot ("" for pending).
type DecisionImage struct {
	TodoID     string
	EvidenceID string
	AskKey     string
	Position   int
	Mime       string
	Name       string
	Data       []byte
}

// DecisionImageInput is one validated screenshot to commit with a supervision review. EvidenceID
// names a pending task import when Data is empty; otherwise Data contains preflight-validated bytes.
type DecisionImageInput struct {
	EvidenceID string
	Position   int
	Mime       string
	Name       string
	Data       []byte
}

// PutPendingDecisionImage stores an imported image before a review references it. The caller
// has already authorized the task and validated/contained the bytes.
func (d *DB) PutPendingDecisionImage(ctx context.Context, im DecisionImage) error {
	// Pending imports are a short staging area: expired rows are swept on import and each task
	// keeps its 20 newest. Committed rows stay with the task and are removed by the todo FK.
	if _, err := d.pool.Exec(ctx, `DELETE FROM decision_images WHERE ask_key='' AND created_at < now() - interval '7 days'`); err != nil {
		return err
	}
	if _, err := d.pool.Exec(ctx, `DELETE FROM decision_images old USING (
		SELECT todo_id, evidence_id, row_number() OVER (PARTITION BY todo_id ORDER BY created_at DESC) AS rn
		FROM decision_images WHERE todo_id=$1 AND ask_key=''
	) newer WHERE old.todo_id=$1 AND old.evidence_id=newer.evidence_id AND newer.rn > 20`, im.TodoID); err != nil {
		return err
	}
	_, err := d.pool.Exec(ctx, `INSERT INTO decision_images (todo_id, evidence_id, ask_key, position, mime, name, data)
		VALUES ($1,$2,'',0,$3,$4,$5)
		ON CONFLICT (todo_id, evidence_id) DO UPDATE SET mime=EXCLUDED.mime, name=EXCLUDED.name, data=EXCLUDED.data`,
		im.TodoID, im.EvidenceID, im.Mime, im.Name, im.Data)
	return err
}

// PendingDecisionImageContent reads one uncommitted import owned by this task.
func (d *DB) PendingDecisionImageContent(ctx context.Context, todoID, evidenceID string) (DecisionImage, error) {
	var im DecisionImage
	err := d.pool.QueryRow(ctx, `SELECT todo_id, evidence_id, ask_key, position, mime, name, data
		FROM decision_images WHERE todo_id=$1 AND evidence_id=$2 AND ask_key=''`, todoID, evidenceID).
		Scan(&im.TodoID, &im.EvidenceID, &im.AskKey, &im.Position, &im.Mime, &im.Name, &im.Data)
	if errors.Is(err, pgx.ErrNoRows) {
		return DecisionImage{}, ErrTodoImageNotFound
	}
	return im, err
}

// DecisionImageContent reads one committed decision slot. It never falls back to a pending row.
func (d *DB) DecisionImageContent(ctx context.Context, todoID, askKey string, position int) (DecisionImage, error) {
	var im DecisionImage
	err := d.pool.QueryRow(ctx, `SELECT todo_id, evidence_id, ask_key, position, mime, name, data
		FROM decision_images WHERE todo_id=$1 AND ask_key=$2 AND position=$3`, todoID, askKey, position).
		Scan(&im.TodoID, &im.EvidenceID, &im.AskKey, &im.Position, &im.Mime, &im.Name, &im.Data)
	if errors.Is(err, pgx.ErrNoRows) {
		return DecisionImage{}, ErrTodoImageNotFound
	}
	return im, err
}

// putDecisionImagesTx copies imported pending bytes or inserts preflight bytes in the same
// transaction as the ledger. Committed evidence ids are derived from the exact ask time and
// position, so a retry is idempotent and a pending import remains reusable by later decisions.
func putDecisionImagesTx(ctx context.Context, q execer, todoID, askKey string, images []DecisionImageInput) error {
	if askKey == "" {
		return errors.New("decision image commit requires an ask key")
	}
	for _, im := range images {
		if im.Position < 0 {
			continue
		}
		committedID := askKey + ":" + strconv.Itoa(im.Position)
		if len(im.Data) == 0 {
			return fmt.Errorf("decision image %s has no validated bytes", im.EvidenceID)
		}
		if _, err := q.Exec(ctx, `INSERT INTO decision_images (todo_id, evidence_id, ask_key, position, mime, name, data)
			VALUES ($1,$2,$3,$4,$5,$6,$7)
			ON CONFLICT (todo_id, evidence_id) DO UPDATE SET ask_key=EXCLUDED.ask_key, position=EXCLUDED.position,
				mime=EXCLUDED.mime, name=EXCLUDED.name, data=EXCLUDED.data`,
			todoID, committedID, askKey, im.Position, im.Mime, im.Name, im.Data); err != nil {
			return err
		}
	}
	return nil
}
