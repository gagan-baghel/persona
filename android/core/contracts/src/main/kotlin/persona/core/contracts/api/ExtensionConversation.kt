package persona.core.contracts.api

import persona.core.contracts.SessionKey
import persona.core.contracts.generated.ExtensionConversationIntent
import persona.core.contracts.generated.ExtensionWorkspacePresentation

/** Local identity of a full extension page. The pairing generation never crosses the extension wire. */
data class ExtensionConversationOrigin(
    val account: String,
    val manager: String,
    val extension: String,
    val ui: String,
) {
    internal fun valid() = account.isNotBlank() && manager.isNotBlank() &&
        pageId.matches(extension) && pageId.matches(ui)

    private companion object {
        val pageId = Regex("[a-z0-9][a-z0-9_-]{0,31}")
    }
}

/** The presentation owns the UI. A prompt is only a suggestion for an editable draft. */
interface ExtensionConversationHost {
    val presentations: Set<ExtensionWorkspacePresentation>
    fun available(origin: ExtensionConversationOrigin): Boolean
    fun open(visit: ExtensionConversationVisit): Boolean
    fun close(visit: ExtensionConversationVisit)

    /** Independently verify this object's current binding. Only a bound session can be opened. */
    suspend fun verifiedSession(visit: ExtensionConversationVisit): SessionKey? = null
}

interface ExtensionConversationVisit {
    val origin: ExtensionConversationOrigin
    val intent: ExtensionConversationIntent
    var draft: String
    fun isCurrent(): Boolean
    fun dismiss()
    /** Explicit user action. The caller cannot supply a destination or send a message. */
    suspend fun openBoundSession(): Boolean
}

/** Both transports ask the live page at request time. No host, no opt-in. */
class ExtensionConversationAccess(
    val origin: ExtensionConversationOrigin,
    val host: ExtensionConversationHost,
    private val current: () -> Boolean,
) {
    fun presentations(extension: String, ui: String): List<String>? {
        if (origin.extension != extension || origin.ui != ui || !origin.valid() || !current() || !host.available(origin)) return null
        return host.presentations.filter { it in ExtensionWorkspacePresentation.ALL }.map { it.raw }.ifEmpty { null }
    }
}
