CREATE TABLE extension_conversation_bindings (
    owner_scope text NOT NULL CHECK (owner_scope <> ''),
    manager_scope text NOT NULL CHECK (manager_scope <> ''),
    installation_scope text NOT NULL CHECK (installation_scope <> ''),
    extension_id text NOT NULL CHECK (extension_id <> ''),
    scope_kind text NOT NULL CHECK (scope_kind <> ''),
    object_ref text NOT NULL CHECK (object_ref <> ''),
    logical_conversation_id text,
    machine_ref text,
    revision bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'unbound', 'replaced', 'invalidated')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (machine_ref, logical_conversation_id) REFERENCES logical_conversations (machine_id, session_id)
        MATCH FULL ON DELETE SET NULL
);

CREATE UNIQUE INDEX extension_binding_active_object ON extension_conversation_bindings
    (owner_scope, manager_scope, installation_scope, extension_id, scope_kind, object_ref) WHERE status = 'active';
CREATE UNIQUE INDEX extension_binding_active_conversation ON extension_conversation_bindings
    (logical_conversation_id) WHERE status = 'active';
CREATE INDEX extension_binding_history ON extension_conversation_bindings
    (owner_scope, manager_scope, installation_scope, extension_id, scope_kind, object_ref, revision DESC);
