package persona.core.data

import java.net.SocketTimeoutException
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicReference
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.withTimeout
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.CoreText.Key
import persona.core.contracts.Item
import persona.core.contracts.ItemsEvent
import persona.core.contracts.ItemsResponse
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatSnapshot
import persona.core.hub.HubError
import persona.core.hub.HubFailure

/**
 * Regression tests for #32010:
 * - Unanchored incremental WS pushes arriving before the first `/items` page must not clear `firstPagePending`,
 *   must not cancel `notLoadedWait`, and must keep `ChatSnapshot.loading == true` on cold (uncached) opens.
 * - Reopening a lingering entry that never anchored must still trigger an initial `/items` fetch.
 * - Cached opens retain `loading == false` while verifying in the background.
 */
@OptIn(ExperimentalCoroutinesApi::class)
class ChatUnanchoredLoadingTest {
    private val key = SessionKey("computer-a", "running-subtask")

    private fun userItem(seq: Int, text: String) =
        Item("$seq#0", seq, role = "user", kind = "text", text = text)

    private fun assistantItem(seq: Int, text: String) =
        Item("$seq#0", seq, role = "assistant", kind = "text", text = text)

    private fun thinkingItem(seq: Int, text: String) =
        Item("$seq#0", seq, role = "assistant", kind = "thinking", text = text)

    private suspend fun awaitUntil(predicate: () -> Boolean) = withTimeout(5_000) {
        while (!predicate()) delay(5)
    }

    private fun observeAfterStartup(
        scope: CoroutineScope,
        connection: FakeConnection,
        repo: HubChatRepository,
        latest: AtomicReference<ChatSnapshot>,
    ): Job {
        val deadline = System.nanoTime() + 5_000_000_000L
        while (connection.state.subscriptionCount.value < 1 && System.nanoTime() < deadline) Thread.sleep(2)
        return scope.launch { repo.observe(key).collect { latest.set(it) } }
    }

    @Test
    fun syncUnanchoredIncrementalPushBeforeFirstPageKeepsLoadingTrueUntilAnchored() = runTest {
        val firstPage = CompletableDeferred<ItemsResponse>()
        val cache = FakeItemsCache(CachedChat())
        val connection = FakeConnection()
        val transport = FakeChatTransport().apply {
            fetch = { firstPage.await() }
        }
        val repo = HubChatRepository(
            transport = transport,
            connection = connection,
            cache = cache,
            sessions = FakeSessions(),
            scope = backgroundScope,
            continuityFactory = { chat, _ -> KotlinContinuityAdapter(chat) },
        )
        runCurrent()
        val shown = mutableListOf<ChatSnapshot>()
        val observer = backgroundScope.launch { repo.observe(key).collect { shown += it } }
        runCurrent()

        assertTrue("cold open starts loading", shown.last().loading)
        assertFalse(shown.last().anchored)

        // Incremental WS push arrives while the first /items page is still in flight.
        val liveStep = thinkingItem(50, "**Checking evaluation configuration**")
        connection.events.emit(
            ItemsEvent(
                machineId = key.machineId,
                sessionId = key.sessionId,
                items = listOf(liveStep),
                fromSeq = 49,
                toSeq = 50,
                backlog = false,
                hasMore = null,
            ),
        )
        runCurrent()

        val duringPush = shown.last()
        assertEquals(listOf(liveStep), duringPush.items)
        assertTrue("unanchored incremental push must keep loading=true on cold open", duringPush.loading)
        assertFalse("unanchored incremental push must not anchor", duringPush.anchored)
        assertFalse(duringPush.hasOlder)
        assertNull(duringPush.pageError)
        assertTrue("unanchored incremental push must not persist cache", cache.saved.items.isEmpty())

        // Authoritative first page lands and anchors cleanly.
        val history = listOf(
            userItem(1, "Run the evaluation suite"),
            assistantItem(2, "Starting the run now."),
            liveStep,
        )
        firstPage.complete(ItemsResponse(items = history, history = "h1", toSeq = 50, hasMore = true))
        runCurrent()

        val settled = shown.last()
        assertFalse("authoritative first page finishes loading", settled.loading)
        assertTrue("authoritative first page anchors", settled.anchored)
        assertTrue(settled.hasOlder)
        assertEquals(history, settled.items)
        assertEquals(history, cache.saved.items)
        observer.cancelAndJoin()
    }

    @Test
    fun syncUnanchoredIncrementalPushDuringNotLoadedWaitPreservesWatchTimeoutAndRecoversOnBacklog() = runTest {
        val refusal = HubFailure(HubError.Server, "Session not loaded", status = 409, code = "not_loaded")
        val connection = FakeConnection()
        val transport = FakeChatTransport().apply {
            fetch = { throw refusal }
        }
        val repo = HubChatRepository(
            transport = transport,
            connection = connection,
            cache = FakeItemsCache(CachedChat()),
            sessions = FakeSessions(),
            scope = backgroundScope,
            continuityFactory = { chat, _ -> KotlinContinuityAdapter(chat) },
        )
        runCurrent()
        val shown = mutableListOf<ChatSnapshot>()
        val observer = backgroundScope.launch { repo.observe(key).collect { shown += it } }
        runCurrent()

        assertTrue(shown.last().loading)
        assertNull(shown.last().error)

        // Live incremental WS push arrives after subscribe while still awaiting the not_loaded backlog.
        val liveStep = thinkingItem(40, "**Checking evaluation configuration**")
        connection.events.emit(
            ItemsEvent(
                machineId = key.machineId,
                sessionId = key.sessionId,
                items = listOf(liveStep),
                fromSeq = 39,
                toSeq = 40,
                backlog = false,
                hasMore = null,
            ),
        )
        runCurrent()

        assertEquals(listOf(liveStep), shown.last().items)
        assertTrue("must keep loading while awaiting watch backlog", shown.last().loading)
        assertFalse(shown.last().anchored)
        assertNull(shown.last().error)

        // Watch timeout must NOT have been cancelled by the incremental WS push.
        advanceTimeBy(HubChatRepository.NOT_LOADED_WAIT_MILLIS + 1)
        runCurrent()
        assertFalse("watch timeout ends loading", shown.last().loading)
        assertEquals(DataText.of(Key.ChatSyncFailed), shown.last().error)

        // Late authoritative backlog still anchors and clears the timeout error.
        val fullHistory = listOf(userItem(1, "Start"), liveStep)
        connection.events.emit(
            ItemsEvent(
                machineId = key.machineId,
                sessionId = key.sessionId,
                items = fullHistory,
                history = "h1",
                toSeq = 40,
                backlog = true,
                hasMore = false,
            ),
        )
        runCurrent()
        assertTrue(shown.last().anchored)
        assertFalse(shown.last().loading)
        assertNull(shown.last().error)
        assertEquals(fullHistory, shown.last().items)
        observer.cancelAndJoin()
    }

    @Test
    fun asyncUnanchoredIncrementalPushBeforeFirstPageKeepsLoadingTrueUntilAnchored() = runBlocking {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val firstPage = CompletableDeferred<ItemsResponse>()
        val cache = FakeItemsCache(CachedChat())
        val connection = FakeConnection()
        val transport = FakeChatTransport().apply {
            fetch = { firstPage.await() }
        }
        val repo = HubChatRepository(
            transport = transport,
            connection = connection,
            cache = cache,
            sessions = FakeSessions(),
            scope = scope,
            continuityFactory = { chat, applied -> QueuedKotlinContinuityAdapter(chat, applied) },
        )
        val latest = AtomicReference(ChatSnapshot())
        val observer = observeAfterStartup(scope, connection, repo, latest)
        try {
            awaitUntil { latest.get().loading && !latest.get().anchored }

            val liveStep = thinkingItem(50, "**Checking sample configuration**")
            connection.events.emit(
                ItemsEvent(
                    machineId = key.machineId,
                    sessionId = key.sessionId,
                    items = listOf(liveStep),
                    fromSeq = 49,
                    toSeq = 50,
                    backlog = false,
                    hasMore = null,
                ),
            )
            awaitUntil { latest.get().items.any { it.seq == 50 } }

            assertTrue("async unanchored push must keep loading=true", latest.get().loading)
            assertFalse("async unanchored push must not anchor", latest.get().anchored)
            assertTrue("async unanchored push must not persist cache", cache.saved.items.isEmpty())

            val history = listOf(userItem(1, "Run evaluation"), liveStep)
            firstPage.complete(ItemsResponse(items = history, history = "h1", toSeq = 50, hasMore = true))
            awaitUntil { latest.get().anchored && !latest.get().loading && latest.get().items.size == 2 }

            assertTrue(latest.get().hasOlder)
            assertEquals(listOf(1, 50), latest.get().items.map { it.seq })
            assertEquals(listOf(1, 50), cache.saved.items.map { it.seq })
        } finally {
            observer.cancelAndJoin()
            job.cancelAndJoin()
        }
    }

    @Test
    fun lingeringUnanchoredReopenFetchesLatestPageInsteadOfSkippingAsWarm() = runBlocking {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val attempts = AtomicInteger(0)
        val connection = FakeConnection()
        val history = listOf(userItem(1, "Prompt"), assistantItem(2, "Reply"))
        val transport = FakeChatTransport().apply {
            fetch = {
                if (attempts.incrementAndGet() == 1) throw SocketTimeoutException("initial timeout")
                else ItemsResponse(items = history, history = "h1", toSeq = 2, hasMore = false)
            }
        }
        val repo = HubChatRepository(
            transport = transport,
            connection = connection,
            cache = FakeItemsCache(CachedChat()),
            sessions = FakeSessions(),
            scope = scope,
            releaseAfterMillis = 60_000L,
            continuityFactory = { chat, _ -> KotlinContinuityAdapter(chat) },
            itemsAutoRetryDelaysMillis = longArrayOf(60_000L, 60_000L, 60_000L),
        )
        val latest = AtomicReference(ChatSnapshot())
        val firstObserver = observeAfterStartup(scope, connection, repo, latest)
        try {
            // Initial attempt fails; observeStructure still subscribes, so entry is subscribed=true & anchored=false.
            awaitUntil { attempts.get() == 1 && !latest.get().anchored && latest.get().pageError != null }
            // Close observer -> entry stays lingering (releaseAfterMillis = 60s) and subscribed, still unanchored.
            firstObserver.cancelAndJoin()

            // Reopen within the lingering window -> must NOT skip latest() as warm!
            val reopened = AtomicReference(ChatSnapshot())
            val secondObserver = scope.launch { repo.observe(key).collect { reopened.set(it) } }
            try {
                awaitUntil { attempts.get() >= 2 && reopened.get().anchored && reopened.get().pageError == null }
                assertEquals(history, reopened.get().items)
                assertFalse(reopened.get().loading)
            } finally {
                secondObserver.cancelAndJoin()
            }
        } finally {
            job.cancelAndJoin()
        }
    }

    @Test
    fun cachedOpenKeepsLoadingFalseWhileFirstPageIsPending() = runTest {
        val cached = listOf(userItem(1, "Cached prompt"))
        val firstPage = CompletableDeferred<ItemsResponse>()
        val connection = FakeConnection()
        val transport = FakeChatTransport().apply {
            fetch = { firstPage.await() }
        }
        val repo = HubChatRepository(
            transport = transport,
            connection = connection,
            cache = FakeItemsCache(CachedChat(cached, history = "h1", covered = 1, hasMore = false)),
            sessions = FakeSessions(),
            scope = backgroundScope,
            continuityFactory = { chat, _ -> KotlinContinuityAdapter(chat) },
        )
        runCurrent()
        val shown = mutableListOf<ChatSnapshot>()
        val observer = backgroundScope.launch { repo.observe(key).collect { shown += it } }
        runCurrent()

        assertEquals(cached, shown.last().items)
        assertFalse("restored disk cache must not show initial loading", shown.last().loading)
        observer.cancelAndJoin()
    }

    /**
     * Pure-Kotlin asynchronous [ContinuityAdapter] exercising [HubChatRepository]'s `acceptAsync` / `consumeAsync`
     * path and operation metadata tracking without requiring native JNI libraries.
     */
    private class QueuedKotlinContinuityAdapter(
        chat: String,
        private val onApplied: (ContinuityAdapter.Applied) -> Unit,
    ) : ContinuityAdapter {
        private val delegate = KotlinContinuityAdapter(chat)
        override val state: ContinuityAdapter.State get() = delegate.state
        override val behind: Boolean get() = delegate.behind
        override val asynchronous: Boolean get() = true

        override suspend fun accept(input: ContinuityAdapter.Input, operation: Long?): ContinuityAdapter.Applied? {
            val applied = delegate.accept(input, operation)
            val op = operation?.let {
                ContinuityAdapter.Operation(
                    id = it,
                    requests = applied.requests,
                    content = input.isContent,
                    fillResponse = input.isFillResponse,
                )
            }
            onApplied(
                applied.copy(
                    operations = listOfNotNull(op),
                    reloadApplied = input is ContinuityAdapter.Input.Reload || input is ContinuityAdapter.Input.Latest,
                    afterApplied = input is ContinuityAdapter.Input.After,
                    contentApplied = input.isContent,
                    stateChanged = true,
                ),
            )
            return null
        }
    }
}
