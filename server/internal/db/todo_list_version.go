package db

import "context"

// TodoListSourceVersion fingerprints the committed row versions behind the list's database reads, without hydrating
// their payloads. One statement observes all sources in the same snapshot, including changes made by another writer.
// Every (source, ctid) pair is unique within the snapshot, so an order-independent count + 128-bit XOR digest avoids
// sorting all row version strings on every cache validation.
func (d *DB) TodoListSourceVersion(ctx context.Context) (string, error) {
	const query = `SELECT count(*)::text || ':' ||
			COALESCE(bit_xor(hashtextextended(source || ':' || version, 0)), 0)::text || ':' ||
			COALESCE(bit_xor(hashtextextended(source || ':' || version, 1)), 0)::text
		FROM (
			SELECT 'todo' AS source, xmin::text || ctid::text AS version FROM todos
			UNION ALL SELECT 'supervision', xmin::text || ctid::text FROM todo_supervision
			UNION ALL SELECT 'blocker', xmin::text || ctid::text FROM todo_blockers
			UNION ALL SELECT 'repository', xmin::text || ctid::text FROM todo_repository_sets
			UNION ALL SELECT 'plan', xmin::text || ctid::text FROM task_plans
			UNION ALL SELECT 'brief', xmin::text || ctid::text FROM task_briefs
			UNION ALL SELECT 'brief_todo', xmin::text || ctid::text FROM task_brief_todos
			UNION ALL SELECT 'category', xmin::text || ctid::text FROM todo_category_assignments
			UNION ALL SELECT key, xmin::text || ctid::text FROM settings
				WHERE key IN ('assistant.acceptance', 'assistant.task_review_dismissals')
		) AS versions`
	var version string
	err := d.pool.QueryRow(ctx, query).Scan(&version)
	return version, err
}
