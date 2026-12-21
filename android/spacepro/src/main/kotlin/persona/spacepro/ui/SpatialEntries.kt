package persona.spacepro.ui

import persona.core.contracts.SESSION_REVIEW_FEATURE
import persona.core.contracts.Session
import persona.spacepro.R
import persona.spacepro.state.AgentQuickFilter
import persona.spacepro.state.HubWebDestination
import persona.spacepro.state.SpatialUiState

/** Native PICO menus are opt-in per surface. A new route, filter or Hub capability adds no control by itself. */
internal object SpatialEntries {
    val workbenches = listOf(
        HubWebDestination.Inbox, HubWebDestination.Todos, HubWebDestination.Knowledge,
        HubWebDestination.TokenUsage, HubWebDestination.Machines, HubWebDestination.Extensions,
    )
    val agentFilters = AgentQuickFilter.entries.filter { it.shownByDefault }

    val reviewPrompts = listOf(R.string.spacepro_quick_chip_summarize_diff, R.string.spacepro_quick_chip_run_tests)
}

internal enum class AgentTool { RemoteScreen, PopOut, Review }

/** Stop, Back and answering a pending request always belong to the window itself. */
internal enum class AgentToolbar(vararg tools: AgentTool) {
    Row(AgentTool.PopOut, AgentTool.RemoteScreen),
    Inspector(AgentTool.Review, AgentTool.RemoteScreen, AgentTool.PopOut),
    Detached(AgentTool.RemoteScreen, AgentTool.Review);

    private val allowed = tools.toSet()
    val popOut get() = AgentTool.PopOut in allowed

    val remoteScreen get() = AgentTool.RemoteScreen in allowed

    fun canReview(state: SpatialUiState, session: Session) =
        AgentTool.Review in allowed &&
            !session.assistant &&
            !persona.spacepro.state.SpatialSwarmBoardModel.isReadOnlySwarmStub(session) &&
            SESSION_REVIEW_FEATURE in state.hubFeatures
}
