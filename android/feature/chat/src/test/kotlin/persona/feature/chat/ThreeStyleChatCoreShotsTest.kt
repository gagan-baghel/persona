package persona.feature.chat

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.PendingSwitch
import persona.core.contracts.Resolution
import persona.core.contracts.ServerEvent
import persona.core.contracts.Session
import persona.core.contracts.SessionInfo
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
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.SessionsRepository
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.PlanPill
import persona.core.designsystem.Tokens
import persona.core.domain.models.AgentModelPanel
import java.io.File

/**
 * Native Compose visual verification across Glass, Brief, and Board (light and dark) for unified three-style chat
 * core components: expanded Agent composer toolbar with `AgentModelPill` (including pending switch), unified
 * collapsible `QueueStrip`, and `PlanPill` progress ring. PNGs go to `build/three-style-shots/`.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h760dp-xhdpi")
class ThreeStyleChatCoreShotsTest {
    @get:Rule val rule = createComposeRule()

    private fun out(): File = File(System.getProperty("persona.shots") ?: "build/three-style-shots").also { it.mkdirs() }

    private val session = Session(
        machineId = "computer",
        sessionId = "worker",
        title = "Refactor sync layer",
        agent = "claude",
        launcher = "claude",
        model = "sonnet",
        status = "working",
        state = "working",
        paneId = "pane-1",
        queued = listOf("Check edge cases in queue ordering", "Update docs and run lint"),
        pendingSwitch = PendingSwitch(launcher = "codex", model = "gpt-5.5", agent = "codex"),
        rev = 8,
    )

    private val wire = object : ChatActions, HubConnection {
        override val state = MutableStateFlow(ConnectionState.Online)
        override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 4)
        override fun reconnect() = Unit
        override fun send(message: JsonObject) = false
        override suspend fun isMuted(session: Session) = false
        override suspend fun execute(session: Session, action: ChatAction) = ChatActionResult.Done
        override suspend fun verify(session: Session, action: ChatAction) = ChatActionResult.Done
        override suspend fun info(session: Session) = SessionInfo(session.sessionId)
        override suspend fun completeRow(session: Session): Session = this@ThreeStyleChatCoreShotsTest.session
    }

    private val creation = object : AgentCreationService {
        override val scope = "test"
        override suspend fun launchers(machineId: String) =
            listOf(AgentLauncher("claude"), AgentLauncher("codex", agentType = "codex"))
        override suspend fun launcherModels(machineId: String, launcher: String, refresh: Boolean) =
            LauncherModels(
                launcher,
                if (launcher == "claude") listOf(AgentModel("sonnet", "Sonnet"))
                else listOf(AgentModel("gpt-5.5", "GPT-5.5")),
            )
        override suspend fun directories(machineId: String, path: String) = AgentDirectories(path)
        override suspend fun start(request: AgentStartRequest, operationId: String) = AgentStartResult.Unknown
        override suspend fun operation(operationId: String) = AgentStartResult.Unknown
    }

    private val sessions = object : SessionsRepository {
        override val machines = MutableStateFlow(listOf(Machine("computer", "Workstation", online = true)))
        override val sessions = MutableStateFlow(listOf(this@ThreeStyleChatCoreShotsTest.session))
        override suspend fun refresh() = Unit
    }

    private val repo = object : ChatRepository {
        override fun observe(session: SessionKey) = MutableStateFlow(ChatSnapshot(loading = false, items = listOf(
            Item("u1", 1, role = "user", kind = "text", text = "Please unify the three-style chat composer and queue."),
            Item("a1", 2, role = "assistant", kind = "text", text = "Updating QueueStrip, AgentModelPill toolbar placement, and PlanPill progress."),
        )))
        override suspend fun loadOlder(session: SessionKey) = Unit
        override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int): List<Item> = emptyList()
    }

    private val sender = object : MessageSender {
        override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
        override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
    }

    private val interactions = object : InteractionCenter {
        override val pending = MutableStateFlow(emptyList<Interaction>())
        override suspend fun refresh() = Unit
        override suspend fun resolve(id: String, resolution: Resolution) = Unit
    }

    private fun save(name: String, bitmap: Bitmap) {
        File(out(), "$name.png").outputStream().use { assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)) }
    }

    @Test fun agentComposerToolbarQueueAndPlanPillAcrossAllStylesLightAndDark() {
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        rule.setContent {
            CompositionLocalProvider(LocalHubFeatures provides setOf(AgentModelPanel.ENGINE_SWITCH, "sessions_lookup")) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                    Box(Modifier.width(400.dp).height(760.dp).background(PersonaTheme.palette.background).testTag("shot")) {
                        key(style, dark) {
                            ChatScreen(
                                session.key,
                                repo,
                                sender,
                                interactions,
                                sessions,
                                onBack = {},
                                chrome = ChatChromeBindings(actions = wire, connection = wire, worktrees = { creation }),
                            )
                        }
                        // Overlay two PlanPill states (done=0 vs done=2 of 4) in the center band to verify progress ring rendering.
                        Column(
                            Modifier.align(Alignment.Center).fillMaxWidth().padding(horizontal = Tokens.Space.l),
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                        ) {
                            PlanPill(step = 3, total = 4, done = 0, onClick = {})
                            PlanPill(step = 3, total = 4, done = 2, onClick = {})
                        }
                    }
                }
            }
        }
        for (s in AppStyle.entries) for (d in listOf(false, true)) {
            style = s; dark = d
            rule.waitForIdle()
            rule.onNode(hasSetTextAction()).performClick()
            rule.waitUntil(10_000) { rule.onAllNodes(hasTestTag("model-pill")).fetchSemanticsNodes().isNotEmpty() }
            rule.waitForIdle()
            val suffix = "${s.name.lowercase()}-${if (d) "dark" else "light"}"
            save("agent-core-$suffix", rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap())
        }
    }
}
