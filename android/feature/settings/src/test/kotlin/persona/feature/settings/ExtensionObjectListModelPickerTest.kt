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
import androidx.compose.ui.test.SemanticsNodeInteraction
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.filterToOne
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasContentDescription
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.flowOf
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.addJsonObject
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonArray
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Machine
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.ExtensionDetail
import persona.core.contracts.api.ExtensionField
import persona.core.contracts.api.ExtensionItems
import persona.core.contracts.api.HubExtension
import persona.core.contracts.api.HubLauncher
import persona.core.contracts.api.LauncherModels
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

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h1800dp-xhdpi")
class ExtensionObjectListModelPickerTest {
    @get:Rule val rule = createComposeRule()

    private val machines = listOf(
        Machine("mac-a", name = "MacBook Pro", os = "darwin", online = true),
        Machine("linux-b", name = "Build Box", os = "linux", online = true),
    )

    private val launchers = listOf(
        HubLauncher("synth-fixed", displayName = "Synth Fixed", source = "persona"),
        HubLauncher("synth-pass", displayName = "Synth Pass", source = "persona"),
    )

    private val fixedModels = LauncherModels(
        agent = "claude",
        modelPolicy = "fixed",
        models = listOf(
            AgentModel(id = "default", name = "Default", resolved = "synth-alpha", isDefault = true),
            AgentModel(id = "synth-alpha", name = "Synth Alpha", efforts = listOf("low", "high"), defaultEffort = "high"),
            AgentModel(id = "synth-beta", name = "Synth Beta", efforts = listOf("medium")),
        ),
    )

    private val passthroughProviderModels = ProviderModels(
        agent = "claude",
        modelPolicy = "passthrough",
        machine = "mac-a",
        models = listOf(
            AgentModel(id = "synth-rec", name = "Synth Rec", efforts = listOf("low", "medium", "high", "max")),
        ),
    )

    private val fixedProviderModels = ProviderModels(
        agent = "claude",
        modelPolicy = "fixed",
        machine = "mac-a",
        models = fixedModels.models,
    )

    private val rowFields = listOf(
        ExtensionField(name = "prefix", type = "string", title = "Command prefix", required = true),
        ExtensionField(name = "machine", type = "string", title = "Computer", format = "machine"),
        ExtensionField(name = "launcher", type = "string", title = "Launcher", format = "launcher"),
        ExtensionField(
            name = "model",
            type = "string",
            title = "Model",
            format = "model",
            launcherField = "launcher",
            machineField = "machine",
        ),
        ExtensionField(
            name = "effort",
            type = "string",
            title = "Reasoning effort",
            format = "effort",
            modelField = "model",
        ),
    )

    private val aliasesField = ExtensionField(
        name = "aliases",
        type = "array",
        title = "Routing rules",
        uniqueItems = true,
        maxItems = 8,
        default = buildJsonArray {
            addJsonObject {
                put("prefix", "/alpha")
                put("launcher", "synth-fixed")
                put("model", "synth-alpha")
                put("effort", "high")
            }
        },
        items = ExtensionItems(type = "object", fields = rowFields),
    )

    private fun fakeModelConfig(
        providerCalls: MutableList<Pair<String, String?>> = mutableListOf(),
        answer: (String, String?) -> ProviderModels? = { provider, _ ->
            when (provider) {
                "launcher.synth-fixed" -> fixedProviderModels
                "launcher.synth-pass" -> passthroughProviderModels
                else -> null
            }
        },
    ): ModelConfiguration = object : ModelConfiguration {
        override suspend fun catalog() = ModelCatalog()
        override suspend fun purpose(id: String) = ModelPurposeDetail(ModelPurpose(id = id))
        override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft) = ModelPurposeSave.Conflict
        override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?): ProviderModels? {
            providerCalls += provider to machine
            return answer(provider, machine)
        }
    }

    private fun capture(name: String, node: SemanticsNodeInteraction = rule.onNodeWithTag("shot")) {
        rule.waitForIdle()
        val image = node.captureToImage().asAndroidBitmap()
        assertTrue(image.width > 0 && image.height > 0)
        val outDir = (System.getenv("PERSONA_SHOTS_DIR") ?: System.getProperty("persona.shots.dir"))
            ?.takeIf { it.isNotBlank() }?.let(::File) ?: File("build/extension-object-lists-shots")
        outDir.mkdirs()
        File(outDir, "$name.png").outputStream().use { image.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    @Test fun objectListsModelAndEffortPickersWorkAndRenderLightDark360dp() {
        var dark by mutableStateOf(false)
        val savedConfigs = mutableListOf<JsonObject>()
        val providerCalls = mutableListOf<Pair<String, String?>>()
        val machineCalls = mutableListOf<Pair<String, String>>()
        val initialConfig = buildJsonObject {
            putJsonArray("aliases") {
                addJsonObject {
                    put("prefix", "/fixed-warn")
                    put("machine", "mac-a")
                    put("launcher", "synth-fixed")
                    put("model", "synth-unlisted")
                }
                addJsonObject {
                    put("prefix", "/effort-warn")
                    put("machine", "mac-a")
                    put("launcher", "synth-fixed")
                    put("model", "synth-beta")
                    put("effort", "high")
                }
                addJsonObject {
                    put("prefix", "/pass")
                    put("launcher", "synth-pass")
                    put("model", "synth-rec")
                    put("effort", "high")
                }
            }
        }
        var current = ExtensionDetail(
            extension = HubExtension("example-router", "Command Router", "connectors", "running", version = "2.0.0", source = "installed", enabled = true),
            form = listOf(aliasesField),
            config = initialConfig,
        )
        val api = object : ExtensionApiStub() {
            override suspend fun extension(id: String) = current
            override suspend fun setConfig(id: String, config: JsonObject, expectedRevision: String?): ExtensionDetail {
                savedConfigs += config
                current = current.copy(config = config)
                return current
            }
        }
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = dark, reduceMotion = true) {
                Box(Modifier.testTag("shot").fillMaxSize().background(PersonaTheme.palette.background)) {
                    ExtensionPage(
                        extensions = api,
                        extensionId = "example-router",
                        onBack = {},
                        machines = flowOf(machines),
                        launchers = { launchers },
                        models = fakeModelConfig(providerCalls),
                        launcherModels = { machineId, launcher ->
                            machineCalls += machineId to launcher
                            if (launcher == "synth-fixed") fixedModels else null
                        },
                    )
                }
            }
        }

        // Wait for catalogs to load and inline warnings on rows 0 and 1 to render without dropping saved values.
        rule.waitUntil(5_000) {
            rule.onAllNodesWithText("Model “synth-unlisted” is not offered by “synth-fixed”.", substring = true)
                .fetchSemanticsNodes().isNotEmpty()
        }
        rule.onNodeWithTag("field-warning-aliases[0].model").performScrollTo().assertIsDisplayed()
        rule.onNodeWithTag("field-warning-aliases[1].effort").performScrollTo().assertIsDisplayed()
        // Rows 0 and 1 share (mac-a, synth-fixed) -> deduplicated to 1 machine call; row 2 used provider models.
        assertEquals(listOf("mac-a" to "synth-fixed"), machineCalls)
        assertEquals(listOf("launcher.synth-pass" to null), providerCalls)

        // Capture 360dp light and dark main view with object-list cards + warnings.
        dark = false
        capture("object-list-warnings-360dp-light")
        dark = true
        capture("object-list-warnings-360dp-dark")

        // Open Fixed model picker on row 0: shows "Use launcher default" + display name (ID), no custom input.
        dark = false
        rule.onNodeWithTag("model-picker-aliases[0].model").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNode(isDialog()).assertExists()
        rule.onAllNodesWithText("Use launcher default").filterToOne(hasAnyAncestor(isDialog())).assertIsDisplayed()
        rule.onAllNodesWithText("Synth Alpha (synth-alpha)").filterToOne(hasAnyAncestor(isDialog())).assertIsDisplayed()
        assertTrue(rule.onAllNodesWithText("Custom model ID").fetchSemanticsNodes().isEmpty())
        capture("model-picker-fixed-360dp-light", rule.onNode(isDialog()))
        rule.onAllNodesWithText("Synth Alpha (synth-alpha)").filterToOne(hasAnyAncestor(isDialog())).performClick()
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithText("synth-unlisted", substring = true).fetchSemanticsNodes().isEmpty())

        // Open Effort picker on row 1 (Synth Beta supports only Medium, saved High preserved with warning):
        rule.onNodeWithTag("effort-picker-aliases[1].effort").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("Use model/launcher default").filterToOne(hasAnyAncestor(isDialog())).assertIsDisplayed()
        rule.onAllNodesWithText("High (unsupported)").filterToOne(hasAnyAncestor(isDialog())).assertIsDisplayed()
        rule.onAllNodesWithText("Medium").filterToOne(hasAnyAncestor(isDialog())).assertIsDisplayed()
        assertTrue(rule.onAllNodesWithText("Max").fetchSemanticsNodes().isEmpty())
        capture("effort-picker-360dp-light", rule.onNode(isDialog()))
        rule.onAllNodesWithText("Medium").filterToOne(hasAnyAncestor(isDialog())).performClick()
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithText("is not supported by this model", substring = true).fetchSemanticsNodes().isEmpty())

        // Interactive model switch on row 1 from Synth Beta (effort Medium) to Synth Alpha (Low/High) clears Medium.
        rule.onNodeWithTag("model-picker-aliases[1].model").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("Synth Alpha (synth-alpha)").filterToOne(hasAnyAncestor(isDialog())).performClick()
        rule.waitForIdle()

        // Open Passthrough model picker on row 2: shows suggestions AND custom model ID entry.
        dark = true
        rule.onNodeWithTag("model-picker-aliases[2].model").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNode(isDialog()).assertExists()
        rule.onAllNodesWithText("Synth Rec (synth-rec)").filterToOne(hasAnyAncestor(isDialog())).assertIsDisplayed()
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("model-custom-input"))).performTextInput("custom-gateway-v2")
        capture("model-picker-passthrough-360dp-dark", rule.onNode(isDialog()))
        rule.onAllNodesWithText("Use custom ID").filterToOne(hasAnyAncestor(isDialog())).performClick()
        rule.waitForIdle()
        rule.onNodeWithText("custom-gateway-v2").assertExists()

        // Remove all 3 rows (no secret-deletion confirmation dialog!) -> explicit [] + Restore defaults appears.
        dark = false
        rule.onNode(hasContentDescription("Remove /fixed-warn")).performScrollTo().performClick()
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithText("Remove entry").fetchSemanticsNodes().isEmpty())
        rule.onNode(hasContentDescription("Remove /effort-warn")).performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNode(hasContentDescription("Remove /pass")).performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Restore defaults").performScrollTo().assertIsDisplayed()
        capture("object-list-cleared-360dp-light")
        dark = true
        capture("object-list-cleared-360dp-dark")
        dark = false

        // Saving while cleared sends explicit empty array [].
        rule.onNodeWithText("Save").performScrollTo().performClick()
        rule.waitUntil(5_000) { savedConfigs.isNotEmpty() }
        assertEquals(buildJsonObject { putJsonArray("aliases") {} }, savedConfigs.last())

        // Tapping Restore defaults brings back default row and saves without "aliases" key.
        rule.onNodeWithText("Restore defaults").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("/alpha").onFirst().performScrollTo().assertIsDisplayed()
        rule.onNodeWithText("Save").performScrollTo().performClick()
        rule.waitUntil(5_000) { savedConfigs.size >= 2 }
        assertFalse("aliases" in savedConfigs.last())
    }

    @Test fun olderHubAndUnboundFormatsFallBackToPlainText() {
        val legacyDetail = ExtensionDetail(
            extension = HubExtension("example-legacy", "Legacy Extension", "connectors", "running", enabled = true),
            form = listOf(
                ExtensionField(name = "launcher", type = "string", title = "Launcher", format = "launcher"),
                ExtensionField(name = "bound_model", type = "string", title = "Bound model", format = "model", launcherField = "launcher"),
                ExtensionField(name = "bound_effort", type = "string", title = "Bound effort", format = "effort", modelField = "bound_model"),
                ExtensionField(name = "bare_model", type = "string", title = "Bare model", format = "model"),
                ExtensionField(name = "bare_effort", type = "string", title = "Bare effort", format = "effort"),
            ),
            config = buildJsonObject {
                put("launcher", "synth-fixed")
                put("bound_model", "saved-legacy-model")
                put("bound_effort", "medium")
                put("bare_model", "plain-model")
                put("bare_effort", "low")
            },
        )
        val api = object : ExtensionApiStub() {
            override suspend fun extension(id: String) = legacyDetail
        }
        rule.setContent {
            PersonaTheme(style = AppStyle.Glass, darkTheme = false, reduceMotion = true) {
                Box(Modifier.testTag("shot").fillMaxSize().background(PersonaTheme.palette.background)) {
                    ExtensionPage(
                        extensions = api,
                        extensionId = "example-legacy",
                        onBack = {},
                        launchers = { launchers },
                        // Older hub answers 404 -> null catalog for every provider.
                        models = fakeModelConfig(answer = { _, _ -> null }),
                    )
                }
            }
        }

        rule.waitUntil(5_000) {
            rule.onAllNodesWithText("saved-legacy-model").fetchSemanticsNodes().isNotEmpty()
        }
        // Bound fields on an older hub with null catalog fall back to plain text fields keeping saved values.
        rule.onNodeWithTag("model-text-bound_model").performScrollTo().assertIsDisplayed()
        rule.onNodeWithTag("effort-text-bound_effort").performScrollTo().assertIsDisplayed()
        // Unbound format: "model" / "effort" without launcher_field / model_field also stay plain text fields.
        rule.onNodeWithText("plain-model").performScrollTo().assertIsDisplayed()
        rule.onNodeWithText("low").performScrollTo().assertIsDisplayed()
    }
}
