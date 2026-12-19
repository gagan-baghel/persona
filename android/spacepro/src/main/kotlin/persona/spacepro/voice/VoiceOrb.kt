package persona.spacepro.voice

import persona.spacepro.i18n.SpatialLocale

/** What the voice orb is doing. */
sealed interface VoiceOrbState {
    data object Idle : VoiceOrbState
    data object Starting : VoiceOrbState
    data class Listening(val partial: String = "") : VoiceOrbState
    data class Dispatching(val text: String) : VoiceOrbState
    data class Unavailable(val reason: Reason) : VoiceOrbState
    data class Error(val code: Int) : VoiceOrbState

    enum class Reason { Recognizer, Permission, NotConnected }

    /** Recognizer running (or about to): the orb shows its listening look and the button reads Stop. */
    val isListening: Boolean get() = this is Starting || this is Listening
}

sealed interface VoiceOrbEvent {
    data object Tapped : VoiceOrbEvent
    data object Ready : VoiceOrbEvent
    data class Partial(val text: String) : VoiceOrbEvent
    data class Final(val text: String) : VoiceOrbEvent
    data class Failed(val code: Int) : VoiceOrbEvent
    data object RecognizerUnavailable : VoiceOrbEvent
    data object PermissionDenied : VoiceOrbEvent
    data object Dispatched : VoiceOrbEvent

    /** There was no Assistant conversation to send the transcript or quick prompt to. */
    data object NotConnected : VoiceOrbEvent
    data object Cancelled : VoiceOrbEvent
}

sealed interface VoiceEffect {
    data class StartRecognizer(val languageTag: String) : VoiceEffect
    data object StopRecognizer : VoiceEffect
    data class SendPrompt(val text: String) : VoiceEffect
}

/**
 * The voice orb as a pure state machine: tap to listen, partial results while speaking, the final transcript is sent
 * to the Assistant like a typed message. Every failure (no speech service on the headset, microphone refused,
 * recognizer error) lands in a state the orb can explain instead of a silent toggle.
 */
object VoiceOrbReducer {
    fun reduce(state: VoiceOrbState, event: VoiceOrbEvent, languageTag: String): Pair<VoiceOrbState, VoiceEffect?> =
        when (event) {
            VoiceOrbEvent.Tapped -> when (state) {
                VoiceOrbState.Starting, is VoiceOrbState.Listening -> VoiceOrbState.Idle to VoiceEffect.StopRecognizer
                is VoiceOrbState.Dispatching -> state to null
                else -> VoiceOrbState.Starting to VoiceEffect.StartRecognizer(languageTag)
            }
            VoiceOrbEvent.Ready ->
                if (state == VoiceOrbState.Starting) VoiceOrbState.Listening() to null else state to null
            is VoiceOrbEvent.Partial ->
                if (state.isListening) VoiceOrbState.Listening(event.text.trim()) to null else state to null
            is VoiceOrbEvent.Final -> {
                val text = event.text.trim()
                when {
                    !state.isListening -> state to null
                    text.isEmpty() -> VoiceOrbState.Idle to null
                    else -> VoiceOrbState.Dispatching(text) to VoiceEffect.SendPrompt(text)
                }
            }
            is VoiceOrbEvent.Failed ->
                if (state.isListening) VoiceOrbState.Error(event.code) to null else state to null
            VoiceOrbEvent.RecognizerUnavailable -> VoiceOrbState.Unavailable(VoiceOrbState.Reason.Recognizer) to null
            VoiceOrbEvent.PermissionDenied -> VoiceOrbState.Unavailable(VoiceOrbState.Reason.Permission) to null
            VoiceOrbEvent.NotConnected -> VoiceOrbState.Unavailable(VoiceOrbState.Reason.NotConnected) to null
            VoiceOrbEvent.Dispatched ->
                if (state is VoiceOrbState.Dispatching) VoiceOrbState.Idle to null else state to null
            VoiceOrbEvent.Cancelled ->
                if (state.isListening) VoiceOrbState.Idle to VoiceEffect.StopRecognizer else VoiceOrbState.Idle to null
        }

    /** BCP-47 tag for the recognizer from the app's language choice (empty = follow the system's first language). */
    fun recognizerLanguageTag(selectedTag: String, systemTag: String?): String =
        when (SpatialLocale.resolveEffectiveTag(selectedTag, systemTag)) {
            SpatialLocale.ZH_HANS -> "zh-CN"
            SpatialLocale.JA -> "ja-JP"
            else -> "en-US"
        }
}
