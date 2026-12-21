package persona.feature.agents.taskskernel

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.AgentState
import persona.core.contracts.Interaction
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.Todo
import persona.core.contracts.TodoAgent
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskManagerID
import persona.core.domain.tasks.indexPendingCards

class CoreTasksPaneModelTest {
    private val manager = TaskManagerID("assistant")
    private val taskAddress = TaskAddress(manager, TaskID("task-1"))

    @Test
    fun `360dp phone keeps single-column flow without detail or session panes`() {
        val layout = resolveCoreTasksPaneLayout(
            availableWidthDp = 360f,
            hasListPane = true,
            prefs = CoreTasksPanePrefs(),
        )
        assertFalse(layout.wide)
        assertTrue(layout.showList)
        assertFalse(layout.showDetail)
        assertFalse(layout.showSession)
        assertFalse(layout.detailAutoFolded)
    }

    @Test
    fun `1280dp wide window shows list, detail, and session panes side by side`() {
        val layout = resolveCoreTasksPaneLayout(
            availableWidthDp = 1280f,
            hasListPane = true,
            prefs = CoreTasksPanePrefs(),
        )
        assertTrue(layout.wide)
        assertTrue(layout.showList)
        assertTrue(layout.showDetail)
        assertTrue(layout.showSession)
        assertFalse(layout.detailAutoFolded)
        assertEquals(CoreTasksPaneMetrics.LIST_PANE_WIDTH_DP, layout.listWidthDp, 0.01f)
        assertTrue(layout.detailWidthDp >= CoreTasksPaneMetrics.DETAIL_MIN_DP)
        assertTrue(layout.sessionWidthDp >= CoreTasksPaneMetrics.SESSION_MIN_DP)
    }

    @Test
    fun `679dp keeps only the list even with a saved session choice`() {
        val prefs = CoreTasksPanePrefs().withSessionFolded(false)
        val layout = resolveCoreTasksPaneLayout(679f, hasListPane = true, prefs = prefs)
        assertFalse(layout.wide)
        assertTrue(layout.showList)
        assertFalse(layout.showDetail)
        assertFalse(layout.showSession)
        assertEquals(679f, layout.listWidthDp, 0f)
    }

    @Test
    fun `680 through 1099dp keep detail for untouched and restored default folds`() {
        val restored = CoreTasksPanePrefs(detailFolded = false, sessionFolded = false)
        for (width in listOf(680f, 900f, 1099f)) {
            val layout = resolveCoreTasksPaneLayout(width, hasListPane = true, prefs = CoreTasksPanePrefs())
            assertEquals(layout, resolveCoreTasksPaneLayout(width, hasListPane = true, prefs = restored))
            assertTrue(layout.wide)
            assertTrue(layout.showList)
            assertTrue(layout.showDetail)
            assertFalse(layout.showSession)
            assertFalse(layout.detailAutoFolded)
            assertEquals(320f, layout.listWidthDp, 0f)
            assertEquals(width - 320f, layout.detailWidthDp, 0f)
            assertEquals(0f, layout.sessionWidthDp, 0f)
        }
    }

    @Test
    fun `opening the session swaps panes only while space is limited and detail can be restored`() {
        val prefs = CoreTasksPanePrefs()
        for (width in listOf(680f, 900f, 1099f)) {
            val initial = resolveCoreTasksPaneLayout(width, hasListPane = true, prefs = prefs)
            val opened = toggleSessionPane(initial, prefs)
            assertFalse(opened.detailFolded)
            assertFalse(opened.sessionFolded)
            val session = resolveCoreTasksPaneLayout(width, hasListPane = true, prefs = opened)
            assertTrue(session.showList)
            assertFalse(session.showDetail)
            assertTrue(session.showSession)
            assertTrue(session.detailAutoFolded)
            assertEquals(0f, session.detailWidthDp, 0f)
            assertEquals(width - 320f, session.sessionWidthDp, 0f)

            val wide = resolveCoreTasksPaneLayout(1100f, hasListPane = true, prefs = opened)
            assertTrue(wide.showDetail)
            assertTrue(wide.showSession)
            val restored = toggleDetailPane(session, opened)
            assertTrue(restored.sessionFolded)
            assertEquals(initial, resolveCoreTasksPaneLayout(width, hasListPane = true, prefs = restored))
        }
    }

    @Test
    fun `saved folds win at medium and three-pane widths and either pane can reopen`() {
        for (width in listOf(680f, 900f, 1099f, 1100f, 1280f)) {
            val detailFolded = CoreTasksPanePrefs(detailFolded = true, sessionFolded = false)
            val session = resolveCoreTasksPaneLayout(width, hasListPane = true, prefs = detailFolded)
            assertTrue(session.showSession)
            assertFalse(session.showDetail)
            assertFalse(session.detailAutoFolded)
            val reopenDetail = toggleDetailPane(session, detailFolded)
            val restored = resolveCoreTasksPaneLayout(width, hasListPane = true, prefs = reopenDetail)
            assertTrue(restored.showDetail)
            assertEquals(width >= 1100f, restored.showSession)

            val sessionFolded = CoreTasksPanePrefs(detailFolded = false, sessionFolded = true)
            val detail = resolveCoreTasksPaneLayout(width, hasListPane = true, prefs = sessionFolded)
            assertTrue(detail.showDetail)
            assertFalse(detail.showSession)
            val reopenSession = toggleSessionPane(detail, sessionFolded)
            val reopened = resolveCoreTasksPaneLayout(width, hasListPane = true, prefs = reopenSession)
            assertTrue(reopened.showSession)
            assertEquals(width >= 1100f, reopened.showDetail)
        }
    }

    @Test
    fun `explicit fold preferences never leave both detail and session closed`() {
        val foldDetail = CoreTasksPanePrefs(detailFolded = false, sessionFolded = true).withDetailFolded(true)
        assertTrue(foldDetail.detailFolded)
        assertFalse(foldDetail.sessionFolded)

        val foldSession = CoreTasksPanePrefs(detailFolded = true, sessionFolded = false).withSessionFolded(true)
        assertFalse(foldSession.detailFolded)
        assertTrue(foldSession.sessionFolded)
    }

    @Test
    fun `direct task detail route shows side-by-side session on wide screens and single pane on narrow`() {
        val narrow = resolveCoreTasksPaneLayout(400f, hasListPane = false, prefs = CoreTasksPanePrefs())
        assertFalse(narrow.wide)
        assertFalse(narrow.showList)
        assertTrue(narrow.showDetail)
        assertFalse(narrow.showSession)

        val belowThreshold = resolveCoreTasksPaneLayout(779f, hasListPane = false, prefs = CoreTasksPanePrefs())
        assertFalse(belowThreshold.wide)
        assertTrue(belowThreshold.showDetail)
        assertFalse(belowThreshold.showSession)

        val atThreshold = resolveCoreTasksPaneLayout(780f, hasListPane = false, prefs = CoreTasksPanePrefs())
        assertTrue(atThreshold.wide)
        assertFalse(atThreshold.showList)
        assertTrue(atThreshold.showDetail)
        assertTrue(atThreshold.showSession)
        assertEquals(420f, atThreshold.detailWidthDp, 0.01f)
        assertEquals(360f, atThreshold.sessionWidthDp, 0.01f)

        val wide = resolveCoreTasksPaneLayout(960f, hasListPane = false, prefs = CoreTasksPanePrefs())
        assertTrue(wide.wide)
        assertFalse(wide.showList)
        assertTrue(wide.showDetail)
        assertTrue(wide.showSession)
        assertEquals(480f, wide.detailWidthDp, 0.01f)
        assertEquals(480f, wide.sessionWidthDp, 0.01f)
    }

    @Test
    fun `three-pane threshold matches web 420dp detail min and caps session width at room minus 420dp`() {
        // room = 1100 - 320 = 780 == 420 + 360: opens all three panes with 420dp detail and 360dp session.
        val atThreshold = resolveCoreTasksPaneLayout(1100f, hasListPane = true, prefs = CoreTasksPanePrefs())
        assertTrue(atThreshold.wide)
        assertTrue(atThreshold.showList)
        assertTrue(atThreshold.showDetail)
        assertTrue(atThreshold.showSession)
        assertFalse(atThreshold.detailAutoFolded)
        assertEquals(420f, atThreshold.detailWidthDp, 0.01f)
        assertEquals(360f, atThreshold.sessionWidthDp, 0.01f)

        // Within 3-column range before session reaches default 480dp: room = 1140 - 320 = 820 -> session caps at 820 - 420 = 400.
        val midThreePane = resolveCoreTasksPaneLayout(1140f, hasListPane = true, prefs = CoreTasksPanePrefs())
        assertTrue(midThreePane.showDetail)
        assertTrue(midThreePane.showSession)
        assertEquals(420f, midThreePane.detailWidthDp, 0.01f)
        assertEquals(400f, midThreePane.sessionWidthDp, 0.01f)
    }

    @Test
    fun `primary agent prefers NeedsYou over Working over Unread over Idle and respects pending owner cards`() {
        val idle = TodoAgent(machineId = "m1", sessionId = "s-idle", title = "Idle agent")
        val unread = TodoAgent(machineId = "m1", sessionId = "s-unread", title = "Unread agent")
        val working = TodoAgent(machineId = "m1", sessionId = "s-work", title = "Working agent")
        val needsYou = TodoAgent(machineId = "m1", sessionId = "s-needs", title = "Needs you agent")

        val sessions = listOf(
            Session(machineId = "m1", sessionId = "s-idle", state = "idle"),
            Session(machineId = "m1", sessionId = "s-unread", state = "unread"),
            Session(machineId = "m1", sessionId = "s-work", state = "working"),
            Session(machineId = "m1", sessionId = "s-needs", state = "working"),
        )
        val pending = indexPendingCards(
            listOf(
                Interaction(id = "ix-1", machineId = "m1", sessionId = "s-needs", kind = "question", delegating = false),
            ),
        )

        val linked = splitTaskLinkedAgents(
            agents = listOf(idle, unread, working, needsYou),
            doneAt = null,
            sessions = sessions,
            pendingCards = pending,
        )
        assertEquals(needsYou, primaryActiveTaskAgent(linked.active))
        assertEquals(CoreTaskPaneDot.NeedsYou, paneDotForAgent(linked, needsYou))
        assertEquals(CoreTaskPaneDot.Working, paneDotForAgent(linked, working))
        assertEquals(CoreTaskPaneDot.Unread, paneDotForAgent(linked, unread))
        assertNull(paneDotForAgent(linked, idle))

        // Without needsYou, Working wins over Unread and Idle.
        val withoutNeeds = splitTaskLinkedAgents(
            agents = listOf(idle, unread, working),
            doneAt = null,
            sessions = sessions,
            pendingCards = emptyMap(),
        )
        assertEquals(working, primaryActiveTaskAgent(withoutNeeds.active))

        // Explicit in-place pick overrides primary while still linked, and falls back if unlinked.
        assertEquals(unread, selectPaneAgent(withoutNeeds, unread.key))
        assertEquals(working, selectPaneAgent(withoutNeeds, SessionKey("m1", "s-gone")))
    }

    @Test
    fun `done task falls back to latest history agent and no-agent task returns null`() {
        val older = TodoAgent(
            machineId = "m1",
            sessionId = "s-old",
            linkedAt = "2026-12-01T10:00:00Z",
            releasedAt = "2026-12-01T11:00:00Z",
        )
        val newer = TodoAgent(
            machineId = "m1",
            sessionId = "s-new",
            linkedAt = "2026-12-02T10:00:00Z",
            releasedAt = "2026-12-02T11:00:00Z",
        )
        val linked = splitTaskLinkedAgents(
            agents = listOf(older, newer),
            doneAt = "2026-12-02T12:00:00Z",
            sessions = emptyList(),
            pendingCards = emptyMap(),
        )
        assertTrue(linked.active.isEmpty())
        assertEquals(newer, selectPaneAgent(linked, pickedKey = null))
        assertNull(paneDotForAgent(linked, newer))

        val empty = splitTaskLinkedAgents(emptyList(), doneAt = null, sessions = emptyList(), pendingCards = emptyMap())
        assertNull(selectPaneAgent(empty, pickedKey = null))
    }

    @Test
    fun `resolveTaskSubtasks filters parent, excludes cancelled and sorts by urgency`() {
        val todos = listOf(
            Todo(id = "task-1", title = "Parent", manager = "assistant"),
            Todo(id = "sub-done", title = "Finished subtask", partOf = "task-1", manager = "assistant", doneAt = "2026-12-10T10:00:00Z"),
            Todo(id = "sub-cancel", title = "Cancelled subtask", partOf = "task-1", manager = "assistant", cancelledAt = "2026-12-10T10:00:00Z"),
            Todo(id = "sub-other-mgr", title = "Other manager subtask", partOf = "task-1", manager = "other"),
            Todo(
                id = "sub-work",
                title = "Working subtask",
                partOf = "task-1",
                manager = "assistant",
                agents = listOf(TodoAgent("m1", "s-work")),
            ),
            Todo(
                id = "sub-needs",
                title = "Needs you subtask",
                partOf = "task-1",
                manager = "assistant",
                agents = listOf(TodoAgent("m1", "s-needs")),
            ),
        )
        val sessions = listOf(
            Session(machineId = "m1", sessionId = "s-work", state = "working"),
            Session(machineId = "m1", sessionId = "s-needs", state = "needs_you"),
        )
        val subtasks = resolveTaskSubtasks(taskAddress, todos, sessions, emptyMap())
        assertEquals(listOf("sub-needs", "sub-work", "sub-done"), subtasks.map { it.address.id.raw })
        assertEquals(CoreTaskPaneDot.NeedsYou, subtasks[0].dot)
        assertEquals(CoreTaskPaneDot.Working, subtasks[1].dot)
        assertTrue(subtasks[2].done)
    }
}
