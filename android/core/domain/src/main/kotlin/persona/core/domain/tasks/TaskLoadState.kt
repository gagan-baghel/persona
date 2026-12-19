package persona.core.domain.tasks

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.updateAndGet

sealed interface TaskLoadState<out T> {
    val value: T?

    data object Idle : TaskLoadState<Nothing> {
        override val value: Nothing? = null
    }

    /** Each request owns a distinct loading state, even when reloading the same value. */
    class Loading<T>(override val value: T?) : TaskLoadState<T>
    data class Loaded<T>(override val value: T) : TaskLoadState<T>
    data class Failed<T>(val error: Exception, override val value: T?) : TaskLoadState<T>
}

data class TaskRead<K, T>(val key: K?, val load: TaskLoadState<T>) {
    val value: T? get() = load.value
}

/** A newer read, selection change or clear supersedes any response still in flight. */
internal class TaskReadSlot<K : Any, T : Any> {
    private val current = MutableStateFlow(TaskRead<K, T>(null, TaskLoadState.Idle))
    val state = current.asStateFlow()

    suspend fun read(
        key: K,
        onlyFrom: TaskRead<K, T>? = null,
        discardOn: (Exception) -> Boolean = { false },
        fetch: suspend (previous: T?) -> T,
    ) {
        val request = if (onlyFrom == null) {
            current.updateAndGet { snapshot -> loading(key, snapshot) }
        } else {
            loading(key, onlyFrom).also { if (!current.compareAndSet(onlyFrom, it)) return }
        }
        val previous = request.value
        try {
            val result = fetch(previous)
            currentCoroutineContext().ensureActive()
            current.compareAndSet(request, TaskRead(key, TaskLoadState.Loaded(result)))
        } catch (e: CancellationException) {
            val restored = previous?.let { TaskLoadState.Loaded(it) } ?: TaskLoadState.Idle
            current.compareAndSet(request, TaskRead(key, restored))
            throw e
        } catch (e: Exception) {
            val retained = previous.takeUnless { discardOn(e) }
            current.compareAndSet(request, TaskRead(key, TaskLoadState.Failed(e, retained)))
        }
    }

    fun clear() {
        current.value = TaskRead(null, TaskLoadState.Idle)
    }

    private fun loading(key: K, snapshot: TaskRead<K, T>): TaskRead<K, T> =
        TaskRead(key, TaskLoadState.Loading(snapshot.value.takeIf { snapshot.key == key }))
}
