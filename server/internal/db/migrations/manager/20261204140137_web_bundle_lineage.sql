-- Keep the sealed page's activation lineage with the installed package record.
ALTER TABLE plugins ADD COLUMN web_bundle_lineage jsonb NOT NULL DEFAULT '{}'::jsonb
    CHECK (jsonb_typeof(web_bundle_lineage) = 'object');
