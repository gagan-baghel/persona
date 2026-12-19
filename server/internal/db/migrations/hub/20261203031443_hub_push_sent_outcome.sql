-- Record asynchronous APNs/relay delivery outcomes per logical push in hub_push_sent.
-- Newly recorded and legacy rows start as pending with zero device counts until targeted
-- device transports finish and write back their aggregated result.
ALTER TABLE hub_push_sent
    ADD COLUMN IF NOT EXISTS outcome        text    NOT NULL DEFAULT 'pending'
        CHECK (outcome IN ('pending', 'accepted', 'refused', 'unknown')),
    ADD COLUMN IF NOT EXISTS accepted_count integer NOT NULL DEFAULT 0 CHECK (accepted_count >= 0),
    ADD COLUMN IF NOT EXISTS refused_count  integer NOT NULL DEFAULT 0 CHECK (refused_count >= 0),
    ADD COLUMN IF NOT EXISTS unknown_count  integer NOT NULL DEFAULT 0 CHECK (unknown_count >= 0),
    ADD COLUMN IF NOT EXISTS last_error     text    NOT NULL DEFAULT '';
