-- Lane names are separate from the mirror registry. Their leases use the existing
-- resource_leases table under a prefix that is invalid for runner ids.
CREATE TABLE resource_lanes (
    id text PRIMARY KEY,
    capacity integer NOT NULL CHECK (capacity BETWEEN 1 AND 64)
);

-- The history doubles as a transactional outbox. A notice is due only while
-- notify_after is set and its deadline has not passed. It never opens an A2A task.
CREATE TABLE resource_lane_events (
    seq bigserial PRIMARY KEY,
    lane text NOT NULL,
    lease_id text NOT NULL,
    -- sharedresources/lane_events.go, laneTake through laneTimeout.
    kind text NOT NULL CONSTRAINT resource_lane_event_kind CHECK (kind IN (
        'take', 'queue', 'wake', 'grant', 'release', 'renew', 'cancel', 'front',
        'preempt', 'reclaim', 'timeout'
    )),
    at timestamptz NOT NULL,
    machine text NOT NULL,
    session text NOT NULL,
    task text NOT NULL,
    wait_ms bigint NOT NULL CHECK (wait_ms >= 0),
    reason text NOT NULL,
    overdue_ms bigint NOT NULL CHECK (overdue_ms >= 0),
    behind text[] NOT NULL DEFAULT '{}',
    notify_after timestamptz,
    notify_until timestamptz,
    attempted_at timestamptz,
    notified_at timestamptz
);
CREATE INDEX resource_lane_history ON resource_lane_events(lane, seq DESC);
CREATE INDEX resource_lane_notices ON resource_lane_events(notify_after, seq) WHERE notify_after IS NOT NULL;
