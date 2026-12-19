CREATE TABLE appointment_call_receipts (
    binding text NOT NULL REFERENCES todo_appointments(binding) ON DELETE CASCADE,
    due_at timestamptz NOT NULL,
    approval_id text NOT NULL,
    outcome text NOT NULL CHECK (outcome IN ('accepted', 'quiet', 'busy')),
    receipt text UNIQUE,
    call_id text UNIQUE REFERENCES urgent_calls(id),
    PRIMARY KEY (binding, due_at, approval_id),
    CHECK ((outcome = 'accepted') = (call_id IS NOT NULL)),
    CHECK ((call_id IS NULL) = (receipt IS NULL))
);
