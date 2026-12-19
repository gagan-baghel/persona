package persona.feature.chat

import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.time.Instant
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.Resolution
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatRepository
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.generated.AgentPhase
import persona.core.contracts.generated.AgentView
import persona.core.contracts.generated.ReasonSeen
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.ChatRow
import persona.core.domain.lines.LineItem

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp")
class EmptyResponseConfirmationTest {
    @get:Rule val rule = createComposeRule()

    private val key = SessionKey("macbook", "s-confirm")
    private val baseTime = Instant.now().minusSeconds(120)

    private fun idleSession() = Session(
        machineId = key.machineId,
        sessionId = key.sessionId,
        title = "Confirm",
        status = "idle",
        state = "idle",
        view = AgentView(AgentPhase.Idle, ReasonSeen(), rank = 40),
    )

    private fun workingSession() = idleSession().copy(
        status = "working",
        state = "working",
        view = AgentView(AgentPhase.Working, ReasonSeen(), rank = 10),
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
        initialSnapshot: ChatSnapshot,
        style: AppStyle = AppStyle.Glass,
        onConfirmLatest: suspend (MutableStateFlow<ChatSnapshot>) -> Unit = {},
    ): Harness {
        val sessionsFlow = MutableStateFlow(listOf(initialSession))
        val snapshotFlow = MutableStateFlow(initialSnapshot)
        val outboxFlow = MutableStateFlow<List<OutboxMessage>>(emptyList())
        val confirmCalls = AtomicInteger(0)
        val sessions = object : SessionsRepository {
            override val machines = MutableStateFlow(emptyList<Machine>())
            override val sessions = sessionsFlow
            override suspend fun refresh() = Unit
        }
        val chats = object : ChatRepository {
            override fun observe(session: SessionKey) = snapshotFlow
            override suspend fun loadOlder(session: SessionKey) = Unit
            override suspend fun expandFold(session: SessionKey, fromSeq: Int, toSeq: Int): List<Item> = emptyList()
            override suspend fun confirmLatest(session: SessionKey) {
                confirmCalls.incrementAndGet()
                onConfirmLatest(snapshotFlow)
            }
        }
        val sender = object : MessageSender {
            override val outbox = outboxFlow
            override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
        }
        val interactions = object : InteractionCenter {
            override val pending = MutableStateFlow<List<Interaction>>(emptyList())
            override suspend fun refresh() = Unit
            override suspend fun resolve(id: String, resolution: Resolution) = Unit
        }
        rule.setContent {
            PersonaTheme(style = style, reduceMotion = true) {
                ChatScreen(key, chats, sender, interactions, sessions, onBack = {})
            }
        }
        return Harness(sessionsFlow, snapshotFlow, outboxFlow, confirmCalls)
    }

    private class Harness(
        val sessions: MutableStateFlow<List<Session>>,
        val snapshot: MutableStateFlow<ChatSnapshot>,
        val outbox: MutableStateFlow<List<OutboxMessage>>,
        val confirmCalls: AtomicInteger,
    )

    @Test
    fun pureHelpersMaskSupersededEmptyTurnsAndGateTrailingOnlyRetry() {
        val u1 = LineItem(Item("u1#0", 1, role = "user", kind = "text", text = "First"))
        val u2 = LineItem(Item("u2#0", 2, role = "user", kind = "text", text = "Second"))
        val a2 = LineItem(Item("a2#0", 3, role = "assistant", kind = "text", text = "Answer 2"))
        val empty1 = ChatLine.EmptyResponse("empty-u1#0", u1)
        val empty2 = ChatLine.EmptyResponse("empty-u2#0", u2)

        val pushedOff = listOf(ChatLine.Row(ChatRow("user", u1)), empty1, ChatLine.Row(ChatRow("user", u2)), ChatLine.Row(ChatRow("reply", a2)))
        assertEquals(listOf("empty-u1#0|u1#0"), unconfirmedEmptyResponses(pushedOff) { it == "u1#0" })
        assertEquals(pushedOff - empty1, withoutEmptyResponses(pushedOff, setOf("empty-u1#0|u1#0")))
        assertNull(emptyRetryLine(pushedOff, canRetry = true))

        val bothEmpty = listOf(ChatLine.Row(ChatRow("user", u1)), empty1, ChatLine.Row(ChatRow("user", u2)), empty2)
        assertEquals("empty-u2#0", emptyRetryLine(bothEmpty, canRetry = true))
        assertNull(emptyRetryLine(bothEmpty, canRetry = false))
    }

    private fun assertHistoricalEmptyHasNoRetryAndZeroRereads(style: AppStyle) {
        val items = listOf(
            Item("u1#0", 1, role = "user", kind = "text", text = "Old unanswered question", ts = baseTime.toString()),
            Item("t1#0", 2, role = "assistant", kind = "thinking", text = "Old thinking", ts = baseTime.plusSeconds(1).toString()),
            Item("u2#0", 3, role = "user", kind = "text", text = "Follow-up question", ts = baseTime.plusSeconds(10).toString()),
            Item("a2#0", 4, role = "assistant", kind = "text", text = "Follow-up reply", ts = baseTime.plusSeconds(12).toString()),
        )
        val h = mountChat(
            initialSession = idleSession(),
            initialSnapshot = ChatSnapshot(items = items, loading = false, verified = true, pageEpoch = 1L),
            style = style,
        )
        waitFor("$style shows historical empty without retry") { shown ->
            "Follow-up reply" in shown && "No response returned" in shown
        }
        val shown = texts()
        assertFalse("$style must never expose Retry on historical empty turn: $shown", "Retry" in shown)
        assertEquals("$style opened already idle must perform zero confirmLatest reads", 0, h.confirmCalls.get())
    }

    @Test fun historicalEmptyTurnNeverShowsRetryInGlassAndIdleOpenDoesZeroRereads() =
        assertHistoricalEmptyHasNoRetryAndZeroRereads(AppStyle.Glass)

    @Test fun historicalEmptyTurnNeverShowsRetryInBriefAndIdleOpenDoesZeroRereads() =
        assertHistoricalEmptyHasNoRetryAndZeroRereads(AppStyle.Brief)

    @Test fun historicalEmptyTurnNeverShowsRetryInBoardAndIdleOpenDoesZeroRereads() =
        assertHistoricalEmptyHasNoRetryAndZeroRereads(AppStyle.Board)

    @Test
    fun nextMessageDuringInFlightIdleConfirmationKeepsEarlierTurnProtected() {
        val gate = CompletableDeferred<Unit>()
        val u1 = Item("u1#0", 1, role = "user", kind = "text", text = "First question", ts = baseTime.toString())
        val t1 = Item("t1#0", 2, role = "assistant", kind = "thinking", text = "Checking", ts = baseTime.plusSeconds(1).toString())
        val u2 = Item("u2#0", 3, role = "user", kind = "text", text = "Follow-up while confirming", ts = baseTime.plusSeconds(4).toString())
        val recoveredBody = "Recovered first answer after follow-up arrived mid-confirm."
        val a1 = Item("t1#1", 2, role = "assistant", kind = "text", text = recoveredBody, ts = baseTime.plusSeconds(2).toString())

        val h = mountChat(
            initialSession = workingSession(),
            initialSnapshot = ChatSnapshot(items = listOf(u1, t1), loading = false, verified = true, pageEpoch = 1L),
            onConfirmLatest = { flow ->
                gate.await()
                val current = flow.value.items
                val withAnswer = if (current.any { it.id == u2.id }) listOf(u1, t1, a1, u2) else listOf(u1, t1, a1)
                flow.value = flow.value.copy(items = withAnswer, pageEpoch = flow.value.pageEpoch + 1L, liveUpdatedAfterPage = false)
            },
        )
        waitFor("turn one live") { "First question" in it }

        // Turn 1 settles to idle -> trailing confirmation starts and waits on gate.
        h.sessions.value = listOf(idleSession())
        waitFor("trailing confirm started") { h.confirmCalls.get() >= 1 }
        assertFalse("No response returned" in texts())

        // User sends Turn 2 while Turn 1's confirmation is still in flight.
        h.snapshot.value = h.snapshot.value.copy(items = listOf(u1, t1, u2), liveUpdatedAfterPage = true)
        h.sessions.value = listOf(workingSession())
        waitFor("turn two shown") { "Follow-up while confirming" in it }
        assertFalse("Earlier turn must stay masked while confirming", "No response returned" in texts())

        gate.complete(Unit)
        waitFor("first answer recovered") { recoveredBody in it }
        assertFalse("No response returned" in texts())
    }

    @Test
    fun trailingLiveTurnRecoversBodyViaConfirmLatestWithoutFlashingEmptyResponse() {
        val gate = CompletableDeferred<Unit>()
        val liveItems = listOf(
            Item("u1#0", 1, role = "user", kind = "text", text = "Summarize everything", ts = baseTime.toString()),
            Item("t1#0", 2, role = "assistant", kind = "thinking", text = "Drafting reply", ts = baseTime.plusSeconds(1).toString()),
        )
        val recoveredBody = "Recovered final reply after full-page confirmation."
        val recoveredItems = liveItems + Item(
            "t1#1",
            2,
            role = "assistant",
            kind = "text",
            text = recoveredBody,
            ts = baseTime.plusSeconds(2).toString(),
        )
        val h = mountChat(
            initialSession = workingSession(),
            initialSnapshot = ChatSnapshot(items = liveItems, loading = false, verified = true, pageEpoch = 1L),
            onConfirmLatest = { flow ->
                gate.await()
                flow.value = flow.value.copy(items = recoveredItems, pageEpoch = 2L, liveUpdatedAfterPage = false)
            },
        )
        waitFor("live user message shown") { "Summarize everything" in it }

        // Turn settles to idle while body is not in client items yet.
        h.sessions.value = listOf(idleSession())
        waitFor("confirmLatest triggered") { h.confirmCalls.get() == 1 }
        assertFalse("Must hide No response returned while confirming", "No response returned" in texts())

        // Full-page reread returns the persisted reply.
        gate.complete(Unit)
        waitFor("recovered reply shown") { recoveredBody in it }
        assertFalse("No response returned" in texts())
        assertEquals(1, h.confirmCalls.get())
    }

    @Test
    fun supersededLiveTurnPushedOffEndByNextMessageConfirmsAndRecoversReply() {
        val gate = CompletableDeferred<Unit>()
        val u1 = Item("u1#0", 1, role = "user", kind = "text", text = "Turn one prompt", ts = baseTime.toString())
        val t1 = Item("t1#0", 2, role = "assistant", kind = "thinking", text = "Step one", ts = baseTime.plusSeconds(1).toString())
        val u2 = Item("u2#0", 3, role = "user", kind = "text", text = "Turn two prompt", ts = baseTime.plusSeconds(5).toString())
        val recoveredBody = "Turn one persisted 516-char body recovered cleanly."
        val a1 = Item("t1#1", 2, role = "assistant", kind = "text", text = recoveredBody, ts = baseTime.plusSeconds(2).toString())

        val h = mountChat(
            initialSession = workingSession(),
            initialSnapshot = ChatSnapshot(items = listOf(u1, t1), loading = false, verified = true, pageEpoch = 1L),
            onConfirmLatest = { flow ->
                gate.await()
                flow.value = flow.value.copy(items = listOf(u1, t1, a1, u2), pageEpoch = 2L, liveUpdatedAfterPage = false)
            },
        )
        waitFor("turn one visible while live") { "Turn one prompt" in it }

        // Next message lands while hub keeps working, pushing Turn 1 off the end without its reply in hand.
        h.snapshot.value = h.snapshot.value.copy(items = listOf(u1, t1, u2), liveUpdatedAfterPage = true)
        waitFor("turn two shown and confirm triggered") { "Turn two prompt" in it && h.confirmCalls.get() == 1 }
        assertFalse("Superseded turn must not flash No response returned while confirming", "No response returned" in texts())

        gate.complete(Unit)
        waitFor("turn one reply recovered") { recoveredBody in it }
        assertFalse("No response returned" in texts())
        assertEquals(1, h.confirmCalls.get())
    }

    @Test
    fun genuinelyEmptySupersededTurnShowsNoResponseWithoutRetryAndDoesNotLoop() {
        val u1 = Item("u1#0", 1, role = "user", kind = "text", text = "Empty turn one", ts = baseTime.toString())
        val t1 = Item("t1#0", 2, role = "assistant", kind = "thinking", text = "Thinking only", ts = baseTime.plusSeconds(1).toString())
        val u2 = Item("u2#0", 3, role = "user", kind = "text", text = "Second prompt", ts = baseTime.plusSeconds(5).toString())
        val a2 = Item("a2#0", 4, role = "assistant", kind = "text", text = "Second reply", ts = baseTime.plusSeconds(6).toString())

        val h = mountChat(
            initialSession = workingSession(),
            initialSnapshot = ChatSnapshot(items = listOf(u1, t1), loading = false, verified = true, pageEpoch = 1L),
            onConfirmLatest = { flow ->
                flow.value = flow.value.copy(pageEpoch = flow.value.pageEpoch + 1L, liveUpdatedAfterPage = false)
            },
        )
        waitFor("turn one visible while live") { "Empty turn one" in it }

        // Turn 2 completes while Turn 1 truly has no assistant reply.
        h.snapshot.value = h.snapshot.value.copy(items = listOf(u1, t1, u2, a2), liveUpdatedAfterPage = true)
        h.sessions.value = listOf(idleSession())

        // Confirming reread runs immediately while the 1s settle grace holds back "No response returned".
        waitFor("superseded confirm ran") { shown -> "Second reply" in shown && h.confirmCalls.get() == 1 }
        assertFalse("Must hold back No response returned during settle grace", "No response returned" in texts())

        // Advance past the 1s settle grace -> No response returned appears on Turn 1 without Retry or looping.
        rule.mainClock.advanceTimeBy(EMPTY_TURN_SETTLE_MILLIS + 100L)
        waitFor("genuinely empty superseded turn revealed") { shown ->
            "Second reply" in shown && "No response returned" in shown
        }
        assertFalse("Historical empty turn must never show Retry", "Retry" in texts())
        assertEquals(1, h.confirmCalls.get())
    }

    @Test
    fun genuinelyEmptyTrailingTurnRevealsWithRetryAfterConfirmAndGraceWithoutLooping() {
        val u1 = Item("u1#0", 1, role = "user", kind = "text", text = "Trailing empty prompt", ts = baseTime.toString())
        val t1 = Item("t1#0", 2, role = "assistant", kind = "thinking", text = "Thinking only", ts = baseTime.plusSeconds(1).toString())

        val h = mountChat(
            initialSession = workingSession(),
            initialSnapshot = ChatSnapshot(items = listOf(u1, t1), loading = false, verified = true, pageEpoch = 1L),
            onConfirmLatest = { flow ->
                flow.value = flow.value.copy(pageEpoch = flow.value.pageEpoch + 1L, liveUpdatedAfterPage = false)
            },
        )
        waitFor("live prompt shown") { "Trailing empty prompt" in it }

        // Settle to idle with no persisted reply: confirm runs once, grace hides EmptyResponse until 1s elapses.
        h.sessions.value = listOf(idleSession())
        waitFor("trailing confirm ran once") { h.confirmCalls.get() == 1 }
        assertFalse("Must hide No response returned during settle grace", "No response returned" in texts())

        rule.mainClock.advanceTimeBy(EMPTY_TURN_SETTLE_MILLIS + 100L)
        waitFor("trailing empty revealed with Retry") { shown ->
            "No response returned" in shown && "Retry" in shown
        }
        rule.mainClock.advanceTimeBy(EMPTY_TURN_SETTLE_MILLIS * 2)
        rule.waitForIdle()
        assertEquals("Must not loop confirmLatest after settling empty", 1, h.confirmCalls.get())
    }
}
