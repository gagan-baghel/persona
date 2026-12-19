package persona.spacepro

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.CoreText
import persona.core.contracts.Machine
import persona.core.contracts.ServiceTier
import persona.core.contracts.Session
import persona.core.contracts.SessionCapabilities
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AgentCreationService
import persona.core.contracts.api.AgentDirectories
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.AgentStartRequest
import persona.core.contracts.api.AgentStartResult
import persona.core.contracts.api.AssistantLaunchers
import persona.core.contracts.api.ChatAction
import persona.core.contracts.api.ChatActionResult
import persona.core.contracts.api.ChatActions
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.LauncherModels
import persona.core.domain.models.SessionSpeed
import persona.spacepro.state.SpatialAgentModesModel
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.WorkspaceMode
import persona.spacepro.state.toDetachedAgentWindowSlice

@OptIn(ExperimentalCoroutinesApi::class)
class SpaceProWave15AgentModesTest {

    private class FakeChatActions : ChatActions {
        val executed = mutableListOf<Pair<SessionKey, ChatAction>>()
        val verified = mutableListOf<Pair<SessionKey, ChatAction>>()
        var nextResult: ChatActionResult = ChatActionResult.ModesDone(ChatActionResult.APPLIED_NOW)
        var verifyResult: ChatActionResult = ChatActionResult.Done
        var executeGate: CompletableDeferred<Unit>? = null

        override suspend fun isMuted(session: Session): Boolean = false

        override suspend fun execute(session: Session, action: ChatAction): ChatActionResult {
            executeGate?.await()
            executed += session.key to action
            return nextResult
        }

        override suspend fun verify(session: Session, action: ChatAction): ChatActionResult {
            verified += session.key to action
            return verifyResult
        }
    }

    private class FakeAgentCreationService(
        private val launchers: List<AgentLauncher> = listOf(
            AgentLauncher(name = "claude", displayName = "Claude Code", agentType = "claude"),
            AgentLauncher(name = "codex", displayName = "Codex", agentType = "codex"),
        ),
        private val modelsByLauncher: Map<String, LauncherModels> = mapOf(
            "claude" to SpatialAgentModesModel.demoModelsFor("claude"),
            "codex" to SpatialAgentModesModel.demoModelsFor("codex"),
        ),
    ) : AgentCreationService {
        override val scope: String = "test-hub"
        var launcherCalls: Int = 0
        var modelCalls: Int = 0
        var modelGate: CompletableDeferred<Unit>? = null

        override suspend fun launchers(machineId: String): List<AgentLauncher> {
            launcherCalls += 1
            return launchers
        }

        override suspend fun launcherList(machineId: String): AssistantLaunchers =
            AssistantLaunchers(launchers(machineId))

        override suspend fun launcherList(machineId: String, host: String?): AssistantLaunchers =
            AssistantLaunchers(launchers(machineId))

        override suspend fun directories(machineId: String, path: String): AgentDirectories =
            AgentDirectories(path = path, entries = emptyList())

        override suspend fun start(request: AgentStartRequest, operationId: String): AgentStartResult =
            AgentStartResult.Unknown

        override suspend fun operation(operationId: String): AgentStartResult =
            AgentStartResult.Unknown

        override suspend fun launcherModels(machineId: String, launcher: String, refresh: Boolean): LauncherModels? =
            launcherModels(machineId, launcher, refresh, null)

        override suspend fun launcherModels(
            machineId: String,
            launcher: String,
            refresh: Boolean,
            host: String?,
        ): LauncherModels? {
            modelGate?.await()
            modelCalls += 1
            return modelsByLauncher[launcher]
        }
    }

    private fun claudeAgent(
        sessionId: String = "claude-1",
        status: String = "done",
        state: String = "idle",
        permissionMode: String = "default",
        model: String = "claude-opus-4-6",
        effort: String = "high",
        ultracode: Boolean? = false,
        ultracodeLostAt: String? = null,
        serviceTier: String? = "default",
        serviceTiers: List<ServiceTier> = listOf(
            ServiceTier(id = "default", name = "Standard"),
            ServiceTier(id = "priority", name = "Fast"),
        ),
        assistant: Boolean = false,
        archived: Boolean = false,
    ): Session = Session(
        machineId = "mac-1",
        sessionId = sessionId,
        title = "SpacePro Engine",
        agent = "claude",
        launcher = "claude",
        status = status,
        state = state,
        permissionMode = permissionMode,
        model = model,
        requestedModel = model,
        effort = effort,
        ultracode = ultracode,
        ultracodeLostAt = ultracodeLostAt,
        serviceTier = serviceTier,
        serviceTiers = serviceTiers,
        assistant = assistant,
        archived = archived,
        paneId = "herdr:pane-1",
    )

    private fun newLiveController(
        scope: CoroutineScope,
        sessions: List<Session>,
        chatActions: ChatActions = FakeChatActions(),
        creationService: AgentCreationService = FakeAgentCreationService(),
    ): SpatialAppController {
        val controller = SpatialAppController(scope)
        controller.chatActionsOverrideForTest = chatActions
        controller.creationServiceOverrideForTest = creationService
        controller.seedTestStateForTest(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubId = "hub-1",
                    hubAddress = "https://hub.example.test",
                    connectionState = ConnectionState.Online,
                ),
                machines = listOf(Machine(id = "mac-1", name = "Mac Studio", online = true)),
                sessions = sessions,
            ),
        )
        return controller
    }

    @Test
    fun everydayAssistantAndArchivedAgentsNeverExposeModeControls() {
        val assistant = claudeAgent(sessionId = "asst-1", assistant = true)
        val archived = claudeAgent(sessionId = "arch-1", archived = true)
        val agent = claudeAgent(sessionId = "agent-1")

        assertFalse(SpatialAgentModesModel.isModePanelAvailable(assistant))
        assertFalse(SpatialAgentModesModel.isModePanelAvailable(archived))
        assertTrue(SpatialAgentModesModel.isModePanelAvailable(agent))
        assertTrue(SpatialAgentModesModel.permissionModeOptions(assistant).isEmpty())
        assertTrue(SpatialAgentModesModel.permissionModeOptions(archived).isEmpty())
        assertTrue("bypassPermissions" in SpatialAgentModesModel.permissionModeOptions(agent))
        assertTrue(SpatialAgentModesModel.requiresElevatedConfirmation(agent, "bypassPermissions"))
        assertFalse(SpatialAgentModesModel.requiresElevatedConfirmation(agent, "acceptEdits"))
        assertFalse(SpatialAgentModesModel.requiresElevatedConfirmation(agent, "auto"))

        // Non-Claude companion runtime `auto` may degrade to bypass -> MUST require elevated confirmation (Astra P1-#1).
        val agy = claudeAgent(sessionId = "agy-1").copy(agent = "agy", launcher = "agy", sourceKind = "runtime")
        assertTrue(SpatialAgentModesModel.requiresElevatedConfirmation(agy, "auto"))
        assertTrue(SpatialAgentModesModel.requiresElevatedConfirmation(agy, "bypassPermissions"))
    }

    @Test
    fun permissionModeSwitchSendsModesAndRecordsAppliedFeedback() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val agent = claudeAgent()
        val chatActions = FakeChatActions().apply {
            nextResult = ChatActionResult.ModesDone(ChatActionResult.APPLIED_RESTART)
        }
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(agent), chatActions = chatActions)

        controller.setAgentPermissionMode(agent.key, "plan")
        advanceUntilIdle()

        assertEquals(1, chatActions.executed.size)
        assertEquals(ChatAction.Modes(permissionMode = "plan"), chatActions.executed.single().second)
        assertEquals(ChatActionResult.APPLIED_RESTART, controller.state.value.agentModes.feedbackFor(agent.key)?.applied)
        assertNull(controller.state.value.agentModes.errorFor(agent.key))
    }

    @Test
    fun assistantSessionRejectsModeMutationsEvenIfInvokedDirectly() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val assistant = claudeAgent(sessionId = "asst-1", assistant = true)
        val chatActions = FakeChatActions()
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(assistant), chatActions = chatActions)

        controller.setAgentPermissionMode(assistant.key, "plan")
        controller.setAgentModelAndEffort(assistant.key, "claude-sonnet-4-6", "medium")
        controller.setAgentEffortOnly(assistant.key, "low")
        controller.setAgentSpeedTier(assistant.key, SessionSpeed.FAST)
        controller.setAgentUltracode(assistant.key, true)
        advanceUntilIdle()

        assertTrue(chatActions.executed.isEmpty())
    }

    @Test
    fun speedTierAndUltracodeAlwaysSendStandaloneRequests() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val agent = claudeAgent(ultracode = false, serviceTier = "default")
        val chatActions = FakeChatActions()
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(agent), chatActions = chatActions)

        controller.setAgentSpeedTier(agent.key, SessionSpeed.FAST)
        advanceUntilIdle()
        controller.setAgentUltracode(agent.key, true)
        advanceUntilIdle()

        assertEquals(2, chatActions.executed.size)
        val speedAction = chatActions.executed[0].second as ChatAction.Modes
        assertEquals("priority", speedAction.serviceTier)
        assertNull(speedAction.model)
        assertNull(speedAction.permissionMode)
        assertNull(speedAction.effort)
        assertNull(speedAction.ultracode)

        val ultraAction = chatActions.executed[1].second as ChatAction.Modes
        assertEquals(true, ultraAction.ultracode)
        assertNull(ultraAction.serviceTier)
        assertNull(ultraAction.model)
        assertNull(ultraAction.permissionMode)
    }

    @Test
    fun modelSwitchRespectsBusyGuardAndExecutesModelThenEffortPlan() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val working = claudeAgent(sessionId = "busy-1", status = "working", state = "working")
        val idle = claudeAgent(sessionId = "idle-1", status = "done", state = "idle", model = "claude-opus-4-6", effort = "high")
        val chatActions = FakeChatActions()
        val creation = FakeAgentCreationService()
        val controller = newLiveController(
            CoroutineScope(dispatcher),
            listOf(working, idle),
            chatActions = chatActions,
            creationService = creation,
        )

        controller.prepareAgentModes(idle.key)
        advanceUntilIdle()
        assertNotNull(controller.state.value.agentModes.modelListFor("mac-1", "claude").list)

        // Foreground working session MUST NOT dispatch /model while busy.
        controller.setAgentModelAndEffort(working.key, "claude-sonnet-4-6", "medium")
        advanceUntilIdle()
        assertTrue(chatActions.executed.isEmpty())

        // Idle session switches model then effort sequentially.
        controller.setAgentModelAndEffort(idle.key, "claude-sonnet-4-6", "medium")
        advanceUntilIdle()
        assertEquals(
            listOf(
                ChatAction.Modes(model = "claude-sonnet-4-6"),
                ChatAction.Modes(effort = "medium"),
            ),
            chatActions.executed.map { it.second },
        )
    }

    @Test
    fun codexAttachAndEffortOnlyWorkWithinDeclaredCapabilities() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val codex = Session(
            machineId = "mac-1",
            sessionId = "codex-1",
            title = "Codex Thread",
            agent = "codex",
            launcher = "codex",
            status = "done",
            state = "idle",
            sourceKind = "codex_app_server",
            attached = false,
            efforts = listOf("low", "medium", "high"),
            effort = "medium",
            capabilities = SessionCapabilities(read = true, send = true, attach = true, modes = false),
        )
        val chatActions = FakeChatActions().apply { nextResult = ChatActionResult.Done }
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(codex), chatActions = chatActions)

        assertTrue(SpatialAgentModesModel.isModePanelAvailable(codex))
        assertTrue(SpatialAgentModesModel.permissionModeOptions(codex).isEmpty())
        assertEquals(listOf("low", "medium", "high"), SpatialAgentModesModel.effortOptions(codex, null))

        controller.attachAgentSession(codex.key)
        advanceUntilIdle()
        controller.setAgentEffortOnly(codex.key, "high")
        advanceUntilIdle()

        assertEquals(
            listOf(ChatAction.Attach, ChatAction.Modes(effort = "high")),
            chatActions.executed.map { it.second },
        )
    }

    @Test
    fun uncertainModeWriteLocksRetryUntilVerifyOrSnapshotConfirms() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val agent = claudeAgent()
        val chatActions = FakeChatActions().apply {
            nextResult = ChatActionResult.Unknown
            verifyResult = ChatActionResult.Unknown
        }
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(agent), chatActions = chatActions)

        controller.setAgentPermissionMode(agent.key, "acceptEdits")
        advanceUntilIdle()
        assertTrue(controller.state.value.agentModes.isUncertain(SpatialAgentModesModel.OP_MODES, agent.key))
        assertEquals(SpatialAgentModesModel.UNCERTAIN_ERROR_CODE, controller.state.value.agentModes.errorFor(agent.key))

        // Retrying another mode mutation while uncertain is blocked.
        chatActions.nextResult = ChatActionResult.Done
        controller.setAgentPermissionMode(agent.key, "plan")
        advanceUntilIdle()
        assertEquals(1, chatActions.executed.size)

        // Failed verify keeps lock intact.
        controller.verifyUncertainAgentMode(agent.key)
        advanceUntilIdle()
        assertTrue(controller.state.value.agentModes.isUncertain(SpatialAgentModesModel.OP_MODES, agent.key))

        // Confirmed verify clears lock and error.
        chatActions.verifyResult = ChatActionResult.Done
        controller.verifyUncertainAgentMode(agent.key)
        advanceUntilIdle()
        assertFalse(controller.state.value.agentModes.isUncertain(SpatialAgentModesModel.OP_MODES, agent.key))
        assertNull(controller.state.value.agentModes.errorFor(agent.key))
    }

    @Test
    fun authoritativeSnapshotClearsUncertainModeLockAndStoppedClaudeSavesForResume() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val stoppedClaude = claudeAgent(sessionId = "stopped-1", status = "offline", state = "offline", permissionMode = "default")
        val chatActions = FakeChatActions().apply { nextResult = ChatActionResult.Unknown }
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(stoppedClaude), chatActions = chatActions)

        assertTrue(SpatialAgentModesModel.isModePanelAvailable(stoppedClaude))
        controller.setAgentPermissionMode(stoppedClaude.key, "plan")
        advanceUntilIdle()
        assertTrue(controller.state.value.agentModes.isUncertain(SpatialAgentModesModel.OP_MODES, stoppedClaude.key))

        // Authoritative snapshot confirming permissionMode == "plan" clears uncertain lock automatically.
        controller.reconcileLiveSnapshotForTest(sessions = listOf(stoppedClaude.copy(permissionMode = "plan")))
        assertFalse(controller.state.value.agentModes.isUncertain(SpatialAgentModesModel.OP_MODES, stoppedClaude.key))
        assertNull(controller.state.value.agentModes.errorFor(stoppedClaude.key))
    }

    @Test
    fun failedModeChangeSurfacesErrorAndDetachedSliceScopesModeStatePerSession() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val a1 = claudeAgent(sessionId = "a1")
        val a2 = claudeAgent(sessionId = "a2")
        val chatActions = FakeChatActions().apply {
            nextResult = ChatActionResult.Failed(CoreText.plain("Mode rejected by node"))
        }
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(a1, a2), chatActions = chatActions)

        controller.setAgentPermissionMode(a1.key, "acceptEdits")
        advanceUntilIdle()
        assertEquals("Mode rejected by node", controller.state.value.agentModes.errorFor(a1.key))
        assertNull(controller.state.value.agentModes.errorFor(a2.key))

        val sliceA1 = controller.state.value.toDetachedAgentWindowSlice(a1.key)
        val sliceA2 = controller.state.value.toDetachedAgentWindowSlice(a2.key)
        assertEquals("Mode rejected by node", sliceA1.agentModes.errorFor(a1.key))
        assertNull(sliceA2.agentModes.errorFor(a1.key))
        assertNull(sliceA2.agentModes.errorFor(a2.key))

        controller.dismissAgentModeError(a1.key)
        assertNull(controller.state.value.agentModes.errorFor(a1.key))
    }

    @Test
    fun hubTeardownDropsStaleInFlightCatalogAndModeResponses() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val agent = claudeAgent()
        val modelGate = CompletableDeferred<Unit>()
        val execGate = CompletableDeferred<Unit>()
        val chatActions = FakeChatActions().apply { executeGate = execGate }
        val creation = FakeAgentCreationService().apply { this.modelGate = modelGate }
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(agent), chatActions = chatActions, creationService = creation)

        controller.prepareAgentModes(agent.key)
        controller.setAgentPermissionMode(agent.key, "plan")
        runCurrent()
        assertTrue(controller.state.value.agentModes.isBusy(agent.key))

        // Switch/disconnect hub before responses arrive -> in-flight jobs cancelled & state cleared cleanly.
        controller.teardownActiveHubForTest()
        modelGate.complete(Unit)
        execGate.complete(Unit)
        advanceUntilIdle()

        assertTrue(controller.state.value.agentModes.busySessionKeys.isEmpty())
        assertTrue(controller.state.value.agentModes.modelsByLauncherKey.isEmpty())
        assertTrue(controller.state.value.agentModes.feedbackBySession.isEmpty())
    }

    @Test
    fun acknowledgedBypassEscalationAllowsImmediateDowngradeBeforeSnapshotArrives() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val agent = claudeAgent(permissionMode = "default").copy(bypassAvailable = true)
        val chatActions = FakeChatActions().apply {
            nextResult = ChatActionResult.ModesDone(ChatActionResult.APPLIED_NOW)
        }
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(agent), chatActions = chatActions)

        controller.setAgentPermissionMode(agent.key, "bypassPermissions")
        advanceUntilIdle()
        assertEquals("bypassPermissions", controller.state.value.sessions.first { it.key == agent.key }.permissionMode)

        // Immediately downgrading back to default BEFORE any Hub snapshot arrives MUST dispatch!
        controller.setAgentPermissionMode(agent.key, "default")
        advanceUntilIdle()
        assertEquals(
            listOf(
                ChatAction.Modes(permissionMode = "bypassPermissions"),
                ChatAction.Modes(permissionMode = "default"),
            ),
            chatActions.executed.map { it.second },
        )
        assertEquals("default", controller.state.value.sessions.first { it.key == agent.key }.permissionMode)
    }

    @Test
    fun queuedBypassKeepsRunningModeSelectedAndVerifyReportsRestart() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val queued = claudeAgent(permissionMode = "default").copy(bypassPending = true)
        val chatActions = FakeChatActions().apply {
            nextResult = ChatActionResult.Unknown
            verifyResult = ChatActionResult.Done
        }
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(queued), chatActions = chatActions)

        // Queued bypass must keep activePermissionMode == "default" (never masquerade as active bypass).
        assertEquals("default", SpatialAgentModesModel.activePermissionMode(queued))

        // Cancelling queued bypass by sending running mode "default" is allowed!
        controller.setAgentPermissionMode(queued.key, "default")
        advanceUntilIdle()
        assertEquals(1, chatActions.executed.size)
        assertEquals(ChatAction.Modes(permissionMode = "default"), chatActions.executed.single().second)

        // Verify on an uncertain bypassPermissions row with bypassPending == true reports APPLIED_RESTART.
        val agent2 = claudeAgent(sessionId = "c2", permissionMode = "default").copy(bypassPending = true)
        val chat2 = FakeChatActions().apply {
            nextResult = ChatActionResult.Unknown
            verifyResult = ChatActionResult.Done
        }
        val controller2 = newLiveController(CoroutineScope(dispatcher), listOf(agent2), chatActions = chat2)
        controller2.setAgentPermissionMode(agent2.key, "bypassPermissions")
        advanceUntilIdle()
        controller2.verifyUncertainAgentMode(agent2.key)
        advanceUntilIdle()
        assertEquals(ChatActionResult.APPLIED_RESTART, controller2.state.value.agentModes.feedbackFor(agent2.key)?.applied)
    }

    @Test
    fun ultracodeFeatureGateAndQueuedEnableCancellationFollowProtocol() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val unobserved = claudeAgent(ultracode = null)
        assertFalse(SpatialAgentModesModel.canToggleUltracode(unobserved, emptySet()))
        assertTrue(SpatialAgentModesModel.canToggleUltracode(unobserved, setOf(SpatialAgentModesModel.ULTRACODE_FEATURE)))

        // Observed false + pending true => queued enable; UI target is ON, next tap sends `false` to cancel queue!
        val queuedEnable = claudeAgent(ultracode = false).copy(ultracodePending = true)
        assertTrue(SpatialAgentModesModel.effectiveUltracodeTarget(queuedEnable))
        assertFalse(SpatialAgentModesModel.nextUltracodeWireValue(queuedEnable))

        val chatActions = FakeChatActions().apply { nextResult = ChatActionResult.ModesDone(ChatActionResult.APPLIED_NOW) }
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(queuedEnable), chatActions = chatActions)
        controller.setAgentUltracode(queuedEnable.key, SpatialAgentModesModel.nextUltracodeWireValue(queuedEnable))
        advanceUntilIdle()
        assertEquals(ChatAction.Modes(ultracode = false), chatActions.executed.single().second)
    }

    @Test
    fun multiStepPartialFailurePreservesCommittedModelAndSurfacesPartialNotice() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val idle = claudeAgent(model = "claude-opus-4-6", effort = "high")
        var callIndex = 0
        val chatActions = object : ChatActions {
            override suspend fun isMuted(session: Session): Boolean = false
            override suspend fun verify(session: Session, action: ChatAction): ChatActionResult = ChatActionResult.Done
            override suspend fun execute(session: Session, action: ChatAction): ChatActionResult {
                callIndex += 1
                return if (callIndex == 1) {
                    ChatActionResult.ModesDone(ChatActionResult.APPLIED_NOW)
                } else {
                    ChatActionResult.Failed(CoreText.plain("Effort rejected"))
                }
            }
        }
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(idle), chatActions = chatActions)
        controller.prepareAgentModes(idle.key)
        advanceUntilIdle()

        controller.setAgentModelAndEffort(idle.key, "claude-sonnet-4-6", "low")
        advanceUntilIdle()

        assertEquals("claude-sonnet-4-6", controller.state.value.sessions.first { it.key == idle.key }.model)
        assertTrue(controller.state.value.agentModes.hasPartialNotice(idle.key))
        assertEquals("Effort rejected", controller.state.value.agentModes.errorFor(idle.key))
    }

    @Test
    fun forcedCatalogRefreshDiscardsObsoleteOverlappingResponse() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val agent = claudeAgent()
        val firstGate = CompletableDeferred<Unit>()
        val secondGate = CompletableDeferred<Unit>()
        var modelReqCount = 0
        val creation = object : AgentCreationService {
            override val scope: String = "test-hub"
            override suspend fun launchers(machineId: String) = SpatialAgentModesModel.demoLaunchers()
            override suspend fun launcherList(machineId: String) = AssistantLaunchers(SpatialAgentModesModel.demoLaunchers())
            override suspend fun launcherList(machineId: String, host: String?) = AssistantLaunchers(SpatialAgentModesModel.demoLaunchers())
            override suspend fun directories(machineId: String, path: String) = AgentDirectories(path = path, entries = emptyList())
            override suspend fun start(request: AgentStartRequest, operationId: String) = AgentStartResult.Unknown
            override suspend fun operation(operationId: String) = AgentStartResult.Unknown
            override suspend fun launcherModels(machineId: String, launcher: String, refresh: Boolean) =
                launcherModels(machineId, launcher, refresh, null)
            override suspend fun launcherModels(machineId: String, launcher: String, refresh: Boolean, host: String?): LauncherModels {
                val n = ++modelReqCount
                if (n == 1) {
                    firstGate.await()
                    return LauncherModels(agent = "claude", models = listOf(AgentModel(id = "stale-model", name = "Stale")))
                }
                secondGate.await()
                return LauncherModels(agent = "claude", models = listOf(AgentModel(id = "fresh-model", name = "Fresh")))
            }
        }
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(agent), creationService = creation)
        controller.prepareAgentModes(agent.key, forceRefresh = false)
        runCurrent()
        controller.prepareAgentModes(agent.key, forceRefresh = true)
        runCurrent()

        // Newer refresh finishes first, then obsolete first refresh finishes later -> MUST NOT overwrite fresh models!
        secondGate.complete(Unit)
        advanceUntilIdle()
        firstGate.complete(Unit)
        advanceUntilIdle()

        val loaded = controller.state.value.agentModes.modelListFor("mac-1", "claude").list
        assertEquals(listOf("fresh-model"), loaded?.models?.map { it.id })
    }

    @Test
    fun starredPlaceholderStubCannotExposeLiveModeControls() {
        val stub = Session(
            machineId = "mac-1",
            sessionId = "stub-1",
            title = "Starred Archived Agent",
            status = "done",
            assistant = false,
            capabilities = SessionCapabilities(read = true, send = false, modes = false, model = false),
        )
        assertFalse(SpatialAgentModesModel.isModePanelAvailable(stub))
        assertFalse(SpatialAgentModesModel.isModePanelAvailable(claudeAgent(), isPreservedStub = true))
    }

    @Test
    fun degradedAutoReconcilesUncertainWriteAndPreservesDegradedState() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val agent = claudeAgent(permissionMode = "default")
        val chatActions = FakeChatActions().apply { nextResult = ChatActionResult.Unknown }
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(agent), chatActions = chatActions)

        // Ambiguous Auto write locks OP_MODES.
        controller.setAgentPermissionMode(agent.key, "auto")
        advanceUntilIdle()
        assertTrue(controller.state.value.agentModes.isUncertain(SpatialAgentModesModel.OP_MODES, agent.key))

        // Server resolves Auto to bypassPermissions + autoDegraded=true -> lock MUST reconcile & allow immediate downgrade!
        controller.reconcileLiveSnapshotForTest(
            sessions = listOf(agent.copy(permissionMode = "bypassPermissions", autoDegraded = true)),
        )
        assertFalse(controller.state.value.agentModes.isUncertain(SpatialAgentModesModel.OP_MODES, agent.key))

        chatActions.nextResult = ChatActionResult.ModesDone(ChatActionResult.APPLIED_NOW)
        controller.setAgentPermissionMode(agent.key, "default")
        advanceUntilIdle()
        assertEquals(2, chatActions.executed.size)
        assertEquals("default", (chatActions.executed.last().second as ChatAction.Modes).permissionMode)
    }

    @Test
    fun listedPermissionModesRespectCanSwitchListedModesGate() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val offlineListed = claudeAgent(sessionId = "codex-off", status = "offline", state = "offline").copy(
            agent = "codex",
            sourceKind = "runtime",
            capabilities = SessionCapabilities(read = true, send = true, permissionModes = listOf("default", "bypassPermissions")),
        )
        val readOnlyListed = claudeAgent(sessionId = "codex-ro", status = "done", state = "idle").copy(
            agent = "codex",
            sourceKind = "runtime",
            capabilities = SessionCapabilities(read = true, send = false, permissionModes = listOf("default", "bypassPermissions")),
        )
        assertTrue(SpatialAgentModesModel.permissionModeOptions(offlineListed).isEmpty())
        assertTrue(SpatialAgentModesModel.permissionModeOptions(readOnlyListed).isEmpty())

        val chatActions = FakeChatActions()
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(offlineListed, readOnlyListed), chatActions = chatActions)
        controller.setAgentPermissionMode(offlineListed.key, "bypassPermissions")
        controller.setAgentPermissionMode(readOnlyListed.key, "bypassPermissions")
        advanceUntilIdle()
        assertTrue(chatActions.executed.isEmpty())
    }

    @Test
    fun verifiedBypassAllowsImmediateDowngradeAndReportsRestartWhenQueued() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        // Terminal Claude session without bypassAvailable -> bypass restarts into pending bypass!
        val agent = claudeAgent(permissionMode = "default").copy(bypassAvailable = false)
        val chatActions = FakeChatActions().apply {
            nextResult = ChatActionResult.Unknown
            verifyResult = ChatActionResult.Done
        }
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(agent), chatActions = chatActions)

        controller.setAgentPermissionMode(agent.key, "bypassPermissions")
        advanceUntilIdle()
        assertTrue(controller.state.value.agentModes.isUncertain(SpatialAgentModesModel.OP_MODES, agent.key))

        // Verify returns Done without an immediate snapshot yet -> MUST report APPLIED_RESTART AND mark bypassPending
        // so immediate downgrade to "default" is NOT dropped by the equality guard!
        controller.verifyUncertainAgentMode(agent.key)
        advanceUntilIdle()
        assertEquals(ChatActionResult.APPLIED_RESTART, controller.state.value.agentModes.feedbackFor(agent.key)?.applied)
        assertTrue(controller.state.value.sessions.single().bypassPending)

        chatActions.nextResult = ChatActionResult.ModesDone(ChatActionResult.APPLIED_NOW)
        controller.setAgentPermissionMode(agent.key, "default")
        advanceUntilIdle()
        assertEquals(2, chatActions.executed.size)
        assertEquals("default", (chatActions.executed.last().second as ChatAction.Modes).permissionMode)
    }

    @Test
    fun ultracodeQueuedDoneAndCancellationUncertaintyDoNotFalselyConfirm() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val agent = claudeAgent(ultracode = false).copy(ultracodePending = false)
        val chatActions = FakeChatActions().apply {
            // Real server returns {ok: true} -> ChatActionResult.Done (no explicit `applied` string).
            nextResult = ChatActionResult.Done
        }
        val controller = newLiveController(
            CoroutineScope(dispatcher),
            listOf(agent),
            chatActions = chatActions,
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(hubFeatures = setOf(SpatialAgentModesModel.ULTRACODE_FEATURE)),
        )

        // Enabling ultracode with plain Done MUST mark queued (ultracodePending = true), NOT falsely overwrite ultracode=true!
        controller.setAgentUltracode(agent.key, true)
        advanceUntilIdle()
        assertEquals(SpatialAgentModesModel.APPLIED_QUEUED, controller.state.value.agentModes.feedbackFor(agent.key)?.applied)
        assertEquals(false, controller.state.value.sessions.single().ultracode)
        assertTrue(controller.state.value.sessions.single().ultracodePending)

        // Now cancel the queued enable -> ambiguous timeout MUST keep OP_MODES locked (NOT falsely match unchanged ultracode=false!).
        chatActions.nextResult = ChatActionResult.Unknown
        controller.setAgentUltracode(agent.key, false)
        advanceUntilIdle()
        assertTrue(controller.state.value.agentModes.isUncertain(SpatialAgentModesModel.OP_MODES, agent.key))

        // Snapshot still showing ultracodePending=true MUST NOT clear the cancellation lock.
        controller.reconcileLiveSnapshotForTest(sessions = listOf(agent.copy(ultracode = false, ultracodePending = true)))
        assertTrue(controller.state.value.agentModes.isUncertain(SpatialAgentModesModel.OP_MODES, agent.key))

        // Snapshot clearing ultracodePending=false confirms cancellation!
        controller.reconcileLiveSnapshotForTest(sessions = listOf(agent.copy(ultracode = false, ultracodePending = false)))
        assertFalse(controller.state.value.agentModes.isUncertain(SpatialAgentModesModel.OP_MODES, agent.key))
    }

    @Test
    fun partialExecutionNoticeSurvivesFirstStepReconciliationWhenLaterStepsNeverRan() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val agent = claudeAgent(model = "claude-opus-4-6", effort = "high")
        val chatActions = FakeChatActions().apply {
            // Step 1 (model switch) returns Unknown; Step 2 (effort) is never dispatched!
            nextResult = ChatActionResult.Unknown
        }
        val creation = FakeAgentCreationService()
        val controller = newLiveController(
            CoroutineScope(dispatcher),
            listOf(agent),
            chatActions = chatActions,
            creationService = creation,
        )
        controller.prepareAgentModes(agent.key)
        advanceUntilIdle()

        controller.setAgentModelAndEffort(agent.key, "claude-sonnet-4-6", "low")
        advanceUntilIdle()
        assertEquals(1, chatActions.executed.size)
        assertTrue(controller.state.value.agentModes.isUncertain(SpatialAgentModesModel.OP_MODES, agent.key))
        assertTrue(controller.state.value.agentModes.hasPartialNotice(agent.key))

        // Reconciling Step 1 via snapshot unlocks OP_MODES, but MUST preserve partialNoticeBySession because Step 2 never ran!
        controller.reconcileLiveSnapshotForTest(
            sessions = listOf(agent.copy(model = "claude-sonnet-4-6", requestedModel = "claude-sonnet-4-6", effort = "high")),
        )
        assertFalse(controller.state.value.agentModes.isUncertain(SpatialAgentModesModel.OP_MODES, agent.key))
        assertTrue(controller.state.value.agentModes.hasPartialNotice(agent.key))

        // Explicit dismiss clears the partial notice.
        controller.dismissAgentModeError(agent.key)
        assertFalse(controller.state.value.agentModes.hasPartialNotice(agent.key))
    }

    @Test
    fun routeFailoverCancelsObsoleteCatalogRequestAndAllowsImmediateRefetch() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val agent = claudeAgent()
        val gate = CompletableDeferred<Unit>()
        val creation = FakeAgentCreationService().apply { modelGate = gate }
        val controller = newLiveController(
            CoroutineScope(dispatcher),
            listOf(agent),
            creationService = creation,
        )

        controller.prepareAgentModes(agent.key)
        runCurrent()
        val modelKey = SpatialAgentModesModel.launcherModelKey(agent.machineId, "claude")
        assertTrue(controller.state.value.agentModes.modelsByLauncherKey[modelKey]?.loading == true)

        // Route failover cancels obsolete in-flight catalog job and clears loading state!
        controller.simulateHubRouteChangeForTest("https://hub-failover.example")
        assertFalse(controller.state.value.agentModes.modelsByLauncherKey[modelKey]?.loading == true)

        // Releasing the old endpoint's gate MUST NOT publish obsolete data, and a fresh ordinary prepare works!
        creation.modelGate = null
        gate.complete(Unit)
        advanceUntilIdle()
        assertFalse(controller.state.value.agentModes.modelsByLauncherKey[modelKey]?.read == true)

        controller.prepareAgentModes(agent.key)
        advanceUntilIdle()
        assertTrue(controller.state.value.agentModes.modelsByLauncherKey[modelKey]?.read == true)
    }

    @Test
    fun liveAutoSuccessDoesNotProjectAutoBeforeSnapshotAndAllowsImmediateDowngrade() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val agent = claudeAgent(permissionMode = "default")
        val chatActions = FakeChatActions().apply {
            nextResult = ChatActionResult.ModesDone(ChatActionResult.APPLIED_NOW)
        }
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(agent), chatActions = chatActions)

        controller.setAgentPermissionMode(agent.key, "auto")
        advanceUntilIdle()
        // Live mode MUST NOT falsely project permissionMode="auto" before authoritative snapshot confirms whether
        // the node degraded Auto to bypassPermissions!
        assertEquals("default", controller.state.value.sessions.single().permissionMode)

        // Yet an immediate downgrade to "default" before the snapshot arrives MUST NOT be dropped by the equality guard!
        controller.setAgentPermissionMode(agent.key, "default")
        advanceUntilIdle()
        assertEquals(2, chatActions.executed.size)
        assertEquals("default", (chatActions.executed.last().second as ChatAction.Modes).permissionMode)
    }

    @Test
    fun interveningUnchangedSnapshotDuringVerifyStillProjectsBypassForImmediateDowngrade() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val agent = claudeAgent(permissionMode = "default").copy(bypassAvailable = false)
        val verifyGate = CompletableDeferred<Unit>()
        val chatActions = object : ChatActions {
            val executed = mutableListOf<ChatAction>()
            var nextExec: ChatActionResult = ChatActionResult.Unknown
            override suspend fun isMuted(session: Session): Boolean = false
            override suspend fun execute(session: Session, action: ChatAction): ChatActionResult {
                executed += action
                return nextExec
            }
            override suspend fun verify(session: Session, action: ChatAction): ChatActionResult {
                verifyGate.await()
                return ChatActionResult.Done
            }
        }
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(agent), chatActions = chatActions)

        controller.setAgentPermissionMode(agent.key, "bypassPermissions")
        advanceUntilIdle()
        controller.verifyUncertainAgentMode(agent.key)
        runCurrent()

        // Intervening stale snapshot (still default, bypassPending=false) arrives while verify() is in-flight!
        controller.reconcileMachineSessionsForTest(agent.machineId, listOf(agent))
        verifyGate.complete(Unit)
        advanceUntilIdle()

        assertTrue(controller.state.value.sessions.single().bypassPending)
        chatActions.nextExec = ChatActionResult.ModesDone(ChatActionResult.APPLIED_NOW)
        controller.setAgentPermissionMode(agent.key, "default")
        advanceUntilIdle()
        assertEquals(2, chatActions.executed.size)
        assertEquals("default", (chatActions.executed.last() as ChatAction.Modes).permissionMode)
    }

    @Test
    fun manualVerifyNeverFalselyConfirmsUltracodeCancelAndQueuedFeedbackUpgradesOnSnapshot() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val agent = claudeAgent(ultracode = false).copy(ultracodePending = false)
        val chatActions = FakeChatActions().apply {
            nextResult = ChatActionResult.Done
            verifyResult = ChatActionResult.Done // Simulates HttpChatActions.kt:643 accepting ultracodePending=true!
        }
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(agent), chatActions = chatActions)
        controller.seedTestStateForTest(
            controller.state.value.copy(hubFeatures = setOf(SpatialAgentModesModel.ULTRACODE_FEATURE)),
        )

        // Queued enable upgrades to APPLIED_NOW when authoritative snapshot clears ultracodePending!
        controller.setAgentUltracode(agent.key, true)
        advanceUntilIdle()
        assertEquals(SpatialAgentModesModel.APPLIED_QUEUED, controller.state.value.agentModes.feedbackFor(agent.key)?.applied)
        controller.reconcileLiveSnapshotForTest(sessions = listOf(agent.copy(ultracode = true, ultracodePending = false)))
        assertEquals(ChatActionResult.APPLIED_NOW, controller.state.value.agentModes.feedbackFor(agent.key)?.applied)

        // Now queue an off toggle, then fail to cancel -> manual verify MUST NOT trust ChatActions.verify()!
        controller.reconcileLiveSnapshotForTest(sessions = listOf(agent.copy(ultracode = false, ultracodePending = true)))
        chatActions.nextResult = ChatActionResult.Unknown
        controller.setAgentUltracode(agent.key, false)
        advanceUntilIdle()
        assertTrue(controller.state.value.agentModes.isUncertain(SpatialAgentModesModel.OP_MODES, agent.key))

        controller.verifyUncertainAgentMode(agent.key)
        advanceUntilIdle()
        assertTrue(chatActions.verified.isEmpty())
        assertTrue(controller.state.value.agentModes.isUncertain(SpatialAgentModesModel.OP_MODES, agent.key))
    }

    @Test
    fun withdrawnSpeedTierBeforeDispatchIsRejected() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val priorityAgent = claudeAgent(
            serviceTier = "default",
            serviceTiers = listOf(
                ServiceTier(id = "default", name = "Standard"),
                ServiceTier(id = "priority", name = "Fast"),
            ),
        )
        val chatActions = FakeChatActions()
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(priorityAgent), chatActions = chatActions)

        controller.setAgentSpeedTier(priorityAgent.key, SessionSpeed.FAST)
        // Before coroutine dispatches, server withdraws `priority` and only offers `ultrafast`!
        controller.reconcileMachineSessionsForTest(
            priorityAgent.machineId,
            listOf(
                priorityAgent.copy(
                    serviceTiers = listOf(
                        ServiceTier(id = "default", name = "Standard"),
                        ServiceTier(id = "ultrafast", name = "Ultrafast"),
                    ),
                ),
            ),
        )
        advanceUntilIdle()
        assertTrue("Withdrawn speed tier must not be dispatched", chatActions.executed.isEmpty())
        assertEquals(SpatialAgentModesModel.BUSY_ERROR_CODE, controller.state.value.agentModes.errorFor(priorityAgent.key))
    }

    @Test
    fun unsuccessfulVerifyDoesNotClearPartialNoticeReconciledByInterveningSnapshot() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val agent = claudeAgent(model = "claude-opus-4-6", effort = "high")
        val verifyGate = CompletableDeferred<Unit>()
        val chatActions = object : ChatActions {
            override suspend fun isMuted(session: Session): Boolean = false
            override suspend fun execute(session: Session, action: ChatAction): ChatActionResult = ChatActionResult.Unknown
            override suspend fun verify(session: Session, action: ChatAction): ChatActionResult {
                verifyGate.await()
                return ChatActionResult.Unknown
            }
        }
        val controller = newLiveController(
            CoroutineScope(dispatcher),
            listOf(agent),
            chatActions = chatActions,
            creationService = FakeAgentCreationService(),
        )
        controller.prepareAgentModes(agent.key)
        advanceUntilIdle()

        controller.setAgentModelAndEffort(agent.key, "claude-sonnet-4-6", "low")
        advanceUntilIdle()
        assertTrue(controller.state.value.agentModes.hasPartialNotice(agent.key))

        controller.verifyUncertainAgentMode(agent.key)
        runCurrent()
        // Step 1 reconciles via snapshot while verify() is in flight -> partialNotice preserved because Step 2 never ran!
        controller.reconcileLiveSnapshotForTest(
            sessions = listOf(agent.copy(model = "claude-sonnet-4-6", requestedModel = "claude-sonnet-4-6", effort = "high")),
        )
        verifyGate.complete(Unit)
        advanceUntilIdle()
        assertTrue(controller.state.value.agentModes.hasPartialNotice(agent.key))
    }

    @Test
    fun interveningStaleSnapshotDuringQueuedBypassOrAutoStillAllowsImmediateDowngrade() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val agent = claudeAgent(permissionMode = "default").copy(bypassAvailable = false)
        val gate = CompletableDeferred<Unit>()
        val chatActions = FakeChatActions().apply {
            executeGate = gate
            nextResult = ChatActionResult.ModesDone(ChatActionResult.APPLIED_RESTART)
        }
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(agent), chatActions = chatActions)

        controller.setAgentPermissionMode(agent.key, "bypassPermissions")
        runCurrent()
        // Stale unchanged snapshot arrives while bypass HTTP request is in-flight!
        controller.reconcileMachineSessionsForTest(agent.machineId, listOf(agent))
        gate.complete(Unit)
        advanceUntilIdle()

        assertTrue(controller.state.value.sessions.single().bypassPending)
        chatActions.executeGate = null
        chatActions.nextResult = ChatActionResult.ModesDone(ChatActionResult.APPLIED_NOW)
        controller.setAgentPermissionMode(agent.key, "default")
        advanceUntilIdle()
        assertEquals(2, chatActions.executed.size)
        assertEquals("default", (chatActions.executed.last().second as ChatAction.Modes).permissionMode)
    }

    @Test
    fun contradictoryUltracodeSnapshotDropsQueuedFeedbackInsteadOfReportingAppliedNow() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val agent = claudeAgent(ultracode = false).copy(ultracodePending = false)
        val chatActions = FakeChatActions().apply { nextResult = ChatActionResult.Done }
        val controller = newLiveController(CoroutineScope(dispatcher), listOf(agent), chatActions = chatActions)
        controller.seedTestStateForTest(
            controller.state.value.copy(hubFeatures = setOf(SpatialAgentModesModel.ULTRACODE_FEATURE)),
        )

        controller.setAgentUltracode(agent.key, true)
        advanceUntilIdle()
        assertEquals(SpatialAgentModesModel.APPLIED_QUEUED, controller.state.value.agentModes.feedbackFor(agent.key)?.applied)

        // Authoritative snapshot arrives with ultracode=false, ultracodePending=false (contradicts requested true) ->
        // MUST drop queued feedback rather than falsely upgrading to APPLIED_NOW!
        controller.reconcileLiveSnapshotForTest(sessions = listOf(agent.copy(ultracode = false, ultracodePending = false)))
        assertNull(controller.state.value.agentModes.feedbackFor(agent.key))
    }
}
