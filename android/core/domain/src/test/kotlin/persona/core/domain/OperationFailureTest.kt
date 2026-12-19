package persona.core.domain

import org.junit.Assert.*
import org.junit.Test

class OperationFailureTest {
    @Test fun knowledgeConfigurationIsNotANetworkFailure() {
        for ((code, reason, action) in listOf(
            Triple("kb_disabled", FailureReason.KnowledgeDisabled, FailureAction.None),
            Triple("kb_unavailable", FailureReason.KnowledgeUnavailable, FailureAction.Retry),
            Triple("kb_read_only", FailureReason.KnowledgeReadOnly, FailureAction.None),
        )) {
            val failure = mapOperationFailure(code, null, true)
            assertEquals(reason, failure.reason)
            assertEquals(action, failure.action)
            assertFalse(failure.offline)
        }
    }

    @Test fun deliveryEvidenceAndTerminalCodesDetermineRecovery() {
        assertEquals(OperationFailure(FailureReason.AgentStopped, FailureAction.OpenTerminal),
            mapOperationFailure("agent_stopped", "none", true))
        assertEquals(FailureAction.Verify, mapOperationFailure("input_draft", "unknown", true).action)
        assertEquals(FailureAction.Verify, mapOperationFailure(null, "yes", true).action)
        assertEquals(FailureAction.OpenTerminal, mapOperationFailure("input_draft", "none", true).action)
        assertEquals(FailureAction.Verify, mapOperationFailure("stale_session", "none", true).action)
        assertEquals(FailureAction.PairAgain, mapOperationFailure("device_revoked", "unknown", true).action)
        assertEquals(FailureAction.UpdateHub, mapOperationFailure("incompatible", "none", true).action)
        assertEquals(FailureAction.None, mapOperationFailure("future_code", "none", false).action)
        assertEquals(FailureAction.Retry, mapOperationFailure("future_code", "none", true).action)
        assertEquals(FailureReason.NotDelivered, mapOperationFailure("no_network", null, true, FailureCategory.Network).reason)
        assertEquals(FailureAction.Verify, mapOperationFailure(null, null, true, FailureCategory.Network).action)
    }

    @Test fun nodeReconnectingAndAssistantInDoubtMapToDedicatedNonHubFailureReasons() {
        val reconnecting = mapOperationFailure("node_reconnecting", "none", retryable = true)
        assertEquals(FailureReason.ComputerReconnecting, reconnecting.reason)
        assertEquals(FailureAction.Retry, reconnecting.action)
        assertFalse(reconnecting.offline)

        val offline = mapOperationFailure("node_unreachable", "none", retryable = true)
        assertEquals(FailureReason.ComputerOffline, offline.reason)
        assertEquals(FailureAction.WakeComputer, offline.action)
        assertFalse(offline.offline)

        val inDoubtUnknown = mapOperationFailure("assistant_in_doubt", "unknown", retryable = false)
        assertEquals(FailureReason.Unknown, inDoubtUnknown.reason)
        assertEquals(FailureAction.Verify, inDoubtUnknown.action)

        // Even when delivered is omitted, assistant_in_doubt never invites blind retry.
        val inDoubtOmitted = mapOperationFailure("assistant_in_doubt", null, retryable = true)
        assertEquals(FailureReason.Unknown, inDoubtOmitted.reason)
        assertEquals(FailureAction.Verify, inDoubtOmitted.action)
    }
}
