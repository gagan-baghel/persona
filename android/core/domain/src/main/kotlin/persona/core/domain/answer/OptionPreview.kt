package persona.core.domain.answer

import persona.core.contracts.Interaction
import persona.core.contracts.Question
import persona.core.contracts.QuestionOption

/**
 * Normalizes and folds `questions[].options[].preview` (Claude Code's `AskUserQuestion` option preview),
 * aligning with Web's `optionPreviewText` (`web/src/lib/option-preview.ts`) and HarmonyOS's
 * `questionOptionText`.
 */
object OptionPreview {
    /** Number of monospace lines shown before a long option preview folds by default. */
    const val FOLD_MAX_LINES: Int = 6

    private val openingFence = Regex("""^\s*(`{3,}|~{3,})([^\n`]*)$""")

    /**
     * Returns the plain monospace preview text with outer blank lines removed and a single enclosing
     * Markdown code fence unwrapped while keeping all internal lines and indentation. Returns `null`
     * when the preview is absent, blank, or an empty fenced block.
     */
    fun normalize(raw: String?): String? {
        if (raw.isNullOrBlank()) return null
        val lines = raw.replace("\r\n", "\n").replace('\r', '\n').split('\n')
        var first = 0
        var last = lines.lastIndex
        while (first <= last && lines[first].isBlank()) first++
        while (last >= first && lines[last].isBlank()) last--
        if (first > last) return null
        val trimmed = lines.subList(first, last + 1)
        val match = openingFence.matchEntire(trimmed.first())
        if (match != null && trimmed.size >= 2) {
            val fence = match.groupValues[1]
            if (trimmed.last().trim() == fence) {
                val inner = trimmed.subList(1, trimmed.lastIndex).joinToString("\n")
                // Only unwrap a fence enclosing the whole preview; multi-block previews keep their fences.
                if (!inner.contains(fence)) return inner.takeIf(String::isNotBlank)
            }
        }
        return trimmed.joinToString("\n")
    }

    /** True when [normalizedPreview] has more lines than [FOLD_MAX_LINES] and should fold by default. */
    fun shouldFold(normalizedPreview: String): Boolean =
        normalizedPreview.lineSequence().take(FOLD_MAX_LINES + 1).count() > FOLD_MAX_LINES

    /** Returns the first [FOLD_MAX_LINES] lines of [normalizedPreview] for the collapsed state. */
    fun collapsedText(normalizedPreview: String): String =
        normalizedPreview.lineSequence().take(FOLD_MAX_LINES).joinToString("\n")
}

/** Normalized preview text to render under this option, or `null` when absent/blank. */
val QuestionOption.normalizedPreview: String?
    get() = OptionPreview.normalize(preview)

/** True when any choice of this question carries a non-blank option preview. */
val Question.hasOptionPreview: Boolean
    get() = options.any { it.normalizedPreview != null }

/**
 * True when a question interaction carries at least one non-blank option preview.
 * Mirrors server `Interaction.HasOptionPreview()` so notifications and quick-answer surfaces
 * leave preview-bearing choices to the full conversation card.
 */
val Interaction.hasOptionPreview: Boolean
    get() = kind == "question" && questions.orEmpty().any { it.hasOptionPreview }
