package persona.feature.chat

import android.graphics.Bitmap
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.ImagePayload
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.Resolution
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.DraftUploadState
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.SessionsRepository
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import java.io.File

/**
 * 360dp Robolectric UI & visual regression tests for withdrawn Claude Code messages (`Item.withdrawn`, #24370).
 * Screenshots write to `-Dpersona.shots` (default `build/b2-11-withdrawn-shots/`), never committed to git.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class WithdrawnMessagesUiTest {
    @get:Rule val rule = createComposeRule()

    private fun shotsDir(): File =
        File(System.getProperty("persona.shots") ?: "build/b2-11-withdrawn-shots").also { it.mkdirs() }

    private fun saveShot(name: String) {
        val bitmap = rule.onRoot().captureToImage().asAndroidBitmap()
        File(shotsDir(), name).outputStream().use { out ->
            bitmap.compress(Bitmap.CompressFormat.PNG, 100, out)
        }
    }

    private fun fixture(
        key: SessionKey,
        snapshotFlow: MutableStateFlow<ChatSnapshot>,
        sessionFlow: MutableStateFlow<List<Session>>,
        outboxFlow: MutableStateFlow<List<OutboxMessage>> = MutableStateFlow(emptyList()),
    ): Triple<ChatRepository, SessionsRepository, Pair<MessageSender, InteractionCenter>> {
        val chats = object : ChatRepository {
            override fun observe(session: SessionKey) = snapshotFlow
            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int) = emptyList<Item>()
        }
        val sessions = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(Machine(key.machineId, "Mac", online = true)))
            override val sessions = sessionFlow
            override suspend fun refresh() = Unit
        }
        val sender = object : MessageSender {
            override val outbox = outboxFlow
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
        }
        val interactions = object : InteractionCenter {
            override val pending = MutableStateFlow(emptyList<Interaction>())
            override suspend fun refresh() = Unit
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
        }
        return Triple(chats, sessions, sender to interactions)
    }

    @Test fun ownWithdrawnMessageDisappearsClearsThinkingAndRestoresDraftOnce() {
        val key = SessionKey("mac-1", "claude-1")
        val ownSends = OwnSendStore(persist = false, now = { 5_000L })
        val wireText = """
            Refactor the retry scheduler and add tests

            <persona-file kind="file" path="/tmp/retry-plan.md" name="retry-plan.md" size="1420" />
        """.trimIndent()
        ownSends.record(
            chatKey = key.path,
            clientMessageId = "own-msg-1",
            text = wireText,
            attachments = listOf(
                ComposerAttachment(
                    id = "file-1",
                    name = "retry-plan.md",
                    uri = "",
                    image = false,
                    path = "/tmp/retry-plan.md",
                    size = 1420L,
                    uploadState = DraftUploadState.Uploaded,
                ),
            ),
        )

        val u1 = Item("m1#0", 1, role = "user", kind = "text", text = "Run the current unit tests first", ts = "2026-12-13T10:00:00Z")
        val a1 = Item("a1#0", 2, role = "assistant", kind = "text", text = "All 42 tests passed.", ts = "2026-12-13T10:00:06Z")
        val u2Withdrawn = Item(
            id = "m2#0",
            seq = 3,
            role = "user",
            kind = "text",
            text = wireText,
            clientMsgId = "own-msg-1",
            withdrawn = true,
            ts = "2026-12-13T10:00:20Z",
        )
        val u2ImgWithdrawn = Item(
            id = "m2#1",
            seq = 3,
            role = "user",
            kind = "image",
            image = ImagePayload("image/png", "iVBORw0KGgo="),
            clientMsgId = "own-msg-1",
            withdrawn = true,
            ts = "2026-12-13T10:00:20Z",
        )

        val snapshots = MutableStateFlow(
            ChatSnapshot(
                items = listOf(u1, a1, u2Withdrawn, u2ImgWithdrawn),
                loading = false,
                verified = true,
                anchored = true,
            ),
        )
        // Session status momentarily still says working before idle push lands.
        val sessionFlow = MutableStateFlow(
            listOf(
                Session(
                    machineId = key.machineId,
                    sessionId = key.sessionId,
                    title = "Persona Android",
                    agent = "claude",
                    status = "working",
                    state = "working",
                ),
            ),
        )
        val (chats, sessions, pair) = fixture(key, snapshots, sessionFlow)
        val composer = ChatComposerState()
        val darkTheme = mutableStateOf(false)

        rule.setContent {
            PersonaTheme(darkTheme = darkTheme.value, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalOwnSendStore provides ownSends) {
                    ChatScreen(
                        sessionKey = key,
                        repository = chats,
                        sender = pair.first,
                        interactions = pair.second,
                        sessions = sessions,
                        onBack = {},
                        renderStyle = ChatRenderStyle.Agent,
                        composerState = composer,
                    )
                }
            }
        }

        val noticeText = "Interrupted before Claude replied. Your message is back in the input box."
        rule.waitUntil(10_000) {
            composer.value.text == "Refactor the retry scheduler and add tests" &&
                rule.onAllNodesWithText(noticeText).fetchSemanticsNodes().isNotEmpty()
        }

        // Earlier turn remains visible; withdrawn bubble is gone; no Thinking/Working indicator; draft + attachment + notice shown.
        rule.onNodeWithText("All 42 tests passed.").assertIsDisplayed()
        rule.onNodeWithText(noticeText).assertIsDisplayed()
        rule.onNodeWithText("Thinking…").assertDoesNotExist()
        rule.onNodeWithText("Working").assertDoesNotExist()
        assertEquals(1, composer.attachments.size)
        assertEquals("retry-plan.md", composer.attachments.single().name)

        // Capture 360dp Glass Light screenshot.
        saveShot("withdrawn_restored_glass_light_en.png")

        // Switch to Glass Dark and capture 360dp Glass Dark screenshot.
        darkTheme.value = true
        rule.waitForIdle()
        saveShot("withdrawn_restored_glass_dark_en.png")

        // Simulate a transcript refresh with the exact same withdrawn items: draft must NOT be restored twice.
        snapshots.value = snapshots.value.copy(
            items = listOf(u1, a1, u2Withdrawn.copy(), u2ImgWithdrawn.copy()),
            pageEpoch = 2L,
        )
        rule.waitForIdle()
        assertEquals("Refactor the retry scheduler and add tests", composer.value.text)
        assertEquals(1, composer.attachments.size)
    }

    @Test fun otherDeviceAndNonNewestWithdrawnMessagesNeverRestoreComposer() {
        val key = SessionKey("mac-1", "claude-2")
        val ownSends = OwnSendStore(persist = false, now = { 5_000L })
        ownSends.record(chatKey = key.path, clientMessageId = "own-older", text = "Older own prompt")

        val u1 = Item("m1#0", 1, role = "user", kind = "text", text = "Earlier", ts = "2026-12-13T10:00:00Z")
        val a1 = Item("a1#0", 2, role = "assistant", kind = "text", text = "Done", ts = "2026-12-13T10:00:04Z")
        val otherWithdrawn = Item(
            id = "m2#0",
            seq = 3,
            role = "user",
            kind = "text",
            text = "Sent from another phone",
            clientMsgId = "other-device-msg",
            withdrawn = true,
            ts = "2026-12-13T10:00:10Z",
        )
        val snapshots = MutableStateFlow(ChatSnapshot(items = listOf(u1, a1, otherWithdrawn), loading = false))
        val sessionFlow = MutableStateFlow(
            listOf(Session(key.machineId, key.sessionId, title = "Agent", agent = "claude", status = "idle", state = "idle")),
        )
        val (chats, sessions, pair) = fixture(key, snapshots, sessionFlow)
        val composer = ChatComposerState()

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalOwnSendStore provides ownSends) {
                    ChatScreen(
                        sessionKey = key,
                        repository = chats,
                        sender = pair.first,
                        interactions = pair.second,
                        sessions = sessions,
                        onBack = {},
                        renderStyle = ChatRenderStyle.Agent,
                        composerState = composer,
                    )
                }
            }
        }

        rule.waitUntil(10_000) {
            rule.onAllNodesWithText("Done").fetchSemanticsNodes().isNotEmpty()
        }
        // Withdrawn message is not drawn and composer stays empty.
        rule.onNodeWithText("Sent from another phone").assertDoesNotExist()
        assertEquals("", composer.value.text)
        assertTrue(composer.attachments.isEmpty())

        // Now place our own older withdrawn prompt followed by a newer user prompt: still must not restore.
        val ownOlderWithdrawn = Item(
            id = "m3#0",
            seq = 4,
            role = "user",
            kind = "text",
            text = "Older own prompt",
            clientMsgId = "own-older",
            withdrawn = true,
            ts = "2026-12-13T10:00:12Z",
        )
        val newerUser = Item(
            id = "m4#0",
            seq = 5,
            role = "user",
            kind = "text",
            text = "Newer follow-up",
            clientMsgId = "own-newer",
            withdrawn = false,
            ts = "2026-12-13T10:00:15Z",
        )
        snapshots.value = ChatSnapshot(items = listOf(u1, a1, ownOlderWithdrawn, newerUser), loading = false)
        rule.waitUntil(10_000) {
            rule.onAllNodesWithText("Newer follow-up").fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNodeWithText("Older own prompt").assertDoesNotExist()
        assertEquals("", composer.value.text)
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h780dp-xhdpi")
    fun chineseWithdrawnRestoreRendersCleanlyAt360dp() {
        val key = SessionKey("mac-1", "claude-zh")
        val ownSends = OwnSendStore(persist = false, now = { 5_000L })
        val wireText = """
            帮我重构重试调度器并补齐单元测试

            <persona-file kind="file" path="/tmp/retry-plan.md" name="retry-plan.md" size="1420" />
        """.trimIndent()
        ownSends.record(
            chatKey = key.path,
            clientMessageId = "own-zh-1",
            text = wireText,
            attachments = listOf(
                ComposerAttachment(
                    id = "file-zh-1",
                    name = "retry-plan.md",
                    uri = "",
                    image = false,
                    path = "/tmp/retry-plan.md",
                    size = 1420L,
                    uploadState = DraftUploadState.Uploaded,
                ),
            ),
        )

        val u1 = Item("m1#0", 1, role = "user", kind = "text", text = "先跑一遍现有单元测试", ts = "2026-12-13T10:00:00Z")
        val a1 = Item("a1#0", 2, role = "assistant", kind = "text", text = "42 个测试全部通过。", ts = "2026-12-13T10:00:06Z")
        val u2Withdrawn = Item(
            id = "m2#0",
            seq = 3,
            role = "user",
            kind = "text",
            text = wireText,
            clientMsgId = "own-zh-1",
            withdrawn = true,
            ts = "2026-12-13T10:00:20Z",
        )
        val snapshots = MutableStateFlow(ChatSnapshot(items = listOf(u1, a1, u2Withdrawn), loading = false))
        val sessionFlow = MutableStateFlow(
            listOf(Session(key.machineId, key.sessionId, title = "Persona Android", agent = "claude", status = "idle", state = "idle")),
        )
        val (chats, sessions, pair) = fixture(key, snapshots, sessionFlow)
        val composer = ChatComposerState()

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalOwnSendStore provides ownSends) {
                    ChatScreen(
                        sessionKey = key,
                        repository = chats,
                        sender = pair.first,
                        interactions = pair.second,
                        sessions = sessions,
                        onBack = {},
                        renderStyle = ChatRenderStyle.Agent,
                        composerState = composer,
                    )
                }
            }
        }

        val noticeText = "Claude 回复前已中断，你的消息已放回输入框。"
        rule.waitUntil(10_000) {
            composer.value.text == "帮我重构重试调度器并补齐单元测试" &&
                rule.onAllNodesWithText(noticeText).fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNodeWithText("42 个测试全部通过。").assertIsDisplayed()
        rule.onNodeWithText(noticeText).assertIsDisplayed()
        saveShot("withdrawn_restored_glass_light_zh.png")
    }
}
