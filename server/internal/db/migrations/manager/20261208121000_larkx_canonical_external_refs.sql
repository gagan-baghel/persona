-- #26194 slice 4: canonicalize persisted provider="larkx" external references.
--
-- The direct `larkx` connector stored refs with the generic source/item shape
-- ({provider:"larkx", container:{kind:"source",id:"larkx"},
--   item:{kind:"item",id:"<chat_id>"}} or "<chat_id>:<root_msg_id>"). The
-- BuildExternalPath fix (PR #26201) makes NEW arrivals build canonical
-- provider="lark" chat/thread refs, and externalbindingadapt.canonicalLegacyLarkx
-- normalizes legacy wire rows at read time. This migration also normalizes the
-- persisted rows and their lookup keys at rest so the tables are canonical.
--
-- The transformation mirrors canonicalLegacyLarkx in
-- server/internal/assistant/externalbinding/externalbindingadapt/ref.go:
--   * container.kind = "chat"            -> keep chat/thread segments, rename provider
--   * container source/larkx + item id    -> split "<chat>[:<topic>]" into chat/thread
--   * no usable container/item            -> bare {provider:"lark"} (channel preserved)
-- Rows that would collide with an existing canonical lark ref under a unique
-- constraint are left as provider="larkx"; the read-time adapter canonicalization
-- still makes them match, and larkx is a new connector with no broad production
-- data. Watches have no unique ref constraint and are always rewritten.

CREATE OR REPLACE FUNCTION pg_temp.canonical_larkx_external_ref(r jsonb) RETURNS jsonb
LANGUAGE sql IMMUTABLE AS $$
    WITH parts AS (
        SELECT
            CASE
                WHEN r->'container'->>'kind' = 'chat' THEN r->'container'->>'id'
                WHEN r->'container'->>'kind' = 'source'
                     AND COALESCE(r->'container'->>'id', 'larkx') = 'larkx'
                THEN split_part(COALESCE(r->'item'->>'id', ''), ':', 1)
                ELSE ''
            END AS chat_id,
            CASE
                WHEN r->'container'->>'kind' = 'chat' AND r->'item'->>'kind' = 'thread'
                    THEN r->'item'->>'id'
                WHEN r->'container'->>'kind' = 'source'
                     AND COALESCE(r->'container'->>'id', 'larkx') = 'larkx'
                     AND position(':' IN COALESCE(r->'item'->>'id', '')) > 0
                THEN split_part(COALESCE(r->'item'->>'id', ''), ':', 2)
                ELSE ''
            END AS topic_id
    )
    SELECT jsonb_strip_nulls(jsonb_build_object(
        'provider', 'lark',
        'channel', NULLIF(r->>'channel', ''),
        'container', CASE WHEN p.chat_id <> ''
                          THEN jsonb_build_object('kind', 'chat', 'id', p.chat_id) END,
        'item', CASE WHEN p.topic_id <> ''
                     THEN jsonb_build_object('kind', 'thread', 'id', p.topic_id) END
    ))
    FROM parts p;
$$;

-- assistant_external_watches: external_ref is jsonb with no unique constraint.
UPDATE assistant_external_watches
SET external_ref = pg_temp.canonical_larkx_external_ref(external_ref)
WHERE external_ref->>'provider' = 'larkx';

-- assistant_external_bindings: UNIQUE(external_ref, target_kind, target_id). Skip a
-- legacy row whose canonical ref would collide with an existing binding for the same
-- target; the read-time adapter still canonicalizes it.
UPDATE assistant_external_bindings b
SET external_ref = pg_temp.canonical_larkx_external_ref(b.external_ref)
WHERE b.external_ref->>'provider' = 'larkx'
  AND NOT EXISTS (
      SELECT 1 FROM assistant_external_bindings b2
      WHERE b2.target_kind = b.target_kind
        AND b2.target_id = b.target_id
        AND b2.external_ref = pg_temp.canonical_larkx_external_ref(b.external_ref)
        AND b2.ctid <> b.ctid
  );

-- assistant_external_source_policies: external_ref is the PRIMARY KEY. Skip rows whose
-- canonical lark ref already exists (the existing policy wins; adapter read-time
-- canonicalization keeps the legacy row functional).
UPDATE assistant_external_source_policies p
SET external_ref = pg_temp.canonical_larkx_external_ref(p.external_ref)
WHERE p.external_ref->>'provider' = 'larkx'
  AND NOT EXISTS (
      SELECT 1 FROM assistant_external_source_policies p2
      WHERE p2.external_ref = pg_temp.canonical_larkx_external_ref(p.external_ref)
        AND p2.ctid <> p.ctid
  );

DROP FUNCTION pg_temp.canonical_larkx_external_ref(jsonb);
