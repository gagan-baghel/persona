ALTER TABLE assistant_page_grants
    -- opaque: the routine's granted page slots ({"reading": bool, "items": {key: type}}), written and read only by the
    -- page views (EffectivePageSlots), which deny the routine when it does not parse; NULL, a grant from before slots,
    -- allows the watch reading alone.
    ADD COLUMN slots jsonb;
