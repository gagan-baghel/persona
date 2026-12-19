package persona.module.voice

import kotlinx.serialization.Serializable
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.HubExtension
import persona.core.contracts.api.MachineMetricsApi
import persona.core.contracts.api.ManagerRoster

/** A running voice extension: the one the voice page talks to (`kind == "voice"`, docs/extensions/extensions.md "Voice"). */
val HubExtension.isRunningVoice: Boolean get() = kind == "voice" && status == "running"

/**
 * The `X-Persona-Manager` header value for a voice extension stamped [manager] (docs/protocol/protocol.md
 * "Per-manager routing"; docs/assistant/voice.md §3.1): null when [manager] is absent or blank (a hub from before
 * managers) or matches [defaultManagerId] (the roster's default, or [ManagerRoster.ASSISTANT_MANAGER] until the
 * roster is read).
 */
internal fun voiceManagerHeader(
    manager: String?,
    defaultManagerId: String? = AssistantManagerChoice.current.value.defaultId,
): String? {
    val owner = manager?.trim()?.takeIf { it.isNotEmpty() } ?: return null
    val default = defaultManagerId?.trim()?.takeIf { it.isNotEmpty() } ?: ManagerRoster.ASSISTANT_MANAGER
    return owner.takeIf { it != default }
}

/** A voice (timbre) a voice extension offers for one model (`GET /api/v1/extensions/{id}/voices?model=`). */
@Serializable
data class VoiceOption(
    val id: String = "",
    val name: String = "",
    /** `female`, `male` or absent. */
    val gender: String? = null,
    /** Language codes: `zh`, `en`… */
    val languages: List<String> = emptyList(),
)

@Serializable
data class VoiceOptions(val voices: List<VoiceOption> = emptyList(), val default: String? = null)

/** A realtime model a voice extension offers (`GET /api/v1/extensions/{id}/models`). */
@Serializable
data class VoiceModelOption(val id: String = "", val name: String? = null) {
    val label: String get() = name?.takeIf { it.isNotBlank() } ?: id
}

@Serializable
data class VoiceModelOptions(val models: List<VoiceModelOption> = emptyList(), val default: String? = null)

/**
 * What the hub's model configuration says for a voice extension (the purpose `plugin.<id>`, docs/assistant/model-config.md): the
 * effective model, if one is set, and the purpose's status when it is not usable as it stands (the hub's "unverified" status is usable).
 */
data class VoiceModelChoice(val model: String? = null, val status: String? = null)

/** Capabilities reported by `GET /api/v1/extensions/{id}/info` (docs/assistant/voice.md §3.1). */
data class VoiceExtensionInfo(val protocol: Int = 1, val features: Set<String> = emptySet())

/** Conversation target bound on a protocol 2 call (`start.target`, docs/assistant/voice.md §3.2). */
data class VoiceTarget(val machineId: String, val sessionId: String)

/**
 * The paired hub's voice extensions, on its current route with its pinned client and token. Bound to one pairing like
 * [MachineMetricsApi]; calls after the pairing or the route changed fail with a cancellation.
 */
interface VoiceExtensions {
    /** The first running voice extension, or null: a hub without extensions (404) or without a running voice one. */
    suspend fun voiceExtension(): HubExtension?

    /** Protocol version and features (`GET /api/v1/extensions/{id}/info`); null on 404 (protocol 1 extension). */
    suspend fun info(extensionId: String, manager: String? = null): VoiceExtensionInfo? = null

    /** The assistant's main conversation target (`GET /api/v1/assistant`) on [manager]; null if unavailable. */
    suspend fun mainTarget(manager: String? = null): VoiceTarget? = null

    /** The voices of [model] (null: the extension's default model) on [manager] (null: default manager). */
    suspend fun voices(extensionId: String, model: String?, manager: String? = null): VoiceOptions

    /** The models the extension offers on [manager]; an extension from before models could be picked (404) has only its own: empty. */
    suspend fun models(extensionId: String, manager: String? = null): VoiceModelOptions

    /**
     * The model configuration of `plugin.<extensionId>` on [manager]; null on an older hub without model configuration (404). Any
     * other failure is thrown: a newer hub that cannot be read is not the same as one without configuration.
     */
    suspend fun modelChoice(extensionId: String, manager: String? = null): VoiceModelChoice?

    /**
     * Opens the extension's socket (`/api/v1/extensions/{id}/ws`) on [manager]. The listener is called on a transport thread; closing
     * the socket ends the conversation.
     */
    fun connect(extensionId: String, listener: VoiceSocketListener, manager: String? = null): VoiceSocket

    /**
     * Opens the avatar video socket (`/api/v1/extensions/{id}/avatar/ws?call=<callToken>`) on [manager] with the same
     * credentials and `X-Persona-Manager` routing as `/ws` (docs/assistant/voice.md §5.13).
     */
    fun connectAvatar(
        extensionId: String,
        callToken: String,
        listener: VoiceSocketListener,
        manager: String? = null,
    ): VoiceSocket = throw UnsupportedOperationException("Avatar video socket not supported")

    /**
     * Fetches the avatar poster (`GET /api/v1/extensions/{id}/avatar/poster`) with optional `If-None-Match` and
     * `X-Persona-Manager` routing (docs/assistant/voice.md §5.13 "Poster").
     */
    suspend fun avatarPoster(
        extensionId: String,
        version: String? = null,
        ifNoneMatch: String? = null,
        manager: String? = null,
    ): AvatarPosterFetchResult = AvatarPosterFetchResult.None
}

/** One open voice conversation's socket: JSON text frames and PCM16 binary frames (docs/extensions/extensions.md "Voice"). */
interface VoiceSocket {
    fun send(text: String): Boolean
    fun send(bytes: ByteArray, offset: Int = 0, length: Int = bytes.size): Boolean
    fun close(code: Int = 1000, reason: String? = null)
}

interface VoiceSocketListener {
    fun onOpen()
    fun onText(text: String)
    fun onBinary(bytes: ByteArray)
    /** The extension or the hub closed the socket; 1001 is an extension restarting (a deploy). */
    fun onClosed(code: Int, reason: String)
    /** The socket failed or was refused; [status] is the HTTP status of a refused upgrade (404: no such extension). */
    fun onFailure(error: Throwable, status: Int?)
}
