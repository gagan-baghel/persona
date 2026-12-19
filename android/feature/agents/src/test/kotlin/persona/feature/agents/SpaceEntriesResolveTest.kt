package persona.feature.agents

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.Session
import persona.core.domain.sort.AgentSession
import persona.core.domain.sort.AgentSpace
import persona.core.domain.sort.agentSpaces

class SpaceEntriesResolveTest {
    private fun row(
        machineId: String = "m1",
        sessionId: String = "s1",
        spaceId: String? = null,
        spaceName: String? = null,
        workspaceId: String? = null,
        cwd: String = "",
        state: String = "working",
    ): AgentSession = AgentSession(
        Session(
            machineId = machineId,
            sessionId = sessionId,
            state = state,
            paneId = "pane-$sessionId",
            spaceId = spaceId,
            spaceName = spaceName,
            workspaceId = workspaceId,
            cwd = cwd,
        ),
    )

    @Test fun matchesSpaceByCanonicalNameWhenSpaceIdDiffersFromSpaceName() {
        val spaces = agentSpaces(listOf(row(spaceId = "space-a", spaceName = "Project Alpha")))
        assertEquals("m1/space-a", resolveSpace(spaces, "m1/Project Alpha")?.id)
        assertEquals("m1/space-a", resolveSpace(spaces, "m1/space-a")?.id)
    }

    @Test fun exactSpaceIdMatchTakesPriorityOverSpaceNameMatch() {
        val spaces = agentSpaces(
            listOf(
                row(sessionId = "s1", spaceId = "space-b", spaceName = "alpha"),
                row(sessionId = "s2", spaceId = "alpha", spaceName = "Other Name"),
            ),
        )
        assertEquals("m1/alpha", resolveSpace(spaces, "m1/alpha")?.id)
    }

    @Test fun matchesMultiHubNamespacedMachineId() {
        val spaces = agentSpaces(
            listOf(row(machineId = "m1~gcafe00a1", spaceId = "space-a", spaceName = "Project Alpha")),
        )
        assertEquals("m1~gcafe00a1/space-a", resolveSpace(spaces, "m1~gcafe00a1/Project Alpha")?.id)
        assertNull(resolveSpace(spaces, "m1/Project Alpha"))
    }

    @Test fun doesNotCrossMatchSameSpaceNameOnAnotherMachine() {
        val spaces = agentSpaces(
            listOf(row(machineId = "m2", spaceId = "space-a", spaceName = "Project Alpha")),
        )
        assertNull(resolveSpace(spaces, "m1/Project Alpha"))
    }

    @Test fun excludesLooseSessionsWithoutRealSpaceId() {
        val rows = listOf(
            row(sessionId = "s1", spaceId = null, spaceName = "Project Alpha", cwd = "/work/Project Alpha"),
            row(sessionId = "s2", spaceId = "", spaceName = "Empty Id", cwd = "/work/empty"),
            row(sessionId = "s3", spaceId = "-", spaceName = "Dash Id", cwd = "/work/dash"),
        )
        for (byProject in listOf(false, true)) {
            val spaces = agentSpaces(rows, byProject = byProject)
            assertNull("byProject=$byProject name", resolveSpace(spaces, "m1/Project Alpha"))
            assertNull("byProject=$byProject empty id", resolveSpace(spaces, "m1/Empty Id"))
            assertNull("byProject=$byProject dash id", resolveSpace(spaces, "m1/Dash Id"))
            assertNull("byProject=$byProject synthetic dash", resolveSpace(spaces, "m1/-"))
            assertNull("byProject=$byProject synthetic loose folder", resolveSpace(spaces, "m1/-/work/Project Alpha"))
        }
    }

    @Test fun excludesWorkspaceOnlyGroupFromSpaceNameFallback() {
        val spaces = agentSpaces(
            listOf(row(spaceId = null, workspaceId = "ws-1", spaceName = "Project Alpha", cwd = "/work/alpha")),
            byProject = true,
        )
        assertEquals("m1/ws-1", resolveSpace(spaces, "m1/ws-1")?.id)
        assertNull(resolveSpace(spaces, "m1/Project Alpha"))
    }

    @Test fun matchesEscapedSlashInSpaceName() {
        val spaces = agentSpaces(
            listOf(
                row(machineId = "m1", sessionId = "s1", spaceId = "space-a", spaceName = "Project/Alpha/v2"),
                row(machineId = "m1~ns", sessionId = "s2", spaceId = "space-b", spaceName = "Project/Alpha/v2"),
            ),
        )
        assertEquals("m1/space-a", resolveSpace(spaces, "m1/Project/Alpha/v2")?.id)
        assertEquals("m1~ns/space-b", resolveSpace(spaces, "m1~ns/Project/Alpha/v2")?.id)
    }

    @Test fun fallsBackToSpaceIdWhenSpaceNameIsBlankAndIgnoresFolderName() {
        val spaces = agentSpaces(
            listOf(row(spaceId = "space-a", spaceName = "", cwd = "/work/my-repo")),
        )
        assertEquals("m1/space-a", resolveSpace(spaces, "m1/space-a")?.id)
        assertNull(resolveSpace(spaces, "m1/my-repo"))
    }

    @Test fun matchesByProjectGroupWhenLooseSessionSortsBeforeTerminalSession() {
        val loose = row(sessionId = "s-loose", spaceId = null, spaceName = null, cwd = "/work/alpha", state = "needs_you")
        val terminal = row(sessionId = "s-term", spaceId = "space-a", spaceName = "Project Alpha", cwd = "/work/alpha", state = "idle")
        val mixed = AgentSpace(id = "m1/space-a", name = "alpha", members = listOf(loose, terminal))
        assertEquals("m1/space-a", resolveSpace(listOf(mixed), "m1/Project Alpha")?.id)
    }

    @Test fun rejectsMalformedRouteSpaceIds() {
        val spaces = agentSpaces(listOf(row(spaceId = "space-a", spaceName = "Project Alpha")))
        for (bad in listOf("", "m1", "/Project Alpha", "m1/")) {
            assertNull(bad, resolveSpace(spaces, bad))
        }
    }
}
