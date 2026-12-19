CREATE TABLE assistant_page_patch_receipts (
    page_id text NOT NULL REFERENCES assistant_pages(id) ON DELETE CASCADE,
    key_hash bytea NOT NULL,
    request_hash bytea NOT NULL,
    version bigint NOT NULL,
    content_at timestamptz NOT NULL,
    PRIMARY KEY (page_id, key_hash)
);
