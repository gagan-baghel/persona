package supervisionstore_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	a "github.com/nwverse/persona/server/internal/assistant/supervisors/supervisionstore"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

func TestMissingConversationHasNoAuthority(t *testing.T) {
	d := a.Open(nil, "main", "", nil)
	ctx := context.Background()
	if d.CanGovern(ctx, " ", a.NewTarget("", "", "")) {
		t.Fatal("a missing conversation governed an unassigned task")
	}
	if got := d.SupervisionChainAbove(ctx, " ", ""); !slices.Equal(got, []string{"main"}) {
		t.Fatalf("chain with no conversation or lead = %v", got)
	}
}

func TestSupervisorMigrationAndAPI(t *testing.T) {
	ctx := context.Background()
	url := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("database fixture unavailable")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	st, err := db.Open(ctx, url, db.ManagerSet)
	check(err)
	defer st.Close()
	d := a.Open(st, "main-1", "background-1", func(_ context.Context, id string) bool { return id == "guest-1" })
	leaders := []string{"lead-dir-2", "lead-dir-1"}
	check(st.PutSetting(ctx, "assistant", map[string]any{"leaders": leaders}))
	check(st.PutSetting(ctx, "assistant.directions", json.RawMessage(`{"lead-dir-1":{"name":"Alpha","project":"example","notes":"Review"},"past-1":{"ended_at":"2025-01-01T00:00:00Z"}}`)))
	for range 2 {
		check(st.Transaction(ctx, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `SELECT assistant_sync_directions((SELECT value FROM settings WHERE key='assistant'),(SELECT value FROM settings WHERE key='assistant.directions'))`)
			return err
		}))
	}
	check(st.Transaction(ctx, func(tx pgx.Tx) error {
		var ids []string
		var count int
		err := tx.QueryRow(ctx, `SELECT array_agg(conversation_id ORDER BY sort_order) FILTER(WHERE ended_at IS NULL),count(*) FROM assistant_supervisors`).Scan(&ids, &count)
		if count != 3 || !slices.Equal(ids, leaders) {
			t.Fatalf("history %d, leaders %v: %v", count, ids, err)
		}
		return err
	}))
	if v, ok := d.ActiveSupervisor(ctx, "lead-dir-1"); !ok || v.Name != "Alpha" || v.Notes != "Review" {
		t.Fatalf("direction: %+v", v)
	}
	for slug, raw := range map[string]string{"space-alpha": `{"supervisor":"lead-space-1","keep":true}`, "space-beta": `{"supervisor":"lead-dir-1"}`, "space-dirty": `{"supervisor":42}`, "space-missing": `{"supervisor":"missing-1"}`} {
		check(st.InsertTrack(ctx, db.Track{Slug: slug, Kind: "space", Template: "space", ConfigOverride: []byte(raw)}))
	}
	for _, id := range []string{"lead-space-1", "side-1", "main-1", "background-1", "guest-1", "archived-1", "lead-dir-1"} {
		slug := "space-alpha"
		if id == "lead-dir-1" {
			slug = "space-beta"
		}
		check(st.NoteConversationSpaces(ctx, []db.ConversationSpace{{MachineID: "node-a", SessionID: id, Space: slug}}))
	}
	check(st.PutSetting(ctx, "assistant.archived", json.RawMessage(`{"archived-1":{}}`)))
	var warnings []string
	for range 2 {
		d.Migrate(ctx, func(slug string, err error) { t.Log(slug, err); warnings = append(warnings, slug) })
	}
	if len(warnings) != 3 {
		t.Fatalf("warnings: %v", warnings)
	}
	rows, err := st.Tracks(ctx)
	check(err)
	for _, row := range rows {
		if strings.Contains(string(row.ConfigOverride), "supervisor") || row.Slug == "space-alpha" && !strings.Contains(string(row.ConfigOverride), "keep") {
			t.Fatal(row)
		}
	}
	if v, ok := d.SpaceSupervisorOf(ctx, "space-alpha"); !ok || v.ID != "lead-space-1" || v.MachineID != "" || len(v.Outside) > 0 {
		t.Fatalf("space: %+v", v)
	}
	if got := d.SupervisionChainAbove(ctx, "side-1", "space-alpha"); !slices.Equal(got, []string{"side-1", "lead-space-1", "main-1"}) {
		t.Fatal(got)
	}
	for _, id := range []string{"main-1", "background-1", "guest-1", "archived-1", "missing-1", "lead-dir-1"} {
		if !errors.Is(d.SetSpaceSupervisor(ctx, "space-alpha", id, nil), a.ErrAssignment) {
			t.Fatalf("allowed %s", id)
		}
	}
	if d.SetSpaceSupervisor(ctx, "space-beta", "lead-space-1", nil) == nil || d.SetSpaceSupervisor(ctx, "space-beta", "lead-dir-1", nil) == nil {
		t.Fatal("cross-space or dual role")
	}
	if err := st.PutSetting(ctx, "assistant", map[string]any{"leaders": []string{"lead-space-1"}}); err == nil {
		t.Fatal("dual role accepted")
	}
	var profile struct{ Leaders []string }
	_, err = st.Setting(ctx, "assistant", &profile)
	check(err)
	if !slices.Equal(profile.Leaders, leaders) {
		t.Fatal(profile)
	}
	terms, rank, err := d.Directions(ctx, nil)
	check(err)
	if len(terms) != 3 || terms["past-1"].EndedAt == nil || rank["lead-dir-1"] != 1 {
		t.Fatalf("directions: %v %v", terms, rank)
	}
	for scope, want := range map[string]int{"": 1, "direction": 1, "space": 1, "all": 2} {
		w := httptest.NewRecorder()
		a.Leaders(d, w, httptest.NewRequest("GET", "/leaders?scope="+scope, nil), func(context.Context) ([]map[string]string, error) {
			return []map[string]string{{"id": "lead-dir-1"}}, nil
		})
		var body struct{ Leaders []map[string]any }
		check(json.Unmarshal(w.Body.Bytes(), &body))
		if len(body.Leaders) != want {
			t.Fatal(w.Body.String())
		}
		if (scope == "space" || scope == "all") && body.Leaders[0]["scope"] == nil {
			t.Fatal(w.Body.String())
		}
		if scope == "space" && (body.Leaders[0]["name"] != "space-alpha" || body.Leaders[0]["title"] != "space-alpha") {
			t.Fatal(w.Body.String())
		}
		if (scope == "" || scope == "direction") && body.Leaders[0]["id"] != "lead-dir-1" {
			t.Fatal(w.Body.String())
		}
	}
	for _, id := range []string{"side-1", "side-1", "", "lead-space-1"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("PUT", "/", strings.NewReader(`{"conversation_id":"`+id+`"}`))
		r.SetPathValue("slug", "space-alpha")
		d.Put(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		tracks, err := st.Tracks(ctx)
		check(err)
		if tracks[0].Supervisor != id {
			t.Fatal(tracks)
		}
	}

	t.Run("LastGood", func(t *testing.T) { checkLastGood(t, st) })
	// Direct writes also drive the rollback profile without leaking space assignments.
	check(st.Transaction(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE assistant_supervisors SET ended_at=now() WHERE conversation_id='lead-dir-2' AND ended_at IS NULL`)
		return err
	}))
	_, err = st.Setting(ctx, "assistant", &profile)
	check(err)
	if !slices.Equal(profile.Leaders, []string{"lead-dir-1"}) {
		t.Fatalf("rollback projection: %+v", profile)
	}
	// A stale edit cannot change authority. Fresh edits preserve unrelated overrides.
	clean, id, err := a.SplitOverride(json.RawMessage(`{"supervisor":"side-1","keep":true}`))
	check(err)
	edit := rows[0]
	edit.ConfigOverride = clean
	edit.Title = "Updated"
	edit.Revision--
	if !errors.Is(d.SetSpaceSupervisor(ctx, edit.Slug, *id, &edit), db.ErrTrackRevision) {
		t.Fatal("stale update accepted")
	}
	if v, _ := d.SpaceSupervisorOf(ctx, edit.Slug); v.ID != "lead-space-1" {
		t.Fatal("stale supervisor")
	}
	edit.Revision++
	check(d.SetSpaceSupervisor(ctx, edit.Slug, *id, &edit))
	rows, err = st.Tracks(ctx)
	check(err)
	if rows[0].Title != "Updated" || strings.Contains(string(rows[0].ConfigOverride), "supervisor") {
		t.Fatal(rows[0])
	}
	if v, _ := d.SpaceSupervisorOf(ctx, edit.Slug); v.ID != "side-1" {
		t.Fatal("legacy edit dropped")
	}
	t.Run("ArchiveEligibilityAndProjection", func(t *testing.T) { checkProjection(t, st, d, rows[0]) })
	t.Run("CompanionLockOrder", func(t *testing.T) { checkCompanionLocks(t, st, url) })
	t.Run("ConcurrentWriters", func(t *testing.T) { checkConcurrentWriters(t, st, d) })
}

func checkProjection(t *testing.T, st *db.DB, d a.Directory, edit db.Track) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(q string) error {
		return st.Transaction(ctx, func(tx pgx.Tx) error { _, err := tx.Exec(ctx, q); return err })
	}
	scalar := func(q string) int64 {
		var n int64
		check(st.Transaction(ctx, func(tx pgx.Tx) error { return tx.QueryRow(ctx, q).Scan(&n) }))
		return n
	}
	var changes [][2]string
	d = d.Shared(new(a.Cache), nil, nil, func(_ context.Context, before, after []string) {
		changes = append(changes, [2]string{strings.Join(before, ","), strings.Join(after, ",")})
	})
	now := time.Now()
	edit.ArchivedAt = &now
	check(d.SetSpaceSupervisor(ctx, edit.Slug, "", &edit))
	if _, ok := d.SpaceSupervisorOf(ctx, edit.Slug); ok {
		t.Fatal("archived seat")
	}
	check(d.SetSpaceSupervisor(ctx, edit.Slug, "", nil))
	if !errors.Is(d.SetSpaceSupervisor(ctx, edit.Slug, "side-1", nil), a.ErrAssignment) {
		t.Fatal("appointed into archive")
	}
	edit.Revision++
	edit.ArchivedAt = nil
	check(d.SetSpaceSupervisor(ctx, edit.Slug, "side-1", &edit))
	check(d.EndSupervisor(ctx, "side-1", "test"))
	if !slices.Equal(changes, [][2]string{{"side-1", ""}, {"", "side-1"}, {"side-1", ""}}) {
		t.Fatal("post-commit role changes", changes)
	}
	if _, ok := d.ActiveSupervisor(ctx, "side-1"); ok {
		t.Fatal("stale dismissal")
	}
	t.Run("USM10Detached", func(t *testing.T) {
		check(d.SetSpaceSupervisor(ctx, edit.Slug, "side-1", nil))
		check(d.ReconcileSpaces(ctx))
		if _, ok := d.ActiveSupervisor(ctx, "side-1"); !ok {
			t.Fatal("active seat lost")
		}
		check(exec(`UPDATE assistant_conversation_spaces SET space='other' WHERE session_id='side-1'`))
		check(d.ReconcileSpaces(ctx))
		if _, ok := d.ActiveSupervisor(ctx, "side-1"); ok || scalar(`SELECT count(*) FROM assistant_supervisors WHERE conversation_id='side-1' AND ended_at IS NOT NULL AND end_reason='detached'`) != 1 {
			t.Fatal("detached seat retained")
		}
		check(exec(`UPDATE assistant_conversation_spaces SET space='space-alpha' WHERE session_id='side-1'`))
	})
	for _, origin := range []string{"meeting", "weekly_review", "channel", "lark_agent", "extension", "aside", "subagent", "task", "spawned", "inbox"} {
		check(st.PutSetting(ctx, "assistant.origins", map[string]any{"side-1": map[string]string{"origin": origin}}))
		if !errors.Is(d.SetSpaceSupervisor(ctx, edit.Slug, "side-1", nil), a.ErrAssignment) {
			t.Fatal(origin)
		}
	}
	check(st.PutSetting(ctx, "assistant.origins", map[string]any{}))
	check(st.PutSetting(ctx, db.ConversationDeletionsKey, json.RawMessage(`{"deleted":{"session_id":"side-1"}}`)))
	if !errors.Is(d.SetSpaceSupervisor(ctx, edit.Slug, "side-1", nil), a.ErrAssignment) {
		t.Fatal("deleted conversation")
	}
	check(st.PutSetting(ctx, db.ConversationDeletionsKey, map[string]any{}))
	check(exec(`INSERT INTO todos(id,title) VALUES('task-worker','Work')`))
	check(exec(`INSERT INTO todo_agents(todo_id,machine_id,session_id) VALUES('task-worker','node-a','side-1')`))
	if !errors.Is(d.SetSpaceSupervisor(ctx, edit.Slug, "side-1", nil), a.ErrAssignment) {
		t.Fatal("worker")
	}
	check(exec(`UPDATE todos SET done_at=now() WHERE id='task-worker'`))
	for _, key := range []string{"main", "background_supervisor"} {
		check(st.PutSetting(ctx, "assistant", map[string]any{key: "side-1", "leaders": []string{"side-1", "lead-dir-1"}}))
		if !errors.Is(d.SetSpaceSupervisor(ctx, edit.Slug, "side-1", nil), a.ErrAssignment) {
			t.Fatal(key)
		}
		if scalar(`SELECT count(*) FROM assistant_supervisors WHERE ended_at IS NULL AND conversation_id='side-1'`) != 0 {
			t.Fatal(key)
		}
	}
	check(st.PutSetting(ctx, "assistant", map[string]any{"leaders": []string{"lead-dir-1"}}))
	check(st.PutSetting(ctx, "assistant.directions", json.RawMessage(`{"lead-dir-1":{"projects":null,"at":"2024-01-01T00:00:00Z"},"old":{"ended_at":"bad"},"bad id":{}}`)))
	if scalar(`SELECT count(*) FROM assistant_supervisors WHERE (conversation_id='old' AND ended_at IS NOT NULL) OR (conversation_id='lead-dir-1' AND projects_json='[]' AND created_at='2024-01-01T00:00:00Z')`) != 2 {
		t.Fatal("history")
	}
	if scalar(`SELECT count(*) FROM assistant_supervisors WHERE conversation_id='bad id'`) != 0 {
		t.Fatal("invalid historical id")
	}
	const revision = `SELECT revision FROM settings WHERE key='assistant'`
	rev := scalar(revision)
	const version = `SELECT xmin::text::bigint FROM assistant_supervisors WHERE conversation_id='lead-dir-1' AND ended_at IS NULL`
	first := scalar(version)
	check(exec(`UPDATE settings SET value=jsonb_set(value,'{lead-dir-1,told}','true') WHERE key='assistant.directions'`))
	if first != scalar(version) {
		t.Fatal("unrelated metadata rewrote a seat")
	}
	check(exec(`UPDATE assistant_supervisors SET notes='review' WHERE conversation_id='lead-dir-1'`))
	if scalar(revision) != rev {
		t.Fatal("metadata bumped revision")
	}
	check(exec(`INSERT INTO assistant_outside_directions(direction_id) VALUES('lead-dir-1')`))
	check(exec(`UPDATE assistant_outside_directions SET machine_id='node-a',session_id='session-a' WHERE direction_id='lead-dir-1'`))
	if scalar(`SELECT count(*) FROM assistant_supervisors WHERE outside_json->>'session_id'='session-a'`) != 1 {
		t.Fatal("binding update")
	}
	terms, _, err := d.Directions(ctx, nil)
	check(err)
	if terms["lead-dir-1"].Binding == nil || terms["lead-dir-1"].Binding.SessionID != "session-a" {
		t.Fatal("missing current binding")
	}
	check(exec(`DELETE FROM assistant_outside_directions WHERE direction_id='lead-dir-1'`))
	if scalar(`SELECT count(*) FROM assistant_supervisors WHERE outside_json IS NOT NULL AND conversation_id='lead-dir-1'`) != 0 {
		t.Fatal("binding removal")
	}
	t.Run("ConcurrentProfileAndSeats", func(t *testing.T) {
		start := make(chan struct{})
		results := make(chan error, 3)
		for _, q := range []string{
			`INSERT INTO assistant_supervisors(conversation_id,scope) VALUES('new-a','direction')`,
			`INSERT INTO assistant_supervisors(conversation_id,scope) VALUES('new-b','direction')`,
			`UPDATE settings SET value=value||'{"main":"main-1"}' WHERE key='assistant'`,
		} {
			go func() { <-start; results <- exec(q) }()
		}
		close(start)
		for range 3 {
			if err := <-results; err != nil {
				t.Error(err)
			}
		}
	})
	if scalar(`SELECT jsonb_array_length(value->'leaders') FROM settings WHERE key='assistant'`) != 3 || scalar(revision) != rev+3 {
		t.Fatal("lost update or redundant CAS")
	}
	_, saved, err := st.CompareSettingRevision(ctx, "assistant", rev, map[string]any{"leaders": []string{"lead-dir-1"}})
	check(err)
	if saved {
		t.Fatal("stale CAS overwrote new seats")
	}
	check(d.EndSupervisor(ctx, "new-a", "first"))
	check(exec(`INSERT INTO assistant_supervisors(conversation_id,scope) VALUES('new-a','direction')`))
	check(d.EndSupervisor(ctx, "new-a", "second"))
	check(st.PutSetting(ctx, "assistant.directions", json.RawMessage(`{"new-a":{"ended_at":"2020-01-01T00:00:00Z"}}`)))
	if scalar(`SELECT count(*) FROM assistant_supervisors WHERE conversation_id='new-a' AND ended_at>='2024-01-01'`) != 2 {
		t.Fatal("stale end")
	}
}

// Hold a real profile edit open between its first and second settings writes.
// A single-key writer must be able to finish in that gap. Otherwise it holds
// the companion row while waiting on the first writer's projection lock.
func checkCompanionLocks(t *testing.T, st *db.DB, url string) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	other, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close(context.Background())
	if _, err := other.Exec(ctx, `SET lock_timeout='2s'`); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"assistant.archived", db.ConversationDeletionsKey, "assistant.external_agent_origins", "assistant.guests", "assistant.origins", "assistant.directions"} {
		t.Run(key, func(t *testing.T) {
			err := st.Transaction(ctx, func(tx pgx.Tx) error {
				if _, err := tx.Exec(ctx, `UPDATE settings SET value=jsonb_set(value,'{main}',to_jsonb($1::text)) WHERE key='assistant'`, "profile-"+key); err != nil {
					return err
				}
				if _, err := other.Exec(ctx, `INSERT INTO settings(key,value) VALUES($1,'{}') ON CONFLICT(key) DO UPDATE SET value=settings.value`, key); err != nil {
					return err
				}
				if key == db.ConversationDeletionsKey {
					_, err := tx.Exec(ctx, `SELECT revision FROM settings WHERE key=$1 FOR SHARE`, key)
					return err
				}
				_, err := tx.Exec(ctx, `UPDATE settings SET value=value WHERE key=$1`, key)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
	// Candidate guards must conflict with validation but not projection.
	if err := st.Transaction(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT assistant_lock_supervisors()`); err != nil {
			return err
		}
		_, err := other.Exec(ctx, `UPDATE settings SET value=value WHERE key='assistant.archived'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// Exercise production writers as well as the fixed interleaving above.
// Only an optimistic revision mismatch may retry. Any SQL error fails.
func checkConcurrentWriters(t *testing.T, st *db.DB, d a.Directory) {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	const rounds = 32
	parallel := func(t *testing.T, work ...func(int) error) {
		t.Helper()
		start := make(chan struct{})
		done := make(chan error, len(work))
		for _, run := range work {
			go func() {
				<-start
				for i := range rounds {
					if err := run(i); err != nil {
						done <- err
						return
					}
				}
				done <- nil
			}()
		}
		close(start)
		for range work {
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
	}
	empty := map[string]any{}
	keys := []string{"assistant.archived", db.ConversationDeletionsKey}
	for _, key := range keys {
		if err := st.PutSetting(ctx, key, empty); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("CompareSettingsAndAssignments", func(t *testing.T) {
		parallel(t, func(i int) error {
			for {
				expected := map[string]int64{}
				for _, key := range []string{"assistant", keys[0], keys[1]} {
					var raw json.RawMessage
					rev, ok, err := st.SettingWithRevision(ctx, key, &raw)
					if err != nil {
						return err
					}
					if !ok {
						return errors.New("missing companion")
					}
					expected[key] = rev
				}
				profile := map[string]any{"main": fmt.Sprintf("main-%d", i), "leaders": []string{"lead-dir-1"}}
				_, saved, err := st.CompareSettingsRevisions(ctx, expected, map[string]any{"assistant": profile})
				if err != nil || saved {
					return err
				}
			}
		}, func(int) error { return st.PutSetting(ctx, db.ConversationDeletionsKey, empty) },
			func(int) error { return st.PutSetting(ctx, "assistant.archived", empty) },
			func(i int) error {
				return d.SetSpaceSupervisor(ctx, "space-alpha", []string{"side-1", "lead-space-1"}[i%2], nil)
			})
	})
	t.Run("OutsideDirectionAndBook", func(t *testing.T) {
		parallel(t, func(i int) error {
			id := fmt.Sprintf("direction-%d", i)
			return st.CreateOutsideDirection(ctx, id, db.OutsideDirection{}, map[string]any{
				"assistant":            map[string]any{"leaders": []string{id}},
				"assistant.directions": map[string]any{id: map[string]string{"name": "Review"}},
			})
		}, func(int) error { return st.PutSetting(ctx, "assistant.directions", empty) })
		terms, rank, err := d.Directions(ctx, nil)
		id := fmt.Sprintf("direction-%d", rounds-1)
		if _, ok := rank[id]; err != nil || !ok || len(rank) != 1 || terms[id].Binding == nil {
			t.Fatalf("final assignment: %v %v", rank, err)
		}
	})
}
