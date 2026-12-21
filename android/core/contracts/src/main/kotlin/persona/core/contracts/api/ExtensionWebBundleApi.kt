package persona.core.contracts.api

import kotlinx.coroutines.flow.Flow
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonTransformingSerializer
import persona.core.contracts.WebBundleGrantRevoked
import persona.core.contracts.generated.ExtensionCopyAction
import persona.core.contracts.generated.ExtensionUIQueryResult
import persona.core.contracts.generated.ExtensionWebBundleFile
import persona.core.contracts.generated.ExtensionWebBundleTier

interface ExtensionWebBundleApi {
    val revocations: Flow<WebBundleGrantRevoked>
    suspend fun getWebBundleStatus(extensionId: String, pageId: String, manager: String? = null): WebBundleStatus
    suspend fun authorizeWebBundle(extensionId: String, pageId: String, intent: WebBundleIntent, manager: String? = null): WebBundleStatus
    suspend fun revokeWebBundle(extensionId: String, pageId: String, intent: WebBundleIntent, manager: String? = null): WebBundleStatus
    suspend fun loadWebBundlePayload(extensionId: String, pageId: String, digest: String, manager: String? = null): WebBundlePayload
    suspend fun queryWebBundleData(extensionId: String, pageId: String, query: String, req: WebBundleQuery, manager: String? = null): ExtensionUIQueryResult
    suspend fun invokeWebBundleAction(extensionId: String, pageId: String, action: String, req: WebBundleAction, manager: String? = null): WebBundleResult
    suspend fun consumeWebBundleCopyRef(extensionId: String, pageId: String, ref: String, binding: WebBundleBinding, manager: String? = null): ExtensionCopyAction
}

@Serializable
data class WebBundleIdentity(
    @SerialName("extension_id") val extensionId: String,
    @SerialName("page_id") val pageId: String,
    val manager: String,
    @SerialName("install_id") val installId: String,
)

@Serializable
data class WebBundleGrant(
    val id: String,
    val digest: String,
    @SerialName("page_revision") val revision: String,
    @SerialName("granted_at") val grantedAt: String,
)

@Serializable
data class WebBundleActions(
    @SerialName("allowed_actions") val allowed: List<String> = emptyList(),
    @SerialName("confirm_actions") val confirm: List<String> = emptyList(),
    @SerialName("destructive_actions") val destructive: List<String> = emptyList(),
    @SerialName("biometric_actions") val biometric: List<String> = emptyList(),
    @SerialName("biometric_or_confirm_actions") val biometricOrConfirm: List<String> = emptyList(),
)

object WebBundleActionsSerializer : JsonTransformingSerializer<WebBundleActions>(WebBundleActions.serializer()) {
    override fun transformDeserialize(element: JsonElement): JsonElement =
        if (element is JsonArray) JsonObject(mapOf("allowed_actions" to element)) else element
}

@Serializable
enum class WebBundleState {
    @SerialName("reviewed_pending_owner") Pending,
    @SerialName("enabled") Enabled,
    Unknown,
}

@Serializable
enum class WebBundleSource {
    @SerialName("official_signed") Official,
    @SerialName("third_party_signed") ThirdParty,
    @SerialName("unsigned") Unsigned,
    Unknown,
}

@Serializable
data class WebBundleStatus(
    val identity: WebBundleIdentity,
    val digest: String,
    @SerialName("page_revision") val revision: String,
    @SerialName("activation_id") val activationId: String,
    val entry: String,
    val tier: ExtensionWebBundleTier,
    val publisher: String,
    val files: List<ExtensionWebBundleFile>,
    val provenance: WebBundleSource = WebBundleSource.Unknown,
    val state: WebBundleState = WebBundleState.Unknown,
    val grant: WebBundleGrant? = null,
    val revoked: Boolean = false,
    @SerialName("allowed_queries") val queries: List<String> = emptyList(),
    @SerialName("action_contract") @Serializable(with = WebBundleActionsSerializer::class)
    val actions: WebBundleActions = WebBundleActions(),
    @SerialName("backend_artifact_digest") val backendDigest: String? = null,
) {
    val intent get() = WebBundleIntent(digest, revision)
    val biometricActions get() = actions.biometric
    val biometricOrConfirmActions get() = actions.biometricOrConfirm
    val enabled get() = state == WebBundleState.Enabled && !revoked && grant != null && grant.id.isNotBlank() &&
        grant.grantedAt.isNotBlank() && grant.digest == digest && grant.revision == revision

    fun binding(): WebBundleBinding {
        require(enabled && tier == ExtensionWebBundleTier.Privileged && !backendDigest.isNullOrBlank())
        return WebBundleBinding(digest, revision, activationId, requireNotNull(grant).id, backendDigest)
    }
}

@Serializable
data class WebBundleIntent(val digest: String, @SerialName("page_revision") val revision: String)

@Serializable
data class WebBundleBinding(
    val digest: String,
    @SerialName("page_revision") val revision: String,
    @SerialName("activation_id") val activationId: String,
    @SerialName("grant_id") val grantId: String,
    @SerialName("backend_artifact_digest") val backendDigest: String,
) {
    init {
        require(digest.isNotBlank() && revision.isNotBlank() && activationId.isNotBlank() && grantId.isNotBlank() && backendDigest.isNotBlank())
    }
}

data class WebBundleQuery(val binding: WebBundleBinding, val params: JsonElement?)

@Serializable
enum class WebBundleVerificationMethod {
    @SerialName("biometric") Biometric,
    @SerialName("owner_confirm") OwnerConfirm,
}

data class WebBundleAction(
    val binding: WebBundleBinding,
    val userGesture: Boolean,
    val confirmed: Boolean,
    val params: JsonElement? = null,
    val payload: Map<String, String>? = null,
    val verificationMethod: WebBundleVerificationMethod? = null,
)

@Serializable
data class WebBundleResult(
    val toast: String? = null,
    val state: String? = null,
    val data: JsonElement? = null,
    @SerialName("protected_copy") val protectedCopy: WebBundleProtectedCopyRef? = null,
)

@Serializable
data class WebBundleProtectedCopyRef(
    val ref: String,
    @SerialName("expires_at") val expiresAt: String,
    @SerialName("clear_after_seconds") val clearAfterSeconds: Int,
    val label: String? = null,
    val toast: String? = null,
)

@Serializable
data class WebBundleResources(val scripts: Map<String, String> = emptyMap(), val styles: Map<String, String> = emptyMap())

@Serializable
data class WebBundlePayload(
    val digest: String,
    val revision: String,
    val entry: String,
    val html: String,
    val assets: Map<String, String> = emptyMap(),
    val resources: WebBundleResources = WebBundleResources(),
)
