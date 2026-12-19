package persona.feature.settings

import java.security.MessageDigest
import java.util.Base64
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.serialization.json.JsonPrimitive
import persona.core.contracts.WebBundleGrantRevoked
import persona.core.contracts.api.*
import persona.core.contracts.generated.*

internal fun bundleStatus(payload: WebBundlePayload = WebBundlePayload("digest", "revision", "index.html", "<p>Offline</p>")): WebBundleStatus {
    val files = buildMap {
        put(payload.entry, payload.html.encodeToByteArray())
        payload.resources.scripts.forEach { (path, text) -> put(path, text.encodeToByteArray()) }
        payload.resources.styles.forEach { (path, text) -> put(path, text.encodeToByteArray()) }
        payload.assets.forEach { (path, data) -> put(path, Base64.getDecoder().decode(data.substringAfter(','))) }
    }.map { (path, bytes) -> ExtensionWebBundleFile(path, MessageDigest.getInstance("SHA-256").digest(bytes).toHexString(), bytes.size.toLong()) }
    return WebBundleStatus(WebBundleIdentity("notes", "report", "work", "installation"), payload.digest, payload.revision, "activation",
        payload.entry, ExtensionWebBundleTier.Privileged, "Sample Studio", files, WebBundleSource.ThirdParty, WebBundleState.Enabled,
        WebBundleGrant("grant", payload.digest, payload.revision, "now"), queries = listOf("notes.list"),
        actions = WebBundleActions(listOf("save", "delete", "share"), listOf("share"), listOf("delete")), backendDigest = "backend")
}

internal open class BundleApi(var status: WebBundleStatus = bundleStatus()) : ExtensionWebBundleApi {
    override val revocations = MutableSharedFlow<WebBundleGrantRevoked>()
    val queries = mutableListOf<WebBundleQuery>()
    val actions = mutableListOf<WebBundleAction>()
    override suspend fun getWebBundleStatus(extensionId: String, pageId: String, manager: String?) = status
    override suspend fun authorizeWebBundle(extensionId: String, pageId: String, intent: WebBundleIntent, manager: String?) = bundleStatus()
    override suspend fun revokeWebBundle(extensionId: String, pageId: String, intent: WebBundleIntent, manager: String?) =
        status.copy(state = WebBundleState.Pending, grant = null, revoked = true)
    override suspend fun loadWebBundlePayload(extensionId: String, pageId: String, digest: String, manager: String?): WebBundlePayload = error("unexpected load")
    override suspend fun queryWebBundleData(extensionId: String, pageId: String, query: String, req: WebBundleQuery, manager: String?): ExtensionUIQueryResult {
        queries.add(req)
        return ExtensionUIQueryResult(req.params ?: JsonPrimitive("read"))
    }
    override suspend fun invokeWebBundleAction(extensionId: String, pageId: String, action: String, req: WebBundleAction, manager: String?): WebBundleResult {
        actions.add(req)
        return WebBundleResult(data = req.params)
    }
    override suspend fun consumeWebBundleCopyRef(extensionId: String, pageId: String, ref: String, binding: WebBundleBinding, manager: String?): ExtensionCopyAction =
        error("unexpected copy")
}
