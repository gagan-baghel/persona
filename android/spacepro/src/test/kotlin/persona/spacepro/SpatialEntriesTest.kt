package persona.spacepro

import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.SESSION_REVIEW_FEATURE
import persona.core.contracts.Session
import persona.spacepro.state.AgentQuickFilter
import persona.spacepro.state.HubWebDestination
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.WorkspaceMode
import persona.spacepro.ui.AgentToolbar
import persona.spacepro.ui.QuickSwitchTarget
import persona.spacepro.ui.SpatialEntries
import persona.spacepro.ui.SpatialQuickSwitcherModel

class SpatialEntriesTest {
    @Test fun declaredDestinationsDoNotAutomaticallyJoinTheSidebarOrSwitcher() {
        val state = SpatialUiState(workspaceMode = WorkspaceMode.Demo)
        assertFalse(SpatialUiState().quickSwitcherAvailable)
        assertTrue(state.quickSwitcherAvailable)
        val expected = listOf(
            HubWebDestination.Inbox, HubWebDestination.Todos, HubWebDestination.Knowledge,
            HubWebDestination.TokenUsage, HubWebDestination.Machines, HubWebDestination.Extensions,
        )
        assertEquals(expected, SpatialEntries.workbenches)
        val results = SpatialQuickSwitcherModel.buildEntries(state)
        assertEquals(expected.sortedBy { it.name }, results.map { (it.target as QuickSwitchTarget.Workbench).destination })
        assertEquals(listOf(AgentQuickFilter.All, AgentQuickFilter.NeedsYou, AgentQuickFilter.Working), SpatialEntries.agentFilters)
    }

    @Test fun agentToolsRequireBothAHostAndTheMatchingCapability() {
        val agent = Session(machineId = "m", sessionId = "a")
        val state = SpatialUiState(hubFeatures = setOf(SESSION_REVIEW_FEATURE, "future-tool"))
        for (toolbar in listOf(AgentToolbar.Row, AgentToolbar.Inspector, AgentToolbar.Detached)) {
            assertEquals(toolbar != AgentToolbar.Detached, toolbar.popOut)
            assertTrue(toolbar.remoteScreen)
            assertFalse(toolbar.canReview(state.copy(hubFeatures = setOf("future-tool")), agent))
            assertFalse(toolbar.canReview(state, agent.copy(assistant = true)))
            assertEquals(toolbar != AgentToolbar.Row, toolbar.canReview(state, agent))
        }
    }

    @Test fun reviewPromptsKeepTheirOrder() {
        val expected = listOf(R.string.spacepro_quick_chip_summarize_diff, R.string.spacepro_quick_chip_run_tests)
        assertEquals(expected, SpatialEntries.reviewPrompts)
    }
}
