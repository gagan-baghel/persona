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
import persona.core.contracts.generated.ConversationTray
import persona.core.contracts.generated.ConversationTrayEntries
import persona.core.contracts.generated.ConversationTrayEntry
import persona.core.contracts.generated.ConversationTrayEpoch
import persona.core.contracts.generated.ConversationTrayRow
import persona.core.contracts.generated.ConversationTrayRowKey
import persona.core.designsystem.AppStyle
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.domain.tasks.TasksStore

/**
 * 360dp narrow-screen visual verification captures for the server-ordered, server-counted In progress tray
 * with root-folded subtasks (EN/ZH × Light/Dark, collapsed and expanded subtask groups).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class AssistantRunningServerTrayShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private lateinit var scope: CoroutineScope
    private val nowIso = Instant.now().toString()

    private fun outDir(): File =
        File(System.getProperty("persona.shots") ?: System.getenv("PERSONA_SHOTS") ?: "build/running-server-tray-shots").also { it.mkdirs() }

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

    private fun row(key: String, root: String? = null, uncounted: Boolean? = null): ConversationTrayRow =
        ConversationTrayRow(
            key = ConversationTrayRowKey(key),
            root = root?.let(::ConversationTrayRowKey),
            uncounted = uncounted,
        )

    private fun hostFor(
        todos: List<Todo>,
        sessions: List<Session>,
        tray: ConversationTray,
    ): AssistantTaskHost {
        val api = object : TasksApi {
            override val features: StateFlow<Set<String>> = MutableStateFlow(setOf("assistant_tray"))
            override suspend fun todos(): List<Todo> = todos
            override suspend fun feed(conversation: String, since: String?): FeedResponse = FeedResponse(tray = tray)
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
        val bitmap = rule.onNodeWithTag("server-tray-shot-root").captureToImage().asAndroidBitmap()
        File(outDir(), "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    private fun renderAndCapture(
        prefix: String,
        dark: Boolean,
        zh: Boolean,
        captureCollapsed: Boolean,
        captureExpanded: Boolean,
    ) {
        val workerApi = Session(
            machineId = "box",
            sessionId = "w-api",
            title = if (zh) "契约与协议同步" else "Contract sync worker",
            state = "working",
            status = "working",
            activity = "Verifying conversation tray stream decoder",
            updatedAt = nowIso,
        )
        val workerUi = Session(
            machineId = "box",
            sessionId = "w-ui",
            title = if (zh) "进行中托盘交互" else "Tray folding worker",
            state = "working",
            status = "working",
            activity = "Checking narrow 360dp disclosure layout",
            updatedAt = nowIso,
        )
        val manualAgent = Session(
            machineId = "box",
            sessionId = "m-free",
            title = if (zh) "独立排查助手" else "Standalone release check",
            state = "working",
            status = "working",
            activity = if (zh) "正在核查构建产物与测试日志" else "Checking build outputs and logs",
            updatedAt = nowIso,
        )

        val rootTask = Todo(
            id = "t-release",
            title = if (zh) "服务端托盘排序与子任务折叠" else "Server tray order and folded subtasks",
            kind = "concern",
            origin = "main",
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val subDone = Todo(
            id = "t-step-done",
            title = if (zh) "生成共享线缆契约" else "Generate shared wire contract",
            partOf = "t-release",
            origin = "main",
            doneAt = nowIso,
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val subApi = Todo(
            id = "t-step-api",
            title = if (zh) "接入实时事件与版本去旧" else "Wire live tray events and rev guard",
            partOf = "t-release",
            origin = "main",
            agents = listOf(TodoAgent("box", "w-api", title = workerApi.title, linkedAt = nowIso)),
            supervision = Supervision(progress = TaskProgress(text = if (zh) "已完成单调版本与共享夹具断言" else "Monotonic rev and fixture checks passing")),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val subUi = Todo(
            id = "t-step-ui",
            title = if (zh) "父任务下折叠多个运行中子任务" else "Fold multiple running subtasks under root",
            partOf = "t-release",
            origin = "main",
            agents = listOf(TodoAgent("box", "w-ui", title = workerUi.title, linkedAt = nowIso)),
            supervision = Supervision(progress = TaskProgress(text = if (zh) "支持直达子任务详情与对应 Agent" else "Direct subtask and Agent links ready")),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val uncountedTask = Todo(
            id = "t-notes",
            title = if (zh) "整理个人待办清单" else "Review personal checklist",
            origin = "main",
            createdAt = nowIso,
            updatedAt = nowIso,
        )

        val tray = ConversationTray(
            epoch = ConversationTrayEpoch("shot-e1"),
            rev = 4,
            asOf = 1796000000000L,
            entries = ConversationTrayEntries(
                running = ConversationTrayEntry(
                    n = 2,
                    rows = listOf(
                        row("task:t-step-api", root = "task:t-release"),
                        row("task:t-release"),
                        row("task:t-step-ui", root = "task:t-release"),
                        row("agent:box/m-free"),
                        row("task:t-notes", uncounted = true),
                    ),
                ),
            ),
        )

        val host = hostFor(
            todos = listOf(rootTask, subDone, subApi, subUi, uncountedTask),
            sessions = listOf(workerApi, workerUi, manualAgent),
            tray = tray,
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
                            .testTag("server-tray-shot-root"),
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

        // Verify unified list (no Overview / Details toggle), server count 2 on capsule & header, and single-line header.
        assertTrue(rule.onAllNodesWithTag("assistant-running-mode-toggle").fetchSemanticsNodes().isEmpty())
        rule.onAllNodes(hasText("2") and hasAnyAncestor(hasTestTag("assistant-entry-running")), useUnmergedTree = true)
            .assertCountEquals(1)
        rule.onNodeWithText(if (zh) "2 件" else "2 items", useUnmergedTree = true).assertIsDisplayed()

        if (captureCollapsed) {
            capture("$prefix-collapsed")
        }

        if (captureExpanded) {
            rule.onNodeWithTag("assistant-progress-todo:t-release").performClick()
            rule.waitForIdle()
            rule.onNodeWithTag("assistant-row-steps-t-release").assertIsDisplayed()
            rule.onNodeWithTag("assistant-row-step-agent-t-step-api").assertIsDisplayed()
            rule.onNodeWithTag("assistant-row-step-agent-t-step-ui").assertIsDisplayed()
            capture("$prefix-expanded")
        }
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    fun capture360dpEnLightCollapsedAndExpanded() {
        renderAndCapture(
            prefix = "running-server-tray-360dp-en-light",
            dark = false,
            zh = false,
            captureCollapsed = true,
            captureExpanded = true,
        )
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    fun capture360dpEnDarkExpanded() {
        renderAndCapture(
            prefix = "running-server-tray-360dp-en-dark",
            dark = true,
            zh = false,
            captureCollapsed = false,
            captureExpanded = true,
        )
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
    fun capture360dpZhLightCollapsed() {
        renderAndCapture(
            prefix = "running-server-tray-360dp-zh-light",
            dark = false,
            zh = true,
            captureCollapsed = true,
            captureExpanded = false,
        )
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
    fun capture360dpZhDarkExpanded() {
        renderAndCapture(
            prefix = "running-server-tray-360dp-zh-dark",
            dark = true,
            zh = true,
            captureCollapsed = false,
            captureExpanded = true,
        )
    }
}
