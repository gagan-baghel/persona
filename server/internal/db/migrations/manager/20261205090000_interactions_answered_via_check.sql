-- interactions.answered_via holds JSON of db.CardAnswerer (#22663): DB.RecordInteractionAnswerer marshals that struct, so
-- the value is an object, or SQL NULL when nobody answered. The shape check keeps it so.
-- NOT VALID enforces inserts and updates without scanning existing rows.
ALTER TABLE interactions
    DROP CONSTRAINT IF EXISTS interactions_answered_via_shape,
    ADD CONSTRAINT interactions_answered_via_shape
        CHECK (jsonb_typeof(answered_via) = 'object') NOT VALID;
