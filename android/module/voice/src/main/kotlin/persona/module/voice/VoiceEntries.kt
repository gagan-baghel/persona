package persona.module.voice

import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.navigation3.runtime.EntryProviderScope
import androidx.navigation3.runtime.NavKey
import persona.core.contracts.api.HubExtension
import persona.core.moduleapi.AudioFocus
import persona.core.navigation.Navigator
import kotlinx.coroutines.CancellationException

/**
 * Registers the voice page ([VoiceRoute]) on the paired hub's [extensions]. [identity] is the pairing's (its scope path):
 * the picked voices are kept with it. [onModelConfiguration] opens the model configuration of one purpose, given its
 * id (`plugin.<extension id>`, [voicePurposeId]) and the extension's manager (null for an unstamped hub); without it
 * the page offers no way there and only says why the model cannot be used. [audioFocus] is the core's audio broker as
 * the module sees it: the conversation asks it for the audio.
 */
fun EntryProviderScope<NavKey>.voiceEntries(
    navigator: Navigator,
    extensions: VoiceExtensions,
    identity: String,
    audioFocus: AudioFocus,
    onModelConfiguration: ((String, String?) -> Unit)? = null,
) {
    entry<VoiceRoute> { route ->
        // A new pairing, another manager's copy, or another explicit target is a new page: nothing carries over.
        key(extensions, identity, route.extensionId, route.manager, route.targetMachineId, route.targetSessionId) {
            VoiceScreen(route, navigator, extensions, identity, audioFocus, onModelConfiguration)
        }
    }
}

/** The model configuration purpose of a voice extension (docs/assistant/model-config.md): `extension.<extension id>`. */
fun voicePurposeId(extensionId: String): String = "plugin.$extensionId"

/**
 * The hub's running voice extension, for an entry to the voice page: read once each time [active] turns true (and again
 * when the pairing changes, a new [extensions]); null without one, on a hub without extensions, or when it cannot be read.
 */
@Composable
fun rememberVoiceExtension(extensions: VoiceExtensions?, active: Boolean): HubExtension? {
    var extension by remember(extensions) { mutableStateOf<HubExtension?>(null) }
    LaunchedEffect(extensions, active) {
        if (extensions == null || !active) return@LaunchedEffect
        extension = try {
            extensions.voiceExtension()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            null
        }
    }
    return extension
}

/**
 * Probes whether this device can place a call from the new-chat composer (docs/assistant/voice.md §6.14):
 * requires a running voice extension whose `/info` endpoint does not refuse this device (HTTP 403), and when
 * [requiresProtocol2] is true (a new side conversation rather than the main conversation) requires protocol >= 2.
 */
internal suspend fun probeStarterVoiceExtension(
    extensions: VoiceExtensions,
    requiresProtocol2: Boolean,
): HubExtension? {
    val extension = try {
        extensions.voiceExtension()
    } catch (cancelled: CancellationException) {
        throw cancelled
    } catch (_: Exception) {
        return null
    } ?: return null
    val manager = extension.manager?.trim()?.takeIf(String::isNotEmpty)
    val info = try {
        extensions.info(extension.id, manager)
    } catch (cancelled: CancellationException) {
        throw cancelled
    } catch (_: Exception) {
        // Covers HTTP 403 on answer-only devices as well as transient transport failures.
        return null
    }
    if (requiresProtocol2 && (info == null || info.protocol < 2)) return null
    return extension
}

@Composable
internal fun rememberStarterVoiceExtension(
    extensions: VoiceExtensions?,
    active: Boolean,
    requiresProtocol2: Boolean,
): HubExtension? {
    var extension by remember(extensions, requiresProtocol2) { mutableStateOf<HubExtension?>(null) }
    LaunchedEffect(extensions, active, requiresProtocol2) {
        if (extensions == null || !active) return@LaunchedEffect
        extension = probeStarterVoiceExtension(extensions, requiresProtocol2)
    }
    return extension
}
