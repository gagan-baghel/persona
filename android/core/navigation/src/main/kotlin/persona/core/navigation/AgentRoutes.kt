package persona.core.navigation

import androidx.navigation3.runtime.NavKey
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/**
 * The new agent page, optionally prefilled: [machineId] and [cwd] are picked when that machine is online (both can
 * still be changed), [prompt] is the first message to start from (the knowledge base's "Open Agent"), [context] a block
 * that goes before it (a forwarded message, #3901), shown over it as a card.
 */
@Serializable @SerialName("persona.core.navigation.NewAgentRoute") data class NewAgentRoute(
    val machineId: String? = null,
    val cwd: String? = null,
    val prompt: String? = null,
    val context: String? = null,
) : NavKey

/** Compare runs (`/compare/<id>`, #8916): 2–4 worktree runs of one New Agent task side by side. */
@Serializable @SerialName("persona.core.navigation.CompareRunsRoute") data class CompareRunsRoute(
    val groupId: String,
) : NavKey
