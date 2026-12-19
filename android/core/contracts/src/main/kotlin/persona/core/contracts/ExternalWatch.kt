package persona.core.contracts

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.intOrNull

/**
 * A watch's lifecycle state as the hub reports it (`active`, `paused`, `completed`).
 * An unknown value from a newer hub decodes to [Other] instead of collapsing to a real state.
 */
sealed class ExternalWatchStatus(val raw: String) {
    data object Active : ExternalWatchStatus("active")
    data object Paused : ExternalWatchStatus("paused")
    data object Completed : ExternalWatchStatus("completed")
    data class Other(val value: String) : ExternalWatchStatus(value)

    companion object {
        fun fromRaw(raw: String?): ExternalWatchStatus = when (val trimmed = raw?.trim().orEmpty()) {
            "active" -> Active
            "paused" -> Paused
            "completed" -> Completed
            else -> Other(trimmed)
        }
    }
}

/**
 * What the assistant does when a watch matches (`notify` or `wake`).
 * Unknown future actions stay preserved in [Other].
 */
sealed class ExternalWatchAction(val raw: String) {
    data object Notify : ExternalWatchAction("notify")
    data object Wake : ExternalWatchAction("wake")
    data class Other(val value: String) : ExternalWatchAction(value)

    companion object {
        fun fromRaw(raw: String?): ExternalWatchAction = when (val trimmed = raw?.trim().orEmpty()) {
            "notify" -> Notify
            "wake" -> Wake
            else -> Other(trimmed)
        }
    }
}

/**
 * Plain-language representation of one watch rule returned by `GET /api/v1/assistant/watches` (#21594).
 * Never exposes `external_ref`, bindings, `pre_filter`, or opaque provider identifiers. Every field except
 * [id] tolerates missing or unexpected JSON types so older and newer hubs keep talking cleanly.
 */
data class ExternalWatch(
    val id: String,
    val title: String = "",
    val source: String = "",
    val sourceLabel: String = "",
    val sourceDetail: String? = null,
    val senders: List<String> = emptyList(),
    val keywords: List<String> = emptyList(),
    val mentions: List<String> = emptyList(),
    val matchSummary: String = "",
    val onMatch: ExternalWatchAction = ExternalWatchAction.Notify,
    val onMatchLabel: String = "",
    val instruction: String? = null,
    val oneShot: Boolean = false,
    val lifecycleLabel: String = "",
    val status: ExternalWatchStatus = ExternalWatchStatus.Active,
    val statusLabel: String = "",
    val triggerCount: Int = 0,
    val lastTriggeredAt: String? = null,
    val createdAt: String? = null,
    val updatedAt: String? = null,
    val space: String? = null,
    val spaceLabel: String? = null,
) {
    val isActive: Boolean get() = status == ExternalWatchStatus.Active
}

/**
 * Hub-computed watch counts for the requested manager/space scope across all statuses.
 */
data class ExternalWatchCounts(
    val active: Int = 0,
    val paused: Int = 0,
    val completed: Int = 0,
    val total: Int = 0,
) {
    companion object {
        /** Computes counts for a local list while optimistic mutations are in flight or when the hub omits `counts`. */
        fun of(watches: List<ExternalWatch>): ExternalWatchCounts = ExternalWatchCounts(
            active = watches.count { it.status == ExternalWatchStatus.Active },
            paused = watches.count { it.status == ExternalWatchStatus.Paused },
            completed = watches.count { it.status == ExternalWatchStatus.Completed },
            total = watches.size,
        )
    }
}

/** Response of `GET /api/v1/assistant/watches`; [counts] is null when the hub omitted the object. */
data class ExternalWatchList(
    val watches: List<ExternalWatch> = emptyList(),
    val counts: ExternalWatchCounts? = null,
)

/**
 * Decodes `{"watches":[...],"counts":{...}}` tolerantly. Items that are not JSON objects or have a
 * blank `id` are dropped because they cannot be paused, resumed, or deleted.
 */
fun decodeExternalWatchList(element: JsonElement): ExternalWatchList {
    val body = element as? JsonObject ?: return ExternalWatchList()
    val watches = (body["watches"] as? JsonArray).orEmpty().mapNotNull(::decodeExternalWatch)
    val counts = (body["counts"] as? JsonObject)?.let(::decodeExternalWatchCounts)
    return ExternalWatchList(watches = watches, counts = counts)
}

/** Decodes `{"watch":{...}}` from `POST .../pause` or `POST .../resume`. Returns null if absent or missing `id`. */
fun decodeExternalWatchEnvelope(element: JsonElement): ExternalWatch? {
    val body = element as? JsonObject ?: return null
    val watch = body["watch"] ?: return null
    return decodeExternalWatch(watch)
}

/** Decodes one [ExternalWatch] object tolerantly. Returns null if not an object or if `id` is missing/blank. */
fun decodeExternalWatch(element: JsonElement): ExternalWatch? {
    val body = element as? JsonObject ?: return null
    val id = body.watchText("id").takeIf(String::isNotBlank) ?: return null
    return ExternalWatch(
        id = id,
        title = body.watchText("title"),
        source = body.watchText("source"),
        sourceLabel = body.watchText("source_label"),
        sourceDetail = body.watchOptionalText("source_detail"),
        senders = body.watchTexts("senders"),
        keywords = body.watchTexts("keywords"),
        mentions = body.watchTexts("mentions"),
        matchSummary = body.watchText("match_summary"),
        onMatch = ExternalWatchAction.fromRaw(body.watchText("on_match")),
        onMatchLabel = body.watchText("on_match_label"),
        instruction = body.watchOptionalText("instruction"),
        oneShot = (body["one_shot"] as? JsonPrimitive)?.booleanOrNull == true,
        lifecycleLabel = body.watchText("lifecycle_label"),
        status = ExternalWatchStatus.fromRaw(body.watchText("status")),
        statusLabel = body.watchText("status_label"),
        triggerCount = body.watchInt("trigger_count").coerceAtLeast(0),
        lastTriggeredAt = body.watchOptionalText("last_triggered_at")?.takeIf { parseTime(it) != null },
        createdAt = body.watchOptionalText("created_at")?.takeIf { parseTime(it) != null },
        updatedAt = body.watchOptionalText("updated_at")?.takeIf { parseTime(it) != null },
        space = body.watchOptionalText("space"),
        spaceLabel = body.watchOptionalText("space_label"),
    )
}

private fun decodeExternalWatchCounts(body: JsonObject): ExternalWatchCounts = ExternalWatchCounts(
    active = body.watchInt("active").coerceAtLeast(0),
    paused = body.watchInt("paused").coerceAtLeast(0),
    completed = body.watchInt("completed").coerceAtLeast(0),
    total = body.watchInt("total").coerceAtLeast(0),
)

private fun JsonObject.watchText(name: String): String =
    (this[name] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull?.trim().orEmpty()

private fun JsonObject.watchOptionalText(name: String): String? =
    watchText(name).takeIf(String::isNotEmpty)

private fun JsonObject.watchTexts(name: String): List<String> =
    (this[name] as? JsonArray)?.mapNotNull { item ->
        (item as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull?.trim()?.takeIf(String::isNotEmpty)
    } ?: emptyList()

private fun JsonObject.watchInt(name: String): Int =
    (this[name] as? JsonPrimitive)?.let { it.intOrNull ?: it.doubleOrNull?.toInt() } ?: 0
