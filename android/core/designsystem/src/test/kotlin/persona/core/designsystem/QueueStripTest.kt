package persona.core.designsystem

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
class QueueStripTest {
    @get:Rule val rule = createComposeRule()

    @Test fun relayedOnlyQueueExpandsDirectlyWithoutNestedSummaryAcrossStyles() {
        var style by mutableStateOf(AppStyle.Glass)
        val picked = mutableListOf<Int>()
        val relayed = listOf(
            RelayedQueueItem("来自「早报」：今日摘要已整理好", "随下一轮消息送达"),
            RelayedQueueItem("来自「行程」：晚间航班两小时后值机", "随下一轮消息或按时送达"),
        )
        rule.setContent {
            PersonaTheme(style = style, reduceMotion = true) {
                QueueStrip(
                    title = "排队中 2 条",
                    items = emptyList(),
                    onItem = {},
                    relayedItems = relayed,
                    relayedSummary = "还有 2 条别的对话在排队",
                    onRelayedItem = { picked += it },
                )
            }
        }
        for (s in AppStyle.entries) {
            style = s
            picked.clear()
            rule.waitForIdle()
            // Starts collapsed to one header line; tapping once flattens relayed rows directly without an inner fold.
            rule.onNodeWithContentDescription("第 1 条", substring = true).assertDoesNotExist()
            rule.onNodeWithContentDescription("排队中 2 条，已收起").performClick()
            rule.waitForIdle()
            rule.onNodeWithContentDescription("排队中 2 条，已展开").assertExists()
            rule.onAllNodesWithContentDescription("还有 2 条别的对话在排队").assertCountEquals(0)
            rule.onNodeWithText("还有 2 条别的对话在排队").assertDoesNotExist()
            rule.onNodeWithContentDescription("第 1 条：来自「早报」：今日摘要已整理好。随下一轮消息送达").assertExists().performClick()
            rule.onNodeWithContentDescription("第 2 条：来自「行程」：晚间航班两小时后值机。随下一轮消息或按时送达").assertExists().performClick()
            assertEquals("$s relayed row indices", listOf(0, 1), picked)
            // Collapse again for the next style iteration.
            rule.onNodeWithContentDescription("排队中 2 条，已展开").performClick()
            rule.waitForIdle()
        }
    }

    @Test fun relayedOnlyQueueKeepsDeliverNowAndFeedbackAccessibleWhenCollapsedAndExpanded() {
        var deliverBusy by mutableStateOf(false)
        var feedback by mutableStateOf<QueueRelayFeedback?>(null)
        var deliverClicks = 0
        val relayed = listOf(
            RelayedQueueItem("来自「日报」：版本巡检已完成", "随下一轮消息送达"),
        )
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                Box(Modifier.width(360.dp)) {
                    QueueStrip(
                        title = "排队中 1 条",
                        items = emptyList(),
                        onItem = {},
                        busy = deliverBusy,
                        relayedItems = relayed,
                        deliverRelays = "立即送达",
                        deliverRelaysBusyLabel = "正在入队…",
                        deliverRelaysBusy = deliverBusy,
                        relayFeedback = feedback,
                        onDeliverRelays = { deliverClicks++ },
                    )
                }
            }
        }
        val minTouchPx = with(rule.density) { Tokens.MinTouch.android.toPx() }
        // Collapsed: Deliver now sits on header and clicking it does not expand the strip.
        val collapsedButton = rule.onNodeWithTag("queue-deliver-now")
        collapsedButton.assertIsEnabled()
        val collapsedTouch = collapsedButton.fetchSemanticsNode().touchBoundsInRoot
        assertTrue("collapsed touch width >= 48dp", collapsedTouch.width >= minTouchPx - 0.5f)
        assertTrue("collapsed touch height >= 48dp", collapsedTouch.height >= minTouchPx - 0.5f)
        collapsedButton.performClick()
        rule.waitForIdle()
        assertEquals(1, deliverClicks)
        rule.onNodeWithContentDescription("排队中 1 条，已收起").assertExists()
        rule.onNodeWithContentDescription("第 1 条", substring = true).assertDoesNotExist()

        // Expand once: relayed row appears directly and Deliver now stays visible & clickable on the header.
        rule.onNodeWithContentDescription("排队中 1 条，已收起").performClick()
        rule.waitForIdle()
        rule.onNodeWithContentDescription("排队中 1 条，已展开").assertExists()
        rule.onNodeWithContentDescription("第 1 条：来自「日报」：版本巡检已完成。随下一轮消息送达").assertExists()
        rule.onAllNodesWithTag("queue-deliver-now").assertCountEquals(1)
        rule.onNodeWithTag("queue-deliver-now").assertIsEnabled().performClick()
        rule.waitForIdle()
        assertEquals(2, deliverClicks)
        rule.onNodeWithContentDescription("排队中 1 条，已展开").assertExists()

        // Busy state disables Deliver now in place and shows busy label while keeping strip expanded.
        deliverBusy = true
        rule.waitForIdle()
        rule.onNodeWithTag("queue-deliver-now").assertIsNotEnabled()
        rule.onNodeWithText("正在入队…").assertExists()

        // Admission feedback stays visible both expanded and collapsed.
        deliverBusy = false
        feedback = QueueRelayFeedback("已加入送达队列", QueueRelayFeedbackTone.Positive)
        rule.waitForIdle()
        rule.onNodeWithTag("queue-relay-feedback").assertExists()
        rule.onNodeWithText("已加入送达队列").assertExists()
        rule.onNodeWithContentDescription("排队中 1 条，已展开").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("queue-relay-feedback").assertExists()
        rule.onNodeWithText("已加入送达队列").assertExists()
    }

    @Test fun relayedOnlyQueueCapsHeightForFiveItems() {
        var count by mutableStateOf(3)
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                Box(Modifier.width(360.dp)) {
                    QueueStrip(
                        title = "排队中 $count 条",
                        items = emptyList(),
                        onItem = {},
                        initiallyExpanded = true,
                        relayedItems = (1..count).map { index ->
                            RelayedQueueItem("来自「工作流 $index」：第 $index 条转入消息已整理好", "随下一轮消息送达")
                        },
                    )
                }
            }
        }
        rule.waitForIdle()
        val heightThree = rule.onNodeWithTag("queue-relayed-list").fetchSemanticsNode().boundsInRoot.height
        assertTrue("three relayed rows have positive height", heightThree > 0f)

        count = 5
        rule.waitForIdle()
        val heightFive = rule.onNodeWithTag("queue-relayed-list").fetchSemanticsNode().boundsInRoot.height
        // Capped to QUEUE_VISIBLE_ROWS (3) instead of expanding linearly to 5 rows (~1.67x).
        assertTrue(
            "five relayed rows ($heightFive) stay capped near three rows ($heightThree)",
            heightFive <= heightThree * 1.15f,
        )
        rule.onNodeWithContentDescription("第 1 条", substring = true).assertExists()
        rule.onNodeWithContentDescription("第 5 条", substring = true).assertExists()
    }

    @Test fun mixedOwnAndRelayedQueuePreservesInnerRelayedSummaryFold() {
        val ownPicked = mutableListOf<Int>()
        val relayedPicked = mutableListOf<Int>()
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                QueueStrip(
                    title = "排队中 3 条 · Persona 忙完会依次处理",
                    items = listOf("先确认日程", "再整理纪要"),
                    onItem = { ownPicked += it },
                    initiallyExpanded = true,
                    relayedItems = listOf(RelayedQueueItem("来自「早报」：今日摘要")),
                    relayedSummary = "还有 1 条别的对话在排队",
                    onRelayedItem = { relayedPicked += it },
                )
            }
        }
        rule.onNodeWithContentDescription("第 1 条：先确认日程").assertExists().performClick()
        rule.onNodeWithContentDescription("第 2 条：再整理纪要").assertExists()
        rule.onNodeWithContentDescription("还有 1 条别的对话在排队").assertExists()
        rule.onNodeWithContentDescription("第 3 条：来自「早报」：今日摘要").assertDoesNotExist()
        rule.onNodeWithContentDescription("还有 1 条别的对话在排队").performClick()
        rule.waitForIdle()
        rule.onNodeWithContentDescription("第 3 条：来自「早报」：今日摘要").assertExists().performClick()
        assertEquals(listOf(0), ownPicked)
        assertEquals(listOf(2), relayedPicked)
    }
}
