package db

import (
	"bytes"
	"testing"
)

func TestHealthStrengthCatalogMigration(t *testing.T) {
	const version = 20261213064000
	const key = "machine_incline_chest_press"
	for _, legacy := range []bool{false, true} {
		name := "fresh"
		if legacy {
			name = "existing"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			url := freshDatabase(t)
			var before []byte
			const snapshot = `SELECT jsonb_build_array(
 (SELECT to_jsonb(e) - 'catalog_key' FROM health_strength_exercises e WHERE id=$1),
 (SELECT to_jsonb(s) FROM health_strength_sets s WHERE exercise_id=$1),
 (SELECT to_jsonb(d) FROM health_strength_drafts d WHERE id='00000000-0000-4000-8000-000000000003'))`
			if legacy {
				d, err := Attach(ctx, url, ManagerSet)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(d.Close)
				if err := d.migrateFrom(ctx, buildOf(t, func(v int64) bool { return v < version }, nil)); err != nil {
					t.Fatal(err)
				}
				if _, err := d.pool.Exec(ctx, `
 INSERT INTO health_strength_exercises (id, name, equipment, weight_rule, setting)
 VALUES ('00000000-0000-4000-8000-000000000001', 'Incline machine A', 'machine', 'stack', 'Seat 4');
 INSERT INTO health_strength_sets (id, exercise_id, weight, reps, at)
 VALUES ('00000000-0000-4000-8000-000000000002', '00000000-0000-4000-8000-000000000001', 30, 8, now());
 INSERT INTO health_strength_drafts (id, kind, body, conversation, machine_id, card_id, card_version, created_at, updated_at)
 VALUES ('00000000-0000-4000-8000-000000000003', 'sets',
 '{"sets":[{"exercise":"00000000-0000-4000-8000-000000000001","weight":32.5,"reps":8}]}',
 'test-conversation', 'test-machine', 'test-card', 1, now(), now());`); err != nil {
					t.Fatal(err)
				}
				if err := d.pool.QueryRow(ctx, snapshot, strengthID(1)).Scan(&before); err != nil {
					t.Fatal(err)
				}
			}
			d, err := Open(ctx, url, ManagerSet)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(d.Close)
			if legacy {
				var after []byte
				if err := d.pool.QueryRow(ctx, snapshot, strengthID(1)).Scan(&after); err != nil || !bytes.Equal(before, after) {
					t.Fatalf("upgrade changed the existing exercise, set or draft: before %s, after %s, err %v", before, after, err)
				}
			}
			secondID := strengthID(4)
			e, _, err := d.HealthStrengthExerciseSave(ctx, StrengthExercise{
				ID: secondID, Name: "Incline machine B", Equipment: "machine", WeightRule: "stack", Setting: "Seat 5",
			})
			if err != nil || e.CatalogKey != "" {
				t.Fatalf("new exercise should have no link: %+v, %v", e, err)
			}
			ids := []string{secondID}
			if legacy {
				ids = append(ids, strengthID(1))
			}
			for _, id := range ids {
				var empty bool
				if err := d.pool.QueryRow(ctx, "SELECT catalog_key IS NULL FROM health_strength_exercises WHERE id=$1", id).Scan(&empty); err != nil || !empty {
					t.Fatalf("exercise %s should have a SQL NULL link: %v", id, err)
				}
				if ok, err := d.HealthStrengthExerciseLink(ctx, id, "", key); err != nil || !ok {
					t.Fatalf("link %s to a shared catalog entry: %v, %v", id, ok, err)
				}
			}
			// A stale edit only writes the personal setting even though it was read before the link.
			e.Setting = "Seat 6"
			saved, _, err := d.HealthStrengthExerciseSave(ctx, e)
			if err != nil || saved.Setting != e.Setting || saved.CatalogKey != key {
				t.Fatalf("ordinary edit changed the association: %+v, %v", saved, err)
			}
			if ok, err := d.HealthStrengthExerciseLink(ctx, e.ID, "", "barbell_bench_press"); err != nil || ok {
				t.Fatalf("stale link editor should leave the stored link: %v, %v", ok, err)
			}
			if ok, err := d.HealthStrengthExerciseLink(ctx, e.ID, key, ""); err != nil || !ok {
				t.Fatalf("remove the link: %v, %v", ok, err)
			}
			loaded, err := d.HealthStrengthExercises(ctx, false)
			if err != nil || len(loaded) != len(ids) || loaded[len(loaded)-1].CatalogKey != "" ||
				legacy && loaded[0].CatalogKey != key {
				t.Fatalf("unlink only the chosen exercise: %+v, %v", loaded, err)
			}
		})
	}
}
