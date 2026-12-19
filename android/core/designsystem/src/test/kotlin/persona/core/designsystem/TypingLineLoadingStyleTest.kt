package persona.core.designsystem

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.v2.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.After
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode

/**
 * [TypingLine] represents the pre-turn "getting ready" / "sending" state before an agent turn has started (#32814).
 * When a non-default [TurnLoadingStyle] is active, it must delegate to [TurnLoadingLine] with `working = false`
 * (Avatar thinking, neutral capsule for Warm Glow, quiet ink for tinted marks) rather than `working = true`.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi")
class TypingLineLoadingStyleTest {
    @get:Rule val rule = createComposeRule()

    private enum class RenderMode { Typing, NotStarted, Working }

    @After fun reset() {
        AppAppearance.turnLoading = TurnLoadingStyle.Default
    }

    private fun captureSlot() = rule.onNodeWithTag("slot").captureToImage().asAndroidBitmap()

    @Test fun nonDefaultLoadingStylesRenderTypingLineInNotStartedState() {
        val label = "Claude is getting ready…"
        val cases = listOf(
            TurnLoadingStyle(TurnLoadingIcon.Persona, TurnLoadingSurface.Plain),
            TurnLoadingStyle(TurnLoadingIcon.Auto, TurnLoadingSurface.Glow),
            TurnLoadingStyle(TurnLoadingIcon.Arc, TurnLoadingSurface.Glow),
            TurnLoadingStyle(TurnLoadingIcon.Grid, TurnLoadingSurface.Capsule),
            TurnLoadingStyle(TurnLoadingIcon.Pulse, TurnLoadingSurface.Plain),
        )
        var dark by mutableStateOf(false)
        var loading by mutableStateOf(cases.first())
        var mode by mutableStateOf(RenderMode.Typing)
        rule.setContent {
            CompositionLocalProvider(LocalTurnLoadingStyle provides loading) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                    key(dark, loading, mode) {
                        Box(Modifier.testTag("slot").width(360.dp).background(PersonaTheme.palette.background).padding(16.dp)) {
                            when (mode) {
                                RenderMode.Typing -> TypingLine(label)
                                RenderMode.NotStarted -> TurnLoadingLine(label, loading, working = false)
                                RenderMode.Working -> TurnLoadingLine(label, loading, working = true)
                            }
                        }
                    }
                }
            }
        }
        for (d in listOf(false, true)) for (case in cases) {
            fun render(target: RenderMode) = run {
                rule.runOnIdle { dark = d; loading = case; mode = target }
                rule.waitForIdle()
                captureSlot()
            }
            val typing = render(RenderMode.Typing)
            val notStarted = render(RenderMode.NotStarted)
            val working = render(RenderMode.Working)
            val id = "${case.icon.key}/${case.surface.key} dark=$d"
            assertTrue("$id: TypingLine must match TurnLoadingLine(working = false)", typing.sameAs(notStarted))
            assertFalse("$id: TypingLine must not render in the working = true state", typing.sameAs(working))
        }
    }

    @Test fun appAppearanceTurnLoadingAlsoRendersTypingLineAsNotStarted() {
        val label = "Sending…"
        val loading = TurnLoadingStyle(TurnLoadingIcon.Persona, TurnLoadingSurface.Glow)
        AppAppearance.turnLoading = loading
        var mode by mutableStateOf(RenderMode.Typing)
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                key(mode) {
                    Box(Modifier.testTag("slot").width(360.dp).background(PersonaTheme.palette.background).padding(16.dp)) {
                        when (mode) {
                            RenderMode.Typing -> TypingLine(label)
                            RenderMode.NotStarted -> TurnLoadingLine(label, loading, working = false)
                            RenderMode.Working -> TurnLoadingLine(label, loading, working = true)
                        }
                    }
                }
            }
        }
        fun render(target: RenderMode) = run {
            rule.runOnIdle { mode = target }
            rule.waitForIdle()
            captureSlot()
        }
        val typing = render(RenderMode.Typing)
        assertTrue("TypingLine must match TurnLoadingLine(working = false)", typing.sameAs(render(RenderMode.NotStarted)))
        assertFalse("TypingLine must not match TurnLoadingLine(working = true)", typing.sameAs(render(RenderMode.Working)))
    }
}
