package persona.feature.settings

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.ModelCatalog
import persona.core.contracts.api.ModelConfiguration
import persona.core.contracts.api.ModelConfigurationDraft
import persona.core.contracts.api.ModelProfileTier
import persona.core.contracts.api.ModelProfileTierCandidate
import persona.core.contracts.api.ModelProvider
import persona.core.contracts.api.ModelPurpose
import persona.core.contracts.api.ModelRole
import persona.core.contracts.api.ModelRolesView
import persona.core.contracts.api.ProviderModels
import persona.core.designsystem.InWindowLayerHost
import persona.core.designsystem.InWindowLayers
import persona.core.designsystem.LocalInWindowLayers
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import java.io.File

/**
 * The collaboration-role policy controls (web #30373): the list's restrained read-only / always / ordered tags and the
 * editor's fallback strategy, hand-off, read-only Plan lock, permission, and non-blocking fallback-diversity hint.
 * Written to `build/collaboration-roles-shots/` (or `-Dpersona.shots=<dir>`) to look at, light and dark.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h2100dp-xhdpi")
class CollaborationRolesShotsTest {
    @get:Rule val rule = createComposeRule()

    private val providers = listOf(ModelProvider(
        id = "launcher.example", name = "Example", kind = "launcher",
        permissionModes = listOf("default", "acceptEdits", "plan"),
    ))
    private val view = ModelRolesView(7, linkedMapOf(
        "review" to ModelRole(ModelProfileTier(
            launcher = "example", model = "example-pro", displayName = "Reviewer",
            description = "Checks results before they ship", candidatePolicy = "ordered",
            delegationMode = "always", readonly = true,
            candidates = listOf(
                ModelProfileTierCandidate(launcher = "example", model = "example-pro", permissionMode = "plan"),
                ModelProfileTierCandidate(launcher = "example", model = "example-lite", permissionMode = "acceptEdits"),
            ),
        )),
        "dev" to ModelRole(ModelProfileTier(launcher = "example", model = "example-pro", displayName = "Developer")),
    ))

    private object Models : ModelConfiguration {
        override suspend fun catalog() = ModelCatalog(providers = listOf(ModelProvider(
            id = "launcher.example", name = "Example", kind = "launcher",
            permissionModes = listOf("default", "acceptEdits", "plan"),
        )))
        override suspend fun purpose(id: String): persona.core.contracts.api.ModelPurposeDetail = error("unused")
        override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft): persona.core.contracts.api.ModelPurposeSave = error("unused")
        override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?) = ProviderModels(
            agent = "claude", models = listOf(AgentModel(id = "example-pro", name = "Example Pro", efforts = listOf("low", "high"))),
            machine = "",
        )
    }

    @Test fun roleListShowsRestrainedPolicyTags() {
        val dark = mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark.value, reduceMotion = true) {
                Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background).testTag("roles-shot")) {
                    LazyColumn(Modifier.fillMaxSize()) {
                        collaborationRolesSection(CollaborationRolesState(view = view), providers, onOpen = {}, onReload = {})
                    }
                }
            }
        }
        rule.onNodeWithText("Read-only").assertIsDisplayed()
        rule.onNodeWithText("Always hand off").assertIsDisplayed()
        rule.onNodeWithText("In order").assertIsDisplayed()
        capture("roles-shot", "policy-list-light")
        rule.runOnIdle { dark.value = true }
        capture("roles-shot", "policy-list-dark")
    }

    @Test fun roleEditorShowsThePolicyControlsAndPlanLock() {
        val dark = mutableStateOf(false)
        val editor = view.openEditor("review")
        val binding = RoleBindingCatalog(providers, Models, providersApi = null, machine = null)
        rule.setContent {
            PersonaTheme(darkTheme = dark.value, reduceMotion = true) {
                val layers = remember { InWindowLayers() }
                CompositionLocalProvider(LocalInWindowLayers provides layers) {
                    Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background).testTag("roles-shot")) {
                        CollaborationRoleEditor(editor, CollaborationRolesState(view = view), binding,
                            onSave = {}, onDelete = {}, onReload = {}, onClose = {})
                        InWindowLayerHost(layers)
                    }
                }
            }
        }
        rule.onNodeWithTag("collaboration-role-editor").assertIsDisplayed()
        rule.onNodeWithText("Try them in order").assertIsDisplayed()
        rule.onNodeWithText("Always hand off").assertIsDisplayed()
        rule.onNodeWithText("Read-only role").assertIsDisplayed()
        rule.onNodeWithText("Plan").assertIsDisplayed()
        rule.onNodeWithText("Read-only roles run with Plan permission. The hub refuses write permissions and write dispatches.")
            .assertIsDisplayed()
        rule.onNodeWithText("All fallbacks use the same source. Another source would keep the role running if this one is unavailable.")
            .assertIsDisplayed()
        capture("roles-shot", "policy-editor-light")
        rule.runOnIdle { dark.value = true }
        capture("roles-shot", "policy-editor-dark")
    }

    private fun capture(tag: String, filename: String) {
        val directory = File(System.getProperty("persona.shots") ?: "build/collaboration-roles-shots").also { it.mkdirs() }
        val image = rule.onNodeWithTag(tag).captureToImage().asAndroidBitmap()
        File(directory, "$filename.png").outputStream().use { assertTrue(image.compress(Bitmap.CompressFormat.PNG, 100, it)) }
    }
}
