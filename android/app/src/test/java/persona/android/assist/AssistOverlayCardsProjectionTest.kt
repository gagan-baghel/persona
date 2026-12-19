package persona.android.assist

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.FeedItem
import persona.core.contracts.Item
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatSnapshot

/**
 * The overlay's transcript carries what the chat draws for a reply's cards: the hub's keys for its ```persona-view
 * blocks and the conversation's live cards (`view` feed items) where they belong, and the follow-the-end measure.
 */
class AssistOverlayCardsProjectionTest {
    private val key = SessionKey("hub", "conv-1")
    private val sent = listOf(SentOverlayTurn(clientMessageId = "c-1", displayText = "Plan my week", hasScreenAttachment = false))

    private fun hub(items: List<Item>, views: List<FeedItem> = emptyList(), working: Boolean = false, canonical: Map<String, String> = emptyMap()) =
        AssistHubSnapshot(
            status = AssistHubStatus.Ready,
            mainSession = key,
            activeSession = key,
            activeWorking = working,
            chatSnapshot = ChatSnapshot(items = items, loading = false, canonicalItemIds = canonical),
            feedViews = views,
        )

    private val older = Item("old-1", seq = 1, role = "assistant", kind = "text", text = "Earlier answer", ts = "2026-12-06T09:00:00Z")
    private val user = Item("u-1", seq = 2, role = "user", kind = "text", text = "Plan my week", clientMsgId = "c-1", ts = "2026-12-06T10:00:00Z")
    private val reply = Item("a-1", seq = 3, role = "assistant", kind = "text", text = "Here is the plan.", ts = "2026-12-06T10:00:05Z")

    @Test
    fun replyCarriesItsCanonicalIdForCardKeys() {
        val projection = projectOverlayTurns(
            hub(listOf(older, user, reply), canonical = mapOf("a-1" to "segment:reply-42#0")),
            sent,
            baselineItemIds = setOf("old-1"),
        )
        val answer = projection.turns.single { it.id == "a-1" }
        assertEquals("segment:reply-42#0", answer.canonicalId)
        val question = projection.turns.single { it.id == "u-1" }
        assertEquals("u-1", question.canonicalId)
    }

    @Test
    fun liveCardAnchoredToReplyFollowsIt() {
        val card = FeedItem("f-1", conversation = "conv-1", at = "2026-12-06T10:00:06Z", kind = "view", ref = "card-1", afterItemId = "a-1")
        val projection = projectOverlayTurns(hub(listOf(older, user, reply), listOf(card)), sent, baselineItemIds = setOf("old-1"))
        assertEquals(listOf("u-1", "a-1", "view:card-1"), projection.turns.map { it.id })
        val live = projection.turns.last()
        assertTrue(live.isLiveCard)
        assertFalse(live.fromUser)
        assertFalse(live.isEventStrip)
        assertEquals("card-1", live.viewRef)
    }

    @Test
    fun liveCardAnchoredToCanonicalIdFollowsTheDisplayedReply() {
        val card = FeedItem("f-1", conversation = "conv-1", kind = "view", ref = "card-1", afterItemId = "segment:reply-42#0")
        val projection = projectOverlayTurns(
            hub(listOf(user, reply), listOf(card), canonical = mapOf("a-1" to "segment:reply-42#0")),
            sent,
            baselineItemIds = emptySet(),
        )
        assertEquals(listOf("u-1", "a-1", "view:card-1"), projection.turns.map { it.id })
    }

    @Test
    fun unanchoredLiveCardIsPlacedByTimeAndHistoryCardsStayOut() {
        val history = FeedItem("f-0", conversation = "conv-1", at = "2026-12-06T09:00:01Z", kind = "view", ref = "card-old")
        val betweenTurns = FeedItem("f-1", conversation = "conv-1", at = "2026-12-06T10:00:02Z", kind = "view", ref = "card-1")
        val projection = projectOverlayTurns(
            hub(listOf(older, user, reply), listOf(history, betweenTurns)),
            sent,
            baselineItemIds = setOf("old-1"),
        )
        assertEquals(listOf("u-1", "view:card-1", "a-1"), projection.turns.map { it.id })
    }

    @Test
    fun liveCardIsShownOnceAndItsReplyIsStillComingWhileTheHubWorks() {
        val card = FeedItem("f-1", conversation = "conv-1", at = "2026-12-06T10:00:01Z", kind = "view", ref = "card-1", afterItemId = "u-1")
        val again = card.copy(id = "f-2")
        val working = projectOverlayTurns(hub(listOf(user), listOf(card, again), working = true), sent, baselineItemIds = emptySet())
        assertEquals(listOf("u-1", "view:card-1"), working.turns.map { it.id })
        assertTrue("the assistant is still working after showing the card", working.awaitingReply)

        val idle = projectOverlayTurns(
            hub(listOf(user), listOf(card)), sent, baselineItemIds = emptySet(),
            confirmedClientIds = setOf("c-1"), workingSeenClientIds = setOf("c-1"),
        )
        assertFalse(idle.awaitingReply)
    }

    @Test
    fun cardAnswerShowsItsWordsWithoutTheHubsActionTag() {
        val answer = "Checklist confirmed.\nPassport: true\n" +
            "<persona-action view=\"6@abc#1/0\" action=\"confirm\">{\"values\":{\"passport\":\"true\"}}</persona-action>"
        assertEquals("Checklist confirmed.\nPassport: true", stripOverlayWireTags(answer).text)
        val htmlAnswer = "Picked\n<persona-action view=\"v/0\" action=\"pick\">{\"values\":{},\"html\":true}</persona-action>"
        assertEquals("Picked", stripOverlayWireTags(htmlAnswer).text)
        // Only the hub's tag at the very end is machine text; the same words elsewhere are what the user wrote.
        val quoted = "<persona-action view=\"v/0\" action=\"a\">{\"values\":{}}</persona-action> is the tag"
        assertEquals(quoted, stripOverlayWireTags(quoted).text)

        val tagged = Item("u-2", seq = 4, role = "user", kind = "text", text = answer, ts = "2026-12-06T10:01:00Z")
        val projection = projectOverlayTurns(hub(listOf(user, reply, tagged)), sent, baselineItemIds = emptySet())
        assertEquals("Checklist confirmed.\nPassport: true", projection.turns.single { it.id == "u-2" }.text)
    }

    @Test
    fun feedViewsKeepOnlyLiveCardsOnce() {
        val feed = listOf(
            FeedItem("f-1", kind = "view", ref = "card-1"),
            FeedItem("f-2", kind = "notice"),
            FeedItem("f-3", kind = "view", ref = "card-1"),
            FeedItem("f-4", kind = "view", ref = null),
            FeedItem("f-5", kind = "view", ref = "card-2"),
        )
        assertEquals(listOf("f-1", "f-5"), overlayFeedViews(feed).map { it.id })
    }

    @Test
    fun bottomOverflowMeasuresTheLastRowsHiddenEnd() {
        // Empty transcript: nothing hidden.
        assertEquals(0, overlayTranscriptBottomOverflow(-1, 0, 0, 0, 1000, 0))
        // The last row is not laid out (scrolled away or just added): unknown, scroll to it first.
        assertNull(overlayTranscriptBottomOverflow(3, 6, 900, 200, 1000, 0))
        // A tall last row whose top is visible but whose end is 700px below the viewport.
        assertEquals(700, overlayTranscriptBottomOverflow(5, 6, 300, 1400, 1000, 0))
        // The row ends exactly at the content end (bottom padding below it): nothing hidden.
        assertEquals(0, overlayTranscriptBottomOverflow(5, 6, 600, 380, 1000, 20))
        // The row ends above the end: never negative.
        assertEquals(0, overlayTranscriptBottomOverflow(5, 6, 100, 200, 1000, 0))
    }
}
