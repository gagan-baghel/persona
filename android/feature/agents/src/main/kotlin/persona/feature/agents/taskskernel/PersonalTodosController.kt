package persona.feature.agents.taskskernel

import java.time.LocalDate
import java.util.Locale
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import persona.core.contracts.api.PersonalTodoCreate
import persona.core.contracts.api.PersonalTodoHandoffInput
import persona.core.contracts.api.PersonalTodoHandoffOffers
import persona.core.contracts.api.PersonalTodoHandoffReceipt
import persona.core.contracts.api.PersonalTodoItem
import persona.core.contracts.api.PersonalTodoPatch
import persona.core.contracts.api.PersonalTodoPlan
import persona.core.contracts.api.PersonalTodoStep
import persona.core.contracts.api.PersonalTodosApi
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TodoID
import persona.core.domain.tasks.CalendarMode
import persona.core.domain.tasks.PersonalTodosStore

/**
 * UI action controller wrapping [PersonalTodosStore] and [PersonalTodosApi] for a single assistant.
 * Strictly isolated from legacy `TasksStore` and from `CoreTasksStore`.
 */
class PersonalTodosController(
    val manager: TaskManagerID,
    val api: PersonalTodosApi,
    val store: PersonalTodosStore = PersonalTodosStore(manager, api),
    var canDelegateToCore: Boolean = false,
) {
    private val mutableBusy = MutableStateFlow(false)
    val busy = mutableBusy.asStateFlow()

    suspend fun refreshList() {
        store.refresh()
    }

    suspend fun openDetail(id: TodoID) {
        store.openDetail(id)
    }

    suspend fun loadCalendar(mode: CalendarMode, anchor: LocalDate, showDone: Boolean, locale: Locale = Locale.getDefault()) {
        store.loadCalendar(TasksKernelFormat.calendarQuery(mode, anchor, showDone, locale))
    }

    suspend fun create(input: PersonalTodoCreate): Result<PersonalTodoItem> = runWrite {
        val created = api.create(manager, input)
        store.refresh()
        created
    }

    suspend fun patch(id: TodoID, input: PersonalTodoPatch): Result<PersonalTodoItem> = runWrite {
        val updated = api.patch(manager, id, input)
        refreshItem(id)
        updated
    }

    suspend fun toggleDone(item: PersonalTodoItem): Result<PersonalTodoItem> {
        if (item.scheduleOnly) return Result.failure(IllegalStateException("Schedule-only item"))
        return patch(item.id, PersonalTodoPatch(done = item.doneAt == null))
    }

    suspend fun toggleStep(item: PersonalTodoItem, step: PersonalTodoStep): Result<PersonalTodoItem> {
        if (item.scheduleOnly) return Result.failure(IllegalStateException("Schedule-only item"))
        val updated = item.checklist.map { existing ->
            if (existing.id == step.id) existing.copy(done = !existing.done) else existing
        }
        return patch(item.id, PersonalTodoPatch(plan = PersonalTodoPlan(checklist = updated)))
    }

    suspend fun setSomeday(id: TodoID, someday: Boolean, until: String? = null): Result<PersonalTodoItem> = runWrite {
        val updated = if (someday) api.markSomeday(manager, id, until) else api.clearSomeday(manager, id)
        refreshItem(id)
        updated
    }

    suspend fun restore(id: TodoID): Result<PersonalTodoItem> = runWrite {
        val updated = api.restore(manager, id)
        refreshItem(id)
        updated
    }

    suspend fun delete(id: TodoID): Result<Unit> = runWrite {
        api.delete(manager, id)
        store.closeDetail()
        store.refresh()
    }

    suspend fun delegateToCore(id: TodoID): Result<TaskAddress> = runWrite {
        check(canDelegateToCore) { "Core Tasks unavailable for delegation" }
        val address = api.delegate(manager, id)
        refreshItem(id)
        address
    }

    suspend fun loadHandoffOffers(id: TodoID, allConversations: Boolean = false): Result<PersonalTodoHandoffOffers> =
        try {
            Result.success(api.handoffOffers(manager, id, allConversations))
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            Result.failure(error)
        }

    suspend fun handoff(id: TodoID, input: PersonalTodoHandoffInput): Result<PersonalTodoHandoffReceipt> = runWrite {
        val receipt = api.handoff(manager, id, input)
        refreshItem(id)
        receipt
    }

    private suspend fun refreshItem(id: TodoID) {
        if (store.detail.value.key == id) {
            store.openDetail(id)
        }
        store.refresh()
    }

    private suspend fun <T> runWrite(block: suspend () -> T): Result<T> {
        mutableBusy.value = true
        return try {
            Result.success(block())
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            Result.failure(error)
        } finally {
            mutableBusy.value = false
        }
    }
}
