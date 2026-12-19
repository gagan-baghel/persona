package persona.core.contracts

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.LauncherDefault

class AgentDefaultsReviewContractsTest {
    @Test
    fun launcherDecodesOptionalDefaultPermissionModeAndStripsNonStrings() {
        val modern = JsonCodec.decodeFromString(
            AgentLauncher.serializer(),
            """{"name":"claude","agent":"claude","default_permission_mode":"auto"}""",
        )
        assertEquals("auto", modern.defaultPermissionMode)

        val olderHub = JsonCodec.decodeFromString(
            AgentLauncher.serializer(),
            """{"name":"claude","agent":"claude"}""",
        )
        assertNull(olderHub.defaultPermissionMode)

        val malformed = JsonCodec.decodeFromString(
            AgentLauncher.serializer(),
            """{"name":"claude","agent":"claude","default_permission_mode":123}""",
        )
        assertNull(malformed.defaultPermissionMode)
    }

    @Test
    fun launcherDefaultDecodesOptionalPermissionMode() {
        val withMode = JsonCodec.decodeFromString(
            LauncherDefault.serializer(),
            """{"provider":"launcher.claude","model":"claude-sonnet-4-6","permission_mode":"acceptEdits"}""",
        )
        assertEquals("acceptEdits", withMode.permissionMode)

        val olderHub = JsonCodec.decodeFromString(
            LauncherDefault.serializer(),
            """{"provider":"launcher.claude"}""",
        )
        assertNull(olderHub.permissionMode)
    }

    @Test
    fun sessionReviewStateDecodesNotGitRepoWithBackwardCompatibleDefault() {
        val notGit = JsonCodec.decodeFromString(
            SessionReviewStateResponse.serializer(),
            """{"running":false,"has_changes":false,"not_git_repo":true}""",
        )
        assertTrue(notGit.notGitRepo)
        assertFalse(notGit.hasChanges)

        val olderHub = JsonCodec.decodeFromString(
            SessionReviewStateResponse.serializer(),
            """{"running":false,"has_changes":true}""",
        )
        assertFalse(olderHub.notGitRepo)
        assertTrue(olderHub.hasChanges)
    }

    @Test
    fun interactionDecodesProportionalApprovalFieldsAndFallsBackOnOlderHubs() {
        val modern = JsonCodec.decodeFromString(
            Interaction.serializer(),
            """{
              "id":"ix-1",
              "kind":"permission",
              "tool_name":"Bash",
              "read_only_command":true,
              "outward_write":false,
              "decision_class":"local",
              "gated_command":{"risk":"read","script":true,"references":["README.md"],"line_count":1,"local_files":true}
            }""",
        )
        assertEquals(true, modern.readOnlyCommand)
        assertEquals(false, modern.outwardWrite)
        assertEquals("local", modern.decisionClass)
        assertEquals("read", modern.gatedCommand?.risk)
        assertEquals(true, modern.gatedCommand?.script)
        assertEquals(listOf("README.md"), modern.gatedCommand?.references)
        assertEquals(1, modern.gatedCommand?.lineCount)
        assertEquals(true, modern.gatedCommand?.localFiles)

        val olderHub = JsonCodec.decodeFromString(
            Interaction.serializer(),
            """{"id":"ix-old","kind":"permission","tool_name":"Bash"}""",
        )
        assertNull(olderHub.readOnlyCommand)
        assertNull(olderHub.outwardWrite)
        assertNull(olderHub.decisionClass)
        assertNull(olderHub.gatedCommand)
    }
}
