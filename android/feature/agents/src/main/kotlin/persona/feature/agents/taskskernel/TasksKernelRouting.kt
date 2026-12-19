package persona.feature.agents.taskskernel

import androidx.navigation3.runtime.NavKey
import persona.core.contracts.Todo
import persona.core.contracts.api.CoreTasksAccess
import persona.core.contracts.api.CurrentAssistant
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.PersonalTodosModule
import persona.core.contracts.api.canSearchCoreTasks
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskManagerID
import persona.core.navigation.CoreTaskDetailRoute
import persona.core.navigation.CoreTasksRoute
import persona.core.navigation.PersonalTodoDetailRoute
import persona.core.navigation.PersonalTodosRoute

/**
 * Top-level navigation mode resolved strictly from target manager capabilities.
 * Core Tasks is the unconditional default; there is no Labs switch or legacy `TodosScreen` fallback.
 */
enum class TasksKernelMode {
    /** Target manager capability is not yet loaded or unknown: read-only checking state, zero blind writes. */
    CapabilityUnknown,
    /** Target manager is online and omits `tasks_contracts_v1` (or transport unavailable): show read-only upgrade notice. */
    UpgradeRequired,
    /** Target manager is offline: show read-only offline notice, zero writes. */
    AssistantOffline,
    /** Target manager supports `tasks_contracts_v1` and `module.personal-todos` is off: single-home Core Tasks only. */
    CoreTasksOnly,
    /** Target manager supports `tasks_contracts_v1` and `module.personal-todos` is on: Core Tasks + Personal To-dos. */
    DualViews,
}

/** Resolved navigation and capability snapshot for the current assistant. */
data class TasksKernelRouteState(
    val mode: TasksKernelMode,
    val managerId: TaskManagerID,
    val coreAccess: CoreTasksAccess,
    val canSearchCore: Boolean,
    val personalTodosAvailable: Boolean,
    val managerKnown: Boolean,
) {
    /** Whether Core Tasks list and details can be read from the manager. */
    val coreTasksActive: Boolean
        get() = mode == TasksKernelMode.CoreTasksOnly || mode == TasksKernelMode.DualViews

    /** Strict write gate: never permit blind writes when manager capability is unknown, offline, or read-only. */
    val canWriteCore: Boolean
        get() = managerKnown && coreAccess.canWrite

    /** Strict read gate for Core Tasks. */
    val canReadCore: Boolean
        get() = managerKnown && coreAccess.canRead

    /** Primary list route for the Tasks surface. */
    val primaryListRoute: NavKey
        get() = CoreTasksRoute

    /**
     * Resolves which detail route opens for a bare to-do [id] (e.g. from deep links, Overview, or chat cards).
     * While Personal To-dos is off, every to-do routes single-home to Core Tasks.
     */
    fun detailRouteForTodo(id: String, knownTodo: Todo? = null): NavKey {
        if (personalTodosAvailable && knownTodo != null && isPersonalOnlyLegacyTodo(knownTodo)) {
            return PersonalTodoDetailRoute(managerId.raw, id)
        }
        return CoreTaskDetailRoute(managerId.raw, id)
    }

    /** Resolves which list route opens when Personal To-dos is requested (collapses to Core Tasks when off). */
    fun personalListRoute(): NavKey =
        if (personalTodosAvailable) PersonalTodosRoute else CoreTasksRoute
}

/**
 * Checks whether [manager] currently serves `module.personal-todos`.
 * When `module_features` is present on the manager entry, it is authoritative (even when `personal-todos` is absent).
 * Only when an older manager omits `module_features` entirely and is the default assistant does hub [hubFeatures] apply.
 */
fun hasPersonalTodosModule(
    manager: HubManager?,
    isDefaultAssistant: Boolean,
    hubFeatures: Set<String>,
): Boolean {
    if (manager == null || !manager.online) return false
    val flags = manager.moduleFeatures
    if (flags != null) {
        return PersonalTodosModule.FEATURE in flags
    }
    return isDefaultAssistant && PersonalTodosModule.FEATURE in hubFeatures
}

/**
 * Resolves the Tasks Kernel navigation and write capability state for [current].
 *
 * Rules:
 * - No Labs `tasks_kernel` toggle gating and no fallback to legacy `TodosScreen`.
 * - Missing transport (`!hasCoreApi`): [TasksKernelMode.UpgradeRequired], read-only.
 * - Unknown target manager (`roster == null` or target entry absent): [TasksKernelMode.CapabilityUnknown],
 *   `canWriteCore = false`, strictly forbids blind writes.
 * - Target manager offline: [TasksKernelMode.AssistantOffline], zero writes.
 * - Target manager online without `tasks_contracts_v1`: [TasksKernelMode.UpgradeRequired], read-only notice.
 * - Target manager online with `tasks_contracts_v1 == true`:
 *   - `canWriteCore` requires explicit `tasks_write_routes_v1 == true`.
 *   - `module.personal-todos` active + Personal API present -> [TasksKernelMode.DualViews].
 *   - Otherwise -> [TasksKernelMode.CoreTasksOnly] (hides Personal To-dos placeholder, single-home to Core Tasks).
 */
fun resolveTasksKernelRouting(
    current: CurrentAssistant,
    hubFeatures: Set<String>,
    hasCoreApi: Boolean,
    hasPersonalApi: Boolean,
    targetManagerId: String? = null,
): TasksKernelRouteState {
    val targetId = targetManagerId?.takeIf(String::isNotBlank)
        ?: current.id.ifBlank { ManagerRoster.ASSISTANT_MANAGER }
    val managerId = TaskManagerID(targetId)
    if (!hasCoreApi) {
        return TasksKernelRouteState(
            mode = TasksKernelMode.UpgradeRequired,
            managerId = managerId,
            coreAccess = CoreTasksAccess.Unavailable,
            canSearchCore = false,
            personalTodosAvailable = false,
            managerKnown = false,
        )
    }
    val entry = current.roster?.manager(targetId)
        ?: return TasksKernelRouteState(
            mode = TasksKernelMode.CapabilityUnknown,
            managerId = managerId,
            coreAccess = CoreTasksAccess.Unavailable,
            canSearchCore = false,
            personalTodosAvailable = false,
            managerKnown = false,
        )
    if (!entry.online) {
        return TasksKernelRouteState(
            mode = TasksKernelMode.AssistantOffline,
            managerId = managerId,
            coreAccess = CoreTasksAccess.Offline,
            canSearchCore = false,
            personalTodosAvailable = false,
            managerKnown = true,
        )
    }
    if (entry.tasksContractsV1 != true) {
        return TasksKernelRouteState(
            mode = TasksKernelMode.UpgradeRequired,
            managerId = managerId,
            coreAccess = CoreTasksAccess.Unavailable,
            canSearchCore = false,
            personalTodosAvailable = false,
            managerKnown = true,
        )
    }
    val access = if (entry.tasksWriteRoutesV1 == true) CoreTasksAccess.ReadWrite else CoreTasksAccess.ReadOnly
    val isDefault = current.roster?.defaultManagerId == targetId || entry.isDefault
    val personalOn = hasPersonalApi && hasPersonalTodosModule(entry, isDefault, hubFeatures)
    val mode = if (personalOn) TasksKernelMode.DualViews else TasksKernelMode.CoreTasksOnly
    return TasksKernelRouteState(
        mode = mode,
        managerId = managerId,
        coreAccess = access,
        canSearchCore = entry.canSearchCoreTasks,
        personalTodosAvailable = personalOn,
        managerKnown = true,
    )
}

/**
 * Whether a cached legacy [Todo] is strictly a personal reminder with no Agent, plan, supervision,
 * structured wait, or task dependency (`after` / `prerequisites` / `item_type = "task"`).
 */
internal fun isPersonalOnlyLegacyTodo(todo: Todo): Boolean =
    todo.itemType != "task" &&
        todo.agents.isEmpty() &&
        todo.planId.isNullOrBlank() &&
        todo.supervision == null &&
        todo.startError.isNullOrBlank() &&
        todo.delivery == null &&
        todo.check == null &&
        todo.wait == null &&
        todo.after.isEmpty() &&
        todo.prerequisiteBlockers.isNullOrEmpty() &&
        todo.prerequisites.isNullOrEmpty() &&
        todo.origin != "agent" &&
        todo.origin != "plan"

/** Helper to construct a [persona.core.contracts.api.TaskAddress] from route strings. */
internal fun taskAddressOf(manager: String, taskId: String) =
    persona.core.contracts.api.TaskAddress(TaskManagerID(manager), TaskID(taskId))
