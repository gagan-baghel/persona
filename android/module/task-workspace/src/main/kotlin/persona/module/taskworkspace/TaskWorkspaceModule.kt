package persona.module.taskworkspace

import androidx.compose.runtime.getValue
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.navigation3.runtime.EntryProviderScope
import androidx.navigation3.runtime.NavKey
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.StateFlow
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.moduleapi.ModuleHub
import persona.core.moduleapi.ModuleNavContext
import persona.core.moduleapi.ModuleRegistry
import persona.core.moduleapi.ModuleServices
import persona.core.moduleapi.PersonaModule
import persona.core.navigation.CoreTaskDetailRoute
import persona.core.navigation.TaskWorkspaceRoute

/**
 * Optional Task Workspace module (`module.task-workspace`, Refs #19908):
 * multi-dimensional board filtering, direction reorganization, parent/child hierarchy,
 * split/merge orchestration, batch decision queue, write-scope conflicts, and merge train view.
 */
object TaskWorkspaceModule : PersonaModule {
    override val id = "task-workspace"
    override val feature = ModuleRegistry.moduleFeature(id)
    override val places = setOf(TaskWorkspaceRoute::class)

    override fun services(hub: ModuleHub): ModuleServices = TaskWorkspaceServices(
        features = hub.features,
        api = object : TaskWorkspaceApi {
            private fun live(): TaskWorkspaceApi {
                if (!hub.isCurrent()) throw CancellationException("Pairing changed")
                val address = hub.address() ?: throw HubFailure(HubError.NoNetwork)
                return HttpTaskWorkspaceApi(address, hub.token, hub.http, hub::isCurrent)
            }

            override suspend fun getBoard(query: WorkspaceBoardQuery, manager: String?) =
                live().getBoard(query, manager)

            override suspend fun getHistory(query: WorkspaceHistoryQuery, manager: String?) =
                live().getHistory(query, manager)

            override suspend fun getDirections(manager: String?) =
                live().getDirections(manager)

            override suspend fun getWorkspaceProfile(manager: String?) =
                live().getWorkspaceProfile(manager)

            override suspend fun getRepositories(manager: String?) =
                live().getRepositories(manager)

            override suspend fun getOpenTasks(limit: Int, manager: String?) =
                live().getOpenTasks(limit, manager)

            override suspend fun reorganize(request: WorkspaceReorganizeRequest, manager: String?) =
                live().reorganize(request, manager)

            override suspend fun getHierarchy(taskId: String, manager: String?) =
                live().getHierarchy(taskId, manager)

            override suspend fun setParent(taskId: String, partOf: String, manager: String?) =
                live().setParent(taskId, partOf, manager)

            override suspend fun detachParent(taskId: String, manager: String?) =
                live().detachParent(taskId, manager)

            override suspend fun splitTask(taskId: String, request: WorkspaceSplitRequest, manager: String?) =
                live().splitTask(taskId, request, manager)

            override suspend fun mergeTasks(targetId: String, request: WorkspaceMergeRequest, manager: String?) =
                live().mergeTasks(targetId, request, manager)

            override suspend fun getDecisionGroups(manager: String?) =
                live().getDecisionGroups(manager)

            override suspend fun submitDecisionBatch(batch: WorkspaceDecisionBatch, manager: String?) =
                live().submitDecisionBatch(batch, manager)

            override suspend fun getWriteConflicts(taskId: String?, manager: String?) =
                live().getWriteConflicts(taskId, manager)

            override suspend fun getMergeTrain(manager: String?) =
                live().getMergeTrain(manager)
        },
    )

    override fun navEntries(entries: EntryProviderScope<NavKey>, context: ModuleNavContext) {
        val services = context.services as? TaskWorkspaceServices
        if (services == null) {
            entries.entry<TaskWorkspaceRoute> {
                context.unavailable(stringResource(R.string.task_workspace_demo_unavailable))
            }
            return
        }
        entries.entry<TaskWorkspaceRoute> { route ->
            val features by services.features.collectAsStateWithLifecycle()
            val choice by AssistantManagerChoice.current.collectAsStateWithLifecycle()
            val active = ModuleRegistry.isActive(this@TaskWorkspaceModule, features)
            val effectiveManagerHeader = resolveManagerHeader(route.manager, choice)
            val detailManager = route.manager?.trim()?.takeIf { it.isNotEmpty() }
                ?: choice.manager?.trim()?.takeIf { it.isNotEmpty() }
                ?: choice.defaultId
            TaskWorkspaceScreen(
                api = services.api,
                active = active,
                manager = effectiveManagerHeader,
                initialDirectionId = route.directionId,
                onBack = context.navigator::back,
                onOpenTask = { taskId ->
                    context.navigator.navigate(CoreTaskDetailRoute(detailManager, taskId))
                },
            )
        }
    }

    override fun debugPages(): Map<String, NavKey> = mapOf(
        "task-workspace" to TaskWorkspaceRoute(),
    )
}

internal fun resolveManagerHeader(explicit: String?, choice: AssistantManagerChoice.Choice): String? {
    val clean = explicit?.trim()?.takeIf { it.isNotEmpty() }
    if (clean != null) return clean.takeIf { it != choice.defaultId }
    return choice.manager?.takeIf { it.isNotBlank() && it != choice.defaultId }
}

internal class TaskWorkspaceServices(
    val features: StateFlow<Set<String>>,
    val api: TaskWorkspaceApi,
) : ModuleServices
