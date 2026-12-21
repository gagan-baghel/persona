package persona.core.designsystem

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertHasNoClickAction
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.io.File

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
class PersonaBrandLockupTest {
    @get:Rule val rule = createComposeRule()

    @Test fun repositoryConstantAndProductHelpers() {
        assertEquals("nwverse/persona", PersonaBrandLockup.REPOSITORY)
        assertEquals("Persona", PersonaBrandLockup.PRODUCT)
        assertFalse(PersonaBrandLockup.showsProduct(after = "Persona"))
        assertFalse(PersonaBrandLockup.showsProduct(after = "persona "))
        assertTrue(PersonaBrandLockup.showsProduct(after = "Mochi"))
        assertTrue(PersonaBrandLockup.showsProduct(after = "Persona Two"))

        assertEquals("助手", PersonaBrandLockup.minBannerNamePrefix("助手"))
        assertEquals("家庭…", PersonaBrandLockup.minBannerNamePrefix("家庭生活全能助理"))
        assertEquals("Mo…", PersonaBrandLockup.minBannerNamePrefix("Mochi"))
        assertEquals("Persona", PersonaBrandLockup.resolvedBannerName("   "))
    }

    @Test fun variantSelectionFollowsTwoTierDegradation() {
        assertEquals(
            BannerRowVariant.LargeWithRepository,
            selectBannerRowVariant(availableWidthPx = 400, largeMinWidthPx = 320, slimMinWidthPx = 220),
        )
        assertEquals(
            BannerRowVariant.SlimWithRepository,
            selectBannerRowVariant(availableWidthPx = 280, largeMinWidthPx = 320, slimMinWidthPx = 220),
        )
        assertEquals(
            BannerRowVariant.SlimMarkOnly,
            selectBannerRowVariant(availableWidthPx = 190, largeMinWidthPx = 320, slimMinWidthPx = 220),
        )
        assertEquals(
            BannerRowVariant.SlimWithRepository,
            selectBannerRowVariant(
                availableWidthPx = 310,
                largeMinWidthPx = 290,
                slimMinWidthPx = 210,
                largeFullWidthPx = 340,
                slimFullWidthPx = 250,
            ),
        )
        assertEquals(
            BannerRowVariant.SlimMarkOnly,
            selectBannerRowVariant(availableWidthPx = 0, largeMinWidthPx = 320, slimMinWidthPx = 220),
        )
    }

    @Test fun wideBannerShowsNameAndRepositoryWithoutPersonaSuffixOrClickAction() {
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp).background(PersonaTheme.palette.background).padding(Tokens.Space.l)) {
                    PersonaBrandLockupBanner(name = "Mochi")
                }
            }
        }
        rule.onNodeWithTag("persona-banner-row").assertIsDisplayed().assertHasNoClickAction()
        rule.onNodeWithTag("persona-banner-name").assertIsDisplayed().assertHasNoClickAction()
        rule.onNodeWithText("Mochi").assertIsDisplayed()
        rule.onNodeWithText("(Persona)", substring = true).assertDoesNotExist()
        rule.onNodeWithTag("persona-banner-github-mark").assertIsDisplayed().assertHasNoClickAction()
        rule.onNodeWithTag("persona-banner-repository").assertIsDisplayed().assertHasNoClickAction()
        rule.onNodeWithText(PersonaBrandLockup.REPOSITORY).assertIsDisplayed()
    }

    @Test fun longNameEllipsizesFirstWhileKeepingGitHubGroupWhole() {
        val longName = "家庭生活、研究资料与日程整理全能助理"
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(328.dp).background(PersonaTheme.palette.background).padding(Tokens.Space.s)) {
                    PersonaBrandLockupBanner(name = longName)
                }
            }
        }
        rule.onNodeWithTag("persona-banner-name").assertIsDisplayed()
        rule.onNodeWithTag("persona-banner-github-mark").assertIsDisplayed()
        rule.onNodeWithTag("persona-banner-repository").assertIsDisplayed()
        rule.onNodeWithText(PersonaBrandLockup.REPOSITORY).assertIsDisplayed()
    }

    @Test fun extremeNarrowOrLargeFontDropsRepositoryTextAndKeepsGitHubMarkOnly() {
        val longName = "家庭生活、研究资料与日程整理全能助理"
        rule.setContent {
            val base = LocalDensity.current
            CompositionLocalProvider(LocalDensity provides Density(density = base.density, fontScale = 1.8f)) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    Box(Modifier.width(180.dp).background(PersonaTheme.palette.background).padding(Tokens.Space.xs)) {
                        PersonaBrandLockupBanner(name = longName)
                    }
                }
            }
        }
        rule.onNodeWithTag("persona-banner-name").assertIsDisplayed()
        rule.onNodeWithTag("persona-banner-github-mark").assertIsDisplayed()
        rule.onNodeWithTag("persona-banner-repository").assertDoesNotExist()
    }

    @Test fun rendersDegradationMatrixScreenshotsAt360dp() {
        val shotsDir = System.getenv("PERSONA_SCREENSHOT_BANNER_SHOTS")
            ?.takeIf(String::isNotBlank)
            ?.let(::File)
            ?: File("build/screenshot-banner-shots")
        shotsDir.mkdirs()

        val longName = "家庭生活、研究资料与日程整理全能助理"
        var darkState by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = darkState, reduceMotion = true, style = AppStyle.Glass) {
                Column(
                    modifier = Modifier
                        .width(360.dp)
                        .background(PersonaTheme.palette.background)
                        .padding(Tokens.Space.l)
                        .testTag("banner-degradation-matrix"),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.l),
                ) {
                    // 1. Standard 360dp width, short name -> Large with repo
                    PersonaBrandLockupBanner(name = "Mochi")
                    // 2. Standard 360dp width, very long name -> Tail ellipsis, repo stays whole
                    PersonaBrandLockupBanner(name = longName)
                    // 3. Narrow 260dp container -> Slim with repo
                    Box(Modifier.width(260.dp)) {
                        PersonaBrandLockupBanner(name = longName)
                    }
                    // 4. Extreme narrow 180dp container -> Mark only
                    Box(Modifier.width(180.dp)) {
                        PersonaBrandLockupBanner(name = longName)
                    }
                    // 5. Large font scale 1.8x at 240dp -> Mark only
                    val base = LocalDensity.current
                    CompositionLocalProvider(LocalDensity provides Density(base.density, fontScale = 1.8f)) {
                        Box(Modifier.width(240.dp)) {
                            PersonaBrandLockupBanner(name = longName)
                        }
                    }
                }
            }
        }
        for (dark in listOf(false, true)) {
            val mode = if (dark) "dark" else "light"
            rule.runOnIdle { darkState = dark }
            rule.waitForIdle()
            val bmp = rule.onNodeWithTag("banner-degradation-matrix").captureToImage().asAndroidBitmap()
            try {
                val out = File(shotsDir, "banner_degradation_${mode}.png")
                out.outputStream().use { assertTrue(bmp.compress(Bitmap.CompressFormat.PNG, 100, it)) }
            } finally {
                bmp.recycle()
            }
        }
    }
}
