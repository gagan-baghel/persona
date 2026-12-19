CREATE INDEX IF NOT EXISTS todos_inbox_backlink ON todos (inbox_item) WHERE inbox_item <> '';

CREATE INDEX IF NOT EXISTS task_links_inbox_item ON task_links ((meta_json->>'inbox_item_id'))
    WHERE jsonb_typeof(meta_json->'inbox_item_id') = 'string';
