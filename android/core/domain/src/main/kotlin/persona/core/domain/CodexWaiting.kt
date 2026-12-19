package persona.core.domain

import persona.core.contracts.Session

/**
 * A Codex opened with no first message (docs/integrations/codex.md "Starting without a first message"). The wire flag
 * alone is not enough: a prepared assistant conversation (a new segment after a compaction or a model switch) also waits
 * for its first message, and it keeps the assistant's own placeholder and empty state, never Codex's words.
 */
val Session.waitsAsCodex: Boolean
    get() = awaitingFirstMessage && agent == "codex" && !assistant
