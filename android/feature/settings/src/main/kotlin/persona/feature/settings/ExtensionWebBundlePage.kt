package persona.feature.settings

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.coroutines.*
import persona.core.contracts.ExtensionUiEvent
import persona.core.contracts.WebBundleGrantRevoked
import persona.core.contracts.api.ExtensionUiPlace
import persona.core.contracts.api.ExtensionWebBundleApi
import persona.core.contracts.api.WebBundleState
import persona.core.contracts.api.WebBundleStatus
import persona.core.contracts.generated.ExtensionCopyAction
import persona.core.contracts.pushManager

internal class WebBundlePage(
    private val scope: CoroutineScope,
    private val api: ExtensionWebBundleApi,
    private val place: ExtensionUiPlace,
    private val manager: String?,
    private val assemble: suspend (WebBundleStatus) -> ExtensionWebBundleDocument,
    private val copy: (ExtensionCopyAction) -> Boolean,
    private val biometrics: WebBundleBiometrics,
    private val reportError: (Int) -> Unit,
) {
    class Confirmation(val name: String, val destructive: Boolean, val answer: CompletableDeferred<Boolean>)
    class Run(val document: ExtensionWebBundleDocument, val bridge: WebBundleBridge) {
        var sandbox: WebBundleSandbox? = null
    }

    var status by mutableStateOf<WebBundleStatus?>(null)
        private set
    var run by mutableStateOf<Run?>(null)
        private set
    var confirmation by mutableStateOf<Confirmation?>(null)
        private set
    var busy by mutableStateOf(false)
        private set
    var failure by mutableStateOf(false)
        private set
    var revokeFailed by mutableStateOf(false)
        private set
    private val revoked = mutableSetOf<String>()
    private var ownerRequest: Job? = null
    private var payloadRequest: Job? = null

    fun stop() {
        ownerRequest?.cancel()
        unload()
    }

    private fun unload() {
        payloadRequest?.cancel()
        run?.bridge?.stop()
        run?.sandbox?.release()
        run = null
        confirmation = null
    }

    fun failed() {
        unload()
        failure = true
    }

    fun revoked(event: WebBundleGrantRevoked) {
        val owner = status?.identity?.manager ?: manager
        if (owner != null && event.manager != owner) return
        revoked.add(event.grantId)
        val current = status ?: return
        if (current.grant?.id != event.grantId) return
        stop()
        busy = false
        failure = false
        revokeFailed = false
        status = current.withoutGrant()
    }

    fun invalidate(event: ExtensionUiEvent) {
        if (!event.invalidate || event.extension != place.extension || !event.id.isNullOrEmpty() && event.id != place.id) return
        if (pushManager(event.manager) != (status?.identity?.manager ?: manager ?: ExtensionOwners.default)) return
        run?.bridge?.invalidate()
        refresh()
    }

    fun refresh() {
        if (busy || revokeFailed || ownerRequest?.isActive == true) return
        request { api.getWebBundleStatus(place.extension, place.id, manager) }
    }

    fun decide(allow: Boolean) {
        val current = status ?: return
        if (busy) return
        stop()
        busy = true
        revokeFailed = false
        if (!allow) current.grant?.let { revoked.add(it.id) }
        request(revoking = !allow) {
            val owner = current.identity.manager
            if (allow) api.authorizeWebBundle(place.extension, place.id, current.intent, owner)
            else api.revokeWebBundle(place.extension, place.id, current.intent, owner)
        }
    }

    private fun request(revoking: Boolean = false, fetch: suspend () -> WebBundleStatus) {
        failure = false
        ownerRequest = scope.launch {
            try {
                val next = fetch()
                ensureActive()
                val selected = requireNotNull(place.webBundle)
                require(next.tier == selected.tier && next.entry == selected.entry)
                val current = if (revoking || next.grant?.id in revoked) next.withoutGrant() else next
                if (current != status || run == null && payloadRequest?.isActive != true) {
                    unload()
                    status = current
                    if (current.enabled) load(current)
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                revokeFailed = revoking
                failed()
            } finally {
                if (isActive) busy = false
            }
        }
    }

    private fun load(current: WebBundleStatus) {
        payloadRequest = scope.launch {
            try {
                val document = assemble(current)
                ensureActive()
                run = Run(document, WebBundleBridge(scope, api, current, document.nonce, copy, ::confirm, biometrics, reportError, ::failed))
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                failed()
            }
        }
    }

    private suspend fun confirm(name: String, destructive: Boolean): Boolean {
        if (confirmation != null) return false
        val prompt = Confirmation(name, destructive, CompletableDeferred())
        confirmation = prompt
        return try { prompt.answer.await() } finally { if (confirmation === prompt) confirmation = null }
    }

    private fun WebBundleStatus.withoutGrant() = copy(grant = null, state = WebBundleState.Pending, revoked = true)
}
