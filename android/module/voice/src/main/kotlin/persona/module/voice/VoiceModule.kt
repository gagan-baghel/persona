package persona.module.voice

import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.res.stringResource
import androidx.navigation3.runtime.EntryProviderScope
import androidx.navigation3.runtime.NavKey
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import persona.core.designsystem.icons.PersonaIcons
import persona.core.moduleapi.AudioUse
import persona.core.moduleapi.ComposerStarterAction
import persona.core.moduleapi.ComposerStarterContribution
import persona.core.moduleapi.MenuSlot
import persona.core.moduleapi.ModuleHub
import persona.core.moduleapi.ModuleMenuAction
import persona.core.moduleapi.ModuleNavContext
import persona.core.moduleapi.ModuleRegistry
import persona.core.moduleapi.ModuleServices
import persona.core.moduleapi.ModuleUiContext
import persona.core.moduleapi.PersonaModule
import persona.core.moduleapi.StarterComposerContext
import persona.core.navigation.ModelPurposeRoute

/**
 * Full-duplex voice chat with the hub's voice extension, as a module (#13431, #13433; docs/android/android.md "Voice chat"):
 * the voice page ([VoiceRoute]) and "Voice chat" in the assistant's title menu while the hub runs a voice extension. A hub
 * that publishes module flags switches it with `module.voice` (ModuleRegistry.active); on others it stays on and its menu
 * item follows the running extension.
 */
object VoiceModule : PersonaModule {
    override val id = "voice"
    override val feature = ModuleRegistry.moduleFeature(id)

    /** A conversation holds the microphone and the speaker; the core's broker ranks it under a call. */
    override val audioUses = setOf(AudioUse.Conversation)

    override fun services(hub: ModuleHub): ModuleServices = VoiceServices(hub.identity, object : VoiceExtensions {
        // Like machine metrics: each call follows the live route with the pairing's pinned client and token.
        private fun api(): VoiceExtensions {
            if (!hub.isCurrent()) throw CancellationException("Pairing changed")
            val address = hub.address() ?: throw persona.core.hub.HubFailure(persona.core.hub.HubError.NoNetwork)
            return HttpVoiceExtensions(address, hub.token, hub.http, hub::isCurrent,
                legacy = { "extensions" !in hub.features.value })
        }
        override suspend fun voiceExtension() = api().voiceExtension()
        override suspend fun info(extensionId: String, manager: String?) = api().info(extensionId, manager)
        override suspend fun mainTarget(manager: String?) = api().mainTarget(manager)
        override suspend fun voices(extensionId: String, model: String?, manager: String?) = api().voices(extensionId, model, manager)
        override suspend fun models(extensionId: String, manager: String?) = api().models(extensionId, manager)
        override suspend fun modelChoice(extensionId: String, manager: String?) = api().modelChoice(extensionId, manager)
        override fun connect(extensionId: String, listener: VoiceSocketListener, manager: String?) = api().connect(extensionId, listener, manager)
        override fun connectAvatar(extensionId: String, callToken: String, listener: VoiceSocketListener, manager: String?) =
            api().connectAvatar(extensionId, callToken, listener, manager)
        override suspend fun avatarPoster(extensionId: String, version: String?, ifNoneMatch: String?, manager: String?) =
            api().avatarPoster(extensionId, version, ifNoneMatch, manager)
    })

    override fun navEntries(entries: EntryProviderScope<NavKey>, context: ModuleNavContext) {
        val services = context.services as? VoiceServices
        if (services == null) {
            // Demo mode: the page is there, saying why it cannot work.
            entries.entry<VoiceRoute> { context.unavailable(stringResource(R.string.voice_demo_unavailable)) }
        } else {
            entries.voiceEntries(context.navigator, services.extensions, services.identity, context.audioFocus,
                onModelConfiguration = { purpose, manager -> context.navigator.navigate(ModelPurposeRoute(purpose, manager)) })
        }
    }

    @Composable
    override fun menuActions(slot: MenuSlot, context: ModuleUiContext): List<ModuleMenuAction> {
        if (slot != MenuSlot.AssistantTitle) return emptyList()
        // Offered while the hub runs a voice extension: asked each time the surface shows while connected.
        val extension = rememberVoiceExtension((context.services as? VoiceServices)?.extensions, context.active)
            ?: return emptyList()
        val manager = extension.manager?.trim()?.takeIf { it.isNotEmpty() }
        return listOf(ModuleMenuAction("voice.chat", stringResource(R.string.voice_menu_chat), PersonaIcons.voiceChannel) {
            context.navigator.navigate(VoiceRoute(extension.id, extension.name, manager))
        })
    }

    @Composable
    override fun starterComposer(context: StarterComposerContext): ComposerStarterContribution? {
        val services = context.services as? VoiceServices ?: return null
        val extension = rememberStarterVoiceExtension(
            extensions = services.extensions,
            active = context.canStart,
            requiresProtocol2 = !context.startsMain,
        )
        val dialer = services.dialer
        val dialing by dialer.state.collectAsState()
        if (dialing != null) {
            val active = dialing!!
            return ComposerStarterContribution(
                action = null,
                banner = { VoiceDialingBar(dialing = active, onCancel = dialer::cancel) },
                holdComposer = true,
            )
        }
        if (extension == null || !context.canStart) return null
        val label = if (context.assistantName.isNotBlank()) {
            stringResource(R.string.voice_call_target, context.assistantName)
        } else {
            stringResource(R.string.voice_call)
        }
        return ComposerStarterContribution(
            action = ComposerStarterAction(
                id = "voice.starter.call",
                label = label,
                icon = PersonaIcons.voiceChannel,
                onClick = {
                    dialer.dial(
                        label = context.assistantName,
                        extension = extension,
                        openConversation = context.openConversation,
                        onConnect = { route -> context.navigator.navigate(route) },
                    )
                },
                testTag = "composer-voice-call",
                primary = true,
            ),
            banner = null,
            holdComposer = false,
        )
    }

    override fun debugPages(): Map<String, NavKey> =
        mapOf("voice" to VoiceRoute("voice", "语音"))  // i18n-ignore: debug launch arguments, developer-only

    override fun debugArguments(arguments: MutableMap<String, String>) {
        // "Voice chat" on an emulator without audio (-no-audio): silence up, nothing played, a made-up level for the orb.
        voiceDebugAudio(arguments.remove("debug.voiceAudio"))
    }
}

/** The voice module's part of one pairing: its hub's voice extensions, pairing identity, and starter dialer. */
internal class VoiceServices(val identity: String, val extensions: VoiceExtensions) : ModuleServices {
    private val dialerHolder = lazy {
        VoiceDialer(CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate))
    }
    val dialer: VoiceDialer get() = dialerHolder.value

    override fun close() {
        if (dialerHolder.isInitialized()) dialerHolder.value.close()
    }
}
