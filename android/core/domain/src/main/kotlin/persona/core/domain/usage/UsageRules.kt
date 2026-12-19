package persona.core.domain.usage

import persona.core.contracts.api.UsageAccount
import persona.core.contracts.api.UsageWindow
import persona.core.contracts.parseTime
import java.time.Instant
import kotlin.math.roundToInt

// Subscription windows (#2432, docs/server/usage-windows.md, iOS `UsageWindows`): the rules the machines overview's bars
// and ultracode's quota line (#582) read the hub's numbers by.

/** Samples older than this are dropped: a source that went quiet for days says nothing about now. */
const val SAMPLE_MAX_AGE_SECONDS = 3L * 24 * 3600
/** From this used percentage a bar turns to the caution colour (and ultracode warns). */
const val WARN_PERCENT = 80.0
/** Wire limit for optional readable subscription account labels (docs/server/usage-windows.md). */
const val USAGE_ACCOUNT_LABEL_MAX_BYTES = 128

private val LABEL_CONTROL_OR_SPACE = Regex("[\\u0000-\\u0020\\u007f-\\u009f\\u2028\\u2029]+")
private val PLAN_SEPARATOR = Regex("[_\\-]+")
private val WHITESPACE = Regex("\\s+")
private val MULTIPLIER_TOKEN = Regex("^\\d+x$", RegexOption.IGNORE_CASE)
private val PLAN_ACRONYMS = setOf("api", "ai", "vip", "gpt", "llm", "mcp", "sso", "cli", "ide")

/**
 * Normalizes optional readable account metadata (`account_label`) for display only.
 * Trims and collapses whitespace/control characters, converts blanks to null, and rejects
 * lone UTF-16 surrogates or values exceeding [USAGE_ACCOUNT_LABEL_MAX_BYTES] UTF-8 bytes.
 */
fun normalizeUsageAccountLabel(raw: String?): String? {
    if (raw == null) return null
    if (hasUnpairedSurrogate(raw)) return null
    val normalized = LABEL_CONTROL_OR_SPACE.replace(raw, " ").trim()
    if (normalized.isEmpty()) return null
    return normalized.takeIf { it.toByteArray(Charsets.UTF_8).size <= USAGE_ACCOUNT_LABEL_MAX_BYTES }
}

private fun hasUnpairedSurrogate(text: String): Boolean {
    var i = 0
    while (i < text.length) {
        val ch = text[i]
        when {
            Character.isHighSurrogate(ch) -> {
                if (i + 1 >= text.length || !Character.isLowSurrogate(text[i + 1])) return true
                i += 2
            }
            Character.isLowSurrogate(ch) -> return true
            else -> i++
        }
    }
    return false
}

/** Normalizes a subscription plan tier for display (e.g. "max" -> "Max", "google ai ultra" -> "Google AI Ultra"). */
fun formatUsagePlanLabel(raw: String?): String {
    val cleaned = raw?.trim().orEmpty().replace(PLAN_SEPARATOR, " ").replace(WHITESPACE, " ").trim()
    if (cleaned.isEmpty()) return ""
    return cleaned.split(" ").joinToString(" ") { word ->
        val lower = word.lowercase()
        when {
            lower in PLAN_ACRONYMS -> lower.uppercase()
            MULTIPLIER_TOKEN.matches(word) -> lower
            word != lower && word != word.uppercase() -> word
            else -> lower.replaceFirstChar { it.uppercase() }
        }
    }
}

/** Canonical lowercase provider key (`agy` maps to `antigravity`, blank maps to [USAGE_OTHER_PROVIDER]). */
fun canonicalUsageProvider(provider: String): String = when (val id = provider.trim().lowercase()) {
    "" -> USAGE_OTHER_PROVIDER
    "agy" -> "antigravity"
    else -> id
}

private fun defaultProviderDisplayName(provider: String): String = when (val id = canonicalUsageProvider(provider)) {
    "claude" -> "Claude"
    "codex" -> "Codex"
    "antigravity" -> "Antigravity"
    "deepseek" -> "DeepSeek"
    "kimi" -> "Kimi"
    "xai" -> "xAI"
    USAGE_OTHER_PROVIDER -> ""
    else -> id.replaceFirstChar { it.uppercase() }
}

/**
 * Resolved display hierarchy for one subscription usage account (docs/server/usage-windows.md, #28999, #30829):
 * [title] holds the product and plan tier, [accountLabel] holds the optional non-redundant secondary account label,
 * and [planNote] holds any separate legacy plan note not already represented in [title].
 */
data class UsageAccountDisplay(
    val title: String,
    val accountLabel: String?,
    val planNote: String,
)

/**
 * Resolves the primary product+plan title, optional readable secondary account label, and separate plan note.
 * Legacy payloads without `account_label` preserve their existing title and separate plan note so older hub
 * responses keep the previous compact layout without mistaking an account name for a product tier.
 */
fun usageAccountDisplay(account: UsageAccount): UsageAccountDisplay {
    val rawName = account.name.trim()
    val rawPlan = account.plan?.trim().orEmpty()
    val formattedPlan = formatUsagePlanLabel(rawPlan)
    val label = normalizeUsageAccountLabel(account.accountLabel)
    val canonicalProvider = canonicalUsageProvider(account.provider)
    val providerName = defaultProviderDisplayName(account.provider)

    if (label == null) {
        val title = rawName.ifEmpty { providerName }
        val note = if (rawPlan.isNotEmpty() && !title.contains(rawPlan, ignoreCase = true) &&
            (formattedPlan.isEmpty() || !title.contains(formattedPlan, ignoreCase = true))
        ) rawPlan else ""
        return UsageAccountDisplay(title = title, accountLabel = null, planNote = note)
    }

    val title = when {
        rawName.isEmpty() || rawName.equals(label, ignoreCase = true) -> when {
            formattedPlan.isNotEmpty() -> when {
                providerName.isEmpty() ||
                    canonicalProvider == "antigravity" ||
                    formattedPlan.contains(providerName, ignoreCase = true) -> formattedPlan
                else -> "$providerName $formattedPlan"
            }
            rawName.isNotEmpty() -> rawName
            else -> providerName
        }
        canonicalProvider == "antigravity" && rawName.equals("Antigravity", ignoreCase = true) && formattedPlan.isNotEmpty() ->
            formattedPlan
        rawPlan.isNotEmpty() &&
            !rawName.contains(rawPlan, ignoreCase = true) &&
            (formattedPlan.isEmpty() || !rawName.contains(formattedPlan, ignoreCase = true)) ->
            "$rawName ${formattedPlan.ifEmpty { rawPlan }}".trim()
        else -> rawName
    }

    val secondaryLabel = label.takeUnless { it.equals(title, ignoreCase = true) }
    val planCovered = rawPlan.isEmpty() ||
        title.contains(rawPlan, ignoreCase = true) ||
        (formattedPlan.isNotEmpty() && title.contains(formattedPlan, ignoreCase = true))
    val note = if (planCovered) "" else formattedPlan.ifEmpty { rawPlan }
    return UsageAccountDisplay(title = title, accountLabel = secondaryLabel, planNote = note)
}

/** The window's length in minutes from its label ("5h", "7d", "45m"); the given minutes when the label is not one. */
fun windowMinutes(w: UsageWindow): Int {
    val m = Regex("^(\\d+(?:\\.\\d+)?)\\s*([mhdw])$", RegexOption.IGNORE_CASE).find(w.label.trim())
    if (m != null) {
        val unit = when (m.groupValues[2].lowercase()) { "m" -> 1; "h" -> 60; "d" -> 1440; else -> 10080 }
        return (m.groupValues[1].toDouble() * unit).roundToInt()
    }
    return w.windowMinutes.coerceAtLeast(0)
}

/**
 * The accounts worth showing: samples within three days, windows that have not reset, accounts that still have one; each stale once
 * its `stale_at` has passed, however long ago the hub said it (#1905: the last answer is kept while refreshes fail, and its own stale
 * mark was the hub's at that moment).
 */
fun liveAccounts(accounts: List<UsageAccount>, now: Instant): List<UsageAccount> = accounts.mapNotNull { a ->
    val sampled = parseTime(a.sampledAt)
    if (sampled != null && now.epochSecond - sampled.epochSecond > SAMPLE_MAX_AGE_SECONDS) return@mapNotNull null
    val windows = a.windows.filter { w -> parseTime(w.resetsAt)?.isAfter(now) ?: true }
    val stale = a.stale || parseTime(a.staleAt)?.let { !now.isBefore(it) } == true
    if (windows.isEmpty()) null else a.copy(windows = windows, stale = stale, accountLabel = normalizeUsageAccountLabel(a.accountLabel))
}

fun isWarn(percent: Double) = percent >= WARN_PERCENT

/**
 * The Claude subscription's use under the ultracode switch (#582, iOS `Ultracode.Quota`): its plan's 5-hour and weekly
 * windows, in that order. [warn]: one is past the caution line. [stale]: the numbers are out of date (use only grows).
 */
data class UltracodeQuota(val name: String, val windows: List<Window>, val warn: Boolean, val stale: Boolean, val sampledAt: Instant?) {
    enum class Kind { FiveHours, Week }
    /** [percent]: used, 0-100. */
    data class Window(val kind: Kind, val percent: Double)

    companion object {
        /**
         * The account the line is about (iOS `Ultracode.quota`): a fresh sample before a stale one, then one read on the
         * computers before one only a gateway reports, then the fullest. Null without a Claude account: nothing is drawn.
         */
        fun of(accounts: List<UsageAccount>, now: Instant = Instant.now()): UltracodeQuota? {
            val kinds = listOf(300 to Kind.FiveHours, 10080 to Kind.Week)
            return liveAccounts(accounts, now).filter { it.provider == "claude" }
                .map { a -> a to kinds.mapNotNull { (mins, kind) ->
                    a.windows.firstOrNull { it.model == null && windowMinutes(it) == mins }?.let { Window(kind, it.usedPercent.coerceIn(0.0, 100.0)) }
                } }
                .filter { it.second.isNotEmpty() }
                // sortedWith is stable: equal ones keep the hub's order
                .sortedWith(compareBy<Pair<UsageAccount, List<Window>>> { (a, _) -> (if (a.stale) 2 else 0) + (if (a.local) 0 else 1) }
                    .thenByDescending { (_, w) -> w.maxOf { it.percent } })
                .firstOrNull()
                ?.let { (a, w) -> UltracodeQuota(a.name, w, w.any { isWarn(it.percent) }, a.stale, parseTime(a.sampledAt)) }
        }
    }
}
