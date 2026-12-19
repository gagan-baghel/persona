package persona.platform.phonetools

import android.content.Context
import persona.core.contracts.HubScope
import persona.core.contracts.api.*
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.*
import kotlinx.coroutines.sync.Semaphore
import persona.platform.phonetools.control.PhoneControlRuntime
import persona.platform.phonetools.control.shell.PrivilegedShellController

/**
 * Owned by the paired hub scope, never by a settings screen or an Activity.
 *
 * Calls are received concurrently: a confirmed write waiting for the user does not stop later calls (reads
 * included) from being accepted and executed. A bounded [Semaphore] caps how many calls are in flight so a
 * flood of calls still applies back-pressure to the transport queue. A confirmed write whose local execution
 * has started is no longer killed by the enabled / permission / visibility watcher: it must produce a definite
 * result or failure, which is then delivered via [PhoneToolResultOutbox] if the socket cannot take it.
 *
 * Registration follows iOS and the hub's contract: `register_phone` replaces this device's tool table on the hub, so
 * the runtime announces every enabled, permitted tool for as long as the socket lives and never shrinks the list
 * because Persona left the screen. A foreground-only tool called then is refused with "open Persona, then retry".
 * Only [close] (unpairing, automation) clears the table.
 *
 * Foreground has two parts: the app's activities ([setForeground]) and the digital assistant overlay
 * ([setOverlayForeground]). Either lets foreground-only tools run; only the activities host the in-app confirmation
 * dialog, so [PhoneConfirmations] follows them alone and an overlay over another app still gets the notification card.
 */
class PhoneToolsRuntime(
    context: Context, hubScope: HubScope, private val deviceId: String,
    private val connection: HubConnection, private val transport: PhoneToolsTransport,
    parentScope: CoroutineScope, private val simulator: Boolean = false,
    private val automation: Boolean = false,
    /** What the hub and settings call this phone (register_phone device_name): "manufacturer model", as the old app sent. */
    private val deviceName: String = listOf(android.os.Build.MANUFACTURER, android.os.Build.MODEL)
        .filter { it.isNotBlank() }.joinToString(" ").ifBlank { "Android" },
    /** Test seam: replaces the platform backend so the runtime's concurrency can be exercised without Android
     * system providers. Defaults to the real `AndroidPhoneTools.execute`. */
    executeOverride: (suspend (String, kotlinx.serialization.json.JsonObject) -> PhoneToolResult)? = null,
    prepareConfirmationOverride: (suspend (String, kotlinx.serialization.json.JsonObject) -> PhonePreparedConfirmation)? = null,
    /** The pairing's device relay transport; remote screen control registers `phone_control` on it. */
    relayTransport: DeviceRelayTransport? = null,
    /** Called with true while a remote screen control task needs the hub connection kept alive, false after. */
    onControlKeepAliveChanged: (Boolean) -> Unit = {},
    /** Optional privileged shell controller injected by the app; dormant until explicitly gated on. */
    privilegedShell: PrivilegedShellController = PrivilegedShellController.NoOp,
) : AutoCloseable {
    private val job = SupervisorJob(parentScope.coroutineContext[Job])
    private val scope = CoroutineScope(parentScope.coroutineContext + job + Dispatchers.Main.immediate)
    val settings = PhoneToolSettings(context.applicationContext, hubScope, scope)
    val permissions = PhonePermissions(context.applicationContext)
    val confirmations = PhoneConfirmations(context.applicationContext)
    /** Remote screen control (Settings › Connectors › This phone › Remote control); off by default. */
    val control = PhoneControlRuntime(
        context = context.applicationContext,
        deviceId = deviceId,
        settings = settings,
        connection = connection,
        transport = relayTransport,
        parentScope = scope,
        automation = automation,
        deviceName = deviceName,
        onKeepAliveLeaseChanged = onControlKeepAliveChanged,
        privilegedShell = privilegedShell,
    )
    /** An activity of the app is started (process lifecycle at least STARTED). */
    private val activityForeground = MutableStateFlow(false)
    /** The digital assistant overlay is open over an unlocked screen. */
    private val overlayForeground = MutableStateFlow(false)
    private val resident = MutableStateFlow(false)
    private val permissionRevision = MutableStateFlow(0)
    /** What foreground-only tools need: the user can see Persona, in the app or in the assistant overlay. */
    private fun interactiveForeground() = activityForeground.value || overlayForeground.value
    private val interactive = combine(activityForeground, overlayForeground) { activity, overlay -> activity || overlay }
    private val backend = AndroidPhoneTools(context, ::interactiveForeground)
    private val outbox = PhoneToolResultOutbox()
    private val inFlight = Semaphore(MAX_IN_FLIGHT)
    private fun available() = !automation && connection.currentHello.value != null
    val registry = PhoneToolRegistry({ settings.enabled.value }, ::available, ::interactiveForeground, permissions::allowed,
        confirmations::confirm, executeOverride ?: backend::execute, prepareConfirmationOverride ?: backend::prepareConfirmation)

    init {
        require(deviceId.isNotBlank())
        scope.launch {
            connection.currentHello.collectLatest { hello ->
                transport.discardPending()
                // No socket: nothing can be sent, and the hub keeps the table it has. An empty list here would delete
                // the user's tools whenever the connection blinks.
                if (hello == null) return@collectLatest
                // Reconnected: results held while the socket was down go out first, in their original order.
                // The hub matches them by call_id whatever connection they arrive on and decides whether it
                // still waits; nothing here re-executes a tool.
                outbox.flush { callId, result -> transport.result(callId, result) }
                coroutineScope {
                    launch {
                        // What the hub confirmed on this socket. Only an accepted send counts, so a list whose
                        // attempts all failed is sent again on the next trigger (a permission refresh, a foreground
                        // change, the connection state) instead of being remembered as sent.
                        var confirmed: List<PhoneToolSpec>? = null
                        val triggers = combine(activityForeground, overlayForeground, resident, permissionRevision, connection.state) {
                                _, _, _, _, _ -> Unit
                        }
                        // settings.stored emits only after DataStore read the file: no empty list before that.
                        combine(settings.stored, triggers) { sources, _ -> registry.enabledSpecs(sources) }
                            .collectLatest { specs ->
                                if (specs == confirmed) return@collectLatest
                                if (registerWithRetry(specs)) confirmed = specs
                            }
                    }
                    transport.calls.collect { call ->
                        // Acquire the permit *inside* the collector, before launching: the transport channel
                        // and the semaphore together bound how many calls are in flight, so a flood backs up
                        // into the channel (which then refuses new calls) instead of spawning unbounded
                        // waiting coroutines. collectLatest cancels this acquire when the connection drops,
                        // so a call that never started is discarded rather than surviving into the next
                        // socket. Calls that already acquired a permit and launched live on the pairing
                        // scope and keep running across a transient reconnect.
                        inFlight.acquire()
                        scope.launch {
                            try {
                                coroutineScope {
                                    val execution = async { registry.call(call) }
                                    val watcher = launch {
                                        combine(interactive, resident, settings.enabled, permissionRevision, registry.writesInFlight) {
                                                visible, _, _, _, writes -> visible to writes
                                        }.collect { (visible, writes) ->
                                            // A confirmed write whose local execute has started must finish on
                                            // its own; the result may end up uncertain but it is never silently
                                            // abandoned. Pairing close still cancels through the parent job.
                                            if (call.callId in writes) return@collect
                                            val tool = PhoneToolCatalog.all.firstOrNull { it.spec.name == call.name }
                                            if (!available() || tool != null &&
                                                (tool.source !in settings.enabled.value || !permissions.allowed(call.name, tool.source) || tool.foregroundOnly && !visible)) {
                                                execution.cancel()
                                            }
                                        }
                                    }
                                    try {
                                        val result = try { execution.await() }
                                        catch (cancelled: CancellationException) {
                                            currentCoroutineContext().ensureActive()
                                            PhoneToolText.interrupted()
                                        }
                                        // Send now if the socket can take it; otherwise hold only the result
                                        // (never the call) for a later flush on reconnect.
                                        outbox.send(call.callId, result) { transport.result(call.callId, result) }
                                    } finally { watcher.cancel() }
                                }
                            } finally {
                                inFlight.release()
                            }
                        }
                    }
                }
            }
        }
    }
    /**
     * Feed application (activity) foreground state, not the visibility of the settings destination. Confirmations
     * follow this alone: only the app's activities show the in-app confirmation dialog.
     */
    fun setForeground(value: Boolean) { activityForeground.value = value; confirmations.setForeground(value); refreshPermissions() }
    /**
     * Feed whether the digital assistant overlay is open over an unlocked screen. Foreground-only tools may run, but
     * confirmations keep going to a notification: the overlay does not host the confirmation dialog.
     */
    fun setOverlayForeground(value: Boolean) { overlayForeground.value = value; refreshPermissions() }
    /** True only while the shared foreground service is actually keeping this connection alive. */
    fun setResidentConnection(value: Boolean) { resident.value = value; control.setResidentConnection(value) }
    fun refreshPermissions() { permissionRevision.value += 1; control.refreshPermissions() }
    override fun close() {
        control.close()
        transport.register(deviceId, deviceName, simulator, emptyList())
        confirmations.close(); outbox.close(); job.cancel(); transport.discardPending()
    }

    /** Sends [specs] with bounded backoff; true once a send was accepted. */
    private suspend fun registerWithRetry(specs: List<PhoneToolSpec>): Boolean {
        if (transport.register(deviceId, deviceName, simulator, specs)) return true
        for (backoffMs in REGISTER_RETRY_BACKOFF_MILLIS) {
            delay(backoffMs)
            if (transport.register(deviceId, deviceName, simulator, specs)) return true
        }
        return false
    }

    private companion object {
        const val MAX_IN_FLIGHT = 8
        val REGISTER_RETRY_BACKOFF_MILLIS = longArrayOf(250L, 500L, 1_000L)
    }
}
