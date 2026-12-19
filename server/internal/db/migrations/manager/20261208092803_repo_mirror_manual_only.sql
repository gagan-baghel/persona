-- Existing enabled mirrors with auto_sync off still refresh when a task uses them.
ALTER TABLE repo_mirrors ADD COLUMN manual_only BOOLEAN NOT NULL DEFAULT FALSE;
