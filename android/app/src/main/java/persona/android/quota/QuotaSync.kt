package persona.android.quota

import android.content.Context
import androidx.work.CoroutineWorker
import androidx.work.ExistingWorkPolicy
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import java.time.Instant
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.delay
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import persona.android.PersonaApp
import persona.core.contracts.api.MachineManagement
import persona.core.data.ScopedHubData
import persona.core.hub.HttpMachineManagement
import persona.core.hub.HubFailure
import persona.core.hub.OkHttpHubConnection

/** All writes and host updates are ordered, including pairing removal while a read is in flight. */
internal class QuotaSync(private val app: PersonaApp) {
    private val store by lazy { QuotaStore(app) }
    private val lock = Mutex()
    private val mode by lazy { app.getSharedPreferences("app-shell-mode", Context.MODE_PRIVATE) }
    private val display = MutableStateFlow<QuotaDisplay?>(null)
    val available = display.asStateFlow()
    private var loading = false
    // Until the first refresh, use the stored outcomes. Keep the completed set across redraws so a skipped
    // connection or unsupported endpoint cannot claim a fresh result from a previous run.
    private var refreshed: MutableSet<String>? = null
    private val last = mutableMapOf<String, Long>()

    fun start() {
        app.scope.launch(Dispatchers.IO) {
            app.runtime.settled()
            app.runtime.groups.collect { redraw() }
        }
    }

    suspend fun openEditor() {
        app.runtime.settled()
        redraw()
        val state = available.value ?: return
        if (state.paired && (state.rows.isEmpty() || state.rows.any { it.identity.isEmpty() })) {
            request(manual = false, resize = false)
        }
    }

    suspend fun configure(id: Int, keys: Set<String>): Boolean {
        if (id !in QuotaWidget.ids(app)) return false
        store.saveSelection(id, keys)
        redraw()
        return true
    }

    fun demoChanged() {
        app.scope.launch(Dispatchers.IO) { redraw(refreshDemo = true) }
    }

    suspend fun nextPage(turn: PageTurn) {
        app.runtime.settled()
        change(turn = turn) { it }
    }

    suspend fun request(manual: Boolean, resize: Boolean) {
        app.runtime.settled()
        if (resize || !store.claimRefresh(Instant.now().epochSecond, manual)) {
            redraw()
            return
        }
        if (app.runtime.groups.value.isEmpty()) {
            if (manual && mode.getBoolean("demo", false)) {
                redraw(busy = true)
                // Keep the feedback legible even when there is no network round trip.
                delay(600)
            }
            redraw(refreshDemo = true, busy = false)
        } else {
            try {
                QuotaWorker.enqueue(app)
                redraw()
            } catch (_: IllegalStateException) {
                redraw(busy = false, failed = true)
            }
        }
    }

    private suspend fun redraw(refreshDemo: Boolean = false, busy: Boolean? = null, failed: Boolean = false) =
        change(refreshDemo, busy, failed) { it }

    private suspend fun change(refreshDemo: Boolean = false, busy: Boolean? = null, failed: Boolean = false,
                               turn: PageTurn? = null, edit: (QuotaSnapshot) -> QuotaSnapshot) = withContext(Dispatchers.IO) {
        lock.withLock {
            val scopes = app.runtime.groups.value.mapNotNull { it.data?.scope?.path?.let(::fingerprint) }.toSet()
            val demo = scopes.isEmpty() && mode.getBoolean("demo", false)
            val now = Instant.now()
            val old = store.read()
            val current = edit(old).retain(if (demo) setOf("demo") else scopes)
            val legacyDemo = demo && current.readings.values.any { it.windows.values.flatten().any { row -> row.identity.isEmpty() } }
            val next = if (demo && (refreshDemo || legacyDemo || current.readings.isEmpty())) demoSnapshot(now) else current
            if (old != next) store.write(next)
            if (busy != null) loading = busy
            if (busy == true) refreshed = mutableSetOf()
            val state = next.display(now.epochSecond, scopes.isNotEmpty(), demo, if (demo) null else refreshed, loading)
            val updated = if (failed) state.copy(failed = true) else state
            display.value = updated
            try { QuotaWidget.draw(app, updated, now, turn) }
            catch (_: RuntimeException) { /* The host can disappear during a resize or removal. */ }
        }
    }

    /** A page still receives its original answer or failure, even if a launcher host is unavailable. */
    fun machines(data: ScopedHubData, connection: OkHttpHubConnection): MachineManagement {
        val api = HttpMachineManagement(connection)
        return object : MachineManagement by api {
            override suspend fun usageWindows() = usage(data, api)
            override suspend fun launcherQuota(machineId: String, name: String, refresh: Boolean) =
                observe(data, "gateways", { api.launcherQuota(machineId, name, refresh) }) { answer, at, key ->
                    update(key, at, gateways(listOf(answer)), failed = !answer.error.isNullOrBlank() && !answer.unsupported, partial = true)
                }
        }
    }

    private suspend fun usage(data: ScopedHubData, api: HttpMachineManagement) =
        observe(data, "usage", api::usageWindows) { accounts, at, key ->
            update(key, at, mapOf("plan" to subscriptions(accounts, Instant.ofEpochSecond(at))))
        }

    private suspend fun <T> observe(data: ScopedHubData, kind: String, fetch: suspend () -> T,
                                    merge: QuotaSnapshot.(T, Long, String) -> QuotaSnapshot): T {
        val start = System.nanoTime()
        val answer = try { Result.success(fetch()) }
        catch (cancelled: CancellationException) { throw cancelled }
        catch (error: Exception) { Result.failure(error) }
        try {
            change { snapshot ->
                val key = fingerprint(data.scope.path) + "/" + kind
                if (app.runtime.groups.value.none { it.data === data } || start < (last[key] ?: Long.MIN_VALUE)) snapshot
                else {
                    last[key] = start
                    val now = Instant.now().epochSecond
                    val error = answer.exceptionOrNull()
                    if (error != null) {
                        refreshed?.remove(key)
                        snapshot.readError(key, now, error)
                    } else {
                        val updated = snapshot.merge(answer.getOrThrow(), now, key)
                        refreshed?.add(key)
                        updated
                    }
                }
            }
        } catch (cancelled: CancellationException) { throw cancelled }
        catch (_: Exception) { /* Widget storage must never break the page's read. */ }
        return answer.getOrThrow()
    }

    suspend fun refresh() {
        app.runtime.settled()
        redraw(busy = true)
        try {
            coroutineScope {
                for (group in app.runtime.groups.value) {
                    val data = group.data ?: continue
                    val api = HttpMachineManagement(group.connectionOrNull ?: continue)
                    launch { read { usage(data, api) } }
                    launch {
                        read {
                            observe(data, "gateways", api::gatewayQuotas) { answers, at, key ->
                                update(key, at, gateways(answers), failed = answers.any { it.quota == null && !it.unsupported })
                            }
                        }
                    }
                }
            }
        } finally {
            withContext(NonCancellable) { redraw(refreshDemo = true, busy = false) }
        }
    }

    private suspend fun read(block: suspend () -> Unit) {
        try { block() } catch (cancelled: CancellationException) { throw cancelled }
        catch (_: Exception) { /* observe recorded the failed source independently. */ }
    }
}

// Older hubs may still support individual launcher reads without the bulk endpoint.
internal fun QuotaSnapshot.readError(key: String, at: Long, error: Throwable): QuotaSnapshot =
    if ((error as? HubFailure)?.status == 404) update(key, at, emptyMap(), partial = key.endsWith("/gateways"))
    else update(key, at, emptyMap(), failed = true)

/** A gateway can take 45 seconds. Keep the broadcast short and coalesce repeated taps across all instances. */
class QuotaWorker(context: Context, params: WorkerParameters) : CoroutineWorker(context, params) {
    override suspend fun doWork(): Result {
        val app = applicationContext as PersonaApp
        if (QuotaWidget.ids(app).isNotEmpty()) app.quota.refresh()
        return Result.success()
    }

    companion object {
        fun enqueue(context: Context) {
            WorkManager.getInstance(context).enqueueUniqueWork("quota-widget", ExistingWorkPolicy.KEEP,
                OneTimeWorkRequestBuilder<QuotaWorker>().build())
        }
    }
}
