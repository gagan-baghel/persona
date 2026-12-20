package persona.spacepro.state

import android.content.Context
import android.view.View
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import persona.core.contracts.SessionKey
import persona.core.domain.sort.canSend
import persona.spacepro.photo.PhotoMessage
import persona.spacepro.photo.SendGate
import persona.spacepro.platform.LaunchActivity
import persona.spacepro.ui.SpatialDictationHold
import persona.spacepro.voice.HubDictationConfig
import persona.spacepro.voice.ImeVoiceTriggerOutcome
import persona.spacepro.voice.PicoImeVoiceBridge
import persona.spacepro.voice.SpaceProVoiceEngine

internal sealed interface CockpitDictationShortcutAction {
    data class Start(val sessionKey: SessionKey) : CockpitDictationShortcutAction
    data class Stop(val sessionKey: SessionKey) : CockpitDictationShortcutAction
    data object Ignore : CockpitDictationShortcutAction
}

/** Pure policy for restricting keyboard dictation shortcuts to visibly mounted, writable composers. */
internal object SpatialDictationShortcutPolicy {
    fun resolveCockpitWritableComposerSession(state: SpatialUiState): SessionKey? {
        if (state.settingsOpen || state.workspaceMode == WorkspaceMode.Unpaired || state.quickSwitcherOpen) {
            return null
        }
        return when {
            state.subwindowMode is SubwindowMode.TerminalPane -> null
            state.primaryDestination == PrimaryDestination.Agents && state.subwindowMode is SubwindowMode.AgentInspector -> {
                val inspector = state.subwindowMode
                if (inspector.tab != SubwindowTab.Chat) {
                    null
                } else {
                    state.sessions.firstOrNull { it.key == inspector.sessionKey && it.canSend }?.key
                }
            }
            state.primaryDestination == PrimaryDestination.Assistant && state.activeWebDestination != null -> null
            state.primaryDestination == PrimaryDestination.Assistant -> {
                state.activeAssistantSession?.takeIf { it.canSend }?.key
            }
            else -> null
        }
    }

    /**
     * Resolves the cockpit keyboard shortcut so it only starts or stops inline dictation for the
     * cockpit's own visibly mounted, writable composer — never interrupting a detached Agent window
     * or an unrelated surface (Settings, workbench, Quick Switcher).
     */
    fun resolveCockpitToggleAction(state: SpatialUiState): CockpitDictationShortcutAction {
        val visibleWritable = resolveCockpitWritableComposerSession(state) ?: return CockpitDictationShortcutAction.Ignore
        val activeKey = state.activeDictationSessionKey
        return when {
            activeKey == null -> CockpitDictationShortcutAction.Start(visibleWritable)
            activeKey == visibleWritable && state.activeDictationOwner == SpatialDictationOwner.Cockpit ->
                CockpitDictationShortcutAction.Stop(activeKey)
            else -> CockpitDictationShortcutAction.Ignore
        }
    }
}

/**
 * Coordinates WeChat/Persona-aligned inline dictation, PICO system IME voice handoff,
 * 3D Voice Orb capture controls, and the high-frequency (~30 Hz) microphone meter stream.
 *
 * Strict lock ordering invariant:
 * `hubStorageLock` (via [runIfCurrentHubGen] / [currentHubGen]) is ALWAYS acquired OUTSIDE [dictationLock].
 * [dictationLock] is strictly a leaf lock and NEVER calls [currentHubGen] or acquires `hubStorageLock`.
 * UI publication (`state.update`) for voice state is performed atomically INSIDE [dictationLock] so
 * cancellation cannot interleave between ownership checks and state publication.
 */
internal class SpatialDictationCoordinator(
    private val scope: CoroutineScope,
    private val state: MutableStateFlow<SpatialUiState>,
    private val getAppContext: () -> Context?,
    private val setAppContext: (Context) -> Unit,
    private val hubDictationConfigProvider: () -> HubDictationConfig?,
    private val currentHubGen: () -> Long,
    private val runIfCurrentHubGen: (Long, () -> Unit) -> Boolean,
    private val onSendMessage: (SessionKey, String, Long?, Set<String>?) -> Unit,
    private val onDispatchVoicePrompt: (String, Long?) -> Boolean,
    private val onInterruptSession: (SessionKey) -> Unit,
    private val onDictationReleasedLocked: (SessionKey) -> Unit = {},
    private val onComposerDraftMutatedLocked: (SessionKey, String) -> Unit = { _, _ -> },
) {
    private val _voiceMeter = MutableStateFlow(VoiceMeterFrame.Silent)
    val voiceMeter: StateFlow<VoiceMeterFrame> = _voiceMeter.asStateFlow()

    private val dictationLock = Any()
    private fun Map<SessionKey, Long>.bumped(sessionKey: SessionKey): Map<SessionKey, Long> =
        this + (sessionKey to ((this[sessionKey] ?: 0L) + 1L))
    private var dictationBaseDraft: String = ""
    private var dictationHostViewRef: java.lang.ref.WeakReference<View> = java.lang.ref.WeakReference(null)
    private var dictationSendAfterStop: Boolean = false
    private var dictationStopRequested: Boolean = false
    private var dictationHandedOffToIme: Boolean = false
    private var activeDictationHubGen: Long? = null
    private var activeDictationSessionKeyLocked: SessionKey? = null
    private var activeDictationOwnerLocked: SpatialDictationOwner? = null
    private var activeCaptureIsInline: Boolean = false
    private var activeDictationToken: Long = 0L
    private var nextDictationToken: Long = 0L
    private var lastAppliedVoiceStateSeq: Long = 0L
    private var nextPermissionRequestId: Long = 0L
    private var activePermissionRequestId: Long = 0L

    private val voiceEngine: SpaceProVoiceEngine by lazy {
        SpaceProVoiceEngine(
            scope = scope,
            onStateChanged = ::handleVoiceStateChanged,
            onAutoSendTranscript = { /* routed exclusively through onAutoSendWithToken */ },
            onMeterChanged = { frame -> _voiceMeter.value = frame },
            hubDictationProvider = hubDictationConfigProvider,
            allowDeviceFallbackProvider = { state.value.dictationSettings.allowDeviceFallback },
            onAutoSendWithToken = { transcript, token ->
                val sendGen: Long? = synchronized(dictationLock) {
                    if (token == 0L ||
                        activeCaptureIsInline ||
                        activeDictationSessionKeyLocked != null ||
                        activeDictationToken != token
                    ) {
                        null
                    } else {
                        val gen = activeDictationHubGen
                        activeDictationToken = 0L
                        activeDictationHubGen = null
                        state.update { current ->
                            current.withVoiceCapture(VoiceOrbState())
                        }
                        gen
                    }
                }
                if (sendGen != null) {
                    val _ = onDispatchVoicePrompt(transcript, sendGen)
                }
            },
        )
    }

    private fun handleVoiceStateChanged(nextVoice: VoiceOrbState) {
        val incomingToken = nextVoice.captureToken
        val snapshot = synchronized(dictationLock) {
            if (incomingToken == 0L || incomingToken != activeDictationToken) {
                return
            }
            if (nextVoice.stateSeq > 0L && nextVoice.stateSeq < lastAppliedVoiceStateSeq) {
                return
            }
            VoiceCaptureSnapshot(
                isInline = activeCaptureIsInline,
                activeGen = activeDictationHubGen,
                lockedKey = activeDictationSessionKeyLocked,
            )
        }
        val activeGen = snapshot.activeGen ?: return
        val waitingPermission = nextVoice.status == VoiceCaptureStatus.PermissionRequired
        val endedNaturally = !nextVoice.isListening &&
            nextVoice.status != VoiceCaptureStatus.Processing &&
            !waitingPermission

        if (!snapshot.isInline) {
            // Acquire hubStorageLock OUTSIDE dictationLock; keep dictationLock held through state.update
            // so cancelVoiceListening() or out-of-order Processing/Idle callbacks cannot interleave.
            val _ = runIfCurrentHubGen(activeGen) {
                synchronized(dictationLock) {
                    if (activeDictationToken != incomingToken || activeCaptureIsInline) return@synchronized
                    if (nextVoice.stateSeq > 0L && nextVoice.stateSeq < lastAppliedVoiceStateSeq) return@synchronized
                    if (nextVoice.stateSeq > lastAppliedVoiceStateSeq) {
                        lastAppliedVoiceStateSeq = nextVoice.stateSeq
                    }
                    state.update { current -> current.withVoiceCapture(nextVoice) }
                }
            }
            return
        }

        val inlineKey = snapshot.lockedKey ?: return
        // If neither Hub dictation nor OS SpeechRecognizer is available, seamlessly hand off to active system IME on main thread.
        if (nextVoice.isListening && nextVoice.engineSource == VoiceEngineSource.MicOnly && nextVoice.activeTranscript.isEmpty()) {
            val shouldHandOff = synchronized(dictationLock) {
                if (activeDictationToken == incomingToken &&
                    activeCaptureIsInline &&
                    activeDictationSessionKeyLocked == inlineKey &&
                    !dictationHandedOffToIme
                ) {
                    dictationHandedOffToIme = true
                    true
                } else {
                    false
                }
            }
            if (shouldHandOff) {
                val ctx = getAppContext()
                val view = synchronized(dictationLock) { dictationHostViewRef.get() }
                if (ctx != null) {
                    val runHandOff: () -> Boolean = {
                        val ownsBeforeTrigger = synchronized(dictationLock) {
                            activeDictationToken == incomingToken &&
                                activeCaptureIsInline &&
                                activeDictationSessionKeyLocked == inlineKey &&
                                state.value.activeDictationSessionKey == inlineKey
                        }
                        if (!ownsBeforeTrigger) {
                            false
                        } else {
                            val outcome = PicoImeVoiceBridge.triggerVoiceInput(ctx, view)
                            if (outcome == ImeVoiceTriggerOutcome.PicoVoiceBroadcastSent || outcome == ImeVoiceTriggerOutcome.SoftInputShown) {
                                var clearedInline = false
                                val ranInCurrentGen = runIfCurrentHubGen(activeGen) {
                                    synchronized(dictationLock) {
                                        if (activeDictationToken == incomingToken &&
                                            activeCaptureIsInline &&
                                            activeDictationSessionKeyLocked == inlineKey
                                        ) {
                                            clearLockStateLocked()
                                            clearedInline = true
                                            state.update { current ->
                                                val clearing = current.activeDictationSessionKey == inlineKey
                                                current.withVoiceCapture(VoiceOrbState()).copy(
                                                    activeDictationSessionKey = if (clearing) null else current.activeDictationSessionKey,
                                                    activeDictationOwner = if (clearing) null else current.activeDictationOwner,
                                                    composerGenerations = if (clearing) current.composerGenerations.bumped(inlineKey) else current.composerGenerations,
                                                )
                                            }
                                        }
                                    }
                                    if (clearedInline) {
                                        onDictationReleasedLocked(inlineKey)
                                    }
                                }
                                if (!ranInCurrentGen) {
                                    synchronized(dictationLock) {
                                        if (activeDictationToken == incomingToken &&
                                            activeCaptureIsInline &&
                                            activeDictationSessionKeyLocked == inlineKey
                                        ) {
                                            clearLockStateLocked()
                                            clearedInline = true
                                            state.update { current ->
                                                val clearing = current.activeDictationSessionKey == inlineKey
                                                current.withVoiceCapture(VoiceOrbState()).copy(
                                                    activeDictationSessionKey = if (clearing) null else current.activeDictationSessionKey,
                                                    activeDictationOwner = if (clearing) null else current.activeDictationOwner,
                                                    composerGenerations = if (clearing) current.composerGenerations.bumped(inlineKey) else current.composerGenerations,
                                                )
                                            }
                                        }
                                    }
                                }
                                if (clearedInline) {
                                    voiceEngine.cancelIfToken(incomingToken, clearFinalTranscript = true)
                                }
                                clearedInline
                            } else {
                                false
                            }
                        }
                    }
                    if (android.os.Looper.myLooper() == android.os.Looper.getMainLooper()) {
                        if (runHandOff()) return
                    } else {
                        val _ = android.os.Handler(android.os.Looper.getMainLooper()).post { val _ = runHandOff() }
                    }
                }
            }
        }

        val heard = nextVoice.activeTranscript
        var liveDraft = ""
        var committedEnd = false
        var shouldSendAfterEnd = false
        var capturedPhotos = emptyList<persona.spacepro.photo.PendingPhoto>()
        var capturedPhotoIds = emptySet<String>()
        val applied = runIfCurrentHubGen(activeGen) {
            synchronized(dictationLock) {
                if (activeDictationToken != incomingToken ||
                    !activeCaptureIsInline ||
                    activeDictationSessionKeyLocked != inlineKey
                ) {
                    return@synchronized
                }
                if (nextVoice.stateSeq > 0L && nextVoice.stateSeq < lastAppliedVoiceStateSeq) {
                    return@synchronized
                }
                // Re-read dictationBaseDraft inside hubStorageLock + dictationLock so a late delivery receipt
                // that cleared the restored base draft during dictation can never be resurrected here.
                liveDraft = if (heard.isNotEmpty()) SpatialDictationHold.joinDraft(dictationBaseDraft, heard) else dictationBaseDraft
                if (endedNaturally) {
                    shouldSendAfterEnd = dictationSendAfterStop
                    // Capture composer attachments atomically under hubStorageLock BEFORE releasing dictation
                    // ownership so a concurrent failed-send recovery can never inject foreign photos into this send.
                    capturedPhotos = state.value.pendingPhotos[inlineKey].orEmpty()
                    capturedPhotoIds = capturedPhotos.mapTo(HashSet()) { it.id }
                    clearLockStateLocked()
                    committedEnd = true
                    // Publish blank Idle voiceState so completed inline Agent speech NEVER leaks into the Voice Orb.
                    state.update { current ->
                        current.withVoiceCapture(VoiceOrbState()).copy(
                            drafts = current.drafts + (inlineKey to liveDraft),
                            composerGenerations = current.composerGenerations.bumped(inlineKey),
                            activeDictationSessionKey = null,
                            activeDictationOwner = null,
                        )
                    }
                } else {
                    if (nextVoice.stateSeq > lastAppliedVoiceStateSeq) {
                        lastAppliedVoiceStateSeq = nextVoice.stateSeq
                    }
                    val owner = activeDictationOwnerLocked
                    state.update { current ->
                        current.withVoiceCapture(nextVoice).copy(
                            drafts = current.drafts + (inlineKey to liveDraft),
                            activeDictationSessionKey = inlineKey,
                            activeDictationOwner = owner,
                        )
                    }
                }
            }
            // Atomically submit the dictated message (if requested) and restore any deferred failed-send
            // recovery BEFORE releasing hubStorageLock so no manual draft edit can interleave and be erased.
            if (committedEnd) {
                onComposerDraftMutatedLocked(inlineKey, liveDraft)
                if (shouldSendAfterEnd && PhotoMessage.canSend(liveDraft, capturedPhotos) == SendGate.Ready) {
                    onSendMessage(inlineKey, liveDraft, activeGen, capturedPhotoIds)
                }
                onDictationReleasedLocked(inlineKey)
            }
        }
        if (!applied) {
            if (endedNaturally) {
                val cleared = synchronized(dictationLock) {
                    if (activeDictationToken == incomingToken &&
                        activeCaptureIsInline &&
                        activeDictationSessionKeyLocked == inlineKey
                    ) {
                        clearLockStateLocked()
                        state.update { current ->
                            val clearing = current.activeDictationSessionKey == inlineKey
                            current.withVoiceCapture(VoiceOrbState()).copy(
                                activeDictationSessionKey = if (clearing) null else current.activeDictationSessionKey,
                                activeDictationOwner = if (clearing) null else current.activeDictationOwner,
                            )
                        }
                        true
                    } else {
                        false
                    }
                }
                if (cleared) {
                    voiceEngine.cancelIfToken(incomingToken, clearFinalTranscript = true)
                }
            }
            return
        }
        if (committedEnd) {
            voiceEngine.cancelIfToken(incomingToken, clearFinalTranscript = true)
        }
    }

    /**
     * Clears [dictationBaseDraft] when a late server `delivered`/`kept` receipt clears a restored unsent
     * draft while inline dictation is anchored on it, preventing cancellation or stop-and-send from
     * resurrecting or resending the already-delivered text. Caller MUST hold `hubStorageLock`.
     */
    fun onRestoredDraftClearedByReceiptLocked(sessionKey: SessionKey, clearedWords: String): Boolean {
        return synchronized(dictationLock) {
            if (activeCaptureIsInline &&
                activeDictationSessionKeyLocked == sessionKey &&
                dictationBaseDraft.trim() == clearedWords.trim()
            ) {
                dictationBaseDraft = ""
                true
            } else {
                false
            }
        }
    }

    /** Caller MUST hold [dictationLock]. */
    private fun clearLockStateLocked() {
        dictationBaseDraft = ""
        dictationSendAfterStop = false
        dictationStopRequested = false
        dictationHandedOffToIme = false
        activeDictationHubGen = null
        activeDictationSessionKeyLocked = null
        activeDictationOwnerLocked = null
        activeCaptureIsInline = false
        activeDictationToken = 0L
        lastAppliedVoiceStateSeq = 0L
        activePermissionRequestId = 0L
    }

    private data class VoiceCaptureSnapshot(
        val isInline: Boolean,
        val activeGen: Long?,
        val lockedKey: SessionKey?,
    )

    private data class Quadruple<A, B, C, D>(val a: A, val b: B, val c: C, val d: D)

    private fun finishInlineDictationSession(
        sessionKey: SessionKey,
        transcript: String,
        sendNow: Boolean,
        expectedToken: Long,
    ) {
        val (capturedHubGen, lockedKey) = synchronized(dictationLock) {
            if (activeDictationToken != expectedToken ||
                !activeCaptureIsInline ||
                activeDictationSessionKeyLocked != sessionKey
            ) {
                return
            }
            activeDictationHubGen to activeDictationSessionKeyLocked
        }
        if (capturedHubGen == null || lockedKey != sessionKey) {
            synchronized(dictationLock) {
                if (activeDictationToken != expectedToken ||
                    !activeCaptureIsInline ||
                    activeDictationSessionKeyLocked != sessionKey
                ) {
                    return
                }
                clearLockStateLocked()
                state.update { current ->
                    val clearing = current.activeDictationSessionKey == sessionKey
                    val nextVoice = if (clearing) VoiceOrbState() else current.voiceState
                    current.withVoiceCapture(nextVoice).copy(
                        activeDictationSessionKey = if (clearing) null else current.activeDictationSessionKey,
                        activeDictationOwner = if (clearing) null else current.activeDictationOwner,
                    )
                }
            }
            return
        }
        var committedFinalDraft: String? = null
        var capturedPhotos = emptyList<persona.spacepro.photo.PendingPhoto>()
        var capturedPhotoIds = emptySet<String>()
        val applied = runIfCurrentHubGen(capturedHubGen) {
            synchronized(dictationLock) {
                if (activeDictationToken != expectedToken ||
                    !activeCaptureIsInline ||
                    activeDictationSessionKeyLocked != sessionKey
                ) {
                    return@synchronized
                }
                val finalDraft = SpatialDictationHold.joinDraft(dictationBaseDraft, transcript)
                capturedPhotos = state.value.pendingPhotos[sessionKey].orEmpty()
                capturedPhotoIds = capturedPhotos.mapTo(HashSet()) { it.id }
                clearLockStateLocked()
                committedFinalDraft = finalDraft
                state.update { current ->
                    current.withVoiceCapture(VoiceOrbState()).copy(
                        activeDictationSessionKey = null,
                        activeDictationOwner = null,
                        drafts = current.drafts + (sessionKey to finalDraft),
                        composerGenerations = current.composerGenerations.bumped(sessionKey),
                    )
                }
            }
            // Submit and restore any deferred failed-send recovery atomically while still holding hubStorageLock
            // so a manual draft edit cannot slip between releasing dictation ownership and clearing the composer.
            val finalDraft = committedFinalDraft
            if (finalDraft != null) {
                onComposerDraftMutatedLocked(sessionKey, finalDraft)
                if (sendNow && PhotoMessage.canSend(finalDraft, capturedPhotos) == SendGate.Ready) {
                    onSendMessage(sessionKey, finalDraft, capturedHubGen, capturedPhotoIds)
                }
                onDictationReleasedLocked(sessionKey)
            }
        }
        if (!applied) {
            synchronized(dictationLock) {
                if (activeDictationToken == expectedToken &&
                    activeCaptureIsInline &&
                    activeDictationSessionKeyLocked == sessionKey
                ) {
                    clearLockStateLocked()
                    state.update { current ->
                        if (current.activeDictationSessionKey == sessionKey) {
                            current.withVoiceCapture(VoiceOrbState()).copy(
                                activeDictationSessionKey = null,
                                activeDictationOwner = null,
                            )
                        } else {
                            current
                        }
                    }
                }
            }
            return
        }
    }

    fun startInlineDictation(
        context: Context,
        sessionKey: SessionKey,
        hostView: View? = null,
        expectedHubGen: Long? = null,
        owner: SpatialDictationOwner = SpatialDictationOwner.Cockpit,
    ): Long {
        val liveGen = currentHubGen()
        if (expectedHubGen != null && liveGen != expectedHubGen) return 0L
        val capturedGen = expectedHubGen ?: liveGen

        var priorCutoff = 0L
        var mintedToken = 0L
        var mintedPermissionRequestId = 0L
        // Atomically verify ownership, clear any eligible prior capture, and claim the new token in a single
        // critical section so two concurrent inline starts can never supersede one another.
        val staged = runIfCurrentHubGen(capturedGen) {
            synchronized(dictationLock) {
                if (activeCaptureIsInline &&
                    activeDictationToken != 0L &&
                    (dictationSendAfterStop || activeDictationOwnerLocked != owner || activeDictationSessionKeyLocked != sessionKey)
                ) {
                    return@synchronized
                }
                val existingDraft = state.value.drafts[sessionKey].orEmpty()
                priorCutoff = nextDictationToken
                clearLockStateLocked()
                nextDictationToken += 1L
                val nextTok = nextDictationToken
                nextPermissionRequestId += 1L
                val nextReqId = nextPermissionRequestId
                dictationBaseDraft = existingDraft
                dictationHostViewRef = java.lang.ref.WeakReference(hostView)
                dictationSendAfterStop = false
                dictationStopRequested = false
                dictationHandedOffToIme = false
                activeDictationHubGen = capturedGen
                activeDictationSessionKeyLocked = sessionKey
                activeDictationOwnerLocked = owner
                activeCaptureIsInline = true
                activeDictationToken = nextTok
                activePermissionRequestId = nextReqId
                mintedToken = nextTok
                mintedPermissionRequestId = nextReqId
                state.update {
                    it.withVoiceCapture(VoiceOrbState()).copy(
                        activeDictationSessionKey = sessionKey,
                        activeDictationOwner = owner,
                        composerGenerations = it.composerGenerations.bumped(sessionKey),
                    )
                }
            }
        }
        if (!staged || mintedToken == 0L) return 0L
        val app = context.applicationContext
        setAppContext(app)
        if (priorCutoff > 0L) {
            voiceEngine.cancelUpToToken(priorCutoff, clearFinalTranscript = true)
        }
        val token = mintedToken
        val permReqId = mintedPermissionRequestId
        val tokenStillValid: () -> Boolean = {
            currentHubGen() == capturedGen &&
                synchronized(dictationLock) {
                    activeDictationToken == token && activeCaptureIsInline && activeDictationSessionKeyLocked == sessionKey
                }
        }
        if (!tokenStillValid()) return 0L
        voiceEngine.start(
            context = app,
            languageTag = state.value.selectedLanguageTag,
            captureToken = token,
            permissionRequestId = permReqId,
            isStillValid = tokenStillValid,
        )
        if (!tokenStillValid()) {
            voiceEngine.cancelIfToken(token, clearFinalTranscript = true)
            return 0L
        }
        return token
    }

    /**
     * Routes any direct composer send for a session with active inline dictation through capture-aware
     * stop-and-send finalization so IME Send or external callers cannot double-dispatch during Processing
     * or leave capture hot during Listening.
     */
    fun interceptActiveInlineSend(
        sessionKey: SessionKey,
        expectedHubGen: Long? = null,
        expectedOwner: SpatialDictationOwner? = null,
    ): Boolean {
        val liveGen = currentHubGen()
        if (expectedHubGen != null && liveGen != expectedHubGen) return false
        val (capturedToken, ownerMatches) = synchronized(dictationLock) {
            if (!activeCaptureIsInline ||
                activeDictationSessionKeyLocked != sessionKey ||
                activeDictationToken == 0L ||
                activeDictationHubGen != liveGen
            ) {
                return false
            }
            val matches = expectedOwner == null || activeDictationOwnerLocked == expectedOwner
            activeDictationToken to matches
        }
        if (!ownerMatches) {
            // Another surface owns inline dictation on this session: absorb the send without
            // interrupting or stealing the owning surface's capture.
            return true
        }
        stopInlineDictation(
            sendNow = true,
            expectedSessionKey = sessionKey,
            expectedHubGen = liveGen,
            expectedCaptureToken = capturedToken,
            expectedOwner = expectedOwner,
        )
        return true
    }

    fun stopInlineDictation(
        sendNow: Boolean = false,
        expectedSessionKey: SessionKey? = null,
        expectedHubGen: Long? = null,
        expectedCaptureToken: Long? = null,
        expectedOwner: SpatialDictationOwner? = null,
    ) {
        val inlineKey = state.value.activeDictationSessionKey ?: return
        if (expectedSessionKey != null && inlineKey != expectedSessionKey) return
        val liveGen = currentHubGen()
        var alreadyStopRequested = false
        var effectiveSendNow = sendNow
        val (capturedGen, ownerMismatch, capturedToken) = synchronized(dictationLock) {
            if (expectedSessionKey != null && activeDictationSessionKeyLocked != expectedSessionKey) {
                return@synchronized Triple(null, true, 0L)
            }
            if (expectedHubGen != null && activeDictationHubGen != expectedHubGen) {
                return@synchronized Triple(null, true, 0L)
            }
            if (expectedCaptureToken != null && activeDictationToken != expectedCaptureToken) {
                return@synchronized Triple(null, true, 0L)
            }
            if (expectedOwner != null && activeDictationOwnerLocked != expectedOwner) {
                return@synchronized Triple(null, true, 0L)
            }
            val gen = activeDictationHubGen
            if (gen != null && activeCaptureIsInline && activeDictationSessionKeyLocked == inlineKey) {
                if (sendNow) {
                    dictationSendAfterStop = true
                }
                effectiveSendNow = dictationSendAfterStop
                alreadyStopRequested = dictationStopRequested
                dictationStopRequested = true
                Triple(gen, false, activeDictationToken)
            } else {
                Triple(null, false, activeDictationToken)
            }
        }
        if (ownerMismatch) return
        if (capturedGen == null || capturedGen != liveGen) {
            var cleared = false
            synchronized(dictationLock) {
                if (activeDictationToken == capturedToken &&
                    activeCaptureIsInline &&
                    activeDictationSessionKeyLocked == inlineKey
                ) {
                    clearLockStateLocked()
                    cleared = true
                    state.update { current ->
                        if (current.activeDictationSessionKey == inlineKey) {
                            current.withVoiceCapture(VoiceOrbState()).copy(
                                activeDictationSessionKey = null,
                                activeDictationOwner = null,
                            )
                        } else {
                            current
                        }
                    }
                }
            }
            if (cleared && capturedToken != 0L) {
                voiceEngine.cancelIfToken(capturedToken, clearFinalTranscript = true)
            }
            return
        }
        if (!state.value.voiceState.isListening && state.value.voiceState.status != VoiceCaptureStatus.Processing) {
            val transcript = state.value.voiceState.activeTranscript
            finishInlineDictationSession(inlineKey, transcript, effectiveSendNow, expectedToken = capturedToken)
            // Always cancel the engine here too (including PermissionRequired!) so a late permission grant
            // cannot restart recording after the user already stopped inline dictation.
            voiceEngine.cancelIfToken(capturedToken, clearFinalTranscript = true)
            return
        }
        // If stop() was already issued while Processing, keep the single pending finalization in flight
        // (upgrading dictationSendAfterStop above if needed) instead of re-stopping or resetting the grace timer.
        if (alreadyStopRequested) return
        // Always pass autoSend = false so finalizeToIdle preserves finalTranscript for handleVoiceStateChanged
        // to send once to inlineKey without triggering the 3D Voice Orb's assistant-only auto-send.
        voiceEngine.stop(autoSend = false, expectedToken = capturedToken)
    }

    fun cancelInlineDictation(
        expectedSessionKey: SessionKey? = null,
        expectedHubGen: Long? = null,
        expectedCaptureToken: Long? = null,
        expectedOwner: SpatialDictationOwner? = null,
    ) {
        val (activeGen, lockedKey, capturedToken) = synchronized(dictationLock) {
            val key = activeDictationSessionKeyLocked ?: return
            if (!activeCaptureIsInline) return
            if (expectedSessionKey != null && key != expectedSessionKey) return
            if (expectedHubGen != null && activeDictationHubGen != expectedHubGen) return
            if (expectedCaptureToken != null && activeDictationToken != expectedCaptureToken) return
            if (expectedOwner != null && activeDictationOwnerLocked != expectedOwner) return
            Triple(activeDictationHubGen, key, activeDictationToken)
        }
        var cancelledToken = 0L
        if (activeGen != null) {
            val restored = runIfCurrentHubGen(activeGen) {
                synchronized(dictationLock) {
                    if (activeDictationToken != capturedToken ||
                        !activeCaptureIsInline ||
                        activeDictationSessionKeyLocked != lockedKey
                    ) {
                        return@synchronized
                    }
                    val restoreDraft = dictationBaseDraft
                    cancelledToken = activeDictationToken
                    clearLockStateLocked()
                    state.update { current ->
                        current.withVoiceCapture(VoiceOrbState()).copy(
                            activeDictationSessionKey = null,
                            activeDictationOwner = null,
                            drafts = current.drafts + (lockedKey to restoreDraft),
                            composerGenerations = current.composerGenerations.bumped(lockedKey),
                        )
                    }
                }
                if (cancelledToken != 0L) {
                    onDictationReleasedLocked(lockedKey)
                }
            }
            if (!restored) {
                synchronized(dictationLock) {
                    if (activeDictationToken == capturedToken &&
                        activeCaptureIsInline &&
                        activeDictationSessionKeyLocked == lockedKey
                    ) {
                        cancelledToken = activeDictationToken
                        clearLockStateLocked()
                        state.update { current ->
                            if (current.activeDictationSessionKey == lockedKey) {
                                current.withVoiceCapture(VoiceOrbState()).copy(
                                    activeDictationSessionKey = null,
                                    activeDictationOwner = null,
                                )
                            } else {
                                current
                            }
                        }
                    }
                }
            }
        } else {
            synchronized(dictationLock) {
                if (activeDictationToken == capturedToken &&
                    activeCaptureIsInline &&
                    activeDictationSessionKeyLocked == lockedKey
                ) {
                    cancelledToken = activeDictationToken
                    clearLockStateLocked()
                    state.update { current ->
                        if (current.activeDictationSessionKey == lockedKey) {
                            current.withVoiceCapture(VoiceOrbState()).copy(
                                activeDictationSessionKey = null,
                                activeDictationOwner = null,
                            )
                        } else {
                            current
                        }
                    }
                }
            }
        }
        if (cancelledToken != 0L) {
            voiceEngine.cancelIfToken(cancelledToken, clearFinalTranscript = true)
        }
    }

    fun startVoiceListening(context: Context) {
        val hubGen = currentHubGen()
        var priorCutoff = 0L
        var mintedToken = 0L
        var mintedPermissionRequestId = 0L
        // Atomically verify no inline dictation is active and claim Orb ownership in one critical section
        // so Voice Orb activation can never cancel or overwrite an intervening inline dictation start.
        val staged = runIfCurrentHubGen(hubGen) {
            synchronized(dictationLock) {
                if ((activeCaptureIsInline && activeDictationToken != 0L) ||
                    state.value.activeDictationSessionKey != null
                ) {
                    return@synchronized
                }
                priorCutoff = nextDictationToken
                clearLockStateLocked()
                nextDictationToken += 1L
                val nextTok = nextDictationToken
                nextPermissionRequestId += 1L
                val nextReqId = nextPermissionRequestId
                activeDictationHubGen = hubGen
                activeDictationSessionKeyLocked = null
                activeDictationOwnerLocked = null
                activeCaptureIsInline = false
                activeDictationToken = nextTok
                activePermissionRequestId = nextReqId
                mintedToken = nextTok
                mintedPermissionRequestId = nextReqId
                state.update { current ->
                    current.withVoiceCapture(VoiceOrbState()).copy(
                        activeDictationSessionKey = null,
                        activeDictationOwner = null,
                    )
                }
            }
        }
        if (!staged || mintedToken == 0L) return
        val app = context.applicationContext
        setAppContext(app)
        if (priorCutoff > 0L) {
            voiceEngine.cancelUpToToken(priorCutoff, clearFinalTranscript = true)
        }
        val token = mintedToken
        val permReqId = mintedPermissionRequestId
        val tokenStillValid: () -> Boolean = {
            currentHubGen() == hubGen &&
                synchronized(dictationLock) {
                    activeDictationToken == token && !activeCaptureIsInline
                }
        }
        if (!tokenStillValid()) return
        voiceEngine.start(
            context = app,
            languageTag = state.value.selectedLanguageTag,
            captureToken = token,
            permissionRequestId = permReqId,
            isStillValid = tokenStillValid,
        )
        if (!tokenStillValid()) {
            voiceEngine.cancelIfToken(token, clearFinalTranscript = true)
        }
    }

    fun stopVoiceListening(autoSend: Boolean = false) {
        val orbToken = synchronized(dictationLock) {
            if (activeCaptureIsInline ||
                activeDictationSessionKeyLocked != null ||
                state.value.activeDictationSessionKey != null
            ) {
                return
            }
            activeDictationToken.takeIf { it > 0L } ?: return
        }
        voiceEngine.stop(autoSend = autoSend, expectedToken = orbToken)
    }

    fun toggleVoiceListening(context: Context) {
        val orbStopToken = synchronized(dictationLock) {
            val isOrbRecording = !activeCaptureIsInline &&
                activeDictationSessionKeyLocked == null &&
                state.value.activeDictationSessionKey == null &&
                (state.value.voiceState.isListening || state.value.voiceState.status == VoiceCaptureStatus.Processing)
            if (isOrbRecording) activeDictationToken.takeIf { it > 0L } else null
        }
        if (orbStopToken != null) {
            voiceEngine.stop(autoSend = false, expectedToken = orbStopToken)
        } else {
            startVoiceListening(context)
        }
    }

    fun toggleVoiceListening() {
        val ctx = getAppContext()
        if (ctx != null) {
            toggleVoiceListening(ctx)
        } else {
            synchronized(dictationLock) {
                state.update { current ->
                    current.withVoiceCapture(
                        current.voiceState.copy(
                            status = VoiceCaptureStatus.PermissionRequired,
                            isListening = false,
                            permissionRequired = true,
                            errorMessage = "record_audio_permission_required",
                        ),
                    )
                }
            }
        }
    }

    /**
     * Atomically clears voice ownership and UI state while caller holds `hubStorageLock`,
     * returning the monotonic cutoff token for off-lock [finalizeCancelVoice].
     */
    fun prepareCancelVoiceLocked(): Long = synchronized(dictationLock) {
        clearLockStateLocked()
        state.update { current ->
            current.withVoiceCapture(VoiceOrbState()).copy(
                activeDictationSessionKey = null,
                activeDictationOwner = null,
            )
        }
        nextDictationToken
    }

    /** Cancels any voice engine capture minted at or before [maxTokenToCancel]. Call strictly off-lock. */
    fun finalizeCancelVoice(maxTokenToCancel: Long) {
        voiceEngine.cancelUpToToken(maxTokenToCancel, clearFinalTranscript = true)
    }

    fun cancelVoiceListening() {
        var maxTokenToCancel = 0L
        val gen = currentHubGen()
        val ran = runIfCurrentHubGen(gen) {
            val previousInlineKey = synchronized(dictationLock) {
                activeDictationSessionKeyLocked ?: state.value.activeDictationSessionKey
            }
            maxTokenToCancel = prepareCancelVoiceLocked()
            if (previousInlineKey != null) {
                onDictationReleasedLocked(previousInlineKey)
            }
        }
        if (!ran) {
            maxTokenToCancel = prepareCancelVoiceLocked()
        }
        finalizeCancelVoice(maxTokenToCancel)
    }

    fun clearVoiceTranscript() {
        val tokenForClear: Long? = synchronized(dictationLock) {
            if (activeCaptureIsInline || activeDictationSessionKeyLocked != null || state.value.activeDictationSessionKey != null) {
                return
            }
            val activelyRecording = state.value.voiceState.isListening ||
                state.value.voiceState.status == VoiceCaptureStatus.Processing
            val tok = activeDictationToken
            if (!activelyRecording) {
                activeDictationToken = 0L
                activeDictationHubGen = null
            }
            state.update { current ->
                current.withVoiceCapture(
                    current.voiceState.copy(
                        partialTranscript = "",
                        finalTranscript = "",
                        errorMessage = null,
                        captureToken = if (activelyRecording) current.voiceState.captureToken else 0L,
                    ),
                )
            }
            if (activelyRecording) tok else null
        }
        if (tokenForClear != null) {
            voiceEngine.clearTranscriptIfToken(tokenForClear)
        } else {
            voiceEngine.clearTranscript()
        }
    }

    fun requestRecordAudioPermission(context: Context) {
        val app = context.applicationContext
        setAppContext(app)
        val liveGen = currentHubGen()
        var mintedRequestId = 0L
        val (token, capturedGen, isInline, inlineKey) = synchronized(dictationLock) {
            if (activeDictationToken != 0L && state.value.voiceState.status != VoiceCaptureStatus.PermissionRequired) {
                return
            }
            val tok = if (activeDictationToken != 0L) {
                activeDictationToken
            } else {
                nextDictationToken += 1L
                activeDictationToken = nextDictationToken
                activeDictationHubGen = liveGen
                activeCaptureIsInline = false
                activeDictationSessionKeyLocked = null
                activeDictationToken
            }
            nextPermissionRequestId += 1L
            activePermissionRequestId = nextPermissionRequestId
            mintedRequestId = activePermissionRequestId
            val gen = activeDictationHubGen ?: liveGen
            state.update { current ->
                current.withVoiceCapture(
                    current.voiceState.copy(
                        status = VoiceCaptureStatus.PermissionRequired,
                        isListening = false,
                        permissionRequired = true,
                        errorMessage = null,
                        captureToken = tok,
                    ),
                )
            }
            Quadruple(tok, gen, activeCaptureIsInline, activeDictationSessionKeyLocked)
        }
        val requestId = mintedRequestId
        val tokenStillValid: () -> Boolean = {
            currentHubGen() == capturedGen &&
                synchronized(dictationLock) {
                    activeDictationToken == token &&
                        activePermissionRequestId == requestId &&
                        activeCaptureIsInline == isInline &&
                        activeDictationSessionKeyLocked == inlineKey
                }
        }
        if (!tokenStillValid()) return
        voiceEngine.seedPermissionToken(token)
        if (!tokenStillValid()) return
        if (voiceEngine.hasRecordAudioPermission(app)) {
            voiceEngine.onPermissionResult(
                context = app,
                granted = true,
                languageTag = state.value.selectedLanguageTag,
                expectedToken = token,
                permissionRequestId = requestId,
                isStillValid = tokenStillValid,
            )
            return
        }
        if (!LaunchActivity.requestRecordAudioPermission(app, requestId)) {
            persona.spacepro.voice.VoicePermissionActivity.launch(app, requestId)
        }
    }

    fun onRecordAudioPermissionResult(
        context: Context,
        granted: Boolean,
        requestId: Long? = null,
    ) {
        val app = context.applicationContext
        setAppContext(app)
        if (!granted) {
            val (activeGen, lockedKey, capturedToken, wasInline) = synchronized(dictationLock) {
                val vs = state.value.voiceState
                // Ignore delayed permission denial if the active capture is no longer awaiting permission
                // or belongs to a newer permission request / capture token.
                if (vs.status != VoiceCaptureStatus.PermissionRequired) return
                if (vs.captureToken != activeDictationToken) return
                if (activePermissionRequestId != 0L && (requestId == null || requestId != activePermissionRequestId)) return
                Quadruple(activeDictationHubGen, activeDictationSessionKeyLocked, activeDictationToken, activeCaptureIsInline)
            }
            var deniedToken = 0L
            if (wasInline && lockedKey != null && activeGen != null) {
                val restored = runIfCurrentHubGen(activeGen) {
                    synchronized(dictationLock) {
                        val vs = state.value.voiceState
                        if (vs.status != VoiceCaptureStatus.PermissionRequired ||
                            activeDictationToken != capturedToken ||
                            (activePermissionRequestId != 0L && (requestId == null || activePermissionRequestId != requestId)) ||
                            !activeCaptureIsInline ||
                            activeDictationSessionKeyLocked != lockedKey
                        ) {
                            return@synchronized
                        }
                        val restoreDraft = dictationBaseDraft
                        deniedToken = activeDictationToken
                        clearLockStateLocked()
                        state.update { current ->
                            current.withVoiceCapture(
                                VoiceOrbState(
                                    status = VoiceCaptureStatus.PermissionRequired,
                                    isListening = false,
                                    permissionRequired = true,
                                    errorMessage = "record_audio_permission_denied",
                                    captureToken = 0L,
                                ),
                            ).copy(
                                activeDictationSessionKey = null,
                                activeDictationOwner = null,
                                drafts = current.drafts + (lockedKey to restoreDraft),
                                composerGenerations = current.composerGenerations.bumped(lockedKey),
                            )
                        }
                    }
                    if (deniedToken != 0L) {
                        onDictationReleasedLocked(lockedKey)
                    }
                }
                if (!restored) {
                    synchronized(dictationLock) {
                        if (state.value.voiceState.status == VoiceCaptureStatus.PermissionRequired &&
                            activeDictationToken == capturedToken &&
                            (activePermissionRequestId == 0L || (requestId != null && activePermissionRequestId == requestId)) &&
                            activeCaptureIsInline &&
                            activeDictationSessionKeyLocked == lockedKey
                        ) {
                            deniedToken = activeDictationToken
                            clearLockStateLocked()
                            state.update { current ->
                                current.withVoiceCapture(
                                    VoiceOrbState(
                                        status = VoiceCaptureStatus.PermissionRequired,
                                        isListening = false,
                                        permissionRequired = true,
                                        errorMessage = "record_audio_permission_denied",
                                        captureToken = 0L,
                                    ),
                                ).copy(
                                    activeDictationSessionKey = null,
                                    activeDictationOwner = null,
                                )
                            }
                        }
                    }
                }
            } else {
                synchronized(dictationLock) {
                    val vs = state.value.voiceState
                    if (vs.status != VoiceCaptureStatus.PermissionRequired) return
                    if (activeDictationToken != capturedToken) return
                    if (activePermissionRequestId != 0L && (requestId == null || requestId != activePermissionRequestId)) return
                    deniedToken = activeDictationToken
                    clearLockStateLocked()
                    state.update { current ->
                        current.withVoiceCapture(
                            VoiceOrbState(
                                status = VoiceCaptureStatus.PermissionRequired,
                                isListening = false,
                                permissionRequired = true,
                                errorMessage = "record_audio_permission_denied",
                                captureToken = 0L,
                            ),
                        ).copy(
                            activeDictationSessionKey = null,
                            activeDictationOwner = null,
                        )
                    }
                }
            }
            if (deniedToken != 0L) {
                voiceEngine.cancelIfToken(deniedToken, clearFinalTranscript = true)
            }
            return
        }
        // Acquire hub generation OUTSIDE dictationLock to preserve hubStorageLock -> dictationLock order.
        val liveGen = currentHubGen()
        var resumedRequestId = 0L
        val (activeToken, activeGen, isInline, inlineKey) = synchronized(dictationLock) {
            val tok = activeDictationToken
            val gen = activeDictationHubGen
            val matchesHub = gen == null || gen == liveGen
            val requestMatches = activePermissionRequestId == 0L || (requestId != null && requestId == activePermissionRequestId)
            val statusMatches = state.value.voiceState.status == VoiceCaptureStatus.PermissionRequired &&
                state.value.voiceState.captureToken == tok
            if (tok != 0L && matchesHub && requestMatches && statusMatches) {
                nextPermissionRequestId += 1L
                activePermissionRequestId = nextPermissionRequestId
                resumedRequestId = activePermissionRequestId
                Quadruple(tok, gen ?: liveGen, activeCaptureIsInline, activeDictationSessionKeyLocked)
            } else {
                Quadruple(0L, liveGen, false, null)
            }
        }
        if (activeToken != 0L) {
            val permReqId = resumedRequestId
            val tokenStillValid: () -> Boolean = {
                currentHubGen() == activeGen &&
                    synchronized(dictationLock) {
                        activeDictationToken == activeToken &&
                            activeCaptureIsInline == isInline &&
                            activeDictationSessionKeyLocked == inlineKey
                    }
            }
            voiceEngine.onPermissionResult(
                context = app,
                granted = true,
                languageTag = state.value.selectedLanguageTag,
                expectedToken = activeToken,
                permissionRequestId = permReqId,
                isStillValid = tokenStillValid,
            )
            if (!tokenStillValid()) {
                voiceEngine.cancelIfToken(activeToken, clearFinalTranscript = true)
            }
        }
    }

    fun sendVoiceTranscript() {
        val liveGen = currentHubGen()
        val (transcript, sendGen, capturedToken, staleHub) = synchronized(dictationLock) {
            if (activeDictationToken == 0L ||
                activeCaptureIsInline ||
                activeDictationSessionKeyLocked != null ||
                state.value.activeDictationSessionKey != null
            ) {
                return
            }
            val gen = activeDictationHubGen
            val tok = activeDictationToken
            if (gen != null && gen != liveGen) {
                clearLockStateLocked()
                state.update { current -> current.withVoiceCapture(VoiceOrbState()) }
                Quadruple("", liveGen, tok, true)
            } else {
                val text = state.value.voiceState.activeTranscript.trim()
                val resolvedGen = gen ?: liveGen
                clearLockStateLocked()
                state.update { current -> current.withVoiceCapture(VoiceOrbState()) }
                Quadruple(text, resolvedGen, tok, false)
            }
        }
        voiceEngine.cancelIfToken(capturedToken, clearFinalTranscript = true)
        if (staleHub || transcript.isEmpty()) return
        val _ = onDispatchVoicePrompt(transcript, sendGen)
    }

    fun interruptVoiceOrAssistant() {
        cancelOrbVoiceListeningOnly()
        val assistantKey = state.value.activeAssistantSession?.key ?: return
        onInterruptSession(assistantKey)
    }

    private fun cancelOrbVoiceListeningOnly() {
        val capturedToken = synchronized(dictationLock) {
            if (activeCaptureIsInline || activeDictationToken == 0L) return
            val tok = activeDictationToken
            clearLockStateLocked()
            state.update { it.withVoiceCapture(VoiceOrbState()) }
            tok
        }
        voiceEngine.cancelIfToken(capturedToken, clearFinalTranscript = true)
    }

    fun dispatchQuickVoicePrompt(prompt: String) {
        val liveGen = currentHubGen()
        cancelOrbVoiceListeningOnly()
        val _ = onDispatchVoicePrompt(prompt, liveGen)
    }

    fun simulateInlineDictationForTest(
        sessionKey: SessionKey,
        baseDraft: String,
        voice: VoiceOrbState,
        expectedHubGen: Long? = null,
        owner: SpatialDictationOwner = SpatialDictationOwner.Cockpit,
    ) {
        val capturedGen = expectedHubGen ?: currentHubGen()
        val token = synchronized(dictationLock) {
            nextDictationToken += 1L
            val nextTok = nextDictationToken
            dictationBaseDraft = baseDraft
            dictationSendAfterStop = false
            dictationStopRequested = false
            dictationHandedOffToIme = false
            activeDictationHubGen = capturedGen
            activeDictationSessionKeyLocked = sessionKey
            activeDictationOwnerLocked = owner
            activeCaptureIsInline = true
            activeDictationToken = nextTok
            state.update {
                it.copy(
                    activeDictationSessionKey = sessionKey,
                    activeDictationOwner = owner,
                    drafts = it.drafts + (sessionKey to baseDraft),
                    composerGenerations = it.composerGenerations.bumped(sessionKey),
                )
            }
            nextTok
        }
        voiceEngine.seedListeningStateForTest(voice, captureToken = token)
    }

    fun simulateOrbDictationForTest(
        voice: VoiceOrbState,
        expectedHubGen: Long? = null,
    ) {
        val capturedGen = expectedHubGen ?: currentHubGen()
        val token = synchronized(dictationLock) {
            nextDictationToken += 1L
            val nextTok = nextDictationToken
            dictationBaseDraft = ""
            dictationSendAfterStop = false
            dictationHandedOffToIme = false
            activeDictationHubGen = capturedGen
            activeDictationSessionKeyLocked = null
            activeCaptureIsInline = false
            activeDictationToken = nextTok
            nextTok
        }
        voiceEngine.seedListeningStateForTest(voice, captureToken = token)
    }

    fun emitVoiceStateForTest(voice: VoiceOrbState) {
        handleVoiceStateChanged(voice)
    }
}
