package persona.feature.settings

import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.async
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.api.FeishuBotOwner
import persona.core.contracts.api.FeishuBotSettings
import persona.core.contracts.api.FeishuBotStatus
import persona.core.contracts.api.FeishuBotUpdate
import persona.core.contracts.api.FeishuTokenProvider
import persona.core.contracts.api.FeishuTokenSource
import persona.core.contracts.api.FeishuTokenStatus
import persona.core.designsystem.UiText
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import androidx.test.core.app.ApplicationProvider
import android.content.Context

private data class TokenSwitchCall(val provider: String, val appId: String?, val domain: String?)

private class FakeBot(var status: FeishuBotStatus) : FeishuBotSettings {
    val updates = mutableListOf<FeishuBotUpdate>()
    val tokenSwitches = mutableListOf<TokenSwitchCall>()
    var tokenTests = 0
    var refuse: String? = null
    var refuseTokenSource: String? = null
    var tokenSourceFailure: Exception? = null
    var beforeUpdate: (suspend () -> Unit)? = null
    var read: (suspend () -> FeishuBotStatus)? = null
    override suspend fun status() = read?.invoke() ?: status
    override suspend fun update(update: FeishuBotUpdate): FeishuBotStatus {
        updates += update
        beforeUpdate?.invoke()
        refuse?.let { throw HubFailure(HubError.Server, it, status = 400) }
        val newSecret = !update.appSecret.isNullOrEmpty()
        status = status.copy(
            enabled = update.enabled ?: status.enabled,
            appId = update.appId ?: status.appId,
            domain = update.domain ?: status.domain,
            hasSecret = status.hasSecret || newSecret,
            configured = if (status.configured != null) (status.configured == true || newSecret) else null,
            secretStored = if (status.secretStored != null) (status.secretStored == true || newSecret) else null,
            tokenSource = if (newSecret && status.tokenSource != null) FeishuTokenSource.Secret else status.tokenSource,
            tokenProvider = if (newSecret) null else status.tokenProvider,
            tokenProviderName = if (newSecret) null else status.tokenProviderName,
            fromConfig = false,
        )
        return status
    }

    override suspend fun setTokenSource(provider: String, appId: String?, domain: String?): FeishuBotStatus {
        tokenSwitches += TokenSwitchCall(provider, appId, domain)
        tokenSourceFailure?.let { throw it }
        refuseTokenSource?.let {
            status = status.copy(tokenStatus = FeishuTokenStatus(at = 1_765_000_005L, ok = false, call = "test", error = it))
            throw HubFailure(HubError.Server, it, status = 502)
        }
        val name = status.availableTokenProviders.firstOrNull { it.id == provider }?.name ?: provider
        status = status.copy(
            appId = appId ?: status.appId,
            domain = domain ?: status.domain,
            hasSecret = true,
            configured = true,
            secretStored = false,
            tokenSource = FeishuTokenSource.Extension,
            tokenProvider = provider,
            tokenProviderName = name,
            tokenStatus = FeishuTokenStatus(at = 1_765_000_010L, ok = true, call = "test"),
        )
        return status
    }

    override suspend fun testTokenSource(): FeishuBotStatus {
        tokenTests++
        refuseTokenSource?.let {
            status = status.copy(tokenStatus = FeishuTokenStatus(at = 1_765_000_020L, ok = false, call = "test", error = it))
            throw HubFailure(HubError.Server, it, status = 502)
        }
        status = status.copy(tokenStatus = FeishuTokenStatus(at = 1_765_000_030L, ok = true, call = "test"))
        return status
    }
}

/** Settings › Lark bot (iOS `FeishuBotModelTests`): loading, the switch, saving credentials and what the hub says back. */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class FeishuBotModelTest {
    @Test fun loadingFillsTheFormFromTheHub() = runBlocking {
        // The hub sends the domain it resolved (feishubot.ResolveDomain), the picker shows Feishu / Lark.
        val model = FeishuBotModel(FakeBot(FeishuBotStatus(enabled = true, appId = "cli_a1", domain = "https://larksuite.com", hasSecret = true)))
        model.load()
        val state = model.state.value
        assertEquals("cli_a1", state.appId)
        assertEquals("lark", state.domain)
        assertEquals("", state.appSecret)
        assertFalse(state.canSave) // nothing changed yet
    }

    @Test fun credentialsAreSavedTogetherAndTheSecretIsNotKept() = runBlocking {
        val bot = FakeBot(FeishuBotStatus())
        val model = FeishuBotModel(bot)
        model.load()
        model.edit(appId = " cli_new ")
        assertFalse(model.state.value.canSave) // a first save needs the secret too
        model.edit(appSecret = "s3cret")
        assertTrue(model.state.value.canSave)
        assertTrue(model.saveCredentials())
        assertEquals(FeishuBotUpdate(appId = "cli_new", appSecret = "s3cret", domain = "feishu"), bot.updates.single())
        val state = model.state.value
        assertEquals("", state.appSecret)
        assertTrue(state.status!!.hasSecret)
        assertFalse(state.canSave)
        // Saved once: the app id alone can change, the secret stays as it is on the hub.
        model.edit(domain = "lark")
        assertTrue(model.state.value.canSave)
    }

    @Test fun theHubsReasonIsShownWhenItCantVerify() = runBlocking {
        val bot = FakeBot(FeishuBotStatus(hasSecret = true, appId = "cli_a1")).apply { refuse = "飞书说 App Secret 不对" }
        val model = FeishuBotModel(bot)
        model.load()
        model.edit(appSecret = "wrong")
        assertFalse(model.saveCredentials())
        assertEquals(listOf<Any>(UiText.Plain("飞书说 App Secret 不对")), model.state.value.error!!.args)
        assertEquals("wrong", model.state.value.appSecret) // kept to fix
    }

    @Test fun theSwitchSendsOnlyItself() = runBlocking {
        val bot = FakeBot(FeishuBotStatus(hasSecret = true, appId = "cli_a1"))
        val model = FeishuBotModel(bot)
        model.load()
        model.edit(appId = "cli_editing")
        assertTrue(model.setEnabled(true))
        assertEquals(FeishuBotUpdate(enabled = true), bot.updates.single())
        assertTrue(model.state.value.status!!.enabled)
        assertEquals("cli_editing", model.state.value.appId) // what is being typed stays
    }

    @Test(timeout = 10_000) fun anOlderRefreshCannotUndoAnAcknowledgedSwitchOrItsCredentialDraft() = runBlocking {
        val original = FeishuBotStatus(appId = "cli_saved", hasSecret = true)
        val bot = FakeBot(original)
        val model = FeishuBotModel(bot)
        model.load()
        model.edit(appId = "cli_draft", appSecret = "draft-secret", domain = "lark")
        val response = CompletableDeferred<FeishuBotStatus>()
        bot.read = { response.await() }
        val refresh = launch(start = CoroutineStart.UNDISPATCHED) { model.load() }
        assertTrue(model.state.value.loading)
        assertFalse(refresh.isCompleted)

        // GET is still pending: the screen permits the switch, and PUT is acknowledged first.
        assertTrue(model.setEnabled(true))
        val confirmed = bot.status
        assertEquals(confirmed, model.state.value.status)
        response.complete(original)
        refresh.join()

        val state = model.state.value
        assertEquals(confirmed, state.status)
        assertEquals("cli_draft", state.appId)
        assertEquals("draft-secret", state.appSecret)
        assertEquals("lark", state.domain)
        assertFalse(state.loading)
        assertFalse(state.saving)
        assertNull(state.error)
        assertEquals(listOf(FeishuBotUpdate(enabled = true)), bot.updates)
    }

    @Test(timeout = 10_000) fun anOlderReadFailureCannotReplaceSaveSuccessAndTheNextRefreshStillWorks() = runBlocking {
        val bot = FakeBot(FeishuBotStatus(appId = "cli_saved", hasSecret = true))
        val model = FeishuBotModel(bot)
        model.load()
        val response = CompletableDeferred<FeishuBotStatus>()
        bot.read = { response.await() }
        val refresh = launch(start = CoroutineStart.UNDISPATCHED) { model.load() }
        assertTrue(model.setEnabled(true))
        response.completeExceptionally(HubFailure(HubError.Server, "old read failed", status = 503))
        refresh.join()
        assertEquals(bot.status, model.state.value.status)
        assertNull(model.state.value.error)
        assertFalse(model.state.value.loading)

        bot.read = null
        bot.status = bot.status.copy(enabled = false, appId = "cli_remote", domain = "lark")
        model.load()
        assertEquals(bot.status, model.state.value.status)
        assertEquals("cli_remote", model.state.value.appId)
        assertEquals("lark", model.state.value.domain)
        assertTrue(model.setEnabled(true))
        assertTrue(model.setEnabled(false))
        assertEquals(listOf(true, true, false), bot.updates.map { it.enabled })
        assertFalse(model.state.value.saving)
    }

    @Test(timeout = 10_000) fun anOlderRefreshCannotRestoreCredentialsAfterTheyWereSaved() = runBlocking {
        val original = FeishuBotStatus(appId = "cli_old", hasSecret = true)
        val bot = FakeBot(original)
        val model = FeishuBotModel(bot)
        model.load()
        val response = CompletableDeferred<FeishuBotStatus>()
        bot.read = { response.await() }
        val refresh = launch(start = CoroutineStart.UNDISPATCHED) { model.load() }
        model.edit(appId = "cli_new", appSecret = "new-secret", domain = "lark")
        assertTrue(model.saveCredentials())
        val confirmed = model.state.value
        response.complete(original)
        refresh.join()
        assertEquals(confirmed.copy(loading = false), model.state.value)
        assertEquals("cli_new", model.state.value.appId)
        assertEquals("", model.state.value.appSecret)
        assertFalse(model.state.value.changed)
        assertEquals(listOf(FeishuBotUpdate(appId = "cli_new", appSecret = "new-secret", domain = "lark")), bot.updates)
    }

    @Test(timeout = 10_000) fun aReadStartedDuringSaveCannotPublishBeforeOrAfterItsAcknowledgement() = runBlocking {
        for (readFinishesFirst in listOf(true, false)) {
            val original = FeishuBotStatus(appId = "cli_saved", hasSecret = true)
            val bot = FakeBot(original)
            val model = FeishuBotModel(bot)
            model.load()
            model.edit(appSecret = "draft-secret", domain = "lark")
            val write = CompletableDeferred<Unit>()
            bot.beforeUpdate = { write.await() }
            val saving = async(start = CoroutineStart.UNDISPATCHED) { model.setEnabled(true) }
            assertTrue(model.state.value.saving)
            assertFalse(model.setEnabled(false)) // Duplicate writes still use the existing save guard.
            val read = CompletableDeferred<FeishuBotStatus>()
            bot.read = { read.await() }
            val refresh = launch(start = CoroutineStart.UNDISPATCHED) { model.load() }
            val stale = original.copy(appId = "cli_stale", enabled = false)
            if (readFinishesFirst) {
                read.complete(stale)
                refresh.join()
                assertEquals(original, model.state.value.status)
                assertTrue(model.state.value.saving)
            }
            write.complete(Unit)
            assertTrue(saving.await())
            if (!readFinishesFirst) {
                read.complete(stale)
                refresh.join()
            }
            assertEquals(bot.status, model.state.value.status)
            assertEquals("draft-secret", model.state.value.appSecret)
            assertEquals("lark", model.state.value.domain)
            assertFalse(model.state.value.saving)
            assertFalse(model.state.value.loading)
            assertEquals(listOf(FeishuBotUpdate(enabled = true)), bot.updates)
            bot.read = null
            model.load()
            assertEquals(bot.status, model.state.value.status)
        }
    }

    @Test(timeout = 10_000) fun aFailedSaveKeepsItsErrorAndDraftAcrossAnOlderReadAndCanBeRetried() = runBlocking {
        val original = FeishuBotStatus(appId = "cli_saved", hasSecret = true)
        val bot = FakeBot(original)
        val model = FeishuBotModel(bot)
        model.load()
        model.edit(appSecret = "draft-secret")
        val read = CompletableDeferred<FeishuBotStatus>()
        bot.read = { read.await() }
        val refresh = launch(start = CoroutineStart.UNDISPATCHED) { model.load() }
        bot.refuse = "save refused"
        assertFalse(model.setEnabled(true))
        val error = model.state.value.error
        assertNotNull(error)
        read.complete(original.copy(appId = "cli_stale"))
        refresh.join()
        assertEquals(original, model.state.value.status)
        assertEquals(error, model.state.value.error)
        assertEquals("draft-secret", model.state.value.appSecret)
        assertFalse(model.state.value.saving)
        assertFalse(model.state.value.loading)
        bot.refuse = null
        assertTrue(model.setEnabled(true))
        bot.read = null
        model.load()
        assertEquals(bot.status, model.state.value.status)
        assertNull(model.state.value.error)
        assertEquals("draft-secret", model.state.value.appSecret)
        assertEquals(listOf(FeishuBotUpdate(enabled = true), FeishuBotUpdate(enabled = true)), bot.updates)
    }

    @Test(timeout = 10_000) fun onlyTheLatestRefreshCanPublishItsStatusOrError() = runBlocking {
        for (olderFails in listOf(false, true)) {
            val bot = FakeBot(FeishuBotStatus(appId = "cli_saved", hasSecret = true))
            val model = FeishuBotModel(bot)
            model.load()
            val old = CompletableDeferred<FeishuBotStatus>()
            bot.read = { old.await() }
            val older = launch(start = CoroutineStart.UNDISPATCHED) { model.load() }
            val latest = CompletableDeferred<FeishuBotStatus>()
            bot.read = { latest.await() }
            val newer = launch(start = CoroutineStart.UNDISPATCHED) { model.load() }
            val current = bot.status.copy(appId = "cli_latest", enabled = true)
            latest.complete(current)
            newer.join()
            assertFalse(model.state.value.loading)
            if (olderFails) old.completeExceptionally(HubFailure(HubError.Server, "stale failure", status = 503))
            else old.complete(bot.status)
            older.join()
            assertEquals(current, model.state.value.status)
            assertEquals("cli_latest", model.state.value.appId)
            assertNull(model.state.value.error)
            assertTrue(bot.updates.isEmpty())
        }
    }

    @Test(timeout = 10_000) fun anOlderRefreshCannotEndTheLatestLoadingIndicator() = runBlocking {
        val bot = FakeBot(FeishuBotStatus(appId = "cli_saved", hasSecret = true))
        val model = FeishuBotModel(bot)
        model.load()
        val old = CompletableDeferred<FeishuBotStatus>()
        bot.read = { old.await() }
        val older = launch(start = CoroutineStart.UNDISPATCHED) { model.load() }
        val latest = CompletableDeferred<FeishuBotStatus>()
        bot.read = { latest.await() }
        val newer = launch(start = CoroutineStart.UNDISPATCHED) { model.load() }
        old.complete(bot.status.copy(appId = "cli_stale"))
        older.join()
        assertTrue(model.state.value.loading)
        assertEquals("cli_saved", model.state.value.appId)
        latest.complete(bot.status.copy(appId = "cli_latest"))
        newer.join()
        assertFalse(model.state.value.loading)
        assertEquals("cli_latest", model.state.value.appId)
        assertTrue(bot.updates.isEmpty())
    }

    @Test(timeout = 10_000) fun aFailedLatestRefreshKeepsItsErrorUntilAFreshRetry() = runBlocking {
        val bot = FakeBot(FeishuBotStatus(appId = "cli_saved", hasSecret = true))
        val model = FeishuBotModel(bot)
        model.load()
        val old = CompletableDeferred<FeishuBotStatus>()
        bot.read = { old.await() }
        val older = launch(start = CoroutineStart.UNDISPATCHED) { model.load() }
        bot.read = { throw HubFailure(HubError.Server, "latest read failed", status = 503) }
        model.load()
        val error = model.state.value.error
        assertNotNull(error)
        assertFalse(model.state.value.loading)
        old.complete(bot.status.copy(appId = "cli_stale"))
        older.join()
        assertEquals(error, model.state.value.error)
        assertEquals(bot.status, model.state.value.status)
        bot.read = null
        bot.status = bot.status.copy(enabled = true, appId = "cli_recovered")
        model.load()
        assertEquals(bot.status, model.state.value.status)
        assertEquals("cli_recovered", model.state.value.appId)
        assertNull(model.state.value.error)
        assertFalse(model.state.value.loading)
        assertTrue(bot.updates.isEmpty())
    }

    @Test(timeout = 10_000) fun cancelledReadsAndWritesSettleAndAllowNewRequests() = runBlocking {
        val bot = FakeBot(FeishuBotStatus(appId = "cli_saved", hasSecret = true))
        val model = FeishuBotModel(bot)
        model.load()
        bot.read = { CompletableDeferred<FeishuBotStatus>().await() }
        val refresh = launch(start = CoroutineStart.UNDISPATCHED) { model.load() }
        refresh.cancelAndJoin()
        assertTrue(refresh.isCancelled)
        assertFalse(model.state.value.loading)
        assertNull(model.state.value.error)
        bot.beforeUpdate = { CompletableDeferred<Unit>().await() }
        val saving = launch(start = CoroutineStart.UNDISPATCHED) { model.setEnabled(true) }
        saving.cancelAndJoin()
        assertTrue(saving.isCancelled)
        assertFalse(model.state.value.saving)
        assertNull(model.state.value.error)
        bot.beforeUpdate = null
        bot.read = null
        assertTrue(model.setEnabled(true))
        model.load()
        assertEquals(bot.status, model.state.value.status)
        assertEquals(listOf(FeishuBotUpdate(enabled = true), FeishuBotUpdate(enabled = true)), bot.updates)
    }

    @Test(timeout = 10_000) fun anEarlierApiModelsResponseCannotChangeTheCurrentApisDraft() = runBlocking {
        val oldBot = FakeBot(FeishuBotStatus(appId = "cli_previous", hasSecret = true))
        val oldModel = FeishuBotModel(oldBot)
        oldModel.load()
        val read = CompletableDeferred<FeishuBotStatus>()
        oldBot.read = { read.await() }
        val oldRefresh = launch(start = CoroutineStart.UNDISPATCHED) { oldModel.load() }
        // The screen remembers the model by API, so a different pairing gets a separate model.
        val bot = FakeBot(FeishuBotStatus(appId = "cli_current", hasSecret = true))
        val model = FeishuBotModel(bot)
        model.load()
        model.edit(appId = "cli_draft", appSecret = "current-secret", domain = "lark")
        assertTrue(model.setEnabled(true))
        val current = model.state.value
        read.complete(oldBot.status.copy(appId = "cli_previous_remote"))
        oldRefresh.join()
        assertEquals(current, model.state.value)
        assertEquals(listOf(FeishuBotUpdate(enabled = true)), bot.updates)
        assertTrue(oldBot.updates.isEmpty())
    }

    @Test fun theResolvedDomainMapsBackToThePicker() {
        assertEquals("feishu", FeishuBotState.domainChoice("https://open.feishu.cn"))
        assertEquals("feishu", FeishuBotState.domainChoice(""))
        assertEquals("lark", FeishuBotState.domainChoice("https://larksuite.com"))
        assertEquals("https://open.example.com", FeishuBotState.domainChoice("https://open.example.com"))
        val same = FeishuBotState(status = FeishuBotStatus(appId = "cli_a1", domain = "https://open.feishu.cn", hasSecret = true),
            appId = "cli_a1", domain = "feishu")
        assertFalse(same.canSave) // Feishu is what the hub already uses
    }

    @Test fun credentialsFromHubJsonNeedTheSecretTyped() {
        // hub.json's secret isn't the hub's to reuse for a saved copy: updateBot answers needs_secret.
        val fromConfig = FeishuBotState(status = FeishuBotStatus(appId = "cli_a1", domain = "https://open.feishu.cn", hasSecret = true, fromConfig = true),
            appId = "cli_a1", domain = "lark")
        assertFalse(fromConfig.canSave)
        assertTrue(fromConfig.copy(appSecret = "s3cret").canSave)
    }

    @Test fun anotherAppIdNeedsItsSecretAndSaysThePairingGoes() {
        val paired = FeishuBotState(status = FeishuBotStatus(appId = "cli_a1", hasSecret = true, owner = FeishuBotOwner("示例用户", 1)),
            appId = "cli_other")
        assertFalse(paired.canSave) // the old secret won't verify another app
        assertTrue(paired.unpairs)
        assertTrue(paired.copy(appSecret = "s3cret").canSave)
        assertFalse(paired.copy(appId = "cli_a1", domain = "lark").unpairs)
    }

    @Test fun aRefreshTakesTheHubsCredentialsUnlessBeingTyped() = runBlocking {
        val bot = FakeBot(FeishuBotStatus(hasSecret = true, appId = "cli_old"))
        val model = FeishuBotModel(bot)
        model.load()
        bot.status = bot.status.copy(appId = "cli_new") // changed on the web
        model.load()
        assertEquals("cli_new", model.state.value.appId)
        model.edit(appId = "cli_typing")
        bot.status = bot.status.copy(appId = "cli_newer")
        model.load()
        assertEquals("cli_typing", model.state.value.appId)
    }

    @Test fun olderHubDisablesTokenSourceAndKeepsExistingBehavior() = runBlocking {
        val bot = FakeBot(FeishuBotStatus(enabled = true, appId = "cli_old", hasSecret = true, connected = true))
        val model = FeishuBotModel(bot)
        model.load()
        val state = model.state.value
        assertFalse(state.supportsTokenSource)
        assertFalse(state.extensionSelected)
        assertFalse(state.usesExtension)
        assertFalse(state.appLocked)
        model.selectTokenSource(FeishuTokenSource.Extension)
        assertEquals(FeishuTokenSource.Secret, model.state.value.tokenSource)
    }

    @Test fun noInstalledProvidersKeepsExtensionDisabled() = runBlocking {
        val bot = FakeBot(
            FeishuBotStatus(
                enabled = true,
                appId = "cli_saved",
                hasSecret = true,
                configured = true,
                secretStored = true,
                tokenSource = FeishuTokenSource.Secret,
                tokenProviders = emptyList(),
            ),
        )
        val model = FeishuBotModel(bot)
        model.load()
        val state = model.state.value
        assertTrue(state.supportsTokenSource)
        assertFalse(state.canSelectExtensionSource)
        assertFalse(state.extensionSelected)
        model.selectTokenSource(FeishuTokenSource.Extension)
        assertEquals(FeishuTokenSource.Secret, model.state.value.tokenSource)
    }

    @Test fun switchingToExtensionTestsFirstAndSwitchesOnSuccess() = runBlocking {
        val provider = FeishuTokenProvider("example-tokens/lark", "Example tokens", "example-tokens")
        val bot = FakeBot(
            FeishuBotStatus(
                enabled = true,
                appId = "cli_saved",
                domain = "https://open.feishu.cn",
                hasSecret = true,
                configured = true,
                secretStored = true,
                tokenSource = FeishuTokenSource.Secret,
                tokenProviders = listOf(provider),
                owner = FeishuBotOwner("示例用户", 1),
            ),
        )
        val model = FeishuBotModel(bot)
        model.load()
        assertTrue(model.state.value.canSelectExtensionSource)
        model.selectTokenSource(FeishuTokenSource.Extension)
        assertTrue(model.state.value.extensionSelected)
        assertEquals(provider.id, model.state.value.tokenProvider)
        assertFalse(model.state.value.canSave)
        assertTrue(model.state.value.canSubmitTokenSource)
        assertFalse(model.state.value.isTestingActiveProvider)

        // Switching with a different App ID warns about unpairing.
        model.edit(appId = "cli_other")
        assertTrue(model.state.value.unpairs)
        model.edit(appId = "cli_saved")
        assertFalse(model.state.value.unpairs)

        // Blank App ID disables Test and switch.
        model.edit(appId = "   ")
        assertFalse(model.state.value.canSubmitTokenSource)
        model.edit(appId = "cli_saved")

        assertEquals(TokenSourceResult.Switched, model.submitTokenSource())
        assertEquals(listOf(TokenSwitchCall(provider.id, "cli_saved", "feishu")), bot.tokenSwitches)
        assertTrue(bot.updates.isEmpty())
        val after = model.state.value
        assertTrue(after.usesExtension)
        assertTrue(after.appLocked)
        assertTrue(after.isTestingActiveProvider)
        assertNull(after.tokenError)
        assertEquals(1_765_000_010L, after.status?.validTokenStatus?.at)
    }

    @Test fun failedSwitchShowsHubErrorAndLeavesSavedSourceUnchanged() = runBlocking {
        val provider = FeishuTokenProvider("example-tokens/lark", "Example tokens", "example-tokens")
        val hubWords = "The extension couldn't get a working token for this app, so nothing was changed: app not configured"
        val bot = FakeBot(
            FeishuBotStatus(
                enabled = true,
                appId = "cli_saved",
                hasSecret = true,
                configured = true,
                secretStored = true,
                tokenSource = FeishuTokenSource.Secret,
                tokenProviders = listOf(provider),
            ),
        ).apply { refuseTokenSource = hubWords }
        val model = FeishuBotModel(bot)
        model.load()
        model.selectTokenSource(FeishuTokenSource.Extension)
        assertEquals(TokenSourceResult.None, model.submitTokenSource())
        val after = model.state.value
        assertFalse(after.usesExtension)
        assertEquals(FeishuTokenSource.Extension, after.tokenSource)
        // Hub's localized error sentence is shown directly without double-prefixing.
        assertEquals(UiText.Plain(hubWords), after.tokenError)
        assertTrue(bot.updates.isEmpty())

        // Transport failures without hub words still carry the token-test context wrapper.
        bot.refuseTokenSource = null
        bot.tokenSourceFailure = HubFailure(HubError.Unreachable)
        assertEquals(TokenSourceResult.None, model.submitTokenSource())
        val transportError = model.state.value.tokenError as UiText.Res
        assertEquals(R.string.settings_feishu_bot_token_test_failed_with, transportError.id)
    }

    @Test fun extensionModeTestsAgainSwitchesProvidersAndRequiresSecretToSwitchBack() = runBlocking {
        val p1 = FeishuTokenProvider("ext/one", "Provider One", "ext")
        val p2 = FeishuTokenProvider("ext/two", "Provider Two", "ext")
        val bot = FakeBot(
            FeishuBotStatus(
                enabled = true,
                appId = "cli_saved",
                domain = "https://open.feishu.cn",
                hasSecret = true,
                configured = true,
                secretStored = false,
                tokenSource = FeishuTokenSource.Extension,
                tokenProvider = p1.id,
                tokenProviderName = p1.name,
                tokenProviders = listOf(p1, p2),
                tokenStatus = FeishuTokenStatus(at = 1_765_000_000L, ok = true, call = "tenant"),
                configSecretIgnored = true,
            ),
        )
        val model = FeishuBotModel(bot)
        model.load()
        assertTrue(model.state.value.usesExtension)
        assertTrue(model.state.value.appLocked)
        assertTrue(model.state.value.isTestingActiveProvider)

        // "Test again" uses POST /token-source/test without calling setTokenSource.
        assertEquals(TokenSourceResult.Tested, model.submitTokenSource())
        assertEquals(1, bot.tokenTests)
        assertTrue(bot.tokenSwitches.isEmpty())

        // Choosing another provider while already in extension mode keeps app_id/domain omitted on the request.
        model.selectTokenProvider(p2.id)
        assertFalse(model.state.value.isTestingActiveProvider)
        assertEquals(TokenSourceResult.Switched, model.submitTokenSource())
        assertEquals(listOf(TokenSwitchCall(p2.id, null, null)), bot.tokenSwitches)
        assertEquals(p2.id, model.state.value.status?.activeTokenProvider)

        // Switching back to App Secret unlocks the form and requires a secret because secretStored is false.
        model.selectTokenSource(FeishuTokenSource.Secret)
        assertFalse(model.state.value.appLocked)
        assertFalse(model.state.value.extensionSelected)
        assertTrue(model.state.value.needsSecret)
        assertFalse(model.state.value.canSave)

        model.edit(appSecret = "restored-secret")
        assertTrue(model.state.value.canSave)
        assertTrue(model.saveCredentials())
        assertEquals(FeishuBotUpdate(appId = "cli_saved", appSecret = "restored-secret", domain = "feishu"), bot.updates.single())
        assertFalse(model.state.value.usesExtension)
        assertEquals(FeishuTokenSource.Secret, model.state.value.tokenSource)
    }

    @Test fun cancellingSecretSwitchInExtensionModeRestoresLockedAppAndDoesNotLeakDraft() = runBlocking {
        val p1 = FeishuTokenProvider("ext/one", "Provider One", "ext")
        val p2 = FeishuTokenProvider("ext/two", "Provider Two", "ext")
        val bot = FakeBot(
            FeishuBotStatus(
                enabled = true,
                appId = "cli_saved",
                domain = "https://open.feishu.cn",
                hasSecret = true,
                configured = true,
                secretStored = false,
                tokenSource = FeishuTokenSource.Extension,
                tokenProvider = p1.id,
                tokenProviderName = p1.name,
                tokenProviders = listOf(p1, p2),
                owner = FeishuBotOwner("示例用户", 1),
            ),
        )
        val model = FeishuBotModel(bot)
        model.load()
        assertTrue(model.state.value.appLocked)

        // Temporarily switch to App Secret and edit App ID, platform, and secret without saving.
        model.selectTokenSource(FeishuTokenSource.Secret)
        assertFalse(model.state.value.appLocked)
        model.edit(appId = "cli_dirty_draft", domain = "lark", appSecret = "unsaved-secret")
        assertTrue(model.state.value.changed)
        assertTrue(model.state.value.formDirty)

        // Cancel by switching back to extension mode: locked App ID & platform restore to the hub's saved app.
        model.selectTokenSource(FeishuTokenSource.Extension)
        val restored = model.state.value
        assertTrue(restored.appLocked)
        assertEquals("cli_saved", restored.appId)
        assertEquals("feishu", restored.domain)
        assertEquals("", restored.appSecret)
        assertFalse(restored.changed)
        assertFalse(restored.formDirty)
        assertFalse(restored.unpairs)

        // Switching to the second provider must not send the discarded draft App ID / platform.
        model.selectTokenProvider(p2.id)
        assertEquals(TokenSourceResult.Switched, model.submitTokenSource())
        assertEquals(listOf(TokenSwitchCall(p2.id, null, null)), bot.tokenSwitches)
        assertEquals("cli_saved", model.state.value.status?.appId)
        assertEquals("https://open.feishu.cn", model.state.value.status?.domain)
    }

    @Test fun extensionModeCountsAsConfiguredWithoutStoredSecretAndKeepsRemovedProviderVisible() = runBlocking {
        val status = FeishuBotStatus(
            enabled = true,
            appId = "cli_ext",
            hasSecret = false,
            configured = true,
            secretStored = false,
            connected = true,
            tokenSource = FeishuTokenSource.Extension,
            tokenProvider = "gone/provider",
            tokenProviderName = "Removed Provider",
            tokenProviders = emptyList(),
        )
        assertTrue(status.isConfigured)
        assertFalse(status.isSecretStored)
        val res = ApplicationProvider.getApplicationContext<Context>().resources
        assertEquals(res.getString(R.string.settings_feishu_bot_state_connected_unpaired), feishuBotState(res, status, loading = false))

        val model = FeishuBotModel(FakeBot(status))
        model.load()
        assertTrue(model.state.value.canSelectExtensionSource)
        assertEquals("Removed Provider", model.state.value.selectedTokenProviderName)
        assertEquals(listOf("gone/provider"), model.state.value.tokenProviderOptions.map { it.id })
    }
}
