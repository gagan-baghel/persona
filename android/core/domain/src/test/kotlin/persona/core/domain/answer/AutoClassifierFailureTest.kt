package persona.core.domain.answer

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.Item
import persona.core.contracts.Session

class AutoClassifierFailureTest {
    private val autoSession = Session(
        machineId = "mac",
        sessionId = "s1",
        assistant = false,
        permissionMode = "auto",
    )

    @Test
    fun detectsClassifierNoVerdictOnSessionTurnError() {
        val session = autoSession.copy(
            turnError = "The server-side auto mode classifier gave no verdict (retryable). Tool call blocked.",
        )
        val failure = detectAutoClassifierFailure(session, emptyList())
        assertNotNull(failure)
        assertEquals("turn:${session.turnError}", failure?.id)
    }

    @Test
    fun detectsClassifierNoVerdictOnLatestToolResultError() {
        val items = listOf(
            Item(id = "i1", role = "assistant", kind = "tool_call", text = "ls"),
            Item(
                id = "i2",
                role = "tool",
                kind = "tool_result",
                isError = true,
                text = "Auto mode could not evaluate this tool call because the classifier returned no verdict.",
            ),
        )
        val failure = detectAutoClassifierFailure(autoSession, items)
        assertNotNull(failure)
        assertEquals("i2", failure?.id)
    }

    @Test
    fun clearsFailureOnceNewerToolResultSucceeds() {
        val items = listOf(
            Item(
                id = "i2",
                role = "tool",
                kind = "tool_result",
                isError = true,
                text = "The server-side auto mode classifier gave no verdict.",
            ),
            Item(
                id = "i3",
                role = "tool",
                kind = "tool_result",
                isError = false,
                text = "ok",
            ),
        )
        assertNull(detectAutoClassifierFailure(autoSession, items))
    }

    @Test
    fun ignoresNonAutoSessionsAssistantSessionsAndUnrelatedErrors() {
        val defaultSession = autoSession.copy(
            permissionMode = "default",
            turnError = "The server-side auto mode classifier gave no verdict.",
        )
        assertNull(detectAutoClassifierFailure(defaultSession, emptyList()))

        val assistantSession = autoSession.copy(
            assistant = true,
            turnError = "The server-side auto mode classifier gave no verdict.",
        )
        assertNull(detectAutoClassifierFailure(assistantSession, emptyList()))

        val unrelated = autoSession.copy(turnError = "Connection reset by peer")
        assertNull(detectAutoClassifierFailure(unrelated, emptyList()))
    }
}
