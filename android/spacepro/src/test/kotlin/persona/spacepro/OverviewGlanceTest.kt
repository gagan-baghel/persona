package persona.spacepro

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Interaction
import persona.core.contracts.Machine
import persona.core.contracts.MetricSample
import persona.core.contracts.Todo
import persona.core.contracts.api.UsageDay
import persona.core.contracts.generated.TodoWait
import persona.core.contracts.generated.TodoWaitKind
import persona.spacepro.hooks.PicoOsHooks
import persona.spacepro.state.GlanceDue
import persona.spacepro.state.GlanceLoad
import persona.spacepro.state.HubParitySnapshot
import persona.spacepro.state.OverviewGlance
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.TokenUsageSummary
import persona.spacepro.state.WorkspaceMode
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId

/** The Overview glance window's projection (#21529): the web Overview's rules (web/src/lib/morning.ts) in a short form. */
class OverviewGlanceTest {
    private val zone = ZoneId.of("Asia/Shanghai")
    private val now = Instant.parse("2026-12-03T02:00:00Z") // 10:00 on 2026-12-03 in zone
    private val today = LocalDate.of(2026, 12, 3)

    private fun todo(id: String, dueDate: String? = null, doneAt: String? = null, wait: TodoWait? = null, doneBy: String? = null) =
        Todo(id = id, title = "T $id", dueDate = dueDate, doneAt = doneAt, wait = wait, doneBy = doneBy)

    @Test
    fun doneYesterdayKeepsOnlyYesterdaysClosedNotCancelledNewestFirst() {
        val todos = listOf(
            todo("a", doneAt = "2026-12-02T01:00:00Z"), // 09:00 yesterday
            todo("b", doneAt = "2026-12-02T15:30:00Z"), // 23:30 yesterday
            todo("c", doneAt = "2026-12-02T16:30:00Z"), // 00:30 today
            todo("d", doneAt = "2026-12-01T10:00:00Z"), // the day before
            todo("e", doneAt = "2026-12-02T05:00:00Z", doneBy = "cancelled"),
            todo("f"),
        )
        val done = OverviewGlance.doneYesterday(todos, today, zone)
        assertEquals(listOf("b", "a"), done.map { it.id })
    }

    @Test
    fun followUpsPutRecentOverdueFirstCapThemAndCountTheRest() {
        val todos = listOf(
            todo("o1", dueDate = "2026-12-02"),
            todo("o2", dueDate = "2026-11-30"),
            todo("o3", dueDate = "2026-12-01"),
            todo("o4", dueDate = "2026-11-29"), // fourth overdue: counted only
            todo("stale", dueDate = "2026-11-20"), // overdue more than a week: counted only
            todo("today", dueDate = "2026-12-03"),
            todo("soon", dueDate = "2026-12-05"),
            todo("later", dueDate = "2026-12-20"), // not this morning's
            todo("done", dueDate = "2026-12-01", doneAt = "2026-12-02T01:00:00Z"),
        )
        val list = OverviewGlance.followUps(todos, today, zone, max = 6) { null }
        assertEquals(listOf("o1", "o3", "o2", "today", "soon"), list.rows.map { it.id })
        assertEquals(GlanceDue.Overdue, list.rows.first().due)
        assertEquals(2, list.moreOverdue)
    }

    @Test
    fun followUpsWithoutDueDayAreOnlyThoseWaitingOnSomeone() {
        val todos = listOf(
            todo("waiting", wait = TodoWait(kind = TodoWaitKind.PersonReply)),
            todo("idle"), // not started, no due day: not a follow-up
        )
        val rows = OverviewGlance.followUps(todos, today, zone) { null }.rows
        assertEquals(listOf("waiting"), rows.map { it.id })
        assertTrue(rows.single().waiting)
        assertNull(rows.single().due)
    }

    @Test
    fun followUpsStopAtTheGlancesFourRows() {
        val todos = (1..8).map { todo("t$it", dueDate = "2026-12-03") }
        assertEquals(OverviewGlance.MAX_FOLLOW_ROWS, OverviewGlance.followUps(todos, today, zone) { null }.rows.size)
    }

    @Test
    fun dueAtMomentUsesItsLocalDay() {
        // 2026-12-02T17:00Z is already 01:00 on 2026-12-03 in zone: due today, not overdue.
        val t = Todo(id = "x", dueAt = "2026-12-02T17:00:00Z")
        assertEquals(today, OverviewGlance.dueDay(t, zone))
        assertEquals(GlanceDue.Today, OverviewGlance.dueOf(today, today))
        assertEquals(GlanceDue.Soon, OverviewGlance.dueOf(today.plusDays(3), today))
        assertEquals(GlanceDue.Later, OverviewGlance.dueOf(today.plusDays(4), today))
    }

    @Test
    fun glanceCombinesComputersTokensAndNeedsYou() {
        val state = SpatialUiState(
            workspaceMode = WorkspaceMode.Demo,
            machines = listOf(
                Machine(id = "off", name = "Laptop", online = false),
                Machine(id = "on", name = "Studio", online = true),
            ),
            pendingInteractions = listOf(Interaction(id = "i1", machineId = "on", sessionId = "s1")),
            hubParity = HubParitySnapshot(
                tokenUsage = TokenUsageSummary(
                    recentDays = listOf(UsageDay(date = "2026-12-02", input = 1_000), UsageDay(date = "2026-12-03", output = 250)),
                ),
                machineLoads = mapOf(
                    "on" to MetricSample(t = 1, cpu = 91.6, memUsed = 3, memTotal = 4),
                    "off" to MetricSample(t = 1, cpu = 50.0),
                ),
            ),
        )
        val glance = OverviewGlance.from(state, now, zone)
        assertTrue(glance.connected)
        assertEquals(listOf("on", "off"), glance.computers.map { it.id })
        assertEquals(1, glance.onlineCount)
        assertEquals(92, glance.computers[0].cpuPercent)
        assertEquals(75, glance.computers[0].memoryPercent)
        assertNull("an offline computer shows no stale load", glance.computers[1].cpuPercent)
        assertEquals(250L, glance.tokensToday)
        assertEquals(1_000L, glance.tokensYesterday)
        assertEquals(1, glance.needsYouCount)
        assertEquals(GlanceLoad.High, GlanceLoad.of(92))
        assertEquals(GlanceLoad.Raised, GlanceLoad.of(75))
        assertEquals(GlanceLoad.Normal, GlanceLoad.of(null))
    }

    @Test
    fun unpairedGlanceIsNotConnected() {
        assertFalse(OverviewGlance.from(SpatialUiState(), now, zone).connected)
    }

    @Test
    fun overviewWindowIsItsOwnContainerAndRecallWaitsForTheClose() {
        assertEquals("persona_overview_window", OVERVIEW_WINDOW_ID)
        assertTrue(
            OVERVIEW_WINDOW_ID !in setOf(AGENT_WINDOW_ID, REMOTE_SCREEN_WINDOW_ID, VOICE_ORB_WINDOW_ID, MAIN_WINDOW_ID),
        )
        assertTrue(PicoOsHooks.OVERVIEW_RECALL_REOPEN_DELAY_MS in 100L..1_000L)
    }
}
