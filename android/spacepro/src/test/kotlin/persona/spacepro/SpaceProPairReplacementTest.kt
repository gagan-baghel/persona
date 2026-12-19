package persona.spacepro

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ConnectionState
import persona.spacepro.pairing.PairingInputParser
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.WorkspaceMode

class SpaceProPairReplacementTest {
    private val loopback = requireNotNull(PairingInputParser.parse("http://127.0.0.1:18660", "sample-code"))

    @Test
    fun initialQrPairingCanStartWithoutReplaceConfirmation() {
        val controller = SpatialAppController()
        assertFalse(controller.queueReplacementIfPaired(loopback, hasStoredHub = false))
        assertNull(controller.state.value.pendingPairLinkConfirmation)
    }

    @Test
    fun storedHubRequiresConfirmationAndIncomingLinksCannotSwapThePrompt() {
        val controller = SpatialAppController()
        assertTrue(controller.queueReplacementIfPaired(loopback, hasStoredHub = true))
        val other = requireNotNull(PairingInputParser.parse("https://hub.example.com", "another-code"))
        assertTrue(controller.queueReplacementIfPaired(other, hasStoredHub = true))
        val prompt = controller.state.value
        assertEquals(loopback.url, prompt.pendingPairLinkConfirmation)
        assertTrue(prompt.settingsOpen)
        assertTrue(prompt.pairingLinkInput.isBlank())
        assertTrue(prompt.pairingTokenInput.isBlank())
        controller.dismissPendingPairLink()
        assertNull(controller.state.value.pendingPairLinkConfirmation)
        assertTrue(controller.queueReplacementIfPaired(other, hasStoredHub = true))
        assertEquals(other.url, controller.state.value.pendingPairLinkConfirmation)
    }

    @Test
    fun liveHubRequiresConfirmationEvenIfStorageIsUnavailable() {
        val controller = SpatialAppController()
        val live = WorkspaceMode.Live("https://hub.example.com", "example", ConnectionState.Connecting)
        controller.seedTestStateForTest(SpatialUiState(workspaceMode = live))
        assertTrue(controller.queueReplacementIfPaired(loopback, hasStoredHub = false))
        assertEquals(live, controller.state.value.workspaceMode)
    }
}
