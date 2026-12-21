package persona.feature.assistant.overview

import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertTextContains
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.time.Instant
import kotlinx.coroutines.flow.MutableStateFlow
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.SessionKey
import persona.core.contracts.Todo
import persona.core.contracts.TodoAsk
import persona.core.contracts.api.TodoAnswerDeliveryRecord
import persona.core.contracts.api.TodoAnswerDeliveryStatus
import persona.core.contracts.api.TodoSendReceiptSource
import persona.core.contracts.generated.MachineID
import persona.core.contracts.generated.SessionID
import persona.core.contracts.generated.TodoDecisionOption
import persona.core.contracts.generated.TodoDecisionTerminal
import persona.core.designsystem.PersonaTheme
import persona.core.domain.tasks.OverviewDecisionItem

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w360dp-h800dp-xhdpi")
class OverviewBlockedRoundUiTest {
    @get:Rule val rule = createComposeRule()

    @Test fun overviewDecisionCardBlockedRoundHidesQuickPickOptionsAndSupportsResendTerminalAndDecline() {
        val chosen = "**Ryokan** `Hanami`"
        val todo = Todo(
            id = "todo-ov-1",
            title = "Book Kyoto ryokan",
            ask = TodoAsk(
                outcome = "decide",
                verdict = "Which ryokan?",
                askedAt = "2026-12-10T09:00:00Z",
                recommend = chosen,
                options = listOf(
                    TodoDecisionOption(label = chosen),
                    TodoDecisionOption(label = "Kaede"),
                ),
                delivery = "blocked",
                chosen = chosen,
                resumeTerminal = TodoDecisionTerminal(MachineID("m-ov"), SessionID("s-ov")),
            ),
        )
        val item = OverviewDecisionItem(
            todo = todo,
            directionName = "Kyoto trip",
            detail = "Which ryokan?",
            options = todo.ask!!.options!!,
            recommend = chosen,
            canQuickPick = true,
            askedAt = "2026-12-10T09:00:00Z",
            waitingSinceMs = 1L,
        )
        val resent = mutableListOf<String>()
        var openedTerminal: SessionKey? = null
        var declinedCount = 0

        rule.setContent {
            PersonaTheme {
                OverviewDecisionCard(
                    decision = item,
                    onOpenTodo = {},
                    onSubmitOption = { _, option, onDone, _ ->
                        resent += option
                        onDone(OverviewDecisionAnswerResult.Pending)
                    },
                    onDeclineBlocked = { _, onDone, _ ->
                        declinedCount++
                        onDone(OverviewDecisionAnswerResult.RecordedForSupervisor)
                    },
                    onOpenTerminal = { openedTerminal = it },
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("overview-decision-blocked-todo-ov-1-chosen").assertIsDisplayed().assertTextContains(chosen, substring = true)
        rule.onNodeWithTag("overview-decision-opt-todo-ov-1-Kaede").assertDoesNotExist()

        rule.onNodeWithTag("overview-decision-blocked-todo-ov-1-open-terminal").assertIsDisplayed().performClick()
        assertEquals(SessionKey("m-ov", "s-ov"), openedTerminal)

        rule.onNodeWithTag("overview-decision-blocked-todo-ov-1-send-again").assertIsDisplayed().performClick()
        rule.waitForIdle()
        assertEquals(listOf(chosen), resent)
        rule.onNodeWithText("Delivering it to the Agent", substring = true).assertIsDisplayed()
        assertEquals(0, declinedCount)
    }

    @Test fun overviewDecisionCardSettlesPendingFromSendReceiptsAndPreservesRefusalDetails() {
        val askedAt = "2026-12-10T09:00:00Z"
        val todo = Todo(
            id = "todo-ov-live",
            title = "Deploy release",
            ask = TodoAsk(
                outcome = "decide",
                verdict = "Ship now?",
                askedAt = askedAt,
                recommend = "Ship",
                options = listOf(TodoDecisionOption(label = "Ship"), TodoDecisionOption(label = "Wait")),
            ),
        )
        val item = OverviewDecisionItem(
            todo = todo,
            directionName = "Release",
            detail = "Ship now?",
            options = todo.ask!!.options!!,
            recommend = "Ship",
            canQuickPick = true,
            askedAt = askedAt,
            waitingSinceMs = 1L,
        )
        val deliveries = MutableStateFlow<Map<String, TodoAnswerDeliveryRecord>>(emptyMap())
        val receipts = object : TodoSendReceiptSource {
            override val todoAnswerDeliveries = deliveries
        }
        var openedTerminal: SessionKey? = null
        var submitCount = 0

        rule.setContent {
            PersonaTheme {
                OverviewDecisionCard(
                    decision = item,
                    onOpenTodo = {},
                    onSubmitOption = { _, _, onDone, _ ->
                        submitCount++
                        if (submitCount == 1) {
                            onDone(OverviewDecisionAnswerResult.Pending)
                        } else {
                            onDone(
                                OverviewDecisionAnswerResult.RecordedRefused(
                                    dialog = "Confirm trust?",
                                    reason = "Terminal dialog open",
                                    terminal = SessionKey("m-ref", "s-ref"),
                                ),
                            )
                        }
                    },
                    onOpenTerminal = { openedTerminal = it },
                    sendReceipts = receipts,
                )
            }
        }
        rule.waitForIdle()

        // 1. Tap Ship -> Pending state shown.
        rule.onNodeWithTag("overview-decision-opt-todo-ov-live-Ship").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Delivering it to the Agent", substring = true).assertIsDisplayed()

        // 2. todo_send_state settles to RecordedRefused -> updates live to BlockedRoundSection with reason & Send again!
        val key = TodoAnswerDeliveryRecord.roundKeyOf("todo-ov-live", askedAt)
        rule.runOnIdle {
            deliveries.value = mapOf(
                key to TodoAnswerDeliveryRecord(
                    todoId = "todo-ov-live",
                    round = askedAt,
                    operationId = "op-1",
                    status = TodoAnswerDeliveryStatus.RecordedRefused,
                    chosen = "Ship",
                    reason = "Agent busy",
                    terminal = SessionKey("m-live", "s-live"),
                    updatedAt = Instant.parse("2026-12-10T09:00:05Z"),
                ),
            )
        }
        rule.waitForIdle()
        rule.onNodeWithTag("overview-decision-blocked-todo-ov-live-section").assertIsDisplayed()
        rule.onNodeWithTag("overview-decision-blocked-todo-ov-live-reason")
            .assertTextContains("Agent busy", substring = true)

        // 3. Tap Send again -> synchronous RecordedRefused carries dialog + terminal!
        rule.onNodeWithTag("overview-decision-blocked-todo-ov-live-send-again").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("overview-decision-blocked-todo-ov-live-dialog")
            .assertTextContains("Confirm trust?", substring = true)
        rule.onNodeWithTag("overview-decision-blocked-todo-ov-live-open-terminal").performClick()
        assertEquals(SessionKey("m-ref", "s-ref"), openedTerminal)
    }

    @Test fun overviewDecisionCardHydratesPreexistingPendingOnMountAndSettlesLive() {
        val askedAt = "2026-12-10T09:00:00Z"
        val todoFail = Todo(
            id = "todo-ov-remount-fail",
            title = "Deploy release",
            ask = TodoAsk(
                outcome = "decide",
                verdict = "Ship now?",
                askedAt = askedAt,
                recommend = "Ship",
                options = listOf(TodoDecisionOption(label = "Ship"), TodoDecisionOption(label = "Wait")),
            ),
        )
        val todoOk = Todo(
            id = "todo-ov-remount-ok",
            title = "Book ryokan",
            ask = TodoAsk(
                outcome = "decide",
                verdict = "Which ryokan?",
                askedAt = askedAt,
                recommend = "Hanami",
                options = listOf(TodoDecisionOption(label = "Hanami"), TodoDecisionOption(label = "Kaede")),
            ),
        )
        val itemFail = OverviewDecisionItem(
            todo = todoFail,
            directionName = "Release",
            detail = "Ship now?",
            options = todoFail.ask!!.options!!,
            recommend = "Ship",
            canQuickPick = true,
            askedAt = askedAt,
            waitingSinceMs = 1L,
        )
        val itemOk = OverviewDecisionItem(
            todo = todoOk,
            directionName = "Kyoto",
            detail = "Which ryokan?",
            options = todoOk.ask!!.options!!,
            recommend = "Hanami",
            canQuickPick = true,
            askedAt = askedAt,
            waitingSinceMs = 2L,
        )
        val failKey = TodoAnswerDeliveryRecord.roundKeyOf(todoFail.id, askedAt)
        val okKey = TodoAnswerDeliveryRecord.roundKeyOf(todoOk.id, askedAt)
        // Pre-seed Pending records BEFORE OverviewDecisionCard mounts (remount scenario).
        val deliveries = MutableStateFlow(
            mapOf(
                failKey to TodoAnswerDeliveryRecord(
                    todoId = todoFail.id,
                    round = askedAt,
                    operationId = "op-ov-fail",
                    status = TodoAnswerDeliveryStatus.Pending,
                    chosen = "Ship",
                    updatedAt = Instant.parse("2026-12-10T09:00:01Z"),
                ),
                okKey to TodoAnswerDeliveryRecord(
                    todoId = todoOk.id,
                    round = askedAt,
                    operationId = "op-ov-ok",
                    status = TodoAnswerDeliveryStatus.Pending,
                    chosen = "Hanami",
                    updatedAt = Instant.parse("2026-12-10T09:00:01Z"),
                ),
            ),
        )
        val receipts = object : TodoSendReceiptSource {
            override val todoAnswerDeliveries = deliveries
        }

        rule.setContent {
            PersonaTheme {
                androidx.compose.foundation.layout.Column {
                    OverviewDecisionCard(
                        decision = itemFail,
                        onOpenTodo = {},
                        onSubmitOption = { _, _, _, _ -> },
                        sendReceipts = receipts,
                    )
                    OverviewDecisionCard(
                        decision = itemOk,
                        onOpenTodo = {},
                        onSubmitOption = { _, _, _, _ -> },
                        sendReceipts = receipts,
                    )
                }
            }
        }
        rule.waitForIdle()

        // Immediately after mount, both cards display pending delivery and hide quick-pick / Send again controls.
        assertEquals(2, rule.onAllNodesWithText("Delivering it to the Agent", substring = true).fetchSemanticsNodes().size)
        rule.onNodeWithTag("overview-decision-opt-todo-ov-remount-fail-Ship").assertDoesNotExist()
        rule.onNodeWithTag("overview-decision-opt-todo-ov-remount-ok-Hanami").assertDoesNotExist()
        rule.onNodeWithTag("overview-decision-blocked-todo-ov-remount-fail-send-again").assertDoesNotExist()

        // Transition fail -> RecordedRefused and ok -> Delivered.
        rule.runOnIdle {
            deliveries.value = mapOf(
                failKey to TodoAnswerDeliveryRecord(
                    todoId = todoFail.id,
                    round = askedAt,
                    operationId = "op-ov-fail",
                    status = TodoAnswerDeliveryStatus.RecordedRefused,
                    chosen = "Ship",
                    reason = "Terminal dialog open",
                    updatedAt = Instant.parse("2026-12-10T09:00:05Z"),
                ),
                okKey to TodoAnswerDeliveryRecord(
                    todoId = todoOk.id,
                    round = askedAt,
                    operationId = "op-ov-ok",
                    status = TodoAnswerDeliveryStatus.Delivered,
                    chosen = "Hanami",
                    updatedAt = Instant.parse("2026-12-10T09:00:06Z"),
                ),
            )
        }
        rule.waitForIdle()

        rule.onNodeWithTag("overview-decision-blocked-todo-ov-remount-fail-section").assertIsDisplayed()
        rule.onNodeWithTag("overview-decision-blocked-todo-ov-remount-fail-send-again").assertIsDisplayed()
        rule.onNodeWithText("Chosen: Hanami", substring = true).assertIsDisplayed()
        rule.onNodeWithTag("overview-decision-opt-todo-ov-remount-ok-Hanami").assertDoesNotExist()
    }
}
