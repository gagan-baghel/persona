ALTER TABLE plugins ADD COLUMN package_digest text NOT NULL DEFAULT '';

CREATE TABLE extension_retained_settings (
    storage_id text PRIMARY KEY,
    extension_key text NOT NULL UNIQUE,
    installed_at timestamptz NOT NULL,
    provider text NOT NULL,
    version text NOT NULL,
    -- opaque: an extension's saved settings, shaped by its own manifest's configuration schema; kept as last saved for a reinstall.
    config jsonb NOT NULL
);

ALTER TABLE extension_storage_spaces
    ADD COLUMN retained_provider text,
    ADD COLUMN retained_version text NOT NULL DEFAULT '';
