package persona.feature.chat

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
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
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatAction
import persona.core.contracts.api.ChatActionResult
import persona.core.contracts.api.ChatActions
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.QuestionReadsResult
import persona.core.contracts.api.QuestionReadsSnapshot
import persona.core.contracts.api.SessionsRepository
import persona.core.navigation.MessageJumps
import java.util.concurrent.CopyOnWriteArrayList

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class ChatScreenQuestionReadsUiTest {
    @get:Rule val rule = createComposeRule()

    private class RecordingQuestionReadsActions(
        private val initialBySession: Map<SessionKey, QuestionReadsSnapshot> = emptyMap(),
    ) : ChatActions {
        val loads = CopyOnWriteArrayList<SessionKey>()
        val posts = CopyOnWriteArrayList<Pair<SessionKey, List<String>>>()

        override suspend fun isMuted(session: Session) = false
        override suspend fun execute(session: Session, action: ChatAction) = ChatActionResult.Done
        override suspend fun verify(session: Session, action: ChatAction) = ChatActionResult.Done

        override suspend fun questionReads(session: SessionKey): QuestionReadsResult<QuestionReadsSnapshot> {
            loads += session
            val snap = initialBySession[session] ?: QuestionReadsSnapshot(since = "2026-11-01T00:00:00Z", ids = emptyList())
            return QuestionReadsResult.Ok(snap)
        }

        override suspend fun markQuestionsRead(session: SessionKey, ids: List<String>): QuestionReadsResult<Unit> {
            posts += session to ids
            return QuestionReadsResult.Ok(Unit)
        }
    }

    private fun fixture(
        snapshotsBySession: Map<SessionKey, MutableStateFlow<ChatSnapshot>>,
        sessionsList: List<Session>,
    ): Triple<ChatRepository, SessionsRepository, Pair<MessageSender, InteractionCenter>> {
        val chats = object : ChatRepository {
            override fun observe(session: SessionKey) = snapshotsBySession.getValue(session)
            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int) = emptyList<Item>()
        }
        val sessions = object : SessionsRepository {
            override val machines = MutableStateFlow(sessionsList.map { Machine(it.machineId, "Mac", online = true) }.distinctBy { it.id })
            override val sessions = MutableStateFlow(sessionsList)
            override suspend fun refresh() = Unit
        }
        val sender = object : MessageSender {
            override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
        }
        val interactions = object : InteractionCenter {
            override val pending = MutableStateFlow(emptyList<Interaction>())
            override suspend fun refresh() = Unit
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
        }
        return Triple(chats, sessions, sender to interactions)
    }

    @Test fun chatScreenLoadsAndMarksVisibleCompletedAnswersWhileSkippingUnansweredAndIsolatingSwitches() {
        val keyA = SessionKey("mac-1", "conv-a")
        val keyB = SessionKey("mac-1", "conv-b")
        val snapA = MutableStateFlow(
            ChatSnapshot(
                items = listOf(
                    Item(id = "q-a1#0", seq = 1, ts = "2026-11-01T10:00:00Z", role = "user", kind = "text", text = "Question A1"),
                    Item(id = "ans-a1", seq = 2, ts = "2026-11-01T10:00:05Z", role = "assistant", kind = "text", text = "Answer A1"),
                    // New unanswered turn: must never be marked read.
                    Item(id = "q-a2#0", seq = 3, ts = "2026-11-01T10:01:00Z", role = "user", kind = "text", text = "Unanswered A2"),
                ),
                loading = false,
                verified = true,
            ),
        )
        val snapB = MutableStateFlow(
            ChatSnapshot(
                items = listOf(
                    Item(id = "q-b1#0", seq = 1, ts = "2026-11-01T10:05:00Z", role = "user", kind = "text", text = "Question B1"),
                    Item(id = "ans-b1", seq = 2, ts = "2026-11-01T10:05:05Z", role = "assistant", kind = "text", text = "Answer B1"),
                ),
                loading = false,
                verified = true,
            ),
        )
        val (chats, sessions, pair) = fixture(
            snapshotsBySession = mapOf(keyA to snapA, keyB to snapB),
            sessionsList = listOf(
                Session(keyA.machineId, keyA.sessionId, title = "Chat A", status = "idle", assistant = true),
                Session(keyB.machineId, keyB.sessionId, title = "Chat B", status = "idle", assistant = true),
            ),
        )
        val actions = RecordingQuestionReadsActions()
        var currentKey by mutableStateOf(keyA)

        rule.setContent {
            ChatScreen(
                sessionKey = currentKey,
                repository = chats,
                sender = pair.first,
                interactions = pair.second,
                sessions = sessions,
                onBack = {},
                chrome = ChatChromeBindings(actions = actions),
                renderStyle = ChatRenderStyle.Assistant,
            )
        }

        rule.waitUntil(timeoutMillis = 5_000) {
            actions.posts.any { (session, ids) -> session == keyA && "q-a1" in ids }
        }
        assertTrue(keyA in actions.loads)
        assertFalse(actions.posts.any { (_, ids) -> "q-a2" in ids })

        // Switch conversation: session B loads and syncs only its own completed answer.
        rule.runOnUiThread { currentKey = keyB }
        rule.waitUntil(timeoutMillis = 5_000) {
            actions.posts.any { (session, ids) -> session == keyB && "q-b1" in ids }
        }
        assertTrue(keyB in actions.loads)
        assertFalse(actions.posts.any { (session, ids) -> session == keyB && "q-a1" in ids })
        assertFalse(actions.posts.any { (session, ids) -> session == keyA && "q-b1" in ids })
    }

    @Test fun coveredChatSuppressesReadsUntilUncoveredAndJumpToAnswerMarksRead() {
        val key = SessionKey("mac-1", "conv-jump")
        // Build enough earlier turns so the jumped-to target starts scrolled off-screen.
        val items = buildList {
            add(Item(id = "q-old#0", seq = 1, ts = "2026-11-01T10:00:00Z", role = "user", kind = "text", text = "Early question"))
            add(Item(id = "ans-old", seq = 2, ts = "2026-11-01T10:00:05Z", role = "assistant", kind = "text", text = "Early answer"))
            for (i in 1..25) {
                val base = i * 2 + 1
                add(Item(id = "q-$i#0", seq = base, ts = "2026-11-01T10:01:00Z", role = "user", kind = "text", text = "Filler question $i"))
                add(
                    Item(
                        id = "ans-$i",
                        seq = base + 1,
                        ts = "2026-11-01T10:01:05Z",
                        role = "assistant",
                        kind = "text",
                        text = "Filler answer $i\nLine 2\nLine 3\nLine 4",
                    ),
                )
            }
        }
        val snap = MutableStateFlow(ChatSnapshot(items = items, loading = false, verified = true))
        val (chats, sessions, pair) = fixture(
            snapshotsBySession = mapOf(key to snap),
            sessionsList = listOf(Session(key.machineId, key.sessionId, title = "Jump Chat", status = "idle", assistant = true)),
        )
        val actions = RecordingQuestionReadsActions()
        var covered by mutableStateOf(true)

        rule.setContent {
            ChatScreen(
                sessionKey = key,
                repository = chats,
                sender = pair.first,
                interactions = pair.second,
                sessions = sessions,
                onBack = {},
                chrome = ChatChromeBindings(actions = actions, covered = covered),
                renderStyle = ChatRenderStyle.Assistant,
            )
        }
        rule.waitForIdle()
        // While covered/inactive, no GET or POST is sent.
        assertEquals(0, actions.loads.size)
        assertEquals(0, actions.posts.size)

        // Uncover and jump straight to the off-screen early answer.
        rule.runOnUiThread {
            covered = false
            MessageJumps.request(key.machineId, key.sessionId, "ans-old")
        }
        rule.waitUntil(timeoutMillis = 5_000) {
            actions.posts.any { (session, ids) -> session == key && "q-old" in ids }
        }
        assertTrue(key in actions.loads)
    }
}
