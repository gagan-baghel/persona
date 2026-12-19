CREATE TABLE notify_occurrences (
    manager text NOT NULL,
    installation text NOT NULL,
    occurrence_key text NOT NULL,
    accepted_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (manager, installation, occurrence_key)
);
