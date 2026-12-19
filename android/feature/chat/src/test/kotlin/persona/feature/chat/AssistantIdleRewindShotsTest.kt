package persona.feature.chat

import android.graphics.Bitmap
import androidx.compose.runtime.Composable
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.ComposeContentTestRule
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.longClick
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTouchInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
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
import persona.core.contracts.Resolution
import persona.core.contracts.Session
import persona.core.contracts.SessionCapabilities
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatAction
import persona.core.contracts.api.ChatActionResult
import persona.core.contracts.api.ChatActions
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.DeliveryState
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.SessionsRepository
import persona.core.designsystem.AppStyle
import persona.core.designsystem.InterfaceFontScaleCap
import persona.core.designsystem.PersonaTheme

/** The real message action sheet in both appearances and font sizes (#22489). */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi", fontScale = 1f)
class AssistantIdleRewindShotsTest {
    @get:Rule val rule = createComposeRule()

    @Test fun defaultText() = captureMenus(largeText = false)

    @Test
    @Config(fontScale = 2f)
    fun largestInterfaceText() = captureMenus(largeText = true)

    private fun captureMenus(largeText: Boolean) {
        val assistant = IdleRewindTestChat(assistant = true)
        val agent = IdleRewindTestChat(assistant = false)
        var showAssistant by mutableStateOf(true)
        var dark by mutableStateOf(false)
        var interfaceScale = 0f
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                val fontScale = LocalDensity.current.fontScale
                SideEffect { interfaceScale = fontScale }
                key(showAssistant) {
                    if (showAssistant) assistant.Page(ChatRenderStyle.Assistant) else agent.Page(ChatRenderStyle.Agent)
                }
            }
        }
        fun openMenu(assistantScene: Boolean) {
            rule.runOnIdle { showAssistant = assistantScene }
            val chat = if (assistantScene) assistant else agent
            chat.longPressMessage(rule)
        }

        val output = File(System.getenv("PERSONA_REWIND_SHOTS") ?: System.getProperty("persona.shots") ?: "build/rewind-shots")
            .also { it.mkdirs() }
        val size = if (largeText) "largest" else "default"
        val written = mutableListOf<File>()
        for (assistantScene in listOf(false, true)) {
            openMenu(assistantScene)
            val scene = if (assistantScene) "idle-assistant" else "offline-agent"
            for (night in listOf(false, true)) {
                rule.runOnIdle { dark = night }
                rule.waitForIdle()
                val bitmap = rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
                val theme = if (night) "dark" else "light"
                val file = File(output, "$scene-$theme-$size.png")
                file.outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
                written += file
            }
        }

        for (file in written) assertTrue("Screenshot written: ${file.name}", file.length() > 0)
        rule.runOnIdle { assertEquals(if (largeText) InterfaceFontScaleCap else 1f, interfaceScale, 0.001f) }
        rule.onNodeWithText("Edit").assertIsDisplayed().assertIsEnabled()
        rule.onNodeWithText("Rewind to here").assertIsDisplayed().assertIsEnabled()
        openMenu(assistantScene = false)
        rule.onNodeWithText("Edit (Not running)").assertIsDisplayed().assertIsNotEnabled()
        rule.onNodeWithText("Rewind to here (Not running)").assertIsDisplayed().assertIsNotEnabled()
    }
}

/** Both rows report offline. A stopped runtime with send disabled would hide the actions structurally. */
internal class IdleRewindTestChat(assistant: Boolean) {
    val message = "Review the release notes."
    private val key = SessionKey("desk", "release")
    private val row = Session(
        key.machineId, key.sessionId, title = "Release notes", status = "offline", assistant = assistant,
        capabilities = SessionCapabilities(read = true, send = true, rewind = true, rewindCode = true, editInPlace = true),
    )
    private val sessions = object : SessionsRepository {
        override val machines = MutableStateFlow(listOf(Machine(key.machineId, "Workstation", online = true)))
        override val sessions = MutableStateFlow(listOf(row))
        override suspend fun refresh() = Unit
    }
    private val snapshot = MutableStateFlow(ChatSnapshot(loading = false, items = listOf(
        Item("user#0", 1, role = "user", kind = "text", text = message, ts = "2026-11-14T08:00:00Z"),
        Item("reply#0", 2, role = "assistant", kind = "text", text = "The release notes are ready.", ts = "2026-11-14T08:01:00Z"),
    )))
    private val chats = object : ChatRepository {
        override fun observe(session: SessionKey) = snapshot
        override suspend fun loadOlder(session: SessionKey) = Unit
        override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int) = emptyList<Item>()
    }
    private val sender = object : MessageSender {
        override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
        override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = error("Unexpected send")
    }
    private val interactions = object : InteractionCenter {
        override val pending = MutableStateFlow(emptyList<Interaction>())
        override suspend fun refresh() = Unit
        override suspend fun resolve(id: String, resolution: Resolution) = error("Unexpected answer")
    }
    private val chrome = ChatChromeBindings(actions = object : ChatActions {
        override suspend fun isMuted(session: Session) = false
        override suspend fun execute(session: Session, action: ChatAction) = ChatActionResult.Done
        override suspend fun verify(session: Session, action: ChatAction) = ChatActionResult.Done
    })

    fun longPressMessage(rule: ComposeContentTestRule) {
        rule.waitUntil(10_000) {
            val messagesReady = rule.onAllNodesWithTag("chat-message-list", useUnmergedTree = true)
                .fetchSemanticsNodes().any { (it.config.getOrNull(SemanticsProperties.CollectionInfo)?.rowCount ?: 0) > 0 }
            messagesReady && rule.onAllNodes(isDialog()).fetchSemanticsNodes().isEmpty()
        }
        // The earlier message can be outside the reverse-layout list's viewport at the largest reading size.
        rule.onNodeWithTag("chat-message-list", useUnmergedTree = true).performScrollToNode(hasText(message))
        rule.onNodeWithText(message, useUnmergedTree = true).assertIsDisplayed().performTouchInput { longClick() }
    }

    fun queueMessage() {
        sender.outbox.value = listOf(OutboxMessage("local", key, "Check the examples too.", DeliveryState.Queued))
    }

    @Composable
    fun Page(renderStyle: ChatRenderStyle) {
        ChatScreen(key, chats, sender, interactions, sessions, onBack = {}, chrome = chrome, renderStyle = renderStyle)
    }
}
