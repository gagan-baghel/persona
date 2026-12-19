package persona.core.contracts

import java.text.Collator
import java.util.Locale
import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.put

/** Who last filed an Inbox item (`folder_by`). Unknown future values are preserved as raw strings. */
object InboxFolderBy {
    const val MODEL = "model"
    const val USER = "user"
}

/** One folder in use on the hub: items filed at [path] (including recent done) and how many are open. */
@Serializable
data class InboxFolder(
    val path: String = "",
    val count: Int = 0,
    val open: Int = 0,
)

/** Response to `GET` and `PUT /api/v1/inbox/folders`. */
@Serializable
data class InboxFolderState(
    val enabled: Boolean = false,
    val rules: String = "",
    val folders: List<InboxFolder> = emptyList(),
)

/**
 * Partial update for `PUT /api/v1/inbox/folders`. Null fields are omitted so existing server settings stay intact;
 * an empty [rules] string explicitly clears rules.
 */
data class InboxFolderSettingsPatch(
    val enabled: Boolean? = null,
    val rules: String? = null,
) {
    fun toWireJson(): JsonObject = buildJsonObject {
        enabled?.let { put("enabled", it) }
        rules?.let { put("rules", it) }
    }
}

/**
 * Request body for `PUT /api/v1/inbox/{id}/folder`:
 * - [Set]: files the item under a folder path by hand (`{"folder":"work/alerts"}`, sets `folder_by: "user"`).
 * - [Unfiled]: takes the item out of every folder (`{"folder":""}`, sets `folder_by: "user"` so AI leaves it alone).
 * - [LetAiDecide]: hands the item back to AI automatic filing (`{"folder":null}`, explicit JSON null).
 */
@Serializable(with = InboxFolderMoveSerializer::class)
sealed interface InboxFolderMove {
    data class Set(val path: String) : InboxFolderMove
    data object Unfiled : InboxFolderMove
    data object LetAiDecide : InboxFolderMove

    fun toWireJson(): JsonObject = when (this) {
        is Set -> buildJsonObject { put("folder", path) }
        Unfiled -> buildJsonObject { put("folder", "") }
        LetAiDecide -> buildJsonObject { put("folder", JsonNull) }
    }
}

/** Always serializes `"folder"` explicitly, including JSON `null` for [InboxFolderMove.LetAiDecide]. */
object InboxFolderMoveSerializer : KSerializer<InboxFolderMove> {
    private val delegate = JsonObject.serializer()
    override val descriptor: SerialDescriptor = delegate.descriptor

    override fun serialize(encoder: Encoder, value: InboxFolderMove) {
        encoder.encodeSerializableValue(delegate, value.toWireJson())
    }

    override fun deserialize(decoder: Decoder): InboxFolderMove {
        val obj = decoder.decodeSerializableValue(delegate)
        val raw = obj["folder"]
        return when {
            raw == null || raw is JsonNull -> InboxFolderMove.LetAiDecide
            raw is JsonPrimitive && raw.isString -> {
                if (raw.content.isEmpty()) InboxFolderMove.Unfiled else InboxFolderMove.Set(raw.content)
            }
            else -> InboxFolderMove.LetAiDecide
        }
    }
}

/** Folder projection of a listed Inbox item, compatible with older hubs that omit `folder` and `folder_by`. */
@Serializable
data class InboxFolderItemFields(
    val folder: String? = null,
    @SerialName("folder_by") val folderBy: String? = null,
    @SerialName("done_at") val doneAt: String? = null,
)

/** One segment along the breadcrumb trail down to a folder (`work`, `work/alerts`, ...). */
data class FolderCrumb(
    val name: String,
    val path: String,
)

/** Direct child folder of a parent with rolled-up total and open counts across its branch. */
data class FolderNode(
    val path: String,
    val name: String,
    val count: Int,
    val open: Int,
)

/** Count of items in no folder and how many of them are open. */
data class UnfiledSummary(
    val count: Int,
    val open: Int,
)

/**
 * Shared Inbox folder path normalization, filtering, and tree projection mirroring
 * `server/internal/assistantwire/inbox.go`, `web/src/lib/inbox-folders.ts`, and `PersonaWire/InboxFolders.swift`.
 */
object InboxFolders {
    /** Active filter value for items in no folder. An empty string includes every item. */
    const val UNFILED_FILTER = "/"
    const val MAX_SEGMENT_CODE_POINTS = 40
    const val MAX_DEPTH = 6
    const val MAX_PATH_BYTES = 200

    /**
     * Mirrors `assistantwire.NormalizeInboxFolder`: trims segments, collapses whitespace, drops control characters
     * and empty / `.` / `..` segments, clips each segment to 40 Unicode code points, keeps at most 6 levels and
     * 200 UTF-8 bytes. Case is preserved.
     */
    fun normalizeFolder(path: String): String {
        val segments = mutableListOf<String>()
        var byteCount = 0
        for (raw in path.replace('\\', '/').split('/')) {
            val normalized = collapseSegment(raw)
            if (normalized.isEmpty() || normalized == "." || normalized == "..") continue
            val clipped = clipCodePoints(normalized, MAX_SEGMENT_CODE_POINTS).trimEnd(' ')
            if (clipped.isEmpty() || clipped == "." || clipped == "..") continue
            val segmentBytes = clipped.toByteArray(Charsets.UTF_8).size
            if (segments.size >= MAX_DEPTH || byteCount + segmentBytes + segments.size > MAX_PATH_BYTES) {
                break
            }
            segments += clipped
            byteCount += segmentBytes
        }
        return segments.joinToString("/")
    }

    /** Whether an item with [folder] matches [filter] (`""` all, `"/"` unfiled, or exact/prefix branch match). */
    fun inFolderFilter(folder: String?, filter: String): Boolean {
        if (filter.isEmpty()) return true
        val path = folder.orEmpty()
        if (filter == UNFILED_FILTER) return path.isEmpty()
        return path == filter || path.startsWith("$filter/")
    }

    /** Leaf display name of a folder path (its last segment). */
    fun folderName(path: String): String {
        if (path.isEmpty() || path == UNFILED_FILTER) return ""
        return path.substringAfterLast('/')
    }

    /** Breadcrumbs from the top segment down to [path]; empty for root (`""`) or [UNFILED_FILTER]. */
    fun folderCrumbs(path: String): List<FolderCrumb> {
        if (path.isEmpty() || path == UNFILED_FILTER) return emptyList()
        val parts = path.split('/')
        val out = ArrayList<FolderCrumb>(parts.size)
        val prefix = StringBuilder()
        for (name in parts) {
            if (out.isNotEmpty()) prefix.append('/')
            prefix.append(name)
            out += FolderCrumb(name = name, path = prefix.toString())
        }
        return out
    }

    /** Direct children of [parent] (`""` for root), counting items in and beneath each child branch. */
    fun childFolders(
        items: List<InboxFolderItemFields>,
        parent: String,
        locale: Locale = Locale.getDefault(),
    ): List<FolderNode> {
        if (parent == UNFILED_FILTER) return emptyList()
        val prefix = if (parent.isEmpty()) "" else "$parent/"
        val counts = LinkedHashMap<String, Pair<Int, Int>>()
        for (item in items) {
            val path = item.folder.orEmpty()
            if (path.isEmpty() || !path.startsWith(prefix) || path == parent) continue
            val rest = path.substring(prefix.length)
            val name = rest.substringBefore('/')
            if (name.isEmpty()) continue
            val existing = counts[name]
            val nextCount = (existing?.first ?: 0) + 1
            val nextOpen = (existing?.second ?: 0) + if (item.doneAt == null) 1 else 0
            counts[name] = nextCount to nextOpen
        }
        val comparator = localeComparator(locale)
        return counts.entries.map { (name, totals) ->
            FolderNode(path = prefix + name, name = name, count = totals.first, open = totals.second)
        }.sortedWith { a, b -> comparator.compare(a.name, b.name) }
    }

    /** Total and open count of items with no folder (`null` or `""`). */
    fun unfiledCount(items: List<InboxFolderItemFields>): UnfiledSummary {
        var count = 0
        var open = 0
        for (item in items) {
            if (!item.folder.isNullOrEmpty()) continue
            count++
            if (item.doneAt == null) open++
        }
        return UnfiledSummary(count = count, open = open)
    }

    /** Every folder path in use (including implicit ancestors) from [items] and [extraFolders], sorted by [locale]. */
    fun knownFolders(
        items: List<InboxFolderItemFields>,
        extraFolders: List<InboxFolder> = emptyList(),
        locale: Locale = Locale.getDefault(),
    ): List<String> {
        val seen = LinkedHashSet<String>()
        for (item in items) {
            for (crumb in folderCrumbs(item.folder.orEmpty())) {
                seen.add(crumb.path)
            }
        }
        for (folder in extraFolders) {
            for (crumb in folderCrumbs(folder.path)) {
                seen.add(crumb.path)
            }
        }
        return seen.sortedWith(localeComparator(locale))
    }

    /** Lenient parser for `GET` / `PUT /api/v1/inbox/folders` JSON payloads. */
    fun parseFolderState(body: JsonObject): InboxFolderState {
        val enabled = (body["enabled"] as? JsonPrimitive)?.booleanOrNull ?: false
        val rules = (body["rules"] as? JsonPrimitive)?.takeIf { it.isString }?.content.orEmpty()
        val folders = (body["folders"] as? JsonArray).orEmpty().mapNotNull { element ->
            val obj = element as? JsonObject ?: return@mapNotNull null
            val path = (obj["path"] as? JsonPrimitive)?.takeIf { it.isString }?.content?.takeIf { it.isNotEmpty() }
                ?: return@mapNotNull null
            val count = (obj["count"] as? JsonPrimitive)?.intOrNull ?: 0
            val open = (obj["open"] as? JsonPrimitive)?.intOrNull ?: 0
            InboxFolder(path = path, count = count, open = open)
        }
        return InboxFolderState(enabled = enabled, rules = rules, folders = folders)
    }

    private fun collapseSegment(raw: String): String {
        val out = StringBuilder(raw.length)
        var inWord = false
        var needsSpace = false
        var i = 0
        while (i < raw.length) {
            val cp = raw.codePointAt(i)
            i += Character.charCount(cp)
            if (isControlOrSpace(cp)) {
                if (inWord) {
                    needsSpace = true
                    inWord = false
                }
            } else {
                if (needsSpace) {
                    out.append(' ')
                    needsSpace = false
                }
                out.appendCodePoint(cp)
                inWord = true
            }
        }
        return out.toString()
    }

    /** Matches Go's `unicode.IsControl(r) || unicode.IsSpace(r)` without treating BOM (U+FEFF) or ZWJ (U+200D) as space. */
    private fun isControlOrSpace(cp: Int): Boolean {
        if (cp == 0x09 || cp == 0x0A || cp == 0x0B || cp == 0x0C || cp == 0x0D || cp == 0x20 || cp == 0x85 || cp == 0xA0) {
            return true
        }
        val type = Character.getType(cp)
        return type == Character.CONTROL.toInt() ||
            type == Character.SPACE_SEPARATOR.toInt() ||
            type == Character.LINE_SEPARATOR.toInt() ||
            type == Character.PARAGRAPH_SEPARATOR.toInt()
    }

    private fun clipCodePoints(text: String, maxCodePoints: Int): String {
        val count = text.codePointCount(0, text.length)
        if (count <= maxCodePoints) return text
        val endIndex = text.offsetByCodePoints(0, maxCodePoints)
        return text.substring(0, endIndex)
    }

    private fun localeComparator(locale: Locale): Comparator<String> {
        val collator = Collator.getInstance(locale)
        return Comparator { a, b ->
            val primary = collator.compare(a, b)
            if (primary != 0) primary else a.compareTo(b)
        }
    }
}
