package persona.core.data

import java.nio.file.Files
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonArray
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Interaction
import persona.core.contracts.MessagingOutboundRequest
import persona.core.contracts.Resolution
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.InboxAssistantConnection
import persona.core.contracts.api.InboxAssistantTransport
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.LarkMention
import persona.core.contracts.api.ManagerPins
import persona.core.contracts.api.RequestManager
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.inbox.ReplyDelivery
import persona.core.inbox.ReplyRequest
import persona.core.inbox.ReplyTarget
import persona.core.inbox.SuggestionAction
import persona.core.inbox.SuggestionOutcome
import persona.core.inbox.SuggestionRequest

@OptIn(ExperimentalCoroutinesApi::class)
class InboxSendersRepositoryTest {
    private class RecordingInboxTransport : InboxAssistantTransport {
        override val scope = "hub/generation"
        val inboxSenderCalls = AtomicInteger(0)
        val messagingSenderCalls = AtomicInteger(0)
        val suggestionCalls = CopyOnWriteArrayList<Pair<String, String?>>()
        val replySenderCalls = CopyOnWriteArrayList<String?>()
        val outboundRequests = CopyOnWriteArrayList<Triple<String, String, MessagingOutboundRequest>>()
        val recordedInboxManagers = CopyOnWriteArrayList<String?>()
        val recordedMessagingManagers = CopyOnWriteArrayList<String?>()
        var failInboxSenders404 = false
        var failInboxSenders502 = false
        var failSuggestion400 = false
        var failOutbound400 = false
        var failOutboundError: Throwable? = null

        override suspend fun inbox(): JsonObject = buildJsonObject { put("items", JsonArray(emptyList())) }
        override suspend fun setDone(itemId: String, done: Boolean) = buildJsonObject { put("ok", true) }
        override suspend fun reply(itemId: String?, feedId: String?, text: String, clientId: String) =
            reply(itemId, feedId, text, clientId, emptyList(), null)
        override suspend fun reply(itemId: String?, feedId: String?, text: String, clientId: String, mentions: List<LarkMention>) =
            reply(itemId, feedId, text, clientId, mentions, null)
        override suspend fun reply(
            itemId: String?,
            feedId: String?,
            text: String,
            clientId: String,
            mentions: List<LarkMention>,
            selectedSender: String?,
        ): JsonObject {
            replySenderCalls += selectedSender
            return buildJsonObject { put("ok", true); put("message_id", "m-1") }
        }
        override suspend fun inboxSenders(itemId: String, version: Long?): JsonObject {
            inboxSenderCalls.incrementAndGet()
            val ctx = currentCoroutineContext()
            val mgr = ctx[RequestManager]?.id ?: ctx[ManagerPins]?.manager(listOf("inbox", itemId, "senders"))
            recordedInboxManagers += mgr
            if (failInboxSenders404) throw HubFailure(HubError.Server, "Not found", status = 404)
            if (failInboxSenders502) throw HubFailure(HubError.Server, "Bad gateway", status = 502)
            return buildJsonObject {
                put("default_sender", "bot:${mgr ?: "default"}")
                putJsonArray("options") {
                    add(buildJsonObject {
                        put("key", "bot:${mgr ?: "default"}"); put("label", "Bot"); put("connector", "larkcli")
                        put("identity", "bot"); put("disabled", false)
                    })
                    add(buildJsonObject {
                        put("key", "user:1"); put("label", "Me"); put("connector", "lark")
                        put("identity", "user"); put("disabled", false)
                    })
                }
            }
        }
        override suspend fun messagingSenders(source: String, conversationId: String, account: String?, replyTo: String?, thread: Boolean): JsonObject {
            messagingSenderCalls.incrementAndGet()
            val ctx = currentCoroutineContext()
            val mgr = ctx[RequestManager]?.id ?: ctx[ManagerPins]?.manager(listOf("messaging", source, "conversations", conversationId, "senders"))
            recordedMessagingManagers += mgr
            return buildJsonObject {
                put("default_sender", "user:${mgr ?: "default"}")
                putJsonArray("options") {
                    add(buildJsonObject {
                        put("key", "bot:${mgr ?: "default"}"); put("label", "Bot"); put("connector", "larkcli")
                        put("identity", "bot"); put("disabled", false)
                    })
                }
            }
        }
        override suspend fun sendMessagingOutbound(source: String, conversationId: String, request: MessagingOutboundRequest): JsonObject {
            outboundRequests += Triple(source, conversationId, request)
            failOutboundError?.let { throw it }
            if (failOutbound400) {
                throw HubFailure(HubError.Server, "sender unavailable", status = 400, code = "outbound_send_refused", delivered = "none")
            }
            return buildJsonObject { put("outcome", "sent"); put("message_ref", "ref-42") }
        }
        override suspend fun suggestion(itemId: String, version: Long, action: String, text: String?, clientId: String): JsonObject =
            suggestion(itemId, version, action, text, clientId, null)
        override suspend fun suggestion(itemId: String, version: Long, action: String, text: String?, clientId: String, selectedSender: String?): JsonObject {
            suggestionCalls += action to selectedSender
            if (failSuggestion400) {
                throw HubFailure(HubError.Server, "selected_sender invalid", status = 400, code = "invalid_sender_selection")
            }
            return buildJsonObject { put("ok", true) }
        }
        override suspend fun messages(feedId: String, around: Long?, before: String?, after: String?) = buildJsonObject { put("messages", JsonArray(emptyList())) }
        override suspend fun assistant() = buildJsonObject {}
        override suspend fun createConversation(main: Boolean) = buildJsonObject {}
        override suspend fun pins() = buildJsonObject {}
        override suspend fun mutes() = buildJsonObject {}
        override suspend fun media(ref: String) = ByteArray(0)
    }

    private fun emptyInteractions(): InteractionCenter = object : InteractionCenter {
        override val pending = MutableStateFlow(emptyList<Interaction>())
        override suspend fun refresh() = Unit
        override suspend fun resolve(id: String, resolution: Resolution) = Unit
    }

    @Test
    fun inboxSendersCachesAndInvalidatesAndFailsOpenOn404() = runBlocking {
        val dir = Files.createTempDirectory("inbox-senders-test").toFile()
        val owner = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        try {
            val transport = RecordingInboxTransport()
            val conn = object : InboxAssistantConnection {
                override val current: StateFlow<InboxAssistantTransport?> = MutableStateFlow(transport)
            }
            val hub = FakeConnection()
            hub.state.value = ConnectionState.Online
            val repo = RealInboxRepository(
                connection = conn,
                journal = InboxReplyJournal(dir.resolve("replies"), "hub/generation"),
                sessions = FakeSessions(),
                interactions = emptyInteractions(),
                scope = owner,
                hubConnection = hub,
                download = { _, _ -> "" },
            )

            val first = repo.inboxSenders("item-1", version = 2L)!!
            assertEquals("bot:default", first.defaultSender)
            assertEquals(2, first.options.size)
            assertEquals(1, transport.inboxSenderCalls.get())

            // Second call hits 30s cache.
            val cached = repo.inboxSenders("item-1", version = 2L)!!
            assertEquals("bot:default", cached.defaultSender)
            assertEquals(1, transport.inboxSenderCalls.get())

            // Force reload refreshes.
            repo.inboxSenders("item-1", version = 2L, force = true)
            assertEquals(2, transport.inboxSenderCalls.get())

            // 404 fails open returning null.
            transport.failInboxSenders404 = true
            assertNull(repo.inboxSenders("item-old", version = 1L))
        } finally {
            owner.coroutineContext[Job]!!.cancelAndJoin()
            dir.deleteRecursively()
        }
    }

    @Test
    fun suggestionConfirmForwardsSelectedSenderAndRejectNeverDoesAnd400InvalidatesCache() = runBlocking {
        val dir = Files.createTempDirectory("inbox-suggestion-sender-test").toFile()
        val owner = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        try {
            val transport = RecordingInboxTransport()
            val conn = object : InboxAssistantConnection {
                override val current: StateFlow<InboxAssistantTransport?> = MutableStateFlow(transport)
            }
            val hub = FakeConnection()
            hub.state.value = ConnectionState.Online
            val repo = RealInboxRepository(
                connection = conn,
                journal = InboxReplyJournal(dir.resolve("replies"), "hub/generation"),
                sessions = FakeSessions(),
                interactions = emptyInteractions(),
                scope = owner,
                hubConnection = hub,
                download = { _, _ -> "" },
            )

            assertEquals(
                SuggestionOutcome.Done,
                repo.actOnSuggestion(SuggestionRequest("item-1", 1L, SuggestionAction.Confirm, "Hi", "cid-1", selectedSender = "user:1")),
            )
            assertEquals(
                SuggestionOutcome.Done,
                repo.actOnSuggestion(SuggestionRequest("item-1", 1L, SuggestionAction.Reject, null, "cid-2", selectedSender = "user:1")),
            )
            assertEquals(listOf("confirm" to "user:1", "reject" to null), transport.suggestionCalls.toList())

            // Warm cache, then trigger 400 invalid_sender_selection -> cache invalidated!
            repo.inboxSenders("item-1", 1L)
            assertEquals(1, transport.inboxSenderCalls.get())
            transport.failSuggestion400 = true
            val failed = runCatching {
                repo.actOnSuggestion(SuggestionRequest("item-1", 1L, SuggestionAction.Confirm, "Hi", "cid-3", selectedSender = "bot:1"))
            }.exceptionOrNull()
            assertTrue(failed is HubFailure)
            // Next non-forced read refetches after invalidation.
            repo.inboxSenders("item-1", 1L)
            assertEquals(2, transport.inboxSenderCalls.get())
        } finally {
            owner.coroutineContext[Job]!!.cancelAndJoin()
            dir.deleteRecursively()
        }
    }

    @Test
    fun inboxReplyAndMessagingOutboundForwardSelectedSenderAndRefuseOn400() = runBlocking {
        val dir = Files.createTempDirectory("inbox-outbound-sender-test").toFile()
        val owner = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        try {
            val transport = RecordingInboxTransport()
            val conn = object : InboxAssistantConnection {
                override val current: StateFlow<InboxAssistantTransport?> = MutableStateFlow(transport)
            }
            val hub = FakeConnection()
            hub.state.value = ConnectionState.Online
            val repo = RealInboxRepository(
                connection = conn,
                journal = InboxReplyJournal(dir.resolve("replies"), "hub/generation"),
                sessions = FakeSessions(),
                interactions = emptyInteractions(),
                scope = owner,
                hubConnection = hub,
                download = { _, _ -> "" },
            )

            repo.reply(ReplyTarget.Inbox("item-2"), ReplyRequest("Hello", "cid-inbox", selectedSender = "bot:1"))
            assertEquals(listOf("bot:1"), transport.replySenderCalls.toList())

            repo.reply(
                ReplyTarget.Lark("oc_demo_1"),
                ReplyRequest(
                    text = "Hi @Alice",
                    clientId = "cid-lark-1",
                    mentions = listOf(LarkMention("u1", "Alice")),
                    selectedSender = "bot:1",
                    outboundConversationId = "oc_demo_1",
                    outboundSource = "lark",
                ),
            )
            assertEquals(1, transport.outboundRequests.size)
            val (src, conv, req) = transport.outboundRequests.single()
            assertEquals("lark", src)
            assertEquals("oc_demo_1", conv)
            assertEquals("bot:1", req.selectedSender)
            assertEquals("u1", req.mentions?.single()?.ref)

            // 400 outbound_send_refused marks outbox Refused (never Unknown) so retry with another sender is allowed.
            transport.failOutbound400 = true
            val failed = runCatching {
                repo.reply(
                    ReplyTarget.Lark("oc_demo_1"),
                    ReplyRequest("Retry", "cid-lark-2", selectedSender = "bot:1", outboundConversationId = "oc_demo_1", outboundSource = "lark"),
                )
            }
            assertTrue("Expected 400 outbound refusal to throw", failed.isFailure)
            assertEquals(ReplyDelivery.Refused, repo.replyStatus(ReplyTarget.Lark("oc_demo_1"), "cid-lark-2"))

            // delivered == "unknown" must NEVER be classified as Refused (risk of double-send) and must NOT invalidate senders!
            transport.failOutbound400 = false
            repo.messagingSenders("lark", "oc_demo_1")
            assertEquals(1, transport.messagingSenderCalls.get())
            transport.failOutboundError = HubFailure(HubError.Server, "ambiguous", status = 400, code = "outbound_send_refused", delivered = "unknown")
            val unknownFailed = runCatching {
                repo.reply(
                    ReplyTarget.Lark("oc_demo_1"),
                    ReplyRequest("Ambiguous", "cid-lark-unknown", selectedSender = "bot:default", outboundConversationId = "oc_demo_1", outboundSource = "lark"),
                )
            }
            assertTrue(unknownFailed.isFailure)
            assertEquals(ReplyDelivery.Unknown, repo.replyStatus(ReplyTarget.Lark("oc_demo_1"), "cid-lark-unknown"))
            // Cache was NOT invalidated by delivered == "unknown"
            repo.messagingSenders("lark", "oc_demo_1")
            assertEquals(1, transport.messagingSenderCalls.get())

            // 503 inbox_send_unrecorded (delivered="none") must NOT invalidate senders cache either.
            transport.failOutboundError = HubFailure(HubError.Server, "unrecorded", status = 503, code = "inbox_send_unrecorded", delivered = "none")
            val unrecordedFailed = runCatching {
                repo.reply(
                    ReplyTarget.Lark("oc_demo_1"),
                    ReplyRequest("Unrecorded", "cid-lark-503", selectedSender = "bot:default", outboundConversationId = "oc_demo_1", outboundSource = "lark"),
                )
            }
            assertTrue(unrecordedFailed.isFailure)
            repo.messagingSenders("lark", "oc_demo_1")
            assertEquals(1, transport.messagingSenderCalls.get())
        } finally {
            owner.coroutineContext[Job]!!.cancelAndJoin()
            dir.deleteRecursively()
        }
    }

    @Test
    fun multiManagerPropagationNormalizedCacheKeysSynchronousInvalidationAndTransient502Rethrows() = runBlocking {
        val dir = Files.createTempDirectory("inbox-senders-multi-mgr-test").toFile()
        val owner = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        try {
            val transport = RecordingInboxTransport()
            val conn = object : InboxAssistantConnection {
                override val current: StateFlow<InboxAssistantTransport?> = MutableStateFlow(transport)
            }
            val hub = FakeConnection()
            hub.state.value = ConnectionState.Online
            val repo = RealInboxRepository(
                connection = conn,
                journal = InboxReplyJournal(dir.resolve("replies"), "hub/generation"),
                sessions = FakeSessions(),
                interactions = emptyInteractions(),
                scope = owner,
                hubConnection = hub,
                download = { _, _ -> "" },
            )

            val pinsA = ManagerPins.of(listOf(listOf("messaging"), listOf("inbox", "item-m")), "mgr-a")!!
            val pinsB = ManagerPins.of(listOf(listOf("messaging"), listOf("inbox", "item-m")), "mgr-b")!!

            val inboxA = withContext(pinsA) { repo.inboxSenders("item-m", version = 1L) }!!
            val inboxB = withContext(pinsB) { repo.inboxSenders("item-m", version = 1L) }!!
            assertEquals("bot:mgr-a", inboxA.defaultSender)
            assertEquals("bot:mgr-b", inboxB.defaultSender)
            assertEquals(listOf("mgr-a", "mgr-b"), transport.recordedInboxManagers.toList())
            assertEquals("bot:mgr-a", repo.peekInboxSenders("item-m", 1L, manager = "mgr-a")?.defaultSender)
            assertEquals("bot:mgr-b", repo.peekInboxSenders("item-m", 1L, manager = "mgr-b")?.defaultSender)

            // Normalized trimmed account/replyTo hit the SAME cache entry, while distinct managers stay isolated.
            val msgA1 = withContext(pinsA) { repo.messagingSenders("lark", "conv-1", account = " acct ", replyTo = " msg-1 ") }!!
            val msgA2 = withContext(pinsA) { repo.messagingSenders("lark", "conv-1", account = "acct", replyTo = "msg-1") }!!
            assertEquals("user:mgr-a", msgA1.defaultSender)
            assertEquals("user:mgr-a", msgA2.defaultSender)
            assertEquals(1, transport.messagingSenderCalls.get())

            val msgB = withContext(RequestManager("mgr-b")) { repo.messagingSenders("lark", "conv-1", account = "acct", replyTo = "msg-1") }!!
            assertEquals("user:mgr-b", msgB.defaultSender)
            assertEquals(2, transport.messagingSenderCalls.get())
            assertEquals(listOf("mgr-a", "mgr-b"), transport.recordedMessagingManagers.toList())

            // Synchronous invalidation immediately clears peek cache without coroutine race.
            repo.invalidateMessagingSenders("lark", "conv-1")
            assertNull(repo.peekMessagingSenders("lark", "conv-1", account = "acct", replyTo = "msg-1", manager = "mgr-a"))

            // Transient 502 rethrows (unlike 404 fail-open null) so UI keeps prior non-null snapshot.
            transport.failInboxSenders502 = true
            val transientErr = runCatching { repo.inboxSenders("item-m", version = 1L, force = true) }.exceptionOrNull()
            assertTrue("Expected transient 502 to propagate instead of returning null", transientErr is HubFailure && transientErr.status == 502)
        } finally {
            owner.coroutineContext[Job]!!.cancelAndJoin()
            dir.deleteRecursively()
        }
    }
}
