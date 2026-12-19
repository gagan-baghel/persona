package persona.feature.agents.compareruns

import androidx.lifecycle.viewModelScope
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.CoreText
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AgentCreationService
import persona.core.contracts.api.AgentDirectories
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentStartRequest
import persona.core.contracts.api.AgentStartResult
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.api.WorktreeAdded
import persona.core.contracts.api.WorktreeStatus
import persona.core.domain.compareruns.CompareLaunchPhase
import persona.core.domain.compareruns.CompareRunPhase
import persona.core.domain.compareruns.CompareRunSpec
import persona.core.domain.compareruns.CompareRunsCodec
import persona.feature.agents.AgentCreationStore
import persona.feature.agents.AgentDefaults
import persona.feature.agents.AgentStartOperation
import persona.feature.agents.NewAgentViewModel
import persona.feature.agents.RecentSetup

@OptIn(ExperimentalCoroutinesApi::class)
class CompareRunsRunnerTest {
    private class Refused409(override val message: String) : Exception(message), HubCodedFailure {
        override val status: Int = 409
        override val code: String = "worktree_failed"
        override val delivered: String? = null
    }

    private class RecordingSender : MessageSender {
        override val outbox = MutableStateFlow<List<OutboxMessage>>(emptyList())
        val sent = mutableListOf<Triple<SessionKey, String, String>>()
        override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) {
            sent += Triple(session, text, clientMessageId)
        }
        override suspend fun retry(clientMessageId: String): Boolean = true
        override suspend fun discard(clientMessageId: String): Boolean = true
    }

    private class FakeCreationService : AgentCreationService {
        override val scope = "hub-1"
        val worktreeInFlight = AtomicInteger(0)
        val maxWorktreeConcurrency = AtomicInteger(0)
        val worktreeCalls = mutableListOf<String>()
        val startCalls = mutableListOf<Pair<AgentStartRequest, String>>()
        val operationCalls = mutableListOf<Pair<String, String>>()

        var onAddWorktree: suspend (branch: String) -> WorktreeAdded = { branch ->
            WorktreeAdded(path = "/wt/$branch", branch = branch)
        }
        var onStart: suspend (request: AgentStartRequest, opId: String) -> AgentStartResult = { req, _ ->
            AgentStartResult.Created(Session(machineId = req.machineId, sessionId = "s-${startCalls.size}", cwd = req.cwd))
        }
        var onOperation: suspend (opId: String, machineId: String) -> AgentStartResult = { _, _ ->
            AgentStartResult.Pending
        }

        override suspend fun launchers(machineId: String) = listOf(AgentLauncher("claude"))
        override suspend fun directories(machineId: String, path: String) = AgentDirectories(path = "/repo")
        override suspend fun worktreeStatus(machineId: String, cwd: String, kind: String?) =
            WorktreeStatus(path = "/repo", branch = "main", checkouts = "/wt")

        override suspend fun addWorktree(
            machineId: String,
            cwd: String,
            nameHint: String,
            branch: String,
            kind: String?,
        ): WorktreeAdded {
            val active = worktreeInFlight.incrementAndGet()
            maxWorktreeConcurrency.accumulateAndGet(active, ::maxOf)
            worktreeCalls += branch
            try {
                delay(10)
                return onAddWorktree(branch)
            } finally {
                worktreeInFlight.decrementAndGet()
            }
        }

        override suspend fun start(request: AgentStartRequest, operationId: String): AgentStartResult {
            startCalls += request to operationId
            return onStart(request, operationId)
        }

        override suspend fun operation(operationId: String): AgentStartResult = onOperation(operationId, "")
        override suspend fun operation(operationId: String, machineId: String): AgentStartResult {
            operationCalls += operationId to machineId
            return onOperation(operationId, machineId)
        }
    }

    private class MemoryNewAgentStore : AgentCreationStore {
        override suspend fun lastMachine(scope: String) = "m-1"
        override suspend fun defaults(scope: String, machine: String) = AgentDefaults("/repo", "claude")
        override suspend fun saveDefaults(scope: String, machine: String, value: AgentDefaults) {}
        override suspend fun pending(scope: String): AgentStartOperation? = null
        override suspend fun pending(scope: String, value: AgentStartOperation?) {}
        override suspend fun recentSetups(scope: String): List<RecentSetup> = emptyList()
        override suspend fun updateRecentSetups(scope: String, update: (List<RecentSetup>) -> List<RecentSetup>): List<RecentSetup> = update(emptyList())
    }

    private fun startInput(count: Int = 3, prompt: String = "Secret task words") = CompareStartInput(
        machineId = "m-1",
        cwd = "/repo",
        baseBranch = "persona/secret-task",
        worktreeNameHint = "secret-task",
        count = count,
        spec = CompareRunSpec(launcher = "claude", inlinePrompt = false),
        firstMessage = prompt,
        sessionNameHint = prompt,
        hasAttachments = false,
    )

    @Test fun worktreesRunSequentiallyAndPromptNeverReachesPersistedStorage() = runTest {
        val storage = InMemoryCompareGroupsStorage()
        val store = CompareRunsStore("hub-1", storage, this)
        val service = FakeCreationService()
        val sender = RecordingSender()
        val adopted = mutableListOf<Session>()
        val machines = MutableStateFlow(listOf(Machine("m-1", online = true)))
        val runner = CompareRunsRunner(
            scope = "hub-1",
            store = store,
            service = service,
            machines = machines,
            sender = sender,
            adopt = { adopted += it },
            coroutineScope = this,
            resolveFailure = { it.name },
        )

        val groupId = runner.start(startInput(count = 3, prompt = "TOP_SECRET_PROMPT_TEXT"))
        advanceUntilIdle()

        assertEquals(1, service.maxWorktreeConcurrency.get())
        assertEquals(
            listOf("persona/secret-task-1", "persona/secret-task-2", "persona/secret-task-3"),
            service.worktreeCalls,
        )
        assertEquals(3, service.startCalls.size)
        assertEquals(3, adopted.size)
        assertEquals(3, sender.sent.size)
        assertTrue(sender.sent.all { it.second == "TOP_SECRET_PROMPT_TEXT" })

        val persisted = storage.read("hub-1")
        assertEquals(1, persisted.size)
        assertEquals(groupId, persisted.first().id)
        val rawJson = CompareRunsCodec.encode(persisted)
        assertFalse("Prompt words must never be persisted", rawJson.contains("TOP_SECRET_PROMPT_TEXT"))
    }

    @Test fun refusedWorktreeFailsOnlyThatRunWhileRemainingRunsContinue() = runTest {
        val storage = InMemoryCompareGroupsStorage()
        val store = CompareRunsStore("hub-1", storage, this)
        val service = FakeCreationService().apply {
            onAddWorktree = { branch ->
                if (branch.endsWith("-1")) throw Refused409("branch already exists")
                WorktreeAdded(path = "/wt/$branch", branch = branch)
            }
        }
        val machines = MutableStateFlow(listOf(Machine("m-1", online = true)))
        val runner = CompareRunsRunner(
            scope = "hub-1",
            store = store,
            service = service,
            machines = machines,
            sender = null,
            adopt = {},
            coroutineScope = this,
            resolveFailure = { it.name },
        )

        val groupId = runner.start(startInput(count = 3))
        advanceUntilIdle()

        val group = store.group(groupId)!!
        assertEquals(CompareRunPhase.Failed, group.runs[0].phase)
        assertEquals("branch already exists", group.runs[0].error)
        assertEquals(CompareRunPhase.Launched, group.runs[1].phase)
        assertNotNull(group.runs[1].sid)
        assertEquals(CompareRunPhase.Launched, group.runs[2].phase)
        assertNotNull(group.runs[2].sid)
    }

    @Test fun offlineMachineAndScopeChangeFailRemainingWaitingRuns() = runTest {
        val storage = InMemoryCompareGroupsStorage()
        val store = CompareRunsStore("hub-1", storage, this)
        val machines = MutableStateFlow(listOf(Machine("m-1", online = true)))
        val service = FakeCreationService().apply {
            onAddWorktree = { branch ->
                if (branch.endsWith("-1")) {
                    machines.value = listOf(Machine("m-1", online = false))
                }
                WorktreeAdded(path = "/wt/$branch", branch = branch)
            }
        }
        val runner = CompareRunsRunner(
            scope = "hub-1",
            store = store,
            service = service,
            machines = machines,
            sender = null,
            adopt = {},
            coroutineScope = this,
            resolveFailure = { "CODE:${it.name}" },
        )

        val groupId = runner.start(startInput(count = 3))
        advanceUntilIdle()

        val group = store.group(groupId)!!
        assertEquals(CompareRunPhase.Launched, group.runs[0].phase)
        assertEquals(CompareRunPhase.Failed, group.runs[1].phase)
        assertEquals("CODE:Offline", group.runs[1].error)
        assertEquals(CompareRunPhase.Failed, group.runs[2].phase)
        assertEquals("CODE:Offline", group.runs[2].error)
    }

    @Test fun uncertainLaunchRefusesBlindRetryAndReconcilesViaOperationReceipt() = runTest {
        val storage = InMemoryCompareGroupsStorage()
        val store = CompareRunsStore("hub-1", storage, this)
        val sender = RecordingSender()
        val adopted = mutableListOf<Session>()
        val machines = MutableStateFlow(listOf(Machine("m-1", online = true)))
        val service = FakeCreationService().apply {
            onStart = { req, _ ->
                if (req.cwd.endsWith("-1")) AgentStartResult.Unknown
                else AgentStartResult.Rejected(CoreText(CoreText.Key.Verbatim, listOf("quota reached")))
            }
            onOperation = { _, _ ->
                AgentStartResult.Created(Session(machineId = "m-1", sessionId = "recovered-1", cwd = "/wt/persona/secret-task-1"))
            }
        }
        val runner = CompareRunsRunner(
            scope = "hub-1",
            store = store,
            service = service,
            machines = machines,
            sender = sender,
            adopt = { adopted += it },
            coroutineScope = this,
            resolveFailure = { it.name },
        )

        val groupId = runner.start(startInput(count = 2))
        advanceUntilIdle()

        // Run 1 is uncertain; retryRun MUST NOT send another POST /sessions!
        assertEquals(2, service.startCalls.size)
        runner.retryRun(groupId, 1)
        advanceUntilIdle()
        assertEquals(2, service.startCalls.size)

        // Read-only receipt check confirms Run 1 and sends the original first message once.
        val check = runner.checkLaunchReceipt(groupId, 1)
        assertTrue(check is CompareReceiptCheck.Confirmed)
        assertEquals(1, service.operationCalls.size)
        assertEquals("recovered-1", store.group(groupId)!!.runs[0].sid)
        assertEquals(1, adopted.size)
        assertEquals(1, sender.sent.size)

        // Run 2 had a definitive rejection; retryRun starts it in the SAME existing worktree (no extra addWorktree!).
        val worktreesBefore = service.worktreeCalls.size
        service.onStart = { req, _ ->
            AgentStartResult.Created(Session(machineId = req.machineId, sessionId = "retried-2", cwd = req.cwd))
        }
        runner.retryRun(groupId, 2)
        advanceUntilIdle()
        assertEquals(worktreesBefore, service.worktreeCalls.size)
        assertEquals(3, service.startCalls.size)
        assertEquals("retried-2", store.group(groupId)!!.runs[1].sid)
        assertEquals(CompareLaunchPhase.Ready, runner.launches.value[store.group(groupId)!!.runs[1].launch]?.phase)
    }

    @Test fun newAgentViewModelOffersRunsOnlyInWorktreeAndStartsCompare() = runTest {
        Dispatchers.setMain(StandardTestDispatcher(testScheduler))
        val captured = mutableListOf<CompareStartInput>()
        val service = FakeCreationService()
        val machines = MutableStateFlow(listOf(Machine("m-1", online = true)))
        val model = NewAgentViewModel(
            service = service,
            store = MemoryNewAgentStore(),
            machines = machines,
            onStartCompare = { input ->
                captured += input
                "cmp-99"
            },
        )
        try {
            advanceUntilIdle()
            assertTrue(model.state.value.worktreeOffered)
            assertFalse(model.state.value.runsOffered)

            model.inWorktree(true)
            assertTrue(model.state.value.runsOffered)
            assertEquals(1, model.state.value.runCount)

            model.runTimes(3)
            assertEquals(3, model.state.value.runCount)

            model.inWorktree(false)
            assertFalse(model.state.value.runsOffered)
            assertEquals(1, model.state.value.runCount)

            model.inWorktree(true)
            model.runTimes(4)
            model.prompt("Investigate flaky test")
            model.submit()
            advanceUntilIdle()

            assertEquals(1, captured.size)
            assertEquals(4, captured.first().count)
            assertEquals("m-1", captured.first().machineId)
            assertEquals("/repo", captured.first().cwd)
            assertEquals("Investigate flaky test", captured.first().firstMessage)
            assertEquals("cmp-99", model.state.value.startedCompareGroupId)
            assertEquals("", model.state.value.prompt)
            assertEquals(1, model.state.value.runTimes)

            model.compareOpened()
            assertNull(model.state.value.startedCompareGroupId)
        } finally {
            model.viewModelScope.cancel()
            Dispatchers.resetMain()
        }
    }
}
