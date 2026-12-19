package persona.core.contracts.api

import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.descriptors.nullable
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonDecoder
import kotlinx.serialization.json.JsonEncoder
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import persona.core.contracts.Session

/** Filters must be repeated unchanged while following a frozen page or delta cursor. */
data class SessionListFilter(
    val state: String? = null,
    val machineId: String? = null,
    val project: String? = null,
    val group: String? = null,
    val source: String? = null,
    val provider: String? = null,
    val query: String = "",
    /** Local policy: the caller derives membership the paged API cannot express (#6108). Never sent as a query. */
    val requiresCompleteMembership: Boolean = false,
    /** Runtime lists fold children when sessions_hierarchy is advertised. Complete membership keeps their rows. */
    val roots: Boolean = true,
    val parentSessionId: String? = null,
    /** Parent machine id for cross-machine child queries (`sessions_cross_machine_hierarchy`). */
    val parentMachineId: String? = null,
    /** Merged group namespaces with botmux hidden. A single Hub always uses its plain (null) namespace. */
    val hiddenBotmuxHubs: Set<String?> = emptySet(),
    /** Include directory-hidden sessions (`include_hidden=1`) for explicit hidden-session inspection. */
    val includeHidden: Boolean = false,
) {
    fun forHub(namespace: String?) = copy(hiddenBotmuxHubs = if (namespace in hiddenBotmuxHubs) setOf(null) else emptySet())
}

/** One space in the hub-computed Agents list order (`space_order`, #19150): computer + group id (`""` for no space). */
@Serializable
data class SpaceOrderRef(
    @SerialName("machine_id") val machineId: String,
    val id: String,
)

/**
 * Decodes `space_order` tolerantly: an invalid or unexpected shape drops only the order (returning null) rather than
 * discarding an otherwise valid session page (matching iOS `SessionListPage`).
 */
object LenientSpaceOrderSerializer : KSerializer<List<SpaceOrderRef>?> {
    private val delegate = ListSerializer(SpaceOrderRef.serializer())
    override val descriptor: SerialDescriptor = delegate.descriptor.nullable

    override fun deserialize(decoder: Decoder): List<SpaceOrderRef>? {
        val jsonDecoder = decoder as? JsonDecoder
            ?: return runCatching { decoder.decodeSerializableValue(delegate) }.getOrNull()
        val array = jsonDecoder.decodeJsonElement() as? JsonArray ?: return null
        val out = ArrayList<SpaceOrderRef>(array.size)
        for (item in array) {
            val obj = item as? JsonObject ?: return null
            val machineId = (obj["machine_id"] as? JsonPrimitive)?.takeIf { it.isString }?.content ?: return null
            val id = (obj["id"] as? JsonPrimitive)?.takeIf { it.isString }?.content ?: return null
            out += SpaceOrderRef(machineId = machineId, id = id)
        }
        return out
    }

    override fun serialize(encoder: Encoder, value: List<SpaceOrderRef>?) {
        val jsonEncoder = encoder as? JsonEncoder
        if (value == null) {
            if (jsonEncoder != null) jsonEncoder.encodeJsonElement(JsonNull) else encoder.encodeNull()
            return
        }
        encoder.encodeSerializableValue(delegate, value)
    }
}

@Serializable
data class SessionListPage(
    val sessions: List<Session> = emptyList(),
    val remove: List<String> = emptyList(),
    @SerialName("has_more") val hasMore: Boolean = false,
    @SerialName("next_cursor") val nextCursor: String? = null,
    val revision: String = "",
    val total: Int = 0,
    @SerialName("space_order")
    @Serializable(with = LenientSpaceOrderSerializer::class)
    val spaceOrder: List<SpaceOrderRef>? = null,
)

@Serializable
data class SessionListCounts(
    val total: Int = 0,
    val machine: Map<String, Int> = emptyMap(),
    val project: Map<String, Int> = emptyMap(),
    val group: Map<String, Int> = emptyMap(),
    val state: Map<String, Int> = emptyMap(),
    val revision: String = "",
    /**
     * How many of [state]'s working only wait in the background (#6045): a client that shows them apart, as the
     * "Waiting in the background" filter, takes them out of its Working count. 0 from older hubs.
     */
    @SerialName("background_waiting") val backgroundWaiting: Int = 0,
    @SerialName("pane_source") val paneSource: Map<String, Int> = emptyMap(),
    /** How many of [state]'s unread sessions were introduced by an agent (`sessions_agent_introduced`); 0 from older hubs. */
    @SerialName("agent_introduced_unread") val agentIntroducedUnread: Int = 0,
)

/** An older hub cannot serve bounded lists; callers may use its legacy list API. */
class SessionListsUnsupported : Exception()

/** The hub no longer retains the snapshot/checkpoint; callers must load a new baseline. */
class SessionListExpired : Exception()

/** Hub hello capability advertising ranked Agent search (`GET /api/v1/sessions?search=…`). */
const val SESSIONS_SEARCH_FEATURE = "sessions_search"

/** Ranked Agent search result across one or more hubs, tracking which hub namespaces answered. */
data class AgentSearchResult(
    val sessions: List<Session> = emptyList(),
    val coveredNamespaces: Set<String?> = emptySet(),
)
