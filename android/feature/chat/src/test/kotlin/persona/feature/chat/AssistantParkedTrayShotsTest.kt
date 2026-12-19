package persona.feature.chat

import android.content.Context
import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.test.swipeDown
import androidx.compose.ui.test.swipeUp
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import java.time.Instant
import java.time.Year
import java.time.ZoneId
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.After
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
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.TasksApi
import persona.core.contracts.generated.TodoWait
import persona.core.contracts.generated.TodoWaitKind
import persona.core.contracts.generated.TodoWaitPRBlocker
import persona.core.contracts.generated.TodoWaitWatch
import persona.core.contracts.generated.TodoWaitWatchObservation
import persona.core.contracts.generated.TodoWaitWatchResult
import persona.core.contracts.generated.TodoWaitWatchRisk
import persona.core.contracts.generated.TodoWaitWatchTrigger
import persona.core.designsystem.AppStyle
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.domain.tasks.TasksStore
import persona.core.hub.HubError
import persona.core.hub.HubFailure

/**
 * Visual regression shots for the parked tray at 400dp phone width (light & dark, collapsed /
 * subtasks expanded / wait details expanded). PNGs are written under `build/parked-tray-shots/`
 * (or `-Dpersona.shots=<dir>`), never committed to git.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w400dp-h840dp-xhdpi")
class AssistantParkedTrayShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private lateinit var scope: CoroutineScope
    private val nowInstant = Instant.now()
    private val nowIso = nowInstant.toString()
    private val currentYear = Year.now(ZoneId.systemDefault()).value

    private fun out(): File =
        File(System.getProperty("persona.shots") ?: "build/parked-tray-shots").also { it.mkdirs() }

    private fun prefix(): String = System.getProperty("persona.shots.prefix") ?: "parked"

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

    private fun hostFor(
        todos: List<Todo>,
        sessions: List<Session> = emptyList(),
        onCheckWatch: (suspend (String, String) -> Unit)? = null,
        onStopWatch: (suspend (String, String) -> Unit)? = null,
    ): AssistantTaskHost {
        val currentTodos = mutableStateOf(todos)
        val api = object : TasksApi {
            override val features: StateFlow<Set<String>> = MutableStateFlow(emptySet())
            override suspend fun todos(): List<Todo> = currentTodos.value
            override suspend fun checkTaskWatch(todoId: String, parkAt: String) {
                onCheckWatch?.invoke(todoId, parkAt) ?: super.checkTaskWatch(todoId, parkAt)
            }
            override suspend fun stopTaskWatch(todoId: String, parkAt: String) {
                onStopWatch?.invoke(todoId, parkAt) ?: super.stopTaskWatch(todoId, parkAt)
            }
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
            machineName = { "Computer" },
            onOpen = {},
            onError = {},
            say = {},
            pending = emptyList(),
            sheet = mutableStateOf(null),
        )
    }

    @Test
    fun captureChineseParkedTrayStates() {
        val parent = Todo(
            id = "shot-parent",
            title = "客户端同步模块后续冲刺与封版交付",
            origin = "main",
            wait = TodoWait(
                kind = TodoWaitKind.ExternalEvent,
                waitingOn = "季度发布封版缓冲复核节点（截稿 12-19 09:00）与子待办验收结单",
                since = nowInstant.minusSeconds(26 * 3600).toString(),
                wakeCondition = "子待办完成文档整理、构建打包与封版验收后提前同步关单",
                wakeAt = "$currentYear-12-15T02:00:00Z",
                reason = "本父待办为聚合容器，前置本地子任务已全部验收，仅余最终发布清单完成后统一验收封版。",
            ),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val childA = Todo(
            id = "shot-child-a",
            title = "阶段六：公开文档整理与发布清单提交",
            origin = "main",
            partOf = "shot-parent",
            wait = TodoWait(
                kind = TodoWaitKind.PersonReply,
                waitingOn = "评审确认发布说明与多机型回归测试窗口",
                since = nowInstant.minusSeconds(14 * 3600).toString(),
            ),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val childB = Todo(
            id = "shot-child-b",
            title = "补齐封版清单与真机兼容性自检报告",
            origin = "main",
            partOf = "shot-parent",
            wait = TodoWait(
                kind = TodoWaitKind.ExternalEvent,
                waitingOn = "云打包构建产出与签名校验通过",
                since = nowInstant.minusSeconds(6 * 3600).toString(),
            ),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val prTask = Todo(
            id = "shot-pr",
            title = "跟踪运行时热升级就绪后补齐外部会话托管",
            origin = "main",
            prUrl = "https://github.com/org/repo/pull/21130",
            wait = TodoWait(
                kind = TodoWaitKind.PrMerge,
                waitingOn = "上游热升级协议放量与外部运行时托管演进",
                since = nowInstant.minusSeconds(22 * 3600).toString(),
                prBlockers = listOf(TodoWaitPRBlocker.ReviewRequired),
                url = "https://github.com/org/repo/pull/21130",
            ),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val overdueTask = Todo(
            id = "shot-overdue",
            title = "Android 端备份浏览与扩展镜像源",
            origin = "main",
            prUrl = "https://github.com/org/repo/pull/21838",
            wait = TodoWait(
                kind = TodoWaitKind.PrMerge,
                waitingOn = "上游 PR #21838 评审合并与端到端门禁放行",
                since = nowInstant.minusSeconds(3 * 3600).toString(),
                until = nowInstant.minusSeconds(1800).toString(),
                url = "https://github.com/org/repo/pull/21838",
            ),
            createdAt = nowIso,
            updatedAt = nowIso,
        )

        val host = hostFor(listOf(parent, childA, childB, prTask, overdueTask))
        val store = AppStyleStore(rule.activity)
        val trayState = AssistantTrayState().apply { expanded = AssistantTray.Parked }
        var dark by mutableStateOf(false)

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                    Box(
                        modifier = Modifier
                            .testTag("shot")
                            .width(400.dp)
                            .background(PersonaTheme.palette.background)
                            .padding(vertical = Tokens.Space.s),
                    ) {
                        AssistantTrays(
                            host = host,
                            state = trayState,
                            requests = emptyList(),
                            inbox = emptyList(),
                            maximumHeight = { 620.dp },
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

        fun snap(stateName: String) {
            for (d in listOf(false, true)) {
                dark = d
                rule.waitForIdle()
                val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
                val theme = if (d) "dark" else "light"
                File(out(), "${prefix()}_${theme}_${stateName}.png").outputStream()
                    .use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
            }
        }

        // 1. Collapsed state
        snap("collapsed")

        // 2. Subtasks expanded state
        rule.onNodeWithTag("assistant-parked-subtasks-toggle-shot-parent").performClick()
        rule.waitForIdle()
        snap("subtasks")

        // 3. Collapse subtasks, expand wait details on parent
        rule.onNodeWithTag("assistant-parked-subtasks-toggle-shot-parent").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-parked-wait-toggle-shot-parent").performClick()
        rule.waitForIdle()
        snap("details")
    }

    @Test
    fun captureParkWatchLightAndDarkStates() {
        val activeWatch = Todo(
            id = "shot-watch-active",
            title = "等待夜间集成构建与发布检查通过",
            origin = "main",
            wait = TodoWait(
                kind = TodoWaitKind.ExternalEvent,
                waitingOn = "CI 构建状态",
                since = nowInstant.minusSeconds(5 * 3600).toString(),
                wakeCondition = "主分支构建完成且输出包含 passed",
                until = nowInstant.plusSeconds(6 * 3600).toString(),
                watch = TodoWaitWatch(
                    parkAt = "2026-12-13T10:00:00Z",
                    machine = "build-box",
                    command = "gh run list --branch main --limit 1 --json status,conclusion",
                    intervalS = 120,
                    timeoutS = 30,
                    trigger = TodoWaitWatchTrigger.Match,
                    exitCode = 0,
                    match = "passed",
                    risk = TodoWaitWatchRisk.High,
                    observation = TodoWaitWatchObservation(
                        checkedAt = nowInstant.minusSeconds(180).toString(),
                        result = TodoWaitWatchResult(
                            exitCode = 0,
                            outputHash = "sha256:9f82c1e4",
                            summary = "构建进行中（阶段 4/6）",
                            matched = false,
                        ),
                        failures = 1,
                        hit = false,
                    ),
                ),
            ),
            createdAt = nowIso,
            updatedAt = nowIso,
        )
        val stoppedWatch = Todo(
            id = "shot-watch-stopped",
            title = "等待远端预发环境健康检查恢复",
            origin = "main",
            wait = TodoWait(
                kind = TodoWaitKind.ExternalEvent,
                waitingOn = "预发健康检查",
                since = nowInstant.minusSeconds(2 * 3600).toString(),
                watch = TodoWaitWatch(
                    parkAt = "2026-12-13T08:00:00Z",
                    machine = "staging-node",
                    command = "curl -fsS https://staging.example.invalid/healthz",
                    intervalS = 60,
                    timeoutS = 15,
                    trigger = TodoWaitWatchTrigger.ExitCode,
                    exitCode = 0,
                    risk = TodoWaitWatchRisk.Low,
                    stopped = true,
                    observation = TodoWaitWatchObservation(
                        checkedAt = nowInstant.minusSeconds(900).toString(),
                        result = TodoWaitWatchResult(
                            exitCode = 0,
                            summary = "HTTP 200 OK",
                            matched = true,
                        ),
                        hit = true,
                    ),
                ),
            ),
            createdAt = nowIso,
            updatedAt = nowIso,
        )

        val host = hostFor(
            todos = listOf(activeWatch, stoppedWatch),
            onCheckWatch = { _, _ ->
                throw HubFailure(
                    kind = HubError.Server,
                    message = "当前策略下该观察命令需要批准后才能执行。",
                    status = 403,
                    code = "forbidden",
                    retryable = false,
                    delivered = "none",
                )
            },
            onStopWatch = { _, _ -> },
        )
        val store = AppStyleStore(rule.activity)
        val trayState = AssistantTrayState().apply { expanded = AssistantTray.Parked }
        var dark by mutableStateOf(false)

        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                    Box(
                        modifier = Modifier
                            .testTag("shot")
                            .width(400.dp)
                            .background(PersonaTheme.palette.background)
                            .padding(vertical = Tokens.Space.s),
                    ) {
                        AssistantTrays(
                            host = host,
                            state = trayState,
                            requests = emptyList(),
                            inbox = emptyList(),
                            maximumHeight = { 740.dp },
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

        fun snap(stateName: String) {
            for (d in listOf(false, true)) {
                dark = d
                rule.waitForIdle()
                val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
                val theme = if (d) "dark" else "light"
                File(out(), "${prefix()}_${theme}_${stateName}.png").outputStream()
                    .use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
            }
        }

        // 1. Watch card expanded (summary + risk badge + observation + Check now / Stop watching buttons, command folded)
        rule.onNodeWithTag("assistant-parked-wait-toggle-shot-watch-active").performClick()
        rule.waitForIdle()
        snap("watch_summary")

        // 2. Command details expanded + inline 403 policy refusal error visible
        rule.onNodeWithTag("assistant-parked-watch-check-shot-watch-active").performClick()
        rule.onNodeWithTag("assistant-parked-watch-command-toggle-shot-watch-active").performClick()
        rule.waitForIdle()
        rule.onNode(hasScrollToNodeAction()).performTouchInput { swipeUp() }
        rule.waitForIdle()
        snap("watch_command_and_error")

        // 3. Collapse active watch and expand stopped watch (hit + Watch stopped state)
        rule.onNode(hasScrollToNodeAction()).performTouchInput { swipeDown() }
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-parked-wait-toggle-shot-watch-active").performClick()
        rule.onNodeWithTag("assistant-parked-wait-toggle-shot-watch-stopped").performClick()
        rule.waitForIdle()
        snap("watch_stopped")
    }
}
