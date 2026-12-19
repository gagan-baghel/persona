-- Desired-state reconciliation metadata. Older managers keep using the
-- explicit column list in their INSERT/UPDATE statements and ignore these
-- values during a rolling upgrade.
ALTER TABLE supervised_jobs ADD COLUMN management_mode text NOT NULL DEFAULT 'manual';
ALTER TABLE supervised_jobs ADD COLUMN config_revision text NOT NULL DEFAULT '';
ALTER TABLE supervised_jobs ADD COLUMN reconcile_suspended boolean NOT NULL DEFAULT false;
ALTER TABLE supervised_jobs ADD COLUMN owner_binding text NOT NULL DEFAULT '';
