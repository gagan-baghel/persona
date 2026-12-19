package persona.feature.settings

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.SemanticsNodeInteraction
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onLast
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.text.TextLayoutResult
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
import persona.core.contracts.api.HubRelease
import persona.core.contracts.api.HubUpdateActionUnsupportedException
import persona.core.contracts.api.HubUpdateBusy
import persona.core.contracts.api.HubUpdateDevelopment
import persona.core.contracts.api.HubUpdateRecord
import persona.core.contracts.api.HubUpdateStatus
import persona.core.contracts.api.HubUpdates
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import java.io.File
import java.time.Instant

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h1000dp-xhdpi")
class HubUpdateChannelCancelTest {
    @get:Rule val rule = createComposeRule()

    private val recent = Instant.now().minusSeconds(600).toString()

    private fun outDir(): File =
        File(System.getProperty("persona.shots") ?: "build/hub-update-channel-shots").also { it.mkdirs() }

    private fun capture(name: String, dialogOrSheet: Boolean = false) {
        rule.waitForIdle()
        val dialogs = rule.onAllNodes(isDialog()).fetchSemanticsNodes()
        val target = if (dialogOrSheet && dialogs.isNotEmpty()) {
            rule.onAllNodes(isDialog()).onLast()
        } else {
            rule.onNodeWithTag("shot")
        }
        val bitmap = target.captureToImage().asAndroidBitmap()
        val background = bitmap.getPixel(1, 1)
        var other = 0
        for (y in 0 until bitmap.height step 7) {
            for (x in 0 until bitmap.width step 7) {
                if (bitmap.getPixel(x, y) != background) other++
            }
        }
        assertTrue("$name drew nothing", other > 100)
        File(outDir(), "$name.png").outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    private fun assertSingleLineNoClip(node: SemanticsNodeInteraction, label: String) {
        val layouts = mutableListOf<TextLayoutResult>()
        val action = node.fetchSemanticsNode().config[SemanticsActions.GetTextLayoutResult].action!!
        assertTrue(action(layouts))
        val layout = layouts.single()
        assertEquals("'$label' must remain on one line", 1, layout.lineCount)
        assertFalse("'$label' must not ellipsize", layout.isLineEllipsized(0))
        assertEquals("'$label' must render all characters", label.length, layout.getLineEnd(0, visibleEnd = true))
    }

    @Test fun channelSelectorSwitchesSourceAndGatesUnconfiguredWebDevAt360dp() {
        val calls = mutableListOf<String>()
        val initial = HubUpdateStatus(
            version = "1.42.0",
            build = 420,
            channel = "release",
            source = "release",
            canUpdate = true,
            supportsPreview = true,
            state = "idle",
            lastCheck = recent,
            development = HubUpdateDevelopment(
                configured = false,
                why = "Web development updates need Linux or macOS.",
                branch = "main",
            ),
        )
        val api = object : HubUpdates {
            var current = initial
            override suspend fun status() = current
            override suspend fun check() = current
            override suspend fun check(preview: Boolean): HubUpdateStatus {
                calls += "check preview=$preview"
                current = current.copy(
                    state = "available",
                    latest = HubRelease("1.43.0-beta.1", 432, newer = true, released = recent),
                )
                return current
            }
            override suspend fun start(now: Boolean) = current
            override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?) = current
            override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?, hideUpdateNotice: Boolean?, source: String?): HubUpdateStatus {
                calls += "settings source=$source"
                current = current.copy(source = source, latest = null, lastCheck = null)
                return current
            }
            override suspend fun history() = emptyList<HubUpdateRecord>()
        }

        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                    HubUpdatePage(api, emptyList(), onBack = {})
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("hub-update-channel-row").assertIsDisplayed().assertIsEnabled()
        capture("hub-update-channel-row-light")
        rule.runOnIdle { dark = true }
        capture("hub-update-channel-row-dark")

        // Open channel picker sheet in light and dark modes.
        rule.runOnIdle { dark = false }
        rule.onNodeWithTag("hub-update-channel-row").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("hub-update-channel-sheet").assertIsDisplayed()
        rule.onNodeWithTag("hub-update-source-release").assertIsEnabled()
        rule.onNodeWithTag("hub-update-source-beta").assertIsEnabled()
        rule.onNodeWithTag("hub-update-source-web-dev").assertIsNotEnabled()
        capture("hub-update-channel-sheet-light", dialogOrSheet = true)
        rule.runOnIdle { dark = true }
        capture("hub-update-channel-sheet-dark", dialogOrSheet = true)

        // Selecting Beta triggers PUT source=beta + preview check and shows both running channel and update source.
        rule.runOnIdle { dark = false }
        rule.onNodeWithTag("hub-update-source-beta").performClick()
        rule.waitForIdle()
        assertEquals(listOf("settings source=beta", "check preview=true"), calls)
        rule.onNodeWithTag("hub-update-running-channel-row").assertIsDisplayed()
        rule.onNodeWithTag("hub-update-channel-row").assertIsDisplayed()
        rule.onNodeWithText("New version 1.43.0-beta.1").assertIsDisplayed()
    }

    @Test fun readOnlyFallbackWhenSourceSwitchingUnsupported() {
        val legacy = HubUpdateStatus(
            version = "1.40.0",
            build = 400,
            channel = "release",
            canUpdate = true,
            state = "idle",
            development = null,
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp).height(800.dp).background(PersonaTheme.palette.background)) {
                    HubUpdateContent(HubUpdateState(legacy), emptyList(), onBack = {}, onMachine = null, model = null)
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("hub-update-running-channel-row").assertIsDisplayed()
        rule.onNodeWithTag("hub-update-channel-row").assertDoesNotExist()
        rule.onNode(hasText("Channel") and hasClickAction()).assertDoesNotExist()
    }

    @Test fun inProgressCancelButtonConfirmsAndTransitionsAt360dp() {
        val calls = mutableListOf<String>()
        val waiting = HubUpdateStatus(
            version = "1.42.0",
            build = 420,
            channel = "release",
            source = "web-dev",
            canUpdate = true,
            canCancel = true,
            cancelling = false,
            state = "waiting_idle",
            busy = listOf(HubUpdateBusy("m1", "Workstation", "s1", "Refactor login")),
            development = HubUpdateDevelopment(configured = true, branch = "main"),
        )
        val api = object : HubUpdates {
            var current = waiting
            override suspend fun status() = current
            override suspend fun check() = current
            override suspend fun start(now: Boolean) = current
            override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?) = current
            override suspend fun cancel(): HubUpdateStatus {
                calls += "cancel"
                current = current.copy(cancelling = true)
                return current
            }
            override suspend fun history() = emptyList<HubUpdateRecord>()
        }

        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                    HubUpdatePage(api, emptyList(), onBack = {})
                }
            }
        }
        rule.waitForIdle()

        // Channel row is disabled during an active update, while Cancel update is enabled and single-line.
        rule.onNodeWithTag("hub-update-channel-row").assertIsNotEnabled()
        val cancelButton = rule.onNodeWithTag("hub-update-cancel-button").assertIsDisplayed().assertIsEnabled()
        assertSingleLineNoClip(rule.onNodeWithText("Cancel update", useUnmergedTree = true), "Cancel update")
        assertSingleLineNoClip(rule.onNodeWithText("Update now…", useUnmergedTree = true), "Update now…")
        capture("hub-update-in-progress-cancel-light")
        rule.runOnIdle { dark = true }
        capture("hub-update-in-progress-cancel-dark")

        // Tap Cancel update -> confirmation dialog; Keep updating dismisses without calling API.
        rule.runOnIdle { dark = false }
        cancelButton.performClick()
        rule.waitForIdle()
        rule.onNodeWithText("You can start again later. Build progress will be lost.").assertIsDisplayed()
        capture("hub-update-cancel-dialog-light", dialogOrSheet = true)
        rule.runOnIdle { dark = true }
        capture("hub-update-cancel-dialog-dark", dialogOrSheet = true)

        rule.runOnIdle { dark = false }
        rule.onNode(hasText("Keep updating") and hasClickAction()).performClick()
        rule.waitForIdle()
        assertEquals(emptyList<String>(), calls)

        // Confirm cancellation -> calls POST /cancel, shows Cancelling…, disables Cancel button.
        rule.onNodeWithTag("hub-update-cancel-button").performClick()
        rule.waitForIdle()
        rule.onAllNodes(hasText("Cancel update") and hasClickAction()).onLast().performClick()
        rule.waitForIdle()
        assertEquals(listOf("cancel"), calls)
        rule.onNodeWithText("Cancelling…").assertIsDisplayed()
        rule.onNodeWithTag("hub-update-cancel-button").assertIsNotEnabled()
    }

    @Test fun surfacesErrorBannerWhenSourceSwitchOrCancelFails() {
        val status = HubUpdateStatus(
            version = "1.42.0",
            build = 420,
            channel = "release",
            source = "release",
            canUpdate = true,
            state = "idle",
            development = HubUpdateDevelopment(configured = true, branch = "main"),
        )
        val api = object : HubUpdates {
            override suspend fun status() = status
            override suspend fun check() = status
            override suspend fun start(now: Boolean) = status
            override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?) = status
            override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?, hideUpdateNotice: Boolean?, source: String?): HubUpdateStatus {
                throw HubFailure(HubError.Server, "Beta feed unavailable", 409)
            }
            override suspend fun cancel(): HubUpdateStatus = throw HubUpdateActionUnsupportedException()
            override suspend fun history() = emptyList<HubUpdateRecord>()
        }

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                    HubUpdatePage(api, emptyList(), onBack = {})
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("hub-update-channel-row").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("hub-update-source-beta").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Couldn't save: Beta feed unavailable").assertIsDisplayed()
    }
}
