-- Expand-only observability columns for the outbound voice gate on sent_as_user.
-- All columns are nullable so N-1 hubs continue reading and writing unchanged during rolling upgrades,
-- and existing rows remain NULL.
--
-- Go enum & contract constants:
--   origin_kind: connectorwire.SentOriginKind (server/internal/connectorwire/sent_as_user.go)
--   lang:        proto.VoiceLintLang (server/internal/proto/voice_lint_gen.go, schema/wire/voice-lint.schema.json)
--   voice_tier:  connectorwire.VoiceTier (server/internal/connectorwire/sent_as_user.go)
--   lint_hits:   proto.VoiceLintReport (server/internal/proto/voice_lint_gen.go, schema/wire/voice-lint.schema.json)
--   edit_reason: proto.VoiceLintEditReason (server/internal/proto/voice_lint_gen.go, schema/wire/voice-lint.schema.json)
ALTER TABLE sent_as_user
    ADD COLUMN IF NOT EXISTS origin_kind TEXT CHECK (origin_kind IS NULL OR origin_kind IN ('main', 'leader', 'inbox_agent', 'desktop', 'api')),
    ADD COLUMN IF NOT EXISTS node_id TEXT,
    ADD COLUMN IF NOT EXISTS lang TEXT CHECK (lang IS NULL OR lang IN ('zh', 'en')),
    ADD COLUMN IF NOT EXISTS voice_tier TEXT CHECK (voice_tier IS NULL OR voice_tier IN ('A', 'B', 'C', 'D', 'E', 'F')),
    ADD COLUMN IF NOT EXISTS pipeline_version TEXT,
    ADD COLUMN IF NOT EXISTS lint_hits JSONB CHECK (lint_hits IS NULL OR jsonb_typeof(lint_hits) = 'object'),
    ADD COLUMN IF NOT EXISTS edit_reason TEXT CHECK (edit_reason IS NULL OR edit_reason IN ('too_long', 'tone', 'fact_error', 'overstepped', 'other'));
