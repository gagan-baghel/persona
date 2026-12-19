package persona.android.di

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AgentOperationPreferences
import persona.core.contracts.api.AgentOperations
import persona.core.contracts.api.AssistantConversations
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.SpaceClosePreview
import persona.core.contracts.api.SpaceClosePreviewRequest
import persona.core.contracts.api.SpaceCloseResult
import persona.core.contracts.api.SpaceCloseUndoResult
import persona.feature.agents.AgentsOperationsBindings
import persona.feature.agents.AgentsWiringState

class GroupSpaceCloseRoutingTest {
    private class RecordingOperations(
        override val scope: String,
        private val full: Boolean = true,
    ) : AgentOperations {
        val calls = mutableListOf<String>()
        override suspend fun pins() = AgentOperationPreferences()
        override suspend fun mutes() = AgentOperationPreferences()
        override suspend fun savePins(value: AgentOperationPreferences) {}
        override suspend fun saveMutes(value: AgentOperationPreferences) {}
        override suspend fun renameSession(key: SessionKey, title: String?, tabName: String?) {}
        override suspend fun renameSpace(machineId: String, workspaceId: String, name: String) {}
        override suspend fun closeSession(key: SessionKey) {}
        override suspend fun fullDeviceAccess(machineId: String): Boolean {
            calls += "access:$machineId"
            return full
        }
        override suspend fun previewSpaceClose(machineId: String, request: SpaceClosePreviewRequest): SpaceClosePreview {
            calls += "preview:$machineId:${request.sessions.joinToString(",")}:${request.workspaceId.orEmpty()}:${request.kind.orEmpty()}"
            return SpaceClosePreview(ready = true, token = "tok-$scope")
        }
        override suspend fun confirmSpaceClose(machineId: String, token: String): SpaceCloseResult {
            calls += "confirm:$machineId:$token"
            return SpaceCloseResult(undoToken = "undo-$scope")
        }
        override suspend fun undoSpaceClose(machineId: String, undoToken: String): SpaceCloseUndoResult {
            calls += "undo:$machineId:$undoToken"
            return SpaceCloseUndoResult(restored = listOf("s1"))
        }
    }

    private val assistant = object : AssistantConversations {
        override val assistant = MutableStateFlow(AssistantSnapshot())
        override val pinned = MutableStateFlow(emptySet<SessionKey>())
        override suspend fun refresh() {}
        override suspend fun startConversation() = SessionKey("", "")
    }

    @Test fun inGroupTranslatesMachineIdForAllSpaceCloseCalls() = runBlocking {
        val raw = RecordingOperations("work")
        val names = GroupNames("g0a1b2c3d")
        val grouped = raw.inGroup(names)
        val mergedMachine = names.machineId("mac-1")

        assertTrue(grouped.fullDeviceAccess(mergedMachine))
        assertEquals("tok-work", grouped.previewSpaceClose(mergedMachine, SpaceClosePreviewRequest(listOf("s1"), "ws-1", "herdr")).token)
        assertEquals("undo-work", grouped.confirmSpaceClose(mergedMachine, "tok-work").undoToken)
        assertEquals(listOf("s1"), grouped.undoSpaceClose(mergedMachine, "undo-work").restored)

        assertEquals(
            listOf(
                "access:mac-1",
                "preview:mac-1:s1:ws-1:herdr",
                "confirm:mac-1:tok-work",
                "undo:mac-1:undo-work",
            ),
            raw.calls,
        )
    }

    @Test fun mergedAgentsStateRoutesSpaceCloseCallsToOwningHub() = runBlocking {
        val homeNames = GroupNames(null)
        val workNames = GroupNames("g0a1b2c3d")
        val homeRaw = RecordingOperations("home", full = true)
        val workRaw = RecordingOperations("work", full = false)

        val merged = mergedAgentsState(
            list = listOf(homeNames, workNames),
            states = listOf(
                AgentsWiringState("home", AgentsOperationsBindings(homeRaw.inGroup(homeNames), assistant) {}),
                AgentsWiringState("work", AgentsOperationsBindings(workRaw.inGroup(workNames), assistant) {}),
            ),
            chosen = 0,
        )
        val ops = requireNotNull(merged.operations).operations
        val workMachine = workNames.machineId("office-mac")

        assertTrue(ops.fullDeviceAccess("home-mac"))
        assertFalse(ops.fullDeviceAccess(workMachine))
        assertEquals("tok-home", ops.previewSpaceClose("home-mac", SpaceClosePreviewRequest(listOf("a"), "ws-h", "herdr")).token)
        assertEquals("tok-work", ops.previewSpaceClose(workMachine, SpaceClosePreviewRequest(listOf("b"), "ws-w", "orca")).token)
        assertEquals("undo-work", ops.confirmSpaceClose(workMachine, "tok-work").undoToken)
        assertEquals(listOf("s1"), ops.undoSpaceClose(workMachine, "undo-work").restored)

        assertEquals(listOf("access:home-mac", "preview:home-mac:a:ws-h:herdr"), homeRaw.calls)
        assertEquals(
            listOf("access:office-mac", "preview:office-mac:b:ws-w:orca", "confirm:office-mac:tok-work", "undo:office-mac:undo-work"),
            workRaw.calls,
        )
    }
}
