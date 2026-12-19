package persona.core.domain.tasks

import persona.core.contracts.api.PersonalTodoCalendar
import persona.core.contracts.api.PersonalTodoCalendarQuery
import persona.core.contracts.api.PersonalTodoItem
import persona.core.contracts.api.PersonalTodoPage
import persona.core.contracts.api.PersonalTodosApi
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TodoID

/** Checklist and calendar state for one assistant. The page retains the manager's due buckets with the rows. */
class PersonalTodosStore(val manager: TaskManagerID, private val api: PersonalTodosApi) {
    private val listSlot = TaskReadSlot<Unit, PersonalTodoPage>()
    private val detailSlot = TaskReadSlot<TodoID, PersonalTodoItem>()
    private val calendarSlot = TaskReadSlot<PersonalTodoCalendarQuery, PersonalTodoCalendar>()
    val list = listSlot.state
    val detail = detailSlot.state
    val calendar = calendarSlot.state

    suspend fun refresh() {
        listSlot.read(Unit) { api.list(manager) }
    }

    suspend fun openDetail(id: TodoID) {
        detailSlot.read(id) { api.detail(manager, id) }
    }

    suspend fun loadCalendar(query: PersonalTodoCalendarQuery) {
        calendarSlot.read(query) { api.calendar(manager, query) }
    }

    fun closeDetail() = detailSlot.clear()

    fun reset() {
        listSlot.clear()
        closeDetail()
        calendarSlot.clear()
    }
}
