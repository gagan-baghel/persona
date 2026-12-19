package persona.feature.chat

import android.content.Context
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.getBoundsInRoot
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.api.DeliveryState
import persona.core.contracts.api.OutboxMessage
import persona.core.contracts.SessionKey
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme

/**
 * An unsent message on Glass as iOS's `PendingBubble` (#4339 C9): its mark and small menu by state, and the long press's last
 * word.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en")
class ChatOutboxBubbleTest {
    @get:Rule val rule = createComposeRule()
    private val res get() = ApplicationProvider.getApplicationContext<Context>().resources

    @Test fun eachStateHasIOSsMarkAndMenu() {
        assertEquals(OutboxMark.Sending, outboxMark(DeliveryState.Sending))
        assertEquals(OutboxMark.Sending, outboxMark(DeliveryState.Queued))
        assertEquals(OutboxMark.Waiting, outboxMark(DeliveryState.WaitingForNetwork))
        assertEquals(OutboxMark.Failed, outboxMark(DeliveryState.Refused))
        assertEquals(OutboxMark.Failed, outboxMark(DeliveryState.Rejected))
        // What the phone has to check keeps Android's status line; a delivered one has no mark and no line.
        for (state in listOf(DeliveryState.Unknown, DeliveryState.Verifying, DeliveryState.NeedsConfirmation)) {
            assertNull("$state", outboxMark(state))
            assertFalse("$state", drawsAsPendingBubble(state))
        }
        assertNull(outboxMark(DeliveryState.Sent))
        assertTrue(drawsAsPendingBubble(DeliveryState.Sent))
        assertEquals(listOf(DeliveryAction.Edit, DeliveryAction.RetryNow, DeliveryAction.Cancel), outboxMarkActions(OutboxMark.Waiting))
        assertEquals(listOf(DeliveryAction.Retry, DeliveryAction.Delete), outboxMarkActions(OutboxMark.Failed))
        assertEquals(listOf(DeliveryAction.Edit, DeliveryAction.RetryNow, DeliveryAction.Cancel), outboxMarkActions(DeliveryState.WaitingForNetwork))
        assertEquals(listOf(DeliveryAction.Edit, DeliveryAction.Retry, DeliveryAction.Delete), outboxMarkActions(DeliveryState.Refused))
        assertEquals(listOf(DeliveryAction.Retry, DeliveryAction.Delete), outboxMarkActions(DeliveryState.Rejected))
        assertTrue(outboxMarkActions(OutboxMark.Sending).isEmpty())
        assertTrue(outboxMarkActions(DeliveryState.Queued).isEmpty())
        // Every action of a mark's menu is one its state allows.
        for (state in DeliveryState.entries) {
            outboxMarkActions(state).forEach { assertTrue("$state $it", state.allows(it)) }
            outboxMark(state)?.let { mark ->
                outboxMarkActions(mark).forEach { assertTrue("$state $it", state.allows(it)) }
            }
        }
        assertTrue(DeliveryState.Queued.allows(DeliveryAction.RetryNow))
        assertFalse(DeliveryState.Refused.allows(DeliveryAction.RetryNow))
    }

    /** The long press ends in the mark's own word on Glass ("Don't send" while it waits), the status line's elsewhere. */
    @Test fun theLongPressSaysDontSendOnGlass() {
        val waiting = MessageTarget("m1", "words", true, "words", DeliveryState.WaitingForNetwork)
        fun last(extras: MessageExtras, target: MessageTarget = waiting) =
            messageMenuActions(target, writes = true, forward = false, res, extras) {}.last().label
        assertEquals("Don't send", last(MessageExtras(delete = true, dontSend = true)))
        assertEquals("Cancel send", last(MessageExtras(delete = true)))
        assertEquals("Delete", last(MessageExtras(delete = true, dontSend = true), waiting.copy(pending = DeliveryState.Refused)))
    }

    /** A freshly queued message hides the Sending clock for 500ms, reveals it if still unaccepted, hides it on hub receipt, and shows Waiting immediately. */
    @Test fun aQueuedBubbleRendersAsSendingUntilWaitingForNetwork() {
        var state by mutableStateOf(DeliveryState.Queued)
        var accepted by mutableStateOf(false)
        rule.mainClock.autoAdvance = false
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                OutboxBubble("Just tapped send", "m-queued", state, busy = false, accepted = accepted) {}
            }
        }
        fun advanceFrames() {
            Snapshot.sendApplyNotifications()
            repeat(3) { rule.mainClock.advanceTimeByFrame() }
        }
        advanceFrames()
        rule.onNodeWithText("Sends when connected").assertDoesNotExist()
        rule.onAllNodesWithContentDescription("Sending").assertCountEquals(0)

        rule.mainClock.advanceTimeBy(SEND_MARK_DELAY_MS - 100L)
        advanceFrames()
        rule.onAllNodesWithContentDescription("Sending").assertCountEquals(0)

        rule.mainClock.advanceTimeBy(150L)
        advanceFrames()
        val sendingMark = rule.onNodeWithContentDescription("Sending")
        sendingMark.assertExists()
        assertNull(sendingMark.fetchSemanticsNode().config.getOrNull(SemanticsActions.OnClick))

        accepted = true
        advanceFrames()
        rule.onAllNodesWithContentDescription("Sending").assertCountEquals(0)

        state = DeliveryState.WaitingForNetwork
        advanceFrames()
        rule.onNodeWithText("Sends when connected").assertExists()
        rule.onNodeWithContentDescription("Waiting for network, will send once connected").assertExists()
    }

    /** Multi-line bubble width, height, and horizontal bounds never shift across markless, delayed sending, waiting, and failed states. */
    @Test fun outboxBubbleKeepsInvariantBoundsAcrossStatesAndMultiLineWrapping() {
        var state by mutableStateOf(DeliveryState.Sent)
        var accepted by mutableStateOf(false)
        rule.mainClock.autoAdvance = false
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp)) {
                    OutboxBubble(
                        text = "This multi-line message wraps identically across every send state with zero horizontal or vertical reflow.",
                        id = "m-bounds",
                        state = state,
                        busy = false,
                        accepted = accepted,
                        bubbleModifier = Modifier.testTag("invariant-bubble"),
                        onAction = {},
                    )
                }
            }
        }
        fun advanceFrames() {
            Snapshot.sendApplyNotifications()
            repeat(3) { rule.mainClock.advanceTimeByFrame() }
        }
        advanceFrames()
        val baseline = rule.onNodeWithTag("invariant-bubble").getBoundsInRoot()

        state = DeliveryState.Sending
        advanceFrames()
        assertEquals(baseline, rule.onNodeWithTag("invariant-bubble").getBoundsInRoot())

        rule.mainClock.advanceTimeBy(SEND_MARK_DELAY_MS + 50L)
        advanceFrames()
        rule.onNodeWithContentDescription("Sending").assertExists()
        assertEquals(baseline, rule.onNodeWithTag("invariant-bubble").getBoundsInRoot())

        state = DeliveryState.WaitingForNetwork
        advanceFrames()
        rule.onNodeWithContentDescription("Waiting for network, will send once connected").assertExists()
        assertEquals(baseline, rule.onNodeWithTag("invariant-bubble").getBoundsInRoot())

        state = DeliveryState.Refused
        advanceFrames()
        rule.onNodeWithContentDescription("Failed to send. Resend or delete.").assertExists()
        assertEquals(baseline, rule.onNodeWithTag("invariant-bubble").getBoundsInRoot())
    }

    /** On a compact 320dp phone, the 48dp outer gutter never overlaps the bubble and bubble bounds stay invariant across states. */
    @Test fun narrowPhoneOutboxMarkNeverOverlapsBubbleAndKeepsInvariantBounds() {
        var state by mutableStateOf(DeliveryState.Sent)
        rule.mainClock.autoAdvance = false
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(320.dp)) {
                    OutboxBubble(
                        text = "Long narrow-screen message that fills the maximum bubble width without colliding with its 48dp outer gutter mark.",
                        id = "m-narrow",
                        state = state,
                        busy = false,
                        bubbleModifier = Modifier.testTag("narrow-bubble"),
                        onAction = {},
                    )
                }
            }
        }
        fun advanceFrames() {
            Snapshot.sendApplyNotifications()
            repeat(3) { rule.mainClock.advanceTimeByFrame() }
        }
        advanceFrames()
        val baseline = rule.onNodeWithTag("narrow-bubble").getBoundsInRoot()

        state = DeliveryState.Sending
        advanceFrames()
        assertEquals(baseline, rule.onNodeWithTag("narrow-bubble").getBoundsInRoot())

        state = DeliveryState.Refused
        advanceFrames()
        val bubbleBounds = rule.onNodeWithTag("narrow-bubble").getBoundsInRoot()
        val markBounds = rule.onNodeWithContentDescription("Failed to send. Resend or delete.").getBoundsInRoot()
        assertEquals(baseline, bubbleBounds)
        assertTrue("Expected mark right (${markBounds.right}) <= bubble left (${bubbleBounds.left})", markBounds.right <= bubbleBounds.left)
    }

    /** Context-only and file-only outbox messages (which render no text bubble) still expose Waiting/Failed marks and menu actions. */
    @Test fun blockOnlyOutboxMessagesExposeWaitingAndFailedMarksWithActions() {
        val contextOnly = "<persona-context kind=\"context\" title=\"Build plan\" url=\"\">\nDetails\n</persona-context>"
        val fileOnly = "<persona-file kind=\"file\" path=\"/up/spec.pdf\" name=\"spec.pdf\" size=\"2048\"/>"
        val actions = mutableListOf<DeliveryAction>()
        var state by mutableStateOf(DeliveryState.WaitingForNetwork)
        var text by mutableStateOf(contextOnly)
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                OutboxBubble(text, "m-block-only", state, busy = false) { actions += it }
            }
        }

        // Context-only WaitingForNetwork exposes outer mark and Retry now action.
        rule.onNodeWithContentDescription("Waiting for network, will send once connected").performClick()
        rule.onNodeWithText("Retry now").performClick()
        assertEquals(listOf(DeliveryAction.RetryNow), actions)

        // File-only Refused exposes outer failed mark and Delete action.
        rule.runOnIdle {
            actions.clear()
            text = fileOnly
            state = DeliveryState.Refused
        }
        rule.waitForIdle()
        rule.onAllNodesWithText("spec.pdf", substring = true).onFirst().assertExists()
        rule.onNodeWithContentDescription("Failed to send. Resend or delete.").performClick()
        rule.onNodeWithText("Delete").performClick()
        assertEquals(listOf(DeliveryAction.Delete), actions)
    }

    /** The waiting mark's menu: Edit, Retry now, then Don't send; also TalkBack's actions on the mark. */
    @Test fun theMarksMenuActs() {
        val done = mutableListOf<DeliveryAction>()
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                OutboxBubble("Also add a line", "m1", DeliveryState.WaitingForNetwork, busy = false) { done += it }
            }
        }
        rule.onNodeWithText("Sends when connected").assertExists()
        val mark = rule.onNodeWithContentDescription("Waiting for network, will send once connected")
        assertEquals(listOf("Edit", "Retry now", "Don't send"), mark.fetchSemanticsNode().config[SemanticsActions.CustomActions].map { it.label })
        mark.performClick()
        rule.onNodeWithText("Edit").performClick()
        rule.waitForIdle()
        mark.performClick()
        rule.onNodeWithText("Retry now").performClick()
        rule.waitForIdle()
        mark.performClick()
        rule.onNodeWithText("Don't send").performClick()
        rule.waitForIdle()
        assertEquals(listOf(DeliveryAction.Edit, DeliveryAction.RetryNow, DeliveryAction.Cancel), done)
    }

    /** One that did not go: a red mark whose menu is Edit (when Refused), Resend and Delete; a read-only chat's mark has no menu. */
    @Test fun aFailedMarkOffersEditResendAndDelete() {
        val done = mutableListOf<DeliveryAction>()
        var readOnly by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = true, reduceMotion = true, style = AppStyle.Glass) {
                OutboxBubble("Refused words", "m2", DeliveryState.Refused, busy = false, onAction = if (readOnly) null else { a -> done += a })
            }
        }
        val mark = rule.onNodeWithContentDescription("Failed to send. Resend or delete.")
        mark.performClick()
        rule.onNodeWithText("Edit").performClick()
        rule.waitForIdle()
        mark.performClick()
        rule.onNodeWithText("Resend").performClick()
        rule.waitForIdle()
        mark.performClick()
        rule.onNodeWithText("Delete").performClick()
        rule.waitForIdle()
        assertEquals(listOf(DeliveryAction.Edit, DeliveryAction.Retry, DeliveryAction.Delete), done)
        readOnly = true
        rule.waitForIdle()
        assertNull(mark.fetchSemanticsNode().config.getOrNull(SemanticsActions.OnClick))
        rule.onNodeWithText("Sends when connected").assertDoesNotExist()
    }

    @Test fun aStoppedChatsMarkOnlyOffersDeleteIncludingTalkBack() {
        val done = mutableListOf<DeliveryAction>()
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                OutboxBubble("Refused words", "m2", DeliveryState.Refused, busy = false, canSend = false) { done += it }
            }
        }
        val mark = rule.onNodeWithContentDescription("Not sent")
        assertEquals(listOf("Delete"), mark.fetchSemanticsNode().config[SemanticsActions.CustomActions].map { it.label })
        mark.performClick()
        rule.onNodeWithText("Resend").assertDoesNotExist()
        rule.onNodeWithText("Delete").performClick()
        assertEquals(listOf(DeliveryAction.Delete), done)
        val labels = messageMenuActions(MessageTarget("m2", "Refused words", true, "Refused words", DeliveryState.Refused),
            writes = false, forward = false, res, MessageExtras(delete = true)) {}.map { it.label }
        assertTrue(labels.contains("Copy"))
        assertFalse(labels.contains("Edit"))
    }

    /** A pending message carries everything a sent one does: the forward's card, the other contexts, the files, the note. */
    @Test fun aWaitingMessageKeepsItsForwardAndItsOtherContextsAndFiles() {
        val forward = "<persona-context kind=\"forward\" title=\"转发自 Persona · Persona\" url=\"persona://session/m/s?at=x%230\"" +
            " msg=\"x#0\" role=\"persona\" author=\"Persona\" chat=\"Persona\">\n原文\n</persona-context>"
        val context = "<persona-context kind=\"context\" title=\"修复登录\" url=\"\">\n页面原文\n</persona-context>"
        val file = "<persona-file kind=\"file\" path=\"/up/a.txt\" name=\"a.txt\" size=\"10\"/>"
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                PendingForwardBubble(listOf(forward, context, file).joinToString("\n") + "\n\n看这个", "p1")
            }
        }
        rule.onNodeWithText("原文", substring = true).assertExists()
        rule.onNodeWithText("修复登录", substring = true).assertExists()
        rule.onAllNodesWithText("a.txt", substring = true).onFirst().assertExists()
        rule.onNodeWithText("看这个", substring = true).assertExists()
    }

    @Test fun aStoppedChatsStatusOffersDeleteWithoutRetryOrEdit() {
        val done = mutableListOf<DeliveryAction>()
        var state by mutableStateOf(DeliveryState.Refused)
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Brief) {
                OutboxStatus(OutboxMessage("m2", SessionKey("desk", "s"), "Refused words", state), false,
                    onAction = { done += it }, canSend = false)
            }
        }
        rule.onNodeWithText("Retry").assertDoesNotExist()
        rule.onNodeWithText("Edit").assertDoesNotExist()
        rule.onNodeWithText("Delete").performClick()
        assertEquals(listOf(DeliveryAction.Delete), done)
        rule.runOnIdle { state = DeliveryState.Queued }
        rule.onNodeWithText("Edit").assertDoesNotExist()
        rule.onNodeWithText("Retry").assertDoesNotExist()
    }
}
