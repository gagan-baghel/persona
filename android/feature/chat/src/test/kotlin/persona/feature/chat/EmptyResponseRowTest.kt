package persona.feature.chat

import androidx.compose.foundation.layout.Column
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import android.content.res.Configuration
import java.util.Locale
import org.junit.Test
import org.robolectric.RuntimeEnvironment
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.Resolution
import persona.core.contracts.Session
import persona.core.contracts.SessionCapabilities
import persona.core.contracts.SessionCompaction
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.generated.AgentPhase
import persona.core.contracts.generated.AgentView
import persona.core.contracts.generated.ReasonHostUnknown
import persona.core.contracts.generated.ReasonSeen
import persona.core.designsystem.PersonaTheme
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.EmptyResponseGuards
import persona.core.domain.lines.LineItem
import java.time.Instant

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp")
class EmptyResponseRowTest {
    @get:Rule val rule = createComposeRule()

    private val key = SessionKey("macbook", "s1")
    private val oldTime = Instant.now().minusSeconds(300)
    private val unansweredItems = listOf(
        Item("u1#0", 1, role = "user", kind = "text", text = "Summarize the changes", ts = oldTime.toString()),
        Item("t2#0", 2, role = "assistant", kind = "thinking", text = "Checking files", ts = oldTime.plusSeconds(2).toString()),
    )
    private val answeredItems = unansweredItems + Item(
        "a3#0",
        3,
        role = "assistant",
        kind = "text",
        text = "Here is the summary.",
        ts = oldTime.plusSeconds(4).toString(),
    )

    private fun idleSession() = Session(
        machineId = key.machineId,
        sessionId = key.sessionId,
        title = "Review",
        status = "idle",
        state = "idle",
        view = AgentView(AgentPhase.Idle, ReasonSeen(), rank = 40),
    )

    private fun texts(): List<String> = rule.onAllNodes(SemanticsMatcher("any") { true }, useUnmergedTree = true)
        .fetchSemanticsNodes()
        .flatMap { node ->
            node.config.getOrNull(SemanticsProperties.Text).orEmpty().map { it.text } +
                node.config.getOrNull(SemanticsProperties.ContentDescription).orEmpty()
        }

    private fun waitFor(what: String, condition: (List<String>) -> Boolean): List<String> {
        val deadline = System.currentTimeMillis() + 30_000
        while (true) {
            rule.waitForIdle()
            val shown = texts()
            if (condition(shown)) return shown
            check(System.currentTimeMillis() < deadline) { "$what never matched; shown=$shown" }
            Thread.sleep(20)
        }
    }

    private fun mountChat(
        initialSession: Session,
        initialSnapshot: ChatSnapshot = ChatSnapshot(items = unansweredItems, loading = false, verified = true),
        initialInteractions: List<Interaction> = emptyList(),
    ): Harness {
        val sessionsFlow = MutableStateFlow(listOf(initialSession))
        val snapshotFlow = MutableStateFlow(initialSnapshot)
        val interactionsFlow = MutableStateFlow(initialInteractions)
        val sent = mutableListOf<String>()
        val sessions = object : SessionsRepository {
            override val machines = MutableStateFlow(emptyList<Machine>())
            override val sessions = sessionsFlow
            override suspend fun refresh() = Unit
        }
        val chats = object : ChatRepository {
            override fun observe(session: SessionKey) = snapshotFlow
            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int): List<Item> = emptyList()
        }
        val sender = object : MessageSender {
            override val outbox = MutableStateFlow(emptyList<OutboxMessage>())
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) {
                sent += text
            }
        }
        val interactions = object : InteractionCenter {
            override val pending = interactionsFlow
            override suspend fun refresh() = Unit
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
        }
        rule.setContent { ChatScreen(key, chats, sender, interactions, sessions, onBack = {}) }
        return Harness(sessionsFlow, snapshotFlow, interactionsFlow, sent)
    }

    private class Harness(
        val sessions: MutableStateFlow<List<Session>>,
        val snapshot: MutableStateFlow<ChatSnapshot>,
        val interactions: MutableStateFlow<List<Interaction>>,
        val sent: MutableList<String>,
    )

    @Test fun emptyResponseRowRetriesOnlyMatchingTrailingLineAndHandlesTruncatedRecovery() {
        val sent = mutableListOf<String>()
        var failFullText = false
        val earlierLine = ChatLine.EmptyResponse(
            id = "empty-u1#0",
            user = LineItem(Item("u1#0", 1, role = "user", kind = "text", text = "Check this")),
        )
        val trailingLine = ChatLine.EmptyResponse(
            id = "empty-u2#0",
            user = LineItem(Item("u2#0", 2, role = "user", kind = "text", text = "Short...", fullSize = 9000)),
        )
        val actions = ChatRowActions(
            session = key,
            fullText = {
                if (failFullText) error("network error")
                "Full recovered original prompt"
            },
            openPath = null,
            photos = null,
            pictures = { emptyList() },
            openImages = { _, _ -> },
            menu = null,
            retryLineId = null,
            onRetry = {},
            onRetryEmpty = { sent += it },
            emptyRetryLineId = trailingLine.id,
        )

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                CompositionLocalProvider(LocalChatRowActions provides actions) {
                    Column {
                        EmptyResponseRow(earlierLine)
                        EmptyResponseRow(trailingLine)
                    }
                }
            }
        }

        val retries = rule.onAllNodes(SemanticsMatcher("Retry") { node ->
            node.config.getOrNull(SemanticsProperties.Text).orEmpty().any { it.text == "Retry" }
        })
        // Only the trailing line matching emptyRetryLineId offers Retry; earlier empty row has none.
        assertEquals(1, retries.fetchSemanticsNodes().size)

        retries[0].performClick()
        waitFor("full text retry") { sent.size == 1 }
        assertEquals("Full recovered original prompt", sent[0])

        failFullText = true
        retries[0].performClick()
        waitFor("recover failed label") { shown -> "Couldn't recover the original message" in shown }
    }

    @Test fun chatScreenShowsEmptyResponseAndResendsOnRetryTap() {
        val h = mountChat(idleSession())
        waitFor("empty response fallback") { shown -> "No response returned" in shown && "Retry" in shown }
        rule.onNodeWithTag(EMPTY_RESPONSE_ROW_TAG).assertIsDisplayed()

        rule.onNodeWithText("Retry").performClick()
        waitFor("retry sent") { h.sent.isNotEmpty() }
        assertEquals(listOf("Summarize the changes"), h.sent)
    }

    @Test fun suppressesEmptyResponseWhileStatusUnknownOrReasonHostUnknownThenRestoresOnIdle() {
        // 1) Legacy status == "unknown" without view.
        val h = mountChat(Session(key.machineId, key.sessionId, title = "Review", status = "unknown"))
        waitFor("user message visible") { shown -> "Summarize the changes" in shown }
        val unknownTexts = texts()
        assertFalse(unknownTexts.toString(), "No response returned" in unknownTexts)
        assertFalse(unknownTexts.toString(), "Retry" in unknownTexts)

        // 2) AgentView ReasonHostUnknown even while status/state read idle (#17708).
        h.sessions.value = listOf(
            idleSession().copy(view = AgentView(AgentPhase.Idle, ReasonHostUnknown(), rank = 41)),
        )
        rule.waitForIdle()
        val hostUnknownTexts = texts()
        assertFalse(hostUnknownTexts.toString(), "No response returned" in hostUnknownTexts)
        assertFalse(hostUnknownTexts.toString(), "Retry" in hostUnknownTexts)

        // 3) Settling to idle + ReasonSeen with genuinely no reply restores EmptyResponse and Retry.
        h.sessions.value = listOf(idleSession())
        waitFor("empty response restored") { shown -> "No response returned" in shown && "Retry" in shown }
    }

    @Test fun suppressesEmptyResponseWhileNeedsYouCompactingOrCachedPage() {
        // Starts on a cached (unverified) page (#16304): must not show EmptyResponse.
        val h = mountChat(
            idleSession(),
            initialSnapshot = ChatSnapshot(items = unansweredItems, loading = false, verified = false),
        )
        waitFor("cached user message") { shown -> "Summarize the changes" in shown }
        assertFalse("No response returned" in texts())

        // Verified page lands while session is in needs_you (#17298): still suppressed.
        h.sessions.value = listOf(idleSession().copy(state = "needs_you", pendingInteractions = 1))
        h.snapshot.value = ChatSnapshot(items = unansweredItems, loading = false, verified = true)
        rule.waitForIdle()
        assertFalse("No response returned" in texts())

        // Session leaves needs_you but compaction is running: still suppressed.
        h.sessions.value = listOf(idleSession().copy(compaction = SessionCompaction(state = "running")))
        rule.waitForIdle()
        assertFalse("No response returned" in texts())

        // Compaction finishes with no reply: EmptyResponse + Retry appear.
        h.sessions.value = listOf(idleSession().copy(compaction = SessionCompaction(state = "done")))
        waitFor("empty response after compaction") { shown -> "No response returned" in shown && "Retry" in shown }
    }

    @Test fun normalAnsweredTurnNeverShowsEmptyResponse() {
        mountChat(
            idleSession(),
            initialSnapshot = ChatSnapshot(items = answeredItems, loading = false, verified = true),
        )
        waitFor("normal reply") { shown -> "Here is the summary." in shown }
        val shown = texts()
        assertFalse(shown.toString(), "No response returned" in shown)
        assertFalse(shown.toString(), "Retry" in shown)
    }

    @Test fun canRetryEmptyResponseHonorsEverySuppressionCondition() {
        val clear = EmptyResponseGuards()
        assertTrue(canRetryEmptyResponse(false, true, false, clear, false, false, false))
        assertFalse(canRetryEmptyResponse(true, true, false, clear, false, false, false))
        assertFalse(canRetryEmptyResponse(false, false, false, clear, false, false, false))
        assertFalse(canRetryEmptyResponse(false, true, true, clear, false, false, false))
        assertFalse(canRetryEmptyResponse(false, true, false, EmptyResponseGuards(stale = true), false, false, false))
        assertFalse(canRetryEmptyResponse(false, true, false, EmptyResponseGuards(needsYou = true), false, false, false))
        assertFalse(canRetryEmptyResponse(false, true, false, EmptyResponseGuards(statusUnknown = true), false, false, false))
        assertFalse(canRetryEmptyResponse(false, true, false, EmptyResponseGuards(compacting = true), false, false, false))
        assertFalse(canRetryEmptyResponse(false, true, false, EmptyResponseGuards(streaming = true), false, false, false))
        assertFalse(canRetryEmptyResponse(false, true, false, clear, true, false, false))
        assertFalse(canRetryEmptyResponse(false, true, false, clear, false, true, false))
        assertFalse(canRetryEmptyResponse(false, true, false, clear, false, false, true))

        // Stopped agent session has canSend = false and isStoppedAgent = true.
        val stopped = Session(
            "m1",
            "s1",
            status = "offline",
            capabilities = SessionCapabilities(read = true, terminal = true, send = false),
        )
        assertFalse(canRetryEmptyResponse(false, true, false, clear, stopped.capabilities != null && !stopped.capabilities!!.send, false, false))
    }

    @Test fun workingViewSuppressesRetryOnEarlierEmptyTurnAndStripsViewErrors() {
        val items = listOf(
            Item(id = "u1#0", seq = 1, role = "user", kind = "text", text = "Earlier unanswered"),
            Item(id = "u2#0", seq = 2, role = "user", kind = "text", text = "Latest running"),
        )
        val workingSession = Session(
            machineId = key.machineId,
            sessionId = key.sessionId,
            status = "idle",
            state = "idle",
            view = AgentView(phase = AgentPhase.Working, rank = 10),
        )
        mountChat(
            workingSession,
            initialSnapshot = ChatSnapshot(items = items, loading = false, verified = true),
        )
        waitFor("earlier empty row shown without retry while working view is active") { shown ->
            "No response returned" in shown
        }
        assertFalse(texts().toString(), "Retry" in texts())

        // Verify <persona-view-errors> wrapper is stripped on direct retry.
        val cleaned = cleanRetryText("<persona-view-errors>\nfailed check\n</persona-view-errors>  Real prompt  ")
        assertEquals("Real prompt", cleaned)
    }

    @Test fun localizedStringsResolveForEnZhAndJa() {
        val base = RuntimeEnvironment.getApplication()
        fun str(locale: Locale, id: Int): String {
            val cfg = Configuration(base.resources.configuration).apply { setLocale(locale) }
            return base.createConfigurationContext(cfg).getString(id)
        }
        assertEquals("No response returned", str(Locale.ENGLISH, R.string.chat_empty_response_no_response))
        assertEquals("Retry", str(Locale.ENGLISH, R.string.chat_empty_response_retry))
        assertEquals("未返回正文", str(Locale.SIMPLIFIED_CHINESE, R.string.chat_empty_response_no_response))
        assertEquals("重试", str(Locale.SIMPLIFIED_CHINESE, R.string.chat_empty_response_retry))
        assertEquals("応答がありませんでした", str(Locale.JAPANESE, R.string.chat_empty_response_no_response))
        assertEquals("再試行", str(Locale.JAPANESE, R.string.chat_empty_response_retry))
    }
}
