package persona.feature.settings

import android.graphics.Bitmap
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.unit.Density
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.flow.flowOf
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.*
import persona.core.contracts.generated.ExtensionWebBundle
import persona.core.designsystem.*

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w390dp-h844dp-xhdpi")
class ExtensionWebBundleShotsTest {
    @get:Rule val rule = createComposeRule()

    private val pending = bundleStatus().let { status ->
        status.copy(state = WebBundleState.Pending, grant = null,
            actions = status.actions.copy(biometric = listOf("delete"), biometricOrConfirm = listOf("share")))
    }

    @Test fun discoveryRoutesToNativeReviewAndStandardViewWithoutRunningGuestCode() {
        val bundles = BundleApi(pending)
        var rendered: String? = null
        val extensions = object : ExtensionApiStub() {
            override val webBundles = flowOf(bundles)
            override suspend fun uiPlaces(placement: String, launcher: String?, machine: String?) = listOf(
                ExtensionUiPlace("notes", "report", "Notes", "nav_page", manager = "work",
                    webBundle = ExtensionWebBundle(pending.tier, pending.entry), fallbackUi = "plain"))
            override suspend fun renderUi(extension: String, ui: String, context: ExtensionUiContext?, state: String?): ExtensionView {
                rendered = ui
                return ExtensionView(title = "Standard notes")
            }
        }
        rule.setContent { PersonaTheme { ExtensionUiPage(extensions, "notes", "report", "Notes", {}, manager = "work") } }
        rule.onNodeWithText("Allow and open").assertExists()
        rule.onNodeWithText("Requires biometrics").assertExists()
        rule.onNodeWithText("Requires biometrics, or your confirmation if unavailable").assertExists()
        assertNull(rendered)
        rule.onNodeWithText("Standard view").performClick()
        rule.waitForIdle()
        assertEquals("plain", rendered)
    }

    @Test fun nativeReviewAndConfirmationRemainAboveContentAcrossStyles() {
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        var scale by mutableFloatStateOf(1f)
        var page by mutableStateOf(pending)
        var prompt by mutableStateOf<WebBundlePage.Confirmation?>(null)
        rule.setContent {
            CompositionLocalProvider(LocalDensity provides Density(LocalDensity.current.density, scale)) {
                PersonaTheme(style = style, darkTheme = dark, reduceMotion = true) {
                    JPage("Notes", edges = false, onBack = {}) { padding ->
                        Column(Modifier.fillMaxSize().padding(padding)) {
                            WebBundleControls(page, false, {}, {})
                            if (!page.enabled) WebBundleReview(page, false) {}
                        }
                    }
                    prompt?.let { WebBundleConfirmation("Notes", it) }
                }
            }
        }
        for (look in AppStyle.entries) for (night in listOf(false, true)) {
            style = look
            dark = night
            val prefix = "$look-${if (night) "dark" else "light"}"
            for (size in listOf(1f, 2f)) {
                scale = size
                page = pending.copy(provenance = if (size == 1f) WebBundleSource.ThirdParty else WebBundleSource.Unsigned, revoked = size == 2f)
                rule.onNodeWithText("Standard view").assertIsDisplayed()
                rule.onNodeWithText("Allow and open").assertExists()
                capture("$prefix-review-$size", rule.onRoot())
                page = bundleStatus().copy(provenance = WebBundleSource.Official)
                val stop = rule.onNodeWithContentDescription("Stop and revoke access").assertIsDisplayed()
                capture("$prefix-controls-$size", stop.onParent())
                val confirm = WebBundlePage.Confirmation("delete", true, CompletableDeferred())
                prompt = confirm
                capture("$prefix-confirm-$size", rule.onNode(isDialog()))
                rule.onNodeWithText("Allow once").performClick()
                assertTrue(confirm.answer.isCompleted)
                prompt = null
                rule.waitForIdle()
            }
        }
    }

    private fun capture(name: String, node: SemanticsNodeInteraction) {
        rule.waitForIdle()
        val image = node.captureToImage().asAndroidBitmap()
        assertTrue(image.width > 0 && image.height > 0)
        val target = System.getenv("PERSONA_BUNDLE_SHOTS") ?: return
        File(target, "$name.png").outputStream().use { image.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }
}
