package persona.feature.chat

import android.content.Context
import android.content.res.Configuration
import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import java.time.Instant
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.After
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.PlanInfo
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.Supervision
import persona.core.contracts.TaskPlan
import persona.core.contracts.TaskProgress
import persona.core.contracts.Todo
import persona.core.contracts.TodoAgent
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.TasksApi
import persona.core.designsystem.AppStyle
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.domain.tasks.TasksStore

/**
 * 360dp narrow-screen visual verification captures for the unified expandable In progress tray
 * (English light collapsed/expanded and Chinese dark collapsed/expanded).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class AssistantRunningUnifiedShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private lateinit var scope: CoroutineScope
    private val nowIso = Instant.now().toString()

    private fun outDir(): File =
        File(System.getProperty("persona.shots") ?: System.getenv("PERSONA_SHOTS") ?: "build/running-tray-unified-shots").also { it.mkdirs() }

    @Before
    fun setUp() {
        scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        rule.activity.getSharedPreferences("persona-appearance", Context.MODE_PRIVATE).edit().clear().commit()
    }

    @After
    fun tearDown() {
        scope.cancel()
        rule.activity.getSharedPreferences("persona-appearance", Context.MODE_PRIVATE).edit().clear().commit()
    }

    private fun hostFor(todos: List<Todo>, sessions: List<Session>): AssistantTaskHost {
        val api = object : TasksApi {
            override val features: StateFlow<Set<String>> = MutableStateFlow(emptySet())
            override suspend fun todos(): List<Todo> = todos
            override suspend fun feed(conversation: String, since: String?): FeedResponse = FeedResponse()
            override suspend fun startPlan(id: String, remember: Boolean): TaskPlan = error("unused")
            override suspend fun dismissPlan(id: String): TaskPlan = error("unused")
            override suspend fun retryTask(todoId: String): Todo = error("unused")
            override suspend fun answerTaskStart(todoId: String, choice: String): Todo = error("unused")
            override suspend fun removeTask(todoId: String) = Unit
            override suspend fun route(conversation: String, todoId: String, text: String): FeedItem = error("unused")
            override suspend fun today(conversation: String): FeedItem = error("unused")
            override suspend fun mainConversation(): String = "main"
            override suspend fun inboxReply(itemId: String, text: String, card: String?) = Unit
        }
        val connection = object : HubConnection {
            override val state = MutableStateFlow(ConnectionState.WaitingForNetwork)
            override val events = MutableSharedFlow<ServerEvent>()
            override fun reconnect() = Unit
            override fun send(message: JsonObject) = true
        }
        val tasks = TasksStore(api, connection, scope).also {
            it.mainConversation.value = "main"
            it.load("main")
            it.reloadTodos()
        }
        return AssistantTaskHost(
            tasks = tasks,
            conversation = "main",
            sessions = sessions,
            machineName = { "MacBook" },
            onOpen = {},
            onError = {},
            say = {},
            pending = emptyList(),
            sheet = mutableStateOf(null),
        )
    }

    private fun capture(name: String) {
        val bitmap = rule.onNodeWithTag("running-tray-shot-root").captureToImage().asAndroidBitmap()
        File(outDir(), "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    private fun renderAndCapture(
        prefix: String,
        dark: Boolean,
        zh: Boolean,
    ) {
        val staleIso = Instant.now().minusSeconds(60 * 3600L).toString()
        val subWorker = Session(
            machineId = "box",
            sessionId = "w-sub",
            title = if (zh) "客户端实现" else "Android UI worker",
            state = "working",
            status = "working",
            activity = "Updating AssistantTrays.kt and running Robolectric tests",
            updatedAt = nowIso,
        )
        val checklistWorker = Session(
            machineId = "box",
            sessionId = "w-plan",
            title = if (zh) "迁移脚本" else "Migration worker",
            state = "working",
            status = "working",
            plan = PlanInfo(done = 2, total = 4, current = "Verify API payload backward compatibility"),
            activity = "Running gradle verification across feature:chat module",
            updatedAt = nowIso,
        )
        val parent = Todo(
            id = "parent-tray",
            title = if (zh) "统一进行中托盘列表" else "Unify In progress tray list",
            kind = "concern",
            origin = "main",
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val stepDone = Todo(
            id = "step-1",
            title = if (zh) "梳理跨端规范与步骤模型" else "Align step resolution rules",
            partOf = "parent-tray",
            origin = "main",
            doneAt = nowIso,
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val stepWorking = Todo(
            id = "step-2",
            title = if (zh) "实现行内原地展开交互" else "Build in-place row disclosure",
            partOf = "parent-tray",
            origin = "main",
            agents = listOf(TodoAgent("box", "w-sub", title = subWorker.title, linkedAt = nowIso)),
            supervision = Supervision(progress = TaskProgress(text = if (zh) "已完成折叠态降噪与展开区布局" else "Wiring expanded step list")),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val checklistTask = Todo(
            id = "task-checklist",
            title = if (zh) "验证接口与单测回归" else "Verify API and unit tests",
            origin = "main",
            agents = listOf(TodoAgent("box", "w-plan", title = checklistWorker.title, linkedAt = nowIso)),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val directTask = Todo(
            id = "task-direct",
            title = if (zh) "整理发布说明草稿" else "Draft release notes",
            origin = "main",
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val shelvedTask = Todo(
            id = "task-shelved",
            title = if (zh) "旧版调研记录" else "Archived exploration",
            origin = "main",
            createdAt = staleIso,
            updatedAt = staleIso,
        )

        val host = hostFor(
            todos = listOf(parent, stepDone, stepWorking, checklistTask, directTask, shelvedTask),
            sessions = listOf(subWorker, checklistWorker),
        )
        val store = AppStyleStore(rule.activity)
        val trayState = AssistantTrayState().apply { expanded = AssistantTray.Running }

        rule.setContent {
            val configuration = Configuration(LocalConfiguration.current).apply {
                uiMode = (uiMode and Configuration.UI_MODE_NIGHT_MASK.inv()) or
                    if (dark) Configuration.UI_MODE_NIGHT_YES else Configuration.UI_MODE_NIGHT_NO
            }
            CompositionLocalProvider(LocalConfiguration provides configuration, LocalAppStyleStore provides store) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                    Column(
                        Modifier
                            .fillMaxSize()
                            .background(PersonaTheme.palette.background)
                            .padding(vertical = Tokens.Space.m)
                            .testTag("running-tray-shot-root"),
                    ) {
                        Spacer(Modifier.weight(1f))
                        AssistantTrays(
                            host = host,
                            state = trayState,
                            requests = emptyList(),
                            inbox = emptyList(),
                            maximumHeight = { 560.dp },
                            busy = false,
                            enabled = true,
                            onApprove = {},
                            onReview = {},
                            onSend = {},
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        // Verify unified list (no mode toggle), count parity (3 folded rows == capsule 3 == header 3), and single-line 360dp header
        assertTrue(rule.onAllNodesWithTag("assistant-running-mode-toggle").fetchSemanticsNodes().isEmpty())
        rule.onAllNodes(hasText("3") and hasAnyAncestor(hasTestTag("assistant-entry-running")), useUnmergedTree = true)
            .assertCountEquals(1)
        rule.onNodeWithText(if (zh) "3 件" else "3 items", useUnmergedTree = true).assertIsDisplayed()
        val header = rule.onNodeWithTag("assistant-tray-header").fetchSemanticsNode().boundsInRoot
        val allBtn = rule.onNodeWithTag("assistant-task-board").fetchSemanticsNode().boundsInRoot
        val closeBtn = rule.onNodeWithTag("assistant-tray-close").fetchSemanticsNode().boundsInRoot
        assertTrue("Header controls must stay single-line on 360dp", kotlin.math.abs(allBtn.center.y - closeBtn.center.y) <= 4f)
        assertTrue("Close button must fit inside 360dp header", closeBtn.right <= header.right + 1f)

        // Capture collapsed state
        capture("$prefix-collapsed")

        // Expand the subtask row in place and capture
        rule.onNodeWithTag("assistant-progress-todo:parent-tray").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-row-steps-parent-tray").assertIsDisplayed()
        capture("$prefix-expanded")

        // Collapse subtask row and expand the checklist + Original row in place, then capture
        rule.onNodeWithTag("assistant-progress-todo:parent-tray").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-progress-todo:task-checklist").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-row-steps-task-checklist").performScrollTo().assertIsDisplayed()
        capture("$prefix-expanded-original")
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    fun capture360dpEnglishLightCollapsedAndExpanded() {
        renderAndCapture(prefix = "running-tray-360dp-en-light", dark = false, zh = false)
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
    fun capture360dpChineseDarkCollapsedAndExpanded() {
        renderAndCapture(prefix = "running-tray-360dp-zh-dark", dark = true, zh = true)
    }
}
