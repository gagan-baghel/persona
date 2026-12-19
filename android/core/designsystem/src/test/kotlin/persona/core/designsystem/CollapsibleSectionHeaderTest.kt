package persona.core.designsystem

import androidx.compose.foundation.layout.Column
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.semantics.getOrNull
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assert
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlin.math.abs
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp")
class CollapsibleSectionHeaderTest {
    @get:Rule val rule = createComposeRule()

    @Test fun alignsTitleAndDisclosureCenterYAcrossAllStylesAndThemes() {
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        var open by mutableStateOf(false)
        var toggles = 0

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Column {
                    JCollapsibleSectionHeader(
                        title = "Not started",
                        open = open,
                        onToggle = {
                            toggles++
                            open = !open
                        },
                        count = 3,
                        modifier = Modifier.testTag("collapsible-header"),
                        toggleTestTag = "collapsible-toggle",
                        iconTestTag = "collapsible-icon",
                    )
                }
            }
        }

        val minTouchPx = with(rule.density) { Tokens.MinTouch.android.toPx() }
        for (appStyle in AppStyle.entries) {
            for (darkMode in listOf(false, true)) {
                style = appStyle
                dark = darkMode
                rule.waitForIdle()

                val toggleBounds = rule.onNodeWithTag("collapsible-toggle").fetchSemanticsNode().boundsInRoot
                val titleBounds = rule.onNodeWithText("Not started", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot
                val countBounds = rule.onNodeWithText("3", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot
                val iconBounds = rule.onNodeWithTag("collapsible-icon", useUnmergedTree = true).fetchSemanticsNode().boundsInRoot

                assertTrue(
                    "$appStyle dark=$darkMode: touch height ${toggleBounds.height}px < ${minTouchPx}px",
                    toggleBounds.height >= minTouchPx - 1f,
                )
                assertTrue(
                    "$appStyle dark=$darkMode: title centerY=${titleBounds.center.y} vs icon centerY=${iconBounds.center.y}",
                    abs(titleBounds.center.y - iconBounds.center.y) <= 1.5f,
                )
                assertTrue(
                    "$appStyle dark=$darkMode: count centerY=${countBounds.center.y} vs icon centerY=${iconBounds.center.y}",
                    abs(countBounds.center.y - iconBounds.center.y) <= 1.5f,
                )
                assertTrue(
                    "$appStyle dark=$darkMode: clickable row must cover both title and chevron",
                    titleBounds.left >= toggleBounds.left - 1f && iconBounds.right <= toggleBounds.right + 1f,
                )
            }
        }

        // Single clickable node under header (no nested clickable or duplicate TalkBack focus)
        rule.onAllNodes(hasClickAction() and hasAnyAncestor(hasTestTag("collapsible-header")))
            .assertCountEquals(1)

        // TalkBack heading, button role, state description, and click label update across whole-row taps
        rule.onNodeWithTag("collapsible-toggle")
            .assert(SemanticsMatcher.keyIsDefined(SemanticsProperties.Heading))
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.Role, Role.Button))
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "Collapsed"))
            .assert(SemanticsMatcher("onClick label is Expand") { it.config.getOrNull(SemanticsActions.OnClick)?.label == "Expand" })

        // Clicking title text expands once
        rule.onNodeWithText("Not started", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        assertEquals(1, toggles)
        assertEquals(true, open)
        rule.onNodeWithTag("collapsible-toggle")
            .assert(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, "Expanded"))
            .assert(SemanticsMatcher("onClick label is Collapse") { it.config.getOrNull(SemanticsActions.OnClick)?.label == "Collapse" })

        // Clicking count collapses once
        rule.onNodeWithText("3", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        assertEquals(2, toggles)
        assertEquals(false, open)

        // Clicking disclosure icon expands once
        rule.onNodeWithTag("collapsible-icon", useUnmergedTree = true).performClick()
        rule.waitForIdle()
        assertEquals(3, toggles)
        assertEquals(true, open)
    }
}
