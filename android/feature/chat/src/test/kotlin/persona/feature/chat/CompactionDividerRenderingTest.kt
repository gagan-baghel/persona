package persona.feature.chat

import android.content.Context
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.assertHasNoClickAction
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import coil3.ImageLoader
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Item
import persona.core.contracts.SessionKey
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.resolve
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.ChatRow
import persona.core.domain.lines.Compaction
import persona.core.domain.lines.LineItem

/** A compaction's complete token count must remain visible and spoken at narrow and large text sizes. */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "ja-w400dp-h900dp-mdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class CompactionDividerRenderingTest {
    @get:Rule val rule = createComposeRule()
    private val context get() = ApplicationProvider.getApplicationContext<Context>()

    @Test fun japaneseCompactionWrapsAndKeepsItsWholeCount() {
        val short = Compaction()
        val long = Compaction("manual", 151_000)
        val shortWords = short.label.resolve(context.resources)
        val longWords = long.label.resolve(context.resources)
        var scale by mutableStateOf(1f)
        rule.setContent {
            val current = LocalDensity.current
            CompositionLocalProvider(LocalDensity provides Density(current.density, scale)) {
                PersonaTheme(reduceMotion = true, style = AppStyle.Glass) {
                    Column {
                        listOf(short, long).forEachIndexed { index, compact ->
                            val line = ChatLine.Row(ChatRow("notice", LineItem(Item("compact-$index", kind = "notice"), compaction = compact)))
                            Box(Modifier.width(280.dp)) {
                                ChatLineContent(line, SessionKey("machine", "session"), ImageLoader.Builder(context).build(),
                                    recordedDuration = null, onToggle = {}, onFold = {}, folding = emptySet(), foldErrors = emptyMap(), onFullText = {})
                            }
                        }
                    }
                }
            }
        }
        for (chosenScale in listOf(1f, 2f)) {
            rule.runOnIdle { scale = chosenScale }
            rule.waitForIdle()
            rule.onNodeWithContentDescription(shortWords).assertIsDisplayed().assertHasNoClickAction()
            rule.onNodeWithContentDescription(longWords).assertIsDisplayed().assertHasNoClickAction()
            val layouts = mutableListOf<TextLayoutResult>()
            val text = rule.onNodeWithText(longWords, useUnmergedTree = true).fetchSemanticsNode()
            assertTrue(text.config[SemanticsActions.GetTextLayoutResult].action!!.invoke(layouts))
            val layout = layouts.single()
            assertTrue("long compaction must wrap at $chosenScale", layout.lineCount > 1)
            assertFalse("all of the compaction label must fit at $chosenScale", layout.hasVisualOverflow)
            assertEquals(longWords.length, layout.getLineEnd(layout.lineCount - 1, visibleEnd = true))
        }
    }
}
