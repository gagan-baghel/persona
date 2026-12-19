package persona.core.designsystem

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Text
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.hapticfeedback.HapticFeedback
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.test.swipeRight
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.designsystem.icons.PhIcons

@OptIn(ExperimentalFoundationApi::class)
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class SwipeActionsRevealTest {
    @get:Rule val rule = createComposeRule()

    @Test
    fun gentleSwipeRevealsActionWithoutTriggeringUntilRevealedButtonIsTapped() {
        var style by mutableStateOf(AppStyle.Glass)
        var reduceMotion by mutableStateOf(false)
        var triggers = 0
        var rowClicks = 0

        rule.setContent {
            PersonaTheme(style = style, reduceMotion = reduceMotion) {
                Box(Modifier.width(360.dp)) {
                    JSwipeActions(
                        modifier = Modifier.testTag("swipe_box"),
                        end = SwipeAction(
                            label = "Archive",
                            icon = PhIcons.Archive,
                            status = Status.Idle,
                            onTrigger = { triggers++ },
                            tone = SwipeTone.Accent,
                        ),
                    ) {
                        Box(
                            Modifier
                                .fillMaxWidth()
                                .height(64.dp)
                                .background(PersonaTheme.palette.surface)
                                .testTag("row")
                                .combinedClickable(onClick = { rowClicks++ })
                                .swipeActionSemantics(),
                            contentAlignment = Alignment.CenterStart,
                        ) {
                            Text("Conversation row")
                        }
                    }
                }
            }
        }

        val variants = listOf(
            AppStyle.Glass to false,
            AppStyle.Brief to false,
            AppStyle.Board to true,
        )
        variants.forEachIndexed { index, (nextStyle, nextReduce) ->
            rule.runOnIdle {
                style = nextStyle
                reduceMotion = nextReduce
            }
            rule.waitForIdle()

            // Gentle leftward swipe (~35% of row width): settles open revealing the button, does not fire onTrigger.
            rule.onNodeWithTag("swipe_box").performTouchInput {
                val y = centerY
                down(Offset(width * 0.80f, y))
                repeat(6) { moveBy(Offset(-width * 0.35f / 6f, 0f), delayMillis = 16) }
                up()
            }
            rule.waitForIdle()
            assertEquals("style=$nextStyle must not auto-trigger on gentle swipe", index, triggers)
            assertEquals(0, rowClicks)

            val buttonNode = rule.onNode(hasText("Archive") and hasClickAction())
            val bounds = buttonNode.fetchSemanticsNode().boundsInRoot
            val minTouchPx = with(rule.density) { Tokens.MinTouch.android.toPx() }
            assertTrue("button width ${bounds.width} < $minTouchPx", bounds.width >= minTouchPx - 0.5f)
            assertTrue("button height ${bounds.height} < $minTouchPx", bounds.height >= minTouchPx - 0.5f)

            // Tapping the revealed button fires onTrigger once and collapses back to rest.
            buttonNode.performClick()
            rule.waitForIdle()
            assertEquals(index + 1, triggers)
            assertEquals(0, rowClicks)
            rule.onAllNodes(hasText("Archive") and hasClickAction()).assertCountEquals(0)
        }
    }

    @Test
    fun tappingRowBodyOrSwipingBackWhileRevealedCollapsesWithoutOpeningRowOrTriggering() {
        var opened by mutableStateOf(true)
        var triggers = 0
        var rowClicks = 0
        var rowLongClicks = 0

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                JShellDrawer(
                    opened = opened,
                    onDismiss = { opened = false },
                    modifier = Modifier.width(380.dp).height(700.dp),
                    dragEnabled = true,
                    drawer = {
                        JSwipeActions(
                            modifier = Modifier.testTag("swipe_box"),
                            end = SwipeAction("Archive", PhIcons.Archive, Status.Idle, { triggers++ }),
                        ) {
                            Box(
                                Modifier
                                    .fillMaxWidth()
                                    .height(64.dp)
                                    .background(PersonaTheme.palette.surface)
                                    .testTag("row")
                                    .combinedClickable(
                                        onClick = { rowClicks++ },
                                        onLongClick = { rowLongClicks++ },
                                    )
                                    .swipeActionSemantics(),
                                contentAlignment = Alignment.CenterStart,
                            ) {
                                Text("Conversation row")
                            }
                        }
                    },
                ) {
                    Box(Modifier.fillMaxSize())
                }
            }
        }
        rule.waitForIdle()

        // 1. Gentle swipe left reveals the Archive button without dismissing drawer or triggering archive.
        rule.onNodeWithTag("swipe_box").performTouchInput {
            val y = centerY
            down(Offset(width * 0.82f, y))
            repeat(6) { moveBy(Offset(-width * 0.36f / 6f, 0f), delayMillis = 16) }
            up()
        }
        rule.waitForIdle()
        assertTrue(opened)
        assertEquals(0, triggers)
        rule.onAllNodes(hasText("Archive") and hasClickAction()).assertCountEquals(1)

        // 2. Tapping the shifted row body collapses the button without firing row onClick / onLongClick / onTrigger.
        rule.onNodeWithTag("swipe_box").performTouchInput {
            val pos = Offset(width * 0.22f, centerY)
            down(pos)
            up()
        }
        rule.waitForIdle()
        assertEquals(0, triggers)
        assertEquals(0, rowClicks)
        assertEquals(0, rowLongClicks)
        rule.onAllNodes(hasText("Archive") and hasClickAction()).assertCountEquals(0)

        // 3. Once collapsed, tapping the row body normally opens the row.
        rule.onNodeWithTag("row").performClick()
        rule.waitForIdle()
        assertEquals(1, rowClicks)

        // 4. Gentle swipe left again, then rightward swipe back collapses the button inside the open drawer.
        rule.onNodeWithTag("swipe_box").performTouchInput {
            val y = centerY
            down(Offset(width * 0.82f, y))
            repeat(6) { moveBy(Offset(-width * 0.36f / 6f, 0f), delayMillis = 16) }
            up()
        }
        rule.waitForIdle()
        rule.onAllNodes(hasText("Archive") and hasClickAction()).assertCountEquals(1)

        rule.onNodeWithTag("swipe_box").performTouchInput {
            val y = centerY
            down(Offset(width * 0.20f, y))
            repeat(6) { moveBy(Offset(width * 0.36f / 6f, 0f), delayMillis = 16) }
            up()
        }
        rule.waitForIdle()
        assertTrue(opened)
        assertEquals(0, triggers)
        assertEquals(1, rowClicks)
        rule.onAllNodes(hasText("Archive") and hasClickAction()).assertCountEquals(0)
    }

    @Test
    fun fullSwipeTriggersDirectlyWithHapticsAndPreservesCustomAccessibilityActions() {
        val haptics = mutableListOf<HapticFeedbackType>()
        val recorder = object : HapticFeedback {
            override fun performHapticFeedback(hapticFeedbackType: HapticFeedbackType) {
                haptics += hapticFeedbackType
            }
        }
        var triggers = 0
        var rowClicks = 0

        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, reduceMotion = true) {
                CompositionLocalProvider(LocalHapticFeedback provides recorder) {
                    Box(Modifier.width(360.dp)) {
                        JSwipeActions(
                            modifier = Modifier.testTag("swipe_box"),
                            end = SwipeAction("Archive", PhIcons.Archive, Status.Idle, { triggers++ }),
                        ) {
                            Box(
                                Modifier
                                    .fillMaxWidth()
                                    .height(64.dp)
                                    .testTag("row")
                                    .combinedClickable(onClick = { rowClicks++ })
                                    .swipeActionSemantics(),
                            ) {
                                Text("Conversation row")
                            }
                        }
                    }
                }
            }
        }

        // Verify SwipeRowMark is preserved.
        rule.onAllNodes(SemanticsMatcher.keyIsDefined(SwipeRowMark)).assertCountEquals(1)

        // Swiping toward a disabled side (start == null) must consume the horizontal drag without firing row onClick.
        rule.onNodeWithTag("row").performTouchInput { swipeRight() }
        rule.waitForIdle()
        assertEquals(0, rowClicks)

        // Deep full swipe (>= 65% of row width) gives haptic feedback, triggers action directly, and resets.
        rule.onNodeWithTag("swipe_box").performTouchInput {
            val y = centerY
            down(Offset(width * 0.90f, y))
            repeat(8) { moveBy(Offset(-width * 0.70f / 8f, 0f), delayMillis = 12) }
            up()
        }
        rule.waitForIdle()
        assertTrue("expected full-swipe haptic feedback", haptics.isNotEmpty())
        assertEquals(1, triggers)
        assertEquals(0, rowClicks)
        rule.onAllNodes(hasText("Archive") and hasClickAction()).assertCountEquals(0)

        // TalkBack CustomAccessibilityAction remains wired on the row node.
        val actions = rule.onNodeWithTag("row").fetchSemanticsNode().config[SemanticsActions.CustomActions]
        rule.runOnIdle {
            val archive = actions.first { it.label == "Archive" }
            assertTrue(archive.action())
        }
        rule.waitForIdle()
        assertEquals(2, triggers)
    }
}
