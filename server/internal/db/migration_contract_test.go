package db

import (
	"io/fs"
	"slices"
	"testing"
)

func TestEmbeddedMigrationsAreExpandOnly(t *testing.T) {
	violations, err := CheckEmbeddedMigrations(AllSets)
	if err != nil {
		t.Fatalf("CheckEmbeddedMigrations: %v", err)
	}
	if len(violations) != 0 {
		for _, v := range violations {
			t.Error(v.String())
		}
	}
}

func TestCheckMigrationSourcesExpandOnlyContractRules(t *testing.T) {
	t.Run("expand-only statements pass", func(t *testing.T) {
		violations := expandOnlyViolations("manager", []MigrationSource{
			{Name: "20261204000001_init.sql", SQL: `
				-- DROP TABLE in comment is ignored.
				/* ALTER TABLE items DROP COLUMN x; */
				CREATE TABLE items (
					id text PRIMARY KEY,
					status text NOT NULL CHECK (status IN ('open', 'closed')),
					note text NOT NULL DEFAULT 'DROP TABLE in string'
				);
			`},
			{Name: "20261204000002_expand.sql", SQL: `
				ALTER TABLE items
					ADD COLUMN IF NOT EXISTS priority int NOT NULL DEFAULT 0,
					ADD COLUMN IF NOT EXISTS extra text,
					ADD COLUMN IF NOT EXISTS computed int GENERATED ALWAYS AS (priority + 1) STORED;
				CREATE TEMP TABLE scratch (id text);
				DROP TABLE scratch;
			`},
			{Name: "20261204000003_widen_check.sql", SQL: `
				ALTER TABLE items DROP CONSTRAINT items_status_check;
				ALTER TABLE items ADD CONSTRAINT items_status_check CHECK (status IN ('open', 'closed', 'archived'));
			`},
			{Name: "20261204000004_set_not_null_with_default.sql", SQL: `
				ALTER TABLE items ADD COLUMN registered_at timestamptz;
				UPDATE items SET registered_at = now();
				ALTER TABLE items ALTER COLUMN registered_at SET NOT NULL;
				ALTER TABLE items ALTER COLUMN registered_at SET DEFAULT now();
			`},
		})
		if len(violations) != 0 {
			t.Fatalf("unexpected violations on expand-only migrations: %+v", violations)
		}
	})

	cases := []struct {
		name  string
		setup string
		mig   string
		want  []string
	}{
		{
			name:  "drop table",
			setup: "CREATE TABLE legacy (id text PRIMARY KEY);",
			mig:   "DROP TABLE IF EXISTS legacy;",
			want:  []string{"drop_table"},
		},
		{
			name:  "truncate table",
			setup: "CREATE TABLE items (id text PRIMARY KEY);",
			mig:   "TRUNCATE TABLE items;",
			want:  []string{"truncate_table"},
		},
		{
			name:  "drop column",
			setup: "CREATE TABLE items (id text PRIMARY KEY, old_col text);",
			mig:   "ALTER TABLE items DROP COLUMN IF EXISTS old_col;",
			want:  []string{"drop_column"},
		},
		{
			name:  "alter column type",
			setup: "CREATE TABLE items (id text PRIMARY KEY, payload text);",
			mig:   "ALTER TABLE items ALTER COLUMN payload SET DATA TYPE jsonb USING payload::jsonb;",
			want:  []string{"alter_column_type"},
		},
		{
			name:  "rename table and column",
			setup: "CREATE TABLE items (id text PRIMARY KEY, title text);",
			mig:   "ALTER TABLE items RENAME COLUMN title TO name; ALTER TABLE items RENAME TO records;",
			want:  []string{"rename_column", "rename_table"},
		},
		{
			name:  "add not null without default",
			setup: "CREATE TABLE items (id text PRIMARY KEY);",
			mig:   "ALTER TABLE items ADD COLUMN required_col text NOT NULL;",
			want:  []string{"add_not_null_no_default"},
		},
		{
			name:  "set not null without default",
			setup: "CREATE TABLE items (id text PRIMARY KEY, opt text);",
			mig:   "ALTER TABLE items ALTER COLUMN opt SET NOT NULL;",
			want:  []string{"set_not_null_no_default"},
		},
		{
			name:  "drop primary key",
			setup: "CREATE TABLE items (id text PRIMARY KEY);",
			mig:   "ALTER TABLE items DROP CONSTRAINT items_pkey;",
			want:  []string{"drop_primary_key"},
		},
		{
			name:  "narrow check constraint",
			setup: "CREATE TABLE blockers (id text PRIMARY KEY, state text NOT NULL CHECK (state IN ('waiting', 'active', 'done')));",
			mig: `
				ALTER TABLE blockers DROP CONSTRAINT blockers_state_check;
				ALTER TABLE blockers ADD CONSTRAINT blockers_state_check CHECK (state IN ('active', 'done'));
			`,
			want: []string{"narrow_check_constraint"},
		},
		{
			name:  "destructive ddl inside DO block",
			setup: "CREATE TABLE items (id text PRIMARY KEY, old_col text);",
			mig: `
				DO $$
				BEGIN
					IF to_regclass('items') IS NOT NULL THEN
						ALTER TABLE items DROP COLUMN old_col;
					END IF;
				END $$;
			`,
			want: []string{"drop_column"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			violations := expandOnlyViolations("manager", []MigrationSource{
				{Name: "20261204000001_setup.sql", SQL: tc.setup},
				{Name: "20261204000002_bad.sql", SQL: tc.mig},
			})
			var got []string
			for _, v := range violations {
				got = append(got, v.Rule)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("rules = %v, want %v (violations=%+v)", got, tc.want, violations)
			}
		})
	}
}

// TestCheckMigrationSourcesGapRules covers the gap rules: they apply to every migration that has not shipped, whatever
// its version, on tables N-1 already has (a table created by a gap-checked migration is exempt), and to the functions
// and triggers an earlier migration created.
func TestCheckMigrationSourcesGapRules(t *testing.T) {
	const oldName, newName = "20261209000000_old.sql", "20261215000001_new.sql"
	const setup = `CREATE TABLE items (id text PRIMARY KEY, a text, b text);
		CREATE FUNCTION touch() RETURNS trigger AS $$ BEGIN RETURN NEW; END $$ LANGUAGE plpgsql;
		CREATE TRIGGER items_audit AFTER UPDATE ON items FOR EACH ROW EXECUTE FUNCTION touch();`
	shippedOld := map[string]bool{"manager/" + oldName: true}
	cases := []struct {
		name string
		mig  string
		want []string
	}{
		{"unique index on existing table", "CREATE UNIQUE INDEX items_a ON items (a);", []string{"create_unique_index"}},
		{"plain index allowed", "CREATE INDEX items_a ON items (a);", nil},
		{"add unique constraint", "ALTER TABLE items ADD CONSTRAINT items_a_key UNIQUE (a);", []string{"add_constraint_unique_fk_exclude"}},
		{"add foreign key", "ALTER TABLE items ADD CONSTRAINT items_b_fk FOREIGN KEY (b) REFERENCES other (id);", []string{"add_constraint_unique_fk_exclude"}},
		{"add check", "ALTER TABLE items ADD CONSTRAINT items_a_ok CHECK (length(a) > 0);", []string{"add_check_constraint"}},
		{"add column with check", "ALTER TABLE items ADD COLUMN c text CHECK (c IN ('x', 'y'));", []string{"add_check_constraint"}},
		{"trigger on existing table", "CREATE TRIGGER items_touch BEFORE UPDATE ON items FOR EACH ROW EXECUTE FUNCTION touch();", []string{"create_trigger"}},
		{"replace function", "CREATE OR REPLACE FUNCTION touch() RETURNS trigger AS $$ BEGIN RETURN NEW; END $$ LANGUAGE plpgsql;", []string{"replace_function"}},
		{"drop function", "DROP FUNCTION touch();", []string{"drop_function_or_trigger"}},
		{"plain function allowed", "CREATE FUNCTION fresh_fn() RETURNS int AS $$ SELECT 1 $$ LANGUAGE sql;", nil},
		{"drop a trigger an earlier migration created", "DROP TRIGGER IF EXISTS items_audit ON items;", []string{"drop_function_or_trigger"}},
		{"drop a list naming a function an earlier migration created", "DROP FUNCTION IF EXISTS fresh_fn(), touch() CASCADE;", []string{"drop_function_or_trigger"}},
		{"replace a function no earlier migration created", `CREATE OR REPLACE FUNCTION fresh_fn() RETURNS int AS $$ SELECT 1 $$ LANGUAGE sql;
			CREATE OR REPLACE FUNCTION fresh_fn() RETURNS int AS $$ SELECT 2 $$ LANGUAGE sql;`, nil},
		{"drop a function no earlier migration created", `DROP FUNCTION IF EXISTS fresh_fn();
			CREATE FUNCTION fresh_fn() RETURNS int AS $$ SELECT 1 $$ LANGUAGE sql;`, nil},
		{"a trigger name on another table is another trigger", "DROP TRIGGER IF EXISTS items_audit ON others;", nil},
		{"recreating a new trigger on an existing table is still a trigger on it", `DROP TRIGGER IF EXISTS items_new ON items;
			CREATE TRIGGER items_new AFTER INSERT ON items FOR EACH ROW EXECUTE FUNCTION touch();`, []string{"create_trigger"}},
		{"delete on existing table", "DELETE FROM items WHERE a = 'x';", []string{"data_delete"}},
		{"update of existing column", "UPDATE items SET b = 'y' WHERE a = 'x';", []string{"data_update"}},
		{"update of column added in the same file", "ALTER TABLE items ADD COLUMN registered_at timestamptz; UPDATE items SET registered_at = now();", nil},
		{"gap rules inside a DO block", "DO $$ BEGIN IF to_regclass('items') IS NOT NULL THEN DELETE FROM items; END IF; END $$;", []string{"data_delete"}},
		{"new table is exempt", "", nil}, // checked below on its own
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "new table is exempt" {
				// The table and everything on it is created by the gap-checked migration itself.
				violations := checkMigrationSourcesAgainst("manager", []MigrationSource{{Name: newName, SQL: `
					CREATE TABLE fresh (id text PRIMARY KEY, a text);
					CREATE UNIQUE INDEX fresh_a ON fresh (a);
					ALTER TABLE fresh ADD CONSTRAINT fresh_a_check CHECK (length(a) > 0);
					CREATE TRIGGER fresh_touch BEFORE UPDATE ON fresh FOR EACH ROW EXECUTE FUNCTION touch();
					DELETE FROM fresh;
					UPDATE fresh SET a = 'x';`}}, map[string]bool{})
				if len(violations) != 0 {
					t.Fatalf("a new table must be exempt, got %+v", violations)
				}
				return
			}
			violations := checkMigrationSourcesAgainst("manager", []MigrationSource{
				{Name: oldName, SQL: setup},
				{Name: newName, SQL: tc.mig},
			}, shippedOld)
			var got []string
			for _, v := range violations {
				got = append(got, v.Rule)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("rules = %v, want %v (violations=%+v)", got, tc.want, violations)
			}
		})
	}

	t.Run("a later file altering a table created earlier is checked", func(t *testing.T) {
		violations := checkMigrationSourcesAgainst("manager", []MigrationSource{
			{Name: newName, SQL: "CREATE TABLE fresh (id text PRIMARY KEY, a text);"},
			{Name: "20261215000002_next.sql", SQL: "ALTER TABLE fresh ADD CONSTRAINT fresh_a_key UNIQUE (a);"},
		}, map[string]bool{})
		if len(violations) != 1 || violations[0].Rule != "add_constraint_unique_fk_exclude" {
			t.Fatalf("freshness must end with the creating file: %+v", violations)
		}
	})

	t.Run("a later file replacing or dropping what an earlier unshipped file created is checked", func(t *testing.T) {
		violations := checkMigrationSourcesAgainst("manager", []MigrationSource{
			{Name: newName, SQL: `CREATE TABLE fresh (id text PRIMARY KEY);
				CREATE OR REPLACE FUNCTION fresh_fn() RETURNS trigger AS $$ BEGIN RETURN NEW; END $$ LANGUAGE plpgsql;
				DROP TRIGGER IF EXISTS fresh_touch ON fresh;
				CREATE TRIGGER fresh_touch BEFORE UPDATE ON fresh FOR EACH ROW EXECUTE FUNCTION fresh_fn();`},
			{Name: "20261215000002_next.sql", SQL: `CREATE OR REPLACE FUNCTION fresh_fn() RETURNS trigger AS $$ BEGIN RETURN NULL; END $$ LANGUAGE plpgsql;
				DROP TRIGGER fresh_touch ON fresh;`},
		}, map[string]bool{})
		var got []string
		for _, v := range violations {
			got = append(got, v.Migration+":"+v.Rule)
		}
		want := []string{"20261215000002_next.sql:replace_function", "20261215000002_next.sql:drop_function_or_trigger"}
		if !slices.Equal(got, want) {
			t.Fatalf("rules = %v, want %v", got, want)
		}
	})

	t.Run("shipped migrations are exempt", func(t *testing.T) {
		violations := checkMigrationSourcesAgainst("manager", []MigrationSource{
			{Name: oldName, SQL: setup + " CREATE UNIQUE INDEX items_a ON items (a); DELETE FROM items;"},
		}, shippedOld)
		if len(violations) != 0 {
			t.Fatalf("shipped migrations must not be gap-checked: %+v", violations)
		}
	})

	t.Run("drop and add CHECK IN on existing table", func(t *testing.T) {
		const checkSetup = `CREATE TABLE items (
			id text PRIMARY KEY,
			status text NOT NULL CHECK (status IN ('open', 'closed')),
			note text CHECK (length(note) > 0)
		);`
		checkCases := []struct {
			name string
			mig  string
			want []string
		}{
			{
				name: "strict widening allowed",
				mig: `ALTER TABLE items
					DROP CONSTRAINT IF EXISTS items_status_check,
					ADD CONSTRAINT items_status_check CHECK (status IN ('open', 'closed', 'archived')) NOT VALID;`,
				want: nil,
			},
			{
				name: "narrowing still blocked with narrow_check_constraint",
				mig: `ALTER TABLE items
					DROP CONSTRAINT IF EXISTS items_status_check,
					ADD CONSTRAINT items_status_check CHECK (status IN ('open')) NOT VALID;`,
				want: []string{"narrow_check_constraint"},
			},
			{
				name: "new CHECK IN without drop blocked with add_check_constraint",
				mig:  `ALTER TABLE items ADD CONSTRAINT items_note_in_check CHECK (note IN ('a', 'b'));`,
				want: []string{"add_check_constraint"},
			},
			{
				name: "drop non-IN CHECK then add CHECK IN still blocked",
				mig: `ALTER TABLE items
					DROP CONSTRAINT IF EXISTS items_note_check,
					ADD CONSTRAINT items_note_check CHECK (note IN ('a', 'b'));`,
				want: []string{"add_check_constraint"},
			},
			{
				name: "reusing dropped CHECK IN name on different column still blocked",
				mig: `ALTER TABLE items
					DROP CONSTRAINT IF EXISTS items_status_check,
					ADD CONSTRAINT items_status_check CHECK (note IN ('open', 'closed', 'archived'));`,
				want: []string{"add_check_constraint"},
			},
		}
		for _, tc := range checkCases {
			t.Run(tc.name, func(t *testing.T) {
				violations := checkMigrationSourcesAgainst("manager", []MigrationSource{
					{Name: oldName, SQL: checkSetup},
					{Name: newName, SQL: tc.mig},
				}, shippedOld)
				var got []string
				for _, v := range violations {
					got = append(got, v.Rule)
				}
				if !slices.Equal(got, tc.want) {
					t.Fatalf("rules = %v, want %v (violations=%+v)", got, tc.want, violations)
				}
			})
		}
	})
}

// TestGapRulesFollowShippedNotVersion: a migration the base does not have is gap-checked whatever its version, so an
// old-looking timestamp cannot exempt it. The same file, once shipped, is not.
func TestGapRulesFollowShippedNotVersion(t *testing.T) {
	const backdated = "20261201000000_backdated.sql"
	sql := "ALTER TABLE items ADD CONSTRAINT items_a_key UNIQUE (a);"
	src := []MigrationSource{{Name: backdated, SQL: sql}}
	if got := checkMigrationSourcesAgainst("manager", src, map[string]bool{}); len(got) != 1 ||
		got[0].Rule != "add_constraint_unique_fk_exclude" {
		t.Fatalf("an unshipped backdated migration must be gap-checked, got %+v", got)
	}
	if got := checkMigrationSourcesAgainst("manager", src, map[string]bool{"manager/" + backdated: true}); len(got) != 0 {
		t.Fatalf("a shipped migration must not be gap-checked, got %+v", got)
	}
}

// TestGrandfatheredListNamesEmbeddedMigrations: every entry of the shipped list is an embedded migration. A stale or
// misspelt entry would exempt nothing and hide a missing file.
func TestGrandfatheredListNamesEmbeddedMigrations(t *testing.T) {
	if len(migrationGrandfathered) == 0 {
		t.Fatal("migrationGrandfathered is empty")
	}
	for key := range migrationGrandfathered {
		if _, err := fs.Stat(migrations, "migrations/"+key); err != nil {
			t.Errorf("migrationGrandfathered lists %s, which is not an embedded migration: %v", key, err)
		}
	}
}

// expandOnlyViolations checks sources for the expand-only rules alone: every source counts as shipped, so the gap
// rules (tested separately) do not apply.
func expandOnlyViolations(part string, sources []MigrationSource) []MigrationContractViolation {
	shipped := map[string]bool{}
	for _, src := range sources {
		shipped[part+"/"+src.Name] = true
	}
	return checkMigrationSourcesAgainst(part, sources, shipped)
}
