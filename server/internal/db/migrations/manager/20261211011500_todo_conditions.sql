-- The binding and its crossing evidence commit together; no owner decision or todo lifecycle column is changed.
CREATE TABLE todo_conditions (
 todo_id text PRIMARY KEY REFERENCES todos(id) ON DELETE CASCADE,
 condition jsonb NOT NULL CHECK (jsonb_typeof(condition) = 'object' AND condition->>'kind' IS NOT DISTINCT FROM 'machine_disk'),
 generation bigint NOT NULL DEFAULT 1 CHECK (generation > 0),
 revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
 state text NOT NULL DEFAULT 'inconclusive' CHECK (state IN ('active', 'cleared', 'inconclusive')),
 armed boolean NOT NULL DEFAULT false,
 crossing bigint NOT NULL DEFAULT 0 CHECK (crossing >= 0),
 sample_at timestamptz NOT NULL DEFAULT 'epoch',
 checked_at timestamptz NOT NULL,
 proposal_id text NOT NULL DEFAULT ''
);
