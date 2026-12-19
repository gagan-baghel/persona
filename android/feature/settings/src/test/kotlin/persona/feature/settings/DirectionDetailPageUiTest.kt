package persona.feature.settings

import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextClearance
import androidx.compose.ui.test.performTextInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.time.Instant
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.api.DirectionDetailRead
import persona.core.contracts.api.DirectionEndedTask
import persona.core.contracts.api.DirectionFiledSession
import persona.core.contracts.api.DirectionFilingResult
import persona.core.contracts.api.DirectionNotesConflictException
import persona.core.contracts.api.DirectionNotesResult
import persona.core.contracts.api.ExternalBinding
import persona.core.contracts.api.ExternalBindingInput
import persona.core.contracts.api.ExternalBindingLookup
import persona.core.contracts.api.ExternalBindingSummary
import persona.core.contracts.api.ExternalDirectionInfo
import persona.core.contracts.api.ExternalEffectivePolicy
import persona.core.contracts.api.ExternalPolicy
import persona.core.contracts.api.ExternalPolicyBatchReadResponse
import persona.core.contracts.api.ExternalRef
import persona.core.contracts.api.ExternalScopedPolicy
import persona.core.contracts.api.ExternalSourcesApi
import persona.core.contracts.api.ExternalSummaryRange
import persona.core.contracts.api.ExternalSummaryWindow
import persona.core.contracts.api.ExternalTodoInfo
import persona.core.contracts.api.ExternalTodoView
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w360dp-h1400dp-xhdpi")
class DirectionDetailPageUiTest {
    @get:Rule val rule = createComposeRule()

    private fun textInput(tag: String) =
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag(tag)), useUnmergedTree = true)

    private class FakeDirectionApi(
        var directionsList: MutableList<ExternalDirectionInfo> = mutableListOf(
            ExternalDirectionInfo(
                id = "dir-1",
                name = "Product launch",
                project = "persona",
                notes = "Keep releases small.",
                notesAt = "2026-12-10T10:00:00.000Z",
            ),
            ExternalDirectionInfo(id = "dir-2", name = "Infra ops"),
        ),
        var todosList: List<ExternalTodoInfo> = emptyList(),
        var detail: DirectionDetailRead = DirectionDetailRead(
            id = "dir-1",
            name = "Product launch",
            notes = "Keep releases small.",
            notesAt = "2026-12-10T10:00:00.000Z",
            sessions = mutableListOf(
                DirectionFiledSession(
                    machineId = "mac-1",
                    sessionId = "s-1",
                    title = "Release agent",
                    source = "owner",
                    at = "2026-12-10T09:00:00Z",
                    state = "working",
                ),
                DirectionFiledSession(
                    machineId = "mac-1",
                    sessionId = "s-2",
                    title = "Design review chat",
                    assistant = true,
                    source = "leader",
                    at = "2026-12-10T08:00:00Z",
                    state = "needs_you",
                ),
            ),
            endedTasks = listOf(
                DirectionEndedTask(id = "done-1", title = "Finalize launch checklist", state = "done", doneAt = "2026-12-09T10:00:00Z"),
                DirectionEndedTask(id = "cancel-1", title = "Legacy banner", state = "cancelled", cancelledAt = "2026-12-08T10:00:00Z"),
            ),
            more = false,
        ),
        var extraEndedPage: List<DirectionEndedTask> = emptyList(),
        var conflictOnNextNotesSave: DirectionNotesConflictException? = null,
        var previousFilingValue: String? = "dir-1",
    ) : ExternalSourcesApi {
        val renamedTo = mutableListOf<String>()
        val notesSaves = mutableListOf<Pair<String, String?>>()
        val fileMoves = mutableListOf<Triple<String, String, String?>>()

        override suspend fun listBindings(
            targetKind: String?,
            targetId: String?,
            provider: String?,
            externalRef: ExternalRef?,
        ) = emptyList<ExternalBinding>()

        override suspend fun saveBinding(input: ExternalBindingInput, id: String?) = throw UnsupportedOperationException()
        override suspend fun deleteBinding(id: String) = Unit
        override suspend fun lookupBindings(externalRef: ExternalRef) = ExternalBindingLookup()
        override suspend fun bindingSummary(
            provider: String?,
            channel: String?,
            range: ExternalSummaryRange,
            window: ExternalSummaryWindow?,
        ) = ExternalBindingSummary()

        override suspend fun readPolicy(externalRef: ExternalRef) = ExternalScopedPolicy(externalRef)
        override suspend fun readPoliciesBatch(externalRefs: List<ExternalRef>) = ExternalPolicyBatchReadResponse()
        override suspend fun savePolicy(externalRef: ExternalRef, policy: ExternalPolicy) = ExternalScopedPolicy(externalRef, policy)
        override suspend fun effectivePolicy(externalRef: ExternalRef, bindingId: String?) = ExternalEffectivePolicy(externalRef)
        override suspend fun directions(): List<ExternalDirectionInfo> = directionsList.toList()
        override suspend fun todos(): List<ExternalTodoInfo> = todosList

        override suspend fun readDirectionDetail(id: String, before: String?, limit: Int?): DirectionDetailRead {
            if (before != null) {
                return detail.copy(endedTasks = extraEndedPage, more = false)
            }
            return detail
        }

        override suspend fun renameDirection(id: String, name: String): String {
            renamedTo.add(name)
            detail = detail.copy(name = name)
            directionsList = directionsList.map { if (it.id == id) it.copy(name = name) else it }.toMutableList()
            return name
        }

        override suspend fun updateDirectionNotes(id: String, notes: String, notesAt: String?): DirectionNotesResult {
            notesSaves.add(notes to notesAt)
            conflictOnNextNotesSave?.let { conflict ->
                conflictOnNextNotesSave = null
                throw conflict
            }
            val nextAt = if (notes.isBlank()) null else "2026-12-10T11:00:00.000Z"
            detail = detail.copy(notes = notes, notesAt = nextAt)
            return DirectionNotesResult(notes = notes, notesAt = nextAt)
        }

        override suspend fun fileSessionToDirection(
            machineId: String,
            sessionId: String,
            direction: String?,
        ): DirectionFilingResult {
            fileMoves.add(Triple(machineId, sessionId, direction))
            val prev = previousFilingValue
            if (direction == "dir-1") {
                if (detail.sessions.none { it.sessionId == sessionId }) {
                    detail = detail.copy(
                        sessions = detail.sessions + DirectionFiledSession(
                            machineId = machineId,
                            sessionId = sessionId,
                            title = "Release agent",
                            source = "owner",
                            at = "2026-12-10T09:00:00Z",
                            state = "working",
                        ),
                    )
                }
            } else {
                detail = detail.copy(sessions = detail.sessions.filterNot { it.sessionId == sessionId })
            }
            previousFilingValue = direction
            return DirectionFilingResult(direction = direction, previous = prev, changed = direction != prev)
        }
    }

    @Test fun expandsAllActiveTasksShowsBadgesAndTogglesCompletedWithPagination() {
        val now = Instant.parse("2026-12-10T12:00:00Z").toEpochMilli()
        val active = listOf(
            ExternalTodoInfo(id = "t-1", title = "Approve launch copy", directionId = "dir-1", view = ExternalTodoView(section = "needs_you")),
            ExternalTodoInfo(id = "t-2", title = "Run smoke build", directionId = "dir-1", view = ExternalTodoView(section = "working")),
            ExternalTodoInfo(id = "t-3", title = "Wait for App Store review", directionId = "dir-1", view = ExternalTodoView(section = "waiting")),
            ExternalTodoInfo(id = "t-4", title = "Verify metrics dashboard", directionId = "dir-1", view = ExternalTodoView(section = "just_finished")),
            ExternalTodoInfo(id = "t-5", title = "Prepare changelog", directionId = "dir-1", view = ExternalTodoView(section = "todo")),
            ExternalTodoInfo(id = "t-6", title = "Post announcement", directionId = "dir-1", view = ExternalTodoView(section = "todo")),
            ExternalTodoInfo(id = "t-7", title = "Archive staging branch", directionId = "dir-1", view = ExternalTodoView(section = "todo")),
        )
        val api = FakeDirectionApi(
            todosList = active,
            extraEndedPage = listOf(DirectionEndedTask(id = "done-2", title = "Earlier milestone", state = "done")),
        ).apply { detail = detail.copy(more = true) }
        val openedTodos = mutableListOf<String>()

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                DirectionDetailPage(
                    api = api,
                    directionId = "dir-1",
                    onBack = {},
                    onOpenTodo = { openedTodos.add(it) },
                    nowMillis = { now },
                )
            }
        }
        rule.waitForIdle()

        // First 5 active visible with status badges; 6th & 7th appear after tapping Show all 7
        rule.onNode(hasTestTag("direction-active-todo-t-1") and hasText("Needs you")).assertExists()
        rule.onNode(hasTestTag("direction-active-todo-t-2") and hasText("Working")).assertExists()
        rule.onNode(hasTestTag("direction-active-todo-t-3") and hasText("Waiting")).assertExists()
        assertEquals(0, rule.onAllNodesWithTag("direction-active-todo-t-6").fetchSemanticsNodes().size)

        rule.onNodeWithTag("direction-active-todos-toggle").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("direction-active-todo-t-6").assertExists()
        rule.onNodeWithTag("direction-active-todo-t-7").assertExists()

        // Tapping an active task opens task detail
        rule.onNodeWithTag("direction-active-todo-t-1").performClick()
        assertEquals(listOf("t-1"), openedTodos)

        // Completed section starts collapsed when active tasks exist
        assertEquals(0, rule.onAllNodesWithTag("direction-completed-todo-done-1").fetchSemanticsNodes().size)
        rule.onNodeWithTag("direction-completed-toggle").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("direction-completed-todo-done-1").assertExists()
        rule.onNodeWithTag("direction-completed-todo-cancel-1").assertExists()

        // Load more completed tasks via before cursor
        rule.onNodeWithTag("direction-completed-load-more").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("direction-completed-todo-done-2").assertExists()
        rule.onNodeWithTag("direction-completed-todo-done-2").performClick()
        assertEquals(listOf("t-1", "done-2"), openedTodos)
    }

    @Test fun autoExpandsCompletedTasksWhenNoActiveTasksExist() {
        val api = FakeDirectionApi(todosList = emptyList())
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                DirectionDetailPage(api = api, directionId = "dir-1", onBack = {})
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("direction-completed-todo-done-1").assertExists()
    }

    @Test fun rendersFiledSessionsOpensSessionAndSupportsMoveRemoveWithUndo() {
        val api = FakeDirectionApi(todosList = emptyList())
        val openedSessions = mutableListOf<Triple<String, String, Boolean>>()

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                DirectionDetailPage(
                    api = api,
                    directionId = "dir-1",
                    onBack = {},
                    onOpenSession = { mid, sid, assistant -> openedSessions.add(Triple(mid, sid, assistant)) },
                )
            }
        }
        rule.waitForIdle()

        // Filed sessions visible in priority order (needs_you first, then working)
        rule.onNodeWithTag("direction-filed-session-s-2").assertExists()
        rule.onNodeWithTag("direction-filed-session-s-1").assertExists()
        rule.onNodeWithTag("direction-filed-session-s-2").performClick()
        assertEquals(listOf(Triple("mac-1", "s-2", true)), openedSessions)

        // Open row actions -> Move to another direction -> pick dir-2 -> verify Undo restores dir-1
        rule.onNodeWithTag("direction-session-actions-s-1").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("direction-session-actions-sheet").assertExists()
        rule.onNodeWithTag("direction-session-move-action").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("move-to-direction-sheet").assertExists()
        rule.onNodeWithTag("move-direction-choice-dir-2").performClick()
        rule.waitForIdle()

        assertEquals(listOf(Triple("mac-1", "s-1", "dir-2")), api.fileMoves)
        assertEquals(0, rule.onAllNodesWithTag("direction-filed-session-s-1").fetchSemanticsNodes().size)

        // Tap Undo in Toast to restore previous placement ("dir-1")
        rule.onNodeWithText("Undo").performClick()
        rule.waitForIdle()
        assertEquals(
            listOf(Triple("mac-1", "s-1", "dir-2"), Triple("mac-1", "s-1", "dir-1")),
            api.fileMoves,
        )
        rule.onNodeWithTag("direction-filed-session-s-1").assertExists()
    }

    @Test fun renamesDirectionAndHandlesNotesEditWith409ConflictRecovery() {
        val api = FakeDirectionApi(
            todosList = emptyList(),
            conflictOnNextNotesSave = DirectionNotesConflictException(
                message = "Changed elsewhere",
                currentNotes = "Server updated rules.",
                currentNotesAt = "2026-12-10T10:30:00.000Z",
            ),
        )
        var changesCount = 0

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                DirectionDetailPage(
                    api = api,
                    directionId = "dir-1",
                    onBack = {},
                    onDirectionChanged = { changesCount++ },
                )
            }
        }
        rule.waitForIdle()

        // Rename sheet: blank validation disables Save, valid name saves and updates header
        rule.onNodeWithTag("direction-edit-name-action").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("direction-rename-sheet").assertExists()
        textInput("direction-rename-input").performTextClearance()
        rule.waitForIdle()
        rule.onNodeWithTag("direction-rename-save").assertIsNotEnabled()
        textInput("direction-rename-input").performTextInput("Launch Q1")
        rule.waitForIdle()
        rule.onNodeWithTag("direction-rename-save").assertIsEnabled().performClick()
        rule.waitForIdle()
        assertEquals(listOf("Launch Q1"), api.renamedTo)
        rule.onNodeWithText("Launch Q1").assertExists()

        // Notes sheet: first save hits 409 conflict -> banner shows server preview -> Overwrite sends latest notes_at
        rule.onNodeWithTag("direction-edit-notes-action").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("direction-notes-sheet").assertExists()
        textInput("direction-notes-input").performTextClearance()
        textInput("direction-notes-input").performTextInput("My revised standing rules.")
        rule.waitForIdle()
        rule.onNodeWithTag("direction-notes-save").assertIsEnabled().performClick()
        rule.waitForIdle()

        rule.onNodeWithTag("direction-notes-conflict").assertExists()
        rule.onNodeWithText("Server updated rules.").assertExists()
        rule.onNodeWithTag("direction-notes-overwrite").performClick()
        rule.waitForIdle()

        assertEquals(
            listOf(
                "My revised standing rules." to "2026-12-10T10:00:00.000Z",
                "My revised standing rules." to "2026-12-10T10:30:00.000Z",
            ),
            api.notesSaves,
        )
        rule.onNodeWithText("My revised standing rules.").assertExists()
        assertTrue(changesCount >= 2)
    }

    @Test fun readOnlyRoleHidesAllWriteEntryPoints() {
        val api = FakeDirectionApi(todosList = emptyList())
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                DirectionDetailPage(
                    api = api,
                    directionId = "dir-1",
                    onBack = {},
                    canWrite = false,
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("direction-readonly-notice").assertExists()
        assertEquals(0, rule.onAllNodesWithTag("direction-edit-name-action").fetchSemanticsNodes().size)
        assertEquals(0, rule.onAllNodesWithTag("direction-edit-notes-action").fetchSemanticsNodes().size)
        assertEquals(0, rule.onAllNodesWithTag("direction-session-actions-s-1").fetchSemanticsNodes().size)
        assertEquals(0, rule.onAllNodesWithTag("direction-session-actions-s-2").fetchSemanticsNodes().size)
        // Filed sessions remain visible for reading
        rule.onNodeWithTag("direction-filed-session-s-1").assertExists()
    }
}
