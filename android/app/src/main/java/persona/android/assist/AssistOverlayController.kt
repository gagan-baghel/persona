package persona.android.assist

import android.graphics.Bitmap
import android.util.Log
import java.time.Instant
import java.time.OffsetDateTime
import java.util.UUID
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import persona.core.contracts.FeedItem
import persona.core.contracts.ModelPick
import persona.core.contracts.ProtocolCompatibility
import persona.core.domain.injectedOf
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.DeliveryState
import persona.core.contracts.api.DigitalAssistantModelCatalog
import persona.core.contracts.api.DigitalAssistantModelChoice
import persona.core.contracts.api.OutboxMessage
import persona.core.designsystem.AssistantVisualSettings
import persona.core.domain.models.ModelPanel
import persona.core.domain.tasks.TasksStore
import persona.core.domain.views.AssistantCardsHost
import persona.feature.chat.ChatLinkContext
import persona.feature.chat.ComposerAttachment

internal const val ASSIST_LOG_TAG = "PersonaAssist"

internal enum class AssistCaptureStatus {
    /** VoiceInteractionSession opened; awaiting async `onHandleScreenshot` callback. */
    Waiting,

    /** Screenshot is staged strictly in memory; NOT written to disk and NOT attached yet. */
    Available,

    /** User manually tapped "Attach current screen"; written to `cacheDir/assist/` for next send. */
    Attached,

    /** System explicitly returned null (`FLAG_SECURE` / protected page) or bitmap preparation failed. */
    Unavailable,

    /** System did not deliver `onHandleScreenshot` before timeout; still upgrades if a late bitmap arrives. */
    TimedOut,

    /** User disabled system Digital Assistant screenshots (e.g. `assist_screenshot_enabled = 0` or userDisabledShowContext). */
    DisabledBySettings,

    /** Entry point does not provide screenshots, device is locked, or capture was released after send. */
    NotSupported,
}

internal enum class AssistHubStatus {
    Connecting,
    Ready,
    Offline,
    Unpaired,
}

internal enum class AssistTurnDelivery {
    Sending,
    Sent,
    Queued,
    Failed,
}

internal data class AssistOverlayTurn(
    val id: String,
    val fromUser: Boolean,
    val text: String,
    val streaming: Boolean = false,
    val hasScreenAttachment: Boolean = false,
    val delivery: AssistTurnDelivery = AssistTurnDelivery.Sent,
    val eventKind: String? = null,
    val eventState: String? = null,
    val eventDetail: String? = null,
    /**
     * The transcript item id the hub keys this reply's ```persona-view blocks under (`<item id>/<n>`,
     * docs/assistant/assistant-views.md "Card identity"); [id] when the hub settled no other.
     */
    val canonicalId: String = id,
    /** A live card of the conversation (a feed `view` item's ref), drawn as the hub's latest version of it. */
    val viewRef: String? = null,
) {
    val isEventStrip: Boolean get() = eventKind != null
    val isLiveCard: Boolean get() = viewRef != null
}

/** Target conversation routed by the Digital Assistant floating overlay. */
internal sealed interface AssistTargetConversation {
    /** Default: the Hub's main conversation (never auto-creates side conversations). */
    data object Main : AssistTargetConversation

    /** An existing non-main assistant conversation (or a newly created standalone conversation). */
    data class Existing(
        val key: SessionKey,
        val title: String,
        val modelPick: ModelPick? = null,
    ) : AssistTargetConversation

    /** Staged new conversation: next send creates a standalone non-main chat with the chosen model. */
    data object NewChat : AssistTargetConversation
}

/** One non-archived, sendable non-main assistant conversation exposed in the overlay picker. */
internal data class AssistConversationOption(
    val key: SessionKey,
    val title: String,
    val modelPick: ModelPick? = null,
    val working: Boolean = false,
)

internal data class AssistHubSnapshot(
    val status: AssistHubStatus = AssistHubStatus.Connecting,
    val mainSession: SessionKey? = null,
    val mainModelPick: ModelPick? = null,
    val mainWorking: Boolean = false,
    val activeSession: SessionKey? = mainSession,
    val activeTitle: String? = null,
    val activeModelPick: ModelPick? = mainModelPick,
    val activeWorking: Boolean = mainWorking,
    val conversations: List<AssistConversationOption> = emptyList(),
    val conversationsLoaded: Boolean = false,
    val availableConversationKeys: Set<SessionKey>? = null,
    val chatSnapshot: ChatSnapshot? = null,
    val outbox: List<OutboxMessage> = emptyList(),
    /** The pairing's tasks store, whose card store and actions the overlay's cards answer through (as the chat's). */
    val tasks: TasksStore? = null,
    /** The observed conversation's live cards (`view` feed items), in feed order. */
    val feedViews: List<FeedItem> = emptyList(),
    /** The hub's visual answers preferences, as the app provides them to the chat. */
    val visualSettings: AssistantVisualSettings = AssistantVisualSettings(),
)

internal data class AssistOverlayUiState(
    val invocationId: String = "",
    val deviceLocked: Boolean = false,
    val captureStatus: AssistCaptureStatus = AssistCaptureStatus.Waiting,
    val attachedScreenshot: ComposerAttachment? = null,
    val attachedContext: ChatLinkContext? = null,
    val hasStagedContext: Boolean = false,
    val attachingScreen: Boolean = false,
    val hubStatus: AssistHubStatus = AssistHubStatus.Connecting,
    val mainSession: SessionKey? = null,
    val targetConversation: AssistTargetConversation = AssistTargetConversation.Main,
    val availableConversations: List<AssistConversationOption> = emptyList(),
    val modelChoice: DigitalAssistantModelChoice = DigitalAssistantModelChoice(),
    val modelPickerOpen: Boolean = false,
    val modelCatalog: DigitalAssistantModelCatalog = DigitalAssistantModelCatalog(),
    val modelEffortSpecs: Map<AssistModelMetaKey, AssistModelEffortSpec> = emptyMap(),
    val recentModels: List<DigitalAssistantModelChoice> = emptyList(),
    val modelFallbackAvailable: Boolean = false,
    val draftText: String = "",
    val sending: Boolean = false,
    val awaitingReply: Boolean = false,
    val errorMessage: String? = null,
    val turns: List<AssistOverlayTurn> = emptyList(),
    /** The target conversation's cards (store and actions); null: cards only draw. */
    val cardsHost: AssistantCardsHost? = null,
    val visualSettings: AssistantVisualSettings = AssistantVisualSettings(),
) {
    val expanded: Boolean get() = !deviceLocked && (turns.isNotEmpty() || sending)
    val canSend: Boolean
        get() = !deviceLocked &&
            !sending &&
            !attachingScreen &&
            hubStatus == AssistHubStatus.Ready &&
            (draftText.isNotBlank() || attachedScreenshot != null)
}

internal data class SentOverlayTurn(
    val clientMessageId: String,
    val displayText: String,
    val hasScreenAttachment: Boolean,
    val ackedByServer: Boolean = false,
)

/**
 * Pure state machine and coordinator for Persona's floating Digital Assistant overlay.
 *
 * Privacy, routing, and lifecycle guarantees:
 * - While the device is locked (`deviceLocked == true`), incoming screenshots and assist context
 *   are discarded immediately and sending to the Hub is blocked until unlocked.
 * - Incoming `onHandleScreenshot` bitmaps and filtered `onHandleAssist` context are staged ONLY
 *   in memory until the user explicitly taps "Attach current screen".
 * - Disk writes (`cacheDir/assist/`) happen strictly upon manual user confirmation, and are deleted
 *   immediately upon removal (`×`), successful upload/send, or overlay dismissal.
 * - By default every invocation targets the Hub's main conversation without creating side chats.
 *   Users can optionally switch to another non-archived conversation or stage a new standalone
 *   conversation so each conversation runs on its own independent `model_pick` without overwriting
 *   the main conversation's model or history.
 */
internal class AssistOverlayController(
    private val mainScope: CoroutineScope,
    private val prepareScreenshot: suspend (Bitmap) -> Bitmap?,
    private val saveScreenshot: suspend (Bitmap, String) -> ComposerAttachment?,
    private val deleteScreenshot: suspend (ComposerAttachment) -> Unit,
    private val prepareMainModel: suspend (pick: ModelPick?, clearIfDefault: Boolean) -> SessionKey? = { _, _ -> null },
    private val prepareConversationModel: suspend (targetSession: SessionKey?, pick: ModelPick?, clearIfDefault: Boolean) -> SessionKey? =
        { target, pick, clearIfDefault ->
            if (target == null) prepareMainModel(pick, clearIfDefault) else target
        },
    private val createNewConversation: suspend (pick: ModelPick?) -> SessionKey = {
        throw UnsupportedOperationException()
    },
    private val onSelectObservedSession: (SessionKey?) -> Unit = {},
    private val sendTextToMain: suspend (SessionKey?, String, String) -> Unit,
    private val sendWithScreenToMain: suspend (SessionKey?, String, ComposerAttachment, ChatLinkContext?, String) -> Unit,
    private val loadModelCatalog: suspend (Boolean) -> DigitalAssistantModelCatalog = {
        DigitalAssistantModelCatalog(loading = false, groups = emptyList(), hubAvailable = false)
    },
    private val loadOverlayModelCatalog: (suspend (Boolean) -> AssistOverlayModelCatalogPayload)? = null,
    private val onPersistDefaultModel: () -> Unit = {},
    private val onPersistModelChoice: (DigitalAssistantModelChoice) -> Unit = {},
    private val onPersistSelection: (AssistOverlaySelection) -> Unit = {},
    private val onRecordRecentModel: (DigitalAssistantModelChoice) -> Unit = {},
    private val publishDraftForFullApp: (String, ComposerAttachment?, ChatLinkContext?, String, SessionKey?) -> Unit,
    private val onWakeHub: () -> Unit,
    private val onLaunchFullApp: (SessionKey?) -> Unit,
    private val onDismiss: () -> Unit,
    private val screenOnlyDisplayLabel: () -> String,
    private val defaultSendError: () -> String,
    private val defaultModelStartError: () -> String = defaultSendError,
    private val initialModelChoice: DigitalAssistantModelChoice = DigitalAssistantModelChoice(),
    private val initialSelection: AssistOverlaySelection = AssistOverlaySelection(),
    private val initialRecentModels: List<DigitalAssistantModelChoice> = emptyList(),
    private val screenshotWaitTimeoutMillis: Long = SCREENSHOT_WAIT_TIMEOUT_MILLIS,
    private val noFlagScreenshotGraceMillis: Long = NO_FLAG_SCREENSHOT_GRACE_MILLIS,
    private val nextId: () -> String = { UUID.randomUUID().toString() },
    private val log: (String) -> Unit = { message -> Log.i(ASSIST_LOG_TAG, message) },
) {
    private val mutableState = MutableStateFlow(
        AssistOverlayUiState(
            modelChoice = initialModelChoice,
            recentModels = initialRecentModels,
        ),
    )
    val state: StateFlow<AssistOverlayUiState> = mutableState.asStateFlow()

    private var invocationOpen = false
    private var invocationId = ""
    private var deviceLockedForInvocation = false
    private var cachedCardsHost: AssistantCardsHost? = null
    private var captureDiscardedForInvocation = false
    private var stagedBitmap: Bitmap? = null
    private var stagedContext: ChatLinkContext? = null
    private var stagedContextFocused = false
    private var handedOffAttachment: ComposerAttachment? = null

    private var hubSnapshot = AssistHubSnapshot()
    private var resolvedMainSession: SessionKey? = null
    private var baselineItemIds: Set<String> = emptySet()
    private var baselineCaptured = false
    private val sentTurns = mutableListOf<SentOverlayTurn>()
    private val confirmedClientIds = mutableSetOf<String>()
    private val workingSeenClientIds = mutableSetOf<String>()
    private var heldProjection: OverlayTurnsProjection? = null
    private var persistedModelChoice: DigitalAssistantModelChoice = initialModelChoice
    private var persistedSelection: AssistOverlaySelection = initialSelection
    private var persistedRecentModels: List<DigitalAssistantModelChoice> = initialRecentModels
    private var justCreatedTargetKey: SessionKey? = null
    private var clearMainModelOnNextSend = false
    private var userModifiedTargetModel = false
    private var clearTargetModelOnNextSend = false
    private var cachedCatalog: DigitalAssistantModelCatalog? = null
    private var cachedEffortSpecs: Map<AssistModelMetaKey, AssistModelEffortSpec> = emptyMap()

    private var screenshotWaitJob: Job? = null
    private var stageJob: Job? = null
    private var attachJob: Job? = null
    private var sendJob: Job? = null
    private var catalogJob: Job? = null

    /** Starts a fresh overlay session; idempotent within an active invocation (e.g. `onPrepareShow` -> `onShow`). */
    fun beginSession(
        supportsScreenshot: Boolean,
        showFlags: Int = 0,
        deviceLocked: Boolean = false,
        screenshotDisabledBySettings: Boolean = false,
        expectScreenshotFromFlags: Boolean = true,
    ) {
        if (invocationOpen) {
            if (deviceLocked && !deviceLockedForInvocation) {
                lockSession()
            } else if (!deviceLockedForInvocation && screenshotDisabledBySettings) {
                val status = mutableState.value.captureStatus
                val hasLiveScreenshot = stagedBitmap?.let { !it.isRecycled } == true ||
                    status == AssistCaptureStatus.Available ||
                    status == AssistCaptureStatus.Attached
                if (!hasLiveScreenshot) {
                    screenshotWaitJob?.cancel()
                    screenshotWaitJob = null
                    if (status != AssistCaptureStatus.DisabledBySettings) {
                        log("screenshotDisabledBySettings correctedFrom=$status status=DisabledBySettings")
                        mutableState.update { it.copy(captureStatus = AssistCaptureStatus.DisabledBySettings) }
                    }
                }
            }
            return
        }
        cleanupJobsAndResources(deleteAttached = true)
        invocationOpen = true
        invocationId = nextId()
        deviceLockedForInvocation = deviceLocked
        val allowCapture = supportsScreenshot && !deviceLocked
        captureDiscardedForInvocation = !allowCapture
        handedOffAttachment = null
        resolvedMainSession = hubSnapshot.mainSession
        baselineItemIds = emptySet()
        baselineCaptured = false
        sentTurns.clear()
        justCreatedTargetKey = null
        confirmedClientIds.clear()
        workingSeenClientIds.clear()
        heldProjection = null
        userModifiedTargetModel = false
        clearTargetModelOnNextSend = false
        val restored = resolveInitialSelectionForSession()
        onSelectObservedSession((restored.target as? AssistTargetConversation.Existing)?.key)
        val initialCaptureStatus = when {
            !allowCapture -> AssistCaptureStatus.NotSupported
            screenshotDisabledBySettings -> AssistCaptureStatus.DisabledBySettings
            else -> AssistCaptureStatus.Waiting
        }
        log(
            "beginSession supportsScreenshot=$supportsScreenshot showFlags=$showFlags " +
                "deviceLocked=$deviceLocked disabledBySettings=$screenshotDisabledBySettings " +
                "expectFromFlags=$expectScreenshotFromFlags initialCapture=$initialCaptureStatus",
        )
        if (!deviceLocked) {
            onWakeHub()
        }
        mutableState.value = AssistOverlayUiState(
            invocationId = invocationId,
            deviceLocked = deviceLocked,
            captureStatus = initialCaptureStatus,
            hubStatus = hubSnapshot.status,
            mainSession = hubSnapshot.mainSession,
            targetConversation = restored.target,
            availableConversations = mergeAvailableConversations(
                remote = hubSnapshot.conversations,
                target = restored.target,
                activeSession = hubSnapshot.activeSession,
                activeWorking = hubSnapshot.activeWorking,
            ),
            modelChoice = restored.modelChoice,
            modelCatalog = cachedCatalog ?: DigitalAssistantModelCatalog(),
            modelEffortSpecs = cachedEffortSpecs,
            recentModels = persistedRecentModels,
        )
        val effectiveWaitMillis = if (expectScreenshotFromFlags) {
            screenshotWaitTimeoutMillis
        } else {
            minOf(screenshotWaitTimeoutMillis, noFlagScreenshotGraceMillis)
        }
        if (initialCaptureStatus == AssistCaptureStatus.Waiting && effectiveWaitMillis > 0L) {
            val activeId = invocationId
            screenshotWaitJob = mainScope.launch {
                delay(effectiveWaitMillis)
                if (invocationOpen && invocationId == activeId &&
                    mutableState.value.captureStatus == AssistCaptureStatus.Waiting
                ) {
                    log("screenshotWaitTimeout status=TimedOut waitMs=$effectiveWaitMillis expectFromFlags=$expectScreenshotFromFlags")
                    mutableState.update { it.copy(captureStatus = AssistCaptureStatus.TimedOut) }
                }
            }
        }
    }

    /** Transitions an already-open locked session into unlocked state (e.g., after keyguard dismissal). */
    fun onDeviceUnlocked() {
        if (!invocationOpen || !deviceLockedForInvocation) return
        deviceLockedForInvocation = false
        onWakeHub()
        mutableState.update {
            it.copy(
                deviceLocked = false,
                hubStatus = hubSnapshot.status,
                mainSession = hubSnapshot.mainSession,
            )
        }
    }

    /** Keeps the overlay model pill synced live with Hub-scoped preferences when targeting Main chat. */
    fun onModelChoiceUpdated(choice: DigitalAssistantModelChoice) {
        if (choice.isDefault && !persistedModelChoice.isDefault) {
            clearMainModelOnNextSend = true
        } else if (!choice.isDefault) {
            clearMainModelOnNextSend = false
        }
        persistedModelChoice = choice
        mutableState.update { current ->
            if (current.targetConversation is AssistTargetConversation.Main) {
                current.copy(modelChoice = choice)
            } else {
                current
            }
        }
    }

    /** Keeps the overlay's persisted target/model selection synced when Hub scope changes. */
    fun onSelectionUpdated(selection: AssistOverlaySelection) {
        persistedSelection = selection
    }

    /** Keeps recently picked overlay models synced when Hub scope changes. */
    fun onRecentModelsUpdated(recent: List<DigitalAssistantModelChoice>) {
        persistedRecentModels = recent
        mutableState.update { it.copy(recentModels = recent) }
    }

    /** Updates live Hub connection, conversation list, target metadata, and streaming transcript snapshot. */
    fun onHubUpdate(snapshot: AssistHubSnapshot) {
        hubSnapshot = snapshot
        if (snapshot.mainSession != null) {
            resolvedMainSession = snapshot.mainSession
        }
        val currentState = mutableState.value
        var fellBackToMain = false
        val updatedTarget = when (val target = currentState.targetConversation) {
            AssistTargetConversation.Main -> target
            AssistTargetConversation.NewChat -> target
            is AssistTargetConversation.Existing -> {
                val matchingOption = snapshot.conversations.firstOrNull { it.key == target.key }
                val hasActiveConfirmation = snapshot.activeSession == target.key &&
                    (snapshot.activeTitle != null || snapshot.activeModelPick != null || snapshot.chatSnapshot != null)
                val isConfirmedUnavailable = isExistingTargetConfirmedUnavailable(
                    targetKey = target.key,
                    snapshot = snapshot,
                    matchingOption = matchingOption,
                    hasActiveConfirmation = hasActiveConfirmation,
                )
                if (isConfirmedUnavailable) {
                    fellBackToMain = true
                    resetProjectionForConversationSwitch()
                    justCreatedTargetKey = null
                    onSelectObservedSession(null)
                    if ((persistedSelection.target as? AssistTargetConversation.Existing)?.key == target.key) {
                        persistSelection(AssistOverlaySelection(target = AssistTargetConversation.Main))
                    }
                    AssistTargetConversation.Main
                } else {
                    if (matchingOption != null ||
                        snapshot.availableConversationKeys?.contains(target.key) == true
                    ) {
                        if (justCreatedTargetKey == target.key) {
                            justCreatedTargetKey = null
                        }
                    }
                    val updatedTitle = matchingOption?.title?.takeIf(String::isNotBlank)
                        ?: snapshot.activeTitle?.takeIf { snapshot.activeSession == target.key && it.isNotBlank() }
                        ?: target.title
                    val updatedPick = when {
                        snapshot.activeSession == target.key &&
                            (snapshot.activeModelPick != null || matchingOption != null || snapshot.activeTitle != null) ->
                            snapshot.activeModelPick
                        matchingOption != null -> matchingOption.modelPick
                        else -> target.modelPick
                    }
                    val refreshed = target.copy(title = updatedTitle, modelPick = updatedPick)
                    val savedTarget = persistedSelection.target as? AssistTargetConversation.Existing
                    if (savedTarget != null && savedTarget.key == refreshed.key && savedTarget.title != refreshed.title) {
                        persistSelection(persistedSelection.copy(target = refreshed))
                    }
                    refreshed
                }
            }
        }
        if (sentTurns.isNotEmpty() && !baselineCaptured && snapshotMatchesTarget(snapshot, updatedTarget)) {
            val items = snapshot.chatSnapshot?.items
            if (items != null) {
                val sentIds = sentTurns.mapTo(HashSet()) { it.clientMessageId }
                val firstSentIndex = items.indexOfFirst { it.clientMsgId != null && it.clientMsgId in sentIds }
                baselineItemIds = if (firstSentIndex >= 0) {
                    items.take(firstSentIndex).mapTo(HashSet()) { it.id }
                } else {
                    items.mapTo(HashSet()) { it.id }
                }
                baselineCaptured = true
            }
        }
        val projection = projectForTarget(snapshot, updatedTarget)
        val cards = cardsHostFor(snapshot, updatedTarget)
        val updatedConversations = mergeAvailableConversations(
            remote = snapshot.conversations,
            target = updatedTarget,
            activeSession = snapshot.activeSession,
            activeWorking = snapshot.activeWorking,
        )
        mutableState.update { current ->
            val syncedModelChoice = when {
                fellBackToMain -> validateChoiceWithCatalogIfReady(
                    choice = persistedModelChoice,
                    target = AssistTargetConversation.Main,
                    catalog = cachedCatalog ?: current.modelCatalog,
                )
                updatedTarget is AssistTargetConversation.Existing &&
                    !userModifiedTargetModel &&
                    !current.sending ->
                    resolveModelChoiceForPick(updatedTarget.modelPick, cachedCatalog ?: current.modelCatalog)
                else -> current.modelChoice
            }
            current.copy(
                hubStatus = snapshot.status,
                mainSession = snapshot.mainSession ?: resolvedMainSession,
                targetConversation = updatedTarget,
                availableConversations = updatedConversations,
                modelChoice = syncedModelChoice,
                turns = projection.turns,
                awaitingReply = projection.awaitingReply,
                cardsHost = cards,
                visualSettings = snapshot.visualSettings,
            )
        }
    }

    /**
     * The target conversation's cards host: the hub's card store and actions, as the chat page builds it
     * (`ChatPageState.rememberChatPageLinks`). Kept while nothing it holds changes, so the overlay's cards are not
     * recomposed on each streamed delta. Cards answer only on a ready hub with the device unlocked.
     */
    private fun cardsHostFor(snapshot: AssistHubSnapshot, target: AssistTargetConversation): AssistantCardsHost? {
        val tasks = snapshot.tasks
        val conversation = snapshot.activeSession?.sessionId?.takeIf { snapshotMatchesTarget(snapshot, target) }
        if (tasks == null || conversation.isNullOrBlank()) {
            cachedCardsHost = null
            return null
        }
        val interactive = snapshot.status == AssistHubStatus.Ready && !deviceLockedForInvocation
        val held = cachedCardsHost
        if (held != null && held.store === tasks.cards && held.conversation == conversation && held.interactive == interactive) {
            return held
        }
        return AssistantCardsHost(conversation, tasks.cards, tasks.cardActions, interactive = interactive)
            .also { cachedCardsHost = it }
    }

    /** Handles `onHandleScreenshot(Bitmap?)`: stages safely in memory ONLY; never writes to disk or attaches. */
    fun onScreenshotReceived(
        bitmap: Bitmap?,
        screenshotDisabledBySettings: Boolean = false,
    ) {
        if (!invocationOpen) {
            beginSession(
                supportsScreenshot = true,
                screenshotDisabledBySettings = screenshotDisabledBySettings,
            )
        }
        if (deviceLockedForInvocation) {
            log("onHandleScreenshot dropped=deviceLocked")
            return
        }
        val activeId = invocationId
        val valid = bitmap != null && !bitmap.isRecycled && bitmap.width > 0 && bitmap.height > 0
        log(
            "onHandleScreenshot received=${bitmap != null} valid=$valid " +
                "disabledBySettings=$screenshotDisabledBySettings " +
                "size=${bitmap?.width ?: 0}x${bitmap?.height ?: 0} config=${bitmap?.config?.name ?: "none"}",
        )
        screenshotWaitJob?.cancel()
        screenshotWaitJob = null
        if (captureDiscardedForInvocation) return
        if (!valid) {
            val status = mutableState.value.captureStatus
            val hasLiveScreenshot = stagedBitmap?.let { !it.isRecycled } == true ||
                status == AssistCaptureStatus.Available ||
                status == AssistCaptureStatus.Attached
            if (!hasLiveScreenshot) {
                val targetStatus = if (screenshotDisabledBySettings || status == AssistCaptureStatus.DisabledBySettings) {
                    AssistCaptureStatus.DisabledBySettings
                } else {
                    AssistCaptureStatus.Unavailable
                }
                mutableState.update { it.copy(captureStatus = targetStatus) }
            }
            return
        }
        val incoming = requireNotNull(bitmap)
        stageJob?.cancel()
        stageJob = mainScope.launch {
            val prepared = try {
                prepareScreenshot(incoming)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                null
            }
            if (!invocationOpen || invocationId != activeId || captureDiscardedForInvocation || deviceLockedForInvocation) {
                prepared?.safeRecycle()
                return@launch
            }
            if (prepared == null) {
                log("screenshotPrepareFailed status=Unavailable")
                if (mutableState.value.captureStatus != AssistCaptureStatus.Attached) {
                    mutableState.update { it.copy(captureStatus = AssistCaptureStatus.Unavailable) }
                }
                return@launch
            }
            val oldStaged = stagedBitmap
            stagedBitmap = prepared
            log("screenshotStagedInMemory size=${prepared.width}x${prepared.height}")
            mutableState.update { current ->
                current.copy(
                    captureStatus = if (current.captureStatus == AssistCaptureStatus.Attached) {
                        AssistCaptureStatus.Attached
                    } else {
                        AssistCaptureStatus.Available
                    },
                )
            }
            oldStaged?.safeRecycle()
        }
    }

    /** Handles filtered `onHandleAssist` context: staged in memory ONLY until user confirms attaching the screen. */
    fun onAssistContextReceived(context: ChatLinkContext?, isFocused: Boolean) {
        if (deviceLockedForInvocation) {
            log("onHandleAssist dropped=deviceLocked")
            return
        }
        log("onHandleAssist safeContext=${context != null} focused=$isFocused")
        if (context == null) return
        if (!invocationOpen) {
            beginSession(supportsScreenshot = true)
        }
        if (captureDiscardedForInvocation) return
        if (stagedContext == null || isFocused || !stagedContextFocused) {
            stagedContext = context
            stagedContextFocused = isFocused
        }
        mutableState.update { current ->
            current.copy(
                hasStagedContext = stagedContext != null,
                attachedContext = if (current.captureStatus == AssistCaptureStatus.Attached) {
                    current.attachedContext ?: stagedContext
                } else {
                    current.attachedContext
                },
            )
        }
    }

    /** Toggles the lightweight inline model picker inside the overlay sheet. */
    fun toggleModelPicker() {
        val current = mutableState.value
        if (!invocationOpen || current.deviceLocked || current.sending) return
        val opening = !current.modelPickerOpen
        mutableState.update { it.copy(modelPickerOpen = opening) }
        if (opening) {
            val existing = cachedCatalog
            val shouldRefresh = existing == null || existing.error != null || !existing.hubAvailable || existing.groups.isEmpty()
            if (shouldRefresh) {
                fetchModelCatalog(refresh = existing?.error != null)
            }
        }
    }

    fun closeModelPicker() {
        mutableState.update { it.copy(modelPickerOpen = false) }
    }

    fun refreshModelCatalog() {
        if (!invocationOpen || deviceLockedForInvocation) return
        fetchModelCatalog(refresh = true)
    }

    /** Routes the overlay back to the Hub's main conversation and restores its persisted model choice. */
    fun selectMainConversation() {
        val current = mutableState.value
        if (!invocationOpen || current.deviceLocked || current.sending) return
        if (current.targetConversation is AssistTargetConversation.Main) {
            if (persistedSelection.target !is AssistTargetConversation.Main) {
                persistSelection(AssistOverlaySelection(target = AssistTargetConversation.Main))
            }
            mutableState.update { it.copy(errorMessage = null, modelFallbackAvailable = false) }
            return
        }
        resetProjectionForConversationSwitch()
        justCreatedTargetKey = null
        onSelectObservedSession(null)
        persistSelection(AssistOverlaySelection(target = AssistTargetConversation.Main))
        mutableState.update {
            it.copy(
                targetConversation = AssistTargetConversation.Main,
                availableConversations = hubSnapshot.conversations,
                modelChoice = persistedModelChoice,
                turns = emptyList(),
                awaitingReply = false,
                modelFallbackAvailable = false,
                errorMessage = null,
            )
        }
    }

    /** Routes the overlay to an existing non-main conversation with its own independent model and stream. */
    fun selectExistingConversation(option: AssistConversationOption) {
        val current = mutableState.value
        if (!invocationOpen || current.deviceLocked || current.sending) return
        val existingTarget = current.targetConversation as? AssistTargetConversation.Existing
        if (existingTarget?.key == option.key) {
            if ((persistedSelection.target as? AssistTargetConversation.Existing)?.key != option.key) {
                persistSelection(
                    AssistOverlaySelection(
                        target = existingTarget,
                        targetModelChoice = current.modelChoice.takeIf { !it.isDefault },
                        explicitDefaultModel = current.modelChoice.isDefault && clearTargetModelOnNextSend,
                    ),
                )
            }
            mutableState.update { it.copy(errorMessage = null, modelFallbackAvailable = false) }
            return
        }
        val nextTarget = AssistTargetConversation.Existing(
            key = option.key,
            title = option.title,
            modelPick = option.modelPick,
        )
        resetProjectionForConversationSwitch()
        justCreatedTargetKey = null
        onSelectObservedSession(option.key)
        persistSelection(AssistOverlaySelection(target = nextTarget))
        val targetModel = resolveModelChoiceForPick(option.modelPick, cachedCatalog ?: current.modelCatalog)
        mutableState.update {
            it.copy(
                targetConversation = nextTarget,
                availableConversations = mergeAvailableConversations(hubSnapshot.conversations, nextTarget),
                modelChoice = targetModel,
                turns = emptyList(),
                awaitingReply = false,
                modelFallbackAvailable = false,
                errorMessage = null,
            )
        }
    }

    /** Stages a new standalone conversation (created lazily on next send without touching Main chat). */
    fun selectNewConversation() {
        val current = mutableState.value
        if (!invocationOpen || current.deviceLocked || current.sending) return
        if (current.targetConversation is AssistTargetConversation.NewChat) {
            mutableState.update { it.copy(errorMessage = null, modelFallbackAvailable = false) }
            return
        }
        resetProjectionForConversationSwitch()
        justCreatedTargetKey = null
        onSelectObservedSession(null)
        persistSelection(AssistOverlaySelection(target = AssistTargetConversation.NewChat))
        mutableState.update {
            it.copy(
                targetConversation = AssistTargetConversation.NewChat,
                availableConversations = hubSnapshot.conversations,
                modelChoice = DigitalAssistantModelChoice(),
                turns = emptyList(),
                awaitingReply = false,
                modelFallbackAvailable = false,
                errorMessage = null,
            )
        }
    }

    fun selectDefaultModel() {
        val target = mutableState.value.targetConversation
        if (target is AssistTargetConversation.Main) {
            persistedModelChoice = DigitalAssistantModelChoice()
            clearMainModelOnNextSend = true
            onPersistDefaultModel()
            persistSelection(AssistOverlaySelection(target = AssistTargetConversation.Main))
            mutableState.update {
                it.copy(
                    modelChoice = persistedModelChoice,
                    modelPickerOpen = false,
                    modelFallbackAvailable = false,
                    errorMessage = null,
                )
            }
            return
        }
        userModifiedTargetModel = true
        clearTargetModelOnNextSend = true
        persistSelection(
            AssistOverlaySelection(
                target = persistedTargetFor(target),
                targetModelChoice = null,
                explicitDefaultModel = true,
            ),
        )
        mutableState.update {
            it.copy(
                modelChoice = DigitalAssistantModelChoice(),
                modelPickerOpen = false,
                modelFallbackAvailable = false,
                errorMessage = null,
            )
        }
    }

    fun selectModel(choice: DigitalAssistantModelChoice) =
        applyModelSelection(choice, closePicker = true)

    fun selectModelKeepingPickerOpen(choice: DigitalAssistantModelChoice) =
        applyModelSelection(choice, closePicker = false)

    fun selectModelEffort(choice: DigitalAssistantModelChoice) =
        applyModelSelection(choice, closePicker = false)

    private fun applyModelSelection(
        choice: DigitalAssistantModelChoice,
        closePicker: Boolean,
    ) {
        if (choice.pick == null) {
            selectDefaultModel()
            return
        }
        persistedRecentModels = pushAssistRecentModel(persistedRecentModels, choice)
        onRecordRecentModel(choice)
        val target = mutableState.value.targetConversation
        if (target is AssistTargetConversation.Main) {
            persistedModelChoice = choice
            clearMainModelOnNextSend = false
            onPersistModelChoice(choice)
            persistSelection(AssistOverlaySelection(target = AssistTargetConversation.Main))
            mutableState.update {
                it.copy(
                    modelChoice = choice,
                    recentModels = persistedRecentModels,
                    modelPickerOpen = if (closePicker) false else it.modelPickerOpen,
                    modelFallbackAvailable = false,
                    errorMessage = null,
                )
            }
            return
        }
        userModifiedTargetModel = true
        clearTargetModelOnNextSend = false
        persistSelection(
            AssistOverlaySelection(
                target = persistedTargetFor(target),
                targetModelChoice = choice,
                explicitDefaultModel = false,
            ),
        )
        mutableState.update {
            it.copy(
                modelChoice = choice,
                recentModels = persistedRecentModels,
                modelPickerOpen = if (closePicker) false else it.modelPickerOpen,
                modelFallbackAvailable = false,
                errorMessage = null,
            )
        }
    }

    /** Manual user confirmation: persists the staged screen to private `cacheDir/assist/` and previews it. */
    fun attachCurrentScreen() {
        val current = mutableState.value
        val source = stagedBitmap
        if (!invocationOpen || current.deviceLocked || current.attachingScreen || current.sending ||
            current.captureStatus != AssistCaptureStatus.Available || source == null || source.isRecycled
        ) {
            return
        }
        val activeId = invocationId
        mutableState.update { it.copy(attachingScreen = true, errorMessage = null) }
        attachJob?.cancel()
        attachJob = mainScope.launch {
            val saved = try {
                saveScreenshot(source, activeId)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                null
            }
            if (!invocationOpen || invocationId != activeId || captureDiscardedForInvocation || deviceLockedForInvocation) {
                if (saved != null) { val _ = runCatching { deleteScreenshot(saved) } }
                return@launch
            }
            if (saved == null) {
                log("attachCurrentScreenFailed")
                mutableState.update {
                    it.copy(
                        attachingScreen = false,
                        errorMessage = defaultSendError(),
                    )
                }
                return@launch
            }
            log("attachCurrentScreenConfirmed bytes=${saved.size ?: 0L} withContext=${stagedContext != null}")
            mutableState.update {
                it.copy(
                    captureStatus = AssistCaptureStatus.Attached,
                    attachedScreenshot = saved,
                    attachedContext = stagedContext,
                    attachingScreen = false,
                    errorMessage = null,
                )
            }
        }
    }

    /** Removes the manually attached screen (and paired context) and deletes its temporary cache file immediately. */
    fun removeAttachedScreen() {
        val current = mutableState.value
        if (current.sending) return
        attachJob?.cancel()
        attachJob = null
        val previous = current.attachedScreenshot
        val canReattach = !deviceLockedForInvocation && !captureDiscardedForInvocation &&
            stagedBitmap?.let { !it.isRecycled } == true
        mutableState.update {
            it.copy(
                captureStatus = if (canReattach) AssistCaptureStatus.Available else AssistCaptureStatus.NotSupported,
                attachedScreenshot = null,
                attachedContext = null,
                attachingScreen = false,
                errorMessage = null,
            )
        }
        if (previous != null) {
            mainScope.launch { val _ = runCatching { deleteScreenshot(previous) } }
        }
    }

    fun updateDraftText(value: String) {
        mutableState.update { it.copy(draftText = value, errorMessage = null, modelFallbackAvailable = false) }
    }

    fun appendDictation(heard: String) {
        val trimmed = heard.trim()
        if (trimmed.isEmpty() || deviceLockedForInvocation) return
        mutableState.update { current ->
            val updated = persona.feature.chat.withDictation(current.draftText, trimmed)
            current.copy(draftText = updated, errorMessage = null, modelFallbackAvailable = false)
        }
    }

    fun showNotice(message: String) {
        mutableState.update { it.copy(errorMessage = message) }
    }

    /** Sends the message to the selected conversation (main, existing, or newly created standalone chat). */
    fun send() = sendInternal(forceDefaultModel = false)

    /** One-tap fallback after a custom model fails: clears/skips the custom pick and sends on default model. */
    fun retryWithDefaultMain() = sendInternal(forceDefaultModel = true)

    private fun sendInternal(forceDefaultModel: Boolean) {
        val current = mutableState.value
        if (!invocationOpen || !current.canSend) return
        val prompt = current.draftText.trim()
        val screenshot = current.attachedScreenshot
        val contextCard = current.attachedContext
        val clientId = nextId()
        val activeId = invocationId
        val targetAtSend = current.targetConversation
        val selectedPick = if (forceDefaultModel) null else current.modelChoice.pick

        mutableState.update {
            it.copy(
                sending = true,
                modelPickerOpen = false,
                modelFallbackAvailable = false,
                errorMessage = null,
            )
        }
        sendJob = mainScope.launch {
            var modelApplied = false
            var effectiveTarget = targetAtSend
            try {
                val targetKey: SessionKey? = when (targetAtSend) {
                    AssistTargetConversation.NewChat -> {
                        val createdKey = createNewConversation(selectedPick)
                        if (!invocationOpen || invocationId != activeId) return@launch
                        modelApplied = true
                        userModifiedTargetModel = false
                        clearTargetModelOnNextSend = false
                        baselineItemIds = emptySet()
                        baselineCaptured = true
                        sentTurns.clear()
                        confirmedClientIds.clear()
                        workingSeenClientIds.clear()
                        heldProjection = null
                        val boundTarget = AssistTargetConversation.Existing(
                            key = createdKey,
                            title = "",
                            modelPick = selectedPick,
                        )
                        justCreatedTargetKey = createdKey
                        effectiveTarget = boundTarget
                        onSelectObservedSession(createdKey)
                        val boundModelChoice = if (forceDefaultModel) {
                            DigitalAssistantModelChoice()
                        } else {
                            mutableState.value.modelChoice
                        }
                        // Keep the persisted target as NewChat so the next overlay invocation or app
                        // restart continues to start a fresh conversation instead of sticking to createdKey.
                        if (forceDefaultModel) {
                            persistSelection(
                                AssistOverlaySelection(
                                    target = AssistTargetConversation.NewChat,
                                    targetModelChoice = null,
                                    explicitDefaultModel = true,
                                ),
                            )
                        }
                        mutableState.update {
                            it.copy(
                                targetConversation = boundTarget,
                                availableConversations = mergeAvailableConversations(hubSnapshot.conversations, boundTarget),
                                modelChoice = boundModelChoice,
                            )
                        }
                        createdKey
                    }

                    is AssistTargetConversation.Existing -> {
                        if (sentTurns.isEmpty()) {
                            if (snapshotMatchesTarget(hubSnapshot, targetAtSend) && hubSnapshot.chatSnapshot != null) {
                                baselineItemIds = hubSnapshot.chatSnapshot?.items.orEmpty().mapTo(HashSet()) { it.id }
                                baselineCaptured = true
                            } else {
                                baselineItemIds = emptySet()
                                baselineCaptured = false
                            }
                        }
                        val remotePick = if (hubSnapshot.activeSession == targetAtSend.key) {
                            hubSnapshot.activeModelPick
                        } else {
                            targetAtSend.modelPick
                        }
                        val shouldClearDefault = (forceDefaultModel || clearTargetModelOnNextSend) && remotePick != null
                        val shouldApplyPick = selectedPick != null &&
                            (userModifiedTargetModel || selectedPick != remotePick)
                        if (shouldApplyPick || shouldClearDefault) {
                            val _ = prepareConversationModel(targetAtSend.key, selectedPick, shouldClearDefault)
                            if (!invocationOpen || invocationId != activeId) return@launch
                            modelApplied = true
                            userModifiedTargetModel = false
                            clearTargetModelOnNextSend = false
                            effectiveTarget = targetAtSend.copy(modelPick = selectedPick)
                        }
                        if (forceDefaultModel) {
                            userModifiedTargetModel = false
                            clearTargetModelOnNextSend = false
                            effectiveTarget = targetAtSend.copy(modelPick = null)
                            persistSelection(
                                AssistOverlaySelection(
                                    target = persistedTargetFor(effectiveTarget),
                                    targetModelChoice = null,
                                    explicitDefaultModel = true,
                                ),
                            )
                            mutableState.update { it.copy(modelChoice = DigitalAssistantModelChoice()) }
                        }
                        targetAtSend.key
                    }

                    AssistTargetConversation.Main -> {
                        if (sentTurns.isEmpty()) {
                            if (snapshotMatchesTarget(hubSnapshot, targetAtSend)) {
                                baselineItemIds = hubSnapshot.chatSnapshot?.items.orEmpty().mapTo(HashSet()) { it.id }
                                baselineCaptured = true
                            } else {
                                baselineItemIds = emptySet()
                                baselineCaptured = false
                            }
                        }
                        val shouldClearDefault = forceDefaultModel ||
                            clearMainModelOnNextSend ||
                            (selectedPick == null && hubSnapshot.mainModelPick != null)
                        if (selectedPick != null || shouldClearDefault) {
                            val prepared = prepareConversationModel(null, selectedPick, shouldClearDefault)
                            if (!invocationOpen || invocationId != activeId) return@launch
                            modelApplied = true
                            clearMainModelOnNextSend = false
                            if (prepared != null) {
                                resolvedMainSession = prepared
                            }
                            prepared ?: hubSnapshot.mainSession ?: resolvedMainSession
                        } else {
                            hubSnapshot.mainSession ?: resolvedMainSession
                        }
                    }
                }

                if (screenshot != null) {
                    sendWithScreenToMain(targetKey, prompt, screenshot, contextCard, clientId)
                } else {
                    sendTextToMain(targetKey, prompt, clientId)
                }

                if (!invocationOpen || invocationId != activeId) {
                    if (screenshot != null) { val _ = runCatching { deleteScreenshot(screenshot) } }
                    return@launch
                }
                sentTurns += SentOverlayTurn(
                    clientMessageId = clientId,
                    displayText = prompt.ifBlank { screenOnlyDisplayLabel() },
                    hasScreenAttachment = screenshot != null,
                    ackedByServer = true,
                )
                if (screenshot != null) {
                    val _ = runCatching { deleteScreenshot(screenshot) }
                }
                // Release staged capture immediately after any successful turn (text-only or with screen).
                releaseStagedCaptureOnly()
                val projection = projectForTarget(hubSnapshot, effectiveTarget)
                mutableState.update {
                    it.copy(
                        draftText = "",
                        sending = false,
                        mainSession = hubSnapshot.mainSession ?: resolvedMainSession,
                        targetConversation = effectiveTarget,
                        availableConversations = mergeAvailableConversations(hubSnapshot.conversations, effectiveTarget),
                        modelFallbackAvailable = false,
                        errorMessage = null,
                        turns = projection.turns,
                        awaitingReply = projection.awaitingReply,
                    )
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (!invocationOpen || invocationId != activeId) return@launch
                val failedCustomModel = selectedPick != null && !modelApplied
                val fallbackMessage = if (failedCustomModel) defaultModelStartError() else defaultSendError()
                mutableState.update {
                    it.copy(
                        sending = false,
                        modelFallbackAvailable = failedCustomModel,
                        errorMessage = error.message?.takeIf(String::isNotBlank) ?: fallbackMessage,
                    )
                }
            }
        }
    }

    /**
     * Opens Persona's full `MainActivity` directly at the active target conversation (main, selected
     * existing conversation, or newly created conversation). Preserves any unsent text or
     * manually-attached screen (never unconfirmed screenshots, never while device is locked), then
     * dismisses the overlay.
     */
    fun openInPersona() {
        val current = mutableState.value
        val targetSession = when (val target = current.targetConversation) {
            AssistTargetConversation.Main -> current.mainSession ?: resolvedMainSession
            is AssistTargetConversation.Existing -> target.key
            AssistTargetConversation.NewChat -> null
        }
        if (!current.deviceLocked) {
            val unsentText = current.draftText.trim()
            val confirmedShot = current.attachedScreenshot
            val confirmedContext = if (confirmedShot != null) current.attachedContext else null
            if (unsentText.isNotEmpty() || confirmedShot != null) {
                handedOffAttachment = confirmedShot
                publishDraftForFullApp(
                    invocationId.ifEmpty { nextId() },
                    confirmedShot,
                    confirmedContext,
                    unsentText,
                    targetSession,
                )
            }
        }
        val oldStaged = stagedBitmap
        stagedBitmap = null
        stagedContext = null
        stagedContextFocused = false
        oldStaged?.safeRecycle()
        onLaunchFullApp(if (current.deviceLocked) null else targetSession)
        onDismiss()
    }

    /** Ends the current overlay session (on hide/dismiss/destroy) and releases all bitmaps & un-sent files. */
    fun endSession() {
        if (!invocationOpen && stagedBitmap == null && mutableState.value.attachedScreenshot == null) {
            return
        }
        invocationOpen = false
        deviceLockedForInvocation = false
        resolvedMainSession = null
        baselineItemIds = emptySet()
        baselineCaptured = false
        sentTurns.clear()
        justCreatedTargetKey = null
        confirmedClientIds.clear()
        workingSeenClientIds.clear()
        heldProjection = null
        userModifiedTargetModel = false
        clearTargetModelOnNextSend = false
        onSelectObservedSession(null)
        val previousState = mutableState.value
        mutableState.value = AssistOverlayUiState(
            captureStatus = AssistCaptureStatus.NotSupported,
            hubStatus = hubSnapshot.status,
            mainSession = hubSnapshot.mainSession,
            targetConversation = AssistTargetConversation.Main,
            availableConversations = hubSnapshot.conversations,
            modelChoice = persistedModelChoice,
            modelCatalog = cachedCatalog ?: DigitalAssistantModelCatalog(),
            modelEffortSpecs = cachedEffortSpecs,
            recentModels = persistedRecentModels,
        )
        cleanupJobsAndResources(deleteAttached = true, attachedToDelete = previousState.attachedScreenshot)
        handedOffAttachment = null
    }

    private fun lockSession() {
        deviceLockedForInvocation = true
        releaseStagedCaptureOnly()
        mutableState.update {
            it.copy(
                deviceLocked = true,
                modelPickerOpen = false,
                modelFallbackAvailable = false,
                errorMessage = null,
                turns = emptyList(),
                awaitingReply = false,
            )
        }
    }

    private fun fetchModelCatalog(refresh: Boolean) {
        val activeId = invocationId
        catalogJob?.cancel()
        mutableState.update {
            it.copy(modelCatalog = it.modelCatalog.copy(loading = true, error = null))
        }
        catalogJob = mainScope.launch {
            val payload = try {
                loadOverlayModelCatalog?.invoke(refresh)
                    ?: AssistOverlayModelCatalogPayload(catalog = loadModelCatalog(refresh))
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                AssistOverlayModelCatalogPayload(
                    catalog = DigitalAssistantModelCatalog(
                        loading = false,
                        groups = emptyList(),
                        error = error.message?.takeIf(String::isNotBlank) ?: defaultSendError(),
                        hubAvailable = true,
                    ),
                )
            }
            if (!invocationOpen || invocationId != activeId) return@launch
            val loaded = payload.catalog
            cachedCatalog = loaded
            cachedEffortSpecs = payload.effortSpecs
            mutableState.update { current ->
                val target = current.targetConversation
                val upgradedChoice = when {
                    target is AssistTargetConversation.Existing &&
                        !userModifiedTargetModel &&
                        target.modelPick != null ->
                        resolveModelChoiceForPick(target.modelPick, loaded)
                    else -> validateChoiceWithCatalogIfReady(
                        choice = current.modelChoice,
                        target = target,
                        catalog = loaded,
                        effortSpecs = payload.effortSpecs,
                    )
                }
                current.copy(
                    modelCatalog = loaded,
                    modelEffortSpecs = payload.effortSpecs,
                    modelChoice = upgradedChoice,
                )
            }
        }
    }

    private data class RestoredSessionSelection(
        val target: AssistTargetConversation,
        val modelChoice: DigitalAssistantModelChoice,
    )

    private fun persistedTargetFor(liveTarget: AssistTargetConversation): AssistTargetConversation =
        if (persistedSelection.target is AssistTargetConversation.NewChat &&
            liveTarget is AssistTargetConversation.Existing
        ) {
            AssistTargetConversation.NewChat
        } else {
            liveTarget
        }

    private fun persistSelection(selection: AssistOverlaySelection) {
        persistedSelection = selection
        onPersistSelection(selection)
    }

    private fun isExistingTargetConfirmedUnavailable(
        targetKey: SessionKey,
        snapshot: AssistHubSnapshot,
        matchingOption: AssistConversationOption?,
        hasActiveConfirmation: Boolean,
    ): Boolean {
        if (snapshot.status != AssistHubStatus.Ready || !snapshot.conversationsLoaded) return false
        if (targetKey == justCreatedTargetKey) return false
        if (matchingOption != null || hasActiveConfirmation) return false
        val liveKeys = snapshot.availableConversationKeys
            ?: snapshot.conversations.mapTo(HashSet()) { it.key }
        return targetKey !in liveKeys
    }

    private fun validateChoiceWithCatalogIfReady(
        choice: DigitalAssistantModelChoice,
        target: AssistTargetConversation,
        catalog: DigitalAssistantModelCatalog,
        effortSpecs: Map<AssistModelMetaKey, AssistModelEffortSpec> = cachedEffortSpecs,
    ): DigitalAssistantModelChoice {
        if (choice.isDefault) return choice
        if (catalog.loading || catalog.error != null || !catalog.hubAvailable || catalog.groups.isEmpty()) {
            return choice
        }
        val matched = matchModelChoiceInCatalog(choice, catalog, effortSpecs)
        if (matched != null) {
            if (matched != choice) {
                if (target is AssistTargetConversation.Main) {
                    persistedModelChoice = matched
                    onPersistModelChoice(matched)
                } else if (persistedSelection.targetModelChoice != null) {
                    persistSelection(persistedSelection.copy(targetModelChoice = matched))
                }
            }
            return matched
        }
        // Confirmed unavailable in loaded catalog -> safely fall back to default model.
        if (target is AssistTargetConversation.Main) {
            persistedModelChoice = DigitalAssistantModelChoice()
            clearMainModelOnNextSend = false
            onPersistDefaultModel()
        } else {
            userModifiedTargetModel = false
            clearTargetModelOnNextSend = false
            persistSelection(
                AssistOverlaySelection(
                    target = persistedTargetFor(target),
                    targetModelChoice = null,
                    explicitDefaultModel = false,
                ),
            )
        }
        return DigitalAssistantModelChoice()
    }

    private fun resolveInitialSelectionForSession(): RestoredSessionSelection {
        val catalog = cachedCatalog ?: DigitalAssistantModelCatalog()
        return when (val savedTarget = persistedSelection.target) {
            AssistTargetConversation.Main -> {
                val validChoice = validateChoiceWithCatalogIfReady(
                    choice = persistedModelChoice,
                    target = AssistTargetConversation.Main,
                    catalog = catalog,
                )
                RestoredSessionSelection(AssistTargetConversation.Main, validChoice)
            }

            AssistTargetConversation.NewChat -> {
                val rawChoice = persistedSelection.targetModelChoice ?: DigitalAssistantModelChoice()
                val validChoice = validateChoiceWithCatalogIfReady(
                    choice = rawChoice,
                    target = AssistTargetConversation.NewChat,
                    catalog = catalog,
                )
                userModifiedTargetModel = !validChoice.isDefault || persistedSelection.explicitDefaultModel
                clearTargetModelOnNextSend = validChoice.isDefault && persistedSelection.explicitDefaultModel
                RestoredSessionSelection(AssistTargetConversation.NewChat, validChoice)
            }

            is AssistTargetConversation.Existing -> {
                val matchingOption = hubSnapshot.conversations.firstOrNull { it.key == savedTarget.key }
                val hasActiveConfirmation = hubSnapshot.activeSession == savedTarget.key &&
                    (hubSnapshot.activeTitle != null || hubSnapshot.activeModelPick != null || hubSnapshot.chatSnapshot != null)
                if (isExistingTargetConfirmedUnavailable(savedTarget.key, hubSnapshot, matchingOption, hasActiveConfirmation)) {
                    persistSelection(AssistOverlaySelection(target = AssistTargetConversation.Main))
                    val validMainChoice = validateChoiceWithCatalogIfReady(
                        choice = persistedModelChoice,
                        target = AssistTargetConversation.Main,
                        catalog = catalog,
                    )
                    return RestoredSessionSelection(AssistTargetConversation.Main, validMainChoice)
                }
                val hydratedTarget = savedTarget.copy(
                    title = matchingOption?.title?.takeIf(String::isNotBlank) ?: savedTarget.title,
                    modelPick = matchingOption?.modelPick ?: savedTarget.modelPick,
                )
                val choice = when {
                    persistedSelection.targetModelChoice != null -> {
                        val validChoice = validateChoiceWithCatalogIfReady(
                            choice = persistedSelection.targetModelChoice!!,
                            target = hydratedTarget,
                            catalog = catalog,
                        )
                        userModifiedTargetModel = !validChoice.isDefault
                        clearTargetModelOnNextSend = false
                        validChoice
                    }
                    persistedSelection.explicitDefaultModel -> {
                        userModifiedTargetModel = true
                        clearTargetModelOnNextSend = true
                        DigitalAssistantModelChoice()
                    }
                    else -> resolveModelChoiceForPick(hydratedTarget.modelPick, catalog)
                }
                RestoredSessionSelection(hydratedTarget, choice)
            }
        }
    }

    private fun resetProjectionForConversationSwitch() {
        sentTurns.clear()
        confirmedClientIds.clear()
        workingSeenClientIds.clear()
        heldProjection = null
        baselineItemIds = emptySet()
        baselineCaptured = false
        userModifiedTargetModel = false
        clearTargetModelOnNextSend = false
    }

    private fun snapshotMatchesTarget(
        snapshot: AssistHubSnapshot,
        target: AssistTargetConversation,
    ): Boolean = when (target) {
        AssistTargetConversation.Main -> {
            val expectedMain = snapshot.mainSession ?: resolvedMainSession
            snapshot.activeSession == null || expectedMain == null || snapshot.activeSession == expectedMain
        }
        is AssistTargetConversation.Existing -> snapshot.activeSession == target.key
        AssistTargetConversation.NewChat -> false
    }

    private fun projectForTarget(
        snapshot: AssistHubSnapshot,
        target: AssistTargetConversation,
    ): OverlayTurnsProjection {
        if (deviceLockedForInvocation || sentTurns.isEmpty()) {
            return OverlayTurnsProjection(emptyList(), awaitingReply = false)
        }
        val safeSnapshot = if (snapshotMatchesTarget(snapshot, target)) {
            snapshot
        } else {
            snapshot.copy(chatSnapshot = null, activeWorking = false, mainWorking = false)
        }
        val projection = projectOverlayTurns(
            hub = safeSnapshot,
            sentTurns = sentTurns,
            baselineItemIds = baselineItemIds,
            baselineCaptured = baselineCaptured,
            confirmedClientIds = confirmedClientIds,
            workingSeenClientIds = workingSeenClientIds,
        )
        if (projection.matchedClientIds.isNotEmpty()) {
            confirmedClientIds += projection.matchedClientIds
        }
        projection.workingClientId?.let { workingSeenClientIds += it }
        // A snapshot without the transcript (a resubscribe, another conversation's frame) says nothing about these
        // turns: keep showing the last ones instead of emptying the card for a frame.
        val held = heldProjection
        if (projection.turns.isEmpty() && safeSnapshot.chatSnapshot?.items.isNullOrEmpty() && held != null) return held
        heldProjection = projection.takeIf { it.turns.isNotEmpty() }
        return projection
    }

    private fun mergeAvailableConversations(
        remote: List<AssistConversationOption>,
        target: AssistTargetConversation,
        activeSession: SessionKey? = null,
        activeWorking: Boolean = false,
    ): List<AssistConversationOption> {
        val existing = target as? AssistTargetConversation.Existing ?: return remote
        if (remote.any { it.key == existing.key }) return remote
        return listOf(
            AssistConversationOption(
                key = existing.key,
                title = existing.title,
                modelPick = existing.modelPick,
                working = activeSession == existing.key && activeWorking,
            ),
        ) + remote
    }

    private fun releaseStagedCaptureOnly() {
        captureDiscardedForInvocation = true
        screenshotWaitJob?.cancel()
        screenshotWaitJob = null
        stageJob?.cancel()
        stageJob = null
        attachJob?.cancel()
        attachJob = null
        val oldStaged = stagedBitmap
        stagedBitmap = null
        stagedContext = null
        stagedContextFocused = false
        mutableState.update {
            it.copy(
                captureStatus = AssistCaptureStatus.NotSupported,
                attachedScreenshot = null,
                attachedContext = null,
                hasStagedContext = false,
                attachingScreen = false,
            )
        }
        oldStaged?.safeRecycle()
    }

    private fun cleanupJobsAndResources(
        deleteAttached: Boolean,
        attachedToDelete: ComposerAttachment? = mutableState.value.attachedScreenshot,
    ) {
        screenshotWaitJob?.cancel()
        screenshotWaitJob = null
        stageJob?.cancel()
        stageJob = null
        attachJob?.cancel()
        attachJob = null
        sendJob?.cancel()
        sendJob = null
        catalogJob?.cancel()
        catalogJob = null

        val oldStaged = stagedBitmap
        stagedBitmap = null
        stagedContext = null
        stagedContextFocused = false

        if (deleteAttached && attachedToDelete != null && attachedToDelete !== handedOffAttachment) {
            mainScope.launch { val _ = runCatching { deleteScreenshot(attachedToDelete) } }
        }
        oldStaged?.safeRecycle()
    }

    companion object {
        const val SCREENSHOT_WAIT_TIMEOUT_MILLIS = 4_000L
        const val NO_FLAG_SCREENSHOT_GRACE_MILLIS = 1_200L
    }
}

internal data class OverlayTurnsProjection(
    val turns: List<AssistOverlayTurn>,
    val awaitingReply: Boolean,
    val matchedClientIds: Set<String> = emptySet(),
    /** This overlay's message the hub was seen working on in this snapshot, so its reply has begun. */
    val workingClientId: String? = null,
)

/**
 * Projects only the conversation turns belonging to the current overlay session from the active
 * conversation's live [AssistHubSnapshot], preserving real-time streaming state and immediate
 * optimistic user bubbles.
 */
internal fun resolveModelChoiceForPick(
    pick: ModelPick?,
    catalog: DigitalAssistantModelCatalog,
): DigitalAssistantModelChoice {
    if (pick == null) return DigitalAssistantModelChoice()
    for (group in catalog.groups) {
        val exact = group.options.firstOrNull { it.pick == pick }
        if (exact != null) return exact.toChoice()
    }
    for (group in catalog.groups) {
        val sameModel = group.options.firstOrNull {
            it.pick.launcher == pick.launcher && it.pick.model == pick.model
        }
        if (sameModel != null) {
            return DigitalAssistantModelChoice(
                pick = pick,
                modelLabel = sameModel.modelLabel,
                launcherLabel = sameModel.launcherLabel,
            )
        }
    }
    val launcherTitle = catalog.groups.firstOrNull { it.launcher == pick.launcher }?.title.orEmpty()
    return DigitalAssistantModelChoice(
        pick = pick,
        modelLabel = pick.model.orEmpty(),
        launcherLabel = launcherTitle.ifBlank { pick.launcher },
    )
}

/**
 * Validates a persisted [choice] against a loaded, non-empty [catalog].
 * Returns a label-refreshed [DigitalAssistantModelChoice] if the pick is still available (exact
 * match or compatible launcher+model), or `null` if the model/launcher is no longer available.
 */
internal fun matchModelChoiceInCatalog(
    choice: DigitalAssistantModelChoice,
    catalog: DigitalAssistantModelCatalog,
    effortSpecs: Map<AssistModelMetaKey, AssistModelEffortSpec> = emptyMap(),
): DigitalAssistantModelChoice? {
    val pick = choice.pick ?: return choice
    fun sanitizeEffort(candidate: ModelPick): ModelPick {
        val modelId = candidate.model?.trim().orEmpty()
        if (modelId.isEmpty() || effortSpecs.isEmpty()) return candidate
        val spec = effortSpecs[AssistModelMetaKey(candidate.launcher, modelId)] ?: return candidate
        if (spec.explicitNoEfforts) {
            return if (candidate.effort != null) candidate.copy(effort = null) else candidate
        }
        val normalized = ModelPanel.normalizeEffort(candidate.effort)
        if (normalized != null && spec.efforts.isNotEmpty() && normalized !in spec.efforts) {
            return candidate.copy(effort = spec.defaultEffort)
        }
        return candidate
    }
    for (group in catalog.groups) {
        val exact = group.options.firstOrNull { it.pick == pick }
        if (exact != null) {
            val sanitized = sanitizeEffort(exact.pick)
            return exact.toChoice().copy(pick = sanitized)
        }
    }
    for (group in catalog.groups) {
        val sameModel = group.options.firstOrNull {
            it.pick.launcher == pick.launcher && it.pick.model == pick.model
        }
        if (sameModel != null) {
            val upgradedPick = if (pick.effort.isNullOrBlank() && !sameModel.pick.effort.isNullOrBlank()) {
                pick.copy(effort = sameModel.pick.effort)
            } else {
                pick
            }
            return DigitalAssistantModelChoice(
                pick = sanitizeEffort(upgradedPick),
                modelLabel = sameModel.modelLabel,
                launcherLabel = sameModel.launcherLabel,
            )
        }
    }
    return null
}

internal fun projectOverlayTurns(
    hub: AssistHubSnapshot,
    sentTurns: List<SentOverlayTurn>,
    baselineItemIds: Set<String>,
    baselineCaptured: Boolean = true,
    confirmedClientIds: Set<String> = emptySet(),
    workingSeenClientIds: Set<String> = emptySet(),
): OverlayTurnsProjection {
    if (sentTurns.isEmpty()) return OverlayTurnsProjection(emptyList(), awaitingReply = false)
    val items = hub.chatSnapshot?.items.orEmpty()
    val hasOlder = hub.chatSnapshot?.hasOlder == true
    val streamingIds = hub.chatSnapshot?.streamingItemIds.orEmpty()
    val sentById = sentTurns.associateBy { it.clientMessageId }
    val matchedClientIds = mutableSetOf<String>()

    val conventionalFirstIndex = items.indexOfFirst { item ->
        item.clientMsgId != null && item.clientMsgId in sentById
    }.takeIf { it >= 0 } ?: if (baselineCaptured) {
        items.indexOfFirst { item ->
            item.id !in baselineItemIds && item.role == "user" && item.kind == "text" && injectedOf(item) == null
        }
    } else {
        -1
    }

    val firstIndex = conventionalFirstIndex.takeIf { it >= 0 } ?: if (
        items.isNotEmpty() && (confirmedClientIds.isNotEmpty() || (baselineCaptured && hasOlder))
    ) {
        val nonBaselineIndex = items.indexOfFirst { it.id !in baselineItemIds }
        when {
            nonBaselineIndex >= 0 -> nonBaselineIndex
            hasOlder && items.none { it.id in baselineItemIds } -> 0
            else -> -1
        }
    } else {
        -1
    }

    val canonicalIds = hub.chatSnapshot?.canonicalItemIds.orEmpty()
    val projected = mutableListOf<AssistOverlayTurn>()
    val turnTimes = HashMap<String, Instant?>()
    var lastMatchedUserClientId: String? = null
    if (firstIndex >= 0) {
        for (i in firstIndex until items.size) {
            val item = items[i]
            if (item.kind != "text") continue
            when (item.role) {
                "user" -> {
                    val injected = injectedOf(item)
                    if (injected != null) {
                        val line = injected.line.trim()
                        if (line.isNotEmpty()) {
                            projected += AssistOverlayTurn(
                                id = item.id,
                                fromUser = false,
                                text = line,
                                eventKind = injected.kind,
                                eventState = injected.state,
                                eventDetail = injected.detail,
                            )
                            lastMatchedUserClientId = null
                        }
                        continue
                    }
                    val raw = item.text.orEmpty()
                    val stripped = stripOverlayWireTags(raw)
                    val matched = item.clientMsgId?.let(sentById::get)
                        ?: sentTurns.firstOrNull { candidate ->
                            candidate.clientMessageId !in matchedClientIds &&
                                (candidate.displayText == stripped.text ||
                                    (stripped.hasAttachedImage && candidate.hasScreenAttachment && stripped.text.isBlank()))
                        }
                    if (matched != null) matchedClientIds += matched.clientMessageId
                    val display = stripped.text.ifBlank { matched?.displayText.orEmpty() }
                    if (display.isNotBlank() || stripped.hasAttachedImage || matched?.hasScreenAttachment == true) {
                        projected += AssistOverlayTurn(
                            id = item.id,
                            fromUser = true,
                            text = display,
                            hasScreenAttachment = stripped.hasAttachedImage || matched?.hasScreenAttachment == true,
                            delivery = AssistTurnDelivery.Sent,
                        )
                        lastMatchedUserClientId = matched?.clientMessageId
                    }
                }

                "assistant" -> {
                    val body = item.text.orEmpty()
                    if (body.isNotBlank()) {
                        projected += AssistOverlayTurn(
                            id = item.id,
                            fromUser = false,
                            text = body,
                            streaming = item.id in streamingIds,
                            delivery = AssistTurnDelivery.Sent,
                            canonicalId = canonicalIds[item.id] ?: item.id,
                        )
                        lastMatchedUserClientId = null
                    }
                }
            }
            projected.lastOrNull()?.takeIf { it.id == item.id }?.let { turnTimes[it.id] = parseOverlayInstant(item.ts) }
        }
        // Live cards the assistant showed (view_show) since this overlay's first message, where the chat draws them.
        val withCards = withOverlayLiveCards(projected, turnTimes, parseOverlayInstant(items[firstIndex].ts), hub.feedViews)
        if (withCards.size != projected.size) {
            if (withCards.last().isLiveCard) lastMatchedUserClientId = null
            projected.clear()
            projected += withCards
        }
    }

    val outboxById = hub.outbox.associateBy { it.clientMessageId }
    for (sent in sentTurns) {
        if (sent.clientMessageId in matchedClientIds) continue
        val outbox = outboxById[sent.clientMessageId]
        val isConfirmed = sent.clientMessageId in confirmedClientIds
        if (isConfirmed && outbox == null) {
            // Once confirmed in the transcript and cleared from outbox, never fabricate a
            // trailing pending/Sending bubble when paged out (hasOlder) or on transient empties.
            continue
        }
        val delivery = when (outbox?.state) {
            DeliveryState.Refused, DeliveryState.Rejected -> AssistTurnDelivery.Failed
            DeliveryState.Queued, DeliveryState.WaitingForNetwork -> AssistTurnDelivery.Queued
            DeliveryState.Sent -> AssistTurnDelivery.Sent
            null -> if (sent.ackedByServer) AssistTurnDelivery.Sent else AssistTurnDelivery.Sending
            else -> AssistTurnDelivery.Sending
        }
        projected += AssistOverlayTurn(
            id = "pending:${sent.clientMessageId}",
            fromUser = true,
            text = sent.displayText,
            hasScreenAttachment = sent.hasScreenAttachment,
            delivery = delivery,
        )
    }

    val last = projected.lastOrNull()
    val lastPendingUnconfirmed = last != null &&
        last.fromUser &&
        last.id.startsWith("pending:") &&
        (last.delivery == AssistTurnDelivery.Sending || last.delivery == AssistTurnDelivery.Sent)
    val lastTranscriptUserFresh = last != null &&
        last.fromUser &&
        !last.id.startsWith("pending:") &&
        lastMatchedUserClientId != null &&
        lastMatchedUserClientId !in confirmedClientIds
    // This overlay's message is in the transcript but the hub has not yet been seen working on it: its reply is still
    // coming. The working flag follows the session list, which can lag the transcript or blink between snapshots, so
    // on its own it would drop and bring back the "replying" row until the reply starts.
    val lastSentClientId = lastMatchedUserClientId?.takeIf { last != null && last.fromUser && !last.id.startsWith("pending:") }
    val replyNotStarted = lastSentClientId != null && lastSentClientId !in workingSeenClientIds
    val awaitingReply = last != null && (
        (last.fromUser &&
            last.delivery != AssistTurnDelivery.Failed &&
            (hub.activeWorking || lastPendingUnconfirmed || lastTranscriptUserFresh || replyNotStarted)) ||
            ((last.isEventStrip || last.isLiveCard) && hub.activeWorking)
        )

    return OverlayTurnsProjection(
        projected,
        awaitingReply,
        matchedClientIds = matchedClientIds,
        workingClientId = lastSentClientId?.takeIf { hub.activeWorking },
    )
}

/**
 * [turns] with the conversation's live cards ([views], `view` feed items) put where the chat draws them: after the
 * transcript item a card is anchored to (`after_item_id`), else by time among the turns ([turnTimes]); a card from
 * before [since] (this overlay's first message) belongs to the conversation's history and is not shown. Each card once.
 */
internal fun withOverlayLiveCards(
    turns: List<AssistOverlayTurn>,
    turnTimes: Map<String, Instant?>,
    since: Instant?,
    views: List<FeedItem>,
): List<AssistOverlayTurn> {
    if (views.isEmpty() || turns.isEmpty()) return turns
    val out = turns.toMutableList()
    val times = HashMap(turnTimes)
    val shown = out.mapNotNullTo(HashSet()) { it.viewRef }
    for (view in views) {
        val ref = view.ref?.takeIf(String::isNotBlank) ?: continue
        if (view.kind != "view" || ref in shown) continue
        val at = parseOverlayInstant(view.at)
        val anchor = view.afterItemId?.let { after ->
            out.indexOfLast { !it.isLiveCard && (it.id == after || it.canonicalId == after) }.takeIf { it >= 0 }
        }
        val position = when {
            anchor != null -> {
                var p = anchor + 1
                while (p < out.size && out[p].isLiveCard) p++
                p
            }
            at != null && since != null && !at.isBefore(since) ->
                out.indexOfLast { turn -> times[turn.id]?.let { !it.isAfter(at) } == true } + 1
            else -> continue
        }
        val card = AssistOverlayTurn(id = "view:$ref", fromUser = false, text = "", viewRef = ref)
        out.add(position, card)
        times[card.id] = at
        shown += ref
    }
    return out
}

internal fun parseOverlayInstant(raw: String?): Instant? {
    if (raw.isNullOrBlank()) return null
    return runCatching { Instant.parse(raw) }.getOrNull()
        ?: runCatching { OffsetDateTime.parse(raw).toInstant() }.getOrNull()
}

internal data class StrippedWireMessage(
    val text: String,
    val hasAttachedImage: Boolean,
)

private val ATTACHED_IMAGES_REGEX = Regex("<attached_images>[\\s\\S]*?</attached_images>\\s*")

/**
 * The tag the hub ends a card's answer with (docs/assistant/assistant-views.md "Persistent submission"), an HTML
 * card's `html: true` payload included: machine text the chat never shows (`ContentPresentation.kt` "From card").
 */
private val CARD_ANSWER_TAG_REGEX =
    Regex("""\n?<persona-action view="[^"<>]*" action="[^"<>]*">\{[^<>]*\}</persona-action>\s*\z""")

internal fun stripOverlayWireTags(raw: String): StrippedWireMessage {
    val hasImage = ATTACHED_IMAGES_REGEX.containsMatchIn(raw)
    val cleaned = ProtocolCompatibility.stripContextBlocks(raw, "", trimTrailingWhitespace = true)
        .replace(CARD_ANSWER_TAG_REGEX, "")
        .replace(ProtocolCompatibility.fileTag, "\n")
        .replace(ATTACHED_IMAGES_REGEX, "")
        .trim()
    return StrippedWireMessage(text = cleaned, hasAttachedImage = hasImage)
}

private fun Bitmap.safeRecycle() {
    if (!isRecycled) { val _ = runCatching { recycle() } }
}
