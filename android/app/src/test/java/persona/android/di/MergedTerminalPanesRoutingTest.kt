package persona.android.di

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.FinishedPanes
import persona.core.contracts.api.NewPaneTab
import persona.core.contracts.api.PaneAbilities
import persona.core.contracts.api.PaneAgentResult
import persona.core.contracts.api.PaneGitOp
import persona.core.contracts.api.PaneGitResult
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PaneSplitDirection
import persona.core.contracts.api.PaneSplitResult
import persona.core.contracts.api.PanesResponse
import persona.core.contracts.api.TerminalPanes

class MergedTerminalPanesRoutingTest {
    private class RecordingPanes : TerminalPanes {
        override val available = MutableStateFlow(true)
        val calls = mutableListOf<String>()

        override suspend fun panes(machineId: String): PanesResponse {
            calls += "panes:$machineId"
            return PanesResponse(listOf(PaneHost("orca", abilities = PaneAbilities(split = true, closeTab = true))))
        }

        override suspend fun newTab(machineId: String, workspaceId: String, kind: String?, cwd: String?): NewPaneTab {
            calls += "newTab:$machineId:$workspaceId:$kind:$cwd"
            return NewPaneTab("p1", "pane:p1")
        }

        override suspend fun openHomeShell(machineId: String, reuse: Boolean, cwd: String?, kind: String?): NewPaneTab {
            calls += "openHome:$machineId:$reuse:$cwd:$kind"
            return NewPaneTab("w9:p1", "pane:w9:p1", "w9:t1")
        }

        override suspend fun close(machineId: String, pane: String) {
            calls += "close:$machineId:$pane"
        }

        override suspend fun closeFinished(machineId: String, preview: Boolean, panes: List<String>): FinishedPanes {
            calls += "closeFinished:$machineId:$preview:${panes.joinToString(",")}"
            return FinishedPanes()
        }

        override suspend fun splitPane(machineId: String, pane: String, direction: PaneSplitDirection): PaneSplitResult {
            calls += "split:$machineId:$pane:${direction.wire}"
            return PaneSplitResult("w1:p9", "pane:w1:p9")
        }

        override suspend fun runAgentInPane(machineId: String, pane: String, launcher: String): PaneAgentResult {
            calls += "agent:$machineId:$pane:$launcher"
            return PaneAgentResult("sess-7")
        }

        override suspend fun gitPaneAction(
            machineId: String,
            op: PaneGitOp,
            pane: String?,
            workspaceId: String?,
            kind: String?,
        ): PaneGitResult {
            calls += "git:$machineId:${op.wire}:$pane:$workspaceId:$kind"
            return PaneGitResult(op.wire, PaneGitResult.OUTCOME_PUSHED, "Pushed")
        }

        override suspend fun closeTab(machineId: String, tabId: String, kind: String?) {
            calls += "closeTab:$machineId:$tabId:$kind"
        }

        override suspend fun renameTab(machineId: String, tabId: String, label: String, kind: String?) {
            calls += "renameTab:$machineId:$tabId:$label:$kind"
        }
    }

    @Test fun routesAllNodeActionsToOwningHubGroupWithPlainMachineIds() = runBlocking {
        val primary = RecordingPanes()
        val secondary = RecordingPanes()
        val namespaces = mutableListOf<String?>()
        val remembered = mutableListOf<Pair<String, PanesResponse>>()

        val secondaryGroup = "g01234567"
        val routed = routedTerminalPanes(
            available = flowOf(true),
            homeSpaceAvailable = flowOf(true),
            lists = { it != "unknown~gabcdef01" },
            supportsHomeSpace = { it == "desk" || it == "work~$secondaryGroup" },
            canWrite = { it != "ro~$secondaryGroup" },
            onPanesRead = { id, resp -> remembered += id to resp },
            use = { ns, block ->
                namespaces += ns
                val target = if (ns == null) primary else secondary
                block(target)
            },
        )

        assertTrue(routed.canWrite("desk"))
        assertFalse(routed.canWrite("ro~$secondaryGroup"))
        assertFalse(routed.lists("unknown~gabcdef01"))
        assertTrue(routed.supportsHomeSpace("desk"))
        assertTrue(routed.supportsHomeSpace("work~$secondaryGroup"))
        assertFalse(routed.supportsHomeSpace("legacy~gabcdef01"))

        // Primary hub calls
        routed.panes("desk")
        assertEquals(NewPaneTab("w9:p1", "pane:w9:p1", "w9:t1"), routed.openHomeShell("desk", reuse = true))
        assertEquals(PaneSplitResult("w1:p9", "pane:w1:p9"), routed.splitPane("desk", "w1:p1", PaneSplitDirection.Right))
        assertEquals(PaneAgentResult("sess-7"), routed.runAgentInPane("desk", "w1:p1", "claude"))

        // Secondary hub calls: namespace "g01234567", stripped machine id "work"
        val secondaryMachine = "work~$secondaryGroup"
        routed.panes(secondaryMachine)
        assertEquals(NewPaneTab("w9:p1", "pane:w9:p1", "w9:t1"), routed.openHomeShell(secondaryMachine, reuse = false, cwd = "~", kind = "herdr"))
        assertEquals(PaneSplitResult("w1:p9", "pane:w1:p9"), routed.splitPane(secondaryMachine, "w1:p2", PaneSplitDirection.Down))
        assertEquals(PaneAgentResult("sess-7"), routed.runAgentInPane(secondaryMachine, "w1:p2", "codex"))
        assertEquals(
            PaneGitResult("push", PaneGitResult.OUTCOME_PUSHED, "Pushed"),
            routed.gitPaneAction(secondaryMachine, PaneGitOp.Push, pane = "w1:p2", workspaceId = null, kind = "orca"),
        )
        routed.closeTab(secondaryMachine, "w1:t2", kind = "orca")
        routed.renameTab(secondaryMachine, "w1:t2", "deploy", kind = "orca")

        assertEquals(
            listOf(null, null, null, null, secondaryGroup, secondaryGroup, secondaryGroup, secondaryGroup, secondaryGroup, secondaryGroup, secondaryGroup),
            namespaces,
        )
        assertEquals(
            listOf("panes:desk", "openHome:desk:true:null:null", "split:desk:w1:p1:right", "agent:desk:w1:p1:claude"),
            primary.calls,
        )
        assertEquals(
            listOf(
                "panes:work",
                "openHome:work:false:~:herdr",
                "split:work:w1:p2:down",
                "agent:work:w1:p2:codex",
                "git:work:push:w1:p2:null:orca",
                "closeTab:work:w1:t2:orca",
                "renameTab:work:w1:t2:deploy:orca",
            ),
            secondary.calls,
        )
        // Remembered host abilities keep the namespaced machine id for UI lookups.
        assertEquals(listOf("desk", secondaryMachine), remembered.map { it.first })
    }
}
