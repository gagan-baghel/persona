CREATE TABLE extension_import_sources (
    extension_key text NOT NULL,
    setting text NOT NULL,
    value jsonb NOT NULL CHECK (value <> 'null'::jsonb),
    PRIMARY KEY (extension_key, setting)
);
