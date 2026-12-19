package persona.feature.agents

import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AgentOperationPreferences
import persona.core.contracts.api.AgentOperations
import persona.core.contracts.api.SPACE_CLOSE_MAX_AGENTS
import persona.core.contracts.api.SpaceCloseAgent
import persona.core.contracts.api.SpaceCloseErrorKind
import persona.core.contracts.api.SpaceCloseException
import persona.core.contracts.api.SpaceClosePreview
import persona.core.contracts.api.SpaceClosePreviewRequest
import persona.core.contracts.api.SpaceCloseResult
import persona.core.contracts.api.SpaceCloseUndoResult
import persona.core.contracts.api.SpaceCloseWorkspace
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.UiText
import persona.core.domain.sort.AgentSession
import persona.core.domain.sort.AgentSpace

@OptIn(ExperimentalCoroutinesApi::class)
class CloseSpaceStateTest {
    private class FakeSpaceCloseOps : AgentOperations {
        override val scope = "test/scope"
        var fullAccess = true
        var previewHandler: suspend (String, SpaceClosePreviewRequest) -> SpaceClosePreview = { _, _ ->
            SpaceClosePreview(ready = true, token = "tok-1")
        }
        var confirmHandler: suspend (String, String) -> SpaceCloseResult = { _, _ ->
            SpaceCloseResult(undoToken = "undo-1")
        }
        var undoHandler: suspend (String, String) -> SpaceCloseUndoResult = { _, _ ->
            SpaceCloseUndoResult(restored = listOf("s1"))
        }
        val previewRequests = mutableListOf<Pair<String, SpaceClosePreviewRequest>>()
        val confirmTokens = mutableListOf<String>()
        val undoTokens = mutableListOf<String>()

        override suspend fun pins() = AgentOperationPreferences()
        override suspend fun mutes() = AgentOperationPreferences()
        override suspend fun savePins(value: AgentOperationPreferences) {}
        override suspend fun saveMutes(value: AgentOperationPreferences) {}
        override suspend fun renameSession(key: SessionKey, title: String?, tabName: String?) {}
        override suspend fun renameSpace(machineId: String, workspaceId: String, name: String) {}
        override suspend fun closeSession(key: SessionKey) {}
        override suspend fun fullDeviceAccess(machineId: String) = fullAccess
        override suspend fun previewSpaceClose(machineId: String, request: SpaceClosePreviewRequest): SpaceClosePreview {
            previewRequests += machineId to request
            return previewHandler(machineId, request)
        }
        override suspend fun confirmSpaceClose(machineId: String, token: String): SpaceCloseResult {
            confirmTokens += token
            return confirmHandler(machineId, token)
        }
        override suspend fun undoSpaceClose(machineId: String, undoToken: String): SpaceCloseUndoResult {
            undoTokens += undoToken
            return undoHandler(machineId, undoToken)
        }
    }

    private fun session(
        id: String,
        machine: String = "mac",
        status: String = "idle",
        workspaceId: String? = "ws-1",
        spaceId: String? = "ws-1",
        spaceKind: String? = "herdr",
        archived: Boolean = false,
        assistant: Boolean = false,
    ) = Session(
        machineId = machine,
        sessionId = id,
        title = "Agent $id",
        cwd = "/code/app",
        status = status,
        workspaceId = workspaceId,
        spaceId = spaceId,
        spaceName = "app",
        spaceKind = spaceKind,
        archived = archived,
        assistant = assistant,
    )

    @Test fun targetIncludesEveryLiveAgentInWorkspaceIncludingPinnedOutsiders() {
        val visible = session("s1", spaceKind = "agy")
        val pinnedLive = session("s2", spaceKind = "herdr", status = "working")
        val offlineOutsider = session("s3", status = "offline")
        val archivedOutsider = session("s4", archived = true)
        val assistantSession = session("s5", assistant = true)
        val otherMachine = session("s6", machine = "linux")

        val space = AgentSpace("mac/ws-1", "app", listOf(AgentSession(visible)))
        val target = buildCloseSpaceTarget(
            space = space,
            allSessions = listOf(visible, pinnedLive, offlineOutsider, archivedOutsider, assistantSession, otherMachine),
        )
        assertNotNull(target)
        assertEquals("mac", target!!.machineId)
        assertEquals(listOf("s1", "s2"), target.sessions)
        assertEquals("ws-1", target.workspaceId)
        assertEquals("herdr", target.kind)
    }

    @Test fun looseFolderOmitsWorkspaceAndKind() {
        val loose = session("s1", workspaceId = null, spaceId = null, spaceKind = null)
        val space = AgentSpace("mac/-/code/app", "app", listOf(AgentSession(loose)), looseFolder = "/code/app")
        val target = buildCloseSpaceTarget(space, listOf(loose))
        assertNotNull(target)
        assertEquals(listOf("s1"), target!!.sessions)
        assertNull(target.workspaceId)
        assertNull(target.kind)
    }

    @Test fun rebuildTargetPicksUpNewlyJoinedLiveAgentsAfterSpaceChanged() {
        val initial = CloseSpaceTarget("mac", "app", listOf("s1"), workspaceId = "ws-1", kind = "herdr")
        val fresh = listOf(session("s1"), session("s2", status = "idle"))
        val rebuilt = rebuildCloseSpaceTarget(initial, fresh)
        assertEquals(listOf("s1", "s2"), rebuilt.sessions)
    }

    @Test fun confirmSuccessRecordsUndoOffersToastAndRefreshes() = runTest {
        val ops = FakeSpaceCloseOps()
        val now = 1_000_000L
        val registry = CloseSpaceRegistry(this, nowMillis = { now })
        ops.previewHandler = { _, _ ->
            SpaceClosePreview(
                ready = true,
                token = "tok-1",
                agents = listOf(SpaceCloseAgent("s1", "Main", "close")),
                workspace = SpaceCloseWorkspace("ws-1", "herdr", "close", dirty = 2),
            )
        }
        ops.confirmHandler = { _, _ ->
            SpaceCloseResult(
                agents = listOf(SpaceCloseAgent("s1", "Main", "closed", archived = true)),
                workspace = SpaceCloseWorkspace("ws-1", "herdr", "closed"),
                undoToken = "undo-1",
            )
        }
        var refreshed = 0
        var closed = 0
        val offered = mutableListOf<PendingSpaceCloseUndo>()
        val controller = CloseSpaceController(
            initialTarget = CloseSpaceTarget("mac", "app", listOf("s1"), "ws-1", "herdr"),
            api = ops,
            registry = registry,
            scope = this,
            readSessions = { emptyList() },
            onRefresh = { refreshed++ },
            onOfferUndo = { offered += it },
            onNotify = { _, _ -> },
            onClosed = { closed++ },
            nowMillis = { now },
        )

        controller.loadPreview()
        runCurrent()
        assertTrue(controller.phase.value is CloseSpacePhase.Preview)

        controller.confirm()
        runCurrent()
        assertEquals(listOf("tok-1"), ops.confirmTokens)
        assertEquals(1, refreshed)
        assertEquals(1, closed)
        assertEquals(1, offered.size)
        assertEquals("undo-1", registry.pendingUndo.value?.undoToken)

        var restored = 0
        val notices = mutableListOf<Pair<UiText, FeedbackStyle>>()
        registry.undo(ops, onRestored = { restored++ }, onRefresh = { refreshed++ }, onNotify = { t, s -> notices += t to s })
        runCurrent()
        assertEquals(listOf("undo-1"), ops.undoTokens)
        assertEquals(1, restored)
        assertEquals(2, refreshed)
        assertNull(registry.pendingUndo.value)
        assertEquals(FeedbackStyle.Success, notices.single().second)
    }

    @Test fun conflictAndExpiredErrorsRequireFreshPreviewAndRecover() = runTest {
        val ops = FakeSpaceCloseOps()
        val registry = CloseSpaceRegistry(this)
        var currentSessions = listOf(session("s1"))
        var previewAttempt = 0
        ops.previewHandler = { _, _ ->
            previewAttempt++
            SpaceClosePreview(ready = true, token = "tok-$previewAttempt")
        }
        val errors = listOf(
            SpaceCloseException(SpaceCloseErrorKind.AgentBusy, 409, "agent_busy", "Agent is working"),
            SpaceCloseException(SpaceCloseErrorKind.SpaceChanged, 409, "space_changed", "Space changed"),
            SpaceCloseException(SpaceCloseErrorKind.PreviewExpired, 410, "preview_expired", "Expired"),
        )
        var confirmAttempt = 0
        ops.confirmHandler = { _, _ ->
            if (confirmAttempt < errors.size) throw errors[confirmAttempt++]
            SpaceCloseResult(undoToken = "undo-ok")
        }
        val controller = CloseSpaceController(
            initialTarget = CloseSpaceTarget("mac", "app", listOf("s1"), "ws-1", "herdr"),
            api = ops,
            registry = registry,
            scope = this,
            readSessions = { currentSessions },
            onRefresh = {},
            onOfferUndo = {},
            onNotify = { _, _ -> },
            onClosed = {},
        )

        controller.loadPreview()
        advanceUntilIdle()

        for (expected in errors) {
            controller.confirm()
            advanceUntilIdle()
            val error = controller.phase.value as CloseSpacePhase.Error
            assertTrue(error.needsFreshPreview)
            assertTrue(error.canRetry)
            assertEquals(expected.serverMessage, (error.message as UiText.Plain).text)

            currentSessions = listOf(session("s1"), session("s2"))
            controller.loadPreview(rebuildTarget = true)
            advanceUntilIdle()
            assertEquals(listOf("s1", "s2"), controller.target.sessions)
        }
    }

    @Test fun legacyHubUnsupportedIsNonRetryableTerminalError() = runTest {
        val ops = FakeSpaceCloseOps()
        ops.previewHandler = { _, _ -> throw SpaceCloseException(SpaceCloseErrorKind.Unsupported, 404, null) }
        val controller = CloseSpaceController(
            initialTarget = CloseSpaceTarget("mac", "app", listOf("s1"), "ws-1", "herdr"),
            api = ops,
            registry = CloseSpaceRegistry(this),
            scope = this,
            readSessions = { emptyList() },
            onRefresh = {},
            onOfferUndo = {},
            onNotify = { _, _ -> },
            onClosed = {},
        )
        controller.loadPreview()
        advanceUntilIdle()
        val error = controller.phase.value as CloseSpacePhase.Error
        assertFalse(error.needsFreshPreview)
        assertFalse(error.canRetry)
        assertEquals(R.string.agents_close_space_unavailable, (error.message as UiText.Res).id)
    }

    @Test fun undoExpiresAutomaticallyAfterWindow() {
        val dispatcher = StandardTestDispatcher()
        val scope = TestScope(dispatcher)
        var now = 1_000L
        val registry = CloseSpaceRegistry(scope, nowMillis = { now })
        registry.recordUndo(
            PendingSpaceCloseUndo(
                machineId = "mac",
                spaceName = "app",
                undoToken = "undo-exp",
                expiresAtMillis = now + 10_000L,
                message = UiText.Res(R.string.agents_close_space_done),
                partial = false,
            ),
        )
        assertNotNull(registry.pendingUndo.value)
        now += 10_000L
        scope.advanceTimeBy(10_001L)
        assertNull(registry.pendingUndo.value)
    }

    @Test fun overLimitTargetFailsBeforeCallingNetwork() = runTest {
        val ops = FakeSpaceCloseOps()
        val ids = (1..(SPACE_CLOSE_MAX_AGENTS + 1)).map { "s-$it" }
        val controller = CloseSpaceController(
            initialTarget = CloseSpaceTarget("mac", "app", ids, "ws-1", "herdr"),
            api = ops,
            registry = CloseSpaceRegistry(this),
            scope = this,
            readSessions = { emptyList() },
            onRefresh = {},
            onOfferUndo = {},
            onNotify = { _, _ -> },
            onClosed = {},
        )
        controller.loadPreview()
        advanceUntilIdle()
        assertTrue(ops.previewRequests.isEmpty())
        val error = controller.phase.value as CloseSpacePhase.Error
        assertFalse(error.canRetry)
        assertEquals(R.string.agents_close_space_limit_reached, (error.message as UiText.Res).id)
    }
}
