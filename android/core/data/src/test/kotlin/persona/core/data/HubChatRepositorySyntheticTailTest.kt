package persona.core.data

import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicReference
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Item
import persona.core.contracts.ItemsResponse
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.ItemsQuery
import persona.core.rustcore.RustCore

/**
 * A live projection's user line is persisted under a new id at the same seq while the turn goes on. The catch-up read
 * from the committed watermark must replace it rather than show both, and the disk cache must never keep the tail.
 */
class HubChatRepositorySyntheticTailTest {
    private val key = SessionKey("computer-a", "session-synthetic-tail")

    private fun user(id: String) = Item(id, 41, role = "user", kind = "text", text = "question", clientMsgId = "m-1")

    private val live = listOf(
        Item("40#0", 40, role = "assistant", kind = "text", text = "previous answer"),
        user("41@live#0"),
        Item("42@live#0", 42, role = "assistant", kind = "thinking", text = "live step"),
    )
    private val persisted = listOf(
        user("41@disk#0"),
        Item("42@disk#0", 42, role = "assistant", kind = "thinking", text = "step"),
        Item("43#0", 43, role = "assistant", kind = "text", text = "answer"),
    )

    private suspend fun awaitUntil(predicate: () -> Boolean) = withTimeout(5_000) {
        while (!predicate()) delay(5)
    }

    @Test
    fun catchUpFromTheWatermarkReplacesTheProjectedUserLineWithKotlinAndRustAdapters() = runBlocking {
        verify(useRust = false)
        verify(useRust = true)
    }

    private suspend fun verify(useRust: Boolean) {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val queries = CopyOnWriteArrayList<ItemsQuery>()
        val transport = FakeChatTransport().apply {
            fetch = { query ->
                queries += query
                val after = query.afterSeq
                if (after != null) {
                    ItemsResponse(items = persisted.filter { it.seq > after }, history = "h1", fromSeq = after, toSeq = 43)
                } else {
                    ItemsResponse(items = live, hasMore = false, history = "h1", toSeq = 42, committedToSeq = 40)
                }
            }
        }
        val connection = FakeConnection()
        val cache = FakeItemsCache(CachedChat())
        val driver = if (useRust) {
            RustContinuityDriver(FlushContinuityFrameScheduler()) { host -> RustCore(persona.core.rustcore.wire.Config(), host) }
        } else null
        val repo = HubChatRepository(
            transport = transport,
            connection = connection,
            cache = cache,
            sessions = FakeSessions(),
            scope = scope,
            continuityFactory = { chat, applied ->
                if (driver != null) RustContinuityAdapter(chat, driver, applied) else KotlinContinuityAdapter(chat)
            },
        )
        val latest = AtomicReference(ChatSnapshot())
        val deadline = System.nanoTime() + 5_000_000_000L
        while ((connection.state.subscriptionCount.value < 1 || connection.events.subscriptionCount.value < 1) &&
            System.nanoTime() < deadline) {
            Thread.sleep(2)
        }
        val observer: Job = scope.launch { repo.observe(key).collect { latest.set(it) } }
        try {
            awaitUntil { latest.get().anchored && latest.get().items.any { it.id == "42@live#0" } }
            if (!useRust) {
                // The Kotlin adapter reports the watermark: only the committed prefix reaches the disk cache.
                awaitUntil { cache.saved.items.isNotEmpty() }
                assertEquals(listOf("40#0"), cache.saved.items.map { it.id })
                assertEquals(40, cache.saved.covered)
            }

            connection.state.value = ConnectionState.WaitingForNetwork
            awaitUntil { !latest.get().verified }
            connection.state.value = ConnectionState.Online
            awaitUntil { latest.get().verified && latest.get().items.any { it.id == "43#0" } }

            assertTrue("catch-up must read from the watermark, got $queries", queries.any { it.afterSeq == 40 })
            assertEquals(
                listOf("40#0", "41@disk#0", "42@disk#0", "43#0"),
                latest.get().items.map { it.id },
            )
            assertEquals(1, latest.get().items.count { it.role == "user" && it.clientMsgId == "m-1" })
            if (!useRust) {
                awaitUntil { cache.saved.covered == 43 }
                assertEquals(listOf("40#0", "41@disk#0", "42@disk#0", "43#0"), cache.saved.items.map { it.id })
            }
        } finally {
            observer.cancelAndJoin()
            driver?.close()
            job.cancel()
        }
    }
}
