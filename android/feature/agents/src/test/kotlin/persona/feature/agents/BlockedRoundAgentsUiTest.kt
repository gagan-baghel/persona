package persona.feature.agents

import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertTextContains
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.SessionKey
import persona.core.contracts.TodoAsk
import persona.core.contracts.api.CoreTasksApi
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.generated.MachineID
import persona.core.contracts.generated.SessionID
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TodoAskAnswer
import persona.core.contracts.generated.TodoAskAnswerOutcome
import persona.core.contracts.generated.TodoAskAnswered
import persona.core.contracts.generated.TodoDecisionOption
import persona.core.contracts.generated.TodoDecisionTerminal
import persona.core.designsystem.PersonaTheme
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.feature.agents.taskskernel.CoreTaskAskCard
import persona.feature.agents.taskskernel.CoreTaskAskCardHost
import persona.feature.agents.taskskernel.CoreTaskDetailOverlayState
import persona.feature.agents.taskskernel.CoreTasksController

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w360dp-h800dp-xhdpi")
class BlockedRoundAgentsUiTest {
    @get:Rule val rule = createComposeRule()

    @Test fun coreTaskAskCardBlockedRoundHidesOptionsAndCustomReplyAndInvokesOnlyBlockedActions() {
        val chosen = "**Ryokan** `Hanami`"
        val askedAt = "2026-12-10T09:00:00Z"
        val ask = TodoAsk(
            outcome = "decide",
            verdict = "Which ryokan?",
            question = "Which ryokan should we book?",
            askedAt = askedAt,
            recommend = chosen,
            options = listOf(
                TodoDecisionOption(label = chosen, leadsTo = "Books Hanami"),
                TodoDecisionOption(label = "Kaede", leadsTo = "Books Kaede"),
            ),
            delivery = "blocked",
            chosen = chosen,
            resumeTerminal = TodoDecisionTerminal(MachineID("m-1"), SessionID("s-1")),
        )
        val askAnswers = mutableListOf<Pair<String, TodoAskAnswer>>()
        var terminalClicks = 0

        rule.setContent {
            PersonaTheme {
                CoreTaskAskCard(
                    ask = ask,
                    canWrite = true,
                    canDismiss = true,
                    busy = false,
                    onAccept = {},
                    onAnswerAsk = { id, input -> askAnswers += id to input },
                    onAnswerAskText = { _, _ -> false },
                    onDismissDecision = {},
                    onOpenTerminal = { terminalClicks++ },
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("core-detail-ask-blocked-chosen").assertIsDisplayed().assertTextContains(chosen, substring = true)
        // Regular option buttons, fixed responses, decide later, and free-text reply MUST NOT exist.
        rule.onNodeWithTag("core-detail-ask-option-0").assertDoesNotExist()
        rule.onNodeWithTag("core-detail-ask-option-1").assertDoesNotExist()
        rule.onNodeWithTag("core-detail-ask-decide-yourself").assertDoesNotExist()
        rule.onNodeWithTag("core-detail-ask-explain-first").assertDoesNotExist()
        rule.onNodeWithTag("core-detail-ask-not-what-i-asked").assertDoesNotExist()
        rule.onNodeWithTag("core-detail-ask-dismiss").assertDoesNotExist()
        rule.onNodeWithTag("core-detail-ask-reply-input").assertDoesNotExist()

        rule.onNodeWithTag("core-detail-ask-blocked-send-again").assertIsDisplayed().performClick()
        rule.onNodeWithTag("core-detail-ask-blocked-open-terminal").assertIsDisplayed().performClick()
        rule.onNodeWithTag("core-detail-ask-blocked-dont-handle").assertIsDisplayed().performClick()

        assertEquals(1, terminalClicks)
        assertEquals(2, askAnswers.size)
        assertEquals("todo:decision@$askedAt", askAnswers[0].first)
        assertEquals(TodoAskAnswer(option = chosen), askAnswers[0].second)
        assertEquals("todo:decision@$askedAt", askAnswers[1].first)
        assertEquals(TodoAskAnswer(outcome = TodoAskAnswerOutcome.DECLINE), askAnswers[1].second)
    }

    @Test fun coreTaskAskCardHostCapturesRecordedRefusalWithDialogAndTerminal() {
        val chosen = "**Ryokan** `Hanami`"
        val askedAt = "2026-12-10T09:00:00Z"
        val ask = TodoAsk(
            outcome = "decide",
            verdict = "Which ryokan?",
            question = "Which ryokan should we book?",
            askedAt = askedAt,
            options = listOf(
                TodoDecisionOption(label = chosen),
                TodoDecisionOption(label = "Kaede"),
            ),
        )
        val fakeApi = object : CoreTasksApi {
            override suspend fun answerAsk(
                address: TaskAddress,
                askId: String,
                input: TodoAskAnswer,
                operationId: String,
            ): TodoAskAnswered {
                throw HubFailure(
                    kind = HubError.Server,
                    message = "Terminal dialog open",
                    status = 409,
                    code = "delivery_blocked",
                    retryable = false,
                    delivered = "none",
                    dialog = "Trust workspace?",
                    recorded = true,
                    machineId = "m-ref",
                    sessionId = "s-ref",
                )
            }
            override suspend fun list(
                manager: TaskManagerID,
                query: persona.core.contracts.api.CoreTaskQuery,
                cursor: persona.core.contracts.generated.TaskPageCursor?,
                ifNoneMatch: String?,
            ) = error("unused")
            override suspend fun revision(
                manager: TaskManagerID,
                ifNoneMatch: persona.core.contracts.api.TaskRevision?,
            ) = error("unused")
            override suspend fun detail(address: TaskAddress) = error("unused")
            override suspend fun timeline(address: TaskAddress) = error("unused")
            override suspend fun image(address: TaskAddress, imageId: String) = ByteArray(0)
            override suspend fun create(manager: TaskManagerID, input: persona.core.contracts.api.CoreTaskCreate, operationId: String) = error("unused")
            override suspend fun patch(address: TaskAddress, input: persona.core.contracts.api.CoreTaskPatch) = error("unused")
            override suspend fun delete(address: TaskAddress) = error("unused")
            override suspend fun setSeen(address: TaskAddress, seen: Boolean) = error("unused")
            override suspend fun setQuiet(address: TaskAddress, quiet: Boolean) = error("unused")
            override suspend fun accept(address: TaskAddress, input: persona.core.contracts.api.CoreTaskAccept) = error("unused")
            override suspend fun doneCheck(address: TaskAddress, apply: Boolean) = error("unused")
            override suspend fun retry(address: TaskAddress, input: persona.core.contracts.api.CoreTaskRetry) = error("unused")
            override suspend fun blockers(address: TaskAddress) = error("unused")
            override suspend fun addBlocker(address: TaskAddress, blocker: persona.core.contracts.api.CoreTaskBlocker) = error("unused")
            override suspend fun satisfyBlocker(address: TaskAddress, blockerId: persona.core.contracts.generated.TodoBlockerID) = error("unused")
            override suspend fun removeBlocker(address: TaskAddress, blockerId: persona.core.contracts.generated.TodoBlockerID) = error("unused")
        }
        val address = TaskAddress(TaskManagerID("mgr"), TaskID("task-1"))
        val controller = CoreTasksController(TaskManagerID("mgr"), fakeApi).apply { canWrite = true }
        val overlays = CoreTaskDetailOverlayState()
        var openedTerminal: SessionKey? = null
        var surfacedActionError: String? = null

        rule.setContent {
            PersonaTheme {
                CoreTaskAskCardHost(
                    address = address,
                    controller = controller,
                    ask = ask,
                    agents = emptyList(),
                    reviewAt = askedAt,
                    isDecisionAsk = true,
                    canWrite = true,
                    busy = false,
                    overlays = overlays,
                    acceptedToast = "Accepted",
                    fallbackError = "Failed",
                    onActionError = { surfacedActionError = it },
                    onAnsweredFeedback = { _, _, _ -> },
                    onDismissDecision = {},
                    onOpenTerminal = { openedTerminal = it },
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("core-detail-ask-option-0").assertIsDisplayed().performClick()
        rule.waitForIdle()

        assertEquals(null, surfacedActionError)
        rule.onNodeWithTag("core-detail-ask-blocked-chosen").assertIsDisplayed().assertTextContains(chosen, substring = true)
        rule.onNodeWithTag("core-detail-ask-blocked-dialog").assertIsDisplayed().assertTextContains("Trust workspace?", substring = true)
        rule.onNodeWithTag("core-detail-ask-option-0").assertDoesNotExist()
        rule.onNodeWithTag("core-detail-ask-blocked-open-terminal").assertIsDisplayed().performClick()
        assertEquals(SessionKey("m-ref", "s-ref"), openedTerminal)
    }
}
