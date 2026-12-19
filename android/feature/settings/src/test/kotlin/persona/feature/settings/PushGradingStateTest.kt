package persona.feature.settings

import java.time.Clock
import java.time.Instant
import java.time.ZoneId
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.yield
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.PushIntercept
import persona.core.contracts.PushInterceptsResponse
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.AttentionMode
import persona.core.contracts.api.AttentionState
import persona.core.contracts.api.AttentionStatusResponse
import persona.core.contracts.api.AttentionUpdateRequest
import persona.core.contracts.api.PushGradingApi
import persona.core.contracts.api.TodosV2AutoSeen
import persona.core.contracts.api.UrgentCallRingStatus
import persona.core.contracts.api.WorkspaceAttentionPrefsResponse

class PushGradingStateTest {
    private val clock = Clock.fixed(Instant.parse("2026-12-04T04:00:00Z"), ZoneId.of("Asia/Shanghai"))

    private class FakePushGradingApi : PushGradingApi {
        var enabledResult: Boolean? = false
        var failToggle = false
        var switchReadGate: CompletableDeferred<Boolean?>? = null
        var interceptsResult: PushInterceptsResponse? = PushInterceptsResponse(emptyList())
        var failIntercepts = false
        var todoIds: Set<String> = emptySet()
        var attentionResult: AttentionStatusResponse? = AttentionStatusResponse(
            attention = AttentionState(mode = AttentionMode.NORMAL),
            canWrite = true,
            maxMinutes = 240,
        )
        var lastAttentionManager: String? = "UNSET"
        var lastAttentionRequest: AttentionUpdateRequest? = null
        var urgentResult: UrgentCallRingStatus? = UrgentCallRingStatus(ringComputers = true, canWrite = true)
        var failUrgent = false
        var workspacePrefsResult: WorkspaceAttentionPrefsResponse? = null
        var workspacePrefsGate: CompletableDeferred<WorkspaceAttentionPrefsResponse?>? = null
        var workspaceSaveResult: WorkspaceAttentionPrefsResponse? = null
        var lastWorkspaceManager: String? = "UNSET"

        override suspend fun pushGradingEnabled(): Boolean? = switchReadGate?.await() ?: enabledResult

        override suspend fun setPushGradingEnabled(enabled: Boolean): Boolean {
            if (failToggle) error("save failed")
            enabledResult = enabled
            return enabled
        }

        override suspend fun heldPushes(): PushInterceptsResponse? {
            if (failIntercepts) error("network down")
            return interceptsResult
        }

        override fun knownTodoIds(): Set<String> = todoIds

        override suspend fun attentionMode(manager: String?): AttentionStatusResponse? {
            lastAttentionManager = manager
            return attentionResult
        }

        override suspend fun setAttentionMode(request: AttentionUpdateRequest, manager: String?): AttentionStatusResponse {
            lastAttentionManager = manager
            lastAttentionRequest = request
            val next = AttentionStatusResponse(
                attention = AttentionState(
                    mode = request.mode,
                    until = if (request.mode == AttentionMode.NORMAL) null else "2026-12-04T06:00:00Z",
                    setBy = "user",
                ),
                canWrite = true,
                maxMinutes = attentionResult?.maxMinutes ?: 240,
            )
            attentionResult = next
            return next
        }

        override suspend fun urgentCallRing(manager: String?): UrgentCallRingStatus? = urgentResult

        override suspend fun setUrgentCallRingComputers(
            current: UrgentCallRingStatus,
            ringComputers: Boolean,
            manager: String?,
        ): UrgentCallRingStatus {
            if (failUrgent) error("refused")
            val next = current.copy(ringComputers = ringComputers)
            urgentResult = next
            return next
        }

        override suspend fun workspaceAttentionPrefs(manager: String?): WorkspaceAttentionPrefsResponse? {
            lastWorkspaceManager = manager
            return workspacePrefsGate?.await() ?: workspacePrefsResult
        }

        override suspend fun saveWorkspaceDigestWindow(minutes: Int, manager: String?): WorkspaceAttentionPrefsResponse? {
            lastWorkspaceManager = manager
            return workspaceSaveResult
        }
    }

    @Test fun switchHandlesReadyRollbackUnsupportedAndDropsStaleRead() = runTest {
        val api = FakePushGradingApi()
        val controller = PushGradingSettingsController(api, clock = clock)

        controller.loadSwitch()
        assertEquals(PushGradingSwitchState.Ready(false), controller.state.value.switchState)
        assertFalse(controller.state.value.showHeldEntry)

        controller.toggleSwitch(true)
        assertEquals(PushGradingSwitchState.Ready(true), controller.state.value.switchState)
        assertTrue(controller.state.value.showHeldEntry)

        // Roll back on failure and expose error message.
        api.failToggle = true
        controller.toggleSwitch(false)
        assertEquals(PushGradingSwitchState.Ready(true), controller.state.value.switchState)
        assertNotNull(controller.state.value.switchError)

        // Older hub 404/405 degrades to Unsupported without writing.
        api.failToggle = false
        api.enabledResult = null
        controller.loadSwitch()
        assertEquals(PushGradingSwitchState.Unsupported, controller.state.value.switchState)

        // A stale in-flight read must not overwrite a newer toggle.
        api.enabledResult = false
        controller.loadSwitch()
        val gate = CompletableDeferred<Boolean?>()
        api.switchReadGate = gate
        val staleRead = launch { controller.loadSwitch() }
        yield()
        api.switchReadGate = null
        controller.loadSwitch()
        controller.toggleSwitch(true)
        assertTrue(gate.complete(false))
        staleRead.join()
        assertEquals(PushGradingSwitchState.Ready(true), controller.state.value.switchState)
    }

    @Test fun attentionModeClampsDurationUsesChoiceManagerAndRevealsHeldEntry() = runTest {
        val api = FakePushGradingApi()
        val controller = PushGradingSettingsController(api, clock = clock)
        controller.loadSwitch()
        assertFalse(controller.state.value.showHeldEntry)

        controller.loadAttention(requestManager = "mgr_2")
        assertEquals("mgr_2", api.lastAttentionManager)

        controller.setAttentionMode(AttentionMode.IMMERSIVE, minutes = 999, requestManager = "mgr_2")
        assertEquals(240, api.lastAttentionRequest?.minutes)
        assertEquals("mgr_2", api.lastAttentionManager)
        assertTrue(controller.state.value.attentionActive)
        // Active attention mode reveals held pushes entry even when push grading switch is off.
        assertTrue(controller.state.value.showHeldEntry)

        controller.setAttentionMode(AttentionMode.NORMAL, minutes = 60, requestManager = null)
        assertNull(api.lastAttentionRequest?.minutes)
        assertNull(api.lastAttentionManager)
        assertFalse(controller.state.value.attentionActive)
    }

    @Test fun heldPushesLoadsGroupsTracksKnownTodosAndHandlesFailureOr404() = runTest {
        val api = FakePushGradingApi().apply {
            todoIds = setOf("todo_42")
            interceptsResult = PushInterceptsResponse(
                listOf(
                    PushIntercept("2026-12-04T11:30:00+08:00", "P1", "attn_fragment_batch", title = "Needs review", also = listOf("Folded"), todoId = "todo_42"),
                    PushIntercept("2026-12-04T11:35:00+08:00", "P2", "ln_p2_silent", title = "Quiet item"),
                ),
            )
        }
        val controller = PushGradingSettingsController(api, clock = clock)
        controller.loadHeldPushes()
        assertEquals(1, controller.state.value.heldPushes.groups.p1.size)
        assertEquals(1, controller.state.value.heldPushes.groups.p2.size)
        assertEquals(setOf("todo_42"), controller.state.value.heldPushes.knownTodoIds)
        assertFalse(controller.state.value.heldPushes.failed)

        // Network failure keeps prior rows while flagging failed=true.
        api.failIntercepts = true
        controller.loadHeldPushes()
        assertTrue(controller.state.value.heldPushes.failed)
        assertEquals(2, controller.state.value.heldPushes.groups.total)

        // Older hub 404/405 clears to unsupported.
        api.failIntercepts = false
        api.interceptsResult = null
        controller.loadHeldPushes()
        assertTrue(controller.state.value.heldPushes.unsupported)
        assertEquals(0, controller.state.value.heldPushes.groups.total)
    }

    @Test fun todosV2AttentionPrefsValidatesQuietHoursAndFallsBackWhenWorkspaceUnavailable() = runTest {
        val updates = mutableListOf<AssistantConfigUpdate>()
        var current = AssistantConfig(
            manager = "mgr_2",
            todosV2AutoSeen = TodosV2AutoSeen.ALL_AUTONOMOUS,
            todosV2PendingReviewSlaHours = 24,
            todosV2CanWaitSlaHours = 48,
            todosV2FoldChildren = true,
            todosV2QuietHours = "",
            todosV2DigestWindowMinutes = 0,
        )
        val assistantApi = object : LabsAssistantApi {
            override suspend fun config(): AssistantConfig = current
            override suspend fun updateConfig(update: AssistantConfigUpdate): AssistantConfig {
                updates += update
                current = current.copy(
                    todosV2AutoSeen = update.todosV2AutoSeen ?: current.todosV2AutoSeen,
                    todosV2PendingReviewSlaHours = update.todosV2PendingReviewSlaHours ?: current.todosV2PendingReviewSlaHours,
                    todosV2CanWaitSlaHours = update.todosV2CanWaitSlaHours ?: current.todosV2CanWaitSlaHours,
                    todosV2FoldChildren = update.todosV2FoldChildren ?: current.todosV2FoldChildren,
                    todosV2QuietHours = update.todosV2QuietHours ?: current.todosV2QuietHours,
                    todosV2DigestWindowMinutes = update.todosV2DigestWindowMinutes ?: current.todosV2DigestWindowMinutes,
                )
                return current
            }
        }
        val pushApi = FakePushGradingApi().apply {
            workspacePrefsResult = WorkspaceAttentionPrefsResponse("mgr_2", digestWindowMinutes = 30)
            workspaceSaveResult = WorkspaceAttentionPrefsResponse("mgr_2", digestWindowMinutes = 60)
        }
        val controller = TodosV2AttentionPrefsController(
            shownManagerId = "mgr_2",
            requestManager = "mgr_2",
            assistantApi = assistantApi,
            pushGradingApi = pushApi,
            initialConfig = current,
        )

        controller.load(current)
        assertEquals(30, controller.state.value.prefs.digestWindowMinutes)
        assertEquals("mgr_2", pushApi.lastWorkspaceManager)

        // Identical start/end fails validation locally without calling network.
        controller.saveQuietHours("22:00", "22:00")
        assertTrue(controller.state.value.quietValidationError)
        assertTrue(updates.isEmpty())

        // Valid overnight quiet hours saves cleanly.
        controller.saveQuietHours("23:00", "07:00")
        assertFalse(controller.state.value.quietValidationError)
        assertEquals("23:00-07:00", controller.state.value.prefs.quietHours)
        assertEquals(AssistantConfigUpdate(todosV2QuietHours = "23:00-07:00"), updates.last())

        // Digest window saves through workspace route when available.
        controller.saveDigestWindow(60)
        assertEquals(60, controller.state.value.prefs.digestWindowMinutes)
        assertEquals(1, updates.size)

        // When workspace route returns null (404), falls back cleanly to PUT /api/v1/assistant.
        pushApi.workspaceSaveResult = null
        controller.saveDigestWindow(120)
        assertEquals(120, controller.state.value.prefs.digestWindowMinutes)
        assertEquals(AssistantConfigUpdate(todosV2DigestWindowMinutes = 120), updates.last())

        controller.saveAutoSeen(TodosV2AutoSeen.SUBTASKS)
        controller.savePendingReviewSla(12)
        controller.saveCanWaitSla(72)
        controller.saveFoldChildren(false)
        assertEquals(TodosV2AutoSeen.SUBTASKS, controller.state.value.prefs.autoSeen)
        assertEquals(12, controller.state.value.prefs.pendingReviewSlaHours)
        assertEquals(72, controller.state.value.prefs.canWaitSlaHours)
        assertFalse(controller.state.value.prefs.foldChildren)
    }

    @Test fun todosV2AttentionPrefsLoadWithNullHintFetchesFullSavedConfig() = runTest {
        var configCalls = 0
        val saved = AssistantConfig(
            manager = "assistant",
            todosV2AutoSeen = TodosV2AutoSeen.OFF,
            todosV2PendingReviewSlaHours = 12,
            todosV2CanWaitSlaHours = 72,
            todosV2FoldChildren = false,
            todosV2QuietHours = "23:00-07:00",
            todosV2DigestWindowMinutes = 30,
        )
        val assistantApi = object : LabsAssistantApi {
            override suspend fun config(): AssistantConfig {
                configCalls++
                return saved
            }
            override suspend fun updateConfig(update: AssistantConfigUpdate): AssistantConfig = saved
        }
        val controller = TodosV2AttentionPrefsController(
            shownManagerId = "assistant",
            requestManager = null,
            assistantApi = assistantApi,
            pushGradingApi = null,
            initialConfig = null,
        )

        assertFalse(controller.state.value.loaded)
        assertTrue(controller.state.value.loading)

        controller.load(configHint = null)

        assertEquals(1, configCalls)
        val ui = controller.state.value
        assertTrue(ui.loaded)
        assertFalse(ui.loading)
        assertNull(ui.loadError)
        assertEquals(TodosV2AutoSeen.OFF, ui.prefs.autoSeen)
        assertEquals(12, ui.prefs.pendingReviewSlaHours)
        assertEquals(72, ui.prefs.canWaitSlaHours)
        assertFalse(ui.prefs.foldChildren)
        assertEquals("23:00-07:00", ui.prefs.quietHours)
        assertEquals(30, ui.prefs.digestWindowMinutes)
    }

    @Test fun todosV2AttentionPrefsLoadFailureSurfacesErrorWithoutSilentDefaultFallback() = runTest {
        var failWith: Throwable? = RuntimeException("hub timeout")
        var writeCalls = 0
        val saved = AssistantConfig(
            manager = "assistant",
            todosV2AutoSeen = TodosV2AutoSeen.SUBTASKS,
            todosV2PendingReviewSlaHours = 48,
            todosV2CanWaitSlaHours = 0,
            todosV2FoldChildren = false,
            todosV2QuietHours = "22:30-06:30",
            todosV2DigestWindowMinutes = 60,
        )
        val assistantApi = object : LabsAssistantApi {
            override suspend fun config(): AssistantConfig {
                failWith?.let { throw it }
                return saved
            }
            override suspend fun updateConfig(update: AssistantConfigUpdate): AssistantConfig {
                writeCalls++
                return saved
            }
        }
        val controller = TodosV2AttentionPrefsController(
            shownManagerId = "assistant",
            requestManager = null,
            assistantApi = assistantApi,
            pushGradingApi = null,
            initialConfig = null,
        )

        controller.load(configHint = null)
        val failed = controller.state.value
        assertFalse(failed.loaded)
        assertFalse(failed.loading)
        assertEquals(SettingsUiText.Raw("hub timeout"), failed.loadError)

        // Writes are blocked while authoritative config has not been loaded.
        controller.saveAutoSeen(TodosV2AutoSeen.OFF)
        controller.saveDigestWindow(30)
        assertEquals(0, writeCalls)

        // CancellationException is propagated rather than swallowed.
        failWith = CancellationException("cancelled")
        var cancelledCaught = false
        try {
            controller.load(configHint = null)
        } catch (_: CancellationException) {
            cancelledCaught = true
        }
        assertTrue(cancelledCaught)

        // Retry after recovery loads the real saved configuration cleanly.
        failWith = null
        controller.load(configHint = null)
        val recovered = controller.state.value
        assertTrue(recovered.loaded)
        assertFalse(recovered.loading)
        assertNull(recovered.loadError)
        assertEquals(TodosV2AutoSeen.SUBTASKS, recovered.prefs.autoSeen)
        assertEquals(48, recovered.prefs.pendingReviewSlaHours)
        assertEquals(0, recovered.prefs.canWaitSlaHours)
        assertFalse(recovered.prefs.foldChildren)
        assertEquals("22:30-06:30", recovered.prefs.quietHours)
        assertEquals(60, recovered.prefs.digestWindowMinutes)
    }

    @Test fun todosV2AttentionPrefsInFlightLoadPreservesNewerSyncConfig() = runTest {
        val gate = CompletableDeferred<WorkspaceAttentionPrefsResponse?>()
        val pushApi = FakePushGradingApi().apply { workspacePrefsGate = gate }
        val older = AssistantConfig(
            manager = "assistant",
            todosV2AutoSeen = TodosV2AutoSeen.ALL_AUTONOMOUS,
            todosV2PendingReviewSlaHours = 24,
        )
        val newer = AssistantConfig(
            manager = "assistant",
            todosV2AutoSeen = TodosV2AutoSeen.OFF,
            todosV2PendingReviewSlaHours = 12,
            todosV2CanWaitSlaHours = 72,
            todosV2FoldChildren = false,
            todosV2QuietHours = "23:00-07:00",
        )
        val controller = TodosV2AttentionPrefsController(
            shownManagerId = "assistant",
            requestManager = null,
            assistantApi = null,
            pushGradingApi = pushApi,
            initialConfig = older,
        )

        val loadJob = launch { controller.load(configHint = older) }
        yield()
        controller.syncConfig(newer)
        gate.complete(WorkspaceAttentionPrefsResponse("assistant", digestWindowMinutes = 60))
        loadJob.join()

        val ui = controller.state.value
        assertTrue(ui.loaded)
        assertEquals(TodosV2AutoSeen.OFF, ui.prefs.autoSeen)
        assertEquals(12, ui.prefs.pendingReviewSlaHours)
        assertEquals(72, ui.prefs.canWaitSlaHours)
        assertFalse(ui.prefs.foldChildren)
        assertEquals("23:00-07:00", ui.prefs.quietHours)
        assertEquals(60, ui.prefs.digestWindowMinutes)
    }
}
