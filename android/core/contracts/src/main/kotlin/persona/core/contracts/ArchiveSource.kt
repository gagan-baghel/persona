package persona.core.contracts

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/**
 * Who or what last changed an Agent session's archive state (`archive_source`, docs/protocol/protocol.md).
 * Unknown [kind] or [action] values from newer hubs decode cleanly as raw strings and fall back safely at display time.
 */
@Serializable
data class ArchiveSource(
    @SerialName("kind") val kind: String = "",
    @SerialName("action") val action: String? = null,
    @SerialName("client") val client: String? = null,
    @SerialName("device") val device: String? = null,
    @SerialName("tool") val tool: String? = null,
    @SerialName("extension") val extension: String? = null,
    @SerialName("session_id") val sessionId: String? = null,
    @SerialName("todo_id") val todoId: String? = null,
    @SerialName("reason") val reason: String? = null,
) {
    /** Plain-language provenance description; unknown kinds safely degrade to "Not recorded" without leaking internal codes. */
    fun localizedLabel(): CoreText {
        val base = when (kind.trim()) {
            "user" -> when (action?.trim()) {
                "archive_close" -> CoreText.of(CoreText.Key.ArchiveSourceUserClose)
                "force_archive" -> CoreText.of(CoreText.Key.ArchiveSourceUserForce)
                else -> CoreText.of(CoreText.Key.ArchiveSourceUser)
            }
            "space_close" -> CoreText.of(CoreText.Key.ArchiveSourceSpaceClose)
            "assistant" -> CoreText.of(CoreText.Key.ArchiveSourceAssistant)
            "idle_api" -> {
                val ext = extension?.trim().orEmpty()
                if (ext.isNotEmpty()) return CoreText.of(CoreText.Key.ArchiveSourceIdleExtension, ext)
                CoreText.of(CoreText.Key.ArchiveSourceIdle)
            }
            "auto_closed" -> return CoreText.of(CoreText.Key.ArchiveSourceAutoClosed)
            "task_retired" -> return CoreText.of(CoreText.Key.ArchiveSourceTaskRetired)
            "auto_active" -> return CoreText.of(CoreText.Key.ArchiveSourceAutoActive)
            else -> return CoreText.of(CoreText.Key.ArchiveSourceNotRecorded)
        }
        val location = locationParts()
        return if (location.isEmpty() || kind.trim() == "assistant") base
        else CoreText.joined(" · ", listOf(base) + location)
    }

    private fun locationParts(): List<CoreText> {
        val parts = mutableListOf<CoreText>()
        val rawClient = client?.trim().orEmpty()
        if (rawClient.isNotEmpty()) {
            when (rawClient.lowercase()) {
                "web" -> parts += CoreText.of(CoreText.Key.ArchiveClientWeb)
                "ios", "ios-app" -> parts += CoreText.plain("iOS")
                "macos", "macos-app" -> parts += CoreText.plain("Mac")
                "watchos", "watchos-app" -> parts += CoreText.plain("Apple Watch")
                "visionos", "visionos-app" -> parts += CoreText.plain("visionOS")
                "android", "android-app" -> parts += CoreText.plain("Android")
                "harmony", "harmony-app" -> parts += CoreText.plain("HarmonyOS")
                else -> if ('_' !in rawClient) parts += CoreText.plain(rawClient)
            }
        }
        val rawDevice = device?.trim().orEmpty()
        if (rawDevice.isNotEmpty()) parts += CoreText.plain(rawDevice)
        return parts
    }
}

/** Localized provenance label for any archived Agent row (falls back to "Not recorded" when absent or unknown). */
fun ArchiveSource?.localizedArchiveLabel(): CoreText =
    this?.localizedLabel() ?: CoreText.of(CoreText.Key.ArchiveSourceNotRecorded)

/** Optional archive reason recorded on [ArchiveSource], or the session's read-only reason when archived. */
fun ArchiveSource?.archiveReason(readOnlyReason: String? = null, isArchived: Boolean = false): String? =
    this?.reason?.trim()?.takeIf { it.isNotEmpty() }
        ?: readOnlyReason?.trim()?.takeIf { isArchived && it.isNotEmpty() }
