package persona.core.contracts.api

/**
 * The `context` field of `GET /api/v1/inbox/{id}` and the optional `mail_body_truncated` beside it (#15995).
 * [mailBodyTruncated] stays the raw wire tri-state: `true` clipped, `false` whole, null absent or not a JSON boolean;
 * the data layer maps it once to the closed `StoredMailClipping` enum before any page sees it.
 */
data class InboxItemContext(
    val text: String,
    val mailBodyTruncated: Boolean? = null,
)

/**
 * Active task summary returned by `GET /api/v1/tasks?filter=active` for Inbox link / rebind pickers.
 */
data class InboxTaskCandidate(
    val id: String,
    val title: String,
    val phase: String = "",
)

/** Request body for `POST /api/v1/tasks/{taskId}/inbox-items`. */
data class InboxTaskLinkRequest(
    val itemId: String,
    val version: String? = null,
    val markDone: Boolean = false,
    val forwardOnce: Boolean = false,
)

/** Request body for `POST /api/v1/tasks/{taskId}/inbox-entity-binding`. */
data class InboxEntityBindingRequest(
    val externalRef: ExternalRef,
    val label: String? = null,
    val detail: String? = null,
)

/** Request body for `POST /api/v1/tasks/from-inbox`. */
data class InboxCreateTaskRequest(
    val itemId: String,
    val version: String? = null,
    val title: String,
    val notes: String? = null,
    val directionId: String? = null,
    val partOf: String? = null,
    val markDone: Boolean = false,
    val bindEntity: ExternalRef? = null,
)

/** Created task summary returned by `POST /api/v1/tasks/from-inbox`. */
data class InboxCreatedTask(
    val id: String,
    val title: String,
)

/** Request body for `POST /api/v1/inbox/todo`. */
data class InboxPersonalTodoRequest(
    val itemId: String,
    val version: String? = null,
    val title: String? = null,
    val dueAt: String? = null,
    val dueDate: String? = null,
    val section: String? = null,
)

/** Created personal to-do summary returned by `POST /api/v1/inbox/todo`. */
data class InboxPersonalTodoCreated(
    val todoId: String,
    val title: String,
)

/** Additional inbox reads and explicit collection, bound to one pairing. */
interface InboxActionsTransport {
    suspend fun collectNow()
    suspend fun context(itemId: String): InboxItemContext

    /**
     * Asks the hub to draft a reply in the user's voice (`POST /api/v1/inbox/{id}/draft`). [instruction] may be
     * empty; the text comes back for the user to edit and is never sent by this call.
     */
    suspend fun draft(itemId: String, instruction: String): String =
        throw UnsupportedOperationException("Reply drafting unavailable")

    /** Lists active tasks for the target manager (`GET /api/v1/tasks?filter=active&limit={limit}`). */
    suspend fun listActiveTasks(manager: String? = null, limit: Int = 100): List<InboxTaskCandidate> =
        throw UnsupportedOperationException("Task inbox governance unavailable")

    /** Links an inbox item to an existing task (`POST /api/v1/tasks/{taskId}/inbox-items`). */
    suspend fun linkInboxItemToTask(taskId: String, request: InboxTaskLinkRequest, manager: String? = null): Unit =
        throw UnsupportedOperationException("Task inbox governance unavailable")

    /** Binds an external entity to an existing task (`POST /api/v1/tasks/{taskId}/inbox-entity-binding`). */
    suspend fun bindInboxEntityToTask(taskId: String, request: InboxEntityBindingRequest, manager: String? = null): Unit =
        throw UnsupportedOperationException("Task inbox governance unavailable")

    /** Creates a new task linked to an inbox item (`POST /api/v1/tasks/from-inbox`). */
    suspend fun createTaskFromInbox(request: InboxCreateTaskRequest, manager: String? = null): InboxCreatedTask =
        throw UnsupportedOperationException("Task inbox governance unavailable")

    /** Creates a personal to-do from an open inbox item (`POST /api/v1/inbox/todo`); null if the server skipped it. */
    suspend fun createPersonalTodoFromInbox(
        request: InboxPersonalTodoRequest,
        manager: String? = null,
    ): InboxPersonalTodoCreated? =
        throw UnsupportedOperationException("Personal to-do creation unavailable")

    /** Reads active custom sections for Personal To-dos (`GET /api/v1/modules/personal-todos/items`); empty when unsupported. */
    suspend fun listPersonalTodoSections(manager: String? = null): List<String> = emptyList()

    /** Confirms a suggested task link (`POST /api/v1/tasks/{taskId}/inbox-items/{inboxId}/confirm`). */
    suspend fun confirmInboxTaskLink(taskId: String, inboxId: String, manager: String? = null): Unit =
        throw UnsupportedOperationException("Task inbox governance unavailable")

    /** Removes or dismisses an inbox-to-task link (`DELETE /api/v1/tasks/{taskId}/inbox-items/{inboxId}`). */
    suspend fun unlinkInboxTaskLink(taskId: String, inboxId: String, manager: String? = null): Unit =
        throw UnsupportedOperationException("Task inbox governance unavailable")

    /** Rebinds an inbox-to-task link to [toTaskId] (`POST /api/v1/tasks/{taskId}/inbox-items/{inboxId}/rebind`). */
    suspend fun rebindInboxTaskLink(taskId: String, inboxId: String, toTaskId: String, manager: String? = null): Unit =
        throw UnsupportedOperationException("Task inbox governance unavailable")

    /** Stops following an entity binding (`DELETE /api/v1/assistant/external-source-bindings/{bindingId}`). */
    suspend fun deleteExternalBinding(bindingId: String, manager: String? = null): Unit =
        throw UnsupportedOperationException("External source bindings unavailable")

    /** Probes the authenticated token role via `GET /api/v1/auth/tokens` (e.g. `"full"`); null when unknown or restricted. */
    suspend fun viewerRole(): String? = null
}
