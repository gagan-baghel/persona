package persona.core.domain.sort

import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.api.SpaceOrderRef
import org.junit.Assert.*
import org.junit.Test

/** The "By machine and space" tree these tests were written for (the default grouping is now "By repository"). */
private val MachineSpaceTree = AgentListSettings(grouping = AgentGrouping.MachineSpace)

class AgentSpaceTest {
    @Test fun projectHeadingsUseTheMostCommonFolderAndQualifyNamesOnTheSameComputer() {
        fun row(id: String, machine: String, space: String?, name: String?, cwd: String, physical: String? = null) =
            AgentSession(Session(machineId = machine, sessionId = id, state = "working", spaceId = space,
                spaceName = name, cwd = cwd, workspaceCwd = physical))

        val mac = Machine("mac", online = true, home = "/Users/sample")
        val pc = Machine("pc", online = true, home = "C:\\Users\\Sample")
        val windowsPath = "C:\\Users\\Sample\\code\\api"
        val rows = listOf(
            row("a", mac.id, "desk", "site", "/tmp/site", "/Users/sample/Desktop/site"),
            row("b", mac.id, "desk", "site", "/Users/sample/Desktop/site"),
            row("c", mac.id, "desk", "site", "/Users/sample/other/site"),
            row("d", mac.id, "code", "SITE", "/Users/sample/code/site"),
            row("e", pc.id, "remote", "site", "C:\\Users\\Sample\\code\\site"),
            row("f", pc.id, "other", "work", "C:\\Users\\Sample\\work\\docs"),
            row("g", pc.id, "more", "Work", "C:\\Users\\Sample\\tmp\\docs"),
            row("h", mac.id, null, null, "/Users/sample/tmp/site"),
            AgentSession(row("i", mac.id, null, "Workspace", "/Users/sample/fixtures/workspace").session.copy(workspaceId = "workspace")),
            row("j", mac.id, null, null, ""),
            row("k", pc.id, null, null, windowsPath),
        )
        val groups = buildAgentList(rows, listOf(mac, pc), settings = MachineSpaceTree).groups.associateBy { it.id }
        assertEquals(AgentProjectFolder(mac.id, "/Users/sample/Desktop/site", "~/Desktop"), groups["mac/desk"]?.projectFolder)
        assertEquals("~/code", groups["mac/code"]?.projectFolder?.qualifier)
        assertNull(groups.getValue("pc/remote").projectFolder?.qualifier)
        assertEquals("~\\work", groups.getValue("pc/other").projectFolder?.qualifier)
        val folder = groups.getValue("mac/-//Users/sample/tmp/site")
        assertEquals("site", folder.title.shown)
        assertEquals(AgentProjectFolder(mac.id, "/Users/sample/tmp/site", "~/tmp"), folder.projectFolder)
        val windowsFolder = groups.getValue("pc/-/$windowsPath")
        assertEquals("api", windowsFolder.title.shown)
        assertEquals(windowsPath, windowsFolder.projectFolder?.path)
        assertNull(groups.getValue("mac/-").projectFolder)
        assertEquals("/Users/sample/fixtures/workspace", groups.getValue("mac/workspace").projectFolder?.path)
    }

    @Test fun looseAgentsJoinOnlyTheUniqueOwnerOfTheirRawDirectoryOnTheSameComputer() {
        fun row(id: String, cwd: String, space: String? = null, workspace: String? = null, machine: String = "mac") =
            AgentSession(Session(machineId = machine, sessionId = id, state = "working", cwd = cwd,
                spaceId = space, spaceName = space?.takeIf { it != "-" }, workspaceId = workspace,
                workspaceCwd = "/workspace/physical", slotIndex = if (space == null) 0 else 1))
        val rows = listOf(
            row("joined", "/a/site"),
            row("main-z", "/z/site", "main"),
            row("main-a", "/a/site", "main"),
            row("other-directory", "/z/site"),
            row("shared-a", "/shared", "a"),
            row("shared-b", "/shared", "b"),
            row("shared-c", "/shared", "c"),
            row("ambiguous", "/shared", "-"),
            row("remote", "/a/site", machine = "pc"),
            row("workspace", "/workspace/raw", space = "", workspace = "ws"),
            row("joined-workspace", "/workspace/raw"),
            row("unknown-folder", ""),
        )
        val settings = MachineSpaceTree.copy(spaceOrder = listOf(SpaceOrderRef("mac", ""), SpaceOrderRef("mac", "main")))
        val list = buildAgentList(rows, settings = settings)
        val groups = list.groups.associateBy { it.id }
        assertEquals(mapOf(
            "mac/main" to setOf("main-a", "main-z", "joined"),
            "mac/-//z/site" to setOf("other-directory"),
            "mac/a" to setOf("shared-a"),
            "mac/b" to setOf("shared-b"),
            "mac/c" to setOf("shared-c"),
            "mac/-//shared" to setOf("ambiguous"),
            "pc/-//a/site" to setOf("remote"),
            "mac/ws" to setOf("workspace", "joined-workspace"),
            "mac/-" to setOf("unknown-folder"),
        ), groups.mapValues { (_, group) -> group.rows.map { it.session.sessionId }.toSet() })
        assertEquals("main", groups.getValue("mac/main").title.shown)
        assertTrue(list.groups.indexOf(groups.getValue("mac/-//shared")) < list.groups.indexOf(groups.getValue("mac/main")))
        assertEquals("a", groups.getValue("mac/a").projectCountGroupId)
        for (id in listOf("mac/main", "mac/-//shared", "mac/-", "mac/ws")) {
            assertNull(groups.getValue(id).projectCountGroupId)
        }
        assertEquals("/shared", groups.getValue("mac/-//shared").projectFolder?.path)
    }

    @Test fun aVisibleDirectoryGroupKeepsItsFolderWhenItsOwnerIsFilteredOut() {
        val owner = AgentSession(Session(machineId = "mac", sessionId = "owner", state = "idle",
            cwd = "/work/project", spaceId = "main"))
        val loose = AgentSession(Session(machineId = "mac", sessionId = "loose", state = "working", cwd = "/work/project"))
        val result = buildAgentList(listOf(owner, loose), settings = MachineSpaceTree.copy(quick = AgentQuickFilter.Working))
        val group = result.groups.single()
        assertEquals("mac/-//work/project", group.id)
        assertEquals(AgentProjectFolder("mac", "/work/project"), group.projectFolder)
        assertEquals(listOf(loose.id), group.visibleRows.map { it.id })
    }

    @Test fun detailKeepsTabOrderAndMuteExceptionsOverrideSpace() {
        val idle = AgentSession(Session(machineId = "machine", sessionId = "idle", state = "idle", spaceId = "workspace", spaceName = "项目", slotIndex = 1))
        val active = AgentSession(idle.session.copy(sessionId = "active", state = "working", slotIndex = 2))
        val space = agentSpaces(listOf(active, idle, AgentSession(idle.session.copy(sessionId = "closed", state = "offline")))).single()
        assertEquals(listOf(idle.id, active.id), space.members.map { it.id })
        val pinned = AgentPreferences().togglePin(idle.id).togglePin(active.id)
        assertEquals(listOf(idle.id, active.id), pinned.sessions)
        assertEquals(listOf(idle.id, active.id), space.members.map { it.id })
        assertEquals(listOf(active.id), buildAgentList(listOf(idle, active), settings = MachineSpaceTree).groups.single().visibleRows.map { it.id })
        val muted = AgentPreferences(spaces = listOf(space.preferenceKey))
        val allowed = muted.toggleMute(idle.id, space.preferenceKey)
        assertFalse(allowed.mutes(idle))
        assertEquals(setOf(idle.id), allowed.allowed)
        val remuted = allowed.toggleMute(idle.id, space.preferenceKey)
        assertTrue(remuted.mutes(idle))
        // Muting again inside a muted space is the agent's own mute (iOS rule): it survives unmuting the space.
        assertEquals(listOf(idle.id), remuted.sessions)
        assertTrue(remuted.allowed.isEmpty())
        assertTrue(remuted.copy(spaces = emptyList()).mutes(idle))
        assertTrue(allowed.copy(sessions = listOf(idle.id)).mutes(idle))
        assertFalse(AgentPreferences().toggleMute(idle.id, null).toggleMute(idle.id, null).mutes(idle))
    }

    @Test fun filteringOrPinningRowsDoesNotMoveTheProjectsFolder() {
        fun row(id: String, state: String, cwd: String) =
            AgentSession(Session(machineId = "mac", sessionId = id, state = state, spaceId = "desk",
                spaceName = "site", cwd = cwd))
        val rows = listOf(
            row("usual-a", "idle", "/work/main/site"),
            row("usual-b", "idle", "/work/main/site"),
            row("elsewhere", "working", "/work/elsewhere/site"),
        )
        val mac = Machine("mac", online = true, home = "/Users/sample")

        val filtered = buildAgentList(rows, listOf(mac),
            settings = AgentListSettings(grouping = AgentGrouping.Space, quick = AgentQuickFilter.Working)).groups.single()
        assertTrue(filtered.visibleRows.any { it.id == "mac/elsewhere" })
        assertEquals("/work/main/site", filtered.projectFolder?.path)

        val pinned = AgentPreferences(sessions = listOf("mac/usual-a", "mac/usual-b"))
        val pinnedList = buildAgentList(rows, listOf(mac), pins = pinned,
            settings = AgentListSettings(grouping = AgentGrouping.Space)).groups.single { it.id == "mac/desk" }
        assertTrue(pinnedList.rows.any { it.id == "mac/elsewhere" })
        assertEquals("/work/main/site", pinnedList.projectFolder?.path)

        val machineFiltered = buildAgentList(rows, listOf(mac),
            settings = AgentListSettings(grouping = AgentGrouping.MachineSpace, quick = AgentQuickFilter.Working)).groups.single()
        assertEquals(listOf("elsewhere"), machineFiltered.visibleRows.map { it.session.sessionId })
        assertEquals("/work/main/site", machineFiltered.projectFolder?.path)

        val machineSearched = buildAgentList(rows, listOf(mac),
            settings = AgentListSettings(grouping = AgentGrouping.MachineSpace, query = "elsewhere")).groups.single { it.id == "mac/desk" }
        assertEquals(listOf("elsewhere"), machineSearched.visibleRows.map { it.session.sessionId })
        assertEquals("/work/main/site", machineSearched.projectFolder?.path)

        val machinePinned = buildAgentList(rows, listOf(mac), pins = pinned,
            settings = AgentListSettings(grouping = AgentGrouping.MachineSpace)).groups.single { it.id == "mac/desk" }
        assertEquals(setOf("elsewhere"), machinePinned.rows.map { it.session.sessionId }.toSet())
        assertEquals("/work/main/site", machinePinned.projectFolder?.path)
    }
    @Test fun searchingByMachineKeepsOnlyMatchingProjectsAndRows() {
        fun row(id: String, spaceId: String, cwd: String, title: String) =
            AgentSession(Session(machineId = "mac", sessionId = id, state = "working", spaceId = spaceId,
                spaceName = spaceId, cwd = cwd, title = title))
        val rows = listOf(
            row("match", "desk", "/work/main/site", "unique needle"),
            row("desk-other", "desk", "/work/main/site", "other desk work"),
            row("unrelated", "other", "/work/other/docs", "unrelated work"),
        )
        val mac = Machine("mac", online = true, home = "/Users/sample")

        val searched = buildAgentList(rows, listOf(mac),
            settings = AgentListSettings(grouping = AgentGrouping.MachineSpace, query = "needle"))

        assertEquals(listOf("mac/desk"), searched.groups.map { it.id })
        assertEquals(listOf("match"), searched.groups.single().visibleRows.map { it.session.sessionId })
    }
}
