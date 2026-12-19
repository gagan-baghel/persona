package persona.feature.settings

import kotlinx.coroutines.CancellationException
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ExtensionAuth
import persona.core.contracts.api.ExtensionConversationAccess
import persona.core.contracts.api.ExtensionConversationHost
import persona.core.contracts.api.ExtensionConversationOrigin
import persona.core.contracts.api.ExtensionConversationVisit
import persona.core.contracts.generated.ExtensionConversationIntent

/** One full page on the main thread. Only its most recent action may start a visit. */
class ExtensionConversationPage(
    val origin: ExtensionConversationOrigin,
    private val host: ExtensionConversationHost,
    ownerCurrent: () -> Boolean,
    private val navigate: suspend (ExtensionConversationVisit, SessionKey) -> Boolean,
) {
    private var visible = false
    private var revoked = false
    private var authAccount: String? = null
    internal val access = ExtensionConversationAccess(origin, host) { visible && !revoked && ownerCurrent() }
    private var pending: Request? = null
    private var visit: Visit? = null
    private var draft = ""
    private var previous: ExtensionConversationIntent? = null

    private fun modes() = access.presentations(origin.extension, origin.ui)

    internal fun show(shown: Boolean) {
        visible = shown
        if (!shown) leave()
    }

    internal fun authChanged(auth: ExtensionAuth) {
        if (!auth.signedIn || auth.account != authAccount) leave()
        authAccount = auth.account
        revoked = !auth.signedIn
    }

    internal fun revoke() {
        revoked = true
        leave()
    }

    internal fun leave() {
        previous = null
        draft = ""
        dismiss()
    }

    private fun dismiss() {
        pending = null
        val old = visit ?: return
        visit = null
        host.close(old)
    }

    /** A receipt may outlive its renderer. Keep only an opaque token on the wire request's local record. */
    internal class Request(val modes: List<String>)
    internal fun request(negotiated: List<String>? = null): Request? {
        val current = modes() ?: return null
        if (negotiated != null && negotiated != current) return null
        return Request(current).also { pending = it }
    }

    internal fun present(request: Request?, intent: ExtensionConversationIntent): Boolean {
        if (request == null || request !== pending || request.modes != modes()) return false
        dismiss()
        // Context and prompt refine the same object. Neither changes its identity or supplies text.
        if (previous?.scope != intent.scope || previous?.objectRef != intent.objectRef) draft = ""
        previous = intent
        val next = Visit(intent, request)
        visit = next
        if (host.open(next)) return true
        if (visit === next) dismiss()
        return false
    }

    private inner class Visit(override val intent: ExtensionConversationIntent, val request: Request) : ExtensionConversationVisit {
        override val origin get() = this@ExtensionConversationPage.origin
        private var routing = false
        override fun isCurrent() = visit === this && request.modes == modes()
        override var draft: String
            get() = if (isCurrent()) this@ExtensionConversationPage.draft else ""
            set(value) { if (isCurrent()) this@ExtensionConversationPage.draft = value }

        override fun dismiss() {
            if (visit === this) this@ExtensionConversationPage.dismiss()
        }

        override suspend fun openBoundSession(): Boolean {
            if (routing || !isCurrent()) return false
            routing = true
            try {
                val key = host.verifiedSession(this) ?: return false
                if (!isCurrent() || !navigate(this, key)) return false
                dismiss()
                return true
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                return false
            } finally {
                routing = false
            }
        }
    }
}
