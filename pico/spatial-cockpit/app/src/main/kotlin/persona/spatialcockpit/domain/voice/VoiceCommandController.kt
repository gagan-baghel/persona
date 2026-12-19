package persona.spatialcockpit.domain.voice

import android.Manifest
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Bundle
import android.speech.RecognitionListener
import android.speech.RecognizerIntent
import android.speech.SpeechRecognizer
import androidx.core.content.ContextCompat
import java.util.Locale
import persona.spatialcockpit.domain.text.TextKey
import persona.spatialcockpit.domain.text.UiText
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow

data class VoiceCaptureState(
    val isListening: Boolean = false,
    val targetAgentId: String? = null,
    val partialTranscript: String = "",
    val lastResultTranscript: String = "",
    val statusHint: UiText = UiText.of(TextKey.VOICE_IDLE)
)

class VoiceCommandController {
    private val _state = MutableStateFlow(VoiceCaptureState())
    val state: StateFlow<VoiceCaptureState> = _state.asStateFlow()

    private var speechRecognizer: SpeechRecognizer? = null

    fun startListening(
        context: Context,
        targetAgentId: String?,
        onFinalTranscript: (agentId: String?, transcript: String) -> Unit
    ) {
        val hasMicPerm = ContextCompat.checkSelfPermission(
            context,
            Manifest.permission.RECORD_AUDIO
        ) == PackageManager.PERMISSION_GRANTED
        val recognizerAvailable = runCatching {
            SpeechRecognizer.isRecognitionAvailable(context)
        }.getOrDefault(false)

        if (!hasMicPerm || !recognizerAvailable) {
            _state.value = VoiceCaptureState(
                isListening = false,
                targetAgentId = targetAgentId,
                statusHint = if (!hasMicPerm) {
                    UiText.of(TextKey.VOICE_NO_PERMISSION)
                } else {
                    UiText.of(TextKey.VOICE_NO_RECOGNIZER)
                }
            )
            return
        }

        stopListening()
        runCatching {
            val recognizer = SpeechRecognizer.createSpeechRecognizer(context)
            speechRecognizer = recognizer
            recognizer.setRecognitionListener(object : RecognitionListener {
                override fun onReadyForSpeech(params: Bundle?) {
                    _state.value = _state.value.copy(
                        isListening = true,
                        targetAgentId = targetAgentId,
                        partialTranscript = "",
                        statusHint = UiText.of(TextKey.VOICE_LISTENING)
                    )
                }

                override fun onBeginningOfSpeech() = Unit
                override fun onRmsChanged(rmsdB: Float) = Unit
                override fun onBufferReceived(buffer: ByteArray?) = Unit

                override fun onEndOfSpeech() {
                    _state.value = _state.value.copy(
                        isListening = false,
                        statusHint = UiText.of(TextKey.VOICE_PROCESSING)
                    )
                }

                override fun onError(error: Int) {
                    _state.value = _state.value.copy(
                        isListening = false,
                        statusHint = UiText.of(TextKey.VOICE_ERROR, error)
                    )
                }

                override fun onResults(results: Bundle?) {
                    val matches = results?.getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION)
                    val top = matches?.firstOrNull()?.trim().orEmpty()
                    _state.value = _state.value.copy(
                        isListening = false,
                        lastResultTranscript = top,
                        statusHint = if (top.isNotEmpty()) UiText.of(TextKey.VOICE_RECOGNIZED, top) else UiText.of(TextKey.VOICE_NOTHING_HEARD)
                    )
                    if (top.isNotEmpty()) {
                        onFinalTranscript(targetAgentId, top)
                    }
                }

                override fun onPartialResults(partialResults: Bundle?) {
                    val partial = partialResults
                        ?.getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION)
                        ?.firstOrNull()
                        .orEmpty()
                    if (partial.isNotEmpty()) {
                        _state.value = _state.value.copy(partialTranscript = partial)
                    }
                }

                override fun onEvent(eventType: Int, params: Bundle?) = Unit
            })

            val intent = Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH).apply {
                putExtra(
                    RecognizerIntent.EXTRA_LANGUAGE_MODEL,
                    RecognizerIntent.LANGUAGE_MODEL_FREE_FORM
                )
                // Recognize in the language the person uses the headset in, not a fixed one.
                putExtra(RecognizerIntent.EXTRA_LANGUAGE, Locale.getDefault().toLanguageTag())
                putExtra(RecognizerIntent.EXTRA_PARTIAL_RESULTS, true)
            }
            recognizer.startListening(intent)
        }.onFailure { err ->
            _state.value = _state.value.copy(
                isListening = false,
                statusHint = UiText.of(TextKey.VOICE_UNAVAILABLE)
            )
        }
    }

    fun injectSimulatedVoice(
        targetAgentId: String?,
        transcript: String,
        onFinalTranscript: (agentId: String?, transcript: String) -> Unit
    ) {
        _state.value = VoiceCaptureState(
            isListening = false,
            targetAgentId = targetAgentId,
            partialTranscript = "",
            lastResultTranscript = transcript,
            statusHint = UiText.of(TextKey.VOICE_INJECTED, transcript)
        )
        onFinalTranscript(targetAgentId, transcript)
    }

    /** The microphone was just allowed: the "microphone is off" hint from the last attempt no longer applies. */
    fun onMicrophoneAllowed() {
        if ((_state.value.statusHint as? UiText.Res)?.key == TextKey.VOICE_NO_PERMISSION) {
            _state.value = _state.value.copy(statusHint = UiText.of(TextKey.VOICE_IDLE))
        }
    }

    fun stopListening() {
        runCatching {
            speechRecognizer?.stopListening()
            speechRecognizer?.destroy()
        }
        speechRecognizer = null
        if (_state.value.isListening) {
            _state.value = _state.value.copy(isListening = false, statusHint = UiText.of(TextKey.VOICE_STOPPED))
        }
    }
}
