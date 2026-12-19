package persona.core.data

import java.io.IOException
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicReference
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.Item
import persona.core.contracts.ItemsEvent
import persona.core.contracts.ItemsResponse
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.ItemsQuery
import persona.core.rustcore.RustCore

class HubChatRepositoryEmptyConfirmAndCommittedTest {
    private val key = SessionKey("computer-a", "session-committed")

    private var startedConnection: FakeConnection? = null
    private fun newConnection() = FakeConnection().also { startedConnection = it }

    private fun observeAfterStartup(
        scope: CoroutineScope,
        repo: HubChatRepository,
        latest: AtomicReference<ChatSnapshot>,
    ): Job {
        val connection = checkNotNull(startedConnection)
        val deadline = System.nanoTime() + 5_000_000_000L
        while (
            (connection.state.subscriptionCount.value < 1 || connection.events.subscriptionCount.value < 1) &&
            System.nanoTime() < deadline
        ) {
            Thread.sleep(2)
        }
        return scope.launch { repo.observe(key).collect { latest.set(it) } }
    }

    private suspend fun awaitUntil(predicate: () -> Boolean) = withTimeout(5_000) {
        while (!predicate()) delay(5)
    }

    @Test
    fun confirmLatestCoalescesRecoversInPlaceReplyAndStaysSilentOnError() = runBlocking {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val latestCalls = AtomicInteger(0)
        val releaseSecond = CompletableDeferred<Unit>()
        val failNext = AtomicBoolean(false)
        val initialItems = listOf(
            Item("u1#0", 1, role = "user", kind = "text", text = "Explain the fix"),
            Item("t2#0", 2, role = "assistant", kind = "thinking", text = "Inspecting"),
        )
        val recoveredItems = initialItems + Item(
            "t2#1",
            2,
            role = "assistant",
            kind = "text",
            text = "A".repeat(516),
        )
        val transport = FakeChatTransport().apply {
            fetch = { query ->
                assertNull(query.afterSeq)
                val call = latestCalls.incrementAndGet()
                if (failNext.get()) throw IOException("transient confirm failure")
                when (call) {
                    1 -> ItemsResponse(items = initialItems, hasMore = false, history = "h1", toSeq = 2)
                    else -> {
                        releaseSecond.await()
                        ItemsResponse(items = recoveredItems, hasMore = false, history = "h1", toSeq = 2)
                    }
                }
            }
        }
        val connection = newConnection()
        val repo = HubChatRepository(
            transport = transport,
            connection = connection,
            cache = FakeItemsCache(CachedChat()),
            sessions = FakeSessions(),
            scope = scope,
            continuityFactory = { chat, _ -> KotlinContinuityAdapter(chat) },
        )
        val latest = AtomicReference(ChatSnapshot())
        val observer = observeAfterStartup(scope, repo, latest)
        try {
            awaitUntil { latest.get().anchored && latest.get().pageEpoch == 1L }
            assertFalse(latest.get().liveUpdatedAfterPage)

            // Live non-backlog WS push marks liveUpdatedAfterPage = true.
            connection.events.emit(
                ItemsEvent(
                    machineId = key.machineId,
                    sessionId = key.sessionId,
                    items = listOf(Item("t2#0", 2, role = "assistant", kind = "thinking", text = "Still checking")),
                    history = "h1",
                    fromSeq = 2,
                    toSeq = 2,
                    backlog = false,
                ),
            )
            awaitUntil { latest.get().liveUpdatedAfterPage }

            // Two concurrent confirmLatest calls coalesce onto one reload and never flip `retrying`.
            val c1 = async { repo.confirmLatest(key) }
            val c2 = async { repo.confirmLatest(key) }
            awaitUntil { latestCalls.get() == 2 }
            assertFalse(latest.get().retrying)
            releaseSecond.complete(Unit)
            awaitAll(c1, c2)

            assertEquals(2, latestCalls.get())
            assertEquals(2L, latest.get().pageEpoch)
            assertFalse(latest.get().liveUpdatedAfterPage)
            assertTrue(latest.get().items.any { it.id == "t2#1" && it.text?.length == 516 })

            // Transient error on a later confirmLatest while anchored must not clear verified or set pageError.
            failNext.set(true)
            repo.confirmLatest(key)
            assertTrue(latest.get().anchored)
            assertTrue(latest.get().verified)
            assertNull(latest.get().pageError)
            assertNull(latest.get().error)
        } finally {
            observer.cancelAndJoin()
            job.cancel()
        }
    }

    @Test
    fun committedToSeqAnchorsCatchUpAndSubscribeAcrossKotlinAndRustAdapters() = runBlocking {
        verifyCommittedToSeqInRepository(useRust = false)
        verifyCommittedToSeqInRepository(useRust = true)
    }

    private suspend fun verifyCommittedToSeqInRepository(useRust: Boolean) {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val queries = CopyOnWriteArrayList<ItemsQuery>()
        val latestCalls = AtomicInteger(0)
        val transport = FakeChatTransport().apply {
            fetch = { query ->
                queries += query
                when {
                    query.afterSeq != null -> ItemsResponse(
                        items = listOf(
                            Item("9#0", 9, role = "assistant", kind = "thinking", text = "final"),
                            Item("10#0", 10, role = "assistant", kind = "text", text = "Recovered after shrink"),
                        ),
                        history = "h1",
                        fromSeq = query.afterSeq,
                        toSeq = 10,
                        moreAfter = false,
                    )
                    latestCalls.incrementAndGet() == 1 -> ItemsResponse(
                        items = listOf(
                            Item("8#0", 8, role = "user", kind = "text", text = "question"),
                            Item("9#0", 9, role = "assistant", kind = "thinking", text = "step 1"),
                            Item("12#0", 12, role = "assistant", kind = "thinking", text = "synthetic step"),
                        ),
                        hasMore = true,
                        history = "h1",
                        toSeq = 12,
                        committedToSeq = 8,
                    )
                    else -> ItemsResponse(
                        items = listOf(
                            Item("8#0", 8, role = "user", kind = "text", text = "question"),
                            Item("9#0", 9, role = "assistant", kind = "thinking", text = "final"),
                            Item("10#0", 10, role = "assistant", kind = "text", text = "Recovered after shrink"),
                        ),
                        hasMore = true,
                        history = "h1",
                        toSeq = 10,
                        committedToSeq = null,
                    )
                }
            }
        }
        val connection = newConnection()
        val driver = if (useRust) {
            RustContinuityDriver(FlushContinuityFrameScheduler()) { host -> RustCore(persona.core.rustcore.wire.Config(), host) }
        } else null
        val repo = HubChatRepository(
            transport = transport,
            connection = connection,
            cache = FakeItemsCache(CachedChat()),
            sessions = FakeSessions(),
            scope = scope,
            continuityFactory = { chat, applied ->
                if (driver != null) RustContinuityAdapter(chat, driver, applied)
                else KotlinContinuityAdapter(chat)
            },
        )
        val latest = AtomicReference(ChatSnapshot())
        val observer = observeAfterStartup(scope, repo, latest)
        try {
            awaitUntil { latest.get().anchored && latest.get().items.any { it.id == "12#0" } }

            // Initial subscribe after Latest must anchor on committed_to_seq (8), not inflated to_seq (12).
            awaitUntil { connection.sent.any { it["type"]?.jsonPrimitive?.content == "subscribe" } }
            val sub = connection.sent.first { it["type"]?.jsonPrimitive?.content == "subscribe" }
            assertEquals(8, sub["since_seq"]?.jsonPrimitive?.intOrNull)

            // Reconnect triggers catch-up anchored at after_seq=8 -> sees shrunk to_seq=10 -> reloads cleanly!
            connection.state.value = ConnectionState.WaitingForNetwork
            awaitUntil { !latest.get().verified }
            connection.state.value = ConnectionState.Online
            awaitUntil {
                latest.get().verified &&
                    latest.get().items.any { it.id == "10#0" && it.text == "Recovered after shrink" } &&
                    latest.get().items.none { it.id == "12#0" }
            }
            assertTrue(
                "Expected catch-up query anchored at after_seq=8, got $queries",
                queries.any { it.afterSeq == 8 },
            )
            assertTrue(latestCalls.get() >= 2)
        } finally {
            observer.cancelAndJoin()
            driver?.close()
            job.cancel()
        }
    }
}
