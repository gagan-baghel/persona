package persona.core.contracts.api

import kotlinx.coroutines.flow.StateFlow
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.put
import persona.core.contracts.JsonCodec

/** Server-enforced `/api/v1/navigation` `overview` cap (`server/internal/assistant/navigation.go`). */
const val OVERVIEW_ENTRIES_MAX = 256

private val OverviewExtensionIdPattern = Regex("""^[a-z0-9][a-z0-9_-]{0,31}$""")
private val OverviewSectionIdPattern = Regex("""^[a-z][a-z0-9_]{0,31}$""")

/** Whether [id] matches the server's extension/UI contribution id grammar (`extension.ValidID`). */
fun isValidOverviewExtensionId(id: String): Boolean = OverviewExtensionIdPattern.matches(id)

private val dashboardCardId = Regex("""^g_[0-9a-f]{16}$""")

/** The hub lists only saved pages the user explicitly put on Overview under this reserved owner. */
fun isDashboardOverviewCard(extension: String, id: String): Boolean =
    extension == "-pages" && dashboardCardId.matches(id)

private fun validCard(extension: String, id: String) =
    isDashboardOverviewCard(extension, id) || (isValidOverviewExtensionId(extension) && isValidOverviewExtensionId(id))

/** Whether [section] matches the server's Overview section id grammar (`overviewSection`). */
fun isValidOverviewSectionId(section: String): Boolean = OverviewSectionIdPattern.matches(section)

/** Width of an extension `overview_card` on Overview: half a row (default) or full row. */
enum class OverviewCardSpan(val wire: String) {
    Half("half"),
    Full("full");

    companion object {
        fun fromWire(raw: String?): OverviewCardSpan = if (raw == Full.wire) Full else Half
    }
}

/**
 * One entry of the `overview` array in `GET`/`PUT /api/v1/navigation` and live `navigation` WebSocket events
 * (`server/internal/assistant/navigation.go`, `web/src/lib/overview-cards.ts`):
 * either an Overview built-in [Section] (`{"section":"…","hidden"?:true}`) or an extension `overview_card`
 * [Card] (`{"extension":"…","id":"…","hidden"?:true,"span"?:"full"}`).
 */
sealed interface OverviewEntry {
    val key: String
    val hidden: Boolean

    data class Section(
        val section: String,
        override val hidden: Boolean = false,
    ) : OverviewEntry {
        override val key: String get() = sectionKey(section)
    }

    data class Card(
        val extension: String,
        val id: String,
        override val hidden: Boolean = false,
        val span: OverviewCardSpan = OverviewCardSpan.Half,
    ) : OverviewEntry {
        override val key: String get() = cardKey(extension, id)
    }

    companion object {
        fun sectionKey(section: String): String = "section:$section"
        fun cardKey(extension: String, id: String): String = "$extension/$id"
    }
}

/**
 * Tolerant wire codec for the `overview` field of `GET`/`PUT /api/v1/navigation` and `navigation` push events.
 * Enforces server shape, deduplication, and [OVERVIEW_ENTRIES_MAX] bounds on both read and write.
 */
object OverviewNavigationWire {
    /** Sanitizes [entries] to the server-accepted subset, preserving first occurrence order. */
    fun sanitize(entries: List<OverviewEntry>): List<OverviewEntry> {
        if (entries.isEmpty()) return emptyList()
        val seen = LinkedHashSet<String>()
        val out = ArrayList<OverviewEntry>(minOf(entries.size, OVERVIEW_ENTRIES_MAX))
        for (entry in entries) {
            if (out.size >= OVERVIEW_ENTRIES_MAX) break
            val valid = when (entry) {
                is OverviewEntry.Section -> isValidOverviewSectionId(entry.section)
                is OverviewEntry.Card -> validCard(entry.extension, entry.id)
            }
            if (valid && seen.add(entry.key)) out.add(entry)
        }
        return out
    }

    /**
     * Decodes a JSON `overview` array into validated [OverviewEntry] items.
     * Returns `null` when [element] is absent, JSON null, or not a JSON array so callers distinguish
     * "never stored on hub" from an explicit empty reset (`[]`).
     */
    fun decodeArrayOrNull(element: JsonElement?): List<OverviewEntry>? {
        val array = element as? JsonArray ?: return null
        val seen = LinkedHashSet<String>()
        val out = ArrayList<OverviewEntry>(minOf(array.size, OVERVIEW_ENTRIES_MAX))
        for (item in array) {
            if (out.size >= OVERVIEW_ENTRIES_MAX) break
            val obj = item as? JsonObject ?: continue
            val section = (obj["section"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull?.takeIf { it.isNotEmpty() }
            val hidden = (obj["hidden"] as? JsonPrimitive)?.booleanOrNull == true
            val parsed: OverviewEntry? = if (section != null) {
                if (isValidOverviewSectionId(section)) OverviewEntry.Section(section = section, hidden = hidden) else null
            } else {
                val ext = (obj["extension"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull.orEmpty()
                val id = (obj["id"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull.orEmpty()
                val span = OverviewCardSpan.fromWire((obj["span"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull)
                if (validCard(ext, id)) {
                    OverviewEntry.Card(extension = ext, id = id, hidden = hidden, span = span)
                } else {
                    null
                }
            }
            if (parsed != null && seen.add(parsed.key)) out.add(parsed)
        }
        return out
    }

    /** Extracts the `overview` array from a `GET`/`PUT /api/v1/navigation` response JSON string; null if omitted. */
    fun decodeNavigationResponse(raw: String): List<OverviewEntry>? {
        if (raw.isBlank()) return null
        val root = runCatching { JsonCodec.parseToJsonElement(raw) as? JsonObject }.getOrNull() ?: return null
        return decodeArrayOrNull(root["overview"])
    }

    /** Encodes a `PUT /api/v1/navigation` body updating only `overview` (preserving `start` and `pages`). */
    fun encodeOverviewUpdate(entries: List<OverviewEntry>): String = buildJsonObject {
        put("overview", encodeJsonArray(entries))
    }.toString()

    /** Encodes [entries] as a JSON array string for local device cache persistence. */
    fun encodeEntries(entries: List<OverviewEntry>): String = encodeJsonArray(entries).toString()

    /** Parses a cached JSON array string into [OverviewEntry] items; blank or malformed input yields empty. */
    fun parseEntries(raw: String?): List<OverviewEntry> {
        if (raw.isNullOrBlank()) return emptyList()
        return runCatching { decodeArrayOrNull(JsonCodec.parseToJsonElement(raw)).orEmpty() }.getOrDefault(emptyList())
    }

    private fun encodeJsonArray(entries: List<OverviewEntry>): JsonArray = buildJsonArray {
        for (entry in sanitize(entries)) {
            add(buildJsonObject {
                when (entry) {
                    is OverviewEntry.Section -> {
                        put("section", entry.section)
                        if (entry.hidden) put("hidden", true)
                    }
                    is OverviewEntry.Card -> {
                        put("extension", entry.extension)
                        put("id", entry.id)
                        if (entry.hidden) put("hidden", true)
                        if (entry.span == OverviewCardSpan.Full) put("span", OverviewCardSpan.Full.wire)
                    }
                }
            })
        }
    }
}

/** Outcome of reading the `overview` field via `GET /api/v1/navigation`. */
sealed interface OverviewFetchResult {
    /** Route supported; [entries] is null when no overview arrangement has been stored on the hub yet. */
    data class Loaded(val entries: List<OverviewEntry>?) : OverviewFetchResult
    /** Hub does not expose `/api/v1/navigation` (HTTP 404 or 405). */
    data object Unsupported : OverviewFetchResult
}

/** Outcome of updating `overview` via `PUT /api/v1/navigation`. */
sealed interface OverviewSaveResult {
    /** Hub answered 200; [entries] is null when an older manager ignored the unknown `overview` field. */
    data class Saved(val entries: List<OverviewEntry>?) : OverviewSaveResult
    /** Hub or manager does not support `overview` (404/405 or 400 pre-overview refusal). */
    data object Unsupported : OverviewSaveResult
    /** Older manager from before section entries (#9745) rejected section entries with 400. */
    data object SectionsUnsupported : OverviewSaveResult
    /** Read-only / answer-only device (HTTP 403 / `forbidden`). */
    data object ReadOnly : OverviewSaveResult
}

/** Transport for the `overview` field of `/api/v1/navigation`. */
interface OverviewNavigationApi {
    suspend fun readOverviewNavigation(): OverviewFetchResult
    suspend fun putOverview(entries: List<OverviewEntry>): OverviewSaveResult
}

/** Current Overview arrangement state observed by Overview and its Arrange editor. */
data class OverviewNavigationState(
    val entries: List<OverviewEntry> = emptyList(),
    val syncStatus: NavigationSyncStatus = NavigationSyncStatus.Unknown,
    /** True when the hub accepts cards only and section order stays on this device (`sectionsLocal` on Web). */
    val sectionsLocalOnly: Boolean = false,
    val saving: Boolean = false,
    val errorMessage: String? = null,
    /** Incremented on every kept change so Undo only reverts when no newer local or remote change arrived. */
    val revision: Long = 0L,
)

/** Live Overview arrangement store synced with `/api/v1/navigation` and cached locally per hub. */
interface OverviewNavigationStore {
    val state: StateFlow<OverviewNavigationState>
    suspend fun refresh()
    suspend fun update(entries: List<OverviewEntry>): Boolean
    suspend fun reset(): Boolean = update(emptyList())
    fun clearError()
}
