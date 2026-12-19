CREATE INDEX assistant_feed_timeline ON assistant_feed (conversation, at, id COLLATE "C")
    WHERE kind NOT IN ('receipt', 'report', 'review');

CREATE INDEX assistant_feed_task_evidence ON assistant_feed (conversation, ref, kind, at, id COLLATE "C")
    WHERE kind IN ('plan', 'task', 'receipt', 'report', 'review', 'start_remedy');

CREATE INDEX assistant_feed_pending_cards ON assistant_feed (conversation, id)
    WHERE kind = 'start_remedy' OR (kind = 'message' AND sent_at IS NULL AND body->>'dismissed_at' IS NULL);
