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
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToIndex
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextReplacement
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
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
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.AssistantLaunchers
import persona.core.contracts.api.LauncherDefault
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.ModelEffortOption
import persona.core.contracts.api.Run
import persona.core.contracts.api.ScheduledTask
import persona.core.contracts.api.TaskExecution
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h1200dp-xhdpi")
class TaskExecutionEditorTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private class FakeExecutionApi(initial: List<ScheduledTask>) : ProactiveApi {
        var table: List<ScheduledTask> = initial
        val writes = mutableListOf<ScheduledTask>()
        val launcherCalls = mutableListOf<Pair<String, Boolean>>()
        val modelCalls = mutableListOf<Triple<String, String, Boolean>>()

        var launchersByMachine: Map<String, AssistantLaunchers> = mapOf(
            "box" to AssistantLaunchers(
                launchers = listOf(
                    AgentLauncher(name = "claude", displayName = "Claude Code", agentType = "claude"),
                    AgentLauncher(name = "codex", displayName = "Codex", agentType = "codex"),
                    AgentLauncher(name = "plain", displayName = "Plain CLI", agentType = "custom"),
                ),
                default = LauncherDefault(provider = "claude", model = "claude-sonnet-4-5", effort = "high"),
            ),
            "studio" to AssistantLaunchers(
                launchers = listOf(
                    AgentLauncher(name = "claude", displayName = "Claude Code", agentType = "claude"),
                    AgentLauncher(name = "codex", displayName = "Codex", agentType = "codex"),
                    AgentLauncher(name = "plain", displayName = "Plain CLI", agentType = "custom"),
                ),
                default = LauncherDefault(provider = "claude", model = "claude-sonnet-4-5", effort = "high"),
            ),
        )
        var modelsByLauncher: Map<Pair<String, String>, LauncherModels> = mapOf(
            ("box" to "claude") to LauncherModels(
                agent = "claude",
                models = listOf(
                    AgentModel(id = "default", name = "Default", isDefault = true, resolved = "claude-sonnet-4-5", efforts = listOf("low", "medium", "high", "max"), defaultEffort = "high"),
                    AgentModel(id = "claude-opus-4-6", name = "Claude Opus 4.6", efforts = listOf("low", "medium", "high", "max"), defaultEffort = "high"),
                ),
            ),
            ("studio" to "codex") to LauncherModels(
                agent = "codex",
                models = listOf(
                    AgentModel(id = "default", name = "Default", isDefault = true, resolved = "gpt-5.3-codex", effortOptions = listOf(ModelEffortOption("low"), ModelEffortOption("high")), defaultEffort = "high"),
                    AgentModel(id = "gpt-5.4", name = "GPT-5.4", effortOptions = listOf(ModelEffortOption("low"), ModelEffortOption("high"), ModelEffortOption("xhigh")), defaultEffort = "high"),
                    AgentModel(id = "gpt-5-mini", name = "GPT-5 Mini", effortOptions = emptyList()),
                ),
            ),
            ("box" to "codex") to LauncherModels(
                agent = "codex",
                models = listOf(
                    AgentModel(id = "default", name = "Default", isDefault = true, resolved = "gpt-5.3-codex", effortOptions = listOf(ModelEffortOption("low"), ModelEffortOption("high")), defaultEffort = "high"),
                    AgentModel(id = "gpt-5.4", name = "GPT-5.4", effortOptions = listOf(ModelEffortOption("low"), ModelEffortOption("high")), defaultEffort = "high"),
                    AgentModel(id = "gpt-5-mini", name = "GPT-5 Mini", effortOptions = emptyList()),
                ),
            ),
            ("box" to "plain") to LauncherModels(
                agent = "custom",
                effortRule = "none",
                models = listOf(AgentModel(id = "plain-v1", name = "Plain v1", isDefault = true)),
            ),
        )

        override suspend fun tasks(): List<ScheduledTask> = table
        override suspend fun saveTask(task: ScheduledTask): ScheduledTask {
            writes += task
            val previous = table.firstOrNull { it.id == task.id }
            val merged = task.copy(
                id = task.id.ifBlank { "task_new" },
                executionMachineId = task.executionMachineId?.ifEmpty { null } ?: if (task.executionMachineId == null) previous?.executionMachineId else null,
                launcher = task.launcher?.ifEmpty { null } ?: if (task.launcher == null) previous?.launcher else null,
                model = task.model?.ifEmpty { null } ?: if (task.model == null) previous?.model else null,
                effort = task.effort?.ifEmpty { null } ?: if (task.effort == null) previous?.effort else null,
                cwd = task.cwd?.ifEmpty { null } ?: if (task.cwd == null) previous?.cwd else null,
                modelRevision = (previous?.modelRevision ?: 0L) + if (task.modelRevision != null) 1L else 0L,
            )
            table = if (previous == null) table + merged else table.map { if (it.id == merged.id) merged else it }
            return merged
        }
        override suspend fun deleteTask(id: String) { table = table.filterNot { it.id == id } }
        override suspend fun runTask(id: String) = SessionKey("box", "run-$id")
        override suspend fun freshTask(id: String) = table.first { it.id == id }
        override suspend fun runs(): List<Run> = emptyList()
        override suspend fun assistantMachine(): String = "box"
        override suspend fun taskLaunchers(machineId: String, refresh: Boolean): AssistantLaunchers {
            launcherCalls += machineId to refresh
            return launchersByMachine[machineId] ?: AssistantLaunchers()
        }
        override suspend fun launcherModels(machineId: String, launcher: String, refresh: Boolean): LauncherModels? {
            modelCalls += Triple(machineId, launcher, refresh)
            return modelsByLauncher[machineId to launcher]
        }
    }

    private val testMachines = listOf(
        Machine(id = "box", name = "Home Server", online = true),
        Machine(id = "studio", name = "Mac Studio", online = true),
        Machine(id = "laptop", name = "Travel Laptop", online = false),
    )

    @Test fun sparsePatchAndClearSemanticsMatchServerProtocol() {
        val existing = ScheduledTask(
            id = "t1", title = "Audit", prompt = "Check logs", repeats = ScheduledTask.DAILY, time = "09:00", enabled = true,
            executionMachineId = "studio", launcher = "codex", model = "gpt-5.4", effort = "high", cwd = "/work/app", modelRevision = 3L,
        )
        val opened = existing.draft()

        // Unrelated title edit omits every execution field and model_revision.
        val titleOnly = existing.patched(opened, opened.copy(title = "Daily Audit"))
        val titleJson = titleOnly.editable()
        for (key in listOf("execution_machine_id", "launcher", "model", "effort", "cwd", "model_revision")) {
            assertFalse("$key must be omitted on unrelated edit", titleJson.containsKey(key))
        }

        // Editing only model sends only model + model_revision.
        val modelOnly = existing.patched(opened, opened.copy(model = "gpt-5-mini"))
        val modelJson = modelOnly.editable()
        assertEquals("gpt-5-mini", modelJson["model"]?.toString()?.trim('"'))
        assertEquals("3", modelJson["model_revision"]?.toString())
        for (key in listOf("execution_machine_id", "launcher", "effort", "cwd")) {
            assertFalse("$key must be omitted when unchanged", modelJson.containsKey(key))
        }

        // Restoring defaults sends explicit "" for all 5 previously set overrides + model_revision.
        val cleared = existing.patched(opened, opened.clearExecution())
        val clearJson = cleared.editable()
        for (key in listOf("execution_machine_id", "launcher", "model", "effort", "cwd")) {
            assertEquals("", clearJson[key]?.toString()?.trim('"'))
        }
        assertEquals("3", clearJson["model_revision"]?.toString())
    }

    @Test fun effortCapabilitiesAndOwnChatValidationFollowWebAndServerRules() {
        val codexLauncher = AgentLauncher(name = "codex", displayName = "Codex", agentType = "codex")
        val codexModels = LauncherModels(
            agent = "codex",
            models = listOf(
                AgentModel(id = "gpt-5.4", name = "GPT-5.4", effortOptions = listOf(ModelEffortOption("low"), ModelEffortOption("xhigh"))),
                AgentModel(id = "gpt-5-mini", name = "GPT-5 Mini", effortOptions = emptyList()),
            ),
        )
        assertEquals(listOf("low", "xhigh"), taskEffortChoices(codexModels, "gpt-5.4", "", "codex", codexLauncher))
        assertEquals(emptyList<String>(), taskEffortChoices(codexModels, "gpt-5-mini", "", "codex", codexLauncher))
        assertEquals(emptyList<String>(), taskEffortChoices(LauncherModels(agent = "custom", effortRule = "none"), "", "", "custom", null))

        val picked = applyModelPick(
            TaskDraft(title = "A", prompt = "B", launcher = "codex", model = "gpt-5.4", effort = "xhigh"),
            "gpt-5-mini", codexModels, "", "codex", codexLauncher,
        )
        assertEquals("gpt-5-mini", picked.model)
        assertEquals("", picked.effort)

        val switchedLauncher = applyLauncherPick(
            TaskDraft(title = "A", prompt = "B", launcher = "codex", model = "gpt-5.4", effort = "high"),
            "claude",
        )
        assertEquals("claude", switchedLauncher.launcher)
        assertEquals("", switchedLauncher.model)
        assertEquals("", switchedLauncher.effort)

        // Source-chat compatibility: setting any override while continuing original chat is blocked; legacy inert launcher stays allowed.
        val legacyBase = TaskDraft(title = "A", prompt = "B", continues = true, launcher = "claude", effort = "high")
        assertFalse(taskExecutionNeedsOwnChat(legacyBase.copy(title = "Renamed"), legacyBase))
        assertTrue(taskExecutionNeedsOwnChat(legacyBase.copy(executionMachineId = "studio"), legacyBase))
        assertTrue(taskExecutionNeedsOwnChat(legacyBase.copy(cwd = "/work"), legacyBase))
        assertTrue(taskExecutionNeedsOwnChat(legacyBase.copy(effort = "low"), legacyBase))
        assertFalse(taskExecutionNeedsOwnChat(legacyBase.copy(executionMachineId = "studio", continues = false), legacyBase))
        assertFalse(taskExecutionNeedsOwnChat(legacyBase.clearExecution(), legacyBase))
    }

    @Test fun olderHubWithoutTaskExecutionKeepsSettingsModelsFallback() {
        val task = ScheduledTask(id = "t1", title = "Morning", prompt = "Summarize", repeats = ScheduledTask.DAILY, time = "09:00", enabled = true)
        val api = FakeExecutionApi(listOf(task))
        var jumpedPurpose: String? = null
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalHubFeatures provides emptySet()) {
                    val scope = rememberCoroutineScope()
                    val say = rememberProactiveText()
                    val store = remember { ProactiveStore(api, scope, say) }
                    ProactiveScreen(
                        store, onBack = {}, onOpenConversation = {}, machines = testMachines,
                        initialPage = "routine:t1", onModelConfiguration = { jumpedPurpose = it },
                    )
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("task-execution-toggle").assertDoesNotExist()
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-execution-toggle").not())
        rule.onNodeWithText("Task model").assertExists().performClick()
        assertEquals("task.t1", jumpedPurpose)
    }

    @Test fun taskExecutionFeatureConfiguresOverridesHidesUnsupportedEffortAndRestoresDefaults() {
        val task = ScheduledTask(
            id = "t1", title = "Daily audit", prompt = "Check repo status", repeats = ScheduledTask.DAILY, time = "09:00",
            enabled = true, modelRevision = 2L,
        )
        val api = FakeExecutionApi(listOf(task))
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalHubFeatures provides setOf(ScheduledTask.EXECUTION_FEATURE)) {
                    val scope = rememberCoroutineScope()
                    val say = rememberProactiveText()
                    val store = remember { ProactiveStore(api, scope, say) }
                    ProactiveScreen(
                        store, onBack = {}, onOpenConversation = {}, machines = testMachines,
                        initialPage = "routine:t1", onModelConfiguration = {},
                    )
                }
            }
        }
        rule.waitForIdle()
        // Legacy Settings › Models jump row is hidden when task_execution is active.
        rule.onNodeWithText("Task model").assertDoesNotExist()
        // Collapsed header shows inherited summary; fields stay hidden until expanded.
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-execution-toggle"))
        rule.onNodeWithTag("task-execution-toggle").assertIsDisplayed().performClick()
        rule.waitForIdle()

        // Effort row is visible for Claude default, hidden when switching to Plain CLI (effortRule = none).
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-execution-effort"))
        rule.onNodeWithTag("task-execution-effort").assertIsDisplayed()

        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-execution-launcher"))
        rule.onNodeWithTag("task-execution-launcher").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Plain CLI").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("task-execution-effort").assertDoesNotExist()

        // Pick Mac Studio + Codex + GPT-5.4 + Very high effort + working directory /work/project.
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-execution-machine"))
        rule.onNodeWithTag("task-execution-machine").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Mac Studio").performClick()
        rule.waitForIdle()

        rule.onNodeWithTag("task-execution-launcher").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Codex").performClick()
        rule.waitForIdle()

        rule.onNodeWithTag("task-execution-model").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("GPT-5.4").performClick()
        rule.waitForIdle()

        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-execution-effort"))
        rule.onNodeWithTag("task-execution-effort").assertIsDisplayed().performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Very high").performClick()
        rule.waitForIdle()

        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-execution-cwd"))
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("task-execution-cwd"))).performTextReplacement("/work/project")
        rule.waitForIdle()

        rule.onNodeWithText("Save").assertIsEnabled().performClick()
        rule.waitForIdle()

        val saved = api.writes.single()
        val payload = saved.editable()
        assertEquals("studio", payload["execution_machine_id"]?.toString()?.trim('"'))
        assertEquals("codex", payload["launcher"]?.toString()?.trim('"'))
        assertEquals("gpt-5.4", payload["model"]?.toString()?.trim('"'))
        assertEquals("xhigh", payload["effort"]?.toString()?.trim('"'))
        assertEquals("/work/project", payload["cwd"]?.toString()?.trim('"'))
        assertEquals("2", payload["model_revision"]?.toString())

        // Reopen the saved task, tap Restore defaults, and verify explicit "" clear payload.
        rule.onNodeWithText("Daily audit").performClick()
        rule.waitForIdle()
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-execution-toggle"))
        rule.onNodeWithTag("task-execution-toggle").performClick()
        rule.waitForIdle()
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-execution-restore"))
        rule.onNodeWithTag("task-execution-restore").assertIsDisplayed().performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Save").assertIsEnabled().performClick()
        rule.waitForIdle()

        val clearedPayload = api.writes.last().editable()
        for (key in listOf("execution_machine_id", "launcher", "model", "effort", "cwd")) {
            assertEquals("", clearedPayload[key]?.toString()?.trim('"'))
        }
        assertEquals("3", clearedPayload["model_revision"]?.toString())
    }

    @Test fun continuingOriginalChatBlocksExecutionOverridesUntilCleared() {
        val task = ScheduledTask(
            id = "origin1", title = "Follow up", prompt = "Check status", repeats = ScheduledTask.DAILY, time = "09:00",
            enabled = true, machineId = "box", sessionId = "chat-origin",
        )
        val api = FakeExecutionApi(listOf(task))
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalHubFeatures provides setOf(ScheduledTask.EXECUTION_FEATURE)) {
                    val scope = rememberCoroutineScope()
                    val say = rememberProactiveText()
                    val store = remember { ProactiveStore(api, scope, say) }
                    ProactiveScreen(store, onBack = {}, onOpenConversation = {}, machines = testMachines, initialPage = "routine:origin1")
                }
            }
        }
        rule.waitForIdle()
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-execution-toggle"))
        rule.onNodeWithTag("task-execution-toggle").performClick()
        rule.waitForIdle()
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-execution-machine"))
        rule.onNodeWithTag("task-execution-machine").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Mac Studio").performClick()
        rule.waitForIdle()

        assertTrue(rule.onAllNodesWithText("Turn off", substring = true).fetchSemanticsNodes().isNotEmpty())
        rule.onNodeWithText("Save").assertIsNotEnabled()
        assertTrue(api.writes.isEmpty())

        // Restore defaults -> Save disappears (clean again) and error clears.
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-execution-restore"))
        rule.onNodeWithTag("task-execution-restore").performClick()
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithText("Turn off", substring = true).fetchSemanticsNodes().isEmpty())
    }

    @Test fun narrow360dpLightAndDarkExecutionShotsRenderCleanly() {
        val outDir = File(System.getProperty("persona.shots") ?: "build/task-execution-shots").also { it.mkdirs() }
        val defaultTask = ScheduledTask(
            id = "defaults", title = "Morning briefing", prompt = "Summarize overnight updates and meetings.",
            repeats = ScheduledTask.DAILY, time = "09:00", weekdays = listOf(1, 2, 3, 4, 5), enabled = true,
            execution = TaskExecution(machineId = "box", launcher = "claude", agent = "claude", model = "claude-sonnet-4-5", effort = "high"),
        )
        val configuredTask = ScheduledTask(
            id = "configured", title = "Nightly repo audit", prompt = "Inspect recent commits and open PRs.",
            repeats = ScheduledTask.DAILY, time = "22:00", weekdays = listOf(1, 2, 3, 4, 5), enabled = true,
            executionMachineId = "studio", launcher = "codex", model = "gpt-5.4", effort = "xhigh", cwd = "/work/persona-app",
            modelRevision = 2L,
            execution = TaskExecution(machineId = "studio", launcher = "codex", agent = "codex", model = "gpt-5.4", effort = "xhigh", cwd = "/work/persona-app"),
        )
        val api = FakeExecutionApi(listOf(defaultTask, configuredTask))
        var dark by mutableStateOf(false)
        var page by mutableStateOf("routine:defaults")

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalHubFeatures provides setOf(ScheduledTask.EXECUTION_FEATURE)) {
                    Box(Modifier.testTag("shot").width(360.dp).height(1100.dp).background(PersonaTheme.palette.background)) {
                        androidx.compose.runtime.key(page) {
                            val scope = rememberCoroutineScope()
                            val say = rememberProactiveText()
                            val store = remember { ProactiveStore(api, scope, say) }
                            ProactiveScreen(store, onBack = {}, onOpenConversation = {}, machines = testMachines, initialPage = page)
                        }
                    }
                }
            }
        }

        fun capture(name: String) {
            rule.waitForIdle()
            val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
            File(outDir, "task-execution-360dp-$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        }

        fun assertNoHorizontalClip(vararg tags: String) {
            val pageBounds = rule.onNodeWithTag("shot").getUnclippedBoundsInRoot()
            for (tag in tags) {
                rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag(tag))
                rule.waitForIdle()
                val node = rule.onNodeWithTag(tag)
                assertTrue("$tag clips right edge at 360dp", node.getUnclippedBoundsInRoot().right <= pageBounds.right)
            }
        }

        // 1. Collapsed default state (Light + Dark)
        rule.waitForIdle()
        assertNoHorizontalClip("task-execution-toggle")
        for (isDark in listOf(false, true)) {
            dark = isDark
            capture("collapsed-${if (isDark) "dark" else "light"}")
        }

        // 2. Expanded default state (Light + Dark)
        dark = false
        rule.onNodeWithTag("task-execution-toggle").performClick()
        rule.waitForIdle()
        assertNoHorizontalClip("task-execution-machine", "task-execution-launcher", "task-execution-model", "task-execution-effort", "task-execution-cwd")
        // Scroll to cwd so the full expanded execution block sits cleanly in frame.
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-execution-cwd"))
        rule.waitForIdle()
        for (isDark in listOf(false, true)) {
            dark = isDark
            capture("expanded-default-${if (isDark) "dark" else "light"}")
        }

        // 3. Expanded configured state (Light + Dark)
        dark = false
        page = "routine:configured"
        rule.waitForIdle()
        rule.onAllNodes(hasScrollAction())[0].performScrollToNode(hasTestTag("task-execution-toggle"))
        rule.onNodeWithTag("task-execution-toggle").performClick()
        rule.waitForIdle()
        assertNoHorizontalClip("task-execution-machine", "task-execution-launcher", "task-execution-model", "task-execution-effort", "task-execution-restore", "task-execution-cwd")
        // Put the Execution header right at the top so every configured row, Restore defaults, and cwd stay in frame.
        rule.onAllNodes(hasScrollAction())[0].performScrollToIndex(4)
        rule.waitForIdle()
        for (isDark in listOf(false, true)) {
            dark = isDark
            capture("expanded-configured-${if (isDark) "dark" else "light"}")
        }
    }
}
