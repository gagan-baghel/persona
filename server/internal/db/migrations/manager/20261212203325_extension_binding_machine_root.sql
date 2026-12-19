DO $$
DECLARE
    previous_definition text;
BEGIN
    SELECT pg_get_indexdef(indexrelid) INTO STRICT previous_definition
    FROM pg_index
    WHERE indexrelid = 'extension_binding_active_conversation'::regclass
      AND indrelid = 'extension_conversation_bindings'::regclass
      AND indisvalid AND indisunique AND indpred IS NOT NULL AND indnkeyatts = 1
      AND pg_get_indexdef(indexrelid, 1, false) = 'logical_conversation_id';

    DROP INDEX extension_binding_active_conversation;
    EXECUTE replace(previous_definition, '(logical_conversation_id)', '(machine_ref, logical_conversation_id)');
END;
$$;
