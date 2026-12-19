package persona.core.data

import java.net.SocketTimeoutException
import java.util.concurrent.ConcurrentLinkedQueue
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicReference
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Item
import persona.core.contracts.ItemsEvent
import persona.core.contracts.ItemsResponse
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatSnapshot
import persona.core.contracts.api.ItemsErrorKind
import persona.core.contracts.api.ItemsQuery
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.rustcore.RustCore

class ChatItemsRetryAndFallbackTest {
    private val key = SessionKey("computer-a", "session-retry")

    private fun item(seq: Int) = Item("$seq#0", seq, role = "assistant", kind = "text", text = "Message $seq")

    private var startedConnection: FakeConnection? = null
    private fun newConnection() = FakeConnection().also { startedConnection = it }

    /**
     * The repository starts its connection-state collector asynchronously on the caller's scope. Observing before it
     * runs lets that first Online emission see the open entry and run a reconnect catch-up, a second read the tests
     * count as a retry (shown by delaying the collector's start); wait for it to subscribe first.
     */
    private fun observeAfterStartup(
        scope: CoroutineScope,
        repo: HubChatRepository,
        latest: AtomicReference<ChatSnapshot>,
    ): Job {
        val connection = checkNotNull(startedConnection)
        val deadline = System.nanoTime() + 5_000_000_000L
        while (connection.state.subscriptionCount.value < 1 && System.nanoTime() < deadline) Thread.sleep(2)
        return scope.launch { repo.observe(key).collect { latest.set(it) } }
    }

    private suspend fun awaitUntil(predicate: () -> Boolean) = withTimeout(5_000) {
        while (!predicate()) delay(5)
    }

    @Test
    fun timeoutTriggersBoundedThreeAutoRetriesAndStopsWhenExhausted() = runBlocking {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val attempts = AtomicInteger(0)
        val transport = FakeChatTransport().apply {
            fetch = {
                attempts.incrementAndGet()
                throw SocketTimeoutException("read timed out")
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
            itemsAutoRetryDelaysMillis = longArrayOf(20L, 30L, 40L),
        )
        val latest = AtomicReference(ChatSnapshot())
        val observer = observeAfterStartup(scope, repo, latest)
        try {
            // Initial read (1) + 3 bounded auto-retries = 4 total attempts, then stops.
            awaitUntil { attempts.get() == 4 && !latest.get().retrying && !latest.get().autoRetryPending }
            delay(100)
            assertEquals(4, attempts.get())
            assertEquals(ItemsErrorKind.Timeout, latest.get().pageErrorKind)
            assertNotNull(latest.get().pageError)
            assertFalse(latest.get().anchored)
            assertFalse(latest.get().autoRetryPending)
        } finally {
            observer.cancelAndJoin()
            job.cancelAndJoin()
        }
    }

    @Test
    fun nonRetryableFourXxDoesNotAutoRetry() = runBlocking {
        val cases = listOf(
            HubFailure(HubError.Server, "Not found", status = 404, code = "not_found"),
            HubFailure(HubError.PairingExpired, "Unauthorized", status = 401),
            HubFailure(HubError.Server, "Forbidden", status = 403, code = "forbidden"),
            HubFailure(HubError.Server, "Conflict", status = 409, code = "conflict"),
            HubFailure(HubError.Server, "Offline", status = 503, code = "assistant_offline"),
            HubFailure(HubError.Server, "Stopped", status = 410, code = "agent_stopped"),
        )
        for (failure in cases) {
            val job = SupervisorJob()
            val scope = CoroutineScope(job + Dispatchers.Default)
            val attempts = AtomicInteger(0)
            val transport = FakeChatTransport().apply {
                fetch = {
                    attempts.incrementAndGet()
                    throw failure
                }
            }
            val repo = HubChatRepository(
                transport = transport,
                connection = newConnection(),
                cache = FakeItemsCache(CachedChat()),
                sessions = FakeSessions(),
                scope = scope,
                continuityFactory = { chat, _ -> KotlinContinuityAdapter(chat) },
                itemsAutoRetryDelaysMillis = longArrayOf(15L, 20L, 25L),
            )
            val latest = AtomicReference(ChatSnapshot())
            val observer = observeAfterStartup(scope, repo, latest)
            try {
                awaitUntil { attempts.get() == 1 && !latest.get().loading && latest.get().pageError != null }
                delay(80)
                assertEquals("Non-retryable $failure must not auto-retry", 1, attempts.get())
                assertEquals(ItemsErrorKind.Unavailable, latest.get().pageErrorKind)
                assertFalse(latest.get().autoRetryPending)
            } finally {
                observer.cancelAndJoin()
                job.cancelAndJoin()
            }
        }

        // Verify `not_loaded` code itself (even with 503 status) is classified Unavailable / non-retryable
        // without interfering with initial-open Paseo `awaitWatch` (#8321).
        val notLoadedClass = HubChatRepository.classifyItemsError(
            HubFailure(HubError.Server, "Session not loaded", status = 503, code = "not_loaded"),
        )
        assertEquals(ItemsErrorKind.Unavailable, notLoadedClass.kind)
        assertFalse(notLoadedClass.retryable)

        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val attempts = AtomicInteger(0)
        val transport = FakeChatTransport().apply {
            fetch = {
                if (attempts.incrementAndGet() == 1) throw SocketTimeoutException("initial timeout")
                else throw HubFailure(HubError.Server, "Session not loaded", status = 503, code = "not_loaded")
            }
        }
        val repo = HubChatRepository(
            transport = transport,
            connection = newConnection(),
            cache = FakeItemsCache(CachedChat()),
            sessions = FakeSessions(),
            scope = scope,
            continuityFactory = { chat, _ -> KotlinContinuityAdapter(chat) },
            itemsAutoRetryDelaysMillis = longArrayOf(15L, 20L, 25L),
        )
        val latest = AtomicReference(ChatSnapshot())
        val observer = observeAfterStartup(scope, repo, latest)
        try {
            // Attempt 1 times out, attempt 2 (auto-retry 1) returns `not_loaded` -> stops immediately with 0 further retries!
            awaitUntil { attempts.get() == 2 && latest.get().pageErrorKind == ItemsErrorKind.Unavailable && !latest.get().autoRetryPending }
            delay(80)
            assertEquals("not_loaded on retry must stop auto-retry immediately", 2, attempts.get())
            assertFalse(latest.get().autoRetryPending)
        } finally {
            observer.cancelAndJoin()
            job.cancelAndJoin()
        }
    }

    @Test
    fun incrementalWsPushDoesNotClearUnanchoredErrorOrJumpCursor() = runBlocking {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val attempts = AtomicInteger(0)
        val transport = FakeChatTransport().apply {
            fetch = {
                val n = attempts.incrementAndGet()
                if (n == 1) throw SocketTimeoutException("timeout")
                else ItemsResponse(items = listOf(item(1), item(2), item(50)), hasMore = false, toSeq = 50)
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
            // Long timer so we can test incremental WS push before auto-retry fires.
            itemsAutoRetryDelaysMillis = longArrayOf(10_000L, 10_000L, 10_000L),
        )
        val latest = AtomicReference(ChatSnapshot())
        val observer = observeAfterStartup(scope, repo, latest)
        try {
            awaitUntil { attempts.get() == 1 && latest.get().pageErrorKind == ItemsErrorKind.Timeout && latest.get().autoRetryPending }

            // Incremental WS push without backlog/hasMore arrives while unanchored.
            connection.events.emit(ItemsEvent(key.machineId, key.sessionId, items = listOf(item(50)), fromSeq = null, toSeq = 50, backlog = false, hasMore = null))
            awaitUntil { latest.get().items.any { it.seq == 50 } }

            // Must NOT clear unanchored error, must NOT mark anchored, must keep auto-retry pending!
            assertEquals(ItemsErrorKind.Timeout, latest.get().pageErrorKind)
            assertNotNull(latest.get().pageError)
            assertFalse(latest.get().anchored)
            assertTrue(latest.get().autoRetryPending)

            // Manual retry cancels timer, anchors authoritatively, and clears pageError!
            repo.retryLatest(key)
            awaitUntil { latest.get().anchored && latest.get().pageError == null }
            assertEquals(listOf(1, 2, 50), latest.get().items.map { it.seq })
            assertFalse(latest.get().autoRetryPending)
        } finally {
            observer.cancelAndJoin()
            job.cancelAndJoin()
        }
    }

    @Test
    fun fallbackPageRemainsUnanchoredAndAllowsLoadOlderPagination() = runBlocking {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val queries = CopyOnWriteArrayList<ItemsQuery>()
        val transport = FakeChatTransport().apply {
            fetch = { query ->
                queries += query
                if (query.beforeSeq != null) {
                    ItemsResponse(items = listOf(item(1), item(2)), hasMore = false, toSeq = 2)
                } else {
                    ItemsResponse(items = listOf(item(3), item(4)), hasMore = true, toSeq = 4, fallback = true)
                }
            }
        }
        val repo = HubChatRepository(
            transport = transport,
            connection = newConnection(),
            cache = FakeItemsCache(CachedChat()),
            sessions = FakeSessions(),
            scope = scope,
            continuityFactory = { chat, _ -> KotlinContinuityAdapter(chat) },
        )
        val latest = AtomicReference(ChatSnapshot())
        val observer = observeAfterStartup(scope, repo, latest)
        try {
            awaitUntil { latest.get().items.map { it.seq } == listOf(3, 4) }
            assertTrue(latest.get().partial)
            assertFalse(latest.get().anchored)
            assertTrue("Fallback page must preserve hasOlder so loadOlder is not locked", latest.get().hasOlder)

            repo.loadOlder(key)
            awaitUntil { latest.get().items.map { it.seq } == listOf(1, 2, 3, 4) }
            assertTrue(queries.any { it.beforeSeq == 3 })
            assertFalse(latest.get().hasOlder)
        } finally {
            observer.cancelAndJoin()
            job.cancelAndJoin()
        }
    }

    @Test
    fun closingObserverCancelsArmedAutoRetryTimer() = runBlocking {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val attempts = AtomicInteger(0)
        val transport = FakeChatTransport().apply {
            fetch = {
                attempts.incrementAndGet()
                throw SocketTimeoutException("timeout")
            }
        }
        val repo = HubChatRepository(
            transport = transport,
            connection = newConnection(),
            cache = FakeItemsCache(CachedChat()),
            sessions = FakeSessions(),
            scope = scope,
            continuityFactory = { chat, _ -> KotlinContinuityAdapter(chat) },
            itemsAutoRetryDelaysMillis = longArrayOf(60L, 60L, 60L),
        )
        val latest = AtomicReference(ChatSnapshot())
        val observer = observeAfterStartup(scope, repo, latest)
        try {
            awaitUntil { attempts.get() == 1 && latest.get().autoRetryPending }
            observer.cancelAndJoin()
            delay(180)
            assertEquals("Cancelled observer must cancel pending auto-retry job", 1, attempts.get())
        } finally {
            job.cancelAndJoin()
        }
    }

    @Test
    fun consecutiveFallbacksConvergeAfterThreeRetriesPreserveHasOlderAndNeverPersistCache() = runBlocking {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val attempts = AtomicInteger(0)
        val cache = FakeItemsCache(CachedChat())
        val transport = FakeChatTransport().apply {
            fetch = {
                attempts.incrementAndGet()
                // Server returns fallback: true even with hasMore = false -> must NOT lock loadOlder or anchor!
                ItemsResponse(items = listOf(item(10)), hasMore = false, toSeq = 10, fallback = true)
            }
        }
        val repo = HubChatRepository(
            transport = transport,
            connection = newConnection(),
            cache = cache,
            sessions = FakeSessions(),
            scope = scope,
            continuityFactory = { chat, _ -> KotlinContinuityAdapter(chat) },
            itemsAutoRetryDelaysMillis = longArrayOf(15L, 20L, 25L),
        )
        val latest = AtomicReference(ChatSnapshot())
        val observer = observeAfterStartup(scope, repo, latest)
        try {
            awaitUntil { attempts.get() == 4 && !latest.get().retrying && !latest.get().autoRetryPending }
            delay(80)
            assertEquals("Initial + 3 fallback retries = 4 attempts total", 4, attempts.get())
            assertTrue(latest.get().partial)
            assertFalse(latest.get().anchored)
            assertFalse(latest.get().autoRetryPending)
            assertTrue("Fallback with unproven history start must keep hasOlder = true", latest.get().hasOlder)
            assertTrue("Fallback page must never persist cache", cache.saved.items.isEmpty())
        } finally {
            observer.cancelAndJoin()
            job.cancelAndJoin()
        }
    }

    @Test
    fun unanchoredIncrementalWsPushWithFromSeqOrNoPageErrorDoesNotAnchorOrAdvanceCovered() = runBlocking {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val attempts = AtomicInteger(0)
        val queries = CopyOnWriteArrayList<ItemsQuery>()
        val cache = FakeItemsCache(CachedChat())
        val transport = FakeChatTransport().apply {
            fetch = { q ->
                queries += q
                when (attempts.incrementAndGet()) {
                    1 -> ItemsResponse(items = listOf(item(10)), hasMore = true, toSeq = 10, fallback = true)
                    else -> ItemsResponse(items = listOf(item(1), item(10), item(50)), hasMore = false, toSeq = 50)
                }
            }
        }
        val connection = newConnection()
        val repo = HubChatRepository(
            transport = transport,
            connection = connection,
            cache = cache,
            sessions = FakeSessions(),
            scope = scope,
            continuityFactory = { chat, _ -> KotlinContinuityAdapter(chat) },
            itemsAutoRetryDelaysMillis = longArrayOf(10_000L, 10_000L, 10_000L),
        )
        val latest = AtomicReference(ChatSnapshot())
        val observer = observeAfterStartup(scope, repo, latest)
        try {
            awaitUntil { attempts.get() == 1 && latest.get().partial && latest.get().autoRetryPending }
            assertNull("Fallback-only load has no pageError yet", latest.get().pageError)

            // Incremental WS push WITH non-null fromSeq arrives while unanchored and pageError == null!
            connection.events.emit(ItemsEvent(key.machineId, key.sessionId, items = listOf(item(50)), fromSeq = 49, toSeq = 50, backlog = false, hasMore = null))
            awaitUntil { latest.get().items.any { it.seq == 50 } }
            assertFalse("Unanchored incremental push with fromSeq must never anchor", latest.get().anchored)
            assertTrue("Auto-retry must stay armed after unanchored push", latest.get().autoRetryPending)
            assertTrue("Unanchored incremental push must never persist cache", cache.saved.items.isEmpty())

            // Manual retry fetches full tail (no afterSeq jump) and anchors cleanly.
            repo.retryLatest(key)
            awaitUntil { latest.get().anchored && latest.get().items.map { it.seq } == listOf(1, 10, 50) }
            assertTrue(queries.last().afterSeq == null)
        } finally {
            observer.cancelAndJoin()
            job.cancelAndJoin()
        }
    }

    @Test
    fun multiPageCatchUpOnlyAnchorsOnFinalNonFallbackPageWithoutMoreAfter() = runBlocking {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val afterCalls = AtomicInteger(0)
        val transport = FakeChatTransport().apply {
            fetch = { q ->
                when {
                    q.afterSeq == null -> ItemsResponse(items = listOf(item(1)), hasMore = false, history = "h", toSeq = 1)
                    afterCalls.incrementAndGet() == 1 ->
                        ItemsResponse(items = listOf(item(2)), hasMore = false, moreAfter = true, history = "h", fromSeq = 1, toSeq = 2)
                    else ->
                        ItemsResponse(items = listOf(item(3)), hasMore = false, moreAfter = false, history = "h", fromSeq = 2, toSeq = 3)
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
            awaitUntil { latest.get().anchored && latest.get().items.map { it.seq } == listOf(1) }
            // Trigger catch-up via gap push: first FetchAfter has moreAfter=true, second has moreAfter=false.
            connection.events.emit(ItemsEvent(key.machineId, key.sessionId, items = listOf(item(3)), history = "h", fromSeq = 2, toSeq = 3))
            awaitUntil { latest.get().anchored && latest.get().items.map { it.seq } == listOf(1, 2, 3) }
            assertEquals(2, afterCalls.get())
        } finally {
            observer.cancelAndJoin()
            job.cancelAndJoin()
        }
    }

    @Test
    fun rustAsyncPathHandlesTimeoutAutoRetryFallbackBudgetAndUnanchoredWsPush() = runBlocking {
        val frames = ManualFrames()
        val driver = RustContinuityDriver(frames)
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Unconfined)
        val attempts = AtomicInteger(0)
        val cache = FakeItemsCache(CachedChat())
        val transport = FakeChatTransport().apply {
            fetch = {
                when (attempts.incrementAndGet()) {
                    1 -> throw SocketTimeoutException("async timeout")
                    2 -> ItemsResponse(items = listOf(item(10)), hasMore = false, toSeq = 10, fallback = true)
                    else -> ItemsResponse(items = listOf(item(1), item(10), item(20)), hasMore = false, history = "h", toSeq = 20)
                }
            }
        }
        val connection = newConnection()
        val repo = HubChatRepository(
            transport = transport,
            connection = connection,
            cache = cache,
            sessions = FakeSessions(),
            scope = scope,
            continuityFactory = { chat, applied -> RustContinuityAdapter(chat, driver, applied) },
            itemsAutoRetryDelaysMillis = longArrayOf(30L, 10_000L, 10_000L),
        )
        val latest = AtomicReference(ChatSnapshot())
        val observer = observeAfterStartup(scope, repo, latest)
        try {
            // 1. Initial timeout sets Timeout error & arms auto-retry on async path.
            pumpFrames(frames) { attempts.get() == 1 && latest.get().pageErrorKind == ItemsErrorKind.Timeout && latest.get().autoRetryPending }

            // 2. Unanchored incremental WS push (with fromSeq != null) while unanchored must NOT clear pageError or anchor!
            connection.events.emit(ItemsEvent(key.machineId, key.sessionId, items = listOf(item(20)), fromSeq = 19, toSeq = 20, backlog = false, hasMore = null))
            pumpFrames(frames) { latest.get().items.any { it.seq == 20 } }
            assertEquals(ItemsErrorKind.Timeout, latest.get().pageErrorKind)
            assertFalse("Async unanchored WS push must never anchor", latest.get().anchored)
            assertTrue(latest.get().autoRetryPending)
            assertTrue("Async unanchored WS push must not persist cache", cache.saved.items.isEmpty())

            // 3. First auto-retry (30ms) returns fallback: true -> keeps hasOlder = true, partial = true, anchored = false, pageError intact, next retry armed!
            pumpFrames(frames) { attempts.get() == 2 && latest.get().partial && latest.get().items.any { it.seq == 10 } }
            assertFalse(latest.get().anchored)
            assertTrue("Async fallback page must preserve hasOlder = true", latest.get().hasOlder)
            assertEquals(ItemsErrorKind.Timeout, latest.get().pageErrorKind)
            assertTrue("Async fallback must keep auto-retry pending for remaining budget", latest.get().autoRetryPending)
            assertTrue("Async fallback must never persist cache", cache.saved.items.isEmpty())

            // 4. Manual retry receives authoritative non-fallback page -> anchors, clears pageError, persists cache!
            repo.retryLatest(key)
            pumpFrames(frames) { latest.get().anchored && latest.get().pageError == null && latest.get().items.map { it.seq } == listOf(1, 10, 20) }
            assertFalse(latest.get().partial)
            assertFalse(latest.get().autoRetryPending)
            assertTrue(cache.saved.items.isNotEmpty())
        } finally {
            observer.cancelAndJoin()
            job.cancelAndJoin()
            driver.close()
        }
    }

    @Test
    fun rustAsyncPathConsecutiveFallbacksConvergeAfterThreeRetries() = runBlocking {
        val frames = ManualFrames()
        val driver = RustContinuityDriver(frames)
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Unconfined)
        val attempts = AtomicInteger(0)
        val transport = FakeChatTransport().apply {
            fetch = {
                attempts.incrementAndGet()
                ItemsResponse(items = listOf(item(5)), hasMore = false, toSeq = 5, fallback = true)
            }
        }
        val repo = HubChatRepository(
            transport = transport,
            connection = newConnection(),
            cache = FakeItemsCache(CachedChat()),
            sessions = FakeSessions(),
            scope = scope,
            continuityFactory = { chat, applied -> RustContinuityAdapter(chat, driver, applied) },
            itemsAutoRetryDelaysMillis = longArrayOf(15L, 20L, 25L),
        )
        val latest = AtomicReference(ChatSnapshot())
        val observer = observeAfterStartup(scope, repo, latest)
        try {
            pumpFrames(frames) { attempts.get() == 4 && !latest.get().retrying && !latest.get().autoRetryPending }
            delay(80)
            frames.run()
            assertEquals("Async initial + 3 fallback retries = 4 total", 4, attempts.get())
            assertFalse(latest.get().anchored)
            assertTrue(latest.get().partial)
            assertFalse(latest.get().autoRetryPending)
        } finally {
            observer.cancelAndJoin()
            job.cancelAndJoin()
            driver.close()
        }
    }

    private suspend fun pumpFrames(frames: ManualFrames, done: () -> Boolean) = withTimeout(5_000) {
        while (!done()) {
            frames.run()
            delay(2)
        }
    }

    private class ManualFrames : ContinuityFrameScheduler {
        private val queue = ConcurrentLinkedQueue<() -> Unit>()
        override fun afterFirstFrame(start: () -> Unit) = start()
        override fun schedule(frame: () -> Unit) { queue.add(frame) }
        override suspend fun submitted(core: RustCore) { check(core.flush(5_000)) }
        fun run() {
            val count = queue.size
            repeat(count) { queue.poll()?.invoke() }
        }
    }
}
