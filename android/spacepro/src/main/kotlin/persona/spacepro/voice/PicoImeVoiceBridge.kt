package persona.spacepro.voice

import android.content.Context
import android.content.Intent
import android.view.View
import android.view.inputmethod.InputMethodManager

/** Outcome of attempting to trigger the headset's active system IME voice input. */
enum class ImeVoiceTriggerOutcome {
    PicoVoiceBroadcastSent,
    SoftInputShown,
    InputMethodPickerShown,
    Unavailable,
}

/** Lightweight bridge to the headset's active system IME voice input when no Hub/OS speech recognizer is active. */
object PicoImeVoiceBridge {
    const val PICO_IME_PACKAGE = "com.bytedance.pico.inputmethod"
    const val ACTION_PICO_START_VOICE_INPUT = "com.bytedance.pico.action.START_VOICE_INPUT"

    fun buildPicoVoiceIntent(action: String): Intent =
        Intent(action).setPackage(PICO_IME_PACKAGE)

    fun triggerVoiceInput(context: Context, targetView: View? = null): ImeVoiceTriggerOutcome {
        val imm = runCatching {
            context.getSystemService(Context.INPUT_METHOD_SERVICE) as? InputMethodManager
        }.getOrNull()

        var showedSoftInput = false
        if (imm != null && targetView != null) {
            showedSoftInput = runCatching {
                targetView.requestFocus()
                imm.showSoftInput(targetView, 0)
            }.getOrDefault(false)
        }

        val picoEnabled = imm != null && runCatching {
            imm.enabledInputMethodList.any { it.packageName == PICO_IME_PACKAGE }
        }.getOrDefault(false)

        if (picoEnabled) {
            val sent = runCatching {
                context.sendBroadcast(buildPicoVoiceIntent(ACTION_PICO_START_VOICE_INPUT))
                true
            }.getOrDefault(false)
            if (sent) return ImeVoiceTriggerOutcome.PicoVoiceBroadcastSent
        }
        if (showedSoftInput) return ImeVoiceTriggerOutcome.SoftInputShown
        if (imm != null && runCatching { imm.showInputMethodPicker(); true }.getOrDefault(false)) {
            return ImeVoiceTriggerOutcome.InputMethodPickerShown
        }
        return ImeVoiceTriggerOutcome.Unavailable
    }
}
