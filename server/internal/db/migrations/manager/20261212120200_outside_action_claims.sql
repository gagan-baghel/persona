CREATE TABLE assistant_action_claims (
    decision_id text PRIMARY KEY,
    caller text NOT NULL,
    key_digest text NOT NULL,
    consumed boolean NOT NULL DEFAULT false,
    UNIQUE (caller, key_digest)
);
