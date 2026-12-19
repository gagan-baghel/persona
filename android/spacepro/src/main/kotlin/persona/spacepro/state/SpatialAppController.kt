package persona.spacepro.state

import android.content.Context
import android.view.View
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonObject
import persona.core.contracts.CoreText
import persona.core.contracts.HubScope
import persona.core.contracts.ImageLimits
import persona.core.contracts.ImageLimitsTable
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.Resolution
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.SessionReviewRequest
import persona.core.contracts.TerminalControlEvent
import persona.core.contracts.TerminalEvent
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AssistantSearchResult
import persona.core.contracts.api.ChatComposerService
import persona.core.contracts.api.ChatTransport
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.InboxAssistantTransport
import persona.core.contracts.api.ItemsErrorKind
import persona.core.contracts.api.KnowledgeKind
import persona.core.contracts.api.MessageTransport
import persona.core.contracts.api.ResolveOutcome
import persona.core.contracts.api.ReviewApi
import persona.core.contracts.api.SshHostKey
import persona.core.contracts.api.TasksApi
import persona.core.contracts.api.TerminalSize
import persona.core.contracts.api.TerminalTransport
import persona.core.contracts.api.UsageDay
import persona.core.domain.answer.AnswerAction
import persona.core.domain.answer.AnswerDraft
import persona.core.hub.HubWebViewAuth
import persona.core.hub.PairedHub
import persona.spacepro.hooks.PicoOsHooks
import persona.spacepro.i18n.SpatialLocale
import persona.spacepro.pairing.ParsedPairingInput
import persona.spacepro.pairing.QrPairingScanActivity
import persona.spacepro.photo.PhotoCaptureActivity
import persona.spacepro.photo.PhotoFailure
import persona.spacepro.remote.ScreenPhase
import persona.spacepro.tunnel.SpaceProSshTunnel
import persona.spacepro.tunnel.SpaceProTunnelStore
import persona.spacepro.tunnel.SshTunnelForm
import persona.spacepro.ui.NativeSpatialWorkbenchDestinations
import java.io.File

/**
 * Facade state holder coordinating Persona's native PICO Space Pro multi-window cockpit.
 * Delegates lifecycle, transport, streaming, messaging, parity, knowledge, review, terminal,
 * photo, and dictation responsibilities to focused internal coordinators sharing [SpatialHubRuntime]
 * strictly under the canonical lock hierarchy (`hubStorageLock -> terminalGridsLock`).
 */
class SpatialAppController(
    private val scope: CoroutineScope = CoroutineScope(SupervisorJob() + Dispatchers.IO),
) {
    private val _state = MutableStateFlow(SpatialUiState())
    val state: StateFlow<SpatialUiState> = _state.asStateFlow()

    /** Strictly session-scoped terminal snapshot stream suppressing unrelated session/draft/parity churn. */
    fun terminalSnapshotFlow(sessionKey: SessionKey): Flow<TerminalSnapshot?> =
        state.map { it.terminalSnapshots[sessionKey] }.distinctUntilChanged()

    private val runtime = SpatialHubRuntime()

    /** Injectable override for deterministic unit tests of SpacePro independent session reviews. */
    internal var reviewApiOverride: ReviewApi?
        get() = runtime.reviewApiOverride
        set(value) { runtime.reviewApiOverride = value }

    /** Injectable override for deterministic unit tests of Saved Prompts. */
    internal var savedPromptsApiOverride: persona.core.contracts.api.SavedPromptsApi?
        get() = savedPromptsCoordinator.apiOverride
        set(value) { savedPromptsCoordinator.apiOverride = value }

    /** Injectable manager-scoped factory override for deterministic multi-assistant Saved Prompts tests. */
    internal var savedPromptsApiFactoryOverride: ((manager: String?) -> persona.core.contracts.api.SavedPromptsApi?)?
        get() = savedPromptsCoordinator.apiFactoryOverride
        set(value) { savedPromptsCoordinator.apiFactoryOverride = value }

    /** Injectable override for deterministic unit tests of Starred Messages. */
    internal var starredMessagesApiOverride: persona.core.contracts.api.StarredMessagesApi?
        get() = starredMessagesCoordinator.apiOverride
        set(value) { starredMessagesCoordinator.apiOverride = value }

    /** Injectable manager-scoped factory override for deterministic multi-assistant Starred Messages tests. */
    internal var starredMessagesApiFactoryOverride: ((manager: String?) -> persona.core.contracts.api.StarredMessagesApi?)?
        get() = starredMessagesCoordinator.apiFactoryOverride
        set(value) { starredMessagesCoordinator.apiFactoryOverride = value }
    /** Injectable override for deterministic unit tests of Agent lifecycle operations. */
    internal var agentOperationsOverride: persona.core.contracts.api.AgentOperations?
        get() = agentLifecycleCoordinator.agentOperationsOverride
        set(value) { agentLifecycleCoordinator.agentOperationsOverride = value }

    /** Injectable override for deterministic unit tests of Agent session archives. */
    internal var agentArchivesOverride: persona.core.contracts.api.AgentArchives?
        get() = agentLifecycleCoordinator.agentArchivesOverride
        set(value) { agentLifecycleCoordinator.agentArchivesOverride = value }

    /** Bounded backoff delays (ms) for `/items` tail-load recovery (#22336); injectable for fast tests. */
    internal var itemsAutoRetryDelaysMs: LongArray
        get() = sessionStreamCoordinator.itemsAutoRetryDelaysMs
        set(value) { sessionStreamCoordinator.itemsAutoRetryDelaysMs = value }

    /** The headset's SSH tunnel: its route and device key, and the tunnels pairing and the live connection go through. */
    private val sshTunnel = SpaceProSshTunnel().also { tunnel ->
        tunnel.onRouteChanged = { connectionCoordinator.applySshRoute() }
    }

    /** Settings › Connection › SSH tunnel, with the tunnel's status. */
    val sshTunnelView: Flow<SshTunnelForm> get() = sshTunnel.view

    private var workspaceLayoutVersion: Long = 0L
    /** Monotonic preset/restore layout version (distinct from Overview recall) fencing companion window ownership. */
    private var presetLayoutVersion: Long = 0L

    private val parityCoordinator: SpatialParityCoordinator = SpatialParityCoordinator(
        hubStorageLock = runtime.hubStorageLock,
        state = _state,
        defaultScope = scope,
        currentGenLocked = { runtime.lifecycleGen },
        activeScopeLocked = { runtime.hubCoroutineScope },
        activeLiveConnectionLocked = { runtime.activeLiveConnection },
        activeDemoHubLocked = { runtime.activeDemoHub },
        activeChatTransportLocked = { runtime.activeChatTransport },
        activeInboxTransportLocked = { runtime.activeInboxTransport },
        activeTasksApiLocked = { runtime.activeTasksApi },
        activeExtensionManagementLocked = { runtime.activeExtensionManagement },
        activeTokenLocked = { runtime.activeToken },
        activeHubUrlLocked = { runtime.activeHubUrl },
        isCurrentHubGen = runtime::isCurrentHubGen,
        isCurrentLiveConnection = runtime::isCurrentLiveConnection,
        onSelectAssistantSession = { key, expectedHubGen, departedKey ->
            sessionStreamCoordinator.selectAssistantSession(key, expectedHubGen, departedKey)
        },
        onInvalidateMetricsHistoryLocked = { machineMetricsCoordinator.clearLocked() },
        onNextTelemetryOrderSeqLocked = { machineMetricsCoordinator.nextTelemetryOrderSeqLocked() },
        onCanApplyGlobalMetricsUnsupportedLocked = { dashboardOrderSeq ->
            machineMetricsCoordinator.canApplyGlobalMetricsUnsupportedLocked(dashboardOrderSeq)
        },
        onDeferGlobalMetricsUnsupportedLocked = { dashboardOrderSeq ->
            machineMetricsCoordinator.deferGlobalMetricsUnsupportedLocked(dashboardOrderSeq)
        },
        onCanApplyDashboardHourForMachineLocked = { machineId, dashboardOrderSeq ->
            machineMetricsCoordinator.canApplyDashboardHourForMachineLocked(machineId, dashboardOrderSeq)
        },
        onCanApplyDashboardSampleForMachineLocked = { machineId, dashboardOrderSeq ->
            machineMetricsCoordinator.canApplyDashboardSampleForMachineLocked(machineId, dashboardOrderSeq)
        },
        onCanApplyDashboardUsageForMachineLocked = { machineId, dashboardOrderSeq ->
            machineMetricsCoordinator.canApplyDashboardUsageForMachineLocked(machineId, dashboardOrderSeq)
        },
        onCanOmitMachineInDashboardLocked = { machineId, dashboardOrderSeq ->
            machineMetricsCoordinator.canOmitMachineInDashboardLocked(machineId, dashboardOrderSeq)
        },
        onHasNewerInFlightHourHistoryForMachineLocked = { machineId, dashboardOrderSeq ->
            machineMetricsCoordinator.hasNewerInFlightHourHistoryForMachineLocked(machineId, dashboardOrderSeq)
        },
        onDashboardMetricsAppliedLocked = { presentIds, authoritativeHourIds, authoritativeSampleIds, authoritativeUsageIds, dashboardOrderSeq, invalidateOmitted, deferredEmptyHourClearIds, nonEmptyHourUpdatedIds, omittedKnownIds ->
            machineMetricsCoordinator.recordDashboardMetricsAppliedLocked(
                presentMachineIds = presentIds,
                authoritativeHourIds = authoritativeHourIds,
                authoritativeSampleIds = authoritativeSampleIds,
                authoritativeUsageIds = authoritativeUsageIds,
                dashboardOrderSeq = dashboardOrderSeq,
                invalidateOmitted = invalidateOmitted,
                deferredEmptyHourClearIds = deferredEmptyHourClearIds,
                nonEmptyHourUpdatedIds = nonEmptyHourUpdatedIds,
                omittedKnownIds = omittedKnownIds,
            )
        },
    )

    private val knowledgeAndFilesCoordinator = SpatialKnowledgeAndFilesCoordinator(
        hubStorageLock = runtime.hubStorageLock,
        state = _state,
        defaultScope = scope,
        currentGenLocked = { runtime.lifecycleGen },
        activeScopeLocked = { runtime.hubCoroutineScope },
        activeLiveConnectionLocked = { runtime.activeLiveConnection },
        activeDemoHubLocked = { runtime.activeDemoHub },
        activeHubScopeLocked = { runtime.activeHubScope },
        activeTokenLocked = { runtime.activeToken },
        activeHubUrlLocked = { runtime.activeHubUrl },
        isCurrentLiveConnection = runtime::isCurrentLiveConnection,
    )

    private val savedPromptsCoordinator = SpatialSavedPromptsCoordinator(
        hubStorageLock = runtime.hubStorageLock,
        state = _state,
        defaultScope = scope,
        currentGenLocked = { runtime.lifecycleGen },
        activeScopeLocked = { runtime.hubCoroutineScope },
        activeLiveConnectionLocked = { runtime.activeLiveConnection },
        activeDemoHubLocked = { runtime.activeDemoHub },
        isCurrentHubGen = runtime::isCurrentHubGen,
    )

    private val starredMessagesCoordinator = SpatialStarredMessagesCoordinator(
        hubStorageLock = runtime.hubStorageLock,
        state = _state,
        defaultScope = scope,
        currentGenLocked = { runtime.lifecycleGen },
        activeScopeLocked = { runtime.hubCoroutineScope },
        activeLiveConnectionLocked = { runtime.activeLiveConnection },
        activeDemoHubLocked = { runtime.activeDemoHub },
        isCurrentHubGen = runtime::isCurrentHubGen,
        onNavigateToVerifiedMessage = { snapshot, hubGen ->
            if (!runtime.isCurrentHubGen(hubGen)) return@SpatialStarredMessagesCoordinator
            val key = snapshot.source.sessionKey
            if (snapshot.conversation == persona.core.contracts.api.StarredConversation.Assistant) {
                val known = synchronized(runtime.hubStorageLock) {
                    if (runtime.lifecycleGen != hubGen) return@SpatialStarredMessagesCoordinator
                    _state.value.sessions.any { it.key == key }
                }
                if (known) {
                    selectPrimaryDestination(PrimaryDestination.Assistant, expectedHubGen = hubGen)
                    selectAssistantSession(key, expectedHubGen = hubGen)
                } else {
                    openAssistantSearchResult(
                        sessionKey = key,
                        title = snapshot.title.ifBlank { snapshot.speaker },
                        updatedAt = snapshot.writtenAt,
                        manager = snapshot.sourceManager,
                        expectedHubGen = hubGen,
                    )
                }
            } else {
                sessionStreamCoordinator.ensureAgentSessionStub(
                    sessionKey = key,
                    title = snapshot.title.ifBlank { snapshot.speaker },
                    updatedAt = snapshot.writtenAt,
                    expectedHubGen = hubGen,
                )
                sessionStreamCoordinator.openAgentInSubwindow(key, SubwindowTab.Chat, expectedHubGen = hubGen)
            }
        },
        onItemsMergedLocked = { key, items ->
            sessionStreamCoordinator.reconcileEchoedItemsLocked(key, items)
        },
    )

    internal var snapshotRefreshOverrideForTest: ((expectedHubGen: Long, onComplete: ((Boolean) -> Unit)?) -> Unit)? = null

    private val agentLifecycleCoordinator: SpatialAgentLifecycleCoordinator = SpatialAgentLifecycleCoordinator(
        hubStorageLock = runtime.hubStorageLock,
        state = _state,
        defaultScope = scope,
        currentGenLocked = { runtime.lifecycleGen },
        activeScopeLocked = { runtime.hubCoroutineScope },
        activeLiveConnectionLocked = { runtime.activeLiveConnection },
        activeDemoHubLocked = { runtime.activeDemoHub },
        activeHubScopeLocked = { runtime.activeHubScope },
        activeTokenLocked = { runtime.activeToken },
        activeHubUrlLocked = { runtime.activeHubUrl },
        isCurrentHubGen = runtime::isCurrentHubGen,
        onRequestSnapshotRefresh = { hubGen, onComplete ->
            val testOverride = snapshotRefreshOverrideForTest
            if (testOverride != null) {
                testOverride(hubGen, onComplete)
            } else {
                connectionCoordinator.requestLiveSnapshotRefresh(hubGen, onComplete)
            }
        },
        onOpenForkedSession = { hubGen, key ->
            sessionStreamCoordinator.openAgentInSubwindow(key, SubwindowTab.Chat, expectedHubGen = hubGen)
        },
        onSessionRemoved = { hubGen, key ->
            sessionStreamCoordinator.closeSubwindowIfInspecting(hubGen, key)
            swarmBoardCoordinator.reconcileVisibility()
        },
        onClearPreservedSessionStubLocked = { key -> runtime.searchOpenedSessions.remove(key) },
        isPreservedStubLocked = { key -> key in runtime.searchOpenedSessions },
        onRegisterDemoSyntheticSessionLocked = { key, items ->
            runtime.demoSyntheticItems[key] = items.toMutableList()
        },
        onUpdatePreservedSessionTitleLocked = { key, title ->
            runtime.searchOpenedSessions[key]?.let { existing ->
                runtime.searchOpenedSessions[key] = existing.copy(title = title)
            }
        },
        stubGenerationLocked = { key -> runtime.readOnlyStubGenerationLocked(key) },
        onPromotedStubRestored = { hubGen, key ->
            if (runtime.isCurrentHubGen(hubGen)) {
                terminalCoordinator.ensureTerminalPreview(
                    sessionKey = key,
                    expectedHubGen = hubGen,
                    requireMountedConsumer = true,
                )
            }
        },
    )

    private val agentModesCoordinator: SpatialAgentModesCoordinator = SpatialAgentModesCoordinator(
        hubStorageLock = runtime.hubStorageLock,
        state = _state,
        defaultScope = scope,
        currentGenLocked = { runtime.lifecycleGen },
        activeScopeLocked = { runtime.hubCoroutineScope },
        activeLiveConnectionLocked = { runtime.activeLiveConnection },
        activeDemoHubLocked = { runtime.activeDemoHub },
        activeHubScopeLocked = { runtime.activeHubScope },
        activeTokenLocked = { runtime.activeToken },
        activeHubUrlLocked = { runtime.activeHubUrl },
        isCurrentHubGen = runtime::isCurrentHubGen,
        onRequestSnapshotRefresh = { hubGen, onComplete ->
            val testOverride = snapshotRefreshOverrideForTest
            if (testOverride != null) {
                testOverride(hubGen, onComplete)
            } else {
                connectionCoordinator.requestLiveSnapshotRefresh(hubGen, onComplete)
            }
        },
        isPreservedStubLocked = { key -> key in runtime.searchOpenedSessions },
    )

    private val machineMetricsCoordinator: SpatialMachineMetricsCoordinator = SpatialMachineMetricsCoordinator(
        hubStorageLock = runtime.hubStorageLock,
        state = _state,
        defaultScope = scope,
        currentGenLocked = { runtime.lifecycleGen },
        activeScopeLocked = { runtime.hubCoroutineScope },
        activeLiveConnectionLocked = { runtime.activeLiveConnection },
        activeDemoHubLocked = { runtime.activeDemoHub },
        activeTokenLocked = { runtime.activeToken },
        activeHubUrlLocked = { runtime.activeHubUrl },
        isCurrentHubGen = runtime::isCurrentHubGen,
        isCurrentLiveConnection = runtime::isCurrentLiveConnection,
        onResetDashboardMetricsCacheLocked = { parityCoordinator.resetMetricsHttpCacheLocked() },
    )

    private val terminalPanesCoordinator: SpatialTerminalPanesCoordinator = SpatialTerminalPanesCoordinator(
        hubStorageLock = runtime.hubStorageLock,
        state = _state,
        defaultScope = scope,
        currentGenLocked = { runtime.lifecycleGen },
        activeScopeLocked = { runtime.hubCoroutineScope },
        activeLiveConnectionLocked = { runtime.activeLiveConnection },
        activeDemoHubLocked = { runtime.activeDemoHub },
        isCurrentHubGen = runtime::isCurrentHubGen,
        advanceNavTokenLocked = { sessionStreamCoordinator.advanceTerminalNavigationTokenLocked() },
        onOpenAgentTerminal = { hubGen, key ->
            sessionStreamCoordinator.openAgentInSubwindow(
                sessionKey = key,
                tab = SubwindowTab.Terminal,
                expectedHubGen = hubGen,
                returnWebDestination = HubWebDestination.Machines,
            )
        },
        onOpenStandaloneTerminal = { hubGen, paneKey, title, hostKind, workspaceId, tabId, paneId, isHomeSpace, onlyIfStillOnMachinesOrTerminal, expectedNavigationToken ->
            sessionStreamCoordinator.openStandaloneTerminalPane(
                paneKey = paneKey,
                title = title,
                hostKind = hostKind,
                workspaceId = workspaceId,
                tabId = tabId,
                paneId = paneId,
                isHomeSpace = isHomeSpace,
                expectedHubGen = hubGen,
                onlyIfStillOnMachinesOrTerminal = onlyIfStillOnMachinesOrTerminal,
                expectedNavigationToken = expectedNavigationToken,
            )
        },
        onCloseStandaloneTerminals = { hubGen, paneKeys ->
            sessionStreamCoordinator.closeStandaloneTerminalsIfInspecting(hubGen, paneKeys)
        },
    )

    private val swarmBoardCoordinator: SpatialSwarmBoardCoordinator = SpatialSwarmBoardCoordinator(
        hubStorageLock = runtime.hubStorageLock,
        state = _state,
        defaultScope = scope,
        currentGenLocked = { runtime.lifecycleGen },
        activeScopeLocked = { runtime.hubCoroutineScope },
        activeLiveConnectionLocked = { runtime.activeLiveConnection },
        activeDemoHubLocked = { runtime.activeDemoHub },
        isCurrentHubGen = runtime::isCurrentHubGen,
        attachedDetachedWindowKeysLocked = { sessionStreamCoordinator.saveableDetachedWindowKeysLocked() },
        onOpenWorkerSession = { hubGen, workerKey, title ->
            sessionStreamCoordinator.openAgentWorkerSession(
                sessionKey = workerKey,
                title = title,
                tab = SubwindowTab.Chat,
                expectedHubGen = hubGen,
            )
        },
    )

    private val serverSettingsCoordinator = SpatialServerSettingsCoordinator(
        hubStorageLock = runtime.hubStorageLock,
        state = _state,
        defaultScope = scope,
        currentGenLocked = { runtime.lifecycleGen },
        isCurrentHubGen = runtime::isCurrentHubGen,
        activeLiveConnectionLocked = { runtime.activeLiveConnection },
        activeTokenLocked = { runtime.activeToken },
        activeDeviceIdLocked = { runtime.activeDeviceId },
        activeScopeLocked = { runtime.hubCoroutineScope },
    )

    private val dictationCoordinator: SpatialDictationCoordinator = SpatialDictationCoordinator(
        scope = scope,
        state = _state,
        getAppContext = { runtime.appContext },
        setAppContext = { runtime.appContext = it },
        hubDictationConfigProvider = {
            runtime.currentHubDictationConfig { _state.value.dictationSettings.shouldUseHub }
        },
        currentHubGen = { synchronized(runtime.hubStorageLock) { runtime.lifecycleGen } },
        runIfCurrentHubGen = { expectedHubGen, block ->
            synchronized(runtime.hubStorageLock) {
                if (runtime.lifecycleGen != expectedHubGen) {
                    false
                } else {
                    block()
                    true
                }
            }
        },
        onSendMessage = { key, text, expectedHubGen, allowedPhotoIds ->
            messageSendCoordinator.sendMessage(key, text, expectedHubGen, allowedPhotoIds)
        },
        onDispatchVoicePrompt = { prompt, expectedHubGen -> dispatchVoicePrompt(prompt, expectedHubGen) },
        onInterruptSession = ::interruptSession,
        onDictationReleasedLocked = { key -> messageSendCoordinator.flushDeferredRestoresLocked(key) },
        onComposerDraftMutatedLocked = { key, draft -> messageSendCoordinator.onComposerEditedLocked(key, draft) },
    )

    /** High-frequency (~30 Hz) microphone meter stream isolated from [state] to avoid full-tree recompositions. */
    val voiceMeter: StateFlow<VoiceMeterFrame> get() = dictationCoordinator.voiceMeter

    private val photoCoordinator: SpatialPhotoCoordinator = SpatialPhotoCoordinator(
        state = _state,
        defaultScope = scope,
        activeScopeProvider = { runtime.hubCoroutineScope },
        activeHubScopeProvider = { runtime.activeHubScope },
        activeComposerProvider = { runtime.activeComposerService },
        activeImageLimitsProvider = { runtime.activeImageLimits() },
        hubStorageLock = runtime.hubStorageLock,
        currentGenLocked = { runtime.lifecycleGen },
        deferredRestorePhotosProvider = { messageSendCoordinator.deferredRestorePhotosSnapshot() },
        onPendingPhotosRemovedLocked = { key -> messageSendCoordinator.flushDeferredRestoresLocked(key) },
        onComposerPhotosMutatedLocked = { key -> messageSendCoordinator.onComposerEditedLocked(key) },
        onComposerGenerationBumpedLocked = { key -> messageSendCoordinator.bumpComposerGenerationLocked(key) },
    )

    /** Turns a capture into the JPEG that goes up; replaced in tests, which cannot decode images. */
    internal var photoStager: suspend (File, ImageLimits) -> File
        get() = photoCoordinator.photoStager
        set(value) { photoCoordinator.photoStager = value }

    /** Exposes localized photo-only stand-in text for language-switch retry tests. */
    internal var photoOnlyWordsForTest: String
        get() = photoCoordinator.photoOnlyWords
        set(value) { photoCoordinator.photoOnlyWords = value }

    private val approvalCoordinator = SpatialApprovalAndReviewCoordinator(
        hubStorageLock = runtime.hubStorageLock,
        state = _state,
        defaultScope = scope,
        currentGenLocked = { runtime.lifecycleGen },
        activeScopeLocked = { runtime.hubCoroutineScope },
        activeHubScopeLocked = { runtime.activeHubScope },
        activeChatTransportLocked = { runtime.activeChatTransport },
        activeReviewApiLocked = { runtime.reviewApiOverride ?: runtime.activeReviewApi },
        onInteractionResolved = { interactionId, fallbackKey, hubGen, hubScope, transport, activeScope ->
            sessionStreamCoordinator.updatePendingInteraction(
                interactionId = interactionId,
                fallbackSessionKey = fallbackKey,
                expectedHubGen = hubGen,
                expectedHubScope = hubScope,
                chatTransport = transport,
                childScope = activeScope,
                reloadResolvedSession = true,
            )
        },
        stubGenerationLocked = { key -> runtime.readOnlyStubGenerationLocked(key) },
    )

    internal var hasLiveConnectionOverrideForTest: (() -> Boolean)? = null
    internal var socketGenOverrideForTest: (() -> Long?)? = null
    internal var barrierPingOverrideForTest: ((String) -> Boolean)? = null

    private val terminalCoordinator = SpatialTerminalCoordinator(
        hubStorageLock = runtime.hubStorageLock,
        terminalGridsLock = runtime.terminalGridsLock,
        state = _state,
        defaultScope = scope,
        currentGenLocked = { runtime.lifecycleGen },
        activeScopeLocked = { runtime.hubCoroutineScope },
        activeHubScopeLocked = { runtime.activeHubScope },
        activeTerminalTransportLocked = { runtime.activeTerminalTransport },
        hasLiveConnectionLocked = { hasLiveConnectionOverrideForTest?.invoke() ?: (runtime.activeLiveConnection != null) },
        activeHelloLocked = { runtime.activeLiveConnection?.currentHello?.value },
        activeSocketGenLocked = { socketGenOverrideForTest?.invoke() ?: runtime.activeLiveConnection?.currentHello?.value?.generation },
        sendBarrierPingLocked = { barrierId ->
            barrierPingOverrideForTest?.invoke(barrierId) ?: (
                runtime.activeLiveConnection?.send(
                    kotlinx.serialization.json.buildJsonObject {
                        put("type", kotlinx.serialization.json.JsonPrimitive("ping"))
                        put("id", kotlinx.serialization.json.JsonPrimitive(barrierId))
                    },
                ) == true
                )
        },
        isTerminalInUseLocked = { ui, key -> sessionStreamCoordinator.isTerminalInUseLocked(ui, key) },
        isTerminalTrackedLocked = { key -> sessionStreamCoordinator.isTerminalTrackedLocked(key) },
        markTerminalTrackedLocked = { key -> sessionStreamCoordinator.markTerminalTrackedLocked(key) },
        subscribeTerminalIfStillTracked = { hubGen, transport, sessionKey ->
            sessionStreamCoordinator.subscribeTerminalIfStillTracked(
                hubGen = hubGen,
                connection = null,
                terminalTransport = transport,
                sessionKey = sessionKey,
            )
        },
        stubGenerationLocked = { key -> runtime.readOnlyStubGenerationLocked(key) },
    )

    private val sessionStreamCoordinator: SpatialSessionStreamCoordinator = SpatialSessionStreamCoordinator(
        runtime = runtime,
        state = _state,
        defaultScope = scope,
        onSubscribeTerminalAtCurrentSize = { transport, key, isReconnect ->
            terminalCoordinator.subscribeAtCurrentSize(
                transport = transport,
                sessionKey = key,
                takeover = false,
                isReconnect = isReconnect,
                skipIfAlreadySubscribedOnCurrentSocket = true,
            )
        },
        onApplyTerminalEvent = { event, expectedHubGen -> terminalCoordinator.applyTerminalEvent(event, expectedHubGen) },
        onApplyTerminalControlEvent = { event, expectedHubGen -> terminalCoordinator.applyTerminalControlEvent(event, expectedHubGen) },
        onEventStreamHello = { hello, expectedHubGen -> terminalCoordinator.onEventStreamHello(hello, expectedHubGen) },
        onEventStreamPong = { pongId, expectedHubGen -> terminalCoordinator.onEventStreamPong(pongId, expectedHubGen) },
        onRecordTerminalUnsubscribeBarrier = { key, expectedHubGen -> terminalCoordinator.recordUnsubscribeBarrier(key, expectedHubGen) },
        onClearTerminalControlLocked = { key -> terminalCoordinator.clearTerminalControlLocked(key) },
        onEnsureTerminalPreview = { key, expectedHubGen, requireMountedConsumer ->
            terminalCoordinator.ensureTerminalPreview(
                sessionKey = key,
                expectedHubGen = expectedHubGen,
                requireMountedConsumer = requireMountedConsumer,
            )
        },
        onRefreshSessionFiles = { key -> knowledgeAndFilesCoordinator.refreshSessionFiles(key) },
        onRefreshSessionReview = { key -> approvalCoordinator.refreshSessionReview(key) },
        onRefreshLiveSnapshot = { hubGen, connection, hubScope, childScope, chatTransport, messageTransport, terminalTransport, inboxTransport ->
            connectionCoordinator.refreshLiveSnapshot(
                hubGen = hubGen,
                connection = connection,
                hubScope = hubScope,
                childScope = childScope,
                chatTransport = chatTransport,
                messageTransport = messageTransport,
                terminalTransport = terminalTransport,
                inboxTransport = inboxTransport,
            )
        },
        onRefreshHubParity = { hubGen, connection, childScope ->
            parityCoordinator.refreshHubParityFor(hubGen, connection, childScope)
        },
        onActiveAssistantChanged = {
            savedPromptsCoordinator.onActiveAssistantChanged()
            starredMessagesCoordinator.onActiveAssistantChanged()
            swarmBoardCoordinator.reconcileVisibility()
        },
        onSavedPromptsEvent = { manager, hubGen -> savedPromptsCoordinator.onSavedPromptsEvent(manager, hubGen) },
        onStarredMessagesEvent = { manager, hubGen -> starredMessagesCoordinator.onStarredMessagesEvent(manager, hubGen) },
        onHubUpdateEvent = { update, redacted, hubGen -> serverSettingsCoordinator.onHubUpdateEvent(update, redacted, hubGen) },
        onReconcileSessionsLocked = { incoming, complete, machineId ->
            agentModesCoordinator.reconcileSessionsLocked(incoming, complete, machineId)
            agentLifecycleCoordinator.reconcileSessionsLocked(incoming, complete, machineId)
        },
        onVisibilityChanged = { swarmBoardCoordinator.reconcileVisibility() },
        onLiveSessionActivity = { hubGen -> swarmBoardCoordinator.reprobeVisibleSessions(hubGen, force = false) },
        onInvalidateReadOnlyStubLocked = { key -> terminalCoordinator.invalidateReadOnlyStubLocked(key) },
        onStopInlineDictationForSession = { key, hubGen ->
            dictationCoordinator.stopInlineDictation(
                sendNow = false,
                expectedSessionKey = key,
                expectedHubGen = hubGen,
            )
        },
        onMessageDeliveredOrKeptLocked = { key, clientMsgId ->
            messageSendCoordinator.onMessageDeliveredOrKeptLocked(key, clientMsgId)
        },
        currentLayoutVersionLocked = { presetLayoutVersion },
    )

    private val messageSendCoordinator: SpatialMessageSendCoordinator = SpatialMessageSendCoordinator(
        runtime = runtime,
        state = _state,
        defaultScope = scope,
        photoCoordinator = photoCoordinator,
        onLoadSessionItemsFor = { key, hubGen, transport, hubScope, activeScope ->
            sessionStreamCoordinator.loadSessionItemsFor(
                sessionKey = key,
                hubGen = hubGen,
                transport = transport,
                hubScope = hubScope,
                activeScope = activeScope,
            )
        },
        onOpenAgentInSubwindow = { key, tab, expectedHubGen ->
            openAgentInSubwindow(key, tab, expectedHubGen = expectedHubGen)
        },
        onSendTerminalKeys = { key, keys, text, expectedHubGen -> val _ = sendTerminalKeys(key, keys, text, expectedHubGen) },
        onNavigateToAssistantForVoice = { gen -> sessionStreamCoordinator.navigateToAssistantForVoice(gen) },
        onRestoredDraftClearedLocked = { key, clearedWords ->
            dictationCoordinator.onRestoredDraftClearedByReceiptLocked(key, clearedWords)
        },
    )

    private val connectionCoordinator: SpatialConnectionCoordinator = SpatialConnectionCoordinator(
        runtime = runtime,
        state = _state,
        defaultScope = scope,
        sshTunnel = sshTunnel,
        photoCoordinator = photoCoordinator,
        approvalCoordinator = approvalCoordinator,
        terminalCoordinator = terminalCoordinator,
        parityCoordinator = parityCoordinator,
        knowledgeAndFilesCoordinator = knowledgeAndFilesCoordinator,
        savedPromptsCoordinator = savedPromptsCoordinator,
        starredMessagesCoordinator = starredMessagesCoordinator,
        agentLifecycleCoordinator = agentLifecycleCoordinator,
        agentModesCoordinator = agentModesCoordinator,
        terminalPanesCoordinator = terminalPanesCoordinator,
        swarmBoardCoordinator = swarmBoardCoordinator,
        machineMetricsCoordinator = machineMetricsCoordinator,
        serverSettingsCoordinator = serverSettingsCoordinator,
        messageSendCoordinator = messageSendCoordinator,
        sessionStreamCoordinator = sessionStreamCoordinator,
        onPrepareCancelVoiceLocked = dictationCoordinator::prepareCancelVoiceLocked,
        onFinalizeCancelVoice = dictationCoordinator::finalizeCancelVoice,
        onEnsureTerminalPreview = { key, expectedHubGen, requireMountedConsumer ->
            terminalCoordinator.ensureTerminalPreview(
                sessionKey = key,
                expectedHubGen = expectedHubGen,
                requireMountedConsumer = requireMountedConsumer,
            )
        },
        onRefreshSessionReview = ::refreshSessionReview,
    )

    // ---- Bootstrap & Cockpit Navigation ----

    fun bootstrap(context: Context) {
        val app = context.applicationContext
        runtime.appContext = app
        val savedLang = SpatialLocale.loadSavedSelection(app)
        val savedAppearance = SpatialAppearance.fromPrefKey(SpatialLocale.loadAppearanceKey(app))
        val savedCollapsed = SpatialLocale.loadSidebarCollapsed(app)
        val savedWorkspace = SpatialWorkspacePrefs.load(app)
        _state.update {
            it.copy(
                selectedLanguageTag = savedLang,
                spatialAppearance = savedAppearance,
                sidebarCollapsed = savedCollapsed,
                savedWorkspace = savedWorkspace,
            )
        }
        val captures = File(app.cacheDir, PhotoCaptureActivity.CAPTURE_DIRECTORY)
        scope.launch(Dispatchers.IO) { sweepPhotoCaptures(captures) }
        sshTunnel.attach(SpaceProTunnelStore(app))
        val restored = connectionCoordinator.restoreSavedHubIfPresent(app)
        if (!restored) {
            probeLocalMacHub()
        }
    }

    fun selectPrimaryDestination(destination: PrimaryDestination, expectedHubGen: Long? = null) {
        val capturedHubGen: Long
        val hadSubwindow: Boolean
        synchronized(runtime.hubStorageLock) {
            if (expectedHubGen != null && runtime.lifecycleGen != expectedHubGen) return
            capturedHubGen = runtime.lifecycleGen
            sessionStreamCoordinator.advanceTerminalNavigationTokenLocked()
            hadSubwindow = _state.value.subwindowMode is SubwindowMode.AgentInspector ||
                _state.value.subwindowMode is SubwindowMode.TerminalPane
            _state.update {
                it.copy(
                    primaryDestination = destination,
                    settingsOpen = false,
                    activeWebDestination = null,
                    forceWebParity = false,
                )
            }
        }
        if (hadSubwindow && runtime.isCurrentHubGen(capturedHubGen)) {
            closeSubwindow(expectedHubGen = capturedHubGen, restoreReturnDestination = false)
        }
        if (runtime.isCurrentHubGen(capturedHubGen)) {
            serverSettingsCoordinator.stopActiveUpdateCheck(expectedHubGen = capturedHubGen)
            swarmBoardCoordinator.reconcileVisibility()
        }
    }

    fun openHubWebDestination(
        destination: HubWebDestination?,
        forceWeb: Boolean = false,
        expectedHubGen: Long? = null,
    ) {
        val capturedHubGen: Long
        val hadTerminalPane: Boolean
        synchronized(runtime.hubStorageLock) {
            if (expectedHubGen != null && runtime.lifecycleGen != expectedHubGen) return
            capturedHubGen = runtime.lifecycleGen
            sessionStreamCoordinator.advanceTerminalNavigationTokenLocked()
            hadTerminalPane = _state.value.subwindowMode is SubwindowMode.TerminalPane
            _state.update {
                it.copy(
                    activeWebDestination = destination,
                    forceWebParity = forceWeb,
                    settingsOpen = false,
                )
            }
        }
        if (hadTerminalPane && runtime.isCurrentHubGen(capturedHubGen)) {
            closeSubwindow(expectedHubGen = capturedHubGen, restoreReturnDestination = false)
        }
        if (!runtime.isCurrentHubGen(capturedHubGen)) return
        synchronized(runtime.hubStorageLock) {
            if (runtime.lifecycleGen == capturedHubGen) {
                reconcileMachinesPeriodicRefreshLocked()
            }
        }
        serverSettingsCoordinator.stopActiveUpdateCheck()
        swarmBoardCoordinator.reconcileVisibility()
        if (destination != null && !forceWeb && destination in NativeSpatialWorkbenchDestinations) {
            if (destination == HubWebDestination.Knowledge) {
                knowledgeAndFilesCoordinator.refreshKnowledge()
            } else {
                refreshHubParity()
            }
        }
    }

    // ---- Knowledge, Files, and Hub Parity Workbenches ----

    fun selectKnowledgeKind(kind: KnowledgeKind) = knowledgeAndFilesCoordinator.selectKnowledgeKind(kind)
    fun refreshKnowledge() = knowledgeAndFilesCoordinator.refreshKnowledge()
    fun updateKnowledgeSearch(query: String) = knowledgeAndFilesCoordinator.updateKnowledgeSearch(query)
    fun openKnowledgeEntry(kind: KnowledgeKind, id: String) = knowledgeAndFilesCoordinator.openKnowledgeEntry(kind, id)
    fun closeKnowledgeEntry() = knowledgeAndFilesCoordinator.closeKnowledgeEntry()
    fun refreshSessionFiles(sessionKey: SessionKey) = knowledgeAndFilesCoordinator.refreshSessionFiles(sessionKey)
    fun toggleSessionFileDiff(sessionKey: SessionKey, path: String, staged: Boolean) =
        knowledgeAndFilesCoordinator.toggleSessionFileDiff(sessionKey, path, staged)

    fun refreshHubParity(automatic: Boolean = false) {
        parityCoordinator.refreshHubParity(coalesceIfActive = automatic)
        machineMetricsCoordinator.refreshNonHourHistories(coalesceIfActive = automatic)
    }
    fun setInboxItemDone(itemId: String, done: Boolean) = parityCoordinator.setInboxItemDone(itemId, done)
    fun loadInboxThread(itemId: String, feedId: String? = null) = parityCoordinator.loadInboxThread(itemId, feedId)
    fun replyToInboxItem(itemId: String, feedId: String? = null, text: String) =
        parityCoordinator.replyToInboxItem(itemId, feedId, text)
    fun loadInboxDoneHistory(limit: Int = 30) = parityCoordinator.loadInboxDoneHistory(limit)
    fun createTodo(title: String) = parityCoordinator.createTodo(title)
    fun setTodoDone(todoId: String, done: Boolean) = parityCoordinator.setTodoDone(todoId, done)
    fun retryTodoTask(todoId: String) = parityCoordinator.retryTodoTask(todoId)
    fun answerTodoAsk(todoId: String, askedAt: String, optionLabel: String) =
        parityCoordinator.answerTodoAsk(todoId, askedAt, optionLabel)
    fun startTodoPlan(planId: String, todoId: String) =
        parityCoordinator.resolveTodoPlan(planId = planId, todoId = todoId, start = true)
    fun dismissTodoPlan(planId: String, todoId: String) =
        parityCoordinator.resolveTodoPlan(planId = planId, todoId = todoId, start = false)
    fun acceptTodoDelivery(todoId: String, askedAt: String) =
        parityCoordinator.acceptTodoDelivery(todoId, askedAt)
    fun refreshSecondOpinionStatus(targetKey: String, manager: String? = null) =
        approvalCoordinator.refreshSecondOpinionStatus(targetKey, manager)
    fun requestSecondOpinion(
        targetKey: String,
        request: persona.core.contracts.SecondOpinionRequest,
        manager: String? = null,
    ) = approvalCoordinator.requestSecondOpinion(targetKey, request, manager)
    fun refreshSavedPrompts(expectedHubGen: Long? = null) = savedPromptsCoordinator.refreshSavedPrompts(expectedHubGen)
    fun saveSavedPrompt(id: String?, name: String, text: String, expectedHubGen: Long? = null) =
        savedPromptsCoordinator.saveSavedPrompt(id = id, rawName = name, rawText = text, expectedHubGen = expectedHubGen)
    fun deleteSavedPrompt(
        id: String,
        expectedName: String? = null,
        expectedText: String? = null,
        expectedHubGen: Long? = null,
    ) = savedPromptsCoordinator.deleteSavedPrompt(id, expectedName, expectedText, expectedHubGen)
    fun moveSavedPrompt(id: String, delta: Int, expectedHubGen: Long? = null) =
        savedPromptsCoordinator.moveSavedPrompt(id, delta, expectedHubGen)
    fun refreshStarredIndex(expectedHubGen: Long? = null) = starredMessagesCoordinator.refreshStarredIndex(expectedHubGen)
    fun refreshStarredList(clearMutationError: Boolean = false, expectedHubGen: Long? = null) =
        starredMessagesCoordinator.refreshStarredList(clearMutationError, expectedHubGen)
    fun retryStarredMutationOrRefresh(expectedHubGen: Long? = null) =
        starredMessagesCoordinator.retryFailedMutationOrRefresh(expectedHubGen)
    fun toggleMessageStar(
        session: Session,
        row: TranscriptRow.MessageRow,
        speakerFallback: String,
        expectedHubGen: Long? = null,
    ) = starredMessagesCoordinator.toggleStar(session, row, speakerFallback, expectedHubGen)
    fun unstarSnapshot(
        snapshot: persona.core.contracts.api.StarredSnapshot,
        expectedHubGen: Long? = null,
    ) = starredMessagesCoordinator.unstarSnapshot(snapshot, expectedHubGen)
    fun openStarredSnapshot(
        snapshot: persona.core.contracts.api.StarredSnapshot,
        expectedHubGen: Long? = null,
    ) = starredMessagesCoordinator.openStarredSnapshot(snapshot, expectedHubGen)
    fun clearHighlightedMessage() {
        _state.update { if (it.highlightedMessageTarget != null) it.copy(highlightedMessageTarget = null) else it }
    }
    fun createNewAssistantChat() = parityCoordinator.createNewAssistantChat()
    suspend fun loadChatImage(
        sessionKey: SessionKey,
        itemId: String,
        expectedHubGen: Long? = null,
    ): ByteArray? = parityCoordinator.loadChatImage(sessionKey, itemId, expectedHubGen)
    suspend fun searchAssistantChats(
        query: String,
        limit: Int = 20,
        expectedHubGen: Long? = null,
    ): List<AssistantSearchResult> = parityCoordinator.searchAssistantChats(query, limit, expectedHubGen)

    // ---- Settings, Quick Switcher, Workspace Restore & Back Navigation ----

    fun openSettings(section: SettingsSection = SettingsSection.Connection) {
        sessionStreamCoordinator.bumpTerminalNavigationToken()
        if (_state.value.subwindowMode is SubwindowMode.AgentInspector ||
            _state.value.subwindowMode is SubwindowMode.TerminalPane
        ) closeSubwindow()
        synchronized(runtime.hubStorageLock) {
            _state.update { it.copy(settingsOpen = true, settingsSection = section, activeWebDestination = null) }
            reconcileMachinesPeriodicRefreshLocked()
        }
        if (section != SettingsSection.Connection) {
            serverSettingsCoordinator.stopActiveUpdateCheck()
        }
        swarmBoardCoordinator.reconcileVisibility()
    }

    fun closeSettings() {
        synchronized(runtime.hubStorageLock) {
            _state.update { it.copy(settingsOpen = false) }
            reconcileMachinesPeriodicRefreshLocked()
        }
        serverSettingsCoordinator.stopActiveUpdateCheck()
        swarmBoardCoordinator.reconcileVisibility()
    }

    // ---- Native Agent Mode Controls (Wave 15, strictly Agents surfaces) ----

    internal var chatActionsOverrideForTest: persona.core.contracts.api.ChatActions?
        get() = agentModesCoordinator.chatActionsOverride
        set(value) { agentModesCoordinator.chatActionsOverride = value }

    internal var creationServiceOverrideForTest: persona.core.contracts.api.AgentCreationService?
        get() = agentModesCoordinator.creationServiceOverride
        set(value) { agentModesCoordinator.creationServiceOverride = value }

    fun prepareAgentModes(sessionKey: SessionKey, forceRefresh: Boolean = false) =
        agentModesCoordinator.prepareForSession(sessionKey, forceRefresh)

    fun setAgentPermissionMode(sessionKey: SessionKey, mode: String, expectedHubGen: Long? = null) =
        agentModesCoordinator.setPermissionMode(sessionKey, mode, expectedHubGen)

    fun setAgentModelAndEffort(
        sessionKey: SessionKey,
        modelId: String,
        effort: String?,
        expectedHubGen: Long? = null,
    ) = agentModesCoordinator.setModelAndEffort(sessionKey, modelId, effort, expectedHubGen)

    fun setAgentEffortOnly(sessionKey: SessionKey, effort: String, expectedHubGen: Long? = null) =
        agentModesCoordinator.setEffortOnly(sessionKey, effort, expectedHubGen)

    fun setAgentSpeedTier(sessionKey: SessionKey, speedId: String, expectedHubGen: Long? = null) =
        agentModesCoordinator.setSpeedTier(sessionKey, speedId, expectedHubGen)

    fun setAgentUltracode(sessionKey: SessionKey, enabled: Boolean, expectedHubGen: Long? = null) =
        agentModesCoordinator.setUltracode(sessionKey, enabled, expectedHubGen)

    fun dismissAgentUltracodeLost(sessionKey: SessionKey, expectedHubGen: Long? = null) =
        agentModesCoordinator.dismissUltracodeLost(sessionKey, expectedHubGen)

    fun attachAgentSession(sessionKey: SessionKey, expectedHubGen: Long? = null) =
        agentModesCoordinator.attachSession(sessionKey, expectedHubGen)

    fun verifyUncertainAgentMode(sessionKey: SessionKey) =
        agentModesCoordinator.verifyUncertainModeChange(sessionKey)

    fun dismissAgentModeError(sessionKey: SessionKey) =
        agentModesCoordinator.dismissError(sessionKey)

    // ---- Native Live Swarm Board Monitor (Wave 17) ----

    internal var swarmBoardApiOverrideForTest: persona.core.contracts.api.SwarmBoardApi?
        get() = swarmBoardCoordinator.swarmBoardApiOverride
        set(value) { swarmBoardCoordinator.swarmBoardApiOverride = value }

    internal fun setSwarmPollDelaysForTest(activeMs: Long, catchupMs: Long) {
        swarmBoardCoordinator.pollActiveDelayMs = activeMs
        swarmBoardCoordinator.pollCatchupDelayMs = catchupMs
    }

    internal fun setSwarmProbeClockForTest(cooldownMs: Long, clockMs: () -> Long) {
        swarmBoardCoordinator.probeCooldownMs = cooldownMs
        swarmBoardCoordinator.clockMs = clockMs
    }

    internal fun simulateSwarmHubReconnectedForTest(expectedHubGen: Long? = null) {
        val gen = expectedHubGen ?: synchronized(runtime.hubStorageLock) { runtime.lifecycleGen }
        swarmBoardCoordinator.onHubReconnected(gen)
    }

    internal fun simulateSwarmLiveActivityForTest(expectedHubGen: Long? = null) {
        val gen = expectedHubGen ?: synchronized(runtime.hubStorageLock) { runtime.lifecycleGen }
        swarmBoardCoordinator.reprobeVisibleSessions(gen, force = false)
    }

    internal fun currentHubGenForTest(): Long = synchronized(runtime.hubStorageLock) { runtime.lifecycleGen }

    internal fun openWorkerSessionWithGenForTest(
        sessionKey: SessionKey,
        title: String,
        expectedHubGen: Long,
    ): Boolean = sessionStreamCoordinator.openAgentWorkerSession(
        sessionKey = sessionKey,
        title = title,
        tab = SubwindowTab.Chat,
        expectedHubGen = expectedHubGen,
    )

    internal fun probeSwarmSummaryWithGenForTest(session: Session, force: Boolean = false, expectedHubGen: Long) =
        swarmBoardCoordinator.probeSummary(session, force = force, expectedHubGen = expectedHubGen)

    internal fun ensureStarredStubForTest(sessionKey: SessionKey, title: String) =
        sessionStreamCoordinator.ensureAgentSessionStub(sessionKey, title)

    fun probeSwarmSummary(session: Session, force: Boolean = false, expectedHubGen: Long? = null) =
        swarmBoardCoordinator.probeSummary(session, force = force, expectedHubGen = expectedHubGen)

    fun openSwarmBoard(session: Session, initialMember: String? = null, expectedHubGen: Long? = null) =
        swarmBoardCoordinator.openBoard(session, initialMember = initialMember, expectedHubGen = expectedHubGen)

    fun closeSwarmBoard() = swarmBoardCoordinator.closeBoard()

    fun reconcileSwarmBoardVisibility() = swarmBoardCoordinator.reconcileVisibility()
    fun setMainCockpitSwarmVisible(visible: Boolean) = swarmBoardCoordinator.setMainCockpitVisible(visible)

    fun refreshSwarmBoard() = swarmBoardCoordinator.refreshOpenBoard()

    fun selectSwarmMemberFilter(memberName: String?) =
        swarmBoardCoordinator.selectMemberFilter(memberName)

    fun selectSwarmThreadFilter(threadKey: String?) =
        swarmBoardCoordinator.selectThreadFilter(threadKey)

    fun toggleSwarmOnlyNew() = swarmBoardCoordinator.toggleOnlyNew()

    fun toggleSwarmGoalExpanded() = swarmBoardCoordinator.toggleGoalExpanded()

    fun openSwarmMemberSession(
        member: persona.core.contracts.SwarmMember,
        expectedOpenGeneration: Long? = null,
    ): Boolean = swarmBoardCoordinator.openMemberSession(member, expectedOpenGeneration)

    // ---- Wave 19: Native Server Updates, Paired Devices & Notification Quiet Hours ----

    internal var hubUpdatesOverrideForTest: persona.core.contracts.api.HubUpdates?
        get() = serverSettingsCoordinator.hubUpdatesOverride
        set(value) { serverSettingsCoordinator.hubUpdatesOverride = value }

    internal var deviceSettingsOverrideForTest: persona.core.contracts.api.DeviceSettings?
        get() = serverSettingsCoordinator.deviceSettingsOverride
        set(value) { serverSettingsCoordinator.deviceSettingsOverride = value }

    fun refreshServerUpdates(expectedHubGen: Long? = null) =
        serverSettingsCoordinator.refreshUpdates(expectedHubGen)

    fun checkServerUpdates(expectedHubGen: Long? = null) =
        serverSettingsCoordinator.checkForUpdates(expectedHubGen)

    fun stopServerUpdateCheck(expectedHubGen: Long? = null) =
        serverSettingsCoordinator.stopActiveUpdateCheck(expectedHubGen)

    fun startServerUpdate(
        now: Boolean = false,
        expectedHubGen: Long? = null,
        expectedCandidate: UpdateCandidateFingerprint? = null,
    ) = serverSettingsCoordinator.startServerUpdate(now, expectedHubGen, expectedCandidate)

    fun confirmClientCompatUpdate(
        expectedConfirmToken: String,
        expectedHubGen: Long? = null,
        expectedCandidate: UpdateCandidateFingerprint? = null,
    ) = serverSettingsCoordinator.confirmClientCompatUpdate(expectedConfirmToken, expectedHubGen, expectedCandidate)

    fun dismissClientCompatConfirmation(
        expectedHubGen: Long? = null,
        expectedConfirmToken: String? = null,
        expectedCandidate: UpdateCandidateFingerprint? = null,
    ) = serverSettingsCoordinator.dismissClientCompatConfirmation(expectedHubGen, expectedConfirmToken, expectedCandidate)

    fun setServerAutoUpdate(
        enabled: Boolean,
        expectedHubGen: Long? = null,
        expectedSource: String? = null,
    ) = serverSettingsCoordinator.setAutoUpdateEnabled(enabled, expectedHubGen, expectedSource)

    fun cancelServerUpdate(
        expectedHubGen: Long? = null,
        expectedTarget: UpdateCancelTarget? = null,
    ) = serverSettingsCoordinator.cancelServerUpdate(expectedHubGen, expectedTarget)

    fun refreshPairedDevices(expectedHubGen: Long? = null) =
        serverSettingsCoordinator.refreshPairedDevices(expectedHubGen)

    fun requestRevokePairedDevice(deviceId: String, expectedHubGen: Long? = null) =
        serverSettingsCoordinator.requestRevokeDevice(deviceId, expectedHubGen)

    fun confirmRevokePairedDevice(deviceId: String, expectedHubGen: Long? = null) =
        serverSettingsCoordinator.confirmRevokeDevice(deviceId, expectedHubGen)

    fun dismissRevokePairedDevice(expectedHubGen: Long? = null) =
        serverSettingsCoordinator.dismissRevokeDeviceConfirmation(expectedHubGen)

    fun refreshServerNotifications(expectedHubGen: Long? = null) =
        serverSettingsCoordinator.refreshNotifications(expectedHubGen)

    fun setLowDistractionMode(enabled: Boolean, expectedHubGen: Long? = null) =
        serverSettingsCoordinator.setLowDistraction(enabled, expectedHubGen)

    fun updateQuietHoursDraft(
        draft: QuietHoursDraft?,
        expectedHubGen: Long? = null,
    ) = serverSettingsCoordinator.updateQuietHoursDraft(draft, expectedHubGen)

    fun saveQuietHours(
        enabled: Boolean,
        start: String,
        end: String,
        expectedHubGen: Long? = null,
    ): QuietHoursValidation = serverSettingsCoordinator.saveQuietHours(enabled, start, end, expectedHubGen)

    fun updateServerNotificationPrefs(
        input: Boolean? = null,
        done: persona.core.contracts.api.DoneNotification? = null,
        expectedHubGen: Long? = null,
    ) = serverSettingsCoordinator.updateNotificationPrefs(input, done, expectedHubGen)

    fun openQuickSwitcher() {
        var opened = false
        _state.update {
            if (it.quickSwitcherAvailable) {
                opened = true
                it.copy(quickSwitcherOpen = true)
            } else it
        }
        if (opened && _state.value.starredMessages.supported) {
            starredMessagesCoordinator.refreshStarredList()
        }
    }

    fun closeQuickSwitcher() {
        _state.update { if (it.quickSwitcherOpen) it.copy(quickSwitcherOpen = false) else it }
    }

    fun toggleQuickSwitcher() {
        var opened = false
        _state.update {
            if (it.quickSwitcherAvailable) {
                val next = !it.quickSwitcherOpen
                opened = next
                it.copy(quickSwitcherOpen = next)
            } else it
        }
        if (opened && _state.value.starredMessages.supported) {
            starredMessagesCoordinator.refreshStarredList()
        }
    }

    fun focusComputerAgents(machineId: String, expectedHubGen: Long? = null) {
        if (machineId.isNotBlank() && _state.value.settingsOpen) {
            serverSettingsCoordinator.stopActiveUpdateCheck(expectedHubGen = expectedHubGen)
        }
        sessionStreamCoordinator.focusComputerAgents(machineId, expectedHubGen)
    }

    fun restoreSavedWorkspace(
        context: Context?,
        expectedHubGen: Long? = null,
        requireCompanionTarget: Boolean = false,
    ): Boolean {
        val capturedHubGen: Long
        val capturedLayoutVersion: Long
        val capturedPresetVersion: Long
        val resolved: SpatialWorkspaceSnapshot
        val screenMachine: Machine?
        val overviewAlreadyOpen: Boolean
        val hadSubwindow: Boolean
        val isFocusRestore: Boolean
        val detachedToClose: Set<SessionKey>
        val screensToClose: Set<String>
        var focusCleanupDelta: SubscriptionWireDelta? = null
        synchronized(runtime.hubStorageLock) {
            if (expectedHubGen != null && runtime.lifecycleGen != expectedHubGen) return false
            val current = _state.value
            if (current.workspaceMode == WorkspaceMode.Unpaired) return false
            resolved = SpatialWorkspacePrefs.resolveAvailable(
                snapshot = current.savedWorkspace,
                state = current,
                requireCompanionTarget = requireCompanionTarget,
            ) ?: return false
            capturedHubGen = runtime.lifecycleGen
            workspaceLayoutVersion += 1L
            capturedLayoutVersion = workspaceLayoutVersion
            presetLayoutVersion += 1L
            capturedPresetVersion = presetLayoutVersion
            overviewAlreadyOpen = current.overviewWindowOpen
            hadSubwindow = current.subwindowMode != SubwindowMode.None
            screenMachine = resolved.remoteScreenMachineId?.let { id ->
                current.machineById[id]?.takeIf { it.online }
            }
            val restoredDestination = resolved.primaryDestination ?: when (resolved.activePreset) {
                SpatialDeskPresetKind.Focus -> PrimaryDestination.Assistant
                SpatialDeskPresetKind.MultiAgentCommand -> PrimaryDestination.Agents
                SpatialDeskPresetKind.DualReview ->
                    if (current.agentSessions.any(current::isSessionNeedsYou)) PrimaryDestination.Agents else PrimaryDestination.Assistant
                null -> null
            }
            isFocusRestore = resolved.activePreset == SpatialDeskPresetKind.Focus && !resolved.hasCompanionTarget
            val prunedPresetDetached: Set<SessionKey>
            val prunedPresetScreens: Set<String>
            if (isFocusRestore) {
                prunedPresetDetached = emptySet()
                prunedPresetScreens = emptySet()
                detachedToClose = buildSet {
                    addAll(sessionStreamCoordinator.collectAndMarkDetachedExcludedForFocusLocked())
                    current.poppedAgentWindowKey?.let(::add)
                }
                screensToClose = buildSet {
                    runtime.attachedRemoteScreens.forEach { add(it.machineId) }
                    current.activeRemoteScreenMachineId?.let(::add)
                    addAll(current.remoteScreenTargets.keys)
                }
                runtime.overviewExcludedByFocus = true
                runtime.overviewFocusEpoch += 1L
                runtime.pendingOverviewLaunch = null
                runtime.remoteScreenFocusEpoch += 1L
                runtime.pendingRemoteScreenLaunches.clear()
                runtime.activeRemoteScreenLaunchToken = null
                runtime.relocalizedMountedRemoteScreens.clear()
            } else {
                detachedToClose = emptySet()
                screensToClose = emptySet()
                prunedPresetDetached = sessionStreamCoordinator.pruneSupersededPresetLaunchesLocked(capturedPresetVersion)
                prunedPresetScreens = pruneSupersededPresetRemoteScreensLocked(capturedPresetVersion)
                if (resolved.overviewOpen) {
                    runtime.overviewExcludedByFocus = false
                } else {
                    runtime.pendingOverviewLaunch = null
                }
            }
            sessionStreamCoordinator.advanceTerminalNavigationTokenLocked()
            _state.update {
                val nextActiveRemoteScreenId = when {
                    isFocusRestore -> null
                    it.activeRemoteScreenMachineId != null && it.activeRemoteScreenMachineId in prunedPresetScreens ->
                        fallbackOnlineRemoteScreenIdLocked(it, markPromoted = true)
                    else -> it.activeRemoteScreenMachineId
                }
                val nextPoppedAgentKey = when {
                    isFocusRestore -> null
                    it.poppedAgentWindowKey != null && it.poppedAgentWindowKey in prunedPresetDetached -> null
                    else -> it.poppedAgentWindowKey
                }
                it.copy(
                    primaryDestination = restoredDestination ?: it.primaryDestination,
                    sidebarCollapsed = resolved.sidebarCollapsed ?: it.sidebarCollapsed,
                    activeDeskPreset = resolved.activePreset ?: it.activeDeskPreset,
                    selectedMachineFilterId = if (resolved.activePreset != null || resolved.primaryDestination != null) {
                        resolved.selectedMachineId
                    } else {
                        resolved.selectedMachineId ?: it.selectedMachineFilterId
                    },
                    agentFilter = resolved.agentFilter ?: it.agentFilter,
                    settingsOpen = false,
                    activeWebDestination = null,
                    forceWebParity = false,
                    quickSwitcherOpen = false,
                    poppedAgentWindowKey = nextPoppedAgentKey,
                    detachedFocusEpoch = sessionStreamCoordinator.detachedFocusEpochLocked(),
                    activeRemoteScreenMachineId = nextActiveRemoteScreenId,
                    remoteScreenFocusEpoch = runtime.remoteScreenFocusEpoch,
                    overviewExcludedByFocus = runtime.overviewExcludedByFocus,
                    overviewFocusEpoch = runtime.overviewFocusEpoch,
                )
            }
            reconcileMachinesPeriodicRefreshLocked()
            if (isFocusRestore) {
                focusCleanupDelta = sessionStreamCoordinator.cleanupFocusExcludedDetachedLocked(detachedToClose)
            } else if (prunedPresetDetached.isNotEmpty()) {
                focusCleanupDelta = sessionStreamCoordinator.cleanupFocusExcludedDetachedLocked(prunedPresetDetached)
            }
        }
        focusCleanupDelta?.let(sessionStreamCoordinator::dispatchWireDelta)
        if (hadSubwindow && isCurrentWorkspaceLayout(capturedHubGen, capturedLayoutVersion)) {
            closeSubwindow(expectedHubGen = capturedHubGen, restoreReturnDestination = false)
        }
        resolved.activeAssistantSessionKey?.let { key ->
            if (isCurrentWorkspaceLayout(capturedHubGen, capturedLayoutVersion)) {
                selectAssistantSession(key, expectedHubGen = capturedHubGen)
            }
        }
        if (context != null) {
            resolved.normalizedDetachedKeys.forEach { key ->
                if (!isCurrentWorkspaceLayout(capturedHubGen, capturedLayoutVersion)) return true
                popOutAgentWindow(
                    context = context,
                    sessionKey = key,
                    expectedHubGen = capturedHubGen,
                    expectedLayoutVersion = capturedPresetVersion,
                )
            }
            if (screenMachine != null && isCurrentWorkspaceLayout(capturedHubGen, capturedLayoutVersion)) {
                openRemoteScreenWindow(
                    context = context,
                    machine = screenMachine,
                    expectedHubGen = capturedHubGen,
                    expectedLayoutVersion = capturedPresetVersion,
                )
            }
            if (isFocusRestore && isCurrentWorkspaceLayout(capturedHubGen, capturedLayoutVersion)) {
                val (staleDetachedEpoch, staleScreenEpoch) = synchronized(runtime.hubStorageLock) {
                    (sessionStreamCoordinator.detachedFocusEpochLocked() - 1L).coerceAtLeast(0L) to
                        (runtime.remoteScreenFocusEpoch - 1L).coerceAtLeast(0L)
                }
                closeExcludedOverviewWindowIfStale(context)
                detachedToClose.forEach { key ->
                    if (isCurrentWorkspaceLayout(capturedHubGen, capturedLayoutVersion)) {
                        closeExcludedDetachedAgentWindowIfStale(context, key, excludedFocusEpoch = staleDetachedEpoch)
                    }
                }
                screensToClose.forEach { machineId ->
                    if (isCurrentWorkspaceLayout(capturedHubGen, capturedLayoutVersion)) {
                        closeExcludedRemoteScreenWindowIfStale(context, machineId, excludedFocusEpoch = staleScreenEpoch)
                    }
                }
            } else if (resolved.overviewOpen && isCurrentWorkspaceLayout(capturedHubGen, capturedLayoutVersion)) {
                triggerOverviewOpenOrRecall(
                    context = context,
                    alreadyOpen = overviewAlreadyOpen,
                    capturedHubGen = capturedHubGen,
                    capturedLayoutVersion = capturedLayoutVersion,
                )
            }
        }
        if (runtime.isCurrentHubGen(capturedHubGen)) {
            swarmBoardCoordinator.reconcileVisibility()
        }
        return true
    }

    private fun isCurrentWorkspaceLayout(expectedHubGen: Long, expectedLayoutVersion: Long): Boolean =
        synchronized(runtime.hubStorageLock) {
            runtime.lifecycleGen == expectedHubGen && workspaceLayoutVersion == expectedLayoutVersion
        }

    // ---- Wave 18: Overview Glance v2 Telemetry & Spatial Desk Workspace Presets ----

    internal var machineMetricsApiOverrideForTest: persona.core.contracts.api.MachineMetricsApi?
        get() = machineMetricsCoordinator.metricsApiOverride
        set(value) { machineMetricsCoordinator.metricsApiOverride = value }

    fun loadMachineMetricsHistory(
        machineId: String,
        range: persona.core.contracts.MetricRange,
        expectedHubGen: Long? = null,
        coalesceIfActive: Boolean = false,
    ) = machineMetricsCoordinator.loadMachineHistory(
        machineId = machineId,
        range = range,
        expectedHubGen = expectedHubGen,
        coalesceIfActive = coalesceIfActive,
    )

    fun attachMachineHistoryTrendConsumer(machineId: String): Long =
        machineMetricsCoordinator.attachHistoryTrendConsumer(machineId)

    fun detachMachineHistoryTrendConsumer(machineId: String, consumerId: Long) =
        machineMetricsCoordinator.detachHistoryTrendConsumer(machineId, consumerId)

    fun attachMachinesWorkbench(expectedHubGen: Long? = null): Long? = synchronized(runtime.hubStorageLock) {
        if (expectedHubGen != null && runtime.lifecycleGen != expectedHubGen) return null
        val id = ++runtime.nextMachinesWorkbenchAttachmentId
        runtime.attachedMachinesWorkbenches += id
        reconcileMachinesPeriodicRefreshLocked()
        id
    }

    fun detachMachinesWorkbench(attachmentId: Long) {
        synchronized(runtime.hubStorageLock) {
            if (!runtime.attachedMachinesWorkbenches.remove(attachmentId)) return
            reconcileMachinesPeriodicRefreshLocked()
        }
    }

    /** Caller MUST hold [runtime.hubStorageLock]. */
    private fun shouldRunMachinesPeriodicRefreshLocked(): Boolean {
        val current = _state.value
        val mode = current.workspaceMode
        val liveEligible = mode is WorkspaceMode.Live &&
            mode.connectionState != ConnectionState.Revoked
        if (!liveEligible) return false
        if (runtime.attachedMachinesWorkbenches.isEmpty()) return false
        if (current.activeWebDestination != HubWebDestination.Machines || current.settingsOpen || current.forceWebParity) {
            return false
        }
        val overviewDriving = !runtime.overviewExcludedByFocus &&
            runtime.attachedOverviews.any { it.focusEpoch >= runtime.overviewFocusEpoch }
        return !overviewDriving
    }

    /** Caller MUST hold [runtime.hubStorageLock]. */
    private fun reconcileMachinesPeriodicRefreshLocked() {
        if (!shouldRunMachinesPeriodicRefreshLocked()) {
            runtime.machinesPeriodicRefreshJob?.cancel()
            runtime.machinesPeriodicRefreshJob = null
            return
        }
        if (runtime.machinesPeriodicRefreshJob?.isActive == true) return
        val capturedHubGen = runtime.lifecycleGen
        val activeScope = runtime.hubCoroutineScope ?: scope
        runtime.machinesPeriodicRefreshJob = activeScope.launch {
            while (isActive) {
                delay(MACHINES_PERIODIC_REFRESH_MS)
                val stillEligible = synchronized(runtime.hubStorageLock) {
                    runtime.lifecycleGen == capturedHubGen && shouldRunMachinesPeriodicRefreshLocked()
                }
                if (!stillEligible) break
                refreshHubParity(automatic = true)
            }
        }
    }

    fun applyDeskPreset(
        context: Context?,
        preset: SpatialDeskPresetKind,
        expectedHubGen: Long? = null,
    ): SpatialDeskPresetPlan? {
        val capturedHubGen: Long
        val capturedLayoutVersion: Long
        val capturedPresetVersion: Long
        val capturedHubId: String?
        val plan: SpatialDeskPresetPlan
        val hadSubwindow: Boolean
        val overviewAlreadyOpen: Boolean
        val isFocusPreset: Boolean
        val detachedToClose: Set<SessionKey>
        val screensToClose: Set<String>
        var focusCleanupDelta: SubscriptionWireDelta? = null
        var nextSavedSnapshot: SpatialWorkspaceSnapshot? = null
        synchronized(runtime.hubStorageLock) {
            if (expectedHubGen != null && runtime.lifecycleGen != expectedHubGen) return null
            val current = _state.value
            if (current.workspaceMode == WorkspaceMode.Unpaired) return null
            capturedHubGen = runtime.lifecycleGen
            workspaceLayoutVersion += 1L
            capturedLayoutVersion = workspaceLayoutVersion
            presetLayoutVersion += 1L
            capturedPresetVersion = presetLayoutVersion
            capturedHubId = runtime.currentWorkspaceHubIdLocked()
            plan = SpatialDeskPresetsModel.planFor(preset, current)
            hadSubwindow = current.subwindowMode != SubwindowMode.None
            overviewAlreadyOpen = current.overviewWindowOpen
            isFocusPreset = preset == SpatialDeskPresetKind.Focus
            val prunedPresetDetached: Set<SessionKey>
            val prunedPresetScreens: Set<String>
            if (isFocusPreset) {
                prunedPresetDetached = emptySet()
                prunedPresetScreens = emptySet()
                detachedToClose = buildSet {
                    addAll(sessionStreamCoordinator.collectAndMarkDetachedExcludedForFocusLocked())
                    current.poppedAgentWindowKey?.let(::add)
                }
                screensToClose = buildSet {
                    runtime.attachedRemoteScreens.forEach { add(it.machineId) }
                    current.activeRemoteScreenMachineId?.let(::add)
                    addAll(current.remoteScreenTargets.keys)
                }
                runtime.overviewExcludedByFocus = true
                runtime.overviewFocusEpoch += 1L
                runtime.pendingOverviewLaunch = null
                runtime.remoteScreenFocusEpoch += 1L
                runtime.pendingRemoteScreenLaunches.clear()
                runtime.activeRemoteScreenLaunchToken = null
                runtime.relocalizedMountedRemoteScreens.clear()
            } else {
                detachedToClose = emptySet()
                screensToClose = emptySet()
                prunedPresetDetached = sessionStreamCoordinator.pruneSupersededPresetLaunchesLocked(capturedPresetVersion)
                prunedPresetScreens = pruneSupersededPresetRemoteScreensLocked(capturedPresetVersion)
                if (plan.openOverviewWindow) {
                    runtime.overviewExcludedByFocus = false
                } else {
                    runtime.pendingOverviewLaunch = null
                }
            }
            sessionStreamCoordinator.advanceTerminalNavigationTokenLocked()
            _state.update { ui ->
                val updatedSnapshot = SpatialWorkspaceSnapshot(
                    detachedAgentKey = plan.detachedAgentKeys.firstOrNull(),
                    detachedAgentKeys = plan.detachedAgentKeys,
                    remoteScreenMachineId = plan.remoteScreenMachine?.id,
                    overviewOpen = plan.openOverviewWindow,
                    sidebarCollapsed = plan.sidebarCollapsed,
                    activeAssistantSessionKey = plan.focusAssistantKey,
                    selectedMachineId = plan.selectedMachineFilterId,
                    agentFilter = plan.agentFilter ?: ui.agentFilter,
                    activePreset = preset,
                    primaryDestination = plan.primaryDestination,
                ).takeIf { it.hasAnyPreference }
                nextSavedSnapshot = updatedSnapshot
                val nextActiveRemoteScreenId = when {
                    isFocusPreset -> null
                    ui.activeRemoteScreenMachineId != null && ui.activeRemoteScreenMachineId in prunedPresetScreens ->
                        fallbackOnlineRemoteScreenIdLocked(ui, markPromoted = true)
                    else -> ui.activeRemoteScreenMachineId
                }
                val nextPoppedAgentKey = when {
                    isFocusPreset -> null
                    ui.poppedAgentWindowKey != null && ui.poppedAgentWindowKey in prunedPresetDetached -> null
                    else -> ui.poppedAgentWindowKey
                }
                ui.copy(
                    primaryDestination = plan.primaryDestination,
                    sidebarCollapsed = plan.sidebarCollapsed,
                    settingsOpen = false,
                    activeWebDestination = null,
                    forceWebParity = false,
                    quickSwitcherOpen = false,
                    selectedMachineFilterId = plan.selectedMachineFilterId,
                    agentFilter = plan.agentFilter ?: ui.agentFilter,
                    activeDeskPreset = preset,
                    savedWorkspace = updatedSnapshot,
                    poppedAgentWindowKey = nextPoppedAgentKey,
                    detachedFocusEpoch = sessionStreamCoordinator.detachedFocusEpochLocked(),
                    activeRemoteScreenMachineId = nextActiveRemoteScreenId,
                    remoteScreenFocusEpoch = runtime.remoteScreenFocusEpoch,
                    overviewExcludedByFocus = runtime.overviewExcludedByFocus,
                    overviewFocusEpoch = runtime.overviewFocusEpoch,
                )
            }
            reconcileMachinesPeriodicRefreshLocked()
            if (isFocusPreset) {
                focusCleanupDelta = sessionStreamCoordinator.cleanupFocusExcludedDetachedLocked(detachedToClose)
            } else if (prunedPresetDetached.isNotEmpty()) {
                focusCleanupDelta = sessionStreamCoordinator.cleanupFocusExcludedDetachedLocked(prunedPresetDetached)
            }
        }
        focusCleanupDelta?.let(sessionStreamCoordinator::dispatchWireDelta)
        if (hadSubwindow && isCurrentWorkspaceLayout(capturedHubGen, capturedLayoutVersion)) {
            closeSubwindow(expectedHubGen = capturedHubGen, restoreReturnDestination = false)
        }
        plan.focusAssistantKey?.let { key ->
            if (isCurrentWorkspaceLayout(capturedHubGen, capturedLayoutVersion)) {
                selectAssistantSession(key, expectedHubGen = capturedHubGen)
            }
        }
        if (context != null && isCurrentWorkspaceLayout(capturedHubGen, capturedLayoutVersion)) {
            if (isFocusPreset) {
                val (staleDetachedEpoch, staleScreenEpoch) = synchronized(runtime.hubStorageLock) {
                    (sessionStreamCoordinator.detachedFocusEpochLocked() - 1L).coerceAtLeast(0L) to
                        (runtime.remoteScreenFocusEpoch - 1L).coerceAtLeast(0L)
                }
                closeExcludedOverviewWindowIfStale(context)
                detachedToClose.forEach { key ->
                    if (isCurrentWorkspaceLayout(capturedHubGen, capturedLayoutVersion)) {
                        closeExcludedDetachedAgentWindowIfStale(context, key, excludedFocusEpoch = staleDetachedEpoch)
                    }
                }
                screensToClose.forEach { machineId ->
                    if (isCurrentWorkspaceLayout(capturedHubGen, capturedLayoutVersion)) {
                        closeExcludedRemoteScreenWindowIfStale(context, machineId, excludedFocusEpoch = staleScreenEpoch)
                    }
                }
            } else if (plan.openOverviewWindow) {
                triggerOverviewOpenOrRecall(
                    context = context,
                    alreadyOpen = overviewAlreadyOpen,
                    capturedHubGen = capturedHubGen,
                    capturedLayoutVersion = capturedLayoutVersion,
                )
            }
            plan.detachedAgentKeys.forEach { key ->
                if (!isCurrentWorkspaceLayout(capturedHubGen, capturedLayoutVersion)) return plan
                popOutAgentWindow(
                    context = context,
                    sessionKey = key,
                    expectedHubGen = capturedHubGen,
                    expectedLayoutVersion = capturedPresetVersion,
                )
            }
            plan.remoteScreenMachine?.let { machine ->
                if (isCurrentWorkspaceLayout(capturedHubGen, capturedLayoutVersion)) {
                    openRemoteScreenWindow(
                        context = context,
                        machine = machine,
                        expectedHubGen = capturedHubGen,
                        expectedLayoutVersion = capturedPresetVersion,
                    )
                }
            }
        }
        val targetContext = context ?: runtime.appContext
        if (targetContext != null && isCurrentWorkspaceLayout(capturedHubGen, capturedLayoutVersion)) {
            SpatialWorkspacePrefs.save(targetContext, nextSavedSnapshot ?: SpatialWorkspaceSnapshot(), hubId = capturedHubId)
        }
        if (runtime.isCurrentHubGen(capturedHubGen)) {
            swarmBoardCoordinator.reconcileVisibility()
        }
        return plan
    }

    fun saveCurrentDeskLayout(
        context: Context?,
        expectedHubGen: Long? = null,
    ): SpatialWorkspaceSnapshot? {
        val capturedHubGen: Long
        val capturedHubId: String?
        val captured: SpatialWorkspaceSnapshot
        synchronized(runtime.hubStorageLock) {
            if (expectedHubGen != null && runtime.lifecycleGen != expectedHubGen) return null
            val current = _state.value
            if (current.workspaceMode == WorkspaceMode.Unpaired) return null
            capturedHubGen = runtime.lifecycleGen
            capturedHubId = runtime.currentWorkspaceHubIdLocked()
            val detachedKeys = sessionStreamCoordinator.saveableDetachedWindowKeysLocked(includePendingLaunches = true)
            val hasValidPendingOverview = runtime.pendingOverviewLaunch?.let { pending ->
                !runtime.overviewExcludedByFocus &&
                    pending.hubGen == capturedHubGen &&
                    pending.layoutVersion == workspaceLayoutVersion &&
                    pending.focusEpoch >= runtime.overviewFocusEpoch
            } == true
            val saveableOverviewOpen = !runtime.overviewExcludedByFocus &&
                (current.overviewWindowOpen || hasValidPendingOverview)
            val effectiveActiveScreenId = current.activeRemoteScreenMachineId?.takeIf { id ->
                id in current.onlineMachineIds
            } ?: fallbackOnlineRemoteScreenIdLocked(current)
            captured = SpatialDeskPresetsModel.captureCurrentSnapshot(
                state = current.copy(activeRemoteScreenMachineId = effectiveActiveScreenId),
                attachedDetachedKeys = detachedKeys,
                overviewOpen = saveableOverviewOpen,
            )
            _state.update { ui ->
                ui.copy(savedWorkspace = captured.takeIf { it.hasAnyPreference })
            }
        }
        val targetContext = context ?: runtime.appContext
        if (targetContext != null && runtime.isCurrentHubGen(capturedHubGen)) {
            SpatialWorkspacePrefs.save(targetContext, captured, hubId = capturedHubId)
        }
        return captured
    }

    fun clearSavedDeskLayout(
        context: Context?,
        expectedHubGen: Long? = null,
    ) {
        val capturedHubGen: Long
        val capturedHubId: String?
        synchronized(runtime.hubStorageLock) {
            if (expectedHubGen != null && runtime.lifecycleGen != expectedHubGen) return
            capturedHubGen = runtime.lifecycleGen
            capturedHubId = runtime.currentWorkspaceHubIdLocked()
            _state.update { it.copy(savedWorkspace = null, activeDeskPreset = null) }
        }
        val targetContext = context ?: runtime.appContext ?: return
        if (runtime.isCurrentHubGen(capturedHubGen)) {
            SpatialWorkspacePrefs.save(targetContext, SpatialWorkspaceSnapshot(), hubId = capturedHubId)
        }
    }

    fun handleBackNavigation(): Boolean {
        val current = _state.value
        if (current.quickSwitcherOpen) {
            closeQuickSwitcher()
            return true
        }
        if (SpatialSwarmBoardModel.isOpenInMainCockpit(current)) {
            closeSwarmBoard()
            return true
        }
        if (current.subwindowMode != SubwindowMode.None) {
            closeSubwindow()
            return true
        }
        if (current.settingsOpen) {
            closeSettings()
            return true
        }
        if (current.activeWebDestination != null) {
            openHubWebDestination(null)
            return true
        }
        return false
    }

    fun selectSettingsSection(section: SettingsSection) {
        _state.update { it.copy(settingsSection = section) }
        if (section != SettingsSection.Connection) {
            serverSettingsCoordinator.stopActiveUpdateCheck()
        }
    }

    fun openManualPairingSettings() {
        sessionStreamCoordinator.bumpTerminalNavigationToken()
        _state.update { it.copy(settingsOpen = true, settingsSection = SettingsSection.Connection, activeWebDestination = null) }
        swarmBoardCoordinator.reconcileVisibility()
    }

    fun updatePairingLinkInput(value: String) {
        _state.update { it.copy(pairingLinkInput = value, pairingStatus = PairingStatus.Idle) }
    }

    fun updatePairingTokenInput(value: String) {
        _state.update { it.copy(pairingTokenInput = value, pairingStatus = PairingStatus.Idle) }
    }

    fun setLanguageSelection(context: Context, tag: String) {
        SpatialLocale.saveSelection(context, tag)
        val inDemo = synchronized(runtime.hubStorageLock) {
            _state.update { it.copy(selectedLanguageTag = tag) }
            _state.value.workspaceMode == WorkspaceMode.Demo || runtime.activeDemoSessionGens.isNotEmpty()
        }
        if (inDemo) {
            enterDemo(SpatialLocale.wrapContext(context, tag), relocalizingDemo = true)
        }
    }

    fun dismissBannerNotice() {
        synchronized(runtime.hubStorageLock) {
            var clearedReceipt = false
            _state.update { current ->
                val next = current.withShownNoticeDismissed()
                if (current.approvalReceipt != null && next.approvalReceipt == null) {
                    clearedReceipt = true
                }
                next
            }
            if (clearedReceipt) approvalCoordinator.advanceReceiptSeqLocked()
        }
    }

    fun dismissApprovalReceipt() {
        synchronized(runtime.hubStorageLock) {
            approvalCoordinator.advanceReceiptSeqLocked()
            _state.update { it.copy(approvalReceipt = null) }
        }
    }

    // ---- Session Selection, Companion Windows, and Multi-Window Lifecycle ----

    fun selectAssistantSession(sessionKey: SessionKey, expectedHubGen: Long? = null) {
        if (_state.value.settingsOpen) serverSettingsCoordinator.stopActiveUpdateCheck(expectedHubGen = expectedHubGen)
        sessionStreamCoordinator.selectAssistantSession(sessionKey, expectedHubGen)
    }
    fun openAssistantSearchResult(
        sessionKey: SessionKey,
        title: String,
        updatedAt: String? = null,
        manager: String? = null,
        expectedHubGen: Long? = null,
    ) {
        if (_state.value.settingsOpen) serverSettingsCoordinator.stopActiveUpdateCheck(expectedHubGen = expectedHubGen)
        sessionStreamCoordinator.openAssistantSearchResult(sessionKey, title, updatedAt, manager, expectedHubGen)
    }

    fun openComputerSessions(machineId: String, expectedHubGen: Long? = null) {
        val capturedHubGen: Long
        val hadSubwindow: Boolean
        synchronized(runtime.hubStorageLock) {
            if (expectedHubGen != null && runtime.lifecycleGen != expectedHubGen) return
            capturedHubGen = runtime.lifecycleGen
            sessionStreamCoordinator.advanceTerminalNavigationTokenLocked()
            hadSubwindow = _state.value.subwindowMode is SubwindowMode.AgentInspector ||
                _state.value.subwindowMode is SubwindowMode.TerminalPane
            _state.update {
                it.copy(
                    primaryDestination = PrimaryDestination.Agents,
                    selectedMachineFilterId = machineId,
                    settingsOpen = false,
                    activeWebDestination = null,
                    forceWebParity = false,
                )
            }
        }
        if (hadSubwindow && runtime.isCurrentHubGen(capturedHubGen)) {
            closeSubwindow(expectedHubGen = capturedHubGen, restoreReturnDestination = false)
        }
        if (runtime.isCurrentHubGen(capturedHubGen)) {
            serverSettingsCoordinator.stopActiveUpdateCheck(expectedHubGen = capturedHubGen)
            swarmBoardCoordinator.reconcileVisibility()
        }
    }

    fun selectMachineFilter(machineId: String?, expectedHubGen: Long? = null) {
        val capturedHubGen: Long
        val hadSubwindow: Boolean
        synchronized(runtime.hubStorageLock) {
            if (expectedHubGen != null && runtime.lifecycleGen != expectedHubGen) return
            capturedHubGen = runtime.lifecycleGen
            sessionStreamCoordinator.advanceTerminalNavigationTokenLocked()
            hadSubwindow = _state.value.subwindowMode is SubwindowMode.AgentInspector ||
                _state.value.subwindowMode is SubwindowMode.TerminalPane
            _state.update { it.copy(selectedMachineFilterId = machineId) }
        }
        if (hadSubwindow && runtime.isCurrentHubGen(capturedHubGen)) {
            closeSubwindow(expectedHubGen = capturedHubGen, restoreReturnDestination = false)
        }
    }

    fun selectAgentFilter(filter: AgentQuickFilter) {
        _state.update { it.copy(agentFilter = filter) }
    }

    fun updateDraft(sessionKey: SessionKey, draft: String, expectedHubGen: Long? = null) {
        synchronized(runtime.hubStorageLock) {
            if (expectedHubGen != null && runtime.lifecycleGen != expectedHubGen) return
            // Never allow out-of-band manual draft mutations while inline dictation owns this session,
            // ensuring visible composer text and finalized dictated text can never diverge.
            if (_state.value.activeDictationSessionKey == sessionKey) return
            if (_state.value.drafts[sessionKey].orEmpty() == draft) {
                if (draft.isBlank()) {
                    messageSendCoordinator.flushDeferredRestoresLocked(sessionKey)
                }
                return
            }
            messageSendCoordinator.onComposerEditedLocked(sessionKey, draft, bumpComposerGen = false)
            _state.update { current ->
                current.copy(
                    drafts = current.drafts + (sessionKey to draft),
                    composerGenerations = current.composerGenerations + (sessionKey to ((current.composerGenerations[sessionKey] ?: 0L) + 1L)),
                )
            }
            if (draft.isBlank()) {
                messageSendCoordinator.flushDeferredRestoresLocked(sessionKey)
            }
        }
    }

    fun toggleToolGroupExpanded(groupId: String) {
        _state.update { current ->
            val updated = if (groupId in current.expandedToolGroups) {
                current.expandedToolGroups - groupId
            } else {
                current.expandedToolGroups + groupId
            }
            current.copy(expandedToolGroups = updated)
        }
    }

    fun markPlanReviewed(interactionId: String, expectedHubGen: Long? = null) {
        synchronized(runtime.hubStorageLock) {
            if (expectedHubGen != null && runtime.lifecycleGen != expectedHubGen) return
            _state.update { it.copy(reviewedPlanIds = it.reviewedPlanIds + interactionId) }
        }
    }

    fun openAgentInSubwindow(
        sessionKey: SessionKey,
        tab: SubwindowTab = SubwindowTab.Chat,
        expectedHubGen: Long? = null,
    ) {
        if (_state.value.settingsOpen) serverSettingsCoordinator.stopActiveUpdateCheck(expectedHubGen = expectedHubGen)
        sessionStreamCoordinator.openAgentInSubwindow(sessionKey, tab, expectedHubGen = expectedHubGen)
    }
    fun switchSubwindowTab(tab: SubwindowTab) = sessionStreamCoordinator.switchSubwindowTab(tab)
    fun closeSubwindow(expectedHubGen: Long? = null, restoreReturnDestination: Boolean = true) =
        sessionStreamCoordinator.closeSubwindow(expectedHubGen, restoreReturnDestination)
    fun reviewNextNeedsYou() {
        if (_state.value.settingsOpen) serverSettingsCoordinator.stopActiveUpdateCheck()
        sessionStreamCoordinator.reviewNextNeedsYou()
    }
    fun popOutAgentWindow(
        context: Context,
        sessionKey: SessionKey,
        expectedHubGen: Long? = null,
        expectedLayoutVersion: Long? = null,
    ) = sessionStreamCoordinator.popOutAgentWindow(
        context = context,
        sessionKey = sessionKey,
        expectedHubGen = expectedHubGen,
        expectedLayoutVersion = expectedLayoutVersion,
    )
    fun attachDetachedAgentWindow(
        sessionKey: SessionKey,
        expectedHubGen: Long? = null,
        launchFocusEpoch: Long? = null,
        launchLayoutVersion: Long? = null,
        launchToken: Long? = null,
    ): Long? = sessionStreamCoordinator.attachDetachedAgentWindow(
        sessionKey = sessionKey,
        expectedHubGen = expectedHubGen,
        launchFocusEpoch = launchFocusEpoch,
        launchLayoutVersion = launchLayoutVersion,
        launchToken = launchToken,
    )
    fun detachAgentWindow(
        sessionKey: SessionKey,
        expectedHubGen: Long? = null,
        attachmentId: Long? = null,
        finalContainerDispose: Boolean = false,
    ) = sessionStreamCoordinator.detachAgentWindow(
        sessionKey = sessionKey,
        expectedHubGen = expectedHubGen,
        attachmentId = attachmentId,
        finalContainerDispose = finalContainerDispose,
    )

    fun retireUnattachedAgentLaunch(sessionKey: SessionKey, launchToken: Long) =
        sessionStreamCoordinator.retireUnattachedLaunch(sessionKey, launchToken)

    fun retireUnattachedRemoteScreenLaunch(machineId: String, launchToken: Long) {
        val cleanId = machineId.trim()
        if (cleanId.isEmpty()) return
        synchronized(runtime.hubStorageLock) {
            val removed = runtime.removePendingRemoteScreenLaunchByTokenLocked(cleanId, launchToken) ?: return
            reconcileActiveRemoteScreenAfterRollbackLocked(cleanId, removed)
        }
    }

    private fun triggerOverviewOpenOrRecall(
        context: Context,
        alreadyOpen: Boolean,
        capturedHubGen: Long,
        capturedLayoutVersion: Long,
    ) {
        val capturedFocusEpoch: Long
        val launchToken: Long
        synchronized(runtime.hubStorageLock) {
            if (runtime.lifecycleGen != capturedHubGen || workspaceLayoutVersion != capturedLayoutVersion) return
            capturedFocusEpoch = runtime.overviewFocusEpoch
            launchToken = ++runtime.nextOverviewLaunchToken
            runtime.pendingOverviewLaunch = SpatialHubRuntime.PendingOverviewLaunch(
                token = launchToken,
                hubGen = capturedHubGen,
                layoutVersion = capturedLayoutVersion,
                focusEpoch = capturedFocusEpoch,
                isRecall = alreadyOpen,
            )
        }
        if (alreadyOpen) {
            PicoOsHooks.recallOverviewWindow(
                context = context,
                focusEpoch = capturedFocusEpoch,
                shouldReopen = {
                    synchronized(runtime.hubStorageLock) {
                        val pending = runtime.pendingOverviewLaunch
                        pending != null &&
                            pending.token == launchToken &&
                            !runtime.overviewExcludedByFocus &&
                            pending.hubGen == runtime.lifecycleGen &&
                            workspaceLayoutVersion == capturedLayoutVersion &&
                            runtime.overviewFocusEpoch == capturedFocusEpoch
                    }
                },
                onReopenFinished = { opened ->
                    if (!opened) {
                        synchronized(runtime.hubStorageLock) {
                            if (runtime.pendingOverviewLaunch?.token == launchToken) {
                                runtime.pendingOverviewLaunch = null
                            }
                        }
                    }
                },
            )
        } else {
            val opened = PicoOsHooks.openOverviewWindow(context, focusEpoch = capturedFocusEpoch)
            if (!opened) {
                synchronized(runtime.hubStorageLock) {
                    if (runtime.pendingOverviewLaunch?.token == launchToken) {
                        runtime.pendingOverviewLaunch = null
                    }
                }
            }
        }
    }

    fun openOrRecallOverviewWindow(context: Context) {
        val capturedHubGen: Long
        val capturedLayoutVersion: Long
        val capturedFocusEpoch: Long
        val alreadyOpen: Boolean
        synchronized(runtime.hubStorageLock) {
            runtime.overviewExcludedByFocus = false
            capturedHubGen = runtime.lifecycleGen
            workspaceLayoutVersion += 1L
            capturedLayoutVersion = workspaceLayoutVersion
            capturedFocusEpoch = runtime.overviewFocusEpoch
            alreadyOpen = _state.value.overviewWindowOpen || runtime.pendingOverviewLaunch?.isRecall == true
            _state.update {
                if (!it.overviewExcludedByFocus && it.overviewFocusEpoch == capturedFocusEpoch) {
                    it
                } else {
                    it.copy(overviewExcludedByFocus = false, overviewFocusEpoch = capturedFocusEpoch)
                }
            }
        }
        triggerOverviewOpenOrRecall(
            context = context,
            alreadyOpen = alreadyOpen,
            capturedHubGen = capturedHubGen,
            capturedLayoutVersion = capturedLayoutVersion,
        )
    }

    /** Caller MUST hold [runtime.hubStorageLock]. Invalidates unattached preset/restore Remote Screen launches older than [newPresetVersion]. */
    private fun pruneSupersededPresetRemoteScreensLocked(newPresetVersion: Long): Set<String> {
        val pruned = LinkedHashSet<String>()
        val minEpoch = runtime.remoteScreenFocusEpoch
        val activeToken = runtime.activeRemoteScreenLaunchToken
        val iter = runtime.pendingRemoteScreenLaunches.entries.iterator()
        while (iter.hasNext()) {
            val (machineId, owners) = iter.next()
            var removedActiveOwner = false
            owners.removeAll { owner ->
                val remove = owner.fromPreset && owner.layoutVersion < newPresetVersion
                if (remove && activeToken != null && owner.launchToken == activeToken) {
                    removedActiveOwner = true
                }
                remove
            }
            if (removedActiveOwner) {
                runtime.activeRemoteScreenLaunchToken = null
            }
            val listEmpty = owners.isEmpty()
            if (listEmpty) {
                iter.remove()
            }
            if (listEmpty || removedActiveOwner) {
                val hasMounted = runtime.attachedRemoteScreens.any {
                    it.machineId == machineId && it.focusEpoch >= minEpoch
                }
                val hasRelocalized = runtime.relocalizedMountedRemoteScreens.any { it.machineId == machineId }
                if (!hasMounted && !hasRelocalized) {
                    pruned += machineId
                }
            }
        }
        return pruned
    }

    /** Caller MUST hold [runtime.hubStorageLock]. Returns the most recent online mounted or direct-launched Remote Screen machine ID. */
    private fun fallbackOnlineRemoteScreenIdLocked(
        current: SpatialUiState,
        markPromoted: Boolean = false,
    ): String? {
        return runtime.fallbackOnlineRemoteScreenIdLocked(current.onlineMachineIds, markPromoted = markPromoted)
    }

    /** Caller MUST hold [runtime.hubStorageLock]. Reconciles activeRemoteScreenMachineId after a failed or superseded launch rollback. */
    private fun reconcileActiveRemoteScreenAfterRollbackLocked(
        machineId: String,
        rolledBackOwner: SpatialHubRuntime.RemoteScreenLaunchOwnership? = null,
    ) {
        val removedActiveOwner = rolledBackOwner != null &&
            runtime.activeRemoteScreenLaunchToken == rolledBackOwner.launchToken
        if (removedActiveOwner) {
            runtime.activeRemoteScreenLaunchToken = null
        }
        val minEpoch = runtime.remoteScreenFocusEpoch
        val stillMounted = runtime.attachedRemoteScreens.any {
            it.machineId == machineId && it.focusEpoch >= minEpoch
        }
        val stillRelocalized = runtime.relocalizedMountedRemoteScreens.any { it.machineId == machineId }
        if (stillMounted || stillRelocalized) return
        if (!removedActiveOwner && runtime.hasPendingRemoteScreenLaunchLocked(machineId)) return
        _state.update { current ->
            if (current.activeRemoteScreenMachineId != machineId) {
                current
            } else {
                current.copy(activeRemoteScreenMachineId = fallbackOnlineRemoteScreenIdLocked(current, markPromoted = true))
            }
        }
    }

    fun openRemoteScreenWindow(
        context: Context?,
        machine: Machine,
        expectedHubGen: Long? = null,
        expectedLayoutVersion: Long? = null,
    ) {
        val capturedHubGen: Long
        val capturedFocusEpoch: Long
        val capturedLayoutVersion: Long
        val launchOwner: SpatialHubRuntime.RemoteScreenLaunchOwnership
        val target: RemoteScreenTarget
        synchronized(runtime.hubStorageLock) {
            if (expectedHubGen != null && runtime.lifecycleGen != expectedHubGen) return
            if (expectedLayoutVersion != null && presetLayoutVersion != expectedLayoutVersion) return
            val currentState = _state.value
            val isDemo = currentState.workspaceMode == WorkspaceMode.Demo
            val currentMachine = currentState.machineById[machine.id] ?: machine
            if (!isDemo && machine.id !in currentState.onlineMachineIds) return
            capturedHubGen = runtime.lifecycleGen
            capturedFocusEpoch = runtime.remoteScreenFocusEpoch
            capturedLayoutVersion = presetLayoutVersion
            val alreadyMounted = runtime.attachedRemoteScreens.any {
                it.machineId == machine.id && it.focusEpoch >= capturedFocusEpoch
            }
            val token = ++runtime.nextRemoteScreenLaunchToken
            launchOwner = SpatialHubRuntime.RemoteScreenLaunchOwnership(
                layoutVersion = capturedLayoutVersion,
                fromPreset = expectedLayoutVersion != null,
                launchToken = token,
                hasBundleToken = context != null,
            )
            if (context != null || !alreadyMounted) {
                runtime.recordPendingRemoteScreenLaunchLocked(machine.id, launchOwner)
            }
            val existing = currentState.remoteScreenTargets[machine.id]
            val webAccess = runtime.resolveHubWebAccessLocked()
            val liveUrl = webAccess?.hubUrl ?: runtime.activeLiveConnection?.route?.value?.endpoint?.url ?: runtime.activeHubUrl
            val creds = if (isDemo) {
                RemoteScreenTargets.demoCredentials
            } else {
                RemoteScreenTargets.credentialsFor(
                    webAccess = webAccess,
                    fallbackUrl = liveUrl,
                    token = runtime.activeToken,
                    fingerprint = runtime.activeFingerprint,
                    systemOrigins = runtime.activeSystemOrigins,
                )
            }
            target = RemoteScreenTarget(
                machineId = machine.id,
                machineName = currentMachine.displayName,
                hubUrl = creds.hubUrl,
                bearerToken = creds.bearerToken,
                hubFingerprint = creds.hubFingerprint,
                systemTrusted = creds.systemTrusted,
                demoMode = isDemo,
                viewOnly = existing?.viewOnly ?: true,
                phase = if (alreadyMounted && existing != null) existing.phase else ScreenPhase.Unknown,
                os = RemoteScreenTargets.osOf(currentMachine) ?: existing?.os,
            )
            if (context == null) {
                runtime.activeRemoteScreenLaunchToken = if (alreadyMounted) null else launchOwner.launchToken
                _state.update { current ->
                    current.copy(
                        remoteScreenTargets = current.remoteScreenTargets + (machine.id to target),
                        activeRemoteScreenMachineId = machine.id,
                    )
                }
            }
        }
        if (context != null && runtime.isCurrentHubGen(capturedHubGen)) {
            val launched = PicoOsHooks.openDetachedRemoteScreenWindow(
                context = context,
                machineId = machine.id,
                expectedHubGen = capturedHubGen,
                focusEpoch = capturedFocusEpoch,
                expectedLayoutVersion = expectedLayoutVersion,
                launchToken = launchOwner.launchToken,
            )
            if (launched) {
                var closeStaleLaunch = false
                synchronized(runtime.hubStorageLock) {
                    val layoutMatches = expectedLayoutVersion == null || presetLayoutVersion == expectedLayoutVersion
                    if (runtime.lifecycleGen == capturedHubGen &&
                        runtime.remoteScreenFocusEpoch == capturedFocusEpoch &&
                        layoutMatches
                    ) {
                        val latestWebAccess = runtime.resolveHubWebAccessLocked()
                        val latestLiveUrl = latestWebAccess?.hubUrl
                            ?: runtime.activeLiveConnection?.route?.value?.endpoint?.url
                            ?: runtime.activeHubUrl
                        val latestCreds = RemoteScreenTargets.credentialsFor(
                            webAccess = latestWebAccess,
                            fallbackUrl = latestLiveUrl,
                            token = runtime.activeToken,
                            fingerprint = runtime.activeFingerprint,
                            systemOrigins = runtime.activeSystemOrigins,
                        )
                        _state.update { current ->
                            // Revalidate online eligibility under lock so a concurrent MachinesEvent taking this
                            // computer offline while the OS window was launching never overwrites the online fallback.
                            val stillEligible = if (current.workspaceMode == WorkspaceMode.Demo) {
                                current.machines.isEmpty() || machine.id in current.onlineMachineIds
                            } else {
                                machine.id in current.onlineMachineIds
                            }
                            if (!stillEligible) {
                                current
                            } else {
                                // Rehydrate against the latest active credentials under lock so a same-generation
                                // route switch during openDetachedRemoteScreenWindow() is never overwritten by a stale target.
                                val currentCreds = if (current.workspaceMode == WorkspaceMode.Demo) {
                                    RemoteScreenTargets.demoCredentials
                                } else {
                                    current.remoteScreenCredentials ?: latestCreds
                                }
                                val existingNow = current.remoteScreenTargets[machine.id]
                                val latestMachine = current.machineById[machine.id]
                                val freshName = latestMachine?.displayName ?: existingNow?.machineName ?: target.machineName
                                val freshOs = latestMachine?.let(RemoteScreenTargets::osOf) ?: existingNow?.os ?: target.os
                                val freshTarget = RemoteScreenTargets.rehydrateTargetForRoute(
                                    target = target.copy(
                                        machineName = freshName,
                                        os = freshOs,
                                        viewOnly = existingNow?.viewOnly ?: target.viewOnly,
                                    ),
                                    credentials = currentCreds,
                                )
                                runtime.activeRemoteScreenLaunchToken = launchOwner.launchToken
                                current.copy(
                                    remoteScreenTargets = current.remoteScreenTargets + (machine.id to freshTarget),
                                    activeRemoteScreenMachineId = machine.id,
                                )
                            }
                        }
                    } else {
                        // Preserve a successful direct launch that survived an in-place Demo language relocalization
                        // within the same Focus epoch; only remove invalidated/preset owners.
                        val preservedDirectDemoLaunch = expectedLayoutVersion == null &&
                            runtime.remoteScreenFocusEpoch == capturedFocusEpoch &&
                            runtime.hasPendingRemoteScreenLaunchTokenLocked(machine.id, launchOwner.launchToken)
                        if (!preservedDirectDemoLaunch) {
                            val removed = runtime.removePendingRemoteScreenLaunchLocked(machine.id, launchOwner)
                            if (removed) {
                                reconcileActiveRemoteScreenAfterRollbackLocked(machine.id, launchOwner)
                            }
                            closeStaleLaunch = if (runtime.remoteScreenFocusEpoch != capturedFocusEpoch) {
                                canSafelyCloseExcludedRemoteScreenLocked(machine.id, capturedFocusEpoch)
                            } else {
                                runtime.lifecycleGen == capturedHubGen &&
                                    !runtime.hasPendingRemoteScreenLaunchLocked(machine.id) &&
                                    runtime.relocalizedMountedRemoteScreens.none { it.machineId == machine.id } &&
                                    runtime.attachedRemoteScreens.none {
                                        it.machineId == machine.id && it.focusEpoch >= runtime.remoteScreenFocusEpoch
                                    }
                            }
                        }
                    }
                }
                if (closeStaleLaunch) {
                    PicoOsHooks.closeDetachedRemoteScreenWindow(context, machine.id)
                }
            } else {
                synchronized(runtime.hubStorageLock) {
                    val removed = runtime.removePendingRemoteScreenLaunchLocked(machine.id, launchOwner)
                    if (removed) {
                        reconcileActiveRemoteScreenAfterRollbackLocked(machine.id, launchOwner)
                    }
                }
            }
        }
    }

    fun toggleRemoteScreenViewOnly(machineId: String? = null, expectedHubGen: Long? = null) {
        synchronized(runtime.hubStorageLock) {
            if (expectedHubGen != null && runtime.lifecycleGen != expectedHubGen) return
            _state.update { current ->
                val target = if (machineId == null) current.remoteScreenTarget else current.remoteScreenTargetFor(machineId)
                if (target == null) return@update current
                val updated = target.copy(viewOnly = !target.viewOnly)
                current.copy(remoteScreenTargets = current.remoteScreenTargets + (target.machineId to updated))
            }
        }
    }

    fun setRemoteScreenPhase(
        machineId: String,
        phase: ScreenPhase,
        expectedHubGen: Long? = null,
        expectedFocusEpoch: Long? = null,
        attachmentId: Long? = null,
        expectedRouteEpoch: Long? = null,
    ) {
        val cleanId = machineId.trim()
        if (cleanId.isEmpty()) return
        synchronized(runtime.hubStorageLock) {
            if (expectedHubGen != null && runtime.lifecycleGen != expectedHubGen) return
            val minEpoch = runtime.remoteScreenFocusEpoch
            if (expectedFocusEpoch != null && expectedFocusEpoch < minEpoch) return
            if (expectedRouteEpoch != null && expectedRouteEpoch != runtime.remoteScreenRouteEpoch) return
            val effectivePhase = if (attachmentId != null) {
                val att = runtime.attachedRemoteScreens.firstOrNull {
                    it.id == attachmentId && it.machineId == cleanId && it.focusEpoch >= minEpoch
                } ?: return
                att.phase = phase
                runtime.effectiveRemoteScreenPhaseLocked(cleanId)
            } else {
                runtime.attachedRemoteScreens
                    .lastOrNull { it.machineId == cleanId && it.focusEpoch >= minEpoch }
                    ?.let { it.phase = phase }
                phase
            }
            _state.update { current -> RemoteScreenTargets.withPhase(current, cleanId, effectivePhase) }
        }
    }

    fun resetRemoteScreenPhase(
        machineId: String,
        expectedHubGen: Long? = null,
        expectedFocusEpoch: Long? = null,
        attachmentId: Long? = null,
        expectedRouteEpoch: Long? = null,
    ) {
        val cleanId = machineId.trim()
        if (cleanId.isEmpty()) return
        synchronized(runtime.hubStorageLock) {
            if (expectedHubGen != null && runtime.lifecycleGen != expectedHubGen) return
            val minEpoch = runtime.remoteScreenFocusEpoch
            if (expectedFocusEpoch != null && expectedFocusEpoch < minEpoch) return
            if (expectedRouteEpoch != null && expectedRouteEpoch != runtime.remoteScreenRouteEpoch) return
            val effectivePhase = if (attachmentId != null) {
                val att = runtime.attachedRemoteScreens.firstOrNull {
                    it.id == attachmentId && it.machineId == cleanId && it.focusEpoch >= minEpoch
                } ?: return
                att.phase = ScreenPhase.Unknown
                runtime.effectiveRemoteScreenPhaseLocked(cleanId)
            } else {
                runtime.attachedRemoteScreens
                    .filter { it.machineId == cleanId && it.focusEpoch >= minEpoch }
                    .forEach { it.phase = ScreenPhase.Unknown }
                ScreenPhase.Unknown
            }
            _state.update { current ->
                val existing = current.remoteScreenTargets[cleanId] ?: return@update current
                if (existing.phase == effectivePhase) current
                else current.copy(remoteScreenTargets = current.remoteScreenTargets + (cleanId to existing.copy(phase = effectivePhase)))
            }
        }
    }

    fun attachRemoteScreenWindow(
        machineId: String,
        expectedHubGen: Long? = null,
        launchFocusEpoch: Long? = null,
        launchLayoutVersion: Long? = null,
        launchToken: Long? = null,
    ): Long? {
        val cleanId = machineId.trim()
        if (cleanId.isEmpty()) return null
        return synchronized(runtime.hubStorageLock) {
            if (expectedHubGen != null && runtime.lifecycleGen != expectedHubGen) return null
            val matchesPendingToken = launchToken != null &&
                runtime.hasPendingRemoteScreenLaunchTokenLocked(cleanId, launchToken)
            val relocIdx = if (matchesPendingToken) {
                -1
            } else {
                runtime.relocalizedMountedRemoteScreens.indexOfFirst { entry ->
                    entry.machineId == cleanId &&
                        entry.launchLayoutVersion == launchLayoutVersion &&
                        entry.launchToken == launchToken
                }
            }
            val allowedByRelocalization = relocIdx >= 0
            if (launchLayoutVersion != null && launchLayoutVersion != presetLayoutVersion && !allowedByRelocalization) {
                return null
            }
            if (allowedByRelocalization) {
                runtime.relocalizedMountedRemoteScreens.removeAt(relocIdx)
            }
            val id = ++runtime.nextRemoteScreenAttachmentId
            val epoch = launchFocusEpoch ?: runtime.remoteScreenFocusEpoch
            if (epoch >= runtime.remoteScreenFocusEpoch && !allowedByRelocalization) {
                runtime.consumePendingRemoteScreenLaunchLocked(
                    machineId = cleanId,
                    launchToken = launchToken,
                    launchLayoutVersion = launchLayoutVersion,
                )
            }
            runtime.attachedRemoteScreens.add(
                SpatialHubRuntime.RemoteScreenAttachment(
                    id = id,
                    hubGen = runtime.lifecycleGen,
                    machineId = cleanId,
                    focusEpoch = epoch,
                    launchLayoutVersion = launchLayoutVersion,
                    launchToken = launchToken,
                ),
            )
            if (epoch >= runtime.remoteScreenFocusEpoch) {
                _state.update { current ->
                    val isOnline = cleanId in current.onlineMachineIds
                    when {
                        current.activeRemoteScreenMachineId == null && isOnline -> {
                            runtime.activeRemoteScreenLaunchToken = null
                            current.copy(activeRemoteScreenMachineId = cleanId)
                        }
                        current.activeRemoteScreenMachineId == cleanId -> {
                            val activeTok = runtime.activeRemoteScreenLaunchToken
                            if (activeTok != null && !runtime.hasPendingRemoteScreenLaunchTokenLocked(cleanId, activeTok)) {
                                runtime.activeRemoteScreenLaunchToken = null
                            }
                            current
                        }
                        else -> current
                    }
                }
            }
            id
        }
    }

    fun detachRemoteScreenWindow(
        machineId: String,
        expectedHubGen: Long? = null,
        attachmentId: Long? = null,
        finalContainerDispose: Boolean = false,
    ) {
        val cleanId = machineId.trim()
        if (cleanId.isEmpty()) return
        synchronized(runtime.hubStorageLock) {
            if (expectedHubGen != null && runtime.lifecycleGen != expectedHubGen) {
                if (!finalContainerDispose) return
                val relocIdx = if (attachmentId != null) {
                    runtime.relocalizedMountedRemoteScreens.indexOfFirst {
                        it.machineId == cleanId && it.hubGen == expectedHubGen && it.id == attachmentId
                    }
                } else {
                    runtime.relocalizedMountedRemoteScreens.indexOfLast {
                        it.machineId == cleanId && it.hubGen == expectedHubGen
                    }
                }
                if (relocIdx < 0) return
                runtime.relocalizedMountedRemoteScreens.removeAt(relocIdx)
                val minEpoch = runtime.remoteScreenFocusEpoch
                val hasSaveable = runtime.attachedRemoteScreens.any {
                    it.machineId == cleanId && it.focusEpoch >= minEpoch
                }
                val hasReloc = runtime.relocalizedMountedRemoteScreens.any { it.machineId == cleanId }
                val hasActivePendingOwner = runtime.activeRemoteScreenLaunchToken?.let {
                    runtime.hasPendingRemoteScreenLaunchTokenLocked(cleanId, it)
                } == true
                if (!hasSaveable && !hasReloc && !hasActivePendingOwner) {
                    _state.update { current ->
                        if (current.activeRemoteScreenMachineId != cleanId) {
                            current
                        } else {
                            current.copy(activeRemoteScreenMachineId = fallbackOnlineRemoteScreenIdLocked(current, markPromoted = true))
                        }
                    }
                }
                return
            }
            val idx = if (attachmentId != null) {
                runtime.attachedRemoteScreens.indexOfFirst { it.id == attachmentId }
            } else {
                runtime.attachedRemoteScreens.indexOfLast { it.machineId == cleanId }
            }
            if (idx >= 0) {
                runtime.attachedRemoteScreens.removeAt(idx)
            }
            val minEpoch = runtime.remoteScreenFocusEpoch
            val hasSaveableForMachine = runtime.attachedRemoteScreens.any {
                it.machineId == cleanId && it.focusEpoch >= minEpoch
            }
            // Preserve an explicit active pending launch token (e.g., newer direct A3 launched while older A2
            // was mounted), but recompute fallback if no valid active pending owner remains for this machine.
            val hasActivePendingOwner = runtime.activeRemoteScreenLaunchToken?.let {
                runtime.hasPendingRemoteScreenLaunchTokenLocked(cleanId, it)
            } == true
            val hasRelocalizedForMachine = runtime.relocalizedMountedRemoteScreens.any { it.machineId == cleanId }
            _state.update { current ->
                var next = current
                if (!hasSaveableForMachine && !hasActivePendingOwner && !hasRelocalizedForMachine && next.activeRemoteScreenMachineId == cleanId) {
                    val fallbackId = runtime.fallbackOnlineRemoteScreenIdLocked(current.onlineMachineIds, markPromoted = true)
                    next = next.copy(activeRemoteScreenMachineId = fallbackId)
                }
                val existingTarget = next.remoteScreenTargets[cleanId]
                if (existingTarget != null) {
                    val nextPhase = runtime.effectiveRemoteScreenPhaseLocked(cleanId)
                    if (existingTarget.phase != nextPhase) {
                        next = next.copy(
                            remoteScreenTargets = next.remoteScreenTargets + (cleanId to existingTarget.copy(phase = nextPhase)),
                        )
                    }
                }
                next
            }
        }
    }

    /** Caller MUST hold [runtime.hubStorageLock]. */
    private fun canSafelyCloseExcludedOverviewLocked(): Boolean =
        runtime.overviewExcludedByFocus &&
            runtime.attachedOverviews.none { it.focusEpoch >= runtime.overviewFocusEpoch }

    /** Caller MUST hold [runtime.hubStorageLock]. */
    private fun canSafelyCloseExcludedRemoteScreenLocked(
        machineId: String,
        excludedFocusEpoch: Long?,
    ): Boolean {
        val staleEpoch = excludedFocusEpoch == null || excludedFocusEpoch < runtime.remoteScreenFocusEpoch
        if (!staleEpoch) return false
        if (runtime.hasPendingRemoteScreenLaunchLocked(machineId)) return false
        if (runtime.relocalizedMountedRemoteScreens.any { it.machineId == machineId }) return false
        return runtime.attachedRemoteScreens.none {
            it.machineId == machineId && it.focusEpoch >= runtime.remoteScreenFocusEpoch
        }
    }

    fun closeExcludedOverviewWindowIfStale(context: Context) {
        val shouldClose = synchronized(runtime.hubStorageLock) { canSafelyCloseExcludedOverviewLocked() }
        if (shouldClose) PicoOsHooks.closeOverviewWindow(context)
    }

    fun closeExcludedDetachedAgentWindowIfStale(
        context: Context,
        sessionKey: SessionKey,
        excludedFocusEpoch: Long?,
    ) {
        val shouldClose = synchronized(runtime.hubStorageLock) {
            sessionStreamCoordinator.canSafelyCloseExcludedDetachedLocked(sessionKey, excludedFocusEpoch)
        }
        if (shouldClose) PicoOsHooks.closeDetachedAgentWindow(context, sessionKey.machineId, sessionKey.sessionId)
    }

    fun closeExcludedRemoteScreenWindowIfStale(
        context: Context,
        machineId: String,
        excludedFocusEpoch: Long?,
    ) {
        val shouldClose = synchronized(runtime.hubStorageLock) {
            canSafelyCloseExcludedRemoteScreenLocked(machineId, excludedFocusEpoch)
        }
        if (shouldClose) PicoOsHooks.closeDetachedRemoteScreenWindow(context, machineId)
    }

    fun closeRevokedDetachedAgentWindowIfStale(
        context: Context,
        sessionKey: SessionKey,
    ) {
        val shouldClose = synchronized(runtime.hubStorageLock) {
            sessionStreamCoordinator.canSafelyCloseRevokedDetachedLocked(sessionKey)
        }
        if (shouldClose) PicoOsHooks.closeDetachedAgentWindow(context, sessionKey.machineId, sessionKey.sessionId)
    }

    fun closeRevokedRemoteScreenWindowIfStale(
        context: Context,
        machineId: String,
    ) {
        val shouldClose = synchronized(runtime.hubStorageLock) {
            !runtime.hasPendingRemoteScreenLaunchLocked(machineId) &&
                runtime.relocalizedMountedRemoteScreens.none { it.machineId == machineId } &&
                runtime.attachedRemoteScreens.none {
                    it.machineId == machineId && it.focusEpoch >= runtime.remoteScreenFocusEpoch
                }
        }
        if (shouldClose) PicoOsHooks.closeDetachedRemoteScreenWindow(context, machineId)
    }

    fun attachOverviewWindow(
        launchFocusEpoch: Long? = null,
        context: Context? = null,
    ): Long? {
        var closeStale = false
        val attachmentId = synchronized(runtime.hubStorageLock) {
            val focusExcluded = runtime.overviewExcludedByFocus ||
                (launchFocusEpoch != null && launchFocusEpoch < runtime.overviewFocusEpoch)
            if (focusExcluded) {
                closeStale = canSafelyCloseExcludedOverviewLocked()
                return@synchronized null
            }
            runtime.nextOverviewAttachmentId += 1L
            val id = runtime.nextOverviewAttachmentId
            val effectiveEpoch = launchFocusEpoch ?: runtime.overviewFocusEpoch
            runtime.attachedOverviews += SpatialHubRuntime.OverviewAttachment(id = id, focusEpoch = effectiveEpoch)
            runtime.pendingOverviewLaunch = null
            _state.update { if (it.overviewWindowOpen) it else it.copy(overviewWindowOpen = true) }
            reconcileMachinesPeriodicRefreshLocked()
            id
        }
        if (closeStale && context != null) {
            PicoOsHooks.closeOverviewWindow(context)
        }
        return attachmentId
    }

    fun detachOverviewWindow(attachmentId: Long? = null) {
        synchronized(runtime.hubStorageLock) {
            if (attachmentId != null) {
                val removed = runtime.attachedOverviews.removeAll { it.id == attachmentId }
                if (!removed) return
            } else {
                runtime.attachedOverviews.clear()
            }
            val stillOpen = runtime.attachedOverviews.any { it.focusEpoch >= runtime.overviewFocusEpoch }
            _state.update { if (it.overviewWindowOpen == stillOpen) it else it.copy(overviewWindowOpen = stillOpen) }
            reconcileMachinesPeriodicRefreshLocked()
        }
    }

    fun setOverviewWindowOpen(
        open: Boolean,
        launchFocusEpoch: Long? = null,
        context: Context? = null,
    ): Boolean = if (open) {
        attachOverviewWindow(launchFocusEpoch = launchFocusEpoch, context = context) != null
    } else {
        detachOverviewWindow(attachmentId = null)
        true
    }

    fun toggleSidebarCollapsed(context: Context? = null) {
        val nextCollapsed = !_state.value.sidebarCollapsed
        _state.update { it.copy(sidebarCollapsed = nextCollapsed) }
        val app = (context ?: runtime.appContext)?.applicationContext
        if (app != null) {
            SpatialLocale.saveSidebarCollapsed(app, nextCollapsed)
        }
    }

    fun setSpatialAppearance(context: Context, appearance: SpatialAppearance) {
        SpatialLocale.saveAppearanceKey(context.applicationContext, appearance.prefKey)
        _state.update { it.copy(spatialAppearance = appearance) }
    }

    // ---- Voice Dictation & 3D Voice Orb ----

    fun startInlineDictation(
        context: Context,
        sessionKey: SessionKey,
        hostView: View? = null,
        expectedHubGen: Long? = null,
        owner: SpatialDictationOwner = SpatialDictationOwner.Cockpit,
    ): Long = dictationCoordinator.startInlineDictation(context, sessionKey, hostView, expectedHubGen, owner)
    fun stopInlineDictation(
        sendNow: Boolean = false,
        expectedSessionKey: SessionKey? = null,
        expectedHubGen: Long? = null,
        expectedCaptureToken: Long? = null,
        expectedOwner: SpatialDictationOwner? = null,
    ) = dictationCoordinator.stopInlineDictation(
        sendNow = sendNow,
        expectedSessionKey = expectedSessionKey,
        expectedHubGen = expectedHubGen,
        expectedCaptureToken = expectedCaptureToken,
        expectedOwner = expectedOwner,
    )
    fun cancelInlineDictation(
        expectedSessionKey: SessionKey? = null,
        expectedHubGen: Long? = null,
        expectedCaptureToken: Long? = null,
        expectedOwner: SpatialDictationOwner? = null,
    ) = dictationCoordinator.cancelInlineDictation(
        expectedSessionKey = expectedSessionKey,
        expectedHubGen = expectedHubGen,
        expectedCaptureToken = expectedCaptureToken,
        expectedOwner = expectedOwner,
    )
    fun startVoiceListening(context: Context) = dictationCoordinator.startVoiceListening(context)
    fun stopVoiceListening(autoSend: Boolean = false) = dictationCoordinator.stopVoiceListening(autoSend)
    fun toggleVoiceListening(context: Context) = dictationCoordinator.toggleVoiceListening(context)
    fun toggleVoiceListening() = dictationCoordinator.toggleVoiceListening()
    fun cancelVoiceListening() = dictationCoordinator.cancelVoiceListening()
    fun clearVoiceTranscript() = dictationCoordinator.clearVoiceTranscript()
    fun requestRecordAudioPermission(context: Context) = dictationCoordinator.requestRecordAudioPermission(context)
    fun onRecordAudioPermissionResult(
        context: Context,
        granted: Boolean,
        requestId: Long? = null,
    ) = dictationCoordinator.onRecordAudioPermissionResult(context, granted, requestId)
    fun onVoicePermissionResult(
        context: Context,
        granted: Boolean,
        requestId: Long? = null,
    ) = dictationCoordinator.onRecordAudioPermissionResult(context, granted, requestId)
    fun sendVoiceTranscript() = dictationCoordinator.sendVoiceTranscript()
    fun interruptVoiceOrAssistant() = dictationCoordinator.interruptVoiceOrAssistant()
    fun dispatchQuickVoicePrompt(context: Context, prompt: String) =
        dictationCoordinator.dispatchQuickVoicePrompt(prompt)

    // ---- Messaging, Quick Agent Launch & Interrupt ----

    internal enum class SubmitResult { Sent, NoHub, NothingToSend, PhotosNotReady }

    fun sendMessage(
        sessionKey: SessionKey,
        rawText: String,
        expectedHubGen: Long? = null,
        expectedDictationOwner: SpatialDictationOwner? = null,
        allowedPhotoIds: Set<String>? = null,
        expectedComposerGen: Long? = null,
    ) {
        if (expectedComposerGen != null || allowedPhotoIds != null) {
            val stale = synchronized(runtime.hubStorageLock) {
                if (expectedHubGen != null && runtime.lifecycleGen != expectedHubGen) return
                val ui = _state.value
                val genMismatch = expectedComposerGen != null &&
                    expectedComposerGen != (ui.composerGenerations[sessionKey] ?: 0L)
                val photoMismatch = allowedPhotoIds != null &&
                    ui.pendingPhotos[sessionKey].orEmpty().any { it.id !in allowedPhotoIds }
                genMismatch || photoMismatch
            }
            if (stale) return
        }
        if (dictationCoordinator.interceptActiveInlineSend(sessionKey, expectedHubGen, expectedDictationOwner)) return
        messageSendCoordinator.sendMessage(
            sessionKey = sessionKey,
            rawText = rawText,
            expectedHubGen = expectedHubGen,
            allowedPhotoIds = allowedPhotoIds,
            expectedComposerGen = expectedComposerGen,
        )
    }
    fun sendQuickPrompt(sessionKey: SessionKey, prompt: String, expectedHubGen: Long? = null) =
        messageSendCoordinator.sendQuickPrompt(sessionKey, prompt, expectedHubGen)
    internal fun submitMessage(sessionKey: SessionKey, rawText: String, withComposer: Boolean = true): SubmitResult =
        messageSendCoordinator.submitMessage(sessionKey, rawText, withComposer)
    internal fun sendMessageForTestWithAllowedPhotos(
        sessionKey: SessionKey,
        rawText: String,
        expectedHubGen: Long? = null,
        allowedPhotoIds: Set<String>?,
    ) = messageSendCoordinator.sendMessage(sessionKey, rawText, expectedHubGen, allowedPhotoIds)
    fun dispatchVoicePrompt(prompt: String, expectedHubGen: Long? = null): Boolean =
        messageSendCoordinator.dispatchVoicePrompt(prompt, expectedHubGen)
    suspend fun quickAgentLaunchers(machineId: String): List<AgentLauncher> =
        messageSendCoordinator.quickAgentLaunchers(machineId)
    fun startQuickAgentSession(
        machineId: String? = null,
        agent: String = "claude",
        cwd: String? = null,
        launcherName: String? = null,
        expectedHubGen: Long? = null,
    ) = messageSendCoordinator.startQuickAgentSession(machineId, agent, cwd, launcherName, expectedHubGen)
    fun interruptSession(sessionKey: SessionKey, expectedHubGen: Long? = null) =
        messageSendCoordinator.interruptSession(sessionKey, expectedHubGen)

    // ---- Native Agent Session Lifecycle Operations (Wave 14) ----

    fun refreshAgentLifecyclePreferences() = agentLifecycleCoordinator.refreshPreferences()
    fun refreshArchivedAgentSessions(machineId: String? = null) =
        agentLifecycleCoordinator.refreshArchivedSessions(machineId)
    fun toggleAgentPin(sessionKey: SessionKey, expectedHubGen: Long? = null) =
        agentLifecycleCoordinator.togglePin(sessionKey, expectedHubGen)
    fun toggleAgentMute(sessionKey: SessionKey, expectedHubGen: Long? = null) =
        agentLifecycleCoordinator.toggleMute(sessionKey, expectedHubGen)
    fun renameAgentSession(sessionKey: SessionKey, title: String, expectedHubGen: Long? = null) =
        agentLifecycleCoordinator.renameAgentSession(sessionKey, title, expectedHubGen)
    fun forkAgentSession(sessionKey: SessionKey, expectedHubGen: Long? = null) =
        agentLifecycleCoordinator.forkAgentSession(sessionKey, expectedHubGen)
    fun closeAgentSession(sessionKey: SessionKey, expectedHubGen: Long? = null) {
        agentLifecycleCoordinator.closeAgentSession(sessionKey, expectedHubGen)
        swarmBoardCoordinator.reconcileVisibility()
    }
    fun deleteAgentSession(sessionKey: SessionKey, expectedHubGen: Long? = null) {
        agentLifecycleCoordinator.deleteAgentSession(sessionKey, expectedHubGen)
        swarmBoardCoordinator.reconcileVisibility()
    }
    fun archiveAgentSession(sessionKey: SessionKey, expectedHubGen: Long? = null) {
        agentLifecycleCoordinator.archiveAgentSession(sessionKey, expectedHubGen)
        swarmBoardCoordinator.reconcileVisibility()
    }
    fun restoreArchivedAgentSession(sessionKey: SessionKey) =
        agentLifecycleCoordinator.restoreArchivedSession(sessionKey)
    fun verifyUncertainAgentSession(sessionKey: SessionKey) =
        agentLifecycleCoordinator.verifyUncertainSession(sessionKey)
    fun dismissAgentLifecycleError(sessionKey: SessionKey? = null) =
        agentLifecycleCoordinator.dismissError(sessionKey)

    // ---- Native Standalone Terminal Panes & Home Shell (Wave 16) ----

    internal var terminalPanesOverrideForTest: persona.core.contracts.api.TerminalPanes?
        get() = terminalPanesCoordinator.terminalPanesOverride
        set(value) { terminalPanesCoordinator.terminalPanesOverride = value }

    fun refreshMachineTerminalPanes(machineId: String, expectedHubGen: Long? = null) =
        terminalPanesCoordinator.refreshMachinePanes(machineId, expectedHubGen)

    fun openMachineHomeShell(
        machineId: String,
        reuse: Boolean = true,
        hostKind: String? = null,
        expectedHubGen: Long? = null,
    ) = terminalPanesCoordinator.openHomeShell(machineId, reuse = reuse, kind = hostKind, expectedHubGen = expectedHubGen)

    fun openTerminalPaneItem(
        machineId: String,
        pane: persona.core.contracts.api.PaneItem,
        hostKind: String? = null,
        expectedHubGen: Long? = null,
    ) = terminalPanesCoordinator.openPane(machineId, pane, hostKind = hostKind, expectedHubGen = expectedHubGen)

    fun openNewTerminalTab(
        machineId: String,
        workspaceId: String,
        hostKind: String? = null,
        cwd: String? = null,
        expectedHubGen: Long? = null,
    ) = terminalPanesCoordinator.openNewTab(machineId, workspaceId, kind = hostKind, cwd = cwd, expectedHubGen = expectedHubGen)

    fun splitTerminalPane(
        machineId: String,
        pane: String,
        direction: persona.core.contracts.api.PaneSplitDirection,
        hostKind: String? = null,
        expectedHubGen: Long? = null,
    ) = terminalPanesCoordinator.splitPane(machineId, pane, direction, hostKind = hostKind, expectedHubGen = expectedHubGen)

    fun renameTerminalTab(
        machineId: String,
        tabId: String,
        label: String,
        hostKind: String? = null,
        expectedHubGen: Long? = null,
    ) = terminalPanesCoordinator.renameTab(machineId, tabId, label, hostKind = hostKind, expectedHubGen = expectedHubGen)

    fun closeTerminalPane(
        machineId: String,
        pane: String,
        terminalAddress: String? = null,
        hostKind: String? = null,
        expectedHubGen: Long? = null,
    ) = terminalPanesCoordinator.closePane(machineId, pane, terminalAddress = terminalAddress, hostKind = hostKind, expectedHubGen = expectedHubGen)

    fun closeTerminalTab(
        machineId: String,
        tabId: String,
        hostKind: String? = null,
        paneTerminals: List<String> = emptyList(),
        expectedHubGen: Long? = null,
    ) = terminalPanesCoordinator.closeTab(machineId, tabId, hostKind = hostKind, paneTerminalsInTab = paneTerminals, expectedHubGen = expectedHubGen)

    fun previewCloseFinishedPanes(machineId: String, expectedHubGen: Long? = null) =
        terminalPanesCoordinator.previewCloseFinished(machineId, expectedHubGen)

    fun confirmCloseFinishedPanes(machineId: String, paneIds: List<String>, expectedHubGen: Long? = null) =
        terminalPanesCoordinator.confirmCloseFinished(machineId, paneIds, expectedHubGen)

    fun dismissCloseFinishedPreview(machineId: String, expectedHubGen: Long? = null) =
        terminalPanesCoordinator.dismissFinishedPreview(machineId, expectedHubGen)

    fun dismissTerminalPanesError(machineId: String, expectedHubGen: Long? = null) =
        terminalPanesCoordinator.dismissMachineError(machineId, expectedHubGen)

    // ---- Connection, Pairing, Demo, SSH Tunnel & WebView Auth ----

    fun reconnectHub() = connectionCoordinator.reconnectHub()
    fun refreshLiveSnapshot() = connectionCoordinator.requestLiveSnapshotRefresh()
    fun probeLocalMacHub(endpoint: String = DEFAULT_LOCAL_HUB_URL) = connectionCoordinator.probeLocalMacHub(endpoint)
    fun connectDetectedLocalHub(context: Context) = connectionCoordinator.connectDetectedLocalHub(context)
    internal fun pairFromPrivateHandoff(context: Context, link: String) =
        connectionCoordinator.pairFromPrivateHandoff(context, link)
    fun startPasswordLogin(context: Context, hubAddress: String) =
        connectionCoordinator.startPasswordLogin(context, hubAddress)
    fun enterDemo(context: Context, relocalizingDemo: Boolean = false) =
        connectionCoordinator.enterDemo(context, relocalizingDemo = relocalizingDemo)
    fun exitDemo() = connectionCoordinator.exitDemo()
    fun onQrPairingScanned(context: Context, scannedText: String) =
        connectionCoordinator.onQrPairingScanned(context, scannedText)
    internal fun queueReplacementIfPaired(parsed: ParsedPairingInput, hasStoredHub: Boolean): Boolean =
        connectionCoordinator.queueReplacementIfPaired(parsed, hasStoredHub)
    fun confirmPendingPairLink(context: Context) = connectionCoordinator.confirmPendingPairLink(context)
    fun dismissPendingPairLink() = connectionCoordinator.dismissPendingPairLink()
    fun pairFromInputs(
        context: Context,
        rawLink: String = _state.value.pairingLinkInput,
        manualToken: String = _state.value.pairingTokenInput,
    ) = connectionCoordinator.pairFromInputs(context, rawLink, manualToken)
    fun disconnectHub(context: Context) = connectionCoordinator.disconnectHub(context)
    suspend fun prepareWebViewSession(
        hubUrl: String,
        fallbackToken: String,
        forceRefresh: Boolean = false,
    ): HubWebViewAuth.WebViewAuthSession? =
        connectionCoordinator.prepareWebViewSession(hubUrl, fallbackToken, forceRefresh)
    suspend fun signHubResourceUrl(target: String, fresh: Boolean = false): String? =
        connectionCoordinator.signHubResourceUrl(target, fresh)

    fun loadSshKey() { scope.launch { sshTunnel.loadKey() } }
    fun editSshTunnel(
        host: String? = null,
        port: String? = null,
        user: String? = null,
        targetHost: String? = null,
        targetPort: String? = null,
    ) = sshTunnel.edit(host, port, user, targetHost, targetPort)
    fun setSshAlways(on: Boolean) { scope.launch { val _ = sshTunnel.setAlways(on) } }
    fun testAndSaveSshTunnel(trust: SshHostKey? = null) { scope.launch { val _ = sshTunnel.testAndSave(trust) } }
    fun dismissSshQuestion() = sshTunnel.dismissQuestion()
    fun deleteSshTunnel() { scope.launch { val _ = sshTunnel.delete() } }

    // ---- Photos, Approvals, Reviews, Terminals & Session Streaming ----

    fun attachPhoto(
        context: Context,
        sessionKey: SessionKey,
        expectedHubGen: Long? = null,
        expectedDictationOwner: SpatialDictationOwner? = null,
    ) = photoCoordinator.attachPhoto(context, sessionKey, expectedHubGen, expectedDictationOwner)
    internal fun beginPhotoCapture(
        sessionKey: SessionKey,
        expectedHubGen: Long? = null,
        expectedDictationOwner: SpatialDictationOwner? = null,
    ): String? = photoCoordinator.beginPhotoCapture(sessionKey, expectedHubGen, expectedDictationOwner)
    fun onPhotoCaptured(sessionKey: SessionKey, photoId: String, file: File) =
        photoCoordinator.onPhotoCaptured(sessionKey, photoId, file)
    internal suspend fun uploadStagedPhoto(sessionKey: SessionKey, photoId: String, staged: File) =
        photoCoordinator.uploadStagedPhoto(sessionKey, photoId, staged)
    fun onPhotoCaptureFailed(sessionKey: SessionKey, photoId: String, reason: PhotoFailure) =
        photoCoordinator.onPhotoCaptureFailed(sessionKey, photoId, reason)
    fun removePendingPhoto(
        sessionKey: SessionKey,
        photoId: String,
        expectedHubGen: Long? = null,
        expectedDictationOwner: SpatialDictationOwner? = null,
    ) = photoCoordinator.removePendingPhoto(sessionKey, photoId, expectedHubGen, expectedDictationOwner)
    fun retryPendingPhoto(
        context: Context,
        sessionKey: SessionKey,
        photoId: String,
        expectedHubGen: Long? = null,
        expectedDictationOwner: SpatialDictationOwner? = null,
    ) = photoCoordinator.retryPendingPhoto(context, sessionKey, photoId, expectedHubGen, expectedDictationOwner)
    internal fun sweepPhotoCaptures(
        directory: File,
        sweptBefore: Long = System.currentTimeMillis() - SpatialPhotoCoordinator.CAPTURE_SWEEP_GRACE_MILLIS,
    ) = photoCoordinator.sweepPhotoCaptures(directory, sweptBefore)

    fun toggleSessionReviewPicker(sessionKey: SessionKey, expectedHubGen: Long? = null) =
        approvalCoordinator.toggleSessionReviewPicker(sessionKey, expectedHubGen)
    fun openSessionReviewPicker(sessionKey: SessionKey, expectedHubGen: Long? = null) =
        approvalCoordinator.openSessionReviewPicker(sessionKey, expectedHubGen)
    fun closeSessionReviewPicker(sessionKey: SessionKey, expectedHubGen: Long? = null) =
        approvalCoordinator.closeSessionReviewPicker(sessionKey, expectedHubGen)
    fun refreshSessionReview(sessionKey: SessionKey, expectedHubGen: Long? = null) =
        approvalCoordinator.refreshSessionReview(sessionKey, expectedHubGen)
    fun startSessionReview(
        sessionKey: SessionKey,
        request: SessionReviewRequest = SessionReviewRequest(),
        expectedHubGen: Long? = null,
    ) = approvalCoordinator.startSessionReview(sessionKey, request, expectedHubGen)
    fun resolveInteraction(
        interaction: Interaction,
        action: AnswerAction,
        draft: AnswerDraft = AnswerDraft(),
        expectedHubGen: Long? = null,
    ) = approvalCoordinator.resolveInteraction(interaction, action, draft, expectedHubGen)

    fun sendTerminalKeys(
        sessionKey: SessionKey,
        keys: List<String>,
        text: String = "",
        expectedHubGen: Long? = null,
    ): Boolean = terminalCoordinator.sendTerminalKeys(sessionKey, keys, text, expectedHubGen)
    fun takeOverTerminal(sessionKey: SessionKey, expectedHubGen: Long? = null): Boolean =
        terminalCoordinator.takeOverTerminal(sessionKey, expectedHubGen)
    fun setTerminalViewport(
        sessionKey: SessionKey,
        role: TerminalPanelRole,
        size: TerminalSize,
        expectedHubGen: Long? = null,
    ) = terminalCoordinator.setTerminalViewport(sessionKey, role, size, expectedHubGen)
    fun releaseTerminalViewport(
        sessionKey: SessionKey,
        role: TerminalPanelRole,
        expectedHubGen: Long? = null,
    ) = terminalCoordinator.releaseTerminalViewport(sessionKey, role, expectedHubGen)
    internal fun applyTerminalEvent(event: TerminalEvent, expectedHubGen: Long? = null) =
        terminalCoordinator.applyTerminalEvent(event, expectedHubGen)
    internal fun applyTerminalControlEvent(event: TerminalControlEvent, expectedHubGen: Long? = null) =
        terminalCoordinator.applyTerminalControlEvent(event, expectedHubGen)
    internal fun onTerminalSocketReconnectForTest(preserveSocketGen: Long? = null) {
        val hubGen = synchronized(runtime.hubStorageLock) { runtime.lifecycleGen }
        terminalCoordinator.onSocketReconnectReset(hubGen, preserveSocketGen = preserveSocketGen)
    }
    internal fun simulateEventStreamHelloForTest(socketGen: Long?) {
        terminalCoordinator.setEventStreamSocketGenForTest(socketGen)
    }
    internal fun simulateEventStreamPongForTest(pongId: String?) {
        terminalCoordinator.onEventStreamPong(pongId)
    }
    internal fun resubscribeTerminalForTest(sessionKey: SessionKey, isReconnect: Boolean): Boolean {
        if (!isReconnect && terminalCoordinator.isSubscribedOnCurrentSocket(sessionKey)) return true
        val (hubGen, terminal) = synchronized(runtime.hubStorageLock) {
            runtime.lifecycleGen to (runtime.activeTerminalTransport ?: return false)
        }
        return sessionStreamCoordinator.subscribeTerminalIfStillTracked(
            hubGen = hubGen,
            connection = null,
            terminalTransport = terminal,
            sessionKey = sessionKey,
            isReconnect = isReconnect,
        )
    }

    fun loadSessionItems(sessionKey: SessionKey) = sessionStreamCoordinator.loadSessionItems(sessionKey)
    fun retrySessionItems(sessionKey: SessionKey, expectedHubGen: Long? = null) =
        sessionStreamCoordinator.retrySessionItems(sessionKey, expectedHubGen)
    internal fun buildSessionSubscribePayload(sessionKey: SessionKey): JsonObject =
        sessionStreamCoordinator.buildSessionSubscribePayload(sessionKey)

    fun handleIncomingCommand(context: Context, command: PicoOsHooks.ResolvedIntentCommand) {
        when (command) {
            PicoOsHooks.ResolvedIntentCommand.OpenAssistant -> selectPrimaryDestination(PrimaryDestination.Assistant)
            PicoOsHooks.ResolvedIntentCommand.OpenAgents -> selectPrimaryDestination(PrimaryDestination.Agents)
            PicoOsHooks.ResolvedIntentCommand.ReviewNeedsYou -> reviewNextNeedsYou()
            PicoOsHooks.ResolvedIntentCommand.StartQrPairing -> QrPairingScanActivity.launch(context)
            PicoOsHooks.ResolvedIntentCommand.StartVoiceInput -> {
                PicoOsHooks.openVoiceOrbWindow(context)
                startVoiceListening(context)
            }
            PicoOsHooks.ResolvedIntentCommand.EnterDemo -> enterDemo(context)
            is PicoOsHooks.ResolvedIntentCommand.PairLink -> onQrPairingScanned(context, command.link)
            is PicoOsHooks.ResolvedIntentCommand.OpenAgentWindow -> {
                val target = if (!command.machineId.isNullOrBlank() && !command.sessionId.isNullOrBlank()) {
                    SessionKey(command.machineId, command.sessionId)
                } else {
                    _state.value.agentSessions.firstOrNull()?.key
                }
                if (target != null) popOutAgentWindow(context, target)
            }
            is PicoOsHooks.ResolvedIntentCommand.OpenRemoteScreen -> {
                val requestedId = command.machineId?.trim()?.takeIf(String::isNotEmpty)
                var resolvedMachine: Machine? = null
                var fallbackTargetId: String? = null
                var capturedGen: Long? = null
                var capturedFocusEpoch: Long? = null
                var fallbackHubGen = 0L
                var fallbackEpoch = 0L
                var fallbackLaunchOwner: SpatialHubRuntime.RemoteScreenLaunchOwnership? = null
                synchronized(runtime.hubStorageLock) {
                    val current = _state.value
                    val machine = RemoteScreenTargets.machineForRequest(current, requestedId)
                    val boundId = requestedId ?: machine?.id ?: current.activeRemoteScreenMachineId
                    val isDemo = current.workspaceMode == WorkspaceMode.Demo
                    val isUnpaired = current.workspaceMode == WorkspaceMode.Unpaired
                    when {
                        machine != null && (isDemo || machine.online) -> {
                            resolvedMachine = machine
                            capturedGen = runtime.lifecycleGen
                        }
                        boundId != null -> {
                            fallbackTargetId = boundId
                            fallbackHubGen = runtime.lifecycleGen
                            fallbackEpoch = runtime.remoteScreenFocusEpoch
                            val owner = SpatialHubRuntime.RemoteScreenLaunchOwnership(
                                layoutVersion = presetLayoutVersion,
                                fromPreset = false,
                                launchToken = ++runtime.nextRemoteScreenLaunchToken,
                            )
                            fallbackLaunchOwner = owner
                            capturedGen = if (isUnpaired) null else fallbackHubGen
                            capturedFocusEpoch = if (isUnpaired) null else fallbackEpoch
                            runtime.recordPendingRemoteScreenLaunchLocked(boundId, owner)
                        }
                    }
                }
                val machineToOpen = resolvedMachine
                val fallbackId = fallbackTargetId
                when {
                    machineToOpen != null -> openRemoteScreenWindow(context, machineToOpen, expectedHubGen = capturedGen)
                    fallbackId != null -> {
                        val launched = PicoOsHooks.openDetachedRemoteScreenWindow(
                            context = context,
                            machineId = fallbackId,
                            expectedHubGen = capturedGen,
                            focusEpoch = capturedFocusEpoch,
                            launchToken = fallbackLaunchOwner?.launchToken,
                        )
                        var closeStaleFallback = false
                        synchronized(runtime.hubStorageLock) {
                            if (!launched) {
                                val owner = fallbackLaunchOwner
                                if (owner != null && runtime.removePendingRemoteScreenLaunchLocked(fallbackId, owner)) {
                                    reconcileActiveRemoteScreenAfterRollbackLocked(fallbackId, owner)
                                }
                            } else if (capturedFocusEpoch != null &&
                                (runtime.lifecycleGen != fallbackHubGen || runtime.remoteScreenFocusEpoch != fallbackEpoch)
                            ) {
                                closeStaleFallback = canSafelyCloseExcludedRemoteScreenLocked(fallbackId, capturedFocusEpoch)
                            }
                        }
                        if (closeStaleFallback) {
                            PicoOsHooks.closeDetachedRemoteScreenWindow(context, fallbackId)
                        }
                    }
                }
            }
        }
    }

    // ---- JVM Test Hooks ----

    internal fun installLiveTransportsForTest(
        hubScope: HubScope,
        transport: MessageTransport,
        composer: ChatComposerService?,
        workspaceMode: WorkspaceMode = WorkspaceMode.Live("https://hub.example.com", hubScope.hubId, ConnectionState.Online),
        imageLimits: ImageLimitsTable = ImageLimitsTable.Standard,
        sessions: List<Session> = emptyList(),
        chatTransport: ChatTransport? = null,
        inboxTransport: InboxAssistantTransport? = null,
        tasksApi: TasksApi? = null,
        hubParity: HubParitySnapshot? = null,
        terminalTransport: TerminalTransport? = null,
        hubUrl: String? = null,
        candidates: List<String> = emptyList(),
        token: String? = null,
        fingerprint: String? = null,
    ) {
        val switchedHubScope: Boolean
        synchronized(runtime.hubStorageLock) {
            switchedHubScope = runtime.activeHubScope != null && runtime.activeHubScope != hubScope
            runtime.activeHubScope = hubScope
            if (hubUrl != null) runtime.activeHubUrl = hubUrl
            if (candidates.isNotEmpty()) runtime.activeCandidates = candidates
            if (token != null) runtime.activeToken = token
            if (fingerprint != null) runtime.activeFingerprint = fingerprint
            runtime.activeMessageTransport = transport
            runtime.activeComposerService = composer
            if (terminalTransport != null) {
                runtime.activeTerminalTransport = terminalTransport
            }
            if (chatTransport != null) runtime.activeChatTransport = chatTransport
            if (inboxTransport != null) runtime.activeInboxTransport = inboxTransport
            if (tasksApi != null) runtime.activeTasksApi = tasksApi
            runtime.activeImageLimits = { imageLimits }
            sessionStreamCoordinator.clearAutoRetryLocked()
            approvalCoordinator.clearResolvingCountsLocked()
            messageSendCoordinator.clearDeferredRestoresLocked()
            synchronized(runtime.terminalGridsLock) { messageSendCoordinator.clearRetryOpIdsLocked() }
        }
        _state.update { current ->
            current.copy(
                workspaceMode = workspaceMode,
                sessions = sessions,
                drafts = if (switchedHubScope) emptyMap() else current.drafts,
                composerGenerations = if (switchedHubScope) emptyMap() else current.composerGenerations,
                pendingPhotos = if (switchedHubScope) emptyMap() else current.pendingPhotos,
                sendingPhotos = if (switchedHubScope) emptyMap() else current.sendingPhotos,
                optimisticMessages = if (switchedHubScope) emptyMap() else current.optimisticMessages,
                resolvingInteractionIds = emptySet(),
                interactionAckResetGenerations = emptyMap(),
                hubParity = hubParity ?: current.hubParity,
            )
        }
    }

    internal fun activeItemsAutoRetryCountForTest(): Int = sessionStreamCoordinator.activeItemsAutoRetryCountForTest()
    internal fun retryOpIdCountForTest(): Int = messageSendCoordinator.retryOpIdCountForTest()
    internal fun activeTerminalSessionsSnapshot(): Set<SessionKey> = sessionStreamCoordinator.activeTerminalSessionsSnapshot()
    internal fun subscribedSessionsSnapshot(): Set<SessionKey> = sessionStreamCoordinator.subscribedSessionsSnapshot()
    internal fun currentLifecycleGenForTest(): Long = synchronized(runtime.hubStorageLock) { runtime.lifecycleGen }

    internal var beforeServerUpdateStartDispatchForTest: (() -> Unit)?
        get() = serverSettingsCoordinator.beforeStartDispatchHookForTest
        set(value) {
            serverSettingsCoordinator.beforeStartDispatchHookForTest = value
        }

    internal var beforeServerUpdateCancelDispatchForTest: (() -> Unit)?
        get() = serverSettingsCoordinator.beforeCancelDispatchHookForTest
        set(value) {
            serverSettingsCoordinator.beforeCancelDispatchHookForTest = value
        }

    internal var beforeServerUpdateAutoDispatchForTest: (() -> Unit)?
        get() = serverSettingsCoordinator.beforeAutoDispatchHookForTest
        set(value) {
            serverSettingsCoordinator.beforeAutoDispatchHookForTest = value
        }

    internal var savePartialNotificationPrefsOverrideForTest: (suspend (input: Boolean?, done: persona.core.contracts.api.DoneNotification?) -> persona.core.contracts.api.DeviceNotificationPreferences)?
        get() = serverSettingsCoordinator.partialDevicePrefsSaveOverride
        set(value) {
            serverSettingsCoordinator.partialDevicePrefsSaveOverride = value
        }

    internal var beforeServerUpdateRefreshCommitLockForTest: (() -> Unit)?
        get() = serverSettingsCoordinator.beforeRefreshCommitLockHookForTest
        set(value) {
            serverSettingsCoordinator.beforeRefreshCommitLockHookForTest = value
        }

    internal var updatesRouteCurrentOverrideForTest: (() -> Boolean)?
        get() = serverSettingsCoordinator.updatesRouteCurrentOverrideForTest
        set(value) {
            serverSettingsCoordinator.updatesRouteCurrentOverrideForTest = value
        }

    internal fun simulateServerSettingsRouteChangeForTest(hubGen: Long) {
        synchronized(runtime.hubStorageLock) {
            serverSettingsCoordinator.onHubRouteChangedLocked(hubGen)
        }
    }

    internal fun teardownActiveHubForTest(preserveFocusEpochs: Boolean = false) {
        val prev = synchronized(runtime.hubStorageLock) {
            connectionCoordinator.teardownActiveHubLocked(preserveFocusEpochs = preserveFocusEpochs)
        }
        dictationCoordinator.finalizeCancelVoice(prev.voiceCutoffToken)
        prev.demoHub?.close()
        prev.liveConnection?.close()
    }

    internal fun simulateDemoRelocalizationStateRestoreForTest(
        machines: List<Machine>,
        sessions: List<Session>,
    ) {
        synchronized(runtime.hubStorageLock) {
            val onlineIds = machines.asSequence().filter { it.online }.map { it.id }.toHashSet()
            val restoredActiveScreen = runtime.restoreActiveRemoteScreenAfterRelocalizationLocked(onlineIds)
            _state.update { current ->
                current.copy(
                    workspaceMode = WorkspaceMode.Demo,
                    machines = machines,
                    sessions = sessions,
                    activeRemoteScreenMachineId = restoredActiveScreen,
                )
            }
        }
    }

    internal fun trackedSubscribedSessionsForTest(): Set<SessionKey> =
        sessionStreamCoordinator.trackedSubscribedSessionsSnapshotForTest()

    internal fun trackedActiveTerminalsForTest(): Set<SessionKey> =
        sessionStreamCoordinator.trackedTerminalsSnapshot().toSet()

    internal fun seedTestStateForTest(
        state: SpatialUiState,
        subscribed: Set<SessionKey> = emptySet(),
        activeTerminals: Set<SessionKey> = emptySet(),
    ) {
        synchronized(runtime.hubStorageLock) {
            _state.value = state
            synchronized(runtime.terminalGridsLock) {
                sessionStreamCoordinator.seedTrackingForTestLocked(subscribed, activeTerminals)
            }
        }
    }

    internal fun simulateInlineDictationForTest(
        sessionKey: SessionKey,
        baseDraft: String,
        voice: VoiceOrbState,
        expectedHubGen: Long? = null,
        owner: SpatialDictationOwner = SpatialDictationOwner.Cockpit,
    ) = dictationCoordinator.simulateInlineDictationForTest(sessionKey, baseDraft, voice, expectedHubGen, owner)

    internal fun simulateOrbDictationForTest(
        voice: VoiceOrbState,
        expectedHubGen: Long? = null,
    ) = dictationCoordinator.simulateOrbDictationForTest(voice, expectedHubGen)

    internal fun emitVoiceStateForTest(voice: VoiceOrbState) = dictationCoordinator.emitVoiceStateForTest(voice)

    internal fun applyInteractionResolvedForTest(interactionId: String) =
        sessionStreamCoordinator.updatePendingInteraction(interactionId = interactionId)

    internal fun applyServerEventForTest(event: ServerEvent, expectedHubGen: Long? = null) =
        sessionStreamCoordinator.applyServerEventForTest(event, expectedHubGen)

    internal fun startDashboardMetricsOrderSeqForTest(): Long = synchronized(runtime.hubStorageLock) {
        machineMetricsCoordinator.nextTelemetryOrderSeqLocked()
    }

    internal fun recordCanceledDashboardFetchForTest(
        fullMetrics: Map<String, persona.core.contracts.MachineMetrics>,
    ) {
        synchronized(runtime.hubStorageLock) {
            val _ = parityCoordinator.classifyAndRecordDashboardFetchLocked(runtime.lifecycleGen, fullMetrics)
        }
    }

    internal fun currentMachinesEventSeqForTest(): Long = synchronized(runtime.hubStorageLock) {
        runtime.machinesEventSeq
    }

    internal fun applyDashboardMetricsForTest(
        fullMetrics: Map<String, persona.core.contracts.MachineMetrics>?,
        dashboardOrderSeq: Long? = null,
        metricsUnsupported: Boolean = false,
    ) {
        synchronized(runtime.hubStorageLock) {
            val orderSeq = dashboardOrderSeq ?: machineMetricsCoordinator.nextTelemetryOrderSeqLocked()
            parityCoordinator.applyParityResultLocked(
                hubGen = runtime.lifecycleGen,
                dashboardOrderSeq = orderSeq,
                fullMetrics = fullMetrics,
                metricsUnsupported = metricsUnsupported,
            )
        }
    }

    internal fun reconcileLiveSnapshotForTest(
        machines: List<Machine>? = null,
        sessions: List<Session>? = null,
        interactions: List<Interaction>? = null,
        mainAssistantId: String? = null,
        startMachinesEventSeq: Long? = null,
    ) {
        val (hubGen, confirmedRemovals, promotedTerminals) = synchronized(runtime.hubStorageLock) {
            val authoritativeMachines = if (startMachinesEventSeq == null || runtime.machinesEventSeq == startMachinesEventSeq) {
                machines
            } else {
                null
            }
            val res = connectionCoordinator.reconcileLiveSnapshotLocked(
                machines = authoritativeMachines,
                sessions = sessions,
                interactions = interactions,
                mainAssistantId = mainAssistantId,
            )
            Triple(runtime.lifecycleGen, res.confirmedRemovalKeys, res.promotedTerminalKeys)
        }
        confirmedRemovals.forEach { key ->
            sessionStreamCoordinator.closeSubwindowIfInspecting(hubGen, key)
        }
        if (runtime.isCurrentHubGen(hubGen)) {
            promotedTerminals.forEach { key ->
                terminalCoordinator.ensureTerminalPreview(
                    sessionKey = key,
                    expectedHubGen = hubGen,
                    requireMountedConsumer = true,
                )
            }
        }
    }

    internal fun reconcileMachineSessionsForTest(machineId: String, sessions: List<Session>) {
        val (hubGen, confirmedRemovals, promotedTerminals) = synchronized(runtime.hubStorageLock) {
            val previousSessions = _state.value.sessions
            runtime.recordSessionsEventLocked(machineId, sessions)
            agentModesCoordinator.reconcileSessionsLocked(sessions, complete = false, machineId = machineId)
            val removals = agentLifecycleCoordinator.reconcileSessionsLocked(sessions, complete = false, machineId = machineId)
            removals.forEach { runtime.searchOpenedSessions.remove(it) }
            _state.update { current ->
                current.copy(sessions = runtime.mergeMachineSessionsEventLocked(current.sessions, machineId, sessions))
            }
            val promoted = sessionStreamCoordinator.findPromotedStubTerminalsLocked(previousSessions)
            Triple(runtime.lifecycleGen, removals, promoted)
        }
        confirmedRemovals.forEach { key ->
            sessionStreamCoordinator.closeSubwindowIfInspecting(hubGen, key)
        }
        if (runtime.isCurrentHubGen(hubGen)) {
            promotedTerminals.forEach { key ->
                terminalCoordinator.ensureTerminalPreview(
                    sessionKey = key,
                    expectedHubGen = hubGen,
                    requireMountedConsumer = true,
                )
            }
        }
    }

    internal fun ensureAgentSessionStubForTest(sessionKey: SessionKey, title: String) {
        sessionStreamCoordinator.ensureAgentSessionStub(sessionKey, title)
    }

    internal fun seedPreservedSessionStubForTest(session: Session) {
        synchronized(runtime.hubStorageLock) {
            runtime.searchOpenedSessions[session.key] = session
            _state.update { current ->
                current.copy(sessions = current.sessions.filterNot { it.key == session.key } + session)
            }
        }
    }

    internal fun ensureTerminalPreviewForTest(
        sessionKey: SessionKey,
        expectedHubGen: Long? = null,
        requireMountedConsumer: Boolean = false,
    ) {
        terminalCoordinator.ensureTerminalPreview(
            sessionKey = sessionKey,
            expectedHubGen = expectedHubGen,
            requireMountedConsumer = requireMountedConsumer,
        )
    }

    internal fun simulateHubRouteChangeForTest(newUrl: String) {
        synchronized(runtime.hubStorageLock) {
            agentModesCoordinator.onHubRouteChangedLocked(runtime.lifecycleGen, newUrl)
            _state.update { current ->
                val mode = current.workspaceMode as? WorkspaceMode.Live ?: return@update current
                val existingCreds = current.remoteScreenCredentials
                val updatedCreds = if (existingCreds != null) {
                    existingCreds.copy(hubUrl = newUrl)
                } else {
                    RemoteScreenCredentials(hubUrl = newUrl)
                }
                val updatedTargets = RemoteScreenTargets.rehydrateForRoute(
                    targets = current.remoteScreenTargets,
                    credentials = updatedCreds,
                )
                runtime.invalidateRemoteScreenPhasesForRouteChangeLocked(
                    previousTargets = current.remoteScreenTargets,
                    updatedTargets = updatedTargets,
                    previousCredentials = existingCreds,
                    updatedCredentials = updatedCreds,
                )
                current.copy(
                    workspaceMode = mode.copy(hubAddress = newUrl),
                    remoteScreenCredentials = updatedCreds,
                    remoteScreenTargets = updatedTargets,
                    remoteScreenRouteEpoch = runtime.remoteScreenRouteEpoch,
                )
            }
        }
    }

    internal fun simulateSocketHelloDropForTest(expectedHubGen: Long? = null) {
        terminalCoordinator.onSocketReconnectReset(
            expectedHubGen = expectedHubGen ?: currentLifecycleGenForTest(),
            onlyIfDisconnected = true,
        )
    }

    companion object {
        internal const val DEMO_WORKSPACE_HUB_ID = "demo"
        const val DEFAULT_LOCAL_HUB_URL = SpatialHubEndpoints.DEFAULT_LOCAL_HUB_URL
        internal const val SSH_TUNNEL_STAGE = SpatialErrorFormatting.SSH_TUNNEL_STAGE
        internal const val SSH_TUNNEL_FAILED = SpatialErrorFormatting.SSH_TUNNEL_FAILED
        internal val ITEMS_AUTO_RETRY_DELAYS_MS = SpatialErrorFormatting.ITEMS_AUTO_RETRY_DELAYS_MS

        val shared: SpatialAppController = SpatialAppController()

        internal fun mergeSessionItems(existing: List<Item>, incoming: List<Item>): List<Item> =
            SpatialParityCodecs.mergeSessionItems(existing, incoming)
        internal fun parseHubDictationSettings(assistantJson: JsonObject): HubDictationSettings =
            SpatialParityCodecs.parseHubDictationSettings(assistantJson)
        internal fun filterAllowedHubUrls(address: String, candidates: List<String> = emptyList()): List<String> =
            SpatialHubEndpoints.filterAllowedHubUrls(address, candidates)
        internal fun pairedHubUrls(paired: PairedHub, previous: SecureHubStore.StoredHub?, loopback: Boolean): List<String> =
            SpatialHubEndpoints.pairedHubUrls(paired, previous, loopback)
        internal fun prioritizeLoopbackUrls(urls: List<String>): List<String> =
            SpatialHubEndpoints.prioritizeLoopbackUrls(urls)
        internal fun resolveHubWebAccess(
            liveUrl: String,
            allAllowedUrls: List<String>,
            token: String,
            fingerprint: String?,
            systemOrigins: Set<String>,
        ): HubWebAccess? = SpatialHubEndpoints.resolveHubWebAccess(liveUrl, allAllowedUrls, token, fingerprint, systemOrigins)
        fun buildAuthenticatedWebUrl(access: HubWebAccess, path: String): String? =
            SpatialHubEndpoints.buildAuthenticatedWebUrl(access, path)
        internal fun parseLocalHealthPayload(endpoint: String, bodyText: String): LocalHubProbeState =
            SpatialHubEndpoints.parseLocalHealthPayload(endpoint, bodyText)
        internal fun parseInboxItems(root: JsonObject): List<InboxItemSummary> =
            SpatialParityCodecs.parseInboxItems(root)
        internal fun parseDirectionSummaries(root: JsonObject): List<DirectionSummary> =
            SpatialParityCodecs.parseDirectionSummaries(root)
        internal fun summarizeTokenUsage(days: List<UsageDay>, activeWindowsCount: Int = 0): TokenUsageSummary =
            SpatialParityCodecs.summarizeTokenUsage(days, activeWindowsCount)
        internal fun normalizeQuickAgentId(rawAgent: String): String =
            SpatialParityCodecs.normalizeQuickAgentId(rawAgent)
        internal fun buildApprovalReceipt(
            interaction: Interaction,
            submitted: Resolution,
            outcome: ResolveOutcome,
        ): SpatialApprovalReceipt? = SpatialParityCodecs.buildApprovalReceipt(interaction, submitted, outcome)
        internal fun formatCoreText(text: CoreText, languageTag: String = ""): String =
            SpatialErrorFormatting.formatCoreText(text, languageTag)
        internal fun formatPairingFailure(error: Throwable, languageTag: String = ""): String =
            SpatialErrorFormatting.formatPairingFailure(error, languageTag)
        internal fun formatUserFacingError(error: Throwable, languageTag: String = ""): String =
            SpatialErrorFormatting.formatUserFacingError(error, languageTag)
        internal const val MACHINES_PERIODIC_REFRESH_MS: Long = 60_000L

        internal fun classifySpatialItemsError(error: Throwable): Pair<ItemsErrorKind, Boolean> =
            SpatialErrorFormatting.classifySpatialItemsError(error)
    }
}
