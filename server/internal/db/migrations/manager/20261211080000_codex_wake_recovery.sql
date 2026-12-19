-- Bounded Codex wake recovery belongs to the session, not the manager process.
CREATE TABLE codex_wake_recovery (
    machine_id TEXT NOT NULL CHECK (machine_id <> ''),
    session_id TEXT NOT NULL CHECK (session_id <> ''),
    generation TEXT NOT NULL CHECK (generation <> ''),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 3),
    done BOOLEAN NOT NULL DEFAULT false,
    last_error TEXT NOT NULL DEFAULT '',
    alerted BOOLEAN NOT NULL DEFAULT false,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (machine_id, session_id)
);

CREATE INDEX codex_wake_recovery_due ON codex_wake_recovery(next_attempt_at)
    WHERE NOT done AND attempts > 0;
