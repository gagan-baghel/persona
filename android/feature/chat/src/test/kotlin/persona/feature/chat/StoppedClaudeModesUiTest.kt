package persona.feature.chat

import android.content.res.Configuration
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.ModeChange
import persona.core.contracts.Resolution
import persona.core.contracts.Session
import persona.core.contracts.SessionCapabilities
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AgentCreationService
import persona.core.contracts.api.AgentDirectories
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.AgentStartRequest
import persona.core.contracts.api.AgentStartResult
import persona.core.contracts.api.ChatAction
import persona.core.contracts.api.ChatActionResult
import persona.core.contracts.api.ChatActions
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.SessionsRepository
import persona.core.designsystem.AppStyle
import persona.core.designsystem.ModelPillWidth
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import java.io.File

/**
 * Stopped Claude Code terminal session pickers, `applied == "resume"` reconciliation/notice, and timeline divider
 * (#28559 / #28557). Also captures 360dp light/dark en/zh renders when `persona.shots` is set.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class StoppedClaudeModesUiTest {
    @get:Rule val rule = createComposeRule()

    private val key = SessionKey("desk", "claude-stopped-1")
    private val at = "2026-12-10T10:00:00Z"

    private fun stoppedClaude(
        permissionMode: String = "default",
        model: String = "claude-opus-4-6",
        effort: String = "high",
        bypassPending: Boolean = false,
    ) = Session(
        machineId = key.machineId,
        sessionId = key.sessionId,
        title = "Release review",
        status = "offline",
        state = "offline",
        agent = "claude",
        launcher = "claude",
        model = model,
        effort = effort,
        permissionMode = permissionMode,
        bypassPending = bypassPending,
        paneId = "w1:p1",
        cwd = "/home/user/project",
        capabilities = SessionCapabilities(read = true, terminal = true),
    )

    private fun fakeCreation() = object : AgentCreationService {
        override val scope: String = "test"
        override suspend fun launchers(machineId: String) = listOf(
            AgentLauncher("claude", displayName = "Claude", agentType = "claude"),
            AgentLauncher("codex", displayName = "Codex", agentType = "codex"),
        )
        override suspend fun directories(machineId: String, path: String) = AgentDirectories(path = path)
        override suspend fun start(request: AgentStartRequest, operationId: String): AgentStartResult = error("unused")
        override suspend fun operation(operationId: String): AgentStartResult = error("unused")
        override suspend fun launcherModels(machineId: String, launcher: String, refresh: Boolean): LauncherModels? =
            if (launcher == "claude") {
                LauncherModels(
                    agent = "claude",
                    models = listOf(
                        AgentModel("default", "Default", resolved = "claude-opus-4-6", isDefault = true),
                        AgentModel("opus", "Opus 4.6", resolved = "claude-opus-4-6", efforts = listOf("low", "medium", "high", "max")),
                        AgentModel("sonnet", "Sonnet 4.6", resolved = "claude-sonnet-4-6", efforts = listOf("low", "medium", "high")),
                    ),
                )
            } else {
                LauncherModels(agent = "codex", models = listOf(AgentModel("gpt-5.4", "GPT-5.4")))
            }
    }

    private fun fakeSessions(initial: Session) = object : SessionsRepository {
        override val machines = MutableStateFlow(listOf(Machine("desk", "Workstation", online = true, engineHosts = listOf("herdr"))))
        override val sessions = MutableStateFlow(listOf(initial))
        override suspend fun refresh() = Unit
    }

    private fun fakeChats() = object : ChatRepository {
        override fun observe(session: SessionKey) = MutableStateFlow(
            ChatSnapshot(
                loading = false,
                items = listOf(
                    Item("u1", 1, role = "user", kind = "text", text = "Summarize the changes before stopping.", ts = "2026-12-10T09:58:00Z"),
                    Item("a1", 2, role = "assistant", kind = "text", text = "All checks passed. Ready whenever you resume.", ts = "2026-12-10T09:59:00Z"),
                ),
            ),
        )
        override suspend fun loadOlder(session: SessionKey) = Unit
        override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int): List<Item> = emptyList()
    }

    private val fakeSender = object : MessageSender {
        override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
        override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = error("unused")
    }

    private val fakeInteractions = object : InteractionCenter {
        override val pending = MutableStateFlow(emptyList<Interaction>())
        override suspend fun refresh() = Unit
        override suspend fun resolve(id: String, resolution: Resolution) = error("unused")
    }

    @Test fun stoppedClaudeSupportsModeConfirmationModelPickAndResumeReconciliation() {
        val sent = mutableListOf<ChatAction>()
        val actions = object : ChatActions {
            override suspend fun isMuted(session: Session) = false
            override suspend fun execute(session: Session, action: ChatAction): ChatActionResult {
                sent += action
                return ChatActionResult.ModesDone(ChatActionResult.APPLIED_RESUME)
            }
            override suspend fun verify(session: Session, action: ChatAction) = ChatActionResult.Done
        }
        val creation = fakeCreation()
        val sessions = fakeSessions(stoppedClaude(bypassPending = true))
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                ChatScreen(
                    key,
                    fakeChats(),
                    fakeSender,
                    fakeInteractions,
                    sessions,
                    onBack = {},
                    onTerminal = {},
                    onResumeInTerminal = {},
                    chrome = ChatChromeBindings(actions = actions, worktrees = { creation }),
                )
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("chat-stopped").assertExists()
        rule.onNodeWithTag("chat-stopped-modes").assertExists()
        rule.onNode(hasText("Takes effect on next start") and hasAnyAncestor(hasTestTag("chat-stopped-modes"))).assertIsDisplayed()
        rule.onNodeWithTag("chat-mode").assertIsDisplayed()
        rule.onNodeWithTag("model-pill").assertIsDisplayed()

        // Switching to Full access confirms and reconciles applied=resume immediately.
        rule.onNodeWithTag("chat-mode").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Full access").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Full access?").assertIsDisplayed()
        rule.onNodeWithText("Full access").performClick()
        rule.waitForIdle()
        assertEquals(listOf(ChatAction.Modes(permissionMode = SessionModes.BYPASS)), sent)
        rule.onNodeWithText("Saved. Takes effect on next start.").assertIsDisplayed()

        // Picking another model opens the panel with the next-start note and sends ChatAction.Modes(model = "sonnet").
        rule.onNodeWithTag("model-pill").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("model-panel-next-start").assertIsDisplayed()
        rule.onNodeWithText("Sonnet 4.6").performClick()
        rule.waitForIdle()
        assertEquals(
            listOf(
                ChatAction.Modes(permissionMode = SessionModes.BYPASS),
                ChatAction.Modes(model = "sonnet"),
            ),
            sent,
        )
        rule.onNodeWithText("Saved. Takes effect on next start.").assertIsDisplayed()
    }

    @Test fun stoppedCodexDoesNotExposeStoppedClaudeModeControls() {
        val actions = object : ChatActions {
            override suspend fun isMuted(session: Session) = false
            override suspend fun execute(session: Session, action: ChatAction) = ChatActionResult.Done
            override suspend fun verify(session: Session, action: ChatAction) = ChatActionResult.Done
        }
        val codexStopped = stoppedClaude().copy(agent = "codex", sourceKind = "codex_history")
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                ChatScreen(
                    key,
                    fakeChats(),
                    fakeSender,
                    fakeInteractions,
                    fakeSessions(codexStopped),
                    onBack = {},
                    onTerminal = {},
                    onResumeInTerminal = {},
                    chrome = ChatChromeBindings(actions = actions),
                )
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("chat-stopped").assertExists()
        rule.onAllNodes(hasTestTag("chat-stopped-modes")).assertCountEquals(0)
        rule.onAllNodes(hasTestTag("chat-mode")).assertCountEquals(0)
        rule.onAllNodes(hasTestTag("model-pill")).assertCountEquals(0)
    }

    private fun captureStoppedClaudeEvidence(localeTag: String) {
        val out = File(System.getProperty("persona.shots") ?: "build/stopped-claude-modes-shots").also { it.mkdirs() }
        val creation = fakeCreation()
        val actions = object : ChatActions {
            override suspend fun isMuted(session: Session) = false
            override suspend fun execute(session: Session, action: ChatAction) =
                ChatActionResult.ModesDone(ChatActionResult.APPLIED_RESUME)
            override suspend fun verify(session: Session, action: ChatAction) = ChatActionResult.Done
        }
        var dark by mutableStateOf(false)
        rule.setContent {
            val current = LocalConfiguration.current
            val configuration = Configuration(current).apply {
                uiMode = (uiMode and Configuration.UI_MODE_NIGHT_MASK.inv()) or
                    if (dark) Configuration.UI_MODE_NIGHT_YES else Configuration.UI_MODE_NIGHT_NO
            }
            CompositionLocalProvider(LocalConfiguration provides configuration) {
                key(dark) {
                    PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                        val res = LocalResources.current
                        val scope = rememberCoroutineScope()
                        val state = remember(res, scope) { ChatChromeState(res, actions, scope, {}, {}) }
                        val session = remember { stoppedClaude(permissionMode = "plan", model = "claude-opus-4-6", effort = "high") }
                        Column(
                            Modifier
                                .width(360.dp)
                                .background(PersonaTheme.palette.background)
                                .padding(vertical = Tokens.Space.m)
                                .testTag("stopped-claude-evidence"),
                        ) {
                            Box(Modifier.fillMaxWidth().padding(horizontal = Tokens.Space.m)) {
                                ModeChangeDivider(
                                    ModeChange(
                                        kind = "set",
                                        from = "default",
                                        to = SessionModes.BYPASS,
                                        applied = ChatActionResult.APPLIED_RESUME,
                                        actorKind = "device",
                                        deviceName = "Phone",
                                        at = at,
                                    ),
                                )
                            }
                            Spacer(Modifier.height(Tokens.Space.m))
                            ChatStoppedNote(
                                terminal = {},
                                resume = {},
                                modes = {
                                    HeaderModeButton(session, state, online = true, onOverlay = {})
                                    AgentModelPill(
                                        session,
                                        state,
                                        creation,
                                        online = true,
                                        width = ModelPillWidth.AgentComposer,
                                        onSwitch = {},
                                        onOverlay = {},
                                    )
                                },
                            )
                        }
                    }
                }
            }
        }
        for (night in listOf(false, true)) {
            dark = night
            Snapshot.sendApplyNotifications()
            rule.waitForIdle()
            val bitmap = rule.onNodeWithTag("stopped-claude-evidence").captureToImage().asAndroidBitmap()
            assertTrue(bitmap.width > 0 && bitmap.height > 0)
            File(out, "stopped-claude-$localeTag-${if (night) "dark" else "light"}.png").outputStream().use {
                assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
            }
        }
    }

    private fun captureStoppedModelPanelEvidence(localeTag: String) {
        val out = File(System.getProperty("persona.shots") ?: "build/stopped-claude-modes-shots").also { it.mkdirs() }
        val creation = fakeCreation()
        val actions = object : ChatActions {
            override suspend fun isMuted(session: Session) = false
            override suspend fun execute(session: Session, action: ChatAction) =
                ChatActionResult.ModesDone(ChatActionResult.APPLIED_RESUME)
            override suspend fun verify(session: Session, action: ChatAction) = ChatActionResult.Done
        }
        var dark by mutableStateOf(false)
        rule.setContent {
            val current = LocalConfiguration.current
            val configuration = Configuration(current).apply {
                uiMode = (uiMode and Configuration.UI_MODE_NIGHT_MASK.inv()) or
                    if (dark) Configuration.UI_MODE_NIGHT_YES else Configuration.UI_MODE_NIGHT_NO
            }
            CompositionLocalProvider(LocalConfiguration provides configuration) {
                key(dark) {
                    PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                        val res = LocalResources.current
                        val scope = rememberCoroutineScope()
                        val state = remember(res, scope) { ChatChromeState(res, actions, scope, {}, {}) }
                        val session = remember { stoppedClaude(permissionMode = "plan", model = "claude-opus-4-6", effort = "high") }
                        Box(
                            Modifier
                                .width(360.dp)
                                .height(680.dp)
                                .background(PersonaTheme.palette.background)
                                .testTag("stopped-claude-panel-host"),
                        ) {
                            AgentModelPill(
                                session,
                                state,
                                creation,
                                online = true,
                                width = ModelPillWidth.AgentComposer,
                                onSwitch = {},
                                onOverlay = {},
                                openRequested = true,
                            )
                        }
                    }
                }
            }
        }
        for (night in listOf(false, true)) {
            dark = night
            Snapshot.sendApplyNotifications()
            rule.waitForIdle()
            rule.onNodeWithTag("model-panel-next-start").assertIsDisplayed()
            val bitmap = rule.onNode(androidx.compose.ui.test.isDialog()).captureToImage().asAndroidBitmap()
            assertTrue(bitmap.width > 0 && bitmap.height > 0)
            File(out, "stopped-claude-panel-$localeTag-${if (night) "dark" else "light"}.png").outputStream().use {
                assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
            }
        }
    }

    @Config(qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun captureStoppedClaudeEnglish360dp() = captureStoppedClaudeEvidence("en")

    @Config(qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test fun captureStoppedClaudeChinese360dp() = captureStoppedClaudeEvidence("zh")

    @Config(qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun captureStoppedModelPanelEnglish360dp() = captureStoppedModelPanelEvidence("en")

    @Config(qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test fun captureStoppedModelPanelChinese360dp() = captureStoppedModelPanelEvidence("zh")
}
