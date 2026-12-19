-- extension_schedules holds the manager-side host state of extension jobs declared by
-- the contributes.schedules manifest point (#13402): one row per (extension, contribution)
-- with its trigger, next due time, pause mark, open occurrence, fenced lease and the last
-- 20 run records (newest first).
--
-- There is deliberately no foreign key to plugins: built-in extensions and extensions
-- declared in manager.json may have no plugins row. The manager deletes a row explicitly
-- when its extension is uninstalled or renamed.
CREATE TABLE extension_schedules (
  extension text NOT NULL, contribution text NOT NULL, installed_at timestamptz NOT NULL,
  trigger text NOT NULL, next_due timestamptz, paused_at timestamptz,
  run_id text NOT NULL DEFAULT '', run_due timestamptz, attempt integer NOT NULL DEFAULT 0,
  lease_token text NOT NULL DEFAULT '', lease_until timestamptz, started_at timestamptz,
  runs jsonb NOT NULL DEFAULT '[]', updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (extension, contribution),
  CHECK (attempt BETWEEN 0 AND 3), CHECK (octet_length(runs::text) <= 131072));
