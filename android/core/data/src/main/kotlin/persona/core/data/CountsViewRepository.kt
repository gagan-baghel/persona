package persona.core.data

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import persona.core.contracts.CountsEvent
import persona.core.contracts.CountsViewFeature
import persona.core.contracts.CountsWireJson
import persona.core.contracts.Hello
import persona.core.contracts.api.CountsViewStore
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.generated.CountsView
import persona.core.contracts.parseCountsView
import persona.core.domain.counts.CountsViewEvent
import persona.core.domain.counts.KeptCountsViews
import persona.core.domain.counts.reconcileCountsViewsWithRoster
import persona.core.domain.counts.reduceCountsViews

/**
 * Hub-scoped repository for canonical `counts_view` projections (docs/protocol/counts.md, spec/fixtures/counts/views.json).
 *
 * Subscribes to live WebSocket [CountsEvent] and [Hello] frames, seeds any views received on [connection] before this
 * repository attached, persists validated views into the pairing-scoped [ListSnapshotStore], and reconciles against
 * manager roster updates and sign-out / unpair cleanup.
 */
class CountsViewRepository(
    override val hubKey: String,
    private val connection: HubConnection?,
    private val scope: CoroutineScope,
    private val snapshots: ListSnapshotStore? = null,
) : CountsViewStore {
    private val stateLock = Any()
    private val persistLock = Mutex()
    private val mutableViews = MutableStateFlow<KeptCountsViews>(emptyMap())
    override val views: StateFlow<KeptCountsViews> = mutableViews.asStateFlow()

    // Track hubs/managers touched by live events or roster/clear operations so an async cold-start disk restore
    // never overwrites fresher live state or resurrects dropped views.
    private val clearedHubs = HashSet<String>()
    private val touchedManagers = HashSet<Pair<String, String>>()
    @Volatile private var lastPersistJob: Job? = null
    private val restoreJob: Job

    init {
        if (connection != null) {
            // Subscribe UNDISPATCHED before reading lastHello / latestCountsViews so no connect-time frame can slip
            // between the initial snapshot seed and live event collection.
            scope.launch(start = CoroutineStart.UNDISPATCHED) {
                connection.events.collect { event ->
                    when (event) {
                        is Hello -> handleHello(event)
                        is CountsEvent -> handleCountsEvent(event)
                        else -> Unit
                    }
                }
            }
            val hello = connection.lastHello
            if (hello != null && CountsViewFeature !in hello.features) {
                applyEvent(CountsViewEvent.Unsupported(hubKey))
            } else {
                for ((manager, view) in connection.latestCountsViews) {
                    applyEvent(CountsViewEvent.Arrived(hubKey, manager, view))
                }
            }
        }
        restoreJob = scope.launch { restoreFromDisk() }
    }

    override fun syncRoster(roster: ManagerRoster?, features: Set<String>) {
        if (roster == null) return
        synchronized(stateLock) {
            val current = mutableViews.value
            val beforeKeys = current[hubKey]?.keys.orEmpty()
            val next = reconcileCountsViewsWithRoster(current, hubKey, features, roster)
            val afterKeys = next[hubKey]?.keys.orEmpty()
            for (removed in beforeKeys - afterKeys) {
                touchedManagers += hubKey to removed
            }
            if (next != current) {
                mutableViews.value = next
                schedulePersistLocked()
            }
        }
    }

    override fun clearHub(hub: String) {
        synchronized(stateLock) {
            clearedHubs += hub
            val current = mutableViews.value
            val next = reduceCountsViews(current, CountsViewEvent.SignedOut(hub))
            if (next != current) {
                mutableViews.value = next
                schedulePersistLocked()
            }
        }
    }

    private fun handleHello(hello: Hello) {
        if (CountsViewFeature !in hello.features) {
            applyEvent(CountsViewEvent.Unsupported(hubKey))
        } else {
            // Hub restart retains kept views (docs/protocol/counts.md, views.json a_hub_restart_keeps_the_views).
            synchronized(stateLock) { clearedHubs -= hubKey }
            applyEvent(CountsViewEvent.Restarted(hubKey))
        }
    }

    private fun handleCountsEvent(event: CountsEvent) {
        if (event.manager.isBlank()) return
        val view = event.view
        if (view == null) {
            applyEvent(CountsViewEvent.ArrivedEmpty(hubKey, event.manager))
        } else {
            applyEvent(CountsViewEvent.Arrived(hubKey, event.manager, view))
        }
    }

    private fun applyEvent(event: CountsViewEvent) {
        synchronized(stateLock) {
            when (event) {
                is CountsViewEvent.SignedOut,
                is CountsViewEvent.Unsupported,
                -> clearedHubs += event.hub
                is CountsViewEvent.Arrived -> {
                    clearedHubs -= event.hub
                    touchedManagers += event.hub to event.manager
                }
                is CountsViewEvent.LeftRoster -> touchedManagers += event.hub to event.manager
                is CountsViewEvent.Unavailable -> touchedManagers += event.hub to event.manager
                is CountsViewEvent.ArrivedEmpty,
                is CountsViewEvent.WentOffline,
                is CountsViewEvent.Restarted,
                -> Unit
            }
            val current = mutableViews.value
            val next = reduceCountsViews(current, event)
            if (next != current) {
                mutableViews.value = next
                schedulePersistLocked()
            }
        }
    }

    private suspend fun restoreFromDisk() {
        val store = snapshots ?: return
        val raw = runCatching { store.read(SNAPSHOT_KEY) }.getOrNull() ?: return
        val restored = decodePersistedCountsViews(raw)
        if (restored.isEmpty()) return
        synchronized(stateLock) {
            var next = mutableViews.value
            for ((hub, managers) in restored) {
                if (hub in clearedHubs) continue
                for ((manager, view) in managers) {
                    if ((hub to manager) in touchedManagers) continue
                    next = reduceCountsViews(next, CountsViewEvent.Arrived(hub, manager, view))
                }
            }
            if (next != mutableViews.value) mutableViews.value = next
        }
    }

    /**
     * Must run under [stateLock], in the same critical section that publishes the new views, so anyone who observed the
     * change and then calls [awaitPersisted] (which takes the same lock) always finds the job that persists it.
     */
    private fun schedulePersistLocked() {
        val store = snapshots ?: return
        lastPersistJob = scope.launch {
            persistLock.withLock {
                val snapshot = synchronized(stateLock) { mutableViews.value }
                quietly {
                    if (snapshot.isEmpty()) store.delete(SNAPSHOT_KEY)
                    else store.write(SNAPSHOT_KEY, encodePersistedCountsViews(snapshot))
                }
            }
        }
    }

    internal suspend fun awaitRestored() {
        restoreJob.join()
    }

    internal suspend fun awaitPersisted() {
        synchronized(stateLock) { lastPersistJob }?.join()
    }

    internal companion object {
        const val SNAPSHOT_KEY = "counts-view-v1"

        internal fun encodePersistedCountsViews(kept: KeptCountsViews): String =
            buildJsonObject {
                for ((hub, managers) in kept) {
                    put(hub, buildJsonObject {
                        for ((manager, view) in managers) {
                            put(manager, CountsWireJson.encodeToJsonElement(CountsView.serializer(), view))
                        }
                    })
                }
            }.toString()

        internal fun decodePersistedCountsViews(raw: String): KeptCountsViews {
            val root = runCatching { CountsWireJson.parseToJsonElement(raw) as? JsonObject }.getOrNull() ?: return emptyMap()
            val out = LinkedHashMap<String, MutableMap<String, CountsView>>()
            for ((hub, managersEl) in root) {
                if (hub.isEmpty()) continue
                val managersObj = managersEl as? JsonObject ?: continue
                for ((manager, viewEl) in managersObj) {
                    if (manager.isEmpty()) continue
                    val parsed = parseCountsView(viewEl) ?: continue
                    out.getOrPut(hub) { LinkedHashMap() }[manager] = parsed
                }
            }
            return out
        }
    }
}
