package persona.feature.chat

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Injected
import persona.core.contracts.Item
import persona.core.contracts.SessionKey
import persona.core.contracts.api.QuestionReadsResult
import persona.core.contracts.api.QuestionReadsSnapshot
import persona.core.domain.lines.LineItem
import persona.core.domain.lines.LineOptions
import persona.core.domain.lines.chatLines
import java.io.IOException
import java.time.Instant

@OptIn(ExperimentalCoroutinesApi::class)
class QuestionReadsTest {
    private val chatKey = SessionKey("mac-1", "main")

    // ---- 50% visibility boundaries ----

    @Test fun normalItemRequiresExact50PercentVisibility() {
        // Viewport [0, 800], item height 100.
        assertFalse(QuestionReadVisibility.isVisibleEnough(itemStart = -51, itemEnd = 49, viewportStart = 0, viewportEnd = 800))
        assertTrue(QuestionReadVisibility.isVisibleEnough(itemStart = -50, itemEnd = 50, viewportStart = 0, viewportEnd = 800))
        // Bottom edge clipping: 49px visible vs 50px visible.
        assertFalse(QuestionReadVisibility.isVisibleEnough(itemStart = 751, itemEnd = 851, viewportStart = 0, viewportEnd = 800))
        assertTrue(QuestionReadVisibility.isVisibleEnough(itemStart = 750, itemEnd = 850, viewportStart = 0, viewportEnd = 800))
        // Off-screen and degenerate zero heights never count.
        assertFalse(QuestionReadVisibility.isVisibleEnough(itemStart = 800, itemEnd = 900, viewportStart = 0, viewportEnd = 800))
        assertFalse(QuestionReadVisibility.isVisibleEnough(itemStart = 100, itemEnd = 100, viewportStart = 0, viewportEnd = 800))
        assertFalse(QuestionReadVisibility.isVisibleEnough(itemStart = 0, itemEnd = 100, viewportStart = 10, viewportEnd = 10))
    }

    @Test fun tallItemTallerThanViewportRequires50PercentOfViewport() {
        // Viewport [0, 800] (height 800), tall item height 2000.
        // 399px visible = 49.875% of viewport -> false.
        assertFalse(QuestionReadVisibility.isVisibleEnough(itemStart = 401, itemEnd = 2401, viewportStart = 0, viewportEnd = 800))
        // 400px visible = 50.0% of viewport -> true.
        assertTrue(QuestionReadVisibility.isVisibleEnough(itemStart = 400, itemEnd = 2400, viewportStart = 0, viewportEnd = 800))
        // Top-clipped tall item: 399px visible -> false; 400px visible -> true.
        assertFalse(QuestionReadVisibility.isVisibleEnough(itemStart = -1601, itemEnd = 399, viewportStart = 0, viewportEnd = 800))
        assertTrue(QuestionReadVisibility.isVisibleEnough(itemStart = -1600, itemEnd = 400, viewportStart = 0, viewportEnd = 800))

        // Viewport height 100, tall item height 400: 49% -> false, 50% -> true.
        assertFalse(QuestionReadVisibility.isVisibleEnough(itemStart = 51, itemEnd = 451, viewportStart = 0, viewportEnd = 100))
        assertTrue(QuestionReadVisibility.isVisibleEnough(itemStart = 50, itemEnd = 450, viewportStart = 0, viewportEnd = 100))
    }

    @Test fun visibleTargetsRespectActiveFlagAndPartialTiledReplies() {
        val target = QuestionReadTarget("u1")
        val targets = mapOf("w-u1/latest-text" to target)
        val spans = listOf(VisibleItemSpan("w-u1/latest-text", offset = 0, size = 100))

        // Inactive/background never qualifies.
        assertTrue(
            QuestionReadVisibility.visibleTargets(spans, viewportStart = 0, viewportEnd = 800, targetsByLineKey = targets, isActive = false).isEmpty(),
        )
        assertEquals(
            listOf(target),
            QuestionReadVisibility.visibleTargets(spans, viewportStart = 0, viewportEnd = 800, targetsByLineKey = targets, isActive = true),
        )

        // Partially mounted tiled reply (1 of 3 tiles mounted, height 300 in viewport 800 -> 37.5% of viewport) must NOT qualify yet.
        val tile1 = listOf(VisibleItemSpan(replyBlockKey("w-u1/latest-text", 0, 0), offset = 0, size = 300))
        assertTrue(
            QuestionReadVisibility.visibleTargets(
                tile1, viewportStart = 0, viewportEnd = 800, targetsByLineKey = targets, isActive = true, expectedTileCount = { 3 },
            ).isEmpty(),
        )
        // Once mounted tiles cover 400px (50% of 800px viewport), it qualifies.
        val twoTiles = listOf(
            VisibleItemSpan(replyBlockKey("w-u1/latest-text", 0, 0), offset = 0, size = 200),
            VisibleItemSpan(replyBlockKey("w-u1/latest-text", 0, 1), offset = 200, size = 200),
        )
        assertEquals(
            listOf(target),
            QuestionReadVisibility.visibleTargets(
                twoTiles, viewportStart = 0, viewportEnd = 800, targetsByLineKey = targets, isActive = true, expectedTileCount = { 3 },
            ),
        )
    }

    // ---- Target extraction from completed vs running/unanswered turns ----

    @Test fun questionReadTargetsIncludesOnlyCompletedAnsweredOwnTurns() {
        val items = listOf(
            Item(id = "u1#0", seq = 1, ts = "2026-11-01T10:00:00Z", role = "user", kind = "text", text = "First question"),
            Item(id = "a1", seq = 2, ts = "2026-11-01T10:00:05Z", role = "assistant", kind = "text", text = "First answer"),
            // Injected Persona message: must not become a question-read target.
            Item(
                id = "inj1", seq = 3, ts = "2026-11-01T10:01:00Z", role = "user", kind = "text", text = "Scheduled check",
                injected = Injected(kind = "task", title = "Scheduled"),
            ),
            Item(id = "inj-a1", seq = 4, ts = "2026-11-01T10:01:05Z", role = "assistant", kind = "text", text = "Checked"),
            // Unanswered new turn at the tail.
            Item(id = "u2#0", seq = 5, ts = "2026-11-01T10:02:00Z", role = "user", kind = "text", text = "Second question"),
        )
        val snapshot = chatLines(items.map(::LineItem), LineOptions(live = false))
        val index = questionReadTargets(
            turns = snapshot.turns,
            lines = snapshot.lines,
            liveTurnId = snapshot.liveTurnId,
            live = false,
            canonicalItemIds = mapOf("u1#0" to "u1-canonical#2"),
        )
        // Only completed turn 1 is indexed, with canonicalized entry ID (part suffix stripped).
        assertEquals(1, index.answerTargetsByLineKey.size)
        val target = index.answerTargetsByLineKey.values.single()
        assertEquals("u1-canonical", target.inputId)
        assertEquals(Instant.parse("2026-11-01T10:00:05Z"), target.answeredAt)
        // Jump map includes both the answer row and its owning user question row.
        assertEquals(2, index.jumpTargetsByLineKey.size)
        assertTrue(index.jumpTargetsByLineKey.values.all { it.inputId == "u1-canonical" })

        // While a turn with a streaming/live reply is running, it is excluded.
        val runningItems = items + Item(id = "a2", seq = 6, ts = "2026-11-01T10:02:02Z", role = "assistant", kind = "text", text = "Typing…")
        val liveSnapshot = chatLines(runningItems.map(::LineItem), LineOptions(live = true))
        val liveIndex = questionReadTargets(
            turns = liveSnapshot.turns,
            lines = liveSnapshot.lines,
            liveTurnId = liveSnapshot.liveTurnId,
            live = true,
            streamingItemIds = setOf("a2"),
        )
        assertEquals(setOf("u1"), liveIndex.answerTargetsByLineKey.values.map { it.inputId }.toSet())
    }

    // ---- Synchronizer: load, dedup, <=200 batching, retry, 404/405, active-only, session isolation ----

    @Test fun loadsExistingMarksDeduplicatesLocallyAndDropsAlreadySyncedIds() = runTest {
        val hub = FakeHub()
        val getGate = Gate<QuestionReadsResult<QuestionReadsSnapshot>>()
        hub.holdGet(getGate)
        val sync = QuestionReadsSynchronizer(backgroundScope, hub)

        val token = sync.open(chatKey, isActive = true)
        getGate.awaitStarted()
        // Marks arriving while GET is in-flight are immediately retained locally and wait for GET before POST.
        sync.markRead(
            token,
            listOf(
                QuestionReadTarget("already#0", Instant.parse("2026-11-01T10:00:00Z")),
                QuestionReadTarget("older", Instant.parse("2026-11-01T08:00:00Z")),
                QuestionReadTarget("fresh#1", Instant.parse("2026-11-01T10:05:00Z")),
                QuestionReadTarget("fresh#2", Instant.parse("2026-11-01T10:05:00Z")),
            ),
        )
        assertEquals(setOf("already", "older", "fresh"), sync.snapshot(chatKey)?.ids)
        assertTrue(hub.posts.isEmpty())

        getGate.complete(
            QuestionReadsResult.Ok(QuestionReadsSnapshot(since = "2026-11-01T09:00:00Z", ids = listOf("already", "remote"))),
        )
        sync.awaitIdle(chatKey)

        // Only "fresh" is POSTed ("already" was on hub, "older" predates since, duplicate "fresh" deduplicated).
        assertEquals(listOf(chatKey to listOf("fresh")), hub.posts)
        assertEquals(setOf("already", "older", "fresh", "remote"), sync.snapshot(chatKey)?.ids)
        assertEquals(0, sync.snapshot(chatKey)?.pendingCount)

        // Marking "fresh" or "remote" again emits zero additional POSTs.
        sync.markRead(token, listOf(QuestionReadTarget("fresh"), QuestionReadTarget("remote")))
        sync.awaitIdle(chatKey)
        assertEquals(1, hub.posts.size)
    }

    @Test fun splitsOver200IdsIntoOrderedBatchesAndRetriesOnlyUnacknowledgedOnTransientFailure() = runTest {
        val hub = FakeHub()
        hub.enqueuePost { QuestionReadsResult.Ok(Unit) }
        hub.enqueuePost { throw IOException("temporary network error") }
        val sync = QuestionReadsSynchronizer(backgroundScope, hub)

        val token = sync.open(chatKey, isActive = true)
        sync.awaitIdle(chatKey)

        val allIds = (0 until 450).map { "q$it" }
        sync.markRead(token, allIds.map { QuestionReadTarget(it) })
        sync.awaitIdle(chatKey)

        // Batch 1 (200) succeeded, batch 2 (200) failed -> 250 remain pending, all 450 kept locally.
        assertEquals(listOf(200, 200), hub.posts.map { it.second.size })
        assertEquals(allIds.toSet(), sync.snapshot(chatKey)?.ids)
        assertEquals(250, sync.snapshot(chatKey)?.pendingCount)

        // Returning to foreground (inactive -> active) retries the remaining 250 in 200 + 50 batches.
        sync.setActive(token, false)
        sync.setActive(token, true)
        sync.awaitIdle(chatKey)

        assertEquals(listOf(200, 200, 200, 50), hub.posts.map { it.second.size })
        val acknowledged = hub.posts[0].second + hub.posts[2].second + hub.posts[3].second
        assertEquals(allIds, acknowledged)
        assertEquals(0, sync.snapshot(chatKey)?.pendingCount)
    }

    @Test fun transientGetFailureRetainsPendingMarksAndRetriesOnReopen() = runTest {
        val hub = FakeHub()
        hub.enqueueGet { throw IOException("503") }
        val sync = QuestionReadsSynchronizer(backgroundScope, hub)

        val first = sync.open(chatKey, isActive = true)
        sync.awaitIdle(chatKey)
        sync.markRead(first, listOf(QuestionReadTarget("u1")))
        sync.awaitIdle(chatKey)
        // Second GET succeeds on the mark event and flushes u1.
        assertEquals(2, hub.getCount)
        assertEquals(listOf(chatKey to listOf("u1")), hub.posts)

        // Now fail POST, close, and reopen: GET runs first and drops anything already synced elsewhere, then posts remaining.
        hub.enqueuePost { throw IOException("offline") }
        sync.markRead(first, listOf(QuestionReadTarget("u2"), QuestionReadTarget("u3")))
        sync.awaitIdle(chatKey)
        assertEquals(2, sync.snapshot(chatKey)?.pendingCount)

        hub.enqueueGet {
            QuestionReadsResult.Ok(QuestionReadsSnapshot(since = "2026-11-01T00:00:00Z", ids = listOf("u2")))
        }
        sync.close(first)
        sync.open(chatKey, isActive = true)
        sync.awaitIdle(chatKey)

        assertEquals(listOf("u3"), hub.posts.last().second)
        assertEquals(0, sync.snapshot(chatKey)?.pendingCount)
    }

    @Test fun inactiveSessionRejectsMarksAndPausesPendingBatchesUntilResumed() = runTest {
        val hub = FakeHub()
        val postGate = Gate<QuestionReadsResult<Unit>>()
        hub.holdPost(postGate)
        val sync = QuestionReadsSynchronizer(backgroundScope, hub)

        val token = sync.open(chatKey, isActive = false)
        sync.markRead(token, listOf(QuestionReadTarget("bg-ignored")))
        sync.awaitIdle(chatKey)
        assertEquals(0, hub.getCount)
        assertTrue(hub.posts.isEmpty())
        assertTrue(sync.snapshot(chatKey)?.ids.orEmpty().isEmpty())

        // Become active -> GET runs, then 201 marks start batch 1 (200).
        sync.setActive(token, true)
        sync.markRead(token, (0 until 201).map { QuestionReadTarget("q$it") })
        postGate.awaitStarted()
        // Background while batch 1 is in-flight: batch 1 completes, batch 2 pauses, new background mark rejected.
        sync.setActive(token, false)
        sync.markRead(token, listOf(QuestionReadTarget("bg-rejected")))
        postGate.complete(QuestionReadsResult.Ok(Unit))
        sync.awaitIdle(chatKey)
        assertEquals(listOf(200), hub.posts.map { it.second.size })
        assertFalse("bg-rejected" in sync.snapshot(chatKey)?.ids.orEmpty())

        // Resuming flushes the remaining 1 ID.
        sync.setActive(token, true)
        sync.awaitIdle(chatKey)
        assertEquals(listOf(200, 1), hub.posts.map { it.second.size })
    }

    @Test fun unsupported404Or405DegradesSessionToLocalOnlyWithoutAffectingOtherSessions() = runTest {
        val hub = FakeHub()
        hub.enqueueGet { QuestionReadsResult.Unsupported }
        val sync = QuestionReadsSynchronizer(backgroundScope, hub)

        val first = sync.open(chatKey, isActive = true)
        sync.markRead(first, listOf(QuestionReadTarget("local-1")))
        sync.awaitIdle(chatKey)
        val snap = sync.snapshot(chatKey)
        assertNotNull(snap)
        assertTrue(snap!!.localOnly)
        assertEquals(setOf("local-1"), snap.ids)
        assertEquals(0, snap.pendingCount)
        assertEquals(1, hub.getCount)
        assertTrue(hub.posts.isEmpty())

        // Reopen and mark again: stays local-only with zero further requests.
        sync.close(first)
        val reopened = sync.open(chatKey, isActive = true)
        sync.markRead(reopened, listOf(QuestionReadTarget("local-2")))
        sync.awaitIdle(chatKey)
        assertEquals(1, hub.getCount)
        assertTrue(hub.posts.isEmpty())
        assertEquals(setOf("local-1", "local-2"), sync.snapshot(chatKey)?.ids)

        // Another session still syncs normally.
        val other = SessionKey("mac-2", "other")
        val otherToken = sync.open(other, isActive = true)
        sync.markRead(otherToken, listOf(QuestionReadTarget("other-1")))
        sync.awaitIdle(other)
        assertEquals(listOf(other to listOf("other-1")), hub.posts)
    }

    @Test fun sessionSwitchIsolatesBooksAndFencesStaleCallbacksAndInFlightResponses() = runTest {
        val hub = FakeHub()
        val firstGetGate = Gate<QuestionReadsResult<QuestionReadsSnapshot>>()
        hub.holdGet(firstGetGate)
        val sync = QuestionReadsSynchronizer(backgroundScope, hub)

        val sessionA = SessionKey("mac-1", "session-a")
        val sessionB = SessionKey("mac-1", "session-b")

        val tokenA = sync.open(sessionA, isActive = true)
        firstGetGate.awaitStarted()
        sync.markRead(tokenA, listOf(QuestionReadTarget("a1")))

        // Switch to session B while A's GET is still in-flight.
        val tokenB = sync.open(sessionB, isActive = true)
        sync.markRead(tokenA, listOf(QuestionReadTarget("stale-a")))
        sync.markRead(tokenB, listOf(QuestionReadTarget("b1")))
        sync.awaitIdle(sessionB)

        // Complete A's in-flight GET: its marks land ONLY in A's book, never B's.
        firstGetGate.complete(
            QuestionReadsResult.Ok(QuestionReadsSnapshot(since = "2026-11-01T00:00:00Z", ids = listOf("remote-a"))),
        )
        sync.awaitIdle(sessionA)

        assertEquals(setOf("b1"), sync.snapshot(sessionB)?.ids)
        assertEquals(listOf(sessionB to listOf("b1")), hub.posts)
        assertEquals(setOf("a1", "remote-a"), sync.snapshot(sessionA)?.ids)

        // Reopen A and verify old tokenA close/mark calls are completely fenced.
        val reopenedA = sync.open(sessionA, isActive = true)
        sync.close(tokenA)
        sync.setActive(tokenA, false)
        sync.markRead(tokenA, listOf(QuestionReadTarget("fenced-a")))
        sync.awaitIdle(sessionA)

        assertEquals(setOf("a1", "remote-a"), sync.snapshot(sessionA)?.ids)
        assertEquals(
            listOf(sessionB to listOf("b1"), sessionA to listOf("a1")),
            hub.posts,
        )
        assertNull(sync.snapshot(SessionKey("mac-1", "never-opened")))
        sync.close(reopenedA)
    }

    private class Gate<T> {
        private val started = CompletableDeferred<Unit>()
        private val result = CompletableDeferred<T>()

        suspend fun awaitStarted() = started.await()
        fun complete(value: T) { result.complete(value) }
        suspend fun suspend(): T {
            started.complete(Unit)
            return result.await()
        }
    }

    private class FakeHub : QuestionReadsTransport {
        private val getPlans = ArrayDeque<suspend () -> QuestionReadsResult<QuestionReadsSnapshot>>()
        private val postPlans = ArrayDeque<suspend () -> QuestionReadsResult<Unit>>()
        var getCount = 0
            private set
        val posts = mutableListOf<Pair<SessionKey, List<String>>>()

        fun enqueueGet(plan: suspend () -> QuestionReadsResult<QuestionReadsSnapshot>) { getPlans.addLast(plan) }
        fun enqueuePost(plan: suspend () -> QuestionReadsResult<Unit>) { postPlans.addLast(plan) }
        fun holdGet(gate: Gate<QuestionReadsResult<QuestionReadsSnapshot>>) { enqueueGet { gate.suspend() } }
        fun holdPost(gate: Gate<QuestionReadsResult<Unit>>) { enqueuePost { gate.suspend() } }

        override suspend fun load(session: SessionKey): QuestionReadsResult<QuestionReadsSnapshot> {
            getCount++
            return if (getPlans.isNotEmpty()) getPlans.removeFirst().invoke()
            else QuestionReadsResult.Ok(QuestionReadsSnapshot(since = "2026-11-01T00:00:00Z", ids = emptyList()))
        }

        override suspend fun post(session: SessionKey, ids: List<String>): QuestionReadsResult<Unit> {
            posts += session to ids
            return if (postPlans.isNotEmpty()) postPlans.removeFirst().invoke()
            else QuestionReadsResult.Ok(Unit)
        }
    }
}
