package persona.core.domain.tasks

import java.io.IOException
import java.time.LocalDate
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.api.*
import persona.core.contracts.generated.CoreTaskPhase
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskList
import persona.core.contracts.generated.TaskListCounts
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TaskPageCursor
import persona.core.contracts.generated.TaskSummary
import persona.core.contracts.generated.TaskTitle
import persona.core.contracts.generated.TodoBlockerID
import persona.core.contracts.generated.TodoBoardDue
import persona.core.contracts.generated.TodoBoardDueGroup
import persona.core.contracts.generated.TodoBoardDueKey
import persona.core.contracts.generated.TodoID

@OptIn(ExperimentalCoroutinesApi::class)
class TasksKernelStoresTest {
    private val manager = TaskManagerID("work")
    private val revision = TaskRevision("snapshot-one")
    private val later = TaskRevision("snapshot-two")
    private val cursor = TaskPageCursor("next")
    private val date = "2026-12-08T12:00:00Z"

    @Test fun listKeepsPagesOn304AndResetsWindowWhenOnlyRevisionChanges() = runTest {
        val api = FakeCoreTasks()
        val store = CoreTasksStore(manager, api)
        val query = CoreTaskQuery(search = "Review")
        val validators = CoreTaskValidators("first-page", revision)
        api.reply(page("first", cursor, validators))
        store.refresh(query)
        assertEquals(ListRequest(manager, query, null, null), api.requests.last())
        api.reply(page("second", null, CoreTaskValidators("second-page", revision)))
        store.loadNextPage()
        assertEquals(ListRequest(manager, query, cursor, null), api.requests.last())
        assertEquals(listOf("first", "second"), store.ids())
        assertEquals(25, store.list.value.value?.counts?.open)

        api.reply(ConditionalTaskRead.NotModified(validators))
        store.refresh()
        assertEquals(ListRequest(manager, query, null, "first-page"), api.requests.last())
        assertEquals(listOf("first", "second"), store.ids())

        api.currentRevision = later
        api.reply(ConditionalTaskRead.NotModified(validators.copy(revision = later)))
        store.refreshIfChanged()
        assertEquals(revision, api.sentRevision)
        assertEquals("first-page", api.requests.last().etag)
        assertEquals(listOf("first"), store.ids())
        assertEquals(cursor, store.list.value.value?.nextCursor)
        assertEquals(later, store.list.value.value?.validators?.revision)
    }

    @Test fun pageFromNewRevisionCannotBeAppendedToOldRows() = runTest {
        val api = FakeCoreTasks()
        val store = CoreTasksStore(manager, api)
        api.reply(page("old", cursor, CoreTaskValidators("old-page", revision)))
        store.refresh()
        api.reply(page("new-tail", null, CoreTaskValidators("new-tail-page", later)))
        api.reply(page("new-first", cursor, CoreTaskValidators("new-first-page", later)))
        store.loadNextPage()
        assertEquals(listOf("new-first"), store.ids())
        assertNull(api.requests.last().cursor)
        assertNull(api.requests.last().etag)
    }

    @Test fun emptyPageStillAdvancesAndFailedRefreshKeepsLastRows() = runTest {
        val api = FakeCoreTasks()
        val store = CoreTasksStore(manager, api)
        val anotherCursor = TaskPageCursor("next-again")
        val validators = CoreTaskValidators("page", revision)
        api.reply(page("first", cursor, validators))
        store.refresh()
        api.reply(ConditionalTaskRead.Updated(TaskList(emptyList(), TaskListCounts(25, 3, 2), anotherCursor), validators))
        store.loadNextPage()
        assertEquals(listOf("first"), store.ids())
        assertEquals(anotherCursor, store.list.value.value?.nextCursor)
        api.responses.add { throw IOException("offline") }
        store.refresh()
        assertTrue(store.list.value.load is TaskLoadState.Failed)
        assertEquals(listOf("first"), store.ids())
    }

    @Test fun switchingQueryAndClosingDetailSupersedeOlderInFlightReads() = runTest {
        val api = FakeCoreTasks()
        val store = CoreTasksStore(manager, api)
        val slowQuery = CompletableDeferred<ConditionalTaskRead<TaskList>>()
        val validators = CoreTaskValidators("tag", revision)
        api.responses.add { slowQuery.await() }
        val older = launch { store.refresh(CoreTaskQuery(search = "first search")) }
        runCurrent()
        assertTrue(store.list.value.load is TaskLoadState.Loading)
        api.reply(page("current", null, validators))
        store.refresh(CoreTaskQuery(search = "second search"))
        slowQuery.complete(page("late", null, validators))
        older.join()
        assertEquals(listOf("current"), store.ids())
        assertNull(api.requests.last().etag)

        val delayedDetail = CompletableDeferred<CoreTaskDetail>()
        api.detailReply = { delayedDetail.await() }
        val detail = launch { store.openDetail(TaskID("current")) }
        runCurrent()
        assertEquals(TaskID("current"), store.detail.value.key)
        store.closeDetail()
        delayedDetail.complete(CoreTaskDetail(
            CoreTaskDetailRow(row("current"), CoreTaskContent(notes = "", createdAt = date, quiet = false)),
            criteria = emptyList(), rounds = emptyList(), decisions = emptyList(),
        ))
        detail.join()
        assertEquals(TaskLoadState.Idle, store.detail.value.load)
        assertNull(store.detail.value.key)
    }

    @Test fun personalPageKeepsDueBucketsAndCalendarIsKeyedByTheRequestedWindow() = runTest {
        val id = TodoID("personal")
        val item = PersonalTodoItem(id, "Personal item", createdAt = date, updatedAt = date)
        val due = TodoBoardDue(listOf(TodoBoardDueGroup(TodoBoardDueKey.DueToday, 1, 1, listOf(id))))
        val page = PersonalTodoPage(listOf(item), due)
        val firstWindow = PersonalTodoCalendarQuery(LocalDate.parse("2026-12-08"), LocalDate.parse("2026-12-09"))
        val anotherWindow = firstWindow.copy(showDone = true)
        var readFailed = false
        val api = object : UnsupportedPersonalTodos() {
            override suspend fun list(manager: TaskManagerID): PersonalTodoPage {
                assertEquals(this@TasksKernelStoresTest.manager, manager)
                if (readFailed) throw IOException("offline")
                return page
            }

            override suspend fun detail(manager: TaskManagerID, id: TodoID) = item

            override suspend fun calendar(manager: TaskManagerID, query: PersonalTodoCalendarQuery): PersonalTodoCalendar {
                if (query == anotherWindow) throw IOException("offline")
                return PersonalTodoCalendar("Asia/Tokyo", emptyList())
            }
        }
        val store = PersonalTodosStore(manager, api)
        store.refresh()
        assertSame(page, store.list.value.value)
        readFailed = true
        store.refresh()
        assertTrue(store.list.value.load is TaskLoadState.Failed)
        assertEquals(due, store.list.value.value?.due)
        store.openDetail(id)
        assertEquals(item, store.detail.value.value)
        store.loadCalendar(firstWindow)
        assertEquals("Asia/Tokyo", store.calendar.value.value?.timeZone)
        store.loadCalendar(anotherWindow)
        assertTrue(store.calendar.value.load is TaskLoadState.Failed)
        assertNull(store.calendar.value.value)
        store.reset()
        assertEquals(TaskLoadState.Idle, store.list.value.load)
        assertEquals(TaskLoadState.Idle, store.detail.value.load)
        assertEquals(TaskLoadState.Idle, store.calendar.value.load)
    }

    private fun CoreTasksStore.ids() = list.value.value?.rows?.map { it.id.raw }
    private fun row(id: String) = TaskSummary(TaskID(id), manager, TaskTitle(id), CoreTaskPhase.Idle, date)
    private fun page(id: String, cursor: TaskPageCursor?, tags: CoreTaskValidators) =
        ConditionalTaskRead.Updated(TaskList(listOf(row(id)), TaskListCounts(25, 3, 2), cursor), tags)

    private data class ListRequest(val manager: TaskManagerID, val query: CoreTaskQuery, val cursor: TaskPageCursor?, val etag: String?)

    private class FakeCoreTasks : CoreTasksApi {
        val requests = mutableListOf<ListRequest>()
        val responses = ArrayDeque<suspend () -> ConditionalTaskRead<TaskList>>()
        var detailReply: suspend () -> CoreTaskDetail = { error("Unexpected detail read") }
        var currentRevision: TaskRevision? = null
        var sentRevision: TaskRevision? = null

        fun reply(response: ConditionalTaskRead<TaskList>) {
            responses.add { response }
        }

        override suspend fun list(manager: TaskManagerID, query: CoreTaskQuery, cursor: TaskPageCursor?, ifNoneMatch: String?):
            ConditionalTaskRead<TaskList> {
            requests += ListRequest(manager, query, cursor, ifNoneMatch)
            return responses.removeFirst().invoke()
        }
        override suspend fun revision(manager: TaskManagerID, ifNoneMatch: TaskRevision?): ConditionalTaskRead<TaskRevision> {
            sentRevision = ifNoneMatch
            val revision = checkNotNull(currentRevision)
            return ConditionalTaskRead.Updated(revision, CoreTaskValidators(revision.raw, revision))
        }
        override suspend fun detail(address: TaskAddress) = detailReply()
        override suspend fun timeline(address: TaskAddress) = error("Unexpected timeline read")
        override suspend fun image(address: TaskAddress, imageId: String) = error("Unexpected image read")
        override suspend fun create(manager: TaskManagerID, input: CoreTaskCreate, operationId: String) = error("Unexpected write")
        override suspend fun patch(address: TaskAddress, input: CoreTaskPatch) = error("Unexpected write")
        override suspend fun delete(address: TaskAddress) = error("Unexpected write")
        override suspend fun setSeen(address: TaskAddress, seen: Boolean) = error("Unexpected write")
        override suspend fun setQuiet(address: TaskAddress, quiet: Boolean) = error("Unexpected write")
        override suspend fun accept(address: TaskAddress, input: CoreTaskAccept) = error("Unexpected write")
        override suspend fun doneCheck(address: TaskAddress, apply: Boolean) = error("Unexpected write")
        override suspend fun retry(address: TaskAddress, input: CoreTaskRetry) = error("Unexpected write")
        override suspend fun blockers(address: TaskAddress) = error("Unexpected blocker read")
        override suspend fun addBlocker(address: TaskAddress, blocker: CoreTaskBlocker) = error("Unexpected write")
        override suspend fun satisfyBlocker(address: TaskAddress, blockerId: TodoBlockerID) = error("Unexpected write")
        override suspend fun removeBlocker(address: TaskAddress, blockerId: TodoBlockerID) = error("Unexpected write")
    }

    private abstract class UnsupportedPersonalTodos : PersonalTodosApi {
        override suspend fun create(manager: TaskManagerID, input: PersonalTodoCreate) = error("Unexpected write")
        override suspend fun patch(manager: TaskManagerID, id: TodoID, input: PersonalTodoPatch) = error("Unexpected write")
        override suspend fun delete(manager: TaskManagerID, id: TodoID) = error("Unexpected write")
        override suspend fun markSomeday(manager: TaskManagerID, id: TodoID, until: String?) = error("Unexpected write")
        override suspend fun clearSomeday(manager: TaskManagerID, id: TodoID) = error("Unexpected write")
        override suspend fun restore(manager: TaskManagerID, id: TodoID) = error("Unexpected write")
        override suspend fun delegate(manager: TaskManagerID, id: TodoID) = error("Unexpected write")
        override suspend fun handoffOffers(manager: TaskManagerID, id: TodoID, allConversations: Boolean) = error("Unexpected read")
        override suspend fun handoff(manager: TaskManagerID, id: TodoID, input: PersonalTodoHandoffInput) = error("Unexpected write")
    }
}
