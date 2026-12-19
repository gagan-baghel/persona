package persona.feature.settings

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.ExtensionDetail
import persona.core.contracts.api.ExtensionField
import persona.core.contracts.api.HubExtension
import persona.core.contracts.api.ModelCatalog
import persona.core.contracts.api.ModelConfiguration
import persona.core.contracts.api.ModelConfigurationDraft
import persona.core.contracts.api.ModelPurpose
import persona.core.contracts.api.ModelPurposeDetail
import persona.core.contracts.api.ModelPurposeSave
import persona.core.contracts.api.ProviderModels
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import java.io.File

/**
 * Settings › Extensions › an extension that calls models: its page shows its own model purpose (`extension.<id>`, what
 * is in effect as the Models page says it) and a tap opens that purpose. An extension without one, or switched off, has
 * no row. PNGs land in `build/extension-model-row-shots/` (or `-Dpersona.shots=<dir>`) for review; they are not committed.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h1000dp-xhdpi")
class ExtensionModelRowShotsTest {
    @get:Rule val rule = createComposeRule()

    private fun detail(enabled: Boolean = true) = ExtensionDetail(
        HubExtension("digest", "Daily Digest", "connectors", "running", source = "installed", enabled = enabled, version = "1.2.0",
            description = "Summarizes the day's Inbox into one short morning note."),
        form = listOf(ExtensionField("hour", "integer", title = "Send at", description = "Hour of the day, 0–23.")),
    )

    private val catalog = JsonCodec.decodeFromString<ModelCatalog>(
        """
        {
          "providers": [{"id": "launcher.example", "name": "Example API", "kind": "api", "model": "example-large", "has_key": true}],
          "purposes": [
            {"id": "assistant", "name": "Main conversation", "kind": "launcher"},
            {"id": "extension.digest", "name": "Daily Digest", "group": "Extensions", "kind": "api",
             "effective": {"provider": "launcher.example", "model": "example-large", "effort": "low"},
             "fields": ["provider", "model", "effort"], "provider_ids": ["launcher.example"]}
          ]
        }
        """.trimIndent(),
    )

    private class Models(private val catalog: ModelCatalog) : ModelConfiguration {
        var reads = 0
        override suspend fun catalog(): ModelCatalog { reads++; return catalog }
        override suspend fun purpose(id: String): ModelPurposeDetail = error("not used")
        override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft): ModelPurposeSave = ModelPurposeSave.Conflict
        override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?): ProviderModels? = null
    }

    private fun capture(name: String) {
        rule.waitForIdle()
        val image = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        val dir = File(System.getProperty("persona.shots") ?: "build/extension-model-row-shots").also { it.mkdirs() }
        File(dir, "$name.png").outputStream().use { image.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    private fun show(models: ModelConfiguration?, enabled: Boolean = true, dark: () -> Boolean = { false },
                     onModel: ((String, String?) -> Unit)? = { _, _ -> }) {
        val extensions = object : ExtensionApiStub() {
            override suspend fun extension(id: String) = detail(enabled)
        }
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = dark(), reduceMotion = true) {
                Box(Modifier.testTag("shot").fillMaxSize().background(PersonaTheme.palette.background)) {
                    ExtensionPage(extensions, "digest", {}, models = models, onModel = onModel)
                }
            }
        }
    }

    @Test fun purposeIsTheExtensionsOwn() {
        assertEquals("extension.digest", extensionModelPurposeId("digest"))
        assertEquals("extension.digest", extensionModelPurpose("digest", catalog)?.id)
        assertNull(extensionModelPurpose("weather", catalog))
        assertNull(extensionModelPurpose("", catalog))
    }

    @Test fun rowShowsWhatIsInEffectAndOpensThePurpose() {
        var dark by mutableStateOf(false)
        var opened: Pair<String, String?>? = null
        show(Models(catalog), dark = { dark }) { id, owner -> opened = id to owner }
        rule.waitUntil(5_000) { rule.onAllNodesWithText("Model").fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText("Send at").assertExists()
        capture("extension-model-row-light")
        dark = true
        capture("extension-model-row-dark")

        rule.onNodeWithText("Model").performClick()
        rule.waitForIdle()
        assertEquals("extension.digest" to null, opened)
    }

    @Config(qualifiers = "ja-w390dp-h1000dp-xhdpi")
    @Test fun japaneseNarrowRowFits() {
        show(Models(catalog))
        rule.waitUntil(5_000) { rule.onAllNodesWithText("使用するモデル").fetchSemanticsNodes().isNotEmpty() }
        capture("extension-model-row-ja-390")
    }

    @Test fun noOwnPurposeLeavesTheRowOut() {
        val models = Models(catalog.copy(purposes = catalog.purposes.filterNot { it.id == "extension.digest" }))
        show(models)
        rule.waitUntil(5_000) { rule.onAllNodesWithText("Send at").fetchSemanticsNodes().isNotEmpty() }
        rule.waitUntil(5_000) { models.reads > 0 }
        rule.waitForIdle()
        rule.onNodeWithText("Model").assertDoesNotExist()
    }

    @Test fun switchedOffLeavesTheRowOut() {
        val models = Models(catalog)
        show(models, enabled = false)
        rule.waitUntil(5_000) { rule.onAllNodesWithText("Send at").fetchSemanticsNodes().isNotEmpty() }
        rule.waitForIdle()
        rule.onNodeWithText("Model").assertDoesNotExist()
        assertEquals(0, models.reads)
    }

    @Test fun withoutAnOpenerTheCatalogIsNotRead() {
        val models = Models(catalog)
        show(models, onModel = null)
        rule.waitUntil(5_000) { rule.onAllNodesWithText("Send at").fetchSemanticsNodes().isNotEmpty() }
        rule.waitForIdle()
        rule.onNodeWithText("Model").assertDoesNotExist()
        assertEquals(0, models.reads)
    }
}
