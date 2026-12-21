package persona.module.voice

import persona.core.contracts.JsonCodec
import persona.core.contracts.api.AssistantManagerChoice
import java.io.File
import java.io.IOException
import java.nio.file.Files
import java.nio.file.StandardCopyOption
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull

/**
 * The voice picked on this phone for each voice extension, kept with the pairing: one small file in the pairing's
 * own directory (`hub-data/<pairing>/voice.json`), erased with it when the phone is unpaired or paired again. The
 * default manager's copy keeps its plain `<extension>` key so previously saved choices are still read; another
 * manager's copy is keyed under `<extension>@<manager>`. The model is not here: it belongs to the hub's model
 * configuration (docs/assistant/model-config.md).
 */
internal class VoicePrefs(
    private val file: File,
    private val defaultManager: () -> String? = { AssistantManagerChoice.current.value.defaultId },
) {
    @Synchronized
    fun voice(extension: String, manager: String? = null): String? = read()[key(extension, manager, defaultManager())]

    /** Device-local avatar display mode (`Full` / `Side` / `Voice`); null when not explicitly chosen yet. */
    @Synchronized
    fun avatarMode(): VoiceAvatarMode? = VoiceAvatarMode.fromWire(read()[AvatarModeKey])

    /** Persists [mode] in the same pairing-scoped preferences file while its directory exists. */
    @Synchronized
    fun setAvatarMode(mode: VoiceAvatarMode) {
        write(read() + (AvatarModeKey to mode.wireValue))
    }

    /** Writes only while the pairing's directory exists: never recreates a pairing that was just erased. */
    @Synchronized
    fun setVoice(extension: String, voice: String, manager: String? = null) {
        write(read() + (key(extension, manager, defaultManager()) to voice))
    }

    private fun write(entries: Map<String, String>) {
        val directory = file.parentFile ?: return
        if (!directory.isDirectory) return
        val text = JsonObject(entries.mapValues { JsonPrimitive(it.value) }).toString()
        val temporary = File(directory, "${file.name}.tmp")
        try {
            temporary.writeText(text)
            Files.move(temporary.toPath(), file.toPath(), StandardCopyOption.REPLACE_EXISTING, StandardCopyOption.ATOMIC_MOVE)
        } catch (_: IOException) {
            temporary.delete()
        }
    }

    private fun read(): Map<String, String> = runCatching {
        if (!file.isFile) return emptyMap()
        val json = JsonCodec.parseToJsonElement(file.readText()) as? JsonObject ?: return emptyMap()
        json.mapNotNull { (key, value) -> (value as? JsonPrimitive)?.contentOrNull?.takeIf { it.isNotBlank() }?.let { key to it } }.toMap()
    }.getOrDefault(emptyMap())

    companion object {
        private const val AvatarModeKey = "__avatar_mode__"

        /** The file of the pairing [identity] (its scope path, `<hub>/<generation>`) under the app's [filesDir]. */
        fun of(
            filesDir: File,
            identity: String,
            defaultManager: () -> String? = { AssistantManagerChoice.current.value.defaultId },
        ) = VoicePrefs(File(filesDir, "hub-data/$identity/voice.json"), defaultManager)

        /**
         * Per-extension preference key: keeps [extension] unchanged for the default manager (or an unstamped hub) so
         * saved preferences remain compatible, and scopes another manager's copy as `<extension>@<manager>`.
         */
        fun key(
            extension: String,
            manager: String? = null,
            defaultManagerId: String? = AssistantManagerChoice.current.value.defaultId,
        ): String {
            val owner = voiceManagerHeader(manager, defaultManagerId)
            return if (owner == null) extension else "$extension@$owner"
        }
    }
}
