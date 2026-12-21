package persona.feature.settings

import android.content.ClipData
import android.content.ClipDescription
import android.content.ClipboardManager
import android.os.Build
import android.os.PersistableBundle
import android.widget.Toast
import androidx.compose.runtime.Composable
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import java.util.UUID
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import persona.core.contracts.generated.ExtensionCopyAction
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.R as DesignR

internal class ExtensionClipboard(private val scope: CoroutineScope) {
    private var expiry: Job? = null

    fun write(clipboard: ClipboardManager, action: ExtensionCopyAction): Boolean {
        val seconds = action.clearAfterSeconds?.takeIf { it in 5..300 }
        val marker = seconds?.let { UUID.randomUUID().toString() }
        val clip = ClipData.newPlainText(action.label ?: "Persona", action.text)
        clip.description.extras = PersistableBundle().apply {
            if (marker != null) putString(CopyId, marker)
            if (action.sensitive == true) {
                val key = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) ClipDescription.EXTRA_IS_SENSITIVE
                    else "android.content.extra.IS_SENSITIVE"
                putBoolean(key, true)
            }
        }
        try {
            clipboard.setPrimaryClip(clip)
        } catch (_: SecurityException) {
            return false
        }
        expiry?.cancel()
        expiry = seconds?.let {
            scope.launch {
                delay(it * 1_000L)
                try {
                    val current = clipboard.primaryClip ?: return@launch
                    if (current.description.extras?.getString(CopyId) == marker && current.itemCount == 1 &&
                        current.getItemAt(0).text?.toString() == action.text) clipboard.clearPrimaryClip()
                } catch (_: SecurityException) {
                    return@launch
                }
            }
        }
        return true
    }

    companion object {
        private const val CopyId = "persona.extension.copy_id"
        val shared = ExtensionClipboard(CoroutineScope(Dispatchers.Main.immediate))
    }
}

@Composable
internal fun extensionCopy(): (ExtensionCopyAction) -> Unit {
    val context = LocalContext.current
    val feedback = LocalAppFeedback.current
    val success = stringResource(DesignR.string.designsystem_copied)
    val failure = stringResource(R.string.settings_ext_copy_failed)
    return { action ->
        val clipboard = context.applicationContext.getSystemService(ClipboardManager::class.java)
        val copied = clipboard != null && ExtensionClipboard.shared.write(clipboard, action)
        val message = if (copied) action.toast?.takeIf { it.isNotBlank() } ?: success else failure
        if (feedback?.notice(message, if (copied) FeedbackStyle.Success else FeedbackStyle.Error) != true) {
            Toast.makeText(context, message, Toast.LENGTH_SHORT).show()
        }
    }
}
