package persona.feature.assistant.proactive

import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.hasScrollAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.test.performTextReplacement
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.time.Instant
import java.time.ZoneId
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.SessionKey
import persona.core.contracts.api.Run
import persona.core.contracts.api.ScheduledTask
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h1200dp")
class CronTaskEditorTest {
    @get:Rule val rule = createComposeRule()

    private val now = Instant.parse("2026-11-02T09:00:00Z")
    private val zone = ZoneId.of("UTC")

    private class RecordingApi(initial: List<ScheduledTask>) : ProactiveApi {
        var table: List<ScheduledTask> = initial
        val writes = mutableListOf<ScheduledTask>()
        private var nextId = 1

        override suspend fun tasks(): List<ScheduledTask> = table
        override suspend fun saveTask(task: ScheduledTask): ScheduledTask {
            writes += task
            val saved = task.copy(id = task.id.ifBlank { "cron_${nextId++}" })
            table = if (table.any { it.id == saved.id }) table.map { if (it.id == saved.id) saved else it } else table + saved
            return saved
        }
        override suspend fun deleteTask(id: String) { table = table.filterNot { it.id == id } }
        override suspend fun runTask(id: String) = SessionKey("server", "run-$id")
        override suspend fun freshTask(id: String) = table.first { it.id == id }
        override suspend fun runs(): List<Run> = emptyList()
        override suspend fun assistantMachine() = "server"
    }

    @Test fun newCronTaskVisualEditorBuildsWeeklyAndMonthlyRulesAndSavesCleanPayload() {
        val api = RecordingApi(emptyList())
        var closed = false
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalHubFeatures provides setOf(ScheduledTask.CRON_FEATURE)) {
                    val scope = rememberCoroutineScope()
                    val say = rememberProactiveText()
                    val store = remember { ProactiveStore(api, scope, say) }
                    val state by store.state.collectAsStateWithLifecycle()
                    TaskEditorPage(
                        id = null, template = BlankTask, state = state, store = store,
                        now = now, zone = zone, onClose = { closed = true }, onOpenConversation = {},
                        onAllRuns = {}, onRunNow = {},
                    )
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Cron").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Every weekday at 09:00").assertIsDisplayed()

        // Switch to Weekly and select Monday + Wednesday + Friday.
        rule.onNodeWithText("Weekly").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Every Mon at 09:00").assertIsDisplayed()
        rule.onNodeWithContentDescription("Wed").performClick()
        rule.onNodeWithContentDescription("Fri").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Every Mon, Wed, Fri at 09:00").assertIsDisplayed()

        // Switch to Monthly and pick day 15.
        rule.onNodeWithText("Monthly").performClick()
        rule.waitForIdle()
        rule.onNodeWithContentDescription("Day 15").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("On day 15 of every month at 09:00").assertIsDisplayed()

        // Fill in Name and Prompt and save.
        rule.onAllNodes(hasSetTextAction())[0].performTextInput("Monthly review")
        rule.waitForIdle()
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasText("Write it like in a chat: what to look at and how to report."))
        rule.waitForIdle()
        rule.onNode(hasSetTextAction() and hasText("Write it like in a chat: what to look at and how to report."))
            .performTextInput("Summarize monthly metrics")
        rule.waitForIdle()
        rule.onNodeWithText("Add").assertIsEnabled().performClick()
        rule.waitForIdle()

        assertTrue("editor should close after saving", closed)
        val saved = api.writes.single()
        assertEquals("Monthly review", saved.title)
        assertEquals("Summarize monthly metrics", saved.prompt)
        assertEquals(ScheduledTask.CRON, saved.repeats)
        assertEquals("0 9 15 * *", saved.cron)
        assertNull(saved.at)
        assertNull(saved.time)
        assertTrue(saved.weekdays.isEmpty())
        assertEquals(0, saved.everyMinutes)
    }

    @Test fun complexCustomCronOpensWithoutErrorOrDirtyAndSavesLosslessly() {
        val customExpr = "*/15 8-18 * * 1,3,5"
        val task = ScheduledTask(
            id = "c_custom", title = "Workday check", prompt = "Check queue",
            repeats = ScheduledTask.CRON, cron = customExpr, enabled = true,
        )
        val api = RecordingApi(listOf(task))
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalHubFeatures provides setOf(ScheduledTask.CRON_FEATURE)) {
                    val scope = rememberCoroutineScope()
                    val say = rememberProactiveText()
                    val store = remember { ProactiveStore(api, scope, say) }
                    ProactiveScreen(store, onBack = {}, onOpenConversation = {}, initialPage = "routine:c_custom")
                }
            }
        }
        rule.waitForIdle()
        // Custom rule opens in Custom mode with its raw expression intact, no error, and no dirty Save button.
        rule.onNodeWithText(customExpr).assertExists()
        rule.onNodeWithText("Custom rule.", substring = true).assertExists()
        rule.onNodeWithText("Save").assertDoesNotExist()

        // Editing only the title makes Save appear and preserves the raw Cron expression verbatim.
        rule.onNode(hasSetTextAction() and hasText("Workday check")).performTextReplacement("Workday patrol")
        rule.waitForIdle()
        rule.onNodeWithText("Save").assertIsEnabled().performClick()
        rule.waitForIdle()

        val saved = api.writes.single()
        assertEquals("Workday patrol", saved.title)
        assertEquals(ScheduledTask.CRON, saved.repeats)
        assertEquals(customExpr, saved.cron)
    }

    @Test fun aliasCronOpensInCustomModeAndSavesUnchanged() {
        val task = ScheduledTask(
            id = "c_alias", title = "Daily alias", prompt = "Clean up",
            repeats = ScheduledTask.CRON, cron = "@daily", enabled = true,
        )
        val api = RecordingApi(listOf(task))
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalHubFeatures provides setOf(ScheduledTask.CRON_FEATURE)) {
                    val scope = rememberCoroutineScope()
                    val say = rememberProactiveText()
                    val store = remember { ProactiveStore(api, scope, say) }
                    ProactiveScreen(store, onBack = {}, onOpenConversation = {}, initialPage = "routine:c_alias")
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("@daily").assertExists()
        rule.onNodeWithText("Save").assertDoesNotExist()

        rule.onNode(hasSetTextAction() and hasText("Daily alias")).performTextReplacement("Daily sweep")
        rule.waitForIdle()
        rule.onNodeWithText("Save").assertIsEnabled().performClick()
        rule.waitForIdle()
        assertEquals("@daily", api.writes.single().cron)
    }

    @Test fun customCronValidationBlocksSaveAndExamplesRecover() {
        val task = ScheduledTask(
            id = "c_edit", title = "Check", prompt = "Inspect",
            repeats = ScheduledTask.CRON, cron = "0 9 * * 1-5", enabled = true,
        )
        val api = RecordingApi(listOf(task))
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalHubFeatures provides setOf(ScheduledTask.CRON_FEATURE)) {
                    val scope = rememberCoroutineScope()
                    val say = rememberProactiveText()
                    val store = remember { ProactiveStore(api, scope, say) }
                    ProactiveScreen(store, onBack = {}, onOpenConversation = {}, initialPage = "routine:c_edit")
                }
            }
        }
        rule.waitForIdle()
        // Peeking at Custom mode and returning to Weekdays does not mark the draft dirty.
        rule.onNodeWithText("Custom").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Save").assertDoesNotExist()
        rule.onNodeWithText("Weekdays").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Save").assertDoesNotExist()

        // Enter Custom mode and type an invalid 4-field expression -> Save disabled with validation error.
        rule.onNodeWithText("Custom").performClick()
        rule.waitForIdle()
        val cronField = rule.onNode(hasSetTextAction() and hasText("0 9 * * 1-5"))
        cronField.performTextReplacement("0 9 * *")
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithText("Use 5 fields: minute, hour, day of month, month, and day of week.").fetchSemanticsNodes().isNotEmpty())
        rule.onNodeWithText("Save").assertIsNotEnabled()

        // Reject @every alias.
        rule.onNode(hasSetTextAction() and hasText("0 9 * *")).performTextReplacement("@every 10m")
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithText("@hourly", substring = true).fetchSemanticsNodes().isNotEmpty())
        rule.onNodeWithText("Save").assertIsNotEnabled()

        // Reject TZ= prefix.
        rule.onNode(hasSetTextAction() and hasText("@every 10m")).performTextReplacement("TZ=UTC 0 9 * * *")
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithText("Omit TZ=", substring = true).fetchSemanticsNodes().isNotEmpty())
        rule.onNodeWithText("Save").assertIsNotEnabled()

        // Clicking an example chip recovers validity and enables Save.
        rule.onNodeWithText("1st of month 10:00").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("On day 1 of every month at 10:00").assertExists()
        rule.onNodeWithText("Save").assertIsEnabled().performClick()
        rule.waitForIdle()
        assertEquals("0 10 1 * *", api.writes.single().cron)
    }

    @Test fun cronEditorRendersAcrossAllAppStylesLightAndDark() {
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        var cron by mutableStateOf("0 9 15 * *")
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                CronScheduleSection(cron = cron, enabled = true, say = rememberProactiveText(), onCronChange = { cron = it })
            }
        }
        for (nextStyle in AppStyle.entries) {
            for (nextDark in listOf(false, true)) {
                rule.runOnIdle { style = nextStyle; dark = nextDark }
                rule.waitForIdle()
                rule.onNodeWithText("On day 15 of every month at 09:00").assertExists()
            }
        }
    }

    @Test fun olderHubWithoutCronFeatureHidesCronOnDailyTaskButStillEditsExistingCronTask() {
        val daily = ScheduledTask(id = "d1", title = "Morning", prompt = "Brief", repeats = ScheduledTask.DAILY, time = "09:00", enabled = true)
        val cronTask = ScheduledTask(id = "c1", title = "Monthly", prompt = "Report", repeats = ScheduledTask.CRON, cron = "0 9 1 * *", enabled = true)
        val api = RecordingApi(listOf(daily, cronTask))
        var page by mutableStateOf("routine:d1")
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalHubFeatures provides emptySet()) {
                    val scope = rememberCoroutineScope()
                    val say = rememberProactiveText()
                    val store = remember { ProactiveStore(api, scope, say) }
                    androidx.compose.runtime.key(page) {
                        ProactiveScreen(store, onBack = {}, onOpenConversation = {}, initialPage = page)
                    }
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Cron").assertDoesNotExist()

        rule.runOnIdle { page = "routine:c1" }
        rule.waitForIdle()
        rule.onNodeWithText("Cron").assertExists()
        rule.onNodeWithText("On day 1 of every month at 09:00").assertExists()
    }
}
