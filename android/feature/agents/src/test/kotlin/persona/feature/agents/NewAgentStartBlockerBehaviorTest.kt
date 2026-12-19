package persona.feature.agents

import androidx.activity.ComponentActivity
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextInput
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AgentCreationService
import persona.core.contracts.api.AgentDirectories
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.AgentStartRequest
import persona.core.contracts.api.AgentStartResult
import persona.core.contracts.api.AssistantLaunchers
import persona.core.contracts.api.ChatComposerService
import persona.core.contracts.api.ComposerDelivery
import persona.core.contracts.api.DraftUploadState
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.ModelPurposeDetail
import persona.core.contracts.api.OrchestratorConfig
import persona.core.contracts.api.OrchestratorSpec
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.PickerTier
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.feature.chat.ComposerAttachment
import java.io.File

/**
 * End-to-end UI and ViewModel behavior tests for Android New Agent start blockers (#21341, follow-up to #21299).
 * Written against the existing screen surface so it compiles before the fix and fails on the missing footer reasons,
 * invalid-directory gating, and field locating behavior.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h560dp-xhdpi")
class NewAgentStartBlockerBehaviorTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val defaultMachine = Machine("box", "Workstation", online = true, home = "/home/example")

    private class MemoryStore(var saved: AgentDefaults = AgentDefaults("/code/app", "claude")) : AgentCreationStore {
        var operation: AgentStartOperation? = null
        override suspend fun lastMachine(scope: String) = "box"
        override suspend fun defaults(scope: String, machine: String) = saved
        override suspend fun saveDefaults(scope: String, machine: String, defaults: AgentDefaults) { saved = defaults }
        override suspend fun pending(scope: String) = operation
        override suspend fun pending(scope: String, value: AgentStartOperation?) { operation = value }
    }

    private class FakeComposer : ChatComposerService {
        override val deliveries = MutableStateFlow<Map<String, ComposerDelivery>>(emptyMap())
        var waitForUpload: CompletableDeferred<Unit>? = null
        var failUpload = false
        override suspend fun upload(session: SessionKey, name: String, file: File): String {
            waitForUpload?.await()
            if (failUpload) error("Upload failed")
            return "/tmp/uploads/$name"
        }
        override suspend fun interrupt(session: SessionKey) = Unit
        override suspend fun retryRefused(clientMessageId: String, clearDraft: Boolean): ComposerDelivery = error("unused")
    }

    private class FakeSender : MessageSender {
        override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
        override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
    }

    private class FakeService(
        private val launchers: List<AgentLauncher> = listOf(
            AgentLauncher("claude", agentType = "claude"),
            AgentLauncher("codex", agentType = "codex", promptOptional = false),
            AgentLauncher("agy-work", agentType = "agy"),
        ),
        private val tiers: List<PickerTier> = listOf(
            PickerTier(name = "review", launcher = "claude", model = "claude-4", effort = "high"),
        ),
        private val modelGate: CompletableDeferred<Unit>? = null,
    ) : AgentCreationService {
        override val scope = "hub/pairing"
        var starts = 0
        override suspend fun launchers(machineId: String) = launchers
        override suspend fun launcherList(machineId: String) = AssistantLaunchers(launchers, tiers = tiers)
        override suspend fun directories(machineId: String, path: String) = AgentDirectories(path.ifEmpty { "/code/app" })
        override suspend fun start(request: AgentStartRequest, operationId: String): AgentStartResult {
            starts++
            return AgentStartResult.Created(Session(machineId = request.machineId, sessionId = "s-$starts", cwd = request.cwd))
        }
        override suspend fun operation(operationId: String) = AgentStartResult.Unknown
        override suspend fun newAgentModel(): ModelPurposeDetail? = null
        override suspend fun launcherModels(machineId: String, launcher: String, refresh: Boolean): LauncherModels? {
            if (launcher == "claude") modelGate?.await()
            return when (launcher) {
                "agy-work" -> LauncherModels(
                    agent = "agy",
                    models = listOf(
                        AgentModel(id = "gemini-4-neon", name = "Gemini 4 Neon", isDefault = true),
                        AgentModel(
                            id = "gemini-pro-orchestrator",
                            name = "Gemini Pro Orchestrator",
                            orchestrator = OrchestratorSpec(defaultPlanner = "gemini-4-neon", defaultExecutor = "claude-4"),
                        ),
                        AgentModel(id = "claude-4", name = "Claude 4"),
                    ),
                )
                else -> LauncherModels(
                    agent = "claude",
                    models = listOf(AgentModel(id = "claude-4", name = "Claude 4", isDefault = true, efforts = listOf("low", "high"))),
                )
            }
        }
    }

    private fun showPage(
        service: FakeService = FakeService(),
        store: MemoryStore = MemoryStore(),
        machinesFlow: MutableStateFlow<List<Machine>> = MutableStateFlow(listOf(defaultMachine)),
        onlineState: () -> Boolean = { true },
        composer: FakeComposer? = null,
    ): NewAgentViewModel {
        val uploads = composer?.let { c ->
            NewAgentUploads(
                service = { c },
                upload = { svc, session, attachment, onStaged ->
                    onStaged(attachment.size ?: 0)
                    svc.upload(session, attachment.name, File(attachment.name))
                },
                errorText = { _, e -> e.message ?: "Upload failed" },
            )
        }
        val model = NewAgentViewModel(
            service = service,
            store = store,
            machines = machinesFlow,
            sender = if (uploads != null) FakeSender() else null,
            uploads = uploads,
        )
        rule.setContent {
            val currentMachines by machinesFlow.collectAsStateWithLifecycle()
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                NewAgentPage(model, currentMachines, online = onlineState(), onBack = {})
            }
        }
        rule.waitUntil(10_000) { model.state.value.initialized && !model.state.value.loading }
        rule.waitForIdle()
        return model
    }

    @Test
    fun requiredFirstMessageShowsUnifiedFooterBlockerAndTapLocatesPrompt() {
        val model = showPage()
        try {
            // Ready initially: no blocker, Start enabled.
            assertTrue(rule.onAllNodesWithTag("newAgent.startBlocker").fetchSemanticsNodes().isEmpty())
            rule.onNodeWithText(rule.activity.getString(R.string.agents_new_start)).assertIsEnabled()

            // Switch to older Codex requiring a first message (prompt is off-screen on h560dp).
            rule.runOnIdle { model.selection(model.state.value.selection.copy(launcher = "codex")) }
            rule.waitForIdle()

            rule.onNodeWithText(rule.activity.getString(R.string.agents_new_start)).assertIsNotEnabled()
            rule.onNodeWithTag("newAgent.startBlocker").assertIsDisplayed()

            // Tapping the footer blocker scrolls directly to the required First message field.
            rule.onNodeWithTag("newAgent.startBlocker").performClick()
            rule.waitForIdle()
            rule.onNodeWithText(rule.activity.getString(R.string.agents_new_first_message_codex)).assertIsDisplayed()

            // Typing a message clears the blocker and re-enables Start.
            rule.runOnIdle { model.prompt("Check tests") }
            rule.waitForIdle()
            assertTrue(rule.onAllNodesWithTag("newAgent.startBlocker").fetchSemanticsNodes().isEmpty())
            rule.onNodeWithText(rule.activity.getString(R.string.agents_new_start)).assertIsEnabled()
        } finally {
            model.viewModelScope.cancel()
        }
    }

    @Test
    fun orchestratorValidationErrorShowsFooterBlockerAndAutoLocatesField() {
        val model = showPage()
        try {
            rule.runOnIdle { model.selection(model.state.value.selection.copy(launcher = "agy-work")) }
            rule.waitUntil(10_000) { model.state.value.modelList != null && !model.state.value.models.loading }
            rule.runOnIdle {
                model.pickModel("gemini-pro-orchestrator")
                model.orchestrator(OrchestratorConfig(planner = "gemini-pro-orchestrator"))
            }
            rule.waitForIdle()

            rule.onNodeWithText(rule.activity.getString(R.string.agents_new_start)).assertIsNotEnabled()
            rule.onNodeWithTag("newAgent.startBlocker").assertIsDisplayed()
            // Off-screen Orchestrator field is revealed with its custom role input and error status visible.
            rule.onNodeWithTag("newAgent.orch.planner.custom").assertIsDisplayed()
            rule.onNodeWithTag("newAgent.orch.planner.error").assertIsDisplayed()
        } finally {
            model.viewModelScope.cancel()
        }
    }

    @Test
    fun clearedAndInvalidDirectoryBlockStartShowFooterBlockerAndAutoLocateDirectory() {
        val service = FakeService()
        val model = showPage(service = service)
        try {
            // Scroll away from Directory down to the Prompt at the bottom.
            rule.onNode(hasScrollToNodeAction()).performScrollToNode(
                hasText(rule.activity.getString(R.string.agents_new_first_message)),
            )
            rule.waitForIdle()

            // Clear directory: Start disabled, footer explains why, and Directory scrolls back into view.
            rule.runOnIdle { model.selection(model.state.value.selection.copy(cwd = "")) }
            rule.waitForIdle()
            rule.onNodeWithText(rule.activity.getString(R.string.agents_new_start)).assertIsNotEnabled()
            rule.onNodeWithTag("newAgent.startBlocker").assertIsDisplayed()
            rule.onNodeWithText(rule.activity.getString(R.string.agents_new_choose_directory)).assertIsDisplayed()

            // Relative/invalid directory: also rejected by startable + submit and explained in the footer.
            rule.runOnIdle { model.selection(model.state.value.selection.copy(cwd = "relative/folder")) }
            rule.waitForIdle()
            assertFalse(startable(model.state.value, listOf(defaultMachine)))
            rule.onNodeWithText(rule.activity.getString(R.string.agents_new_start)).assertIsNotEnabled()
            rule.onNodeWithTag("newAgent.startBlocker").assertIsDisplayed()
            rule.runOnIdle { model.submit() }
            rule.waitForIdle()
            assertEquals(0, service.starts)
        } finally {
            model.viewModelScope.cancel()
        }
    }

    @Test
    fun offlineHubOfflineMachineMissingLauncherPresetLoadingAndAttachmentsShowFooterBlocker() {
        var online by mutableStateOf(true)
        val machinesFlow = MutableStateFlow(listOf(defaultMachine))
        val composer = FakeComposer()
        val modelGate = CompletableDeferred<Unit>()
        val model = showPage(
            service = FakeService(modelGate = modelGate),
            machinesFlow = machinesFlow,
            onlineState = { online },
            composer = composer,
        )
        try {
            // 1. Preset waiting for model list.
            rule.runOnIdle { model.pickTier(model.state.value.tiers.first()) }
            rule.waitForIdle()
            rule.onNodeWithText(rule.activity.getString(R.string.agents_new_start)).assertIsNotEnabled()
            rule.onNodeWithTag("newAgent.startBlocker").assertIsDisplayed()
            rule.onNodeWithTag("newAgent.presetLoading").assertExists()

            modelGate.complete(Unit)
            rule.waitUntil(10_000) { !model.state.value.models.loading }
            rule.waitForIdle()

            // 2. Missing launcher.
            rule.runOnIdle { model.selection(model.state.value.selection.copy(launcher = "")) }
            rule.waitForIdle()
            rule.onNodeWithText(rule.activity.getString(R.string.agents_new_start)).assertIsNotEnabled()
            rule.onNodeWithTag("newAgent.startBlocker").assertIsDisplayed()

            // Restore launcher.
            rule.runOnIdle { model.selection(model.state.value.selection.copy(launcher = "claude")) }
            rule.waitForIdle()

            // 3. Attachment failed upload.
            composer.failUpload = true
            rule.runOnIdle {
                model.attach(listOf(ComposerAttachment("f1", "report.log", "content://docs/report.log", image = false, size = 128)))
            }
            rule.waitUntil(10_000) {
                model.state.value.attachments.firstOrNull()?.uploadState == DraftUploadState.Failed
            }
            rule.waitForIdle()
            rule.onNodeWithText(rule.activity.getString(R.string.agents_new_start)).assertIsNotEnabled()
            rule.onNodeWithTag("newAgent.startBlocker").assertIsDisplayed()
            rule.onNodeWithTag("newAgent.attachHold").assertExists()
            rule.runOnIdle { model.removeAttachment("f1") }
            rule.waitForIdle()

            // 4. Selected machine offline.
            rule.runOnIdle { machinesFlow.value = listOf(defaultMachine.copy(online = false)) }
            rule.waitForIdle()
            rule.onNodeWithText(rule.activity.getString(R.string.agents_new_start)).assertIsNotEnabled()
            rule.onNodeWithTag("newAgent.startBlocker").assertIsDisplayed()
            rule.runOnIdle { machinesFlow.value = listOf(defaultMachine) }
            rule.waitForIdle()

            // 5. Hub offline.
            rule.runOnIdle { online = false }
            rule.waitForIdle()
            rule.onNodeWithText(rule.activity.getString(R.string.agents_new_start)).assertIsNotEnabled()
            rule.onNodeWithTag("newAgent.startBlocker").assertIsDisplayed()
        } finally {
            modelGate.complete(Unit)
            model.viewModelScope.cancel()
        }
    }

    @Test
    fun newAgentDialogShowsUnifiedFooterBlockerAndLocatesHiddenLauncherAndPrompt() {
        val machinesFlow = MutableStateFlow(listOf(defaultMachine))
        val model = NewAgentViewModel(FakeService(), MemoryStore(), machinesFlow)
        rule.setContent {
            val currentMachines by machinesFlow.collectAsStateWithLifecycle()
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                NewAgentDialog(model, currentMachines, online = true, onDismiss = {})
            }
        }
        try {
            rule.waitUntil(10_000) { model.state.value.initialized && !model.state.value.loading }
            rule.waitForIdle()

            // Switch to older Codex requiring a first message inside NewAgentDialog sheet.
            rule.runOnIdle { model.selection(model.state.value.selection.copy(launcher = "codex")) }
            rule.waitForIdle()
            rule.onNodeWithTag("newAgent.startBlocker").assertIsDisplayed()
            rule.onNodeWithTag("newAgent.startBlocker").performClick()
            rule.waitForIdle()
            rule.onNodeWithText(rule.activity.getString(R.string.agents_new_first_message_codex)).assertIsDisplayed()

            // Filter launchers to hide all options, then clear launcher: locating clears the hiding filter.
            rule.onNode(hasScrollToNodeAction()).performScrollToNode(
                hasText(rule.activity.getString(R.string.agents_new_search_launcher)),
            )
            rule.onNodeWithText(rule.activity.getString(R.string.agents_new_search_launcher)).performTextInput("zzzz-none")
            rule.waitForIdle()
            rule.runOnIdle { model.selection(model.state.value.selection.copy(launcher = "")) }
            rule.waitForIdle()
            rule.onNodeWithTag("newAgent.startBlocker").assertIsDisplayed()
            rule.onNodeWithText("Claude Code").assertIsDisplayed()
        } finally {
            model.viewModelScope.cancel()
        }
    }

    @Test
    fun emptyDirsResponseFallsBackToMachineHomeSoStartIsReadyOutOfTheBox() {
        val emptyDirsService = object : AgentCreationService {
            override val scope = "hub/pairing"
            override suspend fun launchers(machineId: String) = listOf(AgentLauncher("claude", agentType = "claude"))
            override suspend fun directories(machineId: String, path: String) = AgentDirectories("")
            override suspend fun start(request: AgentStartRequest, operationId: String) = AgentStartResult.Unknown
            override suspend fun operation(operationId: String) = AgentStartResult.Unknown
        }
        val model = NewAgentViewModel(
            emptyDirsService,
            MemoryStore(saved = AgentDefaults()),
            MutableStateFlow(listOf(defaultMachine)),
        )
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                NewAgentPage(model, listOf(defaultMachine), online = true, onBack = {})
            }
        }
        try {
            rule.waitUntil(10_000) { model.state.value.initialized && !model.state.value.loading }
            rule.waitForIdle()
            assertEquals("/home/example", model.state.value.selection.cwd)
            assertTrue(rule.onAllNodesWithTag("newAgent.startBlocker").fetchSemanticsNodes().isEmpty())
            rule.onNodeWithText(rule.activity.getString(R.string.agents_new_start)).assertIsEnabled()
        } finally {
            model.viewModelScope.cancel()
        }
    }
}
