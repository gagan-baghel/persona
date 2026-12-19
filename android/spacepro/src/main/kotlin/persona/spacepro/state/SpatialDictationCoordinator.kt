package persona.spacepro.state

import android.content.Context
import android.view.View
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import persona.core.contracts.SessionKey
import persona.spacepro.photo.PhotoMessage
import persona.spacepro.photo.SendGate
import persona.spacepro.platform.LaunchActivity
import persona.spacepro.ui.SpatialDictationHold
import persona.spacepro.voice.HubDictationConfig
import persona.spacepro.voice.ImeVoiceTriggerOutcome
import persona.spacepro.voice.PicoImeVoiceBridge
import persona.spacepro.voice.SpaceProVoiceEngine

/**
 * Coordinates WeChat/Persona-aligned inline dictation, PICO system IME voice handoff,
 * 3D Voice Orb capture controls, and the high-frequency (~30 Hz) microphone meter stream.
 *
 * Lock discipline: [dictationLock] is strictly a leaf lock and never acquires `hubStorageLock` or `terminalGridsLock`.
 */
internal class SpatialDictationCoordinator(
    private val scope: CoroutineScope,
    private val state: MutableStateFlow<SpatialUiState>,
    private val getAppContext: () -> Context?,
    private val setAppContext: (Context) -> Unit,
    private val hubDictationConfigProvider: () -> HubDictationConfig?,
    private val onSendMessage: (SessionKey, String) -> Unit,
    private val onDispatchVoicePrompt: (String) -> Boolean,
    private val onInterruptSession: (SessionKey) -> Unit,
) {
    private val _voiceMeter = MutableStateFlow(VoiceMeterFrame.Silent)
    val voiceMeter: StateFlow<VoiceMeterFrame> = _voiceMeter.asStateFlow()

    private val dictationLock = Any()
    private var dictationBaseDraft: String = ""
    private var dictationHostViewRef: java.lang.ref.WeakReference<View> = java.lang.ref.WeakReference(null)
    private var dictationSendAfterStop: Boolean = false
    private var dictationHandedOffToIme: Boolean = false

    private val voiceEngine: SpaceProVoiceEngine by lazy {
        SpaceProVoiceEngine(
            scope = scope,
            onStateChanged = ::handleVoiceStateChanged,
            onAutoSendTranscript = { transcript ->
                // Inline composer dictation completes exclusively through handleVoiceStateChanged(autoSend = false).
                if (state.value.activeDictationSessionKey == null) {
                    val _ = onDispatchVoicePrompt(transcript)
                }
            },
            onMeterChanged = { frame -> _voiceMeter.value = frame },
            hubDictationProvider = hubDictationConfigProvider,
            allowDeviceFallbackProvider = { state.value.dictationSettings.allowDeviceFallback },
        )
    }

    private fun handleVoiceStateChanged(nextVoice: VoiceOrbState) {
        val inlineKey = state.value.activeDictationSessionKey
        if (inlineKey != null) {
            // If neither Hub dictation nor OS SpeechRecognizer is available, seamlessly hand off to active system IME on main thread.
            if (nextVoice.isListening && nextVoice.engineSource == VoiceEngineSource.MicOnly && nextVoice.activeTranscript.isEmpty()) {
                val shouldHandOff = synchronized(dictationLock) {
                    if (!dictationHandedOffToIme) {
                        dictationHandedOffToIme = true
                        true
                    } else false
                }
                if (shouldHandOff) {
                    val ctx = getAppContext()
                    val view = synchronized(dictationLock) { dictationHostViewRef.get() }
                    if (ctx != null) {
                        val runHandOff: () -> Boolean = {
                            if (state.value.activeDictationSessionKey != inlineKey) {
                                false
                            } else {
                                val outcome = PicoImeVoiceBridge.triggerVoiceInput(ctx, view)
                                if (outcome == ImeVoiceTriggerOutcome.PicoVoiceBroadcastSent || outcome == ImeVoiceTriggerOutcome.SoftInputShown) {
                                    state.update { it.copy(activeDictationSessionKey = null) }
                                    voiceEngine.cancel()
                                    true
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
            val baseDraft = synchronized(dictationLock) { dictationBaseDraft }
            val heard = nextVoice.activeTranscript
            val liveDraft = if (heard.isNotEmpty()) SpatialDictationHold.joinDraft(baseDraft, heard) else baseDraft
            val waitingPermission = nextVoice.status == VoiceCaptureStatus.PermissionRequired
            val endedNaturally = !nextVoice.isListening &&
                nextVoice.status != VoiceCaptureStatus.Processing &&
                !waitingPermission
            val sendAfter = if (endedNaturally) {
                synchronized(dictationLock) {
                    val send = dictationSendAfterStop
                    dictationSendAfterStop = false
                    dictationHandedOffToIme = false
                    send
                }
            } else {
                false
            }
            state.update { current ->
                current.withVoiceCapture(nextVoice).copy(
                    drafts = current.drafts + (inlineKey to liveDraft),
                    activeDictationSessionKey = if (endedNaturally) null else inlineKey,
                )
            }
            if (endedNaturally) {
                val photos = state.value.pendingPhotos[inlineKey].orEmpty()
                if (sendAfter && PhotoMessage.canSend(liveDraft, photos) == SendGate.Ready) {
                    onSendMessage(inlineKey, liveDraft)
                }
                voiceEngine.clearTranscript()
            }
            return
        }
        state.update { current -> current.withVoiceCapture(nextVoice) }
    }

    private fun finishInlineDictationSession(sessionKey: SessionKey, transcript: String, sendNow: Boolean) {
        val baseDraft = synchronized(dictationLock) {
            dictationSendAfterStop = false
            dictationHandedOffToIme = false
            dictationBaseDraft
        }
        val finalDraft = SpatialDictationHold.joinDraft(baseDraft, transcript)
        state.update { current ->
            current.copy(
                activeDictationSessionKey = null,
                drafts = current.drafts + (sessionKey to finalDraft),
            )
        }
        val photos = state.value.pendingPhotos[sessionKey].orEmpty()
        if (sendNow && PhotoMessage.canSend(finalDraft, photos) == SendGate.Ready) {
            onSendMessage(sessionKey, finalDraft)
        }
    }

    fun startInlineDictation(context: Context, sessionKey: SessionKey, hostView: View? = null) {
        val app = context.applicationContext
        setAppContext(app)
        val existingDraft = state.value.drafts[sessionKey].orEmpty()
        synchronized(dictationLock) {
            dictationBaseDraft = existingDraft
            dictationHostViewRef = java.lang.ref.WeakReference(hostView)
            dictationSendAfterStop = false
            dictationHandedOffToIme = false
        }
        voiceEngine.clearTranscript()
        state.update { it.copy(activeDictationSessionKey = sessionKey) }
        voiceEngine.start(app, state.value.selectedLanguageTag)
    }

    fun stopInlineDictation(sendNow: Boolean = false) {
        val inlineKey = state.value.activeDictationSessionKey ?: return
        synchronized(dictationLock) { dictationSendAfterStop = sendNow }
        if (!state.value.voiceState.isListening && state.value.voiceState.status != VoiceCaptureStatus.Processing) {
            finishInlineDictationSession(inlineKey, state.value.voiceState.activeTranscript, sendNow)
            voiceEngine.clearTranscript()
            return
        }
        // Always pass autoSend = false so finalizeToIdle preserves finalTranscript for handleVoiceStateChanged
        // to send once to inlineKey without triggering the 3D Voice Orb's assistant-only onAutoSendTranscript.
        voiceEngine.stop(autoSend = false)
    }

    fun cancelInlineDictation() {
        val inlineKey = state.value.activeDictationSessionKey
        val restoreDraft = synchronized(dictationLock) {
            dictationSendAfterStop = false
            dictationHandedOffToIme = false
            dictationBaseDraft
        }
        // Clear activeDictationSessionKey and restore draft BEFORE cancelling engine so no intermediate
        // handleVoiceStateChanged event can momentarily overwrite the restored draft.
        if (inlineKey != null) {
            state.update { current ->
                current.copy(
                    activeDictationSessionKey = null,
                    drafts = current.drafts + (inlineKey to restoreDraft),
                )
            }
        }
        voiceEngine.cancel()
        voiceEngine.clearTranscript()
    }

    fun startVoiceListening(context: Context) {
        val app = context.applicationContext
        setAppContext(app)
        state.update { it.copy(activeDictationSessionKey = null) }
        voiceEngine.start(app, state.value.selectedLanguageTag)
    }

    fun stopVoiceListening(autoSend: Boolean = false) {
        voiceEngine.stop(autoSend = autoSend)
    }

    fun toggleVoiceListening(context: Context) {
        val app = context.applicationContext
        setAppContext(app)
        if (state.value.voiceState.isListening || state.value.voiceState.status == VoiceCaptureStatus.Processing) {
            voiceEngine.stop(autoSend = false)
        } else {
            state.update { it.copy(activeDictationSessionKey = null) }
            voiceEngine.start(app, state.value.selectedLanguageTag)
        }
    }

    fun toggleVoiceListening() {
        val ctx = getAppContext()
        if (ctx != null) {
            toggleVoiceListening(ctx)
        } else {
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

    fun cancelVoiceListening() {
        synchronized(dictationLock) {
            dictationSendAfterStop = false
            dictationHandedOffToIme = false
        }
        voiceEngine.cancel()
        state.update { it.copy(activeDictationSessionKey = null) }
    }

    fun clearVoiceTranscript() {
        voiceEngine.clearTranscript()
    }

    fun requestRecordAudioPermission(context: Context) {
        val app = context.applicationContext
        setAppContext(app)
        if (voiceEngine.hasRecordAudioPermission(app)) {
            voiceEngine.onPermissionResult(app, true, state.value.selectedLanguageTag)
            return
        }
        state.update { current ->
            current.withVoiceCapture(current.voiceState.copy(status = VoiceCaptureStatus.PermissionRequired, permissionRequired = true))
        }
        if (!LaunchActivity.requestRecordAudioPermission(app)) {
            persona.spacepro.voice.VoicePermissionActivity.launch(app)
        }
    }

    fun onRecordAudioPermissionResult(context: Context, granted: Boolean) {
        val app = context.applicationContext
        setAppContext(app)
        if (!granted) {
            val inlineKey = state.value.activeDictationSessionKey
            if (inlineKey != null) {
                val restoreDraft = synchronized(dictationLock) {
                    dictationSendAfterStop = false
                    dictationHandedOffToIme = false
                    dictationBaseDraft
                }
                state.update { it.copy(activeDictationSessionKey = null, drafts = it.drafts + (inlineKey to restoreDraft)) }
            }
        }
        if (state.value.voiceState.status == VoiceCaptureStatus.PermissionRequired) {
            voiceEngine.onPermissionResult(app, granted, state.value.selectedLanguageTag)
        }
    }

    fun sendVoiceTranscript() {
        val transcript = state.value.voiceState.activeTranscript.trim()
        voiceEngine.cancel()
        if (transcript.isEmpty()) return
        voiceEngine.clearTranscript()
        val _ = onDispatchVoicePrompt(transcript)
    }

    fun interruptVoiceOrAssistant() {
        voiceEngine.cancel()
        val assistantKey = state.value.activeAssistantSession?.key ?: return
        onInterruptSession(assistantKey)
    }

    fun dispatchQuickVoicePrompt(prompt: String) {
        cancelVoiceListening()
        val _ = onDispatchVoicePrompt(prompt)
    }

    fun simulateInlineDictationForTest(sessionKey: SessionKey, baseDraft: String, voice: VoiceOrbState) {
        synchronized(dictationLock) {
            dictationBaseDraft = baseDraft
            dictationSendAfterStop = false
            dictationHandedOffToIme = false
        }
        state.update {
            it.copy(
                activeDictationSessionKey = sessionKey,
                drafts = it.drafts + (sessionKey to baseDraft),
            )
        }
        voiceEngine.seedListeningStateForTest(voice)
    }
}
