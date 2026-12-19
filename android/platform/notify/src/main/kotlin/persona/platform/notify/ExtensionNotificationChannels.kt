package persona.platform.notify

import android.app.NotificationChannel
import android.app.NotificationChannelGroup
import android.app.NotificationManager
import android.content.Context
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.launch
import persona.core.contracts.generated.ExtensionAlertCategory
import persona.core.contracts.generated.ExtensionAlertCategories
import persona.core.contracts.generated.ExtensionAlertPriority

/**
 * Per-extension notification channels (#13402, design section 9). Each declared alert category posts on its own
 * channel `ext.<extension>.<category>`, inside the extension's group `ext.<extension>`, so the owner can tune
 * that kind of alert in Android's notification settings (the mute itself is the server-side contribution switch).
 *
 * The channel names and importance come from the hub's category list (`GET /api/v1/extensions/-/notification-categories`):
 * P2 is [NotificationManager.IMPORTANCE_LOW], P0/P1 and unknown priorities stay [NotificationManager.IMPORTANCE_HIGH],
 * matching the shared alert channel. A channel an alert names before the first successful sync is created lazily
 * with an id-derived temporary name and HIGH importance; the next sync renames it and applies the priority.
 *
 * Reconciliation is split into two safe steps. [upsert] only creates/renames groups and channels and is applied
 * from each successful hub immediately (and from retained snapshots after a failed refetch), so one offline hub
 * never blocks healthy hubs' naming or importance. [sync] additionally deletes `ext.*` channel ids the current
 * authoritative union no longer names; the multi-hub tracker authorizes that destructive step only after a FRESH
 * SWEEP of every live feature-advertising group has succeeded for the sweep that is running. Category lists can
 * change on extension install, upgrade or removal without any socket hello generation change, so freshness is
 * per sweep (every key-set emission refetches every live feature hub), never tied to the socket generation. A
 * zero-group emission (startup/no groups), a set of featureless old hubs, or a sweep with a failed/in-flight
 * current fetch (even with a stale retained snapshot) therefore never deletes: a null list is a complete no-op,
 * and a stale retained snapshot drives upserts only. A channel a categorized alert creates lazily DURING a sweep
 * is recorded in [ExtensionLazyChannelClaims] and withheld from that sweep's deletion set even if the sweep's
 * list was fetched before the category appeared; a later complete sweep that started after the creation either
 * names the channel (it is renamed) or successfully confirms it absent (then it may be deleted).
 */
object ExtensionNotificationChannels {
    /** Hub hello feature that advertises the category list and hub-side category enforcement (#13402). */
    const val FEATURE = "extension_notify_categories"

    /** Prefix of both the per-category channel ids (`ext.<extension>.<category>`) and the group ids (`ext.<extension>`). */
    const val ID_PREFIX = "ext."

    /** Temporary lazy-created channel name: the wire ids are the only name available before the list loads. */
    private const val TEMP_NAME_SEPARATOR = " · "

    /** Wire id segments are the extension/category slugs; anything else keeps the shared alert channel. */
    private val SAFE_SEGMENT = Regex("[A-Za-z0-9_-]{1,64}")

    fun channelId(extension: String, category: String): String = "$ID_PREFIX$extension.$category"

    fun groupId(extension: String): String = "$ID_PREFIX$extension"

    fun isSafeSegment(value: String): Boolean = SAFE_SEGMENT.matches(value)

    /** P2 is the lower-importance category; every other priority (including a newer unknown one) keeps HIGH. */
    fun importance(priority: ExtensionAlertPriority): Int =
        if (priority == ExtensionAlertPriority.P2) NotificationManager.IMPORTANCE_LOW
        else NotificationManager.IMPORTANCE_HIGH

    /** One desired channel in the reconciliation plan. [exists] says the id was already on the device. */
    data class ChannelSpec(
        val id: String,
        val name: String,
        val importance: Int,
        val groupId: String,
        val groupName: String,
        val exists: Boolean,
    )

    /** One extension group to ensure. */
    data class GroupSpec(val id: String, val name: String)

    /**
     * The pure reconciliation result.
     *
     * @param create desired channels absent from [existing]; created with the server name and importance.
     * @param rename desired channels already present; re-applying the channel with the same id renames a lazy
     *  temporary name to the server title and refreshes the importance metadata.
     * @param groups extension groups to create or update.
     * @param delete `ext.*` channel ids no longer in the successful list; the built-in channels never match the prefix.
     */
    data class Plan(
        val create: List<ChannelSpec>,
        val rename: List<ChannelSpec>,
        val groups: List<GroupSpec>,
        val delete: List<String>,
    ) {
        /** Every desired channel, create-first order for the thin [sync] applier. */
        val upsert: List<ChannelSpec> get() = create + rename
    }

    /**
     * Pure channel reconciliation. [categories] is null when the list could not be fetched: the plan is empty and
     * deletes nothing. A non-null empty list is a successful empty answer, so every `ext.*` channel is deleted.
     *
     * [protectedIds] are channel ids a categorized alert created lazily during the authorizing sweep (see
     * [ExtensionLazyChannelClaims]); even when the sweep's list does not name them yet (the fetch raced the new
     * category), they are excluded from [Plan.delete] until a later sweep started after their creation confirms
     * their absence. Protection only narrows deletion; a protected id that the list DOES name is a normal rename.
     */
    fun plan(
        existing: List<String>,
        categories: List<ExtensionAlertCategory>?,
        protectedIds: Set<String> = emptySet(),
    ): Plan {
        if (categories == null) return Plan(emptyList(), emptyList(), emptyList(), emptyList())
        val existingIds = existing.toHashSet()
        val specs = categories.map { category ->
            val extension = category.extension.raw
            val categoryId = category.id.raw
            ChannelSpec(
                id = channelId(extension, categoryId),
                name = category.title.ifBlank { categoryId },
                importance = importance(category.priority),
                groupId = groupId(extension),
                groupName = category.extensionName.ifBlank { extension },
                exists = channelId(extension, categoryId) in existingIds,
            )
        }
        val desiredIds = specs.mapTo(HashSet()) { it.id }
        return Plan(
            create = specs.filter { !it.exists },
            rename = specs.filter { it.exists },
            groups = specs.groupBy { it.groupId }.map { (id, rows) -> GroupSpec(id, rows.first().groupName) },
            delete = existing.filter {
                it.startsWith(ID_PREFIX) && it !in desiredIds && it !in protectedIds
            },
        )
    }

    /**
     * Merges every connected hub's last-good category lists into the union the device channels must match. Channel
     * ids are global (`ext.<extension>.<category>`, not hub-namespaced), so two hubs declaring the same
     * extension/category share one channel; the first snapshot's row wins for the display name and importance.
     * The id set is what [plan] reconciles deletions against, so a category-empty Hub A cannot drop Hub B's ids.
     */
    fun unionCategories(snapshots: Iterable<List<ExtensionAlertCategory>>): List<ExtensionAlertCategory> {
        val seen = HashSet<String>()
        val union = ArrayList<ExtensionAlertCategory>()
        snapshots.forEach { categories ->
            categories.forEach { category ->
                if (seen.add(channelId(category.extension.raw, category.id.raw))) union.add(category)
            }
        }
        return union
    }

    /**
     * Applies the non-destructive half of a reconciliation: ensure groups and create/rename channels with the
     * server name and mapped importance. It NEVER deletes a channel, so it is safe to call from a single hub's
     * successful list as soon as that hub settles (even while another live group is still offline) and to re-apply
     * a retained last-good snapshot after a failed refetch. Deletion lives only in [sync], which the collector
     * invokes solely under the tracker's deletion authority.
     */
    fun upsert(context: Context, categories: List<ExtensionAlertCategory>?) {
        if (categories == null) return
        val manager = context.getSystemService(NotificationManager::class.java) ?: return
        applyUpserts(manager, plan(manager.notificationChannels.map { it.id }, categories))
    }

    /**
     * Applies a fully authorized current union: ensure groups, create/rename channels, then delete channels the
     * list no longer names. Callers pass only a union whose deletion authority is established by
     * [ExtensionChannelUnionTracker]; [sync] itself also treats null as a no-op so the deletion rule has one
     * implementation. A non-null EMPTY list is a successful empty answer and deletes every `ext.*` channel.
     * [protectedIds] (from [ExtensionLazyChannelClaims]) withholds ids lazily created inside the authorizing
     * sweep's race window; the coordinator passes the set computed for that sweep's start.
     */
    fun sync(
        context: Context,
        categories: List<ExtensionAlertCategory>?,
        protectedIds: Set<String> = emptySet(),
    ) {
        if (categories == null) return
        val manager = context.getSystemService(NotificationManager::class.java) ?: return
        val plan = plan(manager.notificationChannels.map { it.id }, categories, protectedIds)
        applyUpserts(manager, plan)
        plan.delete.forEach { id -> manager.deleteNotificationChannel(id) }
    }

    private fun applyUpserts(manager: NotificationManager, plan: Plan) {
        plan.groups.forEach { group ->
            manager.createNotificationChannelGroup(NotificationChannelGroup(group.id, group.name))
        }
        plan.upsert.forEach { spec ->
            manager.createNotificationChannel(
                NotificationChannel(spec.id, spec.name, spec.importance).apply {
                    group = spec.groupId
                },
            )
        }
    }

    /**
     * Lazily ensures the channel for an alert that arrived before the connect sync (or when the list call failed).
     * A missing channel is created HIGH with the temporary name `<extension> · <category>` and placed in the
     * extension group; the next successful [sync] renames it and applies the category importance. Returns the
     * channel id the notification builder must use.
     *
     * A channel actually created here is recorded in [ExtensionLazyChannelClaims] with the creation time, so the
     * coordinator can protect it from a sweep whose list raced the alert and only let a later post-creation
     * complete sweep adjudicate deletion. A channel that already exists (server-synced or an earlier lazy alert)
     * is not claimed again.
     */
    fun ensure(context: Context, extension: String, category: String): String {
        val id = channelId(extension, category)
        val manager = context.getSystemService(NotificationManager::class.java)
        if (manager != null && manager.getNotificationChannel(id) == null) {
            val group = groupId(extension)
            manager.createNotificationChannelGroup(NotificationChannelGroup(group, extension))
            manager.createNotificationChannel(
                NotificationChannel(id, "$extension$TEMP_NAME_SEPARATOR$category", NotificationManager.IMPORTANCE_HIGH).apply {
                    this.group = group
                },
            )
            ExtensionLazyChannelClaims.noteCreated(id)
        }
        return id
    }
}

/**
 * Process-wide record of channel ids created lazily by [ExtensionNotificationChannels.ensure] from an arriving
 * categorized alert, stamped with the monotonic creation time. It closes the TOCTOU window where a reconciliation
 * sweep's category list was fetched before the alert's category channel existed: the collector asks for the ids
 * created at or after the authorizing sweep's start and passes them as `protectedIds` to
 * [ExtensionNotificationChannels.sync], so that sweep cannot delete the fresh lazy channel. The claim is then
 * adjudicated by a LATER complete sweep whose start postdates the creation: its fresh successful union either
 * names the id (the channel is renamed/upserted and the claim is resolved) or confirms it absent (the id is no
 * longer in the protected window and [ExtensionNotificationChannels.sync] may delete it).
 *
 * The registry is thread-safe because `ensure` runs on the notification event collector while the sweep state
 * machine is driven from the channel reconciliation collector; `System.nanoTime` values are monotonic and
 * comparable across threads. It is a process singleton (the `Notifier` and the resident `HubService` collector live
 * in the same process); tests reset it between cases.
 */
internal object ExtensionLazyChannelClaims {
    private val createdAtNanos = java.util.concurrent.ConcurrentHashMap<String, Long>()

    /** Records a channel that [ExtensionNotificationChannels.ensure] just created. */
    fun noteCreated(channelId: String) {
        createdAtNanos[channelId] = System.nanoTime()
    }

    /** Ids lazily created at or after [sweepStartNanos], i.e. during the sweep that started at that instant. */
    fun createdDuring(sweepStartNanos: Long): Set<String> =
        createdAtNanos.entries.asSequence()
            .filter { it.value >= sweepStartNanos }
            .map { it.key }
            .toSet()

    /** Drops claims whose channel is named by the authoritative union (the reconcile creates/renames them). */
    fun resolveNamed(unionChannelIds: Set<String>) {
        unionChannelIds.forEach { createdAtNanos.remove(it) }
    }

    /**
     * Drops claims older than [sweepStartNanos]: those channels were created before this sweep began, so this
     * sweep's fresh successful list is the post-creation authority that adjudicates them. Claims created during
     * the sweep are retained until a later sweep confirms them.
     */
    fun pruneBefore(sweepStartNanos: Long) {
        createdAtNanos.entries.removeIf { it.value < sweepStartNanos }
    }

    /** Test-only isolation between JVM/Robolectric cases sharing the process-wide registry. */
    fun resetForTest() {
        createdAtNanos.clear()
    }
}

/**
 * One live hub group's identity and hello state for channel reconciliation (#13402, multiple hubs).
 *
 * The app emits one key per open group, not only the selected one: `ConnectionRuntime.events` merges every
 * group's alerts and `Notifier` posts them on that hub's `ext.*` channels, so reconciling only the selected
 * hub would let a category-empty selected Hub A delete Hub B's channels while B stays connected and alerts.
 *
 * @param connectionId stable group id (`GroupRuntime.id`).
 * @param socketGeneration the identity-checked socket generation (`SocketHello.generation`); `0` before a hello.
 * @param features that generation's hello feature set; empty while the socket has no hello.
 * @param helloKnown false before the first hello and while a replacement socket opens. Such a connection is
 *  still live and blocks a globally authoritative reconciliation until its hello arrives.
 */
data class ExtensionChannelConnection(
    val connectionId: String,
    val socketGeneration: Long,
    val features: Set<String>,
    val helloKnown: Boolean = true,
) {
    /** The hub advertises the category list route and hub-side category enforcement. */
    val supportsCategories: Boolean
        get() = helloKnown && ExtensionNotificationChannels.FEATURE in features
}

/**
 * Production seam for the multi-hub channel reconciliation. The notify module cannot see the app's
 * `ConnectionRuntime`, so the Hilt binding lives in the app's DI module (`MachineManagementModule`):
 * [connections] is the full live group-key set and [fetchCategories] reads one group's list on that group's
 * own HTTP connection.
 */
interface ExtensionChannelSyncSource {
    /** Full current set of live group keys; emits on group add/remove and on any group's hello generation change. */
    val connections: Flow<List<ExtensionChannelConnection>>

    /** The category list of one group's own hub; null on 404, transport failure or a malformed body. */
    suspend fun fetchCategories(key: ExtensionChannelConnection): ExtensionAlertCategories?
}

/**
 * Per-connection last-good snapshots and the per-sweep deletion-authority gate for union reconciliation. The
 * collector is the only caller and drives the tracker from one coroutine; the state machine is extracted so the
 * safety rules are unit-tested without Android or coroutines.
 *
 * Freshness is tracked PER SWEEP, independently of the socket generation. A hub's category list can change when
 * an extension is installed, upgraded or removed (new categories appear and alerts lazily create their channels)
 * while the hub's hello generation, features and connection id stay identical; tying refetch/authority to the
 * key equality therefore let a historically successful but stale snapshot authorize deletion after an unrelated
 * group left the live set. Every key-set emission opens a new sweep via [beginSweep], which returns EVERY live
 * feature-advertising group for a fresh fetch and clears that connection's sweep-success flag (the retained
 * [Connection.lastGood] snapshot survives for non-destructive upserts).
 *
 * The reconciliation is deliberately split in two, and the two halves have different authority requirements:
 *  - [union] (the retained last-good union) is applied NON-DESTRUCTIVELY through
 *    [ExtensionNotificationChannels.upsert] after every settled fetch, including a failed refetch that keeps a
 *    stale snapshot. Create/rename/importance are additive and idempotent, so a healthy hub is named immediately
 *    even while another group is offline, and a stale snapshot re-asserts its own channels without touching any
 *    channel the stale list does not know (for example a category a lazy alert just created).
 *  - [deletionUnionIfAuthorized] is the only payload allowed to reach
 *    [ExtensionNotificationChannels.sync] (which deletes `ext.*` ids absent from the union). Deletion authority
 *    requires a COMPLETE, CURRENT-SWEEP, SUCCESSFUL picture:
 *      1. the live key set is non-empty (a startup/no-group `emptyList()` emission is a no-op, never an empty
 *         authoritative answer);
 *      2. every live group has a known hello (`helloKnown`; a replacement socket opening stays listed and blocks);
 *      3. every feature-advertising group has a successful (non-null) list IN THE CURRENT SWEEP. A fetch in flight,
 *         never attempted, or FAILED in this sweep withholds deletion even when an older retained snapshot exists
 *         or the same socket generation succeeded in a previous sweep — that union may miss a newly contributed or
 *         lazily created category;
 *      4. at least one live group advertises the feature and succeeded in the sweep. A set of only
 *         featureless/old hubs has no category list at all and is a complete no-op (those hubs keep the shared
 *         alert channel).
 *  - A failed/null fetch keeps the connection's previous successful list in [union]; it never clears it.
 *  - A group removed from the live key set leaves the union; the remaining groups are refetched in the new sweep
 *    before its channels become deletable. A momentary hello-less reconnect keeps the group in the key set as
 *    [ExtensionChannelConnection.helloKnown] `false`, so it cannot silently drop its snapshot or authorize deletion.
 *  - Channels lazily created DURING a sweep are additionally protected by [ExtensionLazyChannelClaims] (the
 *    collector passes their ids to `sync`); the per-sweep gate alone cannot cover a creation that races the
 *    sweep's own in-flight list fetch.
 */
internal class ExtensionChannelUnionTracker {
    private class Connection(
        var key: ExtensionChannelConnection,
        var lastGood: List<ExtensionAlertCategory>? = null,
        /** True only when the current sweep recorded a successful (non-null) list for this connection. */
        var sweepSucceeded: Boolean = false,
    )

    private val connections = LinkedHashMap<String, Connection>()

    /**
     * Opens a fresh reconciliation sweep for the full live key set [keys]. Removed groups are dropped (their
     * retained snapshots leave [union]); existing connections keep their last-good snapshot but their
     * [Connection.sweepSucceeded] flag is cleared. Returns EVERY live feature-advertising key, so the collector
     * refetches each list in this sweep regardless of whether its socket generation changed. A result for a key
     * superseded by a newer emission is fenced in [recordResult].
     */
    fun beginSweep(keys: List<ExtensionChannelConnection>): List<ExtensionChannelConnection> {
        val liveIds = keys.mapTo(HashSet(keys.size)) { it.connectionId }
        connections.keys.retainAll(liveIds)
        val toFetch = ArrayList<ExtensionChannelConnection>()
        keys.forEach { key ->
            val conn = connections[key.connectionId] ?: Connection(key).also { connections[key.connectionId] = it }
            conn.key = key
            conn.sweepSucceeded = false
            if (key.supportsCategories) toFetch.add(key)
        }
        return toFetch
    }

    /**
     * Records one fetch outcome for the current sweep. A result for a key superseded by a newer emission is
     * ignored without touching the retained snapshot or sweep flags. A non-null outcome stores the list as
     * [Connection.lastGood] and marks the connection successful for this sweep; a null/failed outcome leaves the
     * sweep flag false and retains the previous successful list.
     */
    fun recordResult(key: ExtensionChannelConnection, categories: List<ExtensionAlertCategory>?) {
        val conn = connections[key.connectionId] ?: return
        if (conn.key != key) return
        if (categories != null) {
            conn.lastGood = categories
            conn.sweepSucceeded = true
        }
        // Null/failure: sweepSucceeded stays false; conn.lastGood is retained (possibly null on first contact).
    }

    /** The union of every retained last-good snapshot, deduplicated by channel id. Safe to upsert at any time. */
    fun union(): List<ExtensionAlertCategory> =
        ExtensionNotificationChannels.unionCategories(connections.values.mapNotNull { it.lastGood })

    /**
     * The complete live union safe to fully reconcile (including deletion) for the CURRENT sweep, or null when
     * deletion is not authorized by [isDeletionAuthorized]. The returned list is the same retained union used for
     * non-destructive upserts.
     */
    fun deletionUnionIfAuthorized(): List<ExtensionAlertCategory>? =
        if (isDeletionAuthorized()) union() else null

    /**
     * True only when deleting absent `ext.*` channels is provably safe for the current sweep: a non-empty live
     * set, every hello known, every feature-advertising group fetched successfully in THIS sweep, and at least
     * one such successful category source. Featureless (older) hubs neither fetch nor block, but a
     * featureless-only set is not authoritative; a success from an earlier sweep does not carry over.
     */
    fun isDeletionAuthorized(): Boolean {
        if (connections.isEmpty()) return false
        var hasSuccessfulCategorySource = false
        for (conn in connections.values) {
            val key = conn.key
            if (!key.helloKnown) return false
            if (!key.supportsCategories) continue
            if (conn.sweepSucceeded) {
                hasSuccessfulCategorySource = true
            } else {
                // In flight, never attempted in this sweep, or this sweep's fetch failed — even with a stale snapshot.
                return false
            }
        }
        return hasSuccessfulCategorySource
    }
}

/**
 * Drives per-extension channel reconciliation across EVERY connected hub group (#13402 multi-hub fix).
 *
 * Each emission of [connections] is the full live group-key set and opens a NEW SWEEP: [ExtensionChannelUnionTracker.beginSweep]
 * returns every live feature-advertising key, so each hub's category list is refetched on every key-set change
 * even when its socket generation/key is unchanged. This independence from socket generation is required because
 * a hub's category list changes on extension install/upgrade/removal without a hello change; a historically
 * successful snapshot must not authorize deletion after, for example, another group disconnects.
 *
 * Every key's [fetchCategories] is started CONCURRENTLY (production: that group's own
 * `HttpExtensionManagement.notificationCategories()`), because a stalled first hub (production connect/read
 * timeouts are 10/15 seconds) must not delay a healthy hub listed after it. Settlements are marshalled back to
 * this collector coroutine through a [Channel] and recorded in arrival order, so the tracker stays driven from
 * one coroutine and its key-equality fencing ([ExtensionChannelUnionTracker.recordResult]) is retained. After
 * EACH settled key the retained union is applied non-destructively through [applyUpsert] (production:
 * [ExtensionNotificationChannels.upsert]), so a healthy hub's creates/renames/importance land as soon as its own
 * fetch settles and are not blocked by another group that is still offline or stalling. Only after EVERY fetch
 * in the sweep has settled does the collector check
 * [ExtensionChannelUnionTracker.deletionUnionIfAuthorized] (which requires a successful result for every live
 * feature hub IN THIS SWEEP) and, when held, apply the complete union through [applyReconcile] together with the
 * ids [ExtensionLazyChannelClaims] records as created during this sweep's race window. Production wires that
 * second argument to [ExtensionNotificationChannels.sync]'s `protectedIds`, so a channel a categorized alert
 * lazily created while the sweep's list was in flight is not deleted by this sweep; a later sweep started after
 * its creation refetches and either names it or confirms it absent.
 *
 * `collectLatest` cancels a sweep superseded by a newer key set, which cancels every in-flight fetch child; the
 * tracker fences late results by key equality and the per-sweep success flags are reset by the next beginSweep.
 * Fetch/apply failures are contained because the resident service's other collectors must keep running;
 * cancellation is rethrown.
 */
internal suspend fun collectExtensionChannelUnions(
    connections: Flow<List<ExtensionChannelConnection>>,
    fetchCategories: suspend (ExtensionChannelConnection) -> ExtensionAlertCategories?,
    applyUpsert: suspend (List<ExtensionAlertCategory>) -> Unit,
    applyReconcile: suspend (union: List<ExtensionAlertCategory>, protectedChannelIds: Set<String>) -> Unit,
) {
    val tracker = ExtensionChannelUnionTracker()
    connections.collectLatest { keys ->
        // Stamp the sweep start before any fetch: a lazy ensure() during the sweep records a nanoTime >= this.
        val sweepStartNanos = System.nanoTime()
        val toFetch = tracker.beginSweep(keys)
        if (toFetch.isNotEmpty()) {
            // Start every hub fetch at once. Outcomes are consumed in COMPLETION order, so a fast healthy hub is
            // upserted immediately even when a hub earlier in the key list is still stalled. The channel funnels
            // every settlement back to this coroutine, serializing tracker updates and upsert appliers.
            val outcomes = Channel<FetchOutcome>(Channel.UNLIMITED)
            coroutineScope {
                toFetch.forEach { key ->
                    launch {
                        val categories = try {
                            fetchCategories(key)?.categories
                        } catch (cancelled: CancellationException) {
                            throw cancelled
                        } catch (_: Exception) {
                            null
                        }
                        outcomes.send(FetchOutcome(key, categories))
                    }
                }
                repeat(toFetch.size) {
                    val outcome = outcomes.receive()
                    tracker.recordResult(outcome.key, outcome.categories)
                    // Non-destructive naming as soon as this hub settles; never gated on the other groups.
                    applySafely { applyUpsert(tracker.union()) }
                }
            }
            outcomes.close()
        }
        // Destructive reconciliation waits for the complete CURRENT-SWEEP successful live union.
        val union = tracker.deletionUnionIfAuthorized() ?: return@collectLatest
        // Protect channels lazily created during this sweep (the list fetch may have raced their category).
        val protectedIds = ExtensionLazyChannelClaims.createdDuring(sweepStartNanos)
        applySafely { applyReconcile(union, protectedIds) }
        // Claims the union now names are resolved; older claims were adjudicated by this fresh sweep and pruned.
        ExtensionLazyChannelClaims.resolveNamed(union.mapTo(HashSet()) {
            ExtensionNotificationChannels.channelId(it.extension.raw, it.id.raw)
        })
        ExtensionLazyChannelClaims.pruneBefore(sweepStartNanos)
    }
}

/** One settled per-hub fetch, marshalled to the single collector coroutine for ordered tracker updates. */
private data class FetchOutcome(
    val key: ExtensionChannelConnection,
    val categories: List<ExtensionAlertCategory>?,
)

/** Runs one reconciliation applier, containing its failure so the resident collector keeps observing. */
private suspend inline fun applySafely(action: suspend () -> Unit) {
    try {
        action()
    } catch (cancelled: CancellationException) {
        throw cancelled
    } catch (_: Exception) {
        // The next key/generation emission retries; lazy ensure() keeps arriving alerts posted meanwhile.
    }
}
