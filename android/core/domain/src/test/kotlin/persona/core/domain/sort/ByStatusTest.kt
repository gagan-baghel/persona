package persona.core.domain.sort

import persona.core.contracts.AgentState
import persona.core.contracts.CoreText
import persona.core.contracts.JsonCodec
import persona.core.contracts.Machine
import persona.core.contracts.Session
import org.junit.Assert.*
import org.junit.Test

/** By Status from the manager's view (#15397): five phase sections in rank order, and Idle folded until it is opened. */
class ByStatusTest {
    private val machines = listOf(Machine("m", online = true))
    private val byStatus = AgentListSettings(grouping = AgentGrouping.State)

    private fun row(id: String, state: String, background: Boolean = false) = AgentSession(Session(machineId = "m", sessionId = id,
        state = state, title = id, updatedAt = "2026-01-01T00:00:00Z", backgroundWaiting = background,
        backgroundWorking = true.takeIf { background }))

    @Test fun aSessionReadsTheHubsBackgroundWaiting() {
        assertTrue(JsonCodec.decodeFromString(Session.serializer(),
            """{"machine_id":"m","session_id":"s","state":"working","background_waiting":true}""").backgroundWaiting)
        // Older hubs send nothing.
        assertFalse(JsonCodec.decodeFromString(Session.serializer(), """{"machine_id":"m","session_id":"s"}""").backgroundWaiting)
    }

    @Test fun waitingInTheBackgroundIsWorkingAfterTheTurns() {
        val busy = row("busy", "working")
        val sleeping = row("sleeping", "working", background = true)
        val seen = row("seen", "idle")
        assertTrue(sleeping.waitsInBackground)
        assertFalse(busy.waitsInBackground)
        // Only a working agent waits in the background.
        assertFalse(row("stale", "idle", background = true).waitsInBackground)
        assertEquals(listOf(30, 32, 40), listOf(busy, sleeping, seen).map { it.view.rank })
        val list = buildAgentList(listOf(seen, sleeping, busy), machines, settings = byStatus)
        assertEquals(listOf("state/working", "state/idle"), list.groups.map { it.id })
        assertEquals(CoreText.Key.StateWorking, list.groups[0].title.key)
        assertEquals(listOf("m/busy", "m/sleeping"), list.groups[0].rows.map { it.id })
        assertEquals(CoreText.Key.StateBackgroundWaiting, sleeping.reasonWord?.key)
    }

    @Test fun seenStartsFoldedAndOpensFromItsHeader() {
        val rows = listOf(row("seen", "idle"))
        fun seen(settings: AgentListSettings) = buildAgentList(rows, machines, settings = settings).groups.single()
        // Folded with no "N more idle" row: its header is its one fold, and it still counts its rows.
        val folded = seen(byStatus)
        assertTrue(folded.folded)
        assertTrue(folded.visibleRows.isEmpty())
        assertEquals(1, folded.rows.size)
        assertEquals(listOf("m/seen"), seen(byStatus.copy(folded = setOf(StateSeenOpened))).visibleRows.map { it.id })
        // "Collapse all" folds it again; a search opens it.
        assertTrue(seen(byStatus.copy(folded = setOf(StateSeenGroup, StateSeenOpened))).folded)
        assertFalse(seen(byStatus.copy(query = "seen")).folded)
    }

    // #4338 A11, as iOS's `AgentFilter`: a filter of its own, and not Working.
    @Test fun waitingInTheBackgroundIsItsOwnQuickFilterAndNotWorking() {
        val busy = row("busy", "working")
        val sleeping = row("sleeping", "working", background = true)
        assertTrue(AgentQuickFilter.Working.matches(busy))
        assertFalse(AgentQuickFilter.Working.matches(sleeping))
        assertTrue(AgentQuickFilter.BackgroundWaiting.matches(sleeping))
        assertFalse(AgentQuickFilter.BackgroundWaiting.matches(busy))
        val list = buildAgentList(listOf(busy, sleeping, row("seen", "idle")), machines)
        assertEquals(1, list.counts[AgentQuickFilter.Working])
        assertEquals(1, list.counts[AgentQuickFilter.BackgroundWaiting])
        // Shown while it has agents, after Working; a paged list asks the hub for working rows.
        assertEquals(listOf(AgentQuickFilter.All, AgentQuickFilter.Working, AgentQuickFilter.BackgroundWaiting),
            AgentQuickFilter.shown(AgentQuickFilter.All, list.counts))
        assertEquals(AgentState.Working, AgentQuickFilter.BackgroundWaiting.state)
        assertEquals(listOf("m/sleeping"),
            buildAgentList(listOf(busy, sleeping), machines, settings = AgentListSettings(quick = AgentQuickFilter.BackgroundWaiting))
                .groups.flatMap { it.rows }.map { it.id })
    }
}
