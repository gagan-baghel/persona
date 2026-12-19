package persona.feature.chat

import androidx.compose.foundation.layout.Column
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assert
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.Resolution
import persona.core.contracts.SecondOpinionRequest
import persona.core.contracts.SecondOpinionResponse
import persona.core.contracts.SecondOpinionStatus
import persona.core.contracts.Session
import persona.core.contracts.SessionCapabilities
import persona.core.contracts.SessionKey
import persona.core.contracts.SessionReviewRequest
import persona.core.contracts.SessionReviewStartResponse
import persona.core.contracts.SessionReviewStateResponse
import persona.core.contracts.api.ChatAction
import persona.core.contracts.api.ChatActionResult
import persona.core.contracts.api.ChatActions
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.ReviewApi
import persona.core.designsystem.AssistantTrayEntry
import persona.core.designsystem.AssistantTrayTone
import persona.core.designsystem.JAction
import persona.core.designsystem.ModeTone
import persona.core.designsystem.PersonaPalette
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.mode

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w360dp-h800dp", application = QuestionTestApplication::class)
class AgentApprovalsAndModesUiTest {
    @get:Rule val rule = createComposeRule()

    private class RecordingChatActions : ChatActions {
        val actions = mutableListOf<ChatAction>()
        override suspend fun isMuted(session: Session) = false
        override suspend fun execute(session: Session, action: ChatAction): ChatActionResult {
            actions += action
            return ChatActionResult.Done
        }
        override suspend fun verify(session: Session, action: ChatAction): ChatActionResult = ChatActionResult.Done
    }

    private fun bashInteraction(id: String, command: String, always: Boolean = true) = Interaction(
        id = id,
        machineId = "mac",
        sessionId = "s1",
        kind = "permission",
        toolName = "Bash",
        toolInput = buildJsonObject { put("command", JsonPrimitive(command)) },
        alwaysHonored = always,
        alwaysLabel = if (always) "Always allow" else null,
    )

    @Test
    fun autoClassifierBannerSwitchesToAskFirstOnlineAndExplainsOffline() {
        val recorded = RecordingChatActions()
        val session = Session(
            machineId = "mac",
            sessionId = "s1",
            assistant = false,
            status = "running",
            permissionMode = "auto",
            capabilities = SessionCapabilities(modes = true, permissionModes = listOf("default", "auto")),
            turnError = "The server-side auto mode classifier gave no verdict (retryable).",
        )
        var connection by mutableStateOf(ConnectionState.Online)
        rule.setContent {
            val scope = rememberCoroutineScope()
            val resources = LocalResources.current
            val controls = remember { ChatChromeState(resources, recorded, scope, {}, {}) }
            PersonaTheme(reduceMotion = true) {
                AutoClassifierBannerHost(
                    session = session,
                    items = emptyList<Item>(),
                    controls = controls,
                    connection = connection,
                    readOnly = false,
                )
            }
        }
        rule.onNodeWithTag("chat-auto-classifier-banner").assertIsDisplayed()
        rule.onNodeWithTag("chat-auto-classifier-switch").assertIsDisplayed().performClick()
        rule.waitForIdle()
        assertEquals(listOf(ChatAction.Modes(permissionMode = "default")), recorded.actions)

        connection = ConnectionState.WaitingForNetwork
        rule.waitForIdle()
        rule.onAllNodesWithTag("chat-auto-classifier-switch").assertCountEquals(0)
        rule.onNodeWithTag("chat-auto-classifier-unavailable").assertIsDisplayed()

        rule.onNodeWithTag("chat-auto-classifier-dismiss").performClick()
        rule.waitForIdle()
        rule.onAllNodesWithTag("chat-auto-classifier-banner").assertCountEquals(0)
    }

    @Test
    fun readOnlyCommandUsesSemanticTitleAndApprovesInOneTapWithSecondaryLeaveToComputer() {
        val sent = mutableListOf<Resolution>()
        val ix = bashInteraction("ix-read", "find ~/docs -maxdepth 2 | sort")
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                InteractionPanel(
                    requests = listOf(ix),
                    machine = null,
                    maxHeight = 600.dp,
                    busyId = null,
                    uncertainIds = emptySet(),
                    onResolve = { _, res -> sent += res },
                    onTerminal = null,
                    onOverlay = {},
                )
            }
        }
        rule.onNodeWithText("Inspect local files.").assertIsDisplayed()
        rule.onNodeWithTag("permission-impact-local").assertIsDisplayed()
        rule.onNodeWithTag("approval-leave-to-computer")
            .assertIsDisplayed()
            .assertIsEnabled()
            .assert(
                SemanticsMatcher("has dismiss hint") { node ->
                    node.config.getOrElse(SemanticsProperties.StateDescription) { "" }
                        .contains("terminal", ignoreCase = true)
                },
            )
        rule.onNodeWithText("Allow").performClick()
        rule.waitForIdle()
        assertEquals(1, sent.size)
        assertEquals(true, sent.single().allow)
    }

    @Test
    fun dangerousPushHidesAlwaysAllowAndRequiresTwoTapConfirmation() {
        val sent = mutableListOf<Resolution>()
        val ix = bashInteraction("ix-push", "git push origin main", always = true)
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                InteractionPanel(
                    requests = listOf(ix),
                    machine = null,
                    maxHeight = 600.dp,
                    busyId = null,
                    uncertainIds = emptySet(),
                    onResolve = { _, res -> sent += res },
                    onTerminal = null,
                    onOverlay = {},
                )
            }
        }
        rule.onNodeWithText("Push Git changes to a remote repository.").assertIsDisplayed()
        rule.onNodeWithTag("permission-impact-warning").assertIsDisplayed()
        rule.onAllNodesWithText("Always allow").assertCountEquals(0)

        // First tap opens confirmation bar without resolving.
        rule.onNodeWithText("Allow").performClick()
        rule.waitForIdle()
        assertEquals(0, sent.size)
        rule.onNodeWithTag("permission-confirm-bar").assertIsDisplayed()

        // Cancel returns to Allow without resolving.
        rule.onNodeWithTag("permission-confirm-cancel").performClick()
        rule.waitForIdle()
        assertEquals(0, sent.size)
        rule.onAllNodesWithTag("permission-confirm-bar").assertCountEquals(0)

        // Second flow confirms and submits resolution.
        rule.onNodeWithText("Allow").performClick()
        rule.onNodeWithTag("permission-confirm-submit").performClick()
        rule.waitForIdle()
        assertEquals(1, sent.size)
        assertEquals(true, sent.single().allow)
    }

    @Test
    fun leaveToComputerSecondaryButtonDispatchesDismissResolution() {
        val sent = mutableListOf<Resolution>()
        val ix = bashInteraction("ix-dismiss", "npm test")
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                InteractionPanel(
                    requests = listOf(ix),
                    machine = null,
                    maxHeight = 600.dp,
                    busyId = null,
                    uncertainIds = emptySet(),
                    onResolve = { _, res -> sent += res },
                    onTerminal = null,
                    onOverlay = {},
                )
            }
        }
        rule.onNodeWithText("Run tests or checks.").assertIsDisplayed()
        rule.onNodeWithTag("approval-leave-to-computer").performClick()
        rule.waitForIdle()
        assertEquals(1, sent.size)
        assertEquals(true, sent.single().dismiss)
    }

    @OptIn(ExperimentalCoroutinesApi::class)
    @Test
    fun sessionReviewMenuShowsCalmNotGitRequirementAndNeverRendersCheckErrorAsMenuItem() = runTest {
        val keyNotGit = SessionKey("mac", "not-git")
        val keyCheckError = SessionKey("mac", "check-err")
        val api = object : ReviewApi {
            override suspend fun getSessionReviewState(machine: String, session: String): SessionReviewStateResponse =
                when (session) {
                    "not-git" -> SessionReviewStateResponse(running = false, hasChanges = false, notGitRepo = true)
                    else -> throw IllegalStateException("internal probe timeout 503")
                }

            override suspend fun startSessionReview(
                machine: String,
                session: String,
                request: SessionReviewRequest,
            ): SessionReviewStartResponse = throw IllegalStateException("reviewer unavailable")

            override suspend fun getSecondOpinionStatus(manager: String?): SecondOpinionStatus = SecondOpinionStatus()
            override suspend fun requestSecondOpinion(request: SecondOpinionRequest, manager: String?): SecondOpinionResponse =
                throw UnsupportedOperationException()
        }
        val controller = SessionReviewMenuController(api, this)
        controller.refresh(keyNotGit)
        controller.refresh(keyCheckError)
        advanceUntilIdle()

        var notGitActions: List<JAction> = emptyList()
        var errorActions: List<JAction> = emptyList()
        val notices = mutableListOf<String>()

        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                notGitActions = sessionReviewMenuActions(
                    session = Session("mac", "not-git", status = "idle"),
                    controller = controller,
                    pendingInteractions = emptyList(),
                    online = true,
                    onNotice = { notices += it },
                    onOpenPicker = {},
                )
                errorActions = sessionReviewMenuActions(
                    session = Session("mac", "check-err", status = "idle"),
                    controller = controller,
                    pendingInteractions = emptyList(),
                    online = true,
                    onNotice = { notices += it },
                    onOpenPicker = {},
                )
            }
        }
        rule.waitForIdle()

        // not_git_repo == true -> calm disabled requirement.
        assertEquals(1, notGitActions.size)
        assertFalse(notGitActions.single().enabled)
        assertEquals("Requires a Git repository", notGitActions.single().subtitle)

        // Unexpected GET check error -> NEVER rendered as menu subtitle; item stays enabled so tapping reports start failure.
        assertEquals(1, errorActions.size)
        assertTrue(errorActions.single().enabled)
        assertNull(errorActions.single().subtitle)
        errorActions.single().onClick()
        advanceUntilIdle()
        assertTrue(notices.any { it.contains("Couldn't start the review", ignoreCase = true) || it.contains("reviewer unavailable", ignoreCase = true) })
    }

    @Test
    fun fullAccessBadgeIsCalmNeutralAtRestAndDangerOnlyWhenPending() {
        val runningBypass = Session("mac", "s1", status = "running", permissionMode = SessionModes.BYPASS, bypassPending = false)
        val pendingBypass = runningBypass.copy(permissionMode = "default", bypassPending = true)
        assertEquals(ModeTone.AllowsAll, SessionModes.headerTone(runningBypass))
        assertEquals(ModeTone.AllowsAllPending, SessionModes.headerTone(pendingBypass))

        var capturedPalette: PersonaPalette? = null
        // Explained tray entry carries hint in stateDescription.
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                capturedPalette = PersonaTheme.palette
                Column {
                    AssistantTrayEntry(
                        label = "Needs you",
                        count = 0,
                        tone = AssistantTrayTone.Pending,
                        expanded = false,
                        description = "Collapsed",
                        onClick = {},
                        modifier = Modifier.testTag("tray-needs-empty"),
                        hint = "Nothing waiting for your answer right now",
                    )
                }
            }
        }
        rule.waitForIdle()
        val palette = capturedPalette!!
        val atRest = palette.mode(ModeTone.AllowsAll)
        val pending = palette.mode(ModeTone.AllowsAllPending)
        assertEquals(palette.ink2, atRest.dot)
        assertNotEquals(palette.danger.dot, atRest.dot)
        assertEquals(palette.danger.dot, pending.dot)

        rule.onNodeWithTag("tray-needs-empty").assert(
            SemanticsMatcher("includes tray hint") { node ->
                node.config.getOrElse(SemanticsProperties.StateDescription) { "" }
                    .contains("Nothing waiting for your answer")
            },
        )
    }
}
