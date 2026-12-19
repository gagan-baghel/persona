package persona.android.di

import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.android.ui.openTerminalHereAction
import persona.core.contracts.Machine
import persona.core.contracts.api.NewPaneTab
import persona.core.contracts.api.PanesResponse
import persona.core.contracts.api.SessionDirectory
import persona.core.contracts.api.SessionFileChmodResult
import persona.core.contracts.api.SessionFileContent
import persona.core.contracts.api.SessionFileFindResult
import persona.core.contracts.api.SessionFiles
import persona.core.contracts.api.SessionGitDiff
import persona.core.contracts.api.SessionGitLog
import persona.core.contracts.api.SessionGitStatus
import persona.core.contracts.api.SessionPathStat
import persona.core.contracts.api.TerminalPanes
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.navigation.TerminalRoute

class GroupFilePermissionsFindTerminalRoutingTest {
    @Test fun sessionFilesInfoChmodAndFindRouteToSecondaryGroupAndStripSuffix() = runBlocking {
        val secondary = GroupNames("g1234abcd")
        val seen = mutableListOf<String>()
        val source = object : SessionFiles {
            override fun readsFileInfo(machineId: String): Boolean {
                seen += "info-cap:$machineId"
                return machineId == "mini"
            }

            override suspend fun fileInfo(machineId: String, cwd: String, path: String): SessionPathStat {
                seen += "info:$machineId:$cwd:$path"
                return SessionPathStat(path = path, kind = "file", size = 512, mode = 420, owner = "me", group = "staff")
            }

            override fun changesPermissions(machineId: String): Boolean {
                seen += "chmod-cap:$machineId"
                return machineId == "mini"
            }

            override suspend fun chmod(machineId: String, cwd: String, path: String, mode: Int): SessionFileChmodResult {
                seen += "chmod:$machineId:$cwd:$path:$mode"
                return SessionFileChmodResult(path = path, mode = mode)
            }

            override suspend fun findFiles(machineId: String, directory: String, limit: Int?): SessionFileFindResult {
                seen += "find:$machineId:$directory:$limit"
                return SessionFileFindResult(cwd = directory, files = listOf("src/Main.kt"))
            }

            override suspend fun directory(machineId: String, cwd: String, path: String) = SessionDirectory(path)
            override suspend fun file(machineId: String, cwd: String, path: String) = SessionFileContent(path, "f")
            override suspend fun status(machineId: String, cwd: String) = SessionGitStatus(false)
            override suspend fun diff(machineId: String, cwd: String, path: String, staged: Boolean) = SessionGitDiff()
            override suspend fun log(machineId: String, cwd: String, skip: Int, limit: Int) = SessionGitLog()
            override suspend fun show(machineId: String, cwd: String, hash: String) = error("unused")
        }

        val grouped = source.inGroup(secondary)
        val routed = routedFiles { machineId -> if (secondary.owns(machineId)) grouped else null }
        val namespacedMachine = secondary.machineId("mini")

        assertTrue(routed.readsFileInfo(namespacedMachine))
        assertTrue(routed.changesPermissions(namespacedMachine))
        assertFalse(routed.readsFileInfo("other-machine"))
        assertFalse(routed.changesPermissions("other-machine"))

        val info = routed.fileInfo(namespacedMachine, "/repo", "/repo/run.sh")
        assertEquals(420, info.mode)
        val updated = routed.chmod(namespacedMachine, "/repo", "/repo/run.sh", 493)
        assertEquals(493, updated.mode)
        val found = routed.findFiles(namespacedMachine, "/repo", limit = 100)
        assertEquals(listOf("src/Main.kt"), found.files)

        assertEquals(
            listOf(
                "info-cap:mini",
                "chmod-cap:mini",
                "info:mini:/repo:/repo/run.sh",
                "chmod:mini:/repo:/repo/run.sh:493",
                "find:mini:/repo:100",
            ),
            seen,
        )

        val offlineError = runCatching { routed.chmod("other-machine", "/repo", "/repo/run.sh", 493) }.exceptionOrNull() as HubFailure
        assertEquals(HubError.NoNetwork, offlineError.kind)
    }

    @Test fun routedTerminalPanesAndOpenTerminalHerePreserveNamespaceAndGateUnsupportedMachines() = runBlocking {
        val secondary = GroupNames("g99887766")
        val namespacedMachine = secondary.machineId("studio")
        val dispatched = mutableListOf<String>()

        val backend = object : TerminalPanes {
            override val available = flowOf(true)
            override suspend fun panes(machineId: String) = PanesResponse()
            override suspend fun newTab(machineId: String, workspaceId: String, kind: String?, cwd: String?) = error("should call openInFolder")
            override suspend fun openInFolder(machineId: String, cwd: String, workspaceId: String?): NewPaneTab {
                dispatched += "open:$machineId:$cwd:$workspaceId"
                return NewPaneTab("w2:p7", "pane:w2:p7", "w2:t1")
            }
        }

        val routed = routedTerminalPanes(
            available = flowOf(true),
            opensInFolder = { it == namespacedMachine },
            canWrite = { it == namespacedMachine },
            use = { ns, block ->
                dispatched += "ns:$ns"
                block(backend)
            },
        )

        assertTrue(routed.opensInFolder(namespacedMachine))
        assertFalse(routed.opensInFolder("primary-mac"))

        val navigated = mutableListOf<TerminalRoute>()
        val onlineMachine = Machine(id = namespacedMachine, name = "Studio", online = true, engineHosts = listOf("herdr"))
        val action = openTerminalHereAction(
            panes = routed,
            machineId = namespacedMachine,
            machine = onlineMachine,
            workspaceId = "w2",
            onNavigate = { navigated += it },
        )
        assertNotNull(action)
        action!!.invoke("/Users/me/project/docs")

        assertEquals(
            listOf("ns:g99887766", "open:studio:/Users/me/project/docs:w2"),
            dispatched,
        )
        assertEquals(listOf(TerminalRoute(namespacedMachine, "pane:w2:p7")), navigated)

        // Unsupported / hidden cases
        assertNull(openTerminalHereAction(null, namespacedMachine, onlineMachine, null) {})
        assertNull(openTerminalHereAction(routed, "primary-mac", onlineMachine.copy(id = "primary-mac"), null) {})
        assertNull(openTerminalHereAction(routed, namespacedMachine, onlineMachine.copy(online = false), null) {})
        assertNull(openTerminalHereAction(routed, namespacedMachine, onlineMachine.copy(engineHosts = emptyList()), null) {})

        val readOnlyPanes = routedTerminalPanes(
            available = flowOf(true),
            opensInFolder = { true },
            canWrite = { false },
            use = { _, block -> block(backend) },
        )
        assertNull(openTerminalHereAction(readOnlyPanes, namespacedMachine, onlineMachine, null) {})
    }
}
