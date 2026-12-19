package persona.feature.settings

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import persona.core.contracts.api.FeishuBotSettings
import persona.core.contracts.api.FeishuBotStatus
import persona.core.contracts.api.FeishuBotUpdate
import persona.core.contracts.api.FeishuTokenProvider
import persona.core.contracts.api.FeishuTokenSource
import persona.core.designsystem.UiText
import persona.core.designsystem.failureReasonText

/** Outcome of "Test and switch" or "Test again" in extension token mode. */
internal enum class TokenSourceResult { None, Switched, Tested }

/** Settings › Lark bot: the hub's status and the credentials form as typed. */
internal data class FeishuBotState(
    val status: FeishuBotStatus? = null,
    val loading: Boolean = false,
    val saving: Boolean = false,
    val testingTokenSource: Boolean = false,
    val error: ResText? = null,
    val tokenError: UiText? = null,
    val appId: String = "",
    /** Never filled from the hub (it doesn't say it): what the user typed, cleared once saved. */
    val appSecret: String = "",
    val domain: String = "feishu",
    /** Selected token source in the credentials form (`"secret"` or `"extension"`). */
    val tokenSource: String = FeishuTokenSource.Secret,
    /** Selected extension provider id (`"<extension>/<contribution>"`) when [tokenSource] is `"extension"`. */
    val tokenProvider: String = "",
) {
    /** True while either a credentials/switch save or a token-source test/switch is in flight. */
    val busy: Boolean get() = saving || testingTokenSource

    /** True when the hub exposes token source fields (an older hub leaves them out). */
    val supportsTokenSource: Boolean get() = status?.supportsTokenSource == true

    /** True when the hub currently gets the bot app's tokens from an extension. */
    val usesExtension: Boolean get() = status?.usesExtensionTokens == true

    /** True when the form is currently showing the extension token source controls. */
    val extensionSelected: Boolean get() = supportsTokenSource && tokenSource == FeishuTokenSource.Extension

    /**
     * While an extension supplies tokens and the form stays in extension mode, App ID and platform remain locked:
     * switching to another app requires switching back to App Secret first.
     */
    val appLocked: Boolean get() = usesExtension && extensionSelected

    /** Installed providers offered by the hub, keeping the active provider listed even if uninstalled so its status shows. */
    val tokenProviderOptions: List<FeishuTokenProvider>
        get() {
            val now = status ?: return emptyList()
            val listed = now.availableTokenProviders
            val activeId = now.activeTokenProvider
            return if (activeId.isNotEmpty() && listed.none { it.id == activeId }) {
                listOf(FeishuTokenProvider(id = activeId, name = now.activeTokenProviderName.ifEmpty { activeId })) + listed
            } else {
                listed
            }
        }

    /** True when the extension token source option can be selected. */
    val canSelectExtensionSource: Boolean
        get() = tokenProviderOptions.isNotEmpty() || usesExtension || tokenSource == FeishuTokenSource.Extension

    /** True when tapping the extension action button tests the active provider rather than switching providers/apps. */
    val isTestingActiveProvider: Boolean
        get() = usesExtension && extensionSelected && tokenProvider.isNotEmpty() && tokenProvider == status?.activeTokenProvider

    /** Display name of the currently selected extension provider. */
    val selectedTokenProviderName: String
        get() = tokenProviderOptions.firstOrNull { it.id == tokenProvider }?.name ?: tokenProvider

    /** True when "Test and switch" or "Test again" can be invoked. */
    val canSubmitTokenSource: Boolean
        get() = status != null && extensionSelected && !busy && tokenProvider.isNotEmpty() && appId.isNotBlank()

    /** The form differs from what the hub has. */
    val changed: Boolean get() {
        val now = status ?: return appId.isNotBlank()
        return appId.trim() != now.appId || domain != domainChoice(now.domain) || appSecret.isNotEmpty()
    }

    /** True when the user has unsaved edits in credentials or switched the token-source selector locally. */
    val formDirty: Boolean get() = changed || (status != null && tokenSource != status.effectiveTokenSource)

    /**
     * The secret has to be typed: the first time, in extension mode (no stored secret), for hub.json's credentials
     * (the hub only reuses a secret it saved itself, else `needs_secret`), and for another app.
     */
    val needsSecret: Boolean get() {
        val now = status ?: return true
        return !now.isSecretStored || now.fromConfig || appId.trim() != now.appId
    }

    /** Something to save in App Secret mode; an empty secret keeps the hub's when it can. */
    val canSave: Boolean get() =
        status != null && !extensionSelected && changed && appId.isNotBlank() && !busy && (appSecret.isNotEmpty() || !needsSecret)

    /** Saving or switching to another App ID drops the pairing (hub `updateBot` / `switchBotTokenSource`). */
    val unpairs: Boolean get() {
        val now = status ?: return false
        return !isTestingActiveProvider && now.owner != null && appId.isNotBlank() && appId.trim() != now.appId
    }

    companion object {
        /** The platform picker's choice for the domain the hub resolved (web / iOS `domainChoice`): feishu, lark or the URL. */
        fun domainChoice(resolved: String): String = when {
            "larksuite" in resolved -> "lark"
            resolved.isEmpty() || "open.feishu.cn" in resolved -> "feishu"
            else -> resolved
        }
    }
}

/** iOS `FeishuBotModel`: `GET / PUT /api/v1/bots/feishu` and token-source switching/testing. */
internal class FeishuBotModel(private val api: FeishuBotSettings) {
    private val mutable = MutableStateFlow(FeishuBotState())
    val state = mutable.asStateFlow()
    // Page-owned coroutines run on Main. Only the newest read outside a save may publish its result.
    private var loadVersion = 0L
    private var saveVersion = 0L

    suspend fun load() {
        val request = ++loadVersion
        val saved = saveVersion
        val startedDuringSave = state.value.busy
        fun current() = request == loadVersion && saved == saveVersion && !startedDuringSave
        mutable.update { it.copy(loading = true) }
        try {
            val status = api.status()
            if (current()) mutable.update { it.withStatus(status, form = it.status == null || !it.formDirty).copy(error = null) }
        } catch (cancelled: CancellationException) { throw cancelled }
        catch (error: Exception) {
            if (current()) mutable.update { it.copy(error = ResText.of(R.string.settings_feishu_bot_read_failed, failureReasonText(error))) }
        } finally {
            if (request == loadVersion) mutable.update { it.copy(loading = false) }
        }
    }

    fun edit(appId: String? = null, appSecret: String? = null, domain: String? = null) = mutable.update {
        it.copy(
            appId = appId ?: it.appId,
            appSecret = appSecret ?: it.appSecret,
            domain = domain ?: it.domain,
            tokenError = null,
        )
    }

    fun selectTokenSource(source: String) = mutable.update { cur ->
        if (!cur.supportsTokenSource) return@update cur
        val target = if (source == FeishuTokenSource.Extension) FeishuTokenSource.Extension else FeishuTokenSource.Secret
        if (target == FeishuTokenSource.Extension && !cur.canSelectExtensionSource) return@update cur
        val provider = cur.tokenProvider.takeIf { id ->
            id.isNotEmpty() && cur.tokenProviderOptions.any { it.id == id }
        } ?: cur.status?.activeTokenProvider?.takeIf { it.isNotEmpty() }
            ?: cur.tokenProviderOptions.firstOrNull()?.id.orEmpty()
        val restoreLockedApp = target == FeishuTokenSource.Extension && cur.usesExtension
        val savedStatus = cur.status
        cur.copy(
            tokenSource = target,
            tokenProvider = provider,
            tokenError = null,
            appId = if (restoreLockedApp && savedStatus != null) savedStatus.appId else cur.appId,
            domain = if (restoreLockedApp && savedStatus != null) FeishuBotState.domainChoice(savedStatus.domain) else cur.domain,
            appSecret = if (restoreLockedApp) "" else cur.appSecret,
        )
    }

    fun selectTokenProvider(providerId: String) = mutable.update { cur ->
        if (cur.tokenProviderOptions.none { it.id == providerId }) return@update cur
        cur.copy(tokenProvider = providerId, tokenError = null)
    }

    /** The switch alone: what is being typed in the form stays. */
    suspend fun setEnabled(on: Boolean): Boolean = save(FeishuBotUpdate(enabled = on), form = false)

    /** The hub checks the credentials with Feishu before it keeps them; its reason is shown when it can't. */
    suspend fun saveCredentials(): Boolean {
        val now = state.value
        if (!now.canSave) return false
        return save(FeishuBotUpdate(appId = now.appId.trim(), appSecret = now.appSecret.takeIf { it.isNotEmpty() }, domain = now.domain), form = true)
    }

    /**
     * In extension mode: runs "Test again" (`POST /api/v1/bots/feishu/token-source/test`) when the active provider is
     * selected, or "Test and switch" (`POST /api/v1/bots/feishu/token-source`) when switching to an extension provider.
     * On failure the hub's error words are shown and the bot's saved source stays unchanged.
     */
    suspend fun submitTokenSource(): TokenSourceResult {
        val now = state.value
        if (!now.canSubmitTokenSource) return TokenSourceResult.None
        val testingAgain = now.isTestingActiveProvider
        val version = ++saveVersion
        mutable.update { it.copy(testingTokenSource = true, tokenError = null, error = null) }
        return try {
            val updated = if (testingAgain) {
                api.testTokenSource()
            } else if (now.appLocked) {
                // Already in extension mode: switching to another provider keeps the hub's current app and platform.
                api.setTokenSource(provider = now.tokenProvider, appId = null, domain = null)
            } else {
                api.setTokenSource(
                    provider = now.tokenProvider,
                    appId = now.appId.trim().takeIf { it.isNotEmpty() },
                    domain = now.domain.takeIf { it.isNotEmpty() },
                )
            }
            mutable.update { it.withStatus(updated, form = true).copy(tokenError = null, error = null) }
            if (testingAgain) TokenSourceResult.Tested else TokenSourceResult.Switched
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            val reason = failureReasonText(error)
            // Hub token-source failures already arrive as complete localized sentences; wrap only transport/local reasons.
            val tokenFailure = when (reason) {
                is UiText.Plain -> reason
                else -> UiText.of(R.string.settings_feishu_bot_token_test_failed_with, reason)
            }
            mutable.update { it.copy(tokenError = tokenFailure) }
            // Refresh status quietly so the hub's recorded failed token_status appears without dropping the form draft or error.
            try {
                val refreshed = api.status()
                if (version == saveVersion) {
                    mutable.update { it.withStatus(refreshed, form = false) }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                // Keep the original test/switch failure message.
            }
            TokenSourceResult.None
        } finally {
            mutable.update { it.copy(testingTokenSource = false) }
        }
    }

    private suspend fun save(update: FeishuBotUpdate, form: Boolean): Boolean {
        if (state.value.busy) return false
        // Invalidate earlier GETs even when this PUT fails; their snapshot cannot resolve an uncertain write.
        ++saveVersion
        mutable.update { it.copy(saving = true, error = null, tokenError = if (form) null else it.tokenError) }
        return try {
            val status = api.update(update)
            mutable.update { it.withStatus(status, form) }
            true
        } catch (cancelled: CancellationException) { throw cancelled }
        catch (error: Exception) {
            mutable.update { it.copy(error = ResText.of(R.string.settings_feishu_bot_not_saved, failureReasonText(error))) }
            false
        } finally { mutable.update { it.copy(saving = false) } }
    }

    /** The hub's status; with [form] the credentials fields and token source choice follow the hub too. */
    private fun FeishuBotState.withStatus(status: FeishuBotStatus, form: Boolean): FeishuBotState {
        val nextSource = if (form || !status.supportsTokenSource) status.effectiveTokenSource else tokenSource
        val listed = status.availableTokenProviders
        val activeId = status.activeTokenProvider
        val resolvedProvider = when {
            activeId.isNotEmpty() && (form || tokenProvider.isEmpty()) -> activeId
            tokenProvider.isNotEmpty() && (listed.any { it.id == tokenProvider } || tokenProvider == activeId) -> tokenProvider
            activeId.isNotEmpty() -> activeId
            else -> listed.firstOrNull()?.id.orEmpty()
        }
        return if (form) {
            copy(
                status = status,
                appId = status.appId,
                domain = FeishuBotState.domainChoice(status.domain),
                appSecret = "",
                tokenSource = nextSource,
                tokenProvider = resolvedProvider,
            )
        } else {
            copy(
                status = status,
                tokenSource = nextSource,
                tokenProvider = resolvedProvider,
            )
        }
    }
}
