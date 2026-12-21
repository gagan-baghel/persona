package persona.feature.chat

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.BlockingBackgroundTask
import persona.core.contracts.UndeliveredBlocker
import persona.core.contracts.UndeliveredMessage
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
class ChatUndeliveredBubbleTest {
    @get:Rule val rule = createComposeRule()

    @Config(sdk = [35], qualifiers = "en-w400dp-h800dp-xhdpi")
    @Test fun queuedMessageShowsCleanCopyWithoutNotDeliveredWrapperAndKeepsDelete() {
        val actions = mutableListOf<DeliveryAction>()
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                UndeliveredBubble(
                    UndeliveredMessage(
                        id = "q1",
                        text = "Follow up after current work",
                        at = "2026-12-03T12:00:00Z",
                        state = "waiting",
                        queued = true,
                        error = "Queued — will send when the current work finishes",
                    ),
                    glass = false,
                    busy = false,
                    canSend = true,
                    onAction = { actions += it },
                )
            }
        }
        rule.onNodeWithText("Queued — will send when the current work finishes").assertExists()
        rule.onNodeWithText("Delete").assertExists().performClick()
        assertEquals(listOf(DeliveryAction.Delete), actions)
    }

    @Config(sdk = [35], qualifiers = "en-w400dp-h800dp-xhdpi")
    @Test fun queuedMessageFallsBackToLocalizedDefaultWhenErrorEmpty() {
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                UndeliveredBubble(
                    UndeliveredMessage(
                        id = "q2",
                        text = "Waiting",
                        at = "2026-12-03T12:00:00Z",
                        state = "waiting",
                        queued = true,
                    ),
                    glass = false,
                    busy = false,
                    canSend = true,
                    onAction = null,
                )
            }
        }
        rule.onNodeWithText("Queued — will send when the current work finishes").assertExists()
    }

    @Config(sdk = [35], qualifiers = "en-w400dp-h800dp-xhdpi")
    @Test fun legacyOfflineWaitingRetainsNotDeliveredWarningCopy() {
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                UndeliveredBubble(
                    UndeliveredMessage(
                        id = "off1",
                        text = "Offline message",
                        at = "2026-12-03T12:00:00Z",
                        state = "waiting",
                        error = "The assistant's computer is not connected",
                    ),
                    glass = false,
                    busy = false,
                    canSend = true,
                    onAction = null,
                )
            }
        }
        rule.onNodeWithText("Not delivered: The assistant's computer is not connected. It will be sent automatically.").assertExists()
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h800dp-xhdpi")
    @Test fun backgroundBlockedBubbleShowsStopActionAcrossStylesAndGuardsBusyAndReadOnly() {
        val blocked = UndeliveredMessage(
            id = "bg-1",
            text = "Check deploy status",
            at = "2026-12-03T12:00:00Z",
            state = "waiting",
            queued = true,
            blocker = UndeliveredBlocker.BACKGROUND_TASKS,
            backgroundTasks = listOf(BlockingBackgroundTask("sleep 4200", "2026-12-03T11:48:00Z")),
            backgroundTasksCount = 1,
            error = "Waiting for 1 background task: sleep 4200, running 12 min — will send when it ends",
        )
        val actions = mutableListOf<DeliveryAction>()
        var style by mutableStateOf(AppStyle.Glass)
        var busy by mutableStateOf(false)
        var canSend by mutableStateOf(true)
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = style) {
                UndeliveredBubble(
                    message = blocked,
                    glass = style == AppStyle.Glass,
                    busy = busy,
                    canSend = canSend,
                    onAction = { actions += it },
                )
            }
        }
        for (s in AppStyle.entries) {
            rule.runOnIdle { style = s; busy = false; canSend = true; Snapshot.sendApplyNotifications() }
            rule.waitForIdle()
            rule.onNodeWithText("Waiting for 1 background task: sleep 4200, running 12 min — will send when it ends").assertExists()
            rule.onNodeWithTag("undelivered-stop-background-bg-1").assertIsEnabled().performClick()
            rule.onNodeWithText("Delete").assertExists().performClick()
        }
        assertEquals(
            listOf(
                DeliveryAction.StopBackgroundAndSend, DeliveryAction.Delete,
                DeliveryAction.StopBackgroundAndSend, DeliveryAction.Delete,
                DeliveryAction.StopBackgroundAndSend, DeliveryAction.Delete,
            ),
            actions,
        )

        // Busy disables the stop button so repeated taps do nothing.
        rule.runOnIdle { busy = true; Snapshot.sendApplyNotifications() }
        rule.waitForIdle()
        rule.onNodeWithTag("undelivered-stop-background-bg-1").assertIsNotEnabled().performClick()
        assertEquals(6, actions.size)

        // Read-only (canSend = false) hides Stop background tasks and send while keeping Delete.
        rule.runOnIdle { style = AppStyle.Brief; busy = false; canSend = false; Snapshot.sendApplyNotifications() }
        rule.waitForIdle()
        rule.onAllNodesWithText("Stop background tasks and send").assertCountEquals(0)
        rule.onNodeWithText("Delete").assertExists()
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h800dp-xhdpi")
    @Test fun backgroundBlockedBubbleFallsBackWhenServerErrorMissingAndNeverShowsOnFailed() {
        val withDesc = UndeliveredMessage(
            id = "bg-desc",
            text = "Run follow-up",
            state = "waiting",
            queued = true,
            blocker = UndeliveredBlocker.BACKGROUND_TASKS,
            backgroundTasks = listOf(BlockingBackgroundTask("watch build")),
            backgroundTasksCount = 1,
        )
        val noDesc = withDesc.copy(id = "bg-nodesc", backgroundTasks = emptyList(), backgroundTasksCount = 2)
        val failed = withDesc.copy(id = "bg-failed", state = "failed", error = "timed out")
        var current by mutableStateOf(withDesc)
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                UndeliveredBubble(current, glass = true, busy = false, canSend = true, onAction = {})
            }
        }
        rule.onNodeWithText("Waiting for 1 background task (watch build) — will send when it ends").assertExists()

        rule.runOnIdle { current = noDesc; Snapshot.sendApplyNotifications() }
        rule.waitForIdle()
        rule.onNodeWithText("Waiting for 2 background tasks — will send when they end").assertExists()

        rule.runOnIdle { current = failed; Snapshot.sendApplyNotifications() }
        rule.waitForIdle()
        rule.onAllNodesWithText("Stop background tasks and send").assertCountEquals(0)
    }
}
