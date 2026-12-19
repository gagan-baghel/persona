package persona.core.contracts.api

import persona.core.contracts.Hello
import persona.core.contracts.generated.CountsView
import persona.core.contracts.ServerEvent
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put

enum class ConnectionState {
    Online,
    Connecting,
    Updating,
    WaitingForNetwork,
    NeedsLocalNetworkPermission,
    CertificateMismatch,
    Revoked,
    AppTooOld,
    HubTooOld,
}

/** Local authenticated socket identity, distinct even when two hellos have equal payloads. */
data class SocketHello(val generation: Long, val hello: Hello)
private val noCurrentHello = MutableStateFlow<SocketHello?>(null).asStateFlow()
private val okCompatibility = MutableStateFlow(HubCompat.Ok).asStateFlow()

interface HubConnection {
    val state: StateFlow<ConnectionState>

    /** Compatibility verdict from the hub's admission check or hello; retained after an incompatibility disconnect. */
    val compatibility: StateFlow<HubCompat> get() = okCompatibility

    /** Everything the hub pushes over the WebSocket, decoded. Hot: a late collector misses earlier events. */
    val events: SharedFlow<ServerEvent>

    /**
     * Whether the socket now open resumed the hub's broadcast stream (#1574): the hub replayed everything this client
     * missed while it was away, so what reacts to coming back Online need not refetch. False before a hello, and for
     * hubs that do not resume.
     */
    val resumed: Boolean get() = false

    /**
     * The hello the selected hub sent when this connection last opened (its build, protocol, the app build it needs),
     * kept for pages built after it went by on [events]. Null before any, and for connections that do not keep it.
     */
    val lastHello: Hello? get() = null

    /** Current identity-checked socket hello; null immediately on loss/reconnect, even during the UI's Online grace. */
    val currentHello: StateFlow<SocketHello?> get() = noCurrentHello

    /**
     * Latest canonical counts views relayed before a subscriber attached to [events] (docs/protocol/counts.md),
     * keyed by manager id. Empty for connections that do not retain them or before any arrive.
     */
    val latestCountsViews: Map<String, CountsView> get() = emptyMap()

    fun reconnect()

    /**
     * Each open hub group's own state and recovery actions, for callers that must act per group (#5311): [reconnect]
     * restarts every group while [state] is only the selected one's. A single connection is its own only group.
     */
    val groupLinks: List<GroupLink> get() = listOf(GroupLink(state, ::reconnect))

    /** Sends one client message (subscribe, seen, register_phone…) over the open WebSocket; false when not connected. */
    fun send(message: JsonObject): Boolean

    fun acknowledgeNotify(deliveryId: String): Boolean = send(buildJsonObject {
        put("type", "notify_ack")
        put("delivery_id", deliveryId)
    })
}

/**
 * One hub group as [HubConnection.groupLinks] shows it. [wake] validates an open socket with its bounded ping/pong
 * recovery; the two-argument constructor keeps a basic connection's wake equivalent to reconnecting it.
 */
class GroupLink(val state: StateFlow<ConnectionState>, val reconnect: () -> Unit, val wake: () -> Unit) {
    constructor(state: StateFlow<ConnectionState>, reconnect: () -> Unit) : this(state, reconnect, reconnect)
}
