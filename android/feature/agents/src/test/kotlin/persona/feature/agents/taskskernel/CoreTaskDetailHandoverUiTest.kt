package persona.feature.agents.taskskernel

import android.graphics.Bitmap
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasScrollToIndexAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextClearance
import androidx.compose.ui.test.performTextInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionCapabilities
import persona.core.contracts.SessionKey
import persona.core.contracts.Todo
import persona.core.contracts.TodoAgent
import persona.core.contracts.api.AgentLauncher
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
import persona.core.contracts.api.CoreTaskHandoffInput
import persona.core.contracts.api.CoreTaskPatch
import persona.core.contracts.api.CoreTaskQuery
import persona.core.contracts.api.CoreTaskRetry
import persona.core.contracts.api.CoreTaskTimeline
import persona.core.contracts.api.CoreTaskValidators
import persona.core.contracts.api.CoreTaskWrite
import persona.core.contracts.api.CoreTaskWritten
import persona.core.contracts.api.CoreTasksApi
import persona.core.contracts.api.HandoffDeliveryStatus
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.api.TaskRevision
import persona.core.contracts.api.TodoContextHandoff
import persona.core.contracts.api.TodoHandoffBudget
import persona.core.contracts.generated.CoreTaskPhase
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskList
import persona.core.contracts.generated.TaskListCounts
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TaskPageCursor
import persona.core.contracts.generated.TaskSummary
import persona.core.contracts.generated.TaskTitle
import persona.core.contracts.generated.TodoBlockerID
import persona.core.designsystem.AppFeedback
import persona.core.designsystem.AppStyle
import persona.core.designsystem.FeedbackAction
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi")
class CoreTaskDetailHandoverUiTest {
    @get:Rule
    val rule = createComposeRule()

    private val managerId = TaskManagerID("assistant")
    private val taskId = TaskID("task-b26c")
    private val address = TaskAddress(managerId, taskId)

    private fun textField(tag: String) = rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag(tag)))

    private fun sampleMachines(): List<Machine> = listOf(
        Machine(id = "studio", name = "Studio Mac", online = true),
        Machine(id = "mini", name = "Build Mini", online = true),
        Machine(id = "offline-box", name = "Offline Box", online = false),
    )

    private fun sampleSessions(): List<Session> = listOf(
        Session(
            machineId = "studio",
            sessionId = "sess-active",
            title = "Android Tasks Detail",
            cwd = "/work/persona",
            status = "working",
            state = "working",
            launcher = "codex",
            agent = "codex",
            spaceName = "Persona",
            capabilities = SessionCapabilities(send = true),
        ),
        Session(
            machineId = "mini",
            sessionId = "sess-review",
            title = "Release Verification",
            cwd = "/work/persona",
            status = "idle",
            state = "idle",
            launcher = "claude",
            agent = "claude",
            spaceName = "QA",
            capabilities = SessionCapabilities(send = true),
        ),
        Session(
            machineId = "studio",
            sessionId = "sess-readonly",
            title = "Read-only Observer",
            cwd = "/work/persona",
            status = "idle",
            state = "idle",
            launcher = "claude",
            capabilities = SessionCapabilities(send = false),
        ),
        Session(
            machineId = "offline-box",
            sessionId = "sess-offline",
            title = "Offline Session",
            cwd = "/work/persona",
            status = "idle",
            state = "idle",
            launcher = "claude",
            capabilities = SessionCapabilities(send = true),
        ),
        Session(
            machineId = "studio",
            sessionId = "sess-assistant",
            title = "Persona Main",
            assistant = true,
            status = "idle",
            state = "idle",
        ),
    )

    private fun baseDetail(
        agents: List<TodoAgent> = listOf(
            TodoAgent(
                machineId = "studio",
                sessionId = "sess-active",
                title = "Android Tasks Detail",
                agent = "codex",
                linkedAt = "2026-12-13T10:00:00Z",
            ),
            TodoAgent(
                machineId = "mini",
                sessionId = "sess-past",
                title = "Initial Contract Audit",
                agent = "claude",
                linkedAt = "2026-12-12T08:00:00Z",
                releasedAt = "2026-12-12T12:00:00Z",
            ),
        ),
        handoffs: List<TodoContextHandoff> = listOf(
            TodoContextHandoff(
                id = "ho-initial",
                summary = "Carried Android contracts and verified write endpoints before UI polish.",
                sourceTier = "review",
                targetTier = "develop",
                targetModel = "gpt-5.4",
                targetMachine = "studio",
                budget = TodoHandoffBudget(limitTokens = 24000, keptTokens = 9600),
                deliveryStatusWire = "accepted",
                deliveredAt = "2026-12-13T09:30:00Z",
            ),
        ),
        phase: CoreTaskPhase = CoreTaskPhase.Working,
        doneAt: String? = null,
    ): CoreTaskDetail = CoreTaskDetail(
        task = CoreTaskDetailRow(
            summary = TaskSummary(
                id = taskId,
                manager = managerId,
                title = TaskTitle("Ship CoreTaskDetail handover & agent linking"),
                phase = phase,
                updatedAt = "2026-12-13T10:15:00Z",
            ),
            content = CoreTaskContent(
                notes = "Finish handover submission and linked agent management for Android.",
                createdAt = "2026-12-12T09:00:00Z",
                doneAt = doneAt,
                quiet = false,
                agents = agents,
            ),
        ),
        criteria = emptyList(),
        rounds = emptyList(),
        decisions = emptyList(),
        handoffs = handoffs,
    )

    private fun sampleTimeline(): CoreTaskTimeline = CoreTaskTimeline(
        id = taskId,
        manager = managerId,
        events = listOf(
            CoreTaskTimeline.Event(CoreTaskTimeline.Kind.Created, "2026-12-12T09:00:00Z"),
        ),
    )

    @Test
    fun supportFiltersCandidatesOrdersLinkedFirstAndExcludesBoundFromBindPicker() {
        val machines = sampleMachines()
        val sessions = sampleSessions()
        val linked = listOf(
            TodoAgent(machineId = "studio", sessionId = "sess-active"),
            TodoAgent(machineId = "mini", sessionId = "sess-review", releasedAt = "2026-12-12T00:00:00Z"),
        )

        val handoverCandidates = CoreTaskHandoverSupport.eligibleHandoverSessions(sessions, machines, linked)
        assertEquals(listOf("sess-active", "sess-review"), handoverCandidates.map { it.sessionId })

        val bindCandidates = CoreTaskHandoverSupport.eligibleBindSessions(sessions, machines, linked)
        assertEquals(listOf("sess-review"), bindCandidates.map { it.sessionId })

        val machineNames = machines.associate { it.id to it.displayName }
        assertEquals(
            listOf("sess-review"),
            CoreTaskHandoverSupport.filterSessions(handoverCandidates, machineNames, "build mini qa").map { it.sessionId },
        )
        assertTrue(CoreTaskHandoverSupport.filterSessions(handoverCandidates, machineNames, "nonexistent").isEmpty())
    }

    @Test
    fun multiHubNamespaceFilteringAndSecondaryHubMatchingStayScoped() {
        val groupB = "g1234abcd"
        val groupC = "gdeadbeef"
        val allMachines = listOf(
            Machine(id = "primary-box", name = "Primary Mac", online = true),
            Machine(id = "studio~$groupB", name = "Studio Secondary", online = true),
            Machine(id = "mini~$groupB", name = "Mini Secondary", online = true),
            Machine(id = "other~$groupC", name = "Other Hub", online = true),
        )
        val allSessions = listOf(
            Session(
                machineId = "primary-box",
                sessionId = "sess-primary",
                title = "Primary Session",
                status = "idle",
                state = "idle",
                launcher = "claude",
                capabilities = SessionCapabilities(send = true),
            ),
            Session(
                machineId = "studio~$groupB",
                sessionId = "sess-active",
                title = "Secondary Linked Session",
                status = "working",
                state = "working",
                launcher = "codex",
                capabilities = SessionCapabilities(send = true),
            ),
            Session(
                machineId = "mini~$groupB",
                sessionId = "sess-free",
                title = "Secondary Free Session",
                status = "idle",
                state = "idle",
                launcher = "claude",
                capabilities = SessionCapabilities(send = true),
            ),
            Session(
                machineId = "other~$groupC",
                sessionId = "sess-other",
                title = "Other Hub Session",
                status = "idle",
                state = "idle",
                launcher = "claude",
                capabilities = SessionCapabilities(send = true),
            ),
        )

        val scopedMachines = filterMachinesForHubGroup(allMachines, groupB)
        val scopedSessions = filterSessionsForHubGroup(allSessions, groupB)
        assertEquals(listOf("studio~$groupB", "mini~$groupB"), scopedMachines.map { it.id })
        assertEquals(listOf("sess-active", "sess-free"), scopedSessions.map { it.sessionId })

        val primaryMachines = filterMachinesForHubGroup(allMachines, null)
        val primarySessions = filterSessionsForHubGroup(allSessions, null)
        assertEquals(listOf("primary-box"), primaryMachines.map { it.id })
        assertEquals(listOf("sess-primary"), primarySessions.map { it.sessionId })

        // Server returns raw machineId ("studio") on TodoAgent while local merged session carries "studio~g1234abcd".
        val linkedFromServer = listOf(TodoAgent(machineId = "studio", sessionId = "sess-active"))
        val handoverCandidates = CoreTaskHandoverSupport.eligibleHandoverSessions(scopedSessions, scopedMachines, linkedFromServer)
        assertEquals(listOf("sess-active", "sess-free"), handoverCandidates.map { it.sessionId })

        val bindCandidates = CoreTaskHandoverSupport.eligibleBindSessions(scopedSessions, scopedMachines, linkedFromServer)
        assertEquals(listOf("sess-free"), bindCandidates.map { it.sessionId })

        // Fallback location strips internal ~group suffix when machine name map lacks an entry.
        assertEquals("studio", CoreTaskHandoverSupport.sessionLocation(scopedSessions.first(), emptyMap()))

        // Opening a raw linked agent session restores the active secondary hub namespace without double-suffixing.
        assertEquals(
            SessionKey("studio~$groupB", "sess-active"),
            scopeSessionKeyForHubGroup(SessionKey("studio", "sess-active"), groupB),
        )
        assertEquals(
            SessionKey("studio~$groupB", "sess-active"),
            scopeSessionKeyForHubGroup(SessionKey("studio~$groupB", "sess-active"), groupB),
        )
        assertEquals(
            SessionKey("studio", "sess-active"),
            scopeSessionKeyForHubGroup(SessionKey("studio", "sess-active"), null),
        )
    }

    @Test
    fun handoverSheetPassesNamespacedMachineIdToLoadLaunchersAndExplainsNewAgentSemantics() {
        val groupB = "g1234abcd"
        val loadedLauncherMachines = mutableListOf<String>()
        val api = FakeHandoverCoreTasksApi(baseDetail(), sampleTimeline())
        val controller = CoreTasksController(managerId, api, canWrite = true)
        val scopedMachines = listOf(
            Machine(id = "studio~$groupB", name = "Studio Secondary", online = true),
            Machine(id = "mini~$groupB", name = "Mini Secondary", online = true),
        )
        val scopedSessions = listOf(
            Session(
                machineId = "studio~$groupB",
                sessionId = "sess-active",
                title = "Android Tasks Detail",
                status = "working",
                state = "working",
                launcher = "codex",
                capabilities = SessionCapabilities(send = true),
            ),
            Session(
                machineId = "mini~$groupB",
                sessionId = "sess-free",
                title = "Secondary Reviewer",
                status = "idle",
                state = "idle",
                launcher = "claude",
                capabilities = SessionCapabilities(send = true),
            ),
        )

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CoreTaskDetailScreen(
                    address = address,
                    controller = controller,
                    canWrite = true,
                    onBack = {},
                    onOpenTask = {},
                    onOpenSession = {},
                    machines = scopedMachines,
                    sessions = scopedSessions,
                    loadLaunchers = { mid ->
                        loadedLauncherMachines += mid
                        listOf(AgentLauncher(name = "codex", agentType = "codex"))
                    },
                    modifier = Modifier.fillMaxSize(),
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("core-detail-hand-over").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("core-handover-intro").assertIsDisplayed()
        assertTrue(loadedLauncherMachines.contains("studio~$groupB"))
        // Linked session is recognized across raw TodoAgent ("studio") and namespaced Session ("studio~g1234abcd").
        rule.onNodeWithText("Linked").assertIsDisplayed()
    }

    @Test
    fun controllerGatesHandoverAndAgentMutationsByCanWrite() = runTest {
        val api = FakeHandoverCoreTasksApi(baseDetail(), sampleTimeline())
        val controller = CoreTasksController(managerId, api, canWrite = false)

        assertTrue(
            controller.handoff(address, CoreTaskHandoffInput(operationId = "op-1", launcher = "claude")).isFailure,
        )
        assertTrue(controller.bindAgent(address, "mini", "sess-review").isFailure)
        assertTrue(controller.unbindAgent(address, "studio", "sess-active").isFailure)
        assertTrue(api.handoffCalls.isEmpty())
        assertTrue(api.bindCalls.isEmpty())
        assertTrue(api.unbindCalls.isEmpty())

        controller.canWrite = true
        val handed = controller.handoff(address, CoreTaskHandoffInput(operationId = "op-2", launcher = "codex"))
        assertTrue(handed.isSuccess)
        assertEquals(1, api.handoffCalls.size)
        assertTrue(controller.bindAgent(address, "mini", "sess-review").isSuccess)
        assertEquals(listOf("mini" to "sess-review"), api.bindCalls)
        assertTrue(controller.unbindAgent(address, "studio", "sess-active").isSuccess)
        assertEquals(listOf("studio" to "sess-active"), api.unbindCalls)
    }

    @Test
    fun handoverSheetValidatesSubmitsPreservesDraftOnFailureAndConfirmsDiscard() {
        val api = FakeHandoverCoreTasksApi(baseDetail(), sampleTimeline())
        val controller = CoreTasksController(managerId, api, canWrite = true)
        val feedback = RecordingFeedback()

        rule.setContent {
            CompositionLocalProvider(LocalAppFeedback provides feedback) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    CoreTaskDetailScreen(
                        address = address,
                        controller = controller,
                        canWrite = true,
                        onBack = {},
                        onOpenTask = {},
                        onOpenSession = {},
                        machines = sampleMachines(),
                        sessions = sampleSessions(),
                        loadLaunchers = {
                            listOf(
                                AgentLauncher(name = "codex", agentType = "codex"),
                                AgentLauncher(name = "claude", agentType = "claude"),
                            )
                        },
                        modifier = Modifier.fillMaxSize(),
                    )
                }
            }
        }
        rule.waitForIdle()

        // Open Handover sheet from Header action.
        rule.onNodeWithTag("core-detail-hand-over").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("core-handover-sheet").assertIsDisplayed()
        rule.onNodeWithTag("core-handover-intro").assertIsDisplayed()

        // Clearing launcher disables submit button.
        textField("core-handover-launcher-input").performScrollTo().performTextClearance()
        rule.waitForIdle()
        rule.onNodeWithTag("core-handover-submit").performScrollTo().assertIsNotEnabled()

        // Picking another candidate fills its machine and launcher.
        rule.onNodeWithTag("core-handover-session-mini-sess-review").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("core-handover-submit").performScrollTo().assertIsEnabled()

        // Type instructions and enable both context switches.
        textField("core-handover-prompt-input").performScrollTo().performTextInput("Verify dark mode contrast and rerun tests")
        rule.onNodeWithTag("core-handover-regenerate-switch").performScrollTo().performClick()
        rule.onNodeWithTag("core-handover-defer-missing-switch").performScrollTo().performClick()
        rule.waitForIdle()

        // Cancel triggers unsaved discard confirmation; Keep editing keeps draft.
        rule.onNodeWithTag("core-handover-cancel").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Discard changes?").assertIsDisplayed()
        rule.onNodeWithText("Keep editing").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Verify dark mode contrast and rerun tests").performScrollTo().assertIsDisplayed()

        // Server 409 missing_sources fails cleanly, keeps draft, and shows human-readable error.
        api.nextHandoffError = CodedFailure(status = 409, code = "missing_sources", message = "handoff deferred")
        rule.onNodeWithTag("core-handover-submit").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("core-handover-error").performScrollTo().assertIsDisplayed()
        rule.onNodeWithText("Verify dark mode contrast and rerun tests").performScrollTo().assertIsDisplayed()

        // Clear error and turn off defer switch, then submit successfully (Pending delivery).
        api.nextHandoffError = null
        api.nextHandoffDeliveryStatus = "pending"
        rule.onNodeWithTag("core-handover-defer-missing-switch").performScrollTo().performClick()
        rule.onNodeWithTag("core-handover-submit").performScrollTo().performClick()
        rule.waitForIdle()

        assertEquals(2, api.handoffCalls.size)
        val sent = api.handoffCalls.last()
        assertEquals("mini", sent.machine)
        assertEquals("claude", sent.launcher)
        assertEquals("Verify dark mode contrast and rerun tests", sent.prompt)
        assertTrue(sent.regenerate)
        assertFalse(sent.deferOnMissingSources)
        assertTrue(feedback.notices.any { it.contains("queued", ignoreCase = true) })
        rule.onAllNodesWithTag("core-handover-sheet").assertCountEquals(0)
    }

    @Test
    fun handoverSheetShowsEmptyNoticeWhenNoOnlineSessionsExist() {
        val api = FakeHandoverCoreTasksApi(baseDetail(agents = emptyList(), handoffs = emptyList()), sampleTimeline())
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
                    machines = emptyList(),
                    sessions = emptyList(),
                    modifier = Modifier.fillMaxSize(),
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("core-detail-hand-over").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("core-handover-empty-sessions").assertIsDisplayed()
        rule.onNodeWithTag("core-handover-submit").assertIsNotEnabled()
    }

    @Test
    fun linkedAgentsBindAndUnlinkWithConfirmationDialog() {
        val api = FakeHandoverCoreTasksApi(baseDetail(), sampleTimeline())
        val controller = CoreTasksController(managerId, api, canWrite = true)
        val feedback = RecordingFeedback()

        rule.setContent {
            CompositionLocalProvider(LocalAppFeedback provides feedback) {
                PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                    CoreTaskDetailScreen(
                        address = address,
                        controller = controller,
                        canWrite = true,
                        onBack = {},
                        onOpenTask = {},
                        onOpenSession = {},
                        machines = sampleMachines(),
                        sessions = sampleSessions(),
                        modifier = Modifier.fillMaxSize(),
                    )
                }
            }
        }
        rule.waitForIdle()

        val list = rule.onNode(hasScrollToIndexAction())
        // Released agent does not expose an unlink button.
        list.performScrollToNode(hasTestTag("core-detail-agent-row-mini-sess-past"))
        rule.onAllNodesWithTag("core-detail-agent-unlink-mini-sess-past").assertCountEquals(0)

        // Open Link Agent sheet and bind sess-review.
        list.performScrollToNode(hasTestTag("core-detail-agent-link"))
        rule.onNodeWithTag("core-detail-agent-link").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("core-link-agent-sheet").assertIsDisplayed()
        rule.onNodeWithTag("core-link-agent-option-mini-sess-review").performClick()
        rule.onNodeWithTag("core-link-agent-submit").performClick()
        rule.waitForIdle()

        assertEquals(listOf("mini" to "sess-review"), api.bindCalls)
        assertTrue(feedback.notices.any { it.contains("Agent linked") })

        // Unlink active agent: Cancel preserves binding; Confirm calls unbindAgent.
        list.performScrollToNode(hasTestTag("core-detail-agent-unlink-studio-sess-active"))
        rule.onNodeWithTag("core-detail-agent-unlink-studio-sess-active").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Unlink this Agent from the task?").assertIsDisplayed()
        rule.onNodeWithText("Cancel").performClick()
        rule.waitForIdle()
        assertTrue(api.unbindCalls.isEmpty())

        rule.onNodeWithTag("core-detail-agent-unlink-studio-sess-active").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Unlink").performClick()
        rule.waitForIdle()

        assertEquals(listOf("studio" to "sess-active"), api.unbindCalls)
        assertTrue(feedback.notices.any { it.contains("Agent unlinked") })
    }

    @Test
    fun readOnlyModeHidesAllHandoverAndAgentWriteControls() {
        val api = FakeHandoverCoreTasksApi(baseDetail(), sampleTimeline())
        val controller = CoreTasksController(managerId, api, canWrite = false)

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CoreTaskDetailScreen(
                    address = address,
                    controller = controller,
                    canWrite = false,
                    onBack = {},
                    onOpenTask = {},
                    onOpenSession = {},
                    machines = sampleMachines(),
                    sessions = sampleSessions(),
                    modifier = Modifier.fillMaxSize(),
                )
            }
        }
        rule.waitForIdle()

        val list = rule.onNode(hasScrollToIndexAction())
        rule.onAllNodesWithTag("core-detail-menu").assertCountEquals(0)
        rule.onAllNodesWithTag("core-detail-hand-over").assertCountEquals(0)

        list.performScrollToNode(hasTestTag("core-detail-agents-header"))
        rule.onAllNodesWithTag("core-detail-agent-link").assertCountEquals(0)
        rule.onAllNodesWithTag("core-detail-agent-unlink-studio-sess-active").assertCountEquals(0)

        list.performScrollToNode(hasTestTag("core-detail-handoffs-header"))
        rule.onAllNodesWithTag("core-detail-handoff-action").assertCountEquals(0)
    }

    @Test
    fun exportHandoverAndAgentsScreenshotsWhenRequested() {
        val shotsDirPath = (System.getProperty("persona.shots") ?: System.getenv("PERSONA_SHOTS"))
            ?.takeIf(String::isNotBlank) ?: return
        val shotsDir = File(shotsDirPath).also { it.mkdirs() }

        var dark by mutableStateOf(false)
        val api = FakeHandoverCoreTasksApi(baseDetail(), sampleTimeline())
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
                    machines = sampleMachines(),
                    sessions = sampleSessions(),
                    loadLaunchers = {
                        listOf(
                            AgentLauncher(name = "codex", agentType = "codex"),
                            AgentLauncher(name = "claude", agentType = "claude"),
                        )
                    },
                    modifier = Modifier.fillMaxSize(),
                )
            }
        }
        rule.waitForIdle()

        fun saveRoot(name: String) {
            rule.waitForIdle()
            val bmp = rule.onRoot().captureToImage().asAndroidBitmap()
            File(shotsDir, "$name.png").outputStream().use {
                assertTrue(bmp.compress(Bitmap.CompressFormat.PNG, 100, it))
            }
        }

        fun saveDialog(name: String) {
            rule.waitForIdle()
            val bmp = rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
            File(shotsDir, "$name.png").outputStream().use {
                assertTrue(bmp.compress(Bitmap.CompressFormat.PNG, 100, it))
            }
        }

        val list = rule.onNode(hasScrollToIndexAction())
        for (isDark in listOf(false, true)) {
            val suffix = if (isDark) "dark" else "light"
            rule.runOnIdle { dark = isDark }
            rule.waitForIdle()

            // 1. Header with Hand over + Linked agents (active/unlink + released) + Handoffs
            list.performScrollToNode(hasTestTag("core-detail-toggle-done"))
            saveRoot("01-detail-agents-handoffs-$suffix")

            // 2. Scrolled to Agents & Handoffs sections
            list.performScrollToNode(hasTestTag("core-detail-handoff-row-0"))
            saveRoot("02-agents-and-handoffs-section-$suffix")

            // 3. Handover sheet open
            list.performScrollToNode(hasTestTag("core-detail-handoff-action"))
            rule.onNodeWithTag("core-detail-handoff-action").performClick()
            rule.waitForIdle()
            saveDialog("03-handover-sheet-$suffix")
            rule.onNodeWithTag("core-handover-cancel").performScrollTo().performClick()
            rule.waitForIdle()

            // 4. Link Agent sheet open
            list.performScrollToNode(hasTestTag("core-detail-agent-link"))
            rule.onNodeWithTag("core-detail-agent-link").performClick()
            rule.waitForIdle()
            saveDialog("04-link-agent-sheet-$suffix")
            rule.onNodeWithTag("core-link-agent-cancel").performClick()
            rule.waitForIdle()

            // 5. Unlink Agent confirmation dialog
            list.performScrollToNode(hasTestTag("core-detail-agent-unlink-studio-sess-active"))
            rule.onNodeWithTag("core-detail-agent-unlink-studio-sess-active").performClick()
            rule.waitForIdle()
            saveDialog("05-unlink-agent-dialog-$suffix")
            rule.onNodeWithText("Cancel").performClick()
            rule.waitForIdle()
        }
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h900dp-xhdpi")
    fun exportChineseHandoverScreenshotsWhenRequested() {
        val shotsDirPath = (System.getProperty("persona.shots") ?: System.getenv("PERSONA_SHOTS"))
            ?.takeIf(String::isNotBlank) ?: return
        val shotsDir = File(shotsDirPath).also { it.mkdirs() }

        val api = FakeHandoverCoreTasksApi(baseDetail(), sampleTimeline())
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
                    machines = sampleMachines(),
                    sessions = sampleSessions(),
                    loadLaunchers = {
                        listOf(
                            AgentLauncher(name = "codex", agentType = "codex"),
                            AgentLauncher(name = "claude", agentType = "claude"),
                        )
                    },
                    modifier = Modifier.fillMaxSize(),
                )
            }
        }
        rule.waitForIdle()

        fun saveRoot(name: String) {
            rule.waitForIdle()
            val bmp = rule.onRoot().captureToImage().asAndroidBitmap()
            File(shotsDir, "$name.png").outputStream().use {
                assertTrue(bmp.compress(Bitmap.CompressFormat.PNG, 100, it))
            }
        }

        fun saveDialog(name: String) {
            rule.waitForIdle()
            val bmp = rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
            File(shotsDir, "$name.png").outputStream().use {
                assertTrue(bmp.compress(Bitmap.CompressFormat.PNG, 100, it))
            }
        }

        val list = rule.onNode(hasScrollToIndexAction())
        list.performScrollToNode(hasTestTag("core-detail-handoff-row-0"))
        saveRoot("06-zh-detail-agents-handoffs-light")

        list.performScrollToNode(hasTestTag("core-detail-handoff-action"))
        rule.onNodeWithTag("core-detail-handoff-action").performClick()
        rule.waitForIdle()
        saveDialog("07-zh-handover-sheet-light")
        rule.onNodeWithTag("core-handover-cancel").performScrollTo().performClick()
        rule.waitForIdle()

        list.performScrollToNode(hasTestTag("core-detail-agent-link"))
        rule.onNodeWithTag("core-detail-agent-link").performClick()
        rule.waitForIdle()
        saveDialog("08-zh-link-agent-sheet-light")
        rule.onNodeWithTag("core-link-agent-cancel").performClick()
        rule.waitForIdle()
    }

    private class CodedFailure(
        override val status: Int?,
        override val code: String?,
        override val message: String,
    ) : RuntimeException(message), HubCodedFailure

    private class RecordingFeedback : AppFeedback {
        val notices = mutableListOf<String>()
        override fun failure(error: Throwable, operation: Boolean): Boolean = true
        override fun notice(message: String): Boolean {
            notices += message
            return true
        }
        override fun notice(message: String, style: FeedbackStyle): Boolean = notice(message)
        override fun notice(message: String, action: FeedbackAction): Boolean = notice(message)
        override fun notice(message: String, action: FeedbackAction, style: FeedbackStyle): Boolean = notice(message)
    }

    private class FakeHandoverCoreTasksApi(
        initialDetail: CoreTaskDetail,
        private val timeline: CoreTaskTimeline,
    ) : CoreTasksApi {
        var currentDetail: CoreTaskDetail = initialDetail
        val handoffCalls = mutableListOf<CoreTaskHandoffInput>()
        val bindCalls = mutableListOf<Pair<String, String>>()
        val unbindCalls = mutableListOf<Pair<String, String>>()
        var nextHandoffError: Exception? = null
        var nextHandoffDeliveryStatus: String = "accepted"

        override suspend fun list(
            manager: TaskManagerID,
            query: CoreTaskQuery,
            cursor: TaskPageCursor?,
            ifNoneMatch: String?,
        ): ConditionalTaskRead<TaskList> = ConditionalTaskRead.Updated(
            TaskList(tasks = listOf(currentDetail.task.summary), counts = TaskListCounts(1, 0, 0)),
            CoreTaskValidators(etag = null, revision = null),
        )

        override suspend fun revision(
            manager: TaskManagerID,
            ifNoneMatch: TaskRevision?,
        ): ConditionalTaskRead<TaskRevision> = ConditionalTaskRead.Updated(
            TaskRevision("rev-1"),
            CoreTaskValidators(etag = null, revision = TaskRevision("rev-1")),
        )

        override suspend fun detail(address: TaskAddress): CoreTaskDetail = currentDetail
        override suspend fun timeline(address: TaskAddress): CoreTaskTimeline = timeline
        override suspend fun image(address: TaskAddress, imageId: String): ByteArray = error("unused")
        override suspend fun create(manager: TaskManagerID, input: CoreTaskCreate, operationId: String): CoreTaskWrite = error("unused")
        override suspend fun patch(address: TaskAddress, input: CoreTaskPatch): CoreTaskWrite = CoreTaskWrite(
            CoreTaskWritten(
                id = address.id,
                manager = address.manager,
                title = currentDetail.task.summary.title,
                notes = currentDetail.task.content.notes,
                createdAt = currentDetail.task.content.createdAt,
                updatedAt = currentDetail.task.summary.updatedAt,
                quiet = currentDetail.task.content.quiet,
            ),
        )
        override suspend fun delete(address: TaskAddress) = Unit
        override suspend fun setSeen(address: TaskAddress, seen: Boolean): CoreTaskWrite = patch(address, CoreTaskPatch())
        override suspend fun setQuiet(address: TaskAddress, quiet: Boolean): CoreTaskWrite = patch(address, CoreTaskPatch())
        override suspend fun accept(address: TaskAddress, input: CoreTaskAccept): CoreTaskAcceptance = CoreTaskAcceptance(ok = true)
        override suspend fun doneCheck(address: TaskAddress, apply: Boolean): CoreTaskDoneCheck =
            CoreTaskDoneCheck(CoreTaskDoneCheck.Verdict.Done, "ok", true, "", 1)
        override suspend fun retry(address: TaskAddress, input: CoreTaskRetry): Todo =
            Todo(id = address.id.raw, title = currentDetail.task.summary.title.raw)
        override suspend fun blockers(address: TaskAddress): List<CoreTaskGate> = emptyList()
        override suspend fun addBlocker(address: TaskAddress, blocker: CoreTaskBlocker): CoreTaskGate = error("unused")
        override suspend fun satisfyBlocker(address: TaskAddress, blockerId: TodoBlockerID) = Unit
        override suspend fun removeBlocker(address: TaskAddress, blockerId: TodoBlockerID) = Unit

        override suspend fun handoff(address: TaskAddress, input: CoreTaskHandoffInput): TodoContextHandoff {
            handoffCalls += input
            nextHandoffError?.let { throw it }
            val record = TodoContextHandoff(
                id = "ho-new-${handoffCalls.size}",
                summary = input.prompt ?: "Continuation handoff",
                targetMachine = input.machine,
                targetModel = input.launcher,
                deliveryStatusWire = nextHandoffDeliveryStatus,
                deliveredAt = "2026-12-13T10:30:00Z",
            )
            currentDetail = currentDetail.copy(handoffs = listOf(record) + currentDetail.handoffs)
            return record
        }

        override suspend fun bindAgent(address: TaskAddress, machineId: String, sessionId: String) {
            bindCalls += machineId to sessionId
            val updated = currentDetail.task.content.agents + TodoAgent(
                machineId = machineId,
                sessionId = sessionId,
                title = "Release Verification",
                agent = "claude",
                linkedAt = "2026-12-13T10:20:00Z",
            )
            currentDetail = currentDetail.copy(
                task = currentDetail.task.copy(content = currentDetail.task.content.copy(agents = updated)),
            )
        }

        override suspend fun unbindAgent(address: TaskAddress, machineId: String, sessionId: String) {
            unbindCalls += machineId to sessionId
            val updated = currentDetail.task.content.agents.map { ag ->
                if (ag.machineId == machineId && ag.sessionId == sessionId) {
                    ag.copy(releasedAt = "2026-12-13T10:25:00Z", dismissedAt = "2026-12-13T10:25:00Z")
                } else {
                    ag
                }
            }
            currentDetail = currentDetail.copy(
                task = currentDetail.task.copy(content = currentDetail.task.content.copy(agents = updated)),
            )
        }
    }
}
