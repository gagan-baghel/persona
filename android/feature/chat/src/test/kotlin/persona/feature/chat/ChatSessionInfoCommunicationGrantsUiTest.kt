package persona.feature.chat

import android.content.Context
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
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
import persona.core.contracts.Session
import persona.core.contracts.SessionInfo
import persona.core.contracts.StandingAuthorization
import persona.core.contracts.StandingAuthorizationList
import persona.core.contracts.api.ChatAction
import persona.core.contracts.api.ChatActionResult
import persona.core.contracts.api.ChatActions
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi")
class ChatSessionInfoCommunicationGrantsUiTest {
    @get:Rule
    val rule = createComposeRule()

    private fun grant(id: String, machineId: String, sessionId: String, topic: String) = StandingAuthorization(
        id = id,
        actions = listOf("send"),
        source = "Main chat",
        reversible = true,
        messages = MessageAuthorization(
            channel = "larkcli",
            identity = "bot",
            delegation = AgentCommunicationScope(
                machineId = machineId,
                sessionId = sessionId,
                recipients = listOf("oc_qa_group"),
                topic = topic,
                expiresAt = "2026-12-20T12:00:00Z",
                allowGroups = true,
                allowEveryone = false,
            ),
        ),
    )

    private fun fakeActions(
        grants: MutableList<StandingAuthorization>,
        revoked: MutableList<String>,
    ): ChatActions = object : ChatActions {
        override suspend fun isMuted(session: Session) = false
        override suspend fun execute(session: Session, action: ChatAction) = ChatActionResult.Done
        override suspend fun verify(session: Session, action: ChatAction) = ChatActionResult.Done
        override suspend fun info(session: Session) = SessionInfo(sessionId = session.sessionId, cwd = "/code/persona")
        override suspend fun standingAuthorizations(session: Session) = StandingAuthorizationList(1, grants.toList())
        override suspend fun revokeStandingAuthorization(session: Session, id: String) {
            revoked += id
            grants.removeAll { it.id == id }
        }
    }

    @Test
    fun matchesExactMachineAndSessionStrippingNamespaceAndRevokesWithConfirmation() {
        val grants = mutableListOf(
            grant("sa_exact", machineId = "mac-mini", sessionId = "sess-7", topic = "Exact agent scope"),
            grant("sa_other_machine", machineId = "linux-box", sessionId = "sess-7", topic = "Wrong machine scope"),
        )
        val revoked = mutableListOf<String>()
        val actions = fakeActions(grants, revoked)
        val session = Session(machineId = "mac-mini~g0a1b2c3d", sessionId = "sess-7", assistant = false)
        val machine = Machine(id = "mac-mini~g0a1b2c3d", name = "Mac Mini")
        val res = ApplicationProvider.getApplicationContext<Context>().resources

        rule.setContent {
            val scope = rememberCoroutineScope()
            val chrome = ChatChromeState(res, actions, scope, refresh = {}, onClosed = {})
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                ChatSessionInfoSheet(session = session, machine = machine, state = chrome, onDismiss = {})
            }
        }

        rule.waitUntil(5_000) {
            rule.onAllNodes(hasTestTag("session-info-agent-comm-header")).fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNodeWithText("Exact agent scope").assertIsDisplayed()
        rule.onNodeWithText("oc_qa_group").assertIsDisplayed()
        rule.onNodeWithText("Mac Mini / sess-7").assertIsDisplayed()
        assertTrue(rule.onAllNodes(hasTestTag("agent-comm-grant-card-sa_other_machine")).fetchSemanticsNodes().isEmpty())

        // Cancel must not revoke.
        rule.onNodeWithTag("agent-comm-revoke-sa_exact").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Revoke communication grant?").assertIsDisplayed()
        rule.onNodeWithText("Cancel").performClick()
        rule.waitForIdle()
        assertTrue(revoked.isEmpty())

        // Confirm revokes and clears the section.
        rule.onNodeWithTag("agent-comm-revoke-sa_exact").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Revoke grant").performClick()
        rule.waitUntil(5_000) { revoked == listOf("sa_exact") }
        rule.waitUntil(5_000) {
            rule.onAllNodes(hasTestTag("session-info-agent-comm-header")).fetchSemanticsNodes().isEmpty()
        }
        assertEquals(listOf("sa_exact"), revoked)
    }

    @Test
    fun hidesSectionForAssistantSessionAndNonMatchingAgentSession() {
        val grants = mutableListOf(
            grant("sa_exact", machineId = "mac-mini", sessionId = "sess-7", topic = "Exact agent scope"),
        )
        val actions = fakeActions(grants, mutableListOf())
        val assistantSession = Session(machineId = "mac-mini", sessionId = "sess-7", assistant = true)
        val res = ApplicationProvider.getApplicationContext<Context>().resources

        rule.setContent {
            val scope = rememberCoroutineScope()
            val chrome = ChatChromeState(res, actions, scope, refresh = {}, onClosed = {})
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                ChatSessionInfoSheet(session = assistantSession, machine = null, state = chrome, onDismiss = {})
            }
        }

        rule.waitForIdle()
        assertTrue(rule.onAllNodes(hasTestTag("session-info-agent-comm-header")).fetchSemanticsNodes().isEmpty())
    }
}
