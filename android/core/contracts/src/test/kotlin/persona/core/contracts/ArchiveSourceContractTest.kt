package persona.core.contracts

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ArchiveSourceContractTest {
    @Test fun decodesSessionAndSessionInfoArchiveMetadataWithOlderHubSafety() {
        val archivedJson = """
            {
              "machine_id": "box-1",
              "session_id": "sess-arch-1",
              "title": "Quarterly review",
              "archived": true,
              "archive_changed_at": "2026-12-01T12:00:00Z",
              "archive_source": {
                "kind": "user",
                "action": "archive_close",
                "client": "ios-app",
                "device": "Phone",
                "reason": "Wrapped up sprint",
                "future_extra_field": "ignored"
              },
              "read_only_reason": "Archived"
            }
        """.trimIndent()
        val session = JsonCodec.decodeFromString(Session.serializer(), archivedJson)
        assertTrue(session.isArchivedAgent)
        assertEquals("2026-12-01T12:00:00Z", session.archiveChangedAt)
        assertEquals("user", session.archiveSource?.kind)
        assertEquals("archive_close", session.archiveSource?.action)
        assertEquals("ios-app", session.archiveSource?.client)
        assertEquals("Phone", session.archiveSource?.device)
        assertEquals("Wrapped up sprint", session.archiveSource?.reason)
        assertEquals("Closed and archived manually · iOS · Phone", session.archiveSource.localizedArchiveLabel().english())
        assertEquals("Wrapped up sprint", session.archiveSource.archiveReason(session.readOnlyReason, isArchived = true))

        val info = JsonCodec.decodeFromString(SessionInfo.serializer(), archivedJson)
        assertEquals(true, info.archived)
        assertEquals("2026-12-01T12:00:00Z", info.archiveChangedAt)
        assertEquals("user", info.archiveSource?.kind)
        assertEquals("Archived", info.readOnlyReason)

        // Older hub omits all archive metadata fields cleanly.
        val legacySession = JsonCodec.decodeFromString(Session.serializer(), """{"machine_id":"box-1","session_id":"legacy-1"}""")
        assertFalse(legacySession.isArchivedAgent)
        assertNull(legacySession.archiveChangedAt)
        assertNull(legacySession.archiveSource)
        assertEquals("Not recorded", legacySession.archiveSource.localizedArchiveLabel().english())

        val legacyInfo = JsonCodec.decodeFromString(SessionInfo.serializer(), """{"session_id":"legacy-1","model":"claude"}""")
        assertNull(legacyInfo.archived)
        assertNull(legacyInfo.archiveChangedAt)
        assertNull(legacyInfo.archiveSource)
        assertNull(legacyInfo.readOnlyReason)
    }

    @Test fun unknownArchiveKindDegradesSafelyWithoutLeakingInternalCodes() {
        val futureJson = """
            {
              "machine_id": "box-1",
              "session_id": "sess-future",
              "archived": true,
              "archive_source": {
                "kind": "internal_future_policy_v9",
                "action": "future_action_code",
                "client": "internal_daemon_runner"
              }
            }
        """.trimIndent()
        val session = JsonCodec.decodeFromString(Session.serializer(), futureJson)
        assertTrue(session.isArchivedAgent)
        assertEquals("internal_future_policy_v9", session.archiveSource?.kind)
        val label = session.archiveSource.localizedArchiveLabel().english()
        assertEquals("Not recorded", label)
        assertFalse(label.contains("internal_future_policy_v9"))
        assertFalse(label.contains("future_action_code"))
    }

    @Test fun formatsEveryKnownArchiveOriginKindAndClient() {
        assertEquals(
            "Archived manually · Web · Browser",
            ArchiveSource(kind = "user", action = "archive", client = "web", device = "Browser").localizedArchiveLabel().english(),
        )
        assertEquals(
            "Force-archived manually · Android",
            ArchiveSource(kind = "user", action = "force_archive", client = "android-app").localizedArchiveLabel().english(),
        )
        assertEquals(
            "Archived when the space closed · Mac · Studio",
            ArchiveSource(kind = "space_close", client = "macos-app", device = "Studio").localizedArchiveLabel().english(),
        )
        assertEquals(
            "Archived by the assistant",
            ArchiveSource(kind = "assistant", tool = "agent_archive", client = "internal_bot").localizedArchiveLabel().english(),
        )
        assertEquals(
            "Archived by extension “CleanSweep”",
            ArchiveSource(kind = "idle_api", extension = "CleanSweep").localizedArchiveLabel().english(),
        )
        assertEquals(
            "Archived while idle · HarmonyOS",
            ArchiveSource(kind = "idle_api", client = "harmony-app").localizedArchiveLabel().english(),
        )
        assertEquals(
            "Automatically archived after closing",
            ArchiveSource(kind = "auto_closed").localizedArchiveLabel().english(),
        )
        assertEquals(
            "Automatically archived after the task finished",
            ArchiveSource(kind = "task_retired", todoId = "todo_1").localizedArchiveLabel().english(),
        )
        assertEquals(
            "Automatically restored on new activity",
            ArchiveSource(kind = "auto_active").localizedArchiveLabel().english(),
        )
        // Assistant conversations are never archived Agents.
        val archivedAssistant = Session(machineId = "box-1", sessionId = "conv-1", assistant = true, archived = true)
        assertFalse(archivedAssistant.isArchivedAgent)
    }
}
