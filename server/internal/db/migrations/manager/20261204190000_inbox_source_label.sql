ALTER TABLE inbox_items ADD CONSTRAINT inbox_items_source_label_length
    CHECK (char_length(data->>'source_label') <= 24);

CREATE INDEX inbox_items_source_label ON inbox_items ((data->>'source_label'), source)
    WHERE (data->>'source_label') <> '';
