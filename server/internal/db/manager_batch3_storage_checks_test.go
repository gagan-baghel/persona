package db

import (
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestManagerBatch3StorageChecks(t *testing.T) {
	const firstCheck = 20261128153650
	before := buildOf(t, func(version int64) bool { return version < firstCheck }, nil)
	for _, layout := range []struct {
		name string
		sets Sets
	}{{"manager", ManagerSet}, {"shared", AllSets}} {
		t.Run(layout.name, func(t *testing.T) {
			ctx := t.Context()
			d, err := Attach(ctx, freshDatabase(t), layout.sets)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(d.Close)
			if err := d.migrateFrom(ctx, before); err != nil {
				t.Fatal(err)
			}
			if _, err := d.pool.Exec(ctx, `
				INSERT INTO todos (id, title) VALUES ('todo', 'Example');
				INSERT INTO task_briefs (id, brief) VALUES ('brief', '{}');
			`); err != nil {
				t.Fatalf("seed estimate round parents: %v", err)
			}
			for _, check := range managerBatch3Checks {
				if _, err := d.pool.Exec(ctx, check.insert, check.constraint+"-old", check.invalid[0]); err != nil {
					t.Fatalf("seed historical row for %s: %v", check.constraint, err)
				}
			}
			if err := d.migrate(ctx); err != nil {
				t.Fatalf("upgrade with historical rows: %v", err)
			}
			if err := d.migrate(ctx); err != nil {
				t.Fatalf("reopen after upgrade: %v", err)
			}
			if err := d.migrateFrom(ctx, before); err != nil {
				t.Fatalf("older runner after upgrade: %v", err)
			}

			t.Run("defaults", func(t *testing.T) {
				for _, def := range []struct{ insert, want string }{
					{`INSERT INTO health_tells (id, client_id) VALUES ('default', 'default') RETURNING status`, assistantwire.HealthTellReceived},
					{`INSERT INTO session_mode_changes (machine_id, session_id, kind) VALUES ('machine', 'default', 'set') RETURNING actor_kind`, ""},
				} {
					var got string
					if err := d.pool.QueryRow(t.Context(), def.insert).Scan(&got); err != nil || got != def.want {
						t.Fatalf("%s: default = %q, want %q, err = %v", def.insert, got, def.want, err)
					}
				}
			})

			for _, check := range managerBatch3Checks {
				t.Run(check.constraint, func(t *testing.T) {
					ctx := t.Context()
					var historical string
					if err := d.pool.QueryRow(ctx, check.read, check.constraint+"-old").Scan(&historical); err != nil || historical != check.invalid[0] {
						t.Fatalf("historical value = %q, want %q, err = %v", historical, check.invalid[0], err)
					}
					var validated bool
					if err := d.pool.QueryRow(ctx, `SELECT convalidated FROM pg_constraint WHERE contype = 'c' AND conname = $1`,
						check.constraint).Scan(&validated); err != nil || validated {
						t.Fatalf("want an unvalidated check, got convalidated = %v, err = %v", validated, err)
					}

					updateID := check.constraint + "-0"
					for i, value := range check.valid {
						id := fmt.Sprintf("%s-%d", check.constraint, i)
						if _, err := d.pool.Exec(ctx, check.insert, id, value); err != nil {
							t.Fatalf("insert %q: %v", value, err)
						}
						if tag, err := d.pool.Exec(ctx, check.update, updateID, value); err != nil || tag.RowsAffected() != 1 {
							t.Fatalf("update %q: %s, %v", value, tag, err)
						}
					}
					for _, value := range check.invalid {
						_, err := d.pool.Exec(ctx, check.insert, check.constraint+"-invalid", value)
						requireStorageCheckViolation(t, err, check.constraint)
						_, err = d.pool.Exec(ctx, check.update, updateID, value)
						requireStorageCheckViolation(t, err, check.constraint)
					}
				})
			}
		})
	}
}

var managerBatch3Checks = []struct {
	constraint, insert, update, read string
	valid, invalid                   []string
}{
	{
		"health_tells_status_check",
		`INSERT INTO health_tells (id, client_id, status) VALUES ($1, $1, $2)`,
		`UPDATE health_tells SET status = $2 WHERE id = $1`,
		`SELECT status FROM health_tells WHERE id = $1`,
		[]string{assistantwire.HealthTellReceived, assistantwire.HealthTellDelivered, assistantwire.HealthTellFailed},
		[]string{"legacy", ""},
	},
	{
		"extension_storage_spaces_state_shape",
		`INSERT INTO extension_storage_spaces (id, extension_key, retained, state) VALUES ($1, 'extension', true, $2::jsonb)`,
		`UPDATE extension_storage_spaces SET state = $2::jsonb WHERE id = $1`,
		`SELECT state::text FROM extension_storage_spaces WHERE id = $1`,
		[]string{`{}`, `{"version":1,"entries":{},"queues":{},"blobs":{},"receipts":{}}`, `{"nested":[1,true,null,"text",{}]}`},
		[]string{`[]`, `null`, `true`, `42`, `"text"`},
	},
	{
		"session_mode_changes_kind_check",
		`INSERT INTO session_mode_changes (machine_id, session_id, kind) VALUES ('machine', $1, $2)`,
		`UPDATE session_mode_changes SET kind = $2 WHERE session_id = $1`,
		`SELECT kind FROM session_mode_changes WHERE session_id = $1`,
		[]string{ModeChangeSet, ModeChangeRestartDone, ModeChangeRestartFailed, ModeChangeRestartDropped, ModeChangeRuntimeObserved},
		[]string{"legacy", ""},
	},
	{
		"session_mode_changes_actor_kind_check",
		`INSERT INTO session_mode_changes (machine_id, session_id, kind, actor_kind) VALUES ('machine', $1, 'set', $2)`,
		`UPDATE session_mode_changes SET actor_kind = $2 WHERE session_id = $1`,
		`SELECT actor_kind FROM session_mode_changes WHERE session_id = $1`,
		[]string{"", "device", "hub", "extension", "assistant"},
		[]string{"legacy"},
	},
	{
		"task_estimate_rounds_kind_check",
		`INSERT INTO task_estimate_rounds (round_id, todo_id, brief_id, plan_id, dispatched_at, kind, read_only, role, tier, machine_id, repository)
			VALUES ($1, 'todo', 'brief', 'plan', now(), $2, false, 'worker', '', 'machine', '')`,
		`UPDATE task_estimate_rounds SET kind = $2 WHERE round_id = $1`,
		`SELECT kind FROM task_estimate_rounds WHERE round_id = $1`,
		[]string{"code", "general"},
		[]string{"legacy", ""},
	},
	{
		"task_estimate_rounds_role_check",
		`INSERT INTO task_estimate_rounds (round_id, todo_id, brief_id, plan_id, dispatched_at, kind, read_only, role, tier, machine_id, repository)
			VALUES ($1, 'todo', 'brief', 'plan', now(), 'general', false, $2, '', 'machine', '')`,
		`UPDATE task_estimate_rounds SET role = $2 WHERE round_id = $1`,
		`SELECT role FROM task_estimate_rounds WHERE round_id = $1`,
		[]string{"worker", "leader"},
		[]string{"legacy", ""},
	},
	{
		"assistant_search_items_role_check",
		`INSERT INTO assistant_search_items (machine_id, session_id, seq, item_id, role, body, folded)
			VALUES ('machine', 'session', 1, $1, $2, 'Example', 'example')`,
		`UPDATE assistant_search_items SET role = $2 WHERE item_id = $1`,
		`SELECT role FROM assistant_search_items WHERE item_id = $1`,
		[]string{"user", "assistant"},
		[]string{"system", ""},
	},
	{
		"agent_share_objects_kind_check",
		`INSERT INTO agent_share_objects (id, kind, actor, expires_at, body) VALUES ($1, $2, 'actor', now(), '{}')`,
		`UPDATE agent_share_objects SET kind = $2 WHERE id = $1`,
		`SELECT kind FROM agent_share_objects WHERE id = $1`,
		[]string{"snapshot", "preview", "cursor", "inspection"},
		[]string{"legacy", ""},
	},
	{
		"assistant_info_categories_kind_check",
		`INSERT INTO assistant_info_categories (kind, ref, category, by) VALUES ($2, $1, 'finance', 'model')`,
		`UPDATE assistant_info_categories SET kind = $2 WHERE ref = $1`,
		`SELECT kind FROM assistant_info_categories WHERE ref = $1`,
		[]string{InfoCategoryConversation, InfoCategoryCapture},
		[]string{"legacy", ""},
	},
}
