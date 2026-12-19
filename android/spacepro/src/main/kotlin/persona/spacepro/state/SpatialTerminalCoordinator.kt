package persona.spacepro.state

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import persona.core.contracts.Hello
import persona.core.contracts.HubScope
import persona.core.contracts.SessionKey
import persona.core.contracts.TerminalControlEvent
import persona.core.contracts.TerminalEvent
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.SocketHello
import persona.core.contracts.api.TerminalSize
import persona.core.contracts.api.TerminalTransport
import persona.core.contracts.api.isPaneAddress
import persona.core.terminal.ScrollbackGrid
import persona.core.terminal.TerminalGrid
import persona.core.terminal.TerminalKeyBytes

/**
 * Coordinates VT scrollback grids, multi-panel terminal viewport arbitration, ordered terminal keystroke delivery,
 * Demo terminal input simulation, and live terminal frame application.
 *
 * Lock ordering invariant: callers may hold [hubStorageLock] and then acquire [terminalGridsLock],
 * NEVER the reverse (`hubStorageLock -> terminalGridsLock`).
 */
internal class SpatialTerminalCoordinator(
    private val hubStorageLock: Any,
    private val terminalGridsLock: Any,
    private val state: MutableStateFlow<SpatialUiState>,
    private val defaultScope: CoroutineScope,
    private val currentGenLocked: () -> Long,
    private val activeScopeLocked: () -> CoroutineScope?,
    private val activeHubScopeLocked: () -> HubScope?,
    private val activeTerminalTransportLocked: () -> TerminalTransport?,
    private val hasLiveConnectionLocked: () -> Boolean = { false },
    private val activeHelloLocked: () -> SocketHello? = { null },
    private val activeSocketGenLocked: () -> Long? = { activeHelloLocked()?.generation },
    private val sendBarrierPingLocked: (String) -> Boolean = { false },
    private val isTerminalInUseLocked: (SpatialUiState, SessionKey) -> Boolean,
    private val isTerminalTrackedLocked: (SessionKey) -> Boolean,
    private val markTerminalTrackedLocked: (SessionKey) -> Unit,
    private val subscribeTerminalIfStillTracked: (Long, TerminalTransport, SessionKey) -> Boolean,
    private val stubGenerationLocked: (SessionKey) -> Long = { 0L },
) {
    private val terminalGrids = mutableMapOf<SessionKey, ScrollbackGrid>()
    private val terminalViewports = mutableMapOf<SessionKey, TerminalSize>()
    private val terminalControlStates = mutableMapOf<SessionKey, SpatialTerminalControlState>()
    private val terminalControlErrors = mutableMapOf<SessionKey, String?>()
    private val controlSocketGenBySession = mutableMapOf<SessionKey, Long>()
    private val controlWantedBySession = mutableMapOf<SessionKey, Boolean>()
    private data class PendingBarrier(val id: String, val socketGen: Long)

    private val subscribedSocketGenBySession = mutableMapOf<SessionKey, Long>()
    private val previewSeqBySession = mutableMapOf<SessionKey, Long>()
    private val pendingUnsubscribeBarrierBySession = mutableMapOf<SessionKey, PendingBarrier>()
    private val streamEndRecoverySocketGenBySession = mutableMapOf<SessionKey, Long>()
    private val streamEndedPermanentSocketGenBySession = mutableMapOf<SessionKey, Long>()
    private var barrierSeq: Long = 0L
    private var eventStreamSocketGen: Long? = null
    private val screenPollJobs = mutableMapOf<SessionKey, Job>()
    private val terminalViewportArbiter = TerminalViewportArbiter()
    private val demoTerminalLines = mutableMapOf<SessionKey, String>()
    /** Monotonic per-session preview generation (guarded by [hubStorageLock]) to fence stale preview reads on stub conversion. */
    private val previewGenerationBySession = mutableMapOf<SessionKey, Long>()

    private fun isReadOnlyStubLocked(sessionKey: SessionKey): Boolean =
        SpatialSwarmBoardModel.isReadOnlySwarmStub(state.value.sessions.firstOrNull { it.key == sessionKey })

    /**
     * Invalidates in-flight terminal preview reads and removes cached terminal state when [sessionKey]
     * is created or upgraded into a read-only Swarm worker stub. Caller MUST hold [hubStorageLock].
     */
    fun invalidateReadOnlyStubLocked(sessionKey: SessionKey) {
        previewGenerationBySession[sessionKey] = (previewGenerationBySession[sessionKey] ?: 0L) + 1L
        synchronized(terminalGridsLock) {
            val _ = terminalGrids.remove(sessionKey)
            val _ = demoTerminalLines.remove(sessionKey)
            clearTerminalControlLocked(sessionKey)
        }
        state.update { current ->
            if (sessionKey !in current.terminalSnapshots) current
            else current.copy(terminalSnapshots = current.terminalSnapshots - sessionKey)
        }
    }

    companion object {
        const val NOTICE_TERMINAL_INPUT_DISCONNECTED = "terminal_input_disconnected"
        private const val UNSUPPORTED_SCREEN_POLL_MS = 1_000L
    }

    /** One terminal key request, queued so keystrokes reach the hub in the order they were typed. */
    private class TerminalKeySend(
        val transport: TerminalTransport,
        val hubScope: HubScope?,
        val sessionKey: SessionKey,
        val stubGen: Long,
        val keys: List<String>,
        val text: String,
    )

    private val terminalKeyQueue = Channel<TerminalKeySend>(Channel.UNLIMITED)

    init {
        defaultScope.launch { drainTerminalKeys() }
    }

    /** Clears all VT grids, viewport state, control state, pollers, and demo lines. Caller MUST hold [hubStorageLock] and [terminalGridsLock]. */
    fun clearGridsLocked() {
        terminalGrids.clear()
        terminalViewports.clear()
        terminalControlStates.clear()
        terminalControlErrors.clear()
        controlSocketGenBySession.clear()
        controlWantedBySession.clear()
        subscribedSocketGenBySession.clear()
        previewSeqBySession.clear()
        pendingUnsubscribeBarrierBySession.clear()
        streamEndRecoverySocketGenBySession.clear()
        streamEndedPermanentSocketGenBySession.clear()
        eventStreamSocketGen = null
        screenPollJobs.values.forEach { it.cancel() }
        screenPollJobs.clear()
        terminalViewportArbiter.clear()
        demoTerminalLines.clear()
        previewGenerationBySession.clear()
    }

    /**
     * Records that the FIFO `connection.events` collector has consumed [hello]. Matching by exact object
     * identity against `OkHttpHubConnection.currentHello` proves all prior-socket queued events have drained
     * and every subsequent event on `events` belongs to `currentHello.generation`.
     */
    fun onEventStreamHello(hello: Hello, expectedHubGen: Long? = null) {
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val activeHello = activeHelloLocked()
            synchronized(terminalGridsLock) {
                if (activeHello != null && activeHello.hello === hello) {
                    eventStreamSocketGen = activeHello.generation
                }
            }
        }
    }

    internal fun setEventStreamSocketGenForTest(gen: Long?) {
        synchronized(hubStorageLock) {
            synchronized(terminalGridsLock) {
                eventStreamSocketGen = gen
            }
        }
    }

    /**
     * Emits a FIFO WebSocket ping barrier immediately after `terminal_unsubscribe` on the same live socket.
     * Because the hub processes client frames in strict order and both `onAppPing` (`c.sendJSON`) and
     * `terminal_control`/`terminal` (`c.sendTerm`) enqueue onto the same FIFO `c.queue`, every delayed
     * control/frame event from the unsubscribed lifecycle arrives strictly BEFORE the matching `Pong(id)`,
     * and every event from any subsequent reopen `terminal_subscribe` arrives strictly AFTER `Pong(id)`.
     */
    fun recordUnsubscribeBarrier(sessionKey: SessionKey, expectedHubGen: Long? = null) {
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val liveTerminal = activeTerminalTransportLocked() ?: return
            val sockGen = currentSocketGenLocked(liveTerminal) ?: return
            recordUnsubscribeBarrierLocked(sessionKey, sockGen)
        }
    }

    /** Caller MUST hold [hubStorageLock]. */
    private fun recordUnsubscribeBarrierLocked(sessionKey: SessionKey, sockGen: Long) {
        val id = "spacepro-term-barrier-${++barrierSeq}"
        if (sendBarrierPingLocked(id)) {
            synchronized(terminalGridsLock) {
                pendingUnsubscribeBarrierBySession[sessionKey] = PendingBarrier(id = id, socketGen = sockGen)
            }
        }
    }

    /** Clears any terminal unsubscribe barrier whose matching FIFO `Pong` has now arrived on `connection.events`. */
    fun onEventStreamPong(pongId: String?, expectedHubGen: Long? = null) {
        val cleanId = pongId?.takeIf(String::isNotBlank) ?: return
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            synchronized(terminalGridsLock) {
                val it = pendingUnsubscribeBarrierBySession.entries.iterator()
                while (it.hasNext()) {
                    if (it.next().value.id == cleanId) it.remove()
                }
            }
        }
    }

    /** Caller MUST hold [terminalGridsLock]. */
    private fun hasActiveBarrierLocked(sessionKey: SessionKey, currentSockGen: Long?): Boolean {
        val barrier = pendingUnsubscribeBarrierBySession[sessionKey] ?: return false
        return currentSockGen == null || barrier.socketGen == currentSockGen
    }

    /**
     * Clears tracked control state and downgrades any cached snapshot when a terminal stream is unsubscribed,
     * so reopening the same pane never enables typing prematurely before fresh control negotiation.
     * Caller MUST hold [hubStorageLock] and [terminalGridsLock].
     */
    fun clearTerminalControlLocked(sessionKey: SessionKey) {
        terminalControlStates.remove(sessionKey)
        terminalControlErrors.remove(sessionKey)
        controlSocketGenBySession.remove(sessionKey)
        controlWantedBySession.remove(sessionKey)
        subscribedSocketGenBySession.remove(sessionKey)
        streamEndRecoverySocketGenBySession.remove(sessionKey)
        streamEndedPermanentSocketGenBySession.remove(sessionKey)
        previewSeqBySession[sessionKey] = (previewSeqBySession[sessionKey] ?: 0L) + 1L
        screenPollJobs.remove(sessionKey)?.cancel()
        state.update { current ->
            val prev = current.terminalSnapshots[sessionKey] ?: return@update current
            current.copy(
                terminalSnapshots = current.terminalSnapshots + (
                    sessionKey to prev.copy(
                        isLive = false,
                        controlState = SpatialTerminalControlState.Unknown,
                        controlError = null,
                    )
                ),
            )
        }
    }

    /**
     * Resets active socket control grants when a WebSocket actually drops (`currentHello == null`) or
     * begins a fresh socket (`onReady`). Preserves:
     * - `controlWantedBySession = false` (after `busy`/`taken`/`unsupported`) so reconnects never silently steal control back.
     * - Sessions already subscribed on [preserveSocketGen] (e.g., opened on Socket 2 before `onReady` ran),
     *   avoiding duplicate same-controller subscribes that strand `Active` grants in `Starting`.
     */
    fun onSocketReconnectReset(
        expectedHubGen: Long? = null,
        onlyIfDisconnected: Boolean = false,
        preserveSocketGen: Long? = null,
    ) {
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            // If an async `currentHello == null` emission arrives AFTER Socket 2 already completed Hello + onReady,
            // do NOT wipe Socket 2's fresh subscriptions or grants.
            if (onlyIfDisconnected && hasLiveConnectionLocked() && activeSocketGenLocked() != null) return
            val resetKeys = mutableSetOf<SessionKey>()
            synchronized(terminalGridsLock) {
                if (preserveSocketGen == null || eventStreamSocketGen != preserveSocketGen) {
                    eventStreamSocketGen = null
                }
                // Evict any unsubscribe barrier or stream-end recovery entry belonging to a different (dead) socket
                // generation, while preserving entries bound to preserveSocketGen (e.g. a delayed onReady on Socket 2).
                val barrierIter = pendingUnsubscribeBarrierBySession.entries.iterator()
                while (barrierIter.hasNext()) {
                    val entry = barrierIter.next()
                    if (preserveSocketGen == null || entry.value.socketGen != preserveSocketGen) {
                        barrierIter.remove()
                    }
                }
                val recoveryIter = streamEndRecoverySocketGenBySession.entries.iterator()
                while (recoveryIter.hasNext()) {
                    val entry = recoveryIter.next()
                    if (preserveSocketGen == null || entry.value != preserveSocketGen) {
                        recoveryIter.remove()
                    }
                }
                val permIter = streamEndedPermanentSocketGenBySession.entries.iterator()
                while (permIter.hasNext()) {
                    val entry = permIter.next()
                    if (preserveSocketGen == null || entry.value != preserveSocketGen) {
                        permIter.remove()
                    }
                }
                val allKeys = (
                    terminalControlStates.keys +
                        subscribedSocketGenBySession.keys +
                        controlSocketGenBySession.keys +
                        previewSeqBySession.keys +
                        streamEndedPermanentSocketGenBySession.keys
                    ).toList()
                for (key in allKeys) {
                    if (preserveSocketGen != null && subscribedSocketGenBySession[key] == preserveSocketGen) {
                        continue
                    }
                    subscribedSocketGenBySession.remove(key)
                    controlSocketGenBySession.remove(key)
                    previewSeqBySession[key] = (previewSeqBySession[key] ?: 0L) + 1L
                    screenPollJobs.remove(key)?.cancel()
                    val cur = terminalControlStates[key]
                    if (cur == SpatialTerminalControlState.Active || cur == SpatialTerminalControlState.Starting) {
                        terminalControlStates[key] = SpatialTerminalControlState.Unknown
                        terminalControlErrors.remove(key)
                        resetKeys += key
                    }
                }
            }
            if (resetKeys.isNotEmpty()) {
                state.update { current ->
                    var updated = current.terminalSnapshots
                    for (key in resetKeys) {
                        val prev = updated[key] ?: continue
                        updated = updated + (
                            key to prev.copy(
                                isLive = false,
                                controlState = SpatialTerminalControlState.Unknown,
                                controlError = null,
                            )
                        )
                    }
                    current.copy(terminalSnapshots = updated)
                }
            }
        }
    }

    /** Current terminal viewport for [sessionKey]; caller MUST hold [terminalGridsLock]. */
    private fun terminalSizeForLocked(sessionKey: SessionKey): TerminalSize =
        terminalViewports[sessionKey] ?: TerminalGeometry.defaultSize

    private suspend fun drainTerminalKeys() {
        for (send in terminalKeyQueue) {
            val active = synchronized(hubStorageLock) {
                activeHubScopeLocked() === send.hubScope &&
                    activeTerminalTransportLocked() === send.transport &&
                    stubGenerationLocked(send.sessionKey) == send.stubGen &&
                    !isReadOnlyStubLocked(send.sessionKey)
            }
            if (!active) continue
            val failed = runCatching {
                send.transport.keys(send.sessionKey, send.keys, send.text)
            }.exceptionOrNull() ?: continue
            if (failed is CancellationException) {
                currentCoroutineContext().ensureActive()
                continue
            }
            synchronized(hubStorageLock) {
                if (activeHubScopeLocked() === send.hubScope && activeTerminalTransportLocked() === send.transport) {
                    state.update { it.copy(bannerNotice = SpatialErrorFormatting.formatUserFacingError(failed, it.selectedLanguageTag)) }
                }
            }
        }
    }

    /**
     * Authoritative current socket generation for [terminal]:
     * - On a real [persona.core.hub.OkHttpHubConnection], returns `currentHello.value?.generation` (non-null for the
     *   exact live socket even during temporary slow-ping `Connecting` or HTTP-hydration `Updating`, and immediately
     *   `null` the instant the socket drops even while `state` remains `Online` during the reconnect grace period).
     * - On test fakes without an [persona.core.hub.OkHttpHubConnection], falls back to `terminal.connection.value == Online`.
     * Caller MUST hold [hubStorageLock].
     */
    private fun currentSocketGenLocked(terminal: TerminalTransport): Long? =
        if (hasLiveConnectionLocked()) {
            activeSocketGenLocked()
        } else {
            if (terminal.connection.value == ConnectionState.Online) 0L else null
        }

    /**
     * Sends terminal keys/text and returns `true` only when accepted for delivery.
     * Standalone `pane:` terminals require an active server control grant (`TerminalControlEvent(state = "active")`)
     * bound to the exact current live socket generation (`currentHello.value?.generation`), and deliver synchronously
     * via `terminal_input`, returning `false` without losing user input if rejected or disconnected.
     */
    fun sendTerminalKeys(
        sessionKey: SessionKey,
        keys: List<String>,
        text: String = "",
        expectedHubGen: Long? = null,
    ): Boolean {
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return false
            if (isReadOnlyStubLocked(sessionKey)) {
                return false
            }
            val stubGen = stubGenerationLocked(sessionKey)
            activeTerminalTransportLocked()?.let { terminal ->
                if (sessionKey.isPaneAddress) {
                    val encoded = buildString {
                        if (text.isNotEmpty()) append(TerminalKeyBytes.text(text))
                        keys.forEach { keyName -> TerminalKeyBytes.encode(keyName)?.let(::append) }
                    }
                    if (encoded.isEmpty()) return false
                    val initialHello = activeHelloLocked()
                    val currentSockGen = currentSocketGenLocked(terminal)
                    val (hasControl, grantedSockGen, size) = synchronized(terminalGridsLock) {
                        Triple(
                            terminalControlStates[sessionKey] == SpatialTerminalControlState.Active,
                            controlSocketGenBySession[sessionKey],
                            terminalSizeForLocked(sessionKey),
                        )
                    }
                    if (!hasControl) return false
                    // Verify grant belongs to the exact current live socket BEFORE and IMMEDIATELY AFTER enqueueing
                    // `terminal_input` (OkHttpHubConnection.send reads `socket` lock-free while clearing `currentHello`
                    // monotonically before swapping sockets, so any concurrent socket swap invalidates the post-check
                    // and keeps the user's command input intact rather than clearing it on an ungranted replacement socket).
                    val socketMatchesBefore = currentSockGen != null && grantedSockGen == currentSockGen
                    val enqueued = if (socketMatchesBefore) {
                        runCatching { terminal.input(sessionKey, encoded, size) }.getOrDefault(false)
                    } else {
                        false
                    }
                    val postHello = activeHelloLocked()
                    val postSockGen = currentSocketGenLocked(terminal)
                    val socketMatchesAfter = postSockGen != null &&
                        grantedSockGen == postSockGen &&
                        (initialHello == null || postHello === initialHello)
                    val sent = enqueued && socketMatchesAfter
                    if (!sent) {
                        val effectiveSockGen = postSockGen ?: currentSockGen
                        val nextControl = synchronized(terminalGridsLock) {
                            val subscribedOnThisSocket = effectiveSockGen != null &&
                                subscribedSocketGenBySession[sessionKey] == effectiveSockGen
                            if ((!socketMatchesBefore || !socketMatchesAfter) && subscribedOnThisSocket) {
                                // Stale prior-socket grant while already re-subscribed on effectiveSockGen:
                                // downgrade to Starting without wiping the fresh socket's subscription record.
                                terminalControlStates[sessionKey] = SpatialTerminalControlState.Starting
                                terminalControlErrors.remove(sessionKey)
                                controlSocketGenBySession.remove(sessionKey)
                                SpatialTerminalControlState.Starting
                            } else {
                                terminalControlStates[sessionKey] = SpatialTerminalControlState.Unknown
                                terminalControlErrors.remove(sessionKey)
                                controlSocketGenBySession.remove(sessionKey)
                                subscribedSocketGenBySession.remove(sessionKey)
                                SpatialTerminalControlState.Unknown
                            }
                        }
                        state.update { current ->
                            val prev = current.terminalSnapshots[sessionKey]
                            val nextSnapshots = if (prev != null) {
                                current.terminalSnapshots + (
                                    sessionKey to prev.copy(
                                        isLive = false,
                                        controlState = nextControl,
                                        controlError = null,
                                    )
                                )
                            } else {
                                current.terminalSnapshots
                            }
                            current.copy(
                                terminalSnapshots = nextSnapshots,
                                bannerNotice = NOTICE_TERMINAL_INPUT_DISCONNECTED,
                            )
                        }
                        return false
                    }
                    return true
                }
                val _ = terminalKeyQueue.trySend(
                    TerminalKeySend(terminal, activeHubScopeLocked(), sessionKey, stubGen, keys, text),
                )
                return true
            }
            if (state.value.workspaceMode != WorkspaceMode.Demo) return false
            // Demo Mode: typed text joins the current prompt line and Enter submits it (herdr/orca key names).
            val snapshot = synchronized(terminalGridsLock) {
                val input = DemoTerminalInput.apply(demoTerminalLines[sessionKey].orEmpty(), keys, text)
                demoTerminalLines[sessionKey] = input.line
                if (input.bytes.isEmpty()) return true
                val grid = terminalGrids.getOrPut(sessionKey) { createDemoTerminalGrid(sessionKey) }
                val size = terminalSizeForLocked(sessionKey)
                grid.apply(full = false, cols = size.cols, rows = size.rows, bytes = input.bytes.toByteArray(), keep = true)
                buildTerminalSnapshotLocked(grid, isLive = false, controlState = SpatialTerminalControlState.Active)
            }
            publishTerminalSnapshot(sessionKey, snapshot)
            return true
        }
    }

    /**
     * Explicitly requests control takeover for a currently tracked live terminal held by another client (`takeover = true`).
     * Rejects stale callbacks for untracked/closed panes or ineligible control states (`Active`, `Starting`, `Unsupported`).
     */
    fun takeOverTerminal(sessionKey: SessionKey, expectedHubGen: Long? = null): Boolean {
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return false
            if (isReadOnlyStubLocked(sessionKey)) return false
            val terminal = activeTerminalTransportLocked() ?: return false
            val eligible = synchronized(terminalGridsLock) {
                if (!isTerminalTrackedLocked(sessionKey)) return@synchronized false
                val cur = terminalControlStates[sessionKey]
                cur == SpatialTerminalControlState.Busy || cur == SpatialTerminalControlState.TakenOver
            }
            if (!eligible) return false
            val sent = subscribeAtCurrentSize(terminal, sessionKey, takeover = true, isReconnect = false)
            if (sent) {
                state.update { current ->
                    val prev = current.terminalSnapshots[sessionKey] ?: TerminalSnapshot()
                    current.copy(
                        terminalSnapshots = current.terminalSnapshots + (
                            sessionKey to prev.copy(
                                isLive = if (sessionKey.isPaneAddress) false else prev.isLive,
                                controlState = SpatialTerminalControlState.Starting,
                                controlError = null,
                            )
                        ),
                    )
                }
            }
            return sent
        }
    }

    fun setTerminalViewport(
        sessionKey: SessionKey,
        role: TerminalPanelRole,
        size: TerminalSize,
        expectedHubGen: Long? = null,
    ) = updateTerminalViewport(sessionKey, expectedHubGen = expectedHubGen) {
        terminalViewportArbiter.report(sessionKey, role, size)
    }

    fun releaseTerminalViewport(
        sessionKey: SessionKey,
        role: TerminalPanelRole,
        expectedHubGen: Long? = null,
    ) = updateTerminalViewport(sessionKey, expectedHubGen = expectedHubGen) {
        terminalViewportArbiter.release(sessionKey, role)
    }

    private inline fun updateTerminalViewport(
        sessionKey: SessionKey,
        expectedHubGen: Long? = null,
        change: () -> TerminalViewportArbiter.Outcome,
    ) {
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            synchronized(terminalGridsLock) {
                val outcome = change()
                val size = outcome.effective ?: return
                if (!outcome.isDriver && !outcome.changed) return
                val previous = terminalViewports.put(sessionKey, size)
                val current = state.value.terminalSnapshots[sessionKey]
                val needsResize = TerminalGeometry.shouldResize(current, size)
                val liveTerminal = activeTerminalTransportLocked()
                val isReadOnlyStub = SpatialSwarmBoardModel.isReadOnlySwarmStub(
                    state.value.sessions.firstOrNull { it.key == sessionKey },
                )
                if (liveTerminal != null) {
                    // input enqueues a WebSocket frame. Order it with ownership changes even when the last
                    // inbound frame still matches the new owner and an earlier resize is in flight.
                    val canResizeLive = !sessionKey.isPaneAddress ||
                        terminalControlStates[sessionKey] == SpatialTerminalControlState.Active
                    if (!isReadOnlyStub && isTerminalTrackedLocked(sessionKey) && canResizeLive && (previous != size || needsResize)) {
                        liveTerminal.input(sessionKey, "", size)
                    }
                } else if (!isReadOnlyStub && state.value.workspaceMode == WorkspaceMode.Demo && current != null && needsResize) {
                    val grid = createDemoTerminalGrid(sessionKey, size)
                    terminalGrids[sessionKey] = grid
                    val _ = demoTerminalLines.remove(sessionKey)
                    publishTerminalSnapshot(
                        sessionKey,
                        buildTerminalSnapshotLocked(grid, isLive = false, controlState = SpatialTerminalControlState.Active),
                    )
                }
            }
        }
    }

    /**
     * Whether [sessionKey] is already subscribed on the current live WebSocket (or exhausted its bounded
     * stream-end recovery on this socket and must not be auto-resubscribed by routine snapshot refreshes).
     */
    fun isSubscribedOnCurrentSocket(sessionKey: SessionKey): Boolean = synchronized(hubStorageLock) {
        val terminal = activeTerminalTransportLocked() ?: return false
        val sockGen = currentSocketGenLocked(terminal) ?: return false
        synchronized(terminalGridsLock) {
            subscribedSocketGenBySession[sessionKey] == sockGen ||
                streamEndedPermanentSocketGenBySession[sessionKey] == sockGen
        }
    }

    /**
     * Enqueues `terminal_subscribe` with control-respecting semantics:
     * - When [skipIfAlreadySubscribedOnCurrentSocket] is true and [sessionKey] is already subscribed on the exact
     *   current socket generation, returns `true` without sending a duplicate `terminal_subscribe` (preventing
     *   same-controller replay without a fresh `active` control event).
     * - When control is not wanted (`controlWantedBySession[key] == false`, e.g. after `busy`/`taken`/`unsupported`),
     *   subscribes watch-only (`size = null`) so it NEVER silently steals control back.
     * - Reconnects (`isReconnect = true`) and explicit takeovers NEVER carry over a stale `Active` grant from a
     *   prior socket; they always wait in `Starting` until the current socket delivers `TerminalControlEvent("active")`.
     */
    fun subscribeAtCurrentSize(
        transport: TerminalTransport,
        sessionKey: SessionKey,
        takeover: Boolean = false,
        isReconnect: Boolean = false,
        skipIfAlreadySubscribedOnCurrentSocket: Boolean = false,
    ): Boolean {
        val sent: Boolean
        val transitionedToStarting: Boolean
        synchronized(hubStorageLock) {
            if (isReadOnlyStubLocked(sessionKey)) return false
            val currentSockGen = currentSocketGenLocked(transport)
            if (hasLiveConnectionLocked() && currentSockGen == null) return false
            synchronized(terminalGridsLock) {
                if (!isTerminalTrackedLocked(sessionKey)) return false
                if (!takeover && skipIfAlreadySubscribedOnCurrentSocket && currentSockGen != null && (
                        subscribedSocketGenBySession[sessionKey] == currentSockGen ||
                            streamEndedPermanentSocketGenBySession[sessionKey] == currentSockGen
                        )
                ) {
                    return true
                }
                if (takeover) {
                    controlWantedBySession[sessionKey] = true
                    streamEndRecoverySocketGenBySession.remove(sessionKey)
                    streamEndedPermanentSocketGenBySession.remove(sessionKey)
                }
                val wantsControl = controlWantedBySession[sessionKey] != false
                val requestSize = if (wantsControl) terminalSizeForLocked(sessionKey) else null
                sent = transport.subscribe(
                    sessionKey,
                    epoch = null,
                    after = 0,
                    size = requestSize,
                    takeover = takeover,
                )
                val activeGrantMatchesSocket = terminalControlStates[sessionKey] == SpatialTerminalControlState.Active &&
                    (currentSockGen == null || controlSocketGenBySession[sessionKey] == currentSockGen)
                transitionedToStarting = sent && wantsControl && (isReconnect || takeover || !activeGrantMatchesSocket)
                if (sent) {
                    if (currentSockGen != null) {
                        subscribedSocketGenBySession[sessionKey] = currentSockGen
                    } else {
                        subscribedSocketGenBySession.remove(sessionKey)
                    }
                    if (transitionedToStarting) {
                        screenPollJobs.remove(sessionKey)?.cancel()
                        controlSocketGenBySession.remove(sessionKey)
                        terminalControlStates[sessionKey] = SpatialTerminalControlState.Starting
                        terminalControlErrors.remove(sessionKey)
                    }
                }
            }
            if (transitionedToStarting) {
                state.update { current ->
                    val prev = current.terminalSnapshots[sessionKey] ?: return@update current
                    current.copy(
                        terminalSnapshots = current.terminalSnapshots + (
                            sessionKey to prev.copy(
                                isLive = if (sessionKey.isPaneAddress) false else prev.isLive,
                                controlState = SpatialTerminalControlState.Starting,
                                controlError = null,
                            )
                        ),
                    )
                }
            }
        }
        return sent
    }

    fun ensureTerminalPreview(
        sessionKey: SessionKey,
        expectedHubGen: Long? = null,
        requireMountedConsumer: Boolean = false,
    ) {
        val hubGen: Long
        val previewGen: Long
        val stubGen: Long
        val liveTerminal: TerminalTransport?
        val hubScope: HubScope?
        val activeScope: CoroutineScope
        var previewSeq = 0L
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) {
                return
            }
            if (isReadOnlyStubLocked(sessionKey)) {
                return
            }
            hubGen = currentGenLocked()
            previewGen = (previewGenerationBySession[sessionKey] ?: 0L) + 1L
            previewGenerationBySession[sessionKey] = previewGen
            stubGen = stubGenerationLocked(sessionKey)
            liveTerminal = activeTerminalTransportLocked()
            hubScope = activeHubScopeLocked()
            activeScope = activeScopeLocked() ?: defaultScope
            if (liveTerminal != null) {
                val current = state.value
                synchronized(terminalGridsLock) {
                    val terminalExpected = if (requireMountedConsumer) {
                        isTerminalInUseLocked(current, sessionKey)
                    } else {
                        isTerminalInUseLocked(current, sessionKey) ||
                            current.poppedAgentWindowKey == sessionKey
                    }
                    if (!terminalExpected) return
                    markTerminalTrackedLocked(sessionKey)
                    streamEndedPermanentSocketGenBySession.remove(sessionKey)
                    streamEndRecoverySocketGenBySession.remove(sessionKey)
                    previewSeq = (previewSeqBySession[sessionKey] ?: 0L) + 1L
                    previewSeqBySession[sessionKey] = previewSeq
                    if (sessionKey !in controlWantedBySession) {
                        controlWantedBySession[sessionKey] = true
                    }
                }
            }
        }
        if (liveTerminal != null) {
            activeScope.launch {
                val eligibleBeforeFetch = synchronized(hubStorageLock) {
                    currentGenLocked() == hubGen &&
                        activeHubScopeLocked() === hubScope &&
                        previewGenerationBySession[sessionKey] == previewGen &&
                        stubGenerationLocked(sessionKey) == stubGen &&
                        !isReadOnlyStubLocked(sessionKey) &&
                        synchronized(terminalGridsLock) { isTerminalTrackedLocked(sessionKey) }
                }
                if (!eligibleBeforeFetch) return@launch
                runCatching { liveTerminal.screen(sessionKey) }.onFailure { err ->
                    if (err is CancellationException) throw err
                }.onSuccess { screen ->
                    synchronized(hubStorageLock) {
                        if (currentGenLocked() != hubGen ||
                            activeHubScopeLocked() !== hubScope ||
                            previewGenerationBySession[sessionKey] != previewGen ||
                            stubGenerationLocked(sessionKey) != stubGen ||
                            isReadOnlyStubLocked(sessionKey)
                        ) {
                            return@onSuccess
                        }
                        val snapshot = synchronized(terminalGridsLock) {
                            // Drop stale HTTP preview if a live VT frame already arrived, the socket reset,
                            // or the pane was closed/reopened while `/screen` was in flight.
                            if (!isTerminalTrackedLocked(sessionKey) || previewSeqBySession[sessionKey] != previewSeq) {
                                return@onSuccess
                            }
                            val control = terminalControlStates[sessionKey] ?: SpatialTerminalControlState.Starting
                            // Screen reads do NOT grant input control for standalone `pane:` terminals;
                            // `terminal_input` is discarded server-side until `TerminalControlEvent(state = "active")`.
                            val liveNow = if (sessionKey.isPaneAddress) {
                                control == SpatialTerminalControlState.Active
                            } else {
                                true
                            }
                            SpatialTerminalFormatter.projectRows(
                                rows = TerminalGrid.rows(screen.text),
                                isLive = liveNow,
                                controlState = control,
                                controlError = terminalControlErrors[sessionKey],
                            )
                        }
                        publishTerminalSnapshot(sessionKey, snapshot)
                    }
                }
                // If the preview generation changed (e.g., live VT frames arrived, stub conversion occurred, or
                // `onReady` already resubscribed on a newer socket), do NOT send a duplicate subscribe or downgrade Active state.
                val shouldSubscribe = synchronized(hubStorageLock) {
                    if (currentGenLocked() != hubGen ||
                        activeHubScopeLocked() !== hubScope ||
                        previewGenerationBySession[sessionKey] != previewGen ||
                        stubGenerationLocked(sessionKey) != stubGen ||
                        isReadOnlyStubLocked(sessionKey)
                    ) {
                        return@synchronized false
                    }
                    val sockGen = currentSocketGenLocked(liveTerminal)
                    synchronized(terminalGridsLock) {
                        isTerminalTrackedLocked(sessionKey) &&
                            previewSeqBySession[sessionKey] == previewSeq &&
                            (sockGen == null || subscribedSocketGenBySession[sessionKey] != sockGen)
                    }
                }
                if (!shouldSubscribe) return@launch
                val subscribed = subscribeTerminalIfStillTracked(hubGen, liveTerminal, sessionKey)
                if (!subscribed) {
                    synchronized(hubStorageLock) {
                        if (currentGenLocked() != hubGen ||
                            activeHubScopeLocked() !== hubScope ||
                            previewGenerationBySession[sessionKey] != previewGen ||
                            stubGenerationLocked(sessionKey) != stubGen ||
                            isReadOnlyStubLocked(sessionKey)
                        ) {
                            return@launch
                        }
                        val nextControl = synchronized(terminalGridsLock) {
                            if (previewSeqBySession[sessionKey] != previewSeq) return@launch
                            val currentControl = terminalControlStates[sessionKey]
                            if (currentControl == SpatialTerminalControlState.Starting || currentControl == SpatialTerminalControlState.Active) {
                                controlSocketGenBySession.remove(sessionKey)
                                terminalControlStates[sessionKey] = SpatialTerminalControlState.Unknown
                                SpatialTerminalControlState.Unknown
                            } else {
                                currentControl ?: SpatialTerminalControlState.Unknown
                            }
                        }
                        // Keep genuine captured text readable after a stream ends.
                        state.update { current ->
                            val snapshot = current.terminalSnapshots[sessionKey] ?: return@update current
                            current.copy(
                                terminalSnapshots = current.terminalSnapshots + (
                                    sessionKey to snapshot.copy(isLive = false, controlState = nextControl)
                                ),
                            )
                        }
                    }
                }
            }
            return
        }
        synchronized(hubStorageLock) {
            if (currentGenLocked() != hubGen ||
                previewGenerationBySession[sessionKey] != previewGen ||
                isReadOnlyStubLocked(sessionKey) ||
                state.value.workspaceMode != WorkspaceMode.Demo
            ) {
                return
            }
            synchronized(terminalGridsLock) {
                val grid = terminalGrids.getOrPut(sessionKey) { createDemoTerminalGrid(sessionKey) }
                publishTerminalSnapshot(
                    sessionKey,
                    buildTerminalSnapshotLocked(grid, isLive = false, controlState = SpatialTerminalControlState.Active),
                )
            }
        }
    }

    private fun createDemoTerminalGrid(
        sessionKey: SessionKey,
        size: TerminalSize = terminalSizeForLocked(sessionKey),
    ): ScrollbackGrid {
        val session = state.value.sessions.firstOrNull { it.key == sessionKey }
        val title = session?.displayTitle ?: sessionKey.sessionId
        val machine = state.value.machines.firstOrNull { it.id == sessionKey.machineId }?.displayName
            ?: sessionKey.machineId
        val sample = if (sessionKey.isPaneAddress) {
            val paneMode = (state.value.subwindowMode as? SubwindowMode.TerminalPane)
                ?.takeIf { it.paneKey == sessionKey }
            val paneLabel = paneMode?.title?.takeIf(String::isNotBlank)
                ?: if (paneMode?.isHomeSpace == true) "~" else sessionKey.sessionId.removePrefix("pane:")
            buildString {
                append("\u001b[1mStandalone shell\u001b[0m · ").append(machine).append(" · ").append(paneLabel).append("\r\n")
                append("\u001b[90m------------------------------------------------------------\u001b[0m\r\n")
                append("\u001b[32m").append(machine).append(":~ $\u001b[0m pwd\r\n")
                append("/Users/alex/Projects/persona\r\n")
                append("\u001b[32m").append(machine).append(":~ $\u001b[0m ")
            }
        } else {
            buildString {
                append("\u001b[1mpersona-node\u001b[0m · ").append(machine).append(" · ").append(title).append("\r\n")
                append("\u001b[90m------------------------------------------------------------\u001b[0m\r\n")
                append("\u001b[32m$\u001b[0m git status -sb\r\n")
                append("\u001b[36m## main...origin/main\u001b[0m\r\n")
                append("\u001b[32m$\u001b[0m ./gradlew :spacepro:testDebugUnitTest\r\n")
                append("\u001b[1;32mBUILD SUCCESSFUL\u001b[0m in 4s\r\n")
                append("\u001b[33magent>\u001b[0m Waiting for approval in Spatial Subwindow...\r\n")
                append("\u001b[32m$\u001b[0m ")
            }
        }
        return ScrollbackGrid().apply {
            apply(
                full = true,
                cols = size.cols,
                rows = size.rows,
                bytes = sample.toByteArray(),
                keep = false,
            )
        }
    }

    fun applyTerminalControlEvent(event: TerminalControlEvent, expectedHubGen: Long? = null) {
        val key = SessionKey(event.machineId, event.sessionId)
        val nextControl = when (event.state) {
            "active" -> SpatialTerminalControlState.Active
            "busy" -> SpatialTerminalControlState.Busy
            "taken", "lost" -> SpatialTerminalControlState.TakenOver
            "unsupported" -> SpatialTerminalControlState.Unsupported
            else -> SpatialTerminalControlState.Unknown
        }
        val nextError = if (nextControl == SpatialTerminalControlState.Active) {
            null
        } else {
            event.error?.takeIf(String::isNotBlank)
        }
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            if (isReadOnlyStubLocked(key)) return
            val hubGen = currentGenLocked()
            val liveTerminal = activeTerminalTransportLocked()
            val hubScope = activeHubScopeLocked()
            val activeScope = activeScopeLocked() ?: defaultScope
            val currentSockGen = liveTerminal?.let { currentSocketGenLocked(it) }
            synchronized(terminalGridsLock) {
                if (!isTerminalTrackedLocked(key)) return
                if (hasActiveBarrierLocked(key, currentSockGen)) return
                if (liveTerminal != null && hasLiveConnectionLocked()) {
                    // Any event delivered BEFORE the event collector consumes the current socket's Hello frame
                    // came from an earlier socket and MUST NOT authorize or corrupt the new socket's control state.
                    if (currentSockGen == null || eventStreamSocketGen != currentSockGen) {
                        return
                    }
                }
                if (nextControl == SpatialTerminalControlState.Active && liveTerminal != null) {
                    // Active grants MUST match a live subscription already sent on this exact socket generation
                    // (rejects delayed prior-open grants arriving before the new subscribe is sent).
                    if (currentSockGen == null || subscribedSocketGenBySession[key] != currentSockGen) {
                        return
                    }
                    val curState = terminalControlStates[key]
                    if (curState != SpatialTerminalControlState.Starting && curState != SpatialTerminalControlState.Active) {
                        return
                    }
                }
                terminalControlStates[key] = nextControl
                if (nextError != null) terminalControlErrors[key] = nextError else terminalControlErrors.remove(key)
                when (nextControl) {
                    SpatialTerminalControlState.Active -> {
                        controlWantedBySession[key] = true
                        controlSocketGenBySession[key] = currentSockGen ?: 0L
                        screenPollJobs.remove(key)?.cancel()
                    }
                    SpatialTerminalControlState.Busy,
                    SpatialTerminalControlState.TakenOver,
                    SpatialTerminalControlState.Unsupported -> {
                        controlWantedBySession[key] = false
                        controlSocketGenBySession.remove(key)
                    }
                    else -> controlSocketGenBySession.remove(key)
                }
                if (nextControl == SpatialTerminalControlState.Unsupported && liveTerminal != null) {
                    startUnsupportedScreenPollingLocked(key, hubGen, hubScope, liveTerminal, activeScope)
                }
            }
            state.update { current ->
                val prev = current.terminalSnapshots[key] ?: TerminalSnapshot()
                val nextLive = when (nextControl) {
                    SpatialTerminalControlState.Active -> true
                    SpatialTerminalControlState.Busy,
                    SpatialTerminalControlState.TakenOver,
                    SpatialTerminalControlState.Unsupported -> if (key.isPaneAddress) false else prev.isLive
                    else -> prev.isLive
                }
                current.copy(
                    terminalSnapshots = current.terminalSnapshots + (
                        key to prev.copy(
                            isLive = nextLive,
                            controlState = nextControl,
                            controlError = nextError,
                        )
                    ),
                )
            }
        }
    }

    fun applyTerminalEvent(event: TerminalEvent, expectedHubGen: Long? = null) {
        val key = SessionKey(event.machineId, event.sessionId)
        if (event.streamEnded) {
            synchronized(hubStorageLock) {
                if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
                if (isReadOnlyStubLocked(key)) return
                val hubGen = currentGenLocked()
                val liveTerminal = activeTerminalTransportLocked()
                val hubScope = activeHubScopeLocked()
                val activeScope = activeScopeLocked() ?: defaultScope
                val currentSockGen = liveTerminal?.let { currentSocketGenLocked(it) }
                val requiresTracking = expectedHubGen != null || liveTerminal != null
                var triggerSingleStreamEndRecovery = false
                val nextControl = synchronized(terminalGridsLock) {
                    if (requiresTracking && !isTerminalTrackedLocked(key)) return
                    if (hasActiveBarrierLocked(key, currentSockGen)) return
                    if (liveTerminal != null) {
                        if (hasLiveConnectionLocked() && (currentSockGen == null || eventStreamSocketGen != currentSockGen)) {
                            return
                        }
                        if (currentSockGen == null || subscribedSocketGenBySession[key] != currentSockGen) {
                            return
                        }
                    }
                    if (event.unsupported) {
                        controlWantedBySession[key] = false
                        controlSocketGenBySession.remove(key)
                        terminalControlStates[key] = SpatialTerminalControlState.Unsupported
                        if (isTerminalTrackedLocked(key) && liveTerminal != null) {
                            startUnsupportedScreenPollingLocked(key, hubGen, hubScope, liveTerminal, activeScope)
                        }
                        SpatialTerminalControlState.Unsupported
                    } else {
                        subscribedSocketGenBySession.remove(key)
                        controlSocketGenBySession.remove(key)
                        // A concurrent hub terminalEnded from a prior relay can enqueue after a reopen's Pong barrier
                        // because server/internal/hub/terminal.go releases its relay lock before sendTerm. Perform at
                        // most one atomic unsubscribe + ping-barrier + resubscribe recovery on live sockets so a live
                        // reopened relay automatically re-acquires Active while permanently closed panes still fail.
                        if (liveTerminal != null && currentSockGen != null) {
                            if (streamEndRecoverySocketGenBySession[key] != currentSockGen) {
                                streamEndRecoverySocketGenBySession[key] = currentSockGen
                                triggerSingleStreamEndRecovery = true
                            } else {
                                // Exhausted single recovery on this socket generation: suppress automatic routine-refresh
                                // resubscribes on currentSockGen until explicit reopen, socket replacement, or takeover.
                                streamEndedPermanentSocketGenBySession[key] = currentSockGen
                            }
                        }
                        val cur = terminalControlStates[key]
                        if (cur == SpatialTerminalControlState.Active || cur == SpatialTerminalControlState.Starting) {
                            terminalControlStates[key] = SpatialTerminalControlState.Unknown
                            SpatialTerminalControlState.Unknown
                        } else {
                            cur ?: SpatialTerminalControlState.Unknown
                        }
                    }
                }
                if (triggerSingleStreamEndRecovery && liveTerminal != null && currentSockGen != null) {
                    liveTerminal.unsubscribe(key)
                    recordUnsubscribeBarrierLocked(key, currentSockGen)
                    val resubscribed = subscribeAtCurrentSize(
                        transport = liveTerminal,
                        sessionKey = key,
                        takeover = false,
                        isReconnect = true,
                        skipIfAlreadySubscribedOnCurrentSocket = false,
                    )
                    if (resubscribed) return
                }
                state.update { current ->
                    val prev = current.terminalSnapshots[key]
                    val nextLive = if (event.unsupported) !key.isPaneAddress else false
                    val updated = if (prev != null) {
                        current.terminalSnapshots + (key to prev.copy(isLive = nextLive, controlState = nextControl))
                    } else {
                        current.terminalSnapshots
                    }
                    current.copy(
                        terminalSnapshots = updated,
                        bannerNotice = if (event.unsupported) current.bannerNotice else event.error?.takeIf(String::isNotBlank) ?: current.bannerNotice,
                    )
                }
            }
            return
        }
        val bytes = event.frameBytes ?: return
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            if (isReadOnlyStubLocked(key)) return
            val liveTerminal = activeTerminalTransportLocked()
            val currentSockGen = liveTerminal?.let { currentSocketGenLocked(it) }
            val requiresTracking = expectedHubGen != null || liveTerminal != null
            val snapshot = synchronized(terminalGridsLock) {
                if (requiresTracking && !isTerminalTrackedLocked(key)) return
                if (hasActiveBarrierLocked(key, currentSockGen)) return
                if (liveTerminal != null) {
                    if (hasLiveConnectionLocked() && (currentSockGen == null || eventStreamSocketGen != currentSockGen)) {
                        return
                    }
                    // Drop unsolicited delayed frames arriving before this pane's current-socket subscribe was sent,
                    // so they never bump previewSeq and suppress the pending subscribe in ensureTerminalPreview.
                    if (currentSockGen == null || subscribedSocketGenBySession[key] != currentSockGen) {
                        return
                    }
                }
                // Receiving a live VT frame on the current subscription confirms the relay is healthy.
                streamEndRecoverySocketGenBySession.remove(key)
                streamEndedPermanentSocketGenBySession.remove(key)
                // Bump previewSeq so any in-flight HTTP `/screen` snapshot cannot overwrite fresh live VT output.
                previewSeqBySession[key] = (previewSeqBySession[key] ?: 0L) + 1L
                screenPollJobs.remove(key)?.cancel()
                val grid = terminalGrids.getOrPut(key) { ScrollbackGrid() }
                val cols = (if (event.cols > 0) event.cols else (grid.cols.takeIf { it > 0 } ?: terminalSizeForLocked(key).cols)).coerceIn(1, TerminalGeometry.MAX_DIM)
                val rows = (if (event.rows > 0) event.rows else (grid.rows.takeIf { it > 0 } ?: terminalSizeForLocked(key).rows)).coerceIn(1, TerminalGeometry.MAX_DIM)
                grid.apply(
                    full = event.full,
                    cols = cols,
                    rows = rows,
                    bytes = bytes,
                    keep = true,
                )
                val control = terminalControlStates[key] ?: SpatialTerminalControlState.Starting
                buildTerminalSnapshotLocked(
                    grid = grid,
                    isLive = true,
                    controlState = control,
                    controlError = terminalControlErrors[key],
                )
            }
            publishTerminalSnapshot(key, snapshot)
        }
    }

    /**
     * Screen-polling fallback for non-streaming terminal hosts (`TerminalEvent.unsupported` or
     * `TerminalControlEvent("unsupported")`), refreshing the full 200-line screen capture via [TerminalGrid.rows]
     * every [UNSUPPORTED_SCREEN_POLL_MS] without viewport truncation while tracked on the same hub generation.
     * Caller MUST hold [hubStorageLock] and [terminalGridsLock].
     */
    private fun startUnsupportedScreenPollingLocked(
        sessionKey: SessionKey,
        hubGen: Long,
        hubScope: HubScope?,
        liveTerminal: TerminalTransport,
        activeScope: CoroutineScope,
    ) {
        if (screenPollJobs[sessionKey]?.isActive == true) return
        screenPollJobs[sessionKey] = activeScope.launch {
            val selfJob = currentCoroutineContext()[Job]
            while (isActive) {
                delay(UNSUPPORTED_SCREEN_POLL_MS)
                val capturedPreviewSeq = synchronized(hubStorageLock) {
                    if (currentGenLocked() != hubGen ||
                        activeHubScopeLocked() !== hubScope ||
                        isReadOnlyStubLocked(sessionKey)
                    ) {
                        return@synchronized null
                    }
                    synchronized(terminalGridsLock) {
                        val ok = isTerminalTrackedLocked(sessionKey) &&
                            screenPollJobs[sessionKey] === selfJob &&
                            terminalControlStates[sessionKey] == SpatialTerminalControlState.Unsupported
                        if (ok) previewSeqBySession[sessionKey] ?: 0L else null
                    }
                } ?: break
                val screen = runCatching { liveTerminal.screen(sessionKey) }.onFailure { err ->
                    if (err is CancellationException) throw err
                }.getOrNull() ?: continue
                var keepLooping = true
                synchronized(hubStorageLock) {
                    if (currentGenLocked() != hubGen ||
                        activeHubScopeLocked() !== hubScope ||
                        isReadOnlyStubLocked(sessionKey)
                    ) {
                        keepLooping = false
                    } else {
                        val snapshot = synchronized(terminalGridsLock) {
                            if (!isTerminalTrackedLocked(sessionKey) ||
                                screenPollJobs[sessionKey] !== selfJob ||
                                terminalControlStates[sessionKey] != SpatialTerminalControlState.Unsupported
                            ) {
                                keepLooping = false
                                null
                            } else if ((previewSeqBySession[sessionKey] ?: 0L) != capturedPreviewSeq) {
                                // Discard stale result from before a second preview bumped previewSeq,
                                // while keeping the unsupported fallback poller alive for future ticks.
                                null
                            } else {
                                SpatialTerminalFormatter.projectRows(
                                    rows = TerminalGrid.rows(screen.text),
                                    isLive = !sessionKey.isPaneAddress,
                                    controlState = SpatialTerminalControlState.Unsupported,
                                    controlError = terminalControlErrors[sessionKey],
                                )
                            }
                        }
                        snapshot?.let { publishTerminalSnapshot(sessionKey, it) }
                    }
                }
                if (!keepLooping) break
            }
        }
    }

    private fun buildTerminalSnapshotLocked(
        grid: ScrollbackGrid,
        isLive: Boolean,
        controlState: SpatialTerminalControlState = SpatialTerminalControlState.Unknown,
        controlError: String? = null,
    ): TerminalSnapshot =
        SpatialTerminalFormatter.projectGrid(
            grid = grid,
            isLive = isLive,
            controlState = controlState,
            controlError = controlError,
        )

    private fun publishTerminalSnapshot(sessionKey: SessionKey, snapshot: TerminalSnapshot) {
        state.update { current ->
            current.copy(terminalSnapshots = current.terminalSnapshots + (sessionKey to snapshot))
        }
    }
}
