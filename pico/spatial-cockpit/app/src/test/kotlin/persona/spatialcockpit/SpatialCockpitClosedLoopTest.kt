package persona.spatialcockpit

import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.spatialcockpit.data.http.HttpAgentGateway
import persona.spatialcockpit.data.hub.HubCredentials
import persona.spatialcockpit.data.hub.HubEndpointConfig
import persona.spatialcockpit.data.mock.MockAgentGateway
import persona.spatialcockpit.domain.interaction.GazeGestureArbiter
import persona.spatialcockpit.domain.interaction.GazeRay
import persona.spatialcockpit.spatial.ecs.orbitPose
import persona.spatialcockpit.domain.interaction.orbTapMayApprove
import persona.spatialcockpit.domain.model.AgentStatus
import persona.spatialcockpit.domain.model.CommandInputMode
import persona.spatialcockpit.domain.model.ConfirmationDecision
import persona.spatialcockpit.domain.model.DecisionSource
import persona.spatialcockpit.domain.model.RiskLevel
import persona.spatialcockpit.domain.model.StepState
import persona.spatialcockpit.domain.text.CockpitException
import persona.spatialcockpit.domain.text.TextKey
import persona.spatialcockpit.domain.text.UiText

class SpatialCockpitClosedLoopTest {
    private var now = 1_000_000L
    private fun gateway() = MockAgentGateway(clock = { now })

    @Test
    fun mockGateway_groupsAgentsByProject_andResolvesInitialConfirmation() = runTest {
        val gateway = gateway()
        assertEquals(3, gateway.projectsFlow.value.size)
        assertEquals(5, gateway.agentsFlow.value.size)

        val initialBlocked = gateway.pendingConfirmationsFlow.value.single()
        assertEquals("agent_cipher_db", initialBlocked.agentId)
        assertEquals(RiskLevel.HIGH, initialBlocked.riskLevel)

        val result = gateway.resolveConfirmation(
            agentId = initialBlocked.agentId,
            confirmationId = initialBlocked.id,
            decision = ConfirmationDecision.APPROVE,
            source = DecisionSource.GAZE_PINCH
        )
        assertTrue(result.isSuccess)

        val cipher = gateway.agentsFlow.value.first { it.id == "agent_cipher_db" }
        assertEquals(AgentStatus.RUNNING, cipher.status)
        assertNull(cipher.pendingConfirmation)
        assertEquals(StepState.ACTIVE, cipher.steps[cipher.currentStepIndex].state)
        assertEquals(1, gateway.metricsFlow.value.resolvedConfirmations)
        assertEquals(MockAgentGateway.SAVED_MINUTES_PER_CONFIRMATION, gateway.metricsFlow.value.savedWaitMinutesEstimate)
        assertTrue(gateway.pendingConfirmationsFlow.value.isEmpty())
    }

    @Test
    fun mockGateway_rejectsStaleOrUnknownConfirmations() = runTest {
        val gateway = gateway()
        val pending = gateway.pendingConfirmationsFlow.value.single()
        val stale = gateway.resolveConfirmation(pending.agentId, "cfm_other", ConfirmationDecision.APPROVE, DecisionSource.PANEL_BUTTON)
        assertEquals(TextKey.ERROR_NO_MATCHING_CONFIRMATION, (stale.exceptionOrNull() as CockpitException).text.key())

        val unknown = gateway.resolveConfirmation("agent_nobody", pending.id, ConfirmationDecision.APPROVE, DecisionSource.PANEL_BUTTON)
        assertEquals(TextKey.ERROR_AGENT_NOT_FOUND, (unknown.exceptionOrNull() as CockpitException).text.key())
        // Neither failure changed anything.
        assertEquals(0, gateway.metricsFlow.value.resolvedConfirmations)
        assertEquals(AgentStatus.WAITING_CONFIRMATION, gateway.agentsFlow.value.first { it.id == pending.agentId }.status)
    }

    @Test
    fun voiceApproval_resolvesTheOpenConfirmation() = runTest {
        val gateway = gateway()
        gateway.sendCommand("agent_cipher_db", "Allow the migration and keep the audit log", CommandInputMode.VOICE)
        val cipher = gateway.agentsFlow.value.first { it.id == "agent_cipher_db" }
        assertEquals(AgentStatus.RUNNING, cipher.status)
        val last = cipher.messages.last().content as UiText.Res
        assertEquals(TextKey.MSG_NOTE, last.key)
        assertEquals(TextKey.MSG_APPROVED, (last.args[0] as UiText.Res).key)
    }

    @Test
    fun negatedVoiceApproval_neverApproves() = runTest {
        for (phrase in listOf("不允许执行迁移", "Do not allow the migration", "移行は許可しない")) {
            val gateway = gateway()
            gateway.sendCommand("agent_cipher_db", phrase, CommandInputMode.VOICE)
            val last = gateway.agentsFlow.value.first { it.id == "agent_cipher_db" }.messages.last().content as UiText.Res
            assertEquals(phrase, TextKey.MSG_REJECTED, (last.args[0] as UiText.Res).key)
        }
    }

    @Test
    fun plainInstruction_keepsAWaitingAgentBlocked() = runTest {
        val gateway = gateway()
        gateway.sendCommand("agent_cipher_db", "Show me the migration plan", CommandInputMode.TEXT)
        val cipher = gateway.agentsFlow.value.first { it.id == "agent_cipher_db" }
        assertEquals(AgentStatus.WAITING_CONFIRMATION, cipher.status)
        assertNotNull(cipher.pendingConfirmation)
        assertEquals(StepState.BLOCKED, cipher.steps[cipher.currentStepIndex].state)

        val empty = gateway.sendCommand("agent_cipher_db", "   ", CommandInputMode.TEXT)
        assertTrue(empty.isFailure)
    }

    @Test
    fun injectedBlocker_doesNotReplaceAnOpenConfirmation() = runTest {
        val gateway = gateway()
        val original = gateway.pendingConfirmationsFlow.value.single()
        val result = gateway.triggerImmediateConfirmationDemo("agent_cipher_db")
        assertEquals("agent_cipher_db", result.getOrNull())
        assertEquals(original.id, gateway.agentsFlow.value.first { it.id == "agent_cipher_db" }.pendingConfirmation?.id)

        val atlas = gateway.triggerImmediateConfirmationDemo("agent_atlas_api")
        assertTrue(atlas.isSuccess)
        assertEquals(AgentStatus.WAITING_CONFIRMATION, gateway.agentsFlow.value.first { it.id == "agent_atlas_api" }.status)
        assertEquals(2, gateway.pendingConfirmationsFlow.value.size)

        val missing = gateway.triggerImmediateConfirmationDemo("agent_nobody")
        assertTrue(missing.isFailure)
    }

    @Test
    fun waitingTime_followsTheClockNotTheTickCount() = runTest {
        val gateway = gateway()
        now += 42_000L
        gateway.stepOnceForTest()
        val pending = gateway.agentsFlow.value.first { it.id == "agent_cipher_db" }.pendingConfirmation
        // Created 18 s before the start, then 42 s passed.
        assertEquals(60, pending?.waitingSeconds)
    }

    @Test
    fun simulationSpeed_isClampedAndNaNSafe() {
        val gateway = gateway()
        gateway.setSimulationSpeed(99f)
        assertEquals(MockAgentGateway.MAX_SPEED, gateway.simulationSpeedFlow.value)
        gateway.setSimulationSpeed(-1f)
        assertEquals(0f, gateway.simulationSpeedFlow.value)
        gateway.setSimulationSpeed(Float.NaN)
        assertEquals(1f, gateway.simulationSpeedFlow.value)
    }

    @Test
    fun resetScenario_restoresTheOpeningState() = runTest {
        val gateway = gateway()
        val pending = gateway.pendingConfirmationsFlow.value.single()
        gateway.resolveConfirmation(pending.agentId, pending.id, ConfirmationDecision.REJECT, DecisionSource.LEFT_PINCH_REJECT)
        repeat(12) { gateway.stepOnceForTest() }
        gateway.resetDemoScenario()
        assertEquals(0, gateway.metricsFlow.value.resolvedConfirmations)
        assertEquals("cfm_init_1", gateway.pendingConfirmationsFlow.value.single().id)
    }

    @Test
    fun gazeGestureArbiter_locksOntoAzimuthOrb_andDistinguishesApproveFromReject() {
        val agents = gateway().agentsFlow.value
        val arbiter = GazeGestureArbiter()

        val match = arbiter.findGazedAgent(GazeRay.fromYawPitchDeg(yawDeg = 26f, pitchDeg = 6f), agents)
        assertNotNull(match)
        assertEquals("agent_cipher_db", match!!.agentId)
        assertTrue(match.isWaitingConfirmation)
        assertNull(arbiter.findGazedAgent(GazeRay.fromYawPitchDeg(yawDeg = 180f), agents))

        val cipher = agents.first { it.id == "agent_cipher_db" }
        val approve = arbiter.evaluateHandFrame(cipher, rightPinchStrength = 0.90f, leftPinchStrength = 0f, nowMs = 1_000L)
        assertEquals(ConfirmationDecision.APPROVE, approve!!.decision)
        assertEquals(DecisionSource.GAZE_PINCH, approve.source)

        // Inside the cooldown nothing fires.
        assertNull(arbiter.evaluateHandFrame(cipher, 0f, 0.92f, nowMs = 1_200L))

        val reject = arbiter.evaluateHandFrame(cipher, 0f, 0.92f, nowMs = 2_000L)
        assertEquals(ConfirmationDecision.REJECT, reject!!.decision)
        assertEquals(DecisionSource.LEFT_PINCH_REJECT, reject.source)

        // A held pinch does not fire again until it is released.
        assertNull(arbiter.evaluateHandFrame(cipher, 0f, 0.95f, nowMs = 5_000L))

        val rotReject = arbiter.evaluateSpatialRotation(cipher, rotationDegrees = -24f, nowMs = 6_000L)
        assertEquals(ConfirmationDecision.REJECT, rotReject!!.decision)
        assertEquals(DecisionSource.SPATIAL_ROTATE, rotReject.source)
        assertNull(arbiter.evaluateSpatialRotation(cipher, rotationDegrees = 5f, nowMs = 9_000L))

        // Agents that are not waiting never produce a decision.
        val atlas = agents.first { it.id == "agent_atlas_api" }
        assertNull(arbiter.evaluateHandFrame(atlas, 1f, 0f, nowMs = 20_000L))
    }

    @Test
    fun pinchStartedOutsideTheStageMustBeReleasedBeforeApproving() {
        val arbiter = GazeGestureArbiter()
        val cipher = gateway().agentsFlow.value.first { it.pendingConfirmation != null }
        assertNull(arbiter.evaluateHandFrame(null, 1f, 0f, 1_000L))
        assertNull(arbiter.evaluateHandFrame(cipher, 1f, 0f, 2_000L))
        assertNull(arbiter.evaluateHandFrame(cipher, 0f, 0f, 2_100L))
        assertEquals(ConfirmationDecision.APPROVE, arbiter.evaluateHandFrame(cipher, 1f, 0f, 2_200L)?.decision)
    }

    @Test
    fun focusedDecisionRequiresTheDisplayedRequest() {
        val cipher = gateway().agentsFlow.value.first { it.pendingConfirmation != null }
        val arbiter = GazeGestureArbiter()
        val ray = GazeRay.fromYawPitchDeg(cipher.spatialSlot.azimuthDeg)
        val original = arbiter.findGazedAgent(ray, listOf(cipher))!!
        assertEquals(cipher.pendingConfirmation!!.id, original.confirmationId)
        val done = cipher.copy(status = AgentStatus.COMPLETED)
        assertFalse(arbiter.findGazedAgent(ray, listOf(done))!!.isWaitingConfirmation)
        assertFalse(arbiter.findGazedAgent(ray, listOf(cipher.copy(pendingConfirmation = null)))!!.isWaitingConfirmation)
        val next = cipher.copy(pendingConfirmation = cipher.pendingConfirmation.copy(id = "new-request"))
        assertFalse(original == arbiter.findGazedAgent(ray, listOf(next)))
    }

    @Test
    fun staticOrbitsRemainDistinctAndDoNotFreezeAtAnArbitraryAnimationFrame() {
        val poses = AgentStatus.entries.map { status ->
            val pose = orbitPose(status, 0f, animate = false)
            assertEquals(pose, orbitPose(status, 11.5f, animate = false))
            pose
        }
        assertEquals(AgentStatus.entries.size, poses.distinct().size)
        val waiting = AgentStatus.WAITING_CONFIRMATION
        assertTrue(orbitPose(waiting, 1f, true).orbitScale > orbitPose(waiting, 0f, true).orbitScale)
        assertEquals(orbitPose(AgentStatus.COMPLETED, 0f, true), orbitPose(AgentStatus.COMPLETED, 1f, true))
    }

    @Test
    fun orbTap_approvesOnlyLowAndMediumRisk() {
        assertTrue(orbTapMayApprove(RiskLevel.LOW))
        assertTrue(orbTapMayApprove(RiskLevel.MEDIUM))
        assertFalse(orbTapMayApprove(RiskLevel.HIGH))
    }

    @Test
    fun httpGateway_sendsNothingWithoutAddressTokenAndTransport() = runTest {
        val noAddress = HttpAgentGateway(configProvider = { HubEndpointConfig(null) })
        val failure = noAddress.sendCommand("agent_1", "ping", CommandInputMode.TEXT).exceptionOrNull()
        assertEquals(TextKey.ERROR_HUB_NOT_CONFIGURED, (failure as CockpitException).text.key())

        // An address and a token are still not enough without a transport implementation.
        val noTransport = HttpAgentGateway(
            configProvider = { HubEndpointConfig("https://hub.example.com", HubCredentials { "token" }) }
        )
        assertTrue(noTransport.resolveConfirmation("a", "c", ConfirmationDecision.APPROVE, DecisionSource.PANEL_BUTTON).isFailure)
        assertTrue(noTransport.triggerImmediateConfirmationDemo(null).isFailure)
    }

    private fun UiText.key(): TextKey = (this as UiText.Res).key
}
