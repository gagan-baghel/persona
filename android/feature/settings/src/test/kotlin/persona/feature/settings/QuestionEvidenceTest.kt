package persona.feature.settings

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertHasNoClickAction
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.VisualAnswersDensity
import persona.core.designsystem.AppStyle
import persona.core.designsystem.AssistantVisualSettings
import persona.core.designsystem.LocalAssistantVisualSettings
import persona.core.designsystem.LocalViewBlocks
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.QuestionEvidence
import persona.core.designsystem.Tokens

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w390dp-h850dp-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class QuestionEvidenceTest {
    @get:Rule val rule = createComposeRule()

    @Test fun malformedGraphUsesFallbackBeforeLayout() {
        val context = JsonCodec.parseToJsonElement("""{
            "fallback":"The original evidence summary",
            "sections":[{"items":[{"type":"graph","layout":"tree",
                "nodes":[{"id":"root","title":"First"},{"id":"a","title":"Second"},{"id":"b","title":"Third"}],
                "edges":[{"from":"root","to":"a"},{"from":"a","to":"b"},{"from":"b","to":"a"}]}]}]
        }""")
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                CompositionLocalProvider(LocalViewBlocks provides PersonaViewBlocks.blocks) {
                    QuestionEvidence(context)
                }
            }
        }
        rule.onNodeWithText("The original evidence summary").assertIsDisplayed().assertHasNoClickAction()
        rule.onNodeWithText("First").assertDoesNotExist()
    }

    @Test fun densitiesExposeEvidenceWithoutRenderingItsCommands() {
        val context = JsonCodec.parseToJsonElement("""{
            "fallback":"[Evidence summary](https://example.com)",
            "search":{"placeholder":"Injected search","action":{"id":"search"}},
            "pages":{"details":{"sections":[{"items":[{"type":"text","text":"Injected page"}]}]}},
            "sections":[{"title":"Timing details",
                "link":{"title":"Injected section link","action":{"id":"more","push":{"page":"details"}}},
                "items":[
                    {"type":"row","title":"First option took three seconds",
                     "action":{"id":"row","push":{"page":"details"}}},
                    {"type":"button","title":"Injected mutation","action":{"id":"mutate","set":{"choice":"first"}}},
                    {"type":"field","name":"reply","label":"Injected input"},
                    {"type":"html","html":"<p>Injected HTML</p>"}]}]
        }""")
        val density = mutableStateOf(VisualAnswersDensity.TextOnly)
        val dark = mutableStateOf(false)
        val style = mutableStateOf(AppStyle.Glass)
        rule.setContent {
            PersonaTheme(darkTheme = dark.value, reduceMotion = true, style = style.value) {
                Column(Modifier.fillMaxWidth().background(PersonaTheme.palette.background).padding(Tokens.Space.l).testTag("question-evidence")) {
                    CompositionLocalProvider(
                        LocalViewBlocks provides PersonaViewBlocks.blocks,
                        LocalAssistantVisualSettings provides AssistantVisualSettings(density = density.value),
                    ) {
                        QuestionEvidence(context)
                    }
                }
            }
        }
        val fallback = rule.onNodeWithText("[Evidence summary](https://example.com)")
        val detail = rule.onNodeWithText("First option took three seconds")
        fallback.assertIsDisplayed().assertHasNoClickAction()
        detail.assertDoesNotExist()
        rule.onNodeWithText("Show details").assertDoesNotExist()

        density.value = VisualAnswersDensity.Compact
        fallback.assertIsDisplayed()
        detail.assertDoesNotExist()
        rule.onNodeWithText("Show details").performClick()
        detail.assertIsDisplayed().assertHasNoClickAction()
        rule.onNodeWithText("Hide details").performClick()
        detail.assertDoesNotExist()

        density.value = VisualAnswersDensity.Auto
        detail.assertIsDisplayed().assertHasNoClickAction()
        fallback.assertDoesNotExist()
        for (hidden in listOf("Injected search", "Injected page", "Injected section link", "Injected mutation", "Injected input", "Injected HTML")) {
            rule.onNodeWithText(hidden).assertDoesNotExist()
        }

        val shotDir = System.getenv("PERSONA_ANDROID_V15_SHOTS")?.let(::File) ?: return
        for (appStyle in AppStyle.entries) for (darkTheme in listOf(false, true)) {
            style.value = appStyle
            dark.value = darkTheme
            rule.waitForIdle()
            val image = rule.onNodeWithTag("question-evidence").captureToImage().asAndroidBitmap()
            val name = "question-evidence-${appStyle.name.lowercase()}-${if (darkTheme) "dark" else "light"}.png"
            File(shotDir, name).outputStream().use { assertTrue(image.compress(Bitmap.CompressFormat.PNG, 100, it)) }
        }
    }
}
