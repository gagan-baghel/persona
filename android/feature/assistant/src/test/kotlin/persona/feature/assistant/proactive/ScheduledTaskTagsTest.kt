package persona.feature.assistant.proactive

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertTextEquals
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasScrollAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.test.performTextReplacement
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import java.time.Instant
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonArray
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
import persona.core.contracts.api.ScheduleTags
import persona.core.contracts.api.ScheduledTask
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35])
class ScheduledTaskTagsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private class FakeTagsApi(initial: List<ScheduledTask>) : ProactiveApi {
        var table: List<ScheduledTask> = initial
        val writes = mutableListOf<ScheduledTask>()

        override suspend fun tasks(): List<ScheduledTask> = table

        override suspend fun saveTask(task: ScheduledTask): ScheduledTask {
            writes += task
            val previous = table.firstOrNull { it.id == task.id }
            val resolvedTags = task.tagsPatch ?: previous?.tags ?: task.tags
            val saved = task.copy(
                id = task.id.ifBlank { "task_${table.size + 1}" },
                tags = ScheduleTags.normalize(resolvedTags),
                tagsPatch = null,
                push = task.push ?: previous?.push,
                inbox = task.inbox ?: previous?.inbox,
            )
            table = if (previous == null) table + saved else table.map { if (it.id == saved.id) saved else it }
            return saved
        }

        override suspend fun deleteTask(id: String) {
            table = table.filterNot { it.id == id }
        }

        override suspend fun runTask(id: String): SessionKey = SessionKey("server", "run-$id")
        override suspend fun freshTask(id: String): ScheduledTask = table.first { it.id == id }
        override suspend fun runs(): List<Run> = emptyList()
        override suspend fun assistantMachine(): String = "server"
    }

    private fun proactiveText(): ProactiveText = ProactiveText(ApplicationProvider.getApplicationContext())

    private fun outDir(): File? =
        (System.getProperty("persona.shots") ?: System.getenv("PERSONA_SHOTS"))
            ?.takeIf(String::isNotBlank)
            ?.let { File(it).also(File::mkdirs) }

    private fun captureShot(name: String) {
        val dir = outDir() ?: return
        rule.waitForIdle()
        val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        File(dir, name).outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    @Test fun storeAndPatchPreserveUntouchedTagsEmitExplicitClearAndFilterAccurately() = runTest(UnconfinedTestDispatcher()) {
        val morning = ScheduledTask(
            id = "morning", title = "Morning briefing", prompt = "Summarize updates",
            repeats = ScheduledTask.DAILY, time = "09:00", enabled = true, tags = listOf("Briefing", "daily"),
        )
        val patrol = ScheduledTask(
            id = "patrol", title = "Service check", prompt = "Check health",
            repeats = ScheduledTask.INTERVAL, everyMinutes = 30, enabled = true, tags = listOf("ops"),
        )
        val untagged = ScheduledTask(
            id = "legacy", title = "Legacy routine", prompt = "Run backup",
            repeats = ScheduledTask.DAILY, time = "22:00", enabled = true,
        )
        val api = FakeTagsApi(listOf(morning, patrol, untagged))
        val store = ProactiveStore(api, TestScope(UnconfinedTestDispatcher()), proactiveText())
        store.refresh()
        advanceUntilIdle()

        assertTrue(store.state.value.hasTagFilterBar)
        assertEquals(listOf("Briefing", "daily", "ops"), store.state.value.availableTags)

        // Exact case-sensitive filtering
        store.selectTag("Briefing")
        assertEquals(listOf("morning"), store.state.value.filteredRepeating?.map { it.id })
        store.selectTag("briefing")
        assertEquals(emptyList<String>(), store.state.value.filteredRepeating?.map { it.id })
        store.selectTag(null)
        assertEquals(listOf("morning", "patrol", "legacy"), store.state.value.filteredRepeating?.map { it.id })

        // Toggle never sends "tags"
        store.toggle("morning", false)
        advanceUntilIdle()
        assertFalse(api.writes.last().editable().containsKey("tags"))
        assertEquals(listOf("Briefing", "daily"), api.table.first { it.id == "morning" }.tags)

        // Editing title without touching tags omits "tags"
        val baseDraft = morning.draft()
        val renameResult = store.save(TaskChange.Edit("morning", baseDraft, baseDraft.copy(title = "Morning digest")))
        advanceUntilIdle()
        assertTrue(renameResult.isSuccess)
        assertFalse(api.writes.last().editable().containsKey("tags"))
        assertEquals(listOf("Briefing", "daily"), api.table.first { it.id == "morning" }.tags)

        // Explicitly clearing all tags emits "tags":[]
        val clearResult = store.save(TaskChange.Edit("morning", baseDraft, baseDraft.copy(tags = emptyList())))
        advanceUntilIdle()
        assertTrue(clearResult.isSuccess)
        val clearPayload = api.writes.last().editable()
        assertEquals(JsonArray(emptyList()), clearPayload["tags"])
        assertEquals(emptyList<String>(), api.table.first { it.id == "morning" }.tags)

        // Creating a new task with tags includes normalized tags
        val addResult = store.save(
            TaskChange.Add(
                TaskDraft(
                    title = "Weekly wrap",
                    prompt = "Draft summary",
                    repeat = TaskRepeat.Daily,
                    time = "17:00",
                    tags = listOf(" weekly ", "weekly", "report"),
                ),
            ),
        )
        advanceUntilIdle()
        assertTrue(addResult.isSuccess)
        assertEquals(listOf("weekly", "report"), api.writes.last().tagsPatch)
        assertEquals(listOf("weekly", "report"), api.table.last().tags)
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun progressiveDisclosureHidesFilterBarWhenNoTasksHaveTags() {
        val api = FakeTagsApi(
            listOf(
                ScheduledTask(
                    id = "plain", title = "Plain routine", prompt = "Summarize",
                    repeats = ScheduledTask.DAILY, time = "09:00", enabled = true,
                ),
            ),
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                val scope = rememberCoroutineScope()
                val say = rememberProactiveText()
                val store = remember { ProactiveStore(api, scope, say) }
                ProactiveScreen(store, onBack = {}, onOpenConversation = {})
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Plain routine").assertIsDisplayed()
        rule.onNodeWithTag("proactive-tag-filter").assertDoesNotExist()
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun filterBarEmptyStateAndClearFilterRecoverCleanly() {
        val now = Instant.now()
        val api = FakeTagsApi(
            listOf(
                ScheduledTask(
                    id = "morning", title = "Morning briefing", prompt = "Summarize",
                    repeats = ScheduledTask.DAILY, time = "09:00", enabled = true,
                    nextRun = now.plusSeconds(3600).toString(), tags = listOf("Briefing", "Daily"),
                ),
                ScheduledTask(
                    id = "patrol", title = "Service check", prompt = "Check queue",
                    repeats = ScheduledTask.INTERVAL, everyMinutes = 30, enabled = true,
                    nextRun = now.plusSeconds(1800).toString(), tags = listOf("Ops"),
                ),
            ),
        )
        lateinit var storeRef: ProactiveStore
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                val scope = rememberCoroutineScope()
                val say = rememberProactiveText()
                val store = remember { ProactiveStore(api, scope, say).also { storeRef = it } }
                ProactiveScreen(store, onBack = {}, onOpenConversation = {})
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("proactive-tag-filter").assertIsDisplayed()
        rule.onNodeWithTag("proactive-tag-filter-Ops").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Service check").assertIsDisplayed()
        rule.onNodeWithText("Morning briefing").assertDoesNotExist()

        // Active tag with zero matches shows empty state and Clear filter recovers
        rule.runOnIdle { storeRef.selectTag("Retired") }
        rule.waitForIdle()
        rule.onNodeWithTag("proactive-tag-empty").assertIsDisplayed()
        rule.onNodeWithTag("proactive-tag-clear-filter").performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("Morning briefing").onFirst().assertIsDisplayed()
        rule.onAllNodesWithText("Service check").onFirst().assertIsDisplayed()
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun editorAddsSuggestsRemovesClearsValidatesLimitsAndPreservesDraftOnRefresh() {
        val api = FakeTagsApi(
            listOf(
                ScheduledTask(
                    id = "morning", title = "Morning briefing", prompt = "Summarize updates",
                    repeats = ScheduledTask.DAILY, time = "09:00", enabled = true,
                    tags = listOf("Briefing"),
                ),
                ScheduledTask(
                    id = "patrol", title = "Service check", prompt = "Check queue",
                    repeats = ScheduledTask.INTERVAL, everyMinutes = 30, enabled = true,
                    tags = listOf("Ops", "Priority"),
                ),
            ),
        )
        lateinit var storeRef: ProactiveStore
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalHubFeatures provides emptySet()) {
                    val scope = rememberCoroutineScope()
                    val say = rememberProactiveText()
                    val store = remember { ProactiveStore(api, scope, say).also { storeRef = it } }
                    ProactiveScreen(store, onBack = {}, onOpenConversation = {}, initialPage = "routine:morning")
                }
            }
        }
        rule.waitForIdle()
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-editor-tags-card"))
        rule.waitForIdle()

        // Background refresh while user is typing must NOT wipe tagInput
        val inputNode = rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("task-editor-tag-input")))
        inputNode.performTextInput("  Digest  ")
        api.table = api.table + ScheduledTask(
            id = "extra", title = "Extra", prompt = "Extra", repeats = ScheduledTask.DAILY, time = "12:00",
            tags = listOf("Finance"),
        )
        rule.runOnIdle { storeRef.launch { loadTasks() } }
        rule.waitForIdle()
        rule.onNodeWithText("  Digest  ", useUnmergedTree = true).assertExists()

        // Add typed tag -> normalized to "Digest"
        rule.onNodeWithTag("task-editor-tag-add").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("task-editor-tag-Digest").assertIsDisplayed()

        // One-tap existing tag suggestion
        rule.onNodeWithTag("task-editor-tag-suggestion-Ops").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("task-editor-tag-Ops").assertIsDisplayed()

        // Over 64 characters shows friendly validation error and disables Save
        inputNode.performTextReplacement("a".repeat(ScheduleTags.MAX_LENGTH + 1))
        rule.waitForIdle()
        rule.onNodeWithTag("task-editor-tag-error").assertIsDisplayed()
        rule.onNodeWithText("Save").assertIsNotEnabled()

        // Clear invalid text -> Save re-enabled
        inputNode.performTextReplacement("")
        rule.waitForIdle()
        rule.onNodeWithTag("task-editor-tag-error").assertDoesNotExist()
        rule.onNodeWithText("Save").assertIsEnabled()

        // Remove one tag via its remove icon
        rule.onNodeWithContentDescription("Remove Digest").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("task-editor-tag-Digest").assertDoesNotExist()

        // Clear all tags and save -> emits explicit "tags":[]
        rule.onNodeWithTag("task-editor-tags-clear").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("task-editor-tags-list").assertDoesNotExist()
        rule.onNodeWithText("Save").performClick()
        rule.waitForIdle()

        val savedPayload = api.writes.last().editable()
        assertEquals(JsonArray(emptyList()), savedPayload["tags"])
        assertEquals(emptyList<String>(), api.table.first { it.id == "morning" }.tags)
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun editorEnforcesSixteenTagLimitWithFriendlyError() {
        val sixteen = (1..ScheduleTags.MAX_COUNT).map { "t$it" }
        val api = FakeTagsApi(
            listOf(
                ScheduledTask(
                    id = "full", title = "Full routine", prompt = "Summarize",
                    repeats = ScheduledTask.DAILY, time = "09:00", enabled = true,
                    tags = sixteen,
                ),
            ),
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                val scope = rememberCoroutineScope()
                val say = rememberProactiveText()
                val store = remember { ProactiveStore(api, scope, say) }
                ProactiveScreen(store, onBack = {}, onOpenConversation = {}, initialPage = "routine:full")
            }
        }
        rule.waitForIdle()
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-editor-tags-card"))
        rule.waitForIdle()

        val inputNode = rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("task-editor-tag-input")))
        inputNode.performTextInput("t17")
        rule.waitForIdle()
        rule.onNodeWithTag("task-editor-tag-error")
            .assertIsDisplayed()
            .assertTextEquals("A task can have at most 16 tags.")
        rule.onNodeWithText("Save").assertIsNotEnabled()
    }

    // ------------------------------------------------------------------ 360dp screenshots (6 PNGs)

    private fun renderForScreenshots(
        dark: Boolean,
        tasks: List<ScheduledTask>,
        machines: List<Machine>,
        initialPage: String? = null,
        selectedTag: String? = null,
    ) {
        val api = FakeTagsApi(tasks)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalHubFeatures provides setOf(ScheduledTask.PUSH_FEATURE, ScheduledTask.INBOX_FEATURE)) {
                    Box(Modifier.testTag("shot").width(360.dp).height(780.dp).background(PersonaTheme.palette.background)) {
                        val scope = rememberCoroutineScope()
                        val say = rememberProactiveText()
                        val store = remember {
                            ProactiveStore(api, scope, say).also { s ->
                                if (selectedTag != null) s.selectTag(selectedTag)
                            }
                        }
                        ProactiveScreen(store, onBack = {}, onOpenConversation = {}, machines = machines, initialPage = initialPage)
                    }
                }
            }
        }
        rule.waitForIdle()
    }

    private fun englishFixtureTasks(now: Instant): List<ScheduledTask> = listOf(
        ScheduledTask(
            id = "morning", title = "Morning briefing", prompt = "Summarize calendar and inbox highlights",
            repeats = ScheduledTask.DAILY, time = "09:00", weekdays = listOf(1, 2, 3, 4, 5), enabled = true,
            nextRun = now.plusSeconds(2 * 3600).toString(), lastRun = now.minusSeconds(20 * 3600).toString(),
            lastStatus = "ok", lastPhase = "succeeded", tags = listOf("Briefing", "Daily"),
        ),
        ScheduledTask(
            id = "patrol", title = "Service health check", prompt = "Check queue depth and alerts",
            repeats = ScheduledTask.INTERVAL, everyMinutes = 30, enabled = true,
            at = now.plusSeconds(15 * 60).toString(), nextRun = now.plusSeconds(15 * 60).toString(),
            push = ScheduledTask.PUSH_ASKED, tags = listOf("Ops", "Priority", "Monitoring"),
        ),
        ScheduledTask(
            id = "weekly", title = "Weekly project recap", prompt = "Draft the weekly summary",
            repeats = ScheduledTask.DAILY, time = "17:00", weekdays = listOf(5), enabled = true,
            nextRun = now.plusSeconds(72 * 3600).toString(), tags = listOf("Briefing", "Weekly"),
        ),
        ScheduledTask(
            id = "followup1", title = "Confirm release checklist", prompt = "Follow up on release checklist",
            repeats = ScheduledTask.ONCE, at = now.plusSeconds(4 * 3600).toString(),
            nextRun = now.plusSeconds(4 * 3600).toString(), enabled = true, tags = listOf("Ops"),
        ),
    )

    private fun chineseFixtureTasks(now: Instant): List<ScheduledTask> = listOf(
        ScheduledTask(
            id = "morning", title = "每日早报", prompt = "整理今天的日程与重点邮件",
            repeats = ScheduledTask.DAILY, time = "09:00", weekdays = listOf(1, 2, 3, 4, 5), enabled = true,
            nextRun = now.plusSeconds(2 * 3600).toString(), lastRun = now.minusSeconds(20 * 3600).toString(),
            lastStatus = "ok", lastPhase = "succeeded", tags = listOf("早报", "每日"),
        ),
        ScheduledTask(
            id = "patrol", title = "服务巡检", prompt = "检查队列与异常告警",
            repeats = ScheduledTask.INTERVAL, everyMinutes = 30, enabled = true,
            at = now.plusSeconds(15 * 60).toString(), nextRun = now.plusSeconds(15 * 60).toString(),
            push = ScheduledTask.PUSH_ASKED, tags = listOf("巡检", "重点", "监控"),
        ),
        ScheduledTask(
            id = "weekly", title = "项目周报整理", prompt = "汇总本周进展与下周计划",
            repeats = ScheduledTask.DAILY, time = "17:00", weekdays = listOf(5), enabled = true,
            nextRun = now.plusSeconds(72 * 3600).toString(), tags = listOf("早报", "周报"),
        ),
        ScheduledTask(
            id = "followup1", title = "核对发布清单", prompt = "确认发布前检查项是否完成",
            repeats = ScheduledTask.ONCE, at = now.plusSeconds(4 * 3600).toString(),
            nextRun = now.plusSeconds(4 * 3600).toString(), enabled = true, tags = listOf("巡检"),
        ),
    )

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun shotListEnLight() {
        renderForScreenshots(
            dark = false,
            tasks = englishFixtureTasks(Instant.now()),
            machines = listOf(Machine("server", name = "Workstation")),
        )
        rule.onNodeWithTag("proactive-tag-filter").assertIsDisplayed()
        captureShot("schedule-tags-list-en-light.png")
    }

    @Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test fun shotListZhDark() {
        renderForScreenshots(
            dark = true,
            tasks = chineseFixtureTasks(Instant.now()),
            machines = listOf(Machine("server", name = "主机")),
        )
        rule.onNodeWithTag("proactive-tag-filter").assertIsDisplayed()
        captureShot("schedule-tags-list-zh-dark.png")
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun shotFilteredEnLight() {
        renderForScreenshots(
            dark = false,
            tasks = englishFixtureTasks(Instant.now()),
            machines = listOf(Machine("server", name = "Workstation")),
            selectedTag = "Ops",
        )
        rule.onNodeWithText("Service health check").assertIsDisplayed()
        rule.onNodeWithText("Confirm release checklist").assertIsDisplayed()
        captureShot("schedule-tags-filtered-en-light.png")
    }

    @Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test fun shotFilteredZhDark() {
        renderForScreenshots(
            dark = true,
            tasks = chineseFixtureTasks(Instant.now()),
            machines = listOf(Machine("server", name = "主机")),
            selectedTag = "巡检",
        )
        rule.onNodeWithText("服务巡检").assertIsDisplayed()
        rule.onNodeWithText("核对发布清单").assertIsDisplayed()
        captureShot("schedule-tags-filtered-zh-dark.png")
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun shotEditorEnLight() {
        renderForScreenshots(
            dark = false,
            tasks = englishFixtureTasks(Instant.now()),
            machines = listOf(Machine("server", name = "Workstation")),
            initialPage = "routine:morning",
        )
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-editor-tags-header"))
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-editor-tags-card"))
        rule.waitForIdle()
        rule.onNodeWithTag("task-editor-tags-card").assertIsDisplayed()
        captureShot("schedule-tags-editor-en-light.png")
    }

    @Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test fun shotEditorZhDark() {
        renderForScreenshots(
            dark = true,
            tasks = chineseFixtureTasks(Instant.now()),
            machines = listOf(Machine("server", name = "主机")),
            initialPage = "routine:morning",
        )
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-editor-tags-card"))
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-editor-tags-header"))
        rule.waitForIdle()
        rule.onNodeWithTag("task-editor-tags-header").assertIsDisplayed()
        rule.onNodeWithTag("task-editor-tags-card").assertIsDisplayed()
        captureShot("schedule-tags-editor-zh-dark.png")
    }
}
