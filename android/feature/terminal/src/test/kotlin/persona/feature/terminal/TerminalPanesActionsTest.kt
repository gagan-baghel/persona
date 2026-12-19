package persona.feature.terminal

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.toList
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlinx.serialization.json.JsonElement
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.ClaudeSetting
import persona.core.contracts.api.HerdrState
import persona.core.contracts.api.LauncherHealth
import persona.core.contracts.api.LauncherQuotaAnswer
import persona.core.contracts.api.MachineManagement
import persona.core.contracts.api.NewPaneTab
import persona.core.contracts.api.PaneAbilities
import persona.core.contracts.api.PaneAgentResult
import persona.core.contracts.api.PaneGitOp
import persona.core.contracts.api.PaneGitResult
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PaneItem
import persona.core.contracts.api.PaneSpace
import persona.core.contracts.api.PaneSplitDirection
import persona.core.contracts.api.PaneSplitResult
import persona.core.contracts.api.PaneTab
import persona.core.contracts.api.PanesResponse
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.api.TerminalPanes

@OptIn(ExperimentalCoroutinesApi::class)
class TerminalPanesActionsTest {
    private class FakePanes : TerminalPanes {
        override val available = MutableStateFlow(true)
        var writable = true
        var failMessage: String? = null
        var gate: CompletableDeferred<Unit>? = null
        val calls = mutableListOf<String>()
        var reads = 0

        override fun canWrite(machineId: String): Boolean = writable
        override suspend fun panes(machineId: String): PanesResponse {
            reads++
            return PanesResponse(
                listOf(
                    PaneHost(
                        kind = "herdr",
                        newTab = true,
                        abilities = PaneAbilities(rename = true, closePane = true, split = true, closeTab = true, git = true, runHere = true),
                        workspaces = listOf(PaneSpace("w1", "persona", branch = "main")),
                        tabs = listOf(PaneTab("w1:t1", "w1", "shell")),
                        panes = listOf(PaneItem("w1:p1", "pane:w1:p1", "w1:t1", "w1", foreground = "zsh")),
                    ),
                ),
            )
        }

        override suspend fun newTab(machineId: String, workspaceId: String, kind: String?, cwd: String?) = NewPaneTab("p", "pane:p")

        override suspend fun splitPane(machineId: String, pane: String, direction: PaneSplitDirection): PaneSplitResult {
            calls += "split:$machineId:$pane:${direction.wire}"
            gate?.await()
            failMessage?.let { throw IllegalStateException(it) }
            return PaneSplitResult("w1:p2", "pane:w1:p2")
        }

        override suspend fun runAgentInPane(machineId: String, pane: String, launcher: String): PaneAgentResult {
            calls += "agent:$machineId:$pane:$launcher"
            gate?.await()
            failMessage?.let { throw IllegalStateException(it) }
            return PaneAgentResult("sess-42")
        }

        override suspend fun gitPaneAction(
            machineId: String,
            op: PaneGitOp,
            pane: String?,
            workspaceId: String?,
            kind: String?,
        ): PaneGitResult {
            calls += "git:$machineId:${op.wire}:$pane:$workspaceId:$kind"
            gate?.await()
            failMessage?.let { throw IllegalStateException(it) }
            return PaneGitResult(op.wire, PaneGitResult.OUTCOME_PULLED, "Pulled the latest commits")
        }

        override suspend fun closeTab(machineId: String, tabId: String, kind: String?) {
            calls += "closeTab:$machineId:$tabId:$kind"
            gate?.await()
            failMessage?.let { throw IllegalStateException(it) }
        }

        override suspend fun renameTab(machineId: String, tabId: String, label: String, kind: String?) {
            calls += "renameTab:$machineId:$tabId:$label:$kind"
            gate?.await()
            failMessage?.let { throw IllegalStateException(it) }
        }
    }

    private class FakeSessions(machines: List<Machine>) : SessionsRepository {
        override val machines = MutableStateFlow(machines)
        override val sessions = MutableStateFlow(emptyList<Session>())
        var refreshes = 0
        override suspend fun refresh() { refreshes++ }
    }

    private class FakeMachines(var list: List<AgentLauncher> = emptyList(), var error: String? = null) : MachineManagement {
        override suspend fun launchers(machineId: String): List<AgentLauncher> {
            error?.let { throw IllegalStateException(it) }
            return list
        }
        override suspend fun launcherQuota(machineId: String, name: String, refresh: Boolean): LauncherQuotaAnswer = error("unused")
        override suspend fun reconnect(machineId: String) = Unit
        override suspend fun deploy(machineId: String) = Unit
        override suspend fun herdr(machineId: String): HerdrState = error("unused")
        override suspend fun startHerdr(machineId: String): HerdrState = error("unused")
        override suspend fun setEngine(machineId: String, engine: String): Machine = error("unused")
        override suspend fun claudeSettings(machineId: String): List<ClaudeSetting> = emptyList()
        override suspend fun setClaudeSetting(machineId: String, key: String, value: JsonElement): List<ClaudeSetting> = emptyList()
        override suspend fun codexSettings(machineId: String): List<ClaudeSetting> = emptyList()
        override suspend fun setCodexSetting(machineId: String, key: String, value: JsonElement): List<ClaudeSetting> = emptyList()
    }

    @Test fun splitAgentGitCloseAndRenameTabEmitEventsPreventDoubleTapAndRefresh() = runTest {
        Dispatchers.setMain(StandardTestDispatcher(testScheduler))
        try {
            val panes = FakePanes()
            val sessions = FakeSessions(listOf(Machine("desk", "Desk", online = true)))
            val machines = FakeMachines(
                listOf(
                    AgentLauncher("blocked-claude", agentType = "claude", displayName = "Blocked Claude", health = LauncherHealth(state = "blocked", error = "auth")),
                    AgentLauncher("claude", agentType = "claude", displayName = "Claude Code"),
                    AgentLauncher("codex-legacy", agentType = "codex"),
                    AgentLauncher("codex-here", agentType = "codex", displayName = "Codex", runHere = true),
                    AgentLauncher("claude-desktop", agentType = "claude", source = "claude_desktop", runHere = true),
                ),
            )
            val model = TerminalPanesViewModel(panes, sessions, machines)
            val events = mutableListOf<TerminalPanesEvent>()
            val collector = launch { model.events.toList(events) }

            // 1. Split with double-tap guard while in flight
            val gate = CompletableDeferred<Unit>()
            panes.gate = gate
            model.splitPane("desk", "w1:p1", PaneSplitDirection.Right, "persona"); runCurrent()
            assertTrue(model.acting.value)
            model.splitPane("desk", "w1:p1", PaneSplitDirection.Down, "persona"); runCurrent()
            assertEquals(listOf("split:desk:w1:p1:right"), panes.calls)
            gate.complete(Unit); panes.gate = null; runCurrent()
            assertFalse(model.acting.value)
            assertEquals(TerminalPanesEvent.SplitCreated("desk", "pane:w1:p2", "persona"), events.last())

            // 2. Load launchers for Run Agent Here filters desktop/non-runHere and sorts blocked last
            model.loadLaunchersForRunHere("desk"); runCurrent()
            val loaded = model.runHereLaunchers.value
            assertFalse(loaded.loading)
            assertNull(loaded.error)
            assertEquals(listOf("claude", "codex-here", "blocked-claude"), loaded.launchers.map { it.name })

            // 3. Run agent in pane refreshes sessions and emits session id
            model.runAgentInPane("desk", "w1:p1", "codex-here", "Codex"); runCurrent()
            assertEquals(TerminalPanesEvent.AgentStarted("desk", "sess-42", "Codex"), events.last())
            assertEquals(1, sessions.refreshes)

            // 4. Git action on pane and workspace
            model.runGitAction("desk", PaneGitOp.Pull, pane = "w1:p1"); runCurrent()
            assertEquals(
                TerminalPanesEvent.GitFinished(PaneGitOp.Pull, PaneGitResult("pull", PaneGitResult.OUTCOME_PULLED, "Pulled the latest commits")),
                events.last(),
            )
            model.runGitAction("desk", PaneGitOp.Fetch, workspaceId = "w1", kind = "herdr"); runCurrent()
            assertTrue(panes.calls.contains("git:desk:fetch:null:w1:herdr"))

            // 5. Rename tab validates blank and >80 chars locally, collapses valid label
            val callsBeforeInvalid = panes.calls.size
            model.renameTab("desk", "w1:t1", "   \n  ", "herdr"); runCurrent()
            model.renameTab("desk", "w1:t1", "x".repeat(81), "herdr"); runCurrent()
            assertEquals(callsBeforeInvalid, panes.calls.size)
            model.renameTab("desk", "w1:t1", "  build \n logs ", "herdr"); runCurrent()
            assertEquals("renameTab:desk:w1:t1:build logs:herdr", panes.calls.last())
            assertEquals(TerminalPanesEvent.TabRenamed, events.last())

            // 6. Close tab refreshes sessions
            model.closeTab("desk", "w1:t1", "herdr"); runCurrent()
            assertEquals("closeTab:desk:w1:t1:herdr", panes.calls.last())
            assertEquals(TerminalPanesEvent.TabClosed, events.last())
            assertEquals(2, sessions.refreshes)

            // 7. Error events propagate cleanly
            panes.failMessage = "pane is busy"
            model.splitPane("desk", "w1:p1", PaneSplitDirection.Down, "persona"); runCurrent()
            assertEquals(TerminalPanesEvent.SplitFailed("pane is busy"), events.last())
            model.runAgentInPane("desk", "w1:p1", "claude"); runCurrent()
            assertEquals(TerminalPanesEvent.AgentStartFailed("pane is busy"), events.last())
            model.runGitAction("desk", PaneGitOp.Push, pane = "w1:p1"); runCurrent()
            assertEquals(TerminalPanesEvent.GitFailed(PaneGitOp.Push, "pane is busy"), events.last())
            model.closeTab("desk", "w1:t1", "herdr"); runCurrent()
            assertEquals(TerminalPanesEvent.CloseTabFailed("pane is busy"), events.last())
            model.renameTab("desk", "w1:t1", "ok", "herdr"); runCurrent()
            assertEquals(TerminalPanesEvent.RenameTabFailed("pane is busy"), events.last())

            collector.cancel()
        } finally {
            Dispatchers.resetMain()
        }
    }

    @Test fun readOnlyDeviceMarksMachinesNonWritable() = runTest {
        Dispatchers.setMain(StandardTestDispatcher(testScheduler))
        try {
            val panes = FakePanes().apply { writable = false }
            val sessions = FakeSessions(listOf(Machine("desk", "Desk", online = true)))
            val model = TerminalPanesViewModel(panes, sessions)
            model.refresh(); runCurrent()
            assertFalse(model.state.value.machines.single().canWrite)
        } finally {
            Dispatchers.resetMain()
        }
    }
}
