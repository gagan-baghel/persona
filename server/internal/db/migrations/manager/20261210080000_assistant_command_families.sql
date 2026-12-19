-- Long-term, cross-conversation command-family grants for the assistant's command gate (#28424).
-- A row is one binary-plus-domain family key the owner explicitly allowed on a permission card
-- (for example "lark-cli:base"). Unlike assistant_always, these grants are not scoped to a
-- conversation and are never keyed by an exact command: the node generalizes the route to its
-- family before naming the key, and message-send families are never stored here.
CREATE TABLE IF NOT EXISTS assistant_command_families (
    family_key text PRIMARY KEY,
    tool_name  text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);
