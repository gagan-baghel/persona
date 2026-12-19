package persona.feature.assistant.proactive

import android.content.Context
import android.content.res.Configuration
import androidx.activity.ComponentActivity
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasScrollAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.time.Instant
import java.time.ZoneId
import java.util.Locale
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Machine
import persona.core.contracts.SessionKey
import persona.core.contracts.api.Run
import persona.core.contracts.api.ScheduledRunPhase
import persona.core.contracts.api.ScheduledTask
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.icons.PersonaIcons

private fun localizedProactiveText(languageTag: String): ProactiveText {
    val base = ApplicationProvider.getApplicationContext<Context>()
    val config = Configuration(base.resources.configuration).apply {
        setLocale(Locale.forLanguageTag(languageTag))
    }
    return ProactiveText(base.createConfigurationContext(config))
}

private class OutcomeFakeApi(
    var table: List<ScheduledTask>,
    var runRows: List<Run>,
) : ProactiveApi {
    override suspend fun tasks(): List<ScheduledTask> = table
    override suspend fun saveTask(task: ScheduledTask): ScheduledTask = task
    override suspend fun deleteTask(id: String) {}
    override suspend fun runTask(id: String): SessionKey = SessionKey("server", "started-$id")
    override suspend fun freshTask(id: String): ScheduledTask = table.first { it.id == id }
    override suspend fun runs(): List<Run> = runRows
    override suspend fun assistantMachine(): String = "server"
}

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class ScheduledRunOutcomesTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val zone = ZoneId.of("Asia/Shanghai")
    private val now = Instant.parse("2026-12-14T02:00:00Z")

    @Test fun chatTargetPrefersExecutionChatAndRequiresExplicitMachineForSourceChat() {
        val exec = Run(id = "r1", machineId = "mac", sessionId = "exec-1", originMachineId = "box", originSessionId = "src-1")
        assertEquals(RunChatTarget(SessionKey("mac", "exec-1"), isSource = false), exec.chatTarget("server"))

        val legacyExec = Run(id = "r2", sessionId = "exec-legacy")
        assertEquals(RunChatTarget(SessionKey("server", "exec-legacy"), isSource = false), legacyExec.chatTarget("server"))

        val sourceOnly = Run(id = "r3", originMachineId = "box", originSessionId = "src-1", deliveryUnknown = true)
        assertEquals(RunChatTarget(SessionKey("box", "src-1"), isSource = true), sourceOnly.chatTarget("server"))

        // Missing origin_machine_id must never guess fallbackMachine.
        val incompleteSource = Run(id = "r4", originSessionId = "src-1", deliveryUnknown = true)
        assertNull(incompleteSource.chatTarget("server"))

        val none = Run(id = "r5")
        assertNull(none.chatTarget("server"))
    }

    @Test fun lastRunUsesLastPhaseAtAndDistinguishesAllPhasesAcrossLocales() {
        val en = localizedProactiveText("en")
        val zh = localizedProactiveText("zh")
        val ja = localizedProactiveText("ja")

        val acceptedTask = ScheduledTask(
            id = "t_acc",
            title = "Morning brief",
            repeats = ScheduledTask.DAILY,
            enabled = true,
            lastRun = "2026-12-13T01:00:00Z",
            lastStatus = "ok",
            lastPhase = "accepted",
            lastPhaseAt = "2026-12-14T01:55:00Z",
            machineId = "mac",
            sessionId = "origin-chat",
        )
        val state = ProactiveState(assistantMachine = "server")
        val last = state.lastRunOf(acceptedTask)!!
        assertEquals(Instant.parse("2026-12-14T01:55:00Z"), last.at)
        assertEquals(ScheduledRunPhase.Accepted, last.phase)
        assertFalse(last.failed)
        assertEquals(RunChatTarget(SessionKey("mac", "origin-chat"), isSource = true), last.chatTarget)
        assertTrue(last.line(en, now, zone).contains("Received"))
        assertTrue(last.line(zh, now, zone).contains("已接收"))
        assertTrue(last.line(ja, now, zone).contains("受け付けました"))

        val running = Run(id = "r_run", status = "ok", phase = "running")
        assertEquals("Running", running.detail(en))
        assertEquals("运行中", running.detail(zh))
        assertEquals("実行中", running.detail(ja))

        val unconfirmedSource = Run(
            id = "r_unc",
            status = "failed",
            phase = "unconfirmed",
            deliveryUnknown = true,
            originMachineId = "mac",
            originSessionId = "orig",
        )
        assertEquals("Result unconfirmed · Open original chat", unconfirmedSource.detail(en, isSourceChat = true))
        assertEquals("结果未确认 · 打开来源对话", unconfirmedSource.detail(zh, isSourceChat = true))
        assertEquals("結果は未確認です · 元のチャットを開く", unconfirmedSource.detail(ja, isSourceChat = true))

        val unknownFuture = Run(id = "r_fut", status = "ok", phase = "waiting_on_approval")
        assertEquals("Result unconfirmed", unknownFuture.detail(en))
        assertEquals("结果未确认", unknownFuture.detail(zh))
        assertEquals("結果は未確認です", unknownFuture.detail(ja))

        val succeeded = Run(
            id = "r_ok",
            status = "ok",
            phase = "succeeded",
            due = "2026-12-14T01:00:00Z",
            at = "2026-12-14T01:00:02Z",
        )
        assertEquals("Completed · On time", succeeded.detail(en))
        assertEquals("已完成 · 准时", succeeded.detail(zh))
        assertEquals("完了 · 定刻どおり", succeeded.detail(ja))

        val quiet = Run(id = "r_quiet", status = "ok", phase = "succeeded", quiet = true, summary = "No alerts")
        assertEquals("Nothing to report · No alerts", quiet.detail(en))
        assertEquals("无事可报 · No alerts", quiet.detail(zh))
        assertEquals("報告事項なし · No alerts", quiet.detail(ja))

        val ownerSkipped = Run(id = "r_skip", status = "skipped", phase = "skipped", ownerSkipped = true)
        assertEquals("Skipped by you", ownerSkipped.detail(en))
        assertEquals("已由你跳过", ownerSkipped.detail(zh))
        assertEquals("あなたがスキップ", ownerSkipped.detail(ja))
    }

    @Test fun visualSemanticsReserveGreenCheckForConfirmedSuccessAndNeverUseDangerForUnconfirmed() {
        var palettesChecked = 0
        rule.setContent {
            for (dark in listOf(false, true)) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                    val palette = PersonaTheme.palette
                    val succeeded = runPhaseVisual(ScheduledRunPhase.Succeeded, palette)
                    val accepted = runPhaseVisual(ScheduledRunPhase.Accepted, palette)
                    val running = runPhaseVisual(ScheduledRunPhase.Running, palette)
                    val unconfirmed = runPhaseVisual(ScheduledRunPhase.Unconfirmed, palette)
                    val unknown = runPhaseVisual(ScheduledRunPhase.Unknown("future_phase"), palette)
                    val failed = runPhaseVisual(ScheduledRunPhase.Failed, palette)
                    val legacy = runPhaseVisual(ScheduledRunPhase.LegacyRan, palette)

                    assertEquals(PersonaIcons.success, succeeded.icon)
                    assertEquals(palette.done.dot, succeeded.tint)

                    assertNotEquals(palette.done.dot, accepted.tint)
                    assertNotEquals(PersonaIcons.success, accepted.icon)

                    assertEquals(palette.working.dot, running.tint)
                    assertNotEquals(palette.done.dot, running.tint)

                    assertEquals(PersonaIcons.info, unconfirmed.icon)
                    assertEquals(palette.caution, unconfirmed.tint)
                    assertNotEquals(palette.danger.dot, unconfirmed.tint)
                    assertNotEquals(palette.done.dot, unconfirmed.tint)

                    assertEquals(unconfirmed, unknown)
                    assertEquals(palette.danger.dot, failed.tint)

                    assertNotEquals(palette.done.dot, legacy.tint)
                    assertNotEquals(PersonaIcons.success, legacy.icon)
                    palettesChecked++
                }
            }
        }
        rule.waitForIdle()
        assertEquals(2, palettesChecked)
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1400dp-xhdpi")
    @Test fun runsPageRendersAllPhasesAndNavigatesToExecutionOrSourceChat() {
        val opened = mutableListOf<SessionKey>()
        val runs = listOf(
            Run(id = "r_acc", kind = "routine", refId = "t1", title = "Morning brief", at = "2026-12-14T01:58:00Z",
                status = "ok", phase = "accepted", machineId = "mac", sessionId = "exec-acc"),
            Run(id = "r_run", kind = "routine", refId = "t2", title = "CI watch", at = "2026-12-14T01:56:00Z",
                status = "ok", phase = "running", machineId = "mac", sessionId = "exec-run"),
            Run(id = "r_unc", kind = "followup", refId = "t3", title = "Inbox check", at = "2026-12-14T01:54:00Z",
                status = "failed", phase = "unconfirmed", deliveryUnknown = true, originMachineId = "studio", originSessionId = "src-chat"),
            Run(id = "r_done", kind = "routine", refId = "t4", title = "Daily digest", at = "2026-12-14T01:50:00Z",
                due = "2026-12-14T01:50:00Z", status = "ok", phase = "succeeded", machineId = "mac", sessionId = "exec-done"),
            Run(id = "r_fail", kind = "routine", refId = "t5", title = "Nightly sync", at = "2026-12-14T01:45:00Z",
                status = "failed", phase = "failed", error = "model_not_found"),
            Run(id = "r_legacy", kind = "routine", refId = "t6", title = "Old hub job", at = "2026-12-14T01:40:00Z",
                due = "2026-12-14T01:40:00Z", status = "ok", sessionId = "legacy-chat"),
        )
        val api = OutcomeFakeApi(table = emptyList(), runRows = runs)
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                val scope = rememberCoroutineScope()
                val say = rememberProactiveText()
                val store = remember { ProactiveStore(api, scope, say) }
                ProactiveScreen(
                    store = store,
                    onBack = {},
                    onOpenConversation = { opened += it },
                    machines = listOf(Machine("mac", name = "Mac"), Machine("studio", name = "Studio")),
                    initialPage = "runs",
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithContentDescription("Received").assertIsDisplayed()
        rule.onNodeWithContentDescription("Running").assertIsDisplayed()
        rule.onNodeWithContentDescription("Result unconfirmed").assertIsDisplayed()
        rule.onNodeWithContentDescription("Completed").assertIsDisplayed()
        rule.onNodeWithText("Result unconfirmed · Open original chat", substring = true).assertIsDisplayed()
        rule.onNodeWithText("Completed · On time", substring = true).assertIsDisplayed()

        rule.onNodeWithTag("proactive-run-r_acc").performClick()
        rule.onNodeWithTag("proactive-run-r_run").performClick()
        rule.onNodeWithTag("proactive-run-r_unc").performClick()
        rule.onNodeWithTag("proactive-run-r_done").performClick()
        rule.onNodeWithTag("proactive-run-r_fail").performClick() // no chat IDs -> no navigation
        rule.onNodeWithTag("proactive-run-r_legacy").performClick()

        assertEquals(
            listOf(
                SessionKey("mac", "exec-acc"),
                SessionKey("mac", "exec-run"),
                SessionKey("studio", "src-chat"),
                SessionKey("mac", "exec-done"),
                SessionKey("server", "legacy-chat"),
            ),
            opened,
        )
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1400dp-xhdpi")
    @Test fun taskEditorKeepsExecutionAndSourceChatsDirectlyOpenableDuringUnresolvedRuns() {
        val opened = mutableListOf<SessionKey>()
        val runningTask = ScheduledTask(
            id = "t_run",
            title = "Morning brief",
            prompt = "Summarize today's updates",
            repeats = ScheduledTask.DAILY,
            time = "09:00",
            enabled = true,
            runMachineId = "mac",
            runSessionId = "own-chat",
            lastPhase = "running",
            lastPhaseAt = "2026-12-14T01:55:00Z",
        )
        val runningRow = Run(
            id = "run_active",
            kind = "routine",
            refId = "t_run",
            title = "Morning brief",
            at = "2026-12-14T01:55:00Z",
            status = "ok",
            phase = "running",
            machineId = "mac",
            sessionId = "own-chat",
        )
        val api = OutcomeFakeApi(table = listOf(runningTask), runRows = listOf(runningRow))
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                val scope = rememberCoroutineScope()
                val say = rememberProactiveText()
                val store = remember { ProactiveStore(api, scope, say) }
                ProactiveScreen(
                    store = store,
                    onBack = {},
                    onOpenConversation = { opened += it },
                    initialPage = "routine:t_run",
                )
            }
        }
        rule.waitForIdle()
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-editor-last-run"))
        rule.onNodeWithText("Open this run's chat").assertIsDisplayed()
        rule.onNodeWithTag("task-editor-last-run").performClick()
        assertEquals(listOf(SessionKey("mac", "own-chat")), opened)
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1400dp-xhdpi")
    @Test fun taskEditorLabelsAndOpensSourceChatWhenDeliveryIsUnknown() {
        val opened = mutableListOf<SessionKey>()
        val unconfirmedTask = ScheduledTask(
            id = "t_lost",
            title = "Deploy check",
            prompt = "Verify deployment status",
            repeats = ScheduledTask.DAILY,
            time = "10:00",
            enabled = true,
            machineId = "studio",
            sessionId = "source-chat",
            lastPhase = "unconfirmed",
            lastPhaseAt = "2026-12-14T01:50:00Z",
        )
        val lostRow = Run(
            id = "run_lost",
            kind = "routine",
            refId = "t_lost",
            title = "Deploy check",
            at = "2026-12-14T01:50:00Z",
            status = "failed",
            phase = "unconfirmed",
            deliveryUnknown = true,
            originMachineId = "studio",
            originSessionId = "source-chat",
        )
        val api = OutcomeFakeApi(table = listOf(unconfirmedTask), runRows = listOf(lostRow))
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                val scope = rememberCoroutineScope()
                val say = rememberProactiveText()
                val store = remember { ProactiveStore(api, scope, say) }
                ProactiveScreen(
                    store = store,
                    onBack = {},
                    onOpenConversation = { opened += it },
                    initialPage = "routine:t_lost",
                )
            }
        }
        rule.waitForIdle()
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-editor-last-run"))
        rule.onNodeWithText("Open original chat").assertIsDisplayed()
        rule.onNodeWithTag("task-editor-last-run").performClick()
        assertEquals(listOf(SessionKey("studio", "source-chat")), opened)
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1400dp-xhdpi")
    @Test fun taskActionSheetHandlesMissingLastRunUnresolvedRunAndSourceChat() {
        val opened = mutableListOf<SessionKey>()
        val noHistoryTask = ScheduledTask(
            id = "t_empty",
            title = "Fresh task",
            prompt = "Check status",
            repeats = ScheduledTask.DAILY,
            time = "08:00",
            enabled = true,
            canSkipNext = true,
            nextRun = "2026-12-15T00:00:00Z",
            runMachineId = "mac",
            runSessionId = "own-fresh",
        )
        val runningTask = ScheduledTask(
            id = "t_active",
            title = "Active watch",
            prompt = "Monitor build",
            repeats = ScheduledTask.DAILY,
            time = "09:00",
            enabled = true,
            canSkipNext = true,
            nextRun = "2026-12-15T01:00:00Z",
            lastPhase = "running",
            lastPhaseAt = "2026-12-14T01:55:00Z",
        )
        val runningRow = Run(
            id = "r_active",
            kind = "routine",
            refId = "t_active",
            title = "Active watch",
            at = "2026-12-14T01:55:00Z",
            status = "ok",
            phase = "running",
            machineId = "mac",
            sessionId = "exec-active",
        )
        val api = OutcomeFakeApi(table = listOf(noHistoryTask, runningTask), runRows = listOf(runningRow))
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                val scope = rememberCoroutineScope()
                val say = rememberProactiveText()
                val store = remember { ProactiveStore(api, scope, say) }
                ProactiveScreen(
                    store = store,
                    onBack = {},
                    onOpenConversation = { opened += it },
                )
            }
        }
        rule.waitForIdle()

        // Task with no run history: falls back to own conversation without crashing on null lastRun.
        rule.onNodeWithTag("task-actions-t_empty").performClick()
        rule.onNodeWithText("Open original chat").assertIsDisplayed().performClick()

        // Task with unresolved running run: exposes direct execution chat action.
        rule.onNodeWithTag("task-actions-t_active").performClick()
        rule.onNodeWithText("Open this run's chat").assertIsDisplayed().performClick()

        assertEquals(
            listOf(
                SessionKey("mac", "own-fresh"),
                SessionKey("mac", "exec-active"),
            ),
            opened,
        )
    }
}
