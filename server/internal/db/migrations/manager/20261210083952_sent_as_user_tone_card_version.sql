-- Expand-only: the version of the tone card a sent-as-user row's text was composed with (#28305). Tone cards change, so
-- the id in tone_card alone does not say which wording was used. Nullable so N-1 managers keep reading and writing
-- unchanged during rolling upgrades. No CHECK, as for tone_card (docs/operations/n1-compatibility.md): the writer keeps
-- a version only beside its card and within its bounds (db.RecordSentAsUser, proto.ToneCardRef.Kept).
--
-- Go contract type: proto.ToneCardVersion (server/internal/proto/sent_authored.go, 1 to 9007199254740991, as the core
-- numbers a tone card's versions).
ALTER TABLE sent_as_user
    ADD COLUMN IF NOT EXISTS tone_card_version BIGINT;
