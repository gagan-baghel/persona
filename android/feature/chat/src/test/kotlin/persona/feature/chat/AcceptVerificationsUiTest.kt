package persona.feature.chat

import android.content.res.Configuration
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.remember
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.Supervision
import persona.core.contracts.TaskPlan
import persona.core.contracts.TaskReview
import persona.core.contracts.Todo
import persona.core.contracts.TodoAsk
import persona.core.contracts.generated.TodoDecisionOption
import persona.core.contracts.api.AcceptVerificationItem
import persona.core.contracts.api.AcceptVerificationResult
import persona.core.contracts.api.AcceptVerificationsResponse
import persona.core.contracts.api.AcceptVerificationsUnsupportedException
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.TasksApi
import persona.core.designsystem.AppStyle
import persona.core.designsystem.AssistantTrayTokens
import persona.core.designsystem.InWindowLayerHost
import persona.core.designsystem.InWindowLayers
import persona.core.designsystem.LocalInWindowLayers
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.domain.tasks.TasksStore
import java.io.File
import java.time.Instant

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi", application = QuestionTestApplication::class)
class AcceptVerificationsUiTest {
    @get:Rule val rule = createComposeRule()
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
    @After fun close() { scope.cancel() }

    private val roundA = Instant.now().minusSeconds(180).toString()
    private val roundB = Instant.now().minusSeconds(90).toString()
    private val mainSession = Session("hub", "main", title = "Persona", assistant = true, state = "idle", status = "idle")
    private val sideSession = Session("hub", "side", title = "Release notes", assistant = true, state = "idle", status = "idle")

    private fun verificationTodo(
        id: String,
        title: String,
        verdict: String = "Finished and verified",
        askedAt: String? = roundA,
        conversation: String = "main",
    ): Todo = Todo(
        id = id,
        title = title,
        origin = conversation,
        createdAt = roundA,
        updatedAt = askedAt ?: roundA,
        supervision = Supervision(
            supervisor = conversation,
            state = "user_check",
            reviews = listOf(TaskReview(at = askedAt ?: roundA, verdict = "accepted", note = verdict)),
        ),
        ask = askedAt?.let { TodoAsk(outcome = "done", verdict = verdict, askedAt = it) },
    )

    private fun decisionTodo(id: String = "decide-1", title: String = "Pick release window"): Todo = Todo(
        id = id,
        title = title,
        origin = "main",
        createdAt = roundA,
        updatedAt = roundB,
        supervision = Supervision(
            supervisor = "main",
            state = "needs_user",
            reviews = listOf(TaskReview(at = roundB, verdict = "needs_user", note = "Needs your choice")),
        ),
        ask = TodoAsk(
            outcome = "decide",
            verdict = "Should we publish today or tomorrow?",
            askedAt = roundB,
            recommend = "Today",
            options = listOf(TodoDecisionOption(label = "Today"), TodoDecisionOption(label = "Tomorrow")),
        ),
    )

    private inner class Fixture(
        initialTodos: List<Todo>,
        private val mainId: String = "main",
        private val handler: (suspend (String, List<AcceptVerificationItem>) -> AcceptVerificationsResponse)? = null,
    ) {
        var currentTodos: List<Todo> = initialTodos
        val submitted = mutableListOf<Pair<String, List<AcceptVerificationItem>>>()
        val api = object : TasksApi {
            override suspend fun todos(): List<Todo> = currentTodos
            override suspend fun feed(conversation: String, since: String?): FeedResponse = FeedResponse()
            override suspend fun startPlan(id: String, remember: Boolean): TaskPlan = error("unused")
            override suspend fun dismissPlan(id: String): TaskPlan = error("unused")
            override suspend fun retryTask(todoId: String): Todo = error("unused")
            override suspend fun removeTask(todoId: String) = Unit
            override suspend fun route(conversation: String, todoId: String, text: String): FeedItem = error("unused")
            override suspend fun today(conversation: String): FeedItem = error("unused")
            override suspend fun mainConversation(): String = mainId
            override suspend fun inboxReply(itemId: String, text: String, card: String?) = Unit
            override suspend fun acceptVerifications(
                conversation: String,
                items: List<AcceptVerificationItem>,
            ): AcceptVerificationsResponse {
                submitted += conversation to items
                handler?.let { return it(conversation, items) }
                val acceptedIds = items.mapTo(HashSet()) { it.todoId }
                currentTodos = currentTodos.map { todo ->
                    if (todo.id in acceptedIds) todo.copy(doneAt = roundB, ask = null) else todo
                }
                return AcceptVerificationsResponse(
                    results = items.map { AcceptVerificationResult(it.todoId, AcceptVerificationResult.RESULT_ACCEPTED) },
                    accepted = items.size,
                )
            }
        }
        val conn = object : HubConnection {
            override val state = MutableStateFlow(ConnectionState.WaitingForNetwork)
            override val events = MutableSharedFlow<ServerEvent>()
            override fun reconnect() = Unit
            override fun send(message: JsonObject) = true
        }
        val store = TasksStore(api, conn, scope).also {
            it.reloadTodos()
            it.loadTodayIfMain("other")
        }
    }

    private fun settle() {
        Snapshot.sendApplyNotifications()
        repeat(6) { rule.mainClock.advanceTimeByFrame() }
        rule.mainClock.advanceTimeBy(300)
        rule.waitForIdle()
    }

    private fun mountTray(
        fixture: Fixture,
        conversation: String = "main",
        dark: Boolean = false,
        inWindowDialogs: Boolean = false,
    ) {
        rule.mainClock.autoAdvance = false
        rule.setContent {
            val baseConfig = LocalConfiguration.current
            val configuration = remember(baseConfig, dark) {
                Configuration(baseConfig).apply {
                    uiMode = (uiMode and Configuration.UI_MODE_NIGHT_MASK.inv()) or
                        if (dark) Configuration.UI_MODE_NIGHT_YES else Configuration.UI_MODE_NIGHT_NO
                }
            }
            val layers = remember { InWindowLayers() }
            CompositionLocalProvider(
                LocalConfiguration provides configuration,
                LocalInWindowLayers provides (if (inWindowDialogs) layers else null),
            ) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Brief) {
                    val host = remember(fixture, conversation) {
                        AssistantTaskHost(
                            tasks = fixture.store,
                            conversation = conversation,
                            sessions = listOf(mainSession, sideSession),
                            machineName = { "Workstation" },
                            onOpen = {},
                            onError = {},
                            say = {},
                        )
                    }
                    Box(
                        Modifier
                            .fillMaxSize()
                            .background(PersonaTheme.palette.background)
                            .testTag("accept-all-shot-root"),
                    ) {
                        Column(
                            Modifier
                                .fillMaxSize()
                                .padding(vertical = Tokens.Space.m),
                        ) {
                            Spacer(Modifier.weight(1f))
                            AssistantTrays(
                                host = host,
                                state = remember { AssistantTrayState().apply { expanded = AssistantTray.NeedsYou } },
                                requests = emptyList(),
                                inbox = emptyList(),
                                maximumHeight = { AssistantTrayTokens.maximumHeight },
                                busy = false,
                                enabled = true,
                                onApprove = {},
                                onReview = {},
                                onSend = {},
                            )
                        }
                        if (inWindowDialogs) {
                            InWindowLayerHost(layers)
                        }
                    }
                }
            }
        }
        settle()
    }

    @Test
    fun hidesButtonForSingleVerificationAndNonMainConversation() {
        val singleFixture = Fixture(
            initialTodos = listOf(
                verificationTodo("v1", "Verify changelog summary", askedAt = roundA),
                decisionTodo(),
            ),
        )
        mountTray(singleFixture, conversation = "main")
        rule.onNodeWithTag("assistant-tray-header").assertIsDisplayed()
        assertTrue(rule.onAllNodesWithTag("assistant-accept-all-verifications").fetchSemanticsNodes().isEmpty())
    }

    @Test
    fun hidesButtonOutsideMainConversationEvenWithTwoVerifications() {
        val sideFixture = Fixture(
            initialTodos = listOf(
                verificationTodo("v1", "Verify changelog summary", askedAt = roundA, conversation = "side"),
                verificationTodo("v2", "Verify icon export", askedAt = roundB, conversation = "side"),
            ),
            mainId = "main",
        )
        mountTray(sideFixture, conversation = "side")
        rule.onNodeWithTag("assistant-tray-header").assertIsDisplayed()
        assertTrue(rule.onAllNodesWithTag("assistant-accept-all-verifications").fetchSemanticsNodes().isEmpty())
    }

    @Test
    fun showsButtonForTwoVerificationsCancelsCleanlyAndAcceptsOnConfirm() {
        val fixture = Fixture(
            initialTodos = listOf(
                verificationTodo("v1", "Verify onboarding copy", askedAt = roundA),
                verificationTodo("v2", "Verify backup check", askedAt = null),
                decisionTodo(),
            ),
        )
        mountTray(fixture, conversation = "main")

        // Count reflects only the 2 plain verifications, excluding the decision task.
        rule.onNodeWithTag("assistant-accept-all-verifications").assertIsDisplayed()
        rule.onNodeWithText("Accept all 2").assertIsDisplayed()
        rule.onNodeWithTag("assistant-task-board").assertIsDisplayed()

        // Tap -> dialog appears; Cancel sends nothing.
        rule.onNodeWithTag("assistant-accept-all-verifications").performClick()
        settle()
        rule.onNode(isDialog()).assertExists()
        rule.onNodeWithText("Accept 2 tasks?").assertIsDisplayed()
        rule.onNodeWithText("Cancel").performClick()
        settle()
        assertTrue(fixture.submitted.isEmpty())

        // Tap again -> Confirm submits exact (todo_id, asked_at) items and shows feedback.
        rule.onNodeWithTag("assistant-accept-all-verifications").performClick()
        settle()
        rule.onNodeWithText("Accept all").performClick()
        settle()

        assertEquals(1, fixture.submitted.size)
        assertEquals("main", fixture.submitted[0].first)
        assertEquals(
            setOf(
                AcceptVerificationItem("v1", roundA),
                AcceptVerificationItem("v2", null),
            ),
            fixture.submitted[0].second.toSet(),
        )
        rule.onNodeWithTag("assistant-accept-all-feedback").assertIsDisplayed()
        rule.onNodeWithText("Accepted 2 tasks").assertIsDisplayed()
        assertTrue(rule.onAllNodesWithTag("assistant-accept-all-verifications").fetchSemanticsNodes().isEmpty())
    }

    @Test
    fun disablesButtonWhileBusyAndShowsPartialOrLegacyFallbackFeedback() {
        val gate = CompletableDeferred<Unit>()
        val fixture = Fixture(
            initialTodos = listOf(
                verificationTodo("v1", "Verify onboarding copy", askedAt = roundA),
                verificationTodo("v2", "Verify release checklist", askedAt = roundB),
            ),
            handler = { _, items ->
                gate.await()
                val firstId = items.first().todoId
                AcceptVerificationsResponse(
                    results = listOf(
                        AcceptVerificationResult(firstId, AcceptVerificationResult.RESULT_ACCEPTED),
                        AcceptVerificationResult(items[1].todoId, AcceptVerificationResult.RESULT_SKIPPED, AcceptVerificationResult.SKIP_ROUND_CHANGED),
                    ),
                    accepted = 1,
                    skipped = 1,
                )
            },
        )
        mountTray(fixture, conversation = "main")
        rule.onNodeWithTag("assistant-accept-all-verifications").performClick()
        settle()
        rule.onNodeWithText("Accept all").performClick()
        settle()

        // In-flight: button stays visible and disabled so double-tap cannot re-submit.
        rule.onNodeWithTag("assistant-accept-all-verifications").assertIsDisplayed().assertIsNotEnabled()
        assertEquals(1, fixture.submitted.size)

        gate.complete(Unit)
        settle()

        rule.onNodeWithTag("assistant-accept-all-feedback").assertIsDisplayed()
        rule.onNodeWithText("Accepted 1 · 1 left to review one by one").assertIsDisplayed()
    }

    @Test
    fun olderHub404ShowsLocalizedUpgradeHint() {
        val fixture = Fixture(
            initialTodos = listOf(
                verificationTodo("v1", "Verify onboarding copy", askedAt = roundA),
                verificationTodo("v2", "Verify release checklist", askedAt = roundB),
            ),
            handler = { _, _ -> throw AcceptVerificationsUnsupportedException() },
        )
        mountTray(fixture, conversation = "main")
        rule.onNodeWithTag("assistant-accept-all-verifications").performClick()
        settle()
        rule.onNodeWithText("Accept all").performClick()
        settle()

        rule.onNodeWithTag("assistant-accept-all-feedback").assertIsDisplayed()
        rule.onNodeWithText("Accept all needs a Persona server update. You can still accept tasks one by one.").assertIsDisplayed()
    }

    private fun saveShot(name: String) {
        val dirPath = System.getProperty("persona.acceptAllShotsDir")?.takeIf(String::isNotBlank)
            ?: "build/accept-all-verifications-shots"
        val out = File(dirPath).also { it.mkdirs() }
        val bitmap = rule.onNodeWithTag("accept-all-shot-root").captureToImage().asAndroidBitmap()
        File(out, "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi", application = QuestionTestApplication::class)
    fun captureEnglishLight360dpTrayAndConfirm() {
        val fixture = Fixture(
            initialTodos = listOf(
                verificationTodo("v1", "Verify weekly backup summary", "Finished and ready for your check", roundA),
                verificationTodo("v2", "Verify calendar reminder sync", "Updated and verified on hub", roundB),
                decisionTodo("d1", "Confirm notification schedule"),
            ),
        )
        mountTray(fixture, conversation = "main", dark = false, inWindowDialogs = true)
        val acceptTouchHeightDp = with(rule.density) {
            rule.onNodeWithTag("assistant-accept-all-verifications")
                .assertIsDisplayed()
                .fetchSemanticsNode()
                .touchBoundsInRoot
                .height
                .toDp()
        }
        assertTrue("Touch target must stay >= 48dp (was $acceptTouchHeightDp)", acceptTouchHeightDp >= 48.dp)
        saveShot("en-light-tray")

        rule.onNodeWithTag("assistant-accept-all-verifications").performClick()
        settle()
        rule.onNodeWithText("Accept 2 tasks?").assertIsDisplayed()
        saveShot("en-light-confirm")
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi", application = QuestionTestApplication::class)
    fun captureChineseDark360dpTrayAndConfirm() {
        val fixture = Fixture(
            initialTodos = listOf(
                verificationTodo("v1", "确认每周备份摘要", "已完成，等你验收", roundA),
                verificationTodo("v2", "确认日历提醒同步", "已更新并通过检查", roundB),
                decisionTodo("d1", "确认通知推送时段"),
            ),
        )
        mountTray(fixture, conversation = "main", dark = true, inWindowDialogs = true)
        val acceptTouchHeightDp = with(rule.density) {
            rule.onNodeWithTag("assistant-accept-all-verifications")
                .assertIsDisplayed()
                .fetchSemanticsNode()
                .touchBoundsInRoot
                .height
                .toDp()
        }
        assertTrue("Touch target must stay >= 48dp (was $acceptTouchHeightDp)", acceptTouchHeightDp >= 48.dp)
        saveShot("zh-dark-tray")

        rule.onNodeWithTag("assistant-accept-all-verifications").performClick()
        settle()
        rule.onNodeWithText("通过这 2 项任务？").assertIsDisplayed() // i18n-ignore: localized screenshot assertion
        saveShot("zh-dark-confirm")
    }
}
