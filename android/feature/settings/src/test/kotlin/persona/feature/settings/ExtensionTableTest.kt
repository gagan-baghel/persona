package persona.feature.settings

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assert
import androidx.compose.ui.test.assertHasNoClickAction
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performSemanticsAction
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.ExtensionView
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.tone

class ExtensionTableOrderTest {
    @Test fun numericTextIsOrderedByValueAndEqualRowsKeepTheirOrder() {
        val values = listOf("10", "-3.5", "2", "Pending", "2.0", "9007199254740993", "9007199254740992", "Available")
        val rows = values.map { listOf(it) }
        val ascending = ExtensionTableSort().next(0)
        val descending = ascending.next(0)
        assertEquals(listOf(1, 2, 4, 0, 6, 5, 7, 3), orderedExtensionTableRows(rows, ascending).map { it.index })
        assertEquals(listOf(3, 7, 5, 6, 0, 2, 4, 1), orderedExtensionTableRows(rows, descending).map { it.index })
        assertEquals(values.indices.toList(), orderedExtensionTableRows(rows, descending.next(0)).map { it.index })
        assertEquals(ExtensionTableSort(1), descending.next(1))
    }
}

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h800dp-xhdpi")
class ExtensionTableTest {
    @get:Rule val rule = createComposeRule()

    private val table = JsonCodec.decodeFromString(
        ExtensionView.serializer(),
        """{
            "sections": [{"items": [{
                "type": "table",
                "columns": [{"title": "Material"}, {"title": "Quantity", "align": "end"}],
                "rows": [["Copper", "10"], ["Iron", "2"], ["Tin", "30"]],
                "sortable": true,
                "cell_styles": [
                    {"row": 0, "col": 0, "tone": "caution", "badge": {"text": "Low stock", "tone": "caution"}},
                    {"row": 1, "col": 1, "tone": "positive", "badge": {"text": "Verified", "tone": "positive"}}
                ],
                "caption": "Warehouse inventory"
            }]}]
        }""",
    ).sections.single().items.single()

    @Test fun sortingMovesEachStyledCellWithItsSourceRow() {
        var dark by mutableStateOf(false)
        var style by mutableStateOf(AppStyle.Glass)
        var cautionInk = Color.Unspecified
        var positiveInk = Color.Unspecified
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                cautionInk = PersonaTheme.palette.tone(Tone.Caution).text
                positiveInk = PersonaTheme.palette.tone(Tone.Positive).text
                Box(Modifier.testTag("table").width(400.dp).background(PersonaTheme.palette.background)
                    .padding(Tokens.Space.l)) {
                    ExtensionTable(table)
                }
            }
        }
        assertRows("Copper", "Iron", "Tin")
        val quantity = rule.onNodeWithText("Quantity")
        val _ = quantity.assert(sortDescription("Unsorted"))
        val _ = quantity.performClick().assert(sortDescription("Sorted ascending"))
        assertRows("Iron", "Copper", "Tin")
        assertStyles(cautionInk, positiveInk)

        System.getenv("PERSONA_ANDROID_V15_SHOTS")?.let { directory ->
            for (captureStyle in AppStyle.entries) for (captureDark in listOf(false, true)) {
                rule.runOnIdle {
                    style = captureStyle
                    dark = captureDark
                }
                val theme = if (captureDark) "dark" else "light"
                val image = rule.onNodeWithTag("table").captureToImage().asAndroidBitmap()
                File(directory, "table-${captureStyle.name.lowercase()}-$theme.png").outputStream().use {
                    assertTrue(image.compress(Bitmap.CompressFormat.PNG, 100, it))
                }
            }
        }

        val _ = quantity.performClick().assert(sortDescription("Sorted descending"))
        assertRows("Tin", "Copper", "Iron")
        assertStyles(cautionInk, positiveInk)
        val _ = quantity.performClick().assert(sortDescription("Unsorted"))
        assertRows("Copper", "Iron", "Tin")
    }

    @Test fun olderTablesKeepPassiveHeadersAndSourceOrder() {
        rule.setContent {
            PersonaTheme { ExtensionTable(table.copy(sortable = null, cellStyles = null)) }
        }
        val _ = rule.onNodeWithText("Quantity").assertHasNoClickAction()
        assertRows("Copper", "Iron", "Tin")
    }

    private fun sortDescription(description: String) = SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, description)

    private fun assertRows(vararg values: String) {
        val tops = values.map { rule.onNodeWithText(it).fetchSemanticsNode().boundsInRoot.top }
        assertTrue(tops.zipWithNext().all { (first, second) -> first < second })
    }

    private fun assertStyles(cautionInk: Color, positiveInk: Color) {
        fun centerY(text: String) = rule.onNodeWithText(text).fetchSemanticsNode().boundsInRoot.center.y
        assertEquals(centerY("Copper"), centerY("Low stock"), 2f)
        assertEquals(centerY("2"), centerY("Verified"), 2f)
        assertEquals(cautionInk, textInk("Copper"))
        assertEquals(positiveInk, textInk("2"))
    }

    private fun textInk(text: String): Color {
        val layouts = mutableListOf<TextLayoutResult>()
        val _ = rule.onNodeWithText(text).performSemanticsAction(SemanticsActions.GetTextLayoutResult) { getLayout ->
            assertTrue(getLayout(layouts))
        }
        return layouts.single().layoutInput.style.color
    }
}
