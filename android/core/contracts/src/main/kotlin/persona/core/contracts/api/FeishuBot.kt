package persona.core.contracts.api

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/**
 * Settings › Lark bot (docs/extensions/bots.md"Configuration and endpoints", iOS `FeishuBotView`): the Feishu bot the user talks to Persona through,
 * its app credentials and how to make one. Pairing, its features and a test message are on its channel's page
 * ([ChannelManagement]). Bound to the active pairing's selected hub.
 */
interface FeishuBotSettings {
    /** `GET /api/v1/bots/feishu`. */
    suspend fun status(): FeishuBotStatus

    /** `PUT /api/v1/bots/feishu` with only what [update] holds; credentials the hub can't verify are its words (400). */
    suspend fun update(update: FeishuBotUpdate): FeishuBotStatus

    /**
     * `POST /api/v1/bots/feishu/token-source` ("Test and switch"): asks [provider] for a tenant token and checks the
     * bot before switching to extension tokens and deleting any stored App Secret. Failures carry the hub's words.
     */
    suspend fun setTokenSource(provider: String, appId: String? = null, domain: String? = null): FeishuBotStatus

    /**
     * `POST /api/v1/bots/feishu/token-source/test` ("Test again"): tests the saved extension provider without changing
     * the app, pairing or connection. Failures carry the hub's words.
     */
    suspend fun testTokenSource(): FeishuBotStatus

    /** The bot's daily sync into the knowledge base ([LarkSyncSettings]); null where this client has none. */
    val sync: LarkSyncSettings? get() = null

    /** Who else may @ the bot in a group ([FeishuGroupAccessSettings]); null where this client has none. */
    val groupAccess: FeishuGroupAccessSettings? get() = null
}

/** Where the Lark bot app's access tokens come from (`docs/extensions/bots.md` "Token source"). */
object FeishuTokenSource {
    const val Secret = "secret"
    const val Extension = "extension"
}

/** An installed, enabled extension contribution that can supply tokens for this app's cloud. */
@Serializable data class FeishuTokenProvider(
    val id: String = "",
    val name: String = "",
    val extension: String = "",
)

/** The last time the hub asked the token provider and its outcome; never carries a token value. */
@Serializable data class FeishuTokenStatus(
    /** Unix seconds; <= 0 means absent or invalid. */
    val at: Long = 0,
    val ok: Boolean = false,
    val call: String = "",
    val error: String? = null,
)

@Serializable data class FeishuBotStatus(
    val enabled: Boolean = false,
    @SerialName("app_id") val appId: String = "",
    val domain: String = "feishu",
    @SerialName("has_secret") val hasSecret: Boolean = false,
    /** The credentials come from hub.json; saving here replaces them with these. */
    @SerialName("from_config") val fromConfig: Boolean = false,
    val connected: Boolean = false,
    val error: String? = null,
    /** Unix seconds; 0 or absent: nothing yet. */
    @SerialName("last_event_at") val lastEventAt: Long? = null,
    @SerialName("bot_name") val botName: String? = null,
    val owner: FeishuBotOwner? = null,
    val pairing: FeishuBotPairing? = null,
    /** Asked of the assistant when the page loads: absent while it isn't connected. */
    val target: String? = null,
    val agents: List<FeishuBotAgent>? = null,
    /** The app can get its tokens (stored App Secret or extension). Null on older hubs: fall back to [hasSecret]. */
    val configured: Boolean? = null,
    /** Whether an App Secret is stored on the hub; false in extension mode. Null on older hubs: fall back to [hasSecret]. */
    @SerialName("secret_stored") val secretStored: Boolean? = null,
    /** `"secret"` or `"extension"`. Null on an older hub that does not expose token source fields. */
    @SerialName("token_source") val tokenSource: String? = null,
    @SerialName("token_provider") val tokenProvider: String? = null,
    @SerialName("token_provider_name") val tokenProviderName: String? = null,
    @SerialName("token_providers") val tokenProviders: List<FeishuTokenProvider>? = null,
    @SerialName("token_status") val tokenStatus: FeishuTokenStatus? = null,
    /** True when the server's config file still holds an App Secret ignored in extension mode. */
    @SerialName("config_secret_ignored") val configSecretIgnored: Boolean = false,
) {
    /** True when the hub announced token source fields; false on older hubs so the screen stays unchanged. */
    val supportsTokenSource: Boolean
        get() = tokenSource != null || tokenProviders != null || configured != null || secretStored != null

    /** Resolved token source: `"extension"` only when explicitly `"extension"`, otherwise `"secret"`. */
    val effectiveTokenSource: String
        get() = if (tokenSource == FeishuTokenSource.Extension) FeishuTokenSource.Extension else FeishuTokenSource.Secret

    /** True when an extension currently supplies tokens for this bot. */
    val usesExtensionTokens: Boolean
        get() = effectiveTokenSource == FeishuTokenSource.Extension

    /** The app counts as set up (hub's [configured], or [hasSecret] on an older hub). */
    val isConfigured: Boolean
        get() = configured ?: (hasSecret || (usesExtensionTokens && appId.isNotBlank()))

    /** An App Secret is actually stored on the hub (hub's [secretStored], or [hasSecret] on an older hub). */
    val isSecretStored: Boolean
        get() = secretStored ?: (hasSecret && !usesExtensionTokens)

    /** Installed providers offered by the hub, dropping malformed entries with blank ids and naming blank names by id. */
    val availableTokenProviders: List<FeishuTokenProvider>
        get() = tokenProviders.orEmpty().mapNotNull { provider ->
            val id = provider.id.trim()
            if (id.isEmpty()) null
            else FeishuTokenProvider(id = id, name = provider.name.trim().ifEmpty { id }, extension = provider.extension.trim())
        }

    /** Active provider id in extension mode, or empty string otherwise. */
    val activeTokenProvider: String
        get() = if (usesExtensionTokens) tokenProvider?.trim().orEmpty() else ""

    /** Display name of the active provider in extension mode, falling back to the provider list and then the id. */
    val activeTokenProviderName: String
        get() {
            if (!usesExtensionTokens) return ""
            val id = activeTokenProvider
            val direct = tokenProviderName?.trim().orEmpty()
            if (direct.isNotEmpty()) return direct
            val fromList = availableTokenProviders.firstOrNull { it.id == id }?.name.orEmpty()
            return fromList.ifEmpty { id }
        }

    /** Valid last token check status (`at > 0`), or null. */
    val validTokenStatus: FeishuTokenStatus?
        get() = tokenStatus?.takeIf { it.at > 0 }?.let { status ->
            status.copy(error = status.error?.takeIf { it.isNotBlank() })
        }
}

@Serializable data class FeishuBotOwner(val name: String = "", @SerialName("paired_at") val pairedAt: Long = 0)

@Serializable data class FeishuBotPairing(val code: String = "", @SerialName("expires_at") val expiresAt: Long = 0)

@Serializable data class FeishuBotAgent(
    val title: String = "",
    @SerialName("machine_id") val machineId: String = "",
    @SerialName("session_id") val sessionId: String = "",
)

/** What `PUT` changes: only what is set. [appId] with [appSecret] and [domain] are checked by the hub first. */
data class FeishuBotUpdate(
    val enabled: Boolean? = null,
    val appId: String? = null,
    val appSecret: String? = null,
    val domain: String? = null,
)
