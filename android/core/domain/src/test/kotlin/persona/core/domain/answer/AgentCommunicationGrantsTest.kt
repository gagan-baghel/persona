package persona.core.domain.answer

import java.time.Instant
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.AgentCommunicationScope
import persona.core.contracts.MessageAuthorization
import persona.core.contracts.StandingAuthorization

class AgentCommunicationGrantsTest {
    private fun commGrant(
        id: String,
        machineId: String = "mac-mini",
        sessionId: String = "sess-1",
        todoId: String? = "todo-1",
        recipients: List<String> = listOf("oc_team_chat"),
        topic: String = "Release status updates",
        expiresAt: String = "2026-12-15T12:00:00Z",
        identity: String = "bot",
        allowGroups: Boolean = true,
        allowEveryone: Boolean = false,
    ) = StandingAuthorization(
        id = id,
        actions = listOf("send"),
        quote = "Keep the team posted on release progress.",
        source = "Main conversation",
        grantedAt = "2026-12-14T08:00:00Z",
        reversible = true,
        messages = MessageAuthorization(
            channel = "larkcli",
            target = "agent_communication",
            scenario = "assistant_message",
            identity = identity,
            delegation = AgentCommunicationScope(
                machineId = machineId,
                sessionId = sessionId,
                todoId = todoId,
                recipients = recipients,
                topic = topic,
                expiresAt = expiresAt,
                allowGroups = allowGroups,
                allowEveryone = allowEveryone,
            ),
        ),
    )

    private val directoryGrant = StandingAuthorization(
        id = "sa_dir",
        machineId = "mac-mini",
        directory = "/code/persona",
        actions = listOf("merge"),
    )

    @Test
    fun filtersByExactTodoIdAndHonorsExpiryOption() {
        val now = Instant.parse("2026-12-14T15:00:00Z")
        val active = commGrant(id = "sa_active", todoId = "todo-42", expiresAt = "2026-12-15T12:00:00Z")
        val expired = commGrant(id = "sa_expired", todoId = "todo-42", expiresAt = "2026-12-14T10:00:00Z")
        val otherTask = commGrant(id = "sa_other", todoId = "todo-99")
        val all = listOf(directoryGrant, active, expired, otherTask)

        assertEquals(listOf("sa_active", "sa_expired"), AgentCommunicationGrants.forTask(all, "todo-42", includeExpired = true, now = now).map { it.id })
        assertEquals(listOf("sa_active"), AgentCommunicationGrants.forTask(all, "todo-42", includeExpired = false, now = now).map { it.id })
        assertTrue(AgentCommunicationGrants.forTask(all, " ", now = now).isEmpty())
    }

    @Test
    fun filtersByExactMachineAndSessionWithMultiHubNamespaceStripping() {
        val rawGrant = commGrant(id = "sa_raw", machineId = "mac-mini", sessionId = "sess-7")
        val hubAGrant = commGrant(id = "sa_huba", machineId = "mac-mini~g0a1b2c3d", sessionId = "sess-7")
        val hubBGrant = commGrant(id = "sa_hubb", machineId = "mac-mini~g0b0b0b0b", sessionId = "sess-7")
        val otherMachineSameSession = commGrant(id = "sa_other_machine", machineId = "linux-box", sessionId = "sess-7")
        val sameMachineOtherSession = commGrant(id = "sa_other_sess", machineId = "mac-mini", sessionId = "sess-8")
        val all = listOf(directoryGrant, rawGrant, hubAGrant, hubBGrant, otherMachineSameSession, sameMachineOtherSession)

        // Namespaced session matches same-namespace grant and plain raw grant, NEVER another hub's namespace or another machine.
        val forHubA = AgentCommunicationGrants.forSession(all, machineId = "mac-mini~g0a1b2c3d", sessionId = "sess-7")
        assertEquals(listOf("sa_raw", "sa_huba"), forHubA.map { it.id })

        // Different machine with identical session ID is strictly excluded.
        val forLinux = AgentCommunicationGrants.forSession(all, machineId = "linux-box~g0a1b2c3d", sessionId = "sess-7")
        assertEquals(listOf("sa_other_machine"), forLinux.map { it.id })

        // Blank machine or session never matches.
        assertTrue(AgentCommunicationGrants.forSession(all, machineId = "", sessionId = "sess-7").isEmpty())
        assertTrue(AgentCommunicationGrants.forSession(all, machineId = "mac-mini", sessionId = "").isEmpty())
    }

    @Test
    fun summarizeExposesCompleteScopeDetailsLosslessly() {
        val now = Instant.parse("2026-12-14T15:00:00Z")
        val grant = commGrant(
            id = "sa_full",
            machineId = "mac-mini~g0a1b2c3d",
            sessionId = "sess-99",
            todoId = "todo-7",
            recipients = listOf("oc_release", "ou_alice"),
            topic = "Coordinate QA sign-off",
            expiresAt = "2026-12-14T18:00:00Z",
            identity = "user",
            allowGroups = true,
            allowEveryone = true,
        )

        val summary = AgentCommunicationGrants.summarize(grant, machineDisplayName = "Studio Mac", now = now)
        assertNotNull(summary)
        assertEquals("sa_full", summary!!.grantId)
        assertEquals("larkcli", summary.channel)
        assertEquals("user", summary.identity)
        assertEquals("Coordinate QA sign-off", summary.topic)
        assertEquals(listOf("oc_release", "ou_alice"), summary.recipients)
        assertEquals("Studio Mac", summary.machineLabel)
        assertEquals("sess-99", summary.sessionId)
        assertEquals("todo-7", summary.todoId)
        assertTrue(summary.canSend)
        assertTrue(summary.canReadNewMessages)
        assertTrue(summary.allowGroups)
        assertTrue(summary.allowEveryone)
        assertFalse(summary.expired)
        assertTrue(summary.untilTaskDone)
        assertEquals("Main conversation", summary.source)

        assertNull(AgentCommunicationGrants.summarize(directoryGrant, now = now))
    }
}
