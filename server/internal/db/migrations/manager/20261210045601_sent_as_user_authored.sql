-- Expand-only provenance columns on sent_as_user (#28305): who wrote a row's text and which tone card, if any, the
-- composing path used. Both are nullable so N-1 managers keep reading and writing unchanged during rolling upgrades,
-- and rows written before this migration stay NULL (readers derive their authorship from let_through). They carry no
-- CHECK: a new constraint on a table N-1 writes is refused by the gap rules (docs/operations/n1-compatibility.md), so
-- the writer holds the values (db.RecordSentAsUser refuses one outside the Go types below).
--
-- Go contract types:
--   authored:  proto.SentAuthored (server/internal/proto/sent_authored.go: model, model_edited or owner)
--   tone_card: proto.ToneCardID (server/internal/proto/sent_authored.go, at most 64 characters, as a core tone card id)
ALTER TABLE sent_as_user
    ADD COLUMN IF NOT EXISTS authored TEXT,
    ADD COLUMN IF NOT EXISTS tone_card TEXT;
