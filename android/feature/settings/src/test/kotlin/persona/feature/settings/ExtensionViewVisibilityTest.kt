package persona.feature.settings

import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.ExtensionView
import persona.core.designsystem.PersonaTheme
import persona.core.domain.views.AssistantCards
import persona.core.domain.views.ViewExpr

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h1200dp")
class ExtensionViewVisibilityTest {
    @get:Rule val rule = createComposeRule()

    @Test fun localPillsReevaluateSectionsAndComponentsInInlineViews() {
        val card = requireNotNull(AssistantCards.parse(viewJson))
        var model by mutableStateOf(card.model)
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                val state = ExtensionViewState(view = card.resolvePage(null, model), visibilityModel = model)
                val handle = ExtensionViewHandle(
                    press = { _, _ -> error("unexpected action") },
                    edit = { _, _ -> error("unexpected edit") },
                    choose = { error("unexpected choice") },
                    open = { error("unexpected navigation") },
                    bind = { name, value -> model = ViewExpr.applyControlBind(model, name, value) },
                )
                ExtensionViewColumn(state, handle)
            }
        }
        assertInitialVisibility()
        rule.onNodeWithText("Results").performClick()
        assertUpdatedVisibility()
        rule.onNodeWithText("Summary").performClick()
        assertInitialVisibility()
    }

    @Test fun lazyPagesHonorTheSameVisibilityAndModelUpdates() {
        val view = JsonCodec.decodeFromString(ExtensionView.serializer(), viewJson)
        var model by mutableStateOf(view.model.orEmpty())
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                val state = ExtensionViewState(view = view, visibilityModel = model)
                val handle = ExtensionViewHandle(
                    press = { _, _ -> error("unexpected action") },
                    edit = { _, _ -> error("unexpected edit") },
                    choose = { error("unexpected choice") },
                    open = { error("unexpected navigation") },
                    bind = { name, value -> model = ViewExpr.applyControlBind(model, name, value) },
                )
                LazyColumn { extensionViewItems("test", state, handle) }
            }
        }
        assertInitialVisibility()
        rule.onNodeWithText("Results").performClick()
        assertUpdatedVisibility()
    }

    private fun assertInitialVisibility() {
        rule.onNodeWithText("Always shown").assertIsDisplayed()
        rule.onNodeWithText("Hidden literal").assertDoesNotExist()
        rule.onNodeWithText("Result details").assertDoesNotExist()
        rule.onNodeWithText("Result value").assertDoesNotExist()
        rule.onNodeWithText("Hidden control").assertDoesNotExist()
    }

    private fun assertUpdatedVisibility() {
        rule.onNodeWithText("Always shown").assertIsDisplayed()
        rule.onNodeWithText("Result details").assertIsDisplayed()
        rule.onNodeWithText("Result value").assertIsDisplayed()
        rule.onNodeWithText("Hidden literal").assertDoesNotExist()
        rule.onNodeWithText("Hidden control").assertDoesNotExist()
    }

    private val viewJson = """
        {
          "fallback":"Summary and results",
          "model":{"tab":"summary"},
          "sections":[
            {"items":[
              {"type":"control_bar","kind":"pills","bind":"tab",
                "options":[{"label":"Summary","value":"summary"},{"label":"Results","value":"results"}]},
              {"type":"control_bar","kind":"pills","bind":"tab","label":"Hidden control","visible":false,
                "options":[{"label":"Summary","value":"summary"},{"label":"Results","value":"results"}]},
              {"type":"text","text":"Always shown"},
              {"type":"text","text":"Hidden literal","visible":false},
              {"type":"text","text":"Result value","visible":{"${'$'}expr":["eq",["get","tab"],"results"]}}
            ]},
            {"title":"Result details","visible":{"${'$'}expr":["eq",["get","tab"],"results"]},
              "items":[{"type":"text","text":"The check is complete."}]}
          ]
        }
    """.trimIndent()
}
