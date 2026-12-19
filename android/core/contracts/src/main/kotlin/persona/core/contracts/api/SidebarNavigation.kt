package persona.core.contracts.api

import kotlinx.coroutines.flow.StateFlow
import kotlinx.serialization.KSerializer
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerializationException
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.descriptors.buildClassSerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonDecoder
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonEncoder
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import persona.core.contracts.Hello
import persona.core.contracts.JsonCodec

/** Server-enforced `/api/v1/navigation` bounds (`server/internal/assistant/navigation.go`). */
const val SIDEBAR_PAGES_MAX = 256
const val SIDEBAR_GROUPS_MAX = 32
const val SIDEBAR_GROUP_TITLE_MAX = 40

private val SidebarPageKeyPattern =
    Regex("""^(?:[a-z][a-z0-9-]{0,63}|p:[^/\u0000-\u0020\u007f]{1,128}/[^/\u0000-\u0020\u007f]{1,128})$""")
private val SidebarGroupIdPattern =
    Regex("""^(?:u:[a-z0-9]{1,16}|[a-z][a-z0-9-]{0,31})$""")

/** Whether [key] identifies an extension `nav_page` (`p:<extension>/<page>`). */
fun isExtensionSidebarPage(key: String): Boolean = key.startsWith("p:")

/** Converts an Android sidebar item key (including `extension:<ext>/<id>`) to its `/api/v1/navigation` page key. */
fun canonicalSidebarPageKey(key: String): String = when (key) {
    "knowledge" -> "kb"
    "schedules" -> "routines"
    else -> if (key.startsWith("extension:")) "p:" + key.removePrefix("extension:") else key
}

fun Hello.canEditSidebarVisibility() = !readOnly && "navigation_sidebar_visibility_v1" in features

fun canOmitSidebarPage(key: String) = key != "settings" && isValidSidebarPageKey(key)

private fun normalizedSidebarOmissions(keys: List<String>): List<String> =
    keys.asSequence().map(::canonicalSidebarPageKey)
        .filter(::canOmitSidebarPage)
        .distinct().take(SIDEBAR_PAGES_MAX).toList()

fun isValidSidebarPageKey(key: String): Boolean = key.isNotEmpty() && SidebarPageKeyPattern.matches(key)

fun isValidSidebarGroupId(id: String): Boolean = id.isEmpty() || SidebarGroupIdPattern.matches(id)

/** Clamps [text] to at most [maxCodePoints] Unicode code points (matching Go `utf8.RuneCountInString`). */
fun clampSidebarTitleCodePoints(text: String, maxCodePoints: Int = SIDEBAR_GROUP_TITLE_MAX): String {
    if (maxCodePoints <= 0 || text.isEmpty()) return ""
    var codePoints = 0
    var index = 0
    while (index < text.length && codePoints < maxCodePoints) {
        index += Character.charCount(text.codePointAt(index))
        codePoints++
    }
    return if (index >= text.length) text else text.substring(0, index)
}

/**
 * One sidebar group in the user's order (`""` is the built-in Pages group, `"u:<id>"` is a user-created group,
 * and any other id is an extension's `nav_page` group). A null [title] uses the group's default name.
 */
data class SidebarPageGroup(
    val id: String,
    val title: String? = null,
    internal val extraFields: Map<String, JsonElement> = emptyMap(),
)

/**
 * Typed core value for the user's sidebar page arrangement (`pages` of `GET`/`PUT /api/v1/navigation`,
 * matching `server/internal/assistant/navigation.go` and `web/src/lib/sidebar-pages.ts`).
 *
 * Every construction path (direct invocation, [copy], and JSON decoding) enforces all protocol key, group-id,
 * title-length, deduplication, and count bounds in this contract layer so callers never re-derive them.
 */
@Serializable(with = SidebarPrefsSerializer::class)
class SidebarPrefs private constructor(
    val order: List<String>,
    val shown: List<String>,
    val hidden: List<String>,
    val groups: List<SidebarPageGroup>,
    val assign: Map<String, String>,
    val removed: List<String>,
    internal val extraFields: Map<String, JsonElement> = emptyMap(),
) {
    /** Whether this value holds any user customization at all (`chosen` in `web/src/lib/sidebar-pages.ts`). */
    val isChosen: Boolean
        get() = order.isNotEmpty() ||
            shown.isNotEmpty() ||
            hidden.isNotEmpty() ||
            groups.isNotEmpty() ||
            removed.isNotEmpty() ||
            assign.isNotEmpty()

    fun copy(
        order: List<String> = this.order,
        shown: List<String> = this.shown,
        hidden: List<String> = this.hidden,
        groups: List<SidebarPageGroup> = this.groups,
        assign: Map<String, String> = this.assign,
        removed: List<String> = this.removed,
    ): SidebarPrefs = Companion.invoke(
        order = order,
        shown = shown,
        hidden = hidden,
        groups = groups,
        assign = assign,
        removed = removed,
        extraFields = extraFields,
    )

    override fun equals(other: Any?): Boolean {
        if (this === other) return true
        if (other !is SidebarPrefs) return false
        return order == other.order &&
            shown == other.shown &&
            hidden == other.hidden &&
            groups == other.groups &&
            assign == other.assign &&
            removed == other.removed &&
            extraFields == other.extraFields
    }

    override fun hashCode(): Int {
        var result = order.hashCode()
        result = 31 * result + shown.hashCode()
        result = 31 * result + hidden.hashCode()
        result = 31 * result + groups.hashCode()
        result = 31 * result + assign.hashCode()
        result = 31 * result + removed.hashCode()
        result = 31 * result + extraFields.hashCode()
        return result
    }

    override fun toString(): String =
        "SidebarPrefs(order=$order, shown=$shown, hidden=$hidden, groups=$groups, assign=$assign, removed=$removed)"

    companion object {
        val Empty: SidebarPrefs = SidebarPrefs(
            order = emptyList(),
            shown = emptyList(),
            hidden = emptyList(),
            groups = emptyList(),
            assign = emptyMap(),
            removed = emptyList(),
        )

        operator fun invoke(
            order: List<String> = emptyList(),
            shown: List<String> = emptyList(),
            hidden: List<String> = emptyList(),
            groups: List<SidebarPageGroup> = emptyList(),
            assign: Map<String, String> = emptyMap(),
            removed: List<String> = emptyList(),
            extraFields: Map<String, JsonElement> = emptyMap(),
        ): SidebarPrefs {
            fun cleanKeys(keys: List<String>): List<String> =
                keys.asSequence().filter(::isValidSidebarPageKey).distinct().take(SIDEBAR_PAGES_MAX).toList()

            val seenGroups = LinkedHashSet<String>()
            val cleanGroups = groups.mapNotNull { g ->
                if (!isValidSidebarGroupId(g.id) || !seenGroups.add(g.id)) return@mapNotNull null
                val title = g.title?.trim()
                    ?.let { clampSidebarTitleCodePoints(it, SIDEBAR_GROUP_TITLE_MAX) }
                    ?.takeIf { it.isNotEmpty() }
                if (g.id.startsWith("u:") && title == null) return@mapNotNull null
                g.copy(title = title)
            }.take(SIDEBAR_GROUPS_MAX)

            val cleanAssign = assign.entries.asSequence()
                .filter { (k, v) -> isValidSidebarPageKey(k) && isValidSidebarGroupId(v) }
                .take(SIDEBAR_PAGES_MAX)
                .associate { it.key to it.value }

            val cleanRemoved = removed.asSequence()
                .filter { it.isNotEmpty() && !it.startsWith("u:") && isValidSidebarGroupId(it) }
                .distinct()
                .take(SIDEBAR_GROUPS_MAX)
                .toList()

            return SidebarPrefs(
                order = cleanKeys(order),
                shown = cleanKeys(shown),
                hidden = cleanKeys(hidden),
                groups = cleanGroups,
                assign = cleanAssign,
                removed = cleanRemoved,
                extraFields = extraFields - setOf("order", "shown", "hidden", "groups", "assign", "removed"),
            )
        }

        /** Tolerantly parses a JSON string into [SidebarPrefs]; unreadable or malformed input yields [Empty]. */
        fun parse(raw: String?): SidebarPrefs {
            if (raw.isNullOrBlank()) return Empty
            return runCatching {
                decodeSidebarPrefsOrNull(JsonCodec.parseToJsonElement(raw)) ?: Empty
            }.getOrDefault(Empty)
        }

        /** Encodes [prefs] to the canonical `/api/v1/navigation` `pages` JSON string. */
        fun encode(prefs: SidebarPrefs): String =
            JsonCodec.encodeToString(SidebarPrefsSerializer, prefs)
    }
}

private fun JsonElement?.asNonEmptyStrings(): List<String> {
    val array = this as? JsonArray ?: return emptyList()
    return array.mapNotNull { item ->
        (item as? JsonPrimitive)?.takeIf { it.isString }?.content?.takeIf { it.isNotEmpty() }
    }
}

/**
 * Decodes [element] into a validated [SidebarPrefs], tolerating missing, unknown (including legacy `more`), or
 * malformed inner fields (`readPrefs` in `web/src/lib/sidebar-pages.ts`). Returns null when [element] is absent,
 * JSON null, or not a JSON object so callers never mistake a corrupt payload for an explicit empty reset.
 */
internal fun decodeSidebarPrefsOrNull(element: JsonElement?): SidebarPrefs? {
    val obj = element as? JsonObject ?: return null
    val order = obj["order"].asNonEmptyStrings()
    val shown = obj["shown"].asNonEmptyStrings()
    val hidden = obj["hidden"].asNonEmptyStrings()
    val groups = (obj["groups"] as? JsonArray).orEmpty().mapNotNull { item ->
        val groupObj = item as? JsonObject ?: return@mapNotNull null
        val id = (groupObj["id"] as? JsonPrimitive)?.takeIf { it.isString }?.content ?: return@mapNotNull null
        val title = (groupObj["title"] as? JsonPrimitive)?.takeIf { it.isString }?.content?.takeIf { it.isNotEmpty() }
        SidebarPageGroup(id, title, groupObj - setOf("id", "title"))
    }
    val assign = buildMap<String, String> {
        val assignObj = obj["assign"] as? JsonObject ?: return@buildMap
        for ((key, value) in assignObj) {
            val groupId = (value as? JsonPrimitive)?.takeIf { it.isString }?.content ?: continue
            put(key, groupId)
        }
    }
    val removed = obj["removed"].asNonEmptyStrings()
    return SidebarPrefs(
        order = order,
        shown = shown,
        hidden = hidden,
        groups = groups,
        assign = assign,
        removed = removed,
        extraFields = obj,
    )
}

internal fun encodeSidebarPrefsJson(prefs: SidebarPrefs): JsonObject = buildJsonObject {
    prefs.extraFields.forEach { (name, value) -> put(name, value) }
    put("order", buildJsonArray { prefs.order.forEach { add(JsonPrimitive(it)) } })
    put("shown", buildJsonArray { prefs.shown.forEach { add(JsonPrimitive(it)) } })
    put("hidden", buildJsonArray { prefs.hidden.forEach { add(JsonPrimitive(it)) } })
    if (prefs.groups.isNotEmpty()) {
        put("groups", buildJsonArray {
            prefs.groups.forEach { g ->
                add(buildJsonObject {
                    g.extraFields.forEach { (name, value) -> put(name, value) }
                    put("id", g.id)
                    g.title?.let { put("title", it) }
                })
            }
        })
    }
    if (prefs.assign.isNotEmpty()) {
        put("assign", buildJsonObject { prefs.assign.forEach { (k, v) -> put(k, v) } })
    }
    if (prefs.removed.isNotEmpty()) {
        put("removed", buildJsonArray { prefs.removed.forEach { add(JsonPrimitive(it)) } })
    }
}

/** Tolerant wire serializer for [SidebarPrefs] enforcing server bounds on both read and write. */
object SidebarPrefsSerializer : KSerializer<SidebarPrefs> {
    override val descriptor: SerialDescriptor = buildClassSerialDescriptor("persona.core.contracts.api.SidebarPrefs")

    override fun deserialize(decoder: Decoder): SidebarPrefs {
        val input = decoder as? JsonDecoder ?: throw SerializationException("SidebarPrefs requires JSON")
        return decodeSidebarPrefsOrNull(input.decodeJsonElement()) ?: SidebarPrefs.Empty
    }

    override fun serialize(encoder: Encoder, value: SidebarPrefs) {
        val output = encoder as? JsonEncoder ?: throw SerializationException("SidebarPrefs requires JSON")
        output.encodeJsonElement(encodeSidebarPrefsJson(value))
    }
}

data class NavigationRecord(
    val pages: SidebarPrefs? = null,
    val sidebarOmitted: List<String>? = null,
    val start: String? = null,
    val overview: JsonElement? = null,
    internal val extraFields: Map<String, JsonElement> = emptyMap(),
)

object NavigationWire {
    fun decode(raw: String): NavigationRecord {
        val root = runCatching { JsonCodec.parseToJsonElement(raw) as? JsonObject }.getOrNull()
        return root?.let(::decode) ?: NavigationRecord()
    }

    internal fun decode(root: JsonObject) = NavigationRecord(
        pages = decodeSidebarPrefsOrNull(root["pages"]),
        sidebarOmitted = (root["sidebar_omitted"] as? JsonArray)?.let { normalizedSidebarOmissions(it.asNonEmptyStrings()) },
        start = (root["start"] as? JsonPrimitive)?.takeIf { it.isString }?.content,
        overview = root["overview"]?.takeUnless { it is JsonNull },
        extraFields = root - setOf("pages", "sidebar_omitted", "start", "overview"),
    )

    internal fun json(record: NavigationRecord) = buildJsonObject {
        record.extraFields.forEach { (name, value) -> put(name, value) }
        record.pages?.let { put("pages", encodeSidebarPrefsJson(it)) }
        record.sidebarOmitted?.let { put("sidebar_omitted", JsonArray(normalizedSidebarOmissions(it).map(::JsonPrimitive))) }
        record.start?.let { put("start", it) }
        record.overview?.let { put("overview", it) }
    }

    fun encode(record: NavigationRecord): String = json(record).toString()

    fun encodePagesUpdate(pages: SidebarPrefs): String = encode(NavigationRecord(pages = pages))

    fun encodeSidebarVisibility(page: String, omitted: Boolean): String = buildJsonObject {
        val key = canonicalSidebarPageKey(page)
        require(canOmitSidebarPage(key))
        put("op", if (omitted) "omit_page" else "restore_page")
        put("page", key)
    }.toString()
}

/** Sync state between this device and the hub's `/api/v1/navigation` route. */
enum class NavigationSyncStatus {
    /** Not yet checked against the hub (cached or default prefs shown). */
    Unknown,
    /** Synced with the hub across all of the user's devices. */
    Synced,
    /** Older hub (404/405) or local-only mode: saved on this device only. */
    LocalOnly,
    /** Read-only / answer-only device (403): cannot change shared navigation settings on the hub. */
    ReadOnly,
    /** Last write failed transiently (kept locally and retried on reconnect). */
    Error,
}

/** Current sidebar navigation state observed by the sidebar and Settings organizer. */
data class SidebarNavigationState(
    val prefs: SidebarPrefs = SidebarPrefs.Empty,
    val sidebarOmitted: List<String> = emptyList(),
    val syncStatus: NavigationSyncStatus = NavigationSyncStatus.Unknown,
    val saving: Boolean = false,
    val errorMessage: String? = null,
    val sidebarVisibilityAvailable: Boolean = false,
) {
    val canEditVisibility: Boolean get() = sidebarVisibilityAvailable &&
        syncStatus != NavigationSyncStatus.ReadOnly && syncStatus != NavigationSyncStatus.LocalOnly
}

/** Outcome of `GET /api/v1/navigation`. */
sealed interface NavigationFetchResult {
    /** Route supported; [pages] is null when no sidebar arrangement has been stored on the hub yet. */
    data class Loaded(val pages: SidebarPrefs?, val sidebarOmitted: List<String>? = null) : NavigationFetchResult
    /** Hub does not expose `/api/v1/navigation` (HTTP 404 or 405). */
    data object Unsupported : NavigationFetchResult
}

/** Outcome of `PUT /api/v1/navigation` for the `pages` field. */
sealed interface NavigationSaveResult {
    /** Hub stored the change and returned the resulting typed [pages] arrangement. */
    data class Saved(val pages: SidebarPrefs?, val sidebarOmitted: List<String>? = null) : NavigationSaveResult
    /** Hub does not expose `/api/v1/navigation` (HTTP 404 or 405). */
    data object Unsupported : NavigationSaveResult
    /** Device lacks write permission on the hub (HTTP 403 / `forbidden`). */
    data object ReadOnly : NavigationSaveResult
}

/** Transport for the hub's `/api/v1/navigation` route (default manager). */
interface NavigationPreferencesApi {
    suspend fun readNavigation(): NavigationFetchResult
    suspend fun putSidebarPages(pages: SidebarPrefs): NavigationSaveResult
    suspend fun patchSidebarVisibility(page: String, omitted: Boolean): NavigationSaveResult
}

/** Live sidebar navigation store shared by the sidebar and Settings › Organize sidebar. */
interface SidebarNavigationStore {
    val state: StateFlow<SidebarNavigationState>
    suspend fun refresh()
    suspend fun update(prefs: SidebarPrefs): Boolean
    suspend fun setOmitted(page: String, omitted: Boolean): Boolean
    suspend fun reset(): Boolean = update(SidebarPrefs(extraFields = state.value.prefs.extraFields))
    fun clearError()
}
