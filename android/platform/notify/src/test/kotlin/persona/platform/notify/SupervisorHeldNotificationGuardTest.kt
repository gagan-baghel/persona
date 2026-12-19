package persona.platform.notify

import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.DelegatedAnswer
import persona.core.contracts.FleetItem
import persona.core.contracts.FleetState
import persona.core.contracts.Interaction
import persona.core.contracts.NotifyEvent
import persona.core.contracts.Question
import persona.core.contracts.QuestionOption
import persona.core.contracts.Resolution
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.DeviceNotificationPreferences
import persona.core.contracts.api.InteractionCenter
import persona.core.contracts.api.SessionsRepository

class SupervisorHeldNotificationGuardTest {
    private val heldPermission = Interaction(
        id = "ix-held-notify",
        machineId = "m1",
        sessionId = "s1",
        kind = "permission",
        toolName = "Bash",
        delegating = true,
    )

    private val delegatingQuestion = Interaction(
        id = "ix-q-notify",
        machineId = "m1",
        sessionId = "s1",
        kind = "question",
        questions = listOf(Question(question = "Continue?", options = listOf(QuestionOption("Yes"), QuestionOption("No")))),
        delegating = true,
    )

    @Test fun notificationPolicyOmitsActionsAndRefusesResolutionForSupervisorHeld() {
        assertTrue(NotificationPolicy.actions(heldPermission).isEmpty())
        assertNull(NotificationPolicy.resolution(heldPermission, "allow", null))
        assertNull(NotificationPolicy.resolution(heldPermission, "deny", null))

        // Delegating question and escalated permission remain actionable.
        assertEquals(listOf("answer.0", "answer.1"), NotificationPolicy.actions(delegatingQuestion).map { it.key })
        val escalated = heldPermission.copy(delegating = false)
        assertEquals(listOf("deny", "allow"), NotificationPolicy.actions(escalated).map { it.key })
        assertEquals(true, NotificationPolicy.resolution(escalated, "allow", null)?.allow)
    }

    @Test fun executorReturnsReadOnlyWithoutResolvingSupervisorHeld() = runTest {
        var resolved = 0
        val center = FakeCenter(listOf(heldPermission)) { resolved++ }
        val executor = NotificationActionExecutor(center, claim = { true })
        val result = executor.execute(heldPermission.id, "allow", reply = null, locked = { false })
        assertEquals(NotificationActionResult.ReadOnly, result)
        assertEquals(0, resolved)
    }

    @Test fun deliverySkipsSupervisorHeldInLiveNotifyAndCatchUp() = runTest {
        val escalated = heldPermission.copy(id = "ix-escalated", delegating = false)
        val center = FakeCenter(listOf(heldPermission, escalated))
        val posted = mutableListOf<String>()
        val delivery = NotificationDelivery(
            interactions = center,
            sessions = FakeSessions(),
            suppressed = { false },
            postInteraction = { ix, _, _ -> posted += ix.id },
            postNotify = {},
            retract = {},
            preferences = { DeviceNotificationPreferences(input = true) },
        )

        delivery.accept(NotifyEvent(kind = "interaction", machineId = "m1", sessionId = "s1", interactionId = heldPermission.id))
        assertTrue(posted.isEmpty())

        delivery.catchUp()
        assertEquals(listOf("ix-escalated"), posted)
    }

    @Test fun ongoingStatusOmitsActionButtonsForSupervisorHeldCard() {
        val fleet = FleetState(
            phase = "needsYou",
            needsYou = 1,
            items = listOf(FleetItem(id = "m1/s1", title = "Worker", kind = "permission", interaction = heldPermission.id)),
        )
        val heldStatus = OngoingStatus.from(ConnectionState.Online, fleet, pending = listOf(heldPermission))
        assertNull(heldStatus.action)

        val escalatedStatus = OngoingStatus.from(ConnectionState.Online, fleet, pending = listOf(heldPermission.copy(delegating = false)))
        assertNotNull(escalatedStatus.action)
    }

    private class FakeCenter(initial: List<Interaction>, private val onResolve: () -> Unit = {}) : InteractionCenter {
        override val pending = MutableStateFlow(initial)
        override val arrivals = MutableSharedFlow<Interaction>()
        override val lostAnswers = MutableSharedFlow<Unit>()
        override val delegated = MutableStateFlow(emptyList<DelegatedAnswer>())
        override val reanswered = MutableStateFlow(emptyMap<String, Map<String, String>>())
        override suspend fun refresh() = Unit
        override suspend fun resolve(id: String, resolution: Resolution) { onResolve() }
        override fun dropDelegated(id: String) = Unit
        override suspend fun reanswer(id: String, answers: Map<String, String>, manager: String?) = Unit
    }

    private class FakeSessions : SessionsRepository {
        override val sessions = MutableStateFlow(emptyList<Session>())
        override val machines = MutableStateFlow(emptyList<persona.core.contracts.Machine>())
        override suspend fun refresh() = Unit
    }
}
