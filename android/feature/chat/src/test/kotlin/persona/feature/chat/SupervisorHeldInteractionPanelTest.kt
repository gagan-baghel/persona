package persona.feature.chat

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.width
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.DialogOption
import persona.core.contracts.Elicitation
import persona.core.contracts.Interaction
import persona.core.contracts.Question
import persona.core.contracts.QuestionOption
import persona.core.contracts.Resolution
import persona.core.contracts.ScreenDialog
import persona.core.contracts.SessionKey
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme

/**
 * A non-question card held by a task's supervisor (`isSupervisorHeld`, #17453) renders read-only
 * with the "Supervisor handling" notice, hides Allow/Deny/Approve/Reject/Hand back and inputs
 * (including in the full-screen sheet), and blocks submission; delegating questions and escalated
 * cards (`delegating == false`) remain answerable.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h1400dp", application = QuestionTestApplication::class)
class SupervisorHeldInteractionPanelTest {
    @get:Rule val rule = createComposeRule()

    private val heldPermission = Interaction(
        id = "ix_held_perm",
        machineId = "box",
        sessionId = "s1",
        kind = "permission",
        toolName = "Bash",
        toolInput = buildJsonObject { put("command", "rm -rf build") },
        delegating = true,
    )

    private val heldPlan = Interaction(
        id = "ix_held_plan",
        machineId = "box",
        sessionId = "s1",
        kind = "plan",
        plan = "1. Refactor interaction panel\n2. Run unit tests",
        delegating = true,
    )

    private val heldScreen = Interaction(
        id = "ix_held_screen",
        machineId = "box",
        sessionId = "s1",
        kind = "screen",
        dialog = ScreenDialog(
            question = "Do you want to proceed?",
            detail = "rmdir build",
            command = "rmdir build",
            options = listOf(DialogOption("1", "Yes"), DialogOption("2", "No")),
        ),
        delegating = true,
    )

    private val heldElicitation = Interaction(
        id = "ix_held_form",
        machineId = "box",
        sessionId = "s1",
        kind = "elicitation",
        elicitation = Elicitation(mode = "form", message = "Confirm deployment parameters"),
        delegating = true,
    )

    private fun show(interaction: Interaction, style: AppStyle = AppStyle.Glass): MutableList<Resolution> {
        val sent = mutableListOf<Resolution>()
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = style) {
                Column(Modifier.width(400.dp)) {
                    InteractionPanel(
                        requests = listOf(interaction),
                        machine = null,
                        maxHeight = 1200.dp,
                        busyId = null,
                        uncertainIds = emptySet(),
                        onResolve = { _, answer -> sent += answer },
                        onTerminal = {},
                        onOverlay = {},
                    )
                }
            }
        }
        rule.waitForIdle()
        return sent
    }

    @Test fun heldPermissionRendersReadOnlyWithoutAllowDenyOrHandBackInDockAndFullSheet() {
        val sent = show(heldPermission)
        rule.onNodeWithTag("interaction-supervisor-held").assertExists()
        rule.onNodeWithText("The task's supervisor decides this card. It will be passed to you if it needs you.", useUnmergedTree = true).assertExists()
        rule.onNodeWithText("rm -rf build", substring = true).assertExists()
        rule.onAllNodesWithTag("interaction-card-actions").assertCountEquals(0)
        rule.onAllNodesWithText("Allow").assertCountEquals(0)
        rule.onAllNodesWithText("Deny").assertCountEquals(0)
        rule.onAllNodesWithText("Hand back").assertCountEquals(0)
        rule.onAllNodesWithText("Deny reason (optional)").assertCountEquals(0)

        // Open full-screen sheet: still read-only with no action buttons.
        rule.onNodeWithContentDescription("Open full page").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("interaction-supervisor-held").assertExists()
        rule.onAllNodesWithTag("interaction-card-actions").assertCountEquals(0)
        rule.onAllNodesWithText("Allow").assertCountEquals(0)
        rule.onAllNodesWithText("Deny").assertCountEquals(0)
        rule.onAllNodesWithText("Hand back").assertCountEquals(0)
        assertTrue(sent.isEmpty())
    }

    @Test fun heldPlanRendersReadOnlyWithoutApproveOrRejectButtons() {
        val sent = show(heldPlan)
        rule.onNodeWithTag("interaction-supervisor-held").assertExists()
        rule.onAllNodesWithTag("interaction-card-actions").assertCountEquals(0)
        rule.onAllNodesWithText("Approve edits").assertCountEquals(0)
        rule.onAllNodesWithText("Send back").assertCountEquals(0)
        rule.onAllNodesWithText("Hand back").assertCountEquals(0)
        rule.onAllNodesWithText("Feedback for changes").assertCountEquals(0)
        assertTrue(sent.isEmpty())
    }

    @Test fun heldScreenRendersReadOnlyWithoutAllowDenyOrOptions() {
        val sent = show(heldScreen)
        rule.onNodeWithTag("interaction-supervisor-held").assertExists()
        rule.onNodeWithText("rmdir build", substring = true).assertExists()
        rule.onAllNodesWithTag("interaction-card-actions").assertCountEquals(0)
        rule.onAllNodesWithText("Allow").assertCountEquals(0)
        rule.onAllNodesWithText("Deny").assertCountEquals(0)
        rule.onAllNodesWithText("Hand back").assertCountEquals(0)
        assertTrue(sent.isEmpty())
    }

    @Test fun heldElicitationRendersReadOnlyWithoutFormButtons() {
        val sent = show(heldElicitation)
        rule.onNodeWithTag("interaction-supervisor-held").assertExists()
        rule.onNodeWithText("Confirm deployment parameters").assertExists()
        rule.onAllNodesWithTag("interaction-card-actions").assertCountEquals(0)
        assertTrue(sent.isEmpty())
    }

    @Test fun escalatedPermissionRestoresAllowAndDenyButtonsAndSubmits() {
        val escalated = heldPermission.copy(delegating = false)
        val sent = show(escalated)
        rule.onAllNodesWithTag("interaction-supervisor-held").assertCountEquals(0)
        rule.onNodeWithText("Allow").performClick()
        // Unrecognized or dangerous Bash command opens proportional confirmation before submitting (#26541).
        rule.onNodeWithTag("permission-confirm-submit").performClick()
        assertEquals(listOf(Resolution(allow = true)), sent)
    }

    @Test fun delegatingQuestionStaysAnswerableAndDoesNotShowSupervisorHeldNote() {
        val delegatingQuestion = Interaction(
            id = "ix_q",
            machineId = "box",
            sessionId = "s1",
            kind = "question",
            delegating = true,
            questions = listOf(Question(question = "Which branch?", options = listOf(QuestionOption("main"), QuestionOption("dev")))),
        )
        val sent = show(delegatingQuestion)
        rule.onAllNodesWithTag("interaction-supervisor-held").assertCountEquals(0)
        rule.onNodeWithText("Assistant is looking").assertExists()
        rule.onNodeWithText("1. main").performClick()
        assertEquals(listOf(Resolution(answers = mapOf("Which branch?" to "main"))), sent)
    }

    @Config(qualifiers = "zh-w400dp-h1400dp")
    @Test fun chineseSupervisorHeldNoteUsesLocalizedCopy() {
        show(heldPermission)
        rule.onNodeWithTag("interaction-supervisor-held").assertExists()
        rule.onNodeWithText("此请求由任务督办者决定，需要你处理时会转交给你。", useUnmergedTree = true).assertExists()
        rule.onAllNodesWithTag("interaction-card-actions").assertCountEquals(0)
    }

    @Config(qualifiers = "ja-w400dp-h1400dp")
    @Test fun japaneseSupervisorHeldNoteUsesLocalizedCopy() {
        show(heldPermission)
        rule.onNodeWithTag("interaction-supervisor-held").assertExists()
        rule.onNodeWithText("このカードはタスクの監督者が判断します。あなたの判断が必要なときは回されます。", useUnmergedTree = true).assertExists()
        rule.onAllNodesWithTag("interaction-card-actions").assertCountEquals(0)
    }

    @Test fun toDecideCardsExcludesSupervisorHeldButKeepsDelegatingQuestionAndEscalatedCard() {
        val taskKey = SessionKey("box", "worker")
        val heldTaskPerm = heldPermission.copy(id = "held_task", sessionId = "worker")
        val escalatedTaskPerm = heldPermission.copy(id = "escalated_task", sessionId = "worker", delegating = false)
        val delegatingQ = Interaction(id = "delegating_q", machineId = "box", sessionId = "worker", kind = "question", delegating = true)
        val cards = toDecideCards(
            own = listOf(heldPermission),
            requests = listOf(heldTaskPerm, escalatedTaskPerm, delegatingQ),
            taskKeys = setOf(taskKey),
        ) { "Build task" }
        assertEquals(listOf("delegating_q", "escalated_task"), cards.map { it.id })
    }
}
