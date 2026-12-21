package persona.feature.settings

import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.runner.RunWith
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import persona.core.contracts.api.*
import persona.core.contracts.generated.HubUpgradeAffected
import persona.core.contracts.generated.HubUpgradeCategory
import persona.core.contracts.generated.HubUpgradeCheck
import persona.core.contracts.generated.HubUpgradeClient
import persona.core.contracts.generated.HubUpgradeCode
import persona.core.contracts.generated.HubUpgradeEpoch
import persona.core.contracts.generated.HubUpgradeNextStep
import persona.core.contracts.generated.HubUpgradeRisk
import persona.core.contracts.generated.HubUpgradeSeverity
import persona.core.contracts.generated.HubUpgradeStatus
import persona.core.designsystem.JLoadable
import persona.core.hub.HubError
import persona.core.hub.HubFailure

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class HubUpdateStateTest {
    private val res = RuntimeEnvironment.getApplication().resources
    private val current = HubUpdateStatus(version = "1.42.0", build = 420, channel = "release", canUpdate = true, state = "idle")
    private val newer = current.copy(state = "available", latest = HubRelease("1.43.0", 431, newer = true, notes = "更快的同步"))

    private class FakeUpdates(var status: HubUpdateStatus, var history: List<HubUpdateRecord> = emptyList()) : HubUpdates {
        val calls = mutableListOf<String>()
        var fail: Exception? = null
        var failSettings: Exception? = null
        var failCancel: Exception? = null
        var historyReads = 0
        var next: HubUpdateStatus? = null
        var nextCheck: HubUpdateStatus? = null
        override suspend fun status(): HubUpdateStatus { calls += "status"; fail?.let { throw it }; return status }
        override suspend fun check(): HubUpdateStatus { calls += "check"; fail?.let { throw it }; return nextCheck ?: next ?: status }
        override suspend fun check(preview: Boolean): HubUpdateStatus {
            calls += "check preview=$preview"
            fail?.let { throw it }
            return nextCheck ?: next ?: status
        }
        override suspend fun start(now: Boolean): HubUpdateStatus { calls += "start now=$now"; fail?.let { throw it }; return next ?: status }
        override suspend fun start(now: Boolean, confirmClientCompat: String?): HubUpdateStatus {
            calls += "start now=$now confirm=$confirmClientCompat"
            fail?.let { throw it }
            return next ?: status
        }
        override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?): HubUpdateStatus {
            calls += "settings auto=$auto seen=$noticeSeen"; (failSettings ?: fail)?.let { throw it }; return next ?: status
        }
        override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?, hideUpdateNotice: Boolean?): HubUpdateStatus {
            calls += "settings auto=$auto seen=$noticeSeen hide=$hideUpdateNotice"; (failSettings ?: fail)?.let { throw it }; return next ?: status
        }
        override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?, hideUpdateNotice: Boolean?, source: String?): HubUpdateStatus {
            calls += "settings source=$source"; (failSettings ?: fail)?.let { throw it }; return next ?: status
        }
        override suspend fun cancel(): HubUpdateStatus {
            calls += "cancel"; (failCancel ?: fail)?.let { throw it }; return next ?: status
        }
        override suspend fun history(): List<HubUpdateRecord> { historyReads++; return history }
    }

    @Test fun loadsTheStatusAndTheHistory() = runBlocking {
        val api = FakeUpdates(newer, listOf(HubUpdateRecord("1.41.0", "1.42.0", 420, result = "updated")))
        val model = HubUpdateModel(api)
        model.load()
        val s = model.state.value
        assertEquals(newer, s.status)
        assertEquals(1, s.history.size)
        assertNull(s.error)
    }

    @Test fun aHubFromBeforeUpdatesSaysSo() = runBlocking {
        val api = FakeUpdates(current).apply { fail = HubUpdatesUnsupported() }
        val model = HubUpdateModel(api)
        model.load()
        assertTrue(model.state.value.unsupported)
        assertNull(model.state.value.status)
    }

    @Test fun aFailedReadSaysWhy() = runBlocking {
        val api = FakeUpdates(current).apply { fail = HubFailure(HubError.Server, "数据库没连上", 500) }
        val model = HubUpdateModel(api)
        model.load()
        assertEquals("读不到 Hub 的版本：数据库没连上", model.state.value.error?.resolve(res))
    }

    @Test fun startsAndShowsTheHubsRefusal() = runBlocking {
        val api = FakeUpdates(newer)
        val model = HubUpdateModel(api)
        model.load()
        api.next = newer.copy(state = "waiting_idle")
        model.update(now = false)
        assertEquals("waiting_idle", model.state.value.status?.state)
        model.update(now = true)
        api.fail = HubFailure(HubError.Server, "正在更新", 409)
        model.update(now = false)
        assertEquals(listOf("status", "start now=false", "start now=true", "start now=false"), api.calls)
        assertEquals("没能开始更新：正在更新", model.state.value.actionError?.resolve(res))
        assertFalse(model.state.value.sending)
    }

    @Test fun settingsAndTheNotice() = runBlocking {
        val api = FakeUpdates(current.copy(auto = true, autoNotice = true, hideUpdateNotice = false))
        val model = HubUpdateModel(api)
        model.load()
        api.next = current.copy(auto = false, hideUpdateNotice = false)
        model.setAuto(false)
        model.noticeSeen()
        api.next = current.copy(auto = false, hideUpdateNotice = true)
        model.setHideUpdateNotice(true)
        assertEquals(
            listOf(
                "status",
                "settings auto=false seen=null",
                "settings auto=null seen=true",
                "settings auto=null seen=null hide=true",
            ),
            api.calls,
        )
        assertFalse(model.state.value.status!!.auto)
        assertEquals(true, model.state.value.status!!.hideUpdateNotice)
    }

    @Test fun anUpdateThatEndsReadsTheHistoryAgain() = runBlocking {
        val api = FakeUpdates(current.copy(state = "confirming"))
        val model = HubUpdateModel(api)
        model.load()
        val reads = api.historyReads
        model.receive(current.copy(state = "confirming"))
        assertEquals(reads, api.historyReads)
        api.history = listOf(HubUpdateRecord("1.42.0", "1.43.0", 431, result = "updated"))
        model.receive(current.copy(version = "1.43.0", state = "updated"))
        assertEquals(reads + 1, api.historyReads)
        assertEquals("1.43.0", model.state.value.history.single().toVersion)
        // The same state again is not another end.
        model.receive(current.copy(version = "1.43.0", state = "updated"))
        assertEquals(reads + 1, api.historyReads)
    }

    @Test fun checkFailureIsShownAndCheckingEnds() = runBlocking {
        val api = FakeUpdates(current)
        val model = HubUpdateModel(api)
        model.load()
        api.fail = HubFailure(HubError.Server, "查不了新版本：超时", 502)
        model.check()
        assertEquals("检查失败：查不了新版本：超时", model.state.value.actionError?.resolve(res))
        assertFalse(model.state.value.checking)
    }

    // A hub_update push that lands while the page is still asking is newer than the answer that follows it.
    @Test fun aPushDuringTheFirstReadIsKept() = runBlocking {
        lateinit var model: HubUpdateModel
        val pushed = current.copy(state = "downloading")
        val api = object : HubUpdates {
            override suspend fun status(): HubUpdateStatus { model.apply(pushed); return current }
            override suspend fun check() = current
            override suspend fun start(now: Boolean) = current
            override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?) = current
            override suspend fun history() = emptyList<HubUpdateRecord>()
        }
        model = HubUpdateModel(api)
        model.load()
        assertEquals("downloading", model.state.value.status?.state)
    }

    // The same words as iOS HubUpdateStatus / the web's lib/hub-update.ts.
    @Test fun texts() {
        assertEquals("发布版", HubUpdateText.channel("release", res))
        assertEquals("Docker", HubUpdateText.channel("docker", res))
        assertEquals("开发版", HubUpdateText.channel("dev", res))
        assertEquals("等助手和 Agent 空闲", HubUpdateText.state(current.copy(state = "waiting_idle"), res))
        assertEquals("等 2 个在忙的结束", HubUpdateText.state(current.copy(state = "waiting_idle", busy = listOf(HubUpdateBusy(), HubUpdateBusy())), res))
        assertEquals("已是最新", HubUpdateText.state(current, res))
        assertEquals("1.42.0", HubUpdateText.summary(current, res))
        assertEquals("有新版本", HubUpdateText.summary(newer, res))
        assertEquals("有新镜像", HubUpdateText.summary(newer.copy(channel = "docker"), res))
        assertEquals("正在下载", HubUpdateText.summary(newer.copy(state = "downloading"), res))
        assertNull(HubUpdateText.summary(null, res))
        assertEquals("没有自动装", HubUpdateText.record("held", res))
        assertEquals("没更新成功", HubUpdateText.record("failed", res))
    }

    @Test fun whatTheUpdateGroupShows() {
        assertEquals(HubUpdateView.Docker, HubUpdateText.view(current.copy(channel = "docker", canUpdate = false), res))
        assertEquals(HubUpdateView.Cannot("这个 Hub 不会自己更新：开发版。"), HubUpdateText.view(current.copy(canUpdate = false, whyNot = "开发版"), res))
        assertEquals(HubUpdateView.Cannot("这个 Hub 不会自己更新。"), HubUpdateText.view(current.copy(canUpdate = false), res))
        assertEquals(HubUpdateView.Newer(false), HubUpdateText.view(newer, res))
        assertEquals(HubUpdateView.Newer(true), HubUpdateText.view(newer.copy(state = "downloading"), res))
        assertEquals(HubUpdateView.Working, HubUpdateText.view(current.copy(state = "restarting"), res))
        assertEquals(HubUpdateView.Current, HubUpdateText.view(current, res))
    }

    @Test fun warningsUnderANewerRelease() {
        assertNull(HubUpdateText.latestWarning(current, res))
        assertNull(HubUpdateText.latestWarning(newer, res))
        assertEquals("这一版上次装完起不来，已经回滚过；自动更新不会再装它。",
            HubUpdateText.latestWarning(newer.copy(latest = newer.latest!!.copy(bad = true)), res))
        val held = newer.copy(latest = newer.latest!!.copy(held = "代码比 hub 旧"))
        // Held matters only while auto-update is on: off, nothing installs by itself anyway.
        assertNull(HubUpdateText.latestWarning(held, res))
        assertEquals("自动更新不会装这一版：代码比 hub 旧。确认没问题可以手动更新。", HubUpdateText.latestWarning(held.copy(auto = true), res))
    }

    @Test fun updateTimesUseThePagesLanguageForChecksReleasesAndHistory() {
        val context = RuntimeEnvironment.getApplication()
        val now = java.time.Instant.parse("2026-01-02T12:00:00Z")
        val at = "2026-01-02T09:00:00Z"
        val status = newer.copy(lastCheck = at, latest = newer.latest!!.copy(released = at))
        val record = HubUpdateRecord("1.0", "1.1", result = "updated", started = now.toString(), ended = at)
        for (language in listOf("zh", "en", "ja")) {
            val config = android.content.res.Configuration(context.resources.configuration).apply {
                setLocale(java.util.Locale.forLanguageTag(language))
            }
            val resources = context.createConfigurationContext(config).resources
            val ago = resources.getQuantityString(R.plurals.settings_src_hours_ago, 3, 3)
            assertEquals(language, ago, HubUpdateText.lastCheck(status, resources, now))
            assertEquals(language, ago, HubUpdateText.recordTime(record, resources, now))
            assertEquals(language, ago, HubUpdateText.recordTime(record.copy(ended = null, started = at), resources, now))
            assertEquals(language, resources.getString(R.string.settings_hub_update_released, ago),
                HubUpdateText.released(status, resources, now))
            assertNull(HubUpdateText.lastCheck(status.copy(lastCheck = "invalid"), resources, now))
            assertNull(HubUpdateText.recordTime(record.copy(ended = "invalid"), resources, now))
        }
    }

    @Test fun aDockerHubsSteps() {
        val docker = current.copy(channel = "docker", canUpdate = false, image = HubImage("ghcr.io/example/persona", "1.42.0", pinned = true))
        val (none, plain) = HubUpdateText.dockerSteps(docker, res)
        assertNull(none)
        assertEquals(listOf(HubUpdateText.DockerCommand), plain.map { it.copy })
        val withNew = docker.copy(latest = HubRelease("1.43.0", newer = true))
        val (headline, pinned) = HubUpdateText.dockerSteps(withNew, res)
        assertEquals("新镜像 1.43.0", headline)
        assertEquals(listOf("ghcr.io/example/persona:1.43.0", HubUpdateText.DockerCommand), pinned.map { it.copy })
        val (_, latestTag) = HubUpdateText.dockerSteps(withNew.copy(image = docker.image!!.copy(tag = "latest", pinned = false)), res)
        assertEquals(listOf(HubUpdateText.DockerCommand), latestTag.map { it.copy })
    }

    @Test fun theLoadableFollowsStatusErrorAndReading() {
        assertEquals(JLoadable.Loading, HubUpdateState().loadable(null))
        assertEquals(JLoadable.Failed("down"), HubUpdateState(error = SettingsUiText.Raw("down")).loadable("down"))
        // A retry shows the spinner, not the error it is retrying.
        assertEquals(JLoadable.Loading, HubUpdateState(loading = true, error = SettingsUiText.Raw("down")).loadable("down"))
        assertEquals(JLoadable.Loaded(current), HubUpdateState(status = current).loadable(null))
        assertEquals(JLoadable.Loaded(current, refreshing = true), HubUpdateState(status = current, checking = true).loadable(null))
    }

    @Test fun aFailedReadOverAStatusStaysAsALineOverIt() {
        assertEquals(JLoadable.Loaded(current, failure = "down"), HubUpdateState(status = current, error = SettingsUiText.Raw("down")).loadable("down"))
        assertEquals(JLoadable.Loaded(current), HubUpdateState(status = current, loading = true, error = SettingsUiText.Raw("down")).loadable("down"))
    }

    @Test fun loadingIsOnWhileTheStatusIsReadAndOffAfterAFailure() = runBlocking {
        lateinit var model: HubUpdateModel
        val seen = mutableListOf<Boolean>()
        val api = object : HubUpdates {
            override suspend fun status(): HubUpdateStatus { seen += model.state.value.loading; throw HubFailure(HubError.Server, "数据库没连上", 500) }
            override suspend fun check() = current
            override suspend fun start(now: Boolean) = current
            override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?) = current
            override suspend fun history() = emptyList<HubUpdateRecord>()
        }
        model = HubUpdateModel(api)
        model.load()
        assertEquals(listOf(true), seen)
        assertFalse(model.state.value.loading)
        assertEquals(JLoadable.Failed("读不到 Hub 的版本：数据库没连上"), model.state.value.loadable(model.state.value.error?.resolve(res)))
    }

    @Test fun aRetryThatSucceedsReplacesTheFailureWithTheStatus() = runBlocking {
        val api = FakeUpdates(newer).apply { fail = HubFailure(HubError.Server, "数据库没连上", 500) }
        val model = HubUpdateModel(api)
        model.load()
        assertNotNull(model.state.value.error)
        api.fail = null
        model.load()
        assertNull(model.state.value.error)
        assertEquals(JLoadable.Loaded(newer), model.state.value.loadable(null))
    }

    @Test fun aFailedReloadKeepsTheStatusAlreadyShown() = runBlocking {
        val api = FakeUpdates(newer)
        val model = HubUpdateModel(api)
        model.load()
        api.fail = HubFailure(HubError.Server, "数据库没连上", 500)
        model.load()
        val state = model.state.value
        assertEquals(newer, state.status)
        assertEquals(JLoadable.Loaded(newer, failure = "读不到 Hub 的版本：数据库没连上"), state.loadable(state.error?.resolve(res)))
    }

    @Test fun manualUpdate409OpensCompatConfirmationAndResendsTokenOnConfirm() = runBlocking {
        val clients = listOf(
            HubUpgradeClient(name = "Old Tablet", platform = "ios", version = "0.15.0", online = false, collapsed = true),
            HubUpgradeClient(name = "Home Mac", platform = "macos", version = "0.16.0", online = false, lastSeen = "2026-12-12T00:00:00Z", collapsed = false),
            HubUpgradeClient(name = "My Phone", platform = "android", version = "0.16.0", online = true, collapsed = false),
        )
        val conflictStatus = newer.copy(
            auto = true,
            confirmClientCompat = "scoped-token-99",
            upgrade = HubUpgradeStatus(
                epoch = HubUpgradeEpoch("11111111111111111111111111111111"),
                revision = 2,
                risk = HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 2,
                previouslyIncompatibleCount = 1,
                affectedClients = clients,
            ),
        )
        val api = FakeUpdates(newer)
        val model = HubUpdateModel(api)
        model.load()

        api.fail = HubUpdateConflictException(conflictStatus)
        model.update(now = false)
        assertNull(model.state.value.actionError)
        assertEquals("scoped-token-99", model.state.value.compatConfirm?.token)
        assertEquals(conflictStatus, model.state.value.status)

        // User chooses "Update apps first" -> closes dialog without starting update.
        model.dismissCompatConfirm()
        assertNull(model.state.value.compatConfirm)

        // User triggers again and confirms "Upgrade anyway" -> sends confirm_client_compat token.
        model.update(now = false)
        assertNotNull(model.state.value.compatConfirm)
        api.fail = null
        api.next = newer.copy(state = "downloading", confirmClientCompat = null)
        model.confirmCompatUpdate()
        assertNull(model.state.value.compatConfirm)
        assertEquals("downloading", model.state.value.status?.state)
        assertEquals(
            listOf("status", "start now=false", "start now=false", "start now=false confirm=scoped-token-99"),
            api.calls,
        )

        // Affected clients are partitioned with online first and long-offline collapsed separately.
        val partitioned = HubUpdateText.partitionAffectedClients(clients)
        assertEquals(listOf("My Phone", "Home Mac"), partitioned.primary.map { it.name })
        assertEquals(listOf("Old Tablet"), partitioned.longOffline.map { it.name })
        assertEquals("My Phone · Android", HubUpdateText.clientTitle(partitioned.primary[0], res))
        assertEquals("在线", HubUpdateText.clientStatusLine(partitioned.primary[0], res))
        assertTrue(HubUpdateText.latestWarning(conflictStatus, res)!!.contains("自动更新已暂停"))
    }

    @Test fun hardBlockCannotBeConfirmedOrSkipped() = runBlocking {
        val blockedStatus = newer.copy(
            canUpdate = false,
            error = "数据库迁移校验未通过",
            confirmClientCompat = null,
            upgrade = HubUpgradeStatus(
                epoch = HubUpgradeEpoch("11111111111111111111111111111111"),
                revision = 3,
                risk = HubUpgradeRisk.HardBlock,
            ),
        )
        val api = FakeUpdates(newer)
        val model = HubUpdateModel(api)
        model.load()
        api.fail = HubUpdateConflictException(blockedStatus)
        model.update(now = false)
        assertNull(model.state.value.compatConfirm)
        assertEquals(HubUpdateView.HardBlocked("数据库迁移校验未通过"), HubUpdateText.view(model.state.value.status!!, res))
    }

    @Test fun unknownFutureUpgradeRiskFailsClosedAndCannotBeSkipped() = runBlocking {
        val unknownRiskStatus = newer.copy(
            canUpdate = true,
            auto = true,
            confirmClientCompat = "should-be-ignored-token",
            upgrade = HubUpgradeStatus(
                epoch = HubUpgradeEpoch("11111111111111111111111111111111"),
                revision = 4,
                risk = HubUpgradeRisk.Unknown("future_migration_lock"),
            ),
        )
        assertTrue(unknownRiskStatus.isHardBlocked)
        assertFalse(unknownRiskStatus.isClientCompatWarning)
        assertFalse(unknownRiskStatus.isAutoPausedForClientCompat)
        assertEquals(
            HubUpdateView.HardBlocked(res.getString(R.string.settings_hub_update_hard_blocked)),
            HubUpdateText.view(unknownRiskStatus, res),
        )

        // Even if a 409 returns an unknown future risk with a token, it fails closed with no confirmation dialog.
        val api = FakeUpdates(newer)
        val model = HubUpdateModel(api)
        model.load()
        api.fail = HubUpdateConflictException(unknownRiskStatus)
        model.update(now = false)
        assertNull(model.state.value.compatConfirm)
        assertNull(model.state.value.actionError)
        assertTrue(model.state.value.status!!.isHardBlocked)

        // Subsequent programmatic update calls are also refused client-side while hard-blocked.
        val callsBefore = api.calls.size
        api.fail = null
        model.update(now = true, confirmClientCompat = "should-be-ignored-token")
        assertEquals(callsBefore, api.calls.size)
    }

    @Test fun blockedCandidateCanBeCheckedAgain() = runBlocking {
        val blocked = newer.copy(
            canUpdate = false,
            error = "The compatibility check could not finish.",
            upgrade = HubUpgradeStatus(
                epoch = HubUpgradeEpoch("11111111111111111111111111111111"),
                revision = 1,
                risk = HubUpgradeRisk.HardBlock,
            ),
        )
        assertFalse(HubUpdateText.canCheck(current.copy(canUpdate = false)))
        val api = FakeUpdates(blocked).apply { nextCheck = newer }
        val model = HubUpdateModel(api)
        model.load()
        model.check()
        assertEquals(listOf("status", "check"), api.calls)
        assertEquals(newer, model.state.value.status)
    }

    @Test fun switchesSourceTriggersPreviewCheckAndEnforcesGuards() = runBlocking {
        val withDev = current.copy(
            source = "release",
            supportsPreview = true,
            development = HubUpdateDevelopment(configured = false, why = "Needs Linux or macOS"),
        )
        val api = FakeUpdates(withDev)
        val model = HubUpdateModel(api)
        model.load()

        // Selecting the already-active source or an unconfigured web-dev source is a no-op.
        model.setSource("release")
        model.setSource("web-dev")
        assertEquals(listOf("status"), api.calls)

        // Switching to beta saves source and immediately triggers a read-only preview check.
        val betaSaved = withDev.copy(source = "beta", latest = null, lastCheck = null)
        val betaChecked = betaSaved.copy(state = "available", latest = HubRelease("1.43.0-beta.1", 432, newer = true))
        api.next = betaSaved
        api.nextCheck = betaChecked
        model.setSource("beta")
        assertEquals(listOf("status", "settings source=beta", "check preview=true"), api.calls)
        assertEquals("beta", model.state.value.status?.effectiveSource)
        assertEquals("1.43.0-beta.1", model.state.value.status?.latest?.version)
        assertFalse(model.state.value.savingSource)
        assertFalse(model.state.value.checking)

        // Older hub without development metadata cannot switch sources.
        val legacyApi = FakeUpdates(current.copy(development = null))
        val legacyModel = HubUpdateModel(legacyApi)
        legacyModel.load()
        legacyModel.setSource("beta")
        assertEquals(listOf("status"), legacyApi.calls)
    }

    @Test fun sourceSwitchFailureAndUnsupportedSurfaceErrorsCleanly() = runBlocking {
        val withDev = current.copy(source = "release", development = HubUpdateDevelopment(configured = true, branch = "main"))
        val api = FakeUpdates(withDev)
        val model = HubUpdateModel(api)
        model.load()

        api.failSettings = HubFailure(HubError.Server, "更新进行中", 409)
        model.setSource("beta")
        assertEquals("保存失败：更新进行中", model.state.value.actionError?.resolve(res))
        assertFalse(model.state.value.savingSource)

        api.failSettings = HubUpdateActionUnsupportedException()
        model.setSource("web-dev")
        assertEquals(res.getString(R.string.settings_hub_update_source_unsupported), model.state.value.actionError?.resolve(res))
        assertFalse(model.state.value.savingSource)
    }

    @Test fun cancelInProgressUpdateTransitionsReloadsHistoryAndHandlesErrors() = runBlocking {
        val building = current.copy(
            source = "web-dev",
            state = "building",
            canCancel = true,
            cancelling = false,
            development = HubUpdateDevelopment(configured = true, branch = "main"),
        )
        val api = FakeUpdates(building)
        val model = HubUpdateModel(api)
        model.load()
        val initialHistoryReads = api.historyReads

        api.next = building.copy(cancelling = true)
        model.cancel()
        assertEquals(listOf("status", "cancel"), api.calls)
        assertTrue(model.state.value.status!!.cancelling)
        assertFalse(model.state.value.cancelling)

        // Calling cancel again while already cancelling is ignored.
        model.cancel()
        assertEquals(listOf("status", "cancel"), api.calls)

        // Transitioning from working -> idle (cancelled) reloads update history.
        api.history = listOf(HubUpdateRecord("1.42.0", "1.43.0", 431, result = "cancelled"))
        model.receive(building.copy(state = "idle", canCancel = false, cancelling = false))
        assertEquals(initialHistoryReads + 1, api.historyReads)
        assertEquals("已取消", HubUpdateText.record(model.state.value.history.single().result, res))

        // Failure on cancel surfaces the server error and reconciles status.
        val api2 = FakeUpdates(building)
        val model2 = HubUpdateModel(api2)
        model2.load()
        api2.failCancel = HubFailure(HubError.Server, "已进入重启阶段", 409)
        api2.status = building.copy(state = "restarting", canCancel = false)
        model2.cancel()
        assertEquals("取消更新失败：已进入重启阶段", model2.state.value.actionError?.resolve(res))
        assertEquals("restarting", model2.state.value.status?.state)
        assertFalse(model2.state.value.status!!.canCancel)

        // Older hub 404/405/501 maps to localized unsupported message.
        val api3 = FakeUpdates(building)
        val model3 = HubUpdateModel(api3)
        model3.load()
        api3.failCancel = HubUpdateActionUnsupportedException()
        model3.cancel()
        assertEquals(res.getString(R.string.settings_hub_update_cancel_unsupported), model3.state.value.actionError?.resolve(res))
    }

    @Test fun channelAndCancellingProgressTextsMatchWebAndServer() {
        assertEquals("Beta（预发布）", HubUpdateText.channel("beta", res))
        assertEquals("Web 开发版", HubUpdateText.channel("web-dev", res))
        assertEquals("正在取消…", HubUpdateText.progressState(current.copy(state = "building", cancelling = true), res))
        assertEquals("将在备份完成后停止…", HubUpdateText.progressState(current.copy(state = "backing_up", cancelling = true), res))
        assertFalse(HubUpdateText.canSwitchSource(current.copy(development = null)))
        assertFalse(HubUpdateText.canSwitchSource(current.copy(channel = "docker", development = HubUpdateDevelopment(configured = false))))
        assertTrue(HubUpdateText.canSwitchSource(current.copy(development = HubUpdateDevelopment(configured = false))))
    }

    @Test fun redactedPushPreservesNotesDevicesAndConfirmStateThenRefreshesAuthorizedStatus() = runBlocking {
        val phone = HubUpgradeClient(name = "My Phone", platform = "android", version = "0.21.0", online = true)
        val authorized = newer.copy(
            auto = true,
            confirmClientCompat = "token-77",
            upgrade = HubUpgradeStatus(
                epoch = HubUpgradeEpoch("11111111111111111111111111111111"),
                revision = 2,
                risk = HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 1,
                affectedClients = listOf(phone),
            ),
        )
        val api = FakeUpdates(authorized)
        val model = HubUpdateModel(api)
        model.load()

        // Open compat confirm dialog from 409 conflict.
        api.fail = HubUpdateConflictException(authorized)
        model.update(now = false)
        assertEquals("token-77", model.state.value.compatConfirm?.token)

        // A redacted WS broadcast omits notes, affectedClients, and confirmClientCompat:
        // applying it immediately preserves all three plus compatConfirm without flicker.
        val redactedBroadcast = authorized.copy(
            latest = authorized.latest!!.copy(notes = null),
            confirmClientCompat = null,
            upgrade = authorized.upgrade!!.copy(revision = 3, affectedClients = null),
        )
        val effect = model.applyPush(redactedBroadcast, redacted = true)
        assertTrue(effect.refreshAuthorized)
        assertEquals("更快的同步", model.state.value.status?.latest?.notes)
        assertEquals(listOf(phone), model.state.value.status?.upgrade?.affectedClients)
        assertEquals("token-77", model.state.value.status?.confirmClientCompat)
        assertEquals("token-77", model.state.value.compatConfirm?.token)

        // Authorized HTTP refresh reconciles fresh details when no newer push arrived.
        val refreshedFromServer = authorized.copy(
            latest = authorized.latest!!.copy(notes = "更新后的发布说明"),
            confirmClientCompat = "token-88",
            upgrade = authorized.upgrade!!.copy(revision = 3, affectedClients = listOf(phone)),
        )
        api.fail = null
        api.status = refreshedFromServer
        model.refreshAuthorized(effect.revision)
        assertEquals("更新后的发布说明", model.state.value.status?.latest?.notes)
        assertEquals("token-88", model.state.value.status?.confirmClientCompat)

        // An older redacted revision within the same epoch is ignored without refreshing.
        val stale = redactedBroadcast.copy(upgrade = authorized.upgrade!!.copy(revision = 1, affectedClients = null))
        val staleEffect = model.applyPush(stale, redacted = true)
        assertFalse(staleEffect.refreshAuthorized)
        assertEquals(3, model.state.value.status?.upgrade?.revision)

        // A stale authorized HTTP reply is discarded if a newer push arrived while asking.
        val callsBefore = api.calls.size
        model.refreshAuthorized(effect.revision)
        assertEquals(callsBefore + 1, api.calls.size)
        assertEquals("更新后的发布说明", model.state.value.status?.latest?.notes)
    }

    @Test fun detectsInitiatingClientSelfLockoutInUpgradeChecks() {
        val selfCheck = HubUpgradeCheck(
            category = HubUpgradeCategory.Client,
            severity = HubUpgradeSeverity.Warning,
            code = HubUpgradeCode.ClientIncompatible,
            affected = listOf(HubUpgradeAffected.InitiatingClient, HubUpgradeAffected.ActiveClients),
            nextStep = HubUpgradeNextStep.UpdateClient,
        )
        val otherCheck = selfCheck.copy(affected = listOf(HubUpgradeAffected.ActiveClients))

        assertTrue(HubUpgradeStatus(checks = listOf(selfCheck)).affectsInitiatingClient())
        assertFalse(HubUpgradeStatus(checks = listOf(otherCheck)).affectsInitiatingClient())
        assertFalse(HubUpgradeStatus(checks = emptyList()).affectsInitiatingClient())
        assertFalse((null as HubUpgradeStatus?).affectsInitiatingClient())
    }
}
