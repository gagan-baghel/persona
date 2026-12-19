package persona.feature.assistant.watches

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsOff
import androidx.compose.ui.test.assertIsOn
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasScrollAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.AssistantWatchesEvent
import persona.core.contracts.ExternalWatch
import persona.core.contracts.ExternalWatchAction
import persona.core.contracts.ExternalWatchCounts
import persona.core.contracts.ExternalWatchList
import persona.core.contracts.ExternalWatchStatus
import persona.core.contracts.Hello
import persona.core.contracts.ServerEvent
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.AssistantNotes
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.ExternalWatchAlreadyCompletedException
import persona.core.contracts.api.ExternalWatchNotFoundException
import persona.core.contracts.api.ExternalWatchesForbiddenException
import persona.core.contracts.api.ExternalWatchesUnsupportedException
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.MemoryFile
import persona.core.contracts.api.Run
import persona.core.contracts.api.ScheduledTask
import persona.core.contracts.api.SocketHello
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalManagerRoster
import persona.core.designsystem.PersonaTheme
import persona.feature.assistant.proactive.AssistantProactiveScreen
import persona.feature.assistant.settings.AssistantSettingsScreen
import java.io.File
import java.io.IOException
import java.time.Instant
import java.time.ZoneOffset

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi")
class AssistantWatchesTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    @After fun resetManagerChoice() = AssistantManagerChoice.reset()

    private val fixedNow: Instant = Instant.parse("2026-12-10T10:00:00Z")
    private val utc: ZoneOffset = ZoneOffset.UTC

    private fun shotsDir(): File? =
        (System.getProperty("persona.watches.shots") ?: System.getenv("PERSONA_WATCHES_SHOTS"))
            ?.takeIf(String::isNotBlank)
            ?.let { File(it).apply { mkdirs() } }

    private fun captureIfRequested(name: String) {
        val dir = shotsDir() ?: return
        rule.waitForIdle()
        val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        File(dir, "$name.png").outputStream().use { check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)) }
    }

    private fun captureDialogIfRequested(name: String) {
        val dir = shotsDir() ?: return
        rule.waitForIdle()
        val bitmap = rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
        File(dir, "$name.png").outputStream().use { check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)) }
    }

    private fun sampleWatchesEn(): List<ExternalWatch> = listOf(
        ExternalWatch(
            id = "watch_mock_mail",
            title = "Mail from Alice about invoices",
            source = "mail",
            sourceLabel = "Mail · Inbox",
            sourceDetail = "Inbox",
            senders = listOf("Alice"),
            keywords = listOf("invoice"),
            matchSummary = "Mail · Inbox · From Alice · Keywords: invoice",
            onMatch = ExternalWatchAction.Notify,
            onMatchLabel = "Notify me directly",
            oneShot = false,
            lifecycleLabel = "Always on until turned off",
            status = ExternalWatchStatus.Active,
            statusLabel = "Watching",
            triggerCount = 3,
            lastTriggeredAt = "2026-12-10T08:00:00Z",
        ),
        ExternalWatch(
            id = "watch_mock_chat",
            title = "Billing questions in the team chat",
            source = "lark",
            sourceLabel = "Lark chat · Team chat",
            keywords = listOf("billing"),
            matchSummary = "Lark chat · Team chat · Keywords: billing",
            onMatch = ExternalWatchAction.Wake,
            onMatchLabel = "Ask Persona to read and follow up",
            instruction = "Summarize who asked and what they need",
            oneShot = false,
            lifecycleLabel = "Always on until turned off",
            status = ExternalWatchStatus.Active,
            statusLabel = "Watching",
            triggerCount = 1,
            lastTriggeredAt = "2026-12-09T08:00:00Z",
        ),
        ExternalWatch(
            id = "watch_mock_feed",
            title = "Price drops on the travel feed",
            source = "subscription",
            sourceLabel = "Subscription · feeds.example.com",
            keywords = listOf("Tokyo"),
            matchSummary = "Subscription · feeds.example.com · Keywords: Tokyo",
            onMatch = ExternalWatchAction.Notify,
            onMatchLabel = "Notify me directly",
            oneShot = false,
            lifecycleLabel = "Always on until turned off",
            status = ExternalWatchStatus.Paused,
            statusLabel = "Paused",
            triggerCount = 0,
            lastTriggeredAt = null,
            space = "travel",
            spaceLabel = "Travel",
        ),
        ExternalWatch(
            id = "watch_mock_pr",
            title = "Checks on the release pull request",
            source = "github",
            sourceLabel = "GitHub · example/weather-app · PR #42",
            matchSummary = "GitHub · example/weather-app · PR #42 · Any new update",
            onMatch = ExternalWatchAction.Notify,
            onMatchLabel = "Notify me directly",
            oneShot = true,
            lifecycleLabel = "Once",
            status = ExternalWatchStatus.Completed,
            statusLabel = "Triggered",
            triggerCount = 1,
            lastTriggeredAt = "2026-12-10T07:00:00Z",
        ),
    )

    private fun sampleWatchesZh(): List<ExternalWatch> = listOf(
        ExternalWatch(
            id = "watch_zh_1",
            title = "Alice 发来的发票邮件",
            source = "mail",
            sourceLabel = "邮件 · 收件箱",
            matchSummary = "邮件 · 收件箱 · 发件人：Alice · 关键词：invoice",
            onMatch = ExternalWatchAction.Notify,
            onMatchLabel = "直接发通知",
            oneShot = false,
            lifecycleLabel = "一直有效，直到关掉",
            status = ExternalWatchStatus.Active,
            statusLabel = "正在盯",
            triggerCount = 3,
            lastTriggeredAt = "2026-12-10T08:00:00Z",
        ),
        ExternalWatch(
            id = "watch_zh_2",
            title = "团队群里的账单问题",
            source = "lark",
            sourceLabel = "飞书聊天 · 团队群",
            matchSummary = "飞书聊天 · 团队群 · 关键词：账单",
            onMatch = ExternalWatchAction.Wake,
            onMatchLabel = "让助手读了再跟进",
            instruction = "总结是谁问的、需要什么",
            oneShot = false,
            lifecycleLabel = "一直有效，直到关掉",
            status = ExternalWatchStatus.Active,
            statusLabel = "正在盯",
            triggerCount = 1,
            lastTriggeredAt = "2026-12-09T08:00:00Z",
        ),
        ExternalWatch(
            id = "watch_zh_3",
            title = "旅行订阅里的降价",
            source = "subscription",
            sourceLabel = "订阅 · feeds.example.com",
            matchSummary = "订阅 · feeds.example.com · 关键词：东京",
            onMatch = ExternalWatchAction.Notify,
            onMatchLabel = "直接发通知",
            oneShot = false,
            lifecycleLabel = "一直有效，直到关掉",
            status = ExternalWatchStatus.Paused,
            statusLabel = "已暂停",
            triggerCount = 0,
            space = "travel",
            spaceLabel = "旅行",
        ),
        ExternalWatch(
            id = "watch_zh_4",
            title = "发布 PR 的检查结果",
            source = "github",
            sourceLabel = "GitHub · example/weather-app · PR #42",
            matchSummary = "GitHub · example/weather-app · PR #42 · 有新动态时",
            onMatch = ExternalWatchAction.Notify,
            onMatchLabel = "直接发通知",
            oneShot = true,
            lifecycleLabel = "只触发一次",
            status = ExternalWatchStatus.Completed,
            statusLabel = "已触发",
            triggerCount = 1,
            lastTriggeredAt = "2026-12-10T07:00:00Z",
        ),
    )

    private fun sampleWatchesJa(): List<ExternalWatch> = listOf(
        ExternalWatch(
            id = "watch_ja_1",
            title = "Aliceからの請求書メール",
            source = "mail",
            sourceLabel = "メール · 受信トレイ",
            matchSummary = "メール · 受信トレイ · 送信元：Alice · キーワード：請求書",
            onMatch = ExternalWatchAction.Notify,
            onMatchLabel = "直接通知する",
            oneShot = false,
            lifecycleLabel = "オフにするまでずっと有効",
            status = ExternalWatchStatus.Active,
            statusLabel = "見守り中",
            triggerCount = 3,
            lastTriggeredAt = "2026-12-10T08:00:00Z",
        ),
        ExternalWatch(
            id = "watch_ja_2",
            title = "チームチャットの請求に関する質問",
            source = "lark",
            sourceLabel = "Larkチャット · チーム",
            matchSummary = "Larkチャット · チーム · キーワード：請求",
            onMatch = ExternalWatchAction.Wake,
            onMatchLabel = "アシスタントが確認して対応する",
            instruction = "誰が何を求めているかをまとめる",
            oneShot = false,
            lifecycleLabel = "オフにするまでずっと有効",
            status = ExternalWatchStatus.Active,
            statusLabel = "見守り中",
            triggerCount = 1,
            lastTriggeredAt = "2026-12-09T08:00:00Z",
        ),
        ExternalWatch(
            id = "watch_ja_3",
            title = "旅行フィードの値下げ情報",
            source = "subscription",
            sourceLabel = "購読 · feeds.example.com",
            matchSummary = "購読 · feeds.example.com · キーワード：東京",
            onMatch = ExternalWatchAction.Notify,
            onMatchLabel = "直接通知する",
            oneShot = false,
            lifecycleLabel = "オフにするまでずっと有効",
            status = ExternalWatchStatus.Paused,
            statusLabel = "一時停止",
            triggerCount = 0,
            space = "travel",
            spaceLabel = "旅行",
        ),
        ExternalWatch(
            id = "watch_ja_4",
            title = "リリースPRのチェック結果",
            source = "github",
            sourceLabel = "GitHub · example/weather-app · PR #42",
            matchSummary = "GitHub · example/weather-app · PR #42 · 新しい更新があったとき",
            onMatch = ExternalWatchAction.Notify,
            onMatchLabel = "直接通知する",
            oneShot = true,
            lifecycleLabel = "1 回のみ",
            status = ExternalWatchStatus.Completed,
            statusLabel = "通知済み",
            triggerCount = 1,
            lastTriggeredAt = "2026-12-10T07:00:00Z",
        ),
    )

    private class FakeWatchesApi(initial: List<ExternalWatch> = emptyList()) : AssistantWatchesApi {
        var watches: List<ExternalWatch> = initial
        var listCalls = 0
        var listError: Exception? = null
        var listHandler: (suspend (Int) -> ExternalWatchList)? = null
        var pauseError: Exception? = null
        var resumeError: Exception? = null
        var deleteError: Exception? = null
        val pausedIds = mutableListOf<String>()
        val resumedIds = mutableListOf<String>()
        val deletedIds = mutableListOf<String>()

        override suspend fun list(): ExternalWatchList {
            val call = ++listCalls
            listHandler?.let { return it(call) }
            listError?.let { throw it }
            return ExternalWatchList(watches = watches, counts = ExternalWatchCounts.of(watches))
        }

        override suspend fun pause(id: String): ExternalWatch {
            pausedIds += id
            pauseError?.let { throw it }
            val updated = watches.first { it.id == id }.copy(status = ExternalWatchStatus.Paused, statusLabel = "Paused")
            watches = watches.map { if (it.id == id) updated else it }
            return updated
        }

        override suspend fun resume(id: String): ExternalWatch {
            resumedIds += id
            resumeError?.let { throw it }
            val updated = watches.first { it.id == id }.copy(status = ExternalWatchStatus.Active, statusLabel = "Watching")
            watches = watches.map { if (it.id == id) updated else it }
            return updated
        }

        override suspend fun delete(id: String) {
            deletedIds += id
            deleteError?.let { throw it }
            watches = watches.filterNot { it.id == id }
        }
    }

    private class MultiManagerHub(
        private val perManager: MutableMap<String, FakeWatchesApi>,
        private val boundManager: String = ManagerRoster.ASSISTANT_MANAGER,
    ) : AssistantManagement {
        val listRequests = mutableListOf<String>()
        val pauseRequests = mutableListOf<Pair<String, String>>()
        val resumeRequests = mutableListOf<Pair<String, String>>()
        val deleteRequests = mutableListOf<Pair<String, String>>()

        private fun managerApi(): FakeWatchesApi =
            perManager.getOrPut(boundManager) { FakeWatchesApi() }

        override fun forManager(manager: String?): AssistantManagement {
            val target = manager?.takeIf(String::isNotBlank) ?: ManagerRoster.ASSISTANT_MANAGER
            return MultiManagerHub(perManager, target).also { child ->
                // Share request logs back to the root hub for assertions.
                child.sharedLists = sharedLists
                child.sharedPauses = sharedPauses
                child.sharedResumes = sharedResumes
                child.sharedDeletes = sharedDeletes
            }
        }

        var sharedLists: MutableList<String> = listRequests
        var sharedPauses: MutableList<Pair<String, String>> = pauseRequests
        var sharedResumes: MutableList<Pair<String, String>> = resumeRequests
        var sharedDeletes: MutableList<Pair<String, String>> = deleteRequests

        override suspend fun watches(): ExternalWatchList {
            sharedLists += boundManager
            return managerApi().list()
        }

        override suspend fun pauseWatch(id: String): ExternalWatch {
            sharedPauses += boundManager to id
            return managerApi().pause(id)
        }

        override suspend fun resumeWatch(id: String): ExternalWatch {
            sharedResumes += boundManager to id
            return managerApi().resume(id)
        }

        override suspend fun deleteWatch(id: String) {
            sharedDeletes += boundManager to id
            managerApi().delete(id)
        }

        override suspend fun warm() = Unit
        override suspend fun config(): AssistantConfig =
            AssistantConfig(manager = boundManager, machineId = "box", launcher = "claude", timezone = "UTC")
        override suspend fun endConversation(session: SessionKey) = Unit
        override suspend fun tasks(): List<ScheduledTask> = emptyList()
        override suspend fun saveTask(task: ScheduledTask): ScheduledTask = task
        override suspend fun deleteTask(id: String) = Unit
        override suspend fun runTask(id: String): SessionKey = SessionKey("box", "s1")
        override suspend fun freshTask(id: String): ScheduledTask = ScheduledTask(id = id)
        override suspend fun runs(): List<Run> = emptyList()
        override suspend fun notes(): AssistantNotes = AssistantNotes(machineId = "box")
        override suspend fun setNotes(text: String) = Unit
        override suspend fun memory(): List<MemoryFile> = emptyList()
        override suspend fun saveMemory(name: String, content: String) = Unit
        override suspend fun deleteMemory(name: String) = Unit
    }

    private class FakeHubConnection : HubConnection {
        override val state = MutableStateFlow(ConnectionState.Online)
        override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 8)
        override val currentHello = MutableStateFlow<SocketHello?>(SocketHello(1L, Hello(resumed = false)))
        override fun reconnect() = Unit
        override fun send(message: JsonObject): Boolean = true
    }

    @Test fun stateMachinePauseResumeRearmConflict409DeleteRollbackAndManagerFiltering() = runTest {
        val api = FakeWatchesApi(sampleWatchesEn())
        val model = AssistantWatchesModel(api, shownManager = "work", defaultManager = "assistant")

        // Manager event filtering: non-default manager ignores null and default, accepts own.
        assertFalse(model.matchesEvent(null))
        assertFalse(model.matchesEvent(""))
        assertFalse(model.matchesEvent("assistant"))
        assertTrue(model.matchesEvent("work"))

        val defaultModel = AssistantWatchesModel(api, shownManager = "assistant", defaultManager = "assistant")
        assertTrue(defaultModel.matchesEvent(null))
        assertTrue(defaultModel.matchesEvent("assistant"))
        assertFalse(defaultModel.matchesEvent("work"))

        // Initial load
        model.load()
        assertEquals(ExternalWatchCounts(active = 2, paused = 1, completed = 1, total = 4), model.state.value.counts)

        // Pause active watch
        val mail = model.state.value.watches!!.first { it.id == "watch_mock_mail" }
        model.setWatching(mail, on = false)
        assertEquals(listOf("watch_mock_mail"), api.pausedIds)
        assertEquals(ExternalWatchCounts(active = 1, paused = 2, completed = 1, total = 4), model.state.value.counts)
        assertTrue(model.state.value.notice is WatchNotice.Paused)

        // Re-arm completed one-time watch
        val pr = model.state.value.watches!!.first { it.id == "watch_mock_pr" }
        model.setWatching(pr, on = true)
        assertEquals(listOf("watch_mock_pr"), api.resumedIds)
        assertEquals(ExternalWatchStatus.Active, model.state.value.watches!!.first { it.id == "watch_mock_pr" }.status)
        assertEquals(ExternalWatchCounts(active = 2, paused = 2, completed = 0, total = 4), model.state.value.counts)

        // 409 watch_already_completed on pause: restores row, publishes AlreadyCompleted, and reloads
        val activeChat = model.state.value.watches!!.first { it.id == "watch_mock_chat" }
        val completedOnHub = activeChat.copy(status = ExternalWatchStatus.Completed, statusLabel = "Triggered")
        api.pauseError = ExternalWatchAlreadyCompletedException()
        api.watches = api.watches.map { if (it.id == activeChat.id) completedOnHub else it }
        val loadsBefore = api.listCalls
        model.setWatching(activeChat, on = false)
        api.pauseError = null
        assertEquals(WatchNotice.AlreadyCompleted, model.state.value.notice)
        assertEquals(loadsBefore + 1, api.listCalls)
        assertEquals(ExternalWatchStatus.Completed, model.state.value.watches!!.first { it.id == activeChat.id }.status)

        // Failed delete restores row at original index and recomputes counts
        val feedIndex = model.state.value.watches!!.indexOfFirst { it.id == "watch_mock_feed" }
        val feed = model.state.value.watches!![feedIndex]
        api.deleteError = IOException("network down")
        model.delete(feed)
        api.deleteError = null
        assertEquals(feedIndex, model.state.value.watches!!.indexOfFirst { it.id == "watch_mock_feed" })
        assertTrue(model.state.value.notice is WatchNotice.DeleteFailed)

        // Confirmed delete succeeds
        model.delete(feed)
        assertNull(model.state.value.watches!!.firstOrNull { it.id == "watch_mock_feed" })
        assertTrue(model.state.value.notice is WatchNotice.Deleted)

        // 404 on pause removes watch deleted on another device
        val remainingActive = model.state.value.watches!!.first { it.isActive }
        api.pauseError = ExternalWatchNotFoundException()
        model.setWatching(remainingActive, on = false)
        api.pauseError = null
        assertNull(model.state.value.watches!!.firstOrNull { it.id == remainingActive.id })
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    @Test fun inFlightLoadInvalidatedBySetWatchingClearsLoadingAndPreservesMutation() = runTest {
        val initial = sampleWatchesEn()
        val api = FakeWatchesApi(initial)
        val model = AssistantWatchesModel(api)
        model.load()
        assertFalse(model.state.value.loading)

        // Pause while a background reload is suspended; stale reload must neither overwrite nor leave loading stuck.
        val pauseGate = CompletableDeferred<ExternalWatchList>()
        api.listHandler = { pauseGate.await() }
        val pauseReload = launch { model.load() }
        runCurrent()
        assertTrue(model.state.value.loading)

        val mail = model.state.value.watches!!.first { it.id == "watch_mock_mail" }
        model.setWatching(mail, on = false)
        assertEquals(ExternalWatchStatus.Paused, model.state.value.watches!!.first { it.id == "watch_mock_mail" }.status)

        pauseGate.complete(ExternalWatchList(watches = initial, counts = ExternalWatchCounts.of(initial)))
        pauseReload.join()
        assertFalse("loading must clear after invalidated load finishes", model.state.value.loading)
        assertEquals(ExternalWatchStatus.Paused, model.state.value.watches!!.first { it.id == "watch_mock_mail" }.status)

        // Resume while another background reload is suspended with a stale Paused snapshot.
        val stalePaused = api.watches
        val resumeGate = CompletableDeferred<ExternalWatchList>()
        api.listHandler = { resumeGate.await() }
        val resumeReload = launch { model.load() }
        runCurrent()
        assertTrue(model.state.value.loading)

        val pausedMail = model.state.value.watches!!.first { it.id == "watch_mock_mail" }
        model.setWatching(pausedMail, on = true)
        assertEquals(ExternalWatchStatus.Active, model.state.value.watches!!.first { it.id == "watch_mock_mail" }.status)

        resumeGate.complete(ExternalWatchList(watches = stalePaused, counts = ExternalWatchCounts.of(stalePaused)))
        resumeReload.join()
        assertFalse("loading must clear after invalidated resume reload finishes", model.state.value.loading)
        assertEquals(ExternalWatchStatus.Active, model.state.value.watches!!.first { it.id == "watch_mock_mail" }.status)
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    @Test fun inFlightLoadInvalidatedByDeleteClearsLoadingAndDoesNotResurrectRow() = runTest {
        val initial = sampleWatchesEn()
        val api = FakeWatchesApi(initial)
        val model = AssistantWatchesModel(api)
        model.load()
        assertFalse(model.state.value.loading)

        val gate = CompletableDeferred<ExternalWatchList>()
        api.listHandler = { gate.await() }
        val reload = launch { model.load() }
        runCurrent()
        assertTrue(model.state.value.loading)

        val feed = model.state.value.watches!!.first { it.id == "watch_mock_feed" }
        model.delete(feed)
        assertNull(model.state.value.watches!!.firstOrNull { it.id == "watch_mock_feed" })

        gate.complete(ExternalWatchList(watches = initial, counts = ExternalWatchCounts.of(initial)))
        reload.join()
        assertFalse("loading must clear after delete invalidates in-flight load", model.state.value.loading)
        assertNull("stale reload must not resurrect deleted watch", model.state.value.watches!!.firstOrNull { it.id == "watch_mock_feed" })
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    @Test fun overlappingLoadsKeepLoadingUntilNewestCompletesAndClearOnCancellation() = runTest {
        val stale = listOf(sampleWatchesEn()[0])
        val fresh = listOf(sampleWatchesEn()[1])
        val gate1 = CompletableDeferred<ExternalWatchList>()
        val gate2 = CompletableDeferred<ExternalWatchList>()
        val gate3 = CompletableDeferred<ExternalWatchList>()
        val api = FakeWatchesApi().apply {
            listHandler = { call ->
                when (call) {
                    1 -> gate1.await()
                    2 -> gate2.await()
                    else -> gate3.await()
                }
            }
        }
        val model = AssistantWatchesModel(api)

        val firstLoad = launch { model.load() }
        runCurrent()
        assertTrue(model.state.value.loading)

        val secondLoad = launch { model.load() }
        runCurrent()
        assertTrue(model.state.value.loading)

        // Older load finishes first: stale snapshot ignored, and loading stays true while newer load is in flight.
        gate1.complete(ExternalWatchList(watches = stale, counts = ExternalWatchCounts.of(stale)))
        firstLoad.join()
        assertTrue("loading must stay true while newer overlapping load is still in flight", model.state.value.loading)
        assertNull("older load must not land over newer in-flight load", model.state.value.watches)

        // Newer load finishes: fresh data lands and loading becomes false.
        gate2.complete(ExternalWatchList(watches = fresh, counts = ExternalWatchCounts.of(fresh)))
        secondLoad.join()
        assertFalse(model.state.value.loading)
        assertEquals(listOf("watch_mock_chat"), model.state.value.watches!!.map(ExternalWatch::id))

        // Cancelling an in-flight load also clears loading cleanly.
        val cancelledLoad = launch { model.load() }
        runCurrent()
        assertTrue(model.state.value.loading)
        cancelledLoad.cancel()
        cancelledLoad.join()
        assertFalse("loading must clear when in-flight load is cancelled", model.state.value.loading)
    }

    @Test fun uiRendersPlainWordsTogglesDeletesAndCaptures360dpLightAndDarkShots() {
        val api = FakeWatchesApi(sampleWatchesEn())
        val model = AssistantWatchesModel(api)
        var dark by mutableStateOf(false)
        var style by mutableStateOf(AppStyle.Glass)
        var confirmTarget by mutableStateOf<ExternalWatch?>(null)

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Box(Modifier.testTag("shot").width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                    AssistantWatchesContent(
                        model = model,
                        onBack = {},
                        fixedNow = fixedNow,
                        zone = utc,
                        initialConfirmDelete = confirmTarget,
                    )
                }
            }
        }

        rule.waitForIdle()
        // Counts header and plain-language labels
        rule.onNodeWithText("2 active · 1 paused").assertIsDisplayed()
        rule.onNodeWithText("Mail from Alice about invoices").assertIsDisplayed()
        rule.onNodeWithText("Mail · Inbox · From Alice · Keywords: invoice").assertIsDisplayed()
        assertTrue(rule.onAllNodesWithText("Notify me directly · Always on until turned off").fetchSemanticsNodes().isNotEmpty())
        rule.onNodeWithText("3 matches", substring = true).assertIsDisplayed()
        rule.onNodeWithText("Billing questions in the team chat").assertIsDisplayed()
        rule.onNodeWithText("Summarize who asked and what they need").assertIsDisplayed()

        // Scroll to verify paused & completed watches and never expose internal IDs or terms
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("watch-row-watch_mock_pr"))
        rule.onNodeWithText("Price drops on the travel feed").assertIsDisplayed()
        rule.onNodeWithText("Travel").assertIsDisplayed()
        rule.onNodeWithText("Not matched yet").assertIsDisplayed()
        rule.onNodeWithText("Checks on the release pull request").assertIsDisplayed()
        rule.onNodeWithText("Triggered").assertIsDisplayed()
        rule.onNodeWithTag("watch-switch-watch_mock_pr").assertIsOff()
        rule.onNodeWithTag("watch-switch-watch_mock_feed").assertIsOff()

        // Never leak raw ids or internal protocol names
        for (forbidden in listOf("watch_mock_mail", "watch_mock_pr", "external_ref", "pre_filter", "bindings")) {
            assertTrue("must not display $forbidden", rule.onAllNodesWithText(forbidden, substring = true).fetchSemanticsNodes().isEmpty())
        }

        // Scroll back to top and capture Light + Dark + Brief + Board screenshots at 360dp
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("watches-counts"))
        captureIfRequested("watches-en-list-360dp-glass-light")
        dark = true
        captureIfRequested("watches-en-list-360dp-glass-dark")
        dark = false
        style = AppStyle.Brief
        captureIfRequested("watches-en-list-360dp-brief-light")
        style = AppStyle.Board
        captureIfRequested("watches-en-list-360dp-board-light")
        style = AppStyle.Glass

        // Pause active mail watch via switch
        rule.onNodeWithTag("watch-switch-watch_mock_mail").assertIsOn().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("watch-switch-watch_mock_mail").assertIsOff()
        rule.onNodeWithText("1 active · 2 paused").assertIsDisplayed()

        // Delete button opens confirmation dialog; Cancel keeps row; Delete removes it
        rule.onNodeWithTag("watch-delete-watch_mock_mail").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Stop watching?").assertIsDisplayed()
        captureDialogIfRequested("watches-en-delete-dialog-360dp-light")
        dark = true
        captureDialogIfRequested("watches-en-delete-dialog-360dp-dark")
        dark = false
        rule.onNodeWithText("Cancel").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Mail from Alice about invoices").assertIsDisplayed()

        rule.onNodeWithTag("watch-delete-watch_mock_mail").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Delete").performClick()
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithText("Mail from Alice about invoices").fetchSemanticsNodes().isEmpty())
        assertEquals(listOf("watch_mock_mail"), api.deletedIds)
    }

    @Test fun fallbackLabelsAndUnknownSourceNeverLeakRawSlugs() {
        val sparse = ExternalWatch(
            id = "watch_sparse_id",
            title = "Custom alert",
            source = "internal_provider_slug_v2",
            senders = listOf("Bob"),
            keywords = listOf("urgent"),
            mentions = listOf("alice"),
            onMatch = ExternalWatchAction.Wake,
            oneShot = true,
            status = ExternalWatchStatus.Completed,
            triggerCount = 0,
            lastTriggeredAt = null,
        )
        val model = AssistantWatchesModel(FakeWatchesApi(listOf(sparse)))
        rule.setContent {
            PersonaTheme(reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp).height(900.dp)) {
                    AssistantWatchesContent(model = model, onBack = {}, fixedNow = fixedNow, zone = utc)
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Custom alert").assertIsDisplayed()
        rule.onNodeWithText("From Bob · Keywords: urgent · Mentions @alice").assertIsDisplayed()
        rule.onNodeWithText("Ask Persona to read and follow up · Once").assertIsDisplayed()
        rule.onNodeWithText("Triggered").assertIsDisplayed()
        rule.onNodeWithText("Not matched yet").assertIsDisplayed()
        assertTrue(rule.onAllNodesWithText("internal_provider_slug_v2", substring = true).fetchSemanticsNodes().isEmpty())
        assertTrue(rule.onAllNodesWithText("watch_sparse_id", substring = true).fetchSemanticsNodes().isEmpty())
    }

    @Test fun uiRendersEmptyForbiddenUnsupportedAndRetryErrorStates() {
        val emptyApi = FakeWatchesApi(emptyList())
        val forbiddenApi = FakeWatchesApi().apply { listError = ExternalWatchesForbiddenException() }
        val unsupportedApi = FakeWatchesApi().apply { listError = ExternalWatchesUnsupportedException() }
        val failingApi = FakeWatchesApi().apply { listError = IOException("offline") }
        var activeModel by mutableStateOf(AssistantWatchesModel(emptyApi))
        var dark by mutableStateOf(false)

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                    AssistantWatchesContent(model = activeModel, onBack = {}, fixedNow = fixedNow, zone = utc)
                }
            }
        }

        rule.waitForIdle()
        rule.onNodeWithTag("watches-empty").assertIsDisplayed()
        rule.onNodeWithText("Nothing being watched").assertIsDisplayed()
        captureIfRequested("watches-en-empty-360dp-light")
        dark = true
        captureIfRequested("watches-en-empty-360dp-dark")
        dark = false

        activeModel = AssistantWatchesModel(forbiddenApi)
        rule.waitForIdle()
        rule.onNodeWithTag("watches-forbidden").assertIsDisplayed()
        rule.onNodeWithText("Needs full access").assertIsDisplayed()
        captureIfRequested("watches-en-forbidden-360dp-light")

        activeModel = AssistantWatchesModel(unsupportedApi)
        rule.waitForIdle()
        rule.onNodeWithTag("watches-unsupported").assertIsDisplayed()
        rule.onNodeWithText("Not on this Persona server yet").assertIsDisplayed()
        captureIfRequested("watches-en-unsupported-360dp-light")

        activeModel = AssistantWatchesModel(failingApi)
        rule.waitForIdle()
        rule.onNodeWithTag("watches-error").assertIsDisplayed()
        rule.onNodeWithText("Retry").assertIsDisplayed()
        failingApi.listError = null
        failingApi.watches = listOf(sampleWatchesEn().first())
        rule.onNodeWithText("Retry").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Mail from Alice about invoices").assertIsDisplayed()
    }

    @Test fun multiManagerIsolationWsReloadAndReconnectReload() {
        val assistantApi = FakeWatchesApi(listOf(sampleWatchesEn()[0]))
        val workApi = FakeWatchesApi(listOf(sampleWatchesEn()[1]))
        val hub = MultiManagerHub(mutableMapOf("assistant" to assistantApi, "work" to workApi))
        val connection = FakeHubConnection()
        val roster = ManagerRoster(
            managers = listOf(
                HubManager("assistant", "Persona", online = true, isDefault = true),
                HubManager("work", "Work", online = true),
            ),
            defaultId = "assistant",
        )
        AssistantManagerChoice.choose("hub-1", "work", "assistant")

        rule.setContent {
            PersonaTheme(reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalManagerRoster provides roster) {
                    Box(Modifier.width(360.dp).height(900.dp)) {
                        AssistantWatchesScreen(
                            onBack = {},
                            management = hub,
                            connection = connection,
                            hello = connection.currentHello,
                            now = fixedNow,
                            zone = utc,
                        )
                    }
                }
            }
        }

        rule.waitForIdle()
        // Only "work" watches shown
        rule.onNodeWithText("Billing questions in the team chat").assertIsDisplayed()
        assertTrue(rule.onAllNodesWithText("Mail from Alice about invoices").fetchSemanticsNodes().isEmpty())
        assertEquals(listOf("work"), hub.listRequests)

        // WS event for default manager (null) is ignored while showing "work"
        connection.events.tryEmit(AssistantWatchesEvent(manager = null))
        rule.waitForIdle()
        assertEquals(1, workApi.listCalls)

        // WS event for "work" reloads "work"
        workApi.watches = listOf(sampleWatchesEn()[1], sampleWatchesEn()[2])
        connection.events.tryEmit(AssistantWatchesEvent(manager = "work"))
        rule.waitForIdle()
        assertEquals(2, workApi.listCalls)
        rule.onNodeWithText("Price drops on the travel feed").assertIsDisplayed()

        // Unresumed reconnect Hello reloads
        connection.currentHello.value = SocketHello(2L, Hello(resumed = false))
        rule.waitForIdle()
        assertEquals(3, workApi.listCalls)

        // Switching assistant resets page and loads "assistant" watches
        AssistantManagerChoice.choose("hub-1", null, "assistant")
        rule.waitForIdle()
        rule.onNodeWithText("Mail from Alice about invoices").assertIsDisplayed()
        assertTrue(rule.onAllNodesWithText("Billing questions in the team chat").fetchSemanticsNodes().isEmpty())
        assertEquals("assistant", hub.listRequests.last())
    }

    @Test fun entryPointsInSettingsAndScheduledTasksOpenWatchingForYou() {
        val hub = MultiManagerHub(mutableMapOf("assistant" to FakeWatchesApi(sampleWatchesEn())))
        var mode by mutableStateOf("settings")

        rule.setContent {
            PersonaTheme(reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                    if (mode == "settings") {
                        AssistantSettingsScreen(
                            management = hub,
                            machines = emptyList(),
                            onBack = {},
                            onStandingAuthorizations = {},
                        )
                    } else {
                        AssistantProactiveScreen(
                            onBack = {},
                            onOpenConversation = {},
                            management = hub,
                            machines = emptyList(),
                        )
                    }
                }
            }
        }

        rule.waitForIdle()
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("assistant-settings-watches"))
        rule.onNodeWithTag("assistant-settings-watches").assertIsDisplayed()
        captureIfRequested("watches-en-settings-entry-360dp-light")
        rule.onNodeWithTag("assistant-settings-watches").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("watches-page").assertIsDisplayed()
        rule.onNodeWithText("Mail from Alice about invoices").assertIsDisplayed()

        mode = "proactive"
        rule.waitForIdle()
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("proactive-watches-entry"))
        rule.onNodeWithTag("proactive-watches-entry").assertIsDisplayed()
        captureIfRequested("watches-en-proactive-entry-360dp-light")
        rule.onNodeWithTag("proactive-watches-entry").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("watches-page").assertIsDisplayed()
        rule.onNodeWithText("Mail from Alice about invoices").assertIsDisplayed()
    }

    @Config(sdk = [35], qualifiers = "zh-w360dp-h900dp-xhdpi")
    @Test fun simplifiedChineseRendersCleanlyAt360dp() {
        val model = AssistantWatchesModel(FakeWatchesApi(sampleWatchesZh()))
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                    AssistantWatchesContent(model = model, onBack = {}, fixedNow = fixedNow, zone = utc)
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("正在帮你盯的事").assertIsDisplayed()
        rule.onNodeWithText("2 项进行中 · 1 项已暂停").assertIsDisplayed()
        rule.onNodeWithText("Alice 发来的发票邮件").assertIsDisplayed()
        captureIfRequested("watches-zh-list-360dp-light")
    }

    @Config(sdk = [35], qualifiers = "ja-w360dp-h900dp-xhdpi")
    @Test fun japaneseRendersCleanlyAt360dp() {
        val model = AssistantWatchesModel(FakeWatchesApi(sampleWatchesJa()))
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                    AssistantWatchesContent(model = model, onBack = {}, fixedNow = fixedNow, zone = utc)
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("見守っていること").assertIsDisplayed()
        rule.onNodeWithText("2件有効 · 1件一時停止").assertIsDisplayed()
        rule.onNodeWithText("Aliceからの請求書メール").assertIsDisplayed()
        captureIfRequested("watches-ja-list-360dp-light")
    }
}
