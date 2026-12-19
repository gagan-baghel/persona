package persona.core.data

import persona.core.contracts.*
import persona.core.contracts.api.*
import kotlinx.coroutines.flow.collect
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * #21189: a chat closed while its agent kept working stayed subscribed (and up to 64 such chats stayed in memory),
 * collecting every pushed item until the phone ran out of heap. A chat nobody observes keeps only its newest items; the
 * chat on screen keeps everything, and reopening the closed one reads what it dropped back without a hole.
 */
class UnobservedChatTrimTest {
    private val key = SessionKey("machine", "session")
    private val transcript = (1..120).map { Item("$it#0", it, role = "assistant", kind = "thinking", text = "t$it") }

    @Test fun aClosedChatStillReceivingPushesKeepsOnlyItsNewestItems() = runTest {
        val connection = FakeConnection()
        val cache = FakeItemsCache(CachedChat())
        val repository = repository(connection, cache)
        var snapshot = ChatSnapshot()
        val first = backgroundScope.launch { repository.observe(key).collect { snapshot = it } }
        runCurrent()
        assertEquals((1..20).toList(), snapshot.items.map { it.seq })
        first.cancel()
        runCurrent()

        // Closed but still subscribed for a while: the agent keeps working.
        push(connection, 21..120)
        assertEquals("the saved chat is the kept window", (91..120).toList(), cache.saved.items.map { it.seq })
        assertEquals(true, cache.saved.hasMore)
        assertEquals(120, cache.saved.covered)

        // Back within the release: warm, showing the kept window, and paging back reads what was dropped.
        backgroundScope.launch { repository.observe(key).collect { snapshot = it } }
        runCurrent()
        assertEquals((91..120).toList(), snapshot.items.map { it.seq })
        assertTrue(snapshot.hasOlder)
        repository.loadOlder(key)
        runCurrent()
        assertEquals((61..120).toList(), snapshot.items.map { it.seq })
    }

    @Test fun theChatOnScreenKeepsEverything() = runTest {
        val connection = FakeConnection()
        val cache = FakeItemsCache(CachedChat())
        val repository = repository(connection, cache)
        var snapshot = ChatSnapshot()
        backgroundScope.launch { repository.observe(key).collect { snapshot = it } }
        runCurrent()
        push(connection, 21..120)
        assertEquals((1..120).toList(), snapshot.items.map { it.seq })
        assertEquals(120, cache.saved.items.size)
    }

    private fun kotlinx.coroutines.test.TestScope.repository(connection: FakeConnection, cache: FakeItemsCache): HubChatRepository {
        val transport = FakeChatTransport().apply { fetch = { query ->
            when (val before = query.beforeSeq) {
                null -> ItemsResponse(transcript.take(20), history = "h", toSeq = 20)
                else -> transcript.filter { it.seq < before }.let { ItemsResponse(it.takeLast(30), hasMore = it.size > 30, history = "h") }
            }
        } }
        return HubChatRepository(transport, connection, cache, FakeSessions(), backgroundScope,
            releaseAfterMillis = 60_000, unobservedItems = 30, continuityFactory = { chat, _ -> KotlinContinuityAdapter(chat) })
    }

    private suspend fun kotlinx.coroutines.test.TestScope.push(connection: FakeConnection, seqs: IntRange) {
        seqs.chunked(20).forEach { batch ->
            connection.events.emit(ItemsEvent(key.machineId, key.sessionId, transcript.filter { it.seq in batch }, "h",
                batch.first() - 1, batch.last()))
            runCurrent()
        }
    }
}
