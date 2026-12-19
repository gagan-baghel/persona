package persona.feature.assistant.watches

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import persona.core.contracts.ExternalWatch
import persona.core.contracts.ExternalWatchCounts
import persona.core.contracts.ExternalWatchList
import persona.core.contracts.ExternalWatchStatus
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.ExternalWatchAlreadyCompletedException
import persona.core.contracts.api.ExternalWatchNotFoundException
import persona.core.contracts.api.ExternalWatchesForbiddenException
import persona.core.contracts.api.ExternalWatchesUnsupportedException
import persona.core.contracts.api.ManagerRoster

/** Narrow API surface used by [AssistantWatchesModel], pinned to the shown assistant's manager. */
internal interface AssistantWatchesApi {
    suspend fun list(): ExternalWatchList
    suspend fun pause(id: String): ExternalWatch
    suspend fun resume(id: String): ExternalWatch
    suspend fun delete(id: String)
}

internal fun AssistantManagement.watchesApi(): AssistantWatchesApi = object : AssistantWatchesApi {
    override suspend fun list(): ExternalWatchList = watches()
    override suspend fun pause(id: String): ExternalWatch = pauseWatch(id)
    override suspend fun resume(id: String): ExternalWatch = resumeWatch(id)
    override suspend fun delete(id: String) = deleteWatch(id)
}

internal sealed interface WatchFailure {
    /** 403: this device does not have full access to view or manage watches. */
    data object Forbidden : WatchFailure
    /** 404/405/501 on list: hub is older than #22482 and needs an update. */
    data object Unsupported : WatchFailure
    /** Transient network or server failure on initial load; user can Retry. */
    data class Unavailable(val error: Throwable) : WatchFailure
}

internal sealed interface WatchNotice {
    data class Paused(val title: String) : WatchNotice
    data class Resumed(val title: String) : WatchNotice
    data class Deleted(val title: String) : WatchNotice
    data object AlreadyCompleted : WatchNotice
    data class DeleteFailed(val title: String) : WatchNotice
    data class ActionFailed(val error: Throwable) : WatchNotice
    data class RefreshFailed(val error: Throwable) : WatchNotice

    val isError: Boolean
        get() = when (this) {
            is Paused, is Resumed, is Deleted -> false
            AlreadyCompleted, is DeleteFailed, is ActionFailed, is RefreshFailed -> true
        }
}

internal data class AssistantWatchesState(
    /** Null until the first load succeeds. */
    val watches: List<ExternalWatch>? = null,
    /** Hub-computed counts when clean, or local counts while optimistic mutations are in flight. */
    val counts: ExternalWatchCounts? = null,
    val loading: Boolean = false,
    val failure: WatchFailure? = null,
    /** Watch IDs currently waiting on a pause/resume request. */
    val busyIds: Set<String> = emptySet(),
    val notice: WatchNotice? = null,
)

/**
 * State machine for Watching for you (#22694, #21594).
 *
 * [api] must already be pinned to [shownManager] via `management.forManager(shownManager)` so every
 * pause, resume, and delete goes to the manager that listed the watches even if another assistant
 * becomes current elsewhere in the app.
 */
internal class AssistantWatchesModel(
    private val api: AssistantWatchesApi,
    val shownManager: String = ManagerRoster.ASSISTANT_MANAGER,
    val defaultManager: String = ManagerRoster.ASSISTANT_MANAGER,
) {
    private val mutable = MutableStateFlow(AssistantWatchesState())
    val state: StateFlow<AssistantWatchesState> = mutable.asStateFlow()

    private val lock = Any()
    private var reads = 0
    private var activeLoads = 0
    private val pending = mutableMapOf<String, ExternalWatch>()
    private val deleted = mutableSetOf<String>()

    /** Whether an `assistant_watches` WebSocket event for [eventManager] targets this page's assistant. */
    fun matchesEvent(eventManager: String?): Boolean {
        val defaultId = defaultManager.ifBlank { ManagerRoster.ASSISTANT_MANAGER }
        val target = eventManager?.takeIf(String::isNotBlank) ?: defaultId
        val pageOwner = shownManager.ifBlank { defaultId }
        return target == pageOwner
    }

    /** Reloads when an `assistant_watches` push belongs to this page's assistant. */
    suspend fun onWatchesEvent(eventManager: String?) {
        if (matchesEvent(eventManager)) load()
    }

    suspend fun load() {
        val read = synchronized(lock) {
            activeLoads++
            mutable.update { it.copy(loading = true) }
            ++reads
        }
        try {
            val reply = api.list()
            if (read != currentRead()) return
            val (shown, counts) = synchronized(lock) {
                val filtered = reply.watches
                    .filter { it.id !in deleted }
                    .map { pending[it.id] ?: it }
                val effectiveCounts = if (pending.isEmpty() && deleted.isEmpty()) {
                    reply.counts ?: ExternalWatchCounts.of(filtered)
                } else {
                    ExternalWatchCounts.of(filtered)
                }
                filtered to effectiveCounts
            }
            mutable.update { state ->
                val keepNotice = state.notice?.takeUnless { it is WatchNotice.RefreshFailed }
                state.copy(
                    watches = shown,
                    counts = counts,
                    failure = null,
                    notice = keepNotice,
                )
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: ExternalWatchesForbiddenException) {
            if (read != currentRead()) return
            mutable.update {
                it.copy(watches = null, counts = null, failure = WatchFailure.Forbidden, notice = null)
            }
        } catch (_: ExternalWatchesUnsupportedException) {
            if (read != currentRead()) return
            mutable.update {
                it.copy(watches = null, counts = null, failure = WatchFailure.Unsupported, notice = null)
            }
        } catch (error: Exception) {
            if (read != currentRead()) return
            mutable.update { state ->
                if (state.watches != null) {
                    state.copy(notice = WatchNotice.RefreshFailed(error))
                } else {
                    state.copy(failure = WatchFailure.Unavailable(error))
                }
            }
        } finally {
            synchronized(lock) {
                activeLoads = (activeLoads - 1).coerceAtLeast(0)
                mutable.update { it.copy(loading = activeLoads > 0) }
            }
        }
    }

    /**
     * Toggles a watch on or off optimistically: turning off pauses an active watch; turning on resumes
     * a paused watch or re-arms a completed one-time watch. On refusal, restores the previous row,
     * publishes why (409 `watch_already_completed` or the error), and reloads from the hub.
     */
    suspend fun setWatching(watch: ExternalWatch, on: Boolean) {
        val before = synchronized(lock) {
            val current = mutable.value.watches?.firstOrNull { it.id == watch.id } ?: return
            if (current.id in mutable.value.busyIds || current.isActive == on) return
            val optimistic = current.copy(
                status = if (on) ExternalWatchStatus.Active else ExternalWatchStatus.Paused,
                statusLabel = "",
            )
            pending[current.id] = optimistic
            reads++
            current to optimistic
        }
        val (previous, optimistic) = before
        mutable.update { state ->
            val updated = state.watches.orEmpty().map { if (it.id == previous.id) optimistic else it }
            state.copy(
                watches = updated,
                counts = ExternalWatchCounts.of(updated),
                busyIds = state.busyIds + previous.id,
                notice = null,
            )
        }
        try {
            val saved = if (on) api.resume(previous.id) else api.pause(previous.id)
            synchronized(lock) { pending.remove(previous.id) }
            val finalWatch = if (saved.id == previous.id) saved else optimistic
            mutable.update { state ->
                val updated = state.watches?.map { if (it.id == previous.id) finalWatch else it }
                state.copy(
                    watches = updated,
                    counts = updated?.let(ExternalWatchCounts::of),
                    busyIds = state.busyIds - previous.id,
                    notice = if (on) WatchNotice.Resumed(previous.title) else WatchNotice.Paused(previous.title),
                )
            }
        } catch (cancelled: CancellationException) {
            synchronized(lock) { pending.remove(previous.id) }
            restoreRow(previous, notice = null)
            throw cancelled
        } catch (_: ExternalWatchNotFoundException) {
            synchronized(lock) { pending.remove(previous.id) }
            mutable.update { state ->
                val updated = state.watches?.filterNot { it.id == previous.id }
                state.copy(
                    watches = updated,
                    counts = updated?.let(ExternalWatchCounts::of),
                    busyIds = state.busyIds - previous.id,
                )
            }
        } catch (_: ExternalWatchAlreadyCompletedException) {
            synchronized(lock) { pending.remove(previous.id) }
            restoreRow(previous, notice = WatchNotice.AlreadyCompleted)
            load()
        } catch (_: ExternalWatchesForbiddenException) {
            synchronized(lock) { pending.remove(previous.id) }
            mutable.update {
                it.copy(
                    watches = null,
                    counts = null,
                    failure = WatchFailure.Forbidden,
                    busyIds = it.busyIds - previous.id,
                    notice = null,
                )
            }
        } catch (error: Exception) {
            synchronized(lock) { pending.remove(previous.id) }
            restoreRow(previous, notice = WatchNotice.ActionFailed(error))
            load()
        }
    }

    /**
     * Removes [watch] optimistically after confirmation and sends `DELETE /api/v1/assistant/watches/{id}`.
     * On failure, restores the row at its original position and shows a plain-language notice.
     */
    suspend fun delete(watch: ExternalWatch) {
        val target = synchronized(lock) {
            val list = mutable.value.watches ?: return
            val index = list.indexOfFirst { it.id == watch.id }
            if (index < 0 || watch.id in deleted) return
            deleted += watch.id
            reads++
            index to list[index]
        }
        val (index, previous) = target
        mutable.update { state ->
            val updated = state.watches?.filterNot { it.id == previous.id }
            state.copy(
                watches = updated,
                counts = updated?.let(ExternalWatchCounts::of),
                notice = null,
            )
        }
        try {
            api.delete(previous.id)
            mutable.update { it.copy(notice = WatchNotice.Deleted(previous.title)) }
        } catch (_: ExternalWatchNotFoundException) {
            // Already deleted on another device: the owner's intent is satisfied.
            mutable.update { it.copy(notice = WatchNotice.Deleted(previous.title)) }
        } catch (cancelled: CancellationException) {
            synchronized(lock) { deleted -= previous.id }
            reinsertRow(previous, index, notice = null)
            throw cancelled
        } catch (_: ExternalWatchesForbiddenException) {
            synchronized(lock) { deleted -= previous.id }
            mutable.update {
                it.copy(watches = null, counts = null, failure = WatchFailure.Forbidden, notice = null)
            }
        } catch (_: Exception) {
            synchronized(lock) { deleted -= previous.id }
            reinsertRow(previous, index, notice = WatchNotice.DeleteFailed(previous.title))
        }
    }

    fun dismissNotice() {
        mutable.update { if (it.notice != null) it.copy(notice = null) else it }
    }

    private fun restoreRow(previous: ExternalWatch, notice: WatchNotice?) {
        mutable.update { state ->
            val updated = state.watches?.map { if (it.id == previous.id) previous else it }
            state.copy(
                watches = updated,
                counts = updated?.let(ExternalWatchCounts::of),
                busyIds = state.busyIds - previous.id,
                notice = notice,
            )
        }
    }

    private fun reinsertRow(previous: ExternalWatch, at: Int, notice: WatchNotice?) {
        mutable.update { state ->
            val list = state.watches ?: return@update state.copy(notice = notice)
            if (list.any { it.id == previous.id }) return@update state.copy(notice = notice)
            val updated = list.toMutableList().apply { add(at.coerceIn(0, size), previous) }
            state.copy(
                watches = updated,
                counts = ExternalWatchCounts.of(updated),
                notice = notice,
            )
        }
    }

    private fun currentRead(): Int = synchronized(lock) { reads }
}
