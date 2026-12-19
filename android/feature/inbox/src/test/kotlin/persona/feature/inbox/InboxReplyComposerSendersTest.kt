package persona.feature.inbox

import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.InboxEntry
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.inbox.InboxSnapshot
import persona.core.inbox.LarkConversation
import persona.core.inbox.LarkPart
import persona.core.inbox.ReplyDelivery
import persona.core.inbox.ReplyDraft
import persona.core.inbox.ReplyRequest
import persona.core.inbox.ReplyTarget

@OptIn(ExperimentalCoroutinesApi::class)
class InboxReplyComposerSendersTest {
    private class SenderStubInboxRepository(
        private val firstErrorCode: String = "invalid_sender_selection",
        private val firstErrorStatus: Int = 400,
        private val firstErrorDelivered: String? = "none",
    ) : InboxRepository {
        override val entries: StateFlow<List<InboxEntry>> = MutableStateFlow(emptyList())
        override val snapshot: StateFlow<InboxSnapshot> = MutableStateFlow(InboxSnapshot())
        val drafts = mutableMapOf<ReplyTarget, ReplyDraft>()
        val sentRequests = CopyOnWriteArrayList<ReplyRequest>()
        var failFirstWithSender400 = true
        override suspend fun refresh() = Unit
        override fun conversation(feedId: String, startPosition: Long?): Flow<LarkConversation> = flowOf(LarkConversation())
        override suspend fun loadOlder(feedId: String) = Unit
        override suspend fun refreshConversation(feedId: String) = Unit
        override suspend fun setDone(itemId: String, done: Boolean) = Unit
        override suspend fun readDraft(target: ReplyTarget): ReplyDraft? = drafts[target]
        override suspend fun saveDraft(target: ReplyTarget, draft: ReplyDraft) { drafts[target] = draft }
        override suspend fun downloadFile(file: LarkPart.File): String = ""
        override suspend fun reply(target: ReplyTarget, request: ReplyRequest) {
            sentRequests += request
            if (failFirstWithSender400) {
                failFirstWithSender400 = false
                throw HubFailure(
                    HubError.Server,
                    "send failed",
                    status = firstErrorStatus,
                    code = firstErrorCode,
                    delivered = firstErrorDelivered,
                )
            }
        }
    }

    @Test
    fun senderInvalidation400RefreshesSendersAndMintsFreshClientIdForRetry() = runTest {
        val repo = SenderStubInboxRepository()
        val composer = ReplyComposer(repo, ReplyTarget.Inbox("item-1"), backgroundScope)
        runCurrent()
        composer.update("Hello team")
        runCurrent()

        val invalidatedCount = AtomicInteger(0)
        composer.send(selectedSender = "bot:old", onSenderInvalidated = { invalidatedCount.incrementAndGet() })
        runCurrent()

        assertEquals(1, invalidatedCount.get())
        assertEquals(ReplyError.SenderChanged, composer.state.value.error)
        assertEquals(ReplyDelivery.Ready, composer.state.value.delivery)
        val firstClientId = repo.sentRequests[0].clientId
        assertEquals("bot:old", repo.sentRequests[0].selectedSender)

        // User picks a fresh sender and resends -> gets a fresh clientId and succeeds!
        composer.send(selectedSender = "user:self", onSenderInvalidated = { invalidatedCount.incrementAndGet() })
        runCurrent()
        assertEquals(2, repo.sentRequests.size)
        assertNotEquals(firstClientId, repo.sentRequests[1].clientId)
        assertEquals("user:self", repo.sentRequests[1].selectedSender)
        assertTrue(composer.state.value.sent)
    }

    @Test
    fun messagingOutboundRefusalRefreshesSendersAndForwardsOutboundFields() = runTest {
        val repo = SenderStubInboxRepository(firstErrorCode = "outbound_send_refused")
        val composer = ReplyComposer(repo, ReplyTarget.Lark("oc_chat_1"), backgroundScope)
        runCurrent()
        composer.update("Follow up")
        runCurrent()

        val invalidatedCount = AtomicInteger(0)
        composer.send(
            selectedSender = "bot:stale",
            outboundConversationId = "oc_chat_1",
            outboundSource = "lark",
            replyTo = "msg_1",
            thread = true,
            onSenderInvalidated = { invalidatedCount.incrementAndGet() },
        )
        runCurrent()

        assertEquals(1, invalidatedCount.get())
        assertEquals(ReplyError.SenderChanged, composer.state.value.error)
        assertEquals(ReplyDelivery.Ready, composer.state.value.delivery)
        val first = repo.sentRequests[0]
        assertEquals("bot:stale", first.selectedSender)
        assertEquals("oc_chat_1", first.outboundConversationId)
        assertEquals("lark", first.outboundSource)
        assertEquals("msg_1", first.replyTo)
        assertEquals(true, first.thread)

        composer.send(
            selectedSender = "bot:fresh",
            outboundConversationId = "oc_chat_1",
            outboundSource = "lark",
            replyTo = "msg_1",
            thread = true,
            onSenderInvalidated = { invalidatedCount.incrementAndGet() },
        )
        runCurrent()

        assertEquals(2, repo.sentRequests.size)
        assertNotEquals(first.clientId, repo.sentRequests[1].clientId)
        assertEquals("bot:fresh", repo.sentRequests[1].selectedSender)
        assertTrue(composer.state.value.sent)
    }

    @Test
    fun deliveredUnknownNeverMintsFreshClientIdOrTriggersSenderInvalidation() = runTest {
        val repo = SenderStubInboxRepository(
            firstErrorCode = "outbound_send_refused",
            firstErrorStatus = 400,
            firstErrorDelivered = "unknown",
        )
        val composer = ReplyComposer(repo, ReplyTarget.Lark("oc_chat_unknown"), backgroundScope)
        runCurrent()
        composer.update("Do not double send")
        runCurrent()

        val invalidatedCount = AtomicInteger(0)
        composer.send(
            selectedSender = "bot:1",
            outboundConversationId = "oc_chat_unknown",
            outboundSource = "lark",
            onSenderInvalidated = { invalidatedCount.incrementAndGet() },
        )
        runCurrent()

        assertEquals("delivered=unknown must NOT invoke onSenderInvalidated", 0, invalidatedCount.get())
        assertEquals(ReplyError.Unconfirmed, composer.state.value.error)
        assertEquals(ReplyDelivery.Unknown, composer.state.value.delivery)
        val firstClientId = repo.sentRequests[0].clientId
        assertEquals("Draft clientId must remain unchanged on delivered=unknown", firstClientId, composer.state.value.draft.clientId)
        assertEquals("Persisted draft must preserve original clientId", firstClientId, repo.drafts[ReplyTarget.Lark("oc_chat_unknown")]?.clientId)

        // Pressing send again while Unknown must verify instead of double-sending a second request!
        composer.send(
            selectedSender = "bot:1",
            outboundConversationId = "oc_chat_unknown",
            outboundSource = "lark",
            onSenderInvalidated = { invalidatedCount.incrementAndGet() },
        )
        runCurrent()
        assertEquals("Must not blindly send a second request while delivery is Unknown", 1, repo.sentRequests.size)
        assertEquals(firstClientId, composer.state.value.draft.clientId)
    }

    @Test
    fun service503InboxSendUnrecordedDoesNotMisclassifyAsSenderChanged() = runTest {
        val repo = SenderStubInboxRepository(
            firstErrorCode = "inbox_send_unrecorded",
            firstErrorStatus = 503,
            firstErrorDelivered = "none",
        )
        val composer = ReplyComposer(repo, ReplyTarget.Lark("oc_chat_503"), backgroundScope)
        runCurrent()
        composer.update("Temporary failure")
        runCurrent()

        val invalidatedCount = AtomicInteger(0)
        composer.send(
            selectedSender = "bot:1",
            outboundConversationId = "oc_chat_503",
            outboundSource = "lark",
            onSenderInvalidated = { invalidatedCount.incrementAndGet() },
        )
        runCurrent()

        assertEquals(0, invalidatedCount.get())
        assertNotEquals(ReplyError.SenderChanged, composer.state.value.error)
    }

    @Test
    fun itemDetailPrefixesIncludesMessagingForMultiManagerRouting() {
        assertTrue(listOf("messaging") in ItemDetailPrefixes)
    }
}
