package persona.platform.notify

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import persona.core.contracts.generated.ExtensionAlertCategory
import persona.core.contracts.generated.ExtensionAlertCategories
import persona.core.contracts.generated.ExtensionAlertCategoryID
import persona.core.contracts.generated.ExtensionAlertPriority
import persona.core.contracts.generated.ExtensionID
import java.io.IOException
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

/**
 * GPT findings for PR #23066 (slice T13402-16). The multi-hub union coordinator went through several safety
 * rounds:
 *  - Round 4: deletion could be authorized by a vacuous/featureless/stale authority (initial `emptyList()`
 *    emission, featureless-only old hubs, a failed current refetch with a retained snapshot). The split
 *    `union` (non-destructive upsert) vs `deletionUnionIfAuthorized` (gated sync) was introduced.
 *  - Round 5: the per-hub fetches were serial, so a stalled first hub blocked healthy hubs' upserts; they now
 *    run concurrently with completion-order settlement.
 *  - Round 6 (the blocking finding fixed here): category-list freshness was tied to the socket generation key.
 *    Category lists can change on extension install/upgrade/removal WITHOUT any hello generation change, so after
 *    hubs A and B synced, A added a category and an alert lazily created its channel, and B disconnected/was
 *    removed, the unchanged A key was not refetched; the tracker still held A's earlier success as current and
 *    the deleting sync reconciled A's stale snapshot, deleting the valid lazy channel (and its active
 *    notification). A successful response overtaken by a newly categorized alert had the same TOCTOU.
 *
 * The fix makes freshness PER SWEEP: every key-set emission opens a sweep that refetches EVERY live
 * feature-advertising hub, and deletion authority requires a successful result for every such hub IN THAT SWEEP
 * (an earlier sweep's success no longer carries over). Channels lazily created during a sweep are recorded in
 * [ExtensionLazyChannelClaims] and passed to the reconcile callback as protected ids; they are adjudicated only by
 * a later complete sweep started after their creation. These tests hold the state machine and the collector's
 * two-callback drive; the real NotificationManager consequences (the B-removal stale-snapshot deletion path and
 * the during-sweep protection lifecycle) are in `ExtensionNotificationChannelsAndroidTest`.
 */
class ExtensionChannelUnionReconciliationTest {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)

    @Before fun resetLazyClaims() {
        ExtensionLazyChannelClaims.resetForTest()
    }

    @After fun tearDown() {
        scope.cancel()
        ExtensionLazyChannelClaims.resetForTest()
    }

    private fun category(extension: String, id: String = "cat", title: String = id, priority: ExtensionAlertPriority = ExtensionAlertPriority.P1) =
        ExtensionAlertCategory(
            extension = ExtensionID(extension),
            extensionName = extension,
            id = ExtensionAlertCategoryID(id),
            title = title,
            priority = priority,
        )

    private fun key(
        connectionId: String,
        generation: Long = 1,
        features: Set<String> = setOf(ExtensionNotificationChannels.FEATURE),
        helloKnown: Boolean = true,
    ) = ExtensionChannelConnection(connectionId, generation, features, helloKnown)

    private fun ids(categories: List<ExtensionAlertCategory>): List<String> =
        categories.map { ExtensionNotificationChannels.channelId(it.extension.raw, it.id.raw) }

    private fun awaitUntil(timeoutMs: Long = 5_000, condition: () -> Boolean) {
        val deadline = System.currentTimeMillis() + timeoutMs
        while (System.currentTimeMillis() < deadline) {
            if (condition()) return
            Thread.sleep(10)
        }
        throw AssertionError("condition not met within ${timeoutMs}ms")
    }

    // --- Pure tracker: the deletion-safety state machine -------------------------------------------

    @Test fun unionOfTwoLiveHubsKeepsBothSnapshotsAndDedupsSharedChannel() {
        val tracker = ExtensionChannelUnionTracker()
        val toFetch = tracker.beginSweep(listOf(key("hub-a"), key("hub-b")))
        assertEquals(setOf("hub-a", "hub-b"), toFetch.map { it.connectionId }.toSet())

        tracker.recordResult(key("hub-a"), listOf(category("ext-a", "a-cat")))
        assertNull("no deletion union before every live connection settles", tracker.deletionUnionIfAuthorized())
        tracker.recordResult(key("hub-b"), listOf(category("ext-b", "b-cat")))
        val union = requireNotNull(tracker.deletionUnionIfAuthorized())
        assertEquals(setOf("ext.ext-a.a-cat", "ext.ext-b.b-cat"), ids(union).toSet())
        assertTrue(tracker.isDeletionAuthorized())
    }

    @Test fun categoryEmptySuccessfulHubDoesNotDeleteOtherConnectedHubChannels() {
        // The exact multi-hub scenario: Hub A answers a successful EMPTY list; Hub B has its own categories. The
        // authorized union is B's list; A's own stale channel is deletable, B's channel survives.
        val tracker = ExtensionChannelUnionTracker()
        tracker.beginSweep(listOf(key("hub-a"), key("hub-b")))
        // A's empty 2xx list is a successful answer for A, but B has not reported yet.
        tracker.recordResult(key("hub-a"), emptyList())
        assertNull(tracker.deletionUnionIfAuthorized())
        tracker.recordResult(key("hub-b"), listOf(category("ext-b", "b-cat")))

        val union = requireNotNull(tracker.deletionUnionIfAuthorized())
        val existingDeviceChannels = listOf(
            "ext.ext-a.old-cat",   // A no longer lists any category: A's own channel is deletable.
            "ext.ext-b.b-cat",     // B still lists it: must survive.
            "alert",
        )
        val plan = ExtensionNotificationChannels.plan(existingDeviceChannels, union)
        assertEquals(listOf("ext.ext-a.old-cat"), plan.delete)
        assertEquals(listOf("ext.ext-b.b-cat"), plan.rename.map { it.id })
    }

    @Test fun successfulEmptyListFromTheOnlyFeatureHubIsAuthoritativeAndMayDelete() {
        // Contrast with the no-source cases below: a real successful empty 2xx answer from the sole feature
        // hub IS a complete current list, so deletion authority holds and plan deletes every ext.* channel.
        val tracker = ExtensionChannelUnionTracker()
        tracker.beginSweep(listOf(key("hub-a")))
        tracker.recordResult(key("hub-a"), emptyList())
        assertTrue(tracker.isDeletionAuthorized())
        val union = requireNotNull(tracker.deletionUnionIfAuthorized())
        assertTrue(union.isEmpty())
        val plan = ExtensionNotificationChannels.plan(listOf("ext.a.b", "alert"), union)
        assertEquals(listOf("ext.a.b"), plan.delete)
    }

    @Test fun emptyKeySetAtStartupIsNotAuthoritativeAndHasNoUnion() {
        // Finding 1 (hosted 145464326553): the flow's initial emptyList() emission (before groups load / no
        // groups) used to be vacuously authoritative and applied an empty union that deleted every ext.* channel.
        val tracker = ExtensionChannelUnionTracker()
        val toFetch = tracker.beginSweep(emptyList())
        assertTrue(toFetch.isEmpty())
        assertFalse(tracker.isDeletionAuthorized())
        assertNull(tracker.deletionUnionIfAuthorized())
        assertTrue(tracker.union().isEmpty())
    }

    @Test fun featurelessOnlyOldHubsAreANoOpEvenWhenHelloIsKnown() {
        // Finding 1: a set of only old/featureless hubs has no category list. The old `all { !supports -> true }`
        // rule made this authoritative with an empty union and could delete channels; it must be a complete no-op.
        val tracker = ExtensionChannelUnionTracker()
        val toFetch = tracker.beginSweep(listOf(key("old-hub", features = emptySet())))
        assertTrue(toFetch.isEmpty())
        assertFalse(tracker.isDeletionAuthorized())
        assertNull(tracker.deletionUnionIfAuthorized())
        assertTrue(tracker.union().isEmpty())
    }

    @Test fun featureLessOldHubAlongsideSuccessfulNewHubDoesNotBlockTheUnion() {
        // A featureless old hub is skipped (never fetched) but a successful feature hub still authorizes the union.
        val tracker = ExtensionChannelUnionTracker()
        val toFetch = tracker.beginSweep(listOf(
            key("old-hub", features = emptySet()),
            key("new-hub"),
        ))
        assertEquals(listOf("new-hub"), toFetch.map { it.connectionId })
        tracker.recordResult(key("new-hub"), listOf(category("ext-new", "c")))
        val union = requireNotNull(tracker.deletionUnionIfAuthorized())
        assertEquals(listOf("ext.ext-new.c"), ids(union))
        assertTrue(tracker.isDeletionAuthorized())
    }

    @Test fun failedRefetchWithRetainedSnapshotKeepsUnionForUpsertButWithholdsDeletion() {
        // Finding 1: gen 1 succeeded with [ext-a.a-cat]. A replacement socket's gen-2 fetch fails. The retained
        // snapshot is still safe to UPSERT (re-assert names), but deletion must wait for a successful CURRENT list:
        // the stale snapshot may miss a category a lazy alert created after gen 1.
        val tracker = ExtensionChannelUnionTracker()
        tracker.beginSweep(listOf(key("hub-a", generation = 1)))
        tracker.recordResult(key("hub-a", generation = 1), listOf(category("ext-a", "a-cat")))
        assertEquals(listOf("ext.ext-a.a-cat"), ids(requireNotNull(tracker.deletionUnionIfAuthorized())))

        tracker.beginSweep(listOf(key("hub-a", generation = 2)))
        tracker.recordResult(key("hub-a", generation = 2), null)

        // The retained union remains available for the non-destructive upsert...
        assertEquals(listOf("ext.ext-a.a-cat"), ids(tracker.union()))
        // ...but deletion authority is gone until gen 2 succeeds again.
        assertFalse(tracker.isDeletionAuthorized())
        assertNull(tracker.deletionUnionIfAuthorized())

        // A newly lazy-created category absent from the stale snapshot must not be deletable from this union:
        // the collector simply never runs sync/delete in this state.
        val stalePlan = ExtensionNotificationChannels.plan(
            existing = listOf("ext.ext-a.a-cat", "ext.ext-b.b-new", "alert"),
            categories = tracker.union(),
        )
        assertEquals(listOf("ext.ext-b.b-new"), stalePlan.delete)
        // The plan WOULD delete it only if applied destructively; the authority gate is what prevents that apply.
    }

    @Test fun firstContactFailureBlocksDeletionUntilThatHubSucceeds() {
        // Startup ordering: A fails its first fetch (no retained snapshot) while B succeeds. Applying deletion now
        // would reconcile against an incomplete union and could delete A's pre-existing channels from an earlier process.
        val tracker = ExtensionChannelUnionTracker()
        tracker.beginSweep(listOf(key("hub-a"), key("hub-b")))
        tracker.recordResult(key("hub-a"), null)
        tracker.recordResult(key("hub-b"), listOf(category("ext-b", "b-cat")))
        assertFalse(tracker.isDeletionAuthorized())
        assertNull(tracker.deletionUnionIfAuthorized())
        // B's snapshot is still available for immediate non-destructive upsert.
        assertEquals(listOf("ext.ext-b.b-cat"), ids(tracker.union()))

        // A later generation (reconnect/hello) opens a NEW sweep that refetches BOTH live feature hubs; A succeeds
        // and B's fresh sweep result also succeeds, so the union becomes deletion-authoritative again.
        tracker.beginSweep(listOf(key("hub-a", generation = 2), key("hub-b", generation = 1)))
        tracker.recordResult(key("hub-a", generation = 2), listOf(category("ext-a", "a-cat")))
        assertNull("B has not settled in the new sweep yet", tracker.deletionUnionIfAuthorized())
        tracker.recordResult(key("hub-b", generation = 1), listOf(category("ext-b", "b-cat")))
        val union = requireNotNull(tracker.deletionUnionIfAuthorized())
        assertEquals(2, union.size)
    }

    @Test fun supersededGenerationResultIsFencedWithoutOverwritingTheSnapshot() {
        val tracker = ExtensionChannelUnionTracker()
        tracker.beginSweep(listOf(key("hub-a", generation = 1)))
        // A newer key set (socket replacement) supersedes generation 1 while its fetch is still in flight.
        tracker.beginSweep(listOf(key("hub-a", generation = 2)))
        // The stale gen-1 answer must be ignored entirely.
        tracker.recordResult(key("hub-a", generation = 1), listOf(category("stale", "old")))
        assertFalse(tracker.union().any { it.extension.raw == "stale" })
        // Gen 2 has not settled yet, so no deletion union even though the stale result was fenced.
        assertNull(tracker.deletionUnionIfAuthorized())
        tracker.recordResult(key("hub-a", generation = 2), listOf(category("ext-a", "fresh")))
        assertEquals(listOf("ext.ext-a.fresh"), ids(requireNotNull(tracker.deletionUnionIfAuthorized())))
    }

    @Test fun helloLessReconnectingConnectionBlocksDeletionUntilItsHelloReturns() {
        val tracker = ExtensionChannelUnionTracker()
        // A's socket is reopening: the app still lists the group but with helloKnown=false.
        tracker.beginSweep(listOf(key("hub-a", helloKnown = false), key("hub-b")))
        tracker.recordResult(key("hub-b"), listOf(category("ext-b", "b-cat")))
        assertFalse(tracker.isDeletionAuthorized())
        assertNull(tracker.deletionUnionIfAuthorized())

        tracker.beginSweep(listOf(key("hub-a", generation = 3), key("hub-b")))
        tracker.recordResult(key("hub-a", generation = 3), listOf(category("ext-a", "a-cat")))
        // The new sweep refetches B too; its fresh success completes the authoritative union.
        assertNull(tracker.deletionUnionIfAuthorized())
        tracker.recordResult(key("hub-b"), listOf(category("ext-b", "b-cat")))
        val union = requireNotNull(tracker.deletionUnionIfAuthorized())
        assertEquals(setOf("ext.ext-a.a-cat", "ext.ext-b.b-cat"), ids(union).toSet())
    }

    @Test fun unchangedGenerationHubIsRefetchedByEverySweepAndPriorSuccessNeverAuthorizes() {
        // Round-6 finding core: after a complete sweep, a new key-set emission that leaves Hub A's key IDENTICAL
        // (same generation/features/hello) — e.g. Hub B was removed — must still fetch A again. A's earlier
        // sweep success must not carry over: until the new sweep records a fresh result, deletion is withheld even
        // though the retained snapshot is still available for non-destructive upserts.
        val tracker = ExtensionChannelUnionTracker()
        tracker.beginSweep(listOf(key("hub-a"), key("hub-b")))
        tracker.recordResult(key("hub-a"), listOf(category("ext-a", "a-cat")))
        tracker.recordResult(key("hub-b"), listOf(category("ext-b", "b-cat")))
        assertTrue(tracker.isDeletionAuthorized())

        // B leaves the live set; A's key is structurally unchanged.
        val nextFetch = tracker.beginSweep(listOf(key("hub-a")))
        assertEquals("the unchanged-generation A must be refetched in the new sweep",
            listOf("hub-a"), nextFetch.map { it.connectionId })
        assertFalse("a previous sweep's success cannot authorize the new sweep's deletion",
            tracker.isDeletionAuthorized())
        assertNull(tracker.deletionUnionIfAuthorized())
        // The retained (possibly stale) snapshot still drives upserts.
        assertEquals(listOf("ext.ext-a.a-cat"), ids(tracker.union()))

        // The fresh sweep answers with the UPDATED list that includes a category A added after sweep 1 (the alert
        // for it lazily created ext.ext-a.a-new). Only now is deletion authorized against the current picture.
        tracker.recordResult(key("hub-a"), listOf(
            category("ext-a", "a-cat"),
            category("ext-a", "a-new"),
        ))
        val union = requireNotNull(tracker.deletionUnionIfAuthorized())
        assertEquals(setOf("ext.ext-a.a-cat", "ext.ext-a.a-new"), ids(union).toSet())
        val plan = ExtensionNotificationChannels.plan(
            existing = listOf("ext.ext-a.a-cat", "ext.ext-a.a-new", "ext.ext-b.b-cat", "alert"),
            categories = union,
        )
        assertEquals(listOf("ext.ext-b.b-cat"), plan.delete)
        assertTrue(plan.rename.map { it.id }.contains("ext.ext-a.a-new"))
    }

    @Test fun removedGroupLeavesTheUnionAndItsChannelsBecomeDeletableAfterTheFreshSweep() {
        val tracker = ExtensionChannelUnionTracker()
        tracker.beginSweep(listOf(key("hub-a"), key("hub-b")))
        tracker.recordResult(key("hub-a"), listOf(category("ext-a", "a-cat")))
        tracker.recordResult(key("hub-b"), listOf(category("ext-b", "b-cat")))
        assertEquals(2, tracker.union().size)

        // Hub B's group is forgotten/closed and leaves the live set; A's key is unchanged, but the new sweep must
        // refetch A and succeed before the union authorizes deletion of B's channel.
        val toFetch = tracker.beginSweep(listOf(key("hub-a")))
        assertEquals(listOf("hub-a"), toFetch.map { it.connectionId })
        assertNull(tracker.deletionUnionIfAuthorized())
        tracker.recordResult(key("hub-a"), listOf(category("ext-a", "a-cat")))

        val union = requireNotNull(tracker.deletionUnionIfAuthorized())
        assertEquals(listOf("ext.ext-a.a-cat"), ids(union))
        val plan = ExtensionNotificationChannels.plan(listOf("ext.ext-a.a-cat", "ext.ext-b.b-cat"), union)
        assertEquals(listOf("ext.ext-b.b-cat"), plan.delete)
    }

    @Test fun unionCategoriesDedupsTheSameChannelIdAcrossHubsInFirstSnapshotOrder() {
        val union = ExtensionNotificationChannels.unionCategories(listOf(
            listOf(category("shared", "digest", title = "First name")),
            listOf(category("shared", "digest", title = "Second name")),
            listOf(category("other", "x")),
        ))
        assertEquals(listOf("ext.shared.digest", "ext.other.x"), ids(union))
        assertEquals("First name", union.first().title)
    }

    // --- Collector integration: split upsert / reconcile callbacks -------------------------------

    private class Recording {
        val upserts = CopyOnWriteArrayList<List<String>>()
        val reconciles = CopyOnWriteArrayList<List<String>>()
        /** The protected channel-id set passed to each reconcile callback, in call order. */
        val reconcileProtected = CopyOnWriteArrayList<List<String>>()
    }

    private fun startCollector(
        keys: MutableStateFlow<List<ExtensionChannelConnection>>,
        recording: Recording,
        fetch: suspend (ExtensionChannelConnection) -> ExtensionAlertCategories?,
    ) {
        scope.launch {
            collectExtensionChannelUnions(
                connections = keys,
                fetchCategories = { key -> fetch(key) },
                applyUpsert = { categories -> recording.upserts.add(ids(categories)) },
                applyReconcile = { union, protectedIds ->
                    recording.reconciles.add(ids(union))
                    recording.reconcileProtected.add(protectedIds.toList())
                },
            )
        }
    }

    @Test fun collectorReconcilesTheUnionOfEveryLiveHubInOneReconcile() {
        val keys = MutableStateFlow<List<ExtensionChannelConnection>>(emptyList())
        val recording = Recording()
        startCollector(keys, recording) { key ->
            ExtensionAlertCategories(listOf(category(key.connectionId, "cat")))
        }

        keys.value = listOf(key("hub-a"), key("hub-b"))
        awaitUntil { recording.reconciles.size == 1 }
        assertEquals(
            setOf("ext.hub-a.cat", "ext.hub-b.cat"),
            recording.reconciles.single().toSet(),
        )
        // Each settled hub also produced a non-destructive upsert. The fetches run concurrently, so the first
        // settlement is whichever hub answers first: the incremental single-hub upsert may be either hub, while
        // the last upsert is always the complete union.
        assertTrue(
            recording.upserts.any { it.toSet() == setOf("ext.hub-a.cat") } ||
                recording.upserts.any { it.toSet() == setOf("ext.hub-b.cat") },
        )
        assertTrue(recording.upserts.any { it.toSet() == setOf("ext.hub-a.cat", "ext.hub-b.cat") })
    }

    @Test fun collectorEmptyInitialEmissionIsANoOpAndNeverAppliesAnEmptyReconcile() {
        // Deterministic hold for hosted job 145464326553: the StateFlow's initial empty value used to reach
        // applyUnion as `[]` and the test latched onto that premature apply. With the split gate the empty emission
        // invokes neither callback.
        val keys = MutableStateFlow<List<ExtensionChannelConnection>>(emptyList())
        val recording = Recording()
        startCollector(keys, recording) { key ->
            ExtensionAlertCategories(listOf(category(key.connectionId, "cat")))
        }
        Thread.sleep(300)
        assertTrue("empty startup emission must not upsert", recording.upserts.isEmpty())
        assertTrue("empty startup emission must not reconcile/delete", recording.reconciles.isEmpty())

        keys.value = listOf(key("hub-a"), key("hub-b"))
        awaitUntil { recording.reconciles.size == 1 }
        assertEquals(setOf("ext.hub-a.cat", "ext.hub-b.cat"), recording.reconciles.single().toSet())
        assertTrue(recording.reconciles.none { it.isEmpty() })
    }

    @Test fun collectorAppliesTheUnionThatKeepsTheConnectedNonSelectedHub() {
        // The exact PR-owned regression from the hosted failure: Hub A answers a successful EMPTY list, Hub B
        // answers its alerts category. The single reconcile payload is the union containing B; the initial empty
        // flow value no longer produces a premature `[]` reconcile.
        val keys = MutableStateFlow<List<ExtensionChannelConnection>>(emptyList())
        val recording = Recording()
        startCollector(keys, recording) { key ->
            when (key.connectionId) {
                "hub-a" -> ExtensionAlertCategories(emptyList())
                else -> ExtensionAlertCategories(listOf(category("hub-b", "alerts")))
            }
        }

        keys.value = listOf(key("hub-a"), key("hub-b"))
        awaitUntil { recording.reconciles.size == 1 }
        assertEquals(listOf("ext.hub-b.alerts"), recording.reconciles.single())
    }

    @Test fun collectorFailedRefetchReappliesRetainedUnionViaUpsertButWithholdsReconcile() {
        val keys = MutableStateFlow<List<ExtensionChannelConnection>>(listOf(key("hub-a", generation = 1)))
        val recording = Recording()
        val calls = CopyOnWriteArrayList<Long>()
        startCollector(keys, recording) { key ->
            calls.add(key.socketGeneration)
            if (key.socketGeneration == 1L) {
                ExtensionAlertCategories(listOf(category("ext-a", "a-cat")))
            } else {
                throw IOException("list unavailable")
            }
        }

        awaitUntil { recording.reconciles.size == 1 }
        assertEquals(listOf("ext.ext-a.a-cat"), recording.reconciles.first())

        // Generation 2's fetch fails; the tracker retains gen 1's snapshot and the collector re-upserts it, but the
        // deletion-grade reconcile is withheld for the failed current generation.
        keys.value = listOf(key("hub-a", generation = 2))
        awaitUntil { calls.contains(2L) }
        Thread.sleep(200)
        assertEquals(listOf(1L, 2L), calls)
        assertEquals("the failed refetch must not trigger a deleting reconcile", 1, recording.reconciles.size)
        assertTrue(
            "the retained snapshot must still be applied non-destructively after the failure",
            recording.upserts.count { it == listOf("ext.ext-a.a-cat") } >= 2,
        )
    }

    @Test fun collectorUpsertsHealthyHubImmediatelyWhileFirstContactFailingGroupBlocksOnlyDeletion() {
        // Finding 2: an online successful hub must get its create/rename/importance applied as soon as its own
        // fetch settles, even though the other group fails its first contact and keeps deletion authority false.
        val keys = MutableStateFlow<List<ExtensionChannelConnection>>(emptyList())
        val recording = Recording()
        val badCalls = CopyOnWriteArrayList<String>()
        startCollector(keys, recording) { key ->
            when (key.connectionId) {
                "good-hub" -> ExtensionAlertCategories(listOf(
                    category("good-ext", "p2", title = "P2 digest", priority = ExtensionAlertPriority.P2),
                ))
                "bad-hub" -> {
                    badCalls.add(key.connectionId)
                    throw IOException("offline")
                }
                else -> error("unexpected key $key")
            }
        }

        keys.value = listOf(key("good-hub"), key("bad-hub"))
        awaitUntil { recording.upserts.any { it == listOf("ext.good-ext.p2") } }
        awaitUntil { badCalls.contains("bad-hub") }
        Thread.sleep(200)
        assertTrue(
            "the healthy hub's channel is upserted immediately",
            recording.upserts.any { it == listOf("ext.good-ext.p2") },
        )
        assertTrue(
            "the failing first-contact group must withhold the deleting reconcile for every hub",
            recording.reconciles.isEmpty(),
        )
    }

    @Test fun collectorStalledFirstHubDoesNotBlockConcurrentHealthyLaterHubUpsert() {
        // Round-5 blocking finding on PR #23066: the sweep used to `for (key in toFetch)` and awaited each fetch
        // serially. With the stalled hub listed FIRST (production connect/read timeouts are 10/15 seconds), the
        // healthy hub after it never started fetching, so its naming/importance upsert was blocked behind the stall
        // and the PR/KDoc claim "an offline hub never blocks healthy hubs" was false. The two earlier
        // immediate-healthy tests order good first and their bad hub fails at once, so they never exercised a stall
        // ahead of a healthy hub. Fetches must start concurrently; the later healthy hub's upsert must land while
        // the first hub is still stalled and before the test releases it.
        val keys = MutableStateFlow<List<ExtensionChannelConnection>>(emptyList())
        val recording = Recording()
        val badEntered = CountDownLatch(1)
        val badRelease = CountDownLatch(1)
        startCollector(keys, recording) { key ->
            when (key.connectionId) {
                "bad-hub" -> {
                    badEntered.countDown()
                    // Hold the first hub's fetch open like a slow connect/read. The test releases this only after
                    // observing the later healthy hub's upsert, proving the healthy fetch ran concurrently.
                    assertTrue(badRelease.await(10, TimeUnit.SECONDS))
                    throw IOException("offline after stall")
                }
                "good-hub" -> ExtensionAlertCategories(listOf(
                    category("good-ext", "p2", title = "P2 digest", priority = ExtensionAlertPriority.P2),
                ))
                else -> error("unexpected key $key")
            }
        }

        // The stalled hub is deliberately FIRST in the live key set.
        keys.value = listOf(key("bad-hub"), key("good-hub"))

        // The first hub's fetch is in flight...
        assertTrue(badEntered.await(5, TimeUnit.SECONDS))
        // ...and the later healthy hub's union is upserted while bad-hub is still stalled (the release latch is
        // still closed). On the old serial loop this await times out because good-hub's fetch never starts.
        awaitUntil { recording.upserts.any { it == listOf("ext.good-ext.p2") } }
        // The first generation has not settled, so the complete picture is not authoritative: no deleting reconcile.
        Thread.sleep(150)
        assertTrue(recording.reconciles.isEmpty())

        // Release the stalled hub; its settled failure marks that current generation failed and withholds deletion,
        // while the collector keeps running and the healthy hub's upsert remains recorded.
        badRelease.countDown()
        awaitUntil { recording.upserts.any { it == listOf("ext.good-ext.p2") } }
        Thread.sleep(200)
        assertTrue(recording.reconciles.isEmpty())
    }

    @Test fun collectorWaitsForGlobalAuthorityBeforeAnyReconcile() {
        val keys = MutableStateFlow<List<ExtensionChannelConnection>>(emptyList())
        val recording = Recording()
        val releaseB = CountDownLatch(1)
        startCollector(keys, recording) { key ->
            when (key.connectionId) {
                "hub-a" -> ExtensionAlertCategories(emptyList())
                "hub-b" -> {
                    assertTrue("hub-b fetch waited for the test release", releaseB.await(5, TimeUnit.SECONDS))
                    ExtensionAlertCategories(listOf(category("hub-b", "b-cat")))
                }
                else -> error("unexpected key $key")
            }
        }

        keys.value = listOf(key("hub-a"), key("hub-b"))
        // A's empty answer alone must not trigger a reconcile while B is in flight.
        Thread.sleep(300)
        assertTrue("no reconcile may run before every live hub settles", recording.reconciles.isEmpty())

        releaseB.countDown()
        awaitUntil { recording.reconciles.size == 1 }
        assertEquals(listOf("ext.hub-b.b-cat"), recording.reconciles.single())
    }

    @Test fun collectorFeaturelessOnlyEmitsNoCallbacksAndDoesNotFetch() {
        val keys = MutableStateFlow<List<ExtensionChannelConnection>>(
            listOf(ExtensionChannelConnection("old-hub", 1, emptySet())),
        )
        val recording = Recording()
        val fetches = CopyOnWriteArrayList<String>()
        startCollector(keys, recording) { key ->
            fetches.add(key.connectionId)
            ExtensionAlertCategories(emptyList())
        }
        Thread.sleep(300)
        assertTrue("a featureless hub must never be fetched", fetches.isEmpty())
        assertTrue(recording.upserts.isEmpty())
        assertTrue(recording.reconciles.isEmpty())
    }

    @Test fun collectorKeepsRunningAfterAnUnexpectedReconcileFailure() {
        val keys = MutableStateFlow<List<ExtensionChannelConnection>>(key("hub-a", generation = 1).let { listOf(it) })
        val recording = Recording()
        var failReconcile = true
        scope.launch {
            collectExtensionChannelUnions(
                connections = keys,
                fetchCategories = { ExtensionAlertCategories(listOf(category("ext-a", "a-cat"))) },
                applyUpsert = { },
                applyReconcile = { _, _ ->
                    if (failReconcile) {
                        failReconcile = false
                        throw RuntimeException("NotificationManager unavailable")
                    }
                    recording.reconciles.add(listOf("ext.ext-a.a-cat"))
                },
            )
        }
        // The first reconcile throws and is contained; a new generation retries and reconciles.
        Thread.sleep(300)
        assertTrue(recording.reconciles.isEmpty())
        keys.value = listOf(key("hub-a", generation = 2))
        awaitUntil { recording.reconciles.size == 1 }
        assertEquals(listOf("ext.ext-a.a-cat"), recording.reconciles.single())
    }

    // --- Round-6 blocking finding: freshness independent of socket generation + lazy-claim protection --------

    @Test fun collectorRefetchesUnchangedHubAfterGroupRemovalAndReconcilesFreshUnion() {
        // The exact GPT finding at the collector level: A and B complete a sweep. A later adds a category (its
        // answer grows) and an alert lazily creates ext.ext-a.a-new (the same claim ensure() records). B is then
        // removed; A's key is structurally unchanged (same generation 1/features/hello). The new emission must
        // start a fresh sweep that refetches A, and the second reconcile must carry the UPDATED union containing
        // a-new. On the old generation-keyed coordinator the unchanged A was not refetched and the second
        // reconcile used A's stale [a-cat] union, whose plan deletes ext.ext-a.a-new.
        val keys = MutableStateFlow<List<ExtensionChannelConnection>>(emptyList())
        val recording = Recording()
        val aAnswer = java.util.concurrent.atomic.AtomicReference<List<ExtensionAlertCategory>>(
            listOf(category("ext-a", "a-cat", title = "A cat")),
        )
        val fetchCalls = CopyOnWriteArrayList<String>()
        startCollector(keys, recording) { key ->
            fetchCalls.add(key.connectionId)
            when (key.connectionId) {
                "hub-a" -> ExtensionAlertCategories(aAnswer.get())
                "hub-b" -> ExtensionAlertCategories(listOf(category("ext-b", "b-cat", title = "B cat")))
                else -> error("unexpected key $key")
            }
        }

        keys.value = listOf(key("hub-a"), key("hub-b"))
        awaitUntil { recording.reconciles.size == 1 }
        assertEquals(setOf("ext.ext-a.a-cat", "ext.ext-b.b-cat"), recording.reconciles.single().toSet())
        assertEquals(1, fetchCalls.count { it == "hub-a" })

        // A installs/upgrades an extension: its list now declares the new category, and an alert for it lazily
        // creates the channel (recorded as a lazy claim, exactly as ExtensionNotificationChannels.ensure does).
        aAnswer.set(listOf(
            category("ext-a", "a-cat", title = "A cat"),
            category("ext-a", "a-new", title = "A new category"),
        ))
        ExtensionLazyChannelClaims.noteCreated("ext.ext-a.a-new")

        // B disconnects/is removed while A's socket key stays identical.
        keys.value = listOf(key("hub-a"))
        awaitUntil { recording.reconciles.size == 2 }
        awaitUntil { recording.reconcileProtected.size == 2 }

        // A was refetched in the new sweep despite the unchanged key...
        awaitUntil { fetchCalls.count { it == "hub-a" } >= 2 }
        assertEquals(2, fetchCalls.count { it == "hub-a" })
        // ...and the second reconcile is the FRESH A-only union that names the lazy category, not the stale one.
        assertEquals(listOf("ext.ext-a.a-cat", "ext.ext-a.a-new"), recording.reconciles[1])
        assertTrue(
            "the fresh union must keep the category A added after sweep 1",
            recording.reconciles[1].contains("ext.ext-a.a-new"),
        )
        // The claim predates the second sweep's start and the union names it, so it is not a protected deletion
        // exception here; the channel survives because it is a desired rename target.
        assertFalse(recording.reconcileProtected[1].contains("ext.ext-a.a-new"))
    }

    @Test fun collectorProtectsLazyChannelCreatedDuringSweepUntilLaterSweepConfirmsAbsent() {
        // The TOCTOU half of the round-6 finding: sweep S1's A fetch is held open by a latch. While it is in
        // flight (after S1's start stamp), a newly categorized alert lazily creates ext.ext-a.newcat and records a
        // claim. S1's answer is the older list without newcat. S1's reconcile must receive newcat as a protected id
        // so the production sync excludes it from deletion. A later sweep S2 started after the creation refetches A
        // with the same absent list; its reconcile no longer protects the aged claim, so that complete post-
        // creation sweep confirms absence and the id is deletable (the Robolectric twin asserts the real channel
        // is removed by the real NotificationManager applier).
        val keys = MutableStateFlow<List<ExtensionChannelConnection>>(emptyList())
        val recording = Recording()
        val fetchEntered = CountDownLatch(1)
        val releaseFirstFetch = CountDownLatch(1)
        val aCalls = java.util.concurrent.atomic.AtomicInteger(0)
        startCollector(keys, recording) { key ->
            when (key.connectionId) {
                "hub-a" -> {
                    if (aCalls.incrementAndGet() == 1) {
                        fetchEntered.countDown()
                        assertTrue("the test releases the first sweep's fetch", releaseFirstFetch.await(10, TimeUnit.SECONDS))
                        // The list as of sweep S1's fetch start: no newcat yet.
                        ExtensionAlertCategories(listOf(category("ext-a", "a-cat", title = "A cat")))
                    } else {
                        // Sweep S2's fresh answer still does not name newcat.
                        ExtensionAlertCategories(listOf(category("ext-a", "a-cat", title = "A cat")))
                    }
                }
                else -> error("unexpected key $key")
            }
        }

        keys.value = listOf(key("hub-a"))
        assertTrue(fetchEntered.await(5, TimeUnit.SECONDS))

        // The alert arrives while S1's list fetch is still open: lazy ensure() creates the channel and claims it.
        ExtensionLazyChannelClaims.noteCreated("ext.ext-a.newcat")
        releaseFirstFetch.countDown()

        awaitUntil { recording.reconciles.size == 1 }
        awaitUntil { recording.reconcileProtected.size == 1 }
        assertEquals(listOf("ext.ext-a.a-cat"), recording.reconciles.single())
        assertTrue(
            "a channel lazily created during the authorizing sweep must be protected from that sweep's deletion",
            recording.reconcileProtected.single().contains("ext.ext-a.newcat"),
        )
        val protectedPlan = ExtensionNotificationChannels.plan(
            existing = listOf("ext.ext-a.a-cat", "ext.ext-a.newcat", "alert"),
            categories = listOf(category("ext-a", "a-cat")),
            protectedIds = recording.reconcileProtected.single().toSet(),
        )
        assertEquals(
            "the protected lazy id must not appear in the S1 delete plan",
            listOf<String>(),
            protectedPlan.delete,
        )

        // A new emission (socket generation advance) starts S2 strictly after the lazy creation.
        keys.value = listOf(key("hub-a", generation = 2))
        awaitUntil { recording.reconciles.size == 2 }
        awaitUntil { recording.reconcileProtected.size == 2 }
        assertEquals(listOf("ext.ext-a.a-cat"), recording.reconciles[1])
        assertFalse(
            "the later post-creation sweep adjudicates the old claim; it is no longer in the protection window",
            recording.reconcileProtected[1].contains("ext.ext-a.newcat"),
        )
        val confirmedAbsentPlan = ExtensionNotificationChannels.plan(
            existing = listOf("ext.ext-a.a-cat", "ext.ext-a.newcat", "alert"),
            categories = listOf(category("ext-a", "a-cat")),
            protectedIds = recording.reconcileProtected[1].toSet(),
        )
        assertEquals(
            "the later complete sweep's successful absent list makes the lazy id deletable",
            listOf("ext.ext-a.newcat"),
            confirmedAbsentPlan.delete,
        )
    }
}
