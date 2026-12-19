package persona.feature.settings

import android.content.ClipboardManager
import android.content.Context
import android.graphics.Bitmap
import androidx.compose.runtime.*
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.unit.Density
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import org.robolectric.shadows.ShadowToast
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.*
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.ExtensionUiRoute

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h960dp-mdpi")
class ExtensionUiV18Test {
    @get:Rule val rule = createComposeRule()
    private val pushed = mutableListOf<ExtensionUiRoute>()
    private var form = JsonCodec.decodeFromString(ExtensionView.serializer(), """{
        "title":"Travel pass","model":{"city":""},"sections":[
          {"key":"trip","title":"Trip details","collapsible":true,"columns":2,"items":[
            {"type":"field","name":"destination","bind":"city","label":"Destination","kind":"text"},
            {"type":"field","name":"station","label":"Station","kind":"text","span":"auto"},
            {"type":"field","name":"notes","label":"Notes","kind":"text","span":"full"},
            {"type":"text","text":"Your destination is on the route.","visible":{"${'$'}expr":["eq",["get","city"],"Osaka"]}}]},
          {"key":"options","title":"More options","collapsible":true,"collapsed":true,"items":[
            {"type":"field","name":"return","label":"Round trip","kind":"toggle"}]},
          {"items":[{"type":"row","title":"Booking code","value":"ABC","action":{"id":"copy","copy":{"text":"ABC","toast":"Code copied"}},
            "actions":[{"title":"Copy reference","action":{"id":"ref","copy":{"text":"REF"}}}]},
            {"type":"button","title":"View pass","action":{"id":"pass","push":{"ui":"pass","state":"selected","presentation":"sheet"}}},
            {"type":"button","title":"All trips","action":{"id":"all","push":{"ui":"trips","presentation":"page"}}}]}]}
    """)
    private val api = object : ExtensionApiStub() {
        override suspend fun renderUi(extension: String, ui: String, context: ExtensionUiContext?, state: String?): ExtensionView {
            if (ui == "home") return form
            assertEquals("pass", ui)
            assertEquals("selected", state)
            return ExtensionView(title = "Boarding pass", sections = listOf(ExtensionViewSection(items = listOf(
                ExtensionViewItem("row", title = "Departure", value = "09:30"),
                ExtensionViewItem("row", title = "Platform", value = "4"),
            ))))
        }
    }
    private var dark by mutableStateOf(false)
    private var scale by mutableFloatStateOf(1f)

    private fun show() {
        rule.setContent {
            CompositionLocalProvider(LocalDensity provides Density(LocalDensity.current.density, scale)) {
                PersonaTheme(darkTheme = dark, reduceMotion = true) {
                    ExtensionUiPage(api, "travel", "home", "Travel", {}, manager = "trips", onPush = { pushed += it })
                }
            }
        }
        rule.onNodeWithText("Trip details").assertIsDisplayed()
    }

    private fun capture(name: String, sheet: Boolean = false) {
        val directory = System.getenv("PERSONA_SHOTS") ?: return
        rule.waitForIdle()
        val node = if (sheet) rule.onNode(isDialog()) else rule.onRoot()
        val bitmap = node.captureToImage().asAndroidBitmap()
        File(directory).mkdirs()
        File(directory, "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    @Test fun phoneBindsImmediatelyAndFoldingKeepsTheDraft() {
        show()
        val fields = rule.onAllNodes(hasSetTextAction())
        assertTrue(fields[0].fetchSemanticsNode().boundsInRoot.bottom <= fields[1].fetchSemanticsNode().boundsInRoot.top)
        rule.onNodeWithText("Round trip").assertDoesNotExist()
        rule.onNodeWithText("More options").performClick()
        rule.onNodeWithText("Round trip").assertIsDisplayed()
        val result = rule.onNodeWithText("Your destination is on the route.")
        result.assertDoesNotExist()
        fields[0].performTextInput("Osaka")
        result.assertIsDisplayed()
        val header = rule.onNodeWithText("Trip details")
        header.assert(SemanticsMatcher.keyIsDefined(SemanticsProperties.StateDescription)).performClick()
        fields.assertCountEquals(0)
        capture("phone-folded")
        header.performClick()
        fields[0].assertTextContains("Osaka")
        result.assertIsDisplayed()
        capture("phone-light")
        dark = true
        capture("phone-dark")
        scale = 2f
        capture("phone-dark-large")
        dark = false
        capture("phone-light-large")
    }

    @Test @Config(qualifiers = "en-w1100dp-h900dp-mdpi")
    fun tabletPacksFieldsAndStartsFullSpanOnItsOwnLine() {
        show()
        val fields = rule.onAllNodes(hasSetTextAction()).fetchSemanticsNodes().map { it.boundsInRoot }
        assertEquals(3, fields.size)
        assertEquals(fields[0].top, fields[1].top, 1f)
        assertTrue(fields[0].right < fields[1].left)
        assertTrue(fields[2].top >= fields[0].bottom)
        assertTrue(fields[2].width >= fields[0].width * 2)
        capture("tablet-light")
        dark = true
        capture("tablet-dark")
    }

    @Test fun rowAndMenuCopyLocallyWithoutCallingTheApi() {
        show()
        val clipboard = requireNotNull(ApplicationProvider.getApplicationContext<Context>().getSystemService(ClipboardManager::class.java))
        rule.onNodeWithText("Booking code").performClick()
        rule.waitForIdle()
        assertEquals("ABC", clipboard.primaryClip!!.getItemAt(0).text)
        assertEquals("Code copied", ShadowToast.getTextOfLatestToast())
        rule.onNodeWithContentDescription("More actions").performClick()
        rule.onNodeWithText("Copy reference").performClick()
        rule.waitForIdle()
        assertEquals("REF", clipboard.primaryClip!!.getItemAt(0).text)
        assertEquals("Copied", ShadowToast.getTextOfLatestToast())
    }

    @Test @Config(qualifiers = "en-w1100dp-h900dp-mdpi")
    fun threeColumnsWrapAPartialLineBeforeFullSpanAndBindCellExpressions() {
        form = JsonCodec.decodeFromString(ExtensionView.serializer(), """{"sections":[
          {"title":"Trip details","columns":3,"items":[
            {"type":"field","name":"city","label":"Destination","kind":"text","bind":"destination"},
            {"type":"field","name":"station","label":"Station","kind":"text"},
            {"type":"field","name":"train","label":"Train","kind":"text","span":"auto"},
            {"type":"field","name":"seat","label":"Seat","kind":"text"},
            {"type":"field","name":"notes","label":"Notes","kind":"text","span":"full"},
            {"type":"cell_strip","cells":[{"label":{"${'$'}expr":["concat","Travel to ",["get","destination"]]}}]}
          ]}]}""")
        show()
        val fields = rule.onAllNodes(hasSetTextAction())
        val bounds = fields.fetchSemanticsNodes().map { it.boundsInRoot }
        assertEquals(5, bounds.size)
        assertEquals(bounds[0].top, bounds[2].top, 1f)
        assertTrue(bounds[3].top >= bounds[0].bottom)
        assertEquals(bounds[0].width, bounds[3].width, 1f)
        assertTrue(bounds[4].top >= bounds[3].bottom)
        assertTrue(bounds[4].width >= bounds[0].width * 3)
        fields[0].performTextInput("Osaka")
        rule.onNodeWithText("Travel to Osaka").assertIsDisplayed()
        capture("wide-light")
        dark = true
        capture("wide-dark")
    }

    @Test fun sheetClosesOverTheSameFormAndPageKeepsTheNavigationStack() {
        show()
        rule.onAllNodes(hasSetTextAction())[0].performTextInput("Osaka")
        rule.onNodeWithText("View pass").performScrollTo().performClick()
        rule.onNodeWithText("Boarding pass").assertIsDisplayed()
        assertTrue(pushed.isEmpty())
        capture("sheet-light", sheet = true)
        dark = true
        capture("sheet-dark", sheet = true)
        scale = 2f
        capture("sheet-dark-large", sheet = true)
        dark = false
        capture("sheet-light-large", sheet = true)
        rule.onNodeWithContentDescription("Close").performClick()
        rule.onNodeWithText("Boarding pass").assertDoesNotExist()
        scale = 1f
        rule.onAllNodes(hasSetTextAction())[0].assertTextContains("Osaka")
        rule.onNodeWithText("All trips").performScrollTo().performClick()
        assertEquals(listOf(ExtensionUiRoute("travel", "trips", "Travel", depth = 1, manager = "trips")), pushed)
    }
}
