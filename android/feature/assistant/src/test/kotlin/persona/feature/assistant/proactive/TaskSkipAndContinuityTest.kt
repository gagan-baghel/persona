package persona.feature.assistant.proactive

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasScrollAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextReplacement
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import java.time.Instant
import java.time.ZoneId
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.async
import kotlinx.coroutines.flow.toList
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Machine
import persona.core.contracts.SessionKey
import persona.core.contracts.api.Run
import persona.core.contracts.api.ScheduleSkipConflictException
import persona.core.contracts.api.ScheduleSkipUnsupportedException
import persona.core.contracts.api.ScheduledTask
import persona.core.contracts.api.TaskStateNote
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h1200dp-xhdpi")
class TaskSkipAndContinuityTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private class FakeSkipContinuityApi(initial: List<ScheduledTask>) : ProactiveApi {
        var table: List<ScheduledTask> = initial
        val writes = mutableListOf<ScheduledTask>()
        val skipCalls = mutableListOf<Pair<String, String>>()
        val clearSkipCalls = mutableListOf<Triple<String, String, String>>()
        var skipError: Exception? = null
        var clearSkipError: Exception? = null
        var skipGate: CompletableDeferred<Unit>? = null

        override suspend fun tasks(): List<ScheduledTask> = table

        override suspend fun saveTask(task: ScheduledTask): ScheduledTask {
            writes += task
            val previous = table.firstOrNull { it.id == task.id }
            val nextNote = when {
                task.stateText != null -> TaskStateNote(
                    text = task.stateText.orEmpty(),
                    revision = (previous?.stateNote?.revision ?: 0L) + 1L,
                    updatedAt = "2099-01-01T00:00:00Z",
                )
                else -> previous?.stateNote
            }
            val saved = task.copy(
                id = task.id.ifBlank { "task_new" },
                freshEachRun = task.freshEachRun ?: previous?.freshEachRun,
                stateNote = nextNote,
                stateText = null,
                stateRevision = null,
                push = task.push ?: previous?.push,
                inbox = task.inbox ?: previous?.inbox,
                nextRun = if (task.enabled) previous?.nextRun ?: "2099-01-01T09:00:00Z" else null,
            )
            table = if (previous == null) table + saved else table.map { if (it.id == saved.id) saved else it }
            return saved
        }

        override suspend fun deleteTask(id: String) {
            table = table.filterNot { it.id == id }
        }

        override suspend fun runTask(id: String): SessionKey = SessionKey("box", "run-$id")

        override suspend fun freshTask(id: String): ScheduledTask =
            table.first { it.id == id }.copy(runMachineId = null, runSessionId = null)

        override suspend fun skipNextTask(id: String, at: String): ScheduledTask {
            skipGate?.await()
            skipCalls += id to at
            skipError?.let { throw it }
            val updated = table.first { it.id == id }.copy(
                canSkipNext = false,
                skipNextAt = at,
                skipNextToken = "tok-$id",
            )
            table = table.map { if (it.id == id) updated else it }
            return updated
        }

        override suspend fun clearSkipNextTask(id: String, at: String, token: String): ScheduledTask {
            skipGate?.await()
            clearSkipCalls += Triple(id, at, token)
            clearSkipError?.let { throw it }
            val updated = table.first { it.id == id }.copy(
                canSkipNext = true,
                skipNextAt = null,
                skipNextToken = null,
            )
            table = table.map { if (it.id == id) updated else it }
            return updated
        }

        override suspend fun runs(): List<Run> = emptyList()
        override suspend fun assistantMachine(): String = "box"
    }

    private fun proactiveText(): ProactiveText = ProactiveText(ApplicationProvider.getApplicationContext())

    @Test fun skipNextTargetAndUpcomingFollowServerEligibility() {
        val due = "2099-01-01T09:00:00.123456789Z"
        val repeating = ScheduledTask(
            id = "morning", title = "Morning brief", prompt = "Summarize",
            repeats = ScheduledTask.DAILY, time = "09:00", enabled = true,
            nextRun = due, canSkipNext = true,
        )
        assertEquals(SkipNextTarget.Skip(due, Instant.parse(due)), skipNextTarget(repeating))

        val skipped = repeating.copy(canSkipNext = false, skipNextAt = due, skipNextToken = "tok+1")
        assertEquals(SkipNextTarget.Cancel(due, Instant.parse(due), "tok+1"), skipNextTarget(skipped))

        // Read-only viewer sees skip_next_at without skip_next_token: no actionable cancel target, still omitted from upcoming.
        val readOnlySkipped = repeating.copy(canSkipNext = false, skipNextAt = due, skipNextToken = null)
        assertNull(skipNextTarget(readOnlySkipped))

        // Disabled, one-off, and older hubs (canSkipNext=false) are never skippable.
        assertNull(skipNextTarget(repeating.copy(enabled = false)))
        assertNull(skipNextTarget(repeating.copy(repeats = ScheduledTask.ONCE, at = due)))
        assertNull(skipNextTarget(repeating.copy(canSkipNext = false)))

        val say = proactiveText()
        val items = upcoming(say, listOf(repeating, skipped.copy(id = "skipped_one")), Instant.parse("2098-12-31T08:00:00Z"), ZoneId.of("UTC"))
        assertEquals(listOf("morning"), items.map { it.id })
    }

    @Test fun continuityDraftAndPatchFollowSparseWriteAndByteCeiling() {
        val base = ScheduledTask(
            id = "patrol", title = "Patrol", prompt = "Check queue",
            repeats = ScheduledTask.INTERVAL, everyMinutes = 30, enabled = true,
            machineId = "box", sessionId = "origin-chat",
            freshEachRun = false,
            stateNote = TaskStateNote(text = "last=10", revision = 4L, updatedAt = "2099-01-01T00:00:00Z"),
        )
        val initialDraft = base.draft()
        assertFalse(initialDraft.freshEachRun)
        assertEquals("last=10", initialDraft.stateNote)

        // Unchanged continuity omits fresh_each_run, state_text, and state_revision.
        val titleOnly = base.patched(initialDraft, initialDraft.copy(title = "Patrol v2"), fromStateRevision = 4L)
        assertNull(titleOnly.freshEachRun)
        assertNull(titleOnly.stateText)
        assertNull(titleOnly.stateRevision)
        assertFalse(titleOnly.editable().containsKey("fresh_each_run"))
        assertFalse(titleOnly.editable().containsKey("state_text"))

        // Enabling fresh_each_run + clearing state_note sends sparse fields with starting revision, and allows execution overrides on origin chats.
        val editedDraft = initialDraft.copy(freshEachRun = true, stateNote = "", model = "gpt-5")
        assertFalse(taskExecutionNeedsOwnChat(editedDraft, initialDraft))
        val clearedPatch = base.patched(initialDraft, editedDraft, fromStateRevision = 4L)
        val clearedJson = clearedPatch.editable()
        assertEquals("true", clearedJson["fresh_each_run"]?.toString())
        assertEquals("\"\"", clearedJson["state_text"]?.toString())
        assertEquals("4", clearedJson["state_revision"]?.toString())

        // UTF-8 byte ceiling counts multi-byte characters accurately (3 bytes per CJK char).
        val withinLimit = TaskDraft(title = "T", prompt = "P", repeat = TaskRepeat.Daily, stateNote = "a".repeat(ScheduledTask.STATE_NOTE_MAX_BYTES))
        assertTrue(withinLimit.stateNoteValid)
        val overLimitUtf8 = TaskDraft(title = "T", prompt = "P", repeat = TaskRepeat.Daily, stateNote = "中".repeat(1366)) // 4098 bytes
        assertFalse(overLimitUtf8.stateNoteValid)
        assertFalse(overLimitUtf8.valid)

        // New repeating task omits continuity when default/empty; sends when set.
        val blankNew = ScheduledTask().applying(TaskDraft(title = "Daily", prompt = "Check", repeat = TaskRepeat.Daily))
        assertNull(blankNew.freshEachRun)
        assertNull(blankNew.stateText)
        val configuredNew = ScheduledTask().applying(
            TaskDraft(title = "Daily", prompt = "Check", repeat = TaskRepeat.Daily, freshEachRun = true, stateNote = "cursor=0"),
        )
        assertEquals(true, configuredNew.freshEachRun)
        assertEquals("cursor=0", configuredNew.stateText)
        assertNull(configuredNew.stateRevision)
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    @Test fun storeSkipNextHandlesDoubleTapUnsupportedAndConflict() = runTest(UnconfinedTestDispatcher()) {
        val due = "2099-01-01T09:00:00.500Z"
        val task = ScheduledTask(
            id = "morning", title = "Morning", prompt = "Brief",
            repeats = ScheduledTask.DAILY, time = "09:00", enabled = true,
            nextRun = due, canSkipNext = true,
        )
        val api = FakeSkipContinuityApi(listOf(task))
        val say = proactiveText()
        val store = ProactiveStore(api, TestScope(UnconfinedTestDispatcher()), say)
        val notices = mutableListOf<String>()
        val job = launch { store.messages.toList(notices) }
        store.refresh()
        advanceUntilIdle()

        // Double-tap guard while request is in flight.
        val gate = CompletableDeferred<Unit>()
        api.skipGate = gate
        val target = SkipNextTarget.Skip(due, Instant.parse(due))
        val first = async { store.changeSkip("morning", target) }
        assertTrue(store.state.value.skipping("morning"))
        assertTrue(store.state.value.busy("morning"))
        val second = store.changeSkip("morning", target)
        assertTrue(second.isFailure)
        gate.complete(Unit)
        assertTrue(first.await().isSuccess)
        advanceUntilIdle()
        assertEquals(listOf("morning" to due), api.skipCalls)
        assertEquals(due, store.state.value.task("morning")?.skipNextAt)

        // Older hub 404/405/501 graceful message on cancel.
        api.skipGate = null
        api.clearSkipError = ScheduleSkipUnsupportedException()
        val cancelTarget = SkipNextTarget.Cancel(due, Instant.parse(due), "tok-morning")
        val unsupported = store.changeSkip("morning", cancelTarget)
        advanceUntilIdle()
        assertTrue(unsupported.isFailure)
        assertTrue(notices.any { it.contains("does not support skipping", ignoreCase = true) })

        // 409 conflict message on cancel.
        api.clearSkipError = ScheduleSkipConflictException()
        val conflict = store.changeSkip("morning", cancelTarget)
        advanceUntilIdle()
        assertTrue(conflict.isFailure)
        assertTrue(notices.any { it.contains("schedule changed", ignoreCase = true) })

        // Successful cancel restores task.
        api.clearSkipError = null
        val restored = store.changeSkip("morning", cancelTarget)
        advanceUntilIdle()
        assertTrue(restored.isSuccess)
        assertNull(store.state.value.task("morning")?.skipNextAt)
        assertEquals(3, api.clearSkipCalls.size)
        assertEquals(Triple("morning", due, "tok-morning"), api.clearSkipCalls.last())

        // Toggle never writes continuity fields.
        store.toggle("morning", false)
        advanceUntilIdle()
        val toggledPayload = api.writes.last().editable()
        assertFalse(toggledPayload.containsKey("fresh_each_run"))
        assertFalse(toggledPayload.containsKey("state_text"))
        assertFalse(toggledPayload.containsKey("state_revision"))
        job.cancel()
    }

    @Test fun overviewShowsSkipBadgeAndTogglesSkipViaMenu() {
        val now = Instant.now()
        val dueMorning = now.plusSeconds(2 * 3600).toString()
        val duePatrol = now.plusSeconds(4 * 3600).toString()
        val api = FakeSkipContinuityApi(
            listOf(
                ScheduledTask(
                    id = "morning", title = "Morning briefing", prompt = "Summarize overnight updates",
                    repeats = ScheduledTask.DAILY, time = "09:00", weekdays = Workdays, enabled = true,
                    nextRun = dueMorning, canSkipNext = true,
                ),
                ScheduledTask(
                    id = "patrol", title = "Inbox patrol", prompt = "Check urgent alerts",
                    repeats = ScheduledTask.INTERVAL, everyMinutes = 30, enabled = true,
                    nextRun = duePatrol, canSkipNext = false, skipNextAt = duePatrol, skipNextToken = "tok-patrol",
                ),
                ScheduledTask(
                    id = "legacy", title = "Legacy reminder", prompt = "Older hub task",
                    repeats = ScheduledTask.DAILY, time = "20:00", enabled = true,
                    nextRun = now.plusSeconds(6 * 3600).toString(), canSkipNext = false,
                ),
            ),
        )
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalHubFeatures provides emptySet()) {
                    Box(Modifier.testTag("shot").width(360.dp).height(960.dp).background(PersonaTheme.palette.background)) {
                        val scope = rememberCoroutineScope()
                        val say = rememberProactiveText()
                        val store = remember { ProactiveStore(api, scope, say) }
                        ProactiveScreen(
                            store = store,
                            onBack = {},
                            onOpenConversation = {},
                            machines = listOf(Machine("box", name = "Studio Mac")),
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        // Already-skipped task shows badge and skip line; older-hub task has no actions icon button.
        rule.onNodeWithTag("task-skip-tag-patrol", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithText("Will skip", substring = true).assertIsDisplayed()
        rule.onNodeWithTag("task-actions-morning", useUnmergedTree = true).assertIsDisplayed()
        assertEquals(0, rule.onAllNodesWithText("Legacy reminder").fetchSemanticsNodes().let {
            rule.onAllNodes(hasTestTag("task-actions-legacy"), useUnmergedTree = true).fetchSemanticsNodes().size
        })
        assertNoHorizontalClip("Skipping next")

        // Capture 360dp Light & Dark overview shots when requested.
        captureIfRequested("overview-360dp-light")
        dark = true
        rule.waitForIdle()
        captureIfRequested("overview-360dp-dark")
        dark = false
        rule.waitForIdle()

        // Tap actions button on Morning briefing -> Skip next run -> badge appears.
        rule.onNodeWithTag("task-actions-morning", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Skip next run").assertIsDisplayed().performClick()
        rule.waitForIdle()
        assertEquals(listOf("morning" to dueMorning), api.skipCalls)
        rule.onNodeWithTag("task-skip-tag-morning", useUnmergedTree = true).assertIsDisplayed()

        // Open actions menu again -> Cancel skip -> badge clears.
        rule.onNodeWithTag("task-actions-morning", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Cancel skip").assertIsDisplayed().performClick()
        rule.waitForIdle()
        assertEquals(listOf(Triple("morning", dueMorning, "tok-morning")), api.clearSkipCalls)
        assertEquals(0, rule.onAllNodes(hasTestTag("task-skip-tag-morning"), useUnmergedTree = true).fetchSemanticsNodes().size)
    }

    @Test fun editorContinuityEditsSavesClearsAndHidesForOneOff() {
        val now = Instant.now()
        val task = ScheduledTask(
            id = "patrol", title = "Service patrol", prompt = "Check error logs",
            repeats = ScheduledTask.DAILY, time = "09:00", weekdays = Workdays, enabled = true,
            machineId = "box", sessionId = "origin-1",
            runMachineId = "box", runSessionId = "own-1",
            freshEachRun = false,
            stateNote = TaskStateNote(text = "last_checked=2099-01-01", revision = 2L, updatedAt = "2099-01-01T00:00:00Z"),
            nextRun = now.plusSeconds(3600).toString(), canSkipNext = true,
        )
        val oneOff = ScheduledTask(
            id = "once1", title = "Follow up", prompt = "Check PR",
            repeats = ScheduledTask.ONCE, at = now.plusSeconds(3600).toString(), enabled = true,
        )
        val api = FakeSkipContinuityApi(listOf(task, oneOff))
        var dark by mutableStateOf(false)
        var initialPage by mutableStateOf("routine:patrol")
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalHubFeatures provides emptySet()) {
                    Box(Modifier.testTag("shot").width(360.dp).height(1100.dp).background(PersonaTheme.palette.background)) {
                        val scope = rememberCoroutineScope()
                        val say = rememberProactiveText()
                        val store = remember { ProactiveStore(api, scope, say) }
                        ProactiveScreen(
                            store = store,
                            onBack = {},
                            onOpenConversation = {},
                            machines = listOf(Machine("box", name = "Studio Mac")),
                            initialPage = initialPage,
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        // Scroll to Run continuity and expand it, then scroll down to Delete so the full expanded block sits cleanly above the Save bar.
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-continuity-toggle"))
        rule.onNodeWithTag("task-continuity-toggle", useUnmergedTree = true).assertIsDisplayed().performClick()
        rule.waitForIdle()
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasText("Delete scheduled task"))
        rule.waitForIdle()

        rule.onNodeWithTag("task-continuity-fresh", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithTag("task-continuity-state-note", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithTag("task-continuity-clear-note", useUnmergedTree = true).assertIsDisplayed()
        assertNoHorizontalClip("Start a new chat for each run")
        assertNoHorizontalClip("Task state note")

        // Toggle fresh_each_run ON, keep the full continuity block + Chat + Run sections in frame above Save bar, then capture 360dp Light & Dark shots.
        rule.onNodeWithTag("task-continuity-fresh", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasText("Delete scheduled task"))
        rule.waitForIdle()
        captureIfRequested("editor-continuity-360dp-light")
        dark = true
        rule.waitForIdle()
        captureIfRequested("editor-continuity-360dp-dark")
        dark = false
        rule.waitForIdle()

        // Exceeding 4,096 bytes shows error and disables Save.
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("task-continuity-state-note")), useUnmergedTree = true)
            .performTextReplacement("x".repeat(ScheduledTask.STATE_NOTE_MAX_BYTES + 10))
        rule.waitForIdle()
        rule.onNodeWithText("Save").assertIsNotEnabled()

        // Scroll to Delete so Clear state note sits well above Save bar, then clear and save.
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasText("Delete scheduled task"))
        rule.waitForIdle()
        rule.onNodeWithTag("task-continuity-clear-note", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Save").assertIsEnabled().performClick()
        rule.waitForIdle()

        assertEquals(1, api.writes.size)
        val written = api.writes.single().editable()
        assertEquals("true", written["fresh_each_run"]?.toString())
        assertEquals("\"\"", written["state_text"]?.toString())
        assertEquals("2", written["state_revision"]?.toString())
        assertFalse(written.containsKey("state_note"))
    }

    @Test fun oneOffEditorHidesContinuitySection() {
        val now = Instant.now()
        val oneOff = ScheduledTask(
            id = "once1", title = "One-off check", prompt = "Check deploy",
            repeats = ScheduledTask.ONCE, at = now.plusSeconds(3600).toString(), enabled = true,
        )
        val api = FakeSkipContinuityApi(listOf(oneOff))
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalHubFeatures provides emptySet()) {
                    Box(Modifier.width(360.dp).height(1100.dp).background(PersonaTheme.palette.background)) {
                        val scope = rememberCoroutineScope()
                        val say = rememberProactiveText()
                        val store = remember { ProactiveStore(api, scope, say) }
                        ProactiveScreen(
                            store = store,
                            onBack = {},
                            onOpenConversation = {},
                            initialPage = "routine:once1",
                        )
                    }
                }
            }
        }
        rule.waitForIdle()
        assertEquals(0, rule.onAllNodes(hasTestTag("task-continuity-toggle"), useUnmergedTree = true).fetchSemanticsNodes().size)
    }

    private fun assertNoHorizontalClip(text: String) {
        val pageBounds = rule.onNodeWithTag("shot").getUnclippedBoundsInRoot()
        val node = rule.onNodeWithText(text, useUnmergedTree = true)
        assertTrue("'$text' extends past 360dp page right edge", node.getUnclippedBoundsInRoot().right <= pageBounds.right)
        val layouts = mutableListOf<TextLayoutResult>()
        val action = node.fetchSemanticsNode().config[SemanticsActions.GetTextLayoutResult].action!!
        val _ = action(layouts)
        val layout = layouts.single()
        val fits = layout.multiParagraph.maxIntrinsicWidth <= layout.layoutInput.constraints.maxWidth || layout.lineCount > 1
        assertTrue("'$text' horizontally clipped on 360dp", fits)
    }

    private fun captureIfRequested(name: String) {
        val dir = System.getProperty("persona.shots")?.takeIf(String::isNotBlank)
            ?: System.getenv("PERSONA_SHOTS")?.takeIf(String::isNotBlank)
            ?: "build/task-skip-continuity-shots"
        val folder = File(dir).apply { mkdirs() }
        val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        File(folder, "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }
}
