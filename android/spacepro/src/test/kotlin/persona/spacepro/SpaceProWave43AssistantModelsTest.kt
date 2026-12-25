package persona.spacepro

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.async
import kotlinx.coroutines.launch
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Machine
import persona.core.contracts.ModelPick
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.AssistantLaunchers
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantReadiness
import persona.core.contracts.api.AssistantReadinessFeature
import persona.core.contracts.api.AssistantRefused
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.ConversationSwitchRequest
import persona.core.contracts.api.ConversationSwitchState
import persona.core.contracts.api.ExecutionSpec
import persona.core.contracts.api.LastGoodRestore
import persona.core.contracts.api.LastGoodSpec
import persona.core.contracts.api.LauncherDefault
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.MODEL_ROLE_LIMIT
import persona.core.contracts.api.ModelProfileTier
import persona.core.contracts.api.ModelProfileTierCandidate
import persona.core.contracts.api.ModelRole
import persona.core.contracts.api.ModelRoleSave
import persona.core.contracts.api.ModelRoleSaveInput
import persona.core.contracts.api.ModelRolesUnavailable
import persona.core.contracts.api.ModelRolesView
import persona.core.contracts.api.ReadinessProbe
import persona.core.contracts.api.SUPERVISE_ROLE
import persona.core.domain.models.PersonaModelPanel
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.spacepro.state.ModelRoleDraftValidation
import persona.spacepro.state.SpatialAssistantModelsCoordinator
import persona.spacepro.state.SpatialAssistantModelsErrorKind
import persona.spacepro.state.SpatialAssistantModelsModel
import persona.spacepro.state.SpatialAssistantModelsNoticeKind
import persona.spacepro.state.SpatialModelRoleDraft
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.WorkspaceMode

@OptIn(ExperimentalCoroutinesApi::class)
class SpaceProWave43AssistantModelsTest {

    @Test
    fun roleDraftValidation_enforcesServerInvariantsAndSanitizesReadonlyCandidates() {
        val existingView = ModelRolesView(
            revision = 7L,
            defaultRole = "write",
            roles = mapOf(
                SUPERVISE_ROLE to ModelRole(
                    tier = ModelProfileTier(launcher = "claude", model = "claude-sonnet-4-6"),
                    builtIn = true,
                    inherit = true,
                    roleKind = "system",
                ),
                "write" to ModelRole(
                    tier = ModelProfileTier(
                        launcher = "claude",
                        model = "claude-opus-4-6",
                        permissionMode = "bypassPermissions",
                        aliases = listOf("builder"),
                        host = "studio",
                        candidatePolicy = "ordered",
                        candidates = listOf(
                            ModelProfileTierCandidate(
                                launcher = "claude",
                                model = "claude-opus-4-6",
                                permissionMode = "bypassPermissions",
                            ),
                            ModelProfileTierCandidate(
                                launcher = "codex",
                                model = "gpt-5.4",
                                permissionMode = "acceptEdits",
                            ),
                        ),
                    ),
                    roleKind = "worker",
                ),
            ),
        )

        // Role ID regex matches server settings.ValidTierName (^[a-z0-9_-]{1,24}$)
        assertEquals(
            ModelRoleDraftValidation.Invalid(SpatialAssistantModelsErrorKind.InvalidRoleId),
            SpatialAssistantModelsModel.validateRoleDraft(
                existingView,
                null,
                SpatialModelRoleDraft(id = "BadUpper", launcher = "claude"),
            ),
        )
        assertEquals(
            ModelRoleDraftValidation.Invalid(SpatialAssistantModelsErrorKind.InvalidRoleId),
            SpatialAssistantModelsModel.validateRoleDraft(
                existingView,
                null,
                SpatialModelRoleDraft(id = "a".repeat(25), launcher = "claude"),
            ),
        )

        // System supervise role invariants
        assertEquals(
            ModelRoleDraftValidation.Invalid(SpatialAssistantModelsErrorKind.SystemRoleConstraint),
            SpatialAssistantModelsModel.validateRoleDraft(
                existingView,
                SUPERVISE_ROLE,
                SpatialModelRoleDraft(id = "renamed", launcher = "claude"),
            ),
        )
        assertEquals(
            ModelRoleDraftValidation.Invalid(SpatialAssistantModelsErrorKind.SystemRoleConstraint),
            SpatialAssistantModelsModel.validateRoleDraft(
                existingView,
                SUPERVISE_ROLE,
                SpatialModelRoleDraft(id = SUPERVISE_ROLE, launcher = "claude", isDefault = true),
            ),
        )
        assertEquals(
            ModelRoleDraftValidation.Invalid(SpatialAssistantModelsErrorKind.SystemRoleConstraint),
            SpatialAssistantModelsModel.validateRoleDraft(
                existingView,
                SUPERVISE_ROLE,
                SpatialModelRoleDraft(id = SUPERVISE_ROLE, launcher = "claude", readonly = true),
            ),
        )
        assertEquals(
            ModelRoleDraftValidation.Invalid(SpatialAssistantModelsErrorKind.SystemRoleConstraint),
            SpatialAssistantModelsModel.validateRoleDraft(
                existingView,
                SUPERVISE_ROLE,
                SpatialModelRoleDraft(id = SUPERVISE_ROLE, launcher = "claude", alwaysDelegate = true),
            ),
        )
        // Supervise with inherit = true allows blank launcher
        val superviseInherit = SpatialAssistantModelsModel.validateRoleDraft(
            existingView,
            SUPERVISE_ROLE,
            SpatialModelRoleDraft(id = SUPERVISE_ROLE, launcher = "", inherit = true, displayName = "Supervisor"),
        )
        assertTrue(superviseInherit is ModelRoleDraftValidation.Valid)
        val superviseInput = (superviseInherit as ModelRoleDraftValidation.Valid).input
        assertTrue(superviseInput.inherit)
        assertNull(superviseInput.default)

        // Worker cannot inherit
        assertEquals(
            ModelRoleDraftValidation.Invalid(SpatialAssistantModelsErrorKind.SystemRoleConstraint),
            SpatialAssistantModelsModel.validateRoleDraft(
                existingView,
                null,
                SpatialModelRoleDraft(id = "worker_1", launcher = "claude", inherit = true),
            ),
        )

        // External launcher blocked (`persona_ext_*`)
        assertEquals(
            ModelRoleDraftValidation.Invalid(SpatialAssistantModelsErrorKind.InvalidLauncher),
            SpatialAssistantModelsModel.validateRoleDraft(
                existingView,
                null,
                SpatialModelRoleDraft(id = "ext_try", launcher = "persona_ext_custom"),
            ),
        )

        // Multiline description rejected
        assertEquals(
            ModelRoleDraftValidation.Invalid(SpatialAssistantModelsErrorKind.InvalidRoleText),
            SpatialAssistantModelsModel.validateRoleDraft(
                existingView,
                null,
                SpatialModelRoleDraft(id = "notes", launcher = "claude", description = "line1\nline2"),
            ),
        )

        // Editing multi-candidate role with readonly=true keeps candidates[0] synced & strips write permissionMode
        val editedReadonly = SpatialAssistantModelsModel.validateRoleDraft(
            existingView,
            "write",
            SpatialModelRoleDraft(
                id = "write",
                launcher = "codex",
                model = "gpt-5.4",
                effort = "high",
                isDefault = false,
                readonly = true,
                alwaysDelegate = true,
            ),
        )
        assertTrue(editedReadonly is ModelRoleDraftValidation.Valid)
        val savedInput = (editedReadonly as ModelRoleDraftValidation.Valid).input
        assertEquals(7L, savedInput.revision)
        assertEquals(false, savedInput.default)
        assertEquals(true, savedInput.tier.readonly)
        assertEquals("always", savedInput.tier.delegationMode)
        assertNull(savedInput.tier.permissionMode)
        assertEquals(listOf("builder"), savedInput.tier.aliases)
        assertEquals("studio", savedInput.tier.host)
        assertEquals("ordered", savedInput.tier.candidatePolicy)
        assertEquals(2, savedInput.tier.candidates.size)
        assertEquals("codex", savedInput.tier.candidates[0].launcher)
        assertEquals("gpt-5.4", savedInput.tier.candidates[0].model)
        assertNull(savedInput.tier.candidates[0].permissionMode)
        assertNull(savedInput.tier.candidates[1].permissionMode)

        // Custom worker role ceiling (12 non-supervise roles)
        val fullRoles = buildMap {
            put(SUPERVISE_ROLE, ModelRole(builtIn = true, roleKind = "system"))
            repeat(MODEL_ROLE_LIMIT) { idx ->
                put("role_$idx", ModelRole(tier = ModelProfileTier(launcher = "claude"), roleKind = "worker"))
            }
        }
        val fullView = ModelRolesView(revision = 2L, roles = fullRoles)
        assertEquals(
            ModelRoleDraftValidation.Invalid(SpatialAssistantModelsErrorKind.RoleLimitReached),
            SpatialAssistantModelsModel.validateRoleDraft(
                fullView,
                null,
                SpatialModelRoleDraft(id = "overflow", launcher = "claude"),
            ),
        )
    }

    @Test
    fun coordinator_modelPickSwitchIdempotentRetryRolesConflictAndReadiness() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val mainKey = SessionKey("mac-studio", "main-chat")
        val sideKey = SessionKey("mac-studio", "side-chat")
        val initialSessions = listOf(
            Session(
                machineId = "mac-studio",
                sessionId = "main-chat",
                title = "Main Assistant",
                assistant = true,
                launcher = "claude",
                model = "claude-opus-4-6",
                manager = null,
            ),
            Session(
                machineId = "mac-studio",
                sessionId = "side-chat",
                title = "Finance Review",
                assistant = true,
                launcher = "claude",
                model = "claude-sonnet-4-6",
                manager = "finance",
            ),
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example",
                    hubId = "hub-1",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                sessions = initialSessions,
                mainAssistantSessionId = "main-chat",
                selectedAssistantSessionKey = mainKey,
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    AssistantReadinessFeature,
                ),
            ),
        )
        val fakeApi = FakeModelsAssistantManagement()
        var currentGen = 10L
        var opSeq = 0
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = Any(),
            state = state,
            defaultScope = scope,
            currentGenLocked = { currentGen },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { "tok" },
            activeHubUrlLocked = { "https://hub.example" },
            activeDemoHubLocked = { null },
            idGenerator = { "op-${++opSeq}" },
        ).apply {
            assistantManagementOverride = fakeApi
        }

        // 1. Refresh loads mainAssistantLauncherList, models, lastGood, roles, readiness for default manager (null)
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.loaded)
        assertNull(state.value.assistantModels.loadedManager)
        assertEquals(1, fakeApi.mainLauncherListCalls)
        assertEquals(0, fakeApi.sideLauncherListCalls)
        assertEquals(listOf<String?>(null), fakeApi.boundManagers.distinct())
        assertEquals("claude", state.value.assistantModels.selectedLauncherName)
        assertNotNull(state.value.assistantModels.lastGood)
        assertEquals(4L, state.value.assistantModels.rolesView?.revision)
        assertTrue(state.value.assistantModels.readiness?.ready == true)

        // 2. Same-engine pick updates session modelPick + pin + clear
        coordinator.applyModelPick("claude", "claude-sonnet-4-6", "medium", expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsNoticeKind.ModelPickSaved, state.value.assistantModels.feedbackKind)
        assertEquals("claude-sonnet-4-6", state.value.activeAssistantSession?.modelPick?.model)

        coordinator.toggleModelPickPinned(true, expectedHubGen = 10L)
        advanceUntilIdle()
        assertTrue(state.value.activeAssistantSession?.modelPick?.pinned == true)
        assertEquals(SpatialAssistantModelsNoticeKind.ModelPickPinned, state.value.assistantModels.feedbackKind)

        coordinator.clearModelPick(expectedHubGen = 10L)
        advanceUntilIdle()
        assertNull(state.value.activeAssistantSession?.modelPick)
        assertEquals(SpatialAssistantModelsNoticeKind.ModelPickCleared, state.value.assistantModels.feedbackKind)

        // 3. Cross-engine pick prepares pendingSwitch, preserves operationId on retryable error, then succeeds
        coordinator.applyModelPick("codex", "gpt-5.4", "high", expectedHubGen = 10L)
        advanceUntilIdle()
        val pending = state.value.assistantModels.pendingSwitch
        assertNotNull(pending)
        assertEquals("op-1", pending?.request?.operationId)
        assertEquals(3L, pending?.request?.expectedEpoch)

        fakeApi.failNextSwitchWith = HubFailure(HubError.Timeout, "temporary timeout", retryable = true)
        coordinator.confirmPendingSwitch(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Offline, state.value.assistantModels.feedbackErrorKind)
        // Pending switch preserved with identical operationId & expectedEpoch for idempotent replay!
        assertEquals("op-1", state.value.assistantModels.pendingSwitch?.request?.operationId)
        assertEquals(3L, state.value.assistantModels.pendingSwitch?.request?.expectedEpoch)

        coordinator.confirmPendingSwitch(expectedHubGen = 10L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.pendingSwitch)
        assertEquals(SpatialAssistantModelsNoticeKind.SwitchSubmitted, state.value.assistantModels.feedbackKind)
        assertEquals(listOf("op-1", "op-1"), fakeApi.submittedSwitchOpIds)

        // 4. Restore last good model
        coordinator.restoreLastGoodModel(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsNoticeKind.LastGoodRestored, state.value.assistantModels.feedbackKind)
        assertEquals("claude-sonnet-4-6", state.value.activeAssistantSession?.modelPick?.model)

        // 5. Role conflict triggers automatic refresh while preserving Conflict error feedback
        fakeApi.nextRoleSaveConflict = true
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "qa", launcher = "codex", model = "gpt-5.4"),
            expectedHubGen = 10L,
        )
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertEquals(5L, state.value.assistantModels.rolesView?.revision)

        // Now save succeeds at refreshed revision 5 -> revision 6, then delete succeeds -> revision 7
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "qa", launcher = "codex", model = "gpt-5.4"),
            expectedHubGen = 10L,
        )
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsNoticeKind.RoleSaved, state.value.assistantModels.feedbackKind)
        assertTrue(state.value.assistantModels.rolesView?.roles?.containsKey("qa") == true)

        coordinator.deleteModelRole("qa", expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsNoticeKind.RoleDeleted, state.value.assistantModels.feedbackKind)
        assertFalse(state.value.assistantModels.rolesView?.roles?.containsKey("qa") == true)

        // 6. Readiness live probe + dismiss/restore
        coordinator.probeReadiness(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsNoticeKind.ReadinessProbed, state.value.assistantModels.feedbackKind)
        assertEquals(410L, state.value.assistantModels.readiness?.probe?.millis)

        coordinator.setReadinessDismissed(true, expectedHubGen = 10L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.readiness?.dismissed == true)
        assertEquals(SpatialAssistantModelsNoticeKind.ReadinessDismissed, state.value.assistantModels.feedbackKind)

        // 7. Switching to non-main finance manager binds forManager("finance"), calls assistantLauncherList,
        // and clears stale roles on ModelRolesUnavailable
        fakeApi.rolesUnavailable = true
        state.value = state.value.copy(selectedAssistantSessionKey = sideKey)
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals("finance", state.value.assistantModels.loadedManager)
        assertEquals(1, fakeApi.sideLauncherListCalls)
        assertFalse(state.value.assistantModels.rolesSupported)
        assertNull(state.value.assistantModels.rolesView)
        assertTrue("finance" in fakeApi.boundManagers)

        // 8. Stale launcher models response dropped by monotonic modelsLoadSeq (runCurrent ensures claude actually suspends in slowGate) (P3-7)
        val slowGate = CompletableDeferred<LauncherModels?>()
        fakeApi.deferredLauncherModels["claude"] = slowGate
        coordinator.selectLauncher("claude", expectedHubGen = 10L)
        testScheduler.runCurrent()
        assertTrue(state.value.assistantModels.launcherModelsLoading)
        coordinator.selectLauncher("codex", expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals("codex", state.value.assistantModels.selectedLauncherName)
        assertEquals("codex", state.value.assistantModels.selectedLauncherModels?.agent)
        slowGate.complete(LauncherModels(agent = "claude"))
        advanceUntilIdle()
        // Newer codex result MUST remain intact
        assertEquals("codex", state.value.assistantModels.selectedLauncherName)
        assertEquals("codex", state.value.assistantModels.selectedLauncherModels?.agent)

        // 9. Stale hub generation is ignored
        val clearCallsBeforeStale = fakeApi.clearModelPickCalls
        currentGen = 11L
        coordinator.clearModelPick(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(clearCallsBeforeStale, fakeApi.clearModelPickCalls)
        assertNull(state.value.assistantModels.feedbackKind)
    }

    @Test
    fun coordinator_serverExplicitSwitchFallbackAndDemoLifecycle() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val demoSession = Session(
            machineId = "studio-mac",
            sessionId = "demo-main",
            title = "Main Assistant",
            assistant = true,
            launcher = "claude",
            model = "claude-opus-4-6",
        )
        val demoState = SpatialAssistantModelsModel.demoInitialState(
            hubGeneration = 1L,
            activeSession = demoSession,
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Demo,
                sessions = listOf(demoSession),
                mainAssistantSessionId = "demo-main",
                selectedAssistantSessionKey = demoSession.key,
                assistantModels = demoState,
            ),
        )
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = Any(),
            state = state,
            defaultScope = scope,
            currentGenLocked = { 1L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
        )

        // Demo same-engine pick -> pin -> cross-engine switch confirm -> role create/delete -> probe -> dismiss
        coordinator.applyModelPick("claude", "claude-sonnet-4-6", "medium", expectedHubGen = 1L)
        advanceUntilIdle()
        assertEquals("claude-sonnet-4-6", state.value.activeAssistantSession?.modelPick?.model)

        coordinator.toggleModelPickPinned(true, expectedHubGen = 1L)
        advanceUntilIdle()
        assertTrue(state.value.activeAssistantSession?.modelPick?.pinned == true)

        coordinator.applyModelPick("codex", "gpt-5.4", "high", expectedHubGen = 1L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.pendingSwitch)

        coordinator.confirmPendingSwitch(expectedHubGen = 1L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.pendingSwitch)
        assertEquals("codex", state.value.activeAssistantSession?.launcher)

        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "planner", launcher = "claude", model = "claude-opus-4-6", readonly = true),
            expectedHubGen = 1L,
        )
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.rolesView?.roles?.containsKey("planner") == true)

        coordinator.deleteModelRole("planner", expectedHubGen = 1L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.rolesView?.roles?.containsKey("planner") == true)

        coordinator.probeReadiness(expectedHubGen = 1L)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsNoticeKind.ReadinessProbed, state.value.assistantModels.feedbackKind)

        coordinator.setReadinessDismissed(true, expectedHubGen = 1L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.readiness?.dismissed == true)
    }

    @Test
    fun errorClassification_mapsExplicitSwitchAndRefusals() {
        val explicit = SpatialAssistantModelsModel.classifyError(
            AssistantRefused("explicit_switch_required", "Confirm switch"),
        )
        assertEquals(SpatialAssistantModelsErrorKind.ExplicitSwitchRequired, explicit.first)

        val forbidden = SpatialAssistantModelsModel.classifyError(
            HubFailure(HubError.Server, "Forbidden", status = 403),
        )
        assertEquals(SpatialAssistantModelsErrorKind.Forbidden, forbidden.first)

        val redacted = SpatialAssistantModelsModel.sanitizeDetail("Test \u0001 Authorization: Bearer secret_tok_123 failed\nnext line")
        assertEquals("Test [redacted] failed next line", redacted)
        assertFalse(redacted.orEmpty().contains("secret_tok_123"))
        assertFalse(redacted.orEmpty().contains('\u0001'))
        assertEquals("assistant", SpatialAssistantModelsModel.normalizeManager("assistant"))
    }

    @Test
    fun coordinator_wave44HardeningFencesManagerRolesLauncherModelsAndCancellation() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val fakeApi = FakeModelsAssistantManagement()

        val sessA = Session(machineId = "mac", sessionId = "s-a", title = "A", assistant = true, manager = "m-a", launcher = "codex")
        val sessB = Session(machineId = "mac", sessionId = "s-b", title = "B", assistant = true, manager = "m-b", launcher = "claude")
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.test",
                    hubId = "hub-1",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, AssistantReadinessFeature),
                sessions = listOf(sessA, sessB),
                mainAssistantSessionId = "s-a",
                selectedAssistantSessionKey = sessA.key,
            ),
        )
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = Any(),
            state = state,
            defaultScope = scope,
            currentGenLocked = { 10L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
        ).apply {
            assistantManagementOverride = fakeApi
        }

        // Load A initially (codex selected with codex models)
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals("m-a", state.value.assistantModels.loadedManager)
        assertEquals("codex", state.value.assistantModels.selectedLauncherName)
        assertEquals("codex", state.value.assistantModels.selectedLauncherModels?.agent)

        // 1. P2-15: Removing codex from catalog & failing claude model lookup MUST NOT retain codex models under claude!
        fakeApi.onlyClaudeLauncher = true
        fakeApi.failLauncherModelsFor = "claude"
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals("claude", state.value.assistantModels.selectedLauncherName)
        assertNull(state.value.assistantModels.selectedLauncherModels)
        fakeApi.onlyClaudeLauncher = false
        fakeApi.failLauncherModelsFor = null

        // 2. P1-5: Role save started on m-a completing after m-b finishes refreshing MUST NOT overwrite m-b's rolesView!
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        val saveGate = CompletableDeferred<ModelRoleSave>()
        fakeApi.saveRoleGate = saveGate
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "qa", launcher = "claude", model = "claude-opus-4-6"),
            expectedHubGen = 10L,
        )
        testScheduler.runCurrent()
        assertTrue(state.value.assistantModels.busy)

        // Switch to m-b and load m-b's rolesView (revision 88)
        fakeApi.rolesView = ModelRolesView(revision = 88L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true)))
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals("m-b", state.value.assistantModels.loadedManager)
        assertEquals(88L, state.value.assistantModels.rolesView?.revision)

        // Now complete m-a's role save with revision 5 -> MUST be fenced out!
        saveGate.complete(ModelRoleSave.Saved(ModelRolesView(revision = 5L, roles = mapOf("qa" to ModelRole()))))
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.busy)
        assertEquals(88L, state.value.assistantModels.rolesView?.revision)
        assertFalse(state.value.assistantModels.rolesView?.roles?.containsKey("qa") == true)

        // 3. P2-16 + P3-7: Cancelling an IN-FLIGHT replacement refresh MUST NOT leave launcherModelsLoading stuck true!
        val loadGate = CompletableDeferred<LauncherModels?>()
        fakeApi.deferredLauncherModels["codex"] = loadGate
        coordinator.selectLauncher("codex", expectedHubGen = 10L)
        testScheduler.runCurrent()
        assertTrue(state.value.assistantModels.launcherModelsLoading)

        val refreshGate = CompletableDeferred<ModelRolesView>()
        fakeApi.rolesGate = refreshGate
        coordinator.refresh(expectedHubGen = 10L)
        testScheduler.runCurrent()
        assertTrue(state.value.assistantModels.loading)
        assertFalse(state.value.assistantModels.launcherModelsLoading)
        coordinator.clearLocked()
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.launcherModelsLoading)

        // 4. P1-6: Submitting a role draft captured against an older revision fails with Conflict!
        val staleDraft = SpatialModelRoleDraft(
            id = "qa",
            baseRevision = 4L,
            launcher = "claude",
            model = "claude-opus-4-6",
        )
        assertEquals(
            ModelRoleDraftValidation.Invalid(SpatialAssistantModelsErrorKind.Conflict),
            SpatialAssistantModelsModel.validateRoleDraft(
                existingView = ModelRolesView(revision = 5L),
                existingId = null,
                draft = staleDraft,
            ),
        )

        // 5. P1-4: A -> B (suspended refresh) -> A via syncScope cancels B so B never contaminates A!
        fakeApi.rolesView = ModelRolesView(revision = 4L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true)))
        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals("m-a", state.value.assistantModels.loadedManager)

        val gateB = CompletableDeferred<ModelRolesView>()
        fakeApi.rolesGate = gateB
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        coordinator.syncScope(expectedHubGen = 10L)
        testScheduler.runCurrent()
        assertTrue(state.value.assistantModels.loading)

        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        coordinator.syncScope(expectedHubGen = 10L)
        testScheduler.runCurrent()
        assertFalse(state.value.assistantModels.loading)
        gateB.complete(ModelRolesView(revision = 999L))
        advanceUntilIdle()
        assertEquals("m-a", state.value.assistantModels.loadedManager)
        assertTrue(state.value.assistantModels.rolesView?.revision != 999L)

        // 6. R4 P1-3: Role save completing while B's refresh is suspended MUST reload A when returning to A!
        fakeApi.rolesView = ModelRolesView(revision = 4L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true)))
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(4L, state.value.assistantModels.rolesView?.revision)

        val saveGate2 = CompletableDeferred<ModelRoleSave>()
        fakeApi.saveRoleGate = saveGate2
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "worker2", launcher = "claude", model = "claude-opus-4-6", baseRevision = 4L),
            expectedHubGen = 10L,
        )
        testScheduler.runCurrent()

        val gateB2 = CompletableDeferred<ModelRolesView>()
        fakeApi.rolesGate = gateB2
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        coordinator.syncScope(expectedHubGen = 10L)
        testScheduler.runCurrent()

        // Complete A's save with revision 5 while B is active & suspended -> discarded on B
        val rev5 = ModelRolesView(revision = 5L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true), "worker2" to ModelRole()))
        fakeApi.rolesView = rev5
        saveGate2.complete(ModelRoleSave.Saved(rev5))
        testScheduler.runCurrent()
        assertEquals(4L, state.value.assistantModels.rolesView?.revision)

        // Bounce back to A -> syncScope detects loadedRolesEpoch != rolesWriteEpochs["m-a"] and reloads rev 5!
        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        coordinator.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(5L, state.value.assistantModels.rolesView?.revision)

        // 7. R4 P2-6: Switching to B cancels A's in-flight selectLauncher; returning to A before B commits restarts selectLauncher!
        val launcherGateA = CompletableDeferred<LauncherModels?>()
        fakeApi.deferredLauncherModels["claude"] = launcherGateA
        coordinator.selectLauncher("claude", expectedHubGen = 10L)
        testScheduler.runCurrent()
        assertTrue(state.value.assistantModels.launcherModelsLoading)
        assertNull(state.value.assistantModels.selectedLauncherModels)

        val gateB3 = CompletableDeferred<ModelRolesView>()
        fakeApi.rolesGate = gateB3
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        coordinator.syncScope(expectedHubGen = 10L)
        testScheduler.runCurrent()
        assertFalse(state.value.assistantModels.launcherModelsLoading)

        // Bounce back to A before B commits -> syncScope restarts selectLauncher("claude")!
        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        coordinator.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals("claude", state.value.assistantModels.selectedLauncherName)
        assertEquals("claude", state.value.assistantModels.selectedLauncherModels?.agent)

        // 8. R4 P2-8: Late NoLastGood restore failure from sessA MUST NOT leak into sessA2 on the same manager!
        val sessA2 = Session(machineId = "mac", sessionId = "s-a2", title = "A2", assistant = true, manager = "m-a", launcher = "claude")
        state.value = state.value.copy(sessions = listOf(sessA, sessB, sessA2))
        val restoreGate = CompletableDeferred<LastGoodRestore?>()
        fakeApi.restoreLastGoodGate = restoreGate
        coordinator.restoreLastGoodModel(expectedHubGen = 10L)
        testScheduler.runCurrent()

        state.value = state.value.copy(selectedAssistantSessionKey = sessA2.key)
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(sessA2.key, state.value.assistantModels.loadedSessionKey)

        restoreGate.complete(LastGoodRestore(ok = false))
        advanceUntilIdle()
        assertNull(state.value.assistantModels.feedbackErrorKind)

        // 9. R4 P2-7: Late switch-prep callback from sessA2 MUST NOT show pendingSwitch in sessA!
        state.value = state.value.copy(hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.SEGMENTS, AssistantReadinessFeature))
        val switchStateGate = CompletableDeferred<ConversationSwitchState>()
        fakeApi.switchStateGate = switchStateGate
        coordinator.applyModelPick("codex", "gpt-5.4", null, expectedHubGen = 10L)
        testScheduler.runCurrent()

        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()

        switchStateGate.complete(ConversationSwitchState(enabled = true, epoch = 3L, supervisionRequired = true))
        advanceUntilIdle()
        assertNull(state.value.assistantModels.pendingSwitch)

        // 10. R5 P2-8: draftFromRole strips control & bidi override characters so hidden overrides never enter editor fields!
        val dirtyRole = ModelRole(
            tier = ModelProfileTier(
                launcher = "claude\u202e",
                model = "claude-opus\u0007",
                effort = "high\u202e",
                displayName = "Writer\u202eRole",
                description = "Safe\u2066Desc",
            ),
            roleKind = "worker",
        )
        val cleanDraft = SpatialAssistantModelsModel.draftFromRole("write", dirtyRole, isDefault = false, baseRevision = 5L)
        assertEquals("claude", cleanDraft.launcher)
        assertEquals("claude-opus", cleanDraft.model)
        assertEquals("high", cleanDraft.effort)
        assertEquals("WriterRole", cleanDraft.displayName)
        assertEquals("SafeDesc", cleanDraft.description)

        // 11. R5 P2-2: Failed role reload MUST NOT advance loadedRolesEpoch while retaining stale revision 6!
        fakeApi.rolesView = ModelRolesView(revision = 6L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true)))
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(6L, state.value.assistantModels.rolesView?.revision)

        val saveGate3 = CompletableDeferred<ModelRoleSave>()
        fakeApi.saveRoleGate = saveGate3
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "worker3", launcher = "claude", model = "claude-opus-4-6", baseRevision = 6L),
            expectedHubGen = 10L,
        )
        testScheduler.runCurrent()

        val gateB4 = CompletableDeferred<ModelRolesView>()
        fakeApi.rolesGate = gateB4
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        coordinator.syncScope(expectedHubGen = 10L)
        testScheduler.runCurrent()

        val rev5b = ModelRolesView(revision = 7L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true), "worker3" to ModelRole()))
        fakeApi.rolesView = rev5b
        saveGate3.complete(ModelRoleSave.Saved(rev5b))
        testScheduler.runCurrent()

        // Return to A while modelRoles() transiently fails -> revision 6 retained AND loadedRolesEpoch stays behind!
        fakeApi.failModelRolesWith = HubFailure(HubError.Timeout, "roles timeout", retryable = true)
        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        coordinator.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(6L, state.value.assistantModels.rolesView?.revision)

        // Next healthy syncScope MUST reload A and pick up revision 7!
        fakeApi.failModelRolesWith = null
        coordinator.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(7L, state.value.assistantModels.rolesView?.revision)

        // 12. R5 P2-4: Returning to A restores an interrupted explicit launcher refresh=true even when cached models existed!
        assertEquals("codex", state.value.assistantModels.selectedLauncherName)
        fakeApi.launcherModelsCalls.clear()
        val refreshLauncherGate = CompletableDeferred<LauncherModels?>()
        fakeApi.deferredLauncherModels["codex"] = refreshLauncherGate
        coordinator.selectLauncher("codex", refresh = true, expectedHubGen = 10L)
        testScheduler.runCurrent()
        assertNotNull(state.value.assistantModels.selectedLauncherModels)

        val gateB5 = CompletableDeferred<ModelRolesView>()
        fakeApi.rolesGate = gateB5
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        coordinator.syncScope(expectedHubGen = 10L)
        testScheduler.runCurrent()

        fakeApi.launcherModelsCalls.clear()
        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        coordinator.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(listOf("codex" to true), fakeApi.launcherModelsCalls)

        // 13. R5 P2-5: Manager reassignment preserving SessionKey clears pendingSwitch & prevents delayed restore from overwriting new manager's modelPick!
        val transferA = Session(
            machineId = "mac",
            sessionId = "s-transfer",
            title = "Transfer",
            assistant = true,
            manager = "m-a",
            launcher = "claude",
            modelPick = ModelPick(launcher = "claude", model = "old"),
        )
        state.value = state.value.copy(
            sessions = listOf(transferA, sessB),
            selectedAssistantSessionKey = transferA.key,
        )
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        coordinator.applyModelPick("codex", "gpt-5.4", null, expectedHubGen = 10L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.pendingSwitch)

        // Reassign same SessionKey to m-d with new modelPick while a restore on m-a is in flight!
        val delayedRestore = CompletableDeferred<LastGoodRestore?>()
        fakeApi.restoreLastGoodGate = delayedRestore
        coordinator.restoreLastGoodModel(expectedHubGen = 10L)
        testScheduler.runCurrent()

        val transferD = transferA.copy(manager = "m-d", modelPick = ModelPick(launcher = "codex", model = "new"))
        state.value = state.value.copy(sessions = listOf(transferD, sessB))
        coordinator.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.pendingSwitch)

        delayedRestore.complete(LastGoodRestore(ok = true, modelPick = ModelPick(launcher = "claude", model = "old")))
        advanceUntilIdle()
        assertEquals("new", state.value.activeAssistantSession?.modelPick?.model)

        // 14. R5 P1-4: With no active conversation (activeSession == null), pin concrete default manager "m-a"
        // so deleting a role after hub default switches to "m-b" still targets "m-a"!
        var currentDefaultMgr = "m-a"
        coordinator.defaultManagerIdOverride = { currentDefaultMgr }
        fakeApi.rolesView = ModelRolesView(
            revision = 8L,
            roles = mapOf(
                SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true),
                "worker" to ModelRole(roleKind = "worker"),
            ),
        )
        state.value = state.value.copy(sessions = emptyList(), selectedAssistantSessionKey = null, mainAssistantSessionId = null)
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.loadedManager)
        assertEquals("m-a", state.value.assistantModels.loadedPinnedManager)

        currentDefaultMgr = "m-b"
        fakeApi.deletedRoleManagers.clear()
        coordinator.deleteModelRole("worker", expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(listOf("m-a"), fakeApi.deletedRoleManagers)

        // 15. R6 P2-6: Bidi marks U+061C, U+200E, U+200F, U+202E are rejected in profile values & stripped in editable fields!
        assertFalse(SpatialAssistantModelsModel.isValidProfileValue("gpt-5.4\u202e"))
        assertFalse(SpatialAssistantModelsModel.isValidProfileValue("gpt-5.4\u061c"))
        assertFalse(SpatialAssistantModelsModel.isValidProfileValue("gpt-5.4\u200e"))
        assertFalse(SpatialAssistantModelsModel.isValidProfileValue("gpt-5.4\u200f"))
        assertEquals("clean", SpatialAssistantModelsModel.sanitizeEditableField("\u061c\u200e\u200f\u202eclean"))

        // 16. R6 P1-4: Delayed model & readiness callbacks MUST fail with Conflict when active session moved to B while panel still belonged to A!
        coordinator.defaultManagerIdOverride = null
        state.value = state.value.copy(sessions = listOf(sessA, sessB), selectedAssistantSessionKey = sessA.key, mainAssistantSessionId = "s-a")
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals("m-a", state.value.assistantModels.loadedManager)

        // Move active session to B WITHOUT refreshing yet -> loaded panel still belongs to A!
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        fakeApi.setModelPickManagers.clear()
        fakeApi.dismissReadinessManagers.clear()
        coordinator.applyModelPick("claude", "claude-sonnet-4-6", null, expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertTrue(fakeApi.setModelPickManagers.isEmpty())

        coordinator.setReadinessDismissed(true, expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertTrue(fakeApi.dismissReadinessManagers.isEmpty())

        // 17. R6 P2-4: Manager reassignment preserving SessionKey MUST clear A's lastGood when B's lastGoodModel GET fails!
        val reassignA = Session(machineId = "mac", sessionId = "s-same", title = "Same", assistant = true, manager = "m-a", launcher = "claude")
        state.value = state.value.copy(sessions = listOf(reassignA, sessB), selectedAssistantSessionKey = reassignA.key)
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.lastGood)

        val reassignB = reassignA.copy(manager = "m-b")
        fakeApi.failLastGoodWith = HubFailure(HubError.Timeout, "last-good timeout", retryable = true)
        state.value = state.value.copy(sessions = listOf(reassignB, sessB))
        coordinator.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals("m-b", state.value.assistantModels.loadedManager)
        assertNull(state.value.assistantModels.lastGood)
        fakeApi.failLastGoodWith = null

        // 18. R6 P2-3: Interrupted explicit launcher refresh=true MUST retain refresh=true even when returning to A also reloads roles!
        state.value = state.value.copy(sessions = listOf(sessA, sessB), selectedAssistantSessionKey = sessA.key)
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        val saveGate4 = CompletableDeferred<ModelRoleSave>()
        fakeApi.saveRoleGate = saveGate4
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "worker4", launcher = "claude", model = "claude-opus-4-6"),
            expectedHubGen = 10L,
        )
        testScheduler.runCurrent()

        val expRefreshGate = CompletableDeferred<LauncherModels?>()
        fakeApi.deferredLauncherModels["claude"] = expRefreshGate
        coordinator.selectLauncher("claude", refresh = true, expectedHubGen = 10L)
        testScheduler.runCurrent()

        val gateB6 = CompletableDeferred<ModelRolesView>()
        fakeApi.rolesGate = gateB6
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        coordinator.syncScope(expectedHubGen = 10L)
        testScheduler.runCurrent()
        // Complete A's role save while B is suspended -> returning to A requires BOTH roles reload AND refresh=true!
        val revNext = fakeApi.rolesView.copy(revision = fakeApi.rolesView.revision + 1L)
        fakeApi.rolesView = revNext
        saveGate4.complete(ModelRoleSave.Saved(revNext))
        testScheduler.runCurrent()

        fakeApi.launcherModelsCalls.clear()
        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        coordinator.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertTrue(fakeApi.launcherModelsCalls.any { it == ("claude" to true) })

        // 19. R7 P1-4: Role delete & readiness dismiss callbacks carrying sessA's scope token MUST fail with Conflict after switching to sessA2 on the same manager!
        val sessA2Scope = Session(machineId = "mac", sessionId = "s-a2-scope", title = "A2", assistant = true, manager = "m-a", launcher = "claude")
        state.value = state.value.copy(sessions = listOf(sessA, sessA2Scope, sessB), selectedAssistantSessionKey = sessA.key)
        fakeApi.rolesView = ModelRolesView(
            revision = 10L,
            roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true), "worker" to ModelRole(roleKind = "worker")),
        )
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        val tokenA = persona.spacepro.state.SpatialModelsScopeToken(
            manager = state.value.assistantModels.loadedManager,
            pinnedManager = state.value.assistantModels.loadedPinnedManager,
            sessionKey = state.value.assistantModels.loadedSessionKey,
        )
        state.value = state.value.copy(selectedAssistantSessionKey = sessA2Scope.key)
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        fakeApi.deletedRoleManagers.clear()
        fakeApi.dismissReadinessManagers.clear()
        coordinator.deleteModelRole("worker", expectedHubGen = 10L, expectedScope = tokenA)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertTrue(fakeApi.deletedRoleManagers.isEmpty())

        coordinator.setReadinessDismissed(true, expectedHubGen = 10L, expectedScope = tokenA)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertTrue(fakeApi.dismissReadinessManagers.isEmpty())

        // 20. R7 P2-2: Completing B's refresh MUST NOT wipe A's interrupted explicit launcher refresh=true!
        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        val codexRefreshGate = CompletableDeferred<LauncherModels?>()
        fakeApi.deferredLauncherModels["codex"] = codexRefreshGate
        coordinator.selectLauncher("codex", refresh = true, expectedHubGen = 10L)
        testScheduler.runCurrent()

        // Switch to B and let B's refresh COMPLETE!
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        coordinator.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals("m-b", state.value.assistantModels.loadedManager)

        // Return to A -> MUST restore codex with refresh=true!
        fakeApi.launcherModelsCalls.clear()
        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        coordinator.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertTrue(fakeApi.launcherModelsCalls.any { it == ("codex" to true) })

        // 21. R7 P2-1 & P2-3: selectLauncher rejects bidi-bearing launcher names with InvalidLauncher AND rejects unloaded/mismatched scope!
        fakeApi.launcherModelsCalls.clear()
        coordinator.selectLauncher("claude\u061c", refresh = false, expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.InvalidLauncher, state.value.assistantModels.feedbackErrorKind)
        assertTrue(fakeApi.launcherModelsCalls.isEmpty())

        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        coordinator.selectLauncher("claude", refresh = false, expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertTrue(fakeApi.launcherModelsCalls.isEmpty())

        // 22. R8 P1-3 / R9 P2-3 & P2-8: confirmPendingSwitch & cancelPendingSwitch enforce expectedOperationId,
        // expectedScope (session, pinnedManager, unloaded state), AND reject cancellation while switchSubmitting!
        val sessAClaude = sessA.copy(launcher = "claude", agent = "claude")
        state.value = state.value.copy(
            sessions = listOf(sessAClaude, sessB),
            selectedAssistantSessionKey = sessAClaude.key,
            hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.SEGMENTS, AssistantReadinessFeature),
        )
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        // sessAClaude runs on claude engine, so picking "codex" prepares a pending cross-engine switch!
        coordinator.applyModelPick("codex", "gpt-5.4", null, expectedHubGen = 10L)
        advanceUntilIdle()
        val liveOpId = state.value.assistantModels.pendingSwitch?.request?.operationId
        assertNotNull(liveOpId)
        val liveScopeA = persona.spacepro.state.SpatialModelsScopeToken(
            manager = state.value.assistantModels.loadedManager,
            pinnedManager = state.value.assistantModels.loadedPinnedManager,
            sessionKey = state.value.assistantModels.loadedSessionKey,
        )
        fakeApi.submittedSwitchOpIds.clear()

        // Stale operationId MUST fail with Conflict and NOT submit or clear the newer pending switch!
        coordinator.confirmPendingSwitch(expectedHubGen = 10L, expectedOperationId = "stale-op-id", expectedScope = liveScopeA)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertTrue(fakeApi.submittedSwitchOpIds.isEmpty())
        assertEquals(liveOpId, state.value.assistantModels.pendingSwitch?.request?.operationId)

        // Matching operationId with stale session scope, mismatched pinnedManager, or unloaded state MUST fail with Conflict!
        coordinator.confirmPendingSwitch(
            expectedHubGen = 10L,
            expectedOperationId = liveOpId,
            expectedScope = liveScopeA.copy(sessionKey = sessB.key),
        )
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertTrue(fakeApi.submittedSwitchOpIds.isEmpty())

        coordinator.confirmPendingSwitch(
            expectedHubGen = 10L,
            expectedOperationId = liveOpId,
            expectedScope = liveScopeA.copy(pinnedManager = "m-other"),
        )
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertTrue(fakeApi.submittedSwitchOpIds.isEmpty())

        val savedPendingBeforeUnload = state.value.assistantModels
        state.value = state.value.copy(assistantModels = savedPendingBeforeUnload.copy(loaded = false))
        coordinator.confirmPendingSwitch(expectedHubGen = 10L, expectedOperationId = liveOpId, expectedScope = liveScopeA)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertTrue(fakeApi.submittedSwitchOpIds.isEmpty())
        state.value = state.value.copy(assistantModels = savedPendingBeforeUnload)

        // Stale cancel MUST NOT dismiss the newer pending switch!
        coordinator.cancelPendingSwitch(expectedHubGen = 10L, expectedOperationId = "stale-op-id")
        assertEquals(liveOpId, state.value.assistantModels.pendingSwitch?.request?.operationId)

        // R9 P2-3: Matching cancel while switchSubmitting is true MUST preserve pendingSwitch so retryable failure keeps retry state!
        val submitGate = CompletableDeferred<Unit>()
        fakeApi.submitSwitchGate = submitGate
        coordinator.confirmPendingSwitch(expectedHubGen = 10L, expectedOperationId = liveOpId, expectedScope = liveScopeA)
        testScheduler.runCurrent()
        assertTrue(state.value.assistantModels.switchSubmitting)
        coordinator.cancelPendingSwitch(expectedHubGen = 10L, expectedOperationId = liveOpId)
        assertEquals(liveOpId, state.value.assistantModels.pendingSwitch?.request?.operationId)
        // Complete submission with retryable Timeout -> pendingSwitch MUST still be preserved for idempotent retry!
        submitGate.completeExceptionally(HubFailure(HubError.Timeout, "switch timeout", retryable = true))
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.switchSubmitting)
        assertEquals(liveOpId, state.value.assistantModels.pendingSwitch?.request?.operationId)

        // Matching cancel after submission finishes dismisses cleanly
        coordinator.cancelPendingSwitch(expectedHubGen = 10L, expectedOperationId = liveOpId)
        assertNull(state.value.assistantModels.pendingSwitch)

        runWave44HardeningPart2(
            scope = scope,
            fakeApi = fakeApi,
            sessA = sessA,
            sessB = sessB,
            state = state,
            coordinator = coordinator,
        )
        runWave44HardeningPart3(
            scope = scope,
            fakeApi = fakeApi,
            sessA = sessA,
            sessB = sessB,
            state = state,
            coordinator = coordinator,
        )
    }

    private suspend fun kotlinx.coroutines.test.TestScope.runWave44HardeningPart2(
        scope: TestScope,
        fakeApi: FakeModelsAssistantManagement,
        sessA: Session,
        sessB: Session,
        state: MutableStateFlow<SpatialUiState>,
        coordinator: SpatialAssistantModelsCoordinator,
    ) {
        // 23. R8 P2-1 / R9 P2-2 & P2-9:
        // (a) Interrupted explicit launcher refresh=true survives A -> B -> A (suspended) -> B -> A!
        val codexBounceGate = CompletableDeferred<LauncherModels?>()
        fakeApi.deferredLauncherModels["codex"] = codexBounceGate
        coordinator.selectLauncher("codex", refresh = true, expectedHubGen = 10L)
        testScheduler.runCurrent()

        // Switch to B and complete B
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        coordinator.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()

        // Return to A, suspend A's replacement refresh on rolesGate BEFORE it commits, then bounce back to B!
        val aMidBounceGate = CompletableDeferred<ModelRolesView>()
        fakeApi.rolesGate = aMidBounceGate
        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        coordinator.syncScope(expectedHubGen = 10L)
        testScheduler.runCurrent()

        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        coordinator.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()

        // Return to A again and let it finish -> MUST STILL request codex with refresh=true!
        fakeApi.launcherModelsCalls.clear()
        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        coordinator.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertTrue(fakeApi.launcherModelsCalls.any { it == ("codex" to true) })

        // (b) R9 P2-2: selectLauncher completing after active session moved to B (before B's refresh cancels it)
        // MUST record interruptedModelsLoads so returning to A replays refresh=true!
        val lateDiscardGate = CompletableDeferred<LauncherModels?>()
        fakeApi.deferredLauncherModels["codex"] = lateDiscardGate
        coordinator.selectLauncher("codex", refresh = true, expectedHubGen = 10L)
        testScheduler.runCurrent()
        // Move active session to B WITHOUT calling refresh/syncScope yet, then complete A's lookup -> discarded!
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        lateDiscardGate.complete(LauncherModels(agent = "codex", models = listOf(AgentModel(id = "gpt-5.4", isDefault = true))))
        advanceUntilIdle()
        // Bounce back to A (A is still loaded!) -> syncScope MUST replay ("codex" to true)!
        fakeApi.launcherModelsCalls.clear()
        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        coordinator.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(listOf("codex" to true), fakeApi.launcherModelsCalls)

        // (c) R9 P2-9 / R10 P2-8: Genuine needsFollowUpRefresh=true starting from a DIFFERENT cached launcher ("claude")
        // MUST forward BOTH preferredLauncher="codex" AND refreshModels=true to the SECOND (follow-up) call!
        fakeApi.rolesView = ModelRolesView(
            revision = 11L,
            roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true)),
        )
        coordinator.refresh(expectedHubGen = 10L, preferredLauncher = "claude")
        advanceUntilIdle()
        assertEquals("claude", state.value.assistantModels.selectedLauncherName)
        // Start suspended refresh on A with preferredLauncher="codex", refreshModels=true
        val followUpModelsGate = CompletableDeferred<ModelRolesView>()
        fakeApi.rolesGate = followUpModelsGate
        fakeApi.launcherModelsCalls.clear()
        coordinator.refresh(expectedHubGen = 10L, refreshLaunchers = false, refreshModels = true, preferredLauncher = "codex")
        testScheduler.runCurrent()
        // Trigger a role save on m-a while active session temporarily points to sessB so loadedRolesEpoch stays behind!
        val followUpSaveGate = CompletableDeferred<ModelRoleSave>()
        fakeApi.saveRoleGate = followUpSaveGate
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "fup", launcher = "claude", model = "claude-opus-4-6", baseRevision = 11L),
            expectedHubGen = 10L,
        )
        testScheduler.runCurrent()
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        val rev11 = ModelRolesView(revision = 12L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true), "fup" to ModelRole()))
        fakeApi.rolesView = rev11
        followUpSaveGate.complete(ModelRoleSave.Saved(rev11))
        testScheduler.runCurrent()
        // Return active session to sessA BEFORE completing followUpModelsGate!
        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        fakeApi.launcherModelsCalls.clear()
        followUpModelsGate.complete(ModelRolesView(revision = 11L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true))))
        advanceUntilIdle()
        // BOTH the original refresh AND the triggered follow-up refresh MUST explicitly call ("codex", true) — NOT ("claude", false)!
        assertEquals(12L, state.value.assistantModels.rolesView?.revision)
        assertEquals(listOf("codex" to true, "codex" to true), fakeApi.launcherModelsCalls)

        // 24. R9 P1-2: deleteModelRole with stale expectedRevision fails with Conflict after refresh replaces role!
        fakeApi.deletedRoleManagers.clear()
        coordinator.deleteModelRole("fup", expectedHubGen = 10L, expectedRevision = 11L)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertTrue(fakeApi.deletedRoleManagers.isEmpty())
        assertTrue(state.value.assistantModels.rolesView?.roles?.containsKey("fup") == true)

        // 25. R9 P2-1 / R10 P2-1: Late restoreLastGoodModel for an unstamped session (manager == null) pinned to m-a
        // MUST NOT overwrite sessions even when B's refresh is SUSPENDED after default-manager discovery!
        var liveDefaultMgr = "m-a"
        coordinator.defaultManagerIdOverride = { liveDefaultMgr }
        val unstampedA = Session(
            machineId = "mac",
            sessionId = "s-unstamped",
            title = "Default",
            assistant = true,
            manager = null,
            launcher = "claude",
            modelPick = ModelPick(launcher = "claude", model = "old-a"),
        )
        state.value = state.value.copy(
            sessions = listOf(unstampedA),
            selectedAssistantSessionKey = unstampedA.key,
            mainAssistantSessionId = "s-unstamped",
        )
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals("m-a", state.value.assistantModels.loadedPinnedManager)

        val unstampedRestoreGate = CompletableDeferred<LastGoodRestore?>()
        fakeApi.restoreLastGoodGate = unstampedRestoreGate
        coordinator.restoreLastGoodModel(expectedHubGen = 10L)
        testScheduler.runCurrent()

        // Hub default switches to m-b and starts refreshing, SUSPENDED on rolesGate AFTER discovering m-b!
        liveDefaultMgr = "m-b"
        val midRefreshGateB = CompletableDeferred<ModelRolesView>()
        fakeApi.rolesGate = midRefreshGateB
        state.value = state.value.copy(
            sessions = listOf(unstampedA.copy(modelPick = ModelPick(launcher = "codex", model = "new-b"))),
        )
        coordinator.refresh(expectedHubGen = 10L)
        testScheduler.runCurrent()
        // Note: loadedPinnedManager is STILL "m-a" because B hasn't committed yet!
        assertEquals("m-a", state.value.assistantModels.loadedPinnedManager)

        // Late restore from m-a completes during this interval -> MUST NOT overwrite m-b's session modelPick!
        unstampedRestoreGate.complete(LastGoodRestore(ok = true, modelPick = ModelPick(launcher = "claude", model = "stale-a")))
        testScheduler.runCurrent()
        assertEquals("new-b", state.value.activeAssistantSession?.modelPick?.model)
        midRefreshGateB.complete(fakeApi.rolesView)
        advanceUntilIdle()
        assertEquals("m-b", state.value.assistantModels.loadedPinnedManager)
        assertEquals("new-b", state.value.activeAssistantSession?.modelPick?.model)
        coordinator.defaultManagerIdOverride = null

        // 26. R9 P2-6 / R10 P2-6: 404 `no_manager` from modelRoles() AND probeReadiness() MUST stay Failed
        // (NEVER NotSupported / ReadinessUnavailable and NEVER flip readinessSupported/rolesSupported to false)!
        state.value = state.value.copy(sessions = listOf(sessA, sessB), selectedAssistantSessionKey = sessA.key, mainAssistantSessionId = "s-a")
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.rolesSupported)
        assertTrue(state.value.assistantModels.readinessSupported)
        fakeApi.failModelRolesWith = HubFailure(HubError.Server, "no_manager", status = 404, code = "no_manager")
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.rolesSupported)
        assertNotNull(state.value.assistantModels.rolesView)
        assertEquals(SpatialAssistantModelsErrorKind.Failed, state.value.assistantModels.feedbackErrorKind)
        fakeApi.failModelRolesWith = null

        fakeApi.failReadinessWith = HubFailure(HubError.Server, "no_manager", status = 404, code = "no_manager")
        coordinator.probeReadiness(expectedHubGen = 10L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.readinessSupported)
        assertEquals(SpatialAssistantModelsErrorKind.Failed, state.value.assistantModels.feedbackErrorKind)
        fakeApi.failReadinessWith = null

        // 27. R10 P2-2 / R11 P2-2: A -> B -> A bounce during switch submission MUST preserve retryable pendingSwitch
        // (both operationId AND expectedEpoch!), AND explicit_switch_required fallback clears prior retry entry!
        val sessAClaudeBounce = sessA.copy(launcher = "claude", agent = "claude")
        state.value = state.value.copy(
            sessions = listOf(sessAClaudeBounce, sessB),
            selectedAssistantSessionKey = sessAClaudeBounce.key,
            hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.SEGMENTS, AssistantReadinessFeature),
        )
        coordinator.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        coordinator.applyModelPick("codex", "gpt-5.4", null, expectedHubGen = 10L)
        advanceUntilIdle()
        val bounceOpId = state.value.assistantModels.pendingSwitch?.request?.operationId
        val bounceEpoch = state.value.assistantModels.pendingSwitch?.request?.expectedEpoch
        assertNotNull(bounceOpId)
        assertEquals(3L, bounceEpoch)
        val bounceSubmitGate = CompletableDeferred<Unit>()
        fakeApi.submitSwitchGate = bounceSubmitGate
        coordinator.confirmPendingSwitch(expectedHubGen = 10L, expectedOperationId = bounceOpId)
        testScheduler.runCurrent()

        // Bounce A -> B (clears pendingSwitch on B's refresh) -> A while submission is still in flight!
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        coordinator.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.pendingSwitch)

        state.value = state.value.copy(selectedAssistantSessionKey = sessAClaudeBounce.key)
        coordinator.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        // Now retryable timeout arrives -> MUST restore pendingSwitch with identical operationId & expectedEpoch!
        bounceSubmitGate.completeExceptionally(HubFailure(HubError.Timeout, "switch timeout", retryable = true))
        advanceUntilIdle()
        assertEquals(bounceOpId, state.value.assistantModels.pendingSwitch?.request?.operationId)
        assertEquals(bounceEpoch, state.value.assistantModels.pendingSwitch?.request?.expectedEpoch)
        coordinator.cancelPendingSwitch(expectedHubGen = 10L, expectedOperationId = bounceOpId)

        // 28. R10 P2-5: Unicode whitespace (e.g. U+3000) is rejected by isValidProfileValue, selectLauncher, and applyModelPick!
        assertFalse(SpatialAssistantModelsModel.isValidProfileValue("claude\u3000"))
        assertFalse(SpatialAssistantModelsModel.isValidProfileValue("gpt-5.4\u00a0"))
        fakeApi.launcherModelsCalls.clear()
        coordinator.selectLauncher("claude\u3000", expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.InvalidLauncher, state.value.assistantModels.feedbackErrorKind)
        assertTrue(fakeApi.launcherModelsCalls.isEmpty())
        fakeApi.setModelPickManagers.clear()
        coordinator.applyModelPick("claude\u3000", "claude-opus-4-6", null, expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.InvalidLauncher, state.value.assistantModels.feedbackErrorKind)
        assertTrue(fakeApi.setModelPickManagers.isEmpty())
    }

    private suspend fun kotlinx.coroutines.test.TestScope.runWave44HardeningPart3(
        scope: TestScope,
        fakeApi: FakeModelsAssistantManagement,
        sessA: Session,
        sessB: Session,
        state: MutableStateFlow<SpatialUiState>,
        coordinator: SpatialAssistantModelsCoordinator,
    ) {
        // 29. R11 P1-2 / R12 P1-2 & P2-2:
        // (a) Cancelling a refresh that discovered a new default manager forces syncScope reload & rejects obsolete mutations;
        // (b) Shared SpatialDefaultManagerDiscovery invalidates Models immediately when Governance observes a new default!
        // (c) Retryable switch storage keys on concrete effectiveManager so unstamped default A vs B never collide!
        val sharedDiscovery = persona.spacepro.state.SpatialDefaultManagerDiscovery()
        val sharedLock = Any()
        val modelsShared = SpatialAssistantModelsCoordinator(
            hubStorageLock = sharedLock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { 10L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = sharedDiscovery,
        ).apply {
            assistantManagementOverride = fakeApi
        }
        var obsDefaultMgr = "m-old"
        modelsShared.defaultManagerIdOverride = { obsDefaultMgr }
        val unstampedM1 = Session(machineId = "mac", sessionId = "um-1", title = "UM1", assistant = true, manager = null, launcher = "claude", agent = "claude")
        val unstampedM2 = Session(machineId = "mac", sessionId = "um-2", title = "UM2", assistant = true, manager = null, launcher = "claude", agent = "claude")
        state.value = state.value.copy(
            sessions = listOf(unstampedM1, unstampedM2),
            selectedAssistantSessionKey = unstampedM1.key,
            mainAssistantSessionId = "um-1",
            hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.SEGMENTS, AssistantReadinessFeature),
        )
        modelsShared.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals("m-old", state.value.assistantModels.loadedPinnedManager)

        // Create a retryable pending switch on unstamped default "m-old"
        modelsShared.applyModelPick("codex", "gpt-5.4", null, expectedHubGen = 10L)
        advanceUntilIdle()
        val oldRetryOpId = state.value.assistantModels.pendingSwitch?.request?.operationId
        assertNotNull(oldRetryOpId)
        fakeApi.failNextSwitchWith = HubFailure(HubError.Timeout, "timeout", retryable = true)
        modelsShared.confirmPendingSwitch(expectedHubGen = 10L, expectedOperationId = oldRetryOpId)
        advanceUntilIdle()
        assertEquals(oldRetryOpId, state.value.assistantModels.pendingSwitch?.request?.operationId)

        // Simulate Governance observing a new default manager "m-new" on the shared discovery record!
        synchronized(sharedLock) {
            val dSeq = sharedDiscovery.nextSeqLocked()
            sharedDiscovery.recordLocked(10L, dSeq, "m-new")
        }
        // Models MUST immediately reject obsolete "m-old" mutations with Conflict!
        fakeApi.dismissReadinessManagers.clear()
        modelsShared.setReadinessDismissed(true, expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertTrue(fakeApi.dismissReadinessManagers.isEmpty())

        // Models syncScope MUST reload under "m-new"; performing a pick on "m-new" MUST NOT erase "m-old"'s retry entry!
        obsDefaultMgr = "m-new"
        modelsShared.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals("m-new", state.value.assistantModels.loadedPinnedManager)
        assertNull(state.value.assistantModels.pendingSwitch)
        modelsShared.applyModelPick("claude", "claude-opus-4-6", null, expectedHubGen = 10L)
        advanceUntilIdle()

        // If default switches back to "m-old", its retryable pendingSwitch with oldRetryOpId is STILL intact!
        obsDefaultMgr = "m-old"
        modelsShared.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals("m-old", state.value.assistantModels.loadedPinnedManager)
        assertEquals(oldRetryOpId, state.value.assistantModels.pendingSwitch?.request?.operationId)

        // (d) R12 P2-2 gap: explicit_switch_required fallback cleans up previous retry entry so bouncing cannot resurrect it!
        fakeApi.failNextSetModelPickWith = AssistantRefused("explicit_switch_required", "switch needed")
        modelsShared.applyModelPick("claude", "claude-opus-4-6", null, expectedHubGen = 10L)
        advanceUntilIdle()
        val replacementOpId = state.value.assistantModels.pendingSwitch?.request?.operationId
        assertNotNull(replacementOpId)
        assertTrue(replacementOpId != oldRetryOpId)
        // Bounce to um-2 and back -> oldRetryOpId MUST NOT resurrect!
        state.value = state.value.copy(selectedAssistantSessionKey = unstampedM2.key)
        modelsShared.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        state.value = state.value.copy(selectedAssistantSessionKey = unstampedM1.key)
        modelsShared.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.pendingSwitch?.request?.operationId != oldRetryOpId)

        // 30. R13 P2-6 & P2-8:
        // (a) Successful restoreLastGoodModel clears superseded pendingSwitch & retry entry so bouncing cannot resurrect it!
        modelsShared.applyModelPick("codex", "gpt-5.4", null, expectedHubGen = 10L)
        advanceUntilIdle()
        val preRestoreOpId = state.value.assistantModels.pendingSwitch?.request?.operationId
        assertNotNull(preRestoreOpId)
        fakeApi.failNextSwitchWith = HubFailure(HubError.Timeout, "timeout", retryable = true)
        modelsShared.confirmPendingSwitch(expectedHubGen = 10L, expectedOperationId = preRestoreOpId)
        advanceUntilIdle()
        assertEquals(preRestoreOpId, state.value.assistantModels.pendingSwitch?.request?.operationId)
        modelsShared.restoreLastGoodModel(expectedHubGen = 10L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.pendingSwitch)
        state.value = state.value.copy(selectedAssistantSessionKey = unstampedM2.key)
        modelsShared.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        state.value = state.value.copy(selectedAssistantSessionKey = unstampedM1.key)
        modelsShared.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.pendingSwitch)

        // (b) parseDefaultManagerId rejects numeric/boolean/null/blank default values with Protocol HubFailure!
        for (badObj in listOf(
            kotlinx.serialization.json.JsonObject(mapOf("default" to kotlinx.serialization.json.JsonPrimitive(99))),
            kotlinx.serialization.json.JsonObject(mapOf("default" to kotlinx.serialization.json.JsonPrimitive(false))),
            kotlinx.serialization.json.JsonObject(mapOf("default" to kotlinx.serialization.json.JsonNull)),
            kotlinx.serialization.json.JsonObject(mapOf("default" to kotlinx.serialization.json.JsonPrimitive(""))),
        )) {
            var threwBad = false
            try {
                modelsShared.parseDefaultManagerId(badObj)
            } catch (f: HubFailure) {
                threwBad = f.kind == HubError.Protocol
            }
            assertTrue(threwBad)
        }

        // (c) R14 P2-7: Ordinary model pick completing after user switched conversations clears matching pendingSwitch!
        modelsShared.applyModelPick("codex", "gpt-5.4", null, expectedHubGen = 10L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.pendingSwitch)
        val pickGate = CompletableDeferred<Unit>()
        fakeApi.setModelPickGate = pickGate
        modelsShared.applyModelPick("claude", "claude-opus-4-6", null, expectedHubGen = 10L)
        testScheduler.runCurrent()
        // Switch away to um-2 BEFORE setModelPick finishes!
        state.value = state.value.copy(selectedAssistantSessionKey = unstampedM2.key)
        pickGate.complete(Unit)
        advanceUntilIdle()
        // Matching superseded pendingSwitch from um-1 MUST have been cleared!
        assertNull(state.value.assistantModels.pendingSwitch)

        // 31. R15 P2-4 & P2-5:
        // (a) Interrupted codex selection on session A MUST NOT override session B's claude launcher when B offers both!
        state.value = state.value.copy(
            sessions = listOf(sessA, sessB),
            selectedAssistantSessionKey = sessA.key,
            mainAssistantSessionId = sessA.sessionId,
        )
        modelsShared.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        val r15CodexGate = CompletableDeferred<LauncherModels?>()
        fakeApi.deferredLauncherModels["codex"] = r15CodexGate
        modelsShared.selectLauncher("codex", refresh = false, expectedHubGen = 10L)
        testScheduler.runCurrent()
        assertEquals("codex", state.value.assistantModels.selectedLauncherName)
        // Switch to sessB (whose active launcher is "claude", while both "claude" and "codex" are offered)
        val sessBClaude = sessB.copy(launcher = "claude", agent = "claude")
        state.value = state.value.copy(
            sessions = listOf(sessA, sessBClaude),
            selectedAssistantSessionKey = sessBClaude.key,
        )
        modelsShared.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals("claude", state.value.assistantModels.selectedLauncherName)

        runWave44HardeningPart4(
            fakeApi = fakeApi,
            sessA = sessA,
            sessB = sessB,
            state = state,
            coordinator = coordinator,
            sharedDiscovery = sharedDiscovery,
            sharedLock = sharedLock,
            modelsShared = modelsShared,
        )
    }

    private suspend fun kotlinx.coroutines.test.TestScope.runWave44HardeningPart4(
        fakeApi: FakeModelsAssistantManagement,
        sessA: Session,
        sessB: Session,
        state: MutableStateFlow<SpatialUiState>,
        coordinator: SpatialAssistantModelsCoordinator,
        sharedDiscovery: persona.spacepro.state.SpatialDefaultManagerDiscovery,
        sharedLock: Any,
        modelsShared: SpatialAssistantModelsCoordinator,
    ) {
        // (b) R15 P2-5: resolveInitialModelDraft places an existing non-catalog custom model into customModelInput
        // when typed models are supported, preserving it on Apply without changes!
        val offeredCatalog = listOf(
            AgentModel(id = "gpt-5.4", isDefault = true),
            AgentModel(id = "gpt-5.4-mini"),
        )
        assertEquals(
            "" to "custom-ft-model",
            SpatialAssistantModelsModel.resolveInitialModelDraft(
                savedModel = "custom-ft-model",
                offeredModels = offeredCatalog,
                allowTypedModels = true,
                catalogLoading = false,
            ),
        )
        assertEquals(
            "gpt-5.4" to "",
            SpatialAssistantModelsModel.resolveInitialModelDraft(
                savedModel = "gpt-5.4",
                offeredModels = offeredCatalog,
                allowTypedModels = true,
                catalogLoading = false,
            ),
        )
        assertEquals(
            "custom-ft-model" to "",
            SpatialAssistantModelsModel.resolveInitialModelDraft(
                savedModel = "custom-ft-model",
                offeredModels = offeredCatalog,
                allowTypedModels = false,
                catalogLoading = false,
            ),
        )

        // 32. R16 P2-4, P2-5, P2-8, P2-9, P2-10:
        // (a) R16 P2-5: No-session launcher discovery MUST choose a computer owned by effectiveManager (NEVER another manager's)!
        val machineB = persona.core.contracts.Machine(id = "mac-b", name = "Mac B", online = true, manager = "m-other")
        val machineA = persona.core.contracts.Machine(id = "mac-a", name = "Mac A", online = true, manager = "m-default-r16")
        modelsShared.defaultManagerIdOverride = { "m-default-r16" }
        state.value = state.value.copy(
            machines = listOf(machineB, machineA),
            sessions = emptyList(),
            selectedAssistantSessionKey = null,
            mainAssistantSessionId = null,
        )
        modelsShared.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals("mac-a", state.value.assistantModels.loadedMachineId)
        assertEquals("m-default-r16", state.value.assistantModels.loadedPinnedManager)

        // (b) R16 P2-8 & P2-9: allowsTypedModel respects locked/fixed/external; selectableEffortsFor honors effortRule="any";
        // resolveSubmissionModelAndEffort preserves unchanged custom model's saved effort & respects locked launchers!
        val fixedModels = LauncherModels(agent = "claude", models = offeredCatalog, modelPolicy = "fixed", effortRule = "listed")
        val lockedModels = LauncherModels(agent = "codex", models = offeredCatalog, locked = "--model pinned", effortRule = "any")
        val anyRuleModels = LauncherModels(agent = "claude", models = offeredCatalog, modelPolicy = "passthrough", effortRule = "any")
        val featuresWithTyped = setOf(PersonaModelPanel.TYPED_MODELS)
        assertFalse(SpatialAssistantModelsModel.allowsTypedModel(featuresWithTyped, fixedModels, demoMode = false))
        assertFalse(SpatialAssistantModelsModel.allowsTypedModel(featuresWithTyped, lockedModels, demoMode = false))
        assertFalse(SpatialAssistantModelsModel.allowsTypedModel(featuresWithTyped, anyRuleModels, demoMode = false, launcherName = "persona_ext_foo"))
        assertTrue(SpatialAssistantModelsModel.allowsTypedModel(featuresWithTyped, anyRuleModels, demoMode = false))

        assertEquals(
            SpatialAssistantModelsModel.STANDARD_EFFORTS,
            SpatialAssistantModelsModel.selectableEffortsFor(anyRuleModels, null, isTypedCustomModel = true),
        )
        assertEquals(
            persona.spacepro.state.SpatialModelPickSubmission("custom-ft-model", "high", unresolvedFixedModel = false),
            SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
                launcherModels = anyRuleModels,
                offeredModels = offeredCatalog,
                allowTypedModels = true,
                draftModelId = "",
                customModelInput = "custom-ft-model",
                draftEffort = "high",
                savedPickModel = "custom-ft-model",
                savedPickEffort = "high",
            ),
        )
        // R20-P2-3: Locked launchers are fixed — non-empty retained draft MUST return unresolvedFixedModel=true,
        // while an explicitly cleared empty draft submits model=null (launcher default) cleanly!
        assertEquals(
            persona.spacepro.state.SpatialModelPickSubmission(null, null, unresolvedFixedModel = true),
            SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
                launcherModels = lockedModels,
                offeredModels = offeredCatalog,
                allowTypedModels = false,
                draftModelId = "gpt-5.4",
                customModelInput = "",
                draftEffort = "",
                savedPickModel = null,
                savedPickEffort = null,
            ),
        )
        assertEquals(
            persona.spacepro.state.SpatialModelPickSubmission(null, null, unresolvedFixedModel = true),
            SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
                launcherModels = lockedModels,
                offeredModels = offeredCatalog,
                allowTypedModels = false,
                draftModelId = "",
                customModelInput = "custom-ft-model",
                draftEffort = "",
                savedPickModel = null,
                savedPickEffort = null,
            ),
        )
        assertEquals(
            persona.spacepro.state.SpatialModelPickSubmission(null, "high", unresolvedFixedModel = false),
            SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
                launcherModels = lockedModels,
                offeredModels = offeredCatalog,
                allowTypedModels = false,
                draftModelId = "",
                customModelInput = "",
                draftEffort = "high",
                savedPickModel = null,
                savedPickEffort = null,
            ),
        )

        // (c) R17 P2-6, P2-7, P2-8 & R21 P2-10, P2-11: Fixed-catalog aliases/resolved equivalence,
        // isDefault wire omission (PersonaModelPanel.kt:460-463), disappearing typed-capable catalog selection,
        // unresolved fixed rejection, remembered custom=true catalog row preserving "none" effort, and null-catalog agent check!
        val aliasCatalog = listOf(
            AgentModel(id = "claude-opus-4-6", resolved = "anthropic/claude-opus-4-6-20260101", aliases = listOf("opus"), isDefault = true),
            AgentModel(id = "claude-sonnet-4-6", resolved = "anthropic/claude-sonnet-4-6-20260101", aliases = listOf("sonnet"), isDefault = false),
            AgentModel(id = "my-remembered-ft", custom = true),
        )
        val fixedAliasLauncher = LauncherModels(agent = "claude", models = aliasCatalog, modelPolicy = "fixed", effortRule = "listed")
        assertEquals(
            "claude-opus-4-6" to "",
            SpatialAssistantModelsModel.resolveInitialModelDraft("opus", aliasCatalog, allowTypedModels = false),
        )
        // R21-P2-11: Selecting an isDefault catalog row omits wire model (`null`), while non-default alias submits canonical ID!
        assertEquals(
            persona.spacepro.state.SpatialModelPickSubmission(null, null, unresolvedFixedModel = false),
            SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
                launcherModels = fixedAliasLauncher,
                offeredModels = aliasCatalog,
                allowTypedModels = false,
                draftModelId = "opus",
                customModelInput = "",
                draftEffort = "",
                savedPickModel = "opus",
                savedPickEffort = null,
            ),
        )
        assertEquals(
            persona.spacepro.state.SpatialModelPickSubmission("claude-sonnet-4-6", null, unresolvedFixedModel = false),
            SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
                launcherModels = fixedAliasLauncher,
                offeredModels = aliasCatalog,
                allowTypedModels = false,
                draftModelId = "sonnet",
                customModelInput = "",
                draftEffort = "",
                savedPickModel = "sonnet",
                savedPickEffort = null,
            ),
        )
        // R21-P2-10: Disappearing catalog selection (draftModelId non-empty, customModelInput empty) MUST set unresolvedFixedModel=true
        // even when allowTypedModels == true instead of silently submitting null/default!
        assertTrue(
            SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
                launcherModels = anyRuleModels,
                offeredModels = aliasCatalog,
                allowTypedModels = true,
                draftModelId = "removed-catalog-model",
                customModelInput = "",
                draftEffort = "",
                savedPickModel = null,
                savedPickEffort = null,
            ).unresolvedFixedModel,
        )
        assertTrue(
            SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
                launcherModels = fixedAliasLauncher,
                offeredModels = aliasCatalog,
                allowTypedModels = false,
                draftModelId = "unlisted-model",
                customModelInput = "",
                draftEffort = "",
                savedPickModel = "unlisted-model",
                savedPickEffort = null,
            ).unresolvedFixedModel,
        )
        val codexRememberedLauncher = LauncherModels(agent = "codex", models = aliasCatalog, modelPolicy = "passthrough", effortRule = "any")
        assertEquals(
            persona.spacepro.state.SpatialModelPickSubmission("my-remembered-ft", "none", unresolvedFixedModel = false),
            SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
                launcherModels = codexRememberedLauncher,
                offeredModels = aliasCatalog,
                allowTypedModels = true,
                draftModelId = "my-remembered-ft",
                customModelInput = "",
                draftEffort = "none",
                savedPickModel = "my-remembered-ft",
                savedPickEffort = "none",
            ),
        )
        assertFalse(SpatialAssistantModelsModel.allowsTypedModel(featuresWithTyped, null, demoMode = false, launcherName = "agy", launcherAgent = "agy"))
        assertTrue(SpatialAssistantModelsModel.allowsTypedModel(featuresWithTyped, null, demoMode = false, launcherName = "codex", launcherAgent = "codex"))

        // (d) R17 P2-5: Reassigning computer mac-a to another manager MUST reject stale selectLauncher with Conflict
        // AND trigger reload onto newly owned mac-a2 on syncScope!
        val machineA2 = persona.core.contracts.Machine(id = "mac-a2", name = "Mac A2", online = true, manager = "m-default-r16")
        state.value = state.value.copy(
            machines = listOf(machineA.copy(manager = "m-other"), machineA2),
        )
        fakeApi.launcherModelsCalls.clear()
        modelsShared.selectLauncher("codex", refresh = false, expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertTrue(fakeApi.launcherModelsCalls.isEmpty())
        modelsShared.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals("mac-a2", state.value.assistantModels.loadedMachineId)

        // (e) R17 P2-2 & P2-3: After A -> B -> A owner-epoch advance:
        // (1) partial refresh failure on roles clears pre-B cached roles & retries on next syncScope;
        // (2) a delayed pre-B role save completing AFTER fresh post-B A load is discarded (never overwrites revision)!
        fakeApi.rolesView = ModelRolesView(revision = 20L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true), "pre-b" to ModelRole()))
        modelsShared.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(20L, state.value.assistantModels.rolesView?.revision)
        val preBRoleSaveGate = CompletableDeferred<ModelRoleSave>()
        fakeApi.saveRoleGate = preBRoleSaveGate
        modelsShared.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "stale-pre-b", launcher = "claude", model = "claude-opus-4-6", baseRevision = 20L),
            expectedHubGen = 10L,
        )
        testScheduler.runCurrent()
        // Move discovery A -> B -> A!
        synchronized(sharedLock) {
            val s1 = sharedDiscovery.nextSeqLocked()
            sharedDiscovery.recordLocked(10L, s1, "m-other")
            val s2 = sharedDiscovery.nextSeqLocked()
            sharedDiscovery.recordLocked(10L, s2, "m-default-r16")
        }
        // Partial refresh failure on roles MUST clear pre-B roles (never keep rev 20 under new epoch!) and retry on syncScope!
        fakeApi.failModelRolesWith = HubFailure(HubError.Server, "roles 503", status = 503)
        modelsShared.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.rolesView)
        fakeApi.failModelRolesWith = null
        fakeApi.rolesView = ModelRolesView(revision = 25L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true), "post-b" to ModelRole()))
        modelsShared.syncScope(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals(25L, state.value.assistantModels.rolesView?.revision)
        // Release delayed pre-B role save (rev 21) -> MUST be discarded so rev 25 stays intact!
        preBRoleSaveGate.complete(
            ModelRoleSave.Saved(
                ModelRolesView(revision = 21L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true), "stale-pre-b" to ModelRole())),
            ),
        )
        advanceUntilIdle()
        assertEquals(25L, state.value.assistantModels.rolesView?.revision)
        assertTrue(state.value.assistantModels.rolesView?.roles?.containsKey("post-b") == true)

        // (f) R16 P2-10: isPlainLastGoodNotFound preserves coded 404 `no_manager` while returning true for plain 404!
        assertFalse(modelsShared.isPlainLastGoodNotFound(HubFailure(HubError.Server, "no_manager", status = 404, code = "no_manager")))
        assertTrue(modelsShared.isPlainLastGoodNotFound(HubFailure(HubError.Server, "not found", status = 404, code = null)))

        // (g) R16 P2-4: Demo refresh switching A (codex) -> B (claude) MUST NOT leak A's launcher onto B!
        val demoA = Session(machineId = "mac", sessionId = "d-a", title = "DA", assistant = true, launcher = "codex")
        val demoB = Session(machineId = "mac", sessionId = "d-b", title = "DB", assistant = true, launcher = "claude")
        state.value = state.value.copy(
            workspaceMode = WorkspaceMode.Demo,
            sessions = listOf(demoA, demoB),
            selectedAssistantSessionKey = demoA.key,
            assistantModels = persona.spacepro.state.SpatialAssistantModelsState(),
        )
        modelsShared.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals("codex", state.value.assistantModels.selectedLauncherName)
        state.value = state.value.copy(selectedAssistantSessionKey = demoB.key)
        modelsShared.refresh(expectedHubGen = 10L)
        advanceUntilIdle()
        assertEquals("claude", state.value.assistantModels.selectedLauncherName)
    }

    @Test
    fun coordinator_r18HardeningMachineOwnershipCatalogMatchingRevisionsLivePickAndTransport() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val sharedLock = Any()
        val runtime = persona.spacepro.state.SpatialHubRuntime(hubStorageLock = sharedLock)
        val sessA = Session(
            machineId = "mac-1",
            sessionId = "s-r18",
            title = "R18 Session",
            assistant = true,
            manager = "m-a",
            launcher = "claude",
            modelPick = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high"),
        )
        val mac1 = persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = "m-a")
        val mac2 = persona.core.contracts.Machine(id = "mac-2", name = "Mac 2", online = true, manager = "m-a")
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.test",
                    hubId = "hub-1",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.TYPED_MODELS),
                machines = listOf(mac1, mac2),
                sessions = listOf(sessA),
                selectedAssistantSessionKey = sessA.key,
            ),
        )
        val fakeApi = FakeModelsAssistantManagement()
        val reconciledSessionKeys = mutableListOf<SessionKey>()
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = sharedLock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { 20L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            reconcileAuthoritativeSession = { _, key, _, _, _ ->
                reconciledSessionKeys += key
                persona.spacepro.state.SessionReconcileOutcome.Applied
            },
        ).apply {
            assistantManagementOverride = fakeApi
        }

        // 1. R18-P2-4: Active-session computer reassigned by MachinesEvent before SessionsEvent updates session manager!
        coordinator.refresh(expectedHubGen = 20L)
        advanceUntilIdle()
        assertEquals("mac-1", state.value.assistantModels.loadedMachineId)
        // Reassign mac-1 to "m-b" while sessA still claims manager="m-a" and machineId="mac-1"!
        state.value = state.value.copy(machines = listOf(mac1.copy(manager = "m-b"), mac2))
        fakeApi.lastRequestedMachineIds.clear()
        coordinator.selectLauncher("codex", refresh = false, expectedHubGen = 20L)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertTrue(fakeApi.lastRequestedMachineIds.isEmpty())
        // syncScope MUST reload without sending ANY request to reassigned mac-1!
        coordinator.syncScope(expectedHubGen = 20L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.loadedMachineId)
        assertFalse("mac-1" in fakeApi.lastRequestedMachineIds)
        // Restore mac-1 to "m-a", start in-flight selectLauncher, then reassign mid-flight -> MUST discard catalog!
        state.value = state.value.copy(machines = listOf(mac1, mac2))
        coordinator.syncScope(expectedHubGen = 20L)
        advanceUntilIdle()
        assertEquals("mac-1", state.value.assistantModels.loadedMachineId)
        val midReassignGate = CompletableDeferred<LauncherModels?>()
        fakeApi.deferredLauncherModels["codex"] = midReassignGate
        coordinator.selectLauncher("codex", refresh = false, expectedHubGen = 20L)
        testScheduler.runCurrent()
        state.value = state.value.copy(machines = listOf(mac1.copy(manager = "m-b"), mac2))
        midReassignGate.complete(LauncherModels(agent = "codex", models = listOf(AgentModel(id = "gpt-5.4"))))
        advanceUntilIdle()
        assertNull(state.value.assistantModels.selectedLauncherModels)

        // 2. R18-P2-5: Sessionless replacement-machine refresh failure MUST clear previous computer's catalog
        // AND mid-flight reassignment before commit MUST discard and schedule follow-up refresh!
        state.value = state.value.copy(
            machines = listOf(mac1.copy(manager = null), mac2.copy(manager = null)),
            sessions = emptyList(),
            selectedAssistantSessionKey = null,
            assistantModels = persona.spacepro.state.SpatialAssistantModelsState(),
        )
        coordinator.refresh(expectedHubGen = 20L)
        advanceUntilIdle()
        assertEquals("mac-1", state.value.assistantModels.loadedMachineId)
        assertNotNull(state.value.assistantModels.launcherList)
        assertNotNull(state.value.assistantModels.selectedLauncherModels)
        // Reassign mac-1 to "m-other"; replacement mac-2 fails launchers with 503!
        state.value = state.value.copy(machines = listOf(mac1.copy(manager = "m-other"), mac2.copy(manager = null)))
        fakeApi.failMainLauncherListWith = HubFailure(HubError.Server, "mac-2 503", status = 503)
        coordinator.syncScope(expectedHubGen = 20L)
        advanceUntilIdle()
        assertEquals("mac-2", state.value.assistantModels.loadedMachineId)
        assertNull(state.value.assistantModels.launcherList)
        assertNull(state.value.assistantModels.selectedLauncherModels)
        fakeApi.failMainLauncherListWith = null
        // Mid-flight ownership loss of mac-2 during refresh MUST discard commit, dispatch ZERO launcherModels
        // calls to reassigned mac-2 (R19-P2-3), and re-run refresh!
        fakeApi.launcherModelsMachineIds.clear()
        val midRefreshGate = CompletableDeferred<Unit>()
        fakeApi.mainLauncherListGate = midRefreshGate
        coordinator.refresh(expectedHubGen = 20L)
        testScheduler.runCurrent()
        state.value = state.value.copy(machines = listOf(mac1.copy(manager = "m-other"), mac2.copy(manager = "m-other")))
        midRefreshGate.complete(Unit)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.loadedMachineId)
        assertNull(state.value.assistantModels.launcherList)
        assertFalse("mac-2" in fakeApi.launcherModelsMachineIds)

        // 3. R18-P2-6, P2-7, P2-8, P2-9, P2-10: Catalog selection, empty/null fixed catalog, default vs concrete row,
        // folded effortModels aliases, remembered custom row "none" preservation, and 256-byte typedModelId contract!
        // (P2-6) Empty fixed catalog AND null catalog with non-empty draft MUST set unresolvedFixedModel=true!
        val emptyFixed = LauncherModels(agent = "agy", models = emptyList(), modelPolicy = "fixed", effortRule = "listed")
        assertTrue(
            SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
                launcherModels = emptyFixed,
                offeredModels = emptyList(),
                allowTypedModels = false,
                draftModelId = "gemini-3-pro",
                customModelInput = "",
                draftEffort = "",
                savedPickModel = "gemini-3-pro",
                savedPickEffort = null,
            ).unresolvedFixedModel,
        )
        assertTrue(
            SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
                launcherModels = null,
                offeredModels = emptyList(),
                allowTypedModels = false,
                draftModelId = "gemini-3-pro",
                customModelInput = "",
                draftEffort = "",
                savedPickModel = "gemini-3-pro",
                savedPickEffort = null,
            ).unresolvedFixedModel,
        )
        // (P2-7) Concrete row MUST beat synthetic default row when both resolve to the same concrete ID!
        val defaultVsConcrete = listOf(
            AgentModel(id = "default", resolved = "claude-opus-4-6", isDefault = true),
            AgentModel(id = "opus", resolved = "claude-opus-4-6", isDefault = false),
        )
        assertEquals("opus", SpatialAssistantModelsModel.findCatalogModel(defaultVsConcrete, "claude-opus-4-6")?.id)
        // (P2-8) Folded effortModels alias restores implied effort on initial draft AND submission!
        val foldedRow = AgentModel(
            id = "gemini-3-pro",
            aliases = listOf("gemini-3-pro-high"),
            efforts = listOf("low", "high"),
            effortModels = mapOf("low" to "gemini-3-pro-low", "high" to "gemini-3-pro-high"),
        )
        val foldedLauncher = LauncherModels(agent = "agy", models = listOf(foldedRow), modelPolicy = "fixed", effortRule = "listed")
        assertEquals(
            "gemini-3-pro" to "",
            SpatialAssistantModelsModel.resolveInitialModelDraft("gemini-3-pro-high", listOf(foldedRow), allowTypedModels = false),
        )
        assertEquals(
            "high",
            SpatialAssistantModelsModel.resolveInitialEffortDraft("gemini-3-pro-high", null, listOf(foldedRow)),
        )
        assertEquals(
            persona.spacepro.state.SpatialModelPickSubmission("gemini-3-pro", "high", unresolvedFixedModel = false),
            SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
                launcherModels = foldedLauncher,
                offeredModels = listOf(foldedRow),
                allowTypedModels = false,
                draftModelId = "gemini-3-pro-high",
                customModelInput = "",
                draftEffort = "",
                savedPickModel = "gemini-3-pro-high",
                savedPickEffort = null,
            ),
        )
        // (P2-9) Reselecting a remembered custom=true row preserves "none" effort instead of erasing it!
        val rememberedCustom = AgentModel(id = "my-remembered-ft", custom = true)
        val codexAny = LauncherModels(agent = "codex", models = listOf(rememberedCustom), modelPolicy = "passthrough", effortRule = "any")
        val keptEffort = SpatialAssistantModelsModel.resolveEffortOnCatalogModelSelect(
            launcherModels = codexAny,
            selectedModel = rememberedCustom,
            currentDraftEffort = "none",
            savedPickModel = "my-remembered-ft",
            savedPickEffort = "none",
        )
        assertEquals("none", keptEffort)
        assertEquals(
            "none",
            SpatialAssistantModelsModel.resolveEffortOnCatalogModelSelect(
                launcherModels = codexAny,
                selectedModel = rememberedCustom,
                currentDraftEffort = "",
                savedPickModel = "my-remembered-ft",
                savedPickEffort = "none",
            ),
        )
        assertEquals(
            persona.spacepro.state.SpatialModelPickSubmission("my-remembered-ft", "none", unresolvedFixedModel = false),
            SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
                launcherModels = codexAny,
                offeredModels = listOf(rememberedCustom),
                allowTypedModels = true,
                draftModelId = "my-remembered-ft",
                customModelInput = "",
                draftEffort = keptEffort,
                savedPickModel = "my-remembered-ft",
                savedPickEffort = "none",
            ),
        )
        // (P2-10) Model ID validation uses ModelPanel.typedModelId (accepts valid 240-byte ID > 200 bytes; rejects >256 & spaces)!
        val longValidModelId = "provider/" + "a".repeat(230)
        assertTrue(longValidModelId.length in 201..256)
        assertTrue(SpatialAssistantModelsModel.isValidModelId(longValidModelId))
        assertFalse(SpatialAssistantModelsModel.isValidModelId("a".repeat(257)))
        assertFalse(SpatialAssistantModelsModel.isValidModelId("claude --bad-flag"))

        // 4. R18-P2-11: Delayed same-manager role save, delete, and conflict reload CANNOT roll back a newer revision!
        state.value = state.value.copy(
            machines = listOf(mac1),
            sessions = listOf(sessA),
            selectedAssistantSessionKey = sessA.key,
            assistantModels = persona.spacepro.state.SpatialAssistantModelsState(),
        )
        fakeApi.rolesView = ModelRolesView(
            revision = 20L,
            roles = mapOf(
                SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true),
                "worker-a" to ModelRole(tier = ModelProfileTier(launcher = "claude", model = "claude-opus-4-6")),
            ),
        )
        coordinator.refresh(expectedHubGen = 20L)
        advanceUntilIdle()
        assertEquals(20L, state.value.assistantModels.rolesView?.revision)
        // (a) Delayed save returning rev 21 after refresh committed rev 25!
        val delayedSaveGate = CompletableDeferred<ModelRoleSave>()
        fakeApi.saveRoleGate = delayedSaveGate
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "late-save", launcher = "claude", model = "claude-opus-4-6", baseRevision = 20L),
            expectedHubGen = 20L,
        )
        testScheduler.runCurrent()
        fakeApi.rolesView = ModelRolesView(
            revision = 25L,
            roles = mapOf(
                SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true),
                "worker-a" to ModelRole(tier = ModelProfileTier(launcher = "claude", model = "claude-opus-4-6")),
                "remote-new" to ModelRole(),
            ),
        )
        coordinator.refresh(expectedHubGen = 20L)
        advanceUntilIdle()
        assertEquals(25L, state.value.assistantModels.rolesView?.revision)
        delayedSaveGate.complete(
            ModelRoleSave.Saved(
                ModelRolesView(revision = 21L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true))),
            ),
        )
        advanceUntilIdle()
        assertEquals(25L, state.value.assistantModels.rolesView?.revision)
        assertTrue(state.value.assistantModels.rolesView?.roles?.containsKey("remote-new") == true)
        // (b) Delayed delete returning rev 26 after refresh committed rev 30!
        val delayedDelGate = CompletableDeferred<ModelRoleSave>()
        fakeApi.deleteRoleGate = delayedDelGate
        coordinator.deleteModelRole("worker-a", expectedHubGen = 20L, expectedRevision = 25L)
        testScheduler.runCurrent()
        fakeApi.rolesView = ModelRolesView(
            revision = 30L,
            roles = mapOf(
                SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true),
                "rev30-role" to ModelRole(),
            ),
        )
        coordinator.refresh(expectedHubGen = 20L)
        advanceUntilIdle()
        assertEquals(30L, state.value.assistantModels.rolesView?.revision)
        delayedDelGate.complete(
            ModelRoleSave.Saved(
                ModelRolesView(revision = 26L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true))),
            ),
        )
        advanceUntilIdle()
        assertEquals(30L, state.value.assistantModels.rolesView?.revision)
        assertTrue(state.value.assistantModels.rolesView?.roles?.containsKey("rev30-role") == true)
        // (c) Delayed conflict reload returning rev 31 after refresh committed rev 35!
        val delayedConflictSaveGate = CompletableDeferred<ModelRoleSave>()
        val delayedConflictReloadGate = CompletableDeferred<ModelRolesView>()
        fakeApi.saveRoleGate = delayedConflictSaveGate
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "conflict-save", launcher = "claude", model = "claude-opus-4-6", baseRevision = 30L),
            expectedHubGen = 20L,
        )
        testScheduler.runCurrent()
        fakeApi.rolesGate = delayedConflictReloadGate
        delayedConflictSaveGate.complete(ModelRoleSave.Conflict)
        testScheduler.runCurrent()
        fakeApi.rolesView = ModelRolesView(
            revision = 35L,
            roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true), "rev35-role" to ModelRole()),
        )
        coordinator.refresh(expectedHubGen = 20L)
        advanceUntilIdle()
        assertEquals(35L, state.value.assistantModels.rolesView?.revision)
        delayedConflictReloadGate.complete(
            ModelRolesView(revision = 31L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true))),
        )
        advanceUntilIdle()
        assertEquals(35L, state.value.assistantModels.rolesView?.revision)
        assertTrue(state.value.assistantModels.rolesView?.roles?.containsKey("rev35-role") == true)

        // 5. R18-P2-12 & P2-11: Transient rolesView=null preserves edit draft; stale revision rebases preserving fields!
        assertEquals(
            "rev35-role",
            SpatialAssistantModelsModel.resolveRoleEditIdAfterViewChange(
                editingRoleId = "rev35-role",
                rolesView = null,
                rolesSupported = true,
                rolesForbidden = false,
            ),
        )
        assertNull(
            SpatialAssistantModelsModel.resolveRoleEditIdAfterViewChange(
                editingRoleId = "rev35-role",
                rolesView = null,
                rolesSupported = false,
                rolesForbidden = false,
            ),
        )
        val staleDraft = SpatialModelRoleDraft(
            id = "rev35-role",
            previousId = "rev35-role",
            baseRevision = 30L,
            launcher = "claude",
            model = "claude-sonnet-4-6",
            displayName = "Retained Name",
        )
        assertEquals(30L, SpatialAssistantModelsModel.staleRoleDraftRevision(staleDraft, 35L))
        assertTrue(
            SpatialAssistantModelsModel.validateRoleDraft(fakeApi.rolesView, "rev35-role", staleDraft) is ModelRoleDraftValidation.Invalid,
        )
        val rebased = SpatialAssistantModelsModel.rebaseRoleDraftToRevision(staleDraft, 35L)
        assertEquals(35L, rebased.baseRevision)
        assertEquals("Retained Name", rebased.displayName)
        assertEquals("claude-sonnet-4-6", rebased.model)
        assertNull(SpatialAssistantModelsModel.staleRoleDraftRevision(rebased, 35L))
        assertTrue(
            SpatialAssistantModelsModel.validateRoleDraft(fakeApi.rolesView, "rev35-role", rebased) is ModelRoleDraftValidation.Valid,
        )

        // 6. R18-P2-13: Delayed applyModelPick and restoreLastGoodModel MUST NOT overwrite newer live session modelPick!
        val pickGate = CompletableDeferred<Unit>()
        fakeApi.setModelPickGate = pickGate
        coordinator.applyModelPick("claude", longValidModelId, "high", expectedHubGen = 20L)
        testScheduler.runCurrent()
        // Device 2 updates modelPick via live SessionRowEvent while our applyModelPick is in flight!
        val device2Pick = ModelPick(launcher = "codex", model = "gpt-5.4", effort = "xhigh")
        val updatedRow = sessA.copy(modelPick = device2Pick)
        synchronized(sharedLock) {
            runtime.recordSessionRowEventLocked(updatedRow)
        }
        state.value = state.value.copy(sessions = listOf(updatedRow))
        pickGate.complete(Unit)
        advanceUntilIdle()
        assertEquals(device2Pick, state.value.sessions.first().modelPick)

        // Same check for delayed restoreLastGoodModel!
        val restoreGate = CompletableDeferred<LastGoodRestore?>()
        fakeApi.restoreLastGoodGate = restoreGate
        coordinator.restoreLastGoodModel(expectedHubGen = 20L)
        testScheduler.runCurrent()
        val device2Pick2 = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "max")
        val updatedRow2 = updatedRow.copy(modelPick = device2Pick2)
        synchronized(sharedLock) {
            runtime.recordSessionRowEventLocked(updatedRow2)
        }
        state.value = state.value.copy(sessions = listOf(updatedRow2))
        restoreGate.complete(
            LastGoodRestore(
                ok = true,
                modelPick = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "low"),
            ),
        )
        advanceUntilIdle()
        assertEquals(device2Pick2, state.value.sessions.first().modelPick)

        // 7. Gap #5 (Transport policy + Trilingual effort label distinctions):
        val directClient = coordinator.buildLastGoodHttpClient(okhttp3.OkHttpClient())
        assertEquals(40_000, directClient.readTimeoutMillis)
        assertFalse(directClient.followRedirects)
        assertFalse(directClient.followSslRedirects)
        assertFalse(directClient.retryOnConnectionFailure)

        val effortKeys = listOf(
            "spacepro_models_effort_minimal",
            "spacepro_models_effort_low",
            "spacepro_models_effort_medium",
            "spacepro_models_effort_high",
            "spacepro_models_effort_xhigh",
            "spacepro_models_effort_max",
            "spacepro_models_effort_ultra",
        )
        listOf("values", "values-zh", "values-ja").forEach { dir ->
            val xml = java.io.File("src/main/res/$dir/strings.xml").readText()
            val labels = effortKeys.map { k ->
                Regex("""<string name="$k">([^<]+)</string>""").find(xml)?.groupValues?.get(1)
                    ?: error("Missing $k in $dir")
            }
            assertEquals("Expected 7 distinct effort labels in $dir: $labels", effortKeys.size, labels.toSet().size)
        }
    }

    @Test
    fun coordinator_r19HardeningPendingSwitchPolicyTransitionInverseRolesCapabilityResetLivePickPinAndUnloadedEpoch() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val sharedLock = Any()
        val runtime = persona.spacepro.state.SpatialHubRuntime(hubStorageLock = sharedLock)
        val mac1 = persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = "m-a")
        val sessA = Session(
            machineId = "mac-1",
            sessionId = "s-r19-a",
            title = "A",
            assistant = true,
            manager = "m-a",
            launcher = "claude",
            modelPick = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high", pinned = true),
        )
        val sessB = Session(
            machineId = "mac-b",
            sessionId = "s-r19-b",
            title = "B",
            assistant = true,
            manager = "m-b",
            launcher = "claude",
        )
        val sessUnstamped = Session(
            machineId = "mac-u",
            sessionId = "s-r19-u",
            title = "U",
            assistant = true,
            manager = null,
            launcher = "claude",
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.test",
                    hubId = "hub-1",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.TYPED_MODELS,
                    PersonaModelPanel.SEGMENTS,
                    persona.core.contracts.api.AssistantReadinessFeature,
                ),
                machines = listOf(mac1),
                sessions = listOf(sessA, sessB, sessUnstamped),
                selectedAssistantSessionKey = sessA.key,
            ),
        )
        val sharedDiscovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        val fakeApi = FakeModelsAssistantManagement()
        val reconciledKeys = mutableListOf<SessionKey>()
        var currentDefaultMgr: String? = "m-def-a"
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = sharedLock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { 30L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = sharedDiscovery,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            reconcileAuthoritativeSession = { _, key, _, _, _ ->
                reconciledKeys += key
                persona.spacepro.state.SessionReconcileOutcome.Applied
            },
        ).apply {
            assistantManagementOverride = fakeApi
            defaultManagerIdOverride = { currentDefaultMgr }
        }

        // 1. R19-P2-4: Contradictory roster ownership clears pendingSwitch on refresh AND blocks confirmPendingSwitch / applyModelPick!
        coordinator.refresh(expectedHubGen = 30L)
        advanceUntilIdle()
        // Prepare cross-engine pendingSwitch (claude -> codex)
        coordinator.applyModelPick("codex", "gpt-5.4", "high", expectedHubGen = 30L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.pendingSwitch)
        // Reassign mac-1 to "m-b" while sessA still claims manager="m-a" and machineId="mac-1"!
        state.value = state.value.copy(machines = listOf(mac1.copy(manager = "m-b")))
        val switchesBefore = fakeApi.submittedSwitchOpIds.size
        coordinator.confirmPendingSwitch(expectedHubGen = 30L)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertEquals(switchesBefore, fakeApi.submittedSwitchOpIds.size)
        // syncScope clears loadedMachineId=null AND clears pendingSwitch!
        coordinator.syncScope(expectedHubGen = 30L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.loadedMachineId)
        assertNull(state.value.assistantModels.pendingSwitch)
        // Even with loadedMachineId=null, applyModelPick / clearModelPick / restoreLastGoodModel reject with Conflict!
        coordinator.clearModelPick(expectedHubGen = 30L)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertEquals(0, fakeApi.clearModelPickCalls)
        // Restore mac-1 ownership to "m-a"
        state.value = state.value.copy(machines = listOf(mac1))
        coordinator.syncScope(expectedHubGen = 30L)
        advanceUntilIdle()
        assertEquals("mac-1", state.value.assistantModels.loadedMachineId)

        // 2. R19-P2-5: Non-empty customModelInput after launcher becomes fixed/empty MUST yield unresolvedFixedModel=true!
        val fixedEmpty = LauncherModels(agent = "agy", models = emptyList(), modelPolicy = "fixed", effortRule = "listed")
        val policyTransitionSub = SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
            launcherModels = fixedEmpty,
            offeredModels = emptyList(),
            allowTypedModels = false,
            draftModelId = "",
            customModelInput = "my-custom-ft",
            draftEffort = "",
            savedPickModel = null,
            savedPickEffort = null,
        )
        assertTrue(policyTransitionSub.unresolvedFixedModel)
        assertNull(policyTransitionSub.model)

        // 3. R19-P2-6: Inverse roles ordering — delayed rev-21 write finishes WHILE rev-25 refresh is in flight
        // (with readiness still suspended) -> refresh MUST adopt rev 25 instead of discarding it!
        fakeApi.rolesView = ModelRolesView(
            revision = 20L,
            roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true), "old" to ModelRole()),
        )
        coordinator.refresh(expectedHubGen = 30L)
        advanceUntilIdle()
        assertEquals(20L, state.value.assistantModels.rolesView?.revision)
        val slowSaveGate = CompletableDeferred<ModelRoleSave>()
        fakeApi.saveRoleGate = slowSaveGate
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "slow-w", launcher = "claude", model = "claude-opus-4-6", baseRevision = 20L),
            expectedHubGen = 30L,
        )
        testScheduler.runCurrent()
        // Start refresh whose roles GET returns rev 25, while readiness stays suspended!
        fakeApi.rolesView = ModelRolesView(
            revision = 25L,
            roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true), "rev25-fresh" to ModelRole()),
        )
        val readinessHold = CompletableDeferred<AssistantReadiness>()
        fakeApi.readinessGate = readinessHold
        coordinator.refresh(expectedHubGen = 30L)
        testScheduler.runCurrent()
        // Delayed rev-21 save finishes FIRST (advancing loadedRolesEpoch)!
        slowSaveGate.complete(
            ModelRoleSave.Saved(
                ModelRolesView(revision = 21L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true), "slow-w" to ModelRole())),
            ),
        )
        testScheduler.runCurrent()
        assertEquals(21L, state.value.assistantModels.rolesView?.revision)
        // Now release readiness so refresh finishes -> MUST adopt rev 25!
        readinessHold.complete(AssistantReadiness(mode = AssistantReadiness.FULL, ready = true, launcher = "claude"))
        advanceUntilIdle()
        assertEquals(25L, state.value.assistantModels.rolesView?.revision)
        assertTrue(state.value.assistantModels.rolesView?.roles?.containsKey("rev25-fresh") == true)

        // 4. R19-P2-7: B's rolesSupported=false MUST reset to true on switching back to A with transient roles 503
        // so A's retained edit draft is preserved!
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        fakeApi.rolesUnavailable = true
        coordinator.syncScope(expectedHubGen = 30L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.rolesSupported)
        // Return to A while A's roles GET fails transiently with 503!
        fakeApi.rolesUnavailable = false
        fakeApi.failModelRolesWith = HubFailure(HubError.Server, "A roles 503", status = 503)
        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        coordinator.syncScope(expectedHubGen = 30L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.rolesSupported)
        assertNull(state.value.assistantModels.rolesView)
        assertEquals(
            "rev25-fresh",
            SpatialAssistantModelsModel.resolveRoleEditIdAfterViewChange(
                editingRoleId = "rev25-fresh",
                rolesView = state.value.assistantModels.rolesView,
                rolesSupported = state.value.assistantModels.rolesSupported,
                rolesForbidden = state.value.assistantModels.rolesForbidden,
            ),
        )
        fakeApi.failModelRolesWith = null
        coordinator.refresh(expectedHubGen = 30L)
        advanceUntilIdle()

        // 5. R19-P2-8 & R19-P2-9:
        // (a) Committed HTTP pick updates observation baseline so a delayed WS echo of P1 does NOT cause P2 to be discarded!
        val pick1 = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium")
        coordinator.applyModelPick("claude", "claude-sonnet-4-6", "medium", expectedHubGen = 30L)
        advanceUntilIdle()
        assertEquals(pick1, state.value.sessions.first { it.key == sessA.key }.modelPick)
        // Start P2, then deliver delayed WS echo of P1 while P2 is in flight -> P2 MUST STILL commit!
        val p2Gate = CompletableDeferred<Unit>()
        fakeApi.setModelPickGate = p2Gate
        coordinator.applyModelPick("claude", "claude-opus-4-6", "max", expectedHubGen = 30L)
        testScheduler.runCurrent()
        synchronized(sharedLock) {
            runtime.recordSessionRowEventLocked(sessA.copy(modelPick = pick1))
        }
        p2Gate.complete(Unit)
        advanceUntilIdle()
        assertEquals(
            ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "max"),
            state.value.sessions.first { it.key == sessA.key }.modelPick,
        )
        // (b) Genuine Device 2 change while P3 is in flight discards P3 AND invokes reconcileAuthoritativeSession!
        val p3Gate = CompletableDeferred<Unit>()
        fakeApi.setModelPickGate = p3Gate
        reconciledKeys.clear()
        coordinator.applyModelPick("claude", "claude-sonnet-4-6", "low", expectedHubGen = 30L)
        testScheduler.runCurrent()
        val dev2Pick = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high", pinned = true)
        val dev2Row = sessA.copy(modelPick = dev2Pick)
        synchronized(sharedLock) {
            runtime.recordSessionRowEventLocked(dev2Row)
        }
        state.value = state.value.copy(sessions = state.value.sessions.map { if (it.key == sessA.key) dev2Row else it })
        p3Gate.complete(Unit)
        advanceUntilIdle()
        assertEquals(dev2Pick, state.value.sessions.first { it.key == sessA.key }.modelPick)
        assertTrue(sessA.key in reconciledKeys)
        // (c) R19-P2-9: Last-good restore on pinned conversation preserves pinned=true AND reconciles authoritative session!
        reconciledKeys.clear()
        coordinator.restoreLastGoodModel(expectedHubGen = 30L)
        advanceUntilIdle()
        val restoredPick = state.value.sessions.first { it.key == sessA.key }.modelPick
        assertEquals("claude-sonnet-4-6", restoredPick?.model)
        assertEquals(true, restoredPick?.pinned)
        assertTrue(sessA.key in reconciledKeys)

        // 6. Coverage gap: Explicit Models unloaded-epoch (!loaded) rejection after A -> B -> A!
        state.value = state.value.copy(selectedAssistantSessionKey = sessUnstamped.key)
        currentDefaultMgr = "m-def-a"
        coordinator.syncScope(expectedHubGen = 30L)
        advanceUntilIdle()
        assertEquals("m-def-a", state.value.assistantModels.loadedPinnedManager)
        val preBSaveGate = CompletableDeferred<ModelRoleSave>()
        fakeApi.saveRoleGate = preBSaveGate
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "unloaded-stale", launcher = "claude", model = "claude-opus-4-6", baseRevision = 25L),
            expectedHubGen = 30L,
        )
        testScheduler.runCurrent()
        // Move discovery A -> B -> A and simulate loaded=false on state!
        synchronized(sharedLock) {
            val s1 = sharedDiscovery.nextSeqLocked()
            sharedDiscovery.recordLocked(30L, s1, "m-def-b")
            val s2 = sharedDiscovery.nextSeqLocked()
            sharedDiscovery.recordLocked(30L, s2, "m-def-a")
        }
        state.value = state.value.copy(assistantModels = state.value.assistantModels.copy(loaded = false))
        val feedbackBeforeUnloaded = state.value.assistantModels.feedbackNonce
        preBSaveGate.complete(
            ModelRoleSave.Saved(ModelRolesView(revision = 26L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true)))),
        )
        advanceUntilIdle()
        assertEquals(feedbackBeforeUnloaded, state.value.assistantModels.feedbackNonce)
        assertEquals(25L, state.value.assistantModels.rolesView?.revision)
    }

    @Test
    fun coordinator_r20AuditHardening_selectLauncherPreDispatchCrossManagerRolesReadinessConflictAndIsolatedReconcile() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val sharedLock = Any()
        val runtime = persona.spacepro.state.SpatialHubRuntime(hubStorageLock = sharedLock)
        val fakeApi = FakeModelsAssistantManagement()
        val sessA = Session(
            machineId = "mac-1",
            sessionId = "s-r20-a",
            title = "A",
            assistant = true,
            manager = "m-a",
            modelPick = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high", pinned = true),
        )
        val sessB = Session(
            machineId = "mac-2",
            sessionId = "s-r20-b",
            title = "B",
            assistant = true,
            manager = "m-b",
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.test",
                    hubId = "hub-1",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.PICK_PIN, AssistantReadinessFeature),
                machines = listOf(
                    persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = "m-a"),
                    persona.core.contracts.Machine(id = "mac-2", name = "Mac 2", online = true, manager = "m-b"),
                ),
                sessions = listOf(sessA, sessB),
                selectedAssistantSessionKey = sessA.key,
            ),
        )
        var sessionsFetchGate: CompletableDeferred<List<Session>>? = null
        var sessionsFetchCount = 0
        val fakeChatTransport = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                sessionsFetchCount++
                sessionsFetchGate?.let { g ->
                    sessionsFetchGate = null
                    return g.await()
                }
                return state.value.sessions
            }
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) =
                throw UnsupportedOperationException()
        }
        synchronized(sharedLock) {
            runtime.lifecycleGen = 80L
            runtime.activeChatTransport = fakeChatTransport
        }
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = sharedLock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { 80L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            reconcileAuthoritativeSession = { gen, key, expectedMgr, expectedEffMgr, expectedEpoch ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = expectedMgr,
                    expectedEffectiveManager = expectedEffMgr,
                    expectedDefaultEpoch = expectedEpoch,
                    validateManager = true,
                )
            },
        ).apply {
            assistantManagementOverride = fakeApi
        }

        // Initial load on manager A (rev 20)
        fakeApi.rolesView = ModelRolesView(
            revision = 20L,
            roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true)),
        )
        coordinator.refresh(expectedHubGen = 80L)
        advanceUntilIdle()
        assertEquals(20L, state.value.assistantModels.rolesView?.revision)

        // 1. R20-P2-2: Queued selectLauncher whose computer is reassigned before running dispatches ZERO launcherModels calls!
        fakeApi.launcherModelsCalls.clear()
        fakeApi.launcherModelsMachineIds.clear()
        coordinator.selectLauncher("codex", refresh = true, expectedHubGen = 80L)
        // Reassign mac-1 to m-b BEFORE testScheduler.runCurrent()!
        state.value = state.value.copy(
            machines = listOf(
                persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = "m-b"),
                persona.core.contracts.Machine(id = "mac-2", name = "Mac 2", online = true, manager = "m-b"),
            ),
        )
        advanceUntilIdle()
        assertEquals(0, fakeApi.launcherModelsCalls.size)
        assertFalse(state.value.assistantModels.launcherModelsLoading)
        // Restore mac-1 ownership to m-a
        state.value = state.value.copy(
            machines = listOf(
                persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = "m-a"),
                persona.core.contracts.Machine(id = "mac-2", name = "Mac 2", online = true, manager = "m-b"),
            ),
        )
        coordinator.refresh(expectedHubGen = 80L)
        advanceUntilIdle()

        // 2. R20-P2-4: Delayed A save at rev 21 -> switch B (rev 40) -> return A (refresh returns rev 25) MUST adopt rev 25
        // directly (comparing against A's rev 21, NEVER B's rev 40) even if a second refresh would fail!
        val saveAGate = CompletableDeferred<ModelRoleSave>()
        fakeApi.saveRoleGate = saveAGate
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "a-delayed", launcher = "claude", model = "claude-opus-4-6", baseRevision = 20L),
            expectedHubGen = 80L,
        )
        testScheduler.runCurrent()
        // Switch to manager B at rev 40
        fakeApi.rolesView = ModelRolesView(
            revision = 40L,
            roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true), "b-only" to ModelRole()),
        )
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        coordinator.syncScope(expectedHubGen = 80L)
        advanceUntilIdle()
        assertEquals(40L, state.value.assistantModels.rolesView?.revision)
        // Return to manager A; start refresh whose roles GET returns rev 25 while readiness pauses!
        fakeApi.rolesView = ModelRolesView(
            revision = 25L,
            roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true), "a-rev25" to ModelRole()),
        )
        val aReadyGate = CompletableDeferred<AssistantReadiness>()
        fakeApi.readinessGate = aReadyGate
        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        coordinator.syncScope(expectedHubGen = 80L)
        testScheduler.runCurrent()
        // Complete A's delayed save at rev 21 while B's rev 40 is still displayed on state!
        saveAGate.complete(
            ModelRoleSave.Saved(
                ModelRolesView(revision = 21L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true), "a-delayed" to ModelRole())),
            ),
        )
        testScheduler.runCurrent()
        // Make any subsequent follow-up roles GET fail with 503 so only direct adoption passes!
        fakeApi.failModelRolesWith = HubFailure(HubError.Server, "follow-up 503", status = 503)
        aReadyGate.complete(AssistantReadiness(mode = AssistantReadiness.FULL, ready = true, launcher = "claude"))
        advanceUntilIdle()
        assertEquals(25L, state.value.assistantModels.rolesView?.revision)
        assertTrue(state.value.assistantModels.rolesView?.roles?.containsKey("a-rev25") == true)
        fakeApi.failModelRolesWith = null

        // 3. R20-P2-5:
        // (a) Overlapping probeReadiness + refresh returning readiness 403 MUST clear readiness and set readinessForbidden=true!
        val probeGate = CompletableDeferred<AssistantReadiness>()
        fakeApi.readinessGate = probeGate
        coordinator.probeReadiness(expectedHubGen = 80L)
        testScheduler.runCurrent()
        val rolesHoldFor403 = CompletableDeferred<ModelRolesView>()
        fakeApi.rolesGate = rolesHoldFor403
        fakeApi.failReadinessWith = HubFailure(HubError.Server, "readiness 403", status = 403)
        coordinator.refresh(expectedHubGen = 80L)
        testScheduler.runCurrent()
        // R21-P2-3 / R21-P2-4: refresh's readiness 403 already evicted readiness & bumped readinessSnapshotVersion,
        // so the older probe completing MUST NOT overwrite the 403 restriction!
        probeGate.complete(AssistantReadiness(mode = AssistantReadiness.FULL, ready = true, launcher = "claude"))
        testScheduler.runCurrent()
        assertNull(state.value.assistantModels.readiness)
        assertTrue(state.value.assistantModels.readinessForbidden)
        // Now complete refresh (with readiness = 403) and make follow-up fail with 503 -> MUST remain Forbidden & null!
        fakeApi.failReadinessWith = HubFailure(HubError.Server, "readiness 503", status = 503)
        rolesHoldFor403.complete(fakeApi.rolesView)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.readiness)
        assertTrue(state.value.assistantModels.readinessForbidden)
        assertTrue(state.value.assistantModels.readinessSupported)
        // (b) Manager B readiness Unsupported (404) -> return to A with transient readiness 503 -> resets readinessSupported=true!
        fakeApi.failReadinessWith = HubFailure(HubError.Server, "readiness 404", status = 404)
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        coordinator.syncScope(expectedHubGen = 80L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.readinessSupported)
        assertFalse(state.value.assistantModels.readinessForbidden)
        fakeApi.failReadinessWith = HubFailure(HubError.Server, "readiness 503", status = 503)
        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        coordinator.syncScope(expectedHubGen = 80L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.readinessSupported)
        assertFalse(state.value.assistantModels.readinessForbidden)
        assertNull(state.value.assistantModels.readiness)
        fakeApi.failReadinessWith = null
        coordinator.refresh(expectedHubGen = 80L)
        advanceUntilIdle()

        // 4. R20-P2-6: Role conflict reload returning 403 or ModelRolesUnavailable MUST clear editable rolesView!
        fakeApi.nextRoleSaveConflict = true
        fakeApi.failModelRolesWith = HubFailure(HubError.Server, "roles 403", status = 403)
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "c403", launcher = "claude", model = "claude-opus-4-6", baseRevision = 25L),
            expectedHubGen = 80L,
        )
        advanceUntilIdle()
        assertNull(state.value.assistantModels.rolesView)
        assertTrue(state.value.assistantModels.rolesForbidden)
        assertTrue(state.value.assistantModels.rolesSupported)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)

        fakeApi.failModelRolesWith = null
        coordinator.refresh(expectedHubGen = 80L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.rolesView)
        val curRevBeforeUnavail = state.value.assistantModels.rolesView!!.revision
        fakeApi.nextRoleSaveConflict = true
        fakeApi.rolesUnavailable = true
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "c409", launcher = "claude", model = "claude-opus-4-6", baseRevision = curRevBeforeUnavail),
            expectedHubGen = 80L,
        )
        advanceUntilIdle()
        assertNull(state.value.assistantModels.rolesView)
        assertFalse(state.value.assistantModels.rolesSupported)
        assertFalse(state.value.assistantModels.rolesForbidden)
        fakeApi.rolesUnavailable = false
        coordinator.refresh(expectedHubGen = 80L)
        advanceUntilIdle()

        // 5. R20-P2-7: Real SpatialHubRuntime + ChatTransport.sessions() reconciliation MUST survive a subsequent
        // role mutation (which cancels mutationJob), replay intervening WS events, AND respect localCommittedPickSeqLocked!
        val reconcileGate1 = CompletableDeferred<List<Session>>()
        sessionsFetchGate = reconcileGate1
        sessionsFetchCount = 0
        coordinator.restoreLastGoodModel(expectedHubGen = 80L)
        testScheduler.runCurrent()
        assertEquals(1, sessionsFetchCount)
        // Immediately trigger a role mutation (cancels mutationJob!) while sessions() GET is still suspended!
        val revForConcurrent = state.value.assistantModels.rolesView!!.revision
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "concurrent-r20", launcher = "claude", model = "claude-opus-4-6", baseRevision = revForConcurrent),
            expectedHubGen = 80L,
        )
        testScheduler.runCurrent()
        // Deliver a newer WS SessionRowEvent during the suspended sessions() GET -> replaySessionsSinceLocked MUST preserve it!
        val wsNewerPick = ModelPick(launcher = "codex", model = "gpt-5.4", effort = "high", pinned = false)
        synchronized(sharedLock) {
            runtime.recordSessionRowEventLocked(sessA.copy(modelPick = wsNewerPick))
        }
        // Complete sessions() with older server snapshot -> replayed WS event wins!
        val olderServerRow = sessA.copy(modelPick = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium", pinned = true))
        reconcileGate1.complete(listOf(olderServerRow, sessB))
        advanceUntilIdle()
        assertEquals(wsNewerPick, state.value.sessions.first { it.key == sessA.key }.modelPick)

        // Also test localCommittedPickSeqLocked fencing: older in-flight sessions() GET MUST NOT overwrite a newer local applyModelPick!
        val reconcileGate2 = CompletableDeferred<List<Session>>()
        sessionsFetchGate = reconcileGate2
        coordinator.restoreLastGoodModel(expectedHubGen = 80L)
        testScheduler.runCurrent()
        val newerLocalPick = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "low")
        coordinator.applyModelPick("claude", "claude-opus-4-6", "low", expectedHubGen = 80L)
        testScheduler.runCurrent()
        assertEquals(newerLocalPick, state.value.sessions.first { it.key == sessA.key }.modelPick)
        // Now complete the earlier restore's sessions() GET with stale claude-sonnet-4-6 pick -> MUST be ignored!
        reconcileGate2.complete(listOf(olderServerRow, sessB))
        advanceUntilIdle()
        assertEquals(newerLocalPick, state.value.sessions.first { it.key == sessA.key }.modelPick)

        // 6. R20-P2-8: Atomic expectedModelsLoadSeq fence prevents stale post-restore selectLauncher from overwriting newer selection!
        coordinator.selectLauncher("codex", refresh = false, expectedHubGen = 80L)
        advanceUntilIdle()
        assertEquals("codex", state.value.assistantModels.selectedLauncherName)
        fakeApi.launcherModelsCalls.clear()
        // Calling selectLauncher with a stale expectedModelsLoadSeq MUST be a no-op!
        coordinator.selectLauncher(
            launcherName = "claude",
            refresh = false,
            expectedHubGen = 80L,
            emitConflictOnMismatch = false,
            expectedModelsLoadSeq = 1L,
        )
        advanceUntilIdle()
        assertEquals("codex", state.value.assistantModels.selectedLauncherName)
        assertEquals(0, fakeApi.launcherModelsCalls.size)
    }

    @Test
    fun coordinator_r21AuditHardening_managerAliasingImmediateRestrictionsReverseProbeDirectDenialsLogicalClearAndFullSnapshotOverlay() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val sharedLock = Any()
        val sharedDiscovery = persona.spacepro.state.SpatialDefaultManagerDiscovery()
        val runtime = persona.spacepro.state.SpatialHubRuntime(hubStorageLock = sharedLock)
        val fakeApi = FakeModelsAssistantManagement()
        var currentDefaultMgr: String? = "m-a"
        val sessExplicitA = Session(
            machineId = "mac-1",
            sessionId = "s-exp-a",
            title = "Explicit A",
            assistant = true,
            manager = "m-a",
            modelPick = ModelPick(launcher = "codex", model = "gpt-5.4", runtime = "work", channel = "beta"),
        )
        val sessDefaultA = Session(
            machineId = "mac-1",
            sessionId = "s-def-a",
            title = "Default A",
            assistant = true,
            manager = null,
        )
        val sessB = Session(
            machineId = "mac-2",
            sessionId = "s-b",
            title = "B",
            assistant = true,
            manager = "m-b",
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.test",
                    hubId = "hub-1",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.PICK_PIN, AssistantReadinessFeature),
                machines = listOf(
                    persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = "m-a"),
                    persona.core.contracts.Machine(id = "mac-2", name = "Mac 2", online = true, manager = "m-b"),
                ),
                sessions = listOf(sessExplicitA, sessDefaultA, sessB),
                mainAssistantSessionId = sessExplicitA.sessionId,
                selectedAssistantSessionKey = sessExplicitA.key,
            ),
        )
        var sessionsReturnOverride: List<Session>? = null
        val fakeChatTransport = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> = sessionsReturnOverride ?: state.value.sessions
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(sharedLock) {
            runtime.lifecycleGen = 95L
            runtime.activeChatTransport = fakeChatTransport
        }
        var defaultMgrGate: CompletableDeferred<String?>? = null
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = sharedLock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { 95L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = sharedDiscovery,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            reconcileAuthoritativeSession = { gen, key, expectedMgr, expectedEffMgr, expectedEpoch ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = expectedMgr,
                    expectedEffectiveManager = expectedEffMgr,
                    expectedDefaultEpoch = expectedEpoch,
                    defaultManagerDiscovery = sharedDiscovery,
                    validateManager = true,
                )
            },
        ).apply {
            assistantManagementOverride = fakeApi
            defaultManagerIdOverride = {
                defaultMgrGate?.let { g ->
                    defaultMgrGate = null
                    g.await()
                } ?: currentDefaultMgr
            }
        }

        // 1. R21-P2-2: Explicit-A save at rev 21 MUST NOT be overwritten by default-A refresh returning stale rev 20!
        fakeApi.rolesView = ModelRolesView(revision = 20L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true)))
        coordinator.refresh(expectedHubGen = 95L)
        advanceUntilIdle()
        assertEquals(20L, state.value.assistantModels.rolesView?.revision)
        val saveExpGate = CompletableDeferred<ModelRoleSave>()
        fakeApi.saveRoleGate = saveExpGate
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "exp-w", launcher = "claude", model = "claude-opus-4-6", baseRevision = 20L),
            expectedHubGen = 95L,
        )
        testScheduler.runCurrent()
        // Switch to default-A (manager=null resolving to m-a) whose refresh holds stale rev 20 while readiness pauses!
        val defReadyGate = CompletableDeferred<AssistantReadiness>()
        fakeApi.readinessGate = defReadyGate
        state.value = state.value.copy(selectedAssistantSessionKey = sessDefaultA.key)
        coordinator.syncScope(expectedHubGen = 95L)
        testScheduler.runCurrent()
        // Explicit-A save finishes at rev 21; server advances to rev 21 for follow-up refresh!
        val rev21View = ModelRolesView(revision = 21L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true), "exp-w" to ModelRole()))
        fakeApi.rolesView = rev21View
        saveExpGate.complete(ModelRoleSave.Saved(rev21View))
        testScheduler.runCurrent()
        defReadyGate.complete(AssistantReadiness(mode = AssistantReadiness.FULL, ready = true, launcher = "claude"))
        advanceUntilIdle()
        assertEquals(21L, state.value.assistantModels.rolesView?.revision)
        assertTrue(state.value.assistantModels.rolesView?.roles?.containsKey("exp-w") == true)

        // 2. R21-P2-3: Machine loss mid-refresh MUST preserve already-completed roles 403 / readiness Unsupported!
        state.value = state.value.copy(selectedAssistantSessionKey = sessExplicitA.key)
        coordinator.syncScope(expectedHubGen = 95L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.rolesView)
        assertTrue(state.value.assistantModels.readinessSupported)
        val launcherLossGate = CompletableDeferred<Unit>()
        fakeApi.mainLauncherListGateEntered = false
        fakeApi.mainLauncherListGate = launcherLossGate
        fakeApi.failModelRolesWith = HubFailure(HubError.Server, "roles 403", status = 403)
        fakeApi.failReadinessWith = HubFailure(HubError.Server, "readiness 404", status = 404)
        coordinator.refresh(expectedHubGen = 95L)
        testScheduler.runCurrent()
        // R22-P2-10: Verify mainLauncherListGate was ACTUALLY entered so the mid-refresh machine-loss race runs!
        assertTrue(fakeApi.mainLauncherListGateEntered)
        // Reassign mac-1 to m-b BEFORE launcher completes -> hits machine-loss early return!
        state.value = state.value.copy(
            machines = listOf(
                persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = "m-b"),
                persona.core.contracts.Machine(id = "mac-2", name = "Mac 2", online = true, manager = "m-b"),
            ),
        )
        // Follow-up refresh returns 503 on roles & readiness -> MUST keep roles Forbidden & readiness Unsupported!
        fakeApi.failModelRolesWith = HubFailure(HubError.Server, "roles 503", status = 503)
        fakeApi.failReadinessWith = HubFailure(HubError.Server, "readiness 503", status = 503)
        launcherLossGate.complete(Unit)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.rolesView)
        assertTrue(state.value.assistantModels.rolesForbidden)
        assertFalse(state.value.assistantModels.readinessSupported)
        // Restore mac-1 and clear errors
        fakeApi.failModelRolesWith = null
        fakeApi.failReadinessWith = null
        state.value = state.value.copy(
            machines = listOf(
                persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = "m-a"),
                persona.core.contracts.Machine(id = "mac-2", name = "Mac 2", online = true, manager = "m-b"),
            ),
        )
        coordinator.refresh(expectedHubGen = 95L)
        advanceUntilIdle()

        // 3. R21-P2-4: Reverse readiness probe completion after newer Unsupported/403 refresh MUST NOT re-enable readiness,
        // AND direct probe 403 clears cached readiness!
        val slowProbeGate = CompletableDeferred<AssistantReadiness>()
        fakeApi.readinessGate = slowProbeGate
        coordinator.probeReadiness(expectedHubGen = 95L)
        testScheduler.runCurrent()
        // Newer refresh sees readiness 403 Forbidden!
        fakeApi.failReadinessWith = HubFailure(HubError.Server, "readiness 403", status = 403)
        coordinator.refresh(expectedHubGen = 95L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.readiness)
        assertTrue(state.value.assistantModels.readinessForbidden)
        // Older probe now completes while follow-up stays 403 -> MUST NOT repopulate cached readiness!
        slowProbeGate.complete(AssistantReadiness(mode = AssistantReadiness.FULL, ready = true, launcher = "claude"))
        advanceUntilIdle()
        assertNull(state.value.assistantModels.readiness)
        assertTrue(state.value.assistantModels.readinessForbidden)
        // Direct probe 403 clears cached readiness!
        fakeApi.failReadinessWith = null
        coordinator.refresh(expectedHubGen = 95L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.readiness)
        fakeApi.failReadinessWith = HubFailure(HubError.Server, "direct probe 403", status = 403)
        coordinator.probeReadiness(expectedHubGen = 95L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.readiness)
        assertTrue(state.value.assistantModels.readinessForbidden)
        fakeApi.failReadinessWith = null
        coordinator.refresh(expectedHubGen = 95L)
        advanceUntilIdle()

        // 4. R21-P2-5 & R21-P2-6:
        // (a) Older suspended refresh with stale rev 25 MUST NOT restore editable roles after conflict reload 403!
        fakeApi.rolesView = ModelRolesView(revision = 25L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true)))
        val olderReadyGate = CompletableDeferred<AssistantReadiness>()
        fakeApi.readinessGate = olderReadyGate
        coordinator.refresh(expectedHubGen = 95L)
        testScheduler.runCurrent()
        // Conflict reload gets 403 while older refresh is still paused holding rev 25!
        fakeApi.nextRoleSaveConflict = true
        fakeApi.failModelRolesWith = HubFailure(HubError.Server, "roles 403", status = 403)
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "c403-r21", launcher = "claude", model = "claude-opus-4-6", baseRevision = 21L),
            expectedHubGen = 95L,
        )
        testScheduler.runCurrent()
        assertNull(state.value.assistantModels.rolesView)
        assertTrue(state.value.assistantModels.rolesForbidden)
        // Now release older refresh (which holds rev 25!) while follow-up stays 403 -> MUST NOT restore rev 25!
        olderReadyGate.complete(AssistantReadiness(mode = AssistantReadiness.FULL, ready = true, launcher = "claude"))
        advanceUntilIdle()
        assertNull(state.value.assistantModels.rolesView)
        assertTrue(state.value.assistantModels.rolesForbidden)
        // (b) Direct saveModelRole 403 and deleteModelRole ModelRolesUnavailable clear editable rolesView!
        fakeApi.failModelRolesWith = null
        coordinator.refresh(expectedHubGen = 95L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.rolesView)
        val revForDirect403 = state.value.assistantModels.rolesView!!.revision
        fakeApi.failSaveRoleWith = HubFailure(HubError.Server, "save 403", status = 403)
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "dir403", launcher = "claude", model = "claude-opus-4-6", baseRevision = revForDirect403),
            expectedHubGen = 95L,
        )
        advanceUntilIdle()
        assertNull(state.value.assistantModels.rolesView)
        assertTrue(state.value.assistantModels.rolesForbidden)
        fakeApi.failSaveRoleWith = null

        coordinator.refresh(expectedHubGen = 95L)
        advanceUntilIdle()
        fakeApi.rolesView = ModelRolesView(
            revision = 26L,
            roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true), "del-me" to ModelRole()),
        )
        coordinator.refresh(expectedHubGen = 95L)
        advanceUntilIdle()
        fakeApi.failDeleteRoleWith = ModelRolesUnavailable()
        coordinator.deleteModelRole("del-me", expectedHubGen = 95L, expectedRevision = 26L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.rolesView)
        assertFalse(state.value.assistantModels.rolesSupported)
        fakeApi.failDeleteRoleWith = null
        coordinator.refresh(expectedHubGen = 95L)
        advanceUntilIdle()

        // 5. R21-P2-7: Competing full live snapshot preserves newer locally committed pick until a newer WS event arrives!
        val snapStartSeqs = synchronized(sharedLock) { runtime.snapshotLocalCommittedPickSeqsLocked() }
        val localPick = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "max")
        synchronized(sharedLock) {
            runtime.recordCommittedSessionModelPickLocked(sessExplicitA.key, sessExplicitA.manager, localPick)
        }
        val olderFullSnapshot = listOf(
            sessExplicitA.copy(modelPick = ModelPick(launcher = "claude", model = "claude-sonnet-4-6")),
            sessDefaultA,
            sessB,
        )
        val overlaid1 = synchronized(sharedLock) {
            runtime.overlayUnreplayedLocalModelPicksLocked(olderFullSnapshot, snapStartSeqs)
        }
        assertEquals(localPick, overlaid1.first { it.key == sessExplicitA.key }.modelPick)
        // Once a newer live WS SessionRowEvent arrives, WS wins over older local commit!
        val wsPick = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "low", pinned = true)
        val overlaid2 = synchronized(sharedLock) {
            val s0 = runtime.sessionsEventSeq
            runtime.recordSessionRowEventLocked(sessExplicitA.copy(modelPick = wsPick))
            val replayed = runtime.replaySessionsSinceLocked(olderFullSnapshot, s0)!!
            runtime.overlayUnreplayedLocalModelPicksLocked(replayed, snapStartSeqs)
        }
        assertEquals(wsPick, overlaid2.first { it.key == sessExplicitA.key }.modelPick)

        // 6. R21-P2-8: Logical conversation clearModelPick reconciles authoritative retained launcher/route instead of fabricating null!
        val retainedLogicalPick = ModelPick(launcher = "codex", model = null, effort = null, runtime = "work", channel = "beta")
        sessionsReturnOverride = listOf(sessExplicitA.copy(modelPick = retainedLogicalPick), sessDefaultA, sessB)
        coordinator.clearModelPick(expectedHubGen = 95L)
        advanceUntilIdle()
        assertEquals(retainedLogicalPick, state.value.sessions.first { it.key == sessExplicitA.key }.modelPick)
        sessionsReturnOverride = null

        // 7. R21-P2-9: Active scope changing while fetchDefaultManagerId suspends dispatches ZERO launcher requests!
        state.value = state.value.copy(selectedAssistantSessionKey = sessDefaultA.key)
        val defGate = CompletableDeferred<String?>()
        defaultMgrGate = defGate
        val mainCallsBefore = fakeApi.mainLauncherListCalls
        val sideCallsBefore = fakeApi.sideLauncherListCalls
        fakeApi.launcherModelsCalls.clear()
        coordinator.refresh(expectedHubGen = 95L)
        testScheduler.runCurrent()
        // Move active session to sessB while default discovery is paused!
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        defGate.complete("m-a")
        advanceUntilIdle()
        assertEquals(mainCallsBefore, fakeApi.mainLauncherListCalls)
        assertEquals(sideCallsBefore, fakeApi.sideLauncherListCalls)
        assertEquals(0, fakeApi.launcherModelsCalls.size)
    }

    @Test
    fun coordinator_r22AuditHardening_aliasDenialQueuedOwnershipOverlayIsolationClearReconcileFailureStaleRevisionAndExplicitDiscovery() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val fakeApi = FakeModelsAssistantManagement()
        val sharedLock = Any()
        val runtime = persona.spacepro.state.SpatialHubRuntime(hubStorageLock = sharedLock)
        val sharedDiscovery = persona.spacepro.state.SpatialDefaultManagerDiscovery()
        var currentDefaultMgr: String? = "m-a"
        val sessExpA = Session(
            machineId = "mac-1",
            sessionId = "s-r22-exp-a",
            title = "Exp A",
            assistant = true,
            manager = "m-a",
            modelPick = ModelPick(launcher = "claude", model = "claude-opus-4-6"),
        )
        val sessDefA = Session(
            machineId = "mac-1",
            sessionId = "s-r22-def-a",
            title = "Def A",
            assistant = true,
            manager = null,
        )
        val sessB = Session(
            machineId = "mac-2",
            sessionId = "s-r22-b",
            title = "B",
            assistant = true,
            manager = "m-b",
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.test",
                    hubId = "hub-1",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.PICK_PIN, PersonaModelPanel.SEGMENTS, AssistantReadinessFeature),
                machines = listOf(
                    persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = "m-a"),
                    persona.core.contracts.Machine(id = "mac-2", name = "Mac 2", online = true, manager = "m-b"),
                ),
                sessions = listOf(sessExpA, sessDefA, sessB),
                mainAssistantSessionId = sessExpA.sessionId,
                selectedAssistantSessionKey = sessExpA.key,
            ),
        )
        var failSessionsGet = false
        var sessionsOverride: List<Session>? = null
        val fakeChatTransport = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                if (failSessionsGet) throw HubFailure(HubError.Server, "sessions 503", status = 503)
                return sessionsOverride ?: state.value.sessions
            }
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(sharedLock) {
            runtime.lifecycleGen = 96L
            runtime.activeChatTransport = fakeChatTransport
        }
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = sharedLock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { 96L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = sharedDiscovery,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            reconcileAuthoritativeSession = { gen, key, expectedMgr, expectedEffMgr, expectedEpoch ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = expectedMgr,
                    expectedEffectiveManager = expectedEffMgr,
                    expectedDefaultEpoch = expectedEpoch,
                    defaultManagerDiscovery = sharedDiscovery,
                    validateManager = true,
                )
            },
        ).apply {
            assistantManagementOverride = fakeApi
            defaultManagerIdOverride = { currentDefaultMgr }
        }

        // 1. R22-P1-4 + Gap #4: Explicit A cached -> default-A refresh gets roles 403 while readiness pauses ->
        // return to explicit A cancelling refresh -> explicit A's cached rolesView MUST ALREADY be evicted!
        fakeApi.rolesView = ModelRolesView(revision = 30L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true)))
        coordinator.refresh(expectedHubGen = 96L)
        advanceUntilIdle()
        assertEquals(30L, state.value.assistantModels.rolesView?.revision)
        val aliasReadyGate = CompletableDeferred<AssistantReadiness>()
        fakeApi.readinessGate = aliasReadyGate
        fakeApi.failModelRolesWith = HubFailure(HubError.Server, "alias roles 403", status = 403)
        state.value = state.value.copy(selectedAssistantSessionKey = sessDefA.key)
        coordinator.refresh(expectedHubGen = 96L)
        testScheduler.runCurrent()
        assertNull(state.value.assistantModels.rolesView)
        assertTrue(state.value.assistantModels.rolesForbidden)
        // Return to explicit A with transient 503 -> stays Forbidden!
        fakeApi.failModelRolesWith = HubFailure(HubError.Server, "roles 503", status = 503)
        state.value = state.value.copy(selectedAssistantSessionKey = sessExpA.key)
        coordinator.syncScope(expectedHubGen = 96L)
        aliasReadyGate.complete(AssistantReadiness(mode = AssistantReadiness.FULL, ready = true, launcher = "claude"))
        advanceUntilIdle()
        assertNull(state.value.assistantModels.rolesView)
        assertTrue(state.value.assistantModels.rolesForbidden)
        fakeApi.failModelRolesWith = null

        // Offscreen conflict reload 403 evicts cached A rolesView without leaking feedback to B!
        coordinator.refresh(expectedHubGen = 96L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.rolesView)
        val offscreenConflictGate = CompletableDeferred<ModelRoleSave>()
        fakeApi.saveRoleGate = offscreenConflictGate
        val nonceBeforeOffscreen = state.value.assistantModels.feedbackNonce
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "off-c", launcher = "claude", model = "claude-opus-4-6", baseRevision = 30L),
            expectedHubGen = 96L,
        )
        testScheduler.runCurrent()
        // Move active selection to B while A's cache still holds rolesView; conflict reload returns 403!
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        fakeApi.failModelRolesWith = HubFailure(HubError.Server, "offscreen conflict 403", status = 403)
        offscreenConflictGate.complete(ModelRoleSave.Conflict)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.rolesView)
        assertTrue(state.value.assistantModels.rolesForbidden)
        assertEquals(nonceBeforeOffscreen, state.value.assistantModels.feedbackNonce)
        fakeApi.failModelRolesWith = null

        // 2. R22-P2-4: Ordinary refresh (no concurrent mutation) returning strictly older roles rev 29 MUST NOT roll back rev 30!
        state.value = state.value.copy(selectedAssistantSessionKey = sessExpA.key)
        fakeApi.rolesView = ModelRolesView(revision = 30L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true), "keep" to ModelRole()))
        coordinator.refresh(expectedHubGen = 96L)
        advanceUntilIdle()
        assertEquals(30L, state.value.assistantModels.rolesView?.revision)
        fakeApi.rolesView = ModelRolesView(revision = 29L, roles = mapOf(SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true)))
        coordinator.refresh(expectedHubGen = 96L)
        advanceUntilIdle()
        assertEquals(30L, state.value.assistantModels.rolesView?.revision)
        assertTrue(state.value.assistantModels.rolesView?.roles?.containsKey("keep") == true)

        // 3. R22-P2-1: ALL FIVE queued session-scoped mutations (pick, switch, pin, clear, restore) MUST abort pre-dispatch after machine reassignment!
        fun setMac1Manager(mgr: String) {
            state.value = state.value.copy(
                machines = listOf(
                    persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = mgr),
                    persona.core.contracts.Machine(id = "mac-2", name = "Mac 2", online = true, manager = "m-b"),
                ),
            )
        }
        // (a) applyModelPick
        val picksBefore = fakeApi.setModelPickManagers.size
        coordinator.applyModelPick("claude", "claude-sonnet-4-6", "high", expectedHubGen = 96L)
        setMac1Manager("m-b")
        advanceUntilIdle()
        assertEquals(picksBefore, fakeApi.setModelPickManagers.size)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        // (b) confirmPendingSwitch
        setMac1Manager("m-a")
        coordinator.applyModelPick("codex", "gpt-5.4", "high", expectedHubGen = 96L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.pendingSwitch)
        val switchesBefore = fakeApi.submittedSwitchOpIds.size
        coordinator.confirmPendingSwitch(expectedHubGen = 96L)
        setMac1Manager("m-b")
        advanceUntilIdle()
        assertEquals(switchesBefore, fakeApi.submittedSwitchOpIds.size)
        coordinator.cancelPendingSwitch(expectedHubGen = 96L)
        // (c) toggleModelPickPinned
        setMac1Manager("m-a")
        val pinsBefore = fakeApi.setModelPickPinnedCalls
        coordinator.toggleModelPickPinned(true, expectedHubGen = 96L)
        setMac1Manager("m-b")
        advanceUntilIdle()
        assertEquals(pinsBefore, fakeApi.setModelPickPinnedCalls)
        // (d) clearModelPick
        setMac1Manager("m-a")
        val clearsBefore = fakeApi.clearModelPickCalls
        coordinator.clearModelPick(expectedHubGen = 96L)
        setMac1Manager("m-b")
        advanceUntilIdle()
        assertEquals(clearsBefore, fakeApi.clearModelPickCalls)
        // (e) restoreLastGoodModel
        setMac1Manager("m-a")
        val restoresBefore = fakeApi.restoreLastGoodCalls
        coordinator.restoreLastGoodModel(expectedHubGen = 96L)
        setMac1Manager("m-b")
        advanceUntilIdle()
        assertEquals(restoresBefore, fakeApi.restoreLastGoodCalls)
        setMac1Manager("m-a")

        // 4. R22-P2-2: Delayed explicit-A pick recorded/replayed after SessionKey moved to B MUST NOT contaminate B's row!
        val snapStart = synchronized(sharedLock) { runtime.snapshotLocalCommittedPickSeqsLocked() }
        val pickGate = CompletableDeferred<Unit>()
        fakeApi.setModelPickGate = pickGate
        coordinator.applyModelPick("claude", "claude-opus-4-6", "max", expectedHubGen = 96L)
        testScheduler.runCurrent()
        // Move sessExpA.key from manager m-a to manager m-b while HTTP setModelPick is in flight!
        val pickOnB = ModelPick(launcher = "codex", model = "gpt-5.4")
        val movedToBRow = sessExpA.copy(manager = "m-b", modelPick = pickOnB)
        state.value = state.value.copy(sessions = listOf(movedToBRow, sessDefA, sessB))
        pickGate.complete(Unit)
        advanceUntilIdle()
        // Full snapshot overlay MUST NOT overwrite m-b's row with m-a's pick!
        val overlaid = synchronized(sharedLock) {
            runtime.overlayUnreplayedLocalModelPicksLocked(listOf(movedToBRow, sessDefA, sessB), snapStart)
        }
        assertEquals(pickOnB, overlaid.first { it.key == sessExpA.key }.modelPick)
        // Even if m-a had previously committed a pick before the key moved to m-b, overlay rejects manager mismatch!
        val snapStart2 = synchronized(sharedLock) { runtime.snapshotLocalCommittedPickSeqsLocked() }
        synchronized(sharedLock) {
            runtime.recordCommittedSessionModelPickLocked(sessExpA.key, "m-a", ModelPick(launcher = "claude", model = "stale-a"))
        }
        val overlaid2 = synchronized(sharedLock) {
            runtime.overlayUnreplayedLocalModelPicksLocked(listOf(movedToBRow), snapStart2)
        }
        assertEquals(pickOnB, overlaid2.single().modelPick)

        // 5. R22-P2-3: clearModelPick awaits reconciliation; failed sessions() reports Failed (NOT ModelPickCleared) and refresh retries!
        state.value = state.value.copy(
            sessions = listOf(sessExpA, sessDefA, sessB),
            selectedAssistantSessionKey = sessExpA.key,
        )
        coordinator.refresh(expectedHubGen = 96L)
        advanceUntilIdle()
        failSessionsGet = true
        coordinator.clearModelPick(expectedHubGen = 96L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.feedbackKind)
        assertEquals(SpatialAssistantModelsErrorKind.Failed, state.value.assistantModels.feedbackErrorKind)
        // Restore sessions() with authoritative cleared/retained pick -> refresh() reconciles cleanly!
        failSessionsGet = false
        val authoritativeAfterClear = ModelPick(launcher = "claude", model = null, effort = null, runtime = "work")
        sessionsOverride = listOf(sessExpA.copy(modelPick = authoritativeAfterClear), sessDefA, sessB)
        coordinator.refresh(expectedHubGen = 96L)
        advanceUntilIdle()
        assertEquals(authoritativeAfterClear, state.value.sessions.first { it.key == sessExpA.key }.modelPick)
        sessionsOverride = null

        // 6. R22-P2-9: After roster invalidation, explicit-manager session with unstamped machine discovers default through Models alone!
        val unstampedMac = persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = null)
        state.value = state.value.copy(
            machines = listOf(unstampedMac, persona.core.contracts.Machine(id = "mac-2", name = "Mac 2", online = true, manager = "m-b")),
            selectedAssistantSessionKey = sessExpA.key,
        )
        currentDefaultMgr = "m-a"
        coordinator.onManagersRosterInvalidated(expectedHubGen = 96L)
        coordinator.refresh(expectedHubGen = 96L)
        advanceUntilIdle()
        assertEquals("mac-1", state.value.assistantModels.loadedMachineId)
        assertNotNull(state.value.assistantModels.launcherList)
    }

    @Test
    fun coordinator_r23AuditHardening_managerWideInvalidationAndReconcileOwnershipIsolation() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val sharedLock = Any()
        val runtime = persona.spacepro.state.SpatialHubRuntime(hubStorageLock = sharedLock)
        val fakeApi = FakeModelsAssistantManagement()
        var currentDefaultMgr: String? = "m-a"
        val sessDefA = Session(
            machineId = "mac-1",
            sessionId = "s-def-a",
            title = "Default A",
            assistant = true,
            manager = null,
            modelPick = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high"),
        )
        val sessExpA = Session(
            machineId = "mac-1",
            sessionId = "s-exp-a",
            title = "Explicit A",
            assistant = true,
            manager = "m-a",
            modelPick = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high"),
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.test",
                    hubId = "hub-1",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    AssistantReadinessFeature,
                ),
                machines = listOf(
                    persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = null),
                ),
                sessions = listOf(sessDefA, sessExpA),
                mainAssistantSessionId = "s-def-a",
                selectedAssistantSessionKey = sessDefA.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 97L),
            ),
        )
        val sharedDiscovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        val sessionsGates = ArrayDeque<CompletableDeferred<List<Session>>>()
        var failSessionsGet = false
        var sessionsOverride: List<Session>? = null
        val fakeChatTransport = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                sessionsGates.removeFirstOrNull()?.let { return it.await() }
                if (failSessionsGet) throw HubFailure(HubError.Server, "sessions 503", status = 503)
                return sessionsOverride ?: state.value.sessions
            }
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(sharedLock) {
            runtime.lifecycleGen = 97L
            runtime.activeChatTransport = fakeChatTransport
        }
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = sharedLock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { 97L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = sharedDiscovery,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            reconcileAuthoritativeSession = { gen, key, expectedMgr, expectedEffMgr, expectedEpoch ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = expectedMgr,
                    expectedEffectiveManager = expectedEffMgr,
                    expectedDefaultEpoch = expectedEpoch,
                    defaultManagerDiscovery = sharedDiscovery,
                    validateManager = true,
                )
            },
        ).apply {
            assistantManagementOverride = fakeApi
            defaultManagerIdOverride = { currentDefaultMgr }
        }

        // 1. R23-P1-6: Queued manager-wide mutations (saveModelRole, deleteModelRole, setReadinessDismissed, probeReadiness)
        // on a default-bound session MUST abort pre-dispatch when onManagersRosterInvalidated runs between enqueue & dispatch!
        fakeApi.rolesView = ModelRolesView(
            revision = 40L,
            roles = mapOf(
                SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true),
                "worker-a" to ModelRole(tier = ModelProfileTier(launcher = "claude", model = "claude-opus-4-6"), roleKind = "worker"),
            ),
        )
        coordinator.refresh(expectedHubGen = 97L)
        advanceUntilIdle()
        val savesBefore = fakeApi.saveRoleCalls
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "r23-new", launcher = "claude", model = "claude-opus-4-6", baseRevision = 40L),
            expectedHubGen = 97L,
        )
        coordinator.onManagersRosterInvalidated(expectedHubGen = 97L)
        advanceUntilIdle()
        assertEquals(savesBefore, fakeApi.saveRoleCalls)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertFalse(state.value.assistantModels.busy)

        // Re-sync & verify deleteModelRole abort
        coordinator.refresh(expectedHubGen = 97L)
        advanceUntilIdle()
        val deletesBefore = fakeApi.deletedRoleManagers.size
        coordinator.deleteModelRole("worker-a", expectedHubGen = 97L)
        coordinator.onManagersRosterInvalidated(expectedHubGen = 97L)
        advanceUntilIdle()
        assertEquals(deletesBefore, fakeApi.deletedRoleManagers.size)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)

        // Re-sync & verify setReadinessDismissed abort
        coordinator.refresh(expectedHubGen = 97L)
        advanceUntilIdle()
        val dismissBefore = fakeApi.dismissReadinessManagers.size
        coordinator.setReadinessDismissed(true, expectedHubGen = 97L)
        coordinator.onManagersRosterInvalidated(expectedHubGen = 97L)
        advanceUntilIdle()
        assertEquals(dismissBefore, fakeApi.dismissReadinessManagers.size)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)

        // Re-sync & verify probeReadiness abort
        coordinator.refresh(expectedHubGen = 97L)
        advanceUntilIdle()
        val probesBefore = fakeApi.probeReadinessCalls
        coordinator.probeReadiness(expectedHubGen = 97L)
        coordinator.onManagersRosterInvalidated(expectedHubGen = 97L)
        advanceUntilIdle()
        assertEquals(probesBefore, fakeApi.probeReadinessCalls)
        assertFalse(state.value.assistantModels.readinessProbing)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)

        // 2. R23-P2-1: Suspended restoreLastGoodModel sessions() GET completing AFTER clearModelPick starts its own
        // sessions() GET MUST NOT bump localMutationPickSeqByKey or prevent clearModelPick's cleared pick from applying!
        coordinator.refresh(expectedHubGen = 97L)
        advanceUntilIdle()
        val restoreReconcileGate = CompletableDeferred<List<Session>>()
        val clearReconcileGate = CompletableDeferred<List<Session>>()
        sessionsGates.addLast(restoreReconcileGate)
        sessionsGates.addLast(clearReconcileGate)
        val restoredPick = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium")
        coordinator.restoreLastGoodModel(expectedHubGen = 97L)
        testScheduler.runCurrent()
        // Restore mutation finished & started background restoreReconcileGate; now invoke clearModelPick!
        coordinator.clearModelPick(expectedHubGen = 97L)
        testScheduler.runCurrent()
        // Complete OLDER restore sessions() GET first (carrying restoredPick), THEN complete clear's GET (carrying cleared pick)!
        restoreReconcileGate.complete(listOf(sessDefA.copy(modelPick = restoredPick), sessExpA))
        testScheduler.runCurrent()
        clearReconcileGate.complete(listOf(sessDefA.copy(modelPick = null), sessExpA))
        advanceUntilIdle()
        assertNull(
            "Cleared pick MUST apply even when older restore reconcile completed mid-clear!",
            state.value.sessions.first { it.key == sessDefA.key }.modelPick,
        )
        assertEquals(SpatialAssistantModelsNoticeKind.ModelPickCleared, state.value.assistantModels.feedbackKind)
        assertFalse(state.value.assistantModels.clearReconcilePending)

        // 3. R23-P2-2: Delayed reconcileAuthoritativeSessionRow with validateManager=true MUST reject manager reassignment
        // delivered via full HTTP snapshot and NOT overwrite the reassigned row or record a stale overlay!
        val reassignedRow = sessExpA.copy(manager = "m-b", modelPick = ModelPick(launcher = "codex", model = "gpt-5.4"))
        state.value = state.value.copy(sessions = listOf(sessDefA, reassignedRow))
        val seqBeforeReassign = synchronized(sharedLock) { runtime.localCommittedPickSeqLocked(sessExpA.key) }
        sessionsOverride = listOf(sessDefA, sessExpA.copy(manager = "m-a", modelPick = ModelPick(launcher = "claude", model = "stale")))
        val settledReassigned = runtime.reconcileAuthoritativeSessionRow(
            hubGen = 97L,
            sessionKey = sessExpA.key,
            state = state,
            expectedManager = "m-a",
            expectedEffectiveManager = "m-a",
            expectedDefaultEpoch = 0L,
            defaultManagerDiscovery = sharedDiscovery,
            validateManager = true,
        )
        assertEquals(persona.spacepro.state.SessionReconcileOutcome.Superseded, settledReassigned)
        assertEquals(seqBeforeReassign, synchronized(sharedLock) { runtime.localCommittedPickSeqLocked(sessExpA.key) })
        assertEquals("m-b", state.value.sessions.first { it.key == sessExpA.key }.manager)
        assertEquals("codex", state.value.sessions.first { it.key == sessExpA.key }.modelPick?.launcher)
        sessionsOverride = null

        // 4. R23-P2-3: Unstamped default-bound A->B handover with identical SessionKey MUST NOT apply A's overlay onto B's row!
        val epochA = synchronized(sharedLock) { sharedDiscovery.ownerEstablishedSeqLocked(97L) }
        val snapSeqStart = synchronized(sharedLock) { runtime.snapshotLocalCommittedPickSeqsLocked() }
        synchronized(sharedLock) {
            runtime.recordCommittedSessionModelPickLocked(
                key = sessDefA.key,
                manager = null,
                pick = ModelPick(launcher = "claude", model = "from-default-a"),
                effectiveManager = "m-a",
                defaultOwnerEpoch = epochA,
            )
        }
        val unstampedBRow = sessDefA.copy(manager = null, modelPick = ModelPick(launcher = "codex", model = "from-default-b"))
        // Simulate handover to default manager m-b (or rotated epoch)!
        val overlaidAfterHandover = synchronized(sharedLock) {
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(unstampedBRow),
                startLocalPickSeqs = snapSeqStart,
                observedDefaultManager = "m-b",
                observedDefaultEpoch = epochA + 1L,
                defaultOwnershipInvalidated = false,
            )
        }
        assertEquals("from-default-b", overlaidAfterHandover.single().modelPick?.model)
        // Also reject when default ownership is invalidated!
        val overlaidWhenInvalidated = synchronized(sharedLock) {
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(unstampedBRow),
                startLocalPickSeqs = snapSeqStart,
                observedDefaultManager = "m-a",
                observedDefaultEpoch = epochA,
                defaultOwnershipInvalidated = true,
            )
        }
        assertEquals("from-default-b", overlaidWhenInvalidated.single().modelPick?.model)

        // 5. R23-P2-4: Repeated clearModelPick reconciliation failure on refresh() MUST retain clearReconcilePending=true
        // AND visible feedbackErrorKind=Failed until a subsequent sessions() reconciliation succeeds!
        state.value = state.value.copy(
            sessions = listOf(sessDefA, sessExpA),
            selectedAssistantSessionKey = sessDefA.key,
        )
        coordinator.refresh(expectedHubGen = 97L)
        advanceUntilIdle()
        failSessionsGet = true
        coordinator.clearModelPick(expectedHubGen = 97L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        assertEquals(SpatialAssistantModelsErrorKind.Failed, state.value.assistantModels.feedbackErrorKind)
        // Refresh while sessions() STILL fails -> MUST stay pending + Failed (never appear healthy)!
        coordinator.refresh(expectedHubGen = 97L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        assertEquals(SpatialAssistantModelsErrorKind.Failed, state.value.assistantModels.feedbackErrorKind)
        // Once sessions() recovers with cleared pick -> refresh clears pending & resolves cleanly!
        failSessionsGet = false
        sessionsOverride = listOf(sessDefA.copy(modelPick = null), sessExpA)
        coordinator.refresh(expectedHubGen = 97L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertNull(state.value.sessions.first { it.key == sessDefA.key }.modelPick)

        // 6. R24-P1-1: Models discovery 403 on BOTH default-manager AND explicit-manager (with unstamped machine)
        // MUST immediately invalidate shared discovery and fire onDefaultManagerDiscoveryForbiddenLocked!
        var forbiddenCallbackCount = 0
        val coordinatorWithForb = SpatialAssistantModelsCoordinator(
            hubStorageLock = sharedLock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { 97L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = sharedDiscovery,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            reconcileAuthoritativeSession = { gen, key, expectedMgr, expectedEffMgr, expectedEpoch ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = expectedMgr,
                    expectedEffectiveManager = expectedEffMgr,
                    expectedDefaultEpoch = expectedEpoch,
                    defaultManagerDiscovery = sharedDiscovery,
                    validateManager = true,
                )
            },
            onDefaultManagerDiscoveryForbiddenLocked = { forbiddenCallbackCount++ },
        ).apply {
            assistantManagementOverride = fakeApi
            defaultManagerIdOverride = { throw HubFailure(HubError.Server, "managers 403", status = 403) }
        }
        // First observe owner m-a cleanly
        assertTrue(synchronized(sharedLock) { sharedDiscovery.hasObservedLocked(97L) })
        state.value = state.value.copy(selectedAssistantSessionKey = sessDefA.key)
        coordinatorWithForb.refresh(expectedHubGen = 97L)
        advanceUntilIdle()
        assertTrue(synchronized(sharedLock) { sharedDiscovery.isOwnershipInvalidatedLocked(97L) })
        assertEquals(1, forbiddenCallbackCount)
        // Explicit-manager path with unstamped machine after re-observing m-a
        synchronized(sharedLock) { sharedDiscovery.recordLocked(97L, sharedDiscovery.nextSeqLocked(), "m-a") }
        synchronized(sharedLock) { sharedDiscovery.invalidateOwnershipLocked(97L) }
        val forbBeforeExp = forbiddenCallbackCount
        state.value = state.value.copy(selectedAssistantSessionKey = sessExpA.key)
        coordinatorWithForb.refresh(expectedHubGen = 97L)
        advanceUntilIdle()
        assertTrue(synchronized(sharedLock) { sharedDiscovery.isOwnershipInvalidatedLocked(97L) })
        assertEquals(forbBeforeExp + 1, forbiddenCallbackCount)

        // 7. R24-P1-5: Queued Models manager-wide mutations MUST abort pre-dispatch when concurrent refresh sets Forbidden!
        state.value = state.value.copy(selectedAssistantSessionKey = sessExpA.key)
        fakeApi.rolesView = ModelRolesView(
            revision = 41L,
            roles = mapOf(
                SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true),
                "worker-b" to ModelRole(tier = ModelProfileTier(launcher = "claude", model = "claude-opus-4-6"), roleKind = "worker"),
            ),
        )
        coordinator.refresh(expectedHubGen = 97L)
        advanceUntilIdle()
        val savesBeforeForb = fakeApi.saveRoleCalls
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(id = "r24-forb", launcher = "claude", model = "claude-opus-4-6", baseRevision = 41L),
            expectedHubGen = 97L,
        )
        state.value = state.value.copy(assistantModels = state.value.assistantModels.copy(rolesForbidden = true, rolesView = null))
        advanceUntilIdle()
        assertEquals(savesBeforeForb, fakeApi.saveRoleCalls)
        assertEquals(SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.feedbackErrorKind)

        coordinator.refresh(expectedHubGen = 97L)
        advanceUntilIdle()
        val deletesBeforeForb = fakeApi.deletedRoleManagers.size
        coordinator.deleteModelRole("worker-b", expectedHubGen = 97L)
        state.value = state.value.copy(assistantModels = state.value.assistantModels.copy(rolesForbidden = true, rolesView = null))
        advanceUntilIdle()
        assertEquals(deletesBeforeForb, fakeApi.deletedRoleManagers.size)
        assertEquals(SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.feedbackErrorKind)

        coordinator.refresh(expectedHubGen = 97L)
        advanceUntilIdle()
        val dismissBeforeForb = fakeApi.dismissReadinessManagers.size
        coordinator.setReadinessDismissed(true, expectedHubGen = 97L)
        state.value = state.value.copy(assistantModels = state.value.assistantModels.copy(readinessForbidden = true, readiness = null))
        advanceUntilIdle()
        assertEquals(dismissBeforeForb, fakeApi.dismissReadinessManagers.size)
        assertEquals(SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.feedbackErrorKind)

        coordinator.refresh(expectedHubGen = 97L)
        advanceUntilIdle()
        val probesBeforeForb = fakeApi.probeReadinessCalls
        coordinator.probeReadiness(expectedHubGen = 97L)
        state.value = state.value.copy(assistantModels = state.value.assistantModels.copy(readinessForbidden = true, readiness = null))
        advanceUntilIdle()
        assertEquals(probesBeforeForb, fakeApi.probeReadinessCalls)
        assertEquals(SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.feedbackErrorKind)

        // 8. R24-P2-1: Clear reconciliation returning Superseded (authoritative row owned by B while live row is A)
        // MUST NOT emit ModelPickCleared — emits Conflict instead!
        state.value = state.value.copy(
            sessions = listOf(sessDefA, sessExpA.copy(modelPick = ModelPick(launcher = "claude", model = "keep-a"))),
            selectedAssistantSessionKey = sessExpA.key,
        )
        coordinator.refresh(expectedHubGen = 97L)
        advanceUntilIdle()
        sessionsOverride = listOf(sessDefA, sessExpA.copy(manager = "m-b", modelPick = null))
        coordinator.clearModelPick(expectedHubGen = 97L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.feedbackKind)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertEquals("keep-a", state.value.sessions.first { it.key == sessExpA.key }.modelPick?.model)
        sessionsOverride = null

        // 9. R24-P2-2: Pending-clear tracking is scoped by concrete (manager, effectiveManager, epoch, sessionKey):
        // an A->B handover preserving SessionKey MUST NOT inherit or consume A's clearReconcilePending!
        state.value = state.value.copy(
            sessions = listOf(sessDefA, sessExpA),
            selectedAssistantSessionKey = sessExpA.key,
        )
        coordinator.refresh(expectedHubGen = 97L)
        advanceUntilIdle()
        failSessionsGet = true
        coordinator.clearModelPick(expectedHubGen = 97L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Handover same SessionKey from m-a to m-b -> m-b MUST NOT see clearReconcilePending=true!
        failSessionsGet = false
        val sameKeyOnB = sessExpA.copy(manager = "m-b", modelPick = ModelPick(launcher = "codex", model = "gpt-5.4"))
        state.value = state.value.copy(
            machines = listOf(persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = "m-b")),
            sessions = listOf(sessDefA, sameKeyOnB),
            selectedAssistantSessionKey = sameKeyOnB.key,
        )
        coordinator.refresh(expectedHubGen = 97L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        // Switch back to m-a while sessions() still fails -> A's pending clear was NOT consumed by B!
        failSessionsGet = true
        state.value = state.value.copy(
            machines = listOf(persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = "m-a")),
            sessions = listOf(sessDefA, sessExpA),
            selectedAssistantSessionKey = sessExpA.key,
        )
        coordinator.refresh(expectedHubGen = 97L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        failSessionsGet = false
        sessionsOverride = listOf(sessDefA, sessExpA.copy(modelPick = null))
        coordinator.refresh(expectedHubGen = 97L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        sessionsOverride = null

        runR23AuditHardeningPart2(
            sharedLock = sharedLock,
            runtime = runtime,
            sessDefA = sessDefA,
            sessExpA = sessExpA,
            state = state,
            sharedDiscovery = sharedDiscovery,
            sessionsGates = sessionsGates,
        )
    }

    private suspend fun kotlinx.coroutines.test.TestScope.runR23AuditHardeningPart2(
        sharedLock: Any,
        runtime: persona.spacepro.state.SpatialHubRuntime,
        sessDefA: Session,
        sessExpA: Session,
        state: MutableStateFlow<SpatialUiState>,
        sharedDiscovery: persona.spacepro.state.SpatialDefaultManagerDiscovery,
        sessionsGates: ArrayDeque<CompletableDeferred<List<Session>>>,
    ) {
        // 10. R24-P2-3 + Coverage: Direct runtime fencing proves BOTH (a) an older non-cancelled restore reconcile
        // reaching the runtime commit path after a newer clear reconcile returns Superseded without clobbering, AND
        // (b) an older single-session reconcile completing after a newer full HTTP snapshot returns Superseded!
        state.value = state.value.copy(sessions = listOf(sessDefA, sessExpA.copy(modelPick = ModelPick(launcher = "claude", model = "v1"))))
        val olderRestoreGate = CompletableDeferred<List<Session>>()
        val newerClearGate = CompletableDeferred<List<Session>>()
        sessionsGates.addLast(olderRestoreGate)
        sessionsGates.addLast(newerClearGate)
        val olderJob = async(kotlinx.coroutines.Dispatchers.Unconfined) {
            runtime.reconcileAuthoritativeSessionRow(
                hubGen = 97L,
                sessionKey = sessExpA.key,
                state = state,
                expectedManager = "m-a",
                expectedEffectiveManager = "m-a",
                expectedDefaultEpoch = 0L,
                defaultManagerDiscovery = sharedDiscovery,
                validateManager = true,
            )
        }
        val newerJob = async(kotlinx.coroutines.Dispatchers.Unconfined) {
            runtime.reconcileAuthoritativeSessionRow(
                hubGen = 97L,
                sessionKey = sessExpA.key,
                state = state,
                expectedManager = "m-a",
                expectedEffectiveManager = "m-a",
                expectedDefaultEpoch = 0L,
                defaultManagerDiscovery = sharedDiscovery,
                validateManager = true,
            )
        }
        // Complete OLDER restore FIRST (without cancelling it!) while newerClearGate is STILL unresolved ->
        // R29-P2-6: runtime MUST NOT classify an unresolved newer reconcile as Superseded (returns Failed, preserving v1)!
        olderRestoreGate.complete(listOf(sessDefA, sessExpA.copy(modelPick = ModelPick(launcher = "claude", model = "stale-restore"))))
        assertEquals(persona.spacepro.state.SessionReconcileOutcome.Failed, olderJob.await())
        assertEquals("v1", state.value.sessions.first { it.key == sessExpA.key }.modelPick?.model)
        newerClearGate.complete(listOf(sessDefA, sessExpA.copy(modelPick = null)))
        assertEquals(persona.spacepro.state.SessionReconcileOutcome.Applied, newerJob.await())
        assertNull(state.value.sessions.first { it.key == sessExpA.key }.modelPick)

        // (a2) Completing an older restore AFTER a newer clear has ALREADY APPLIED returns Superseded!
        val olderRestore2Gate = CompletableDeferred<List<Session>>()
        val newerClear2Gate = CompletableDeferred<List<Session>>()
        sessionsGates.addLast(olderRestore2Gate)
        sessionsGates.addLast(newerClear2Gate)
        val older2Job = async(kotlinx.coroutines.Dispatchers.Unconfined) {
            runtime.reconcileAuthoritativeSessionRow(
                hubGen = 97L,
                sessionKey = sessExpA.key,
                state = state,
                expectedManager = "m-a",
                expectedEffectiveManager = "m-a",
                expectedDefaultEpoch = 0L,
                defaultManagerDiscovery = sharedDiscovery,
                validateManager = true,
            )
        }
        val newer2Job = async(kotlinx.coroutines.Dispatchers.Unconfined) {
            runtime.reconcileAuthoritativeSessionRow(
                hubGen = 97L,
                sessionKey = sessExpA.key,
                state = state,
                expectedManager = "m-a",
                expectedEffectiveManager = "m-a",
                expectedDefaultEpoch = 0L,
                defaultManagerDiscovery = sharedDiscovery,
                validateManager = true,
            )
        }
        newerClear2Gate.complete(listOf(sessDefA, sessExpA.copy(modelPick = null)))
        assertEquals(persona.spacepro.state.SessionReconcileOutcome.Applied, newer2Job.await())
        olderRestore2Gate.complete(listOf(sessDefA, sessExpA.copy(modelPick = ModelPick(launcher = "claude", model = "stale-restore-2"))))
        assertEquals(persona.spacepro.state.SessionReconcileOutcome.Superseded, older2Job.await())
        assertNull(state.value.sessions.first { it.key == sessExpA.key }.modelPick)

        // (b) Delayed reconcile started BEFORE a newer full HTTP snapshot commits -> Superseded!
        val delayedRecGate = CompletableDeferred<List<Session>>()
        sessionsGates.addLast(delayedRecGate)
        val delayedRecJob = async(kotlinx.coroutines.Dispatchers.Unconfined) {
            runtime.reconcileAuthoritativeSessionRow(
                hubGen = 97L,
                sessionKey = sessExpA.key,
                state = state,
                expectedManager = "m-a",
                expectedEffectiveManager = "m-a",
                expectedDefaultEpoch = 0L,
                defaultManagerDiscovery = sharedDiscovery,
                validateManager = true,
            )
        }
        val fullSnapStart = synchronized(sharedLock) { runtime.nextFullSessionsSnapshotStartSeqLocked() }
        val freshFromFullSnap = sessExpA.copy(modelPick = ModelPick(launcher = "codex", model = "fresh-from-full-snap"))
        synchronized(sharedLock) {
            state.value = state.value.copy(sessions = listOf(sessDefA, freshFromFullSnap))
            runtime.recordFullSessionsSnapshotCommittedLocked(fullSnapStart)
        }
        val overlaySeqBefore = synchronized(sharedLock) { runtime.localCommittedPickSeqLocked(sessExpA.key) }
        delayedRecGate.complete(listOf(sessDefA, sessExpA.copy(modelPick = ModelPick(launcher = "claude", model = "older-reconcile"))))
        assertEquals(persona.spacepro.state.SessionReconcileOutcome.Superseded, delayedRecJob.await())
        assertEquals("fresh-from-full-snap", state.value.sessions.first { it.key == sessExpA.key }.modelPick?.model)
        assertEquals(overlaySeqBefore, synchronized(sharedLock) { runtime.localCommittedPickSeqLocked(sessExpA.key) })
    }

    @Test
    fun coordinator_round25DispatchGuardsPendingClearAndReverseSnapshotOrdering() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val lock = Any()
        val runtime = persona.spacepro.state.SpatialHubRuntime(hubStorageLock = lock)
        val fakeApi = FakeModelsAssistantManagement()
        val sessExpA = Session(
            machineId = "mac-a",
            sessionId = "s-r25",
            title = "Explicit A",
            assistant = true,
            manager = "m-a",
            launcher = "claude",
            agent = "claude",
            modelPick = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high", pinned = false),
        )
        val sessDefA = Session(
            machineId = "mac-a",
            sessionId = "s-r25-def",
            title = "Default A",
            assistant = true,
            manager = null,
            launcher = "claude",
            agent = "claude",
            modelPick = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high", pinned = false),
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.invalid",
                    hubId = "hub-r25",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    AssistantReadinessFeature,
                ),
                machines = listOf(
                    persona.core.contracts.Machine(id = "mac-a", name = "Mac A", online = true, manager = "m-a"),
                ),
                sessions = listOf(sessExpA, sessDefA),
                selectedAssistantSessionKey = sessExpA.key,
            ),
        )
        val sharedDiscovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        val sessionsGates = ArrayDeque<CompletableDeferred<List<Session>>>()
        var currentSessionsList: List<Session> = listOf(sessExpA, sessDefA)
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                val gate = sessionsGates.removeFirstOrNull()
                return gate?.await() ?: currentSessionsList
            }
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.lifecycleGen = 98L
            runtime.activeChatTransport = fakeChat
        }
        var currentDefaultOwner: String? = "m-a"
        var reconcileOverride: (suspend (Long, SessionKey, String?, String?, Long) -> persona.spacepro.state.SessionReconcileOutcome)? = null
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { 98L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            idGenerator = { "op-r25" },
            defaultManagerDiscovery = sharedDiscovery,
            sessionModelPickEventSeqLocked = { k -> runtime.sessionModelPickEventSeqLocked(k) },
            seedSessionModelPickLocked = { s -> runtime.seedObservedSessionModelPickLocked(s) },
            recordCommittedSessionModelPickLocked = { k, m, p, eff, ep ->
                runtime.recordCommittedSessionModelPickLocked(k, m, p, eff, ep)
            },
            markLocalModelPickMutationLocked = { k -> runtime.markLocalModelPickMutationLocked(k) },
            reconcileAuthoritativeSession = { gen, k, mgr, eff, ep ->
                reconcileOverride?.invoke(gen, k, mgr, eff, ep)
                    ?: runtime.reconcileAuthoritativeSessionRow(
                        hubGen = gen,
                        sessionKey = k,
                        state = state,
                        expectedManager = mgr,
                        expectedEffectiveManager = eff,
                        expectedDefaultEpoch = ep,
                        defaultManagerDiscovery = sharedDiscovery,
                        validateManager = true,
                    )
            },
        ).apply {
            assistantManagementOverride = fakeApi
            defaultManagerIdOverride = { currentDefaultOwner }
        }
        coordinator.refresh(expectedHubGen = 98L)
        advanceUntilIdle()

        // 1. R25-P1-5: Queued clearModelPick aborts pre-dispatch when another device replaces active session modelPick!
        val clearsBefore = fakeApi.clearModelPickCalls
        coordinator.clearModelPick(expectedHubGen = 98L)
        val replacementPick = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "low", pinned = false)
        state.value = state.value.copy(
            sessions = state.value.sessions.map { if (it.key == sessExpA.key) it.copy(modelPick = replacementPick) else it },
        )
        advanceUntilIdle()
        assertEquals(clearsBefore, fakeApi.clearModelPickCalls)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)

        // 2. R25-P1-5: Queued toggleModelPickPinned aborts pre-dispatch when another device replaces active session modelPick!
        val pinsBefore = fakeApi.setModelPickPinnedCalls
        coordinator.toggleModelPickPinned(pinned = true, expectedHubGen = 98L)
        val replacementPick2 = ModelPick(launcher = "claude", model = "claude-haiku-4-5", effort = "low", pinned = false)
        state.value = state.value.copy(
            sessions = state.value.sessions.map { if (it.key == sessExpA.key) it.copy(modelPick = replacementPick2) else it },
        )
        advanceUntilIdle()
        assertEquals(pinsBefore, fakeApi.setModelPickPinnedCalls)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)

        // 3. R25-P1-5: Queued confirmPendingSwitch aborts when SEGMENTS disappears OR launcher supervisionPolicy becomes false!
        // Record default-manager observation for "m-a" so hub-level SEGMENTS unambiguously describes "m-a" (R37-P2-20)!
        synchronized(lock) {
            sharedDiscovery.recordLocked(98L, sharedDiscovery.nextSeqLocked(), "m-a")
        }
        // Include a runtime launcher ("agy-gemini", source="agy") so launcherSupervisionPolicy depends on supervisionPolicy!
        val agyLauncherAllowed = AgentLauncher(
            name = "agy-gemini",
            agentType = "gemini",
            assistant = true,
            supervisionPolicy = true,
            source = "agy",
        )
        state.value = state.value.copy(
            assistantModels = state.value.assistantModels.copy(
                launcherList = state.value.assistantModels.launcherList?.let { ll ->
                    ll.copy(launchers = ll.launchers + agyLauncherAllowed)
                },
            ),
        )
        coordinator.applyModelPick("agy-gemini", "gemini-2.5-pro", "high", expectedHubGen = 98L)
        advanceUntilIdle()
        val pendingOp = state.value.assistantModels.pendingSwitch?.request?.operationId
        assertNotNull(pendingOp)
        val submitsBefore = fakeApi.submittedSwitchOpIds.size
        // (a) SEGMENTS disappears before dispatch -> SwitchUnsupported, 0 submits!
        coordinator.confirmPendingSwitch(expectedHubGen = 98L, expectedOperationId = pendingOp)
        state.value = state.value.copy(hubFeatures = state.value.hubFeatures - PersonaModelPanel.SEGMENTS)
        advanceUntilIdle()
        assertEquals(submitsBefore, fakeApi.submittedSwitchOpIds.size)
        assertEquals(SpatialAssistantModelsErrorKind.SwitchUnsupported, state.value.assistantModels.feedbackErrorKind)
        // Restore SEGMENTS, then flip agy-gemini supervisionPolicy to false before dispatch -> SupervisionNotAllowed, 0 submits!
        state.value = state.value.copy(hubFeatures = state.value.hubFeatures + PersonaModelPanel.SEGMENTS)
        coordinator.confirmPendingSwitch(expectedHubGen = 98L, expectedOperationId = pendingOp)
        state.value = state.value.copy(
            assistantModels = state.value.assistantModels.copy(
                launcherList = state.value.assistantModels.launcherList?.let { ll ->
                    ll.copy(launchers = ll.launchers.map { if (it.name == "agy-gemini") it.copy(supervisionPolicy = false) else it })
                },
            ),
        )
        advanceUntilIdle()
        assertEquals(submitsBefore, fakeApi.submittedSwitchOpIds.size)
        assertEquals(SpatialAssistantModelsErrorKind.SupervisionNotAllowed, state.value.assistantModels.feedbackErrorKind)
        coordinator.cancelPendingSwitch(expectedHubGen = 98L, expectedOperationId = pendingOp)

        // 4. R25-P1-5: Queued applyModelPick evaluates LIVE hubFeatures & LIVE launcherList at dispatch!
        coordinator.refresh(expectedHubGen = 98L)
        advanceUntilIdle()
        state.value = state.value.copy(
            assistantModels = state.value.assistantModels.copy(
                launcherList = state.value.assistantModels.launcherList?.let { ll ->
                    ll.copy(launchers = ll.launchers + agyLauncherAllowed)
                },
            ),
        )
        // (a) SEGMENTS removed while cross-engine applyModelPick("agy-gemini") is queued -> SwitchUnsupported, 0 switchState calls!
        val switchStateBefore = fakeApi.switchStateCalls
        coordinator.applyModelPick("agy-gemini", "gemini-2.5-pro", "high", expectedHubGen = 98L)
        state.value = state.value.copy(hubFeatures = state.value.hubFeatures - PersonaModelPanel.SEGMENTS)
        advanceUntilIdle()
        assertEquals(switchStateBefore, fakeApi.switchStateCalls)
        assertEquals(SpatialAssistantModelsErrorKind.SwitchUnsupported, state.value.assistantModels.feedbackErrorKind)
        assertNull(state.value.assistantModels.pendingSwitch)
        // (b) agy-gemini supervisionPolicy flipped to false while applyModelPick("agy-gemini") is queued -> SupervisionNotAllowed!
        state.value = state.value.copy(hubFeatures = state.value.hubFeatures + PersonaModelPanel.SEGMENTS)
        coordinator.applyModelPick("agy-gemini", "gemini-2.5-pro", "high", expectedHubGen = 98L)
        state.value = state.value.copy(
            assistantModels = state.value.assistantModels.copy(
                launcherList = state.value.assistantModels.launcherList?.let { ll ->
                    ll.copy(launchers = ll.launchers.map { if (it.name == "agy-gemini") it.copy(supervisionPolicy = false) else it })
                },
            ),
        )
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.SupervisionNotAllowed, state.value.assistantModels.feedbackErrorKind)
        assertNull(state.value.assistantModels.pendingSwitch)
        // (c) codex removed from launcherList while applyModelPick("codex") is queued -> Conflict pre-dispatch!
        coordinator.refresh(expectedHubGen = 98L)
        advanceUntilIdle()
        val setPickBefore = fakeApi.setModelPickManagers.size
        coordinator.applyModelPick("codex", "gpt-5.4", "high", expectedHubGen = 98L)
        state.value = state.value.copy(
            assistantModels = state.value.assistantModels.copy(
                launcherList = state.value.assistantModels.launcherList?.let { ll ->
                    ll.copy(launchers = ll.launchers.filterNot { it.name == "codex" })
                },
            ),
        )
        advanceUntilIdle()
        assertEquals(setPickBefore, fakeApi.setModelPickManagers.size)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)

        // 5. R25-P2-2: Pending-clear lifecycle — replacement write clears marker, OwnerMismatch preserves conflict & banner, default-epoch isolation!
        coordinator.refresh(expectedHubGen = 98L)
        advanceUntilIdle()
        // (a) Failed clear sets clearReconcilePending=true -> successful replacement applyModelPick clears it!
        reconcileOverride = { _, _, _, _, _ -> persona.spacepro.state.SessionReconcileOutcome.Failed }
        coordinator.clearModelPick(expectedHubGen = 98L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        reconcileOverride = null
        coordinator.applyModelPick("claude", "claude-sonnet-4-6", "medium", expectedHubGen = 98L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertEquals(SpatialAssistantModelsNoticeKind.ModelPickSaved, state.value.assistantModels.feedbackKind)
        // Refreshing afterwards MUST NOT re-surface pending clear!
        coordinator.refresh(expectedHubGen = 98L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)

        // (b) OwnerMismatch on direct clear AND retry refresh: server row returns manager="m-b" while live row is still "m-a"!
        currentSessionsList = listOf(sessExpA.copy(manager = "m-b", modelPick = null), sessDefA)
        coordinator.clearModelPick(expectedHubGen = 98L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertNull(state.value.assistantModels.feedbackKind)
        // Retrying via refresh() while server row STILL contradicts live owner MUST keep clearReconcilePending=true + Conflict!
        coordinator.refresh(expectedHubGen = 98L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        // Successful restoreLastGoodModel clears pending marker!
        currentSessionsList = listOf(sessExpA, sessDefA)
        coordinator.restoreLastGoodModel(expectedHubGen = 98L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)

        // (c) Default-epoch isolation: pending clear on default m-a epoch E1 MUST NOT leak onto rotated epoch E2 (m-a -> m-b -> m-a)!
        state.value = state.value.copy(selectedAssistantSessionKey = sessDefA.key)
        coordinator.refresh(expectedHubGen = 98L)
        advanceUntilIdle()
        val epochE1 = state.value.assistantModels.loadedPinnedManagerEpoch
        assertTrue(epochE1 > 0L)
        reconcileOverride = { _, _, _, _, _ -> persona.spacepro.state.SessionReconcileOutcome.Failed }
        coordinator.clearModelPick(expectedHubGen = 98L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Rotate default manager m-a -> m-b -> m-a (producing new epoch E2 > E1)
        synchronized(lock) {
            sharedDiscovery.recordLocked(98L, sharedDiscovery.nextSeqLocked(), "m-b")
            sharedDiscovery.recordLocked(98L, sharedDiscovery.nextSeqLocked(), "m-a")
            Unit
        }
        reconcileOverride = null
        coordinator.refresh(expectedHubGen = 98L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.loadedPinnedManagerEpoch > epochE1)
        assertFalse(state.value.assistantModels.clearReconcilePending)

        // 6. R25-P2-1: Reverse snapshot completion ordering — older single-session reconcile finishing AFTER newer full
        // snapshot starts and BEFORE full snapshot commits MUST NOT overwrite full snapshot's newer pick via overlay!
        state.value = state.value.copy(
            sessions = listOf(sessExpA.copy(modelPick = ModelPick(launcher = "claude", model = "v0")), sessDefA),
            selectedAssistantSessionKey = sessExpA.key,
        )
        val olderRecGate = CompletableDeferred<List<Session>>()
        sessionsGates.addLast(olderRecGate)
        val olderRecJob = async(kotlinx.coroutines.Dispatchers.Unconfined) {
            runtime.reconcileAuthoritativeSessionRow(
                hubGen = 98L,
                sessionKey = sessExpA.key,
                state = state,
                expectedManager = "m-a",
                expectedEffectiveManager = "m-a",
                expectedDefaultEpoch = 0L,
                defaultManagerDiscovery = sharedDiscovery,
                validateManager = true,
            )
        }
        // Newer full snapshot starts AFTER older reconcile started!
        val (fullSnapStartSeq, startLocalPickSeqs) = synchronized(lock) {
            runtime.nextFullSessionsSnapshotStartSeqLocked() to runtime.snapshotLocalCommittedPickSeqsLocked()
        }
        // Older reconcile finishes FIRST (before full snapshot commits!) and writes itself into localCommittedPickByKey!
        olderRecGate.complete(
            listOf(
                sessExpA.copy(modelPick = ModelPick(launcher = "claude", model = "older-reconcile-pick")),
                sessDefA,
            ),
        )
        assertEquals(persona.spacepro.state.SessionReconcileOutcome.Applied, olderRecJob.await())
        // Now newer full snapshot commits and runs production overlayUnreplayedLocalModelPicksLocked(..., fullSnapshotStartSeq)!
        val newerFullSnapRows = listOf(
            sessExpA.copy(modelPick = ModelPick(launcher = "codex", model = "newer-full-snap-pick")),
            sessDefA,
        )
        val overlaidAfterOlderRec = synchronized(lock) {
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = newerFullSnapRows,
                startLocalPickSeqs = startLocalPickSeqs,
                observedDefaultManager = "m-a",
                observedDefaultEpoch = sharedDiscovery.ownerEstablishedSeqLocked(98L),
                defaultOwnershipInvalidated = false,
                fullSnapshotStartSeq = fullSnapStartSeq,
            )
        }
        // Newer full snapshot's pick MUST win over the older reconcile's overlay!
        assertEquals("newer-full-snap-pick", overlaidAfterOlderRec.first { it.key == sessExpA.key }.modelPick?.model)
        // Conversely, a direct local write committed after fullSnapStartSeq STILL overlays cleanly!
        val directPick = ModelPick(launcher = "codex", model = "direct-local-write")
        val overlaidAfterDirect = synchronized(lock) {
            runtime.recordCommittedSessionModelPickLocked(sessExpA.key, "m-a", directPick, "m-a", 0L)
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = newerFullSnapRows,
                startLocalPickSeqs = startLocalPickSeqs,
                observedDefaultManager = "m-a",
                observedDefaultEpoch = sharedDiscovery.ownerEstablishedSeqLocked(98L),
                defaultOwnershipInvalidated = false,
                fullSnapshotStartSeq = fullSnapStartSeq,
            )
        }
        assertEquals("direct-local-write", overlaidAfterDirect.first { it.key == sessExpA.key }.modelPick?.model)
    }

    @Test
    fun coordinator_round26ImmutableTargetPickScopeMissingCatalogPendingRecoveryAnd256CharModels() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val lock = Any()
        val runtime = persona.spacepro.state.SpatialHubRuntime(hubStorageLock = lock)
        val fakeApi = FakeModelsAssistantManagement()
        val pickA = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high", pinned = false)
        val pickB = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "low", pinned = false)
        val sessA = Session(
            machineId = "mac-a",
            sessionId = "s-r26-a",
            title = "Conv A",
            assistant = true,
            manager = "m-a",
            launcher = "claude",
            agent = "claude",
            modelPick = pickA,
        )
        val sessB = Session(
            machineId = "mac-a",
            sessionId = "s-r26-b",
            title = "Conv B",
            assistant = true,
            manager = "m-a",
            launcher = "claude",
            agent = "claude",
            modelPick = pickB,
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.invalid",
                    hubId = "hub-r26",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    AssistantReadinessFeature,
                ),
                machines = listOf(
                    persona.core.contracts.Machine(id = "mac-a", name = "Mac A", online = true, manager = "m-a"),
                ),
                sessions = listOf(sessA, sessB),
                mainAssistantSessionId = sessA.sessionId,
                selectedAssistantSessionKey = sessA.key,
            ),
        )
        val sharedDiscovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> = state.value.sessions
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.lifecycleGen = 99L
            runtime.activeChatTransport = fakeChat
        }
        var reconcileOverride: (suspend (Long, SessionKey, String?, String?, Long) -> persona.spacepro.state.SessionReconcileOutcome)? = null
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { 99L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            idGenerator = { "op-r26" },
            defaultManagerDiscovery = sharedDiscovery,
            sessionModelPickEventSeqLocked = { k -> runtime.sessionModelPickEventSeqLocked(k) },
            seedSessionModelPickLocked = { s -> runtime.seedObservedSessionModelPickLocked(s) },
            recordCommittedSessionModelPickLocked = { k, m, p, eff, ep ->
                runtime.recordCommittedSessionModelPickLocked(k, m, p, eff, ep)
            },
            markLocalModelPickMutationLocked = { k -> runtime.markLocalModelPickMutationLocked(k) },
            reconcileAuthoritativeSession = { gen, k, mgr, eff, ep ->
                reconcileOverride?.invoke(gen, k, mgr, eff, ep)
                    ?: runtime.reconcileAuthoritativeSessionRow(
                        hubGen = gen,
                        sessionKey = k,
                        state = state,
                        expectedManager = mgr,
                        expectedEffectiveManager = eff,
                        expectedDefaultEpoch = ep,
                        defaultManagerDiscovery = sharedDiscovery,
                        validateManager = true,
                    )
            },
        ).apply {
            assistantManagementOverride = fakeApi
            defaultManagerIdOverride = { "m-a" }
        }
        coordinator.refresh(expectedHubGen = 99L)
        advanceUntilIdle()

        // 1. R26-P1-1: Switching from Conv A to Conv B while Conv A's model PUT is suspended and returns
        // explicit_switch_required MUST NEVER query Conv B's switch state or publish pendingSwitch on Conv B!
        val putGate = CompletableDeferred<Unit>()
        fakeApi.setModelPickGate = putGate
        fakeApi.failNextSetModelPickWith = AssistantRefused(code = "explicit_switch_required", message = "switch needed")
        fakeApi.switchStateSessionKeys.clear()
        coordinator.applyModelPick("claude", "claude-sonnet-4-6", "medium", expectedHubGen = 99L)
        testScheduler.runCurrent()
        // Switch user to Conv B under the SAME manager m-a while Conv A's PUT is suspended!
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        coordinator.refresh(expectedHubGen = 99L)
        advanceUntilIdle()
        assertEquals(sessB.key, state.value.assistantModels.loadedSessionKey)
        putGate.complete(Unit)
        advanceUntilIdle()
        assertFalse(sessB.key in fakeApi.switchStateSessionKeys)
        assertNull(state.value.assistantModels.pendingSwitch)

        // 2. R26-P1-2: Pin & clear callbacks carrying rendered expectedModelPick MUST reject immediately at enqueue
        // when another device replaced the session's modelPick BEFORE the tap reached the coordinator!
        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        coordinator.refresh(expectedHubGen = 99L)
        advanceUntilIdle()
        val staleRenderedScope = persona.spacepro.state.SpatialModelsScopeToken(
            manager = "m-a",
            pinnedManager = "m-a",
            sessionKey = sessA.key,
            expectedModelPick = pickA,
            verifyModelPick = true,
        )
        // Another device replaces sessA's pick from pickA to pickB before the user's tap is handled!
        state.value = state.value.copy(
            sessions = state.value.sessions.map { if (it.key == sessA.key) it.copy(modelPick = pickB) else it },
        )
        val pinsBefore = fakeApi.setModelPickPinnedCalls
        val clearsBefore = fakeApi.clearModelPickCalls
        coordinator.toggleModelPickPinned(pinned = true, expectedHubGen = 99L, expectedScope = staleRenderedScope)
        advanceUntilIdle()
        assertEquals(pinsBefore, fakeApi.setModelPickPinnedCalls)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        coordinator.clearModelPick(expectedHubGen = 99L, expectedScope = staleRenderedScope)
        advanceUntilIdle()
        assertEquals(clearsBefore, fakeApi.clearModelPickCalls)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)

        // 3. R26-P1-3: Whole launcher catalog loss (launcherList == null) blocks BOTH confirmPendingSwitch AND applyModelPick,
        // and a launcher-list 403 clears any surviving pendingSwitch!
        val agyLauncher = AgentLauncher(name = "agy-gemini", agentType = "gemini", assistant = true, supervisionPolicy = true, source = "agy")
        state.value = state.value.copy(
            assistantModels = state.value.assistantModels.copy(
                launcherList = state.value.assistantModels.launcherList?.let { it.copy(launchers = it.launchers + agyLauncher) },
            ),
        )
        coordinator.applyModelPick("agy-gemini", "gemini-2.5-pro", "high", expectedHubGen = 99L)
        advanceUntilIdle()
        val opId = state.value.assistantModels.pendingSwitch?.request?.operationId
        assertNotNull(opId)
        val submitsBefore = fakeApi.submittedSwitchOpIds.size
        val setPickBefore = fakeApi.setModelPickManagers.size
        // Clear whole launcher catalog -> both confirmPendingSwitch and applyModelPick MUST reject with Conflict!
        state.value = state.value.copy(
            assistantModels = state.value.assistantModels.copy(launcherList = null),
        )
        coordinator.confirmPendingSwitch(expectedHubGen = 99L, expectedOperationId = opId)
        advanceUntilIdle()
        assertEquals(submitsBefore, fakeApi.submittedSwitchOpIds.size)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        coordinator.applyModelPick("agy-gemini", "gemini-2.5-pro", "high", expectedHubGen = 99L)
        advanceUntilIdle()
        assertEquals(setPickBefore, fakeApi.setModelPickManagers.size)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        // Refresh receiving launcher 403 clears surviving pendingSwitch!
        fakeApi.failMainLauncherListWith = HubFailure(HubError.Server, "launchers forbidden", status = 403)
        coordinator.refresh(expectedHubGen = 99L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.pendingSwitch)
        fakeApi.failMainLauncherListWith = null

        // 4. R26-P2-3: Overlapping replacement pick recovery during slow refresh MUST NOT let refresh republish
        // clearReconcilePending=true, AND genuine retry Superseded clears pending state cleanly!
        coordinator.refresh(expectedHubGen = 99L)
        advanceUntilIdle()
        reconcileOverride = { _, _, _, _, _ -> persona.spacepro.state.SessionReconcileOutcome.Failed }
        coordinator.clearModelPick(expectedHubGen = 99L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Start refresh: its pending-clear retry fails, then it pauses on mainLauncherListGate!
        val slowLauncherGate = CompletableDeferred<Unit>()
        fakeApi.mainLauncherListGate = slowLauncherGate
        coordinator.refresh(expectedHubGen = 99L)
        testScheduler.runCurrent()
        assertTrue(fakeApi.mainLauncherListGateEntered)
        // While refresh is paused, a replacement applyModelPick succeeds and clears the pending-clear marker!
        reconcileOverride = null
        coordinator.applyModelPick("claude", "claude-opus-4-6", "high", expectedHubGen = 99L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        // Now earlier refresh finishes -> MUST NOT republish clearReconcilePending=true!
        slowLauncherGate.complete(Unit)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)

        // Genuine retry Superseded (e.g., newer full snapshot / live row moved) clears pending marker!
        reconcileOverride = { _, _, _, _, _ -> persona.spacepro.state.SessionReconcileOutcome.Failed }
        coordinator.clearModelPick(expectedHubGen = 99L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        reconcileOverride = { _, _, _, _, _ -> persona.spacepro.state.SessionReconcileOutcome.Superseded }
        coordinator.refresh(expectedHubGen = 99L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        reconcileOverride = null

        // 5. R26-P2-7: Valid 256-char model IDs sharing a 240-char prefix stay strictly distinct in sanitizeModelTarget!
        val prefix240 = "provider-model-${"x".repeat(225)}"
        assertEquals(240, prefix240.length)
        val model256A = "${prefix240}-variant-alpha01"
        val model256B = "${prefix240}-variant-bravo02"
        assertEquals(256, model256A.length)
        assertEquals(256, model256B.length)
        assertTrue(SpatialAssistantModelsModel.isValidModelId(model256A))
        assertTrue(SpatialAssistantModelsModel.isValidModelId(model256B))
        assertEquals(model256A, SpatialAssistantModelsModel.sanitizeModelTarget(model256A))
        assertEquals(model256B, SpatialAssistantModelsModel.sanitizeModelTarget(model256B))
        assertTrue(SpatialAssistantModelsModel.sanitizeModelTarget(model256A) != SpatialAssistantModelsModel.sanitizeModelTarget(model256B))
    }

    @Test
    fun coordinator_round27AuditRegressions() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val lock = Any()
        val runtime = persona.spacepro.state.SpatialHubRuntime(lock)
        val fakeApi = FakeModelsAssistantManagement()
        val pickA = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high", pinned = false)
        val sessA = Session(
            machineId = "mac-a",
            sessionId = "s-r27-a",
            title = "Conv A",
            assistant = true,
            manager = "m-a",
            launcher = "claude",
            agent = "claude",
            modelPick = pickA,
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.invalid",
                    hubId = "hub-r27",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    AssistantReadinessFeature,
                ),
                machines = listOf(
                    persona.core.contracts.Machine(id = "mac-a", name = "Mac A", online = true, manager = "m-a"),
                ),
                sessions = listOf(sessA),
                mainAssistantSessionId = sessA.sessionId,
                selectedAssistantSessionKey = sessA.key,
            ),
        )
        val sharedDiscovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        val sessionsGates = ArrayDeque<CompletableDeferred<List<Session>>>()
        var failSessionsWith: Throwable? = null
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                sessionsGates.removeFirstOrNull()?.let { return it.await() }
                failSessionsWith?.let { throw it }
                return state.value.sessions.map { if (it.key == sessA.key) it.copy(modelPick = null) else it }
            }
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.lifecycleGen = 100L
            runtime.activeChatTransport = fakeChat
        }
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { 100L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            idGenerator = { "op-r27" },
            defaultManagerDiscovery = sharedDiscovery,
            sessionModelPickEventSeqLocked = { k -> runtime.sessionModelPickEventSeqLocked(k) },
            seedSessionModelPickLocked = { s -> runtime.seedObservedSessionModelPickLocked(s) },
            recordCommittedSessionModelPickLocked = { k, m, p, eff, ep ->
                runtime.recordCommittedSessionModelPickLocked(k, m, p, eff, ep)
            },
            markLocalModelPickMutationLocked = { k -> runtime.markLocalModelPickMutationLocked(k) },
            reconcileAuthoritativeSession = { gen, k, mgr, eff, ep ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = k,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = ep,
                    defaultManagerDiscovery = sharedDiscovery,
                    validateManager = true,
                )
            },
        ).apply {
            assistantManagementOverride = fakeApi
            defaultManagerIdOverride = { "m-a" }
        }
        coordinator.refresh(expectedHubGen = 100L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.launcherList)

        // 1. R27-P1-1 (a): Launcher-list 403 commits IMMEDIATELY while sibling roles is suspended; cancelling that
        // refresh via a subsequent 503 refresh MUST NOT resurrect stale launcherList or allow apply/confirm!
        val suspendedRolesGate = CompletableDeferred<ModelRolesView>()
        fakeApi.rolesGate = suspendedRolesGate
        fakeApi.failMainLauncherListWith = HubFailure(HubError.Server, "launchers 403", status = 403)
        coordinator.refresh(expectedHubGen = 100L)
        testScheduler.runCurrent()
        // Even BEFORE roles finishes (refresh still suspended), launcherList is IMMEDIATELY evicted!
        assertNull(state.value.assistantModels.launcherList)
        assertNull(state.value.assistantModels.selectedLauncherModels)
        assertNull(state.value.assistantModels.pendingSwitch)
        // Cancel the suspended refresh with a follow-up refresh that returns 503 for launchers!
        fakeApi.rolesGate = null
        fakeApi.failMainLauncherListWith = HubFailure(HubError.Server, "launchers 503", status = 503)
        coordinator.refresh(expectedHubGen = 100L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.launcherList)
        // applyModelPick MUST reject with Conflict on null launcher catalog!
        val picksBefore = fakeApi.setModelPickManagers.size
        coordinator.applyModelPick("claude", "claude-sonnet-4-6", "high", expectedHubGen = 100L)
        advanceUntilIdle()
        assertEquals(picksBefore, fakeApi.setModelPickManagers.size)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        fakeApi.failMainLauncherListWith = null

        // 2. R27-P1-1 (b): Already-running conversationSwitchState AND retryable submitConversationSwitch failure
        // MUST NOT publish or restore pendingSwitch after a launcher-list 403 cleared launcherList!
        coordinator.refresh(expectedHubGen = 100L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.launcherList)
        val switchStateGate = CompletableDeferred<ConversationSwitchState>()
        fakeApi.switchStateGate = switchStateGate
        coordinator.applyModelPick("codex", "gpt-5.4", "high", expectedHubGen = 100L)
        testScheduler.runCurrent()
        // While conversationSwitchState is suspended, a refresh hits launcher 403!
        fakeApi.failMainLauncherListWith = HubFailure(HubError.Server, "launchers 403 mid-switch-state", status = 403)
        coordinator.refresh(expectedHubGen = 100L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.launcherList)
        switchStateGate.complete(ConversationSwitchState(enabled = true, epoch = 5L, supervisionRequired = true))
        advanceUntilIdle()
        assertNull(state.value.assistantModels.pendingSwitch)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)

        // Now test retryable submitConversationSwitch timeout after launcher 403!
        fakeApi.failMainLauncherListWith = null
        coordinator.refresh(expectedHubGen = 100L)
        advanceUntilIdle()
        coordinator.applyModelPick("codex", "gpt-5.4", "high", expectedHubGen = 100L)
        advanceUntilIdle()
        val pendingOp = state.value.assistantModels.pendingSwitch?.request?.operationId
        assertNotNull(pendingOp)
        val submitGate = CompletableDeferred<Unit>()
        fakeApi.submitSwitchGate = submitGate
        fakeApi.failNextSwitchWith = HubFailure(HubError.Timeout, "switch timeout", retryable = true)
        coordinator.confirmPendingSwitch(expectedHubGen = 100L, expectedOperationId = pendingOp)
        testScheduler.runCurrent()
        // While submitConversationSwitch is suspended, launcher 403 clears launcherList & pendingSwitch!
        fakeApi.failMainLauncherListWith = HubFailure(HubError.Server, "launchers 403 mid-submit", status = 403)
        coordinator.refresh(expectedHubGen = 100L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.launcherList)
        assertNull(state.value.assistantModels.pendingSwitch)
        // Completing submitGate with retryable timeout MUST NOT restore pendingSwitch!
        submitGate.complete(Unit)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.pendingSwitch)
        fakeApi.failMainLauncherListWith = null

        // 3. R27-P2-2 + Coverage Item #6: Genuine competing clear retries through REAL SpatialHubRuntime!
        // Clear #1 fails -> Refresh #1 retries Clear #1 (paused on sessionsGates) -> Clear #2 runs and ALSO fails ->
        // Refresh #1's older reconcile returns GENUINE Superseded -> Clear #2's pending marker MUST SURVIVE!
        coordinator.refresh(expectedHubGen = 100L)
        advanceUntilIdle()
        failSessionsWith = HubFailure(HubError.Server, "clear #1 reconcile 503", status = 503)
        coordinator.clearModelPick(expectedHubGen = 100L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Refresh #1 starts retrying Clear #1 and suspends on retry1Gate inside real SpatialHubRuntime!
        val retry1Gate = CompletableDeferred<List<Session>>()
        sessionsGates.addLast(retry1Gate)
        failSessionsWith = null
        coordinator.refresh(expectedHubGen = 100L)
        testScheduler.runCurrent()
        assertTrue(sessionsGates.isEmpty())
        // While Refresh #1's retry is paused, Clear #2 runs and its own reconcile FAILS with 503!
        val clear2Gate = CompletableDeferred<List<Session>>()
        sessionsGates.addLast(clear2Gate)
        coordinator.clearModelPick(expectedHubGen = 100L)
        testScheduler.runCurrent()
        assertTrue(sessionsGates.isEmpty())
        clear2Gate.completeExceptionally(HubFailure(HubError.Server, "clear #2 reconcile 503", status = 503))
        testScheduler.runCurrent()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Now Refresh #1's OLDER retry completes -> real SpatialHubRuntime returns GENUINE Superseded (reconcileSeq moved)!
        // Clear #2's pending marker MUST NOT be erased!
        retry1Gate.complete(listOf(sessA.copy(modelPick = null)))
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Now Refresh #2 cleanly retries Clear #2 and succeeds (Applied) -> clears pending marker!
        coordinator.refresh(expectedHubGen = 100L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)

        // Genuine competing Superseded when a NEWER FULL SNAPSHOT (not Clear #2) supersedes Refresh's clear retry
        // DOES clear clearReconcilePending!
        state.value = state.value.copy(sessions = listOf(sessA.copy(modelPick = pickA)))
        failSessionsWith = HubFailure(HubError.Server, "clear #3 reconcile 503", status = 503)
        coordinator.clearModelPick(expectedHubGen = 100L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        val retry3Gate = CompletableDeferred<List<Session>>()
        sessionsGates.addLast(retry3Gate)
        failSessionsWith = null
        coordinator.refresh(expectedHubGen = 100L)
        testScheduler.runCurrent()
        // A newer authoritative full sessions snapshot commits on real runtime while retry3Gate is suspended!
        synchronized(lock) {
            val fullFetchSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            runtime.recordFullSessionsSnapshotCommittedLocked(fullFetchSeq)
        }
        retry3Gate.complete(listOf(sessA.copy(modelPick = null)))
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)

        // 4. R27-P2-7 + Coverage Item #7: Model catalog pill labels & collapsed setup summary preserve canonical IDs!
        val routedSnap1 = AgentModel(id = "openrouter/claude-sonnet-4-6-20260101", name = "Claude Sonnet 4.6")
        val directSnap2 = AgentModel(id = "claude-sonnet-4-6-20260201", name = "Claude Sonnet 4.6")
        val sameLabelModel = AgentModel(id = "gpt-5.4", name = "gpt-5.4")
        val pill1 = SpatialAssistantModelsModel.formatCatalogModelPillLabel(routedSnap1)
        val pill2 = SpatialAssistantModelsModel.formatCatalogModelPillLabel(directSnap2)
        val pill3 = SpatialAssistantModelsModel.formatCatalogModelPillLabel(sameLabelModel)
        assertTrue(pill1.contains("openrouter/claude-sonnet-4-6-20260101"))
        assertTrue(pill2.contains("claude-sonnet-4-6-20260201"))
        assertTrue(pill1 != pill2)
        assertEquals("gpt-5.4", pill3)

        val longModel256A = "provider-model-${"x".repeat(225)}-variant-alpha01"
        val longModel256B = "provider-model-${"x".repeat(225)}-variant-bravo02"
        val (_, summaryModelA) = SpatialAssistantModelsModel.formatCollapsedSetupLabels(
            rawProvider = "Claude Code",
            rawModel = longModel256A,
            defaultProviderLabel = "Default",
            defaultModelLabel = "Launcher default",
        )
        val (_, summaryModelB) = SpatialAssistantModelsModel.formatCollapsedSetupLabels(
            rawProvider = "Claude Code",
            rawModel = longModel256B,
            defaultProviderLabel = "Default",
            defaultModelLabel = "Launcher default",
        )
        assertEquals(longModel256A, summaryModelA)
        assertEquals(longModel256B, summaryModelB)
        assertTrue(summaryModelA != summaryModelB)
    }

    @Test
    fun coordinator_round28AuditRegressions() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val lock = Any()
        val runtime = persona.spacepro.state.SpatialHubRuntime(hubStorageLock = lock)
        val fakeApi = FakeModelsAssistantManagement()
        val pickA = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high")
        val sessA = Session(
            machineId = "mac-1",
            sessionId = "s-r28-a",
            title = "R28 A",
            assistant = true,
            manager = "m-r28-a",
            modelPick = pickA,
        )
        val sessB = Session(
            machineId = "mac-2",
            sessionId = "s-r28-b",
            title = "R28 B",
            assistant = true,
            manager = "m-r28-a",
            modelPick = pickA,
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.test",
                    hubId = "hub-r28",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    AssistantReadinessFeature,
                ),
                machines = listOf(
                    persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = "m-r28-a"),
                    persona.core.contracts.Machine(id = "mac-2", name = "Mac 2", online = true, manager = "m-r28-a"),
                ),
                sessions = listOf(sessA, sessB),
                mainAssistantSessionId = "s-r28-a",
                selectedAssistantSessionKey = sessA.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 101L),
            ),
        )
        val sharedDiscovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        val sessionsGates = ArrayDeque<CompletableDeferred<List<Session>>>()
        var failSessionsWith: Throwable? = null
        var sessionsCalls = 0
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                sessionsCalls++
                sessionsGates.removeFirstOrNull()?.let { return it.await() }
                failSessionsWith?.let { throw it }
                return state.value.sessions
            }
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.lifecycleGen = 101L
            runtime.activeChatTransport = fakeChat
        }
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { 101L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            idGenerator = { "op-r28-fixed" },
            defaultManagerDiscovery = sharedDiscovery,
            sessionModelPickEventSeqLocked = { k -> runtime.sessionModelPickEventSeqLocked(k) },
            seedSessionModelPickLocked = { s -> runtime.seedObservedSessionModelPickLocked(s) },
            recordCommittedSessionModelPickLocked = { k, m, p, eff, ep ->
                runtime.recordCommittedSessionModelPickLocked(k, m, p, eff, ep)
            },
            markLocalModelPickMutationLocked = { k -> runtime.markLocalModelPickMutationLocked(k) },
            reconcileAuthoritativeSession = { gen, k, mgr, eff, ep ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = k,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = ep,
                    defaultManagerDiscovery = sharedDiscovery,
                    validateManager = true,
                )
            },
        ).apply {
            assistantManagementOverride = fakeApi
            defaultManagerIdOverride = { "m-r28-a" }
        }
        coordinator.refresh(expectedHubGen = 101L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.lastGood)
        assertNotNull(state.value.assistantModels.selectedLauncherModels)

        // 1. R28-P1-2: lastGood 403/Unsupported evicts immediately while sibling roles is suspended, stays evicted across
        // cancelled refresh + 503, direct restoreLastGoodModel 403 evicts lastGood, AND concurrent lastGood 403 fences restore!
        val rolesHold1 = CompletableDeferred<ModelRolesView>()
        fakeApi.rolesGate = rolesHold1
        fakeApi.failLastGoodWith = HubFailure(HubError.Server, "lastGood 403", status = 403)
        coordinator.refresh(expectedHubGen = 101L)
        testScheduler.runCurrent()
        assertNull(state.value.assistantModels.lastGood)
        // Cancel suspended refresh with a follow-up 503 on lastGood -> lastGood MUST remain null and restore blocked!
        fakeApi.rolesGate = null
        fakeApi.failLastGoodWith = HubFailure(HubError.Server, "lastGood 503", status = 503)
        coordinator.refresh(expectedHubGen = 101L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.lastGood)
        val restoresBefore = fakeApi.restoreLastGoodCalls
        coordinator.restoreLastGoodModel(expectedHubGen = 101L)
        advanceUntilIdle()
        assertEquals(restoresBefore, fakeApi.restoreLastGoodCalls)

        // Direct restoreLastGoodModel 403 evicts lastGood immediately!
        fakeApi.failLastGoodWith = null
        coordinator.refresh(expectedHubGen = 101L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.lastGood)
        fakeApi.failRestoreLastGoodWith = HubFailure(HubError.Server, "restore 403", status = 403)
        coordinator.restoreLastGoodModel(expectedHubGen = 101L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.lastGood)
        assertEquals(SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.feedbackErrorKind)
        fakeApi.failRestoreLastGoodWith = null

        // Concurrent lastGood 403 during suspended restoreLastGoodModel fences delayed restore result!
        coordinator.refresh(expectedHubGen = 101L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.lastGood)
        val delayedRestoreGate = CompletableDeferred<LastGoodRestore?>()
        fakeApi.restoreLastGoodGate = delayedRestoreGate
        coordinator.restoreLastGoodModel(expectedHubGen = 101L)
        testScheduler.runCurrent()
        fakeApi.failLastGoodWith = HubFailure(HubError.Server, "lastGood 403 mid-restore", status = 403)
        coordinator.refresh(expectedHubGen = 101L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.lastGood)
        delayedRestoreGate.complete(
            LastGoodRestore(
                ok = true,
                modelPick = ModelPick(launcher = "claude", model = "stale-restored"),
                lastGood = LastGoodSpec(spec = ExecutionSpec(runtime = "claude", channel = "default", model = "stale-restored"), launcher = "claude", machine = "mac-1", at = "2026-12-20T22:00:00Z"),
            ),
        )
        advanceUntilIdle()
        assertNull(state.value.assistantModels.lastGood)
        assertEquals("claude-opus-4-6", state.value.sessions.first { it.key == sessA.key }.modelPick?.model)
        fakeApi.failLastGoodWith = null

        // 2. R28-P1-3: Direct launcherModels 403/Unsupported evicts selectedLauncherModels and blocks applyModelPick;
        // after launcher-list 403, refresh() does NOT invoke fallback launcherModels()!
        coordinator.refresh(expectedHubGen = 101L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.selectedLauncherModels)
        fakeApi.failLauncherModelsWith = HubFailure(HubError.Server, "models 403", status = 403)
        coordinator.selectLauncher("claude", refresh = true, expectedHubGen = 101L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.selectedLauncherModels)
        assertEquals(SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.feedbackErrorKind)
        val picksBeforeForb = fakeApi.setModelPickManagers.size
        coordinator.applyModelPick("claude", "claude-opus-4-6", "high", expectedHubGen = 101L)
        advanceUntilIdle()
        assertEquals(picksBeforeForb, fakeApi.setModelPickManagers.size)
        assertEquals(SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.feedbackErrorKind)

        // Same for 404/Unsupported on launcherModels!
        fakeApi.failLauncherModelsWith = HubFailure(HubError.Server, "models 404", status = 404)
        coordinator.selectLauncher("claude", refresh = true, expectedHubGen = 101L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.selectedLauncherModels)
        assertEquals(SpatialAssistantModelsErrorKind.NotSupported, state.value.assistantModels.feedbackErrorKind)
        coordinator.applyModelPick("claude", "claude-opus-4-6", "high", expectedHubGen = 101L)
        advanceUntilIdle()
        assertEquals(picksBeforeForb, fakeApi.setModelPickManagers.size)
        assertEquals(SpatialAssistantModelsErrorKind.NotSupported, state.value.assistantModels.feedbackErrorKind)
        fakeApi.failLauncherModelsWith = null

        // After launcher-list 403, refresh() MUST NOT call fallback api.launcherModels()!
        coordinator.refresh(expectedHubGen = 101L)
        advanceUntilIdle()
        val modelCallsBeforeListForb = fakeApi.launcherModelsCalls.size
        fakeApi.failMainLauncherListWith = HubFailure(HubError.Server, "launchers 403", status = 403)
        coordinator.refresh(expectedHubGen = 101L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.launcherList)
        assertNull(state.value.assistantModels.selectedLauncherModels)
        assertEquals(modelCallsBeforeListForb, fakeApi.launcherModelsCalls.size)
        fakeApi.failMainLauncherListWith = null

        // 3. R28-P2-1: Fresh Loaded launcher list removing a launcher OR revoking supervisionPolicy removes
        // retryablePendingSwitches too so syncScope() on reopen does NOT republish the disallowed pendingSwitch!
        coordinator.refresh(expectedHubGen = 101L)
        advanceUntilIdle()
        // (a) Supervision policy revoked on non-native launcher "gemini"
        coordinator.applyModelPick("gemini", "gemini-2.5-pro", "high", expectedHubGen = 101L)
        advanceUntilIdle()
        val opGemini = state.value.assistantModels.pendingSwitch?.request?.operationId
        assertNotNull(opGemini)
        fakeApi.failNextSwitchWith = HubFailure(HubError.Timeout, "timeout", retryable = true)
        coordinator.confirmPendingSwitch(expectedHubGen = 101L, expectedOperationId = opGemini)
        advanceUntilIdle()
        fakeApi.geminiSupervisionPolicy = false
        coordinator.refresh(expectedHubGen = 101L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.pendingSwitch)
        coordinator.syncScope(expectedHubGen = 101L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.pendingSwitch)
        fakeApi.geminiSupervisionPolicy = true

        // (b) Launcher "codex" removed from fresh Loaded launcher list
        coordinator.refresh(expectedHubGen = 101L)
        advanceUntilIdle()
        coordinator.applyModelPick("codex", "gpt-5.4", "high", expectedHubGen = 101L)
        advanceUntilIdle()
        val opR28 = state.value.assistantModels.pendingSwitch?.request?.operationId
        assertNotNull(opR28)
        fakeApi.failNextSwitchWith = HubFailure(HubError.Timeout, "timeout", retryable = true)
        coordinator.confirmPendingSwitch(expectedHubGen = 101L, expectedOperationId = opR28)
        advanceUntilIdle()
        fakeApi.onlyClaudeLauncher = true
        coordinator.refresh(expectedHubGen = 101L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.pendingSwitch)
        coordinator.syncScope(expectedHubGen = 101L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.pendingSwitch)
        fakeApi.onlyClaudeLauncher = false

        // 4. R28-P2-2: Launcher denial 403 on Machine B (mac-2) under the SAME manager MUST NOT erase Machine A's
        // (mac-1) saved retryable pendingSwitch operationId!
        coordinator.refresh(expectedHubGen = 101L)
        advanceUntilIdle()
        coordinator.applyModelPick("codex", "gpt-5.4", "high", expectedHubGen = 101L)
        advanceUntilIdle()
        val opMac1 = state.value.assistantModels.pendingSwitch?.request?.operationId
        assertNotNull(opMac1)
        fakeApi.failNextSwitchWith = HubFailure(HubError.Timeout, "mac1 timeout", retryable = true)
        coordinator.confirmPendingSwitch(expectedHubGen = 101L, expectedOperationId = opMac1)
        advanceUntilIdle()
        // Navigate to Machine B (mac-2) under the SAME manager where mac-2 gets launcher-list 403!
        fakeApi.failLaunchersForMachine["mac-2"] = HubFailure(HubError.Server, "mac-2 launchers 403", status = 403)
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        coordinator.syncScope(expectedHubGen = 101L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.launcherList)
        // Return to Machine A (mac-1) -> mac-1's recoverable pendingSwitch MUST STILL be restored with opMac1!
        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        coordinator.syncScope(expectedHubGen = 101L)
        advanceUntilIdle()
        assertEquals(opMac1, state.value.assistantModels.pendingSwitch?.request?.operationId)
        fakeApi.failLaunchersForMachine.clear()
        coordinator.cancelPendingSwitch(expectedHubGen = 101L)

        // 5. R28-P2-3 + Coverage Note #1 (reverse competing-clear scheduling order through REAL SpatialHubRuntime):
        // (a) Clear #1 fails -> Clear #2 starts & suspends -> refresh() runs while Clear #2 is in flight -> refresh()
        // MUST NOT start a duplicate competing reconcile, and Clear #2 completing with 503 preserves clearReconcilePending!
        failSessionsWith = HubFailure(HubError.Server, "clear #1 503", status = 503)
        coordinator.clearModelPick(expectedHubGen = 101L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        val clear2Gate = CompletableDeferred<List<Session>>()
        sessionsGates.addLast(clear2Gate)
        failSessionsWith = null
        coordinator.clearModelPick(expectedHubGen = 101L)
        testScheduler.runCurrent()
        val sessionsCallsDuringClear2 = sessionsCalls
        coordinator.refresh(expectedHubGen = 101L)
        testScheduler.runCurrent()
        // Refresh MUST NOT launch a duplicate sessions() reconcile while Clear #2 is actively reconciling!
        assertEquals(sessionsCallsDuringClear2, sessionsCalls)
        assertTrue(state.value.assistantModels.clearReconcilePending)
        clear2Gate.completeExceptionally(HubFailure(HubError.Server, "clear #2 503", status = 503))
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // (b) Even directly on real SpatialHubRuntime: reconcile #1 suspended -> competing reconcile #2 fails with 503 ->
        // reconcile #1 finishes -> returns Failed (NOT Superseded!), whereas if #2 APPLIES, #1 returns Superseded!
        val r1Gate = CompletableDeferred<List<Session>>()
        val r2Gate = CompletableDeferred<List<Session>>()
        sessionsGates.addLast(r1Gate)
        sessionsGates.addLast(r2Gate)
        val r1Job = async(kotlinx.coroutines.Dispatchers.Unconfined) {
            runtime.reconcileAuthoritativeSessionRow(
                hubGen = 101L,
                sessionKey = sessA.key,
                state = state,
                expectedManager = "m-r28-a",
                expectedEffectiveManager = "m-r28-a",
                defaultManagerDiscovery = sharedDiscovery,
                validateManager = true,
            )
        }
        val r2Job = async(kotlinx.coroutines.Dispatchers.Unconfined) {
            runtime.reconcileAuthoritativeSessionRow(
                hubGen = 101L,
                sessionKey = sessA.key,
                state = state,
                expectedManager = "m-r28-a",
                expectedEffectiveManager = "m-r28-a",
                defaultManagerDiscovery = sharedDiscovery,
                validateManager = true,
            )
        }
        r2Gate.completeExceptionally(HubFailure(HubError.Server, "competing 503", status = 503))
        assertEquals(persona.spacepro.state.SessionReconcileOutcome.Failed, r2Job.await())
        r1Gate.complete(listOf(sessA.copy(modelPick = null), sessB))
        assertEquals(persona.spacepro.state.SessionReconcileOutcome.Failed, r1Job.await())
        // Now verify competing reconcile #2 APPLIES -> earlier #1 returns Superseded!
        val r3Gate = CompletableDeferred<List<Session>>()
        val r4Gate = CompletableDeferred<List<Session>>()
        sessionsGates.addLast(r3Gate)
        sessionsGates.addLast(r4Gate)
        val r3Job = async(kotlinx.coroutines.Dispatchers.Unconfined) {
            runtime.reconcileAuthoritativeSessionRow(
                hubGen = 101L,
                sessionKey = sessA.key,
                state = state,
                expectedManager = "m-r28-a",
                expectedEffectiveManager = "m-r28-a",
                defaultManagerDiscovery = sharedDiscovery,
                validateManager = true,
            )
        }
        val r4Job = async(kotlinx.coroutines.Dispatchers.Unconfined) {
            runtime.reconcileAuthoritativeSessionRow(
                hubGen = 101L,
                sessionKey = sessA.key,
                state = state,
                expectedManager = "m-r28-a",
                expectedEffectiveManager = "m-r28-a",
                defaultManagerDiscovery = sharedDiscovery,
                validateManager = true,
            )
        }
        r4Gate.complete(listOf(sessA.copy(modelPick = null), sessB))
        assertEquals(persona.spacepro.state.SessionReconcileOutcome.Applied, r4Job.await())
        r3Gate.complete(listOf(sessA.copy(modelPick = pickA), sessB))
        assertEquals(persona.spacepro.state.SessionReconcileOutcome.Superseded, r3Job.await())
        // Clean up pending clear via refresh
        coordinator.refresh(expectedHubGen = 101L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)

        // 6. R28-P2-8: Direct dismissReadiness 403 and 404/Unsupported evict cached readiness and mark capability flags!
        assertNotNull(state.value.assistantModels.readiness)
        fakeApi.failDismissReadinessWith = HubFailure(HubError.Server, "dismiss 403", status = 403)
        coordinator.setReadinessDismissed(true, expectedHubGen = 101L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.readiness)
        assertTrue(state.value.assistantModels.readinessForbidden)
        assertTrue(state.value.assistantModels.readinessSupported)
        assertEquals(SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.feedbackErrorKind)
        fakeApi.failDismissReadinessWith = null

        coordinator.refresh(expectedHubGen = 101L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.readiness)
        fakeApi.failDismissReadinessWith = HubFailure(HubError.Server, "dismiss 404", status = 404)
        coordinator.setReadinessDismissed(true, expectedHubGen = 101L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.readiness)
        assertFalse(state.value.assistantModels.readinessForbidden)
        assertFalse(state.value.assistantModels.readinessSupported)
        assertEquals(SpatialAssistantModelsErrorKind.ReadinessUnavailable, state.value.assistantModels.feedbackErrorKind)
        fakeApi.failDismissReadinessWith = null

        // 7. R28-P2-9: Main-vs-secondary conversation role identity triggers syncScope reload via opposite endpoint
        // and rejects stale mutations with Conflict when mainAssistantSessionId changes while selectedSessionKey stays same!
        coordinator.refresh(expectedHubGen = 101L)
        advanceUntilIdle()
        assertEquals(true, state.value.assistantModels.loadedIsMainSession)
        val sideCallsBeforeFlip = fakeApi.sideLauncherListCalls
        // Reassign mainAssistantSessionId away from sessA while keeping selectedAssistantSessionKey == sessA.key!
        state.value = state.value.copy(mainAssistantSessionId = "s-r28-b")
        // Stale mutation BEFORE syncScope reloads MUST fail with Conflict!
        val picksBeforeRoleFlip = fakeApi.setModelPickManagers.size
        coordinator.applyModelPick("claude", "claude-opus-4-6", "high", expectedHubGen = 101L)
        advanceUntilIdle()
        assertEquals(picksBeforeRoleFlip, fakeApi.setModelPickManagers.size)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        // syncScope detects loadedIsMainSession (true) != isMainNow (false) -> reloads via assistantLauncherList!
        coordinator.syncScope(expectedHubGen = 101L)
        advanceUntilIdle()
        assertEquals(false, state.value.assistantModels.loadedIsMainSession)
        assertTrue(fakeApi.sideLauncherListCalls > sideCallsBeforeFlip)

        // 8. R28-P2-11 + R28 Coverage Note #4: Complete end-to-end role binding & readiness launcher label assertions
        // with EXACT 200-byte ASCII effort/launcher values sharing the first 180 characters and full-string equality!
        val longEffortA = "effort-${"e".repeat(173)}-alpha-0000000000001"
        val longEffortB = "effort-${"e".repeat(173)}-bravo-0000000000002"
        assertEquals(200, longEffortA.toByteArray(Charsets.UTF_8).size)
        assertEquals(200, longEffortB.toByteArray(Charsets.UTF_8).size)
        assertEquals(longEffortA.take(180), longEffortB.take(180))
        val roleSumA = SpatialAssistantModelsModel.formatRoleBindingSummary(
            role = ModelRole(tier = ModelProfileTier(launcher = "claude", model = "claude-opus-4-6", effort = longEffortA)),
            isSystem = false,
            formatInheritResolved = { "Inherits ($it)" },
            inheritBadge = "Inherits main",
        )
        val roleSumB = SpatialAssistantModelsModel.formatRoleBindingSummary(
            role = ModelRole(tier = ModelProfileTier(launcher = "claude", model = "claude-opus-4-6", effort = longEffortB)),
            isSystem = false,
            formatInheritResolved = { "Inherits ($it)" },
            inheritBadge = "Inherits main",
        )
        val roleInheritA = SpatialAssistantModelsModel.formatRoleBindingSummary(
            role = ModelRole(
                builtIn = true,
                inherit = true,
                resolved = persona.core.contracts.api.ResolvedBinding(
                    provider = "claude",
                    model = "claude-opus-4-6",
                    effort = longEffortA,
                ),
            ),
            isSystem = true,
            formatInheritResolved = { "Inherits ($it)" },
            inheritBadge = "Inherits main",
        )
        val roleInheritB = SpatialAssistantModelsModel.formatRoleBindingSummary(
            role = ModelRole(
                builtIn = true,
                inherit = true,
                resolved = persona.core.contracts.api.ResolvedBinding(
                    provider = "claude",
                    model = "claude-opus-4-6",
                    effort = longEffortB,
                ),
            ),
            isSystem = true,
            formatInheritResolved = { "Inherits ($it)" },
            inheritBadge = "Inherits main",
        )
        val roleInheritUnresolved = SpatialAssistantModelsModel.formatRoleBindingSummary(
            role = ModelRole(builtIn = true, inherit = true),
            isSystem = true,
            formatInheritResolved = { "Inherits ($it)" },
            inheritBadge = "Inherits main",
        )
        assertEquals("claude · claude-opus-4-6 · $longEffortA", roleSumA)
        assertEquals("claude · claude-opus-4-6 · $longEffortB", roleSumB)
        assertTrue(roleSumA != roleSumB)
        assertEquals("Inherits (claude · claude-opus-4-6 · $longEffortA)", roleInheritA)
        assertEquals("Inherits (claude · claude-opus-4-6 · $longEffortB)", roleInheritB)
        assertTrue(roleInheritA != roleInheritB)
        assertEquals("Inherits main", roleInheritUnresolved)

        val longLauncherA = "launcher-${"l".repeat(171)}-one-000000000000001"
        val longLauncherB = "launcher-${"l".repeat(171)}-two-000000000000002"
        assertEquals(200, longLauncherA.toByteArray(Charsets.UTF_8).size)
        assertEquals(200, longLauncherB.toByteArray(Charsets.UTF_8).size)
        assertEquals(longLauncherA.take(180), longLauncherB.take(180))
        val readyA = SpatialAssistantModelsModel.formatReadinessLauncher(longLauncherA)
        val readyB = SpatialAssistantModelsModel.formatReadinessLauncher(longLauncherB)
        assertEquals(longLauncherA, readyA)
        assertEquals(longLauncherB, readyB)
        assertTrue(readyA != readyB)
    }

    @Test
    fun coordinator_round29AuditRegressions() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val lock = Any()
        val runtime = persona.spacepro.state.SpatialHubRuntime(hubStorageLock = lock)
        val fakeApi = FakeModelsAssistantManagement()
        val pickA = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high")
        val sessA = Session(
            machineId = "mac-1",
            sessionId = "s-r29-a",
            title = "R29 A",
            assistant = true,
            manager = "m-r29-a",
            modelPick = pickA,
        )
        val sessB = Session(
            machineId = "mac-1",
            sessionId = "s-r29-b",
            title = "R29 B",
            assistant = true,
            manager = "m-r29-a",
            modelPick = pickA,
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.test",
                    hubId = "hub-r29",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    AssistantReadinessFeature,
                ),
                machines = listOf(
                    persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = "m-r29-a"),
                ),
                sessions = listOf(sessA, sessB),
                mainAssistantSessionId = "s-r29-a",
                selectedAssistantSessionKey = sessA.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 102L),
            ),
        )
        val sharedDiscovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        val sessionsGates = ArrayDeque<CompletableDeferred<List<Session>>>()
        var failSessionsWith: Throwable? = null
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                sessionsGates.removeFirstOrNull()?.let { return it.await() }
                failSessionsWith?.let { throw it }
                return state.value.sessions
            }
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.lifecycleGen = 102L
            runtime.activeChatTransport = fakeChat
        }
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { 102L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            idGenerator = { "op-r29-fixed" },
            defaultManagerDiscovery = sharedDiscovery,
            sessionModelPickEventSeqLocked = { k -> runtime.sessionModelPickEventSeqLocked(k) },
            seedSessionModelPickLocked = { s -> runtime.seedObservedSessionModelPickLocked(s) },
            recordCommittedSessionModelPickLocked = { k, m, p, eff, ep ->
                runtime.recordCommittedSessionModelPickLocked(k, m, p, eff, ep)
            },
            markLocalModelPickMutationLocked = { k -> runtime.markLocalModelPickMutationLocked(k) },
            reconcileAuthoritativeSession = { gen, k, mgr, eff, ep ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = k,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = ep,
                    defaultManagerDiscovery = sharedDiscovery,
                    validateManager = true,
                )
            },
        ).apply {
            assistantManagementOverride = fakeApi
            defaultManagerIdOverride = { "m-r29-a" }
        }
        coordinator.refresh(expectedHubGen = 102L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.lastGood)

        // 1. R29-P1-2: Overlapping refresh that read previous Last Good while restore was pending MUST NOT
        // resurrect Last Good after direct restoreLastGoodModel returned 403!
        val restore403Gate = CompletableDeferred<LastGoodRestore?>()
        val rolesHoldForRestore = CompletableDeferred<ModelRolesView>()
        fakeApi.restoreLastGoodGate = restore403Gate
        coordinator.restoreLastGoodModel(expectedHubGen = 102L)
        testScheduler.runCurrent()
        fakeApi.rolesGate = rolesHoldForRestore
        coordinator.refresh(expectedHubGen = 102L)
        testScheduler.runCurrent()
        // Restore fails with 403 and evicts lastGood!
        restore403Gate.completeExceptionally(HubFailure(HubError.Server, "restore 403", status = 403))
        testScheduler.runCurrent()
        assertNull(state.value.assistantModels.lastGood)
        // Stalled refresh finishes -> MUST NOT resurrect lastGood!
        rolesHoldForRestore.complete(fakeApi.rolesView)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.lastGood)

        // 2. R29-P1-3 & R29-P2-11: Production HttpAssistantManagement normalizes launcherModels() 404 to null!
        // Returning null on BOTH refresh() and selectLauncher() MUST mark NotSupported, expose selectedLauncherModelsError,
        // and block applyModelPick!
        fakeApi.returnNullLauncherModels = true
        coordinator.refresh(expectedHubGen = 102L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.selectedLauncherModels)
        assertEquals(SpatialAssistantModelsErrorKind.NotSupported, state.value.assistantModels.selectedLauncherModelsError)
        val picksBeforeNull404 = fakeApi.setModelPickManagers.size
        coordinator.applyModelPick("claude", "claude-opus-4-6", "high", expectedHubGen = 102L)
        advanceUntilIdle()
        assertEquals(picksBeforeNull404, fakeApi.setModelPickManagers.size)
        assertEquals(SpatialAssistantModelsErrorKind.NotSupported, state.value.assistantModels.feedbackErrorKind)

        // Direct selectLauncher returning null also enforces NotSupported & clears selectedLauncherModels!
        fakeApi.returnNullLauncherModels = false
        coordinator.refresh(expectedHubGen = 102L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.selectedLauncherModels)
        assertNull(state.value.assistantModels.selectedLauncherModelsError)
        fakeApi.returnNullLauncherModels = true
        coordinator.selectLauncher("claude", refresh = true, expectedHubGen = 102L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.selectedLauncherModels)
        assertEquals(SpatialAssistantModelsErrorKind.NotSupported, state.value.assistantModels.selectedLauncherModelsError)
        assertEquals(SpatialAssistantModelsErrorKind.NotSupported, state.value.assistantModels.feedbackErrorKind)
        coordinator.applyModelPick("claude", "claude-opus-4-6", "high", expectedHubGen = 102L)
        advanceUntilIdle()
        assertEquals(picksBeforeNull404, fakeApi.setModelPickManagers.size)
        fakeApi.returnNullLauncherModels = false

        // 3. R29-P1-4: Earlier full-refresh launcherModels success MUST NOT erase a newer direct selectLauncher 403!
        coordinator.refresh(expectedHubGen = 102L)
        advanceUntilIdle()
        val olderFullRefreshModelsGate = CompletableDeferred<LauncherModels?>()
        fakeApi.deferredLauncherModels["claude"] = olderFullRefreshModelsGate
        coordinator.refresh(expectedHubGen = 102L)
        testScheduler.runCurrent()
        // While older full refresh's catalog GET is suspended, direct selectLauncher("claude") runs and gets 403!
        fakeApi.failLauncherModelsWith = HubFailure(HubError.Server, "newer direct 403", status = 403)
        coordinator.selectLauncher("claude", refresh = true, expectedHubGen = 102L)
        testScheduler.runCurrent()
        assertNull(state.value.assistantModels.selectedLauncherModels)
        assertEquals(SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.selectedLauncherModelsError)
        fakeApi.failLauncherModelsWith = null
        // Older full-refresh catalog GET completes with Loaded models -> MUST NOT clear Forbidden restriction!
        olderFullRefreshModelsGate.complete(
            LauncherModels(agent = "claude", models = listOf(AgentModel(id = "claude-opus-4-6", isDefault = true))),
        )
        advanceUntilIdle()
        assertNull(state.value.assistantModels.selectedLauncherModels)
        assertEquals(SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.selectedLauncherModelsError)
        val picksBeforeOlderWin = fakeApi.setModelPickManagers.size
        coordinator.applyModelPick("claude", "claude-opus-4-6", "high", expectedHubGen = 102L)
        advanceUntilIdle()
        assertEquals(picksBeforeOlderWin, fakeApi.setModelPickManagers.size)
        assertEquals(SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.feedbackErrorKind)

        // 4. R29-P2-1: Delayed restoreLastGoodModel for A fenced by A's intervening 403 MUST NOT clear B's newly loaded lastGood!
        coordinator.refresh(expectedHubGen = 102L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.lastGood)
        val delayedRestoreAGate = CompletableDeferred<LastGoodRestore?>()
        fakeApi.restoreLastGoodGate = delayedRestoreAGate
        coordinator.restoreLastGoodModel(expectedHubGen = 102L)
        testScheduler.runCurrent()
        // Intervening lastGood 403 on A
        fakeApi.failLastGoodWith = HubFailure(HubError.Server, "A lastGood 403", status = 403)
        coordinator.refresh(expectedHubGen = 102L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.lastGood)
        fakeApi.failLastGoodWith = null
        // Switch to B and load B's valid lastGood!
        state.value = state.value.copy(selectedAssistantSessionKey = sessB.key)
        coordinator.syncScope(expectedHubGen = 102L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.lastGood)
        // Delayed A restore completes -> MUST NOT clear B's lastGood!
        delayedRestoreAGate.complete(
            LastGoodRestore(
                ok = true,
                modelPick = ModelPick(launcher = "claude", model = "stale-a"),
                lastGood = LastGoodSpec(spec = ExecutionSpec(runtime = "claude", channel = "default", model = "stale-a"), launcher = "claude", machine = "mac-1", at = "2026-12-20T22:00:00Z"),
            ),
        )
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.lastGood)

        // 5. R29-P2-2: Plain restoreLastGoodModel returning null (404) evicts stale lastGood card and reports NoLastGood!
        val nullRestoreGate = CompletableDeferred<LastGoodRestore?>()
        fakeApi.restoreLastGoodGate = nullRestoreGate
        coordinator.restoreLastGoodModel(expectedHubGen = 102L)
        testScheduler.runCurrent()
        nullRestoreGate.complete(null)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.lastGood)
        assertEquals(SpatialAssistantModelsErrorKind.NoLastGood, state.value.assistantModels.feedbackErrorKind)

        // 6. R29-P2-3: Immediate launcher-list 403 clears selectedLauncherName & blocks syncScope/selectLauncher dispatch
        // while sibling roles is still suspended!
        state.value = state.value.copy(selectedAssistantSessionKey = sessA.key)
        coordinator.syncScope(expectedHubGen = 102L)
        advanceUntilIdle()
        val rolesHoldLauncher403 = CompletableDeferred<ModelRolesView>()
        fakeApi.rolesGate = rolesHoldLauncher403
        fakeApi.failMainLauncherListWith = HubFailure(HubError.Server, "launchers 403", status = 403)
        coordinator.refresh(expectedHubGen = 102L)
        testScheduler.runCurrent()
        assertNull(state.value.assistantModels.launcherList)
        assertNull(state.value.assistantModels.selectedLauncherName)
        val modelCallsAfterList403 = fakeApi.launcherModelsCalls.size
        coordinator.selectLauncher("claude", refresh = false, expectedHubGen = 102L)
        testScheduler.runCurrent()
        assertEquals(modelCallsAfterList403, fakeApi.launcherModelsCalls.size)
        rolesHoldLauncher403.complete(fakeApi.rolesView)
        advanceUntilIdle()
        fakeApi.failMainLauncherListWith = null

        // 7. R29-P2-4: Late switch timeout completing AFTER launcherModels("codex") 403 MUST NOT recreate pendingSwitch!
        coordinator.refresh(expectedHubGen = 102L)
        advanceUntilIdle()
        coordinator.applyModelPick("codex", "gpt-5.4", "high", expectedHubGen = 102L)
        advanceUntilIdle()
        val opCodex = state.value.assistantModels.pendingSwitch?.request?.operationId
        assertNotNull(opCodex)
        val switchTimeoutGate = CompletableDeferred<Unit>()
        fakeApi.submitSwitchGate = switchTimeoutGate
        fakeApi.failNextSwitchWith = HubFailure(HubError.Timeout, "codex timeout", retryable = true)
        coordinator.confirmPendingSwitch(expectedHubGen = 102L, expectedOperationId = opCodex)
        testScheduler.runCurrent()
        // While submitConversationSwitch is suspended, codex catalog returns 403!
        fakeApi.failLauncherModelsWith = HubFailure(HubError.Server, "codex models 403", status = 403)
        coordinator.selectLauncher("codex", refresh = true, expectedHubGen = 102L)
        testScheduler.runCurrent()
        assertNull(state.value.assistantModels.pendingSwitch)
        fakeApi.failLauncherModelsWith = null
        // Late timeout completes -> MUST NOT recreate pendingSwitch or retry!
        switchTimeoutGate.complete(Unit)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.pendingSwitch)
        coordinator.syncScope(expectedHubGen = 102L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.pendingSwitch)

        // 8. R29-P2-5 + Coverage Note #1 (successful-clear / late-refresh):
        // Refresh starts while clear is actively reconciling (activeClearInFlight=true); clear SUCCEEDS before refresh
        // finishes -> refresh commit MUST recompute in-flight status and NOT restore clearReconcilePending=true!
        coordinator.refresh(expectedHubGen = 102L)
        advanceUntilIdle()
        val clearOkGate = CompletableDeferred<List<Session>>()
        sessionsGates.addLast(clearOkGate)
        coordinator.clearModelPick(expectedHubGen = 102L)
        testScheduler.runCurrent()
        val lateRefreshRolesGate = CompletableDeferred<ModelRolesView>()
        fakeApi.rolesGate = lateRefreshRolesGate
        coordinator.refresh(expectedHubGen = 102L)
        testScheduler.runCurrent()
        // Clear succeeds BEFORE refresh finishes!
        clearOkGate.complete(listOf(sessA.copy(modelPick = null), sessB))
        testScheduler.runCurrent()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        // Late refresh finishes -> clearReconcilePending MUST STAY FALSE!
        lateRefreshRolesGate.complete(fakeApi.rolesView)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)

        // 9. R29-P2-10: Secondary conversation's retryable switch (supervisionRequired=false, isMainSession=false)
        // MUST be invalidated if the conversation is promoted to mainAssistantSessionId!
        fakeApi.geminiSupervisionPolicy = false
        fakeApi.switchStateSupervisionRequired = false
        state.value = state.value.copy(
            sessions = listOf(sessA, sessB),
            mainAssistantSessionId = "s-r29-a",
            selectedAssistantSessionKey = sessB.key,
        )
        coordinator.syncScope(expectedHubGen = 102L)
        advanceUntilIdle()
        assertEquals(false, state.value.assistantModels.loadedIsMainSession)
        coordinator.applyModelPick("gemini", "gemini-2.5-pro", "high", expectedHubGen = 102L)
        advanceUntilIdle()
        val opSecondary = state.value.assistantModels.pendingSwitch?.request?.operationId
        assertNotNull(opSecondary)
        assertEquals(false, state.value.assistantModels.pendingSwitch?.isMainSession)
        fakeApi.failNextSwitchWith = HubFailure(HubError.Timeout, "sec timeout", retryable = true)
        coordinator.confirmPendingSwitch(expectedHubGen = 102L, expectedOperationId = opSecondary)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.pendingSwitch)
        // Promote sessB to mainAssistantSessionId -> stale retryable switch MUST NOT survive!
        state.value = state.value.copy(mainAssistantSessionId = "s-r29-b")
        coordinator.syncScope(expectedHubGen = 102L)
        advanceUntilIdle()
        assertEquals(true, state.value.assistantModels.loadedIsMainSession)
        assertNull(state.value.assistantModels.pendingSwitch)
        fakeApi.geminiSupervisionPolicy = true
        fakeApi.switchStateSupervisionRequired = true

        // 10. R29-P2-15: Launcher selector & switch confirmation preserve full 200-byte titles AND canonical launcher names!
        val title200A = "CustomLauncher-${"t".repeat(165)}-alpha-0000000000001"
        val title200B = "CustomLauncher-${"t".repeat(165)}-bravo-0000000000002"
        assertEquals(200, title200A.toByteArray(Charsets.UTF_8).size)
        assertEquals(200, title200B.toByteArray(Charsets.UTF_8).size)
        assertEquals(title200A.take(180), title200B.take(180))
        val lA = AgentLauncher(name = "eng-a", displayName = title200A, agentType = "custom", assistant = true, source = "custom")
        val lB = AgentLauncher(name = "eng-b", displayName = title200B, agentType = "custom", assistant = true, source = "custom")
        val selA = SpatialAssistantModelsModel.formatLauncherSelectorLabel(lA)
        val selB = SpatialAssistantModelsModel.formatLauncherSelectorLabel(lB)
        assertEquals("$title200A · eng-a", selA)
        assertEquals("$title200B · eng-b", selB)
        assertTrue(selA != selB)

        // Duplicate display title ("Shared Name") with distinct canonical launcher names!
        val dupSwitchA = persona.spacepro.state.SpatialPendingSwitch(
            sessionKey = sessA.key,
            targetPick = ModelPick(launcher = "claude-prod", model = "claude-opus-4-6", effort = "high"),
            targetLauncherTitle = "Shared Agent",
            switchState = ConversationSwitchState(enabled = true, epoch = 1L),
            request = ConversationSwitchRequest(
                operationId = "op-1",
                expectedEpoch = 1L,
                sourceMachineId = "m1",
                machineId = "m1",
                launcher = "claude-prod",
            ),
        )
        val dupSwitchB = dupSwitchA.copy(
            targetPick = ModelPick(launcher = "codex-prod", model = "claude-opus-4-6", effort = "high"),
            request = ConversationSwitchRequest(
                operationId = "op-2",
                expectedEpoch = 1L,
                sourceMachineId = "m1",
                machineId = "m1",
                launcher = "codex-prod",
            ),
        )
        val targetA = SpatialAssistantModelsModel.formatPendingSwitchTarget(dupSwitchA)
        val targetB = SpatialAssistantModelsModel.formatPendingSwitchTarget(dupSwitchB)
        assertEquals("Shared Agent · claude-prod · claude-opus-4-6 · high", targetA)
        assertEquals("Shared Agent · codex-prod · claude-opus-4-6 · high", targetB)
        assertTrue(targetA != targetB)
    }

    @Test
    fun coordinator_round30AuditRegressions() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val fakeApi = FakeModelsAssistantManagement()
        val sessMain = Session(
            machineId = "m1",
            sessionId = "s-r30-main",
            title = "Main Chat",
            assistant = true,
            manager = "mgr-r30",
            launcher = "claude",
            modelPick = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high"),
        )
        val sessSide = Session(
            machineId = "m1",
            sessionId = "s-r30-side",
            title = "Side Chat",
            assistant = true,
            manager = "mgr-r30",
            launcher = "claude",
            modelPick = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high"),
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r30", persona.core.contracts.api.ConnectionState.Online),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    AssistantReadinessFeature,
                ),
                machines = listOf(persona.core.contracts.Machine(id = "m1", name = "Mac", online = true, manager = "mgr-r30")),
                sessions = listOf(sessMain, sessSide),
                mainAssistantSessionId = "s-r30-main",
                selectedAssistantSessionKey = sessMain.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 103L),
            ),
        )
        val runtime = persona.spacepro.state.SpatialHubRuntime()
        val lock = runtime.hubStorageLock
        val sharedDiscovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        synchronized(lock) {
            runtime.lifecycleGen = 103L
        }
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { 103L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            idGenerator = { "op-r30-fixed" },
            defaultManagerDiscovery = sharedDiscovery,
            sessionModelPickEventSeqLocked = { k -> runtime.sessionModelPickEventSeqLocked(k) },
            seedSessionModelPickLocked = { s -> runtime.seedObservedSessionModelPickLocked(s) },
            recordCommittedSessionModelPickLocked = { k, m, p, eff, ep ->
                runtime.recordCommittedSessionModelPickLocked(k, m, p, eff, ep)
            },
            markLocalModelPickMutationLocked = { k -> runtime.markLocalModelPickMutationLocked(k) },
            reconcileAuthoritativeSession = { gen, key, mgr, effMgr, epoch ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = effMgr,
                    expectedDefaultEpoch = epoch,
                    defaultManagerDiscovery = sharedDiscovery,
                    validateManager = true,
                )
            },
        ).apply {
            assistantManagementOverride = fakeApi
        }

        // 1. R30-P2-4: Empty valid launcher list MUST return selectedLauncherName=null and dispatch ZERO launcherModels()!
        fakeApi.emptyLaunchers = true
        val callsBeforeEmpty = fakeApi.launcherModelsCalls.size
        coordinator.refresh(expectedHubGen = 103L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.selectedLauncherName)
        assertEquals(callsBeforeEmpty, fakeApi.launcherModelsCalls.size)
        fakeApi.emptyLaunchers = false
        coordinator.refresh(expectedHubGen = 103L)
        advanceUntilIdle()
        assertEquals("claude", state.value.assistantModels.selectedLauncherName)
        assertNotNull(state.value.assistantModels.selectedLauncherModels)

        // 2. R30-P2-5 (a): Same-launcher selection overlaps full refresh; direct lookup fails transiently while refresh
        // gets 403 -> preserveMovedLauncher MUST NOT keep stale models / null error!
        val refLaunchGate = CompletableDeferred<Unit>()
        fakeApi.mainLauncherListGate = refLaunchGate
        coordinator.refresh(expectedHubGen = 103L)
        testScheduler.runCurrent()
        // While refresh is awaiting launchers, direct selectLauncher("claude") fails transiently (advances modelsLoadSeq!)
        fakeApi.failLauncherModelsFor = "claude"
        coordinator.selectLauncher("claude", refresh = true, expectedHubGen = 103L)
        advanceUntilIdle()
        fakeApi.failLauncherModelsFor = null
        // Refresh now finishes launchers and gets 403 on claude launcherModels -> MUST evict models & surface Forbidden!
        fakeApi.failLauncherModelsWith = HubFailure(HubError.Server, "claude 403", status = 403)
        refLaunchGate.complete(Unit)
        advanceUntilIdle()
        assertEquals("claude", state.value.assistantModels.selectedLauncherName)
        assertNull(state.value.assistantModels.selectedLauncherModels)
        assertEquals(SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.selectedLauncherModelsError)

        // 3. R30-P2-5 (b): Restoring Last Good onto an unrestricted launcher ("codex") MUST NOT carry "claude"'s Forbidden error!
        fakeApi.failLauncherModelsWith = null
        val restoreCodexGate = CompletableDeferred<LastGoodRestore?>()
        fakeApi.restoreLastGoodGate = restoreCodexGate
        val holdCodexModels = CompletableDeferred<LauncherModels?>()
        fakeApi.deferredLauncherModels["codex"] = holdCodexModels
        coordinator.restoreLastGoodModel(expectedHubGen = 103L)
        testScheduler.runCurrent()
        restoreCodexGate.complete(
            LastGoodRestore(
                ok = true,
                modelPick = ModelPick(launcher = "codex", model = "gpt-5.4", effort = "high"),
                lastGood = LastGoodSpec(
                    spec = ExecutionSpec(runtime = "codex", channel = "default", model = "gpt-5.4", effort = "high"),
                    launcher = "codex",
                    machine = "m1",
                    at = "2026-12-21T10:00:00Z",
                ),
            ),
        )
        testScheduler.runCurrent()
        assertEquals("codex", state.value.assistantModels.selectedLauncherName)
        assertNull(state.value.assistantModels.selectedLauncherModelsError)
        holdCodexModels.complete(LauncherModels(agent = "codex", models = listOf(AgentModel(id = "gpt-5.4", name = "GPT-5.4"))))
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.selectedLauncherModels)
        assertNull(state.value.assistantModels.selectedLauncherModelsError)

        // 4. R30-P2-7: Stalled refresh completing AFTER restoreLastGoodModel returned NoLastGood MUST preserve
        // the newer mutation feedback!
        val stallRefreshGate = CompletableDeferred<Unit>()
        fakeApi.mainLauncherListGate = stallRefreshGate
        coordinator.refresh(expectedHubGen = 103L)
        testScheduler.runCurrent()
        val nullRestoreGate = CompletableDeferred<LastGoodRestore?>()
        fakeApi.restoreLastGoodGate = nullRestoreGate
        coordinator.restoreLastGoodModel(expectedHubGen = 103L)
        testScheduler.runCurrent()
        nullRestoreGate.complete(null)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.NoLastGood, state.value.assistantModels.feedbackErrorKind)
        stallRefreshGate.complete(Unit)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.lastGood)
        assertEquals(SpatialAssistantModelsErrorKind.NoLastGood, state.value.assistantModels.feedbackErrorKind)

        // 5. R30-P2-6: Secondary conversation promoted to main while conversationSwitchState() is suspended + main-role
        // refresh completes first -> old secondary preparation MUST NOT publish pendingSwitch!
        state.value = state.value.copy(selectedAssistantSessionKey = sessSide.key)
        coordinator.syncScope(expectedHubGen = 103L)
        advanceUntilIdle()
        assertEquals(false, state.value.assistantModels.loadedIsMainSession)
        val switchStateGate = CompletableDeferred<ConversationSwitchState>()
        fakeApi.switchStateGate = switchStateGate
        coordinator.applyModelPick("codex", "gpt-5.4", "high", expectedHubGen = 103L)
        testScheduler.runCurrent()
        // Promote sessSide to main AND complete main-role refresh BEFORE switchStateGate resolves!
        state.value = state.value.copy(mainAssistantSessionId = "s-r30-side")
        coordinator.syncScope(expectedHubGen = 103L)
        advanceUntilIdle()
        assertEquals(true, state.value.assistantModels.loadedIsMainSession)
        switchStateGate.complete(ConversationSwitchState(enabled = true, epoch = 2L, supervisionRequired = false))
        advanceUntilIdle()
        assertNull(state.value.assistantModels.pendingSwitch)

        // 6. R30-P2-9: Suspended clear reconcile fails AFTER a newer full snapshot committed -> returns Superseded!
        val failSessionsGate = CompletableDeferred<List<Session>>()
        synchronized(lock) {
            runtime.activeChatTransport = object : persona.core.contracts.api.ChatTransport {
                override suspend fun machines() = state.value.machines
                override suspend fun sessions(): List<Session> = failSessionsGate.await()
                override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                    persona.core.contracts.ItemsResponse()
                override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
                override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
                override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
                override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
            }
        }
        val recDeferred = async(kotlinx.coroutines.Dispatchers.Unconfined) {
            runtime.reconcileAuthoritativeSessionRow(
                hubGen = 103L,
                sessionKey = sessSide.key,
                state = state,
                expectedManager = "mgr-r30",
                expectedEffectiveManager = "mgr-r30",
                validateManager = true,
            )
        }
        // Newer full snapshot commits while reconcile GET is suspended!
        synchronized(lock) {
            val newerSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            runtime.recordFullSessionsSnapshotCommittedLocked(newerSeq)
        }
        failSessionsGate.completeExceptionally(HubFailure(HubError.Timeout, "stale clear get timed out"))
        assertEquals(persona.spacepro.state.SessionReconcileOutcome.Superseded, recDeferred.await())

        // 7. R30-P2-11: Case-distinct canonical launcher names MUST NOT be suppressed by case-insensitive comparison!
        val casedLauncher = AgentLauncher(name = "custom-eng", displayName = "Custom-Eng", agentType = "custom", assistant = true, source = "custom")
        assertEquals("Custom-Eng · custom-eng", SpatialAssistantModelsModel.formatLauncherSelectorLabel(casedLauncher))
        val casedSwitch = persona.spacepro.state.SpatialPendingSwitch(
            sessionKey = sessMain.key,
            targetPick = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high"),
            targetLauncherTitle = "Claude",
            switchState = ConversationSwitchState(enabled = true, epoch = 1L),
            request = ConversationSwitchRequest(
                operationId = "op-case",
                expectedEpoch = 1L,
                sourceMachineId = "m1",
                machineId = "m1",
                launcher = "claude",
            ),
        )
        assertEquals("Claude · claude · claude-opus-4-6 · high", SpatialAssistantModelsModel.formatPendingSwitchTarget(casedSwitch))
    }

    @Test
    fun coordinator_round31AuditRegressions() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val lock = Any()
        val runtime = persona.spacepro.state.SpatialHubRuntime(hubStorageLock = lock)
        val fakeApi = FakeModelsAssistantManagement()
        val pickOld = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high")
        val pickNew = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium")
        val sessDef = Session(
            machineId = "mac-1",
            sessionId = "s-r31-def",
            title = "R31 Default",
            assistant = true,
            manager = null,
            launcher = "claude",
            model = "claude-opus-4-6",
            effort = "high",
            modelPick = pickOld,
        )
        val sessSearchStub = Session(
            machineId = "mac-1",
            sessionId = "s-r31-search",
            title = "R31 Search",
            assistant = true,
            manager = "mgr-a",
            modelPick = pickOld,
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.test",
                    hubId = "hub-r31-m",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    AssistantReadinessFeature,
                ),
                machines = listOf(
                    persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = "mgr-a"),
                ),
                sessions = listOf(sessDef, sessSearchStub),
                mainAssistantSessionId = "s-r31-def",
                selectedAssistantSessionKey = sessDef.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 104L),
            ),
        )
        val sharedDiscovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        val sessionsGates = ArrayDeque<CompletableDeferred<List<Session>>>()
        var failSessionsWith: Throwable? = null
        var nextSessionsSnapshot: List<Session>? = null
        var sessionsCalls = 0
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                sessionsCalls++
                sessionsGates.removeFirstOrNull()?.let { return it.await() }
                failSessionsWith?.let { throw it }
                return nextSessionsSnapshot ?: state.value.sessions
            }
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.lifecycleGen = 104L
            runtime.activeChatTransport = fakeChat
        }
        var defaultMgrGate: CompletableDeferred<String?>? = null
        var defaultMgrFailWith: Throwable? = null
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { 104L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            idGenerator = { "op-r31-fixed" },
            defaultManagerDiscovery = sharedDiscovery,
            sessionModelPickEventSeqLocked = { k -> runtime.sessionModelPickEventSeqLocked(k) },
            seedSessionModelPickLocked = { s -> runtime.seedObservedSessionModelPickLocked(s) },
            recordCommittedSessionModelPickLocked = { k, m, p, eff, ep ->
                runtime.recordCommittedSessionModelPickLocked(k, m, p, eff, ep)
            },
            markLocalModelPickMutationLocked = { k -> runtime.markLocalModelPickMutationLocked(k) },
            reconcileAuthoritativeSession = { gen, k, mgr, eff, ep ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = k,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = ep,
                    defaultManagerDiscovery = sharedDiscovery,
                    validateManager = true,
                )
            },
        ).apply {
            assistantManagementOverride = fakeApi
            defaultManagerIdOverride = {
                val gate = defaultMgrGate
                if (gate != null) {
                    defaultMgrGate = null
                    gate.await()
                } else {
                    defaultMgrFailWith?.let { throw it }
                    "mgr-a"
                }
            }
        }
        coordinator.refresh(expectedHubGen = 104L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.loaded)
        assertEquals("mgr-a", state.value.assistantModels.loadedPinnedManager)

        // 1. R31-P2-6: Same-manager epoch rotation followed by failed launcher-list request MUST NOT dispatch
        // api.launcherModels() using the previous-epoch catalog!
        coordinator.onManagersRosterInvalidated(104L)
        val modelCallsBeforeRotFail = fakeApi.launcherModelsCalls.size
        fakeApi.failMainLauncherListWith = HubFailure(HubError.Server, "launchers 503", status = 503)
        coordinator.refresh(expectedHubGen = 104L)
        advanceUntilIdle()
        assertEquals(modelCallsBeforeRotFail, fakeApi.launcherModelsCalls.size)
        assertNull(state.value.assistantModels.launcherList)
        fakeApi.failMainLauncherListWith = null
        coordinator.refresh(expectedHubGen = 104L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.launcherList)

        // 2. R31-P2-7: Restricted launcher reselected during refresh -> direct lookup times out -> refresh clears
        // restriction -> MUST adopt refreshed selectedLauncherModels and clear selectedLauncherModelsError!
        fakeApi.failLauncherModelsWith = HubFailure(HubError.Server, "claude 403", status = 403)
        coordinator.selectLauncher("claude", refresh = true, expectedHubGen = 104L)
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.selectedLauncherModelsError)
        assertNull(state.value.assistantModels.selectedLauncherModels)
        fakeApi.failLauncherModelsWith = null
        val refreshModelsGate = CompletableDeferred<LauncherModels?>()
        fakeApi.deferredLauncherModels["claude"] = refreshModelsGate
        coordinator.refresh(expectedHubGen = 104L)
        testScheduler.runCurrent()
        // While refresh's claude models GET is in flight, user reselects "claude" and direct lookup times out!
        fakeApi.failLauncherModelsFor = "claude"
        coordinator.selectLauncher("claude", refresh = true, expectedHubGen = 104L)
        testScheduler.runCurrent()
        fakeApi.failLauncherModelsFor = null
        // Refresh's claude models GET succeeds -> MUST adopt models and clear Forbidden error!
        refreshModelsGate.complete(
            LauncherModels(agent = "claude", models = listOf(AgentModel(id = "claude-opus-4-6", isDefault = true))),
        )
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.selectedLauncherModels)
        assertNull(state.value.assistantModels.selectedLauncherModelsError)

        // 3. R31-P2-8 / R32-P2-6 / R32-Gap2: selectLauncher("codex") started while refresh's launcher-list GET is
        // in flight (BEFORE capturedModelsSeq is sampled!) whose target is removed from refreshed catalog MUST be
        // cancelled AND even a delayed null (404) response MUST NEVER clear fallback "claude"'s models or set NotSupported!
        fakeApi.nonCancellableSectionGates = true
        val holdListForPreSeq = CompletableDeferred<Unit>()
        fakeApi.mainLauncherListGate = holdListForPreSeq
        fakeApi.onlyClaudeLauncher = true
        coordinator.refresh(expectedHubGen = 104L)
        testScheduler.runCurrent()
        // Now select "codex" BEFORE refresh samples capturedModelsSeq (while mainLauncherListGate is held)!
        val codexNullGate = CompletableDeferred<LauncherModels?>()
        fakeApi.deferredLauncherModels["codex"] = codexNullGate
        coordinator.selectLauncher("codex", refresh = false, expectedHubGen = 104L)
        testScheduler.runCurrent()
        // Release refresh's launcher list (only "claude" remains) -> refresh falls back to "claude" & cancels "codex"!
        holdListForPreSeq.complete(Unit)
        advanceUntilIdle()
        assertEquals("claude", state.value.assistantModels.selectedLauncherName)
        assertEquals("claude", state.value.assistantModels.selectedLauncherModels?.agent)
        assertNull(state.value.assistantModels.selectedLauncherModelsError)
        // Late non-cancellable null (HTTP 404) from removed "codex" MUST NOT corrupt fallback "claude"!
        codexNullGate.complete(null)
        advanceUntilIdle()
        fakeApi.nonCancellableSectionGates = false
        assertEquals("claude", state.value.assistantModels.selectedLauncherName)
        assertEquals("claude", state.value.assistantModels.selectedLauncherModels?.agent)
        assertNull(state.value.assistantModels.selectedLauncherModelsError)
        fakeApi.onlyClaudeLauncher = false
        coordinator.refresh(expectedHubGen = 104L)
        advanceUntilIdle()

        // 4. R31-P2-9: Delayed default-manager discovery failure (finishRefreshError) MUST NOT overwrite a newer
        // restoreLastGoodModel Forbidden/NoLastGood notice!
        val delayedDiscoveryGate = CompletableDeferred<String?>()
        defaultMgrGate = delayedDiscoveryGate
        coordinator.refresh(expectedHubGen = 104L)
        testScheduler.runCurrent()
        fakeApi.failRestoreLastGoodWith = HubFailure(HubError.Server, "restore 403", status = 403)
        coordinator.restoreLastGoodModel(expectedHubGen = 104L)
        testScheduler.runCurrent()
        assertEquals(SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.feedbackErrorKind)
        fakeApi.failRestoreLastGoodWith = null
        delayedDiscoveryGate.completeExceptionally(HubFailure(HubError.Timeout, "managers discovery timeout", retryable = true))
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.feedbackErrorKind)

        // 5. R31-P2-10: Successful default-manager model pick completing after same-owner rediscovery rotated epoch
        // triggers authoritative session reconciliation under the newly verified owner epoch!
        coordinator.refresh(expectedHubGen = 104L)
        advanceUntilIdle()
        val pickGate = CompletableDeferred<Unit>()
        fakeApi.setModelPickGate = pickGate
        coordinator.applyModelPick("claude", "claude-sonnet-4-6", "medium", expectedHubGen = 104L)
        testScheduler.runCurrent()
        // Same-owner rediscovery rotates default manager epoch while setModelPick is in flight!
        coordinator.onManagersRosterInvalidated(104L)
        coordinator.refresh(expectedHubGen = 104L)
        advanceUntilIdle()
        // Server now has pickNew on sessDef
        val updatedSessDef = sessDef.copy(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium", modelPick = pickNew)
        nextSessionsSnapshot = listOf(updatedSessDef, sessSearchStub)
        val sessionsBeforeRotPick = sessionsCalls
        pickGate.complete(Unit)
        advanceUntilIdle()
        assertTrue(sessionsCalls > sessionsBeforeRotPick)
        assertEquals(pickNew, state.value.sessions.first { it.key == sessDef.key }.modelPick)
        nextSessionsSnapshot = null

        // 6. R31-P2-11: Successful role save, deletion, and readiness dismissal after same-owner rediscovery rotated
        // epoch mark section stale and trigger current-owner refresh!
        val roleSaveGate = CompletableDeferred<ModelRoleSave>()
        fakeApi.saveRoleGate = roleSaveGate
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(
                id = "review",
                launcher = "claude",
                model = "claude-opus-4-6",
                effort = "high",
            ),
            expectedHubGen = 104L,
        )
        testScheduler.runCurrent()
        coordinator.onManagersRosterInvalidated(104L)
        coordinator.refresh(expectedHubGen = 104L)
        advanceUntilIdle()
        val updatedRolesAfterSave = fakeApi.rolesView.copy(
            revision = fakeApi.rolesView.revision + 1L,
            roles = fakeApi.rolesView.roles + ("review" to ModelRole(tier = ModelProfileTier(launcher = "claude", model = "claude-opus-4-6"), roleKind = "worker")),
        )
        fakeApi.rolesView = updatedRolesAfterSave
        roleSaveGate.complete(ModelRoleSave.Saved(updatedRolesAfterSave))
        advanceUntilIdle()
        assertTrue("review" in state.value.assistantModels.rolesView?.roles.orEmpty())

        val dismissGate = CompletableDeferred<Unit>()
        fakeApi.dismissReadinessGate = dismissGate
        coordinator.setReadinessDismissed(true, expectedHubGen = 104L)
        testScheduler.runCurrent()
        coordinator.onManagersRosterInvalidated(104L)
        coordinator.refresh(expectedHubGen = 104L)
        advanceUntilIdle()
        val listCallsBeforeDismiss = fakeApi.mainLauncherListCalls
        dismissGate.complete(Unit)
        advanceUntilIdle()
        assertTrue(fakeApi.mainLauncherListCalls > listCallsBeforeDismiss)

        // 7. R31-P2-12 / R32-P2-10 / R32-P2-11 / R32-Gap3: Reconciling a search-preserved session updates
        // searchOpenedSessions atomically AND preserves requestedModel + launcher/model/effort across both older
        // full-snapshot overlays AND subsequent direct pick/pin updates!
        synchronized(lock) {
            runtime.searchOpenedSessions[sessSearchStub.key] = sessSearchStub
        }
        val olderFullStartSeq = synchronized(lock) { runtime.nextFullSessionsSnapshotStartSeqLocked() }
        val startPickSeqs = synchronized(lock) { runtime.snapshotLocalCommittedPickSeqsLocked() }
        val reconciledRow = sessSearchStub.copy(
            launcher = "codex",
            model = "gpt-5.4",
            requestedModel = "gpt-5.4-high",
            effort = "low",
            modelPick = ModelPick(launcher = "codex", model = "gpt-5.4", effort = "low"),
        )
        nextSessionsSnapshot = listOf(updatedSessDef, reconciledRow)
        val recOutcome = runtime.reconcileAuthoritativeSessionRow(
            hubGen = 104L,
            sessionKey = sessSearchStub.key,
            state = state,
            expectedManager = "mgr-a",
            expectedEffectiveManager = "mgr-a",
            defaultManagerDiscovery = sharedDiscovery,
            validateManager = true,
        )
        assertEquals(persona.spacepro.state.SessionReconcileOutcome.Applied, recOutcome)
        // Subsequent direct pin update for same owner & WS baseline MUST preserve reconciled requestedModel/launcher/model/effort!
        val pinnedPick = reconciledRow.modelPick!!.copy(pinned = true)
        synchronized(lock) {
            runtime.recordCommittedSessionModelPickLocked(
                key = sessSearchStub.key,
                manager = "mgr-a",
                pick = pinnedPick,
                effectiveManager = "mgr-a",
                defaultOwnerEpoch = 0L,
            )
        }
        // Older full snapshot arrives with stale launcher/model/requestedModel/effort/modelPick -> overlay MUST preserve ALL 5 fields!
        val staleRowFromOlderFull = sessSearchStub.copy(
            launcher = "claude",
            model = "claude-opus-4-6",
            requestedModel = "claude-opus-4-6",
            effort = "high",
            modelPick = pickOld,
        )
        val overlaid = synchronized(lock) {
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(staleRowFromOlderFull),
                startLocalPickSeqs = startPickSeqs,
                fullSnapshotStartSeq = olderFullStartSeq,
            )
        }.single()
        assertEquals("codex", overlaid.launcher)
        assertEquals("gpt-5.4", overlaid.model)
        assertEquals("gpt-5.4-high", overlaid.requestedModel)
        assertEquals("low", overlaid.effort)
        assertEquals(pinnedPick, overlaid.modelPick)
        // Full snapshot OMITTING sessSearchStub reinserts from REAL searchOpenedSessions -> MUST keep reconciled row (NOT stale stub)!
        val mergedOmitted = synchronized(lock) {
            runtime.mergePreservedSearchSessionsLocked(
                authoritativeIncoming = listOf(updatedSessDef),
            )
        }
        val preservedAfterOmit = mergedOmitted.first { it.key == sessSearchStub.key }
        assertEquals("codex", preservedAfterOmit.launcher)
        assertEquals("gpt-5.4-high", preservedAfterOmit.requestedModel)
        assertEquals(pinnedPick, preservedAfterOmit.modelPick)

        // 8. R31-P2-13 / R32-Gap3: Newer full snapshot covering ONLY listed sessions (omitting unlisted search-preserved stub
        // sessSearchStub, which is preserved via mergePreservedSearchSessionsLocked) MUST NOT mark failed reconcile Superseded!
        val searchFailGate = CompletableDeferred<List<Session>>()
        sessionsGates.addLast(searchFailGate)
        val searchRecJob = async(kotlinx.coroutines.Dispatchers.Unconfined) {
            runtime.reconcileAuthoritativeSessionRow(
                hubGen = 104L,
                sessionKey = sessSearchStub.key,
                state = state,
                expectedManager = "mgr-a",
                expectedEffectiveManager = "mgr-a",
                defaultManagerDiscovery = sharedDiscovery,
                validateManager = true,
            )
        }
        synchronized(lock) {
            val newerFullSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val incomingListed = listOf(updatedSessDef)
            runtime.recordFullSessionsSnapshotCommittedLocked(newerFullSeq, coveredKeys = incomingListed.mapTo(HashSet()) { it.key })
            val merged = runtime.mergePreservedSearchSessionsLocked(incomingListed)
            assertTrue(merged.any { it.key == sessSearchStub.key })
        }
        searchFailGate.completeExceptionally(HubFailure(HubError.Server, "search stub reconcile 503", status = 503))
        assertEquals(persona.spacepro.state.SessionReconcileOutcome.Failed, searchRecJob.await())
    }

    @Test
    fun coordinator_round32AuditRegressions() = runTest {
        val lock = Any()
        val pickOld = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high")
        val sessDef = Session(
            sessionId = "s-r32-def",
            machineId = "mac-1",
            title = "R32 Default",
            assistant = true,
            launcher = "claude",
            model = "claude-opus-4-6",
            effort = "high",
            modelPick = pickOld,
            manager = null,
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.test",
                    hubId = "hub-r32-models",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, AssistantReadinessFeature),
                machines = listOf(persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = "mgr-a")),
                sessions = listOf(sessDef),
                mainAssistantSessionId = "s-r32-def",
                selectedAssistantSessionKey = sessDef.key,
            ),
        )
        val fakeApi = FakeModelsAssistantManagement()
        val sharedDiscovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        var reconcileOutcomeNext = persona.spacepro.state.SessionReconcileOutcome.Applied
        val reconcileCalls = mutableListOf<Triple<SessionKey, String?, Long>>()
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = this,
            currentGenLocked = { 105L },
            activeScopeLocked = { this },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = sharedDiscovery,
            reconcileAuthoritativeSession = { _, key, _, eff, epoch ->
                reconcileCalls += Triple(key, eff, epoch)
                reconcileOutcomeNext
            },
        ).apply {
            assistantManagementOverride = fakeApi
            defaultManagerIdOverride = { "mgr-a" }
        }
        coordinator.refresh(expectedHubGen = 105L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.loaded)

        // 1. R32-P2-3: Non-cancellable older refresh's Roles & Readiness 403 completing AFTER a newer refresh
        // committed accessible roles & readiness MUST NOT wipe newer roles or readiness!
        fakeApi.nonCancellableSectionGates = true
        val olderRolesGate = CompletableDeferred<ModelRolesView>()
        val olderReadinessGate = CompletableDeferred<AssistantReadiness>()
        fakeApi.rolesGate = olderRolesGate
        fakeApi.readinessGate = olderReadinessGate
        coordinator.refresh(expectedHubGen = 105L)
        testScheduler.runCurrent()
        // Newer refresh cancels older refresh and commits accessible roles & readiness!
        coordinator.refresh(expectedHubGen = 105L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.rolesView)
        assertNotNull(state.value.assistantModels.readiness)
        olderRolesGate.completeExceptionally(HubFailure(HubError.Server, "stale roles 403", status = 403))
        olderReadinessGate.completeExceptionally(HubFailure(HubError.Server, "stale readiness 403", status = 403))
        advanceUntilIdle()
        fakeApi.nonCancellableSectionGates = false
        assertNotNull(state.value.assistantModels.rolesView)
        assertFalse(state.value.assistantModels.rolesForbidden)
        assertNotNull(state.value.assistantModels.readiness)
        assertFalse(state.value.assistantModels.readinessForbidden)

        // 2. R32-P2-7: Default-manager model pick finishing while ownership is invalidated queues deferred
        // reconciliation and executes it once ownership is re-verified in refresh()!
        val pickGate = CompletableDeferred<Unit>()
        fakeApi.setModelPickGate = pickGate
        coordinator.applyModelPick("claude", "claude-sonnet-4-6", "medium", expectedHubGen = 105L)
        testScheduler.runCurrent()
        // Ownership invalidated BEFORE pick completes!
        coordinator.onManagersRosterInvalidated(105L)
        val reconcilesBeforeInvalid = reconcileCalls.size
        pickGate.complete(Unit)
        advanceUntilIdle()
        assertEquals(reconcilesBeforeInvalid, reconcileCalls.size)
        // Re-verify ownership via refresh -> MUST drain deferred reconciliation for sessDef under new epoch!
        coordinator.refresh(expectedHubGen = 105L)
        advanceUntilIdle()
        assertTrue(reconcileCalls.size > reconcilesBeforeInvalid)
        assertEquals(sessDef.key, reconcileCalls.last().first)

        // 3. R32-P2-8: Rotated clearModelPick whose new-epoch background reconciliation fails MUST record retry
        // state (clearReconcilePending=true & error feedback) under the verified epoch!
        val clearGate = CompletableDeferred<Unit>()
        fakeApi.clearModelPickGate = clearGate
        coordinator.clearModelPick(expectedHubGen = 105L)
        testScheduler.runCurrent()
        // Same-owner rediscovery rotates default epoch while DELETE /model is in flight!
        coordinator.onManagersRosterInvalidated(105L)
        coordinator.refresh(expectedHubGen = 105L)
        advanceUntilIdle()
        reconcileOutcomeNext = persona.spacepro.state.SessionReconcileOutcome.Failed
        clearGate.complete(Unit)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        assertEquals(SpatialAssistantModelsErrorKind.Failed, state.value.assistantModels.feedbackErrorKind)
        // Subsequent refresh reconciling cleanly clears clearReconcilePending!
        reconcileOutcomeNext = persona.spacepro.state.SessionReconcileOutcome.Applied
        coordinator.refresh(expectedHubGen = 105L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)

        // 4. R32-P2-9: Role conflict reconciliation returning 403 after same-owner epoch rotation MUST evict
        // displayed same-concrete-owner rolesView and set rolesForbidden=true!
        val saveConflictGate = CompletableDeferred<ModelRoleSave>()
        val conflictReloadRolesGate = CompletableDeferred<ModelRolesView>()
        fakeApi.saveRoleGate = saveConflictGate
        coordinator.saveModelRole(
            existingId = null,
            draft = SpatialModelRoleDraft(
                id = "triage",
                launcher = "claude",
                model = "claude-opus-4-6",
                effort = "high",
            ),
            expectedHubGen = 105L,
        )
        testScheduler.runCurrent()
        // Rotate same-owner epoch while saveModelRole is in flight!
        coordinator.onManagersRosterInvalidated(105L)
        coordinator.refresh(expectedHubGen = 105L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.rolesView)
        // saveModelRole returns Conflict -> conflict reload GET returns 403!
        fakeApi.rolesGate = conflictReloadRolesGate
        saveConflictGate.complete(ModelRoleSave.Conflict)
        testScheduler.runCurrent()
        // Keep follow-up refresh returning 403 as well so restricted state settles!
        fakeApi.failModelRolesWith = HubFailure(HubError.Server, "roles 403", status = 403)
        conflictReloadRolesGate.completeExceptionally(HubFailure(HubError.Server, "roles conflict reload 403", status = 403))
        advanceUntilIdle()
        assertNull(state.value.assistantModels.rolesView)
        assertTrue(state.value.assistantModels.rolesForbidden)
        fakeApi.failModelRolesWith = null

        // 5. R32-P2-12: SpatialAssistantModelsModel redacts quoted JSON secrets and signed URLs!
        val redacted = SpatialAssistantModelsModel.sanitizeDetail(
            """{"api_key": "sk-models-secret"} https://hub.example/file?sig=sigsecret777&name=a.txt""",
        )!!
        assertFalse("sk-models-secret" in redacted)
        assertFalse("sigsecret777" in redacted)
        assertTrue("a.txt" in redacted)
    }

    @Test
    fun coordinator_round33AuditRegressions() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val lock = Any()
        val runtime = persona.spacepro.state.SpatialHubRuntime(hubStorageLock = lock)
        val fakeApi = FakeModelsAssistantManagement()
        val pickOld = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high")
        val sessA = Session(
            machineId = "mac-1",
            sessionId = "s-r33-a",
            title = "R33 A",
            assistant = true,
            manager = null,
            launcher = "claude",
            model = "claude-opus-4-6",
            requestedModel = "claude-opus-4-6",
            effort = "high",
            modelPick = pickOld,
        )
        val sessB = Session(
            machineId = "mac-1",
            sessionId = "s-r33-b",
            title = "R33 B",
            assistant = true,
            manager = "mgr-a",
            launcher = "claude",
            model = "claude-opus-4-6",
            effort = "high",
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.test",
                    hubId = "hub-r33-m",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    AssistantReadinessFeature,
                ),
                machines = listOf(
                    persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = "mgr-a"),
                ),
                sessions = listOf(sessA, sessB),
                mainAssistantSessionId = "s-r33-a",
                selectedAssistantSessionKey = sessA.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 107L),
            ),
        )
        val sharedDiscovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        val sessionsGates = ArrayDeque<CompletableDeferred<List<Session>>>()
        var nextSessionsSnapshot: List<Session>? = null
        var reconcileCalls = 0
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                sessionsGates.removeFirstOrNull()?.let { return it.await() }
                return nextSessionsSnapshot ?: state.value.sessions
            }
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.lifecycleGen = 107L
            runtime.activeChatTransport = fakeChat
        }
        val customReconcileGates = ArrayDeque<CompletableDeferred<persona.spacepro.state.SessionReconcileOutcome>>()
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { 107L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            idGenerator = { "op-r33-fixed" },
            defaultManagerDiscovery = sharedDiscovery,
            sessionModelPickEventSeqLocked = { k -> runtime.sessionModelPickEventSeqLocked(k) },
            seedSessionModelPickLocked = { s -> runtime.seedObservedSessionModelPickLocked(s) },
            recordCommittedSessionModelPickLocked = { k, m, p, eff, ep ->
                runtime.recordCommittedSessionModelPickLocked(k, m, p, eff, ep)
            },
            markLocalModelPickMutationLocked = { k -> runtime.markLocalModelPickMutationLocked(k) },
            reconcileAuthoritativeSession = { gen, k, mgr, eff, ep ->
                reconcileCalls++
                customReconcileGates.removeFirstOrNull()?.let { gate ->
                    return@SpatialAssistantModelsCoordinator gate.await()
                }
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = k,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = ep,
                    defaultManagerDiscovery = sharedDiscovery,
                    validateManager = true,
                )
            },
        ).apply {
            assistantManagementOverride = fakeApi
            defaultManagerIdOverride = { "mgr-a" }
        }

        coordinator.refresh(expectedHubGen = 107L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.loaded)
        assertNotNull(state.value.assistantModels.readiness)

        // 1. R33-P2-3: Delayed readiness-probe 403 (dispatched BEFORE a newer successful refresh) MUST NOT erase the
        // newer refresh's accessible readiness; AND a rotated same-owner probe 403 MUST evict readiness & reconcile!
        fakeApi.nonCancellableSectionGates = true
        val oldProbeGate = CompletableDeferred<AssistantReadiness>()
        fakeApi.readinessGate = oldProbeGate
        coordinator.probeReadiness(expectedHubGen = 107L)
        testScheduler.runCurrent()
        // Newer refresh starts and finishes with accessible readiness while oldProbeGate is still suspended!
        coordinator.refresh(expectedHubGen = 107L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.readiness)
        assertFalse(state.value.assistantModels.readinessForbidden)
        // Delayed older probe now finishes with 403 -> MUST NOT overwrite newer refresh's readiness!
        oldProbeGate.completeExceptionally(HubFailure(HubError.Server, "delayed probe 403", status = 403))
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.readiness)
        assertFalse(state.value.assistantModels.readinessForbidden)

        // Now test rotated same-owner probeReadiness returning 403 (e.g. peer coordinator rotated shared owner epoch
        // without committing a newer readiness snapshot) -> MUST evict readiness, set readinessForbidden & reconcile!
        val rotProbeGate = CompletableDeferred<AssistantReadiness>()
        fakeApi.readinessGate = rotProbeGate
        coordinator.probeReadiness(expectedHubGen = 107L)
        testScheduler.runCurrent()
        coordinator.onManagersRosterInvalidated(107L)
        synchronized(lock) {
            sharedDiscovery.recordLocked(107L, sharedDiscovery.nextSeqLocked(), "mgr-a")
        }
        // Keep follow-up refresh returning 403 so rotated restriction settles!
        fakeApi.failReadinessWith = HubFailure(HubError.Server, "readiness 403", status = 403)
        rotProbeGate.completeExceptionally(HubFailure(HubError.Server, "rotated probe 403", status = 403))
        advanceUntilIdle()
        assertNull(state.value.assistantModels.readiness)
        assertTrue(state.value.assistantModels.readinessForbidden)
        fakeApi.failReadinessWith = null
        fakeApi.nonCancellableSectionGates = false
        coordinator.refresh(expectedHubGen = 107L)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.readiness)

        // 2. R33-P2-4: Strict launcher completion identity:
        // (a) Successful lookup MUST NOT apply when selectedLauncherName became null!
        fakeApi.nonCancellableSectionGates = true
        val codexOkGate = CompletableDeferred<LauncherModels?>()
        fakeApi.deferredLauncherModels["codex"] = codexOkGate
        coordinator.selectLauncher("codex", expectedHubGen = 107L)
        testScheduler.runCurrent()
        state.value = state.value.copy(
            assistantModels = state.value.assistantModels.copy(
                selectedLauncherName = null,
                selectedLauncherModels = null,
                launcherModelsLoading = false,
            ),
        )
        codexOkGate.complete(LauncherModels(agent = "codex", models = listOf(AgentModel(id = "gpt-5.4", isDefault = true))))
        advanceUntilIdle()
        assertNull(state.value.assistantModels.selectedLauncherModels)
        assertFalse(state.value.assistantModels.launcherModelsLoading)

        // (b) Null response for an unselected/removed launcher (WITHOUT bumping modelsLoadSeq via refresh!) directly
        // exercises the catalog-membership & selected-identity completion guard and MUST NOT mark codex restricted!
        val codexNullGate = CompletableDeferred<LauncherModels?>()
        fakeApi.deferredLauncherModels["codex"] = codexNullGate
        coordinator.selectLauncher("codex", expectedHubGen = 107L)
        testScheduler.runCurrent()
        // Mutate launcherList + selectedLauncherName directly so modelsLoadSeq stays unchanged!
        state.value = state.value.copy(
            assistantModels = state.value.assistantModels.copy(
                launcherList = AssistantLaunchers(
                    launchers = listOf(
                        AgentLauncher(name = "claude", agentType = "claude", assistant = true, supervisionPolicy = true, source = "path"),
                    ),
                    default = LauncherDefault(provider = "claude", model = "claude-opus-4-6", effort = "high"),
                ),
                selectedLauncherName = "claude",
            ),
        )
        codexNullGate.complete(null)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.selectedLauncherModelsError == SpatialAssistantModelsErrorKind.NotSupported)
        assertFalse(state.value.assistantModels.selectedLauncherModelsError == SpatialAssistantModelsErrorKind.Forbidden)
        fakeApi.nonCancellableSectionGates = false
        // Re-adding codex and selecting it MUST succeed with zero sticky restriction from the stale null response!
        coordinator.refresh(expectedHubGen = 107L)
        advanceUntilIdle()
        coordinator.selectLauncher("codex", expectedHubGen = 107L)
        advanceUntilIdle()
        assertEquals("codex", state.value.assistantModels.selectedLauncherModels?.agent)
        assertNull(state.value.assistantModels.selectedLauncherModelsError)

        // 3. R33-P2-5: Deferred session reconciliation MUST NOT be lost when a refresh is cancelled mid-reconcile!
        // Enqueue a deferred reconcile via restoreLastGoodModel completing while default ownership is invalidated!
        val restoreNullGate = CompletableDeferred<LastGoodRestore?>()
        fakeApi.restoreLastGoodGate = restoreNullGate
        coordinator.restoreLastGoodModel(expectedHubGen = 107L)
        testScheduler.runCurrent()
        coordinator.onManagersRosterInvalidated(107L)
        restoreNullGate.complete(
            LastGoodRestore(
                ok = true,
                modelPick = ModelPick(launcher = "claude", model = "claude-sonnet-4-6"),
                lastGood = null,
            ),
        )
        advanceUntilIdle()

        // Refresh #1 starts awaiting deferred reconcile (suspends on cancelRecGate) -> Refresh #2 cancels Refresh #1!
        val cancelRecGate = CompletableDeferred<persona.spacepro.state.SessionReconcileOutcome>()
        customReconcileGates.addLast(cancelRecGate)
        val callsBeforeCancelRefresh = reconcileCalls
        coordinator.refresh(expectedHubGen = 107L)
        testScheduler.runCurrent()
        assertEquals(callsBeforeCancelRefresh + 1, reconcileCalls)
        // Cancel Refresh #1 by starting Refresh #2 -> queued sessA MUST STILL be reconciled by Refresh #2!
        val secondRecGate = CompletableDeferred<persona.spacepro.state.SessionReconcileOutcome>()
        customReconcileGates.addLast(secondRecGate)
        coordinator.refresh(expectedHubGen = 107L)
        testScheduler.runCurrent()
        assertEquals(callsBeforeCancelRefresh + 2, reconcileCalls)
        secondRecGate.complete(persona.spacepro.state.SessionReconcileOutcome.Applied)
        advanceUntilIdle()

        // 4. R33-P2-6: Rotated clearModelPick reconciliation runs independently and CANNOT be cancelled by unrelated
        // mutations (like setReadinessDismissed) after busy=false!
        val clearGate = CompletableDeferred<Unit>()
        fakeApi.clearModelPickGate = clearGate
        coordinator.clearModelPick(expectedHubGen = 107L)
        testScheduler.runCurrent()
        // Rotate same-owner epoch while clearModelPick is in flight!
        coordinator.onManagersRosterInvalidated(107L)
        coordinator.refresh(expectedHubGen = 107L)
        advanceUntilIdle()
        // Clear completes -> initial old-epoch reconcile returns OwnerMismatch, releases busy=false, and launches
        // independent rotated clear reconciliation suspended on rotClearRecGate!
        val initialOldEpochGate = CompletableDeferred(persona.spacepro.state.SessionReconcileOutcome.OwnerMismatch)
        val rotClearRecGate = CompletableDeferred<persona.spacepro.state.SessionReconcileOutcome>()
        customReconcileGates.addLast(initialOldEpochGate)
        customReconcileGates.addLast(rotClearRecGate)
        clearGate.complete(Unit)
        testScheduler.runCurrent()
        assertFalse(state.value.assistantModels.busy)
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Run an unrelated mutation (setReadinessDismissed) while rotated clear reconcile is STILL suspended!
        coordinator.setReadinessDismissed(true, expectedHubGen = 107L)
        advanceUntilIdle()
        // Rotated clear reconcile MUST STILL be pending (NOT silently dropped by mutationJob cancellation)!
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Completing the rotated reconcile with Applied cleanly clears clearReconcilePending!
        rotClearRecGate.complete(persona.spacepro.state.SessionReconcileOutcome.Applied)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)

        // 5. R33-P2-7: SpatialHubRuntime reconciled row fields use per-session WS freshness AND are retired by newer
        // authoritative full HTTP snapshots!
        val olderFullSeq = synchronized(lock) { runtime.nextFullSessionsSnapshotStartSeqLocked() }
        val startPickSeqsA = synchronized(lock) { runtime.snapshotLocalCommittedPickSeqsLocked() }
        val reconciledA = sessA.copy(
            launcher = "codex",
            model = "gpt-5.4",
            requestedModel = "gpt-5.4-high",
            effort = "medium",
            modelPick = ModelPick(launcher = "codex", model = "gpt-5.4", effort = "medium"),
        )
        nextSessionsSnapshot = listOf(reconciledA, sessB)
        val recAOutcome = runtime.reconcileAuthoritativeSessionRow(
            hubGen = 107L,
            sessionKey = sessA.key,
            state = state,
            expectedManager = null,
            expectedEffectiveManager = "mgr-a",
            expectedDefaultEpoch = synchronized(lock) { sharedDiscovery.ownerEstablishedSeqLocked(107L) },
            defaultManagerDiscovery = sharedDiscovery,
            validateManager = true,
        )
        assertEquals(persona.spacepro.state.SessionReconcileOutcome.Applied, recAOutcome)
        val epochNow = synchronized(lock) { sharedDiscovery.ownerEstablishedSeqLocked(107L) }
        // Advance global sessionsEventSeq with an UNRELATED Session B WS row event!
        synchronized(lock) {
            runtime.recordSessionRowEventLocked(sessB.copy(title = "R33 B Updated"))
            // Pinning Session A MUST STILL preserve Session A's reconciled fields (unrelated Session B WS event MUST NOT invalidate A)!
            runtime.recordCommittedSessionModelPickLocked(
                key = sessA.key,
                manager = null,
                pick = reconciledA.modelPick!!.copy(pinned = true),
                effectiveManager = "mgr-a",
                defaultOwnerEpoch = epochNow,
            )
        }
        val overlaidOlder = synchronized(lock) {
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessA),
                startLocalPickSeqs = startPickSeqsA,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = epochNow,
                fullSnapshotStartSeq = olderFullSeq,
            )
        }.single()
        assertEquals("codex", overlaidOlder.launcher)
        assertEquals("gpt-5.4-high", overlaidOlder.requestedModel)
        assertEquals("medium", overlaidOlder.effort)

        // Now commit a NEWER authoritative full HTTP snapshot covering sessA -> MUST retire older reconciled fields!
        val newerFullSeq = synchronized(lock) { runtime.nextFullSessionsSnapshotStartSeqLocked() }
        val startPickSeqsBeforePostFullPin = synchronized(lock) { runtime.snapshotLocalCommittedPickSeqsLocked() }
        synchronized(lock) {
            runtime.recordFullSessionsSnapshotCommittedLocked(newerFullSeq, coveredKeys = setOf(sessA.key))
            // A subsequent pin on sessA MUST NOT reattach the retired older reconciled fields!
            runtime.recordCommittedSessionModelPickLocked(
                key = sessA.key,
                manager = null,
                pick = reconciledA.modelPick!!.copy(pinned = false),
                effectiveManager = "mgr-a",
                defaultOwnerEpoch = epochNow,
            )
        }
        val freshFullRowA = sessA.copy(
            launcher = "gemini",
            model = "gemini-2.5-pro",
            requestedModel = "gemini-2.5-pro",
            effort = "low",
        )
        val overlaidAfterNewerFull = synchronized(lock) {
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(freshFullRowA),
                startLocalPickSeqs = startPickSeqsBeforePostFullPin,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = epochNow,
                // Pass olderFullSeq (< reconciledFieldsOrderSeq!) to independently prove cache retirement
                // cleared hasReconciledRowFields rather than relying only on fullSnapshotStartSeq comparison!
                fullSnapshotStartSeq = olderFullSeq,
            )
        }.single()
        // ModelPick reflects latest pin, while launcher/model/requestedModel/effort come from freshFullRowA (NOT retired codex)!
        assertEquals("gemini", overlaidAfterNewerFull.launcher)
        assertEquals("gemini-2.5-pro", overlaidAfterNewerFull.requestedModel)
        assertEquals("low", overlaidAfterNewerFull.effort)
        assertEquals(reconciledA.modelPick!!.copy(pinned = false), overlaidAfterNewerFull.modelPick)
    }

    @Test
    fun coordinator_round34AuditRegressions() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val lock = Any()
        val runtime = persona.spacepro.state.SpatialHubRuntime(hubStorageLock = lock)
        val fakeApi = FakeModelsAssistantManagement()
        val pickOld = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high", pinned = true)
        val sessA = Session(
            machineId = "mac-1",
            sessionId = "s-r34-a",
            title = "R34 A",
            assistant = true,
            manager = null,
            launcher = "claude",
            model = "claude-opus-4-6",
            effort = "high",
            modelPick = pickOld,
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.test",
                    hubId = "hub-r34-m",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    AssistantReadinessFeature,
                ),
                machines = listOf(
                    persona.core.contracts.Machine(id = "mac-1", name = "Mac 1", online = true, manager = "mgr-a"),
                ),
                sessions = listOf(sessA),
                mainAssistantSessionId = "s-r34-a",
                selectedAssistantSessionKey = sessA.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 109L),
            ),
        )
        val sharedDiscovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        val sessionsGates = ArrayDeque<CompletableDeferred<List<Session>>>()
        var nextSessionsSnapshot: List<Session>? = null
        var reconcileCalls = 0
        var clearedReconcileCalls = 0
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                sessionsGates.removeFirstOrNull()?.let { return it.await() }
                return nextSessionsSnapshot ?: state.value.sessions
            }
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.lifecycleGen = 109L
            runtime.activeChatTransport = fakeChat
        }
        val customClearedGates = ArrayDeque<CompletableDeferred<persona.spacepro.state.SessionReconcileOutcome>>()
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { 109L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            idGenerator = { "op-r34-fixed" },
            defaultManagerDiscovery = sharedDiscovery,
            sessionModelPickEventSeqLocked = { k -> runtime.sessionModelPickEventSeqLocked(k) },
            seedSessionModelPickLocked = { s -> runtime.seedObservedSessionModelPickLocked(s) },
            recordCommittedSessionModelPickLocked = { k, m, p, eff, ep ->
                runtime.recordCommittedSessionModelPickLocked(k, m, p, eff, ep)
            },
            markLocalModelPickMutationLocked = { k -> runtime.markLocalModelPickMutationLocked(k) },
            reconcileAuthoritativeSession = { gen, k, mgr, eff, ep ->
                reconcileCalls++
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = k,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = ep,
                    defaultManagerDiscovery = sharedDiscovery,
                    validateManager = true,
                )
            },
            reconcileClearedSession = { gen, k, mgr, eff, ep, clearedPick ->
                clearedReconcileCalls++
                customClearedGates.removeFirstOrNull()?.let { return@SpatialAssistantModelsCoordinator it.await() }
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = k,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = ep,
                    defaultManagerDiscovery = sharedDiscovery,
                    validateManager = true,
                    expectedClearedPick = clearedPick,
                )
            },
        ).apply {
            assistantManagementOverride = fakeApi
            defaultManagerIdOverride = { "mgr-a" }
        }

        coordinator.refresh(expectedHubGen = 109L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.loaded)

        // 1. R34-P2-7: Deferred session reconciliation MUST NOT disappear when another ownership invalidation occurs
        // mid-reconcile (SpatialHubRuntime returns OwnershipInvalidated, NOT Superseded)!
        val restoreDeferGate = CompletableDeferred<LastGoodRestore?>()
        fakeApi.restoreLastGoodGate = restoreDeferGate
        coordinator.restoreLastGoodModel(expectedHubGen = 109L)
        testScheduler.runCurrent()
        coordinator.onManagersRosterInvalidated(109L)
        restoreDeferGate.complete(
            LastGoodRestore(
                ok = true,
                modelPick = ModelPick(launcher = "claude", model = "claude-sonnet-4-6"),
                lastGood = null,
            ),
        )
        advanceUntilIdle()
        // Refresh #1 starts running the deferred reconcile; invalidate ownership again while sessions() is suspended!
        val midInvalidSessionsGate = CompletableDeferred<List<Session>>()
        sessionsGates.addLast(midInvalidSessionsGate)
        val callsBeforeMidInvalid = reconcileCalls
        coordinator.refresh(expectedHubGen = 109L)
        testScheduler.runCurrent()
        assertEquals(callsBeforeMidInvalid + 1, reconcileCalls)
        coordinator.onManagersRosterInvalidated(109L)
        nextSessionsSnapshot = listOf(sessA.copy(modelPick = pickOld.copy(effort = "low")))
        // Complete sessions() while ownership is invalidated -> runtime returns OwnershipInvalidated (keeps queued),
        // and the automatic follow-up refresh rediscovers mgr-a and executes the retained deferred reconcile!
        midInvalidSessionsGate.complete(listOf(sessA.copy(modelPick = pickOld.copy(effort = "low"))))
        advanceUntilIdle()
        assertEquals(callsBeforeMidInvalid + 2, reconcileCalls)
        assertEquals("low", state.value.sessions.first { it.key == sessA.key }.modelPick?.effort)

        // 2. R34-P2-8: A superseded rotated clear job cancelled by restoreLastGoodModel MUST NOT resurrect its pending
        // banner or pendingClearReconcileSessions entry!
        val clearGate = CompletableDeferred<Unit>()
        fakeApi.clearModelPickGate = clearGate
        coordinator.clearModelPick(expectedHubGen = 109L)
        testScheduler.runCurrent()
        // Rotate same-owner epoch while clearModelPick is in flight!
        coordinator.onManagersRosterInvalidated(109L)
        coordinator.refresh(expectedHubGen = 109L)
        advanceUntilIdle()
        val initialOldEpochRes = CompletableDeferred(persona.spacepro.state.SessionReconcileOutcome.OwnerMismatch)
        val rotClearSuspendGate = CompletableDeferred<persona.spacepro.state.SessionReconcileOutcome>()
        customClearedGates.addLast(initialOldEpochRes)
        customClearedGates.addLast(rotClearSuspendGate)
        clearGate.complete(Unit)
        testScheduler.runCurrent()
        assertFalse(state.value.assistantModels.busy)
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Now restoreLastGoodModel succeeds on the same session and launches replacement reconciliation (which cancels
        // the suspended rotated-clear job!). Pending banner MUST stay false AND replacement reconcile MUST run!
        val reconcileCallsBeforeCancel = reconcileCalls
        coordinator.restoreLastGoodModel(expectedHubGen = 109L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertTrue(reconcileCalls > reconcileCallsBeforeCancel)
        coordinator.refresh(expectedHubGen = 109L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)

        // 3. R34-P2-9: Delayed successful restoreLastGoodModel MUST NOT overwrite a newer lastGood card loaded by a
        // later refresh!
        val olderRestoreEcho = LastGoodSpec(
            spec = ExecutionSpec(runtime = "claude", channel = "default", model = "claude-sonnet-4-6", effort = "medium"),
            launcher = "claude",
            machine = "mac-1",
            at = "2026-12-20T22:00:00Z",
        )
        val newerLastGoodFromGet = LastGoodSpec(
            spec = ExecutionSpec(runtime = "codex", channel = "default", model = "gpt-5.4", effort = "high"),
            launcher = "codex",
            machine = "mac-1",
            at = "2026-12-21T12:00:00Z",
        )
        val slowRestoreGate = CompletableDeferred<LastGoodRestore?>()
        fakeApi.restoreLastGoodGate = slowRestoreGate
        coordinator.restoreLastGoodModel(expectedHubGen = 109L)
        testScheduler.runCurrent()
        // Newer refresh fetches newerLastGoodFromGet while slowRestoreGate is still in flight!
        fakeApi.overrideLastGood = newerLastGoodFromGet
        coordinator.refresh(expectedHubGen = 109L)
        advanceUntilIdle()
        assertEquals(newerLastGoodFromGet, state.value.assistantModels.lastGood)
        // Now delayed restore completes echoing olderRestoreEcho -> MUST NOT overwrite newerLastGoodFromGet,
        // while committing the restored session modelPick!
        val restoredPickR34 = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium")
        nextSessionsSnapshot = listOf(sessA.copy(modelPick = restoredPickR34))
        slowRestoreGate.complete(
            LastGoodRestore(
                ok = true,
                modelPick = restoredPickR34,
                lastGood = olderRestoreEcho,
            ),
        )
        advanceUntilIdle()
        assertEquals(newerLastGoodFromGet, state.value.assistantModels.lastGood)
        assertEquals(restoredPickR34, state.value.sessions.first { it.key == sessA.key }.modelPick)
        fakeApi.overrideLastGood = null

        // 4. R34-P2-10: A stale post-clear hub-kept session snapshot STILL echoing the exact cleared ModelPick MUST NOT
        // confirm ModelPickCleared; keep clearReconcilePending=true until a fresh snapshot actually reflects cleared pick!
        val currentPickBeforeClear = state.value.sessions.first { it.key == sessA.key }.modelPick!!
        // Hub kept row STILL echoes currentPickBeforeClear after DELETE /model-pick!
        nextSessionsSnapshot = listOf(state.value.sessions.first { it.key == sessA.key })
        coordinator.clearModelPick(expectedHubGen = 109L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        assertTrue(state.value.assistantModels.feedbackKind != SpatialAssistantModelsNoticeKind.ModelPickCleared)
        // Once async fleet publication updates the hub row to modelPick=null, refresh confirms clear cleanly!
        nextSessionsSnapshot = listOf(state.value.sessions.first { it.key == sessA.key }.copy(modelPick = null))
        coordinator.refresh(expectedHubGen = 109L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertNull(state.value.sessions.first { it.key == sessA.key }.modelPick)
    }

    @Test
    fun coordinator_round35AuditRegressions() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val runtime = persona.spacepro.state.SpatialHubRuntime(hubStorageLock = Any())
        val discovery = persona.spacepro.state.SpatialDefaultManagerDiscovery()
        val pickInitial = ModelPick(launcher = "codex", model = "gpt-5.4", effort = "high")
        val sessA = Session(
            machineId = "mac-1",
            sessionId = "sess-r35-a",
            title = "Assistant R35",
            assistant = true,
            manager = null,
            agent = "codex",
            launcher = "codex",
            model = "gpt-5.4",
            effort = "high",
            permissionMode = "bypassPermissions",
            modelPick = pickInitial,
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r35", ConnectionState.Online),
                hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.PICK_PIN, PersonaModelPanel.SEGMENTS),
                machines = listOf(Machine(id = "mac-1", name = "Mac 1", online = true, manager = "mgr-a")),
                sessions = listOf(sessA),
                selectedAssistantSessionKey = sessA.key,
                mainAssistantSessionId = sessA.sessionId,
            ),
        )
        var nextSessionsSnapshot: List<Session> = listOf(sessA)
        val sessionsGates = ArrayDeque<CompletableDeferred<List<Session>>>()
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                sessionsGates.removeFirstOrNull()?.let { return it.await() }
                return nextSessionsSnapshot
            }
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(runtime.hubStorageLock) {
            runtime.lifecycleGen = 110L
            runtime.activeChatTransport = fakeChat
        }
        val fakeApi = FakeModelsAssistantManagement()
        var currentDefault = "mgr-a"
        var authReconcileCalls = 0
        val forceAuthOutcomeQueue = ArrayDeque<persona.spacepro.state.SessionReconcileOutcome>()
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = runtime.hubStorageLock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { runtime.lifecycleGen },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { "tok" },
            activeHubUrlLocked = { "https://hub.example.test" },
            activeDemoHubLocked = { null },
            idGenerator = { "op-r35" },
            defaultManagerDiscovery = discovery,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            reconcileAuthoritativeSession = { gen, key, mgr, eff, epoch ->
                authReconcileCalls++
                val forced = forceAuthOutcomeQueue.removeFirstOrNull()
                forced ?: runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = epoch,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                )
            },
            reconcileClearedSession = { gen, key, mgr, eff, epoch, expectedCleared ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = epoch,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                    expectedClearedPick = expectedCleared,
                )
            },
            reconcileRestoredSession = { gen, key, mgr, eff, epoch, expectedSuperseded ->
                authReconcileCalls++
                val forced = forceAuthOutcomeQueue.removeFirstOrNull()
                forced ?: runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = epoch,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                    expectedSupersededPick = expectedSuperseded,
                )
            },
        ).apply {
            assistantManagementOverride = fakeApi
            defaultManagerIdOverride = { currentDefault }
        }

        coordinator.refresh(expectedHubGen = 110L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.loaded)

        // 1. R35-P1-3: Cached retryable pendingSwitch prepared under `bypassPermissions` MUST be invalidated and
        // rejected when the user narrows conversation `permissionMode` to `default`!
        fakeApi.switchStateSupervisionRequired = false
        coordinator.applyModelPick("claude", "claude-sonnet-4-6", "medium", expectedHubGen = 110L)
        advanceUntilIdle()
        val prepared = state.value.assistantModels.pendingSwitch
        assertNotNull(prepared)
        assertEquals("bypassPermissions", prepared!!.request.permissionMode)
        // First submit attempt fails retryably (network timeout) -> cached in retryablePendingSwitches!
        fakeApi.failNextSwitchWith = HubFailure(HubError.Timeout, "timeout", retryable = true)
        coordinator.confirmPendingSwitch(expectedHubGen = 110L, expectedOperationId = prepared.request.operationId)
        advanceUntilIdle()
        assertNotNull(state.value.assistantModels.pendingSwitch)
        fakeApi.failNextSwitchWith = null
        // User narrows permissionMode to "default" (same epoch!) -> direct confirm MUST reject with Conflict & 0 submits!
        val submitsBeforePermChange = fakeApi.submittedSwitchOpIds.size
        state.value = state.value.copy(sessions = listOf(sessA.copy(permissionMode = "default")))
        coordinator.confirmPendingSwitch(expectedHubGen = 110L, expectedOperationId = prepared.request.operationId)
        advanceUntilIdle()
        assertEquals(submitsBeforePermChange, fakeApi.submittedSwitchOpIds.size)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertNull(state.value.assistantModels.pendingSwitch)
        // Refresh / syncScope MUST NOT resurrect the obsolete retryablePendingSwitch!
        coordinator.syncScope(expectedHubGen = 110L)
        coordinator.refresh(expectedHubGen = 110L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.pendingSwitch)
        // Restore session permissionMode for subsequent checks.
        state.value = state.value.copy(sessions = listOf(sessA))

        // 2. R35-P2-15: Rejected switch replay returning HTTP 200 {"phase":"rejected"} MUST NOT report SwitchSubmitted
        // and MUST NOT cancel/clear an existing pending clear-reconciliation token!
        assertEquals(
            "rejected",
            coordinator.parseConversationSwitchSubmitPhase("""{"operation_id":"op-1","phase":"rejected","epoch":0}"""),
        )
        assertFalse(coordinator.isAcceptedSwitchSubmitPhase("rejected"))
        assertTrue(coordinator.isAcceptedSwitchSubmitPhase("preparing"))
        var missingPhaseThrew = false
        try {
            coordinator.parseConversationSwitchSubmitPhase("""{"operation_id":"op-1"}""")
        } catch (_: persona.spacepro.state.SpatialUncertainSwitchReceiptException) {
            missingPhaseThrew = true
        }
        assertTrue(missingPhaseThrew)
        // First leave a pending clear active (hub still echoing pickInitial)
        nextSessionsSnapshot = listOf(sessA)
        coordinator.clearModelPick(expectedHubGen = 110L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Prepare cross-engine switch and simulate replay returning HTTP 200 phase="rejected"!
        coordinator.applyModelPick("claude", "claude-sonnet-4-6", "medium", expectedHubGen = 110L)
        advanceUntilIdle()
        val rejPending = state.value.assistantModels.pendingSwitch!!
        coordinator.submitConversationSwitchPhaseOverride = { _, _ -> "rejected" }
        coordinator.confirmPendingSwitch(expectedHubGen = 110L, expectedOperationId = rejPending.request.operationId)
        advanceUntilIdle()
        coordinator.submitConversationSwitchPhaseOverride = null
        assertNotEquals(SpatialAssistantModelsNoticeKind.SwitchSubmitted, state.value.assistantModels.feedbackKind)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertNull(state.value.assistantModels.pendingSwitch)
        // Pending clear MUST STILL be preserved!
        assertTrue(state.value.assistantModels.clearReconcilePending)

        // 3. R35-P2-10: Existing pending clear keyed to an earlier epoch MUST migrate forward on same-owner
        // rediscovery instead of stranding!
        coordinator.onManagersRosterInvalidated(110L)
        // Hub still echoes pickInitial on rediscovery refresh -> pending clear migrates to new epoch & stays pending!
        coordinator.refresh(expectedHubGen = 110L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // 4. R35-P2-12: A newer full snapshot covering sessA while STILL carrying pickInitial MUST NOT consume the
        // pending clear retry as Superseded!
        val staleReconcileGate = CompletableDeferred<List<Session>>()
        sessionsGates.addLast(staleReconcileGate)
        coordinator.refresh(expectedHubGen = 110L)
        testScheduler.runCurrent()
        // While reconcile is in flight, a newer full snapshot commits covering sessA STILL carrying pickInitial!
        synchronized(runtime.hubStorageLock) {
            val fullSnapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            runtime.recordFullSessionsSnapshotCommittedLocked(fullSnapSeq, setOf(sessA.key))
        }
        staleReconcileGate.complete(listOf(sessA))
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Once hub delivers the cleared pick (null), clear confirms cleanly!
        nextSessionsSnapshot = listOf(sessA.copy(modelPick = null))
        coordinator.refresh(expectedHubGen = 110L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertNull(state.value.sessions.first { it.key == sessA.key }.modelPick)

        // 5. R35-P2-11: Switched conversation (epoch >= 2) with launcher+route-only pick (empty model & effort,
        // unpinned) lawfully retains that identical pick on DELETE /model -> MUST settle Applied, NOT stuck pending!
        val switchedLauncherOnlyPick = ModelPick(
            launcher = "claude",
            model = null,
            effort = null,
            runtime = "runtime",
            channel = "stable",
            pinned = false,
        )
        val switchedSess = sessA.copy(launcher = "claude", model = null, effort = null, modelPick = switchedLauncherOnlyPick)
        state.value = state.value.copy(sessions = listOf(switchedSess))
        nextSessionsSnapshot = listOf(switchedSess) // Server lawfully returns the exact same launcher+route pick!
        coordinator.activeNonRootSegmentOverride = { true }
        coordinator.refresh(expectedHubGen = 110L)
        advanceUntilIdle()
        coordinator.clearModelPick(expectedHubGen = 110L)
        advanceUntilIdle()
        coordinator.activeNonRootSegmentOverride = null
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertEquals(SpatialAssistantModelsNoticeKind.ModelPickCleared, state.value.assistantModels.feedbackKind)
        assertEquals(switchedLauncherOnlyPick, state.value.sessions.first { it.key == sessA.key }.modelPick)

        // 6. R35-P2-13: After restoreLastGoodModel commits a new modelPick, a stale kept row returned by its own
        // follow-up GET /api/v1/sessions (still echoing pre-restore startPick) MUST NOT revert the restored pick!
        val preRestorePick = ModelPick(launcher = "codex", model = "gpt-5.4", effort = "high")
        val restoredPick = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium")
        val defaultLastGood = LastGoodSpec(
            spec = ExecutionSpec(runtime = "claude", channel = "default", model = "claude-sonnet-4-6", effort = "medium"),
            launcher = "claude",
            machine = "mac-1",
            at = "2026-12-20T22:00:00Z",
        )
        val preRestoreSess = sessA.copy(modelPick = preRestorePick)
        state.value = state.value.copy(sessions = listOf(preRestoreSess))
        // Hub's kept sessions() row STILL echoes preRestorePick during async fleet publication!
        nextSessionsSnapshot = listOf(preRestoreSess)
        coordinator.refresh(expectedHubGen = 110L)
        advanceUntilIdle()
        coordinator.restoreLastGoodModel(expectedHubGen = 110L)
        advanceUntilIdle()
        assertEquals(restoredPick, state.value.sessions.first { it.key == sessA.key }.modelPick)
        assertEquals(SpatialAssistantModelsNoticeKind.LastGoodRestored, state.value.assistantModels.feedbackKind)

        // 7. R35-P2-9: Immediate standalone reconciliation returning OwnershipInvalidated on default-manager session
        // MUST re-enqueue deferred reconciliation so the next rediscovery refresh completes it!
        forceAuthOutcomeQueue.addLast(persona.spacepro.state.SessionReconcileOutcome.OwnershipInvalidated)
        val callsBeforeRequeue = authReconcileCalls
        val updatedAfterRediscovery = preRestoreSess.copy(modelPick = restoredPick.copy(effort = "low"))
        nextSessionsSnapshot = listOf(updatedAfterRediscovery)
        coordinator.restoreLastGoodModel(expectedHubGen = 110L)
        advanceUntilIdle()
        assertEquals(callsBeforeRequeue + 1, authReconcileCalls)
        // Next rediscovery refresh drains the re-queued deferred session reconciliation!
        coordinator.onManagersRosterInvalidated(110L)
        coordinator.refresh(expectedHubGen = 110L)
        advanceUntilIdle()
        assertTrue(authReconcileCalls >= callsBeforeRequeue + 2)
        assertEquals("low", state.value.sessions.first { it.key == sessA.key }.modelPick?.effort)

        // 8. R35-P2-14: Delayed restore noticing an earlier 403 denial AFTER a newer GET already recovered a fresh
        // Last Good card MUST preserve the recovered card instead of clearing it to null!
        val recoveredCard = LastGoodSpec(
            spec = ExecutionSpec(runtime = "codex", channel = "default", model = "gpt-5.4", effort = "medium"),
            launcher = "codex",
            machine = "mac-1",
            at = "2026-12-21T15:00:00Z",
        )
        val delayedRestoreGate = CompletableDeferred<LastGoodRestore?>()
        fakeApi.restoreLastGoodGate = delayedRestoreGate
        coordinator.restoreLastGoodModel(expectedHubGen = 110L)
        testScheduler.runCurrent()
        // Intervening denial bumps lastGoodRestrictedVersions!
        fakeApi.failLastGoodWith = HubFailure(HubError.Server, "forbidden", status = 403)
        coordinator.refresh(expectedHubGen = 110L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.lastGood)
        // Newer GET recovers recoveredCard!
        fakeApi.failLastGoodWith = null
        fakeApi.overrideLastGood = recoveredCard
        coordinator.refresh(expectedHubGen = 110L)
        advanceUntilIdle()
        assertEquals(recoveredCard, state.value.assistantModels.lastGood)
        // Now earlier delayed restore finishes -> MUST NOT wipe recoveredCard to null!
        delayedRestoreGate.complete(LastGoodRestore(ok = true, modelPick = restoredPick, lastGood = defaultLastGood))
        advanceUntilIdle()
        assertEquals(recoveredCard, state.value.assistantModels.lastGood)
        fakeApi.overrideLastGood = null
    }

    @Test
    fun coordinator_round36AuditRegressions() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val lock = Any()
        val fakeApi = FakeModelsAssistantManagement()
        val sessA = Session(
            machineId = "mac-a",
            sessionId = "sess-r36-a",
            title = "A",
            assistant = true,
            manager = null,
            agent = "codex",
            launcher = "codex",
            permissionMode = "bypassPermissions",
            modelPick = ModelPick(launcher = "codex", model = null, effort = null, pinned = false),
        )
        val sessMgrB = Session(
            machineId = "mac-b",
            sessionId = "sess-r36-b",
            title = "B",
            assistant = true,
            manager = "mgr-b",
            agent = "codex",
            launcher = "codex",
            modelPick = ModelPick(launcher = "codex", model = null, effort = null, pinned = false),
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r36-m", ConnectionState.Online),
                hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.PICK_PIN, PersonaModelPanel.SEGMENTS),
                machines = listOf(
                    Machine(id = "mac-a", name = "Mac A", online = true, manager = "mgr-a"),
                    Machine(id = "mac-b", name = "Mac B", online = true, manager = "mgr-b"),
                ),
                sessions = listOf(sessA, sessMgrB),
                mainAssistantSessionId = sessA.sessionId,
                selectedAssistantSessionKey = sessA.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 111L),
            ),
        )
        val runtime = persona.spacepro.state.SpatialHubRuntime(hubStorageLock = lock).apply {
            lifecycleGen = 111L
        }
        var nextSessionsSnapshot: List<Session> = listOf(sessA, sessMgrB)
        runtime.activeChatTransport = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> = nextSessionsSnapshot
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        val discovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        var currentDefault: String? = "mgr-a"
        val forceRestoreOutcomes = ArrayDeque<persona.spacepro.state.SessionReconcileOutcome>()
        val forceClearOutcomes = ArrayDeque<persona.spacepro.state.SessionReconcileOutcome>()
        var restoreReconcileCalls = 0
        val observedSupersededGuards = mutableListOf<persona.spacepro.state.ExpectedSupersededPick?>()
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { 111L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = discovery,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            reconcileAuthoritativeSession = { gen, key, mgr, eff, epoch ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = epoch,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                )
            },
            reconcileClearedSession = { gen, key, mgr, eff, epoch, expectedCleared ->
                val forced = forceClearOutcomes.removeFirstOrNull()
                forced ?: runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = epoch,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                    expectedClearedPick = expectedCleared,
                )
            },
            reconcileRestoredSession = { gen, key, mgr, eff, epoch, expectedSuperseded ->
                restoreReconcileCalls++
                observedSupersededGuards += expectedSuperseded
                val forced = forceRestoreOutcomes.removeFirstOrNull()
                forced ?: runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = epoch,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                    expectedSupersededPick = expectedSuperseded,
                )
            },
        ).apply {
            assistantManagementOverride = fakeApi
            defaultManagerIdOverride = { currentDefault }
        }
        coordinator.refresh(expectedHubGen = 111L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.loaded)

        // 1. R36-P1-3: Permission-mode drift right before switch enqueue critical section MUST abort dispatch,
        // clear pendingSwitch, and send ZERO switch requests!
        fakeApi.switchStateSupervisionRequired = false
        coordinator.applyModelPick("claude", "claude-opus-4-6", "high", expectedHubGen = 111L)
        advanceUntilIdle()
        val pendingSw = state.value.assistantModels.pendingSwitch
        assertNotNull(pendingSw)
        var switchDispatched = 0
        coordinator.submitConversationSwitchPhaseOverride = { _, _ ->
            switchDispatched++
            "preparing"
        }
        // Drift session permissionMode AFTER launchMutation validation, RIGHT BEFORE enqueue lock!
        coordinator.onBeforeSwitchEnqueueForTest = {
            state.value = state.value.copy(
                sessions = state.value.sessions.map { s ->
                    if (s.key == sessA.key) s.copy(permissionMode = "default") else s
                },
            )
        }
        coordinator.confirmPendingSwitch(expectedOperationId = pendingSw!!.request.operationId, expectedHubGen = 111L)
        advanceUntilIdle()
        assertEquals(0, switchDispatched)
        assertNull(state.value.assistantModels.pendingSwitch)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        coordinator.onBeforeSwitchEnqueueForTest = null
        coordinator.submitConversationSwitchPhaseOverride = null

        // 2. R36-P2-9: Unknown (503) segment check during launcher-only clear MUST retain uncertainty (NOT treat as
        // switched!); once segment check recovers reporting epoch=2 on refresh, pending clear resolves cleanly!
        // Also: explicit non-default manager with hub-level SEGMENTS absent still consults per-manager switchState!
        val launcherOnlyPick = ModelPick(launcher = "codex", model = null, effort = null, pinned = false)
        state.value = state.value.copy(
            sessions = state.value.sessions.map { s ->
                if (s.key == sessA.key) s.copy(modelPick = launcherOnlyPick) else s
            },
        )
        nextSessionsSnapshot = state.value.sessions
        fakeApi.failSwitchStateWith = HubFailure(HubError.Server, "segments 503", status = 503)
        coordinator.clearModelPick(expectedHubGen = 111L)
        advanceUntilIdle()
        // Unchanged row MUST stay pending because segment state was Unknown!
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Segment check recovers reporting active non-root switched conversation -> refresh resolves pending clear!
        fakeApi.failSwitchStateWith = null
        coordinator.activeNonRootSegmentOverride = { true }
        coordinator.refresh(expectedHubGen = 111L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)

        // Explicit non-default manager (`mgr-b`) with hub-level SEGMENTS missing still verifies its own switchState!
        state.value = state.value.copy(
            hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.PICK_PIN),
            selectedAssistantSessionKey = sessMgrB.key,
        )
        nextSessionsSnapshot = state.value.sessions
        coordinator.refresh(expectedHubGen = 111L)
        advanceUntilIdle()
        coordinator.clearModelPick(expectedHubGen = 111L)
        advanceUntilIdle()
        coordinator.activeNonRootSegmentOverride = null
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertEquals(SpatialAssistantModelsNoticeKind.ModelPickCleared, state.value.assistantModels.feedbackKind)

        // Switch back to sessA with SEGMENTS enabled for remaining tests
        state.value = state.value.copy(
            hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.PICK_PIN, PersonaModelPanel.SEGMENTS),
            selectedAssistantSessionKey = sessA.key,
            sessions = state.value.sessions.map { s ->
                if (s.key == sessA.key) s.copy(modelPick = ModelPick(launcher = "claude", model = "claude-opus-4-6")) else s
            },
        )
        nextSessionsSnapshot = state.value.sessions
        coordinator.refresh(expectedHubGen = 111L)
        advanceUntilIdle()

        // 3. R36-P2-10: Rotated clear success MUST retire obsolete pre-rotation token so a subsequent refresh/failed
        // redundant read NEVER resurrects `clearReconcilePending`!
        val clearGate = CompletableDeferred<Unit>()
        fakeApi.clearModelPickGate = clearGate
        coordinator.clearModelPick(expectedHubGen = 111L)
        testScheduler.runCurrent()
        // Rotate same-owner epoch while clearModelPick is in flight!
        coordinator.onManagersRosterInvalidated(111L)
        coordinator.refresh(expectedHubGen = 111L)
        advanceUntilIdle()
        // Old-epoch reconcile returns OwnershipInvalidated, rotated reconcile succeeds (Applied), follow-up refresh runs!
        forceClearOutcomes.addLast(persona.spacepro.state.SessionReconcileOutcome.OwnershipInvalidated)
        forceClearOutcomes.addLast(persona.spacepro.state.SessionReconcileOutcome.Applied)
        nextSessionsSnapshot = state.value.sessions.map { s ->
            if (s.key == sessA.key) s.copy(modelPick = null) else s
        }
        clearGate.complete(Unit)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        // Even if another same-owner rediscovery + refresh runs with a failing sessions read, NO old token resurrects!
        forceClearOutcomes.addLast(persona.spacepro.state.SessionReconcileOutcome.Failed)
        coordinator.onManagersRosterInvalidated(111L)
        coordinator.refresh(expectedHubGen = 111L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        forceClearOutcomes.clear()

        // 4. R36-P2-11: Restoring Last Good from a `null` pre-restore pick MUST protect against stale kept
        // `modelPick == null` rows returned by GET /api/v1/sessions!
        state.value = state.value.copy(
            sessions = state.value.sessions.map { s ->
                if (s.key == sessA.key) s.copy(modelPick = null) else s
            },
        )
        nextSessionsSnapshot = state.value.sessions
        coordinator.refresh(expectedHubGen = 111L)
        advanceUntilIdle()
        val restoredPick = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium")
        val validLastGood = LastGoodSpec(
            spec = ExecutionSpec(model = "claude-sonnet-4-6", effort = "medium", runtime = "claude", channel = "default"),
            launcher = "claude",
            machine = "mac-a",
            at = "2026-12-21T00:00:00Z",
        )
        fakeApi.overrideLastGood = validLastGood
        // Keep GET /api/v1/sessions echoing stale `modelPick = null`!
        nextSessionsSnapshot = state.value.sessions.map { s ->
            if (s.key == sessA.key) s.copy(modelPick = null) else s
        }
        observedSupersededGuards.clear()
        coordinator.restoreLastGoodModel(expectedHubGen = 111L)
        advanceUntilIdle()
        assertEquals(persona.spacepro.state.ExpectedSupersededPick(null), observedSupersededGuards.lastOrNull())
        // Stale `modelPick == null` row was REJECTED -> restoredPick stayed intact!
        assertEquals(restoredPick, state.value.sessions.first { it.key == sessA.key }.modelPick)

        // 5. R36-P2-12: Deferred restore reconciliation (after OwnershipInvalidated) MUST preserve
        // ExpectedSupersededPick(null) across rediscovery so stale pre-restore rows CANNOT revert the restored pick!
        state.value = state.value.copy(
            sessions = state.value.sessions.map { s ->
                if (s.key == sessA.key) s.copy(modelPick = null) else s
            },
        )
        nextSessionsSnapshot = state.value.sessions
        coordinator.refresh(expectedHubGen = 111L)
        advanceUntilIdle()
        observedSupersededGuards.clear()
        forceRestoreOutcomes.addLast(persona.spacepro.state.SessionReconcileOutcome.OwnershipInvalidated)
        val restoreCallsBeforeDefer = restoreReconcileCalls
        coordinator.restoreLastGoodModel(expectedHubGen = 111L)
        advanceUntilIdle()
        assertEquals(restoreCallsBeforeDefer + 1, restoreReconcileCalls)
        assertEquals(restoredPick, state.value.sessions.first { it.key == sessA.key }.modelPick)
        // Rediscovery drains deferred restore carrying ExpectedSupersededPick(null) -> stale null snapshot rejected!
        nextSessionsSnapshot = state.value.sessions.map { s ->
            if (s.key == sessA.key) s.copy(modelPick = null) else s
        }
        coordinator.onManagersRosterInvalidated(111L)
        coordinator.refresh(expectedHubGen = 111L)
        advanceUntilIdle()
        assertTrue(restoreReconcileCalls >= restoreCallsBeforeDefer + 2)
        assertEquals(persona.spacepro.state.ExpectedSupersededPick(null), observedSupersededGuards.lastOrNull())
        assertEquals(restoredPick, state.value.sessions.first { it.key == sessA.key }.modelPick)
        // Once hub row converges to restoredPick, deferred restore applies and retires cleanly!
        nextSessionsSnapshot = state.value.sessions.map { s ->
            if (s.key == sessA.key) s.copy(modelPick = restoredPick) else s
        }
        coordinator.refresh(expectedHubGen = 111L)
        advanceUntilIdle()
        assertEquals(restoredPick, state.value.sessions.first { it.key == sessA.key }.modelPick)

        // 6. R36-P2-13: Strict validation of `POST /model/restore` response payloads (both HTTP JSON parser AND
        // coordinator handling of malformed `ok=true` without usable `model_pick`, preserving pending clears)!
        val badRestoreJsons = listOf(
            """{"ok":true}""",
            """{"ok":true,"model_pick":{},"last_good":{"spec":{"runtime":"claude","channel":"default"}}}""",
            """{"ok":true,"model_pick":{"launcher":"claude"},"last_good":{"spec":{}}}""",
            """{"ok":"true","model_pick":{"launcher":"claude"},"last_good":{"spec":{"runtime":"claude","channel":"default"}}}""",
        )
        for (raw in badRestoreJsons) {
            val err = runCatching { coordinator.parseRestoreLastGoodResponse(raw) }.exceptionOrNull()
            assertTrue("Expected HubFailure(Protocol) for $raw but got $err", err is HubFailure && err.kind == HubError.Protocol)
        }
        val goodRestore = coordinator.parseRestoreLastGoodResponse(
            """{"ok":true,"model_pick":{"launcher":"claude","model":"claude-sonnet-4-6"},"last_good":{"spec":{"runtime":"claude","channel":"default","model":"claude-sonnet-4-6"},"launcher":"claude","machine":"mac-a"}}""",
        )
        assertTrue(goodRestore.ok)
        assertEquals("claude", goodRestore.modelPick?.launcher)
        assertFalse(coordinator.parseRestoreLastGoodResponse("""{"ok":false}""").ok)

        // Coordinator-level malformed `LastGoodRestore(ok=true, modelPick=null)` MUST NOT clear pending clear or emit LastGoodRestored!
        forceClearOutcomes.addLast(persona.spacepro.state.SessionReconcileOutcome.Failed)
        coordinator.clearModelPick(expectedHubGen = 111L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        val malformedRestoreGate = CompletableDeferred<LastGoodRestore?>()
        fakeApi.restoreLastGoodGate = malformedRestoreGate
        coordinator.restoreLastGoodModel(expectedHubGen = 111L)
        testScheduler.runCurrent()
        malformedRestoreGate.complete(LastGoodRestore(ok = true, modelPick = null, lastGood = null))
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Failed, state.value.assistantModels.feedbackErrorKind)
        assertNull(state.value.assistantModels.feedbackKind)
        assertTrue(state.value.assistantModels.clearReconcilePending)
        fakeApi.overrideLastGood = null
    }

    @Test
    fun coordinator_round37AuditRegressions() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val lock = Any()
        val fakeApi = FakeModelsAssistantManagement()
        val sessA = Session(
            machineId = "mac-a",
            sessionId = "sess-r37-a",
            title = "Default A",
            assistant = true,
            manager = null,
            agent = "codex",
            launcher = "codex",
            permissionMode = "bypassPermissions",
            modelPick = ModelPick(launcher = "codex", model = null, effort = null, pinned = false),
        )
        val sessMgrB = Session(
            machineId = "mac-b",
            sessionId = "sess-r37-b",
            title = "Explicit B",
            assistant = true,
            manager = "mgr-b",
            agent = "codex",
            launcher = "codex",
            permissionMode = "bypassPermissions",
            modelPick = ModelPick(launcher = "codex", model = "gpt-5.4", effort = "high", pinned = false),
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r37-m", ConnectionState.Online),
                hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.PICK_PIN, PersonaModelPanel.SEGMENTS),
                machines = listOf(
                    Machine(id = "mac-a", name = "Mac A", online = true, manager = "mgr-a"),
                    Machine(id = "mac-b", name = "Mac B", online = true, manager = "mgr-b"),
                ),
                sessions = listOf(sessA, sessMgrB),
                mainAssistantSessionId = sessA.sessionId,
                selectedAssistantSessionKey = sessA.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 375L),
            ),
        )
        val runtime = persona.spacepro.state.SpatialHubRuntime(hubStorageLock = lock).apply {
            lifecycleGen = 375L
        }
        var nextSessionsSnapshot: List<Session> = listOf(sessA, sessMgrB)
        runtime.activeChatTransport = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> = nextSessionsSnapshot
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        val discovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        var currentDefault: String? = "mgr-a"
        val forceRestoreOutcomes = ArrayDeque<persona.spacepro.state.SessionReconcileOutcome>()
        var restoreReconcileCalls = 0
        val observedGuards = mutableListOf<persona.spacepro.state.ExpectedSupersededPick?>()
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = scope,
            currentGenLocked = { 375L },
            activeScopeLocked = { scope },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = discovery,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            recordCommittedSessionModelPickWithGuardLocked = runtime::recordCommittedSessionModelPickWithGuardLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            reconcileAuthoritativeSession = { gen, key, mgr, eff, epoch ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = epoch,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                )
            },
            reconcileClearedSession = { gen, key, mgr, eff, epoch, expectedCleared ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = epoch,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                    expectedClearedPick = expectedCleared,
                )
            },
            reconcileRestoredSession = { gen, key, mgr, eff, epoch, expectedSuperseded ->
                restoreReconcileCalls++
                observedGuards += expectedSuperseded
                val forced = forceRestoreOutcomes.removeFirstOrNull()
                forced ?: runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = epoch,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                    expectedSupersededPick = expectedSuperseded,
                )
            },
        ).apply {
            assistantManagementOverride = fakeApi
            defaultManagerIdOverride = { currentDefault }
        }
        coordinator.refresh(expectedHubGen = 375L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.loaded)

        // 1. R37-P2-1: parseDefaultManagerId resolves uniquely flagged `default: true` and rejects ambiguous rosters!
        val flaggedObj = persona.core.contracts.JsonCodec.parseToJsonElement(
            """{"managers":[{"id":"mgr-b","online":true},{"id":"mgr-a","default":true,"online":true}]}""",
        ) as kotlinx.serialization.json.JsonObject
        assertEquals("mgr-a", coordinator.parseDefaultManagerId(flaggedObj))
        val dupDefaultObj = persona.core.contracts.JsonCodec.parseToJsonElement(
            """{"managers":[{"id":"mgr-a","default":true},{"id":"mgr-b","default":true}]}""",
        ) as kotlinx.serialization.json.JsonObject
        assertTrue(runCatching { coordinator.parseDefaultManagerId(dupDefaultObj) }.exceptionOrNull().let { it is HubFailure && it.kind == HubError.Protocol })

        // 2. R37-P2-13: Rolled-back first-turn switch (`epoch=3`, no active non-root segment) MUST retain clearReconcilePending=true!
        assertFalse(coordinator.parseHasActiveNonRootSegment("""{"epoch":3}"""))
        assertFalse(coordinator.parseHasActiveNonRootSegment("""{"epoch":3,"active_ordinal":1,"fresh_sessions":[{"ordinal":1}]}"""))
        assertTrue(coordinator.parseHasActiveNonRootSegment("""{"epoch":3,"active_ordinal":2}"""))
        assertTrue(coordinator.parseHasActiveNonRootSegment("""{"epoch":2,"last_auto_fresh_segment":2}"""))
        assertTrue(coordinator.parseHasActiveNonRootSegment("""{"epoch":3,"fresh_sessions":[{"ordinal":2}]}"""))
        coordinator.activeNonRootSegmentOverride = { false }
        coordinator.clearModelPick(expectedHubGen = 375L)
        advanceUntilIdle()
        // Even though fakeApi.conversationSwitchState returns epoch=3, without non-root segment evidence clear stays pending!
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Once hub delivers null pick, clear resolves cleanly!
        nextSessionsSnapshot = listOf(sessA.copy(modelPick = null), sessMgrB)
        coordinator.refresh(expectedHubGen = 375L)
        advanceUntilIdle()
        coordinator.activeNonRootSegmentOverride = null
        assertFalse(state.value.assistantModels.clearReconcilePending)

        // 3. R37-P2-14: Repeated epoch rotation (E1 -> E2 -> E3) advances E2 clearOperationSeqByScope so cancelling
        // suspended E2 rotated-clear job NEVER resurrects the retired token on a later refresh!
        val pickE = ModelPick(launcher = "claude", model = "claude-opus-4-6")
        state.value = state.value.copy(sessions = listOf(sessA.copy(modelPick = pickE), sessMgrB))
        nextSessionsSnapshot = state.value.sessions
        coordinator.refresh(expectedHubGen = 375L)
        advanceUntilIdle()
        val clearGateE1 = CompletableDeferred<Unit>()
        fakeApi.clearModelPickGate = clearGateE1
        coordinator.clearModelPick(expectedHubGen = 375L)
        testScheduler.runCurrent()
        // Rotate E1 -> E2 while clear is suspended; then finish E1 clear with hub still echoing pickE (deferred to E2)!
        coordinator.onManagersRosterInvalidated(375L)
        coordinator.refresh(expectedHubGen = 375L)
        advanceUntilIdle()
        clearGateE1.complete(Unit)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Rotate E2 -> E3 AND deliver cleared null pick -> token retires cleanly!
        coordinator.onManagersRosterInvalidated(375L)
        nextSessionsSnapshot = listOf(sessA.copy(modelPick = null), sessMgrB)
        coordinator.refresh(expectedHubGen = 375L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        // Subsequent refresh MUST NOT resurrect clearReconcilePending!
        coordinator.refresh(expectedHubGen = 375L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)

        // 4. R37-P2-15: Full snapshot started AFTER restoreLastGoodModel (from null before-image) returning kept
        // `modelPick = null` MUST be protected by overlayUnreplayedLocalModelPicksLocked AND excluded from coveredKeys!
        state.value = state.value.copy(sessions = listOf(sessA.copy(modelPick = null), sessMgrB))
        nextSessionsSnapshot = state.value.sessions
        coordinator.refresh(expectedHubGen = 375L)
        advanceUntilIdle()
        val restoredPick = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium")
        forceRestoreOutcomes.addLast(persona.spacepro.state.SessionReconcileOutcome.Failed)
        coordinator.restoreLastGoodModel(expectedHubGen = 375L)
        advanceUntilIdle()
        assertEquals(restoredPick, state.value.sessions.first { it.key == sessA.key }.modelPick)
        // Full snapshot started AFTER restore still echoes kept `modelPick = null`!
        val protectedKeys = mutableSetOf<SessionKey>()
        val overlaid = synchronized(lock) {
            val fullSnapStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startLocalSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessA.copy(modelPick = null), sessMgrB),
                startLocalPickSeqs = startLocalSeqs,
                observedDefaultManager = discovery.observedManagerLocked(375L),
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(375L),
                defaultOwnershipInvalidated = discovery.isOwnershipInvalidatedLocked(375L),
                fullSnapshotStartSeq = fullSnapStart,
                protectedBeforeImageKeysOut = protectedKeys,
            )
            val covered = out.map { it.key }.toSet() - protectedKeys
            runtime.recordFullSessionsSnapshotCommittedLocked(fullSnapStart, covered)
            out
        }
        assertEquals(restoredPick, overlaid.first { it.key == sessA.key }.modelPick)
        assertTrue(sessA.key in protectedKeys)
        // Deferred restore was requeued on Failed; once hub converges to restoredPick, refresh drains cleanly!
        val callsBeforeDrain = restoreReconcileCalls
        nextSessionsSnapshot = listOf(sessA.copy(modelPick = restoredPick), sessMgrB)
        coordinator.refresh(expectedHubGen = 375L)
        advanceUntilIdle()
        assertTrue(restoreReconcileCalls > callsBeforeDrain)
        assertEquals(restoredPick, state.value.sessions.first { it.key == sessA.key }.modelPick)

        // 5. R37-P2-16: Ownership invalidation before restore response returns queues guarded deferred entry WITHOUT
        // launching redundant immediate reconciliation that would overwrite the guard with null!
        state.value = state.value.copy(sessions = listOf(sessA.copy(modelPick = null), sessMgrB))
        nextSessionsSnapshot = state.value.sessions
        coordinator.refresh(expectedHubGen = 375L)
        advanceUntilIdle()
        val restoreInvGate = CompletableDeferred<LastGoodRestore?>()
        fakeApi.restoreLastGoodGate = restoreInvGate
        val callsBeforeInv = restoreReconcileCalls
        observedGuards.clear()
        coordinator.restoreLastGoodModel(expectedHubGen = 375L)
        testScheduler.runCurrent()
        // Invalidate ownership BEFORE restore completes!
        coordinator.onManagersRosterInvalidated(375L)
        restoreInvGate.complete(
            LastGoodRestore(
                ok = true,
                modelPick = restoredPick,
                lastGood = LastGoodSpec(
                    spec = ExecutionSpec(runtime = "claude", channel = "default", model = "claude-sonnet-4-6", effort = "medium"),
                    launcher = "claude",
                    machine = "mac-a",
                    at = "2026-12-22T01:00:00Z",
                ),
            ),
        )
        advanceUntilIdle()
        // Immediate reconcile was skipped (queued deferred directly with ExpectedSupersededPick(null))!
        assertEquals(callsBeforeInv, restoreReconcileCalls)
        // Rediscovery refresh drains the queued deferred entry WITH ExpectedSupersededPick(null) preserved!
        coordinator.refresh(expectedHubGen = 375L)
        advanceUntilIdle()
        assertEquals(callsBeforeInv + 1, restoreReconcileCalls)
        assertEquals(persona.spacepro.state.ExpectedSupersededPick(null), observedGuards.lastOrNull())

        // 6. R37-P2-17: Launcherless model_pick is rejected by BOTH parseRestoreLastGoodResponse AND restoreLastGoodModel!
        val launcherlessJson = """{"ok":true,"model_pick":{"launcher":"","model":"gpt-5.4","effort":"high"}}"""
        assertTrue(
            runCatching { coordinator.parseRestoreLastGoodResponse(launcherlessJson) }
                .exceptionOrNull()
                .let { it is HubFailure && it.kind == HubError.Protocol },
        )
        val launcherlessGate = CompletableDeferred<LastGoodRestore?>()
        fakeApi.restoreLastGoodGate = launcherlessGate
        coordinator.restoreLastGoodModel(expectedHubGen = 375L)
        testScheduler.runCurrent()
        launcherlessGate.complete(LastGoodRestore(ok = true, modelPick = ModelPick(launcher = "", model = "gpt-5.4")))
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Failed, state.value.assistantModels.feedbackErrorKind)

        // 7. R37-P2-18: parseModelPickMutationResponse rejects missing ok, ok=false, missing model_pick, blank launcher, and mismatched pinned!
        val badPickBodies = listOf(
            """{"model_pick":{"launcher":"claude","model":"claude-sonnet-4-6"}}""",
            """{"ok":false,"model_pick":{"launcher":"claude","model":"claude-sonnet-4-6"}}""",
            """{"ok":true}""",
            """{"ok":true,"model_pick":{"launcher":" ","model":"claude-sonnet-4-6"}}""",
            """{"ok":true,"model_pick":{"launcher":"claude","model":"claude-sonnet-4-6","pinned":false}}""",
        )
        for ((idx, body) in badPickBodies.withIndex()) {
            val expectedPin = if (idx == 4) true else null
            val err = runCatching { coordinator.parseModelPickMutationResponse(body, expectedPinned = expectedPin) }.exceptionOrNull()
            assertTrue("Expected Protocol error for $body but got $err", err is HubFailure && err.kind == HubError.Protocol)
        }
        val goodPick = coordinator.parseModelPickMutationResponse(
            """{"ok":true,"model_pick":{"launcher":"claude","model":"claude-sonnet-4-6","pinned":true}}""",
            expectedPinned = true,
        )
        assertEquals("claude", goodPick.launcher)
        assertTrue(goodPick.pinned)

        // 8. R37-P2-19: Mismatched operation_id or malformed 2xx switch receipt throws SpatialUncertainSwitchReceiptException
        // and RETAINS pendingSwitch with identical operationId + expectedEpoch for idempotent retry!
        assertTrue(
            runCatching {
                coordinator.parseConversationSwitchSubmitPhase(
                    """{"operation_id":"op-other","phase":"preparing","epoch":3}""",
                    expectedOperationId = "op-expected",
                )
            }.exceptionOrNull() is persona.spacepro.state.SpatialUncertainSwitchReceiptException,
        )
        assertTrue(
            runCatching {
                coordinator.parseConversationSwitchSubmitPhase("""not-json""", expectedOperationId = "op-expected")
            }.exceptionOrNull() is persona.spacepro.state.SpatialUncertainSwitchReceiptException,
        )
        state.value = state.value.copy(sessions = listOf(sessA.copy(launcher = "codex", modelPick = ModelPick(launcher = "codex", model = "gpt-5.4")), sessMgrB))
        nextSessionsSnapshot = state.value.sessions
        coordinator.refresh(expectedHubGen = 375L)
        advanceUntilIdle()
        fakeApi.switchStateSupervisionRequired = false
        coordinator.applyModelPick("claude", "claude-sonnet-4-6", "medium", expectedHubGen = 375L)
        advanceUntilIdle()
        val preparedSw = state.value.assistantModels.pendingSwitch!!
        coordinator.submitConversationSwitchReceiptOverride = { _, _ -> "op-wrong" to "preparing" }
        coordinator.confirmPendingSwitch(expectedOperationId = preparedSw.request.operationId, expectedHubGen = 375L)
        advanceUntilIdle()
        coordinator.submitConversationSwitchReceiptOverride = null
        // pendingSwitch MUST be retained with identical operationId & expectedEpoch!
        assertEquals(preparedSw.request.operationId, state.value.assistantModels.pendingSwitch?.request?.operationId)
        assertEquals(preparedSw.request.expectedEpoch, state.value.assistantModels.pendingSwitch?.request?.expectedEpoch)
        coordinator.cancelPendingSwitch(expectedHubGen = 375L)

        // 9. R37-P2-20: Explicit non-default manager B succeeds with switch prep & confirmation even when hub-level SEGMENTS is absent!
        state.value = state.value.copy(
            hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.PICK_PIN),
            selectedAssistantSessionKey = sessMgrB.key,
        )
        coordinator.refresh(expectedHubGen = 375L)
        advanceUntilIdle()
        coordinator.applyModelPick("claude", "claude-sonnet-4-6", "medium", expectedHubGen = 375L)
        advanceUntilIdle()
        val mgrBPending = state.value.assistantModels.pendingSwitch
        assertNotNull(mgrBPending)
        val submitsBeforeB = fakeApi.submittedSwitchOpIds.size
        coordinator.confirmPendingSwitch(expectedOperationId = mgrBPending!!.request.operationId, expectedHubGen = 375L)
        advanceUntilIdle()
        assertEquals(submitsBeforeB + 1, fakeApi.submittedSwitchOpIds.size)
        assertEquals(SpatialAssistantModelsNoticeKind.SwitchSubmitted, state.value.assistantModels.feedbackKind)

        // 10. R37-P2-21: Typed passthrough qualifiers (`vendor/m`, `m[1m]`) with default catalog row `m` are preserved
        // verbatim in BOTH resolveInitialModelDraft and resolveSubmissionModelAndEffort, while default pill omits wire model!
        val catalogWithDefault = LauncherModels(
            agent = "claude",
            models = listOf(AgentModel(id = "m", name = "M Default", isDefault = true)),
        )
        assertEquals("" to "vendor/m", SpatialAssistantModelsModel.resolveInitialModelDraft("vendor/m", catalogWithDefault.models, allowTypedModels = true))
        assertEquals("" to "m[1m]", SpatialAssistantModelsModel.resolveInitialModelDraft("m[1m]", catalogWithDefault.models, allowTypedModels = true))
        val subVendor = SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
            launcherModels = catalogWithDefault,
            offeredModels = catalogWithDefault.models,
            allowTypedModels = true,
            draftModelId = "",
            customModelInput = "vendor/m",
            draftEffort = "",
            savedPickModel = null,
            savedPickEffort = null,
        )
        assertEquals("vendor/m", subVendor.model)
        val subContext = SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
            launcherModels = catalogWithDefault,
            offeredModels = catalogWithDefault.models,
            allowTypedModels = true,
            draftModelId = "",
            customModelInput = "m[1m]",
            draftEffort = "",
            savedPickModel = null,
            savedPickEffort = null,
        )
        assertEquals("m[1m]", subContext.model)
        val subDefaultPill = SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
            launcherModels = catalogWithDefault,
            offeredModels = catalogWithDefault.models,
            allowTypedModels = true,
            draftModelId = "m",
            customModelInput = "",
            draftEffort = "",
            savedPickModel = null,
            savedPickEffort = null,
        )
        assertNull(subDefaultPill.model)

        // 11. R37-P2-22: formatLastGoodSummary uses live ExecutionSpec (`runtime / channel · model · effort`), and
        // legacy LastGoodSpec missing runtime/channel is rejected as non-restorable with NoLastGood (0 POSTs)!
        val modernLg = LastGoodSpec(
            spec = ExecutionSpec(runtime = "claude", channel = "anthropic", model = "claude-sonnet-4-6", effort = "medium"),
            launcher = "",
            machine = "mac-a",
            at = "2026-12-22T01:00:00Z",
        )
        assertTrue(SpatialAssistantModelsModel.isRestorableLastGood(modernLg))
        assertEquals("claude / anthropic · claude-sonnet-4-6 · medium", SpatialAssistantModelsModel.formatLastGoodSummary(modernLg))
        val legacyLg = LastGoodSpec(
            spec = ExecutionSpec(runtime = null, channel = null, model = "claude-sonnet-4-6", effort = "medium"),
            launcher = "claude",
            machine = "mac-a",
            at = "2026-12-20T00:00:00Z",
        )
        assertFalse(SpatialAssistantModelsModel.isRestorableLastGood(legacyLg))
        fakeApi.overrideLastGood = legacyLg
        coordinator.refresh(expectedHubGen = 375L)
        advanceUntilIdle()
        val restoresBeforeLegacy = fakeApi.restoreLastGoodCalls
        coordinator.restoreLastGoodModel(expectedHubGen = 375L)
        advanceUntilIdle()
        assertEquals(restoresBeforeLegacy, fakeApi.restoreLastGoodCalls)
        assertEquals(SpatialAssistantModelsErrorKind.NoLastGood, state.value.assistantModels.feedbackErrorKind)
        fakeApi.overrideLastGood = null
    }

    @Test
    fun coordinator_round38AuditRegressions() = runTest {
        val lock = Any()
        val sessDefault = Session(
            machineId = "mac-a",
            sessionId = "s-r38-def",
            title = "R38 Default",
            manager = null,
            launcher = "claude",
            modelPick = null,
            assistant = true,
        )
        val sessExplicitA = Session(
            machineId = "mac-a",
            sessionId = "s-r38-exp-a",
            title = "R38 Explicit A",
            manager = "mgr-a",
            launcher = "claude",
            modelPick = ModelPick(launcher = "claude", model = "claude-opus-4-6"),
            assistant = true,
        )
        val sessDefaultSwitch = Session(
            machineId = "mac-a",
            sessionId = "s-r38-sw",
            title = "R38 Switch",
            manager = null,
            agent = "codex",
            launcher = "codex",
            modelPick = ModelPick(launcher = "codex", model = "gpt-5.4"),
            assistant = true,
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r38m", ConnectionState.Online),
                hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.PICK_PIN, PersonaModelPanel.SEGMENTS),
                sessions = listOf(sessDefault, sessExplicitA, sessDefaultSwitch),
                mainAssistantSessionId = sessDefault.sessionId,
                selectedAssistantSessionKey = sessDefault.key,
                machines = listOf(Machine(id = "mac-a", name = "Mac A", online = true, manager = "mgr-a")),
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 385L),
            ),
        )
        val discovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        val runtime = persona.spacepro.state.SpatialHubRuntime(hubStorageLock = lock).apply {
            lifecycleGen = 385L
        }
        var nextSessionsSnapshot: List<Session> = state.value.sessions
        runtime.activeChatTransport = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> = nextSessionsSnapshot
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        val fakeApi = FakeModelsAssistantManagement()
        var currentDefault: String? = "mgr-a"
        val forceRestoreOutcomes = ArrayDeque<persona.spacepro.state.SessionReconcileOutcome>()
        val observedRestoreManagers = mutableListOf<String?>()
        val observedRestoreGuards = mutableListOf<persona.spacepro.state.ExpectedSupersededPick?>()
        var restoreReconcileCalls = 0
        var genericReconcileCalls = 0
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = this,
            currentGenLocked = { 385L },
            activeScopeLocked = { this },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = discovery,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            recordCommittedSessionModelPickWithGuardLocked = runtime::recordCommittedSessionModelPickWithGuardLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            reconcileAuthoritativeSession = { gen, key, mgr, eff, epoch ->
                genericReconcileCalls++
                val forced = forceRestoreOutcomes.removeFirstOrNull()
                forced ?: runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = epoch,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                )
            },
            reconcileClearedSession = { gen, key, mgr, eff, epoch, expectedCleared ->
                val forced = forceRestoreOutcomes.removeFirstOrNull()
                forced ?: runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = epoch,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                    expectedClearedPick = expectedCleared,
                )
            },
            reconcileRestoredSession = { gen, key, mgr, eff, epoch, expectedSuperseded ->
                restoreReconcileCalls++
                observedRestoreManagers += mgr
                observedRestoreGuards += expectedSuperseded
                val forced = forceRestoreOutcomes.removeFirstOrNull()
                forced ?: runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = epoch,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                    expectedSupersededPick = expectedSuperseded,
                )
            },
        ).apply {
            assistantManagementOverride = fakeApi
            defaultManagerIdOverride = { currentDefault }
        }
        coordinator.refresh(expectedHubGen = 385L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.loaded)

        // 1. R38-P2-4: parseDefaultManagerRoster rejects duplicate manager IDs even when only one carries `default: true`!
        val dupIdObj = persona.core.contracts.JsonCodec.parseToJsonElement(
            """{"managers":[{"id":"mgr-a","default":true,"online":true},{"id":"mgr-a","default":false,"online":false}]}""",
        ) as kotlinx.serialization.json.JsonObject
        assertTrue(
            runCatching { coordinator.parseDefaultManagerRoster(dupIdObj) }
                .exceptionOrNull()
                .let { it is HubFailure && it.kind == HubError.Protocol },
        )
        val validRosterObj = persona.core.contracts.JsonCodec.parseToJsonElement(
            """{"default":"mgr-b","managers":[{"id":"mgr-a","online":true,"assistant_segments":false},{"id":"mgr-b","default":true,"online":true,"assistant_segments":true}]}""",
        ) as kotlinx.serialization.json.JsonObject
        val (parsedDef, parsedSegs) = coordinator.parseDefaultManagerRoster(validRosterObj)
        assertEquals("mgr-b", parsedDef)
        assertEquals(mapOf("mgr-a" to false, "mgr-b" to true), parsedSegs)

        // 2. R38-P2-7: Real non-root switch returning `{"epoch":2,"enabled":true,"fresh_sessions":[]}` or `null` is recognized!
        assertTrue(coordinator.parseHasActiveNonRootSegment("""{"epoch":2,"enabled":true,"fresh_sessions":[]}"""))
        assertTrue(coordinator.parseHasActiveNonRootSegment("""{"epoch":2,"enabled":true,"fresh_sessions":null}"""))
        // Rolled-back first-turn switch omits `fresh_sessions` and remains false!
        assertFalse(coordinator.parseHasActiveNonRootSegment("""{"epoch":3,"enabled":true}"""))
        assertFalse(coordinator.parseHasActiveNonRootSegment("""{"epoch":3,"enabled":true,"fresh_sessions":[{"ordinal":1}]}"""))

        // 3. R38-P2-8: Clear retires prior restore's before-image guard so later full snapshots reporting null do NOT re-overlay P!
        val restoredPick = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium")
        forceRestoreOutcomes.addLast(persona.spacepro.state.SessionReconcileOutcome.Failed)
        coordinator.restoreLastGoodModel(expectedHubGen = 385L)
        advanceUntilIdle()
        assertEquals(restoredPick, state.value.sessions.first { it.key == sessDefault.key }.modelPick)
        // Now clearModelPick succeeds while its targeted reconcile ALSO fails!
        forceRestoreOutcomes.addLast(persona.spacepro.state.SessionReconcileOutcome.Failed)
        coordinator.clearModelPick(expectedHubGen = 385L)
        advanceUntilIdle()
        val protectedAfterClear = mutableSetOf<SessionKey>()
        val overlaidAfterClear = synchronized(lock) {
            val snapStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDefault.copy(modelPick = null), sessExplicitA, sessDefaultSwitch),
                startLocalPickSeqs = startSeqs,
                observedDefaultManager = discovery.observedManagerLocked(385L),
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(385L),
                defaultOwnershipInvalidated = discovery.isOwnershipInvalidatedLocked(385L),
                fullSnapshotStartSeq = snapStart,
                protectedBeforeImageKeysOut = protectedAfterClear,
            )
            out
        }
        assertNull(overlaidAfterClear.first { it.key == sessDefault.key }.modelPick)
        assertFalse(sessDefault.key in protectedAfterClear)
        // Settle clearReconcilePending cleanly before next scenario!
        nextSessionsSnapshot = listOf(sessDefault.copy(modelPick = null), sessExplicitA, sessDefaultSwitch)
        coordinator.refresh(expectedHubGen = 385L)
        advanceUntilIdle()

        // 4. R38-P2-9: Deferred restore for untagged session S (`manager = null`) drained during refresh of explicit session T (`manager = "mgr-a"`)
        // MUST pass S's originating `expectedManager = null` (NOT T's `"mgr-a"`!) and apply S's restored pick!
        forceRestoreOutcomes.addLast(persona.spacepro.state.SessionReconcileOutcome.Failed)
        coordinator.restoreLastGoodModel(expectedHubGen = 385L)
        advanceUntilIdle()
        observedRestoreManagers.clear()
        // Switch UI selection to explicitly stamped session T on mgr-a and refresh while hub returns restored pick for S!
        val liveRestoredS = sessDefault.copy(modelPick = restoredPick)
        nextSessionsSnapshot = listOf(liveRestoredS, sessExplicitA, sessDefaultSwitch)
        state.value = state.value.copy(
            sessions = listOf(sessDefault.copy(modelPick = null), sessExplicitA, sessDefaultSwitch),
            selectedAssistantSessionKey = sessExplicitA.key,
        )
        coordinator.refresh(expectedHubGen = 385L)
        advanceUntilIdle()
        assertEquals(listOf<String?>(null), observedRestoreManagers)
        assertEquals(restoredPick, state.value.sessions.first { it.key == sessDefault.key }.modelPick)

        // 5. R38-P2-10: Concurrent live-pick change + ownership invalidation during restore skips immediate obsolete-epoch reconcile!
        state.value = state.value.copy(
            sessions = listOf(sessDefault.copy(modelPick = null), sessExplicitA, sessDefaultSwitch),
            selectedAssistantSessionKey = sessDefault.key,
        )
        nextSessionsSnapshot = state.value.sessions
        coordinator.refresh(expectedHubGen = 385L)
        advanceUntilIdle()
        val restoreGate = CompletableDeferred<LastGoodRestore?>()
        fakeApi.restoreLastGoodGate = restoreGate
        val genericBefore = genericReconcileCalls
        val restoreBefore = restoreReconcileCalls
        coordinator.restoreLastGoodModel(expectedHubGen = 385L)
        testScheduler.runCurrent()
        // Invalidate default ownership AND deliver a concurrent WS live pick C before restore finishes!
        // Gate default-manager rediscovery so the follow-up refresh suspends until we release it!
        val pickC = ModelPick(launcher = "codex", model = "gpt-5.4")
        val rediscoverGate = CompletableDeferred<String?>()
        coordinator.defaultManagerIdOverride = { rediscoverGate.await() }
        coordinator.onManagersRosterInvalidated(385L)
        state.value = state.value.copy(
            sessions = state.value.sessions.map { if (it.key == sessDefault.key) it.copy(modelPick = pickC) else it },
        )
        restoreGate.complete(
            LastGoodRestore(
                ok = true,
                modelPick = restoredPick,
                lastGood = LastGoodSpec(
                    spec = ExecutionSpec(runtime = "claude", channel = "default", model = "claude-sonnet-4-6", effort = "medium"),
                    launcher = "claude",
                    machine = "mac-a",
                    at = "2026-12-22T02:00:00Z",
                ),
            ),
        )
        advanceUntilIdle()
        // Zero immediate obsolete-epoch reconcile calls (neither generic nor restore) while rediscovery is pending!
        assertEquals(genericBefore, genericReconcileCalls)
        assertEquals(restoreBefore, restoreReconcileCalls)
        // Releasing rediscovery lets the follow-up refresh drain the queued Generic entry cleanly ONCE!
        nextSessionsSnapshot = listOf(sessDefault.copy(modelPick = pickC), sessExplicitA, sessDefaultSwitch)
        coordinator.defaultManagerIdOverride = { currentDefault }
        rediscoverGate.complete(currentDefault)
        advanceUntilIdle()
        assertEquals(genericBefore + 1, genericReconcileCalls)
        assertEquals(restoreBefore, restoreReconcileCalls)

        // 6. R38-P2-11: Strict manual ModelPick parser rejects mistyped optional fields (`pinned:"true"`, `model:17`)!
        val badOptionalPick = """{"ok":true,"model_pick":{"launcher":"claude","pinned":"true","model":17}}"""
        assertTrue(
            runCatching { coordinator.parseModelPickMutationResponse(badOptionalPick, expectedPinned = false) }
                .exceptionOrNull()
                .let { it is HubFailure && it.kind == HubError.Protocol },
        )
        val badRestorePick = """{"ok":true,"model_pick":{"launcher":"claude","pinned":"true","model":17},"last_good":{"spec":{"runtime":"claude","channel":"default"}}}"""
        assertTrue(
            runCatching { coordinator.parseRestoreLastGoodResponse(badRestorePick) }
                .exceptionOrNull()
                .let { it is HubFailure && it.kind == HubError.Protocol },
        )

        // 7. R38-P2-12: Default-manager handover A -> B with live `assistant_segments=true` enables switch WITHOUT WS reconnect,
        // and `invalidateOwnershipLocked` clears stale cached segments and fences pre-invalidation discovery seqs!
        state.value = state.value.copy(
            hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.PICK_PIN), // WS hello lacked SEGMENTS (from A)!
            machines = listOf(Machine(id = "mac-a", name = "Mac A", online = true, manager = "mgr-b")),
            selectedAssistantSessionKey = sessDefaultSwitch.key,
        )
        currentDefault = "mgr-b"
        coordinator.onManagersRosterInvalidated(385L)
        val staleSeq = synchronized(lock) { discovery.nextSeqLocked() - 1L }
        coordinator.refresh(expectedHubGen = 385L)
        advanceUntilIdle()
        // Record live `/managers` `assistant_segments` for A=false, B=true!
        synchronized(lock) {
            val freshSeq = discovery.nextSeqLocked()
            discovery.recordManagerSegmentsLocked(385L, freshSeq, mapOf("mgr-a" to false, "mgr-b" to true))
            // Pre-invalidation staleSeq MUST NOT overwrite fresh B=true!
            discovery.recordManagerSegmentsLocked(385L, staleSeq, mapOf("mgr-a" to false, "mgr-b" to false))
        }
        assertEquals(true, synchronized(lock) { discovery.managerSegmentsSupportLocked(385L, "mgr-b") })
        fakeApi.switchStateSupervisionRequired = false
        coordinator.applyModelPick("claude", "claude-sonnet-4-6", "medium", expectedHubGen = 385L)
        advanceUntilIdle()
        val swOnB = state.value.assistantModels.pendingSwitch
        assertNotNull(swOnB)
        val submitsBefore = fakeApi.submittedSwitchOpIds.size
        coordinator.confirmPendingSwitch(expectedOperationId = swOnB!!.request.operationId, expectedHubGen = 385L)
        advanceUntilIdle()
        assertEquals(submitsBefore + 1, fakeApi.submittedSwitchOpIds.size)
        assertEquals(SpatialAssistantModelsNoticeKind.SwitchSubmitted, state.value.assistantModels.feedbackKind)
        // Reverse handover B -> A where A has `assistant_segments=false` gates out switch again!
        state.value = state.value.copy(
            machines = listOf(Machine(id = "mac-a", name = "Mac A", online = true, manager = "mgr-a")),
        )
        currentDefault = "mgr-a"
        coordinator.onManagersRosterInvalidated(385L)
        assertNull(synchronized(lock) { discovery.managerSegmentsSupportLocked(385L, "mgr-b") })
        coordinator.refresh(expectedHubGen = 385L)
        advanceUntilIdle()
        synchronized(lock) {
            discovery.recordManagerSegmentsLocked(385L, discovery.nextSeqLocked(), mapOf("mgr-a" to false, "mgr-b" to true))
        }
        coordinator.applyModelPick("claude", "claude-sonnet-4-6", "medium", expectedHubGen = 385L)
        advanceUntilIdle()
        assertNull(state.value.assistantModels.pendingSwitch)
        assertEquals(SpatialAssistantModelsErrorKind.SwitchUnsupported, state.value.assistantModels.feedbackErrorKind)

        // 8. R38-P2-13 & R38-P2-14: Unified exact catalog matcher prevents fuzzy collapse on passthrough->fixed AND keeps efforts aligned!
        val listedDefaultM = LauncherModels(
            agent = "claude",
            modelPolicy = "passthrough",
            effortRule = "listed",
            models = listOf(AgentModel(id = "m", name = "M", isDefault = true, efforts = listOf("high"))),
        )
        // Typing `vendor/m` under passthrough: resolveCatalogModelForDraft returns null (no bogus `high` effort pill!)
        assertNull(
            SpatialAssistantModelsModel.resolveCatalogModelForDraft(
                offeredModels = listedDefaultM.models,
                cleanCustomInput = "vendor/m",
                cleanDraftModel = "",
                isLauncherLocked = false,
            ),
        )
        assertNull(
            SpatialAssistantModelsModel.resolveCatalogModelForDraft(
                offeredModels = listedDefaultM.models,
                cleanCustomInput = "m[1m]",
                cleanDraftModel = "",
                isLauncherLocked = false,
            ),
        )
        assertTrue(
            SpatialAssistantModelsModel.selectableEffortsFor(
                launcherModels = listedDefaultM,
                selectedAgentModel = null,
                isTypedCustomModel = true,
            ).isEmpty(),
        )
        // Policy flips to fixed (`allowTypedModels = false`) while `customModelInput = "vendor/m"` / `"m[1m]"` survives:
        // MUST return `unresolvedFixedModel = true` (NEVER fuzzy-collapse onto default row `m` with wire model `null`)!
        val fixedM = listedDefaultM.copy(modelPolicy = "fixed")
        val subFixedVendor = SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
            launcherModels = fixedM,
            offeredModels = fixedM.models,
            allowTypedModels = false,
            draftModelId = "",
            customModelInput = "vendor/m",
            draftEffort = "",
            savedPickModel = null,
            savedPickEffort = null,
        )
        assertTrue(subFixedVendor.unresolvedFixedModel)
        val subFixedContext = SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
            launcherModels = fixedM,
            offeredModels = fixedM.models,
            allowTypedModels = false,
            draftModelId = "",
            customModelInput = "m[1m]",
            draftEffort = "",
            savedPickModel = null,
            savedPickEffort = null,
        )
        assertTrue(subFixedContext.unresolvedFixedModel)

        // 9. R38-P2-15: Models presentation sanitizers redact multiline Cookie headers with quoted values!
        val multilineCookie = "Request failed\nCookie: sid=\"DEMO1\"; session=DEMO2"
        assertEquals("Request failed [redacted]", SpatialAssistantModelsModel.sanitizeDetail(multilineCookie))
        assertEquals("Request failed [redacted]", SpatialAssistantModelsModel.sanitizeModelTarget(multilineCookie))
    }

    @Test
    fun coordinator_round39AuditRegressions() = runTest {
        val lock = Any()
        val runtime = persona.spacepro.state.SpatialHubRuntime(hubStorageLock = lock)
        val fakeApi = FakeModelsAssistantManagement()
        val pickA = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high")
        val pickB = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium")
        val pickLauncherOnly = ModelPick(launcher = "claude")
        val sessExplicit = Session(
            machineId = "mac-a",
            sessionId = "s-r39-exp",
            title = "Explicit",
            assistant = true,
            manager = "mgr-a",
            modelPick = pickA,
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.test",
                    hubId = "hub-r39",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.PICK_PIN, PersonaModelPanel.SEGMENTS),
                machines = listOf(Machine(id = "mac-a", name = "Mac A", online = true, manager = "mgr-a")),
                sessions = listOf(sessExplicit),
                selectedAssistantSessionKey = sessExplicit.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 395L),
            ),
        )
        val discovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        var chatSessionsReturn: List<Session> = listOf(sessExplicit)
        var failChatSessionsWith: Throwable? = null
        val fakeChatTransport = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                failChatSessionsWith?.let { throw it }
                return chatSessionsReturn
            }
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.lifecycleGen = 395L
            runtime.activeChatTransport = fakeChatTransport
        }
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = this,
            currentGenLocked = { 395L },
            activeScopeLocked = { this },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = discovery,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            recordCommittedSessionModelPickWithGuardLocked = runtime::recordCommittedSessionModelPickWithGuardLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            reconcileAuthoritativeSession = { gen, key, mgr, eff, epoch ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = epoch,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                )
            },
            reconcileClearedSession = { gen, key, mgr, eff, epoch, expectedCleared ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = epoch,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                    expectedClearedPick = expectedCleared,
                    isClearReconcile = true,
                )
            },
            reconcileRestoredSession = { gen, key, mgr, eff, epoch, expectedSuperseded ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = gen,
                    sessionKey = key,
                    state = state,
                    expectedManager = mgr,
                    expectedEffectiveManager = eff,
                    expectedDefaultEpoch = epoch,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                    expectedSupersededPick = expectedSuperseded,
                )
            },
        ).apply {
            assistantManagementOverride = fakeApi
            defaultManagerIdOverride = { "mgr-a" }
        }
        coordinator.refresh(expectedHubGen = 395L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.loaded)

        // 1. R39-P2-9: Valid non-root segments at the clear floor (clear_floor_seq present on /items?limit=1)
        // are recognized even when Go omits fresh_sessions!
        assertTrue(coordinator.parseItemsHasClearFloor("""{"items":[],"history":"logical:abc","clear_floor_seq":42}"""))
        assertTrue(coordinator.parseItemsHasClearFloor("""{"items":[],"clear_floor_seq":0}"""))
        assertFalse(coordinator.parseItemsHasClearFloor("""{"items":[],"history":"logical:abc"}"""))
        assertFalse(coordinator.parseItemsHasClearFloor("""{"items":[],"clear_floor_seq":null}"""))
        assertFalse(coordinator.parseItemsHasClearFloor("""{"items":[],"clear_floor_seq":"42"}"""))
        state.value = state.value.copy(sessions = listOf(sessExplicit.copy(modelPick = pickLauncherOnly)))
        chatSessionsReturn = listOf(sessExplicit.copy(modelPick = pickLauncherOnly))
        coordinator.itemsClearFloorOverride = { true }
        coordinator.clearModelPick(expectedHubGen = 395L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertEquals(SpatialAssistantModelsNoticeKind.ModelPickCleared, state.value.assistantModels.feedbackKind)
        coordinator.itemsClearFloorOverride = null

        // 2. R39-P2-10: Restore B from A while fleet lags -> clear B -> stale GET still returning A MUST be rejected!
        state.value = state.value.copy(sessions = listOf(sessExplicit.copy(modelPick = pickA)))
        chatSessionsReturn = listOf(sessExplicit.copy(modelPick = pickA))
        synchronized(lock) { runtime.seedObservedSessionModelPickLocked(sessExplicit.copy(modelPick = pickA)) }
        coordinator.restoreLastGoodModel(expectedHubGen = 395L)
        advanceUntilIdle()
        assertEquals(pickB, state.value.sessions.first { it.key == sessExplicit.key }.modelPick)
        // Clear B while hub GET STILL returns older pre-restore pick A!
        coordinator.clearModelPick(expectedHubGen = 395L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        assertNotEquals(SpatialAssistantModelsNoticeKind.ModelPickCleared, state.value.assistantModels.feedbackKind)
        assertNotEquals(pickA, state.value.sessions.first { it.key == sessExplicit.key }.modelPick)
        // Once hub catches up and returns null, refresh settles cleanly!
        chatSessionsReturn = listOf(sessExplicit.copy(modelPick = null))
        coordinator.refresh(expectedHubGen = 395L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertNull(state.value.sessions.first { it.key == sessExplicit.key }.modelPick)
        // Also verify null -> restore B -> clear B STILL accepts converged null (no liveness bug!)
        chatSessionsReturn = listOf(sessExplicit.copy(modelPick = null))
        coordinator.restoreLastGoodModel(expectedHubGen = 395L)
        advanceUntilIdle()
        assertEquals(pickB, state.value.sessions.first { it.key == sessExplicit.key }.modelPick)
        coordinator.clearModelPick(expectedHubGen = 395L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertEquals(SpatialAssistantModelsNoticeKind.ModelPickCleared, state.value.assistantModels.feedbackKind)
        assertNull(state.value.sessions.first { it.key == sessExplicit.key }.modelPick)

        // 3. R39-P2-11: Delayed restore B after HTTP snapshot null -> B -> null MUST NOT overwrite remote reset!
        val delayedRestoreGate = CompletableDeferred<LastGoodRestore?>()
        fakeApi.restoreLastGoodGate = delayedRestoreGate
        coordinator.restoreLastGoodModel(expectedHubGen = 395L)
        runCurrent()
        // Simulate HTTP snapshot 1 loading B, then remote reset + HTTP snapshot 2 loading null (NO WS row event!)
        synchronized(lock) {
            val rowB = sessExplicit.copy(modelPick = pickB)
            state.value = state.value.copy(sessions = listOf(rowB))
            runtime.observeAuthoritativeSessionsSnapshotLocked(listOf(rowB), setOf(sessExplicit.key))
            val rowNull = sessExplicit.copy(modelPick = null)
            state.value = state.value.copy(sessions = listOf(rowNull))
            runtime.observeAuthoritativeSessionsSnapshotLocked(listOf(rowNull), setOf(sessExplicit.key))
        }
        chatSessionsReturn = listOf(sessExplicit.copy(modelPick = null))
        delayedRestoreGate.complete(LastGoodRestore(ok = true, modelPick = pickB))
        advanceUntilIdle()
        assertNull(state.value.sessions.first { it.key == sessExplicit.key }.modelPick)
        // Subsequent null full snapshot MUST NOT overlay obsolete B!
        val overlaidAfterReset = synchronized(lock) {
            val snapStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessExplicit.copy(modelPick = null)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapStart,
            )
        }
        assertNull(overlaidAfterReset.first().modelPick)

        // 4. R39-P2-12: Ordinary pin attaches before-image guard so a subsequent stale HTTP snapshot cannot revert it!
        val unpinnedPick = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium", pinned = false)
        val pinnedPick = unpinnedPick.copy(pinned = true)
        state.value = state.value.copy(sessions = listOf(sessExplicit.copy(modelPick = unpinnedPick)))
        synchronized(lock) { runtime.seedObservedSessionModelPickLocked(sessExplicit.copy(modelPick = unpinnedPick)) }
        coordinator.toggleModelPickPinned(pinned = true, expectedHubGen = 395L)
        advanceUntilIdle()
        assertEquals(pinnedPick, state.value.sessions.first { it.key == sessExplicit.key }.modelPick)
        val protectedForPin = mutableSetOf<SessionKey>()
        val overlaidAfterPin = synchronized(lock) {
            val snapStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked() // started AFTER pin committed!
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessExplicit.copy(modelPick = unpinnedPick)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapStart,
                protectedBeforeImageKeysOut = protectedForPin,
            )
        }
        assertEquals(pinnedPick, overlaidAfterPin.first().modelPick)
        assertTrue(sessExplicit.key in protectedForPin)
        // Once hub delivers converged pinned row, before-image guard retires cleanly!
        val convergedPin = synchronized(lock) {
            val snapStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessExplicit.copy(modelPick = pinnedPick)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapStart,
            )
        }
        assertEquals(pinnedPick, convergedPin.first().modelPick)

        // 5. R39-P2-13: Authoritative converged snapshot retires pending clear banner without manual refresh!
        state.value = state.value.copy(sessions = listOf(sessExplicit.copy(modelPick = pickA)))
        chatSessionsReturn = listOf(sessExplicit.copy(modelPick = pickA))
        coordinator.clearModelPick(expectedHubGen = 395L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        assertEquals(SpatialAssistantModelsErrorKind.Failed, state.value.assistantModels.feedbackErrorKind)
        // Stale full snapshot echoing pickA MUST keep clearReconcilePending = true!
        synchronized(lock) {
            val staleRow = sessExplicit.copy(modelPick = pickA)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 395L,
                sessions = listOf(staleRow),
                coveredKeys = setOf(sessExplicit.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            )
        }
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Converged full snapshot delivering null MUST retire banner & emit ModelPickCleared immediately!
        synchronized(lock) {
            val convergedRow = sessExplicit.copy(modelPick = null)
            state.value = state.value.copy(sessions = listOf(convergedRow))
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 395L,
                sessions = listOf(convergedRow),
                coveredKeys = setOf(sessExplicit.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            )
        }
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertNull(state.value.assistantModels.feedbackErrorKind)
        assertEquals(SpatialAssistantModelsNoticeKind.ModelPickClearConfirmed, state.value.assistantModels.feedbackKind)

        // 6. R39-P2-14: Targeted single-session lookup succeeds even when full chatTransport.sessions() exceeds 16 MiB!
        state.value = state.value.copy(sessions = listOf(sessExplicit.copy(modelPick = pickA)))
        failChatSessionsWith = HubFailure(HubError.Protocol, code = "snapshot_page_too_large", retryable = false)
        var targetedLookupKeys = mutableListOf<SessionKey>()
        runtime.singleSessionFetchOverrideForTest = { key ->
            targetedLookupKeys += key
            listOf(sessExplicit.copy(modelPick = null))
        }
        coordinator.clearModelPick(expectedHubGen = 395L)
        advanceUntilIdle()
        assertEquals(listOf(sessExplicit.key), targetedLookupKeys)
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertEquals(SpatialAssistantModelsNoticeKind.ModelPickCleared, state.value.assistantModels.feedbackKind)
        assertNull(state.value.sessions.first { it.key == sessExplicit.key }.modelPick)
        runtime.singleSessionFetchOverrideForTest = null
        failChatSessionsWith = null

        // 7. R39-P2-15: Saved qualified model (`vendor/m`, `m[1m]`) is NEVER fuzzy-collapsed onto default row `m`
        // when reopening under fixed policy (`allowTypedModels = false`)!
        val fixedCatalog = LauncherModels(
            agent = "claude",
            modelPolicy = "fixed",
            effortRule = "listed",
            models = listOf(AgentModel(id = "m", name = "M", isDefault = true, efforts = listOf("low", "high"))),
        )
        val (initVendorDraft, initVendorCustom) = SpatialAssistantModelsModel.resolveInitialModelDraft(
            savedModel = "vendor/m",
            offeredModels = fixedCatalog.models,
            allowTypedModels = false,
            catalogLoading = false,
        )
        assertEquals("vendor/m", initVendorDraft)
        assertEquals("", initVendorCustom)
        assertNull(
            SpatialAssistantModelsModel.resolveCatalogModelForDraft(
                offeredModels = fixedCatalog.models,
                cleanCustomInput = initVendorCustom,
                cleanDraftModel = initVendorDraft,
                isLauncherLocked = false,
            ),
        )
        val subVendor = SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
            launcherModels = fixedCatalog,
            offeredModels = fixedCatalog.models,
            allowTypedModels = false,
            draftModelId = initVendorDraft,
            customModelInput = initVendorCustom,
            draftEffort = "high",
            savedPickModel = "vendor/m",
            savedPickEffort = "low",
        )
        assertTrue(subVendor.unresolvedFixedModel)

        val (initCtxDraft, initCtxCustom) = SpatialAssistantModelsModel.resolveInitialModelDraft(
            savedModel = "m[1m]",
            offeredModels = fixedCatalog.models,
            allowTypedModels = false,
            catalogLoading = false,
        )
        assertEquals("m[1m]", initCtxDraft)
        assertEquals("", initCtxCustom)
        val subCtx = SpatialAssistantModelsModel.resolveSubmissionModelAndEffort(
            launcherModels = fixedCatalog,
            offeredModels = fixedCatalog.models,
            allowTypedModels = false,
            draftModelId = initCtxDraft,
            customModelInput = initCtxCustom,
            draftEffort = "high",
            savedPickModel = "m[1m]",
            savedPickEffort = "low",
        )
        assertTrue(subCtx.unresolvedFixedModel)
    }

    @Test
    fun coordinator_round40AuditRegressions() = runTest {
        val lock = Any()
        var clockMs = 1_000L
        val runtime = persona.spacepro.state.SpatialHubRuntime(lock).apply {
            lifecycleGen = 405L
            clockMsForTest = { clockMs }
        }
        val discovery = persona.spacepro.state.SpatialDefaultManagerDiscovery()
        val pickA = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium", pinned = false)
        val pickAPinned = pickA.copy(pinned = true)
        val pickB = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "medium", pinned = true)
        val pickL = ModelPick(launcher = "claude", model = null, effort = null, pinned = false)
        val pickLPinned = pickL.copy(pinned = true)
        val sess = Session(
            machineId = "mac-a",
            sessionId = "s-r40",
            assistant = true,
            manager = "mgr-a",
            modelPick = pickA,
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.test",
                    hubId = "hub-r40",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.PICK_PIN, PersonaModelPanel.SEGMENTS),
                machines = listOf(Machine(id = "mac-a", name = "Mac A", online = true, manager = "mgr-a")),
                sessions = listOf(sess),
                selectedAssistantSessionKey = sess.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 405L),
            ),
        )
        var chatSessionsReturn: List<Session> = listOf(sess)
        var failChatSessionsWith: Throwable? = null
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                failChatSessionsWith?.let { throw it }
                return chatSessionsReturn
            }
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) { runtime.activeChatTransport = fakeChat }
        val api = FakeModelsAssistantManagement().apply {
            overrideLastGood = LastGoodSpec(
                launcher = "claude",
                spec = persona.core.contracts.api.ExecutionSpec(
                    runtime = "claude",
                    channel = "default",
                    model = "claude-opus-4-6",
                    effort = "medium",
                ),
                machine = "mac-a",
                at = "2026-12-20T22:00:00Z",
            )
        }
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = this,
            currentGenLocked = { 405L },
            activeScopeLocked = { this },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = discovery,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            markLocalModelPickClearedLocked = runtime::markLocalModelPickClearedLocked,
            hasRetiredLauncherOnlyBeforeImageLocked = runtime::hasRetiredLauncherOnlyBeforeImageLocked,
            retireLawfulLauncherOnlyBeforeImagesLocked = runtime::retireLawfulLauncherOnlyBeforeImagesLocked,
            isStaleRetiredPreClearPickLocked = runtime::isPickStaleAgainstClearLocked,
            onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            recordCommittedSessionModelPickWithGuardLocked = runtime::recordCommittedSessionModelPickWithGuardLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            reconcileAuthoritativeSession = { g, k, m, e, ep ->
                runtime.reconcileAuthoritativeSessionRow(g, k, state, m, e, ep, discovery, validateManager = true)
            },
            reconcileClearedSession = { g, k, m, e, ep, cleared ->
                runtime.reconcileAuthoritativeSessionRow(g, k, state, m, e, ep, discovery, validateManager = true, expectedClearedPick = cleared, isClearReconcile = true)
            },
            reconcileRestoredSession = { g, k, m, e, ep, superseded ->
                runtime.reconcileAuthoritativeSessionRow(g, k, state, m, e, ep, discovery, validateManager = true, expectedSupersededPick = superseded)
            },
        ).apply {
            assistantManagementOverride = api
        }
        coordinator.refresh(expectedHubGen = 405L)
        advanceUntilIdle()

        // 1. R40-P2-11: `A -> restore B -> clear B` then full HTTP snapshot carries retired stale `A`!
        // Full-snapshot overlay MUST protect against reverting the displayed row to retired `A`, and then
        // accept converged `null` cleanly!
        chatSessionsReturn = listOf(sess.copy(modelPick = pickA))
        api.restoreLastGoodGate = CompletableDeferred<LastGoodRestore?>().apply {
            complete(LastGoodRestore(ok = true, modelPick = pickB))
        }
        coordinator.restoreLastGoodModel(expectedHubGen = 405L)
        advanceUntilIdle()
        assertEquals(pickB, state.value.sessions.first().modelPick)
        coordinator.clearModelPick(expectedHubGen = 405L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        val protectedForClear = HashSet<SessionKey>()
        val afterStaleFull = synchronized(lock) {
            val snapStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sess.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapStart,
                protectedBeforeImageKeysOut = protectedForClear,
                fullSnapshotStartMs = clockMs,
            )
        }
        assertEquals("Full snapshot echoing retired pre-restore A must not regress displayed pick!", pickB, afterStaleFull.first().modelPick)
        assertTrue(sess.key in protectedForClear)
        // Once full snapshot delivers converged null, guard retires and pending clear clears!
        val afterConvergedFull = synchronized(lock) {
            val snapStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val protected2 = HashSet<SessionKey>()
            val overlaid = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sess.copy(modelPick = null)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapStart,
                protectedBeforeImageKeysOut = protected2,
                fullSnapshotStartMs = clockMs,
            )
            assertTrue(protected2.isEmpty())
            state.value = state.value.copy(sessions = overlaid)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 405L,
                sessions = overlaid,
                coveredKeys = setOf(sess.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            )
            overlaid
        }
        assertNull(afterConvergedFull.first().modelPick)
        assertFalse(state.value.assistantModels.clearReconcilePending)

        // 2. R40-P2-12: Non-root logical conversation (`active.Ordinal > 1`) with unpinned launcher-only `L` ->
        // pin `L` (`L_pinned`) -> immediately clear before fleet catch-up -> server lawfully returns `L`!
        coordinator.activeNonRootSegmentOverride = { true }
        api.overridePinnedPick = pickLPinned
        state.value = state.value.copy(sessions = listOf(sess.copy(modelPick = pickL)))
        synchronized(lock) { runtime.seedObservedSessionModelPickLocked(state.value.sessions.first()) }
        coordinator.toggleModelPickPinned(pinned = true, expectedHubGen = 405L)
        advanceUntilIdle()
        assertEquals(pickLPinned, state.value.sessions.first().modelPick)
        // Server clears pin and returns lawful unpinned launcher-only `L`!
        chatSessionsReturn = listOf(sess.copy(modelPick = pickL))
        coordinator.clearModelPick(expectedHubGen = 405L)
        advanceUntilIdle()
        assertFalse("Lawful unpinned launcher-only L on non-root conversation must be accepted!", state.value.assistantModels.clearReconcilePending)
        assertEquals(pickL, state.value.sessions.first().modelPick)
        assertEquals(SpatialAssistantModelsNoticeKind.ModelPickCleared, state.value.assistantModels.feedbackKind)
        coordinator.activeNonRootSegmentOverride = null
        api.overridePinnedPick = null

        // 3. R40-P2-13: Chained `null -> pick A -> pin A` retains nullable before-image `null` so a delayed full
        // HTTP snapshot carrying stale `null` CANNOT erase the confirmed pick & pin!
        clockMs = 10_000L
        state.value = state.value.copy(sessions = listOf(sess.copy(modelPick = null)))
        synchronized(lock) { runtime.seedObservedSessionModelPickLocked(state.value.sessions.first()) }
        coordinator.applyModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium", expectedHubGen = 405L)
        advanceUntilIdle()
        assertEquals(pickA, state.value.sessions.first().modelPick)
        coordinator.toggleModelPickPinned(pinned = true, expectedHubGen = 405L)
        advanceUntilIdle()
        assertEquals(pickAPinned, state.value.sessions.first().modelPick)
        val protectedNullChain = HashSet<SessionKey>()
        val afterNullEcho = synchronized(lock) {
            val snapStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sess.copy(modelPick = null)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapStart,
                protectedBeforeImageKeysOut = protectedNullChain,
                fullSnapshotStartMs = clockMs + 500L,
            )
        }
        assertEquals("Chained null -> pick A -> pin A must protect against stale null snapshot!", pickAPinned, afterNullEcho.first().modelPick)
        assertTrue(sess.key in protectedNullChain)

        // 4. R40-P2-14: Coalesced remote reversal (`unpinned A -> pin A -> remote unpin A`) is protected immediately
        // within TTL, and AUTOMATICALLY converges once the bounded TTL expires so it is never suppressed forever!
        clockMs = 20_000L
        state.value = state.value.copy(sessions = listOf(sess.copy(modelPick = pickA)))
        synchronized(lock) { runtime.seedObservedSessionModelPickLocked(state.value.sessions.first()) }
        coordinator.toggleModelPickPinned(pinned = true, expectedHubGen = 405L)
        advanceUntilIdle()
        assertEquals(pickAPinned, state.value.sessions.first().modelPick)
        // Within TTL (t + 500ms): immediate lag protection keeps pinned A and flags key for post-TTL re-check!
        val protectedEarly = HashSet<SessionKey>()
        val earlySnap = synchronized(lock) {
            val snapStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sess.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapStart,
                protectedBeforeImageKeysOut = protectedEarly,
                fullSnapshotStartMs = clockMs + 500L,
            )
        }
        assertEquals(pickAPinned, earlySnap.first().modelPick)
        assertTrue(sess.key in protectedEarly)
        // After bounded TTL (t + 9_000ms >= 8_000ms): coalesced remote unpin A settles cleanly!
        val protectedPostTtl = HashSet<SessionKey>()
        val settledSnap = synchronized(lock) {
            val snapStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sess.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapStart,
                protectedBeforeImageKeysOut = protectedPostTtl,
                fullSnapshotStartMs = clockMs + persona.spacepro.state.SpatialHubRuntime.BEFORE_IMAGE_GUARD_TTL_MS + 1_000L,
            )
        }
        assertEquals("Coalesced remote unpin must converge after bounded TTL!", pickA, settledSnap.first().modelPick)
        assertTrue(protectedPostTtl.isEmpty())

        // 5. R40-P2-15: Full snapshot publishes converged `null` while DELETE response is delayed; even if
        // targeted lookup would fail with 503, clearModelPick recognizes prior convergence without false pending banner!
        state.value = state.value.copy(sessions = listOf(sess.copy(modelPick = pickA)))
        synchronized(lock) { runtime.seedObservedSessionModelPickLocked(state.value.sessions.first()) }
        val deleteGate = CompletableDeferred<Unit>()
        api.clearModelPickGate = deleteGate
        failChatSessionsWith = HubFailure(HubError.Server, status = 503, detail = "lookup failed")
        coordinator.clearModelPick(expectedHubGen = 405L)
        runCurrent()
        // While DELETE response is delayed, full snapshot publishes converged null and observes it!
        synchronized(lock) {
            val convergedNull = sess.copy(modelPick = null)
            state.value = state.value.copy(sessions = listOf(convergedNull))
            runtime.observeAuthoritativeSessionsSnapshotLocked(listOf(convergedNull), setOf(sess.key))
        }
        deleteGate.complete(Unit)
        advanceUntilIdle()
        assertFalse("Already-converged clear must NOT create false clearReconcilePending!", state.value.assistantModels.clearReconcilePending)
        assertEquals(SpatialAssistantModelsNoticeKind.ModelPickCleared, state.value.assistantModels.feedbackKind)
        assertNull(state.value.assistantModels.feedbackErrorKind)
        failChatSessionsWith = null

        // 6. R40-P2-16: Delayed clear convergence MUST NOT erase an intervening newer role-save error
        // (checked via recorded feedbackNonce) AND emits ModelPickClearConfirmed (never wiping newer UI drafts)!
        state.value = state.value.copy(sessions = listOf(sess.copy(modelPick = pickA)))
        synchronized(lock) { runtime.seedObservedSessionModelPickLocked(state.value.sessions.first()) }
        chatSessionsReturn = listOf(sess.copy(modelPick = pickA))
        coordinator.clearModelPick(expectedHubGen = 405L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        assertEquals(SpatialAssistantModelsErrorKind.Failed, state.value.assistantModels.feedbackErrorKind)
        // Intervening role-save fails with Conflict, advancing feedbackNonce!
        api.nextRoleSaveConflict = true
        coordinator.saveModelRole(
            existingId = "write",
            draft = SpatialModelRoleDraft(id = "write", previousId = "write", baseRevision = 4L, launcher = "claude", model = "claude-opus-4-6"),
            expectedHubGen = 405L,
        )
        advanceUntilIdle()
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        val roleErrNonce = state.value.assistantModels.feedbackNonce
        // Delayed clear convergence arrives — MUST clear clearReconcilePending while PRESERVING role-save Conflict!
        synchronized(lock) {
            val convergedRow = sess.copy(modelPick = null)
            state.value = state.value.copy(sessions = listOf(convergedRow))
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 405L,
                sessions = listOf(convergedRow),
                coveredKeys = setOf(sess.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            )
        }
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertEquals("Intervening role-save error must NOT be erased by delayed clear convergence!", SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)
        assertEquals(roleErrNonce, state.value.assistantModels.feedbackNonce)
    }

    @Test
    fun coordinator_round41AuditRegressions() = runTest {
        val lock = Any()
        var clockMs = 1_000L
        val runtime = persona.spacepro.state.SpatialHubRuntime(lock).apply {
            lifecycleGen = 415L
            clockMsForTest = { clockMs }
        }
        val discovery = persona.spacepro.state.SpatialDefaultManagerDiscovery()
        val pickA = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium", pinned = false)
        val pickAPinned = pickA.copy(pinned = true)
        val pickLIntermediatePinned = ModelPick(launcher = "claude", model = null, effort = null, pinned = true)
        val pickLFinalUnpinned = ModelPick(launcher = "claude", model = null, effort = null, pinned = false)
        val sess = Session(
            machineId = "mac-a",
            sessionId = "s-r41",
            assistant = true,
            manager = "mgr-a",
            modelPick = pickA,
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.test",
                    hubId = "hub-r41",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.PICK_PIN, PersonaModelPanel.SEGMENTS),
                machines = listOf(Machine(id = "mac-a", name = "Mac A", online = true, manager = "mgr-a")),
                sessions = listOf(sess),
                selectedAssistantSessionKey = sess.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 415L),
            ),
        )
        var chatSessionsReturn: List<Session> = listOf(sess)
        var failChatSessionsWith: Throwable? = null
        var chatSessionsGate: CompletableDeferred<List<Session>>? = null
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                chatSessionsGate?.let { g ->
                    chatSessionsGate = null
                    return g.await()
                }
                failChatSessionsWith?.let { throw it }
                return chatSessionsReturn
            }
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) { runtime.activeChatTransport = fakeChat }
        val api = FakeModelsAssistantManagement()
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = this,
            currentGenLocked = { 415L },
            activeScopeLocked = { this },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = discovery,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            markLocalModelPickClearedLocked = runtime::markLocalModelPickClearedLocked,
            hasRetiredLauncherOnlyBeforeImageLocked = runtime::hasRetiredLauncherOnlyBeforeImageLocked,
            retireLawfulLauncherOnlyBeforeImagesLocked = runtime::retireLawfulLauncherOnlyBeforeImagesLocked,
            isStaleRetiredPreClearPickLocked = runtime::isPickStaleAgainstClearLocked,
            onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            recordCommittedSessionModelPickWithGuardLocked = runtime::recordCommittedSessionModelPickWithGuardLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            reconcileAuthoritativeSession = { g, k, m, e, ep ->
                runtime.reconcileAuthoritativeSessionRow(g, k, state, m, e, ep, discovery, validateManager = true)
            },
            reconcileClearedSession = { g, k, m, e, ep, cleared ->
                runtime.reconcileAuthoritativeSessionRow(g, k, state, m, e, ep, discovery, validateManager = true, expectedClearedPick = cleared, isClearReconcile = true)
            },
            reconcileRestoredSession = { g, k, m, e, ep, superseded ->
                runtime.reconcileAuthoritativeSessionRow(g, k, state, m, e, ep, discovery, validateManager = true, expectedSupersededPick = superseded)
            },
        ).apply {
            assistantManagementOverride = api
        }
        coordinator.refresh(expectedHubGen = 415L)
        advanceUntilIdle()

        // 1. R41-P2-11: Pending-clear guard protects within BEFORE_IMAGE_GUARD_TTL_MS and expires cleanly
        // after TTL so genuine remote re-selection of A converges and stops rechecks WITHOUT ModelPickClearConfirmed!
        clockMs = 1_000L
        state.value = state.value.copy(sessions = listOf(sess.copy(modelPick = pickA)))
        synchronized(lock) { runtime.seedObservedSessionModelPickLocked(state.value.sessions.first()) }
        chatSessionsReturn = listOf(sess.copy(modelPick = pickA))
        coordinator.clearModelPick(expectedHubGen = 415L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Within TTL (t + 500ms): guard protects!
        val protectedEarly = HashSet<SessionKey>()
        val expiredEarly = HashSet<SessionKey>()
        synchronized(lock) {
            val snapStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val overlaid = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sess.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapStart,
                protectedBeforeImageKeysOut = protectedEarly,
                fullSnapshotStartMs = clockMs + 500L,
                expiredClearGuardKeysOut = expiredEarly,
            )
            assertEquals(pickA, overlaid.first().modelPick)
            assertTrue(sess.key in protectedEarly)
            assertTrue(expiredEarly.isEmpty())
        }
        // After TTL (t + 9_000ms): guard expires, stops recheck loop, clears pending banner WITHOUT ModelPickClearConfirmed!
        val protectedLate = HashSet<SessionKey>()
        val expiredLate = HashSet<SessionKey>()
        synchronized(lock) {
            val snapStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val overlaid = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sess.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapStart,
                protectedBeforeImageKeysOut = protectedLate,
                fullSnapshotStartMs = clockMs + persona.spacepro.state.SpatialHubRuntime.BEFORE_IMAGE_GUARD_TTL_MS + 1_000L,
                expiredClearGuardKeysOut = expiredLate,
            )
            assertTrue(protectedLate.isEmpty())
            assertTrue(sess.key in expiredLate)
            state.value = state.value.copy(sessions = overlaid)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 415L,
                sessions = overlaid,
                coveredKeys = setOf(sess.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
                expiredClearGuardKeys = expiredLate,
            )
        }
        assertFalse("Pending-clear banner must retire after TTL expiry!", state.value.assistantModels.clearReconcilePending)
        assertNull("TTL expiry on remotely re-selected A must NOT emit ModelPickClearConfirmed!", state.value.assistantModels.feedbackKind)
        assertNull(state.value.assistantModels.feedbackErrorKind)

        // 2. R41-P2-12: Clearing pinned pick `(L, M, pinned=true)` rejects Go's intermediate `(L, null, null, pinned=true)`
        // in targeted lookup AND full snapshot, then accepts final unpinned `(L, null, null, pinned=false)`!
        clockMs = 20_000L
        assertTrue(persona.spacepro.state.SpatialHubRuntime.isIntermediatePinnedClearEcho(pickAPinned, pickLIntermediatePinned))
        assertFalse(persona.spacepro.state.SpatialHubRuntime.isIntermediatePinnedClearEcho(pickAPinned, pickLFinalUnpinned))
        assertFalse(persona.spacepro.state.SpatialHubRuntime.isIntermediatePinnedClearEcho(pickA, pickLIntermediatePinned))
        coordinator.activeNonRootSegmentOverride = { true }
        state.value = state.value.copy(sessions = listOf(sess.copy(modelPick = pickAPinned)))
        synchronized(lock) { runtime.seedObservedSessionModelPickLocked(state.value.sessions.first()) }
        chatSessionsReturn = listOf(sess.copy(modelPick = pickLIntermediatePinned))
        coordinator.clearModelPick(expectedHubGen = 415L)
        advanceUntilIdle()
        assertTrue("Intermediate pinned logical reset (L, pinned=true) must NOT be accepted as final convergence!", state.value.assistantModels.clearReconcilePending)
        assertEquals(pickAPinned, state.value.sessions.first().modelPick)
        // Full snapshot carrying intermediate (L, pinned=true) must ALSO remain pending!
        synchronized(lock) {
            val interRow = sess.copy(modelPick = pickLIntermediatePinned)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 415L,
                sessions = listOf(interRow),
                coveredKeys = setOf(sess.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            )
        }
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Final unpinned (L, pinned=false) converges cleanly!
        synchronized(lock) {
            val finalRow = sess.copy(modelPick = pickLFinalUnpinned)
            state.value = state.value.copy(sessions = listOf(finalRow))
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 415L,
                sessions = listOf(finalRow),
                coveredKeys = setOf(sess.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            )
        }
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertEquals(SpatialAssistantModelsNoticeKind.ModelPickClearConfirmed, state.value.assistantModels.feedbackKind)
        coordinator.activeNonRootSegmentOverride = null

        // 3. R41-P2-13: Full snapshot started BEFORE targeted clear lookup commits converged `null` while targeted
        // lookup is in flight, then targeted lookup fails with 503 -> MUST finish Applied (NO false pending banner)!
        state.value = state.value.copy(sessions = listOf(sess.copy(modelPick = pickA)))
        synchronized(lock) { runtime.seedObservedSessionModelPickLocked(state.value.sessions.first()) }
        val earlierFullSnapStartSeq = synchronized(lock) { runtime.nextFullSessionsSnapshotStartSeqLocked() }
        val lookupGate = CompletableDeferred<List<Session>>()
        chatSessionsGate = lookupGate
        coordinator.clearModelPick(expectedHubGen = 415L)
        runCurrent()
        // Earlier-started full snapshot commits converged null while targeted lookup is still in flight!
        synchronized(lock) {
            val convergedRow = sess.copy(modelPick = null)
            state.value = state.value.copy(sessions = listOf(convergedRow))
            runtime.observeAuthoritativeSessionsSnapshotLocked(listOf(convergedRow), setOf(sess.key))
            runtime.recordFullSessionsSnapshotCommittedLocked(earlierFullSnapStartSeq)
        }
        // Targeted lookup now fails with 503!
        lookupGate.completeExceptionally(HubFailure(HubError.Server, status = 503, detail = "lookup failed"))
        advanceUntilIdle()
        assertFalse("Convergence during targeted lookup must NOT raise a false clearReconcilePending banner!", state.value.assistantModels.clearReconcilePending)
        assertEquals(SpatialAssistantModelsNoticeKind.ModelPickCleared, state.value.assistantModels.feedbackKind)
        assertNull(state.value.assistantModels.feedbackErrorKind)

        // 4. R41-P2-14: Clear fails -> Refresh retry returns stale A again (advancing feedbackNonce) -> subsequent
        // authoritative `null` snapshot MUST clear stale error and emit ModelPickClearConfirmed!
        state.value = state.value.copy(sessions = listOf(sess.copy(modelPick = pickA)))
        synchronized(lock) { runtime.seedObservedSessionModelPickLocked(state.value.sessions.first()) }
        chatSessionsReturn = listOf(sess.copy(modelPick = pickA))
        coordinator.clearModelPick(expectedHubGen = 415L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        val nonceBeforeRetry = state.value.assistantModels.feedbackNonce
        // User presses Refresh button while stale A is still returned -> nonce advances!
        coordinator.refresh(expectedHubGen = 415L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        assertTrue(state.value.assistantModels.feedbackNonce > nonceBeforeRetry)
        assertEquals(SpatialAssistantModelsErrorKind.Failed, state.value.assistantModels.feedbackErrorKind)
        // Authoritative null arrives -> MUST recognize updated nonce, clear Failed, and emit ModelPickClearConfirmed!
        synchronized(lock) {
            val convergedRow = sess.copy(modelPick = null)
            state.value = state.value.copy(sessions = listOf(convergedRow))
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 415L,
                sessions = listOf(convergedRow),
                coveredKeys = setOf(sess.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            )
        }
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertNull("Stale clear failure must be cleared after failed-retry refresh + delayed convergence!", state.value.assistantModels.feedbackErrorKind)
        assertEquals(SpatialAssistantModelsNoticeKind.ModelPickClearConfirmed, state.value.assistantModels.feedbackKind)
    }

    @Test
    fun coordinator_round42AuditRegressions() = runTest {
        val lock = Any()
        var clockMs = 1_000L
        val runtime = persona.spacepro.state.SpatialHubRuntime(lock).apply {
            lifecycleGen = 425L
            clockMsForTest = { clockMs }
        }
        val discovery = persona.spacepro.state.SpatialDefaultManagerDiscovery()
        val pickA = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium", pinned = false)
        val pickAPinned = pickA.copy(pinned = true)
        val pickB = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "medium", pinned = false)
        val pickC = ModelPick(launcher = "claude", model = "claude-haiku-4-5", effort = "low", pinned = false)
        val pickOtherLauncherPinned = ModelPick(launcher = "claude-default", model = null, effort = null, pinned = true)
        val pickL = ModelPick(launcher = "claude", model = null, effort = null, pinned = false)
        val pickLPinned = pickL.copy(pinned = true)
        val sessS = Session(machineId = "mac-a", sessionId = "s-r42-s", assistant = true, manager = "mgr-a", modelPick = pickA)
        val sessT = Session(machineId = "mac-a", sessionId = "s-r42-t", assistant = true, manager = "mgr-a", modelPick = pickA)
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.test",
                    hubId = "hub-r42",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(PersonaModelPanel.MODEL_PICK, PersonaModelPanel.PICK_PIN, PersonaModelPanel.SEGMENTS),
                machines = listOf(Machine(id = "mac-a", name = "Mac A", online = true, manager = "mgr-a")),
                sessions = listOf(sessS, sessT),
                selectedAssistantSessionKey = sessS.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 425L),
            ),
        )
        var chatSessionsReturn: List<Session> = listOf(sessS, sessT)
        var chatSessionsGate: CompletableDeferred<List<Session>>? = null
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                chatSessionsGate?.let { g -> chatSessionsGate = null; return g.await() }
                return chatSessionsReturn
            }
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) { runtime.activeChatTransport = fakeChat }
        val api = FakeModelsAssistantManagement().apply {
            overrideLastGood = LastGoodSpec(
                launcher = "claude",
                spec = persona.core.contracts.api.ExecutionSpec(runtime = "claude", channel = "default", model = "claude-opus-4-6", effort = "medium"),
                machine = "mac-a",
                at = "2026-12-20T22:00:00Z",
            )
        }
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = this,
            currentGenLocked = { 425L },
            activeScopeLocked = { this },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = discovery,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            markLocalModelPickClearedLocked = runtime::markLocalModelPickClearedLocked,
            hasRetiredLauncherOnlyBeforeImageLocked = runtime::hasRetiredLauncherOnlyBeforeImageLocked,
            retireLawfulLauncherOnlyBeforeImagesLocked = runtime::retireLawfulLauncherOnlyBeforeImagesLocked,
            isStaleRetiredPreClearPickLocked = runtime::isPickStaleAgainstClearLocked,
            onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            recordCommittedSessionModelPickWithGuardLocked = runtime::recordCommittedSessionModelPickWithGuardLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            sessionLocalMutationSeqLocked = runtime::localMutationPickSeqLocked,
            reconcileSessionWithOriginMutation = { g, k, m, e, ep, cleared, sup, isClear, expMut ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = g,
                    sessionKey = k,
                    state = state,
                    expectedManager = m,
                    expectedEffectiveManager = e,
                    expectedDefaultEpoch = ep,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                    expectedClearedPick = cleared,
                    expectedSupersededPick = sup,
                    isClearReconcile = isClear,
                    expectedMutationSeq = expMut,
                )
            },
        ).apply {
            assistantManagementOverride = api
        }
        coordinator.refresh(expectedHubGen = 425L)
        advanceUntilIdle()

        // 1. R42-P2-19: Restore B over A -> clear B -> after 8s TTL expiry full snapshot still carrying retired A
        // removes retired A and delivers expiredClearGuardKeys -> MUST NOT emit ModelPickClearConfirmed!
        clockMs = 1_000L
        chatSessionsReturn = listOf(sessS.copy(modelPick = pickA), sessT)
        api.restoreLastGoodGate = CompletableDeferred<LastGoodRestore?>().apply {
            complete(LastGoodRestore(ok = true, modelPick = pickB))
        }
        coordinator.restoreLastGoodModel(expectedHubGen = 425L)
        advanceUntilIdle()
        coordinator.clearModelPick(expectedHubGen = 425L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        val expiredRetired = HashSet<SessionKey>()
        synchronized(lock) {
            val snapStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val overlaid = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessS.copy(modelPick = pickA), sessT),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapStart,
                fullSnapshotStartMs = clockMs + persona.spacepro.state.SpatialHubRuntime.BEFORE_IMAGE_GUARD_TTL_MS + 1_000L,
                expiredClearGuardKeysOut = expiredRetired,
            )
            assertTrue(sessS.key in expiredRetired)
            state.value = state.value.copy(sessions = overlaid)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 425L,
                sessions = overlaid,
                coveredKeys = setOf(sessS.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
                expiredClearGuardKeys = expiredRetired,
            )
        }
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertNull("Expired retired pick A must NOT emit ModelPickClearConfirmed!", state.value.assistantModels.feedbackKind)

        // 2. R42-P2-20: Guard expires WHILE initial targeted lookup is still in flight -> failed lookup retires cleanly
        // instead of creating a permanently stranded clearReconcilePending banner!
        clockMs = 20_000L
        state.value = state.value.copy(sessions = listOf(sessS.copy(modelPick = pickA), sessT))
        synchronized(lock) { runtime.seedObservedSessionModelPickLocked(state.value.sessions.first()) }
        val slowLookupGate = CompletableDeferred<List<Session>>()
        chatSessionsGate = slowLookupGate
        coordinator.clearModelPick(expectedHubGen = 425L)
        runCurrent()
        // Concurrent full snapshot runs after 8s TTL expiry while targeted lookup is still in flight!
        val expiredInFlight = HashSet<SessionKey>()
        synchronized(lock) {
            val snapStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val overlaid = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessS.copy(modelPick = pickA), sessT),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapStart,
                fullSnapshotStartMs = clockMs + persona.spacepro.state.SpatialHubRuntime.BEFORE_IMAGE_GUARD_TTL_MS + 1_000L,
                expiredClearGuardKeysOut = expiredInFlight,
            )
            assertTrue(sessS.key in expiredInFlight)
            state.value = state.value.copy(sessions = overlaid)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 425L,
                sessions = overlaid,
                coveredKeys = setOf(sessS.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
                expiredClearGuardKeys = expiredInFlight,
            )
        }
        slowLookupGate.complete(listOf(sessS.copy(modelPick = pickA), sessT))
        advanceUntilIdle()
        assertFalse("Expiry during initial lookup must retire cleanly without stranding clearReconcilePending!", state.value.assistantModels.clearReconcilePending)
        assertNull(state.value.assistantModels.feedbackKind)

        // 3. R42-P2-21: Go intermediate pinned reset switching to a DIFFERENT same-engine launcher `(B, null, null, pinned=true)`
        // is recognized as stale!
        assertTrue(persona.spacepro.state.SpatialHubRuntime.isIntermediatePinnedClearEcho(pickAPinned, pickOtherLauncherPinned))
        assertFalse(persona.spacepro.state.SpatialHubRuntime.isClearedModelPick(pickOtherLauncherPinned, allowLauncherOnly = true))
        assertFalse(persona.spacepro.state.SpatialHubRuntime.isClearedModelPick(pickC, allowLauncherOnly = true))
        assertTrue(persona.spacepro.state.SpatialHubRuntime.isClearedModelPick(null))
        assertFalse(persona.spacepro.state.SpatialHubRuntime.isClearedModelPick(pickL, allowLauncherOnly = false))
        assertTrue(persona.spacepro.state.SpatialHubRuntime.isClearedModelPick(pickL, allowLauncherOnly = true))

        // 4. R42-P2-22: Later-started full snapshot commits same-owner cleared null while targeted lookup is in flight,
        // then targeted lookup fails with 503 (runtime returns Superseded) -> MUST finish Applied (ModelPickCleared, NOT Conflict)!
        state.value = state.value.copy(sessions = listOf(sessS.copy(modelPick = pickA), sessT))
        synchronized(lock) { runtime.seedObservedSessionModelPickLocked(state.value.sessions.first()) }
        val laterSnapLookupGate = CompletableDeferred<List<Session>>()
        chatSessionsGate = laterSnapLookupGate
        coordinator.clearModelPick(expectedHubGen = 425L)
        runCurrent()
        // Later-started full snapshot starts AFTER targeted lookup started and commits null!
        synchronized(lock) {
            val laterFullStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val clearedRow = sessS.copy(modelPick = null)
            state.value = state.value.copy(sessions = listOf(clearedRow, sessT))
            runtime.observeAuthoritativeSessionsSnapshotLocked(listOf(clearedRow, sessT), setOf(sessS.key, sessT.key))
            runtime.recordFullSessionsSnapshotCommittedLocked(laterFullStart, setOf(sessS.key, sessT.key))
        }
        laterSnapLookupGate.completeExceptionally(HubFailure(HubError.Server, status = 503, detail = "lookup failed"))
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertEquals("Later-started full snapshot convergence must emit ModelPickCleared, NOT Conflict!", SpatialAssistantModelsNoticeKind.ModelPickCleared, state.value.assistantModels.feedbackKind)
        assertNull(state.value.assistantModels.feedbackErrorKind)

        // 5. R42-P2-23: Explicit remote replacement pick C retires pending clear WITHOUT announcing ModelPickClearConfirmed!
        state.value = state.value.copy(sessions = listOf(sessS.copy(modelPick = pickA), sessT))
        synchronized(lock) { runtime.seedObservedSessionModelPickLocked(state.value.sessions.first()) }
        chatSessionsReturn = listOf(sessS.copy(modelPick = pickA), sessT)
        coordinator.clearModelPick(expectedHubGen = 425L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        synchronized(lock) {
            val replacedRow = sessS.copy(modelPick = pickC)
            state.value = state.value.copy(sessions = listOf(replacedRow, sessT))
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 425L,
                sessions = listOf(replacedRow, sessT),
                coveredKeys = setOf(sessS.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            )
        }
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertNull("Explicit replacement pick C must NOT emit ModelPickClearConfirmed!", state.value.assistantModels.feedbackKind)

        // 6. R42-P2-24: Clear retry refresh where roles fails with HTTP 500 MUST NOT claim the roles error nonce
        // so delayed clear convergence preserves the roles error!
        state.value = state.value.copy(sessions = listOf(sessS.copy(modelPick = pickA), sessT))
        synchronized(lock) { runtime.seedObservedSessionModelPickLocked(state.value.sessions.first()) }
        chatSessionsReturn = listOf(sessS.copy(modelPick = pickA), sessT)
        coordinator.clearModelPick(expectedHubGen = 425L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        api.failModelRolesWith = HubFailure(HubError.Server, status = 500, detail = "roles 500")
        coordinator.refresh(expectedHubGen = 425L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        assertEquals(SpatialAssistantModelsErrorKind.Failed, state.value.assistantModels.feedbackErrorKind)
        val rolesErrNonce = state.value.assistantModels.feedbackNonce
        // Delayed clear convergence arrives -> retires clearReconcilePending while PRESERVING roles HTTP 500 error!
        synchronized(lock) {
            val convergedRow = sessS.copy(modelPick = null)
            state.value = state.value.copy(sessions = listOf(convergedRow, sessT))
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 425L,
                sessions = listOf(convergedRow, sessT),
                coveredKeys = setOf(sessS.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            )
        }
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertEquals("Unrelated roles HTTP 500 failure must NOT be erased by delayed clear convergence!", SpatialAssistantModelsErrorKind.Failed, state.value.assistantModels.feedbackErrorKind)
        assertEquals(rolesErrNonce, state.value.assistantModels.feedbackNonce)
        api.failModelRolesWith = null

        // 7. R42-P2-25: Superseded clear retry suspending in segment check MUST NOT strip a newer pin's before-image
        // guard or roll back the acknowledged pin!
        clockMs = 40_000L
        state.value = state.value.copy(sessions = listOf(sessS.copy(modelPick = pickL), sessT))
        synchronized(lock) { runtime.seedObservedSessionModelPickLocked(state.value.sessions.first()) }
        // First clear with segment check returning false -> remains pending on unpinned L
        coordinator.activeNonRootSegmentOverride = { false }
        chatSessionsReturn = listOf(sessS.copy(modelPick = pickL), sessT)
        coordinator.clearModelPick(expectedHubGen = 425L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Start refresh whose clear retry suspends in segment lookup
        val segGate = CompletableDeferred<Boolean>()
        val segEntered = CompletableDeferred<Unit>()
        coordinator.activeNonRootSegmentOverride = {
            segEntered.complete(Unit)
            segGate.await()
        }
        coordinator.refresh(expectedHubGen = 425L)
        kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.Default) {
            kotlinx.coroutines.withTimeout(3_000L) { segEntered.await() }
        }
        // User pins L while older retry is suspended in segment check -> succeeds with pickLPinned!
        api.overridePinnedPick = pickLPinned
        coordinator.toggleModelPickPinned(pinned = true, expectedHubGen = 425L)
        advanceUntilIdle()
        assertEquals(pickLPinned, state.value.sessions.first { it.key == sessS.key }.modelPick)
        // Older segment check resumes returning true AND lagging server still echoes unpinned L -> MUST NOT roll back pin!
        segGate.complete(true)
        advanceUntilIdle()
        assertEquals("Superseded clear retry must NEVER roll back an acknowledged pin!", pickLPinned, state.value.sessions.first { it.key == sessS.key }.modelPick)
        coordinator.activeNonRootSegmentOverride = null
        api.overridePinnedPick = null

        // 8. R42-P2-26: reconcileAuthoritativeSessionRow bound to originating localMutationSeq immediately returns
        // Superseded when a newer model pick C committed on T before dispatch!
        state.value = state.value.copy(sessions = listOf(sessS, sessT.copy(modelPick = pickB)))
        val origMutSeqT = synchronized(lock) {
            runtime.recordCommittedSessionModelPickWithGuardLocked(
                key = sessT.key,
                manager = "mgr-a",
                pick = pickB,
                effectiveManager = "mgr-a",
                defaultOwnerEpoch = 0L,
                expectedSupersededPick = persona.spacepro.state.ExpectedSupersededPick(pickA),
            )
            runtime.localMutationPickSeqLocked(sessT.key)
        }
        // Newer pick C commits on T, advancing localMutationPickSeqLocked(sessT.key)!
        synchronized(lock) {
            runtime.recordCommittedSessionModelPickWithGuardLocked(
                key = sessT.key,
                manager = "mgr-a",
                pick = pickC,
                effectiveManager = "mgr-a",
                defaultOwnerEpoch = 0L,
                expectedSupersededPick = persona.spacepro.state.ExpectedSupersededPick(pickB),
            )
            state.value = state.value.copy(sessions = listOf(sessS, sessT.copy(modelPick = pickC)))
        }
        chatSessionsReturn = listOf(sessS, sessT.copy(modelPick = pickB))
        val staleDeferredOutcome = runtime.reconcileAuthoritativeSessionRow(
            hubGen = 425L,
            sessionKey = sessT.key,
            state = state,
            expectedManager = "mgr-a",
            expectedEffectiveManager = "mgr-a",
            expectedDefaultEpoch = 0L,
            defaultManagerDiscovery = discovery,
            validateManager = true,
            expectedSupersededPick = persona.spacepro.state.ExpectedSupersededPick(pickA),
            expectedMutationSeq = origMutSeqT,
        )
        assertEquals(persona.spacepro.state.SessionReconcileOutcome.Superseded, staleDeferredOutcome)
        assertEquals("Stale deferred restore must NEVER overwrite newer pick C!", pickC, state.value.sessions.first { it.key == sessT.key }.modelPick)
    }

    @Test
    fun coordinator_round43AuditRegressions() = runTest {
        val lock = Any()
        var nowClockMs = 200_000L
        val runtime = persona.spacepro.state.SpatialHubRuntime(lock).apply {
            lifecycleGen = 435L
            clockMsForTest = { nowClockMs }
        }
        val pickA = ModelPick(launcher = "claude", model = "claude-opus-4-6", effort = "high", pinned = false)
        val pickB = ModelPick(launcher = "codex", model = "gpt-5.4", effort = "medium", pinned = false)
        val pickBPinned = pickB.copy(pinned = true)
        val pickLauncherOnlyB = ModelPick(launcher = "codex", model = null, effort = null, pinned = false)
        val pickLauncherOnlyL = ModelPick(launcher = "claude", model = null, effort = null, pinned = false)
        val sessS = Session(machineId = "mac", sessionId = "s-r43", assistant = true, manager = "mgr-a", modelPick = pickA)
        val sessDefault = Session(machineId = "mac", sessionId = "s-def", assistant = true, manager = null, modelPick = pickA)
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r43", persona.core.contracts.api.ConnectionState.Online),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    persona.core.contracts.api.AssistantReadinessFeature,
                ),
                sessions = listOf(sessS, sessDefault),
                selectedAssistantSessionKey = sessS.key,
                machines = listOf(Machine(id = "mac", name = "Mac", online = true, manager = "mgr-a")),
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 435L),
            ),
        )
        val discovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        val api = FakeModelsAssistantManagement()
        var chatSessionsReturn: List<Session> = listOf(sessS, sessDefault)
        var chatSessionsGate: CompletableDeferred<List<Session>>? = null
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                chatSessionsGate?.let { gate ->
                    chatSessionsGate = null
                    return gate.await()
                }
                return chatSessionsReturn
            }
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) { runtime.activeChatTransport = fakeChat }

        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = this,
            currentGenLocked = { 435L },
            activeScopeLocked = { this },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = discovery,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            recordCommittedSessionModelPickWithGuardLocked = runtime::recordCommittedSessionModelPickWithGuardLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            markLocalModelPickClearedLocked = runtime::markLocalModelPickClearedLocked,
            isStaleRetiredPreClearPickLocked = runtime::isPickStaleAgainstClearLocked,
            hasRetiredLauncherOnlyBeforeImageLocked = runtime::hasRetiredLauncherOnlyBeforeImageLocked,
            retireLawfulLauncherOnlyBeforeImagesLocked = runtime::retireLawfulLauncherOnlyBeforeImagesLocked,
            onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            sessionLocalMutationSeqLocked = runtime::localMutationPickSeqLocked,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            reconcileSessionWithOriginMutation = { hubGen, key, expectedManager, expectedEffectiveManager, expectedDefaultEpoch, expectedClearedPick, expectedSupersededPick, isClearReconcile, expectedMutationSeq ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = hubGen,
                    sessionKey = key,
                    state = state,
                    expectedManager = expectedManager,
                    expectedEffectiveManager = expectedEffectiveManager,
                    expectedDefaultEpoch = expectedDefaultEpoch,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                    expectedClearedPick = expectedClearedPick,
                    expectedSupersededPick = expectedSupersededPick,
                    isClearReconcile = isClearReconcile,
                    expectedMutationSeq = expectedMutationSeq,
                )
            },
        ).apply {
            assistantManagementOverride = api
            defaultManagerIdOverride = { "mgr-a" }
        }

        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(435L, s, "mgr-a")
            state.value = state.value.copy(observedDefaultManagerGen = 435L, observedDefaultManagerId = "mgr-a")
            runtime.seedObservedSessionModelPickLocked(sessS)
            runtime.seedObservedSessionModelPickLocked(sessDefault)
        }
        coordinator.refresh(expectedHubGen = 435L)
        advanceUntilIdle()

        // 1. R43-P1-3: WS row replacing A with B right before Pin/Clear enqueue aborts cleanly with ZERO wire mutation!
        api.setModelPickPinnedCalls = 0
        api.clearModelPickCalls = 0
        coordinator.toggleModelPickPinned(pinned = true, expectedHubGen = 435L)
        synchronized(lock) {
            val replaced = sessS.copy(modelPick = pickB)
            state.value = state.value.copy(sessions = listOf(replaced, sessDefault))
            runtime.observeAuthoritativeSessionsSnapshotLocked(listOf(replaced, sessDefault), setOf(sessS.key))
        }
        advanceUntilIdle()
        assertEquals("Pin MUST abort before wire dispatch when WS already replaced A with B!", 0, api.setModelPickPinnedCalls)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)

        // Reset to pickA and test clearModelPick atomic enqueue abort too!
        synchronized(lock) {
            val restoredA = sessS.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(restoredA, sessDefault))
            runtime.seedObservedSessionModelPickLocked(restoredA)
        }
        coordinator.clearModelPick(expectedHubGen = 435L)
        synchronized(lock) {
            val replaced = sessS.copy(modelPick = pickB)
            state.value = state.value.copy(sessions = listOf(replaced, sessDefault))
            runtime.observeAuthoritativeSessionsSnapshotLocked(listOf(replaced, sessDefault), setOf(sessS.key))
        }
        advanceUntilIdle()
        assertEquals("Clear MUST abort before wire dispatch when WS already replaced A with B!", 0, api.clearModelPickCalls)
        assertEquals(SpatialAssistantModelsErrorKind.Conflict, state.value.assistantModels.feedbackErrorKind)

        // 2. R43-P2-14: Unchanged WS echo advancing lastWsRowEventSeqByKey MUST NOT disable 8s clear-guard TTL expiry!
        synchronized(lock) {
            val rowA = sessS.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(rowA, sessDefault))
            runtime.seedObservedSessionModelPickLocked(rowA)
        }
        chatSessionsReturn = listOf(sessS.copy(modelPick = pickA), sessDefault)
        coordinator.activeNonRootSegmentOverride = { false }
        coordinator.clearModelPick(expectedHubGen = 435L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // WS echo carrying stale pickA advances lastWsRowEventSeqByKey!
        synchronized(lock) {
            runtime.recordSessionRowEventLocked(sessS.copy(modelPick = pickA))
        }
        // Advance past 8s TTL and deliver full snapshot echoing pickA -> guard MUST still expire!
        nowClockMs += 9_000L
        synchronized(lock) {
            val expired = HashSet<SessionKey>()
            val overlaid = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessS.copy(modelPick = pickA), sessDefault),
                startLocalPickSeqs = emptyMap(),
                fullSnapshotStartMs = nowClockMs,
                expiredClearGuardKeysOut = expired,
            )
            assertTrue("WS echo must NOT disable clear-guard 8s TTL expiry!", sessS.key in expired)
            state.value = state.value.copy(sessions = overlaid)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 435L,
                sessions = overlaid,
                coveredKeys = setOf(sessS.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
                expiredClearGuardKeys = expired,
            )
        }
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertNull(state.value.assistantModels.feedbackKind)

        // 3. R43-P2-16: Non-root logical conversation with unchanged unpinned launcher-only L -> later full snapshot
        // commits L before targeted lookup returns Superseded -> finishes Applied (ModelPickCleared, NOT Conflict)!
        coordinator.activeNonRootSegmentOverride = { true }
        synchronized(lock) {
            val rowL = sessS.copy(modelPick = pickLauncherOnlyL)
            state.value = state.value.copy(sessions = listOf(rowL, sessDefault))
            runtime.seedObservedSessionModelPickLocked(rowL)
        }
        val supGate = CompletableDeferred<List<Session>>()
        chatSessionsGate = supGate
        coordinator.clearModelPick(expectedHubGen = 435L)
        runCurrent()
        synchronized(lock) {
            val laterFullStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val unchangedL = sessS.copy(modelPick = pickLauncherOnlyL)
            state.value = state.value.copy(sessions = listOf(unchangedL, sessDefault))
            runtime.observeAuthoritativeSessionsSnapshotLocked(listOf(unchangedL, sessDefault), setOf(sessS.key))
            runtime.recordFullSessionsSnapshotCommittedLocked(laterFullStart, setOf(sessS.key))
        }
        supGate.completeExceptionally(HubFailure(HubError.Server, status = 503, detail = "lookup failed"))
        advanceUntilIdle()
        assertEquals("Lawful unchanged launcher-only reset must emit ModelPickCleared, NOT Conflict!", SpatialAssistantModelsNoticeKind.ModelPickCleared, state.value.assistantModels.feedbackKind)
        assertNull(state.value.assistantModels.feedbackErrorKind)

        // 4. R43-P2-17: Root conversation clearing explicit pick A -> another device selects unpinned launcher-only B
        // -> MUST retire pending clear WITHOUT announcing ModelPickCleared / ModelPickClearConfirmed!
        coordinator.activeNonRootSegmentOverride = { false }
        synchronized(lock) {
            val rowA = sessS.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(rowA, sessDefault))
            runtime.seedObservedSessionModelPickLocked(rowA)
        }
        chatSessionsReturn = listOf(sessS.copy(modelPick = pickLauncherOnlyB), sessDefault)
        coordinator.clearModelPick(expectedHubGen = 435L)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertNull("Explicit launcher-only pick B on a root conversation must NOT announce ModelPickCleared!", state.value.assistantModels.feedbackKind)

        // 5. R43-P2-18: Readiness probe fails with newer nonce while Refresh is in flight during pending clear ->
        // Refresh preserves the readiness failure instead of overwriting with generic Failed!
        synchronized(lock) {
            val rowA = sessS.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(rowA, sessDefault))
            runtime.seedObservedSessionModelPickLocked(rowA)
        }
        chatSessionsReturn = listOf(sessS.copy(modelPick = pickA), sessDefault)
        coordinator.clearModelPick(expectedHubGen = 435L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        val rolesRefreshGate = CompletableDeferred<ModelRolesView>()
        api.rolesGate = rolesRefreshGate
        coordinator.refresh(expectedHubGen = 435L)
        runCurrent()
        // Readiness probe fails with Forbidden while Refresh is waiting -> publishes newer feedbackNonce!
        api.failReadinessWith = HubFailure(HubError.Server, status = 403, detail = "probe forbidden")
        coordinator.probeReadiness(expectedHubGen = 435L)
        advanceUntilIdle()
        api.failReadinessWith = null
        assertEquals(SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.feedbackErrorKind)
        rolesRefreshGate.complete(ModelRolesView(revision = 1L, roles = emptyMap()))
        advanceUntilIdle()
        assertEquals("Refresh during pending clear must preserve newer readiness probe error!", SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.feedbackErrorKind)

        // 6. R43-P2-19: Migrated clear reconciliation preserves originating mutation seq so a newer pin committed before
        // delayed migrated reconciliation is NEVER rolled back!
        state.value = state.value.copy(selectedAssistantSessionKey = sessDefault.key)
        coordinator.refresh(expectedHubGen = 435L)
        advanceUntilIdle()
        synchronized(lock) {
            val defA = sessDefault.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(sessS, defA))
            runtime.seedObservedSessionModelPickLocked(defA)
        }
        chatSessionsReturn = listOf(sessS, sessDefault.copy(modelPick = pickA))
        coordinator.clearModelPick(expectedHubGen = 435L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Rotate same default manager mgr-a to a new epoch so pending clear migrates!
        synchronized(lock) {
            discovery.invalidateOwnershipLocked(435L)
            val s2 = discovery.nextSeqLocked()
            discovery.recordLocked(435L, s2, "mgr-a")
        }
        val migratedLookupGate = CompletableDeferred<List<Session>>()
        chatSessionsGate = migratedLookupGate
        coordinator.refresh(expectedHubGen = 435L)
        runCurrent()
        // While migrated clear reconciliation is suspended, newer pick B commits locally!
        synchronized(lock) {
            runtime.recordCommittedSessionModelPickWithGuardLocked(
                key = sessDefault.key,
                manager = null,
                pick = pickB,
                effectiveManager = "mgr-a",
                defaultOwnerEpoch = discovery.ownerEstablishedSeqLocked(435L),
                expectedSupersededPick = persona.spacepro.state.ExpectedSupersededPick(pickA),
            )
            state.value = state.value.copy(sessions = listOf(sessS, sessDefault.copy(modelPick = pickB)))
        }
        // Delayed migrated clear snapshot returning null arrives -> MUST NOT overwrite newer pick B!
        migratedLookupGate.complete(listOf(sessS, sessDefault.copy(modelPick = null)))
        advanceUntilIdle()
        assertEquals("Migrated clear reconciliation must preserve origin mutSeq and NEVER roll back newer pick B!", pickB, state.value.sessions.first { it.key == sessDefault.key }.modelPick)

        // 7. R43-P2-20: Immediate post-restore reconciliation binds to originating local mutation seq so pinning the
        // restored pick before the reconcile job runs NEVER rolls back the pin!
        state.value = state.value.copy(selectedAssistantSessionKey = sessS.key)
        coordinator.refresh(expectedHubGen = 435L)
        advanceUntilIdle()
        synchronized(lock) {
            val rowA = sessS.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(rowA, sessDefault))
            runtime.seedObservedSessionModelPickLocked(rowA)
        }
        val restoreRecGate = CompletableDeferred<List<Session>>()
        chatSessionsGate = restoreRecGate
        api.overrideLastGood = LastGoodSpec(
            spec = ExecutionSpec(runtime = "codex", channel = "default", model = "gpt-5.4", effort = "medium"),
            launcher = "codex",
            machine = "mac",
            at = "2026-12-21T01:00:00Z",
        )
        coordinator.refresh(expectedHubGen = 435L)
        advanceUntilIdle()
        // Restore changes A -> unpinned B; immediate reconcile job suspends on restoreRecGate!
        val restoreAnsGate = CompletableDeferred<LastGoodRestore?>()
        api.restoreLastGoodGate = restoreAnsGate
        coordinator.restoreLastGoodModel(expectedHubGen = 435L)
        runCurrent()
        restoreAnsGate.complete(
            LastGoodRestore(
                ok = true,
                modelPick = pickB,
                lastGood = api.overrideLastGood,
            ),
        )
        runCurrent()
        assertEquals(pickB, state.value.sessions.first { it.key == sessS.key }.modelPick)
        // User immediately pins B -> pickBPinned!
        api.overridePinnedPick = pickBPinned
        coordinator.toggleModelPickPinned(pinned = true, expectedHubGen = 435L)
        runCurrent()
        assertEquals(pickBPinned, state.value.sessions.first { it.key == sessS.key }.modelPick)
        // Now delayed post-restore GET returns unpinned B -> MUST return Superseded and NEVER roll back pin!
        restoreRecGate.complete(listOf(sessS.copy(modelPick = pickB), sessDefault))
        advanceUntilIdle()
        assertEquals("Immediate post-restore reconcile must NEVER roll back a newer pin!", pickBPinned, state.value.sessions.first { it.key == sessS.key }.modelPick)
        api.overridePinnedPick = null
        coordinator.activeNonRootSegmentOverride = null
    }

    @Test
    fun coordinator_round44AuditRegressions() = runTest {
        val lock = Any()
        var clockMs = 1_000L
        val runtime = persona.spacepro.state.SpatialHubRuntime(lock).apply {
            lifecycleGen = 445L
            clockMsForTest = { clockMs }
        }
        val pickA = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium", pinned = false)
        val pickB = ModelPick(launcher = "codex", model = "gpt-5.4", effort = "medium", pinned = false)
        val pickBPinned = pickB.copy(pinned = true)
        val pickC = ModelPick(launcher = "gemini", model = "gemini-2.5-pro", effort = "low", pinned = false)
        val pickL = ModelPick(launcher = "claude", model = null, effort = null, pinned = false)
        val sessExplicit = Session(
            machineId = "mac",
            sessionId = "s-r44-exp",
            assistant = true,
            manager = "mgr-a",
            modelPick = pickA,
        )
        val sessDefault = Session(
            machineId = "mac",
            sessionId = "s-r44-def",
            assistant = true,
            manager = null,
            modelPick = pickA,
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live(
                    hubAddress = "https://hub.example.test",
                    hubId = "hub-r44",
                    connectionState = persona.core.contracts.api.ConnectionState.Online,
                ),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    persona.core.contracts.api.AssistantReadinessFeature,
                ),
                machines = listOf(Machine(id = "mac", name = "Mac", online = true, manager = "mgr-a")),
                sessions = listOf(sessExplicit, sessDefault),
                selectedAssistantSessionKey = sessDefault.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 445L),
            ),
        )
        val discovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(445L, s, "mgr-a")
        }
        var chatSessionsReturn: List<Session> = listOf(sessExplicit, sessDefault)
        var failChatSessionsWith: Throwable? = null
        var chatSessionsGate: CompletableDeferred<List<Session>>? = null
        var chatSessionsEntered: CompletableDeferred<Unit>? = null
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                chatSessionsEntered?.complete(Unit)
                chatSessionsGate?.let { g ->
                    chatSessionsGate = null
                    return g.await()
                }
                failChatSessionsWith?.let { throw it }
                return chatSessionsReturn
            }
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) =
                persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) { runtime.activeChatTransport = fakeChat }
        val api = FakeModelsAssistantManagement()
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = this,
            currentGenLocked = { 445L },
            activeScopeLocked = { this },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = discovery,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            markLocalModelPickClearedLocked = runtime::markLocalModelPickClearedLocked,
            fenceInFlightSessionReconcilesLocked = runtime::fenceInFlightSessionReconcilesLocked,
            hasRetiredLauncherOnlyBeforeImageLocked = runtime::hasRetiredLauncherOnlyBeforeImageLocked,
            retireLawfulLauncherOnlyBeforeImagesLocked = runtime::retireLawfulLauncherOnlyBeforeImagesLocked,
            isStaleRetiredPreClearPickLocked = runtime::isPickStaleAgainstClearLocked,
            onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            recordCommittedSessionModelPickWithGuardLocked = runtime::recordCommittedSessionModelPickWithGuardLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            sessionLocalMutationSeqLocked = runtime::localMutationPickSeqLocked,
            reconcileSessionWithOriginMutation = { g, k, m, e, ep, cleared, superseded, isClear, expectedMutSeq ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = g,
                    sessionKey = k,
                    state = state,
                    expectedManager = m,
                    expectedEffectiveManager = e,
                    expectedDefaultEpoch = ep,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                    expectedClearedPick = cleared,
                    expectedSupersededPick = superseded,
                    isClearReconcile = isClear,
                    expectedMutationSeq = expectedMutSeq,
                )
            },
        ).apply {
            assistantManagementOverride = api
            defaultManagerIdOverride = { "mgr-a" }
        }
        coordinator.refresh(expectedHubGen = 445L)
        advanceUntilIdle()

        // 1. R44-P2-10: Unchanged WS echo advancing lastWsRowEventSeqByKey still reports retainedClearGuardKeysOut
        // so scheduled TTL recheck is NOT canceled before guard expiry!
        clockMs = 1_000L
        chatSessionsReturn = listOf(sessExplicit, sessDefault.copy(modelPick = pickA))
        coordinator.clearModelPick(expectedHubGen = 445L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        val epochE1 = synchronized(lock) { discovery.ownerEstablishedSeqLocked(445L) }
        // Unchanged WS echo arrives advancing lastWsRowEventSeqByKey!
        synchronized(lock) {
            runtime.recordSessionRowEventLocked(sessDefault.copy(modelPick = pickA))
            val protectedOut = HashSet<SessionKey>()
            val expiredOut = HashSet<SessionKey>()
            val retainedOut = HashSet<SessionKey>()
            val snapStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDefault.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = epochE1,
                fullSnapshotStartSeq = snapStart,
                protectedBeforeImageKeysOut = protectedOut,
                fullSnapshotStartMs = clockMs + 500L,
                expiredClearGuardKeysOut = expiredOut,
                retainedClearGuardKeysOut = retainedOut,
            )
            assertTrue("Protected is skipped after WS seq advance", protectedOut.isEmpty())
            assertTrue("Retained guard MUST be reported so scheduled TTL recheck is NOT canceled!", sessDefault.key in retainedOut)
        }

        // 2. R44-P2-11: Same-manager epoch rotation (E1 -> E2) BEFORE refresh migrates pending clear still accepts
        // runtime's post-TTL guard expiry instead of losing it forever!
        synchronized(lock) {
            discovery.invalidateOwnershipLocked(445L)
            val s2 = discovery.nextSeqLocked()
            discovery.recordLocked(445L, s2, "mgr-a")
            val epochE2 = discovery.ownerEstablishedSeqLocked(445L)
            val expiredAfterTtl = HashSet<SessionKey>()
            val snapStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val overlaid = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDefault.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = epochE2,
                fullSnapshotStartSeq = snapStart,
                fullSnapshotStartMs = clockMs + persona.spacepro.state.SpatialHubRuntime.BEFORE_IMAGE_GUARD_TTL_MS + 1_000L,
                expiredClearGuardKeysOut = expiredAfterTtl,
            )
            assertTrue("Runtime must report guard expiry after TTL!", sessDefault.key in expiredAfterTtl)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 445L,
                sessions = overlaid,
                coveredKeys = setOf(sessDefault.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
                expiredClearGuardKeys = expiredAfterTtl,
            )
        }
        assertFalse("Coordinator must accept post-TTL guard expiry across E1->E2 epoch rotation!", state.value.assistantModels.clearReconcilePending)
        coordinator.refresh(expectedHubGen = 445L)
        advanceUntilIdle()
        assertFalse("Subsequent refresh must NOT resurrect an expired pending clear!", state.value.assistantModels.clearReconcilePending)

        // 3. R44-P2-12: Failed targeted lookup on unpinned launcher-only L (verified non-root) with NO intervening
        // post-clear snapshot/WS MUST NOT falsely confirm ModelPickCleared!
        state.value = state.value.copy(selectedAssistantSessionKey = sessExplicit.key)
        coordinator.refresh(expectedHubGen = 445L)
        advanceUntilIdle()
        coordinator.activeNonRootSegmentOverride = { true }
        synchronized(lock) {
            val rowL = sessExplicit.copy(modelPick = pickL)
            state.value = state.value.copy(sessions = listOf(rowL, sessDefault))
            runtime.seedObservedSessionModelPickLocked(rowL)
        }
        failChatSessionsWith = HubFailure(HubError.Timeout, "lookup failed")
        coordinator.clearModelPick(expectedHubGen = 445L)
        advanceUntilIdle()
        assertTrue("Failed lookup without post-clear evidence must keep clearReconcilePending=true!", state.value.assistantModels.clearReconcilePending)
        assertNotEquals(SpatialAssistantModelsNoticeKind.ModelPickCleared, state.value.assistantModels.feedbackKind)
        failChatSessionsWith = null

        // 4. R44-P2-13: Retry proving non-root removes L from preClearPickByScope so even if retry's targeted GET fails,
        // a subsequent authoritative full snapshot carrying L converges immediately!
        coordinator.activeNonRootSegmentOverride = { throw HubFailure(HubError.Timeout, "seg probe failed") } // Initial probe fails -> L stored in preClearPickByScope!
        synchronized(lock) {
            val rowL = sessExplicit.copy(modelPick = pickL)
            state.value = state.value.copy(sessions = listOf(rowL, sessDefault))
            runtime.seedObservedSessionModelPickLocked(rowL)
        }
        chatSessionsReturn = listOf(sessExplicit.copy(modelPick = pickL), sessDefault)
        coordinator.clearModelPick(expectedHubGen = 445L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Retry proves non-root, while targeted GET fails!
        coordinator.activeNonRootSegmentOverride = { true }
        failChatSessionsWith = HubFailure(HubError.Timeout, "retry lookup failed")
        coordinator.refresh(expectedHubGen = 445L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        failChatSessionsWith = null
        // Subsequent authoritative full snapshot carrying L MUST now be accepted as converged!
        synchronized(lock) {
            val rowL = sessExplicit.copy(modelPick = pickL)
            state.value = state.value.copy(sessions = listOf(rowL, sessDefault))
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 445L,
                sessions = listOf(rowL, sessDefault),
                coveredKeys = setOf(sessExplicit.key, sessDefault.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            )
        }
        assertFalse("Authoritative L snapshot must converge after retry cleared L from preClearPickByScope!", state.value.assistantModels.clearReconcilePending)
        coordinator.activeNonRootSegmentOverride = null

        // 5. R44-P2-14: Rotated-clear failure registers feedbackNonce so automatic refresh(preserveErrorFeedback=true)
        // clears the stale clear failure once reconciliation succeeds!
        state.value = state.value.copy(selectedAssistantSessionKey = sessDefault.key)
        coordinator.refresh(expectedHubGen = 445L)
        advanceUntilIdle()
        synchronized(lock) {
            val rowA = sessDefault.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(sessExplicit, rowA))
            runtime.seedObservedSessionModelPickLocked(rowA)
        }
        val firstClearGate = CompletableDeferred<List<Session>>()
        val firstClearEntered = CompletableDeferred<Unit>()
        chatSessionsGate = firstClearGate
        chatSessionsEntered = firstClearEntered
        coordinator.clearModelPick(expectedHubGen = 445L)
        runCurrent()
        // Rotate same default manager mgr-a while initial clear lookup is in flight!
        synchronized(lock) {
            discovery.invalidateOwnershipLocked(445L)
            val s3 = discovery.nextSeqLocked()
            discovery.recordLocked(445L, s3, "mgr-a")
        }
        // Rotated clear lookup fails, then automatic refresh(preserveErrorFeedback=true) succeeds with null!
        val rotatedGate = CompletableDeferred<List<Session>>()
        chatSessionsGate = rotatedGate
        chatSessionsEntered = null
        firstClearGate.complete(listOf(sessExplicit, sessDefault.copy(modelPick = null)))
        runCurrent()
        // Wait for rotated lookup to fail; refresh immediately succeeds with null!
        chatSessionsReturn = listOf(sessExplicit, sessDefault.copy(modelPick = null))
        rotatedGate.completeExceptionally(HubFailure(HubError.Timeout, "rotated lookup failed"))
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertNull("Automatic refresh succeeding after rotated-clear failure must clear the stale Failed error!", state.value.assistantModels.feedbackErrorKind)

        // 6. R44-P2-15: Readiness probe completing with Forbidden while initial Clear is in flight MUST be preserved!
        state.value = state.value.copy(selectedAssistantSessionKey = sessExplicit.key)
        coordinator.refresh(expectedHubGen = 445L)
        advanceUntilIdle()
        synchronized(lock) {
            val rowA = sessExplicit.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(rowA, sessDefault))
            runtime.seedObservedSessionModelPickLocked(rowA)
        }
        val probeGate = CompletableDeferred<AssistantReadiness>()
        api.readinessGate = probeGate
        coordinator.probeReadiness(expectedHubGen = 445L)
        runCurrent()
        val clearLookupGate = CompletableDeferred<List<Session>>()
        chatSessionsGate = clearLookupGate
        coordinator.clearModelPick(expectedHubGen = 445L)
        runCurrent()
        // Probe fails with Forbidden while Clear lookup is suspended!
        probeGate.completeExceptionally(HubFailure(HubError.Server, status = 403, detail = "forbidden probe"))
        runCurrent()
        assertEquals(SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.feedbackErrorKind)
        // Clear lookup now completes -> MUST preserve newer Forbidden feedback!
        clearLookupGate.complete(listOf(sessExplicit.copy(modelPick = null), sessDefault))
        advanceUntilIdle()
        assertEquals("Initial Clear completion must preserve newer readiness probe Forbidden error!", SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.feedbackErrorKind)

        // 7. R44-P2-16: Suspended pre-clear restore lookup returning pick C MUST NOT commit during Clear's segment discovery!
        synchronized(lock) {
            val rowA = sessExplicit.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(rowA, sessDefault))
            runtime.seedObservedSessionModelPickLocked(rowA)
        }
        val restoreLookupGate = CompletableDeferred<List<Session>>()
        chatSessionsGate = restoreLookupGate
        api.restoreLastGoodGate = CompletableDeferred<LastGoodRestore?>().apply {
            complete(LastGoodRestore(ok = true, modelPick = pickB))
        }
        coordinator.restoreLastGoodModel(expectedHubGen = 445L)
        runCurrent()
        assertEquals(pickB, state.value.sessions.first { it.key == sessExplicit.key }.modelPick)
        // Start Clear B, suspending inside segment discovery (`activeNonRootSegmentOverride`)!
        val segGate = CompletableDeferred<Boolean>()
        coordinator.activeNonRootSegmentOverride = { segGate.await() }
        coordinator.clearModelPick(expectedHubGen = 445L)
        runCurrent()
        // While Clear is suspended inside segment discovery, older restore lookup resolves with pre-clear C!
        chatSessionsReturn = listOf(sessExplicit.copy(modelPick = null), sessDefault)
        restoreLookupGate.complete(listOf(sessExplicit.copy(modelPick = pickC), sessDefault))
        runCurrent()
        assertNotEquals("Fenced pre-clear restore lookup MUST NOT publish pick C during Clear's segment discovery!", pickC, state.value.sessions.first { it.key == sessExplicit.key }.modelPick)
        segGate.complete(false)
        advanceUntilIdle()
        assertNull("Clear must converge to null instead of letting pre-clear C survive!", state.value.sessions.first { it.key == sessExplicit.key }.modelPick)
        coordinator.activeNonRootSegmentOverride = null

        // 8. R44-P2-17: Malformed-response restore recovery binds to pre-release local mutation seq so a newer pin
        // committed before recovery runs is NEVER overwritten by a stale unpinned response!
        synchronized(lock) {
            val rowB = sessExplicit.copy(modelPick = pickB)
            state.value = state.value.copy(sessions = listOf(rowB, sessDefault))
            runtime.seedObservedSessionModelPickLocked(rowB)
        }
        val protoRecoveryGate = CompletableDeferred<List<Session>>()
        chatSessionsGate = protoRecoveryGate
        api.failRestoreLastGoodWith = HubFailure(HubError.Protocol, "malformed 200", retryable = false)
        coordinator.restoreLastGoodModel(expectedHubGen = 445L)
        runCurrent()
        api.failRestoreLastGoodWith = null
        // User pins B -> pickBPinned BEFORE malformed recovery completes!
        api.overridePinnedPick = pickBPinned
        coordinator.toggleModelPickPinned(pinned = true, expectedHubGen = 445L)
        runCurrent()
        assertEquals(pickBPinned, state.value.sessions.first { it.key == sessExplicit.key }.modelPick)
        // Delayed malformed recovery returns stale unpinned B -> MUST return Superseded and NEVER overwrite pin!
        protoRecoveryGate.complete(listOf(sessExplicit.copy(modelPick = pickB), sessDefault))
        advanceUntilIdle()
        assertEquals("Malformed recovery must bind to pre-release mutSeq and NEVER overwrite newer pin!", pickBPinned, state.value.sessions.first { it.key == sessExplicit.key }.modelPick)
        api.overridePinnedPick = null

        // 9. R44-P2-18: Generic malformed recovery MUST NOT accept stale pre-clear pick A and destroy pendingClearGuardByKey!
        clockMs = 50_000L
        synchronized(lock) {
            val rowA = sessExplicit.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(rowA, sessDefault))
            runtime.seedObservedSessionModelPickLocked(rowA)
        }
        chatSessionsReturn = listOf(sessExplicit.copy(modelPick = pickA), sessDefault)
        coordinator.clearModelPick(expectedHubGen = 445L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Subsequent malformed restore triggers generic reconciliation while server still echoes stale A!
        api.failRestoreLastGoodWith = HubFailure(HubError.Protocol, "malformed restore", retryable = false)
        coordinator.restoreLastGoodModel(expectedHubGen = 445L)
        advanceUntilIdle()
        api.failRestoreLastGoodWith = null
        // Runtime's pendingClearGuardByKey MUST STILL BE INTACT and report expiry after TTL!
        synchronized(lock) {
            val expiredAfterGeneric = HashSet<SessionKey>()
            val snapStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val overlaid = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessExplicit.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapStart,
                fullSnapshotStartMs = clockMs + persona.spacepro.state.SpatialHubRuntime.BEFORE_IMAGE_GUARD_TTL_MS + 1_000L,
                expiredClearGuardKeysOut = expiredAfterGeneric,
            )
            assertTrue("Generic malformed recovery must NOT destroy unrelated pendingClearGuardByKey!", sessExplicit.key in expiredAfterGeneric)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 445L,
                sessions = overlaid,
                coveredKeys = setOf(sessExplicit.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
                expiredClearGuardKeys = expiredAfterGeneric,
            )
        }
        assertFalse("Preserved clear guard must expire cleanly after TTL!", state.value.assistantModels.clearReconcilePending)
    }

    @Test
    fun coordinator_round45AuditRegressions() = runTest {
        val lock = Any()
        var clockMs = 1_000L
        val runtime = persona.spacepro.state.SpatialHubRuntime(lock).apply {
            lifecycleGen = 455L
            clockMsForTest = { clockMs }
        }
        val pickA = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium", pinned = false)
        val pickB = ModelPick(launcher = "codex", model = "gpt-5.4", effort = "medium", pinned = false)
        val pickL = ModelPick(launcher = "claude", model = null, effort = null, pinned = false)
        val sessExp = Session(machineId = "mac", sessionId = "s-r45-exp", assistant = true, manager = "mgr-a", modelPick = pickA)
        val sessDef = Session(machineId = "mac", sessionId = "s-r45-def", assistant = true, manager = null, modelPick = pickA)
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r45", persona.core.contracts.api.ConnectionState.Online),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    persona.core.contracts.api.AssistantReadinessFeature,
                ),
                machines = listOf(Machine(id = "mac", name = "Mac", online = true, manager = "mgr-a")),
                sessions = listOf(sessExp, sessDef),
                selectedAssistantSessionKey = sessExp.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 455L),
            ),
        )
        val discovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(455L, s, "mgr-a")
        }
        var chatSessionsReturn: List<Session> = listOf(sessExp, sessDef)
        var chatSessionsGate: CompletableDeferred<List<Session>>? = null
        var failChatSessionsWith: Throwable? = null
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                chatSessionsGate?.let { g ->
                    chatSessionsGate = null
                    return g.await()
                }
                failChatSessionsWith?.let { throw it }
                return chatSessionsReturn
            }
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) = persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) { runtime.activeChatTransport = fakeChat }
        val api = FakeModelsAssistantManagement()
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = this,
            currentGenLocked = { 455L },
            activeScopeLocked = { this },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = discovery,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            markLocalModelPickClearedLocked = runtime::markLocalModelPickClearedLocked,
            fenceInFlightSessionReconcilesLocked = runtime::fenceInFlightSessionReconcilesLocked,
            hasRetiredLauncherOnlyBeforeImageLocked = runtime::hasRetiredLauncherOnlyBeforeImageLocked,
            retireLawfulLauncherOnlyBeforeImagesLocked = runtime::retireLawfulLauncherOnlyBeforeImagesLocked,
            isStaleRetiredPreClearPickLocked = runtime::isPickStaleAgainstClearLocked,
            onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            recordCommittedSessionModelPickWithGuardLocked = runtime::recordCommittedSessionModelPickWithGuardLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            sessionLocalMutationSeqLocked = runtime::localMutationPickSeqLocked,
            reconcileSessionWithOriginMutation = { g, k, m, e, ep, cleared, superseded, isClear, expectedMutSeq ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = g,
                    sessionKey = k,
                    state = state,
                    expectedManager = m,
                    expectedEffectiveManager = e,
                    expectedDefaultEpoch = ep,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                    expectedClearedPick = cleared,
                    expectedSupersededPick = superseded,
                    isClearReconcile = isClear,
                    expectedMutationSeq = expectedMutSeq,
                )
            },
        ).apply {
            assistantManagementOverride = api
            defaultManagerIdOverride = { "mgr-a" }
        }
        coordinator.refresh(expectedHubGen = 455L)
        advanceUntilIdle()

        // 1. R45-P2-10: Restore A->B, start full snapshot carrying stale A, Clear B suspends in segment discovery,
        // older full snapshot commits -> preliminary clear guard protects B from reverting to retired stale A!
        clockMs = 1_000L
        api.restoreLastGoodGate = CompletableDeferred<LastGoodRestore?>().apply { complete(LastGoodRestore(ok = true, modelPick = pickB)) }
        chatSessionsReturn = listOf(sessExp.copy(modelPick = pickA), sessDef)
        coordinator.restoreLastGoodModel(expectedHubGen = 455L)
        advanceUntilIdle()
        assertEquals(pickB, state.value.sessions.first { it.key == sessExp.key }.modelPick)
        val snapStartBeforeClear = synchronized(lock) { runtime.nextFullSessionsSnapshotStartSeqLocked() }
        val startSeqsBeforeClear = synchronized(lock) { runtime.snapshotLocalCommittedPickSeqsLocked() }
        val segGate = CompletableDeferred<Boolean>()
        coordinator.activeNonRootSegmentOverride = { segGate.await() }
        coordinator.clearModelPick(expectedHubGen = 455L)
        runCurrent()
        // Pre-clear full snapshot carrying retired stale A arrives while segment discovery is suspended!
        val overlaidDuringSeg = synchronized(lock) {
            val prot = HashSet<SessionKey>()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessExp.copy(modelPick = pickA), sessDef),
                startLocalPickSeqs = startSeqsBeforeClear,
                fullSnapshotStartSeq = snapStartBeforeClear,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 100L,
            )
            assertTrue("Preliminary clear guard must protect session from retired stale A during segment discovery!", sessExp.key in prot)
            state.value = state.value.copy(sessions = out)
            out
        }
        assertEquals("Stale A must NOT become visible during segment discovery!", pickB, overlaidDuringSeg.first { it.key == sessExp.key }.modelPick)
        chatSessionsReturn = listOf(sessExp.copy(modelPick = null), sessDef)
        segGate.complete(false)
        advanceUntilIdle()
        assertNull(state.value.sessions.first { it.key == sessExp.key }.modelPick)
        coordinator.activeNonRootSegmentOverride = null

        // 2. R45-P2-11: In-flight clear expiry across E1->E2 rotation MUST NOT launch a fresh rotated reconciliation!
        clockMs = 10_000L
        state.value = state.value.copy(selectedAssistantSessionKey = sessDef.key)
        coordinator.refresh(expectedHubGen = 455L)
        advanceUntilIdle()
        synchronized(lock) {
            val defA = sessDef.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(sessExp, defA))
            runtime.seedObservedSessionModelPickLocked(defA)
        }
        val e1ClearGate = CompletableDeferred<List<Session>>()
        chatSessionsGate = e1ClearGate
        coordinator.clearModelPick(expectedHubGen = 455L)
        runCurrent()
        // Rotate mgr-a E1 -> E2 and commit post-TTL stale snapshot expiring runtime's guard!
        synchronized(lock) {
            discovery.invalidateOwnershipLocked(455L)
            val s2 = discovery.nextSeqLocked()
            discovery.recordLocked(455L, s2, "mgr-a")
            val epochE2 = discovery.ownerEstablishedSeqLocked(455L)
            val expOut = HashSet<SessionKey>()
            val snapStart = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val overlaid = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessExp, sessDef.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = epochE2,
                fullSnapshotStartSeq = snapStart,
                fullSnapshotStartMs = clockMs + persona.spacepro.state.SpatialHubRuntime.BEFORE_IMAGE_GUARD_TTL_MS + 1_000L,
                expiredClearGuardKeysOut = expOut,
            )
            assertTrue(sessDef.key in expOut)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 455L,
                sessions = overlaid,
                coveredKeys = setOf(sessDef.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
                expiredClearGuardKeys = expOut,
            )
        }
        // Release E1 lookup returning stale A -> MUST retire cleanly WITHOUT launching rotated clear reconciliation!
        chatSessionsReturn = listOf(sessExp, sessDef.copy(modelPick = pickA))
        e1ClearGate.complete(listOf(sessExp, sessDef.copy(modelPick = pickA)))
        advanceUntilIdle()
        assertFalse("Expired E1 clear MUST NOT launch fresh rotated clear reconciliation!", state.value.assistantModels.clearReconcilePending)
        coordinator.refresh(expectedHubGen = 455L)
        advanceUntilIdle()
        assertFalse("Subsequent refresh must NOT resurrect expired E1->E2 clear!", state.value.assistantModels.clearReconcilePending)

        // 3. R45-P2-12: Repeating Clear (probe fails -> L stored; second Clear proves non-root -> clearedPick==null)
        // removes stale L from preClearPickByScope so authoritative L snapshot converges!
        state.value = state.value.copy(selectedAssistantSessionKey = sessExp.key)
        coordinator.refresh(expectedHubGen = 455L)
        advanceUntilIdle()
        synchronized(lock) {
            val rowL = sessExp.copy(modelPick = pickL)
            state.value = state.value.copy(sessions = listOf(rowL, sessDef))
            runtime.seedObservedSessionModelPickLocked(rowL)
        }
        coordinator.activeNonRootSegmentOverride = { throw HubFailure(HubError.Timeout, "probe fail") }
        chatSessionsReturn = listOf(sessExp.copy(modelPick = pickL), sessDef)
        coordinator.clearModelPick(expectedHubGen = 455L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Repeat Clear proving non-root while targeted GET fails!
        coordinator.activeNonRootSegmentOverride = { true }
        failChatSessionsWith = HubFailure(HubError.Timeout, "lookup fail")
        coordinator.clearModelPick(expectedHubGen = 455L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        failChatSessionsWith = null
        synchronized(lock) {
            val rowL = sessExp.copy(modelPick = pickL)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 455L,
                sessions = listOf(rowL, sessDef),
                coveredKeys = setOf(sessExp.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            )
        }
        assertFalse("Second Clear proving non-root must remove stale L from preClearPickByScope!", state.value.assistantModels.clearReconcilePending)
        coordinator.activeNonRootSegmentOverride = null

        // 4. R45-P2-13: Successful generic recovery returning null retires coordinator's pending Clear(A) instead of
        // leaving an orphaned pending clear banner after runtime deleted pendingClearGuardByKey!
        synchronized(lock) {
            val rowA = sessExp.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(rowA, sessDef))
            runtime.seedObservedSessionModelPickLocked(rowA)
        }
        chatSessionsReturn = listOf(sessExp.copy(modelPick = pickA), sessDef)
        coordinator.clearModelPick(expectedHubGen = 455L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Malformed restore triggers generic recovery returning authoritative null!
        api.failRestoreLastGoodWith = HubFailure(HubError.Protocol, "malformed 200", retryable = false)
        chatSessionsReturn = listOf(sessExp.copy(modelPick = null), sessDef)
        coordinator.restoreLastGoodModel(expectedHubGen = 455L)
        advanceUntilIdle()
        api.failRestoreLastGoodWith = null
        assertFalse("Successful generic recovery applying null must retire coordinator's pending clear!", state.value.assistantModels.clearReconcilePending)

        // 5. R45-P2-14: Rotated-clear failure MUST preserve newer readiness probe 403 error and NEVER replace it!
        state.value = state.value.copy(selectedAssistantSessionKey = sessDef.key)
        coordinator.refresh(expectedHubGen = 455L)
        advanceUntilIdle()
        synchronized(lock) {
            val defA = sessDef.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(sessExp, defA))
            runtime.seedObservedSessionModelPickLocked(defA)
        }
        val initClearGate = CompletableDeferred<List<Session>>()
        chatSessionsGate = initClearGate
        coordinator.clearModelPick(expectedHubGen = 455L)
        runCurrent()
        // Rotate mgr-a E2 -> E3!
        val epochE3 = synchronized(lock) {
            discovery.invalidateOwnershipLocked(455L)
            val s3 = discovery.nextSeqLocked()
            discovery.recordLocked(455L, s3, "mgr-a")
            discovery.ownerEstablishedSeqLocked(455L)
        }
        // Suspend rotated clear reconciliation; meanwhile sync E3 panel & complete readiness probe with 403!
        val rotatedGate = CompletableDeferred<List<Session>>()
        chatSessionsGate = rotatedGate
        initClearGate.complete(listOf(sessExp, sessDef.copy(modelPick = pickA)))
        runCurrent()
        state.value = state.value.copy(
            assistantModels = state.value.assistantModels.copy(loadedPinnedManagerEpoch = epochE3),
        )
        api.failReadinessWith = HubFailure(HubError.Server, status = 403, detail = "readiness forbidden")
        coordinator.probeReadiness(expectedHubGen = 455L)
        runCurrent()
        api.failReadinessWith = null
        assertEquals(SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.feedbackErrorKind)
        // Rotated clear fails, then automatic refresh reconciles null -> Forbidden MUST survive!
        chatSessionsReturn = listOf(sessExp, sessDef.copy(modelPick = null))
        rotatedGate.completeExceptionally(HubFailure(HubError.Timeout, "rotated failed"))
        advanceUntilIdle()
        assertEquals("Rotated-clear failure & refresh must preserve newer readiness Forbidden error!", SpatialAssistantModelsErrorKind.Forbidden, state.value.assistantModels.feedbackErrorKind)

        // 6. R45-P2-15: Refresh reconciling clear to null while roles suspends, then WS delivers model B ->
        // publication revalidates live row and MUST NOT announce ModelPickClearConfirmed while displaying model B!
        state.value = state.value.copy(selectedAssistantSessionKey = sessExp.key)
        coordinator.refresh(expectedHubGen = 455L)
        advanceUntilIdle()
        synchronized(lock) {
            val rowA = sessExp.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(rowA, sessDef))
            runtime.seedObservedSessionModelPickLocked(rowA)
        }
        chatSessionsReturn = listOf(sessExp.copy(modelPick = pickA), sessDef)
        coordinator.clearModelPick(expectedHubGen = 455L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Refresh reconciles clear to null, then suspends on roles!
        chatSessionsReturn = listOf(sessExp.copy(modelPick = null), sessDef)
        val rolesHold = CompletableDeferred<ModelRolesView>()
        api.rolesGate = rolesHold
        coordinator.refresh(expectedHubGen = 455L)
        runCurrent()
        // Before refresh commits, another device selects explicit model B via WS!
        synchronized(lock) {
            val rowB = sessExp.copy(modelPick = pickB)
            state.value = state.value.copy(sessions = listOf(rowB, sessDef))
            runtime.recordSessionRowEventLocked(rowB)
        }
        rolesHold.complete(api.rolesView)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertNull("Refresh must NOT announce ModelPickClearConfirmed when live session row already moved to model B!", state.value.assistantModels.feedbackKind)
        assertNull(state.value.assistantModels.feedbackErrorKind)
    }

    @Test
    fun coordinator_round46AuditRegressions() = runTest {
        val lock = Any()
        var clockMs = 1_000L
        val runtime = persona.spacepro.state.SpatialHubRuntime(lock).apply {
            lifecycleGen = 465L
            clockMsForTest = { clockMs }
        }
        val pickA = ModelPick(launcher = "claude", model = "claude-opus-4-7", effort = "high", pinned = true)
        val pickB = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium", pinned = false)
        val sessExp = Session(
            machineId = "m1",
            sessionId = "s-r46-exp",
            assistant = true,
            manager = "mgr-a",
            modelPick = pickA,
        )
        val sessDef = Session(
            machineId = "m1",
            sessionId = "s-r46-def",
            assistant = true,
            manager = null,
            modelPick = pickA,
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r46", persona.core.contracts.api.ConnectionState.Online),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    persona.core.contracts.api.AssistantReadinessFeature,
                ),
                machines = listOf(Machine(id = "m1", name = "M1", online = true, manager = "mgr-a")),
                sessions = listOf(sessExp, sessDef),
                selectedAssistantSessionKey = sessExp.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 465L),
            ),
        )
        val discovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(465L, s, "mgr-a")
        }
        var chatSessionsReturn: List<Session> = listOf(sessExp, sessDef)
        var chatSessionsGate: CompletableDeferred<List<Session>>? = null
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                chatSessionsGate?.let { gate ->
                    chatSessionsGate = null
                    return gate.await()
                }
                return chatSessionsReturn
            }
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) = persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.activeChatTransport = fakeChat
            runtime.seedObservedSessionModelPickLocked(sessExp)
            runtime.seedObservedSessionModelPickLocked(sessDef)
        }
        val api = FakeModelsAssistantManagement()
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = this,
            currentGenLocked = { 465L },
            activeScopeLocked = { this },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = discovery,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            markLocalModelPickClearedLocked = runtime::markLocalModelPickClearedLocked,
            fenceInFlightSessionReconcilesLocked = runtime::fenceInFlightSessionReconcilesLocked,
            hasRetiredLauncherOnlyBeforeImageLocked = runtime::hasRetiredLauncherOnlyBeforeImageLocked,
            retireLawfulLauncherOnlyBeforeImagesLocked = runtime::retireLawfulLauncherOnlyBeforeImagesLocked,
            isStaleRetiredPreClearPickLocked = runtime::isPickStaleAgainstClearLocked,
            onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            recordCommittedSessionModelPickWithGuardLocked = runtime::recordCommittedSessionModelPickWithGuardLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            sessionLocalMutationSeqLocked = runtime::localMutationPickSeqLocked,
            reconcileSessionWithOriginMutation = { g, k, m, e, ep, cleared, superseded, isClear, expectedMutSeq ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = g,
                    sessionKey = k,
                    state = state,
                    expectedManager = m,
                    expectedEffectiveManager = e,
                    expectedDefaultEpoch = ep,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                    expectedClearedPick = cleared,
                    expectedSupersededPick = superseded,
                    isClearReconcile = isClear,
                    expectedMutationSeq = expectedMutSeq,
                )
            },
        ).apply {
            assistantManagementOverride = api
            defaultManagerIdOverride = { "mgr-a" }
        }
        coordinator.refresh(expectedHubGen = 465L)
        advanceUntilIdle()

        // 1. R46-P2-11: While DELETE is in flight, WS delivers `modelPick = null`. DELETE completes and suspends in
        // segment discovery. A full snapshot starting after WS returns lagging kept row A within TTL -> preliminary
        // guard MUST preserve `null` (NEVER reverting to A!).
        clockMs = 2_000L
        val deleteHold = CompletableDeferred<Unit>()
        api.clearModelPickGate = deleteHold
        val segHold = CompletableDeferred<Boolean>()
        coordinator.activeNonRootSegmentOverride = { segHold.await() }
        coordinator.clearModelPick(expectedHubGen = 465L)
        runCurrent()
        // Authoritative WS row with modelPick = null arrives while DELETE is outstanding!
        synchronized(lock) {
            val wsNull = sessExp.copy(modelPick = null)
            state.value = state.value.copy(sessions = listOf(wsNull, sessDef))
            runtime.recordSessionRowEventLocked(wsNull)
        }
        deleteHold.complete(Unit)
        runCurrent()
        // Full HTTP snapshot starts AFTER the WS null event and returns lagging kept row A within guard TTL!
        val snapStartAfterWs = synchronized(lock) { runtime.nextFullSessionsSnapshotStartSeqLocked() }
        val startSeqsAfterWs = synchronized(lock) { runtime.snapshotLocalCommittedPickSeqsLocked() }
        val overlaid = synchronized(lock) {
            val prot = HashSet<SessionKey>()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessExp.copy(modelPick = pickA), sessDef),
                startLocalPickSeqs = startSeqsAfterWs,
                fullSnapshotStartSeq = snapStartAfterWs,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 50L,
            )
            assertTrue("Preliminary guard must protect authoritative null from lagging row A!", sessExp.key in prot)
            state.value = state.value.copy(sessions = out)
            out
        }
        assertNull("Preliminary guard MUST NOT turn authoritative null back into old pick A!", overlaid.first { it.key == sessExp.key }.modelPick)
        segHold.complete(false)
        advanceUntilIdle()
        assertFalse("Already-converged clear must finish without pending banner!", state.value.assistantModels.clearReconcilePending)
        assertNull(state.value.sessions.first { it.key == sessExp.key }.modelPick)
        coordinator.activeNonRootSegmentOverride = null

        // 2. R46-P2-12: Default-bound clear of A fails at E1 -> refresh retry suspends targeted GET -> WS delivers
        // null (retiring pending token & removing runtime guard) -> another device re-selects A & rotates mgr-a to E2
        // -> E1 GET returns OwnershipInvalidated -> MUST NOT resurrect pending clear into E2!
        clockMs = 10_000L
        state.value = state.value.copy(selectedAssistantSessionKey = sessDef.key)
        coordinator.refresh(expectedHubGen = 465L)
        advanceUntilIdle()
        synchronized(lock) {
            val defA = sessDef.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(sessExp.copy(modelPick = null), defA))
            runtime.seedObservedSessionModelPickLocked(defA)
        }
        // Fail initial clear reconciliation at E1 so clear is pending.
        chatSessionsReturn = listOf(sessExp.copy(modelPick = null), sessDef.copy(modelPick = pickA))
        coordinator.clearModelPick(expectedHubGen = 465L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Start refresh retry and suspend its targeted GET at E1!
        val e1RetryGet = CompletableDeferred<List<Session>>()
        chatSessionsGate = e1RetryGet
        coordinator.refresh(expectedHubGen = 465L)
        runCurrent()
        // Authoritative WS null row arrives -> retires E1 pending token and removes runtime guard!
        synchronized(lock) {
            val wsDefNull = sessDef.copy(modelPick = null)
            state.value = state.value.copy(sessions = listOf(sessExp.copy(modelPick = null), wsDefNull))
            runtime.recordSessionRowEventLocked(wsDefNull)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 465L,
                sessions = listOf(wsDefNull),
                coveredKeys = setOf(sessDef.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            )
        }
        assertFalse("WS null row must retire pending clear immediately!", state.value.assistantModels.clearReconcilePending)
        // Another device re-selects A and mgr-a rotates E1 -> E2!
        synchronized(lock) {
            val wsDefA = sessDef.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(sessExp.copy(modelPick = null), wsDefA))
            runtime.recordSessionRowEventLocked(wsDefA)
            discovery.invalidateOwnershipLocked(465L)
            val seqE2 = discovery.nextSeqLocked()
            discovery.recordLocked(465L, seqE2, "mgr-a")
        }
        // Release suspended E1 GET (runtime returns OwnershipInvalidated); follow-up refresh runs at E2 with authoritative A!
        chatSessionsReturn = listOf(sessExp.copy(modelPick = null), sessDef.copy(modelPick = pickA))
        e1RetryGet.complete(listOf(sessExp.copy(modelPick = null), sessDef.copy(modelPick = pickA)))
        advanceUntilIdle()
        assertFalse("Retired clear MUST NOT resurrect pending clear into E2!", state.value.assistantModels.clearReconcilePending)
        assertEquals("Authoritative E2 pick A must stay intact!", pickA, state.value.sessions.first { it.key == sessDef.key }.modelPick)

        // 3. R46-P2-13: WS clear confirmation during suspended refresh retry followed by WS explicit model B before
        // refresh completes -> ModelPickClearConfirmed MUST be cleared both immediately and at refresh commit!
        clockMs = 20_000L
        state.value = state.value.copy(selectedAssistantSessionKey = sessExp.key)
        coordinator.refresh(expectedHubGen = 465L)
        advanceUntilIdle()
        synchronized(lock) {
            val rowA = sessExp.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(rowA, sessDef))
            runtime.seedObservedSessionModelPickLocked(rowA)
        }
        chatSessionsReturn = listOf(sessExp.copy(modelPick = pickA), sessDef)
        coordinator.clearModelPick(expectedHubGen = 465L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        val retryGetHold = CompletableDeferred<List<Session>>()
        val rolesHold = CompletableDeferred<ModelRolesView>()
        chatSessionsGate = retryGetHold
        api.rolesGate = rolesHold
        coordinator.refresh(expectedHubGen = 465L, preserveErrorFeedback = true)
        runCurrent()
        // WS delivers null -> retires pending clear and publishes ModelPickClearConfirmed with newer nonce!
        synchronized(lock) {
            val wsNull = sessExp.copy(modelPick = null)
            state.value = state.value.copy(sessions = listOf(wsNull, sessDef))
            runtime.recordSessionRowEventLocked(wsNull)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 465L,
                sessions = listOf(wsNull),
                coveredKeys = setOf(sessExp.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            )
        }
        assertEquals(SpatialAssistantModelsNoticeKind.ModelPickClearConfirmed, state.value.assistantModels.feedbackKind)
        // Release retry GET (suspending on roles fetch), then deliver explicit model B via WS!
        retryGetHold.complete(listOf(sessExp.copy(modelPick = null), sessDef))
        runCurrent()
        synchronized(lock) {
            val wsB = sessExp.copy(modelPick = pickB)
            state.value = state.value.copy(sessions = listOf(wsB, sessDef))
            runtime.recordSessionRowEventLocked(wsB)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 465L,
                sessions = listOf(wsB),
                coveredKeys = setOf(sessExp.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            )
        }
        assertNull("WS explicit model B must clear obsolete ModelPickClearConfirmed immediately!", state.value.assistantModels.feedbackKind)
        rolesHold.complete(api.rolesView)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertNull("Refresh commit must NOT preserve or restore ModelPickClearConfirmed alongside explicit model B!", state.value.assistantModels.feedbackKind)
        assertEquals(pickB, state.value.sessions.first { it.key == sessExp.key }.modelPick)
    }

    @Test
    fun coordinator_round47AuditRegressions() = runTest {
        val lock = Any()
        var clockMs = 1_000L
        val runtime = persona.spacepro.state.SpatialHubRuntime(lock).apply {
            lifecycleGen = 475L
            clockMsForTest = { clockMs }
        }
        val pickA = ModelPick(launcher = "claude", model = "claude-opus-4-7", effort = "high", pinned = true)
        val sessExp = Session(machineId = "m1", sessionId = "s-r47-exp", assistant = true, manager = "mgr-a", modelPick = pickA)
        val sessDef = Session(machineId = "m1", sessionId = "s-r47-def", assistant = true, manager = null, modelPick = pickA)
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r47", persona.core.contracts.api.ConnectionState.Online),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    persona.core.contracts.api.AssistantReadinessFeature,
                ),
                machines = listOf(Machine(id = "m1", name = "M1", online = true, manager = "mgr-a")),
                sessions = listOf(sessExp, sessDef),
                selectedAssistantSessionKey = sessDef.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 475L),
            ),
        )
        val discovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(475L, s, "mgr-a")
        }
        var chatSessionsReturn: List<Session> = listOf(sessExp, sessDef)
        val chatSessionsGates = ArrayDeque<CompletableDeferred<List<Session>>>()
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                chatSessionsGates.removeFirstOrNull()?.let { return it.await() }
                return chatSessionsReturn
            }
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) = persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.activeChatTransport = fakeChat
            runtime.seedObservedSessionModelPickLocked(sessExp)
            runtime.seedObservedSessionModelPickLocked(sessDef)
        }
        val api = FakeModelsAssistantManagement()
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = this,
            currentGenLocked = { 475L },
            activeScopeLocked = { this },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = discovery,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            markLocalModelPickClearedLocked = runtime::markLocalModelPickClearedLocked,
            fenceInFlightSessionReconcilesLocked = runtime::fenceInFlightSessionReconcilesLocked,
            hasRetiredLauncherOnlyBeforeImageLocked = runtime::hasRetiredLauncherOnlyBeforeImageLocked,
            retireLawfulLauncherOnlyBeforeImagesLocked = runtime::retireLawfulLauncherOnlyBeforeImagesLocked,
            isStaleRetiredPreClearPickLocked = runtime::isPickStaleAgainstClearLocked,
            onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            recordCommittedSessionModelPickWithGuardLocked = runtime::recordCommittedSessionModelPickWithGuardLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            sessionLocalMutationSeqLocked = runtime::localMutationPickSeqLocked,
            reconcileSessionWithOriginMutation = { g, k, m, e, ep, cleared, superseded, isClear, expectedMutSeq ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = g,
                    sessionKey = k,
                    state = state,
                    expectedManager = m,
                    expectedEffectiveManager = e,
                    expectedDefaultEpoch = ep,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                    expectedClearedPick = cleared,
                    expectedSupersededPick = superseded,
                    isClearReconcile = isClear,
                    expectedMutationSeq = expectedMutSeq,
                )
            },
        ).apply {
            assistantManagementOverride = api
            defaultManagerIdOverride = { "mgr-a" }
        }
        coordinator.refresh(expectedHubGen = 475L)
        advanceUntilIdle()

        // 1. R47-P2-11: Clear default-bound session at E1 and suspend its FIRST targeted GET after DELETE succeeds.
        // Rotate mgr-a to E2 and run a Models refresh BEFORE releasing E1 GET -> refresh MUST migrate the unsettled
        // initial clear forward into E2 so the clear is NEVER silently lost when E1 GET returns OwnershipInvalidated!
        clockMs = 2_000L
        val e1FirstGet = CompletableDeferred<List<Session>>()
        chatSessionsGates.addLast(e1FirstGet)
        coordinator.clearModelPick(expectedHubGen = 475L)
        runCurrent()
        // Rotate mgr-a E1 -> E2 and run refresh while E1 GET is still suspended; E2 GET also lags with pickA!
        synchronized(lock) {
            discovery.invalidateOwnershipLocked(475L)
            val seqE2 = discovery.nextSeqLocked()
            discovery.recordLocked(475L, seqE2, "mgr-a")
        }
        chatSessionsReturn = listOf(sessExp, sessDef.copy(modelPick = pickA))
        coordinator.refresh(expectedHubGen = 475L)
        advanceUntilIdle()
        // Release E1's suspended GET (runtime returns OwnershipInvalidated)
        e1FirstGet.complete(listOf(sessExp, sessDef.copy(modelPick = pickA)))
        advanceUntilIdle()
        assertTrue("Migrated E2 clear must remain pending when E2 GET still lags!", state.value.assistantModels.clearReconcilePending)
        // Next refresh converges E2 to null!
        chatSessionsReturn = listOf(sessExp, sessDef.copy(modelPick = null))
        coordinator.refresh(expectedHubGen = 475L)
        advanceUntilIdle()
        assertFalse("Migrated E2 clear must converge cleanly once server publishes null!", state.value.assistantModels.clearReconcilePending)
        assertNull(state.value.sessions.first { it.key == sessDef.key }.modelPick)

        // 2. R47-P2-12: Clear A, allow DELETE to finish (installing preliminary guard), suspend segment discovery,
        // THEN deliver authoritative WS `modelPick = null`, THEN start full HTTP snapshot returning lagging A within
        // guard TTL -> preliminary guard advanced by WS null MUST preserve `null` instead of regressing to A!
        clockMs = 10_000L
        state.value = state.value.copy(selectedAssistantSessionKey = sessExp.key)
        coordinator.refresh(expectedHubGen = 475L)
        advanceUntilIdle()
        synchronized(lock) {
            val rowA = sessExp.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(rowA, sessDef.copy(modelPick = null)))
            runtime.seedObservedSessionModelPickLocked(rowA)
        }
        val segHold = CompletableDeferred<Boolean>()
        coordinator.activeNonRootSegmentOverride = { segHold.await() }
        coordinator.clearModelPick(expectedHubGen = 475L)
        runCurrent()
        // DELETE has completed and preliminary guard is installed; NOW deliver WS `modelPick = null` during segment discovery!
        synchronized(lock) {
            val wsNull = sessExp.copy(modelPick = null)
            state.value = state.value.copy(sessions = listOf(wsNull, sessDef.copy(modelPick = null)))
            runtime.recordSessionRowEventLocked(wsNull)
        }
        // Start a full HTTP snapshot AFTER the WS null event and return lagging kept row A within guard TTL!
        val snapStartAfterWs = synchronized(lock) { runtime.nextFullSessionsSnapshotStartSeqLocked() }
        val startSeqsAfterWs = synchronized(lock) { runtime.snapshotLocalCommittedPickSeqsLocked() }
        val overlaid = synchronized(lock) {
            val prot = HashSet<SessionKey>()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessExp.copy(modelPick = pickA), sessDef.copy(modelPick = null)),
                startLocalPickSeqs = startSeqsAfterWs,
                fullSnapshotStartSeq = snapStartAfterWs,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 50L,
            )
            assertTrue("Advanced preliminary guard must protect WS null from lagging row A!", sessExp.key in prot)
            state.value = state.value.copy(sessions = out)
            out
        }
        assertNull("WS clear arriving during segment discovery MUST NOT regress to A!", overlaid.first { it.key == sessExp.key }.modelPick)
        segHold.complete(false)
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)
        assertNull(state.value.sessions.first { it.key == sessExp.key }.modelPick)
        coordinator.activeNonRootSegmentOverride = null
    }

    @Test
    fun coordinator_round48AuditRegressions() = runTest {
        val lock = Any()
        var clockMs = 1_000L
        val runtime = persona.spacepro.state.SpatialHubRuntime(lock).apply {
            lifecycleGen = 485L
            clockMsForTest = { clockMs }
        }
        val pickA = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "high")
        val sessDef = Session(
            machineId = "mac",
            sessionId = "s-r48-def",
            assistant = true,
            manager = null,
            modelPick = pickA,
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r48", persona.core.contracts.api.ConnectionState.Online),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    persona.core.contracts.api.AssistantReadinessFeature,
                ),
                machines = listOf(Machine(id = "mac", name = "Mac", online = true, manager = "mgr-a")),
                sessions = listOf(sessDef),
                selectedAssistantSessionKey = sessDef.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 485L),
            ),
        )
        val discovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(485L, s, "mgr-a")
        }
        var chatSessionsReturn: List<Session> = listOf(sessDef)
        var chatSessionsError: Throwable? = null
        val chatSessionsGates = ArrayDeque<CompletableDeferred<List<Session>>>()
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                chatSessionsGates.removeFirstOrNull()?.let { return it.await() }
                chatSessionsError?.let { err -> throw err }
                return chatSessionsReturn
            }
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) = persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.activeChatTransport = fakeChat
            runtime.seedObservedSessionModelPickLocked(sessDef)
        }
        val api = FakeModelsAssistantManagement()
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = this,
            currentGenLocked = { 485L },
            activeScopeLocked = { this },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = discovery,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            markLocalModelPickClearedLocked = runtime::markLocalModelPickClearedLocked,
            fenceInFlightSessionReconcilesLocked = runtime::fenceInFlightSessionReconcilesLocked,
            hasRetiredLauncherOnlyBeforeImageLocked = runtime::hasRetiredLauncherOnlyBeforeImageLocked,
            retireLawfulLauncherOnlyBeforeImagesLocked = runtime::retireLawfulLauncherOnlyBeforeImagesLocked,
            isStaleRetiredPreClearPickLocked = runtime::isPickStaleAgainstClearLocked,
            onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            recordCommittedSessionModelPickWithGuardLocked = runtime::recordCommittedSessionModelPickWithGuardLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            sessionLocalMutationSeqLocked = runtime::localMutationPickSeqLocked,
            reconcileSessionWithOriginMutation = { g, k, m, e, ep, cleared, superseded, isClear, expectedMutSeq ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = g,
                    sessionKey = k,
                    state = state,
                    expectedManager = m,
                    expectedEffectiveManager = e,
                    expectedDefaultEpoch = ep,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                    expectedClearedPick = cleared,
                    expectedSupersededPick = superseded,
                    isClearReconcile = isClear,
                    expectedMutationSeq = expectedMutSeq,
                )
            },
        ).apply {
            assistantManagementOverride = api
            defaultManagerIdOverride = { "mgr-a" }
        }
        coordinator.refresh(expectedHubGen = 485L)
        advanceUntilIdle()

        // 1. R48-P2-8: Migrated E1 initial clear converged cleanly at E2 MUST NOT be resurrected by a subsequent E2->E3
        // same-owner refresh while E1's initial targeted GET is still suspended!
        clockMs = 2_000L
        val e1InitialGet = CompletableDeferred<List<Session>>()
        chatSessionsGates.addLast(e1InitialGet)
        coordinator.clearModelPick(expectedHubGen = 485L)
        runCurrent()
        // Rotate mgr-a E1 -> E2 and refresh; E2's migrated reconciliation succeeds with null!
        synchronized(lock) {
            discovery.invalidateOwnershipLocked(485L)
            val seqE2 = discovery.nextSeqLocked()
            discovery.recordLocked(485L, seqE2, "mgr-a")
        }
        chatSessionsReturn = listOf(sessDef.copy(modelPick = null))
        coordinator.refresh(expectedHubGen = 485L)
        advanceUntilIdle()
        assertFalse("E2 migrated clear must converge cleanly!", state.value.assistantModels.clearReconcilePending)
        assertNull(state.value.sessions.first { it.key == sessDef.key }.modelPick)
        // Keep E1's GET STILL suspended! Rotate E2 -> E3 and make targeted GET fail with 503!
        synchronized(lock) {
            discovery.invalidateOwnershipLocked(485L)
            val seqE3 = discovery.nextSeqLocked()
            discovery.recordLocked(485L, seqE3, "mgr-a")
        }
        chatSessionsError = HubFailure(HubError.Server, "temporary 503", status = 503)
        coordinator.refresh(expectedHubGen = 485L)
        advanceUntilIdle()
        assertFalse("Already-migrated & converged E1 clear MUST NOT be resurrected on E2->E3 refresh!", state.value.assistantModels.clearReconcilePending)
        assertNull("Must NOT publish a phantom clear error on E2->E3 refresh!", state.value.assistantModels.feedbackErrorKind)
        // Release E1's stale GET cleanly
        chatSessionsError = null
        e1InitialGet.complete(listOf(sessDef.copy(modelPick = pickA)))
        advanceUntilIdle()
        assertFalse(state.value.assistantModels.clearReconcilePending)

        // 2. R48-P2-9: Retired E1 initial lookup MUST NOT remove E2's active runtime clear-expiry guard when a full
        // snapshot returning pick A commits within the 8-second guard lifetime!
        clockMs = 20_000L
        synchronized(lock) {
            val restoredRow = sessDef.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(restoredRow))
            runtime.seedObservedSessionModelPickLocked(restoredRow)
        }
        coordinator.refresh(expectedHubGen = 485L)
        advanceUntilIdle()
        val e1HoldForGuard = CompletableDeferred<List<Session>>()
        chatSessionsGates.addLast(e1HoldForGuard)
        coordinator.clearModelPick(expectedHubGen = 485L)
        runCurrent()
        // Rotate E3 -> E4 and migrate clear; E4 targeted GET still lags with pickA, leaving E4 pending!
        synchronized(lock) {
            discovery.invalidateOwnershipLocked(485L)
            val seqE4 = discovery.nextSeqLocked()
            discovery.recordLocked(485L, seqE4, "mgr-a")
        }
        chatSessionsReturn = listOf(sessDef.copy(modelPick = pickA))
        coordinator.refresh(expectedHubGen = 485L)
        advanceUntilIdle()
        assertTrue("Migrated E4 clear must stay pending while server still returns pickA!", state.value.assistantModels.clearReconcilePending)
        // Before E1 completes, commit a full snapshot containing pickA within the 8s guard lifetime!
        var convergedCalls = 0
        synchronized(lock) {
            val snapStartSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val expiredOut = HashSet<SessionKey>()
            val retainedOut = HashSet<SessionKey>()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapStartSeq,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(485L),
                expiredClearGuardKeysOut = expiredOut,
                retainedClearGuardKeysOut = retainedOut,
                fullSnapshotStartMs = clockMs + 500L,
            )
            assertTrue("Guard must NOT be expired at +500ms!", expiredOut.isEmpty())
            assertTrue("Runtime guard must be retained across E3->E4 epoch mismatch at +500ms!", sessDef.key in retainedOut)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 485L,
                sessions = listOf(sessDef.copy(modelPick = pickA)),
                coveredKeys = setOf(sessDef.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = { k ->
                    convergedCalls++
                    runtime.clearRetiredBeforeImagePicksLocked(k)
                },
                expiredClearGuardKeys = expiredOut,
            )
            Unit
        }
        assertEquals("Retired E1 lookup MUST NOT invoke onClearConvergedLocked and delete E4's guard!", 0, convergedCalls)
        assertTrue("E4 must remain pending after snapshot within TTL!", state.value.assistantModels.clearReconcilePending)
        // Verify runtime's guard for E4 is STILL ALIVE and fires expiry cleanly past the 8s TTL!
        synchronized(lock) {
            val snapStartSeq2 = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs2 = runtime.snapshotLocalCommittedPickSeqsLocked()
            val expiredOut2 = HashSet<SessionKey>()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs2,
                fullSnapshotStartSeq = snapStartSeq2,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(485L),
                expiredClearGuardKeysOut = expiredOut2,
                fullSnapshotStartMs = clockMs + 9_500L,
            )
            assertTrue("Runtime clear guard MUST survive retired E1 and emit expiry past 8s TTL!", sessDef.key in expiredOut2)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 485L,
                sessions = listOf(sessDef.copy(modelPick = pickA)),
                coveredKeys = setOf(sessDef.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
                expiredClearGuardKeys = expiredOut2,
            )
            Unit
        }
        assertFalse("E4 pending-clear banner must retire once runtime emits guard expiry!", state.value.assistantModels.clearReconcilePending)
        e1HoldForGuard.complete(listOf(sessDef.copy(modelPick = pickA)))
        advanceUntilIdle()
    }

    @Test
    fun coordinator_round49AuditRegressions() = runTest {
        val lock = Any()
        var clockMs = 1_000L
        val runtime = persona.spacepro.state.SpatialHubRuntime(lock).apply {
            lifecycleGen = 495L
            clockMsForTest = { clockMs }
        }
        val pickA = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "high")
        val sessDef = Session(
            machineId = "mac",
            sessionId = "s-r49-def",
            assistant = true,
            manager = null,
            modelPick = pickA,
        )
        val state = MutableStateFlow(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r49", persona.core.contracts.api.ConnectionState.Online),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    persona.core.contracts.api.AssistantReadinessFeature,
                ),
                machines = listOf(Machine(id = "mac", name = "Mac", online = true, manager = "mgr-a")),
                sessions = listOf(sessDef),
                selectedAssistantSessionKey = sessDef.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = 495L),
            ),
        )
        val discovery = persona.spacepro.state.SpatialDefaultManagerDiscovery(state)
        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(495L, s, "mgr-a")
        }
        var chatSessionsReturn: List<Session> = listOf(sessDef)
        var chatSessionsError: Throwable? = null
        val chatSessionsGates = ArrayDeque<CompletableDeferred<List<Session>>>()
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = state.value.machines
            override suspend fun sessions(): List<Session> {
                chatSessionsGates.removeFirstOrNull()?.let { return it.await() }
                chatSessionsError?.let { err -> throw err }
                return chatSessionsReturn
            }
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) = persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.activeChatTransport = fakeChat
            runtime.seedObservedSessionModelPickLocked(sessDef)
        }
        val api = FakeModelsAssistantManagement()
        val coordinator = SpatialAssistantModelsCoordinator(
            hubStorageLock = lock,
            state = state,
            defaultScope = this,
            currentGenLocked = { 495L },
            activeScopeLocked = { this },
            activeLiveConnectionLocked = { null },
            activeTokenLocked = { null },
            activeHubUrlLocked = { null },
            activeDemoHubLocked = { null },
            defaultManagerDiscovery = discovery,
            seedSessionModelPickLocked = runtime::seedObservedSessionModelPickLocked,
            markLocalModelPickMutationLocked = runtime::markLocalModelPickMutationLocked,
            markLocalModelPickClearedLocked = runtime::markLocalModelPickClearedLocked,
            fenceInFlightSessionReconcilesLocked = runtime::fenceInFlightSessionReconcilesLocked,
            hasRetiredLauncherOnlyBeforeImageLocked = runtime::hasRetiredLauncherOnlyBeforeImageLocked,
            retireLawfulLauncherOnlyBeforeImagesLocked = runtime::retireLawfulLauncherOnlyBeforeImagesLocked,
            isStaleRetiredPreClearPickLocked = runtime::isPickStaleAgainstClearLocked,
            onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            recordCommittedSessionModelPickLocked = runtime::recordCommittedSessionModelPickLocked,
            recordCommittedSessionModelPickWithGuardLocked = runtime::recordCommittedSessionModelPickWithGuardLocked,
            sessionModelPickEventSeqLocked = runtime::sessionModelPickEventSeqLocked,
            sessionLocalMutationSeqLocked = runtime::localMutationPickSeqLocked,
            reconcileSessionWithOriginMutation = { g, k, m, e, ep, cleared, superseded, isClear, expectedMutSeq ->
                runtime.reconcileAuthoritativeSessionRow(
                    hubGen = g,
                    sessionKey = k,
                    state = state,
                    expectedManager = m,
                    expectedEffectiveManager = e,
                    expectedDefaultEpoch = ep,
                    defaultManagerDiscovery = discovery,
                    validateManager = true,
                    expectedClearedPick = cleared,
                    expectedSupersededPick = superseded,
                    isClearReconcile = isClear,
                    expectedMutationSeq = expectedMutSeq,
                )
            },
        ).apply {
            assistantManagementOverride = api
            defaultManagerIdOverride = { "mgr-a" }
        }
        coordinator.refresh(expectedHubGen = 495L)
        advanceUntilIdle()

        // 1. R49-P2-10: An expired rotated clear (E2 pending + in-flight expired by full snapshot past 8s TTL) MUST
        // NOT be resurrected on the next same-owner epoch rotation (E2 -> E3) while E2's lookup is still suspended!
        clockMs = 2_000L
        val e1Get = CompletableDeferred<List<Session>>()
        val e2RotatedGet = CompletableDeferred<List<Session>>()
        chatSessionsGates.addLast(e1Get)
        coordinator.clearModelPick(expectedHubGen = 495L)
        runCurrent()
        // Rotate mgr-a E1 -> E2 before E1 initial lookup finishes, then release E1 so it launches rotated E2 lookup!
        synchronized(lock) {
            discovery.invalidateOwnershipLocked(495L)
            val seqE2 = discovery.nextSeqLocked()
            discovery.recordLocked(495L, seqE2, "mgr-a")
        }
        chatSessionsGates.addLast(e2RotatedGet)
        e1Get.complete(listOf(sessDef.copy(modelPick = pickA)))
        runCurrent()
        assertTrue("Rotated E2 clear must be pending while suspended!", state.value.assistantModels.clearReconcilePending)
        // Commit full snapshot echoing pickA past the 8s guard TTL -> expires E2 cleanly AND retires its in-flight scope!
        synchronized(lock) {
            val snapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val expiredOut = HashSet<SessionKey>()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapSeq,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(495L),
                expiredClearGuardKeysOut = expiredOut,
                fullSnapshotStartMs = clockMs + 9_500L,
            )
            assertTrue(sessDef.key in expiredOut)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = 495L,
                sessions = listOf(sessDef.copy(modelPick = pickA)),
                coveredKeys = setOf(sessDef.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
                expiredClearGuardKeys = expiredOut,
            )
            Unit
        }
        assertFalse("E2 must retire cleanly on guard expiry!", state.value.assistantModels.clearReconcilePending)
        // Rotate E2 -> E3 while E2's rotated lookup is STILL suspended, and fail any new targeted lookup with 503!
        synchronized(lock) {
            discovery.invalidateOwnershipLocked(495L)
            val seqE3 = discovery.nextSeqLocked()
            discovery.recordLocked(495L, seqE3, "mgr-a")
        }
        chatSessionsError = HubFailure(HubError.Server, "transient 503", status = 503)
        coordinator.refresh(expectedHubGen = 495L)
        advanceUntilIdle()
        assertFalse("Expired E2 rotated clear MUST NOT be resurrected in E3!", state.value.assistantModels.clearReconcilePending)
        assertNull("Expired E2 rotated clear MUST NOT raise a phantom error in E3!", state.value.assistantModels.feedbackErrorKind)
        chatSessionsError = null
        e2RotatedGet.complete(listOf(sessDef.copy(modelPick = pickA)))
        advanceUntilIdle()

        // 2. R49-P2-11: Reconnect snapshot committing while defaultOwnershipInvalidated=true MUST report the ownerless
        // clear guard in `retainedClearGuardKeysOut` so SpatialConnectionCoordinator keeps its post-TTL recheck armed!
        clockMs = 30_000L
        synchronized(lock) {
            val rowA = sessDef.copy(modelPick = pickA)
            state.value = state.value.copy(sessions = listOf(rowA))
            runtime.seedObservedSessionModelPickLocked(rowA)
        }
        coordinator.refresh(expectedHubGen = 495L)
        advanceUntilIdle()
        chatSessionsReturn = listOf(sessDef.copy(modelPick = pickA))
        coordinator.clearModelPick(expectedHubGen = 495L)
        advanceUntilIdle()
        assertTrue(state.value.assistantModels.clearReconcilePending)
        // Simulate reconnect invalidating default ownership BEFORE guard expiry!
        synchronized(lock) {
            discovery.invalidateOwnershipLocked(495L)
            val snapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val expiredOut = HashSet<SessionKey>()
            val retainedOut = HashSet<SessionKey>()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapSeq,
                observedDefaultManager = null,
                observedDefaultEpoch = 0L,
                defaultOwnershipInvalidated = true,
                expiredClearGuardKeysOut = expiredOut,
                retainedClearGuardKeysOut = retainedOut,
                fullSnapshotStartMs = clockMs + 1_000L,
            )
            assertTrue("Guard must NOT expire at +1s during reconnect invalidation!", expiredOut.isEmpty())
            assertTrue(
                "Reconnect snapshot during ownership invalidation MUST report retainedClearGuardKeysOut so recheck timer stays armed!",
                sessDef.key in retainedOut,
            )
            // Re-establish mgr-a and verify scheduled post-TTL recheck past 8s cleanly emits expiry!
            val seqRe = discovery.nextSeqLocked()
            discovery.recordLocked(495L, seqRe, "mgr-a")
            val snapSeq2 = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs2 = runtime.snapshotLocalCommittedPickSeqsLocked()
            val expiredOut2 = HashSet<SessionKey>()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs2,
                fullSnapshotStartSeq = snapSeq2,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(495L),
                defaultOwnershipInvalidated = false,
                expiredClearGuardKeysOut = expiredOut2,
                fullSnapshotStartMs = clockMs + 9_500L,
            )
            assertTrue("Post-TTL snapshot after ownership re-establishes must emit expiry!", sessDef.key in expiredOut2)
        }
    }

    @Test
    fun coordinator_round50AuditRegressions() = runTest {
        // R50-P2-10 / R51-P2-7 / R51-P2-8 / R51-P2-11: Exercise the REAL production SpatialConnectionCoordinator
        // ownership observer wired inside SpatialAppController end-to-end — verifying manager-scoped deferred clear
        // verification (mgr-b establishment & failed first refresh NEVER consume mgr-a's deferred marker!) AND
        // genuinely cleared `modelPick = null` rows arriving during a > 16s invalidated reconnect!
        val controller = persona.spacepro.state.SpatialAppController(scope = backgroundScope)
        val runtime = controller.runtimeForTest()
        val lock = runtime.hubStorageLock
        val discovery = controller.defaultManagerDiscoveryForTest()
        val coordinator = controller.assistantModelsCoordinatorForTest()
        var clockMs = 1_000L
        val hubGen = synchronized(lock) {
            runtime.lifecycleGen = 505L
            runtime.clockMsForTest = { clockMs }
            505L
        }
        val pickA = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "high")
        val sessDef = Session(
            machineId = "mac",
            sessionId = "s-r50-long-disc",
            assistant = true,
            manager = null,
            modelPick = pickA,
        )
        controller.mutateStateForTest {
            it.copy(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r50", persona.core.contracts.api.ConnectionState.Online),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    persona.core.contracts.api.AssistantReadinessFeature,
                ),
                machines = listOf(Machine(id = "mac", name = "Mac", online = true, manager = "mgr-a")),
                sessions = listOf(sessDef),
                selectedAssistantSessionKey = sessDef.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = hubGen),
            )
        }
        val recheckCalls = mutableListOf<Long>()
        controller.connectionCoordinatorForTest().onDeferredClearGuardRecheckForTest = { g ->
            recheckCalls += g
        }
        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
        }
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = controller.state.value.machines
            override suspend fun sessions(): List<Session> = listOf(sessDef.copy(modelPick = pickA))
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) = persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.activeChatTransport = fakeChat
            runtime.seedObservedSessionModelPickLocked(sessDef)
        }
        val api = FakeModelsAssistantManagement()
        coordinator.assistantManagementOverride = api
        coordinator.defaultManagerIdOverride = { "mgr-a" }
        suspend fun awaitState(pred: () -> Boolean) {
            val deadline = System.nanoTime() + 3_000_000_000L
            while (!pred()) {
                advanceUntilIdle()
                if (pred()) break
                assertTrue("Timed out awaiting assistantModels state", System.nanoTime() < deadline)
                kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.Default) { kotlinx.coroutines.delay(5L) }
            }
        }
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { !controller.state.value.assistantModels.busy && controller.state.value.assistantModels.clearReconcilePending }
        assertTrue(controller.state.value.assistantModels.clearReconcilePending)

        // Scenario 1 (R50-P2-10 + R51-P2-8 + R51-P2-11): Disconnect for 30s (> 2x TTL), commit invalidated snapshot
        // echoing pickA -> establishing mgr-b FIRST MUST NOT fire or consume mgr-a's deferred marker; establishing
        // mgr-a fires production observer; even if that first snapshot fails, re-observing mgr-a STILL fires until
        // a matching mgr-a snapshot commits and retires clearReconcilePending!
        synchronized(lock) {
            discovery.invalidateOwnershipLocked(hubGen)
            val snapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val expiredOut = HashSet<SessionKey>()
            val retainedOut = HashSet<SessionKey>()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapSeq,
                observedDefaultManager = null,
                observedDefaultEpoch = 0L,
                defaultOwnershipInvalidated = true,
                expiredClearGuardKeysOut = expiredOut,
                retainedClearGuardKeysOut = retainedOut,
                fullSnapshotStartMs = clockMs + 30_000L,
            )
            assertTrue("Long disconnect (> 2x TTL) while invalidated must NOT spin retained timer!", retainedOut.isEmpty())
            assertTrue(expiredOut.isEmpty())
            assertTrue(recheckCalls.isEmpty())
            // Establish manager B first -> MUST NOT fire or consume mgr-a's deferred clear guard!
            val seqB = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, seqB, "mgr-b")
            assertTrue("Manager B observation MUST NOT consume mgr-a's deferred recheck!", recheckCalls.isEmpty())
            val snapSeqB = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqsB = runtime.snapshotLocalCommittedPickSeqsLocked()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqsB,
                fullSnapshotStartSeq = snapSeqB,
                observedDefaultManager = "mgr-b",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                fullSnapshotStartMs = clockMs + 30_100L,
            )
            // Now establish mgr-a -> production SpatialConnectionCoordinator observer MUST fire!
            val seqA1 = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, seqA1, "mgr-a")
            assertEquals("Production observer must trigger deferred recheck for mgr-a!", listOf(hubGen), recheckCalls)
            // Simulate repeated failed /sessions refreshes (HTTP 500) while parity keeps observing mgr-a ->
            // R52-P1-4: production observer MUST stay bounded to `deferredClearGuardRetryDelaysMsForTest.size` (3)
            // instead of spinning an unbounded refresh loop!
            val seqA2 = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, seqA2, "mgr-a")
            val seqA3 = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, seqA3, "mgr-a")
            val seqA4 = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, seqA4, "mgr-a")
            val seqA5 = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, seqA5, "mgr-a")
            assertEquals("Production observer must stay strictly bounded on repeated failed refreshes!", 3, recheckCalls.size)
            // Execute the matching mgr-a snapshot (including newly stamped manager="mgr-a" on formerly ownerless row!)
            // -> emits expiry, consumes deferred marker, and retires pending clear!
            val snapSeq2 = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs2 = runtime.snapshotLocalCommittedPickSeqsLocked()
            val expiredOut2 = HashSet<SessionKey>()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                startLocalPickSeqs = startSeqs2,
                fullSnapshotStartSeq = snapSeq2,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                expiredClearGuardKeysOut = expiredOut2,
                fullSnapshotStartMs = clockMs + 30_200L,
            )
            assertTrue("Triggered recheck snapshot (even newly stamped mgr-a) must emit clear-guard expiry!", sessDef.key in expiredOut2)
            assertFalse("Successful mgr-a snapshot must consume deferred marker!", runtime.hasDeferredInvalidatedClearGuardForManagerLocked("mgr-a"))
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = hubGen,
                sessions = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                coveredKeys = setOf(sessDef.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
                expiredClearGuardKeys = expiredOut2,
            )
        }
        assertFalse("Pending-clear banner must retire once deferred post-reconnect recheck completes!", controller.state.value.assistantModels.clearReconcilePending)

        // Scenario 2 (R51-P2-7): Genuinely cleared row (`modelPick = null`) arriving during a > 16s invalidated
        // disconnect MUST ALSO schedule deferred verification when mgr-a re-establishes so pending-clear converges!
        clockMs += 40_000L
        recheckCalls.clear()
        controller.mutateStateForTest { it.copy(sessions = listOf(sessDef.copy(modelPick = pickA))) }
        synchronized(lock) { runtime.seedObservedSessionModelPickLocked(sessDef.copy(modelPick = pickA)) }
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { !controller.state.value.assistantModels.busy && controller.state.value.assistantModels.clearReconcilePending }
        assertTrue(controller.state.value.assistantModels.clearReconcilePending)
        synchronized(lock) {
            discovery.invalidateOwnershipLocked(hubGen)
            val snapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(modelPick = null)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapSeq,
                observedDefaultManager = null,
                observedDefaultEpoch = 0L,
                defaultOwnershipInvalidated = true,
                fullSnapshotStartMs = clockMs + 30_000L,
            )
            // Models coordinator skips convergence while ownership is invalidated!
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = hubGen,
                sessions = listOf(sessDef.copy(modelPick = null)),
                coveredKeys = setOf(sessDef.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            )
            assertTrue("Models coordinator must defer convergence while ownership is invalidated!", controller.state.value.assistantModels.clearReconcilePending)
            // Re-establish mgr-a -> production observer MUST fire for the genuinely cleared row too!
            val seqRe = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, seqRe, "mgr-a")
            assertEquals("Production observer must fire for genuinely cleared row once mgr-a returns!", listOf(hubGen), recheckCalls)
            val snapSeqConv = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqsConv = runtime.snapshotLocalCommittedPickSeqsLocked()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(modelPick = null)),
                startLocalPickSeqs = startSeqsConv,
                fullSnapshotStartSeq = snapSeqConv,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                fullSnapshotStartMs = clockMs + 30_200L,
            )
            assertFalse(runtime.hasDeferredInvalidatedClearGuardForManagerLocked("mgr-a"))
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = hubGen,
                sessions = listOf(sessDef.copy(modelPick = null)),
                coveredKeys = setOf(sessDef.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
            )
        }
        assertFalse("Genuinely cleared row must converge clearReconcilePending once mgr-a re-establishes!", controller.state.value.assistantModels.clearReconcilePending)

        // Scenario 3 (R52-P2-8): Full snapshot omitting a temporarily removed session MUST retire only the deferred
        // refresh marker while keeping `pendingClearGuardByKey` intact so when the session returns with stale pickA
        // after TTL, expiry still fires and retires `clearReconcilePending`!
        clockMs += 40_000L
        recheckCalls.clear()
        controller.mutateStateForTest { it.copy(sessions = listOf(sessDef.copy(modelPick = pickA))) }
        synchronized(lock) { runtime.seedObservedSessionModelPickLocked(sessDef.copy(modelPick = pickA)) }
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { !controller.state.value.assistantModels.busy && controller.state.value.assistantModels.clearReconcilePending }
        synchronized(lock) {
            discovery.invalidateOwnershipLocked(hubGen)
            val snapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapSeq,
                observedDefaultManager = null,
                observedDefaultEpoch = 0L,
                defaultOwnershipInvalidated = true,
                fullSnapshotStartMs = clockMs + 30_000L,
            )
            val seqRe = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, seqRe, "mgr-a")
            // Commit matching-owner full snapshot OMITTING sessDef (e.g. previously omitted by a machine SessionsEvent)!
            val snapSeqOmit = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqsOmit = runtime.snapshotLocalCommittedPickSeqsLocked()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = emptyList(),
                startLocalPickSeqs = startSeqsOmit,
                fullSnapshotStartSeq = snapSeqOmit,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                fullSnapshotStartMs = clockMs + 30_100L,
            )
            assertFalse("Omitted session must retire deferred refresh marker to avoid loop!", runtime.hasDeferredInvalidatedClearGuardForManagerLocked("mgr-a"))
            // Session returns on a later snapshot with stale pickA -> runtime guard MUST STILL exist and emit expiry!
            val snapSeqReturn = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqsReturn = runtime.snapshotLocalCommittedPickSeqsLocked()
            val expiredReturn = HashSet<SessionKey>()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqsReturn,
                fullSnapshotStartSeq = snapSeqReturn,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                expiredClearGuardKeysOut = expiredReturn,
                fullSnapshotStartMs = clockMs + 30_200L,
            )
            assertTrue("Runtime clear guard MUST survive transient omission and emit expiry when session returns!", sessDef.key in expiredReturn)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = hubGen,
                sessions = listOf(sessDef.copy(modelPick = pickA)),
                coveredKeys = setOf(sessDef.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
                expiredClearGuardKeys = expiredReturn,
            )
        }
        assertFalse("Pending-clear must retire once returning session emits guard expiry!", controller.state.value.assistantModels.clearReconcilePending)
    }

    @Test
    fun coordinator_round53ClearGuardRegressions() = runTest {
        // R53-P2-11 / P2-12 / P2-13 / P2-14 / P2-15: Exercises unified stamped-row matching across invalidation &
        // default-manager switches, REAL production `deferredClearGuardRecheckJob` + `requestLiveSnapshotRefresh`
        // cancellation/bounded-retry/reconnect-budget-reset (`onDeferredClearGuardRecheckForTest = null`!), AND
        // end-to-end WebSocket `SessionRowEvent` TTL expiry via `SpatialAppController.applyServerEventForTest`!
        val controller = persona.spacepro.state.SpatialAppController(scope = backgroundScope)
        val runtime = controller.runtimeForTest()
        val lock = runtime.hubStorageLock
        val discovery = controller.defaultManagerDiscoveryForTest()
        val coordinator = controller.assistantModelsCoordinatorForTest()
        val connCoord = controller.connectionCoordinatorForTest()
        var clockMs = 1_000L
        val hubGen = synchronized(lock) {
            runtime.lifecycleGen = 535L
            runtime.clockMsForTest = { clockMs }
            535L
        }
        val pickA = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "high")
        val sessDef = Session(
            machineId = "mac",
            sessionId = "s-r53-clear",
            assistant = true,
            manager = null,
            modelPick = pickA,
        )
        controller.mutateStateForTest {
            it.copy(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r53", persona.core.contracts.api.ConnectionState.Online),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    persona.core.contracts.api.AssistantReadinessFeature,
                ),
                machines = listOf(Machine(id = "mac", name = "Mac", online = true, manager = "mgr-a")),
                sessions = listOf(sessDef),
                selectedAssistantSessionKey = sessDef.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = hubGen),
            )
        }
        val chatSessionsRef = java.util.concurrent.atomic.AtomicReference<List<Session>>(listOf(sessDef.copy(modelPick = pickA)))
        val clearLookupGateRef = java.util.concurrent.atomic.AtomicReference<CompletableDeferred<Unit>?>(null)
        val clearLookupEnteredRef = java.util.concurrent.atomic.AtomicReference<CompletableDeferred<Unit>?>(null)
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = controller.state.value.machines
            override suspend fun sessions(): List<Session> {
                val gate = clearLookupGateRef.getAndSet(null)
                clearLookupEnteredRef.getAndSet(null)?.complete(Unit)
                gate?.await()
                return chatSessionsRef.get()
            }
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) = persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.activeChatTransport = fakeChat
            runtime.seedObservedSessionModelPickLocked(sessDef)
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
        }
        val api = FakeModelsAssistantManagement()
        coordinator.assistantManagementOverride = api
        coordinator.defaultManagerIdOverride = { "mgr-a" }
        suspend fun awaitState(pred: () -> Boolean) {
            val deadline = System.nanoTime() + 3_000_000_000L
            while (!pred()) {
                advanceUntilIdle()
                if (pred()) break
                assertTrue("Timed out awaiting Round 53 clear-guard state", System.nanoTime() < deadline)
                kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.Default) { kotlinx.coroutines.delay(5L) }
            }
        }

        // 1. R53-P2-11: Clear ownerless session under mgr-a -> reconnect invalidates default ownership -> first
        // reconnect snapshot arrives with row NEWLY STAMPED `manager = "mgr-a"` past TTL -> BOTH Runtime & Models
        // recognize explicit `mgr-a` stamp immediately and retire `clearReconcilePending`!
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { !controller.state.value.assistantModels.busy && controller.state.value.assistantModels.clearReconcilePending }
        synchronized(lock) {
            discovery.invalidateOwnershipLocked(hubGen)
            val stampedRow = sessDef.copy(manager = "mgr-a", modelPick = pickA)
            controller.mutateStateForTest { it.copy(sessions = listOf(stampedRow)) }
            val snapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val expiredOut = HashSet<SessionKey>()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(stampedRow),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapSeq,
                observedDefaultManager = null,
                observedDefaultEpoch = 0L,
                defaultOwnershipInvalidated = true,
                expiredClearGuardKeysOut = expiredOut,
                fullSnapshotStartMs = clockMs + 30_000L,
            )
            assertTrue("Stamped mgr-a row during ownership invalidation MUST emit expiry!", sessDef.key in expiredOut)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = hubGen,
                sessions = listOf(stampedRow),
                coveredKeys = setOf(sessDef.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
                expiredClearGuardKeys = expiredOut,
            )
        }
        assertFalse("Models MUST accept stamped mgr-a expiry during ownership invalidation!", controller.state.value.assistantModels.clearReconcilePending)

        // 2. R53-P2-12 (Subcase 1): Clear ownerless session under mgr-a -> after TTL, default switches to mgr-b ->
        // snapshot arrives with row stamped `manager = "mgr-a"` and stale `pickA` -> Runtime & Models stay in lockstep!
        clockMs += 40_000L
        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            controller.mutateStateForTest { it.copy(sessions = listOf(sessDef.copy(modelPick = pickA))) }
            runtime.seedObservedSessionModelPickLocked(sessDef.copy(modelPick = pickA))
        }
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { !controller.state.value.assistantModels.busy && controller.state.value.assistantModels.clearReconcilePending }
        synchronized(lock) {
            val seqB = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, seqB, "mgr-b")
            val stampedA = sessDef.copy(manager = "mgr-a", modelPick = pickA)
            controller.mutateStateForTest { it.copy(sessions = listOf(stampedA)) }
            val snapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val expiredOut = HashSet<SessionKey>()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(stampedA),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapSeq,
                observedDefaultManager = "mgr-b",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                expiredClearGuardKeysOut = expiredOut,
                fullSnapshotStartMs = clockMs + 30_000L,
            )
            assertTrue(sessDef.key in expiredOut)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = hubGen,
                sessions = listOf(stampedA),
                coveredKeys = setOf(sessDef.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
                expiredClearGuardKeys = expiredOut,
            )
        }
        assertFalse("Models MUST accept stamped mgr-a expiry even after default switched to mgr-b!", controller.state.value.assistantModels.clearReconcilePending)

        // 3. R53-P2-12 (Subcase 2): Hold targeted clear lookup (`clearReconcileInFlightByScope`, ownerless mgr-a)
        // past TTL while a full snapshot delivers row stamped `manager = "mgr-a"` -> delayed lookup MUST NOT register
        // a stuck `clearReconcilePending` banner!
        clockMs += 40_000L
        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            controller.mutateStateForTest { it.copy(sessions = listOf(sessDef.copy(modelPick = pickA))) }
            runtime.seedObservedSessionModelPickLocked(sessDef.copy(modelPick = pickA))
        }
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        val lookupHold = CompletableDeferred<Unit>()
        val lookupEnt = CompletableDeferred<Unit>()
        clearLookupGateRef.set(lookupHold); clearLookupEnteredRef.set(lookupEnt)
        coordinator.clearModelPick(expectedHubGen = hubGen)
        kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.Default) {
            kotlinx.coroutines.withTimeout(3_000L) { lookupEnt.await() }
        }
        synchronized(lock) {
            val stampedA = sessDef.copy(manager = "mgr-a", modelPick = pickA)
            controller.mutateStateForTest { it.copy(sessions = listOf(stampedA)) }
            val snapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val expiredOut = HashSet<SessionKey>()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(stampedA),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapSeq,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                expiredClearGuardKeysOut = expiredOut,
                fullSnapshotStartMs = clockMs + 30_000L,
            )
            assertTrue(sessDef.key in expiredOut)
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = hubGen,
                sessions = listOf(stampedA),
                coveredKeys = setOf(sessDef.key),
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = runtime::clearRetiredBeforeImagePicksLocked,
                expiredClearGuardKeys = expiredOut,
            )
        }
        lookupHold.complete(Unit)
        awaitState { !controller.state.value.assistantModels.busy }
        assertFalse("In-flight clear lookup MUST recognize stamped mgr-a expiry and NOT register clearReconcilePending!", controller.state.value.assistantModels.clearReconcilePending)

        // 4. R53-P2-13 & R53-P2-14: Exercise the REAL production `deferredClearGuardRecheckJob` coroutine and
        // `requestLiveSnapshotRefresh` (with `onDeferredClearGuardRecheckForTest = null`!):
        //   (a) Canceling the first snapshot refresh before completion MUST NOT wedge `deferredClearGuardInFlight`!
        //   (b) Repeated failing refreshes stay bounded to 3 attempts!
        //   (c) Reconnect (`resetDeferredClearGuardRetryOnReconnectLocked`) resets the exhausted budget so recovery runs!
        clockMs += 40_000L
        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            controller.mutateStateForTest { it.copy(sessions = listOf(sessDef.copy(modelPick = pickA))) }
            runtime.seedObservedSessionModelPickLocked(sessDef.copy(modelPick = pickA))
        }
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { !controller.state.value.assistantModels.busy && controller.state.value.assistantModels.clearReconcilePending }
        synchronized(lock) {
            discovery.invalidateOwnershipLocked(hubGen)
            val snapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapSeq,
                observedDefaultManager = null,
                observedDefaultEpoch = 0L,
                defaultOwnershipInvalidated = true,
                fullSnapshotStartMs = clockMs + 30_000L,
            )
        }
        val refreshAttempts = java.util.concurrent.atomic.AtomicInteger(0)
        val firstSnapEnt = CompletableDeferred<Unit>()
        val firstSnapHold = CompletableDeferred<Boolean>()
        var holdNextRefresh = false
        var failSnapshots = true
        connCoord.onDeferredClearGuardRecheckForTest = null
        connCoord.deferredClearGuardRetryDelaysMsForTest = listOf(0L, 0L, 0L)
        connCoord.liveSnapshotRefreshOverrideForTest = { _ ->
            refreshAttempts.incrementAndGet()
            if (holdNextRefresh) {
                holdNextRefresh = false
                firstSnapEnt.complete(Unit)
                firstSnapHold.await()
            } else {
                !failSnapshots
            }
        }
        // First directly prove R53-P2-13 / R54-P2-10 pre-body cancellation via the unified production launcher,
        // counting callback invocations explicitly so duplicate or missing callbacks can NEVER hide!
        val canceledBeforeBodyCount = java.util.concurrent.atomic.AtomicInteger(0)
        val canceledBeforeBodyResult = java.util.concurrent.atomic.AtomicReference<Boolean?>(null)
        val secondDirectCount = java.util.concurrent.atomic.AtomicInteger(0)
        connCoord.requestLiveSnapshotRefresh(expectedHubGen = hubGen) { ok ->
            canceledBeforeBodyResult.set(ok)
            canceledBeforeBodyCount.incrementAndGet()
        }
        connCoord.requestLiveSnapshotRefresh(expectedHubGen = hubGen) { _ ->
            secondDirectCount.incrementAndGet()
        }
        awaitState { canceledBeforeBodyCount.get() >= 1 && secondDirectCount.get() >= 1 }
        advanceUntilIdle()
        assertEquals("Pre-body canceled snapshot refresh MUST invoke onComplete EXACTLY once!", 1, canceledBeforeBodyCount.get())
        assertEquals("Replacement snapshot refresh MUST invoke onComplete EXACTLY once!", 1, secondDirectCount.get())
        assertEquals("Pre-body canceled snapshot refresh MUST report false!", false, canceledBeforeBodyResult.get())
        refreshAttempts.set(0)

        // Attempt 1: trigger via ownership observation -> preempt via overlapping `requestLiveSnapshotRefresh`!
        holdNextRefresh = true
        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
        }
        awaitState { firstSnapEnt.isCompleted }
        val preemptCount = java.util.concurrent.atomic.AtomicInteger(0)
        connCoord.requestLiveSnapshotRefresh(expectedHubGen = hubGen) { _ -> preemptCount.incrementAndGet() }
        awaitState { preemptCount.get() >= 1 }
        advanceUntilIdle()
        assertEquals("Preempting snapshot refresh MUST invoke onComplete EXACTLY once!", 1, preemptCount.get())
        // Attempts 2 & 3 (must still run after attempt 1 was canceled — proving deferredClearGuardInFlight did NOT hang!)
        synchronized(lock) {
            val s2 = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s2, "mgr-a")
        }
        awaitState { refreshAttempts.get() >= 3 }
        synchronized(lock) {
            val s3 = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s3, "mgr-a")
        }
        awaitState { refreshAttempts.get() >= 4 }
        // Attempt 4 & 5 BEFORE reconnect MUST be blocked by the exhausted 3-attempt budget!
        val countAtBudgetExhausted = refreshAttempts.get()
        synchronized(lock) {
            val s4 = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s4, "mgr-a")
            val s5 = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s5, "mgr-a")
        }
        advanceUntilIdle()
        assertEquals("Exhausted deferred retry budget must stay bounded!", countAtBudgetExhausted, refreshAttempts.get())
        // Reconnect resets retry budget -> next ownership observation MUST execute recovery refresh!
        failSnapshots = false
        synchronized(lock) {
            connCoord.resetDeferredClearGuardRetryOnReconnectLocked(hubGen)
            discovery.invalidateOwnershipLocked(hubGen)
            val sRe = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, sRe, "mgr-a")
        }
        awaitState { refreshAttempts.get() > countAtBudgetExhausted }
        assertTrue("Post-reconnect reset MUST allow deferred recovery refresh to run!", refreshAttempts.get() > countAtBudgetExhausted)
        connCoord.liveSnapshotRefreshOverrideForTest = null

        // 5. R53-P2-15: Temporarily absent session omitted from matching full snapshot returns via WebSocket
        // `SessionRowEvent` AFTER TTL with stale `pickA` -> MUST emit expiry and retire `clearReconcilePending`!
        synchronized(lock) {
            val snapOmit = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startOmit = runtime.snapshotLocalCommittedPickSeqsLocked()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = emptyList(),
                startLocalPickSeqs = startOmit,
                fullSnapshotStartSeq = snapOmit,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                fullSnapshotStartMs = clockMs + 30_100L,
            )
        }
        assertTrue("clearReconcilePending still active while session is absent before WS return", controller.state.value.assistantModels.clearReconcilePending)
        clockMs += 35_000L
        controller.applyServerEventForTest(
            event = persona.core.contracts.SessionRowEvent(sessDef.copy(modelPick = pickA)),
            expectedHubGen = hubGen,
        )
        assertFalse("WS SessionRowEvent returning stale session after TTL MUST retire clearReconcilePending!", controller.state.value.assistantModels.clearReconcilePending)
    }

    @Test
    fun coordinator_round54ClearGuardRegressions() = runTest {
        val controller = persona.spacepro.state.SpatialAppController(scope = backgroundScope)
        val runtime = controller.runtimeForTest()
        val lock = runtime.hubStorageLock
        val discovery = controller.defaultManagerDiscoveryForTest()
        val coordinator = controller.assistantModelsCoordinatorForTest()
        var clockMs = 1_000L
        val hubGen = synchronized(lock) {
            runtime.lifecycleGen = 545L
            runtime.clockMsForTest = { clockMs }
            545L
        }
        val pickA = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "high")
        val sessDef = Session(
            machineId = "mac",
            sessionId = "s-r54-clear",
            assistant = true,
            manager = null,
            modelPick = pickA,
        )
        controller.mutateStateForTest {
            it.copy(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r54", persona.core.contracts.api.ConnectionState.Online),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    persona.core.contracts.api.AssistantReadinessFeature,
                ),
                machines = listOf(Machine(id = "mac", name = "Mac", online = true, manager = "mgr-a")),
                sessions = listOf(sessDef),
                selectedAssistantSessionKey = sessDef.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = hubGen),
            )
        }
        val chatSessionsRef = java.util.concurrent.atomic.AtomicReference<List<Session>>(listOf(sessDef.copy(modelPick = pickA)))
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = controller.state.value.machines
            override suspend fun sessions(): List<Session> = chatSessionsRef.get()
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) = persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.activeChatTransport = fakeChat
            runtime.seedObservedSessionModelPickLocked(sessDef)
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
        }
        val api = FakeModelsAssistantManagement()
        coordinator.assistantManagementOverride = api
        coordinator.defaultManagerIdOverride = { "mgr-a" }
        suspend fun awaitState(pred: () -> Boolean) {
            val deadline = System.nanoTime() + 3_000_000_000L
            while (!pred()) {
                advanceUntilIdle()
                if (pred()) break
                assertTrue("Timed out awaiting Round 54 clear-guard state", System.nanoTime() < deadline)
                kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.Default) { kotlinx.coroutines.delay(5L) }
            }
        }

        // 1. R54-P2-7: Ownerless pending-clear session becomes explicitly stamped `manager = "mgr-a"` with stale
        // `pickA` -> Compose triggers `coordinator.refresh()` with `ctx.manager = "mgr-a"` -> ownerless pending-clear
        // token MUST migrate to explicit `mgr-a` scope so `clearReconcilePending` STAYS true until genuine convergence!
        clockMs += 40_000L
        chatSessionsRef.set(listOf(sessDef.copy(modelPick = pickA)))
        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            controller.mutateStateForTest { it.copy(sessions = listOf(sessDef.copy(modelPick = pickA))) }
            runtime.seedObservedSessionModelPickLocked(sessDef.copy(modelPick = pickA))
        }
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { !controller.state.value.assistantModels.busy && controller.state.value.assistantModels.clearReconcilePending }
        // Snapshot stamps `manager = "mgr-a"` with stale pickA, triggering Compose refresh with `ctx.manager = "mgr-a"`!
        val stampedStale = sessDef.copy(manager = "mgr-a", modelPick = pickA)
        chatSessionsRef.set(listOf(stampedStale))
        controller.mutateStateForTest { it.copy(sessions = listOf(stampedStale)) }
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        assertEquals("mgr-a", controller.state.value.assistantModels.loadedManager)
        assertTrue("Migrated ownerless pending clear MUST remain visible after stamped Compose refresh!", controller.state.value.assistantModels.clearReconcilePending)
        // Genuine convergence (`modelPick = null`) retires the migrated explicit pending clear!
        val stampedCleared = sessDef.copy(manager = "mgr-a", modelPick = null)
        chatSessionsRef.set(listOf(stampedCleared))
        controller.applyServerEventForTest(
            event = persona.core.contracts.SessionRowEvent(stampedCleared),
            expectedHubGen = hubGen,
        )
        assertFalse("Genuine stamped convergence MUST retire migrated clearReconcilePending!", controller.state.value.assistantModels.clearReconcilePending)

        // 7. R54-P2-8: End-to-end R47-P2-12 through REAL `controller.applyServerEventForTest(SessionRowEvent)` within
        // TTL -> WS `modelPick = null` MUST retain preliminary `pendingClearGuardByKey` within TTL so a lagging HTTP
        // snapshot returning pre-clear `pickA` STILL overlays `null` instead of regressing to `pickA`!
        clockMs += 40_000L
        chatSessionsRef.set(listOf(sessDef.copy(modelPick = pickA)))
        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            controller.mutateStateForTest { it.copy(sessions = listOf(sessDef.copy(modelPick = pickA))) }
            runtime.seedObservedSessionModelPickLocked(sessDef.copy(modelPick = pickA))
        }
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        val segEnt = CompletableDeferred<Unit>()
        val segHold = CompletableDeferred<Boolean>()
        coordinator.activeNonRootSegmentOverride = {
            segEnt.complete(Unit)
            segHold.await()
        }
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { segEnt.isCompleted }
        // Real WS event pushes authoritative `modelPick = null` within TTL while segment discovery is suspended!
        controller.applyServerEventForTest(
            event = persona.core.contracts.SessionRowEvent(sessDef.copy(modelPick = null)),
            expectedHubGen = hubGen,
        )
        // Subsequent lagging HTTP snapshot returns stale `pickA` within TTL -> preliminary guard MUST STILL overlay null!
        val overlaidAfterWs = synchronized(lock) {
            val snapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val prot = HashSet<SessionKey>()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapSeq,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 2_000L,
            )
            assertTrue("Preliminary WS clear guard MUST remain active and protect against lagging HTTP pickA!", sessDef.key in prot)
            out
        }
        assertNull("Preliminary WS clear guard MUST survive WS evaluator within TTL and block lagging HTTP pickA!", overlaidAfterWs.single().modelPick)
        segHold.complete(false)
        coordinator.activeNonRootSegmentOverride = null
        awaitState { !controller.state.value.assistantModels.busy }

        // 8. R54-P2-9: Temporarily absent session removed via machine `SessionsEvent(emptyList())`, omitted from full
        // snapshot, then returning AFTER TTL via machine `SessionsEvent(listOf(sessDef.copy(modelPick = pickA)))`
        // through REAL `applyServerEventForTest` -> merges BEFORE Models reconciliation and retires banner immediately!
        clockMs += 40_000L
        chatSessionsRef.set(listOf(sessDef.copy(modelPick = pickA)))
        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            controller.mutateStateForTest { it.copy(sessions = listOf(sessDef.copy(modelPick = pickA))) }
            runtime.seedObservedSessionModelPickLocked(sessDef.copy(modelPick = pickA))
        }
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { !controller.state.value.assistantModels.busy && controller.state.value.assistantModels.clearReconcilePending }
        // Machine `SessionsEvent` temporarily removes sessDef, then matching full snapshot omits it!
        controller.applyServerEventForTest(
            event = persona.core.contracts.SessionsEvent(machineId = "mac", sessions = emptyList()),
            expectedHubGen = hubGen,
        )
        synchronized(lock) {
            val snapOmit = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startOmit = runtime.snapshotLocalCommittedPickSeqsLocked()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = emptyList(),
                startLocalPickSeqs = startOmit,
                fullSnapshotStartSeq = snapOmit,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                fullSnapshotStartMs = clockMs + 2_000L,
            )
        }
        assertNull("Session is temporarily absent before returning!", controller.state.value.activeAssistantSession)
        assertTrue(controller.state.value.assistantModels.clearReconcilePending)
        // Session returns AFTER TTL via machine `SessionsEvent` with stale `pickA`!
        clockMs += 35_000L
        controller.applyServerEventForTest(
            event = persona.core.contracts.SessionsEvent(machineId = "mac", sessions = listOf(sessDef.copy(modelPick = pickA))),
            expectedHubGen = hubGen,
        )
        assertNotNull("Returning machine SessionsEvent must restore activeAssistantSession!", controller.state.value.activeAssistantSession)
        assertFalse("Returning machine SessionsEvent after TTL MUST retire clearReconcilePending!", controller.state.value.assistantModels.clearReconcilePending)
    }

    @Test
    fun coordinator_round55ClearGuardRegressions() = runTest {
        // Covers Round 55 Models/Runtime findings:
        // 1. P2-4: Newly stamped stale row (`manager = "mgr-a"`, `modelPick = pickA`) arriving WHILE the original
        //    ownerless clear lookup is still in flight MUST return `Failed` (NOT `Superseded`), preserving the
        //    pending-clear token so subsequent Compose `refresh()` migrates it cleanly!
        // 2. P2-5: WS `modelPick = null` protection MUST survive AFTER suspended segment discovery completes AND
        //    AFTER an in-flight clear lookup completes, so a subsequent lagging HTTP snapshot within 8s TTL still
        //    overlays `null` instead of restoring pre-clear `pickA`!
        val controller = persona.spacepro.state.SpatialAppController(scope = backgroundScope)
        val runtime = controller.runtimeForTest()
        val lock = runtime.hubStorageLock
        val discovery = controller.defaultManagerDiscoveryForTest()
        val coordinator = controller.assistantModelsCoordinatorForTest()
        var clockMs = 1_000L
        val hubGen = synchronized(lock) {
            runtime.lifecycleGen = 555L
            runtime.clockMsForTest = { clockMs }
            555L
        }
        val pickA = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "high")
        val sessDef = Session(
            machineId = "mac",
            sessionId = "s-r55-clear",
            assistant = true,
            manager = null,
            modelPick = pickA,
        )
        controller.mutateStateForTest {
            it.copy(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r55", persona.core.contracts.api.ConnectionState.Online),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    persona.core.contracts.api.AssistantReadinessFeature,
                ),
                machines = listOf(Machine(id = "mac", name = "Mac", online = true, manager = "mgr-a")),
                sessions = listOf(sessDef),
                selectedAssistantSessionKey = sessDef.key,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = hubGen),
            )
        }
        val chatSessionsRef = java.util.concurrent.atomic.AtomicReference<List<Session>>(listOf(sessDef.copy(modelPick = pickA)))
        val lookupGateRef = java.util.concurrent.atomic.AtomicReference<CompletableDeferred<Unit>?>(null)
        val lookupEnteredRef = java.util.concurrent.atomic.AtomicReference<CompletableDeferred<Unit>?>(null)
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = controller.state.value.machines
            override suspend fun sessions(): List<Session> {
                val gate = lookupGateRef.getAndSet(null)
                lookupEnteredRef.getAndSet(null)?.complete(Unit)
                gate?.await()
                return chatSessionsRef.get()
            }
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) = persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.activeChatTransport = fakeChat
            runtime.seedObservedSessionModelPickLocked(sessDef)
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
        }
        val api = FakeModelsAssistantManagement()
        coordinator.assistantManagementOverride = api
        coordinator.defaultManagerIdOverride = { "mgr-a" }
        suspend fun awaitState(pred: () -> Boolean) {
            val deadline = System.nanoTime() + 3_000_000_000L
            while (!pred()) {
                advanceUntilIdle()
                if (pred()) break
                assertTrue("Timed out awaiting Round 55 clear-guard state", System.nanoTime() < deadline)
                kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.Default) { kotlinx.coroutines.delay(5L) }
            }
        }

        // 1. P2-4: Hold ownerless clear lookup -> stale stamped `manager = "mgr-a"` row arrives BEFORE Compose refresh!
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        val p24Ent = CompletableDeferred<Unit>()
        val p24Hold = CompletableDeferred<Unit>()
        lookupEnteredRef.set(p24Ent); lookupGateRef.set(p24Hold)
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { p24Ent.isCompleted }
        val stampedStale = sessDef.copy(manager = "mgr-a", modelPick = pickA)
        chatSessionsRef.set(listOf(stampedStale))
        controller.mutateStateForTest { it.copy(sessions = listOf(stampedStale)) }
        // Release ownerless lookup returning stale stamped pickA -> MUST NOT classify as Superseded!
        p24Hold.complete(Unit)
        awaitState { !controller.state.value.assistantModels.busy }
        assertTrue("In-flight ownerless lookup seeing stamped same-owner stale row MUST register clearReconcilePending!", controller.state.value.assistantModels.clearReconcilePending)
        // Now Compose triggers refresh with ctx.manager = "mgr-a" -> migrates pending token & stays pending!
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        assertEquals("mgr-a", controller.state.value.assistantModels.loadedManager)
        assertTrue("Migrated pending clear after in-flight stamping MUST stay pending until convergence!", controller.state.value.assistantModels.clearReconcilePending)
        // Genuine convergence retires cleanly!
        val stampedNull = sessDef.copy(manager = "mgr-a", modelPick = null)
        chatSessionsRef.set(listOf(stampedNull))
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(stampedNull), expectedHubGen = hubGen)
        assertFalse(controller.state.value.assistantModels.clearReconcilePending)

        // 2a. P2-5 (suspended segment discovery completion): WS null arrives during suspended segment discovery,
        // segment discovery COMPLETES (`!busy`), THEN lagging HTTP snapshot arrives within 8s TTL -> MUST stay null!
        clockMs += 40_000L
        chatSessionsRef.set(listOf(sessDef.copy(modelPick = pickA)))
        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            controller.mutateStateForTest { it.copy(sessions = listOf(sessDef.copy(modelPick = pickA))) }
            runtime.seedObservedSessionModelPickLocked(sessDef.copy(modelPick = pickA))
        }
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        val segEnt = CompletableDeferred<Unit>()
        val segHold = CompletableDeferred<Boolean>()
        coordinator.activeNonRootSegmentOverride = {
            segEnt.complete(Unit)
            segHold.await()
        }
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { segEnt.isCompleted }
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(modelPick = null)), expectedHubGen = hubGen)
        // Release segment discovery and wait until clearModelPick finishes COMPLETELY BEFORE running lagging HTTP!
        segHold.complete(false)
        coordinator.activeNonRootSegmentOverride = null
        awaitState { !controller.state.value.assistantModels.busy }
        val overlaidAfterSegComplete = synchronized(lock) {
            val snapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val prot = HashSet<SessionKey>()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapSeq,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 2_000L,
            )
            assertTrue("Runtime clear guard MUST survive segment-discovery completion within TTL!", sessDef.key in prot)
            out
        }
        assertNull("Lagging HTTP snapshot after segment-discovery completion MUST still overlay null!", overlaidAfterSegComplete.single().modelPick)

        // 2b. P2-5 (in-flight lookup completion): WS null arrives while targeted lookup is in flight, lookup COMPLETES
        // (`!busy`), THEN lagging HTTP snapshot arrives within 8s TTL -> MUST still overlay null!
        clockMs += 40_000L
        chatSessionsRef.set(listOf(sessDef.copy(modelPick = pickA)))
        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            controller.mutateStateForTest { it.copy(sessions = listOf(sessDef.copy(modelPick = pickA))) }
            runtime.seedObservedSessionModelPickLocked(sessDef.copy(modelPick = pickA))
        }
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        val p25Ent = CompletableDeferred<Unit>()
        val p25Hold = CompletableDeferred<Unit>()
        lookupEnteredRef.set(p25Ent); lookupGateRef.set(p25Hold)
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { p25Ent.isCompleted }
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(modelPick = null)), expectedHubGen = hubGen)
        // Release targeted lookup (still returning stale pickA -> converges via WS row!) and finish completely!
        p25Hold.complete(Unit)
        awaitState { !controller.state.value.assistantModels.busy }
        val overlaidAfterLookupComplete = synchronized(lock) {
            val snapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val prot = HashSet<SessionKey>()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapSeq,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 2_000L,
            )
            assertTrue("Runtime clear guard MUST survive in-flight lookup completion within TTL!", sessDef.key in prot)
            out
        }
        assertNull("Lagging HTTP snapshot after in-flight lookup completion MUST still overlay null!", overlaidAfterLookupComplete.single().modelPick)
    }

    @Test
    fun coordinator_round56ClearGuardRegressions() = runTest {
        // Covers all Wave 44 Round 56 runtime & models findings (P2-3, P2-5, P2-6, P2-7, P2-8):
        // 1. P2-3: Chained retired picks (`A -> restore B -> clear B -> WS null` during lookup) keep retired `A`
        //    fenced against both targeted HTTP responses AND lagging full HTTP snapshots within TTL!
        // 2. P2-5: Ownerless session pinned to `mgr-a` receiving stamped `mgr-a` row with `modelPick = null` while
        //    DELETE is in flight captures `null` fallback in `liveRowAtDelete` (not obsolete `pickA`)!
        // 3. P2-6: Second WS row carrying `null` after WS-converged targeted reconcile advances committed clear
        //    overlay `eventSeq` & `pick` so lagging HTTP snapshots within TTL stay fenced!
        // 4. P2-7: Full HTTP snapshot starting while clear is pending + WS `null` arriving + raw HTTP returning
        //    stale `A` (replayed to `null`) retains clear guard & retired picks until raw HTTP itself converges!
        // 5. P2-8: Ownerless clear with stamped live row `mgr-a` rejects unverified UNSTAMPED HTTP row when default
        //    ownership is invalidated OR moved to `mgr-b` (never stamping `mgr-a` onto unverified response!).
        val controller = persona.spacepro.state.SpatialAppController(scope = backgroundScope)
        val runtime = controller.runtimeForTest()
        val lock = runtime.hubStorageLock
        val discovery = controller.defaultManagerDiscoveryForTest()
        val coordinator = controller.assistantModelsCoordinatorForTest()
        var clockMs = 1_000L
        val hubGen = synchronized(lock) {
            runtime.lifecycleGen = 560L
            runtime.clockMsForTest = { clockMs }
            560L
        }
        val pickA = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "high")
        val pickB = ModelPick(launcher = "codex", model = "gpt-5.4", effort = "medium")
        val sessDef = Session(
            machineId = "mac",
            sessionId = "s-r56-clear",
            assistant = true,
            manager = null,
            modelPick = pickA,
        )
        val sessKey = sessDef.key
        controller.mutateStateForTest {
            it.copy(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r56", persona.core.contracts.api.ConnectionState.Online),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    persona.core.contracts.api.AssistantReadinessFeature,
                ),
                machines = listOf(Machine(id = "mac", name = "Mac", online = true, manager = "mgr-a")),
                sessions = listOf(sessDef),
                selectedAssistantSessionKey = sessKey,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = hubGen),
            )
        }
        val chatSessionsRef = java.util.concurrent.atomic.AtomicReference<List<Session>>(listOf(sessDef))
        val lookupGateRef = java.util.concurrent.atomic.AtomicReference<CompletableDeferred<Unit>?>(null)
        val lookupEntRef = java.util.concurrent.atomic.AtomicReference<CompletableDeferred<Unit>?>(null)
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = controller.state.value.machines
            override suspend fun sessions(): List<Session> {
                val gate = lookupGateRef.getAndSet(null)
                lookupEntRef.getAndSet(null)?.complete(Unit)
                gate?.await()
                return chatSessionsRef.get()
            }
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) = persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.activeChatTransport = fakeChat
            runtime.seedObservedSessionModelPickLocked(sessDef)
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
        }
        val api = FakeModelsAssistantManagement()
        coordinator.assistantManagementOverride = api
        coordinator.defaultManagerIdOverride = { "mgr-a" }
        coordinator.activeNonRootSegmentOverride = { false }
        suspend fun awaitState(pred: () -> Boolean) {
            val deadline = System.nanoTime() + 3_000_000_000L
            while (!pred()) {
                advanceUntilIdle()
                if (pred()) break
                assertTrue("Timed out awaiting Round 56 clear-guard state", System.nanoTime() < deadline)
                kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.Default) { kotlinx.coroutines.delay(5L) }
            }
        }

        // 1. P2-3: Chained retired picks (`A -> restore B -> clear B -> WS null` during lookup):
        //    retired `A` MUST remain fenced on both targeted HTTP response AND lagging full HTTP snapshot!
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        synchronized(lock) {
            runtime.recordCommittedSessionModelPickWithGuardLocked(
                key = sessKey,
                manager = null,
                pick = pickB,
                effectiveManager = "mgr-a",
                defaultOwnerEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                expectedSupersededPick = persona.spacepro.state.ExpectedSupersededPick(pickA),
            )
            controller.mutateStateForTest { it.copy(sessions = listOf(sessDef.copy(modelPick = pickB))) }
            runtime.seedObservedSessionModelPickLocked(sessDef.copy(modelPick = pickB))
        }
        chatSessionsRef.set(listOf(sessDef.copy(modelPick = pickA)))
        val p23Ent = CompletableDeferred<Unit>(); val p23Hold = CompletableDeferred<Unit>()
        lookupEntRef.set(p23Ent); lookupGateRef.set(p23Hold)
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { p23Ent.isCompleted }
        // WS null arrives during lookup -> triggers clearRetiredBeforeImagePicksForWsConvergenceLocked, MUST keep retired A!
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(modelPick = null)), expectedHubGen = hubGen)
        assertTrue("WS convergence MUST keep retired pickA fenced while clear guard is active!", synchronized(lock) { runtime.isPickStaleAgainstClearLocked(sessKey, pickA) })
        // Release targeted lookup whose raw HTTP still carries retired pickA -> MUST keep guard & retired A!
        p23Hold.complete(Unit)
        awaitState { !controller.state.value.assistantModels.busy }
        val overlaidRetiredA = synchronized(lock) {
            val snapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val prot = HashSet<SessionKey>()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(modelPick = pickA)),
                rawSnapshot = listOf(sessDef.copy(modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapSeq,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 1_000L,
            )
            assertTrue("Retired pickA MUST remain protected in lagging HTTP snapshot within TTL!", sessKey in prot)
            out
        }
        assertNull("Lagging HTTP snapshot carrying retired pickA MUST still overlay null!", overlaidRetiredA.single().modelPick)

        // 2. P2-6: Second WS row carrying null MUST advance committed clear overlay `eventSeq` so lagging HTTP pickB stays fenced!
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(modelPick = null)), expectedHubGen = hubGen)
        val overlaidAfterSecondWsNull = synchronized(lock) {
            val snapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val prot = HashSet<SessionKey>()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(modelPick = pickB)),
                rawSnapshot = listOf(sessDef.copy(modelPick = pickB)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapSeq,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 2_000L,
            )
            assertTrue("Second WS null MUST keep committed clear overlay active against lagging pickB!", sessKey in prot)
            out
        }
        assertNull("Lagging HTTP pickB after second WS null MUST still overlay null!", overlaidAfterSecondWsNull.single().modelPick)

        // 3. P2-5: Ownerless session pinned to `mgr-a` receives stamped `mgr-a` row with `modelPick = null` while DELETE is in flight!
        clockMs += 40_000L
        synchronized(lock) {
            runtime.clearRetiredBeforeImagePicksLocked(sessKey)
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            controller.mutateStateForTest { it.copy(sessions = listOf(sessDef.copy(manager = null, modelPick = pickA))) }
            runtime.seedObservedSessionModelPickLocked(sessDef.copy(manager = null, modelPick = pickA))
        }
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        val delHold = CompletableDeferred<Unit>()
        val delCallsBefore = api.clearModelPickCalls
        api.clearModelPickGate = delHold
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { api.clearModelPickCalls > delCallsBefore }
        // Stamped `mgr-a` row with `modelPick = null` arrives while DELETE is in flight!
        val stampedNullRow = sessDef.copy(manager = "mgr-a", modelPick = null)
        chatSessionsRef.set(listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)))
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(stampedNullRow), expectedHubGen = hubGen)
        delHold.complete(Unit)
        awaitState { !controller.state.value.assistantModels.busy }
        val overlaidStampedNull = synchronized(lock) {
            val snapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val prot = HashSet<SessionKey>()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                rawSnapshot = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapSeq,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 1_000L,
            )
            assertTrue("Stamped null during DELETE MUST protect lagging HTTP snapshot!", sessKey in prot)
            out
        }
        assertNull("Fallback captured from stamped WS null during DELETE MUST be null (NOT stale pickA)!", overlaidStampedNull.single().modelPick)

        // 4. P2-7: Overlapping full HTTP snapshot starts while clear is pending -> WS null arrives -> HTTP returns raw stale A ->
        //    replay yields null, MUST keep clear guard alive until raw HTTP itself returns null!
        clockMs += 40_000L
        synchronized(lock) {
            runtime.clearRetiredBeforeImagePicksLocked(sessKey)
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            controller.mutateStateForTest { it.copy(sessions = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA))) }
            runtime.seedObservedSessionModelPickLocked(sessDef.copy(manager = "mgr-a", modelPick = pickA))
            runtime.markLocalModelPickClearedLocked(
                key = sessKey,
                manager = "mgr-a",
                effectiveManager = "mgr-a",
                defaultOwnerEpoch = 0L,
                clearedPick = pickA,
                fallbackDisplayPick = pickA,
            )
        }
        // Snapshot #1 starts BEFORE WS null!
        val snap1StartSeq = synchronized(lock) { runtime.nextFullSessionsSnapshotStartSeqLocked() }
        val snap1StartEventSeq = synchronized(lock) { runtime.sessionsEventSeq }
        val snap1StartLocalSeqs = synchronized(lock) { runtime.snapshotLocalCommittedPickSeqsLocked() }
        // WS null arrives while Snapshot #1 is in flight!
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(manager = "mgr-a", modelPick = null)), expectedHubGen = hubGen)
        // Snapshot #1 returns raw stale pickA; replay substitutes WS null!
        val snap1Raw = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA))
        synchronized(lock) {
            val replayed = requireNotNull(runtime.replaySessionsSinceLocked(snap1Raw, snap1StartEventSeq))
            assertNull(replayed.single().modelPick)
            val wsOnly = HashSet<SessionKey>()
            val retained = HashSet<SessionKey>()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = replayed,
                rawSnapshot = snap1Raw,
                startLocalPickSeqs = snap1StartLocalSeqs,
                fullSnapshotStartSeq = snap1StartSeq,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                fullSnapshotStartMs = clockMs + 500L,
                retainedClearGuardKeysOut = retained,
                wsOnlyConvergedClearKeysOut = wsOnly,
            )
            assertTrue("WS-replayed full snapshot over stale raw A MUST report wsOnlyConvergedClearKeys!", sessKey in wsOnly)
            assertTrue("WS-replayed full snapshot over stale raw A MUST retain recheck!", sessKey in retained)
        }
        // Subsequent lagging HTTP snapshot #2 returning stale pickA (without new WS) MUST STILL overlay null!
        val snap2Out = synchronized(lock) {
            val s2Seq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val s2Local = runtime.snapshotLocalCommittedPickSeqsLocked()
            val prot = HashSet<SessionKey>()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = snap1Raw,
                rawSnapshot = snap1Raw,
                startLocalPickSeqs = s2Local,
                fullSnapshotStartSeq = s2Seq,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 1_500L,
            )
            assertTrue("Guard preserved from WS-only snapshot #1 MUST protect lagging snapshot #2!", sessKey in prot)
            out
        }
        assertNull("Lagging snapshot #2 MUST still overlay null!", snap2Out.single().modelPick)
        // Once raw HTTP snapshot #3 ITSELF converges to null, guard retires cleanly!
        synchronized(lock) {
            val rawConverged = listOf(sessDef.copy(manager = "mgr-a", modelPick = null))
            val wsOnly3 = HashSet<SessionKey>()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = rawConverged,
                rawSnapshot = rawConverged,
                startLocalPickSeqs = runtime.snapshotLocalCommittedPickSeqsLocked(),
                fullSnapshotStartSeq = runtime.nextFullSessionsSnapshotStartSeqLocked(),
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                fullSnapshotStartMs = clockMs + 2_000L,
                wsOnlyConvergedClearKeysOut = wsOnly3,
            )
            assertTrue("Raw HTTP convergence MUST NOT be flagged as WS-only!", sessKey !in wsOnly3)
            val protAfter = HashSet<SessionKey>()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = snap1Raw,
                rawSnapshot = snap1Raw,
                startLocalPickSeqs = runtime.snapshotLocalCommittedPickSeqsLocked(),
                fullSnapshotStartSeq = runtime.nextFullSessionsSnapshotStartSeqLocked(),
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = protAfter,
                fullSnapshotStartMs = clockMs + 2_500L,
            )
            assertTrue("Guard MUST be retired once raw HTTP itself converged!", sessKey !in protAfter)
        }

        // 5. P2-8: Ownerless clear with stamped live row `mgr-a` MUST validate UNSTAMPED HTTP row against default discovery!
        clockMs += 40_000L
        val directState = MutableStateFlow(
            controller.state.value.copy(sessions = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA))),
        )
        val epochA = synchronized(lock) {
            runtime.clearRetiredBeforeImagePicksLocked(sessKey)
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            discovery.ownerEstablishedSeqLocked(hubGen)
        }
        // 5a. Default ownership invalidated -> unstamped HTTP row carrying pickB MUST return OwnershipInvalidated!
        synchronized(lock) { discovery.invalidateOwnershipLocked(hubGen) }
        chatSessionsRef.set(listOf(sessDef.copy(manager = null, modelPick = pickB)))
        val outInv = runtime.reconcileAuthoritativeSessionRow(
            hubGen = hubGen,
            sessionKey = sessKey,
            state = directState,
            expectedManager = null,
            expectedEffectiveManager = "mgr-a",
            expectedDefaultEpoch = epochA,
            defaultManagerDiscovery = discovery,
            validateManager = true,
            expectedClearedPick = pickA,
            isClearReconcile = true,
        )
        assertEquals("Unstamped HTTP row during invalidated default MUST NOT bypass validation!", persona.spacepro.state.SessionReconcileOutcome.OwnershipInvalidated, outInv)
        assertEquals("Live stamped row MUST NOT be overwritten by unverified unstamped response!", pickA, directState.value.sessions.single().modelPick)

        // 5b. Default ownership moved to mgr-b -> unstamped HTTP row carrying pickB MUST return OwnerMismatch!
        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-b")
        }
        val outMoved = runtime.reconcileAuthoritativeSessionRow(
            hubGen = hubGen,
            sessionKey = sessKey,
            state = directState,
            expectedManager = null,
            expectedEffectiveManager = "mgr-a",
            expectedDefaultEpoch = epochA,
            defaultManagerDiscovery = discovery,
            validateManager = true,
            expectedClearedPick = pickA,
            isClearReconcile = true,
        )
        assertEquals("Unstamped HTTP row after default moved to mgr-b MUST return OwnerMismatch!", persona.spacepro.state.SessionReconcileOutcome.OwnerMismatch, outMoved)
        assertEquals("Live stamped row MUST remain pickA when unstamped HTTP row is rejected!", pickA, directState.value.sessions.single().modelPick)

        // 5c. Explicitly stamped `mgr-a` HTTP row with null STILL converges even while default is mgr-b!
        chatSessionsRef.set(listOf(sessDef.copy(manager = "mgr-a", modelPick = null)))
        val outConcrete = runtime.reconcileAuthoritativeSessionRow(
            hubGen = hubGen,
            sessionKey = sessKey,
            state = directState,
            expectedManager = null,
            expectedEffectiveManager = "mgr-a",
            expectedDefaultEpoch = epochA,
            defaultManagerDiscovery = discovery,
            validateManager = true,
            expectedClearedPick = pickA,
            isClearReconcile = true,
        )
        assertEquals("Explicitly stamped mgr-a HTTP row MUST still converge cleanly!", persona.spacepro.state.SessionReconcileOutcome.Applied, outConcrete)
        assertNull(directState.value.sessions.single().modelPick)
        assertEquals("mgr-a", directState.value.sessions.single().manager)
    }

    @Test
    fun coordinator_round57ClearGuardRegressions() = runTest {
        // Covers ALL 4 Runtime/Models Round 57 findings (P2-4, P2-5, P2-6, P2-7):
        // 1. P2-4: After default moves A -> B, an UNSTAMPED WS row carrying pickY MUST NOT contaminate A's clear
        //    guard or committed overlay, AND lagging stamped A HTTP pickA MUST still overlay null!
        // 2. P2-5a: Ownerless A clear receiving WS `manager=A, pick=null` during targeted lookup preserves ownerless
        //    provenance so a subsequent UNSTAMPED HTTP row under verified default A + same epoch still overlays null!
        // 3. P2-5b: Pending ownerless A guard converged via WS still overlays null on an EXPLICITLY STAMPED A HTTP
        //    row even after default A rotates to a new epoch!
        // 4. P2-6: Pinned launcher-only P -> unpin to L -> clear L on non-root segment -> stale targeted HTTP P
        //    replayed with WS L -> SECOND WS L -> lagging full HTTP P within TTL MUST still overlay L (NOT pinned P)!
        // 5. P2-7: Unstamped raw HTTP null while default ownership is invalidated MUST NOT retire explicit manager A's
        //    clear guard in EITHER full snapshot replay OR targeted reconciliation!
        val controller = persona.spacepro.state.SpatialAppController(scope = backgroundScope)
        val runtime = controller.runtimeForTest()
        val lock = runtime.hubStorageLock
        val discovery = controller.defaultManagerDiscoveryForTest()
        val coordinator = controller.assistantModelsCoordinatorForTest()
        var clockMs = 1_000L
        val hubGen = synchronized(lock) {
            runtime.lifecycleGen = 570L
            runtime.clockMsForTest = { clockMs }
            570L
        }
        val pickA = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "high")
        val pickY = ModelPick(launcher = "codex", model = "gpt-5.4", effort = "medium")
        val pickLauncherPinned = ModelPick(launcher = "claude", model = null, effort = null, pinned = true)
        val pickLauncherUnpinned = ModelPick(launcher = "claude", model = null, effort = null, pinned = false)
        val sessDef = Session(
            machineId = "mac",
            sessionId = "s-r57-clear",
            assistant = true,
            manager = null,
            modelPick = pickA,
        )
        val sessKey = sessDef.key
        controller.mutateStateForTest {
            it.copy(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r57", persona.core.contracts.api.ConnectionState.Online),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    persona.core.contracts.api.AssistantReadinessFeature,
                ),
                machines = listOf(Machine(id = "mac", name = "Mac", online = true, manager = "mgr-a")),
                sessions = listOf(sessDef),
                selectedAssistantSessionKey = sessKey,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = hubGen),
            )
        }
        val chatSessionsRef = java.util.concurrent.atomic.AtomicReference<List<Session>>(listOf(sessDef))
        val lookupGateRef = java.util.concurrent.atomic.AtomicReference<CompletableDeferred<Unit>?>(null)
        val lookupEntRef = java.util.concurrent.atomic.AtomicReference<CompletableDeferred<Unit>?>(null)
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = controller.state.value.machines
            override suspend fun sessions(): List<Session> {
                val gate = lookupGateRef.getAndSet(null)
                lookupEntRef.getAndSet(null)?.complete(Unit)
                gate?.await()
                return chatSessionsRef.get()
            }
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) = persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.activeChatTransport = fakeChat
            runtime.seedObservedSessionModelPickLocked(sessDef)
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
        }
        val api = FakeModelsAssistantManagement()
        coordinator.assistantManagementOverride = api
        coordinator.defaultManagerIdOverride = { "mgr-a" }
        coordinator.activeNonRootSegmentOverride = { false }
        suspend fun awaitState(pred: () -> Boolean) {
            val deadline = System.nanoTime() + 3_000_000_000L
            while (!pred()) {
                advanceUntilIdle()
                if (pred()) break
                assertTrue("Timed out awaiting Round 57 clear-guard state", System.nanoTime() < deadline)
                kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.Default) { kotlinx.coroutines.delay(5L) }
            }
        }

        // 1. P2-4: Clear ownerless under verified default A -> WS null converges over stale targeted HTTP ->
        //    default moves to B -> unstamped WS row sends pickY -> lagging stamped A HTTP pickA MUST overlay null (NOT pickY)!
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        chatSessionsRef.set(listOf(sessDef.copy(modelPick = pickA)))
        val p24Ent = CompletableDeferred<Unit>(); val p24Hold = CompletableDeferred<Unit>()
        lookupEntRef.set(p24Ent); lookupGateRef.set(p24Hold)
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { p24Ent.isCompleted }
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(manager = null, modelPick = null)), expectedHubGen = hubGen)
        p24Hold.complete(Unit)
        awaitState { !controller.state.value.assistantModels.busy }
        // Move default ownership to mgr-b, then deliver an UNSTAMPED WS row carrying pickY!
        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-b")
        }
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(manager = null, modelPick = pickY)), expectedHubGen = hubGen)
        // Now lagging HTTP snapshot explicitly stamped mgr-a arrives with pickA!
        val p24Out = synchronized(lock) {
            val snapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val prot = HashSet<SessionKey>()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                rawSnapshot = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapSeq,
                observedDefaultManager = "mgr-b",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 1_000L,
            )
            assertTrue("mgr-a clear guard MUST still protect stamped mgr-a row after mgr-b unstamped WS!", sessKey in prot)
            out
        }
        assertNull("Unstamped mgr-b WS pickY MUST NEVER contaminate mgr-a's clear overlay!", p24Out.single().modelPick)

        // 2a. P2-5a: Ownerless A clear receives WS `manager=A, pick=null` during targeted lookup ->
        //     subsequent UNSTAMPED HTTP row under verified default A + same epoch MUST still overlay null!
        clockMs += 40_000L
        synchronized(lock) {
            runtime.clearRetiredBeforeImagePicksLocked(sessKey)
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            controller.mutateStateForTest { it.copy(sessions = listOf(sessDef.copy(manager = null, modelPick = pickA))) }
            runtime.seedObservedSessionModelPickLocked(sessDef.copy(manager = null, modelPick = pickA))
        }
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        val epochP25 = synchronized(lock) { discovery.ownerEstablishedSeqLocked(hubGen) }
        chatSessionsRef.set(listOf(sessDef.copy(manager = null, modelPick = pickA)))
        val p25Ent = CompletableDeferred<Unit>(); val p25Hold = CompletableDeferred<Unit>()
        lookupEntRef.set(p25Ent); lookupGateRef.set(p25Hold)
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { p25Ent.isCompleted }
        // WS delivers EXPLICITLY STAMPED mgr-a null during lookup!
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(manager = "mgr-a", modelPick = null)), expectedHubGen = hubGen)
        p25Hold.complete(Unit)
        awaitState { !controller.state.value.assistantModels.busy }
        val p25aOut = synchronized(lock) {
            val snapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val prot = HashSet<SessionKey>()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(manager = null, modelPick = pickA)),
                rawSnapshot = listOf(sessDef.copy(manager = null, modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapSeq,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = epochP25,
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 1_000L,
            )
            assertTrue("Preserved ownerless provenance MUST protect subsequent unstamped HTTP row!", sessKey in prot)
            out
        }
        assertNull("Unstamped HTTP row under verified default A+epoch MUST still overlay null!", p25aOut.single().modelPick)

        // 2b. P2-5b: Default A rediscovered at a NEW epoch -> stale EXPLICITLY STAMPED mgr-a HTTP snapshot MUST still overlay null!
        val epochP25New = synchronized(lock) {
            discovery.invalidateOwnershipLocked(hubGen)
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            discovery.ownerEstablishedSeqLocked(hubGen)
        }
        assertTrue(epochP25New > epochP25)
        val p25bOut = synchronized(lock) {
            val snapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val prot = HashSet<SessionKey>()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                rawSnapshot = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapSeq,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = epochP25New,
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 1_500L,
            )
            assertTrue("Explicit matching mgr-a stamp MUST remain protected across default-epoch rotation!", sessKey in prot)
            out
        }
        assertNull("Stamped mgr-a HTTP row across rotated default epoch MUST still overlay null!", p25bOut.single().modelPick)

        // 3. P2-6: Pinned launcher-only P -> unpin to L -> clear L on non-root segment -> stale targeted HTTP P
        //    replayed with WS L -> SECOND WS L -> lagging full HTTP P within TTL MUST still overlay L (NOT pinned P)!
        clockMs += 40_000L
        coordinator.activeNonRootSegmentOverride = { true }
        synchronized(lock) {
            runtime.clearRetiredBeforeImagePicksLocked(sessKey)
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            val rowUnpinned = sessDef.copy(manager = "mgr-a", modelPick = pickLauncherUnpinned)
            runtime.recordCommittedSessionModelPickWithGuardLocked(
                key = sessKey,
                manager = "mgr-a",
                pick = pickLauncherUnpinned,
                effectiveManager = "mgr-a",
                defaultOwnerEpoch = 0L,
                expectedSupersededPick = persona.spacepro.state.ExpectedSupersededPick(pickLauncherPinned),
            )
            controller.mutateStateForTest { it.copy(sessions = listOf(rowUnpinned)) }
            runtime.seedObservedSessionModelPickLocked(rowUnpinned)
        }
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        chatSessionsRef.set(listOf(sessDef.copy(manager = "mgr-a", modelPick = pickLauncherPinned)))
        val p26Ent = CompletableDeferred<Unit>(); val p26Hold = CompletableDeferred<Unit>()
        lookupEntRef.set(p26Ent); lookupGateRef.set(p26Hold)
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { p26Ent.isCompleted }
        // WS #1 delivers lawful unpinned L during lookup!
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(manager = "mgr-a", modelPick = pickLauncherUnpinned)), expectedHubGen = hubGen)
        p26Hold.complete(Unit)
        awaitState { !controller.state.value.assistantModels.busy }
        // WS #2 delivers another lawful unpinned L!
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(manager = "mgr-a", modelPick = pickLauncherUnpinned)), expectedHubGen = hubGen)
        val p26Out = synchronized(lock) {
            val snapSeq = runtime.nextFullSessionsSnapshotStartSeqLocked()
            val startSeqs = runtime.snapshotLocalCommittedPickSeqsLocked()
            val prot = HashSet<SessionKey>()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickLauncherPinned)),
                rawSnapshot = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickLauncherPinned)),
                startLocalPickSeqs = startSeqs,
                fullSnapshotStartSeq = snapSeq,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 1_000L,
            )
            assertTrue("Second WS L MUST keep retired pinned-P protection alive within TTL!", sessKey in prot)
            out
        }
        assertEquals("Lagging full HTTP pinned P after second WS L MUST still overlay unpinned L!", pickLauncherUnpinned, p26Out.single().modelPick)
        coordinator.activeNonRootSegmentOverride = { false }

        // 4a. P2-7 (full snapshot): Explicit manager A clear + invalidated default -> WS supplies `manager=A, pick=null` ->
        //     raw HTTP returns UNSTAMPED row with null -> MUST NOT retire A's guard!
        clockMs += 40_000L
        synchronized(lock) {
            runtime.clearRetiredBeforeImagePicksLocked(sessKey)
            discovery.invalidateOwnershipLocked(hubGen)
            runtime.markLocalModelPickClearedLocked(
                key = sessKey,
                manager = "mgr-a",
                effectiveManager = "mgr-a",
                defaultOwnerEpoch = 0L,
                clearedPick = pickA,
                fallbackDisplayPick = pickA,
            )
        }
        val snap7StartSeq = synchronized(lock) { runtime.nextFullSessionsSnapshotStartSeqLocked() }
        val snap7StartEvent = synchronized(lock) { runtime.sessionsEventSeq }
        val snap7StartLocal = synchronized(lock) { runtime.snapshotLocalCommittedPickSeqsLocked() }
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(manager = "mgr-a", modelPick = null)), expectedHubGen = hubGen)
        val rawUnstampedNull = listOf(sessDef.copy(manager = null, modelPick = null))
        synchronized(lock) {
            val replayed = requireNotNull(runtime.replaySessionsSinceLocked(rawUnstampedNull, snap7StartEvent))
            assertEquals("mgr-a", replayed.single().manager)
            assertNull(replayed.single().modelPick)
            val wsOnly = HashSet<SessionKey>()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = replayed,
                rawSnapshot = rawUnstampedNull,
                startLocalPickSeqs = snap7StartLocal,
                fullSnapshotStartSeq = snap7StartSeq,
                observedDefaultManager = null,
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = true,
                fullSnapshotStartMs = clockMs + 500L,
                wsOnlyConvergedClearKeysOut = wsOnly,
            )
            assertTrue("Unstamped raw HTTP null MUST NOT retire explicit mgr-a guard!", sessKey in wsOnly)
        }
        val p27aOut = synchronized(lock) {
            val prot = HashSet<SessionKey>()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                rawSnapshot = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                startLocalPickSeqs = runtime.snapshotLocalCommittedPickSeqsLocked(),
                fullSnapshotStartSeq = runtime.nextFullSessionsSnapshotStartSeqLocked(),
                observedDefaultManager = null,
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = true,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 1_500L,
            )
            assertTrue("Guard preserved after unstamped raw HTTP MUST protect subsequent stale mgr-a HTTP!", sessKey in prot)
            out
        }
        assertNull("Subsequent mgr-a stale HTTP pickA MUST still overlay null!", p27aOut.single().modelPick)

        // 4b. P2-7 (targeted reconciliation): Explicit mgr-a clear -> WS supplies `manager=A, pick=null` during lookup ->
        //     raw targeted HTTP returns UNSTAMPED null -> MUST NOT retire mgr-a's guard!
        clockMs += 40_000L
        val directState = MutableStateFlow(
            controller.state.value.copy(sessions = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA))),
        )
        synchronized(lock) {
            runtime.clearRetiredBeforeImagePicksLocked(sessKey)
            discovery.invalidateOwnershipLocked(hubGen)
            runtime.markLocalModelPickClearedLocked(
                key = sessKey,
                manager = "mgr-a",
                effectiveManager = "mgr-a",
                defaultOwnerEpoch = 0L,
                clearedPick = pickA,
                fallbackDisplayPick = pickA,
            )
        }
        chatSessionsRef.set(listOf(sessDef.copy(manager = null, modelPick = null)))
        val tEnt = CompletableDeferred<Unit>(); val tHold = CompletableDeferred<Unit>()
        lookupEntRef.set(tEnt); lookupGateRef.set(tHold)
        val recJob = backgroundScope.launch {
            runtime.reconcileAuthoritativeSessionRow(
                hubGen = hubGen,
                sessionKey = sessKey,
                state = directState,
                expectedManager = "mgr-a",
                expectedEffectiveManager = "mgr-a",
                expectedDefaultEpoch = 0L,
                defaultManagerDiscovery = discovery,
                validateManager = true,
                expectedClearedPick = pickA,
                isClearReconcile = true,
            )
        }
        awaitState { tEnt.isCompleted }
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(manager = "mgr-a", modelPick = null)), expectedHubGen = hubGen)
        tHold.complete(Unit)
        recJob.join()
        val p27bOut = synchronized(lock) {
            val prot = HashSet<SessionKey>()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                rawSnapshot = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                startLocalPickSeqs = runtime.snapshotLocalCommittedPickSeqsLocked(),
                fullSnapshotStartSeq = runtime.nextFullSessionsSnapshotStartSeqLocked(),
                observedDefaultManager = null,
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = true,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 1_500L,
            )
            assertTrue("Targeted reconcile with unstamped raw HTTP MUST preserve explicit mgr-a guard!", sessKey in prot)
            out
        }
        assertNull("Lagging mgr-a HTTP pickA after targeted unstamped raw MUST still overlay null!", p27bOut.single().modelPick)
    }

    @Test
    fun coordinator_round58ClearGuardRegressions() = runTest {
        // Covers ALL 4 Runtime/Models Round 58 findings (F4, F5, F6 full + targeted + explicit stamp, F9):
        // 1. F4: Clear ownerless A, suspend segment discovery, switch default to B (or invalidate) and deliver
        //    unstamped WS pickY -> resuming discovery MUST NOT adopt pickY into A's clear guard fallback!
        // 2. F5: Full snapshot S1 begins with stamped A/pickA -> clear ownerless A -> newer targeted GET converges
        //    on stamped A/null (retiring pendingClearGuardByKey) -> releasing S1 MUST NOT regress to pickA!
        // 3. F6: Ownerless A clear at E1 -> HTTP fetch starts at B@E2 with unstamped raw null -> stamped WS A/null +
        //    discovery returns to A@E3 before commit -> BOTH full and targeted paths MUST retain A's clear guard
        //    (while explicit stamped A/null raw row DOES retire it across rotation)!
        // 4. F9: Clear explicit A while A is also verified default -> converge via stamped WS A/null over stale HTTP ->
        //    unstamped WS null arrives -> lagging stamped A/pickA snapshot MUST still overlay null!
        val controller = persona.spacepro.state.SpatialAppController(scope = backgroundScope)
        val runtime = controller.runtimeForTest()
        val lock = runtime.hubStorageLock
        val discovery = controller.defaultManagerDiscoveryForTest()
        val coordinator = controller.assistantModelsCoordinatorForTest()
        var clockMs = 1_000L
        val hubGen = synchronized(lock) {
            runtime.lifecycleGen = 580L
            runtime.clockMsForTest = { clockMs }
            580L
        }
        val pickA = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "high")
        val pickY = ModelPick(launcher = "codex", model = "gpt-5.4", effort = "medium")
        val sessDef = Session(
            machineId = "mac",
            sessionId = "s-r58-clear",
            assistant = true,
            manager = null,
            modelPick = pickA,
        )
        val sessKey = sessDef.key
        controller.mutateStateForTest {
            it.copy(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r58", persona.core.contracts.api.ConnectionState.Online),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    persona.core.contracts.api.AssistantReadinessFeature,
                ),
                machines = listOf(Machine(id = "mac", name = "Mac", online = true, manager = "mgr-a")),
                sessions = listOf(sessDef),
                selectedAssistantSessionKey = sessKey,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = hubGen),
            )
        }
        val chatSessionsRef = java.util.concurrent.atomic.AtomicReference<List<Session>>(listOf(sessDef))
        val lookupGateRef = java.util.concurrent.atomic.AtomicReference<CompletableDeferred<Unit>?>(null)
        val lookupEntRef = java.util.concurrent.atomic.AtomicReference<CompletableDeferred<Unit>?>(null)
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = controller.state.value.machines
            override suspend fun sessions(): List<Session> {
                val gate = lookupGateRef.getAndSet(null)
                lookupEntRef.getAndSet(null)?.complete(Unit)
                gate?.await()
                return chatSessionsRef.get()
            }
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) = persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.activeChatTransport = fakeChat
            runtime.seedObservedSessionModelPickLocked(sessDef)
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
        }
        val api = FakeModelsAssistantManagement()
        coordinator.assistantManagementOverride = api
        coordinator.defaultManagerIdOverride = { "mgr-a" }
        suspend fun awaitState(pred: () -> Boolean) {
            val deadline = System.nanoTime() + 3_000_000_000L
            while (!pred()) {
                advanceUntilIdle()
                if (pred()) break
                assertTrue("Timed out awaiting Round 58 clear-guard state", System.nanoTime() < deadline)
                kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.Default) { kotlinx.coroutines.delay(5L) }
            }
        }

        // 1a. F4 (default switch A -> B during suspended segment discovery):
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        val segEnt1 = CompletableDeferred<Unit>(); val segHold1 = CompletableDeferred<Unit>()
        coordinator.activeNonRootSegmentOverride = {
            segEnt1.complete(Unit)
            segHold1.await()
            false
        }
        val f4aLookupHold = CompletableDeferred<Unit>()
        lookupGateRef.set(f4aLookupHold)
        chatSessionsRef.set(listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)))
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { segEnt1.isCompleted }
        // Switch verified default to mgr-b and push an unstamped WS pickY!
        synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-b")
        }
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(manager = null, modelPick = pickY)), expectedHubGen = hubGen)
        // Resume segment discovery; guard reconstruction MUST NOT adopt pickY!
        segHold1.complete(Unit)
        f4aLookupHold.complete(Unit)
        awaitState { !controller.state.value.assistantModels.busy }
        val f4aOut = synchronized(lock) {
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                rawSnapshot = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                startLocalPickSeqs = runtime.snapshotLocalCommittedPickSeqsLocked(),
                fullSnapshotStartSeq = runtime.nextFullSessionsSnapshotStartSeqLocked(),
                observedDefaultManager = "mgr-b",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                fullSnapshotStartMs = clockMs + 500L,
            )
        }
        assertNotEquals("Clear-guard reconstruction MUST NEVER adopt mgr-b unstamped WS pickY!", pickY, f4aOut.single().modelPick)

        // 1b. F4 (invalidated default during suspended segment discovery after verified WS A/null):
        clockMs += 40_000L
        synchronized(lock) {
            runtime.clearRetiredBeforeImagePicksLocked(sessKey)
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            controller.mutateStateForTest { it.copy(sessions = listOf(sessDef.copy(manager = null, modelPick = pickA))) }
            runtime.seedObservedSessionModelPickLocked(sessDef.copy(manager = null, modelPick = pickA))
        }
        coordinator.activeNonRootSegmentOverride = { false }
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        val segEnt2 = CompletableDeferred<Unit>(); val segHold2 = CompletableDeferred<Unit>()
        coordinator.activeNonRootSegmentOverride = {
            segEnt2.complete(Unit)
            segHold2.await()
            false
        }
        val f4bLookupHold = CompletableDeferred<Unit>()
        lookupGateRef.set(f4bLookupHold)
        chatSessionsRef.set(listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)))
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { segEnt2.isCompleted }
        // First a verified stamped WS A/null advances guard fallback to null, THEN ownership invalidates and unstamped WS pickY arrives!
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(manager = "mgr-a", modelPick = null)), expectedHubGen = hubGen)
        synchronized(lock) { discovery.invalidateOwnershipLocked(hubGen) }
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(manager = null, modelPick = pickY)), expectedHubGen = hubGen)
        segHold2.complete(Unit)
        f4bLookupHold.complete(Unit)
        awaitState { !controller.state.value.assistantModels.busy }
        val f4bOut = synchronized(lock) {
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                rawSnapshot = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                startLocalPickSeqs = runtime.snapshotLocalCommittedPickSeqsLocked(),
                fullSnapshotStartSeq = runtime.nextFullSessionsSnapshotStartSeqLocked(),
                observedDefaultManager = null,
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = true,
                fullSnapshotStartMs = clockMs + 500L,
            )
        }
        assertNull("Invalidated unstamped WS pickY MUST NOT overwrite verified A/null fallback!", f4bOut.single().modelPick)

        // 2. F5: Older stamped full snapshot S1 arriving AFTER completed ownerless clear (guard retired!) MUST NOT regress to pickA!
        clockMs += 40_000L
        coordinator.activeNonRootSegmentOverride = { false }
        synchronized(lock) {
            runtime.clearRetiredBeforeImagePicksLocked(sessKey)
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            controller.mutateStateForTest { it.copy(sessions = listOf(sessDef.copy(manager = null, modelPick = pickA))) }
            runtime.seedObservedSessionModelPickLocked(sessDef.copy(manager = null, modelPick = pickA))
        }
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        // Start older full snapshot S1 BEFORE clear!
        val (s1OrderSeq, s1LocalSeqs, s1Epoch) = synchronized(lock) {
            Triple(
                runtime.nextFullSessionsSnapshotStartSeqLocked(),
                runtime.snapshotLocalCommittedPickSeqsLocked(),
                discovery.ownerEstablishedSeqLocked(hubGen),
            )
        }
        // Clear ownerless A; newer targeted GET returns stamped A/null and retires pendingClearGuardByKey!
        chatSessionsRef.set(listOf(sessDef.copy(manager = "mgr-a", modelPick = null)))
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { !controller.state.value.assistantModels.busy && controller.state.value.sessions.single().modelPick == null }
        // Release older stamped A/pickA full snapshot S1!
        val f5Out = synchronized(lock) {
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                rawSnapshot = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                startLocalPickSeqs = s1LocalSeqs,
                fullSnapshotStartSeq = s1OrderSeq,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = s1Epoch,
                defaultOwnershipInvalidated = false,
                fullSnapshotStartMs = clockMs + 200L,
            )
        }
        assertNull("Older stamped A snapshot S1 MUST NOT override completed ownerless A clear!", f5Out.single().modelPick)

        // 3a. F6 (full snapshot): Ownerless A clear at E1 -> HTTP starts at B@E2 (unstamped raw null) ->
        //     stamped WS A/null + discovery returns to A@E3 before commit -> MUST NOT retire A's clear guard!
        clockMs += 40_000L
        val epochE1 = synchronized(lock) {
            runtime.clearRetiredBeforeImagePicksLocked(sessKey)
            val s1 = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s1, "mgr-a")
            val ep1 = discovery.ownerEstablishedSeqLocked(hubGen)
            runtime.markLocalModelPickClearedLocked(
                key = sessKey,
                manager = null,
                effectiveManager = "mgr-a",
                defaultOwnerEpoch = ep1,
                clearedPick = pickA,
                fallbackDisplayPick = pickA,
            )
            ep1
        }
        val (epochE2, snap6StartSeq, snap6StartEvent, snap6StartLocal) = synchronized(lock) {
            val s2 = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s2, "mgr-b")
            listOf(
                discovery.ownerEstablishedSeqLocked(hubGen),
                runtime.nextFullSessionsSnapshotStartSeqLocked(),
                runtime.sessionsEventSeq,
                runtime.snapshotLocalCommittedPickSeqsLocked(),
            )
        }
        @Suppress("UNCHECKED_CAST")
        val snap6LocalMap = snap6StartLocal as Map<SessionKey, Long>
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(manager = "mgr-a", modelPick = null)), expectedHubGen = hubGen)
        val epochE3 = synchronized(lock) {
            val s3 = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s3, "mgr-a")
            discovery.ownerEstablishedSeqLocked(hubGen)
        }
        assertTrue(epochE3 > (epochE2 as Long) && epochE2 > epochE1)
        val rawUnstampedB = listOf(sessDef.copy(manager = null, modelPick = null))
        synchronized(lock) {
            val replayed = requireNotNull(runtime.replaySessionsSinceLocked(rawUnstampedB, snap6StartEvent as Long))
            val wsOnly = HashSet<SessionKey>()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = replayed,
                rawSnapshot = rawUnstampedB,
                startLocalPickSeqs = snap6LocalMap,
                fullSnapshotStartSeq = snap6StartSeq as Long,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = epochE3,
                defaultOwnershipInvalidated = false,
                fullSnapshotStartMs = clockMs + 500L,
                wsOnlyConvergedClearKeysOut = wsOnly,
                rawFetchStartObservedDefaultManager = "mgr-b",
                rawFetchStartObservedDefaultEpoch = epochE2,
                rawFetchStartDefaultOwnershipInvalidated = false,
            )
            assertTrue("Unstamped raw HTTP fetched under B@E2 MUST NOT retire A@E1 clear guard!", sessKey in wsOnly)
        }
        val f6aOut = synchronized(lock) {
            val prot = HashSet<SessionKey>()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                rawSnapshot = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                startLocalPickSeqs = runtime.snapshotLocalCommittedPickSeqsLocked(),
                fullSnapshotStartSeq = runtime.nextFullSessionsSnapshotStartSeqLocked(),
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = epochE3,
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 1_000L,
            )
            assertTrue("Retained A@E1 guard MUST still protect stale stamped A/pickA snapshot!", sessKey in prot)
            out
        }
        assertNull("Stale stamped A/pickA after cross-epoch unstamped full snapshot MUST overlay null!", f6aOut.single().modelPick)

        // 3b. F6 (targeted reconcile): Same A@E1 -> start targeted GET at B@E2 (unstamped raw null) -> WS A/null + A@E3!
        clockMs += 40_000L
        val directState = MutableStateFlow(
            controller.state.value.copy(sessions = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA))),
        )
        val epT1 = synchronized(lock) {
            runtime.clearRetiredBeforeImagePicksLocked(sessKey)
            val s1 = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s1, "mgr-a")
            val ep1 = discovery.ownerEstablishedSeqLocked(hubGen)
            runtime.markLocalModelPickClearedLocked(
                key = sessKey,
                manager = null,
                effectiveManager = "mgr-a",
                defaultOwnerEpoch = ep1,
                clearedPick = pickA,
                fallbackDisplayPick = pickA,
            )
            // Move default to B@E2 BEFORE targeted reconcile starts!
            val s2 = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s2, "mgr-b")
            ep1
        }
        chatSessionsRef.set(listOf(sessDef.copy(manager = null, modelPick = null)))
        val tEnt = CompletableDeferred<Unit>(); val tHold = CompletableDeferred<Unit>()
        lookupEntRef.set(tEnt); lookupGateRef.set(tHold)
        val recJob = backgroundScope.launch {
            runtime.reconcileAuthoritativeSessionRow(
                hubGen = hubGen,
                sessionKey = sessKey,
                state = directState,
                expectedManager = null,
                expectedEffectiveManager = "mgr-a",
                expectedDefaultEpoch = epT1,
                defaultManagerDiscovery = discovery,
                validateManager = true,
                expectedClearedPick = pickA,
                isClearReconcile = true,
            )
        }
        awaitState { tEnt.isCompleted }
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(manager = "mgr-a", modelPick = null)), expectedHubGen = hubGen)
        val epT3 = synchronized(lock) {
            val s3 = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s3, "mgr-a")
            discovery.ownerEstablishedSeqLocked(hubGen)
        }
        tHold.complete(Unit)
        recJob.join()
        val f6bOut = synchronized(lock) {
            val prot = HashSet<SessionKey>()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                rawSnapshot = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                startLocalPickSeqs = runtime.snapshotLocalCommittedPickSeqsLocked(),
                fullSnapshotStartSeq = runtime.nextFullSessionsSnapshotStartSeqLocked(),
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = epT3,
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 1_000L,
            )
            assertTrue("Targeted reconcile with unstamped raw from B@E2 MUST retain A@E1 clear guard!", sessKey in prot)
            out
        }
        assertNull("Stale stamped A/pickA after cross-epoch targeted unstamped raw MUST overlay null!", f6bOut.single().modelPick)

        // 3c. F6 (explicit stamped A/null raw row DOES retire guard across rotation!):
        synchronized(lock) {
            val wsOnly = HashSet<SessionKey>()
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(manager = "mgr-a", modelPick = null)),
                rawSnapshot = listOf(sessDef.copy(manager = "mgr-a", modelPick = null)),
                startLocalPickSeqs = runtime.snapshotLocalCommittedPickSeqsLocked(),
                fullSnapshotStartSeq = runtime.nextFullSessionsSnapshotStartSeqLocked(),
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = epT3,
                defaultOwnershipInvalidated = false,
                fullSnapshotStartMs = clockMs + 1_200L,
                wsOnlyConvergedClearKeysOut = wsOnly,
                rawFetchStartObservedDefaultManager = "mgr-b",
                rawFetchStartObservedDefaultEpoch = epT3 - 1L,
                rawFetchStartDefaultOwnershipInvalidated = false,
            )
            assertFalse("Explicitly stamped A/null raw HTTP MUST retire guard across rotation!", sessKey in wsOnly)
        }

        // 4. F9: Rejected unstamped WS row MUST NOT advance explicit A guard's sequence!
        clockMs += 40_000L
        synchronized(lock) {
            runtime.clearRetiredBeforeImagePicksLocked(sessKey)
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            controller.mutateStateForTest { it.copy(sessions = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA))) }
            runtime.seedObservedSessionModelPickLocked(sessDef.copy(manager = "mgr-a", modelPick = pickA))
        }
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        chatSessionsRef.set(listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)))
        val f9Ent = CompletableDeferred<Unit>(); val f9Hold = CompletableDeferred<Unit>()
        lookupEntRef.set(f9Ent); lookupGateRef.set(f9Hold)
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { f9Ent.isCompleted }
        // Converge via stamped WS A/null over stale targeted HTTP (guard retained)!
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(manager = "mgr-a", modelPick = null)), expectedHubGen = hubGen)
        f9Hold.complete(Unit)
        awaitState { !controller.state.value.assistantModels.busy }
        // Deliver an UNSTAMPED WS null while mgr-a is also verified default!
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(manager = null, modelPick = null)), expectedHubGen = hubGen)
        // Lagging stamped A/pickA snapshot within TTL MUST still overlay null!
        val f9Out = synchronized(lock) {
            val prot = HashSet<SessionKey>()
            val out = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                rawSnapshot = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                startLocalPickSeqs = runtime.snapshotLocalCommittedPickSeqsLocked(),
                fullSnapshotStartSeq = runtime.nextFullSessionsSnapshotStartSeqLocked(),
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 1_000L,
            )
            assertTrue("Rejected unstamped WS null MUST NOT break explicit mgr-a clear guard!", sessKey in prot)
            out
        }
        assertNull("Lagging stamped mgr-a pickA after unstamped WS null MUST still overlay null!", f9Out.single().modelPick)
    }

    @Test
    fun coordinator_round59ClearGuardRegressions() = runTest {
        // Covers BOTH Runtime/Models Round 59 findings (P2-3, P2-4):
        // 1. P2-3 (F4): During suspended segment discovery, a matching stamped WS null advances the guard fallback to
        //    null; a subsequent same-owner stale echo of `clearedPick` MUST NOT overwrite that verified null fallback
        //    during guard reconstruction!
        // 2. P2-4 (F6): Pending ownerless A clear + raw unstamped null fetched under B + discovery returning to A
        //    before commit with NO matching WS replay MUST be excluded from authoritative coverage (NEVER falsely
        //    confirming ModelPickClearConfirmed or clearing pendingClearReconcileSessions!).
        val controller = persona.spacepro.state.SpatialAppController(scope = backgroundScope)
        val runtime = controller.runtimeForTest()
        val lock = runtime.hubStorageLock
        val discovery = controller.defaultManagerDiscoveryForTest()
        val coordinator = controller.assistantModelsCoordinatorForTest()
        var clockMs = 1_000L
        val hubGen = synchronized(lock) {
            runtime.lifecycleGen = 590L
            runtime.clockMsForTest = { clockMs }
            590L
        }
        val pickA = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "high")
        val sessDef = Session(
            machineId = "mac",
            sessionId = "s-r59-clear",
            assistant = true,
            manager = null,
            modelPick = pickA,
        )
        val sessKey = sessDef.key
        controller.mutateStateForTest {
            it.copy(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r59", persona.core.contracts.api.ConnectionState.Online),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    persona.core.contracts.api.AssistantReadinessFeature,
                ),
                machines = listOf(Machine(id = "mac", name = "Mac", online = true, manager = "mgr-a")),
                sessions = listOf(sessDef),
                selectedAssistantSessionKey = sessKey,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = hubGen),
            )
        }
        val chatSessionsRef = java.util.concurrent.atomic.AtomicReference<List<Session>>(listOf(sessDef))
        val lookupGateRef = java.util.concurrent.atomic.AtomicReference<CompletableDeferred<Unit>?>(null)
        val lookupEntRef = java.util.concurrent.atomic.AtomicReference<CompletableDeferred<Unit>?>(null)
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = controller.state.value.machines
            override suspend fun sessions(): List<Session> {
                val gate = lookupGateRef.getAndSet(null)
                lookupEntRef.getAndSet(null)?.complete(Unit)
                gate?.await()
                return chatSessionsRef.get()
            }
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) = persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.activeChatTransport = fakeChat
            runtime.seedObservedSessionModelPickLocked(sessDef)
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
        }
        val api = FakeModelsAssistantManagement()
        coordinator.assistantManagementOverride = api
        coordinator.defaultManagerIdOverride = { "mgr-a" }
        suspend fun awaitState(pred: () -> Boolean) {
            val deadline = System.nanoTime() + 3_000_000_000L
            while (!pred()) {
                advanceUntilIdle()
                if (pred()) break
                assertTrue("Timed out awaiting Round 59 clear-guard state", System.nanoTime() < deadline)
                kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.Default) { kotlinx.coroutines.delay(5L) }
            }
        }

        // 1. P2-3 (F4): Verified stamped WS null followed by stale same-owner echo `pickA` during suspended segment discovery!
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        val segEnt = CompletableDeferred<Unit>(); val segHold = CompletableDeferred<Unit>()
        coordinator.activeNonRootSegmentOverride = {
            segEnt.complete(Unit)
            segHold.await()
            false
        }
        val p23LookupHold = CompletableDeferred<Unit>()
        lookupGateRef.set(p23LookupHold)
        chatSessionsRef.set(listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)))
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { segEnt.isCompleted }
        // First: matching stamped WS A/null advances guard fallback to null!
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(manager = "mgr-a", modelPick = null)), expectedHubGen = hubGen)
        // Second: stale same-owner stamped echo `pickA` arrives (rejected by runtime, sits in state.sessions)!
        controller.applyServerEventForTest(persona.core.contracts.SessionRowEvent(sessDef.copy(manager = "mgr-a", modelPick = pickA)), expectedHubGen = hubGen)
        // Resume segment discovery; reconstruction MUST preserve verified null fallback (NOT adopt stale pickA)!
        segHold.complete(Unit)
        p23LookupHold.complete(Unit)
        awaitState { !controller.state.value.assistantModels.busy }
        val p23Out = synchronized(lock) {
            runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                rawSnapshot = listOf(sessDef.copy(manager = "mgr-a", modelPick = pickA)),
                startLocalPickSeqs = runtime.snapshotLocalCommittedPickSeqsLocked(),
                fullSnapshotStartSeq = runtime.nextFullSessionsSnapshotStartSeqLocked(),
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = discovery.ownerEstablishedSeqLocked(hubGen),
                defaultOwnershipInvalidated = false,
                fullSnapshotStartMs = clockMs + 500L,
            )
        }
        assertNull("Guard reconstruction MUST preserve verified null fallback over stale same-owner echo!", p23Out.single().modelPick)

        // 2. P2-4 (F6): Cross-owner raw HTTP unstamped null fetched under B, discovery returns to A with NO WS replay!
        clockMs += 40_000L
        coordinator.activeNonRootSegmentOverride = { false }
        synchronized(lock) {
            runtime.clearRetiredBeforeImagePicksLocked(sessKey)
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            controller.mutateStateForTest { it.copy(sessions = listOf(sessDef.copy(manager = null, modelPick = pickA))) }
            runtime.seedObservedSessionModelPickLocked(sessDef.copy(manager = null, modelPick = pickA))
        }
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        // Establish pending ownerless A clear (reconcile returns stale pickA so pendingClearReconcileSessions remains armed)!
        chatSessionsRef.set(listOf(sessDef.copy(manager = null, modelPick = pickA)))
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { !controller.state.value.assistantModels.busy && controller.state.value.assistantModels.clearReconcilePending }
        // Move discovery to B@E2 and capture snapshot baselines; NO WS replay arrives; discovery returns to A@E3!
        val epochB = synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-b")
            discovery.ownerEstablishedSeqLocked(hubGen)
        }
        val startOrderSeq = synchronized(lock) { runtime.nextFullSessionsSnapshotStartSeqLocked() }
        val startEventSeq = synchronized(lock) { runtime.sessionsEventSeq }
        val startLocalSeqs = synchronized(lock) { runtime.snapshotLocalCommittedPickSeqsLocked() }
        val epochA3 = synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            discovery.ownerEstablishedSeqLocked(hubGen)
        }
        val rawUnstampedFromB = listOf(sessDef.copy(manager = null, modelPick = null))
        synchronized(lock) {
            val replayed = requireNotNull(runtime.replaySessionsSinceLocked(rawUnstampedFromB, startEventSeq))
            val prot = HashSet<SessionKey>()
            val wsOnly = HashSet<SessionKey>()
            val retained = HashSet<SessionKey>()
            val expired = HashSet<SessionKey>()
            val overlaid = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = replayed,
                rawSnapshot = rawUnstampedFromB,
                startLocalPickSeqs = startLocalSeqs,
                fullSnapshotStartSeq = startOrderSeq,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = epochA3,
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 500L,
                expiredClearGuardKeysOut = expired,
                retainedClearGuardKeysOut = retained,
                wsOnlyConvergedClearKeysOut = wsOnly,
                rawFetchStartObservedDefaultManager = "mgr-b",
                rawFetchStartObservedDefaultEpoch = epochB,
                rawFetchStartDefaultOwnershipInvalidated = false,
                fullSnapshotStartEventSeq = startEventSeq,
            )
            assertTrue("Unverified cross-owner raw-only row MUST be excluded via protectedBeforeImageKeysOut!", sessKey in prot)
            assertFalse("Raw-only unverified row MUST NOT be classified as wsOnlyConverged!", sessKey in wsOnly)
            assertTrue("Guard MUST remain retained!", sessKey in retained)
            val coveredKeys = overlaid.mapNotNull { it.key.takeIf { k -> k !in prot } }.toSet()
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = hubGen,
                sessions = overlaid,
                coveredKeys = coveredKeys,
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = { k ->
                    if (k in wsOnly) runtime.clearRetiredBeforeImagePicksForWsConvergenceLocked(k)
                    else runtime.clearRetiredBeforeImagePicksLocked(k)
                },
                expiredClearGuardKeys = expired,
            )
        }
        assertTrue(
            "Cross-owner raw HTTP without WS replay MUST keep clearReconcilePending armed!",
            controller.state.value.assistantModels.clearReconcilePending,
        )
        assertNotEquals(
            "Cross-owner raw HTTP without WS replay MUST NOT publish ModelPickClearConfirmed!",
            persona.spacepro.state.SpatialAssistantModelsNoticeKind.ModelPickClearConfirmed,
            controller.state.value.assistantModels.feedbackKind,
        )
    }

    @Test
    fun coordinator_round60ClearGuardRegressions() = runTest {
        // Covers BOTH Round 60 Runtime/Models findings (R60-P2-4, R60-P2-5):
        // 1. R60-P2-4: Cross-owner raw-only unstamped null row fetched under B and committed under A AFTER 9,000 ms
        //    (past 8,000 ms guard TTL) MUST still be excluded from coveredKeys and NEVER emit ModelPickClearConfirmed!
        // 2. R60-P2-5: Mixed-owner WS replay (stamped A event followed by unstamped B event over snapshot fetched
        //    under B) MUST validate provenance of the FINAL effective row (B != A), excluding it from wsOnly/coveredKeys!
        val controller = persona.spacepro.state.SpatialAppController(scope = backgroundScope)
        val runtime = controller.runtimeForTest()
        val lock = runtime.hubStorageLock
        val discovery = controller.defaultManagerDiscoveryForTest()
        val coordinator = controller.assistantModelsCoordinatorForTest()
        var clockMs = 1_000L
        val hubGen = synchronized(lock) {
            runtime.lifecycleGen = 600L
            runtime.clockMsForTest = { clockMs }
            600L
        }
        val pickA = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "high")
        val sessDef = Session(
            machineId = "mac",
            sessionId = "s-r60-clear",
            assistant = true,
            manager = null,
            modelPick = pickA,
        )
        val sessKey = sessDef.key
        controller.mutateStateForTest {
            it.copy(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r60", persona.core.contracts.api.ConnectionState.Online),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    persona.core.contracts.api.AssistantReadinessFeature,
                ),
                machines = listOf(Machine(id = "mac", name = "Mac", online = true, manager = "mgr-a")),
                sessions = listOf(sessDef),
                selectedAssistantSessionKey = sessKey,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = hubGen),
            )
        }
        val chatSessionsRef = java.util.concurrent.atomic.AtomicReference<List<Session>>(listOf(sessDef))
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = controller.state.value.machines
            override suspend fun sessions(): List<Session> = chatSessionsRef.get()
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) = persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        synchronized(lock) {
            runtime.activeChatTransport = fakeChat
            runtime.seedObservedSessionModelPickLocked(sessDef)
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
        }
        val api = FakeModelsAssistantManagement()
        coordinator.assistantManagementOverride = api
        coordinator.defaultManagerIdOverride = { "mgr-a" }
        coordinator.activeNonRootSegmentOverride = { false }
        suspend fun awaitState(pred: () -> Boolean) {
            val deadline = System.nanoTime() + 3_000_000_000L
            while (!pred()) {
                advanceUntilIdle()
                if (pred()) break
                assertTrue("Timed out awaiting Round 60 clear-guard state", System.nanoTime() < deadline)
                kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.Default) { kotlinx.coroutines.delay(5L) }
            }
        }

        // Establish pending ownerless A clear (reconcile returns stale pickA so clearReconcilePending stays armed).
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        chatSessionsRef.set(listOf(sessDef.copy(manager = null, modelPick = pickA)))
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { !controller.state.value.assistantModels.busy && controller.state.value.assistantModels.clearReconcilePending }

        // 1. R60-P2-4: Cross-owner raw-only unstamped null fetched under B, committed under A at +9,000 ms (> 8,000 ms TTL)!
        val epochB1 = synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-b")
            discovery.ownerEstablishedSeqLocked(hubGen)
        }
        val startOrderSeq1 = synchronized(lock) { runtime.nextFullSessionsSnapshotStartSeqLocked() }
        val startEventSeq1 = synchronized(lock) { runtime.sessionsEventSeq }
        val startLocalSeqs1 = synchronized(lock) { runtime.snapshotLocalCommittedPickSeqsLocked() }
        val epochA2 = synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            discovery.ownerEstablishedSeqLocked(hubGen)
        }
        val rawUnstampedFromB = listOf(sessDef.copy(manager = null, modelPick = null))
        synchronized(lock) {
            val replayed = requireNotNull(runtime.replaySessionsSinceLocked(rawUnstampedFromB, startEventSeq1))
            val prot = HashSet<SessionKey>()
            val wsOnly = HashSet<SessionKey>()
            val retained = HashSet<SessionKey>()
            val expired = HashSet<SessionKey>()
            val overlaid = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = replayed,
                rawSnapshot = rawUnstampedFromB,
                startLocalPickSeqs = startLocalSeqs1,
                fullSnapshotStartSeq = startOrderSeq1,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = epochA2,
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 9_000L,
                expiredClearGuardKeysOut = expired,
                retainedClearGuardKeysOut = retained,
                wsOnlyConvergedClearKeysOut = wsOnly,
                rawFetchStartObservedDefaultManager = "mgr-b",
                rawFetchStartObservedDefaultEpoch = epochB1,
                rawFetchStartDefaultOwnershipInvalidated = false,
                fullSnapshotStartEventSeq = startEventSeq1,
            )
            assertTrue("Expired TTL MUST NOT certify cross-owner raw row!", sessKey in prot)
            assertFalse("Cross-owner raw row after 9s MUST NOT enter wsOnly!", sessKey in wsOnly)
            assertTrue("Guard MUST remain retained after 9s on cross-owner raw row!", sessKey in retained)
            val coveredKeys = overlaid.mapNotNull { it.key.takeIf { k -> k !in prot } }.toSet()
            assertTrue("coveredKeys MUST be empty for cross-owner raw row after 9s!", coveredKeys.isEmpty())
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = hubGen,
                sessions = overlaid,
                coveredKeys = coveredKeys,
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = { k ->
                    if (k in wsOnly) runtime.clearRetiredBeforeImagePicksForWsConvergenceLocked(k)
                    else runtime.clearRetiredBeforeImagePicksLocked(k)
                },
                expiredClearGuardKeys = expired,
            )
        }
        assertTrue("Cross-owner raw row at 9s MUST keep clearReconcilePending armed!", controller.state.value.assistantModels.clearReconcilePending)
        assertNotEquals(
            "Cross-owner raw row at 9s MUST NOT publish ModelPickClearConfirmed!",
            persona.spacepro.state.SpatialAssistantModelsNoticeKind.ModelPickClearConfirmed,
            controller.state.value.assistantModels.feedbackKind,
        )

        // 2. R60-P2-5: Mixed-owner WS replay: stamped A event followed by unstamped B event over raw snapshot fetched under B!
        val epochB2 = synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-b")
            discovery.ownerEstablishedSeqLocked(hubGen)
        }
        val startOrderSeq2 = synchronized(lock) { runtime.nextFullSessionsSnapshotStartSeqLocked() }
        val startEventSeq2 = synchronized(lock) { runtime.sessionsEventSeq }
        val startLocalSeqs2 = synchronized(lock) { runtime.snapshotLocalCommittedPickSeqsLocked() }
        // First WS event: stamped mgr-a (advances A watermark); Second WS event: unstamped under mgr-b (FINAL replayed row!).
        synchronized(lock) {
            runtime.recordSessionRowEventLocked(
                session = sessDef.copy(manager = "mgr-a", modelPick = null),
                observedDefaultManager = "mgr-b",
                observedDefaultEpoch = epochB2,
                defaultOwnershipInvalidated = false,
            )
            runtime.recordSessionRowEventLocked(
                session = sessDef.copy(manager = null, modelPick = null),
                observedDefaultManager = "mgr-b",
                observedDefaultEpoch = epochB2,
                defaultOwnershipInvalidated = false,
            )
        }
        val epochA3 = synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            discovery.ownerEstablishedSeqLocked(hubGen)
        }
        synchronized(lock) {
            val replayed = requireNotNull(runtime.replaySessionsSinceLocked(rawUnstampedFromB, startEventSeq2))
            val prot = HashSet<SessionKey>()
            val wsOnly = HashSet<SessionKey>()
            val retained = HashSet<SessionKey>()
            val expired = HashSet<SessionKey>()
            val overlaid = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = replayed,
                rawSnapshot = rawUnstampedFromB,
                startLocalPickSeqs = startLocalSeqs2,
                fullSnapshotStartSeq = startOrderSeq2,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = epochA3,
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 501L,
                expiredClearGuardKeysOut = expired,
                retainedClearGuardKeysOut = retained,
                wsOnlyConvergedClearKeysOut = wsOnly,
                rawFetchStartObservedDefaultManager = "mgr-b",
                rawFetchStartObservedDefaultEpoch = epochB2,
                rawFetchStartDefaultOwnershipInvalidated = false,
                fullSnapshotStartEventSeq = startEventSeq2,
            )
            assertTrue("Mixed-owner WS replay ending in B MUST be excluded via protectedBeforeImageKeysOut!", sessKey in prot)
            assertFalse("Mixed-owner WS replay ending in B MUST NOT enter wsOnlyConvergedClearKeysOut!", sessKey in wsOnly)
            assertTrue("Guard MUST remain retained on mixed-owner WS replay!", sessKey in retained)
            val coveredKeys = overlaid.mapNotNull { it.key.takeIf { k -> k !in prot } }.toSet()
            assertTrue("coveredKeys MUST be empty for mixed-owner WS replay!", coveredKeys.isEmpty())
            coordinator.onAuthoritativeSessionsSnapshotCommittedLocked(
                hubGen = hubGen,
                sessions = overlaid,
                coveredKeys = coveredKeys,
                isStaleRetiredPreClearPick = runtime::isPickStaleAgainstClearLocked,
                onClearConvergedLocked = { k ->
                    if (k in wsOnly) runtime.clearRetiredBeforeImagePicksForWsConvergenceLocked(k)
                    else runtime.clearRetiredBeforeImagePicksLocked(k)
                },
                expiredClearGuardKeys = expired,
            )
        }
        assertTrue("Mixed-owner WS replay MUST keep clearReconcilePending armed!", controller.state.value.assistantModels.clearReconcilePending)
        assertNotEquals(
            "Mixed-owner WS replay MUST NOT publish ModelPickClearConfirmed!",
            persona.spacepro.state.SpatialAssistantModelsNoticeKind.ModelPickClearConfirmed,
            controller.state.value.assistantModels.feedbackKind,
        )
    }

    @Test
    fun coordinator_round61ClearGuardRegressions() = runTest {
        // Covers R61-P2-4: Committed model-pick entries (actual successful clear reconciliation with retained
        // before-image protection) MUST still enforce cross-owner raw HTTP and mixed-owner WS replay protection
        // after A -> B -> A default-manager epoch rotation, excluding B's pick from authoritative coverage!
        val controller = persona.spacepro.state.SpatialAppController(scope = backgroundScope)
        val runtime = controller.runtimeForTest()
        val lock = runtime.hubStorageLock
        val discovery = controller.defaultManagerDiscoveryForTest()
        val coordinator = controller.assistantModelsCoordinatorForTest()
        var clockMs = 2_000L
        val hubGen = synchronized(lock) {
            runtime.lifecycleGen = 610L
            runtime.clockMsForTest = { clockMs }
            610L
        }
        val pickA = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "high")
        val pickB = ModelPick(launcher = "codex", model = "gpt-5.4", effort = "medium")
        val sessDef = Session(
            machineId = "mac",
            sessionId = "s-r61-committed",
            assistant = true,
            manager = null,
            modelPick = pickA,
        )
        val sessKey = sessDef.key
        controller.mutateStateForTest {
            it.copy(
                workspaceMode = WorkspaceMode.Live("https://hub.example.test", "hub-r61", persona.core.contracts.api.ConnectionState.Online),
                hubFeatures = setOf(
                    PersonaModelPanel.MODEL_PICK,
                    PersonaModelPanel.PICK_PIN,
                    PersonaModelPanel.SEGMENTS,
                    persona.core.contracts.api.AssistantReadinessFeature,
                ),
                machines = listOf(Machine(id = "mac", name = "Mac", online = true, manager = "mgr-a")),
                sessions = listOf(sessDef),
                selectedAssistantSessionKey = sessKey,
                assistantModels = persona.spacepro.state.SpatialAssistantModelsState(hubGeneration = hubGen),
            )
        }
        val chatSessionsRef = java.util.concurrent.atomic.AtomicReference<List<Session>>(listOf(sessDef))
        val onSessionsFetchHook = java.util.concurrent.atomic.AtomicReference<(() -> Unit)?>(null)
        val fakeChat = object : persona.core.contracts.api.ChatTransport {
            override suspend fun machines() = controller.state.value.machines
            override suspend fun sessions(): List<Session> {
                onSessionsFetchHook.getAndSet(null)?.invoke()
                return chatSessionsRef.get()
            }
            override suspend fun interactions() = emptyList<persona.core.contracts.Interaction>()
            override suspend fun items(session: SessionKey, query: persona.core.contracts.api.ItemsQuery) = persona.core.contracts.ItemsResponse()
            override suspend fun resolve(id: String, resolution: persona.core.contracts.Resolution) = Unit
            override suspend fun image(session: SessionKey, itemId: String) = ByteArray(0)
            override suspend fun fullItem(session: SessionKey, itemId: String) = throw UnsupportedOperationException()
        }
        val epochA1 = synchronized(lock) {
            runtime.activeChatTransport = fakeChat
            runtime.seedObservedSessionModelPickLocked(sessDef)
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            discovery.ownerEstablishedSeqLocked(hubGen)
        }
        val api = FakeModelsAssistantManagement()
        coordinator.assistantManagementOverride = api
        coordinator.defaultManagerIdOverride = { "mgr-a" }
        coordinator.activeNonRootSegmentOverride = { false }
        suspend fun awaitState(pred: () -> Boolean) {
            val deadline = System.nanoTime() + 3_000_000_000L
            while (!pred()) {
                advanceUntilIdle()
                if (pred()) break
                assertTrue("Timed out awaiting Round 61 clear-guard state", System.nanoTime() < deadline)
                kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.Default) { kotlinx.coroutines.delay(5L) }
            }
        }

        // Establish an ACTUAL committed clear entry with retained before-image protection:
        // 1. Clear pickA under ownerless mgr-a (epochA1), while raw HTTP still echoes stale pickA.
        // 2. Deliver a matching mgr-a WS clear event (modelPick = null) during clearModelPick's real
        //    `reconcileAuthoritativeSessionRow` call so it commits a `LocalCommittedModelPick` entry into
        //    `localCommittedPickByKey` while retaining `expectedSupersededPick` and `pendingClearGuardByKey`
        //    because raw HTTP itself was still stale!
        coordinator.refresh(expectedHubGen = hubGen)
        awaitState { controller.state.value.assistantModels.loaded && !controller.state.value.assistantModels.loading }
        chatSessionsRef.set(listOf(sessDef.copy(manager = null, modelPick = pickA)))
        onSessionsFetchHook.set {
            synchronized(lock) {
                runtime.recordSessionRowEventLocked(
                    session = sessDef.copy(manager = "mgr-a", modelPick = null),
                    observedDefaultManager = "mgr-a",
                    observedDefaultEpoch = epochA1,
                    defaultOwnershipInvalidated = false,
                )
            }
        }
        coordinator.clearModelPick(expectedHubGen = hubGen)
        awaitState { !controller.state.value.assistantModels.busy }
        assertTrue(
            "LocalCommittedModelPick MUST be populated in runtime before epoch rotation!",
            synchronized(lock) { runtime.localCommittedPickSeqLocked(sessKey) > 0L },
        )

        // Rotate ownership A -> B -> A so observedDefaultEpoch advances past epochA1!
        // Scenario 1: Raw HTTP row carrying B's pickB fetched under B, committed under A AFTER 9,000 ms (> TTL)!
        val epochB1 = synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-b")
            discovery.ownerEstablishedSeqLocked(hubGen)
        }
        val startOrderSeq1 = synchronized(lock) { runtime.nextFullSessionsSnapshotStartSeqLocked() }
        val startEventSeq1 = synchronized(lock) { runtime.sessionsEventSeq }
        val startLocalSeqs1 = synchronized(lock) { runtime.snapshotLocalCommittedPickSeqsLocked() }
        val epochA2 = synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            discovery.ownerEstablishedSeqLocked(hubGen)
        }
        val rawFromB = listOf(
            sessDef.copy(
                manager = null,
                modelPick = pickB,
                launcher = "codex",
                model = "gpt-5.4",
                effort = "medium",
            ),
        )
        synchronized(lock) {
            val replayed = requireNotNull(runtime.replaySessionsSinceLocked(rawFromB, startEventSeq1))
            val prot = HashSet<SessionKey>()
            val wsOnly = HashSet<SessionKey>()
            val retained = HashSet<SessionKey>()
            val expired = HashSet<SessionKey>()
            val overlaid = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = replayed,
                rawSnapshot = rawFromB,
                startLocalPickSeqs = startLocalSeqs1,
                fullSnapshotStartSeq = startOrderSeq1,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = epochA2,
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 9_000L,
                expiredClearGuardKeysOut = expired,
                retainedClearGuardKeysOut = retained,
                wsOnlyConvergedClearKeysOut = wsOnly,
                rawFetchStartObservedDefaultManager = "mgr-b",
                rawFetchStartObservedDefaultEpoch = epochB1,
                rawFetchStartDefaultOwnershipInvalidated = false,
                fullSnapshotStartEventSeq = startEventSeq1,
            )
            assertTrue("Committed entry after A->B->A MUST protect cross-owner raw row at +9s!", sessKey in prot)
            assertTrue("Committed entry after A->B->A MUST retain guard on cross-owner raw row at +9s!", sessKey in retained)
            assertNull("B's pick MUST NOT leak into overlaid A row!", overlaid.single().modelPick)
            assertNotEquals("B's launcher MUST NOT leak into protected A row!", "codex", overlaid.single().launcher)
            val coveredKeys = overlaid.mapNotNull { it.key.takeIf { k -> k !in prot } }.toSet()
            assertTrue("B's pick MUST NOT enter authoritative coveredKeys!", coveredKeys.isEmpty())
        }

        // Scenario 2: Mixed-owner WS replay containing stamped A followed by unstamped B (pickB) within TTL!
        val epochB2 = synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-b")
            discovery.ownerEstablishedSeqLocked(hubGen)
        }
        val startOrderSeq2 = synchronized(lock) { runtime.nextFullSessionsSnapshotStartSeqLocked() }
        val startEventSeq2 = synchronized(lock) { runtime.sessionsEventSeq }
        val startLocalSeqs2 = synchronized(lock) { runtime.snapshotLocalCommittedPickSeqsLocked() }
        synchronized(lock) {
            runtime.recordSessionRowEventLocked(
                session = sessDef.copy(manager = "mgr-a", modelPick = null),
                observedDefaultManager = "mgr-b",
                observedDefaultEpoch = epochB2,
                defaultOwnershipInvalidated = false,
            )
            runtime.recordSessionRowEventLocked(
                session = sessDef.copy(manager = null, modelPick = pickB),
                observedDefaultManager = "mgr-b",
                observedDefaultEpoch = epochB2,
                defaultOwnershipInvalidated = false,
            )
        }
        val epochA3 = synchronized(lock) {
            val s = discovery.nextSeqLocked()
            discovery.recordLocked(hubGen, s, "mgr-a")
            discovery.ownerEstablishedSeqLocked(hubGen)
        }
        synchronized(lock) {
            val replayed = requireNotNull(runtime.replaySessionsSinceLocked(rawFromB, startEventSeq2))
            val prot = HashSet<SessionKey>()
            val wsOnly = HashSet<SessionKey>()
            val retained = HashSet<SessionKey>()
            val expired = HashSet<SessionKey>()
            val overlaid = runtime.overlayUnreplayedLocalModelPicksLocked(
                replayed = replayed,
                rawSnapshot = rawFromB,
                startLocalPickSeqs = startLocalSeqs2,
                fullSnapshotStartSeq = startOrderSeq2,
                observedDefaultManager = "mgr-a",
                observedDefaultEpoch = epochA3,
                defaultOwnershipInvalidated = false,
                protectedBeforeImageKeysOut = prot,
                fullSnapshotStartMs = clockMs + 500L,
                expiredClearGuardKeysOut = expired,
                retainedClearGuardKeysOut = retained,
                wsOnlyConvergedClearKeysOut = wsOnly,
                rawFetchStartObservedDefaultManager = "mgr-b",
                rawFetchStartObservedDefaultEpoch = epochB2,
                rawFetchStartDefaultOwnershipInvalidated = false,
                fullSnapshotStartEventSeq = startEventSeq2,
            )
            assertTrue("Committed entry after A->B->A MUST protect mixed-owner WS replay ending in B!", sessKey in prot)
            assertTrue("Committed entry after A->B->A MUST retain guard on mixed-owner WS replay!", sessKey in retained)
            assertNull("B's pick from mixed-owner WS replay MUST NOT leak into overlaid A row!", overlaid.single().modelPick)
            val coveredKeys = overlaid.mapNotNull { it.key.takeIf { k -> k !in prot } }.toSet()
            assertTrue("Mixed-owner WS replay ending in B MUST NOT enter coveredKeys!", coveredKeys.isEmpty())
        }
    }

    private class FakeModelsAssistantManagement(
        private val root: FakeModelsAssistantManagement? = null,
        private val currentManager: String? = null,
    ) : AssistantManagement {
        private val store: FakeModelsAssistantManagement get() = root ?: this
        val boundManagers = mutableListOf<String?>()
        val deletedRoleManagers = mutableListOf<String?>()
        val setModelPickManagers = mutableListOf<String?>()
        val dismissReadinessManagers = mutableListOf<String?>()
        val launcherModelsCalls = mutableListOf<Pair<String, Boolean>>()
        val launcherModelsMachineIds = mutableListOf<String>()
        val lastRequestedMachineIds = mutableListOf<String>()
        var mainLauncherListCalls = 0
        var sideLauncherListCalls = 0
        var clearModelPickCalls = 0
        var setModelPickPinnedCalls = 0
        var restoreLastGoodCalls = 0
        var saveRoleCalls = 0
        var probeReadinessCalls = 0
        var switchStateCalls = 0
        val switchStateSessionKeys = mutableListOf<SessionKey>()
        var rolesUnavailable = false
        var nextRoleSaveConflict = false
        var failNextSwitchWith: Throwable? = null
        var failNextSetModelPickWith: Throwable? = null
        var failSwitchStateWith: Throwable? = null
        var failMainLauncherListWith: Throwable? = null
        var failModelRolesWith: Throwable? = null
        var failSaveRoleWith: Throwable? = null
        var failDeleteRoleWith: Throwable? = null
        var failReadinessWith: Throwable? = null
        var failDismissReadinessWith: Throwable? = null
        var failLastGoodWith: Throwable? = null
        var overrideLastGood: LastGoodSpec? = null
        var overridePinnedPick: ModelPick? = null
        var failRestoreLastGoodWith: Throwable? = null
        var failLauncherModelsWith: Throwable? = null
        var returnNullLauncherModels = false
        var switchStateSupervisionRequired = true
        val failLaunchersForMachine = mutableMapOf<String, Throwable>()
        var geminiSupervisionPolicy = true
        var onlyClaudeLauncher = false
        var emptyLaunchers = false
        var failLauncherModelsFor: String? = null
        var mainLauncherListGate: CompletableDeferred<Unit>? = null
        var mainLauncherListGateEntered: Boolean = false
        var saveRoleGate: CompletableDeferred<ModelRoleSave>? = null
        var deleteRoleGate: CompletableDeferred<ModelRoleSave>? = null
        var rolesGate: CompletableDeferred<ModelRolesView>? = null
        var readinessGate: CompletableDeferred<AssistantReadiness>? = null
        var dismissReadinessGate: CompletableDeferred<Unit>? = null
        var restoreLastGoodGate: CompletableDeferred<LastGoodRestore?>? = null
        var switchStateGate: CompletableDeferred<ConversationSwitchState>? = null
        var submitSwitchGate: CompletableDeferred<Unit>? = null
        var setModelPickGate: CompletableDeferred<Unit>? = null
        var clearModelPickGate: CompletableDeferred<Unit>? = null
        var nonCancellableSectionGates: Boolean = false
        val submittedSwitchOpIds = mutableListOf<String>()
        val deferredLauncherModels = mutableMapOf<String, CompletableDeferred<LauncherModels?>>()
        var rolesView = ModelRolesView(
            revision = 4L,
            defaultRole = "write",
            effectiveDefaultRole = "write",
            roles = mapOf(
                SUPERVISE_ROLE to ModelRole(builtIn = true, inherit = true, roleKind = "system"),
                "write" to ModelRole(tier = ModelProfileTier(launcher = "claude", model = "claude-opus-4-6"), roleKind = "worker"),
            ),
        )

        override fun forManager(manager: String?): AssistantManagement {
            store.boundManagers += manager
            return FakeModelsAssistantManagement(root = store, currentManager = manager)
        }

        override suspend fun warm() = Unit
        override suspend fun endConversation(session: SessionKey) = Unit
        override suspend fun tasks() = emptyList<persona.core.contracts.api.ScheduledTask>()
        override suspend fun saveTask(task: persona.core.contracts.api.ScheduledTask) = task
        override suspend fun deleteTask(id: String) = Unit
        override suspend fun runTask(id: String) = SessionKey("m", "s")
        override suspend fun freshTask(id: String) = persona.core.contracts.api.ScheduledTask(id = id)
        override suspend fun runs() = emptyList<persona.core.contracts.api.Run>()
        override suspend fun notes() = persona.core.contracts.api.AssistantNotes()
        override suspend fun setNotes(text: String) = Unit
        override suspend fun memory() = emptyList<persona.core.contracts.api.MemoryFile>()
        override suspend fun saveMemory(name: String, content: String) = Unit
        override suspend fun deleteMemory(name: String) = Unit

        override suspend fun mainAssistantLauncherList(machineId: String, refresh: Boolean): AssistantLaunchers {
            store.mainLauncherListCalls++
            store.lastRequestedMachineIds += machineId
            store.mainLauncherListGate?.let { gate ->
                store.mainLauncherListGateEntered = true
                store.mainLauncherListGate = null
                gate.await()
            }
            store.failLaunchersForMachine[machineId]?.let { throw it }
            store.failMainLauncherListWith?.let { throw it }
            return sampleLaunchers()
        }

        override suspend fun assistantLauncherList(machineId: String, refresh: Boolean): AssistantLaunchers {
            store.sideLauncherListCalls++
            store.lastRequestedMachineIds += machineId
            store.failLaunchersForMachine[machineId]?.let { throw it }
            store.failMainLauncherListWith?.let { throw it }
            return sampleLaunchers()
        }

        override suspend fun launcherModels(machineId: String, launcher: String, refresh: Boolean): LauncherModels? {
            store.launcherModelsCalls += launcher to refresh
            store.launcherModelsMachineIds += machineId
            store.lastRequestedMachineIds += machineId
            store.failLauncherModelsWith?.let { throw it }
            if (store.failLauncherModelsFor == launcher) {
                throw HubFailure(HubError.Timeout, "models lookup failed", retryable = true)
            }
            store.deferredLauncherModels.remove(launcher)?.let { gate ->
                return if (store.nonCancellableSectionGates) {
                    kotlinx.coroutines.withContext(kotlinx.coroutines.NonCancellable) { gate.await() }
                } else {
                    gate.await()
                }
            }
            if (store.returnNullLauncherModels) return null
            return LauncherModels(
                agent = launcher,
                models = listOf(AgentModel(id = if (launcher == "codex") "gpt-5.4" else "claude-opus-4-6", isDefault = true)),
            )
        }

        override suspend fun setModelPick(session: SessionKey, pick: ModelPick): ModelPick {
            store.setModelPickManagers += currentManager
            store.setModelPickGate?.let { gate ->
                store.setModelPickGate = null
                gate.await()
            }
            store.failNextSetModelPickWith?.let { err ->
                store.failNextSetModelPickWith = null
                throw err
            }
            return pick
        }

        override suspend fun setModelPickPinned(session: SessionKey, pinned: Boolean): ModelPick {
            store.setModelPickPinnedCalls++
            return store.overridePinnedPick ?: ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium", pinned = pinned)
        }

        override suspend fun clearModelPick(session: SessionKey) {
            store.clearModelPickCalls++
            store.clearModelPickGate?.let { gate ->
                store.clearModelPickGate = null
                gate.await()
            }
        }

        override suspend fun lastGoodModel(session: SessionKey): LastGoodSpec {
            store.failLastGoodWith?.let { throw it }
            store.overrideLastGood?.let { return it }
            return LastGoodSpec(
                spec = ExecutionSpec(runtime = "claude", channel = "default", model = "claude-sonnet-4-6", effort = "medium"),
                launcher = "claude",
                machine = session.machineId,
                at = "2026-12-20T22:00:00Z",
            )
        }

        override suspend fun restoreLastGoodModel(session: SessionKey): LastGoodRestore? {
            store.restoreLastGoodCalls++
            store.failRestoreLastGoodWith?.let { throw it }
            store.restoreLastGoodGate?.let { gate ->
                store.restoreLastGoodGate = null
                return gate.await()
            }
            return LastGoodRestore(
                ok = true,
                modelPick = ModelPick(launcher = "claude", model = "claude-sonnet-4-6", effort = "medium"),
                lastGood = lastGoodModel(session),
            )
        }

        override suspend fun conversationSwitchState(session: SessionKey): ConversationSwitchState {
            store.switchStateCalls++
            store.switchStateSessionKeys += session
            store.failSwitchStateWith?.let { throw it }
            store.switchStateGate?.let { gate ->
                store.switchStateGate = null
                return gate.await()
            }
            return ConversationSwitchState(enabled = true, epoch = 3L, supervisionRequired = store.switchStateSupervisionRequired)
        }

        override suspend fun submitConversationSwitch(session: SessionKey, request: ConversationSwitchRequest) {
            store.submittedSwitchOpIds += request.operationId
            store.submitSwitchGate?.let { gate ->
                store.submitSwitchGate = null
                gate.await()
            }
            store.failNextSwitchWith?.let { err ->
                store.failNextSwitchWith = null
                throw err
            }
        }

        override suspend fun modelRoles(): ModelRolesView {
            store.rolesGate?.let { gate ->
                store.rolesGate = null
                return if (store.nonCancellableSectionGates) {
                    kotlinx.coroutines.withContext(kotlinx.coroutines.NonCancellable) { gate.await() }
                } else {
                    gate.await()
                }
            }
            store.failModelRolesWith?.let { throw it }
            if (store.rolesUnavailable) throw ModelRolesUnavailable()
            return store.rolesView
        }

        override suspend fun saveModelRole(id: String, input: ModelRoleSaveInput): ModelRoleSave {
            store.saveRoleCalls++
            store.saveRoleGate?.let { gate ->
                store.saveRoleGate = null
                return gate.await()
            }
            store.failSaveRoleWith?.let { throw it }
            if (store.nextRoleSaveConflict) {
                store.nextRoleSaveConflict = false
                store.rolesView = store.rolesView.copy(revision = store.rolesView.revision + 1L)
                return ModelRoleSave.Conflict
            }
            val nextRoles = store.rolesView.roles + (id to ModelRole(tier = input.tier, roleKind = if (id == SUPERVISE_ROLE) "system" else "worker"))
            store.rolesView = store.rolesView.copy(revision = store.rolesView.revision + 1L, roles = nextRoles)
            return ModelRoleSave.Saved(store.rolesView)
        }

        override suspend fun deleteModelRole(id: String, revision: Long): ModelRoleSave {
            store.deletedRoleManagers += currentManager
            store.deleteRoleGate?.let { gate ->
                store.deleteRoleGate = null
                return gate.await()
            }
            store.failDeleteRoleWith?.let { throw it }
            store.rolesView = store.rolesView.copy(revision = store.rolesView.revision + 1L, roles = store.rolesView.roles - id)
            return ModelRoleSave.Saved(store.rolesView)
        }

        override suspend fun readiness(probe: Boolean): AssistantReadiness {
            if (probe) store.probeReadinessCalls++
            store.readinessGate?.let { gate ->
                store.readinessGate = null
                return if (store.nonCancellableSectionGates) {
                    kotlinx.coroutines.withContext(kotlinx.coroutines.NonCancellable) { gate.await() }
                } else {
                    gate.await()
                }
            }
            store.failReadinessWith?.let { throw it }
            return AssistantReadiness(
                mode = AssistantReadiness.FULL,
                ready = true,
                launcher = "claude",
                probe = if (probe) ReadinessProbe(ok = true, agent = "claude", model = "claude-opus-4-6", millis = 410L) else null,
            )
        }

        override suspend fun dismissReadiness(dismissed: Boolean) {
            store.dismissReadinessManagers += currentManager
            store.dismissReadinessGate?.let { gate ->
                store.dismissReadinessGate = null
                gate.await()
            }
            store.failDismissReadinessWith?.let { throw it }
        }

        private fun sampleLaunchers() = AssistantLaunchers(
            launchers = if (store.emptyLaunchers) {
                emptyList()
            } else if (store.onlyClaudeLauncher) {
                listOf(
                    AgentLauncher(name = "claude", agentType = "claude", assistant = true, supervisionPolicy = true, source = "path"),
                )
            } else {
                listOf(
                    AgentLauncher(name = "claude", agentType = "claude", assistant = true, supervisionPolicy = true, source = "path"),
                    AgentLauncher(name = "codex", agentType = "codex", assistant = true, supervisionPolicy = true, source = "path"),
                    AgentLauncher(name = "gemini", agentType = "gemini", assistant = true, supervisionPolicy = store.geminiSupervisionPolicy, source = "custom"),
                )
            },
            default = LauncherDefault(provider = "claude", model = "claude-opus-4-6", effort = "high"),
        )
    }
}
