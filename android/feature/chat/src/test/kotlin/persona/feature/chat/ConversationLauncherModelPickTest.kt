package persona.feature.chat

import androidx.activity.ComponentActivity
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.ModelPick
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.ChannelCatalogView
import persona.core.contracts.api.ChannelConfig
import persona.core.contracts.api.ChannelModel
import persona.core.contracts.api.ChannelSupply
import persona.core.contracts.api.CombinationVerdict
import persona.core.contracts.api.ExecutionCatalog
import persona.core.contracts.api.ExecutionChannelDelete
import persona.core.contracts.api.ExecutionChannelMutation
import persona.core.contracts.api.ExecutionChannelRollback
import persona.core.contracts.api.ExecutionConfig
import persona.core.contracts.api.ExecutionSpec
import persona.core.contracts.api.LauncherAlias
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.MachineReadiness
import persona.core.contracts.api.RuntimeCapability
import persona.core.contracts.api.ScheduledTask
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.PersonaTheme
import persona.core.domain.models.PersonaModelPanel

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class ConversationLauncherModelPickTest {
    @get:Rule
    val rule = createAndroidComposeRule<ComponentActivity>()

    @Test
    fun pureResolutionTruthfullyHandlesServerModelPickAndUnlistedModels() {
        val lockedSession = Session(
            machineId = "box",
            sessionId = "side-1",
            launcher = "claude",
            rev = 3L,
            modelPick = ModelPick(launcher = "codex-gw", model = "custom-locked-id"),
        )
        val state = resolveConversationLauncherState(
            session = lockedSession,
            synced = true,
            drawn = null,
            isMain = false,
            configuredLauncher = "claude",
            sessionLauncher = "claude",
            pagePickedLauncher = null,
            pagePickedModel = null,
            open = false,
        )
        assertTrue(state.overridden)
        assertTrue(state.showChip)
        assertEquals("codex-gw", state.effectiveLauncher)
        assertEquals("custom-locked-id", state.activeModel)
        assertEquals(
            "Custom Locked Id",
            conversationLauncherChipModelText(state.activeModel, emptyList(), synced = true, fallbackSelected = "Selected"),
        )

        val unpickedNonMain = resolveConversationLauncherState(
            session = lockedSession.copy(modelPick = null),
            synced = true,
            drawn = null,
            isMain = false,
            configuredLauncher = "claude",
            sessionLauncher = "claude",
            pagePickedLauncher = null,
            pagePickedModel = null,
            open = false,
        )
        assertFalse(unpickedNonMain.overridden)
        assertFalse(unpickedNonMain.showChip)
        assertEquals(ConversationLauncherAction.ClearToDefault, planClearToDefault())
        assertEquals(
            ConversationLauncherAction.ClearToDefault,
            planSelectDefaultModel(unpickedNonMain),
        )
    }

    @Test
    fun briefChipSyncsServerModelPickPersistsAndClearsViaHubApi() {
        var setCalls = mutableListOf<ModelPick>()
        var clearCalls = 0
        var syncCalls = 0
        val session = Session(
            machineId = "box",
            sessionId = "main",
            launcher = "claude",
            rev = 2L,
            modelPick = ModelPick(launcher = "claude", model = "unlisted-model-v1"),
        )
        val api = object : AssistantManagement {
            override suspend fun config() = AssistantConfig(machineId = "box", launcher = "claude", main = "main")
            override suspend fun assistantLaunchers(machineId: String) = listOf(
                AgentLauncher(name = "claude"),
                AgentLauncher(name = "codex"),
            )
            override suspend fun launcherModels(machineId: String, launcher: String) = LauncherModels(
                agent = launcher,
                models = listOf(AgentModel("default", name = "Default", isDefault = true), AgentModel("opus", name = "Opus")),
            )
            override suspend fun setModelPick(session: SessionKey, pick: ModelPick): ModelPick {
                setCalls += pick
                return pick
            }
            override suspend fun clearModelPick(session: SessionKey) {
                clearCalls++
            }
            override suspend fun warm() = Unit
            override suspend fun endConversation(session: SessionKey) = Unit
            override suspend fun tasks() = emptyList<ScheduledTask>()
            override suspend fun saveTask(task: ScheduledTask) = task
            override suspend fun deleteTask(id: String) = Unit
            override suspend fun runTask(id: String) = SessionKey("box", "main")
            override suspend fun freshTask(id: String) = ScheduledTask(id)
            override suspend fun runs() = emptyList<persona.core.contracts.api.Run>()
            override suspend fun notes() = persona.core.contracts.api.AssistantNotes()
            override suspend fun setNotes(text: String) = Unit
            override suspend fun memory() = emptyList<persona.core.contracts.api.MemoryFile>()
            override suspend fun saveMemory(name: String, content: String) = Unit
            override suspend fun deleteMemory(name: String) = Unit
        }
        rule.setContent {
            CompositionLocalProvider(LocalHubFeatures provides setOf(PersonaModelPanel.MODEL_PICK)) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Brief) {
                    ConversationLauncherChip(
                        api = api,
                        machineId = "box",
                        sessionId = "main",
                        sessionLauncher = "claude",
                        pickedLauncher = null,
                        pickedModel = null,
                        session = session,
                        onSynced = { syncCalls++ },
                    ) { _, _ -> }
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("claude · Unlisted Model V1").assertIsDisplayed().performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Opus").assertIsDisplayed().performClick()
        rule.waitForIdle()
        assertEquals(1, setCalls.size)
        assertEquals("opus", setCalls.first().model)
        assertEquals(1, syncCalls)

        rule.onNodeWithText("claude · Opus").assertIsDisplayed().performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Use the default").performClick()
        rule.waitForIdle()
        assertEquals(1, clearCalls)
        assertEquals(2, syncCalls)
    }

    @Test
    fun boardChipOpensSimpleModelSheetWhenExecutionCatalogAvailableAndFallsBackOnMore() {
        val session = Session(machineId = "box", sessionId = "main", launcher = "claude", rev = 1L)
        val catalog = ExecutionCatalog(
            runtimes = listOf(RuntimeCapability("claude", protocols = listOf("anthropic_messages"), efforts = listOf("low", "high"))),
            channels = listOf(
                ChannelSupply(
                    name = "native:claude",
                    kind = "native",
                    runtimes = listOf("claude"),
                    models = listOf(ChannelModel("sonnet", name = "Claude Sonnet", efforts = listOf("low", "high"))),
                ),
            ),
            machines = listOf(MachineReadiness("box", name = "Box", online = true, known = true, runtimes = listOf("claude"), channels = listOf("native:claude"))),
            aliases = listOf(LauncherAlias("claude", ExecutionSpec("claude", "native:claude", "sonnet", "high"))),
            combinations = listOf(
                CombinationVerdict(
                    spec = ExecutionSpec("claude", "native:claude", "sonnet", "high"),
                    level = CombinationVerdict.LEVEL_ALLOWED,
                    tier = CombinationVerdict.TIER_NATIVE,
                    launcher = "claude",
                    recommended = true,
                ),
            ),
        )
        val execution = object : ExecutionConfig {
            override suspend fun catalog(machine: String?): ExecutionCatalog = catalog
            override suspend fun validate(spec: ExecutionSpec, machine: String?) = null
            override suspend fun channels(): ChannelCatalogView? = null
            override suspend fun saveChannel(config: ChannelConfig, revision: Long?) = ExecutionChannelMutation.Conflict
            override suspend fun deleteChannel(name: String, revision: Long?) = ExecutionChannelDelete.Conflict
            override suspend fun rollbackChannels(revision: Long?) = ExecutionChannelRollback.Conflict
        }
        val api = object : AssistantManagement {
            override suspend fun config() = AssistantConfig(machineId = "box", launcher = "claude", main = "main")
            override suspend fun assistantLaunchers(machineId: String) = listOf(AgentLauncher(name = "claude"))
            override suspend fun launcherModels(machineId: String, launcher: String) = LauncherModels(agent = "claude", models = emptyList())
            override suspend fun warm() = Unit
            override suspend fun endConversation(session: SessionKey) = Unit
            override suspend fun tasks() = emptyList<ScheduledTask>()
            override suspend fun saveTask(task: ScheduledTask) = task
            override suspend fun deleteTask(id: String) = Unit
            override suspend fun runTask(id: String) = SessionKey("box", "main")
            override suspend fun freshTask(id: String) = ScheduledTask(id)
            override suspend fun runs() = emptyList<persona.core.contracts.api.Run>()
            override suspend fun notes() = persona.core.contracts.api.AssistantNotes()
            override suspend fun setNotes(text: String) = Unit
            override suspend fun memory() = emptyList<persona.core.contracts.api.MemoryFile>()
            override suspend fun saveMemory(name: String, content: String) = Unit
            override suspend fun deleteMemory(name: String) = Unit
        }
        rule.setContent {
            CompositionLocalProvider(LocalHubFeatures provides setOf(PersonaModelPanel.MODEL_PICK)) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Board) {
                    ConversationLauncherChip(
                        api = api,
                        machineId = "box",
                        sessionId = "main",
                        sessionLauncher = "claude",
                        pickedLauncher = null,
                        pickedModel = null,
                        session = session,
                        execution = execution,
                    ) { _, _ -> }
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Default: claude").assertIsDisplayed().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("simple-model-sheet").assertIsDisplayed()
        rule.onNodeWithTag("model-sheet-more").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Use the default").assertIsDisplayed()
        assertNull(session.modelPick)
    }
}
