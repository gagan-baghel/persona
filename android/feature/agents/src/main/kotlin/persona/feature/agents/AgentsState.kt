package persona.feature.agents

import persona.core.designsystem.resolve
import android.content.res.Resources
import persona.core.designsystem.PendingStatus
import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.*
import persona.core.contracts.*
import persona.core.contracts.api.AgentsDisplayHub
import persona.core.contracts.api.AgentsDisplayHubs
import persona.core.contracts.api.AgentsDisplayGrouping
import persona.core.contracts.api.AgentsDisplayRowStyle
import persona.core.contracts.api.AgentsDisplaySettings
import persona.core.contracts.api.AgentsDisplaySort
import persona.core.contracts.api.HubPreferences
import persona.core.contracts.api.hubCodedFailure
import persona.core.domain.sort.*
import persona.core.domain.answer.requestSourceLabel
import persona.core.domain.answer.RequestExpiry
import persona.core.domain.answer.hasOptionPreview
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.json.*
import java.time.Duration
import java.time.Instant
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.atomic.AtomicLong
import javax.inject.Inject
import javax.inject.Singleton

private fun AgentPreferences.hubJson() = buildJsonObject {
    put("spaces", JsonArray(spaces.map(::JsonPrimitive)))
    put("sessions", JsonArray(sessions.map(::JsonPrimitive)))
    put("allowed", JsonArray(allowed.sorted().map(::JsonPrimitive)))
}.toString()

private fun hubPreferences(raw: String): AgentPreferences {
    val json = JsonCodec.parseToJsonElement(raw).jsonObject
    fun strings(key: String) = (json[key] as? JsonArray).orEmpty().mapNotNull { (it as? JsonPrimitive)?.contentOrNull }
    return AgentPreferences(strings("spaces"), strings("sessions"), strings("allowed").toSet())
}

/** Paired hubs own display-settings (grouping, sort, row_style, botmux, herdr tab name), pins and read receipts; older hubs keep local choices. */
@Singleton
class AgentsPreferences @Inject constructor(
    private val store: DataStore<Preferences>, private val hub: HubPreferences,
    private val displayHubs: AgentsDisplayHubs = AgentsDisplayHubs { flowOf(emptyList()) },
) : AgentListDisplaySettings {
    private val displayLocks = ConcurrentHashMap<String, Mutex>()
    private val writeRevisions = ConcurrentHashMap<String, AtomicLong>()
    private val supportedFields = ConcurrentHashMap<String, Set<String>>()
    private fun revisionOf(scope: String): Long = writeRevisions.getOrPut(scope) { AtomicLong(0L) }.get()
    private fun nextRevision(scope: String): Long = writeRevisions.getOrPut(scope) { AtomicLong(0L) }.incrementAndGet()
    private fun selectedHub(hubs: List<AgentsDisplayHub>): AgentsDisplayHub? =
        hubs.firstOrNull { it.selected } ?: hubs.singleOrNull()
    private fun effectiveGrouping(p: Preferences, selectedScope: String?): AgentGrouping {
        val hubValue = selectedScope?.let { p[hubGroupingKey(it)] }
            ?.let(AgentsDisplayGrouping::fromWire)?.let(AgentGrouping::fromDisplayWire)
        return hubValue ?: AgentGrouping.fromPreference(p[groupingKey])
    }
    private fun effectiveSort(p: Preferences, selectedScope: String?): AgentSort {
        val hubValue = selectedScope?.let { p[hubSortKey(it)] }
            ?.let(AgentsDisplaySort::fromWire)?.let(AgentSort::fromDisplayWire)
        if (hubValue != null) return hubValue
        // Match web `agentSort` / docs/protocol/protocol.md: when `sort` is omitted, empty, or unknown,
        // a hub reporting `sort_by_activity: true` stands for "Recently updated".
        if (selectedScope != null && p[hubSortByActivityKey(selectedScope)] == true) return AgentSort.Updated
        return AgentSort.fromPreference(p[sortKey])
    }
    private fun effectiveDisplay(p: Preferences, selectedScope: String?): AgentListDisplay {
        val hubValue = selectedScope?.let { p[hubRowStyleKey(it)] }
            ?.let(AgentsDisplayRowStyle::fromWire)?.let(AgentListDisplay::fromDisplayWire)
        return hubValue ?: AgentListDisplay.of(AgentRowStyle.fromPreference(p[rowStyleKey]), p[compactKey] ?: false)
    }
    private fun effectiveRowStyle(p: Preferences, selectedScope: String?): AgentRowStyle {
        val hubValue = selectedScope?.let { p[hubRowStyleKey(it)] }
            ?.let(AgentsDisplayRowStyle::fromWire)?.let(AgentListDisplay::fromDisplayWire)
        hubValue?.style?.let { return it }
        if (hubValue == AgentListDisplay.CompactList && selectedScope != null) {
            p[hubDetailedRowStyleKey(selectedScope)]
                ?.let(AgentsDisplayRowStyle::fromWire)?.let(AgentListDisplay::fromDisplayWire)?.style
                ?.let { return it }
        }
        return AgentRowStyle.fromPreference(p[rowStyleKey])
    }
    val snapshots: Flow<AgentsPreferencesSnapshot> get() = snapshots("")
    fun snapshots(scope: String): Flow<AgentsPreferencesSnapshot> = combine(store.data, hub.preferences, displayHubs.paired()) { p, remote, hubs ->
        val selectedScope = selectedHub(hubs)?.scope
        val display = effectiveDisplay(p, selectedScope)
        AgentsPreferencesSnapshot(
            range = AgentRange.entries.firstOrNull { it.name == p[agentRangeKey(scope)] } ?: AgentRange.Running,
            grouping = effectiveGrouping(p, selectedScope),
            compact = display == AgentListDisplay.CompactList,
            rowStyle = effectiveRowStyle(p, selectedScope),
            sort = effectiveSort(p, selectedScope),
            hiddenBotmuxHubs = hubs.filter { pair ->
                p[showBotmuxKey(pair.scope)]?.let { !it } ?: (p[legacyHideBotmux] == true && p.ownsLegacy(pair))
            }.mapTo(mutableSetOf()) { it.namespace },
            herdrTabNameHubs = hubs.filter { pair ->
                p[useHerdrTabNameKey(pair.scope)] == true
            }.mapTo(mutableSetOf()) { it.namespace },
            hideAgentIntroducedUnreadHubs = hubs.filter { p[hideAgentIntroducedUnreadKey(it.scope)] == true }.mapTo(mutableSetOf()) { it.namespace },
            agentIntroducedUnreadSupportedHubs = hubs.filter { p[hideAgentIntroducedUnreadKey(it.scope)] != null }.mapTo(mutableSetOf()) { it.namespace },
            agentIntroducedUnreadHintDismissed = p[agentIntroducedUnreadHintDismissedKey] ?: false,
            foldedTabs = p[foldedTabsKey].orEmpty(),
            folds = AgentGrouping.entries.associateWith { p[foldsKey(it)].orEmpty() },
            pins = AgentPreferences(remote.pins.spaces, remote.pins.sessions, remote.pins.allowed),
            mutes = AgentPreferences(remote.mutes.spaces, remote.mutes.sessions, remote.mutes.allowed),
            seen = remote.seen,
            seenRows = AgentSeenRows.fromPreference(p[seenRowsKey]),
            seenRowsNoticed = p[seenRowsNoticedKey] ?: false,
        )
    }
    /** Hub pins and mutes as last read for each pairing scope. */
    internal val hubCache: AgentPreferencesCache = object : AgentPreferencesCache {
        override suspend fun read(scope: String): Pair<AgentPreferences, AgentPreferences>? {
            val p = store.data.first()
            val pins = p[stringPreferencesKey("hub-pins:$scope")] ?: return null
            val mutes = p[stringPreferencesKey("hub-mutes:$scope")] ?: return null
            return hubPreferences(pins) to hubPreferences(mutes)
        }
        override suspend fun write(scope: String, pins: AgentPreferences, mutes: AgentPreferences) {
            store.edit {
                it[stringPreferencesKey("hub-pins:$scope")] = pins.hubJson()
                it[stringPreferencesKey("hub-mutes:$scope")] = mutes.hubJson()
            }
        }
    }
    /**
     * Updates the Agents list grouping locally and syncs to the selected hub when it supports `grouping` (#18770).
     * Returns false if a read-only (403) or rejecting hub refused the change and rolled back to authoritative state.
     */
    suspend fun grouping(value: AgentGrouping): Boolean = updateHubDisplayField(
        field = FIELD_GROUPING,
        wire = value.displayWire,
        encode = AgentsDisplayGrouping::wire,
        hubKey = ::hubGroupingKey,
        writeLocal = { p -> p[groupingKey] = value.name },
        restoreLocal = { p, before -> before[groupingKey]?.let { p[groupingKey] = it } ?: p.remove(groupingKey) },
        send = { hub, wire -> hub.api.setGrouping(wire) },
    )

    suspend fun sort(value: AgentSort) {
        val selected = selectedHub(displayHubs.paired().first())
        val scope = selected?.scope
        val mine = scope?.let(::nextRevision)
        val before = store.data.first()
        val sortHubKey = scope?.let(::hubSortKey)
        val activityHubKey = scope?.let(::hubSortByActivityKey)
        val previousHubSort = sortHubKey?.let { before[it] }
        val previousActivity = activityHubKey?.let { before[it] }
        val knownSortSupported = previousHubSort != null || (scope != null && FIELD_SORT in supportedFields[scope].orEmpty())
        val knownActivitySupported = previousActivity != null || (scope != null && FIELD_SORT_BY_ACTIVITY in supportedFields[scope].orEmpty())
        val shouldSyncActivity = !knownSortSupported && knownActivitySupported && (value == AgentSort.Updated || previousActivity == true)
        store.edit { p ->
            p[sortKey] = value.name
            if (sortHubKey != null && knownSortSupported) {
                p[sortHubKey] = value.displayWire.wire
                if (activityHubKey != null && knownActivitySupported) p[activityHubKey] = value.sortByActivity
            } else if (activityHubKey != null && shouldSyncActivity) {
                p[activityHubKey] = value.sortByActivity
            }
        }
        if (selected == null || scope == null || sortHubKey == null || activityHubKey == null || mine == null) return
        displayLocks.getOrPut(scope) { Mutex() }.withLock {
            if (revisionOf(scope) != mine) return@withLock
            val latest = store.data.first()
            val supportsSort = knownSortSupported || latest[sortHubKey] != null || FIELD_SORT in supportedFields[scope].orEmpty()
            val supportsActivity = knownActivitySupported || latest[activityHubKey] != null || FIELD_SORT_BY_ACTIVITY in supportedFields[scope].orEmpty()
            val sendSort = supportsSort
            val sendActivity = !supportsSort && supportsActivity && (value == AgentSort.Updated || (previousActivity ?: latest[activityHubKey]) == true)
            if (!sendSort && !sendActivity) return@withLock
            try {
                val acknowledged = if (sendSort) selected.api.setSort(value.displayWire)
                    else selected.api.setSortByActivity(value.sortByActivity)
                recordSupport(scope, acknowledged)
                if (revisionOf(scope) == mine) {
                    store.edit { it.applyAcknowledged(scope, acknowledged) }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (revisionOf(scope) != mine) return@withLock
                val status = hubCodedFailure(error)?.status
                when {
                    status in UNSUPPORTED_STATUSES || error is UnsupportedOperationException -> {
                        val dropped = if (status in UNSUPPORTED_STATUSES) setOf(FIELD_SORT, FIELD_SORT_BY_ACTIVITY)
                            else setOf(if (sendSort) FIELD_SORT else FIELD_SORT_BY_ACTIVITY)
                        supportedFields[scope] = supportedFields[scope].orEmpty() - dropped
                        store.edit { p ->
                            if (sendSort) {
                                p.remove(sortHubKey)
                                if (status in UNSUPPORTED_STATUSES) p.remove(activityHubKey)
                                else previousActivity?.let { p[activityHubKey] = it } ?: p.remove(activityHubKey)
                            } else {
                                p.remove(activityHubKey)
                            }
                        }
                    }
                    else -> {
                        // Read-only (403), invalid (400) or offline failure: never overwrite authoritative hub state.
                        val rollbackLocal = status == 403 || status == 400
                        store.edit { p ->
                            if (previousHubSort != null) p[sortHubKey] = previousHubSort else p.remove(sortHubKey)
                            if (previousActivity != null) p[activityHubKey] = previousActivity else p.remove(activityHubKey)
                            if (rollbackLocal) before[sortKey]?.let { p[sortKey] = it } ?: p.remove(sortKey)
                        }
                    }
                }
            }
        }
    }

    suspend fun watchDisplaySettings(refresh: Flow<Int>) = displayHubs.paired().collectLatest { hubs ->
        coroutineScope {
            for (pair in hubs) launch {
                combine(pair.hello, refresh) { hello, _ -> hello }.collectLatest { hello ->
                    if (hello != null) try { refreshDisplay(pair) }
                    catch (cancelled: CancellationException) { throw cancelled }
                    catch (_: Exception) { /* Offline and older hubs keep the last value and pending migration. */ }
                }
            }
        }
    }

    private fun recordSupport(scope: String, acknowledged: AgentsDisplaySettings) {
        supportedFields[scope] = buildSet {
            if (acknowledged.groupingSupported) add(FIELD_GROUPING)
            if (acknowledged.sortSupported) add(FIELD_SORT)
            if (acknowledged.sortByActivity != null) add(FIELD_SORT_BY_ACTIVITY)
            if (acknowledged.rowStyleSupported) add(FIELD_ROW_STYLE)
        }
    }

    private fun MutablePreferences.applyAcknowledged(scope: String, acknowledged: AgentsDisplaySettings) {
        this[showBotmuxKey(scope)] = acknowledged.showBotmux
        acknowledged.useHerdrTabName?.let { enabled -> this[useHerdrTabNameKey(scope)] = enabled }
            ?: remove(useHerdrTabNameKey(scope))
        acknowledged.hideAgentIntroducedUnread?.let { enabled -> this[hideAgentIntroducedUnreadKey(scope)] = enabled }
            ?: remove(hideAgentIntroducedUnreadKey(scope))
        if (acknowledged.groupingSupported) this[hubGroupingKey(scope)] = acknowledged.grouping?.wire.orEmpty()
        else remove(hubGroupingKey(scope))
        if (acknowledged.sortSupported) this[hubSortKey(scope)] = acknowledged.sort?.wire.orEmpty()
        else remove(hubSortKey(scope))
        acknowledged.sortByActivity?.let { enabled -> this[hubSortByActivityKey(scope)] = enabled }
            ?: remove(hubSortByActivityKey(scope))
        if (acknowledged.rowStyleSupported) {
            this[hubRowStyleKey(scope)] = acknowledged.rowStyle?.wire.orEmpty()
            when (val style = acknowledged.rowStyle) {
                null -> remove(hubDetailedRowStyleKey(scope))
                AgentsDisplayRowStyle.List -> Unit // keep the hub's last known non-list style while in Compact List
                else -> this[hubDetailedRowStyleKey(scope)] = style.wire
            }
        } else {
            remove(hubRowStyleKey(scope))
            remove(hubDetailedRowStyleKey(scope))
        }
    }

    private suspend fun refreshDisplay(pair: AgentsDisplayHub) = displayLocks.getOrPut(pair.scope) { Mutex() }.withLock {
        val rev = revisionOf(pair.scope)
        // Bind the old phone-wide key to one pairing before network I/O. A failed request must not migrate it elsewhere.
        val local = store.data.first().let { p ->
            if (p[legacyHideBotmux] != null && p[migrationScope] == null && pair.selected) store.edit {
                if (it[legacyHideBotmux] != null && it[migrationScope] == null) it[migrationScope] = pair.scope
            } else p
        }
        val legacy = local[legacyHideBotmux].takeIf { local[migrationScope] == pair.scope }
        var acknowledged = try {
            pair.api.read()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            if (hubCodedFailure(error)?.status in UNSUPPORTED_STATUSES) {
                supportedFields[pair.scope] = emptySet()
                if (revisionOf(pair.scope) == rev) {
                    store.edit {
                        it.remove(useHerdrTabNameKey(pair.scope))
                        it.remove(hideAgentIntroducedUnreadKey(pair.scope))
                        it.remove(hubGroupingKey(pair.scope))
                        it.remove(hubSortKey(pair.scope))
                        it.remove(hubSortByActivityKey(pair.scope))
                        it.remove(hubRowStyleKey(pair.scope))
                        it.remove(hubDetailedRowStyleKey(pair.scope))
                    }
                }
                return@withLock
            }
            throw error
        }
        if (legacy == true && !acknowledged.configured) {
            acknowledged = pair.api.migrateHidden()
            check(acknowledged.configured)
        }
        recordSupport(pair.scope, acknowledged)
        // A newer user write started while this GET was in flight: keep capability info without clobbering the write.
        if (revisionOf(pair.scope) != rev) return@withLock
        store.edit {
            it.applyAcknowledged(pair.scope, acknowledged)
            if (it[migrationScope] == pair.scope) {
                it.remove(legacyHideBotmux)
                it.remove(migrationScope)
            }
        }
    }

    private suspend fun <T> updateHubDisplayField(
        field: String,
        wire: T,
        encode: (T) -> String,
        hubKey: (String) -> Preferences.Key<String>,
        writeLocal: (MutablePreferences) -> Unit,
        restoreLocal: (MutablePreferences, Preferences) -> Unit,
        writeHubExtra: (MutablePreferences, Preferences, String) -> Unit = { _, _, _ -> },
        restoreHubExtra: (MutablePreferences, Preferences, String) -> Unit = { _, _, _ -> },
        clearHubExtra: (MutablePreferences, String) -> Unit = { _, _ -> },
        send: suspend (AgentsDisplayHub, T) -> AgentsDisplaySettings,
    ): Boolean {
        val selected = selectedHub(displayHubs.paired().first())
        val scope = selected?.scope
        val mine = scope?.let(::nextRevision)
        val before = store.data.first()
        val key = scope?.let(hubKey)
        val previousHub = key?.let { before[it] }
        val knownSupported = previousHub != null || (scope != null && field in supportedFields[scope].orEmpty())
        store.edit { p ->
            writeLocal(p)
            if (scope != null && key != null && knownSupported) {
                p[key] = encode(wire)
                writeHubExtra(p, before, scope)
            }
        }
        if (selected == null || scope == null || key == null || mine == null) return true
        return displayLocks.getOrPut(scope) { Mutex() }.withLock {
            val latest = store.data.first()
            val supported = knownSupported || latest[key] != null || field in supportedFields[scope].orEmpty()
            if (!supported || revisionOf(scope) != mine) return@withLock true
            try {
                val acknowledged = send(selected, wire)
                recordSupport(scope, acknowledged)
                if (revisionOf(scope) == mine) {
                    store.edit { it.applyAcknowledged(scope, acknowledged) }
                }
                true
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (revisionOf(scope) != mine) return@withLock true
                val status = hubCodedFailure(error)?.status
                when {
                    status in UNSUPPORTED_STATUSES || error is UnsupportedOperationException -> {
                        supportedFields[scope] = supportedFields[scope].orEmpty() - field
                        store.edit {
                            it.remove(key)
                            clearHubExtra(it, scope)
                        }
                        true
                    }
                    else -> {
                        // Read-only (403), invalid (400) or offline failure: never overwrite authoritative hub state.
                        val rollbackLocal = status == 403 || status == 400
                        store.edit { p ->
                            if (previousHub != null) p[key] = previousHub else p.remove(key)
                            restoreHubExtra(p, before, scope)
                            if (rollbackLocal) restoreLocal(p, before)
                        }
                        false
                    }
                }
            }
        }
    }

    override val useHerdrTabName: Flow<Boolean?>
        get() = combine(store.data, displayHubs.paired()) { p, hubs ->
            val selected = selectedHub(hubs) ?: return@combine null
            p[useHerdrTabNameKey(selected.scope)]
        }

    override suspend fun refreshHerdrTabName() {
        val selected = selectedHub(displayHubs.paired().first()) ?: return
        try { refreshDisplay(selected) }
        catch (cancelled: CancellationException) { throw cancelled }
        catch (_: Exception) { /* Offline and older hubs keep the last acknowledged value. */ }
    }

    private suspend fun saveDisplay(namespace: String? = null, write: suspend (persona.core.contracts.api.AgentDisplayApi) -> AgentsDisplaySettings) {
        val hubs = displayHubs.paired().first()
        val target = (if (namespace != null) hubs.firstOrNull { it.namespace == namespace } else null)
            ?: selectedHub(hubs)
            ?: throw IllegalStateException("No paired hub selected")
        val mine = nextRevision(target.scope)
        displayLocks.getOrPut(target.scope) { Mutex() }.withLock {
            val acknowledged = write(target.api)
            recordSupport(target.scope, acknowledged)
            if (revisionOf(target.scope) == mine) {
                store.edit { it.applyAcknowledged(target.scope, acknowledged) }
            }
        }
    }

    override suspend fun setUseHerdrTabName(enabled: Boolean) = saveDisplay { it.setUseHerdrTabName(enabled) }
    override val hideAgentIntroducedUnread: Flow<Boolean?> get() = combine(store.data, displayHubs.paired()) { p, hubs -> (hubs.firstOrNull { it.selected } ?: hubs.singleOrNull())?.let { p[hideAgentIntroducedUnreadKey(it.scope)] } }
    override suspend fun setHideAgentIntroducedUnread(enabled: Boolean) = setHideAgentIntroducedUnreadForHub(enabled, null)
    suspend fun setHideAgentIntroducedUnreadForHub(enabled: Boolean, namespace: String?) = saveDisplay(namespace) { it.setHideAgentIntroducedUnread(enabled) }
    suspend fun dismissAgentIntroducedUnreadHint() { store.edit { it[agentIntroducedUnreadHintDismissedKey] = true } }
    suspend fun range(scope: String, value: AgentRange) { store.edit { it[agentRangeKey(scope)] = value.name } }
    suspend fun compact(value: Boolean) {
        val target = if (value) AgentListDisplay.CompactList else {
            val selectedScope = selectedHub(displayHubs.paired().first())?.scope
            AgentListDisplay.of(effectiveRowStyle(store.data.first(), selectedScope), false)
        }
        setDisplay(target)
    }
    /**
     * The list's display, in the two values iOS keeps it in (`AgentListDisplayChoice`) and synced with the hub's
     * `row_style` (#18851/#18770): Compact List is the `compact` the phone always kept (Brief and Board's Compact),
     * so a phone that chose Compact before the styles came keeps it, and one that chose Detailed, with no style stored,
     * reads as Avatar, the row Glass's Detailed list already drew. Compact List keeps the style chosen before it.
     */
    override val display: Flow<AgentListDisplay>
        get() = combine(store.data, displayHubs.paired()) { p, hubs -> effectiveDisplay(p, selectedHub(hubs)?.scope) }
    override val seenRows: Flow<AgentSeenRows> get() = store.data.map { AgentSeenRows.fromPreference(it[seenRowsKey]) }
    override suspend fun setSeenRows(value: AgentSeenRows) {
        store.edit {
            it[seenRowsKey] = value.name
            it[seenRowsNoticedKey] = true
        }
    }
    suspend fun noticeSeenRows(): Boolean {
        var newlyNoticed = false
        store.edit {
            if (it[seenRowsNoticedKey] != true) {
                newlyNoticed = true
                it[seenRowsNoticedKey] = true
            }
        }
        return newlyNoticed
    }

    override suspend fun setDisplay(value: AgentListDisplay) {
        updateHubDisplayField(
            field = FIELD_ROW_STYLE,
            wire = value.displayWire,
            encode = AgentsDisplayRowStyle::wire,
            hubKey = ::hubRowStyleKey,
            writeLocal = { p ->
                value.style?.let { p[rowStyleKey] = it.name }
                p[compactKey] = value == AgentListDisplay.CompactList
            },
            restoreLocal = { p, before ->
                before[rowStyleKey]?.let { p[rowStyleKey] = it } ?: p.remove(rowStyleKey)
                before[compactKey]?.let { p[compactKey] = it } ?: p.remove(compactKey)
            },
            writeHubExtra = { p, before, scope ->
                val detailKey = hubDetailedRowStyleKey(scope)
                if (value.style != null) {
                    p[detailKey] = value.displayWire.wire
                } else {
                    before[hubRowStyleKey(scope)]
                        ?.let(AgentsDisplayRowStyle::fromWire)
                        ?.takeIf { it != AgentsDisplayRowStyle.List }
                        ?.let { p[detailKey] = it.wire }
                }
            },
            restoreHubExtra = { p, before, scope ->
                val detailKey = hubDetailedRowStyleKey(scope)
                before[detailKey]?.let { p[detailKey] = it } ?: p.remove(detailKey)
            },
            clearHubExtra = { p, scope -> p.remove(hubDetailedRowStyleKey(scope)) },
            send = { hub, wire -> hub.api.setRowStyle(wire) },
        )
    }
    /** Folds or opens a herdr tab's agents in the list (#2320), kept on this phone by [AgentTab.foldKey]. */
    suspend fun foldTab(key: String, folded: Boolean) {
        store.edit { it[foldedTabsKey] = it[foldedTabsKey].orEmpty().let { keys -> if (folded) keys + key else keys - key } }
    }
    /** The list's folded sections for [grouping], kept on this phone through relaunches, as iOS keeps them (#4338 A6). */
    suspend fun folds(grouping: AgentGrouping, folded: Set<String>) { store.edit { it[foldsKey(grouping)] = folded } }
    /** "Expand all" opens every tab group too, as it opens every space (#2792). */
    suspend fun openAllTabs() { store.edit { it.remove(foldedTabsKey) } }
    suspend fun togglePin(id: String) = hub.togglePin(id)
    suspend fun toggleMute(id: String) = hub.toggleMute(id)
    suspend fun markSeen(sessions: List<Session>) {
        sessions.forEach { hub.markSeen(it.key, it.readVersion) }
    }
    /** Seen without the user saying so (the capsule's shown reply): false when Manual mark as read dropped it (#7356). */
    suspend fun markLooked(session: Session): Boolean = hub.markLooked(session.key, session.readVersion)
}

private const val FIELD_GROUPING = "grouping"
private const val FIELD_SORT = "sort"
private const val FIELD_SORT_BY_ACTIVITY = "sort_by_activity"
private const val FIELD_ROW_STYLE = "row_style"
private val UNSUPPORTED_STATUSES = setOf(404, 405, 501)

private val groupingKey = stringPreferencesKey("grouping")
private val sortKey = stringPreferencesKey("sort")
private val foldedTabsKey = stringSetPreferencesKey("folded-tabs")
private val compactKey = booleanPreferencesKey("compact")
private val rowStyleKey = stringPreferencesKey("row-style")
private val seenRowsKey = stringPreferencesKey("agents-seen-rows")
private val seenRowsNoticedKey = booleanPreferencesKey("agents-seen-rows-noticed")
private val legacyHideBotmux = booleanPreferencesKey("hide-botmux")
private val migrationScope = stringPreferencesKey("hide-botmux-migration-scope")
private fun showBotmuxKey(scope: String) = booleanPreferencesKey("agents-show-botmux:$scope")
private fun useHerdrTabNameKey(scope: String) = booleanPreferencesKey("agents-use-herdr-tab-name:$scope")
private fun hubGroupingKey(scope: String) = stringPreferencesKey("agents-hub-grouping:$scope")
private fun hubSortKey(scope: String) = stringPreferencesKey("agents-hub-sort:$scope")
private fun hubSortByActivityKey(scope: String) = booleanPreferencesKey("agents-hub-sort-by-activity:$scope")
private fun hubRowStyleKey(scope: String) = stringPreferencesKey("agents-hub-row-style:$scope")
private fun hubDetailedRowStyleKey(scope: String) = stringPreferencesKey("agents-hub-detailed-row-style:$scope")
private fun hideAgentIntroducedUnreadKey(scope: String) = booleanPreferencesKey("agents-hide-agent-introduced-unread:$scope")
private val agentIntroducedUnreadHintDismissedKey = booleanPreferencesKey("agents-agent-introduced-unread-hint-dismissed")
private fun Preferences.ownsLegacy(pair: AgentsDisplayHub) = this[migrationScope]?.let { it == pair.scope } ?: pair.selected
private fun foldsKey(grouping: AgentGrouping) = stringSetPreferencesKey("folds-${grouping.name}")

data class AgentsPreferencesSnapshot(
    val grouping: AgentGrouping = AgentGrouping.Repo,
    /** Compact List (Brief and Board: Compact) over the [rowStyle]. */
    val compact: Boolean = false,
    /** The row style Glass draws while the list is not compact ([AgentsPreferences.display]). */
    val rowStyle: AgentRowStyle = AgentRowStyle.Default,
    val sort: AgentSort = AgentSort.State,
    /** Hub namespaces whose sessions from botmux are hidden in the merged Agents list. */
    val hiddenBotmuxHubs: Set<String?> = emptySet(),
    /** Hub namespaces whose `use_herdr_tab_name` preference is enabled (#13899). */
    val herdrTabNameHubs: Set<String?> = emptySet(),
    val hideAgentIntroducedUnreadHubs: Set<String?> = emptySet(),
    val agentIntroducedUnreadSupportedHubs: Set<String?> = emptySet(),
    val agentIntroducedUnreadHintDismissed: Boolean = false,
    /** The herdr tabs whose agents the list folds to the tab's row ([AgentTab.foldKey]); every other tab is open. */
    val foldedTabs: Set<String> = emptySet(),
    /** Each grouping's folded sections and computers ([AgentsPreferences.folds]). */
    val folds: Map<AgentGrouping, Set<String>> = emptyMap(),
    val pins: AgentPreferences = AgentPreferences(),
    val mutes: AgentPreferences = AgentPreferences(),
    val seen: Map<String, String> = emptyMap(),
    val range: AgentRange = AgentRange.Running,
    val seenRows: AgentSeenRows = AgentSeenRows.Stay,
    val seenRowsNoticed: Boolean = false,
) {
    internal fun hides(session: Session) = session.isBotmux && GroupKeys.namespaceOf(session.machineId) in hiddenBotmuxHubs
    fun prefersHerdrTabName(session: Session): Boolean = GroupKeys.namespaceOf(session.machineId) in herdrTabNameHubs
    fun hidesAgentIntroducedUnread(session: Session): Boolean = GroupKeys.namespaceOf(session.machineId) in hideAgentIntroducedUnreadHubs
    /** What Glass draws the agents as (iOS `AgentListDisplay`); Brief and Board read [compact] alone. */
    val display: AgentListDisplay get() = AgentListDisplay.of(rowStyle, compact)
    /** `sort_by_activity` is true exactly when the effective sort is `updated` (#18750/#18770). */
    val sortByActivity: Boolean get() = sort.sortByActivity
}

/** Shared metadata supplied by the composition root for the active hub scope. */
data class AgentsMetadata(
    val rows: Map<SessionKey, AgentRowMetadata> = emptyMap(),
    val requestSources: Map<String, String> = emptyMap(),
)

data class AgentRowMetadata(
    val draft: String = "",
    val hasAttachments: Boolean = false,
    val needsConfirmation: Boolean = false,
    val pendingCount: Int = 0,
    val sending: Boolean = false,
    val verifying: Boolean = false,
) {
    /** Where the row's outgoing messages stand, in [res]' language. */
    fun deliveryLabels(res: Resources): List<String> = buildList {
        if (needsConfirmation) add(res.getString(if (verifying) PendingStatus.Verifying.labelRes else PendingStatus.Unconfirmed.labelRes))
        if (pendingCount > 0) add("${res.getString(PendingStatus.Waiting.labelRes)} · $pendingCount")
        if (sending) add(res.getString(PendingStatus.Sending.labelRes))
    }
    /** A draft or an attachment waits in the composer; the row says which (AgentsScreen.kt). */
    val hasDraft: Boolean get() = draft.isNotBlank() || hasAttachments
}

internal val Session.readVersion: String get() = "${updatedAt.orEmpty()}|${rev ?: ""}"

/**
 * The session as the list shows it: one seen on this phone and not yet recorded by the hub is seen at once, no longer
 * Unread nor Just finished (#9786, the web's `seenCopy`).
 */
fun Session.listSession(preferences: AgentsPreferencesSnapshot): AgentSession {
    val unseen = agentState == AgentState.Unread || work?.justFinished == true
    val visible = if (unseen && preferences.seen[key.path] == readVersion)
        copy(state = if (agentState == AgentState.Unread) "idle" else state, work = work?.copy(justFinished = false))
    else this
    return AgentSession(visible, stateSince, (runningSubagents ?: subagents.orEmpty().count { it.running == true }) > 0)
}

/**
 * The [kept] rows [previous] drew as rows of their own. They stay so while the quick filter remains selected: a subtask
 * that needed the user, opened and answered, would otherwise hang under its parent again and leave the list at once
 * (#4494), where [retainOpenedRows] keeps every other opened row. One opened from under "Subtasks" stays there.
 */
internal fun openedRowsOfTheirOwn(previous: AgentListResult?, kept: Set<String>): Set<String> =
    if (previous == null || kept.isEmpty()) emptySet()
    else previous.groups.flatMapTo(HashSet()) { group -> group.rows.mapNotNull { row -> row.id.takeIf { it in kept } } }

/** Keep opened rows in their old group and slot while the quick filter remains selected. */
internal fun retainOpenedRows(
    current: AgentListResult,
    previous: AgentListResult?,
    kept: Set<String>,
): AgentListResult {
    if (previous == null || kept.isEmpty()) return current
    val currentRows = current.groups.flatMap { it.rows }.associateBy { it.id }
    // "By repository": a repository with working trees takes no rows of its own, and a repository or tree group that is gone is
    // not brought back as a stray section outside its computer; such a row stays where the list put it now.
    val currentIds = current.groups.map { it.id }.toSet()
    val parents = current.groups.mapNotNull { it.under }.toSet()
    val homes = previous.groups.filter { it.id !in parents && (it.id in currentIds || it.repo == null) }.map { it.id }.toSet()
    val retained = kept.intersect(currentRows.keys).filter { id -> previous.groups.any { it.id in homes && it.rows.any { row -> row.id == id } } }.toSet()
    val groups = current.groups.map { group -> group.copy(
        rows = group.rows.filterNot { it.id in retained },
        visibleRows = group.visibleRows.filterNot { it.id in retained },
    ) }.toMutableList()
    previous.groups.forEachIndexed { groupIndex, old ->
        if (old.id !in homes) return@forEachIndexed
        val rowsToKeep = old.rows.filter { it.id in retained }
        if (rowsToKeep.isEmpty()) return@forEachIndexed
        val index = groups.indexOfFirst { it.id == old.id }
        val group = if (index >= 0) groups[index] else old.copy(rows = emptyList(), visibleRows = emptyList())
        fun insert(existing: List<AgentSession>, oldRows: List<AgentSession>): List<AgentSession> {
            val result = existing.toMutableList()
            oldRows.forEachIndexed { position, row ->
                if (row.id in retained) result.add(position.coerceAtMost(result.size), currentRows.getValue(row.id))
            }
            return result
        }
        val restored = group.copy(rows = insert(group.rows, old.rows), visibleRows =
            if (group.folded || current.machines.any { it.folded && group.id in it.groups }) emptyList()
            else insert(group.visibleRows, if (old.folded) old.rows else old.visibleRows))
        if (index >= 0) groups[index] = restored else groups.add(groupIndex.coerceAtMost(groups.size), restored)
    }
    // A repository with working trees holds no rows itself; it stays while a tree under it does.
    return current.copy(groups = groups.filter { group -> group.rows.isNotEmpty() || groups.any { it.under == group.id && it.rows.isNotEmpty() } })
}

internal fun Interaction.quickQuestion(): Question? = questions?.singleOrNull()?.takeIf {
    kind == "question" && !it.multiSelect && it.options.size in 1..4 && secret != true && !hasOptionPreview
}

internal fun Interaction.sourceLabel(res: Resources, metadata: AgentsMetadata): String? =
    (if (kind == "screen") res.getString(R.string.agents_source_terminal) else requestSourceLabel()?.resolve(res)) ?: metadata.requestSources[id]?.trim()?.takeIf(String::isNotEmpty)

internal fun countdown(expiresAt: String?, now: Instant): String? = RequestExpiry.label(expiresAt, now)?.shown
internal fun Interaction.expired(now: Instant): Boolean = RequestExpiry.expired(expiresAt, now)
internal fun relativeTime(res: Resources, time: Instant?, now: Instant): String {
    time ?: return ""
    val elapsed = Duration.between(time, now)
    fun count(id: Int, n: Long) = n.toInt().let { res.getQuantityString(id, it, it) }
    return when {
        elapsed.seconds < 60 -> res.getString(R.string.agents_time_now)
        elapsed.toMinutes() < 60 -> count(R.plurals.agents_time_minutes, elapsed.toMinutes())
        elapsed.toHours() < 24 -> count(R.plurals.agents_time_hours, elapsed.toHours())
        else -> count(R.plurals.agents_time_days, elapsed.toDays())
    }
}
