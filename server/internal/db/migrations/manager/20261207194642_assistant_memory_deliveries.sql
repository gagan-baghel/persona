-- Memory delivery journal: one row per extension and chunk of entry ids actually
-- rendered into one memory section. It stores ids and assembly metadata only,
-- never entry text. Rows older than 30 days are deleted opportunistically by
-- the recorder (memoryapp.DeliveryRetentionDays).
CREATE TABLE assistant_memory_deliveries (
    id bigserial PRIMARY KEY,
    delivered_at timestamptz NOT NULL,
    extension_id text NOT NULL CHECK (btrim(extension_id) <> ''),
    entry_ids text[] NOT NULL CHECK (cardinality(entry_ids) > 0),
    conversation_id text NOT NULL DEFAULT '',
    -- Values of proto.AssistantMemoryRole; '' means the role was not known.
    role text NOT NULL DEFAULT '' CHECK (role IN ('', 'main', 'leader', 'worker', 'background')),
    space text NOT NULL DEFAULT '',
    project text NOT NULL DEFAULT '',
    scene text NOT NULL DEFAULT ''
);

CREATE INDEX assistant_memory_deliveries_ext_at
    ON assistant_memory_deliveries (extension_id, delivered_at DESC);
CREATE INDEX assistant_memory_deliveries_at
    ON assistant_memory_deliveries (delivered_at);
CREATE INDEX assistant_memory_deliveries_ids
    ON assistant_memory_deliveries USING gin (entry_ids);

-- Reverse-order rollback for operators (the migration framework applies forward files only):
-- DROP TABLE assistant_memory_deliveries;
