package persona.feature.agents.taskskernel

import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.AgentCommunicationScope
import persona.core.contracts.Machine
import persona.core.contracts.MessageAuthorization
import persona.core.contracts.StandingAuthorization
import persona.core.contracts.StandingAuthorizationList
import persona.core.contracts.Todo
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
import persona.core.contracts.api.CoreTaskTimeline
import persona.core.contracts.api.CoreTaskValidators
import persona.core.contracts.api.CoreTaskWrite
import persona.core.contracts.api.CoreTaskWritten
import persona.core.contracts.api.CoreTasksApi
import persona.core.contracts.api.StandingAuthorizationsSource
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.api.TaskRevision
import persona.core.contracts.generated.CoreTaskPhase
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskList
import persona.core.contracts.generated.TaskListCounts
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TaskPageCursor
import persona.core.contracts.generated.TaskSummary
import persona.core.contracts.generated.TaskTitle
import persona.core.contracts.generated.TodoBlockerID
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi")
class CoreTaskCommunicationGrantsUiTest {
    @get:Rule
    val rule = createComposeRule()

    private val managerId = TaskManagerID("assistant")
    private val taskId = TaskID("todo-target")
    private val address = TaskAddress(managerId, taskId)

    private fun fakeCoreApi(): CoreTasksApi {
        val sampleDetail = CoreTaskDetail(
            task = CoreTaskDetailRow(
                summary = TaskSummary(
                    id = taskId,
                    manager = managerId,
                    title = TaskTitle("Ship release build"),
                    phase = CoreTaskPhase.Working,
                    updatedAt = "2026-12-14T09:00:00Z",
                ),
                content = CoreTaskContent(
                    notes = "",
                    createdAt = "2026-12-14T08:00:00Z",
                    quiet = false,
                ),
            ),
            criteria = emptyList(),
            rounds = emptyList(),
            decisions = emptyList(),
        )
        return object : CoreTasksApi {
            override suspend fun list(
                manager: TaskManagerID,
                query: CoreTaskQuery,
                cursor: TaskPageCursor?,
                ifNoneMatch: String?,
            ): ConditionalTaskRead<TaskList> = ConditionalTaskRead.Updated(
                TaskList(tasks = listOf(sampleDetail.task.summary), counts = TaskListCounts(1, 0, 1)),
                CoreTaskValidators(etag = null, revision = null),
            )

            override suspend fun revision(
                manager: TaskManagerID,
                ifNoneMatch: TaskRevision?,
            ): ConditionalTaskRead<TaskRevision> = ConditionalTaskRead.Updated(
                TaskRevision("rev-1"),
                CoreTaskValidators(etag = null, revision = TaskRevision("rev-1")),
            )

            override suspend fun detail(address: TaskAddress): CoreTaskDetail = sampleDetail
            override suspend fun timeline(address: TaskAddress): CoreTaskTimeline =
                CoreTaskTimeline(id = address.id, manager = address.manager, events = emptyList())
            override suspend fun image(address: TaskAddress, imageId: String): ByteArray = error("unused")
            override suspend fun create(manager: TaskManagerID, input: CoreTaskCreate, operationId: String): CoreTaskWrite = error("unused")
            override suspend fun patch(address: TaskAddress, input: CoreTaskPatch): CoreTaskWrite =
                CoreTaskWrite(
                    CoreTaskWritten(
                        id = address.id,
                        manager = address.manager,
                        title = sampleDetail.task.summary.title,
                        notes = sampleDetail.task.content.notes,
                        createdAt = sampleDetail.task.content.createdAt,
                        updatedAt = sampleDetail.task.summary.updatedAt,
                        quiet = sampleDetail.task.content.quiet,
                    ),
                )
            override suspend fun delete(address: TaskAddress) = Unit
            override suspend fun setSeen(address: TaskAddress, seen: Boolean): CoreTaskWrite = patch(address, CoreTaskPatch())
            override suspend fun setQuiet(address: TaskAddress, quiet: Boolean): CoreTaskWrite = patch(address, CoreTaskPatch())
            override suspend fun accept(address: TaskAddress, input: CoreTaskAccept): CoreTaskAcceptance = CoreTaskAcceptance(ok = true)
            override suspend fun doneCheck(address: TaskAddress, apply: Boolean): CoreTaskDoneCheck =
                CoreTaskDoneCheck(CoreTaskDoneCheck.Verdict.Done, "ok", true, "", 1)
            override suspend fun retry(address: TaskAddress, input: CoreTaskRetry): Todo =
                Todo(id = address.id.raw, title = sampleDetail.task.summary.title.raw)
            override suspend fun blockers(address: TaskAddress): List<CoreTaskGate> = emptyList()
            override suspend fun addBlocker(address: TaskAddress, blocker: CoreTaskBlocker): CoreTaskGate = error("unused")
            override suspend fun satisfyBlocker(address: TaskAddress, blockerId: TodoBlockerID) = Unit
            override suspend fun removeBlocker(address: TaskAddress, blockerId: TodoBlockerID) = Unit
        }
    }

    private fun commGrant(id: String, todoId: String) = StandingAuthorization(
        id = id,
        actions = listOf("send"),
        source = "Main chat",
        reversible = true,
        messages = MessageAuthorization(
            channel = "larkcli",
            identity = "user",
            delegation = AgentCommunicationScope(
                machineId = "mac-mini",
                sessionId = "sess-42",
                todoId = todoId,
                recipients = listOf("oc_release_room"),
                topic = "Notify release channel about build readiness",
                expiresAt = "2026-12-20T12:00:00Z",
                allowGroups = true,
                allowEveryone = false,
            ),
        ),
    )

    @Test
    fun displaysMatchingTaskGrantAndRevokesOnlyAfterOwnerConfirmation() {
        val grants = mutableListOf(
            commGrant("sa_match", "todo-target"),
            commGrant("sa_other", "todo-other"),
        )
        val revoked = mutableListOf<String>()
        val source = object : StandingAuthorizationsSource {
            override suspend fun list() = StandingAuthorizationList(1, grants.toList())
            override suspend fun revoke(id: String) {
                revoked += id
                grants.removeAll { it.id == id }
            }
        }
        val controller = CoreTasksController(managerId, fakeCoreApi())

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CoreTaskDetailScreen(
                    address = address,
                    controller = controller,
                    canWrite = true,
                    onBack = {},
                    onOpenTask = {},
                    onOpenSession = {},
                    machines = listOf(Machine(id = "mac-mini", name = "Studio Mac")),
                    standingAuthorizations = source,
                )
            }
        }

        rule.waitUntil(5_000) {
            rule.onAllNodes(hasTestTag("core-detail-agent-comm-header")).fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNodeWithTag("core-task-detail-screen").performScrollToNode(hasTestTag("agent-comm-revoke-sa_match"))
        rule.onNodeWithText("Notify release channel about build readiness").assertIsDisplayed()
        rule.onNodeWithText("oc_release_room").assertIsDisplayed()
        rule.onNodeWithText("Studio Mac / sess-42").assertIsDisplayed()
        assertTrue(rule.onAllNodes(hasTestTag("agent-comm-grant-card-sa_other")).fetchSemanticsNodes().isEmpty())

        // Cancel leaves grant intact and never invokes revoke.
        rule.onNodeWithTag("agent-comm-revoke-sa_match").performClick()
        rule.waitForIdle()
        rule.onNode(isDialog()).assertIsDisplayed()
        rule.onNodeWithText("Cancel").performClick()
        rule.waitForIdle()
        assertTrue(revoked.isEmpty())

        // Confirm invokes revoke, refreshes, and removes the section completely.
        rule.onNodeWithTag("agent-comm-revoke-sa_match").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Revoke grant").performClick()
        rule.waitUntil(5_000) { revoked == listOf("sa_match") }
        rule.waitUntil(5_000) {
            rule.onAllNodes(hasTestTag("core-detail-agent-comm-header")).fetchSemanticsNodes().isEmpty()
        }
        assertEquals(listOf("sa_match"), revoked)
    }

    @Test
    fun rendersNoEmptyPlaceholderWhenNoGrantMatchesTask() {
        val source = object : StandingAuthorizationsSource {
            override suspend fun list() = StandingAuthorizationList(1, listOf(commGrant("sa_other", "todo-other")))
            override suspend fun revoke(id: String) = Unit
        }
        val controller = CoreTasksController(managerId, fakeCoreApi())

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                CoreTaskDetailScreen(
                    address = address,
                    controller = controller,
                    canWrite = true,
                    onBack = {},
                    onOpenTask = {},
                    onOpenSession = {},
                    standingAuthorizations = source,
                )
            }
        }

        rule.waitUntil(5_000) {
            rule.onAllNodes(hasTestTag("core-task-detail-screen")).fetchSemanticsNodes().isNotEmpty()
        }
        rule.waitForIdle()
        assertTrue(rule.onAllNodes(hasTestTag("core-detail-agent-comm-header")).fetchSemanticsNodes().isEmpty())
    }
}
