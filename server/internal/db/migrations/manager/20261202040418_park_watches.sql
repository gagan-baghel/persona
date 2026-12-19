-- Command watches belong to the assistant manager and survive hub restarts.
CREATE TABLE park_watches (
 todo_id TEXT NOT NULL REFERENCES todos(id) ON DELETE CASCADE,
 park_at TIMESTAMPTZ NOT NULL,
 machine TEXT NOT NULL,
 command TEXT NOT NULL CHECK (length(command) BETWEEN 1 AND 4096),
 condition JSONB NOT NULL,
 observation JSONB NOT NULL DEFAULT '{}',
 until_at TIMESTAMPTZ NOT NULL,
 next_at TIMESTAMPTZ NOT NULL,
 lease_until TIMESTAMPTZ NOT NULL DEFAULT 'epoch',
 stopped BOOLEAN NOT NULL DEFAULT false,
 wake_key TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(todo_id,park_at),
 CHECK(until_at > park_at AND until_at <= park_at + interval '30 days')
);
CREATE INDEX park_watches_due ON park_watches(next_at) WHERE NOT stopped;
CREATE TABLE park_watch_approvals (
 machine TEXT NOT NULL,
 command TEXT NOT NULL,
 interaction_id TEXT NOT NULL,
 approved_at TIMESTAMPTZ NOT NULL,
 PRIMARY KEY(machine,command)
);
