package persona.feature.settings

import android.graphics.Bitmap
import android.graphics.Color as AndroidColor
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assert
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.ExtensionViewBadge
import persona.core.contracts.api.ExtensionViewFact
import persona.core.contracts.api.ExtensionViewItem
import persona.core.contracts.api.ExtensionViewThumbnail
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.IOException

/**
 * UI version 16 `Header.thumbnail` rendering, broken-image collapse, accessibility and light/dark verification.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h1200dp-xhdpi")
class ExtensionHeaderThumbnailShotsTest {
    @get:Rule val rule = createComposeRule()

    private val widePath = "/api/v1/extensions/catalog/-/image/wide_cover"
    private val squarePath = "/api/v1/extensions/catalog/-/image/square_cover"
    private val brokenPath = "/api/v1/extensions/catalog/-/image/broken_cover"

    private fun solidPng(width: Int, height: Int, argb: Int): ByteArray {
        val bmp = Bitmap.createBitmap(width, height, Bitmap.Config.ARGB_8888)
        bmp.eraseColor(argb)
        return ByteArrayOutputStream().use { out ->
            bmp.compress(Bitmap.CompressFormat.PNG, 100, out)
            bmp.recycle()
            out.toByteArray()
        }
    }

    private fun makeHandle(): ExtensionViewHandle {
        val context = ApplicationProvider.getApplicationContext<android.content.Context>()
        val wideBytes = solidPng(160, 90, AndroidColor.rgb(42, 118, 186))
        val squareBytes = solidPng(96, 96, AndroidColor.rgb(186, 112, 54))
        val loader = extensionPictureLoader(context, fetch = { path ->
            when (path) {
                widePath -> wideBytes
                squarePath -> squareBytes
                brokenPath -> throw IOException("cover unavailable")
                else -> throw IOException("unexpected path $path")
            }
        }, maxMemoryBytes = 2L * 1024 * 1024)
        return ExtensionViewHandle(press = { _, _ -> }, edit = { _, _ -> }, choose = {}, open = {}, pictures = loader)
    }

    private fun wideHeader() = ExtensionViewItem(
        type = "header",
        title = "Field recordings",
        subtitle = "Sounds of the coast recorded at dawn across three rocky coves with steady wind and surf.",
        thumbnail = ExtensionViewThumbnail(ref = "coast-cover", path = widePath, aspect = "wide"),
        badges = listOf(ExtensionViewBadge("New", "positive"), ExtensionViewBadge("Live", "neutral")),
        facts = listOf(ExtensionViewFact("Tracks", "8"), ExtensionViewFact("Duration", "32 min")),
    )

    private fun squareHeader() = ExtensionViewItem(
        type = "header",
        title = "Morning edition",
        subtitle = "Daily essays and audio notes.",
        thumbnail = ExtensionViewThumbnail(ref = "edition-cover", path = squarePath, aspect = "square"),
        badges = listOf(ExtensionViewBadge("Saved", "neutral")),
        facts = listOf(ExtensionViewFact("Issues", "14")),
    )

    private fun brokenHeader() = ExtensionViewItem(
        type = "header",
        title = "Fallback title",
        subtitle = "Cover failed to load so the header degrades cleanly to text.",
        thumbnail = ExtensionViewThumbnail(ref = "missing-cover", path = brokenPath, aspect = "wide"),
        badges = listOf(ExtensionViewBadge("Offline", "caution")),
        facts = listOf(ExtensionViewFact("Items", "5")),
    )

    @Test fun wideThumbnailRendersWideCoverMultilineSubtitleAndHeadingSemantics() {
        val handle = makeHandle()
        val item = wideHeader()
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(400.dp).background(PersonaTheme.palette.background).padding(Tokens.Space.l)) {
                    CodeHeader(item, handle, Modifier.fillMaxWidth())
                }
            }
        }
        rule.waitForIdle()
        val thumbBounds = rule.onNodeWithTag("extension-header-thumbnail").assertIsDisplayed().getUnclippedBoundsInRoot()
        val width = thumbBounds.right - thumbBounds.left
        val height = thumbBounds.bottom - thumbBounds.top
        assertTrue("Expected wide thumbnail width ($width) > height ($height)", width > height * 1.5f)
        assertTrue("Expected compact height near 64dp, got $height", height in 56.dp..72.dp)

        rule.onNodeWithText("Field recordings")
            .assertIsDisplayed()
            .assert(SemanticsMatcher.keyIsDefined(SemanticsProperties.Heading))
        val subtitleBounds = rule.onNodeWithText(item.subtitle!!).assertIsDisplayed().getUnclippedBoundsInRoot()
        assertTrue("Expected multi-line wrapped subtitle height > 28dp, got ${subtitleBounds.bottom - subtitleBounds.top}",
            (subtitleBounds.bottom - subtitleBounds.top) > 28.dp)
        rule.onNodeWithText("New").assertIsDisplayed()
        rule.onNodeWithText("8").assertIsDisplayed()
    }

    @Test fun squareThumbnailRendersSquareCover() {
        val handle = makeHandle()
        val item = squareHeader()
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(400.dp).background(PersonaTheme.palette.background).padding(Tokens.Space.l)) {
                    CodeHeader(item, handle, Modifier.fillMaxWidth())
                }
            }
        }
        rule.waitForIdle()
        val thumbBounds = rule.onNodeWithTag("extension-header-thumbnail").assertIsDisplayed().getUnclippedBoundsInRoot()
        val width = thumbBounds.right - thumbBounds.left
        val height = thumbBounds.bottom - thumbBounds.top
        val ratio = width.value / height.value
        assertTrue("Expected square aspect ratio ~1.0, got $ratio ($width x $height)", ratio in 0.9f..1.1f)
        rule.onNodeWithText("Morning edition").assertIsDisplayed()
    }

    @Test fun brokenAndUnloadableThumbnailsCollapseToCleanTextOnly() {
        val handle = makeHandle()
        var current by mutableStateOf(brokenHeader())
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(400.dp).background(PersonaTheme.palette.background).padding(Tokens.Space.l)) {
                    CodeHeader(current, handle, Modifier.fillMaxWidth())
                }
            }
        }
        rule.waitUntil(timeoutMillis = 5_000) {
            rule.onAllNodesWithTag("extension-header-thumbnail").fetchSemanticsNodes().isEmpty()
        }
        rule.onNodeWithText("Fallback title").assertIsDisplayed()
        rule.onNodeWithText("Cover failed to load so the header degrades cleanly to text.").assertIsDisplayed()
        rule.onNodeWithText("Offline").assertIsDisplayed()

        // Unsigned ref-only thumbnail collapses immediately without reserving a box.
        current = ExtensionViewItem(
            type = "header",
            title = "Unsigned ref",
            subtitle = "No hub-signed path yet",
            thumbnail = ExtensionViewThumbnail(ref = "unsign", aspect = "wide"),
        )
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithTag("extension-header-thumbnail").fetchSemanticsNodes().isEmpty())
        rule.onNodeWithText("Unsigned ref").assertIsDisplayed()

        // Non-HTTPS URL is rejected and collapses immediately.
        current = ExtensionViewItem(
            type = "header",
            title = "Insecure URL",
            thumbnail = ExtensionViewThumbnail(url = "http://example.com/cover.jpg", aspect = "square"),
        )
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithTag("extension-header-thumbnail").fetchSemanticsNodes().isEmpty())
        rule.onNodeWithText("Insecure URL").assertIsDisplayed()
    }

    @Test fun rendersWideSquareAndFallbackInLightAndDarkAcrossStyles() {
        val handle = makeHandle()
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        val outDir = File(System.getProperty("persona.shots") ?: "build/header-thumbnail-shots").also { it.mkdirs() }

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                Column(
                    Modifier
                        .testTag("shot")
                        .width(400.dp)
                        .background(PersonaTheme.palette.background)
                        .padding(Tokens.Space.l),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
                ) {
                    CodeHeader(wideHeader(), handle, Modifier.fillMaxWidth())
                    CodeHeader(squareHeader(), handle, Modifier.fillMaxWidth())
                    CodeHeader(brokenHeader(), handle, Modifier.fillMaxWidth())
                }
            }
        }

        // Wait for the broken header thumbnail to collapse while wide and square stay rendered.
        rule.waitUntil(timeoutMillis = 5_000) {
            rule.onAllNodesWithTag("extension-header-thumbnail").fetchSemanticsNodes().size == 2
        }

        for (s in AppStyle.entries) {
            style = s
            dark = false
            rule.waitForIdle()
            val lightBmp = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
            assertNonBlank("header-thumbnail-${s.name.lowercase()}-light", lightBmp)
            File(outDir, "header-thumbnail-${s.name.lowercase()}-light.png").outputStream().use {
                lightBmp.compress(Bitmap.CompressFormat.PNG, 100, it)
            }

            dark = true
            rule.waitForIdle()
            val darkBmp = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
            assertNonBlank("header-thumbnail-${s.name.lowercase()}-dark", darkBmp)
            assertTrue("Light and dark renders for $s must differ", lightBmp.getPixel(2, 2) != darkBmp.getPixel(2, 2))
            File(outDir, "header-thumbnail-${s.name.lowercase()}-dark.png").outputStream().use {
                darkBmp.compress(Bitmap.CompressFormat.PNG, 100, it)
            }
        }
    }

    private fun assertNonBlank(name: String, bitmap: Bitmap) {
        val background = bitmap.getPixel(1, 1)
        var other = 0
        for (y in 0 until bitmap.height step 5) {
            for (x in 0 until bitmap.width step 5) {
                if (bitmap.getPixel(x, y) != background) other++
            }
        }
        assertTrue("$name drew nothing", other > 100)
    }
}
