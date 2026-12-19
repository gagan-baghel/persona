-- PutObject in server/internal/db/agent_shares.go inserts kind and leaves it intact on conflict.
-- shareCatalog, sharePreviewCreate and shareInspect in server/internal/devices/sharing_http.go supply the
-- literals 'snapshot', 'preview' and 'inspection'. sharePage in server/internal/devices/sharing.go supplies 'cursor'.
-- NOT VALID enforces inserts and updates without scanning existing rows.
ALTER TABLE agent_share_objects
    DROP CONSTRAINT IF EXISTS agent_share_objects_kind_check,
    ADD CONSTRAINT agent_share_objects_kind_check
        CHECK (kind IN ('snapshot', 'preview', 'cursor', 'inspection')) NOT VALID;
