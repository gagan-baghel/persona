package persona.module.voice

import android.view.Surface
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

/** What the voice page knows besides the conversation itself. */
internal data class VoicePageState(
    val setup: VoiceSetup = VoiceSetup.Loading,
    val models: VoiceModelOptions = VoiceModelOptions(),
    val voices: VoiceOptions? = null,
    val voicesError: String? = null,
    /** The voice picked on this phone for this extension, if any. */
    val voice: String? = null,
    /** The avatar display mode persisted on this phone (null until explicitly chosen; default depends on screen width). */
    val chosenAvatarMode: VoiceAvatarMode? = null,
) {
    /** The voice a conversation uses: the picked one while the extension still offers it; null is the extension's default. */
    val chosenVoice: String? get() = voice?.takeIf { picked -> voices == null || voices.voices.any { it.id == picked } }

    /** The voice the "Voice" sheet checks. */
    val checkedVoice: String? get() = chosenVoice ?: voices?.default

    /** The bar's subtitle: model · voice, each when known. */
    val subtitle: String? get() {
        val model = (setup as? VoiceSetup.Ready)?.model?.let { id -> models.models.firstOrNull { it.id == id }?.label ?: id }
        val voice = voices?.voices?.firstOrNull { it.id == checkedVoice }?.name?.takeIf { it.isNotBlank() }
        return listOfNotNull(model, voice).joinToString(" · ").ifEmpty { null }
    }
}

/**
 * The voice page without the screen: reads the model from the hub's model configuration, probes `/info` for protocol 2
 * (falling back to protocol 1 when `/info` is absent or reports < 2), reads the voices, keeps the picked voice and
 * avatar display mode, and runs one [VoiceSession] at a time. Picking another voice starts a new conversation; starting
 * again reads the model configuration again (it applies from the next conversation, docs/assistant/model-config.md).
 */
internal class VoicePage(
    private val extensions: VoiceExtensions,
    private val extensionId: String,
    private val prefs: VoicePrefs,
    private val scope: CoroutineScope,
    private val text: VoiceText,
    private val manager: String? = null,
    private val identity: String = "",
    private val defaultWide: Boolean = false,
    private val explicitTarget: VoiceTarget? = null,
    private val audio: () -> VoiceAudio,
) {
    private val mutable = MutableStateFlow(
        VoicePageState(
            voice = prefs.voice(extensionId, manager),
            chosenAvatarMode = prefs.avatarMode(),
        ),
    )
    val state: StateFlow<VoicePageState> = mutable.asStateFlow()
    private val current = MutableStateFlow<VoiceSession?>(null)

    /** The conversation running now or the last one; null while setting up. */
    val session: StateFlow<VoiceSession?> = current.asStateFlow()
    private var loading: Job? = null
    private var protocol = 1
    private var target: VoiceTarget? = null
    private var pageVisible = true
    private var deviceVideoAllowed = true
    private var avatarSurface: Surface? = null

    /** Reads the model configuration, protocol capabilities and voices, then starts a conversation. */
    fun begin() {
        loading?.cancel()
        current.value?.stop()
        current.value = null
        mutable.update { it.copy(setup = VoiceSetup.Loading) }
        loading = scope.launch {
            val setup = try {
                prepare()
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                VoiceSetup.Failed(loadFailure(error, text))
            }
            mutable.update { it.copy(setup = setup) }
            if (setup !is VoiceSetup.Ready) return@launch
            loadVoices(setup.model)
            talk(setup.model)
        }
    }

    private suspend fun prepare(): VoiceSetup = coroutineScope {
        val models = async { extensions.models(extensionId, manager) }
        val choice = async { extensions.modelChoice(extensionId, manager) }
        val infoDeferred = async {
            try {
                extensions.info(extensionId, manager)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                null
            }
        }
        val catalog = models.await()
        mutable.update { it.copy(models = catalog) }
        val resolved = resolveVoiceModel(choice.await(), catalog, text)
        val info = infoDeferred.await()
        if (resolved is VoiceSetup.Ready && info != null && info.protocol >= 2) {
            val bound = explicitTarget ?: try {
                extensions.mainTarget(manager)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                null
            }
            if (bound != null) {
                protocol = 2
                target = bound
            } else {
                protocol = 1
                target = null
            }
        } else {
            protocol = 1
            target = null
        }
        resolved
    }

    /** A voice list that cannot be read does not stop the conversation: the picked voice (or the default) is used. */
    private suspend fun loadVoices(model: String?) {
        try {
            val voices = extensions.voices(extensionId, model, manager)
            mutable.update { it.copy(voices = voices, voicesError = null) }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            mutable.update { it.copy(voices = null, voicesError = voicesFailure(error, text)) }
        }
    }

    private fun talk(model: String?, muted: Boolean = false) {
        val useProtocol2 = protocol >= 2 && target != null
        val mode = state.value.chosenAvatarMode ?: VoiceAvatarMode.defaultFor(defaultWide)
        val cacheKey = buildString {
            append(identity)
            append('/')
            append(VoicePrefs.key(extensionId, manager))
        }
        val session = VoiceSession(
            extensions = extensions,
            extensionId = extensionId,
            voice = state.value.chosenVoice,
            model = model,
            audio = audio(),
            text = text,
            manager = manager,
            protocol = if (useProtocol2) 2 else 1,
            target = if (useProtocol2) target else null,
            avatarOffer = if (useProtocol2) VoiceAvatarOffer() else null,
            initialAvatarMode = mode,
            initialPageVisible = pageVisible,
            initialDeviceVideoAllowed = deviceVideoAllowed,
            posterCacheKey = cacheKey,
            externalScope = scope,
        )
        if (muted) session.setMuted(true)
        avatarSurface?.let { session.attachAvatarSurface(it) }
        current.value = session
        session.start()
    }

    /** Picks [voice] for this extension on this phone; a conversation with another voice starts again with it. */
    fun pickVoice(voice: String) {
        val before = state.value
        if (voice != before.voice) {
            prefs.setVoice(extensionId, voice, manager)
            mutable.update { it.copy(voice = voice) }
        }
        if (voice == before.checkedVoice) return // the voice it already speaks with
        val setup = before.setup as? VoiceSetup.Ready ?: return
        val previous = current.value ?: return // still setting up: it starts with the new voice
        val call = previous.state.value
        previous.stop()
        talk(setup.model, muted = call.phase != VoiceState.Phase.Ended && call.muted)
    }

    /** Selects the avatar presentation mode (`Full` / `Side` / `Voice`) and persists it on this phone. */
    fun setAvatarMode(mode: VoiceAvatarMode) {
        prefs.setAvatarMode(mode)
        mutable.update { it.copy(chosenAvatarMode = mode) }
        current.value?.setAvatarMode(mode)
    }

    /** Updates page visibility and device video eligibility (battery saver / reduced motion). */
    fun setAvatarVisibility(pageVisible: Boolean = this.pageVisible, deviceVideoAllowed: Boolean = this.deviceVideoAllowed) {
        this.pageVisible = pageVisible
        this.deviceVideoAllowed = deviceVideoAllowed
        current.value?.setAvatarVisibility(pageVisible = pageVisible, deviceVideoAllowed = deviceVideoAllowed)
    }

    /** Attaches or detaches the avatar video rendering [Surface]. */
    fun attachAvatarSurface(surface: Surface?) {
        avatarSurface = surface
        current.value?.attachAvatarSurface(surface)
    }

    /** The app left the foreground: sends `avatar_view: false` and ends the conversation (no background recording). */
    fun pause() {
        val wasLoading = loading?.isActive == true
        loading?.cancel()
        pageVisible = false
        current.value?.setAvatarVisibility(pageVisible = false, deviceVideoAllowed = deviceVideoAllowed)
        current.value?.stop()
        if (wasLoading) mutable.update { it.copy(setup = VoiceSetup.Stopped) }
    }

    /** The page is gone. */
    fun close() {
        loading?.cancel()
        pageVisible = false
        current.value?.setAvatarVisibility(pageVisible = false, deviceVideoAllowed = deviceVideoAllowed)
        current.value?.stop()
        avatarSurface = null
    }
}
