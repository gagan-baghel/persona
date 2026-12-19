package db

import (
	"context"
	"time"
)

// FeedPage keeps the initial change window while advancing through original
// conversation positions. Updating an older card does not restart pagination.
func (d *DB) FeedPage(ctx context.Context, conversation string, since, until, afterAt time.Time, afterID string, limit int) ([]FeedRow, error) {
	q := `(SELECT id, conversation, at, kind, ref, body FROM assistant_feed
		WHERE conversation = $1 AND at > $2 AND at <= $3
		AND (at, id) > ($4, $5) ORDER BY at, id LIMIT $6)
		UNION ALL
		(SELECT id, conversation, at, kind, ref, body FROM assistant_feed
		WHERE conversation = $1 AND kind = 'message' AND at <= $2
		AND sent_at > $2 AND sent_at <= $3 AND (at, id) > ($4, $5)
		ORDER BY at, id LIMIT $6)
		UNION ALL
		(SELECT id, conversation, at, kind, ref, body FROM assistant_feed
		WHERE conversation = $1 AND kind = 'message' AND at <= $2
		AND updated_at > $2 AND updated_at <= $3 AND (at, id) > ($4, $5)
		AND (sent_at IS NULL OR sent_at <= $2 OR sent_at > $3)
		ORDER BY at, id LIMIT $6)
		UNION ALL
		(SELECT f.id, f.conversation, f.at, f.kind, f.ref, f.body FROM task_plans p
		JOIN assistant_feed f ON f.ref = p.id AND f.conversation = p.conversation
		WHERE p.conversation = $1 AND f.kind = 'plan' AND f.at <= $2
		AND p.updated_at > $2 AND p.updated_at <= $3 AND (f.at, f.id) > ($4, $5)
		ORDER BY f.at, f.id LIMIT $6)
		UNION ALL
		(SELECT id, conversation, at, kind, ref, body FROM assistant_feed
		WHERE conversation = $1 AND kind = 'machine_handoff' AND at <= $2
		AND updated_at > $2 AND updated_at <= $3 AND (at, id) > ($4, $5)
		ORDER BY at, id LIMIT $6)
		ORDER BY at, id LIMIT $6`
	rows, err := d.pool.Query(ctx, q, conversation, since, until, afterAt, afterID, limit)
	if err != nil {
		return nil, err
	}
	return scanFeed(rows)
}

// FeedOpen is what a bounded feed read keeps from before its window: the cards in (after, before] that still ask
// something of the owner (the same rule as feedwindow.Open): a plan card whose plan is open, a task or start_remedy
// card whose to-do is not done, a message card neither sent nor dismissed. The newest limit of them, oldest first.
func (d *DB) FeedOpen(ctx context.Context, conversation string, after, before time.Time, limit int) ([]FeedRow, error) {
	q := `SELECT id, conversation, at, kind, ref, body FROM (
		SELECT f.id, f.conversation, f.at, f.kind, f.ref, f.body FROM assistant_feed f
	WHERE f.conversation = $1 AND f.at > $2 AND f.at <= $3 AND ` + feedOpenCondition + `
		ORDER BY f.at DESC, f.id DESC LIMIT $4) o
		ORDER BY at, id`
	rows, err := d.pool.Query(ctx, q, conversation, after, before, limit)
	if err != nil {
		return nil, err
	}
	return scanFeed(rows)
}

const feedDraftOpen = `f.kind = 'message' AND f.sent_at IS NULL AND f.body->>'dismissed_at' IS NULL`
const feedTodoOpen = `EXISTS (SELECT 1 FROM todos t WHERE t.id = f.ref AND t.done_at IS NULL)`

const feedOpenCondition = `(` + feedDraftOpen + `
	OR f.kind = 'plan' AND EXISTS (SELECT 1 FROM task_plans p
		WHERE p.id = f.ref AND p.conversation = f.conversation AND p.state = 'open')
	OR f.kind IN ('task', 'start_remedy') AND ` + feedTodoOpen + `)`
