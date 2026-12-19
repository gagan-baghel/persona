package persona.core.domain.workspaceboard

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.Supervision
import persona.core.contracts.TaskReview
import persona.core.contracts.Todo
import persona.core.contracts.WorkState
import persona.core.contracts.WorkspaceBoardAction
import persona.core.contracts.WorkspaceBoardCard
import persona.core.contracts.WorkspaceBoardCardChange
import persona.core.contracts.WorkspaceBoardColumn
import persona.core.contracts.WorkspaceBoardMutation
import persona.core.contracts.WorkspaceBoardState
import persona.core.domain.sort.AgentPreferences

class WorkspaceBoardModelTest {
    @Test fun canonicalDirectoryHandlesPosixWindowsUncAndRejectsDevicePaths() {
        assertEquals("/home/dev/app", canonicalWorkspaceDirectory("/home/dev/sub/../app/"))
        assertEquals("c:/Users/Dev/App", canonicalWorkspaceDirectory("C:\\Users\\Dev\\App\\"))
        assertTrue(sameWorkspaceDirectory("C:\\Users\\Dev\\App", "c:/users/dev/app/"))
        assertFalse(sameWorkspaceDirectory("/Home/App", "/home/app"))
        assertTrue(sameWorkspaceDirectory("\\\\Server\\Share\\Dir", "//server/share/dir/"))
        assertNull(canonicalWorkspaceDirectory("//?/C:/Windows"))
        assertNull(canonicalWorkspaceDirectory("relative/path"))
    }

    @Test fun columnCardsPinsFirstAndInverseBatchRestoresExactState() {
        val board = WorkspaceBoardState(
            revision = 5L,
            columns = listOf(
                WorkspaceBoardColumn("todo", "To do"),
                WorkspaceBoardColumn("doing", "Doing"),
            ),
            cards = listOf(
                WorkspaceBoardCard("c1", "m1", "ws1", "Alpha", "/repo/alpha", "paseo", columnId = "todo", pinned = false),
                WorkspaceBoardCard("c2", "m1", "ws2", "Beta", "/repo/beta", "paseo", columnId = "todo", pinned = true),
                WorkspaceBoardCard("c3", "m1", "ws3", "Gamma", "/repo/gamma", "paseo", columnId = "todo", pinned = false),
            ),
            canWrite = true,
            batchCards = true,
        )
        val shown = columnBoardCards(board, "todo")
        assertEquals(listOf("c2", "c1", "c3"), shown.map { it.id })

        val batchChanges = listOf(
            WorkspaceBoardCardChange(id = "c1", columnId = "doing", pinned = true),
            WorkspaceBoardCardChange(id = "c3", columnId = "doing", archived = true),
        )
        val projected = optimisticWorkspaceBoard(
            board,
            WorkspaceBoardMutation(revision = 5L, action = WorkspaceBoardAction.BATCH_CARDS, changes = batchChanges),
        )
        assertEquals("doing", projected.cards.first { it.id == "c1" }.columnId)
        assertTrue(projected.cards.first { it.id == "c1" }.pinned)
        assertTrue(projected.cards.first { it.id == "c3" }.archived)

        val inverse = inverseWorkspaceBoardChanges(board, batchChanges)
        val restored = optimisticWorkspaceBoard(
            projected,
            WorkspaceBoardMutation(revision = 6L, action = WorkspaceBoardAction.BATCH_CARDS, changes = inverse),
        )
        assertEquals(board.cards, restored.cards)
    }

    @Test fun autoLanesClassifyBoundCardsUnboundSessionsAndTodos() {
        val board = WorkspaceBoardState(
            revision = 1L,
            columns = listOf(WorkspaceBoardColumn("todo", "To do")),
            cards = listOf(
                WorkspaceBoardCard("c-need", "m1", "ws1", "NeedWS", "/repo/need", "paseo", columnId = "todo"),
                WorkspaceBoardCard("c-work", "m1", "ws2", "WorkWS", "/repo/work", "paseo", columnId = "todo"),
                WorkspaceBoardCard("c-rev", "m1", "ws3", "RevWS", "/repo/rev", "paseo", columnId = "todo"),
                WorkspaceBoardCard("c-idle", "m1", "ws4", "IdleWS", "/repo/idle", "paseo", columnId = "todo"),
            ),
        )
        val sessions = listOf(
            Session(machineId = "m1", sessionId = "s1", title = "Asking", cwd = "/repo/need", status = "blocked", updatedAt = "2026-12-03T15:00:00+08:00"),
            Session(machineId = "m1", sessionId = "s2", title = "Coding", cwd = "/repo/work", status = "working", updatedAt = "2026-12-03T15:05:00+08:00"),
            Session(machineId = "m1", sessionId = "s3", title = "Finished", cwd = "/repo/rev", status = "idle", work = WorkState(phase = "done", justFinished = true), updatedAt = "2026-12-03T15:06:00+08:00"),
            Session(machineId = "m1", sessionId = "s-unbound", title = "Unbound Agent", cwd = "/repo/other", status = "working", updatedAt = "2026-12-03T15:10:00+08:00"),
            Session(machineId = "m1", sessionId = "s-main", title = "Main Assistant", cwd = "/repo/other", status = "working", assistant = true),
        )
        val todos = listOf(
            Todo(id = "t-plan", title = "Plan release", updatedAt = "2026-12-03T14:00:00+08:00"),
            Todo(id = "t-accepted", title = "Accepted task", supervision = Supervision(state = "accepted", reviews = listOf(TaskReview(verdict = "accepted")))),
        )
        val index = WorkspaceBoardIndex(listOf(Machine(id = "m1", name = "Mac", online = true)), sessions, emptyList())
        val lanes = buildWorkspaceAutoLanes(board, index, sessions, todos).associateBy { it.lane }

        assertEquals(listOf("workspace:c-need"), lanes.getValue(WorkspaceWorkLane.NeedsYou).items.map { it.id })
        assertEquals(listOf("session:m1/s-unbound", "workspace:c-work"), lanes.getValue(WorkspaceWorkLane.Working).items.map { it.id })
        assertEquals(listOf("workspace:c-rev"), lanes.getValue(WorkspaceWorkLane.Review).items.map { it.id })
        assertEquals(listOf("todo:t-plan"), lanes.getValue(WorkspaceWorkLane.Planned).items.map { it.id })
        assertEquals(setOf("workspace:c-idle", "todo:t-accepted"), lanes.getValue(WorkspaceWorkLane.Idle).items.map { it.id }.toSet())
    }

    @Test fun autoLaneOfRespectsSessionKeyPathSpaceNameAndAllowedWhitelistMutes() {
        val justFinished = Session(
            machineId = "m1",
            sessionId = "s1",
            title = "Billing worker",
            cwd = "/repo/billing",
            status = "idle",
            spaceId = "space-id-raw",
            spaceName = "billing",
            work = WorkState(phase = "done", justFinished = true),
            view = null,
        )

        // Baseline: unmuted just-finished session lands in Review.
        assertEquals(WorkspaceWorkLane.Review, autoLaneOf(listOf(justFinished), AgentPreferences()))

        // 1. Muting by full SessionKey.path ("m1/s1") folds the session from Review into Idle.
        val mutedByPath = AgentPreferences(sessions = listOf(justFinished.key.path))
        assertEquals(WorkspaceWorkLane.Idle, autoLaneOf(listOf(justFinished), mutedByPath))

        // 2. Muting by "machineId/spaceName" folds into Idle (and spaceId alone does not match).
        val mutedBySpaceName = AgentPreferences(spaces = listOf("m1/billing"))
        assertEquals(WorkspaceWorkLane.Idle, autoLaneOf(listOf(justFinished), mutedBySpaceName))
        val mutedByWrongSpaceId = AgentPreferences(spaces = listOf("m1/space-id-raw"))
        assertEquals(WorkspaceWorkLane.Review, autoLaneOf(listOf(justFinished), mutedByWrongSpaceId))

        // 3. Space muted, but session key path in allowed whitelist stays in Review.
        val spaceMutedButAllowed = AgentPreferences(
            spaces = listOf("m1/billing"),
            allowed = setOf(justFinished.key.path),
        )
        assertEquals(WorkspaceWorkLane.Review, autoLaneOf(listOf(justFinished), spaceMutedButAllowed))
    }
}
