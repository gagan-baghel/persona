DROP INDEX IF EXISTS todo_decisions_card;
CREATE INDEX IF NOT EXISTS todo_decisions_card_lookup
  ON todo_decisions (todo_id, source_message, md5(question))
  WHERE source_message <> '';
