package persona.core.domain.tasks

import kotlinx.coroutines.flow.StateFlow
import persona.core.contracts.Todo
import persona.core.contracts.TodoCausalTraceResponse
import persona.core.contracts.TodoDue
import persona.core.contracts.TodoImageUpload

/**
 * Private to-do image reads (`GET /api/v1/todos/{id}/images/{image}`) and atomic image-bearing to-do creation
 * (`POST /api/v1/todos` with `images`, #11084): [TasksStore] on the paired hub, a fake in tests.
 */
interface TodoImagesSource {
    /** Hub capability flags (`todo_images` announces image upload support); null when unknown. */
    val todoImageFeatures: StateFlow<Set<String>>? get() = null

    /** True when the active hub currently advertises `todo_images`. */
    val todoImagesSupported: Boolean get() = false

    /** Reads one private to-do image's raw bytes under the to-do's owning [manager]. */
    suspend fun todoImageBytes(todoId: String, imageId: String, manager: String? = null): ByteArray

    /** Creates a new to-do with optional [images] and idempotency [operationId] (`X-Persona-Op-Id`). */
    suspend fun createTodoWithImages(
        title: String,
        notes: String = "",
        due: TodoDue? = null,
        images: List<TodoImageUpload> = emptyList(),
        operationId: String? = null,
    ): Todo
}

/**
 * Read-only on-demand causal audit trace (`GET /api/v1/todos/{id}/trace`, #16433):
 * [TasksStore] on the paired hub, a fake in tests.
 */
interface TodoCausalTraceSource {
    /**
     * Fetches the causal trace for [todoId] under [manager].
     * Returns null when the hub does not expose `/trace` (older hub 404) or `todos_v2` is disabled (409).
     */
    suspend fun causalTrace(todoId: String, manager: String? = null): TodoCausalTraceResponse?
}
