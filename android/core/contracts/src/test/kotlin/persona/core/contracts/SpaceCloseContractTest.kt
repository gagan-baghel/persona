package persona.core.contracts

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.SpaceCloseAgent
import persona.core.contracts.api.SpaceCloseErrorKind
import persona.core.contracts.api.SpaceCloseException
import persona.core.contracts.api.SpaceClosePreview
import persona.core.contracts.api.SpaceCloseResult
import persona.core.contracts.api.SpaceCloseUndoResult
import persona.core.contracts.api.SpaceCloseWorkspace
import persona.core.contracts.api.classifySpaceCloseError

class SpaceCloseContractTest {
    @Test fun decodesPreviewAgentsAndWorkspace() {
        val raw = """
            {
              "ready": true,
              "token": "tok-123",
              "expires_at": "2026-12-14T10:10:00Z",
              "agents": [
                {"session_id": "s1", "title": "Claude", "outcome": "close"},
                {"session_id": "s2", "title": "Codex", "outcome": "archive"},
                {"session_id": "s3", "title": "Old", "outcome": "gone"}
              ],
              "workspace": {
                "workspace_id": "ws-1",
                "kind": "herdr",
                "action": "close",
                "path": "/code/app",
                "worktree": true,
                "branch": "feat/close",
                "dirty": 3
              }
            }
        """.trimIndent()
        val preview = JsonCodec.decodeFromString<SpaceClosePreview>(raw)
        assertTrue(preview.ready)
        assertEquals("tok-123", preview.token)
        assertEquals("2026-12-14T10:10:00Z", preview.expiresAt)
        assertEquals(3, preview.agents.size)
        assertEquals("close", preview.agents[0].outcome)
        assertEquals("archive", preview.agents[1].outcome)
        assertEquals("gone", preview.agents[2].outcome)
        assertEquals("ws-1", preview.workspace?.workspaceId)
        assertEquals("herdr", preview.workspace?.kind)
        assertEquals("close", preview.workspace?.action)
        assertEquals(true, preview.workspace?.worktree)
        assertEquals("feat/close", preview.workspace?.branch)
        assertEquals(3, preview.workspace?.dirty)
    }

    @Test fun decodesBlockedPreviewAndKeepWorkspace() {
        val raw = """
            {
              "ready": false,
              "agents": [
                {"session_id": "s1", "title": "Working agent", "outcome": "blocked", "reason": "Still working"}
              ],
              "workspace": {
                "workspace_id": "ws-orca",
                "kind": "orca",
                "action": "keep",
                "reason": "Orca workspaces stay open."
              }
            }
        """.trimIndent()
        val preview = JsonCodec.decodeFromString<SpaceClosePreview>(raw)
        assertFalse(preview.ready)
        assertNull(preview.token)
        assertEquals("blocked", preview.agents.single().outcome)
        assertEquals("Still working", preview.agents.single().reason)
        assertEquals("keep", preview.workspace?.action)
        assertEquals("Orca workspaces stay open.", preview.workspace?.reason)
    }

    @Test fun decodesConfirmResultAndChecksCompleteness() {
        val raw = """
            {
              "agents": [
                {"session_id": "s1", "title": "Claude", "outcome": "closed", "archived": true},
                {"session_id": "s2", "title": "Codex", "outcome": "not_running", "archived": true}
              ],
              "workspace": {
                "workspace_id": "ws-1",
                "kind": "herdr",
                "action": "closed"
              },
              "undo_token": "undo-99",
              "undo_expires_at": "2026-12-14T10:20:00Z"
            }
        """.trimIndent()
        val result = JsonCodec.decodeFromString<SpaceCloseResult>(raw)
        assertEquals("undo-99", result.undoToken)
        assertEquals("2026-12-14T10:20:00Z", result.undoExpiresAt)

        val previewClosing = SpaceClosePreview(
            ready = true,
            token = "tok",
            workspace = SpaceCloseWorkspace(workspaceId = "ws-1", kind = "herdr", action = "close"),
        )
        assertFalse(result.isIncomplete(previewClosing))

        val partialWorkspace = result.copy(workspace = SpaceCloseWorkspace(workspaceId = "ws-1", kind = "herdr", action = "keep", reason = "Busy"))
        assertTrue(partialWorkspace.isIncomplete(previewClosing))

        val partialAgent = result.copy(agents = listOf(SpaceCloseAgent(sessionId = "s1", outcome = "refused", archived = true, reason = "Busy")))
        assertTrue(partialAgent.isIncomplete(previewClosing))
    }

    @Test fun decodesUndoResult() {
        val raw = """
            {
              "restored": ["s1"],
              "failed": [{"session_id": "s2", "outcome": "failed", "reason": "Offline"}]
            }
        """.trimIndent()
        val undone = JsonCodec.decodeFromString<SpaceCloseUndoResult>(raw)
        assertEquals(listOf("s1"), undone.restored)
        assertEquals(1, undone.failed.size)
        assertEquals("s2", undone.failed.single().sessionId)
        assertEquals("Offline", undone.failed.single().reason)
    }

    @Test fun classifiesHttpStatusesAndCodesAccurately() {
        assertEquals(SpaceCloseErrorKind.AgentBusy, classifySpaceCloseError(409, "agent_busy"))
        assertEquals(SpaceCloseErrorKind.SpaceChanged, classifySpaceCloseError(409, "space_changed"))
        assertEquals(SpaceCloseErrorKind.PreviewExpired, classifySpaceCloseError(410, "preview_expired"))
        assertEquals(SpaceCloseErrorKind.UndoExpired, classifySpaceCloseError(410, "undo_expired"))
        assertEquals(SpaceCloseErrorKind.Forbidden, classifySpaceCloseError(403, "forbidden"))
        assertEquals(SpaceCloseErrorKind.Unsupported, classifySpaceCloseError(404, null))
        assertEquals(SpaceCloseErrorKind.Unsupported, classifySpaceCloseError(405, null))
        assertEquals(SpaceCloseErrorKind.Unsupported, classifySpaceCloseError(501, "unsupported"))
        assertEquals(SpaceCloseErrorKind.Other, classifySpaceCloseError(500, "internal"))

        assertTrue(SpaceCloseException(SpaceCloseErrorKind.AgentBusy, 409, "agent_busy").needsFreshPreview)
        assertTrue(SpaceCloseException(SpaceCloseErrorKind.SpaceChanged, 409, "space_changed").needsFreshPreview)
        assertTrue(SpaceCloseException(SpaceCloseErrorKind.PreviewExpired, 410, "preview_expired").needsFreshPreview)
        assertFalse(SpaceCloseException(SpaceCloseErrorKind.UndoExpired, 410, "undo_expired").needsFreshPreview)
        assertFalse(SpaceCloseException(SpaceCloseErrorKind.Unsupported, 404, null).needsFreshPreview)
        assertFalse(SpaceCloseException(SpaceCloseErrorKind.Forbidden, 403, "forbidden").needsFreshPreview)
    }
}
