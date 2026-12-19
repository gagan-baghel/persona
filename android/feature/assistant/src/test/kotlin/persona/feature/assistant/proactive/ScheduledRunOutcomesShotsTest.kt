package persona.feature.assistant.proactive

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import java.time.Instant
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Machine
import persona.core.contracts.SessionKey
import persona.core.contracts.api.Run
import persona.core.contracts.api.ScheduledTask
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme

/**
 * 360dp narrow-screen visual verification for scheduled run phases (accepted, running, succeeded, quiet,
 * failed, skipped, unconfirmed / delivery_unknown, unknown future phase, legacy ok) in Light and Dark themes
 * for zh and en. Outputs PNGs to `-Dpersona.shots=<dir>` (defaults to `build/scheduled-run-outcomes-shots`).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class ScheduledRunOutcomesShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun out(): File =
        File(System.getProperty("persona.shots") ?: "build/scheduled-run-outcomes-shots").also { it.mkdirs() }

    @Config(sdk = [35], qualifiers = "zh-w360dp-h1400dp-xhdpi")
    @Test fun zh360dpLightAndDark() = renderAll(
        lang = "zh",
        labels = ShotLabels(
            morning = "早间简报",
            ciWatch = "构建巡检",
            inboxCheck = "收件箱跟进",
            nightlySync = "夜间同步",
            legacyJob = "旧版汇总",
            quietPatrol = "服务健康巡检",
            quietSummary = "全部服务正常，无告警",
            serverName = "工作电脑",
        ),
    )

    @Config(sdk = [35], qualifiers = "en-w360dp-h1400dp-xhdpi")
    @Test fun en360dpLightAndDark() = renderAll(
        lang = "en",
        labels = ShotLabels(
            morning = "Morning brief",
            ciWatch = "CI health watch",
            inboxCheck = "Inbox follow-up",
            nightlySync = "Nightly sync",
            legacyJob = "Legacy digest",
            quietPatrol = "Service patrol",
            quietSummary = "All services healthy",
            serverName = "Work Mac",
        ),
    )

    private class ShotLabels(
        val morning: String,
        val ciWatch: String,
        val inboxCheck: String,
        val nightlySync: String,
        val legacyJob: String,
        val quietPatrol: String,
        val quietSummary: String,
        val serverName: String,
    )

    private class ShotApi(
        private val tasks: List<ScheduledTask>,
        private val runs: List<Run>,
    ) : ProactiveApi {
        override suspend fun tasks() = tasks
        override suspend fun saveTask(task: ScheduledTask) = task
        override suspend fun deleteTask(id: String) {}
        override suspend fun runTask(id: String) = SessionKey("server", "run-$id")
        override suspend fun freshTask(id: String) = tasks.first { it.id == id }
        override suspend fun runs() = runs
        override suspend fun assistantMachine() = "server"
    }

    private fun renderAll(lang: String, labels: ShotLabels) {
        val now = Instant.now()
        fun at(minutes: Long) = now.plusSeconds(minutes * 60).toString()
        val tasks = listOf(
            ScheduledTask(
                id = "t_run",
                title = labels.ciWatch,
                prompt = labels.ciWatch,
                repeats = ScheduledTask.INTERVAL,
                everyMinutes = 30,
                enabled = true,
                nextRun = at(28),
                lastPhase = "running",
                lastPhaseAt = at(-2),
                runMachineId = "server",
                runSessionId = "chat-running",
            ),
            ScheduledTask(
                id = "t_unc",
                title = labels.inboxCheck,
                prompt = labels.inboxCheck,
                repeats = ScheduledTask.DAILY,
                time = "09:30",
                weekdays = Workdays,
                enabled = true,
                nextRun = at(60 * 22),
                lastPhase = "unconfirmed",
                lastPhaseAt = at(-15),
                machineId = "server",
                sessionId = "chat-source",
            ),
            ScheduledTask(
                id = "t_ok",
                title = labels.morning,
                prompt = labels.morning,
                repeats = ScheduledTask.DAILY,
                time = "09:00",
                weekdays = Workdays,
                enabled = true,
                nextRun = at(60 * 21),
                lastPhase = "succeeded",
                lastRun = at(-45),
                lastStatus = "ok",
                runMachineId = "server",
                runSessionId = "chat-done",
            ),
            ScheduledTask(
                id = "t_fail",
                title = labels.nightlySync,
                prompt = labels.nightlySync,
                repeats = ScheduledTask.DAILY,
                time = "23:00",
                enabled = true,
                nextRun = at(60 * 8),
                lastPhase = "failed",
                lastRun = at(-120),
                lastStatus = "failed",
                lastError = "assistant machine is offline",
            ),
        )
        val runs = listOf(
            Run(
                id = "r_acc",
                kind = "routine",
                refId = "t_ok",
                title = labels.morning,
                at = at(-1),
                status = "ok",
                phase = "accepted",
                machineId = "server",
                sessionId = "chat-acc",
            ),
            Run(
                id = "r_run",
                kind = "routine",
                refId = "t_run",
                title = labels.ciWatch,
                at = at(-2),
                status = "ok",
                phase = "running",
                machineId = "server",
                sessionId = "chat-running",
            ),
            Run(
                id = "r_unc",
                kind = "followup",
                refId = "t_unc",
                title = labels.inboxCheck,
                at = at(-15),
                status = "failed",
                phase = "unconfirmed",
                deliveryUnknown = true,
                originMachineId = "server",
                originSessionId = "chat-source",
            ),
            Run(
                id = "r_ok",
                kind = "routine",
                refId = "t_ok",
                title = labels.morning,
                at = at(-45),
                due = at(-45),
                status = "ok",
                phase = "succeeded",
                machineId = "server",
                sessionId = "chat-done",
            ),
            Run(
                id = "r_quiet",
                kind = "routine",
                refId = "t_quiet",
                title = labels.quietPatrol,
                at = at(-70),
                due = at(-70),
                status = "ok",
                phase = "succeeded",
                quiet = true,
                summary = labels.quietSummary,
                machineId = "server",
                sessionId = "chat-quiet",
            ),
            Run(
                id = "r_fail",
                kind = "routine",
                refId = "t_fail",
                title = labels.nightlySync,
                at = at(-120),
                status = "failed",
                phase = "failed",
                error = "assistant machine is offline",
            ),
            Run(
                id = "r_skip",
                kind = "routine",
                refId = "t_ok",
                title = labels.morning,
                at = at(-180),
                status = "skipped",
                phase = "skipped",
                ownerSkipped = true,
            ),
            Run(
                id = "r_legacy",
                kind = "routine",
                refId = "t_legacy",
                title = labels.legacyJob,
                at = at(-240),
                due = at(-240),
                status = "ok",
                machineId = "server",
                sessionId = "chat-legacy",
            ),
        )
        val api = ShotApi(tasks, runs)
        val machines = listOf(Machine("server", name = labels.serverName))
        var dark by mutableStateOf(false)
        var page by mutableStateOf<String?>(null)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Box(
                    Modifier
                        .testTag("shot")
                        .width(360.dp)
                        .height(1450.dp)
                        .background(PersonaTheme.palette.background),
                ) {
                    key(page) {
                        val scope = rememberCoroutineScope()
                        val say = rememberProactiveText()
                        val store = remember { ProactiveStore(api, scope, say) }
                        ProactiveScreen(
                            store = store,
                            onBack = {},
                            onOpenConversation = {},
                            machines = machines,
                            initialPage = page,
                        )
                    }
                }
            }
        }
        fun snap(name: String) {
            rule.waitForIdle()
            val bmp = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
            File(out(), "b2-23-$lang-$name.png").outputStream().use {
                bmp.compress(Bitmap.CompressFormat.PNG, 100, it)
            }
        }
        for ((target, tag) in listOf(null to "overview", "runs" to "runs")) {
            page = target
            for (d in listOf(false, true)) {
                dark = d
                snap("$tag-${if (d) "dark" else "light"}")
            }
        }
    }
}
