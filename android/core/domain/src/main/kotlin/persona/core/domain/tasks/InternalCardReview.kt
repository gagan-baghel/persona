package persona.core.domain.tasks

import persona.core.contracts.Item
import persona.core.contracts.MessageSource
import persona.core.contracts.ProtocolCompatibility

/**
 * A background internal card review the hub routed into a conversation for a decision (the web's
 * `parseInternalCardReview`, web/src/lib/internal-card-review.ts): its round folds into one line, "Reviewing background
 * card (…)…" while it runs and "Reviewed background card (…)" once done, whatever the background rounds switch says.
 * [source] is the routed card's source, such as `agent_question` or `confirm_outbound`.
 */
data class InternalCardReview(val source: String) {
    /** The source the folded round stands under ([BackgroundRound.cardReview]). */
    val messageSource: MessageSource get() = MessageSource(KIND, title = source)

    companion object {
        /** The [MessageSource.kind] of a folded card review round: drawn only, never sent or stored. */
        const val KIND = "card_review"

        /**
         * The canonical routed card prompts of server/internal/prompts/assistant/routed_card.md (zh-Hans, en for the
         * supervisory and the non-owner card, ja), each optionally after a leading @mention: the web's ROUTED_CARD_PATTERNS.
         */
        private val patterns = listOf(
            Regex("""^(?:@\S+\s+)?请审核这张内部卡片[（(]([^）)]+)[）)]"""), // i18n-ignore: canonical server routed_card prompt
            Regex("""^(?:@\S+\s+)?(?:Non-owner card|Card)\s*\(([^)]+)\)\s*routed to you for a decision\.""", RegexOption.IGNORE_CASE),
            Regex("""^(?:@\S+\s+)?この内部カード[（(]([^）)]+)[）)]を審査してください"""), // i18n-ignore: canonical server routed_card prompt
        )

        /** The review a message's text opens with, else null: ordinary prose that only mentions a card never matches. */
        fun parse(text: String?): InternalCardReview? {
            val candidate = text?.trim().orEmpty()
            if (candidate.isEmpty()) return null
            for (pattern in patterns) {
                val source = pattern.find(candidate)?.groupValues?.get(1)?.trim()
                if (!source.isNullOrEmpty()) return InternalCardReview(source)
            }
            return null
        }

        /**
         * The review a user's text message carries: its text (after any leading context blocks), else the line Persona
         * shows for it (`injected.line`), as the web reads `text || injected.line`.
         */
        fun of(item: Item): InternalCardReview? {
            if (item.role != "user" || item.kind != "text") return null
            val raw = item.text.orEmpty()
            if (raw.isBlank()) return parse(item.injected?.line)
            return parse(raw) ?: parse(ProtocolCompatibility.stripLeadingContextBlocks(raw))
        }
    }
}
