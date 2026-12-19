-- The parked-command watch columns always hold JSON objects marshaled from the
-- typed parkWatch / parkWatchObservation structs (server/internal/assistant/
-- park_watch.go); pin the shape so the migration enum/JSON guard (#15397) and
-- the typed-storage rule hold for rows written by any current or future path.
ALTER TABLE park_watches
    ADD CONSTRAINT park_watches_condition_object CHECK (jsonb_typeof(condition) = 'object'),
    ADD CONSTRAINT park_watches_observation_object CHECK (jsonb_typeof(observation) = 'object');
