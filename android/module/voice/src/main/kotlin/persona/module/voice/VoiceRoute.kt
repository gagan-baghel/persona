package persona.module.voice

import androidx.navigation3.runtime.NavKey
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/**
 * Voice chat with the hub's voice extension [extensionId] (docs/extensions/extensions.md "Voice"); [title] is the extension's name, if
 * known, and [manager] is the manager running the extension from the merged extension list (null for the default manager or an older hub).
 * It moved here from core:navigation with the module (#13433). Navigation 3 saves routes by JVM class name, not by
 * this serial name, so a stack saved under the old class name is not restored: the shell's restorable back stack drops
 * that entry (rememberRestorableNavBackStack) instead of crashing.
 */
@Serializable @SerialName("persona.core.navigation.VoiceRoute")
data class VoiceRoute(
    val extensionId: String,
    val title: String = "",
    val manager: String? = null,
    /** Explicit protocol 2 conversation target (`machine_id` / `session_id`); null binds the main conversation. */
    val targetMachineId: String? = null,
    val targetSessionId: String? = null,
) : NavKey {
    internal val explicitTarget: VoiceTarget?
        get() {
            val mid = targetMachineId?.trim()?.takeIf(String::isNotEmpty) ?: return null
            val sid = targetSessionId?.trim()?.takeIf(String::isNotEmpty) ?: return null
            return VoiceTarget(machineId = mid, sessionId = sid)
        }
}
