CREATE TABLE extension_secrets (
    plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,
    key_name text NOT NULL CHECK (octet_length(key_name) BETWEEN 1 AND 128),
    space_id text NOT NULL REFERENCES extension_storage_spaces(id) ON DELETE CASCADE,
    sealed text NOT NULL CHECK (sealed <> ''),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (plugin, key_name)
);

CREATE TABLE extension_retained_secrets (
    space_id text NOT NULL REFERENCES extension_storage_spaces(id) ON DELETE CASCADE,
    plugin text NOT NULL,
    key_name text NOT NULL,
    sealed text NOT NULL CHECK (sealed <> ''),
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (space_id, key_name)
);
