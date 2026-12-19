package persona.feature.agents

import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Interaction
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.domain.answer.AnswerAction
import persona.core.domain.answer.AnswerDraft
import java.time.Instant

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h1400dp")
class SupervisorHeldRequestCardTest {
    @get:Rule val rule = createComposeRule()
    private val now = Instant.parse("2026-12-09T02:00:00Z")

    private val heldPermission = Interaction(
        id = "ix_held_agent_perm",
        machineId = "m1",
        sessionId = "s1",
        sessionTitle = "Worker Agent",
        kind = "permission",
        toolName = "Bash",
        toolInput = buildJsonObject { put("command", "gradle test") },
        delegating = true,
    )

    @Test fun requestCardShowsSupervisorHeldAndHidesAllowDeny() {
        val answers = mutableListOf<Pair<AnswerAction, AnswerDraft>>()
        rule.setContent {
            PersonaTheme(style = AppStyle.Board, darkTheme = false, reduceMotion = true) {
                RequestCard(
                    request = heldPermission,
                    machine = "Workstation",
                    metadata = AgentsMetadata(),
                    now = now,
                    online = true,
                    delivery = null,
                    onOpen = {},
                    onAnswer = { _, action, draft, _ -> answers += action to draft },
                )
            }
        }
        rule.onNodeWithTag("interaction-supervisor-held").assertExists()
        rule.onAllNodesWithText("Allow").assertCountEquals(0)
        rule.onAllNodesWithText("Deny").assertCountEquals(0)
        assertTrue(answers.isEmpty())
    }

    @Test fun glassNeedsYouCardShowsSupervisorHeldAndHidesAllowDeny() {
        val answers = mutableListOf<Pair<AnswerAction, AnswerDraft>>()
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                GlassNeedsYouCardRow(
                    request = heldPermission,
                    machine = "Workstation",
                    now = now,
                    online = true,
                    delivery = null,
                    showsPlace = true,
                    onOpen = {},
                    onAnswer = { _, action, draft, _ -> answers += action to draft },
                )
            }
        }
        rule.onNodeWithTag("interaction-supervisor-held").assertExists()
        rule.onAllNodesWithText("Allow").assertCountEquals(0)
        rule.onAllNodesWithText("Deny").assertCountEquals(0)
        assertTrue(answers.isEmpty())
    }

    @Test fun escalatedRequestCardRestoresAllowButton() {
        val answers = mutableListOf<AnswerAction>()
        rule.setContent {
            PersonaTheme(style = AppStyle.Board, darkTheme = false, reduceMotion = true) {
                RequestCard(
                    request = heldPermission.copy(delegating = false),
                    machine = "Workstation",
                    metadata = AgentsMetadata(),
                    now = now,
                    online = true,
                    delivery = null,
                    onOpen = {},
                    onAnswer = { _, action, _, _ -> answers += action },
                )
            }
        }
        rule.onAllNodesWithTag("interaction-supervisor-held").assertCountEquals(0)
        rule.onNodeWithText("Allow").performClick()
        assertEquals(listOf(AnswerAction.Allow), answers)
    }
}
