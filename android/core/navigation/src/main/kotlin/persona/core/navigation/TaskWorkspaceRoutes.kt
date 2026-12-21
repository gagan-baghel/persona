package persona.core.navigation

import androidx.navigation3.runtime.NavKey
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/**
 * Task Workspace board, batch decision queue, and governance cockpit (`module.task-workspace`, Refs #19908).
 * Registered by `:module:task-workspace` when active.
 */
@Serializable
@SerialName("persona.core.navigation.TaskWorkspaceRoute")
data class TaskWorkspaceRoute(
    val manager: String? = null,
    val directionId: String? = null,
) : NavKey
