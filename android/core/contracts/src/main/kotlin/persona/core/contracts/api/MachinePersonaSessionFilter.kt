@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package persona.core.contracts.api

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull

/**
 * Which route answered a computer's effective Persona-only session filter (#26244, #26762):
 * [Machine] is the per-computer `/api/v1/machines/{mid}/persona-session-filter` route;
 * [Hub] is the legacy manager-wide `/api/v1/machines/persona-session-filter` fallback on older hubs.
 */
enum class MachinePersonaSessionFilterScope {
    Machine,
    Hub,
}

/**
 * Where a computer's effective Persona-only session filter came from on the per-computer route:
 * [Machine] (`"machine"`) for its own saved choice, [Default] (`"default"`) for the inherited hub/config default.
 */
enum class MachinePersonaSessionFilterSource {
    Machine,
    Default;

    companion object {
        fun parse(raw: String?): MachinePersonaSessionFilterSource? = when (raw?.trim()) {
            "machine" -> Machine
            "default" -> Default
            else -> null
        }
    }
}

/**
 * Live invalidation reason for a computer's Persona-only session filter chip:
 * [FilterChanged] arrives from `persona_session_filter` push events (refresh filter and sessions immediately),
 * [Reconnected] arrives on socket `hello` (refresh filter immediately), and
 * [SessionsChanged] arrives on `sessions_list` hints (debounced refresh to keep [MachinePersonaSessionFilter.hiddenCount] fresh).
 */
enum class PersonaSessionFilterSignal {
    FilterChanged,
    Reconnected,
    SessionsChanged,
}

/**
 * Effective Persona-only session filter state for one computer (`GET/PUT /api/v1/machines/{mid}/persona-session-filter`
 * and legacy fallback `GET/PUT /api/v1/machines/persona-session-filter`, G20 #26746 / #26762).
 *
 * [hiddenCount] and [totalCount] are optional: older hubs/nodes omit them (leaving them `null`), in which case
 * the Work chip still renders its label and one-tap dismiss action without a count.
 */
data class MachinePersonaSessionFilter(
    val on: Boolean,
    val scope: MachinePersonaSessionFilterScope = MachinePersonaSessionFilterScope.Machine,
    val source: MachinePersonaSessionFilterSource? = null,
    val configured: Boolean? = null,
    val hiddenCount: Int? = null,
    val totalCount: Int? = null,
)

/** Wire payload for `GET/PUT /api/v1/machines/{mid}/persona-session-filter`; ignores unknown forward-compat fields. */
@Serializable
data class MachinePersonaSessionFilterWire(
    val on: Boolean,
    val source: String? = null,
    @SerialName("hidden_count") val hiddenCount: Int? = null,
    @SerialName("total_count") val totalCount: Int? = null,
) {
    fun toModel(): MachinePersonaSessionFilter = MachinePersonaSessionFilter(
        on = on,
        scope = MachinePersonaSessionFilterScope.Machine,
        source = MachinePersonaSessionFilterSource.parse(source),
        hiddenCount = hiddenCount?.takeIf { it >= 0 },
        totalCount = totalCount?.takeIf { it >= 0 },
    )
}

/** Wire payload for legacy `GET/PUT /api/v1/machines/persona-session-filter`; ignores unknown forward-compat fields. */
@Serializable
data class LegacyPersonaSessionFilterWire(
    val on: Boolean,
    val configured: Boolean = false,
) {
    fun toModel(): MachinePersonaSessionFilter = MachinePersonaSessionFilter(
        on = on,
        scope = MachinePersonaSessionFilterScope.Hub,
        configured = configured,
    )
}

/** Lenient field decoder for machine and legacy Persona-only session filter JSON bodies. */
object MachinePersonaSessionFilterCodec {
    fun decodeMachine(body: JsonObject): MachinePersonaSessionFilter? {
        val on = (body["on"] as? JsonPrimitive)?.takeUnless { it.isString }?.booleanOrNull ?: return null
        val source = (body["source"] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull
        val hidden = (body["hidden_count"] as? JsonPrimitive)?.takeUnless { it.isString }?.intOrNull?.takeIf { it >= 0 }
        val total = (body["total_count"] as? JsonPrimitive)?.takeUnless { it.isString }?.intOrNull?.takeIf { it >= 0 }
        return MachinePersonaSessionFilter(
            on = on,
            scope = MachinePersonaSessionFilterScope.Machine,
            source = MachinePersonaSessionFilterSource.parse(source),
            hiddenCount = hidden,
            totalCount = total,
        )
    }

    fun decodeLegacy(body: JsonObject): MachinePersonaSessionFilter? {
        val on = (body["on"] as? JsonPrimitive)?.takeUnless { it.isString }?.booleanOrNull ?: return null
        val configured = (body["configured"] as? JsonPrimitive)?.takeUnless { it.isString }?.booleanOrNull ?: false
        return MachinePersonaSessionFilter(
            on = on,
            scope = MachinePersonaSessionFilterScope.Hub,
            configured = configured,
        )
    }
}
