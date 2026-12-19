package persona.feature.settings

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsOff
import androidx.compose.ui.test.assertIsOn
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.AgentCommunicationScope
import persona.core.contracts.Machine
import persona.core.contracts.MessageAuthorization
import persona.core.contracts.OutboundApprovalResult
import persona.core.contracts.OutboundApprovalStatus
import persona.core.contracts.OutboundMessagesState
import persona.core.contracts.OutboundMessagesUnsupportedException
import persona.core.contracts.StandingAuthorization
import persona.core.contracts.StandingAuthorizationList
import persona.core.contracts.api.StandingAuthorizationsSource
import persona.core.designsystem.AppStyle
import persona.core.designsystem.InWindowLayerHost
import persona.core.designsystem.InWindowLayers
import persona.core.designsystem.LocalInWindowLayers
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class AgentCommunicationSettingsUiTest {
    @get:Rule
    val rule = createComposeRule()

    private val machines = listOf(Machine(id = "studio-mac", name = "Studio Mac"))

    private fun sampleGrant(id: String = "sa_comm_1") = StandingAuthorization(
        id = id,
        actions = listOf("send"),
        quote = "Coordinate release updates in the team room until 20:00.",
        source = "Main conversation",
        grantedAt = "2026-12-14T08:00:00Z",
        reversible = true,
        messages = MessageAuthorization(
            channel = "larkcli",
            target = "agent_communication",
            scenario = "assistant_message",
            identity = "user",
            delegation = AgentCommunicationScope(
                machineId = "studio-mac",
                sessionId = "sess-release-01",
                todoId = "todo-release-42",
                recipients = listOf("oc_release_room", "ou_qa_lead"),
                topic = "Coordinate release sign-off with QA",
                expiresAt = "2026-12-20T12:00:00Z",
                allowGroups = true,
                allowEveryone = false,
            ),
        ),
    )

    private class FakeSource(
        var enabled: Boolean = false,
        var supported: Boolean = true,
        var grants: MutableList<StandingAuthorization> = mutableListOf(),
    ) : StandingAuthorizationsSource {
        val toggleRequests = mutableListOf<Boolean>()
        val revokedIds = mutableListOf<String>()
        var nextPollStatus: OutboundApprovalStatus = OutboundApprovalStatus.Pending
        private var pendingApprovalId: String? = null

        override suspend fun list(): StandingAuthorizationList = StandingAuthorizationList(1, grants.toList())

        override suspend fun revoke(id: String) {
            revokedIds += id
            grants.removeAll { it.id == id }
        }

        override suspend fun outboundMessages(): OutboundMessagesState {
            if (!supported) throw OutboundMessagesUnsupportedException()
            return OutboundMessagesState(
                identity = "bot",
                agentCommunication = enabled,
                approvalId = pendingApprovalId,
            )
        }

        override suspend fun setAgentCommunication(enabled: Boolean): OutboundApprovalResult {
            if (!supported) throw OutboundMessagesUnsupportedException()
            toggleRequests += enabled
            pendingApprovalId = "ix_outbound_settings_1"
            return OutboundApprovalResult(OutboundApprovalStatus.Pending, pendingApprovalId)
        }

        override suspend fun outboundApprovalStatus(approvalId: String): OutboundApprovalStatus {
            if (!supported) throw OutboundMessagesUnsupportedException()
            if (nextPollStatus == OutboundApprovalStatus.Approved) {
                enabled = toggleRequests.lastOrNull() ?: enabled
                pendingApprovalId = null
            } else if (nextPollStatus != OutboundApprovalStatus.Pending) {
                pendingApprovalId = null
            }
            return nextPollStatus
        }
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi")
    fun defaultOffSwitchRequestsOwnerConfirmationAndRevokeDialogGuardsRevocation() {
        val source = FakeSource(enabled = false, grants = mutableListOf(sampleGrant()))
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                StandingAuthorizationsPage(source, machines, onBack = {})
            }
        }

        rule.waitUntil(5_000) {
            rule.onAllNodes(hasTestTag("agent-comm-switch")).fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNodeWithTag("agent-comm-switch").assertIsOff()

        // Toggling off -> on creates a pending approval card without optimistically flipping the switch.
        rule.onNodeWithTag("agent-comm-switch").performClick()
        rule.waitUntil(5_000) {
            rule.onAllNodes(hasTestTag("agent-comm-pending-notice")).fetchSemanticsNodes().isNotEmpty()
        }
        assertEquals(listOf(true), source.toggleRequests)
        rule.onNodeWithTag("agent-comm-switch").assertIsOff()

        // Once approved on the server, checking status syncs the authoritative enabled state.
        source.nextPollStatus = OutboundApprovalStatus.Approved
        rule.onNodeWithText("Check status").performClick()
        rule.waitUntil(5_000) {
            runCatching { rule.onNodeWithTag("agent-comm-switch").assertIsOn(); true }.getOrDefault(false)
        }

        // Scroll to the full communication grant scope card and verify key details are shown.
        rule.onNodeWithTag("standing-list").performScrollToNode(hasTestTag("agent-comm-revoke-sa_comm_1"))
        rule.onNodeWithText("Coordinate release sign-off with QA", substring = true).assertIsDisplayed()
        rule.onNodeWithText("oc_release_room").assertIsDisplayed()
        rule.onNodeWithText("Studio Mac / sess-release-01").assertIsDisplayed()

        // Click Revoke -> dialog opens; Cancel must NOT call revoke.
        rule.onNodeWithTag("agent-comm-revoke-sa_comm_1").performClick()
        rule.waitForIdle()
        rule.onNode(isDialog()).assertIsDisplayed()
        rule.onNodeWithText("Cancel").performClick()
        rule.waitForIdle()
        assertTrue(source.revokedIds.isEmpty())

        // Click Revoke -> Confirm calls revoke and removes the grant.
        rule.onNodeWithTag("agent-comm-revoke-sa_comm_1").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Revoke grant").performClick()
        rule.waitUntil(5_000) { source.revokedIds == listOf("sa_comm_1") }
        rule.waitUntil(5_000) {
            rule.onAllNodes(hasTestTag("agent-comm-grant-card-sa_comm_1")).fetchSemanticsNodes().isEmpty()
        }
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi")
    fun olderHubWithoutOutboundEndpointDegradesSilently() {
        val source = FakeSource(supported = false, grants = mutableListOf())
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                StandingAuthorizationsPage(source, machines, onBack = {})
            }
        }
        rule.waitUntil(5_000) {
            rule.onAllNodes(hasTestTag("standing-empty")).fetchSemanticsNodes().isNotEmpty()
        }
        assertTrue(rule.onAllNodes(hasTestTag("agent-comm-switch")).fetchSemanticsNodes().isEmpty())
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi")
    fun capture360dpEnglishLightShots() {
        capture360dpShots(
            prefix = "en-light",
            darkTheme = false,
            expectedTopic = "Coordinate release sign-off with QA",
            expectedConfirm = "Revoke grant",
        )
    }

    @Test
    @Config(sdk = [35], qualifiers = "zh-w360dp-h900dp-xhdpi")
    fun capture360dpChineseDarkShots() {
        capture360dpShots(
            prefix = "zh-dark",
            darkTheme = true,
            expectedTopic = "Coordinate release sign-off with QA",
            expectedConfirm = "撤销授权",
        )
    }

    private fun capture360dpShots(
        prefix: String,
        darkTheme: Boolean,
        expectedTopic: String,
        expectedConfirm: String,
    ) {
        val source = FakeSource(enabled = false, grants = mutableListOf(sampleGrant()))
        rule.setContent {
            val layers = remember { InWindowLayers() }
            PersonaTheme(style = AppStyle.Glass, darkTheme = darkTheme, reduceMotion = true) {
                CompositionLocalProvider(LocalInWindowLayers provides layers) {
                    Box(
                        Modifier
                            .width(360.dp)
                            .height(800.dp)
                            .background(PersonaTheme.palette.background)
                            .testTag("shot-root"),
                    ) {
                        Box(Modifier.fillMaxSize()) {
                            StandingAuthorizationsPage(source, machines, onBack = {})
                        }
                        InWindowLayerHost(layers)
                    }
                }
            }
        }

        rule.waitUntil(5_000) {
            rule.onAllNodes(hasTestTag("agent-comm-switch")).fetchSemanticsNodes().isNotEmpty() &&
                rule.onAllNodes(hasText(expectedTopic, substring = true)).fetchSemanticsNodes().isNotEmpty()
        }
        rule.waitForIdle()
        val outDir = shotOutputDir()
        savePng(outDir, "$prefix-settings-toggle.png", rule.onNodeWithTag("shot-root").captureToImage().asAndroidBitmap())

        // Scroll to the Revoke button on the scope card and open the owner confirmation dialog.
        rule.onNodeWithTag("standing-list").performScrollToNode(hasTestTag("agent-comm-revoke-sa_comm_1"))
        rule.onNodeWithTag("agent-comm-revoke-sa_comm_1").performClick()
        rule.waitUntil(5_000) {
            rule.onAllNodes(hasText(expectedConfirm)).fetchSemanticsNodes().isNotEmpty()
        }
        rule.waitForIdle()
        savePng(outDir, "$prefix-scope-revoke.png", rule.onNodeWithTag("shot-root").captureToImage().asAndroidBitmap())
    }

    private fun shotOutputDir(): File {
        val configured = System.getenv("PERSONA_AGENT_COMM_SHOTS_DIR")?.trim()?.takeIf(String::isNotEmpty)
            ?: System.getProperty("persona.agentCommShotsDir")?.trim()?.takeIf(String::isNotEmpty)
        return File(configured ?: "build/reports/tests/agent-comm-grants-shots").also { it.mkdirs() }
    }

    private fun savePng(dir: File, filename: String, bitmap: Bitmap) {
        assertTrue(bitmap.width > 0 && bitmap.height > 0)
        File(dir, filename).outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }
}
