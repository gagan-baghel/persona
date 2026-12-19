package persona.android.quota

import android.content.Context
import androidx.core.content.edit
import java.security.MessageDigest
import java.time.Instant
import kotlin.math.roundToInt
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import persona.core.contracts.api.LauncherQuotaAnswer
import persona.core.contracts.api.QuotaWindow
import persona.core.contracts.api.UsageAccount
import persona.core.contracts.api.UsageWindow
import persona.core.contracts.parseTime
import persona.core.domain.usage.SAMPLE_MAX_AGE_SECONDS
import persona.core.domain.usage.isWarn
import persona.core.domain.usage.liveAccounts
import persona.core.domain.usage.orderedWindows
import persona.core.domain.usage.windowMinutes

internal fun remaining(used: Double?): Int? =
    used?.takeIf(Double::isFinite)?.let { (100 - it).coerceIn(0.0, 100.0).roundToInt() }

internal fun QuotaWindow.remainingPercent(): Int? {
    if (exhausted) return 0
    val ratio = usedRatio ?: limit?.takeIf { it.isFinite() && it > 0 }?.let { used?.div(it) }
    return remaining(ratio?.times(100) ?: used?.takeIf { unit == "percent" })
}

internal enum class Level { Normal, Low, Critical, Unknown }

@Serializable
internal data class QuotaRow(
    val provider: String,
    val label: String,
    val left: Int?,
    val reset: Long?,
    val staleAt: Long? = null,
    val expires: Long? = null,
    // Empty for snapshots saved before per-widget selection was available.
    val identity: String = "",
) {
    init { require(left == null || left in 0..100) }

    val level: Level get() = when {
        left == null -> Level.Unknown
        left <= 5 -> Level.Critical
        isWarn(100.0 - left) -> Level.Low
        else -> Level.Normal
    }

    fun live(now: Long) = (reset == null || reset > now) && (expires == null || expires >= now)
}

private fun String.caption() = trim().replace(Regex("\\s+"), " ").take(40)
private fun seconds(iso: String?) = parseTime(iso)?.epochSecond

internal fun subscriptions(accounts: List<UsageAccount>, now: Instant): List<QuotaRow> =
    liveAccounts(accounts, now).flatMap { account ->
        val name = account.provider.caption().replaceFirstChar { it.titlecase() }
        orderedWindows(account).map { w ->
            val period = when (windowMinutes(w)) {
                300 -> "5h"
                10080 -> "7d"
                else -> w.label.caption()
            }
            QuotaRow(name, listOfNotNull(w.model?.caption(), period).joinToString(" ").trim(),
                remaining(w.usedPercent), seconds(w.resetsAt), if (account.stale) 0 else seconds(account.staleAt),
                seconds(account.sampledAt)?.plus(SAMPLE_MAX_AGE_SECONDS),
                windowId(account.provider, account.id, w.model.orEmpty(), windowMinutes(w).takeIf { it > 0 }?.toString() ?: w.label))
        }
    }

// Persist no account names, machine identifiers, keys, raw answers or failure messages.
internal fun fingerprint(value: String): String =
    MessageDigest.getInstance("SHA-256").digest(value.toByteArray()).toHexString()

// Identity never depends on mutable percentages, list order or the next reset.
private fun windowId(vararg parts: String) = fingerprint(parts.joinToString("") { "${it.length}:$it" })

internal fun gateways(answers: List<LauncherQuotaAnswer>): Map<String, List<QuotaRow>> = buildMap {
    for (answer in answers) {
        val quota = answer.quota ?: continue
        val provider = quota.gatewayName?.takeIf { it.isNotBlank() } ?: quota.gateway
        val key = fingerprint(quota.gateway + "\u0000" + quota.keyName.orEmpty())
        fun row(window: QuotaWindow, pool: String? = null, model: String? = null) = QuotaRow(
            provider.caption(), listOfNotNull(model, window.label).joinToString(" ").caption(),
            window.remainingPercent(), seconds(window.resetsAt), expires = seconds(answer.checkedAt)?.plus(SAMPLE_MAX_AGE_SECONDS),
            identity = windowId(if (pool == null) "budget" else "pool", pool.orEmpty(), model.orEmpty(), window.label, window.unit.orEmpty()))
        val rows = quota.budget.map { row(it) } + quota.pools.flatMap { pool ->
            pool.windows.map { row(it, pool.name) } + pool.models.flatMap { model ->
                model.windows.map { row(it, pool.name, model.model) }
            }
        }
        put(key, get(key).orEmpty() + rows)
    }
}

@Serializable
internal data class Reading(val at: Long, val windows: Map<String, List<QuotaRow>>, val failed: Boolean = false)

// Display-only provenance. Keep the snapshot format and the stable selection keys unchanged.
internal data class WindowRead(
    val identity: String,
    val at: Long,
    val succeeded: Boolean,
    val stale: Boolean,
    val known: Boolean,
)

internal data class QuotaDisplay(
    val rows: List<QuotaRow> = emptyList(),
    val updated: Long? = null,
    val paired: Boolean = false,
    val demo: Boolean = false,
    val stale: Boolean = false,
    val failed: Boolean = false,
    val loading: Boolean = false,
    val missing: Boolean = false,
    private val reads: List<WindowRead> = emptyList(),
    private val anyFailure: Boolean = false,
    private val refreshing: Boolean = false,
) {
    // A failed source can still have useful cached rows, but those rows cannot prove a refresh succeeded.
    fun summarized(): QuotaDisplay {
        val healthy = reads.filter { it.succeeded }
        val freshAt = healthy.filter { it.known && !it.stale }.maxOfOrNull { it.at }
        return copy(
            updated = freshAt ?: reads.maxOfOrNull { it.at } ?: updated,
            failed = failed || (anyFailure && freshAt == null),
            stale = if (reads.isEmpty()) stale else healthy.ifEmpty { reads }.any { it.stale },
            loading = refreshing && (demo || freshAt == null),
        )
    }

    // Filter before the host chooses a size, keeping the lowest remaining percentages first.
    fun select(keys: Set<String>): QuotaDisplay {
        if (keys.isEmpty()) return this
        val visible = rows.filter { it.identity in keys }
        return copy(rows = visible, missing = !visible.map { it.identity }.containsAll(keys),
            updated = null, reads = reads.filter { it.identity in keys }).summarized()
    }
}

@Serializable
internal data class QuotaSnapshot(val readings: Map<String, Reading> = emptyMap()) {
    fun retain(scopes: Set<String>) = QuotaSnapshot(readings.filterKeys { it.substringBefore('/') in scopes })

    // A failed source keeps its own timestamp. A single launcher read updates only its gateway.
    fun update(source: String, at: Long, windows: Map<String, List<QuotaRow>>, failed: Boolean = false,
               partial: Boolean = false): QuotaSnapshot {
        val old = readings[source]
        val keep = failed || partial
        val fresh = windows.mapValues { (_, rows) ->
            rows.map { row ->
                row.copy(staleAt = minOf(row.staleAt ?: Long.MAX_VALUE, at + 2 * 3600),
                    expires = minOf(row.expires ?: Long.MAX_VALUE, at + SAMPLE_MAX_AGE_SECONDS))
            }
        }
        val merged = if (keep) old?.windows.orEmpty() + fresh else fresh
        val stamp = if (keep && windows.isEmpty()) old?.at ?: 0 else at
        return QuotaSnapshot(readings + (source to Reading(stamp, merged, failed)))
    }

    fun display(now: Long, paired: Boolean, demo: Boolean, refreshed: Set<String>? = null,
                refreshing: Boolean = false): QuotaDisplay {
        if (!paired && !demo) return QuotaDisplay()
        val reads = mutableListOf<WindowRead>()
        val rows = readings.flatMap { (source, reading) ->
            reading.windows.flatMap { (group, windows) ->
                windows.filter { it.live(now) }.map { row ->
                    val id = if (row.identity.isEmpty()) "" else windowId(source, group, row.identity)
                    val stale = (row.staleAt ?: Long.MAX_VALUE) <= now
                    val succeeded = !reading.failed && (refreshed == null || source in refreshed)
                    reads += WindowRead(id, reading.at, succeeded, stale, row.left != null)
                    row.copy(identity = id)
                }
            }
        }.sortedWith(compareBy<QuotaRow> { it.left ?: 101 }.thenBy { it.reset ?: Long.MAX_VALUE }.thenBy { it.provider })
        // Number identical captions in identity order so users can tell accounts apart even after a resort.
        val duplicates = rows.groupBy { it.provider to it.label }.values.filter { it.size > 1 }
        val numbers = duplicates.flatMap { group ->
            group.map { it.identity }.distinct().sorted().mapIndexed { index, key -> key to index + 1 }
        }.toMap()
        val labeled = rows.map { row ->
            val number = numbers[row.identity]
            if (number == null || row.identity.isEmpty()) row else row.copy(provider = "${row.provider} $number")
        }
        val updated = readings.values.maxOfOrNull { it.at }?.takeIf { it > 0 }
        return QuotaDisplay(labeled, updated, paired, demo,
            stale = rows.isEmpty() && readings.values.any { it.windows.values.any(List<QuotaRow>::isNotEmpty) },
            reads = reads, anyFailure = readings.values.any { it.failed }, refreshing = refreshing).summarized()
    }
}

internal fun quotaPages(total: Int, capacity: Int): Int = if (total == 0) 1 else (total - 1) / capacity + 1

internal class QuotaStore(context: Context) {
    private val preferences = context.getSharedPreferences("quota-widget", Context.MODE_PRIVATE)

    // WorkManager toggles its reschedule receiver, which some launchers turn into another provider update.
    // Record attempts, including failures, before enqueueing. Manual taps always bypass the automatic interval.
    @Synchronized
    fun claimRefresh(now: Long, manual: Boolean): Boolean {
        val previous = preferences.getLong("attempt", 0L)
        if (!manual && previous > 0 && now - previous in 0 until 900L) return false
        preferences.edit { putLong("attempt", now) }
        return true
    }

    fun selection(id: Int): Set<String> =
        preferences.getStringSet("selection.$id", null).orEmpty().toSet()

    // Store one cursor per instance. Rendering the other size variants must never advance or clamp it.
    fun page(id: Int, total: Int, advanceBy: Int? = null): Int {
        val saved = preferences.getInt("page.$id", 0)
        val previous = if (preferences.getInt("total.$id", 0) == total) saved.coerceIn(0, (total - 1).coerceAtLeast(0)) else 0
        val next = if (advanceBy == null) previous else {
            val pages = quotaPages(total, advanceBy)
            (previous.coerceAtMost(pages - 1) + 1) % pages
        }
        if (next != saved) preferences.edit {
            if (next == 0) {
                remove("page.$id")
                remove("total.$id")
            } else {
                putInt("page.$id", next)
                putInt("total.$id", total)
            }
        }
        return next
    }

    fun saveSelection(id: Int, keys: Set<String>) {
        require(id > 0 && keys.none { it.isBlank() })
        preferences.edit {
            remove("page.$id")
            remove("total.$id")
            if (keys.isEmpty()) remove("selection.$id") else putStringSet("selection.$id", keys.toSet())
        }
    }

    fun read(): QuotaSnapshot = runCatching {
        Json.decodeFromString(QuotaSnapshot.serializer(), preferences.getString("snapshot", null) ?: return QuotaSnapshot())
    }.getOrElse { QuotaSnapshot() }

    fun write(snapshot: QuotaSnapshot) {
        preferences.edit { putString("snapshot", Json.encodeToString(QuotaSnapshot.serializer(), snapshot)) }
    }
}

internal fun demoSnapshot(now: Instant): QuotaSnapshot {
    fun window(label: String, used: Double, minutes: Long) =
        UsageWindow(label, usedPercent = used, resetsAt = now.plusSeconds(minutes * 60).toString())
    val accounts = listOf(
        UsageAccount("1", "claude", windows = listOf(window("5h", 82.0, 84), window("7d", 39.0, 3060))),
        UsageAccount("2", "codex", windows = listOf(window("5h", 54.0, 168), window("7d", 24.0, 6100))),
    )
    return QuotaSnapshot().update("demo/usage", now.epochSecond, mapOf("plan" to subscriptions(accounts, now)))
}
