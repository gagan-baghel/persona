package persona.feature.agents.taskskernel

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Paint
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasScrollToIndexAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.ByteArrayOutputStream
import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.TaskBrief
import persona.core.contracts.Todo
import persona.core.contracts.TodoDecision
import persona.core.contracts.TodoImage
import persona.core.contracts.api.ConditionalTaskRead
import persona.core.contracts.api.CoreTaskAccept
import persona.core.contracts.api.CoreTaskAcceptance
import persona.core.contracts.api.CoreTaskBlocker
import persona.core.contracts.api.CoreTaskContent
import persona.core.contracts.api.CoreTaskCreate
import persona.core.contracts.api.CoreTaskDetail
import persona.core.contracts.api.CoreTaskDetailRow
import persona.core.contracts.api.CoreTaskDoneCheck
import persona.core.contracts.api.CoreTaskGate
import persona.core.contracts.api.CoreTaskPatch
import persona.core.contracts.api.CoreTaskQuery
import persona.core.contracts.api.CoreTaskRetry
import persona.core.contracts.api.CoreTaskStartFailure
import persona.core.contracts.api.CoreTaskTimeline
import persona.core.contracts.api.CoreTaskValidators
import persona.core.contracts.api.CoreTaskWrite
import persona.core.contracts.api.CoreTaskWritten
import persona.core.contracts.api.CoreTasksApi
import persona.core.contracts.api.HandoffSourceRange
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.api.TaskRevision
import persona.core.contracts.api.TodoContextHandoff
import persona.core.contracts.api.TodoHandoffBudget
import persona.core.contracts.generated.CoreTaskPhase
import persona.core.contracts.generated.MachineID
import persona.core.contracts.generated.SessionID
import persona.core.contracts.generated.TaskExternalRun
import persona.core.contracts.generated.TaskExternalRunID
import persona.core.contracts.generated.TaskExternalRunSource
import persona.core.contracts.generated.TaskExternalRunStatus
import persona.core.contracts.generated.TaskExternalRunSummary
import persona.core.contracts.generated.TaskExternalRunURL
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskList
import persona.core.contracts.generated.TaskListCounts
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TaskPageCursor
import persona.core.contracts.generated.TaskSummary
import persona.core.contracts.generated.TaskTitle
import persona.core.contracts.generated.TodoActor
import persona.core.contracts.generated.TodoActorKind
import persona.core.contracts.generated.TodoBlockerID
import persona.core.contracts.generated.TodoChangeState
import persona.core.contracts.generated.TodoEntryType
import persona.core.contracts.generated.TodoRecap
import persona.core.contracts.generated.TodoResult
import persona.core.contracts.generated.TodoResultKind
import persona.core.contracts.generated.TodoRound
import persona.core.contracts.generated.TodoRoundKind
import persona.core.contracts.generated.TodoRunRef
import persona.core.contracts.generated.TodoTimelineEntry
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi")
class CoreTaskDetailSectionsUiTest {
    @get:Rule
    val rule = createComposeRule()

    private val managerId = TaskManagerID("assistant")
    private val taskId = TaskID("task-b26")
    private val address = TaskAddress(managerId, taskId)

    private fun samplePngBytes(): ByteArray {
        val bmp = Bitmap.createBitmap(120, 90, Bitmap.Config.ARGB_8888)
        val canvas = Canvas(bmp)
        canvas.drawColor(android.graphics.Color.rgb(34, 118, 210))
        val paint = Paint().apply { color = android.graphics.Color.rgb(255, 224, 102) }
        canvas.drawCircle(60f, 45f, 26f, paint)
        val out = ByteArrayOutputStream()
        bmp.compress(Bitmap.CompressFormat.PNG, 100, out)
        bmp.recycle()
        return out.toByteArray()
    }

    private fun fullDetail(
        stage: String? = "review",
        stageKind: String? = "code",
        phase: CoreTaskPhase = CoreTaskPhase.NeedsYou,
        doneAt: String? = null,
        startError: String? = "codex auth expired on workstation",
        startFailure: CoreTaskStartFailure? = CoreTaskStartFailure(
            code = "codex_not_logged_in",
            args = mapOf("launcher" to "codex", "directory" to "/workspace/project-alpha"),
            machine = "workstation",
            retry = true,
        ),
        retryWith: List<String> = listOf("claude"),
    ): CoreTaskDetail = CoreTaskDetail(
        task = CoreTaskDetailRow(
            summary = TaskSummary(
                id = taskId,
                manager = managerId,
                title = TaskTitle("Complete Core Task detail screen sections"),
                phase = phase,
                updatedAt = "2026-12-12T09:30:00Z",
            ),
            content = CoreTaskContent(
                notes = "Keep layout crisp on 360dp narrow phones in both Light and Dark themes.",
                createdAt = "2026-12-10T08:00:00Z",
                doneAt = doneAt,
                seenAt = "2026-12-11T12:00:00Z",
                quiet = false,
                stage = stage,
                stageKind = stageKind,
                startError = startError,
                startFailure = startFailure,
                retryWith = retryWith,
                brief = TaskBrief(
                    goal = "Render every already-decoded CoreTaskDetail field with existing design-system components.",
                    expectMinutes = 45,
                    outOfBounds = listOf(
                        "Do not modify PersonalTodo screens or main task list layout",
                        "Leave write routes for asks and decisions to follow-up PR",
                    ),
                    reason = "Close Android Core Tasks detail parity gap against Web TaskDetailView.",
                    request = TaskBrief.Request(
                        text = "Bring CoreTaskDetailScreen up to parity with brief, results, recap, rounds, decisions, external run, handoffs, and images.",
                        at = "2026-12-10T08:01:00Z",
                    ),
                    handover = "Verify 360dp wrapping across Light and Dark captures before opening PR.",
                    reconstructed = true,
                ),
                externalRun = TaskExternalRun(
                    source = TaskExternalRunSource("github-actions"),
                    runId = TaskExternalRunID("ci-987654"),
                    status = TaskExternalRunStatus.Running,
                    updatedAt = "2026-12-12T09:20:00Z",
                    summary = TaskExternalRunSummary("Android debug unit tests and static guards in progress"),
                    url = TaskExternalRunURL("https://github.com/nwverse/persona/actions/runs/987654"),
                ),
                images = listOf(
                    TodoImage(
                        id = "img-ready",
                        mime = "image/png",
                        width = 120,
                        height = 90,
                        url = "/api/v1/tasks/task-b26/images/img-ready?manager=assistant",
                        name = "layout-check.png",
                    ),
                    TodoImage(
                        id = "img-fail",
                        mime = "image/png",
                        width = 120,
                        height = 90,
                        url = "/api/v1/tasks/task-b26/images/img-fail?manager=assistant",
                        name = "retry-sample.png",
                    ),
                    TodoImage(
                        id = "img-evil",
                        mime = "image/png",
                        url = "https://evil.example/bypass.png",
                        name = "ignored.png",
                    ),
                ),
            ),
        ),
        criteria = listOf(
            CoreTaskDetail.Criterion(
                criterion = "All decoded CoreTaskDetail sections render cleanly at 360dp",
                state = CoreTaskDetail.Criterion.State.Met,
                evidence = "Verified with Robolectric UI tests and Light/Dark captures",
            ),
        ),
        rounds = listOf(
            TodoRound(
                id = "start",
                kind = TodoRoundKind.START,
                at = "2026-12-10T08:02:00Z",
                header = TodoTimelineEntry(
                    id = "e-start",
                    type = TodoEntryType.Instruction,
                    at = "2026-12-10T08:02:00Z",
                    actor = TodoActor(kind = TodoActorKind.OWNER),
                    text = "Implement all decoded sections without touching core-paths.",
                ),
                entries = listOf(
                    TodoTimelineEntry(
                        id = "e-run-1",
                        type = TodoEntryType.Run,
                        at = "2026-12-10T08:20:00Z",
                        actor = TodoActor(kind = TodoActorKind.RUN),
                        text = "Built TodoStageBar, start failure card, and brief sections.",
                        turns = 4,
                    ),
                ),
            ),
            TodoRound(
                id = "r-2",
                kind = TodoRoundKind.OWNER,
                at = "2026-12-12T09:00:00Z",
                entries = listOf(
                    TodoTimelineEntry(
                        id = "e-review-1",
                        type = TodoEntryType.Review,
                        at = "2026-12-12T09:15:00Z",
                        actor = TodoActor(kind = TodoActorKind.PERSONA),
                        text = "Reviewing 360dp Light and Dark layout alignment.",
                        live = true,
                    ),
                ),
            ),
        ),
        decisions = listOf(
            TodoDecision(
                id = "dec-old",
                question = "How should private task images load?",
                choice = "Reuse legacy TasksStore directly",
                reason = "Initial draft before checking CoreTasksApi",
                source = "agent",
                supersededBy = "dec-new",
                createdAt = "2026-12-10T08:30:00Z",
            ),
            TodoDecision(
                id = "dec-new",
                question = "How should private task images load?",
                choice = "Call CoreTasksApi.image(address, imageId) directly",
                reason = "Avoids touching core-paths and matches task image URLs",
                source = "card",
                supersedesId = "dec-old",
                createdAt = "2026-12-11T11:00:00Z",
            ),
        ),
        results = listOf(
            TodoResult(
                id = "res-pr",
                kind = TodoResultKind.CHANGE,
                at = "2026-12-12T09:10:00Z",
                url = "https://github.com/nwverse/persona/pull/31386",
                state = TodoChangeState.MERGED,
                run = TodoRunRef(MachineID("m1"), SessionID("s1"), title = "Android Builder"),
            ),
            TodoResult(
                id = "res-report",
                kind = TodoResultKind.REPORT,
                at = "2026-12-12T09:25:00Z",
                text = "All 7 Python static guards and Gradle unit tests passed.",
                url = "javascript:alert(1)",
            ),
        ),
        recap = TodoRecap(
            since = "2026-12-11T12:00:00Z",
            round = "r-2",
            counts = mapOf("review" to 2, "result" to 1),
        ),
        handoffs = listOf(
            TodoContextHandoff(
                id = "ho-1",
                summary = "Handed over verified Gradle build state and 360dp visual review notes.",
                sourceTier = "@fast",
                sourceModel = "claude-sonnet",
                targetTier = "@pro",
                targetModel = "codex-5",
                budget = TodoHandoffBudget(limitTokens = 4000, reservedTokens = 500, keptTokens = 1280, omittedItems = 2),
                targetMachine = "workstation",
                sourceRanges = listOf(
                    HandoffSourceRange(machineId = "m1", sessionId = "s1", fromSeq = 1, toSeq = 24, itemCount = 24),
                ),
                deliveryStatusWire = "accepted",
                deliveredAt = "2026-12-12T08:45:00Z",
            ),
            TodoContextHandoff(
                id = "ho-2",
                summary = "Fallback handoff attempt while secondary machine was asleep.",
                targetMachine = "backup-node",
                deliveryStatusWire = "rejected",
                deliveryError = "Target node offline during handoff delivery",
            ),
        ),
    )

    private fun emptyDetail(): CoreTaskDetail = CoreTaskDetail(
        task = CoreTaskDetailRow(
            summary = TaskSummary(
                id = taskId,
                manager = managerId,
                title = TaskTitle("Minimal task with no optional sections"),
                phase = CoreTaskPhase.Idle,
                updatedAt = "2026-12-12T09:00:00Z",
            ),
            content = CoreTaskContent(
                notes = "",
                createdAt = "2026-12-10T08:00:00Z",
                quiet = false,
            ),
        ),
        criteria = emptyList(),
        rounds = emptyList(),
        decisions = emptyList(),
        results = emptyList(),
        recap = null,
        handoffs = emptyList(),
    )

    private fun sampleTimeline(): CoreTaskTimeline = CoreTaskTimeline(
        id = taskId,
        manager = managerId,
        events = listOf(
            CoreTaskTimeline.Event(CoreTaskTimeline.Kind.Created, "2026-12-10T08:00:00Z"),
        ),
    )

    @Test
    fun rendersAllDecodedSectionsInteractiveStatesAnd360dpWrapping() {
        val openedUrls = mutableListOf<String>()
        val uriHandler = object : UriHandler {
            override fun openUri(uri: String) {
                openedUrls += uri
            }
        }
        val api = RecordingCoreTasksApi(
            detail = fullDetail(),
            timeline = sampleTimeline(),
            images = mutableMapOf("img-ready" to Result.success(samplePngBytes())),
        )
        val controller = CoreTasksController(managerId, api, canWrite = true)

        rule.setContent {
            CompositionLocalProvider(LocalUriHandler provides uriHandler) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    CoreTaskDetailScreen(
                        address = address,
                        controller = controller,
                        canWrite = true,
                        onBack = {},
                        onOpenTask = {},
                        onOpenSession = {},
                        modifier = Modifier.fillMaxSize(),
                    )
                }
            }
        }
        rule.waitForIdle()

        val list = rule.onNode(hasScrollToIndexAction())

        // 1) TodoStageBar rendered instead of plain-text stage metadata row.
        list.performScrollToNode(hasTestTag("core-detail-stage-card"))
        rule.onNodeWithTag("core-detail-stage-card").assertIsDisplayed()
        val stageDesc = rule.onNodeWithTag("todo-stage").fetchSemanticsNode()
            .config[SemanticsProperties.ContentDescription].single()
        assertEquals("Stage: Review (step 3 of 6)", stageDesc)

        // 2) Start failure diagnostic card: coded headline, launcher retry, plain retry, details toggle.
        list.performScrollToNode(hasTestTag("core-detail-start-failure-card"))
        rule.onNodeWithTag("core-detail-start-failure-card").assertIsDisplayed()
        rule.onNodeWithTag("core-detail-start-failure-headline").assertIsDisplayed()
        rule.onNodeWithTag("core-detail-retry-launcher-claude").performClick()
        rule.waitForIdle()
        assertEquals(listOf(CoreTaskRetry(launcher = "claude")), api.retryCalls)

        rule.onNodeWithTag("core-detail-retry").performClick()
        rule.waitForIdle()
        assertEquals(CoreTaskRetry(launcher = null), api.retryCalls.last())

        rule.onAllNodesWithTag("core-detail-start-failure-details").assertCountEquals(0)
        rule.onNodeWithTag("core-detail-start-failure-details-toggle").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("core-detail-start-failure-details").assertIsDisplayed()
        rule.onNodeWithText("/workspace/project-alpha").assertIsDisplayed()

        // 3) Recap & Results (safe PR link opens, unsafe javascript: link is ignored).
        list.performScrollToNode(hasTestTag("core-detail-recap-card"))
        rule.onNodeWithTag("core-detail-recap-card").assertIsDisplayed()
        list.performScrollToNode(hasTestTag("core-detail-result-row-0"))
        rule.onNodeWithText("nwverse/persona#31386").assertIsDisplayed()
        rule.onNodeWithTag("core-detail-result-row-0").performClick()
        assertEquals(listOf("https://github.com/nwverse/persona/pull/31386"), openedUrls)
        list.performScrollToNode(hasTestTag("core-detail-result-row-1"))
        rule.onNodeWithText("All 7 Python static guards and Gradle unit tests passed.").assertIsDisplayed()
        rule.onNodeWithTag("core-detail-result-row-1").performClick()
        assertEquals(1, openedUrls.size)

        // 4) Brief (goal, expect, reconstructed, reason, request context, constraints, handover).
        list.performScrollToNode(hasTestTag("core-detail-brief-card"))
        rule.onNodeWithTag("core-detail-brief-goal").assertIsDisplayed()
        rule.onNodeWithTag("core-detail-brief-constraints").assertIsDisplayed()
        rule.onNodeWithTag("core-detail-brief-handover").assertIsDisplayed()

        // 5) Images: ready thumbnail rendered, evil URL filtered out, failed thumbnail shows retry and recovers on retry.
        list.performScrollToNode(hasTestTag("core-detail-images-section"))
        rule.onNodeWithTag("core-detail-image-thumb-img-ready").assertIsDisplayed()
        rule.onAllNodesWithTag("core-detail-image-thumb-img-evil").assertCountEquals(0)
        rule.waitUntil(timeoutMillis = 5_000) {
            rule.onAllNodesWithTag("core-detail-image-retry-img-fail").fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNodeWithTag("core-detail-image-retry-img-fail").assertIsDisplayed()
        api.images["img-fail"] = Result.success(samplePngBytes())
        rule.onNodeWithTag("core-detail-image-retry-img-fail").performClick()
        rule.waitUntil(timeoutMillis = 5_000) {
            rule.onAllNodesWithTag("core-detail-image-retry-img-fail").fetchSemanticsNodes().isEmpty()
        }

        // 6) External run: status, source/id, summary, safe link button.
        list.performScrollToNode(hasTestTag("core-detail-external-run-card"))
        rule.onNodeWithText("github-actions / ci-987654").assertIsDisplayed()
        rule.onNodeWithTag("core-detail-external-run-open").performClick()
        assertEquals("https://github.com/nwverse/persona/actions/runs/987654", openedUrls.last())

        // 7) Decisions: active shown, superseded hidden by default, toggle shows/hides revised.
        list.performScrollToNode(hasTestTag("core-detail-decisions-header"))
        rule.onNodeWithText("Chose: Call CoreTasksApi.image(address, imageId) directly").assertIsDisplayed()
        rule.onAllNodesWithText("Chose: Reuse legacy TasksStore directly").assertCountEquals(0)
        list.performScrollToNode(hasTestTag("core-detail-decisions-history-toggle"))
        rule.onNodeWithTag("core-detail-decisions-history-toggle").performClick()
        rule.waitForIdle()
        list.performScrollToNode(hasText("Chose: Reuse legacy TasksStore directly"))
        rule.onNodeWithText("Chose: Reuse legacy TasksStore directly").assertIsDisplayed()

        // 8) Context handoffs: route, summary, budget, and delivery error.
        list.performScrollToNode(hasTestTag("core-detail-handoff-row-0"))
        rule.onNodeWithText("fast · claude-sonnet → pro · codex-5").assertIsDisplayed()
        list.performScrollToNode(hasTestTag("core-detail-handoff-row-1"))
        rule.onNodeWithText("Target node offline during handoff delivery").assertIsDisplayed()

        // 9) Supervision rounds: collapsed by default, expands on tap, collapses again.
        list.performScrollToNode(hasTestTag("core-detail-rounds-toggle"))
        rule.onAllNodesWithTag("core-detail-round-row-0").assertCountEquals(0)
        rule.onNodeWithTag("core-detail-rounds-toggle").performClick()
        rule.waitForIdle()
        list.performScrollToNode(hasTestTag("core-detail-round-row-0"))
        rule.onNodeWithText("Implement all decoded sections without touching core-paths.").assertIsDisplayed()
        list.performScrollToNode(hasTestTag("core-detail-round-row-1"))
        rule.onNodeWithText("Reviewing 360dp Light and Dark layout alignment.").assertIsDisplayed()

        // Plain-text stage metadata row is absent.
        list.performScrollToNode(hasText("Details"))
        rule.onAllNodesWithText("Stage").assertCountEquals(0)
    }

    @Test
    fun hidesOptionalSectionsWhenEmptyAndRespectsGeneralStageAndRetryFalse() {
        val api = RecordingCoreTasksApi(
            detail = emptyDetail(),
            timeline = sampleTimeline(),
        )
        val controller = CoreTasksController(managerId, api, canWrite = true)

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CoreTaskDetailScreen(
                    address = address,
                    controller = controller,
                    canWrite = true,
                    onBack = {},
                    onOpenTask = {},
                    onOpenSession = {},
                    modifier = Modifier.fillMaxSize(),
                )
            }
        }
        rule.waitForIdle()

        rule.onAllNodesWithTag("core-detail-stage-card").assertCountEquals(0)
        rule.onAllNodesWithTag("core-detail-start-failure-card").assertCountEquals(0)
        rule.onAllNodesWithTag("core-detail-recap-card").assertCountEquals(0)
        rule.onAllNodesWithTag("core-detail-results-header").assertCountEquals(0)
        rule.onAllNodesWithTag("core-detail-brief-card").assertCountEquals(0)
        rule.onAllNodesWithTag("core-detail-images-section").assertCountEquals(0)
        rule.onAllNodesWithTag("core-detail-external-run-card").assertCountEquals(0)
        rule.onAllNodesWithTag("core-detail-decisions-header").assertCountEquals(0)
        rule.onAllNodesWithTag("core-detail-handoffs-header").assertCountEquals(0)
        rule.onAllNodesWithTag("core-detail-rounds-toggle").assertCountEquals(0)
    }

    @Test
    fun hidesPlainRetryWhenFailureForbidsRetryAndHidesGeneralStageBar() {
        val detail = fullDetail(
            stage = "develop",
            stageKind = "general",
            startError = "directory missing",
            startFailure = CoreTaskStartFailure(
                code = "directory_missing",
                args = mapOf("directory" to "/missing/path"),
                machine = "studio",
                retry = false,
            ),
            retryWith = listOf("pi"),
        )
        val api = RecordingCoreTasksApi(detail = detail, timeline = sampleTimeline())
        val controller = CoreTasksController(managerId, api, canWrite = true)

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CoreTaskDetailScreen(
                    address = address,
                    controller = controller,
                    canWrite = true,
                    onBack = {},
                    onOpenTask = {},
                    onOpenSession = {},
                    modifier = Modifier.fillMaxSize(),
                )
            }
        }
        rule.waitForIdle()

        rule.onAllNodesWithTag("core-detail-stage-card").assertCountEquals(0)
        rule.onNodeWithTag("core-detail-start-failure-card").assertIsDisplayed()
        rule.onNodeWithTag("core-detail-retry-launcher-pi").assertIsDisplayed()
        rule.onAllNodesWithTag("core-detail-retry").assertCountEquals(0)
    }

    @Test
    fun terminalTaskMarksStageBarDoneAndHidesStartFailureCard() {
        val detail = fullDetail(
            stage = "merge",
            stageKind = "code",
            phase = CoreTaskPhase.Done,
            doneAt = "2026-12-12T10:00:00Z",
        )
        val api = RecordingCoreTasksApi(detail = detail, timeline = sampleTimeline())
        val controller = CoreTasksController(managerId, api, canWrite = true)

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CoreTaskDetailScreen(
                    address = address,
                    controller = controller,
                    canWrite = true,
                    onBack = {},
                    onOpenTask = {},
                    onOpenSession = {},
                    modifier = Modifier.fillMaxSize(),
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("core-detail-stage-card").assertIsDisplayed()
        val stageDesc = rule.onNodeWithTag("todo-stage").fetchSemanticsNode()
            .config[SemanticsProperties.ContentDescription].single()
        assertEquals("Stage: Done (step 5 of 5)", stageDesc)
        rule.onAllNodesWithTag("core-detail-start-failure-card").assertCountEquals(0)
    }

    @Test
    fun capture360dpLightAndDarkScreenshotsWhenRequested() {
        val shotsDirPath = (System.getProperty("persona.shots") ?: System.getenv("PERSONA_SHOTS"))
            ?.takeIf(String::isNotBlank) ?: return
        val shotsDir = File(shotsDirPath).also { it.mkdirs() }

        var dark by mutableStateOf(false)
        val api = RecordingCoreTasksApi(
            detail = fullDetail(),
            timeline = sampleTimeline(),
            images = mutableMapOf("img-ready" to Result.success(samplePngBytes())),
        )
        val controller = CoreTasksController(managerId, api, canWrite = true)

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = dark, reduceMotion = true) {
                CoreTaskDetailScreen(
                    address = address,
                    controller = controller,
                    canWrite = true,
                    onBack = {},
                    onOpenTask = {},
                    onOpenSession = {},
                    modifier = Modifier.fillMaxSize(),
                )
            }
        }
        rule.waitForIdle()

        fun saveShot(name: String) {
            rule.waitForIdle()
            val bmp = rule.onRoot().captureToImage().asAndroidBitmap()
            File(shotsDir, "$name.png").outputStream().use {
                assertTrue(bmp.compress(Bitmap.CompressFormat.PNG, 100, it))
            }
        }

        val list = rule.onNode(hasScrollToIndexAction())
        // First pass expands interactive sections cleanly so both Light and Dark show matching expanded views.
        list.performScrollToNode(hasTestTag("core-detail-images-section"))
        rule.waitUntil(timeoutMillis = 5_000) {
            rule.onAllNodesWithTag("core-detail-image-retry-img-fail").fetchSemanticsNodes().isNotEmpty()
        }
        list.performScrollToNode(hasTestTag("core-detail-decisions-history-toggle"))
        rule.onNodeWithTag("core-detail-decisions-history-toggle").performClick()
        list.performScrollToNode(hasTestTag("core-detail-rounds-toggle"))
        rule.onNodeWithTag("core-detail-rounds-toggle").performClick()
        list.performScrollToNode(hasTestTag("core-detail-start-failure-details-toggle"))
        rule.onNodeWithTag("core-detail-start-failure-details-toggle").performClick()

        for (isDark in listOf(false, true)) {
            val suffix = if (isDark) "dark" else "light"
            rule.runOnIdle { dark = isDark }
            rule.waitForIdle()

            // 1. Top: Header + TodoStageBar + StartFailureCard (expanded details)
            list.performScrollToNode(hasTestTag("core-detail-toggle-done"))
            saveShot("01-top-header-stage-startfail-$suffix")

            // 2. StartFailure details + Recap + Deliverables
            list.performScrollToNode(hasTestTag("core-detail-result-row-1"))
            saveShot("02-startfail-recap-results-$suffix")

            // 3. Brief
            list.performScrollToNode(hasTestTag("core-detail-brief-card"))
            saveShot("03-brief-$suffix")

            // 4. Images (full ready + failed retry strip) + Done criteria + External run
            list.performScrollToNode(hasTestTag("core-detail-images-section"))
            saveShot("04-images-$suffix")

            list.performScrollToNode(hasTestTag("core-detail-external-run-card"))
            saveShot("05-external-run-decisions-$suffix")

            // 5. Decisions (with revised) + Handoffs + Rounds (expanded)
            list.performScrollToNode(hasTestTag("core-detail-round-row-1"))
            saveShot("06-handoffs-rounds-expanded-$suffix")
        }
    }

    private class RecordingCoreTasksApi(
        private val detail: CoreTaskDetail,
        private val timeline: CoreTaskTimeline,
        val images: MutableMap<String, Result<ByteArray>> = mutableMapOf(),
    ) : CoreTasksApi {
        val retryCalls = mutableListOf<CoreTaskRetry>()

        override suspend fun list(
            manager: TaskManagerID,
            query: CoreTaskQuery,
            cursor: TaskPageCursor?,
            ifNoneMatch: String?,
        ): ConditionalTaskRead<TaskList> = ConditionalTaskRead.Updated(
            TaskList(tasks = listOf(detail.task.summary), counts = TaskListCounts(1, 0, 1)),
            CoreTaskValidators(etag = null, revision = null),
        )

        override suspend fun revision(
            manager: TaskManagerID,
            ifNoneMatch: TaskRevision?,
        ): ConditionalTaskRead<TaskRevision> = ConditionalTaskRead.Updated(
            TaskRevision("rev-1"),
            CoreTaskValidators(etag = null, revision = TaskRevision("rev-1")),
        )

        override suspend fun detail(address: TaskAddress): CoreTaskDetail = detail
        override suspend fun timeline(address: TaskAddress): CoreTaskTimeline = timeline

        override suspend fun image(address: TaskAddress, imageId: String): ByteArray =
            images[imageId]?.getOrThrow() ?: error("image not found: $imageId")

        override suspend fun create(manager: TaskManagerID, input: CoreTaskCreate, operationId: String): CoreTaskWrite =
            error("unused")

        override suspend fun patch(address: TaskAddress, input: CoreTaskPatch): CoreTaskWrite =
            CoreTaskWrite(
                CoreTaskWritten(
                    id = address.id,
                    manager = address.manager,
                    title = detail.task.summary.title,
                    notes = detail.task.content.notes,
                    createdAt = detail.task.content.createdAt,
                    updatedAt = detail.task.summary.updatedAt,
                    quiet = detail.task.content.quiet,
                ),
            )

        override suspend fun delete(address: TaskAddress) = Unit
        override suspend fun setSeen(address: TaskAddress, seen: Boolean): CoreTaskWrite = patch(address, CoreTaskPatch())
        override suspend fun setQuiet(address: TaskAddress, quiet: Boolean): CoreTaskWrite = patch(address, CoreTaskPatch())
        override suspend fun accept(address: TaskAddress, input: CoreTaskAccept): CoreTaskAcceptance = CoreTaskAcceptance(ok = true)
        override suspend fun doneCheck(address: TaskAddress, apply: Boolean): CoreTaskDoneCheck =
            CoreTaskDoneCheck(CoreTaskDoneCheck.Verdict.Done, "ok", true, "", 1)

        override suspend fun retry(address: TaskAddress, input: CoreTaskRetry): Todo {
            retryCalls += input
            return Todo(id = address.id.raw, title = detail.task.summary.title.raw)
        }

        override suspend fun blockers(address: TaskAddress): List<CoreTaskGate> = emptyList()
        override suspend fun addBlocker(address: TaskAddress, blocker: CoreTaskBlocker): CoreTaskGate = error("unused")
        override suspend fun satisfyBlocker(address: TaskAddress, blockerId: TodoBlockerID) = Unit
        override suspend fun removeBlocker(address: TaskAddress, blockerId: TodoBlockerID) = Unit
    }
}
