-- Exact-session communication grants must never look like an all-chats legacy message grant to an older binary.
-- Intermediate builds stored messages.target = ""; older readers treat that as every chat in the channel. Replace it
-- with a reserved value that fails their oc_ chat validation. Only delegation rows change; ordinary grants keep their
-- target. The registry revision moves so an older writer cannot CAS its stale document back.
UPDATE settings
SET value = jsonb_set(
    jsonb_set(
        value,
        '{revision}',
        to_jsonb(COALESCE((value->>'revision')::bigint, 0) + 1)
    ),
    '{authorizations}',
    (
        SELECT jsonb_agg(
            CASE
                WHEN auth_row->'messages' ? 'delegation'
                     AND COALESCE(auth_row->'messages'->>'target', '') = ''
                THEN jsonb_set(auth_row, '{messages,target}', to_jsonb('agent_communication'::text))
                ELSE auth_row
            END
        )
        FROM jsonb_array_elements(value->'authorizations') AS auth_row
    )
)
WHERE key = 'assistant.standing_authorizations'
  AND jsonb_typeof(value) = 'object'
  AND jsonb_typeof(value->'authorizations') = 'array'
  AND EXISTS (
      SELECT 1
      FROM jsonb_array_elements(value->'authorizations') AS auth_row
      WHERE auth_row->'messages' ? 'delegation'
        AND COALESCE(auth_row->'messages'->>'target', '') = ''
  );
