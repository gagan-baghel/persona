package persona.spatialcockpit.domain.voice

import java.util.Locale

/**
 * What a spoken or typed instruction means for an open confirmation.
 *
 * The word lists are matched against what the person actually says, so they hold every supported language (English,
 * Simplified Chinese, Japanese); they are recognition data, not display text. Rejection is checked first and a negated
 * approval ("don't allow", "不允许", "許可しない") counts as a rejection, so a refusal can never approve a command.
 */
enum class VoiceIntent {
    APPROVE,
    REJECT,
    OTHER;

    companion object {
        private val REJECT_WORDS = listOf(
            "reject", "deny", "decline", "skip", "stop", "cancel", "don't", "do not", "dont", "never",
            "拒绝", "禁止", "跳过", "取消", "停止", "不要", "不允许", "不同意", "不批准", "不放行", "不继续", "不可以", "不行", "别执行",
            "拒否", "却下", "スキップ", "キャンセル", "しない", "ダメ", "だめ", "やめ"
        )
        private val APPROVE_WORDS = listOf(
            "approve", "allow", "accept", "go ahead", "continue", "proceed", "yes",
            "允许", "同意", "批准", "继续", "放行", "可以",
            "承認", "許可", "続行", "続けて", "ok", "オーケー"
        )

        fun classify(instruction: String): VoiceIntent {
            val normalized = instruction.trim().lowercase(Locale.ROOT)
            if (normalized.isEmpty()) return OTHER
            return when {
                REJECT_WORDS.any { normalized.containsWord(it) } -> REJECT
                APPROVE_WORDS.any { normalized.containsWord(it) } -> APPROVE
                else -> OTHER
            }
        }

        /** Latin words match on word boundaries ("stop" is not in "stopwatch"); CJK words match as substrings. */
        private fun String.containsWord(word: String): Boolean {
            if (word.any { it.code > 0x7F }) return contains(word)
            return Regex("(^|[^\\p{L}\\p{N}'])" + Regex.escape(word) + "($|[^\\p{L}\\p{N}'])").containsMatchIn(this)
        }
    }
}
