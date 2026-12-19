package persona.core.domain.tasks

import persona.core.contracts.api.ConditionalTaskRead
import persona.core.contracts.api.CoreTaskDetail
import persona.core.contracts.api.CoreTaskQuery
import persona.core.contracts.api.CoreTaskTimeline
import persona.core.contracts.api.CoreTaskValidators
import persona.core.contracts.api.CoreTasksApi
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.api.hubCodedFailure
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskList
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TaskPageCursor
import persona.core.contracts.generated.TaskSummary

data class CoreTasksWindow internal constructor(
    internal val firstPage: TaskList,
    val validators: CoreTaskValidators,
    val rows: List<TaskSummary> = firstPage.tasks,
    val nextCursor: TaskPageCursor? = firstPage.nextCursor,
) {
    val counts get() = firstPage.counts
}

/** List and detail state for one assistant on one pairing. Commands go through [CoreTasksApi]. */
class CoreTasksStore(val manager: TaskManagerID, private val api: CoreTasksApi) {
    private val listSlot = TaskReadSlot<CoreTaskQuery, CoreTasksWindow>()
    private val detailSlot = TaskReadSlot<TaskID, CoreTaskDetail>()
    private val timelineSlot = TaskReadSlot<TaskID, CoreTaskTimeline>()
    val list = listSlot.state
    val detail = detailSlot.state
    val timeline = timelineSlot.state

    suspend fun refresh(query: CoreTaskQuery = list.value.key ?: CoreTaskQuery()) {
        listSlot.read(query) { previous -> readFirstPage(query, previous) }
    }

    /** Use the full-list validator on a push, even when the first page's bytes would be identical. */
    suspend fun refreshIfChanged() {
        val snapshot = list.value
        val query = snapshot.key ?: CoreTaskQuery()
        listSlot.read(query, onlyFrom = snapshot) { previous ->
            val expected = previous?.validators?.revision
            if (previous != null && expected != null) {
                val revision = api.revision(manager, expected)
                val current = when (revision) {
                    is ConditionalTaskRead.Updated -> revision.value
                    is ConditionalTaskRead.NotModified -> revision.validators.revision ?: expected
                }
                if (current == expected) return@read previous
            }
            readFirstPage(query, previous)
        }
    }

    suspend fun loadNextPage() {
        val snapshot = list.value
        val query = snapshot.key ?: return
        val window = snapshot.value ?: return
        val cursor = window.nextCursor ?: return
        if (snapshot.load is TaskLoadState.Loading) return
        listSlot.read(query, onlyFrom = snapshot) {
            val response = api.list(manager, query, cursor)
            check(response is ConditionalTaskRead.Updated) { "An unconditional task page returned 304" }
            if (response.validators.revision != window.validators.revision) {
                // The cursor belongs to an older window. Restart at the first page before drawing newer rows.
                return@read readFirstPage(query, previous = null)
            }
            check(response.value.nextCursor != cursor) { "The task page did not advance its cursor" }
            window.copy(
                rows = (window.rows + response.value.tasks).distinctBy(TaskSummary::id),
                nextCursor = response.value.nextCursor,
            )
        }
    }

    suspend fun openDetail(id: TaskID) {
        if (detail.value.key != id) timelineSlot.clear()
        detailSlot.read(id, discardOn = ::taskNotFound) { api.detail(TaskAddress(manager, id)) }
    }

    suspend fun loadTimeline(id: TaskID) {
        timelineSlot.read(id, discardOn = ::taskNotFound) { api.timeline(TaskAddress(manager, id)) }
    }

    fun closeDetail() {
        detailSlot.clear()
        timelineSlot.clear()
    }

    fun reset() {
        listSlot.clear()
        closeDetail()
    }

    private suspend fun readFirstPage(query: CoreTaskQuery, previous: CoreTasksWindow?): CoreTasksWindow =
        when (val page = api.list(manager, query, ifNoneMatch = previous?.validators?.etag)) {
            is ConditionalTaskRead.Updated -> CoreTasksWindow(page.value, page.validators)
            is ConditionalTaskRead.NotModified -> {
                checkNotNull(previous) { "Task list returned 304 without a cached page" }
                if (page.validators.revision != null && page.validators.revision == previous.validators.revision) {
                    previous.copy(validators = page.validators)
                } else {
                    CoreTasksWindow(previous.firstPage, page.validators)
                }
            }
        }

    private fun taskNotFound(error: Exception): Boolean =
        hubCodedFailure(error)?.let { it.status == 404 && it.code == "task_not_found" } == true
}
