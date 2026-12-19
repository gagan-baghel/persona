DO $$ BEGIN IF to_regclass('drill_body') IS NULL THEN RAISE EXCEPTION 'missing final step'; END IF; END $$;
CREATE INDEX drill_tail ON upgrade_drill_bodies (length(body));
