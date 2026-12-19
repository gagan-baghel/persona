package persona.feature.chat

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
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
import persona.core.contracts.CompactBoundary
import persona.core.contracts.ImagePayload
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.Resolution
import persona.core.contracts.Session
import persona.core.contracts.SessionCompaction
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantNotes
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.MemoryFile
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.Run
import persona.core.contracts.api.ScheduledTask
import persona.core.contracts.api.SessionsRepository
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.domain.lines.CONTEXT_TOO_LONG_CODE
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.IMAGE_LIMIT_CODE
import persona.core.domain.lines.LineItem
import persona.core.domain.lines.chatLines
import java.io.File

/**
 * 360dp Robolectric UI & visual regression tests for "Compact and send again" recovery
 * (`context_too_long` and `images_too_large`). Screenshots write to `-Dpersona.shots` (default `build/compact-resend-shots/`),
 * never committed to git.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class CompactResendUiTest {
    @get:Rule val rule = createComposeRule()

    private fun shotsDir(): File =
        File(System.getProperty("persona.shots") ?: "build/compact-resend-shots").also { it.mkdirs() }

    private fun stubManagement(onCompact: suspend (SessionKey) -> Unit = {}) = object : AssistantManagement {
        override suspend fun warm() = Unit
        override suspend fun endConversation(session: SessionKey) = Unit
        override suspend fun compactConversation(session: SessionKey) = onCompact(session)
        override suspend fun tasks() = emptyList<ScheduledTask>()
        override suspend fun saveTask(task: ScheduledTask) = task
        override suspend fun deleteTask(id: String) = Unit
        override suspend fun runTask(id: String) = SessionKey("box", "main")
        override suspend fun freshTask(id: String) = ScheduledTask(id)
        override suspend fun runs() = emptyList<Run>()
        override suspend fun notes() = AssistantNotes()
        override suspend fun setNotes(text: String) = Unit
        override suspend fun memory() = emptyList<MemoryFile>()
        override suspend fun saveMemory(name: String, content: String) = Unit
        override suspend fun deleteMemory(name: String) = Unit
    }

    @Test fun assistantContextTooLongShowsButtonCompactsAndResends() {
        val key = SessionKey("box", "main")
        val sent = mutableListOf<String>()
        var compacted = 0
        val sessionState = MutableStateFlow(
            listOf(
                Session(
                    machineId = key.machineId, sessionId = key.sessionId, title = "Persona",
                    assistant = true, status = "idle", state = "idle", turnErrorCode = CONTEXT_TOO_LONG_CODE,
                ),
            ),
        )
        val items = listOf(
            Item("u1", 1, role = "user", kind = "text", text = "Summarize our architecture plan", ts = "2026-12-07T12:00:00Z"),
            Item("e1", 2, role = "assistant", kind = "text", text = "API Error: 400 prompt length 1202961 exceeds max length 1040384", ts = "2026-12-07T12:00:05Z"),
        )
        val chats = object : ChatRepository {
            override fun observe(session: SessionKey) = MutableStateFlow(ChatSnapshot(items = items, loading = false))
            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int) = emptyList<Item>()
        }
        val sessions = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(Machine("box", "Mac", online = true)))
            override val sessions = sessionState
            override suspend fun refresh() = Unit
        }
        val sender = object : MessageSender {
            override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) {
                sent += text
            }
            override suspend fun send(
                session: SessionKey, text: String, clientMessageId: String, clearDraft: String?,
                launcher: String?, model: String?, via: String?, images: List<ImagePayload>,
            ) {
                sent += text
            }
        }
        val interactions = object : InteractionCenter {
            override val pending = MutableStateFlow(emptyList<Interaction>())
            override suspend fun refresh() = Unit
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
        }

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalHubFeatures provides setOf(ASSISTANT_COMPACT_FEATURE)) {
                    ChatScreen(
                        sessionKey = key, repository = chats, sender = sender, interactions = interactions,
                        sessions = sessions, onBack = {}, renderStyle = ChatRenderStyle.Assistant,
                        chrome = ChatChromeBindings(assistantManagement = stubManagement { compacted++ }),
                    )
                }
            }
        }

        rule.waitUntil(10_000) {
            rule.onAllNodesWithTag(COMPACT_AND_RESEND_BUTTON_TAG).fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNodeWithText("Compact and send again").assertIsDisplayed()
        rule.onNodeWithText("Retry").assertDoesNotExist()
        rule.onNodeWithTag(COMPACT_AND_RESEND_BUTTON_TAG).performClick()

        rule.waitUntil(10_000) { compacted == 1 }
        rule.onNodeWithText("Compacting…").assertIsDisplayed()

        // Complete assistant compaction -> original prompt is automatically resent.
        sessionState.value = listOf(
            sessionState.value.single().copy(
                compaction = SessionCompaction(state = "running", startedAt = "2026-12-07T12:01:00Z"),
            ),
        )
        rule.waitForIdle()
        sessionState.value = listOf(
            sessionState.value.single().copy(
                compaction = SessionCompaction(state = "done", startedAt = "2026-12-07T12:01:00Z", finishedAt = "2026-12-07T12:01:08Z"),
            ),
        )
        rule.waitUntil(10_000) { sent.isNotEmpty() }
        assertEquals(listOf("Summarize our architecture plan"), sent)
    }

    @Test fun terminalClaudeImagesTooLargeCompactsAndResendsWhileCodexHidesButton() {
        val key = SessionKey("box", "s1")
        val sent = mutableListOf<String>()
        val itemsFlow = MutableStateFlow(
            ChatSnapshot(
                items = listOf(
                    Item("u1", 1, role = "user", kind = "text", text = "Compare these screenshots", ts = "2026-12-07T12:00:00Z"),
                    Item("e1", 2, role = "assistant", kind = "text", text = "Request too large (max 32MB). Accumulated images pushed over limit.", ts = "2026-12-07T12:00:05Z"),
                ),
                loading = false,
            ),
        )
        val sessionState = MutableStateFlow(
            listOf(
                Session(
                    machineId = key.machineId, sessionId = key.sessionId, title = "Claude",
                    agent = "claude", status = "idle", state = "idle", turnErrorCode = IMAGE_LIMIT_CODE,
                ),
            ),
        )
        val chats = object : ChatRepository {
            override fun observe(session: SessionKey) = itemsFlow
            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int) = emptyList<Item>()
        }
        val sessions = object : SessionsRepository {
            override val machines = MutableStateFlow(listOf(Machine("box", "Mac", online = true)))
            override val sessions = sessionState
            override suspend fun refresh() = Unit
        }
        val sender = object : MessageSender {
            override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) {
                sent += text
            }
        }
        val interactions = object : InteractionCenter {
            override val pending = MutableStateFlow(emptyList<Interaction>())
            override suspend fun refresh() = Unit
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
        }

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                ChatScreen(
                    sessionKey = key, repository = chats, sender = sender, interactions = interactions,
                    sessions = sessions, onBack = {}, renderStyle = ChatRenderStyle.Agent,
                )
            }
        }

        // Switch to Codex first: button must disappear.
        sessionState.value = listOf(sessionState.value.single().copy(agent = "codex"))
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithTag(COMPACT_AND_RESEND_BUTTON_TAG).fetchSemanticsNodes().isEmpty())

        // Switch back to Claude terminal: button appears, sends /compact, then resends original prompt.
        sessionState.value = listOf(sessionState.value.single().copy(agent = "claude"))
        rule.waitUntil(10_000) {
            rule.onAllNodesWithTag(COMPACT_AND_RESEND_BUTTON_TAG).fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNodeWithTag(COMPACT_AND_RESEND_BUTTON_TAG).performClick()
        rule.waitUntil(10_000) { sent == listOf("/compact") }

        sessionState.value = listOf(sessionState.value.single().copy(status = "working", state = "working"))
        rule.waitForIdle()
        itemsFlow.value = itemsFlow.value.copy(
            items = itemsFlow.value.items + Item(
                "c1", 3, role = "assistant", kind = "notice", text = "上下文已压缩",
                compact = CompactBoundary(trigger = "manual"),
            ),
        )
        sessionState.value = listOf(sessionState.value.single().copy(status = "idle", state = "idle"))
        rule.waitUntil(10_000) { sent.size == 2 }
        assertEquals(listOf("/compact", "Compare these screenshots"), sent)
    }

    @Test fun capturesEnglish360dpLightAndDarkScreenshots() {
        captureCardShots("en")
    }

    @Config(qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test fun capturesChinese360dpLightAndDarkScreenshots() {
        captureCardShots("zh")
    }

    private fun captureCardShots(lang: String) {
        val contextError = chatLines(
            listOf(
                LineItem(
                    Item(
                        id = "e-ctx", seq = 2, role = "assistant", kind = "text",
                        text = "API Error: 400 prompt length 1202961 exceeds max length 1040384",
                        ts = "2026-12-07T12:00:05Z",
                    ),
                ),
            ),
        ).lines.last() as ChatLine.ApiError
        val imageError = chatLines(
            listOf(
                LineItem(
                    Item(
                        id = "e-img", seq = 4, role = "assistant", kind = "text",
                        text = "Request too large (max 32MB). Accumulated images and attachments pushed the request over the limit.",
                        ts = "2026-12-07T12:01:05Z",
                    ),
                ),
            ),
        ).lines.last() as ChatLine.ApiError
        val busyError = contextError.copy(item = contextError.item.copy(item = contextError.item.item.copy(id = "e-busy")))

        val baseRowActions = ChatRowActions(
            session = SessionKey("box", "main"),
            fullText = { "" },
            openPath = null,
            photos = null,
            pictures = { emptyList() },
            openImages = { _, _ -> },
            menu = null,
            retryLineId = null,
            onRetry = {},
        )

        var dark by mutableStateOf(false)
        var style by mutableStateOf(AppStyle.Glass)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Column(
                    Modifier
                        .testTag("compact-resend-cards")
                        .width(360.dp)
                        .background(PersonaTheme.palette.background)
                        .padding(Tokens.Space.l),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                ) {
                    CompositionLocalProvider(
                        LocalChatRowActions provides baseRowActions.copyWithCompact(
                            CompactResendAction(
                                lineId = contextError.id,
                                kind = CONTEXT_TOO_LONG_CODE,
                                offered = true,
                                phase = CompactResendPhase.Idle,
                            ),
                        ),
                    ) {
                        ApiErrorLine(contextError)
                    }
                    val unrecoverableCopy = stringResource(R.string.chat_compact_resend_unrecoverable)
                    CompositionLocalProvider(
                        LocalChatRowActions provides baseRowActions.copyWithCompact(
                            CompactResendAction(
                                lineId = imageError.id,
                                kind = IMAGE_LIMIT_CODE,
                                offered = true,
                                phase = CompactResendPhase.Idle,
                                errorMessage = unrecoverableCopy,
                            ),
                        ),
                    ) {
                        ApiErrorLine(imageError)
                    }
                    CompositionLocalProvider(
                        LocalChatRowActions provides baseRowActions.copyWithCompact(
                            CompactResendAction(
                                lineId = busyError.id,
                                kind = CONTEXT_TOO_LONG_CODE,
                                offered = true,
                                phase = CompactResendPhase.Compacting,
                            ),
                        ),
                    ) {
                        ApiErrorLine(busyError)
                    }
                }
            }
        }

        val out = shotsDir()
        for (night in listOf(false, true)) {
            rule.runOnIdle { style = AppStyle.Glass; dark = night }
            rule.waitForIdle()
            val bitmap = rule.onNodeWithTag("compact-resend-cards").captureToImage().asAndroidBitmap()
            File(out, "compact-resend-$lang-glass-${if (night) "dark" else "light"}.png").outputStream().use {
                bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)
            }
        }
    }

    private fun ChatRowActions.copyWithCompact(action: CompactResendAction) = ChatRowActions(
        session = session,
        fullText = fullText,
        openPath = openPath,
        paths = paths,
        photos = photos,
        pictures = pictures,
        openImages = openImages,
        menu = menu,
        retryLineId = retryLineId,
        onRetry = onRetry,
        imageDescription = imageDescription,
        thumbnails = thumbnails,
        viewerImage = viewerImage,
        exhausted = exhausted,
        replyImages = replyImages,
        localImages = localImages,
        onRetryEmpty = onRetryEmpty,
        emptyRetryLineId = emptyRetryLineId,
        compactResend = action,
    )
}
