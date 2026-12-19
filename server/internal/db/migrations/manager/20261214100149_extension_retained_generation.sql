-- A restored space keeps its id. Preserve the generation that detached it
-- separately from the live plugin/installed_at pair, which must both be NULL.
ALTER TABLE extension_storage_spaces ADD COLUMN retained_installed_at timestamptz;
ALTER TABLE extension_import_sources ADD COLUMN retained_installed_at timestamptz;

-- Older import backups shared the reserved settings slot. Carry that ownership
-- forward only while it is still reserved and no live space has taken it over.
UPDATE extension_import_sources SET retained_installed_at = r.installed_at
FROM extension_retained_settings r
WHERE extension_import_sources.extension_key = r.extension_key
  AND NOT EXISTS (SELECT FROM extension_storage_spaces WHERE plugin = r.storage_id);
