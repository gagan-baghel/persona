package persona.core.domain.views

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import persona.core.contracts.AssistantSurfaceStreamEvent
import persona.core.contracts.JsonCodec
import persona.core.contracts.generated.ExtensionComponentSerializer
import persona.core.contracts.generated.ExtensionSurfaceAbortFrame
import persona.core.contracts.generated.ExtensionSurfaceBeginFrame
import persona.core.contracts.generated.ExtensionSurfaceCommitFrame
import persona.core.contracts.generated.ExtensionSurfacePatchItemFrame
import persona.core.contracts.generated.ExtensionSurfacePatchModelFrame
import persona.core.contracts.generated.ExtensionSurfacePatchSectionFrame
import persona.core.contracts.generated.ExtensionSurfaceStreamFrame

/** Lifecycle state of a UI v14 stream protocol 2 (`assistant_surface_stream`) surface. */
enum class SurfaceStreamState {
    Idle,
    Streaming,
    Committed,
    Aborted,
}

/** Immutable snapshot of one streaming surface for reactive Compose rendering. */
data class StreamingSurface(
    val surfaceId: String,
    val state: SurfaceStreamState,
    val lastSeq: Long,
    val readOnly: Boolean,
    val registered: Boolean,
    val viewKey: String?,
    val version: Long,
    val fallback: String,
    val abortReason: String?,
    val viewJson: JsonObject?,
    val card: AssistantCard?,
) {
    /** Whether [action] may execute right now: local `set` runs during streaming; persistent `reply`/`open` require Hub-verified commit. */
    fun canExecute(action: AssistantAction): Boolean {
        if (state == SurfaceStreamState.Idle || state == SurfaceStreamState.Aborted) return false
        if (!action.set.isNullOrEmpty()) return true
        if (action.reply != null || action.open != null) return !readOnly
        return state == SurfaceStreamState.Committed
    }
}

/**
 * Client-side incremental Surface Patch reducer for `stream protocol 2` (`assistant_surface_stream`, RFC Section 4.5).
 *
 * Parity with `sdk/go/wire/surfacestream.go` and `server/internal/hub/surface_stream.go`:
 * - Enforces `protocol == 2`, matching `surface_id`, and strictly monotonic `seq`
 * - Applies `surface_begin`, `patch_model` (RFC 7396 merge patch), `patch_section`, `patch_item`, `surface_commit`, `surface_abort`
 * - Strictly keeps persistent actions (`reply`, `open`) read-only locked until Hub-verified `surface_commit` (`registered == true` and `envelope.readonly == false`)
 */
class SurfaceStreamReducer(initialSurfaceId: String = "") {
    companion object {
        const val Protocol = 2
        private val DisplayModes = setOf("inline", "side_panel", "fullscreen")
    }

    private data class SectionEntry(
        val key: String,
        var title: String?,
        var footer: String?,
        val items: MutableList<Pair<String, JsonObject>> = ArrayList(),
    )

    var surfaceId: String = initialSurfaceId
        private set
    var state: SurfaceStreamState = SurfaceStreamState.Idle
        private set
    var lastSeq: Long = 0L
        private set
    var registered: Boolean = false
        private set
    var viewKey: String? = null
        private set
    var version: Long = 0L
        private set
    var abortReason: String? = null
        private set

    private var title: String? = null
    private var fallback: String = ""
    private var displayMode: String? = null
    private var model: Map<String, JsonElement> = emptyMap()
    private val sections = ArrayList<SectionEntry>()
    private var committedCard: AssistantCard? = null

    /** Persistent actions stay strictly locked while idle, streaming, aborted, or unregistered. */
    val readOnly: Boolean
        get() = state != SurfaceStreamState.Committed || !registered

    fun applyEnvelope(event: AssistantSurfaceStreamEvent): Boolean {
        val frame = event.frame ?: return false
        if (event.surfaceId.isNotEmpty() && surfaceId.isNotEmpty() && event.surfaceId != surfaceId) return false
        return apply(frame, hubReadonly = event.readonly)
    }

    fun apply(frame: ExtensionSurfaceStreamFrame, hubReadonly: Boolean = true): Boolean {
        val protocol = frameProtocol(frame)
        val fid = frameSurfaceId(frame)
        val seq = frameSeq(frame)
        if (protocol != Protocol || fid.isEmpty()) return false
        if (surfaceId.isEmpty()) surfaceId = fid
        else if (fid != surfaceId) return false
        if (seq <= 0L || seq <= lastSeq) return false

        return when (frame) {
            is ExtensionSurfaceBeginFrame -> {
                if (state != SurfaceStreamState.Idle) return false
                if (frame.uiVersion != 14) return false
                if (frame.fallback.isBlank()) return false
                if (!frame.displayMode.isNullOrEmpty() && frame.displayMode !in DisplayModes) return false
                val initModel = frame.model?.additionalProperties?.let { JsonObject(it) }
                if (!ViewExpr.validateDataModel(initModel)) return false
                title = frame.title?.takeIf { it.isNotBlank() }
                fallback = frame.fallback
                displayMode = frame.displayMode?.takeIf { it.isNotBlank() }
                model = initModel ?: emptyMap()
                sections.clear()
                state = SurfaceStreamState.Streaming
                lastSeq = seq
                true
            }

            is ExtensionSurfacePatchModelFrame -> {
                if (state != SurfaceStreamState.Streaming) return false
                val patchObj = JsonObject(frame.patch.additionalProperties)
                if (!ViewExpr.validateDataModel(patchObj)) return false
                val merged = mergePatch(JsonObject(model), patchObj)
                if (!ViewExpr.validateDataModel(merged)) return false
                model = merged
                lastSeq = seq
                true
            }

            is ExtensionSurfacePatchSectionFrame -> {
                if (state != SurfaceStreamState.Streaming || frame.sectionKey.isEmpty()) return false
                val idx = sections.indexOfFirst { it.key == frame.sectionKey }
                if (frame.remove == true) {
                    if (idx >= 0) sections.removeAt(idx)
                    lastSeq = seq
                    return true
                }
                if (idx >= 0) {
                    sections[idx].title = frame.title
                    sections[idx].footer = frame.footer
                } else {
                    val entry = SectionEntry(frame.sectionKey, frame.title, frame.footer)
                    val before = frame.beforeSection?.takeIf { it.isNotEmpty() }
                    val pos = before?.let { b -> sections.indexOfFirst { it.key == b } } ?: -1
                    if (pos >= 0) sections.add(pos, entry) else sections.add(entry)
                }
                lastSeq = seq
                true
            }

            is ExtensionSurfacePatchItemFrame -> {
                if (state != SurfaceStreamState.Streaming || frame.sectionKey.isEmpty() || frame.itemKey.isEmpty()) return false
                var secIdx = sections.indexOfFirst { it.key == frame.sectionKey }
                if (secIdx < 0) {
                    if (frame.remove == true) {
                        lastSeq = seq
                        return true
                    }
                    sections.add(SectionEntry(frame.sectionKey, null, null))
                    secIdx = sections.lastIndex
                }
                val sec = sections[secIdx]
                val itemIdx = sec.items.indexOfFirst { it.first == frame.itemKey }
                if (frame.remove == true) {
                    if (itemIdx >= 0) sec.items.removeAt(itemIdx)
                    lastSeq = seq
                    return true
                }
                val item = frame.item ?: return false
                val rawItem = runCatching {
                    JsonCodec.encodeToJsonElement(ExtensionComponentSerializer, item) as? JsonObject
                }.getOrNull() ?: return false
                val declaredKey = (rawItem["key"] as? JsonPrimitive)?.contentOrNull.orEmpty()
                if (declaredKey.isNotEmpty() && declaredKey != frame.itemKey) return false
                val stamped = JsonObject(rawItem + ("key" to JsonPrimitive(frame.itemKey)))
                if (itemIdx >= 0) {
                    sec.items[itemIdx] = frame.itemKey to stamped
                } else {
                    val before = frame.beforeItem?.takeIf { it.isNotEmpty() }
                    val pos = before?.let { b -> sec.items.indexOfFirst { it.first == b } } ?: -1
                    if (pos >= 0) sec.items.add(pos, frame.itemKey to stamped) else sec.items.add(frame.itemKey to stamped)
                }
                lastSeq = seq
                true
            }

            is ExtensionSurfaceCommitFrame -> {
                if (state != SurfaceStreamState.Streaming) return false
                val built = buildViewJson()
                val checked = AssistantCards.parse(built)
                if (checked == null) {
                    abortInternal(seq, "invalid UI v14 surface on commit", null)
                    return false
                }
                committedCard = checked
                state = SurfaceStreamState.Committed
                lastSeq = seq
                // Only lift the read-only lock when the Hub authoritatively verified and registered this surface.
                if (frame.registered == true && !hubReadonly) {
                    registered = true
                    viewKey = frame.viewKey?.takeIf { it.isNotBlank() } ?: surfaceId
                    version = (frame.version ?: 1L).coerceAtLeast(1L)
                }
                true
            }

            is ExtensionSurfaceAbortFrame -> {
                abortInternal(seq, frame.reason, frame.fallback)
                true
            }

            is ExtensionSurfaceStreamFrame.Unknown -> false
        }
    }

    fun snapshot(): StreamingSurface {
        val json = if (state == SurfaceStreamState.Streaming || state == SurfaceStreamState.Committed) buildViewJson() else null
        val card = when (state) {
            SurfaceStreamState.Committed -> committedCard
            SurfaceStreamState.Streaming -> json?.let { AssistantCards.parse(it) }
            else -> null
        }
        return StreamingSurface(
            surfaceId = surfaceId,
            state = state,
            lastSeq = lastSeq,
            readOnly = readOnly,
            registered = registered,
            viewKey = viewKey,
            version = version,
            fallback = fallback,
            abortReason = abortReason,
            viewJson = json,
            card = card,
        )
    }

    private fun abortInternal(seq: Long, reason: String?, fallbackOverride: String?) {
        state = SurfaceStreamState.Aborted
        registered = false
        committedCard = null
        abortReason = reason?.takeIf { it.isNotBlank() }
        if (!fallbackOverride.isNullOrBlank()) fallback = fallbackOverride
        lastSeq = seq
    }

    private fun buildViewJson(): JsonObject {
        val map = LinkedHashMap<String, JsonElement>()
        title?.let { map["title"] = JsonPrimitive(it) }
        map["fallback"] = JsonPrimitive(fallback)
        displayMode?.let { map["display_mode"] = JsonPrimitive(it) }
        if (model.isNotEmpty()) map["model"] = JsonObject(model)
        map["sections"] = JsonArray(sections.map { sec ->
            val secMap = LinkedHashMap<String, JsonElement>()
            secMap["key"] = JsonPrimitive(sec.key)
            sec.title?.takeIf { it.isNotBlank() }?.let { secMap["title"] = JsonPrimitive(it) }
            sec.footer?.takeIf { it.isNotBlank() }?.let { secMap["footer"] = JsonPrimitive(it) }
            secMap["items"] = JsonArray(sec.items.map { it.second })
            JsonObject(secMap)
        })
        return JsonObject(map)
    }

    /** RFC 7396 JSON Merge Patch for bounded `View.model` updates. */
    private fun mergePatch(target: JsonObject, patch: JsonObject): JsonObject {
        val out = LinkedHashMap<String, JsonElement>(target)
        for ((k, v) in patch) {
            if (v is JsonNull) {
                out.remove(k)
            } else if (v is JsonObject) {
                val existing = out[k] as? JsonObject ?: JsonObject(emptyMap())
                out[k] = mergePatch(existing, v)
            } else {
                out[k] = v
            }
        }
        return JsonObject(out)
    }

    private fun frameProtocol(frame: ExtensionSurfaceStreamFrame): Int = when (frame) {
        is ExtensionSurfaceBeginFrame -> frame.protocol
        is ExtensionSurfacePatchModelFrame -> frame.protocol
        is ExtensionSurfacePatchSectionFrame -> frame.protocol
        is ExtensionSurfacePatchItemFrame -> frame.protocol
        is ExtensionSurfaceCommitFrame -> frame.protocol
        is ExtensionSurfaceAbortFrame -> frame.protocol
        is ExtensionSurfaceStreamFrame.Unknown -> 0
    }

    private fun frameSurfaceId(frame: ExtensionSurfaceStreamFrame): String = when (frame) {
        is ExtensionSurfaceBeginFrame -> frame.surfaceId.raw
        is ExtensionSurfacePatchModelFrame -> frame.surfaceId.raw
        is ExtensionSurfacePatchSectionFrame -> frame.surfaceId.raw
        is ExtensionSurfacePatchItemFrame -> frame.surfaceId.raw
        is ExtensionSurfaceCommitFrame -> frame.surfaceId.raw
        is ExtensionSurfaceAbortFrame -> frame.surfaceId.raw
        is ExtensionSurfaceStreamFrame.Unknown -> ""
    }

    private fun frameSeq(frame: ExtensionSurfaceStreamFrame): Long = when (frame) {
        is ExtensionSurfaceBeginFrame -> frame.seq
        is ExtensionSurfacePatchModelFrame -> frame.seq
        is ExtensionSurfacePatchSectionFrame -> frame.seq
        is ExtensionSurfacePatchItemFrame -> frame.seq
        is ExtensionSurfaceCommitFrame -> frame.seq
        is ExtensionSurfaceAbortFrame -> frame.seq
        is ExtensionSurfaceStreamFrame.Unknown -> 0L
    }
}
