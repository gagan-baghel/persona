package persona.feature.settings

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.DeviceNotificationPreferences
import persona.core.contracts.api.DeviceSettings
import persona.core.contracts.api.ExtensionDetail
import persona.core.contracts.api.ExtensionContribution
import persona.core.contracts.api.HubExtension
import persona.core.contracts.api.PairedDevices
import persona.core.contracts.generated.ExtensionAlertCategories
import persona.core.contracts.generated.ExtensionScheduleRun
import persona.core.contracts.generated.ExtensionScheduleRunStatus
import persona.core.contracts.generated.ExtensionScheduleState
import persona.core.contracts.generated.ExtensionScheduleView
import persona.core.contracts.generated.ExtensionScheduleID
import persona.core.contracts.generated.ExtensionScheduleRule
import persona.core.contracts.generated.ExtensionScheduleRuleKind
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.PersonaTheme
import persona.platform.notify.ExtensionNotificationChannels
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import java.io.File

/**
 * T13402-17 / #13402 pixel evidence on this Linux worker (no emulator/KVM here): the two new Settings surfaces drawn
 * through the real design system with Robolectric native graphics — Settings › Notifications › Extension alerts and an
 * extension page's Automatic runs — in all three AppStyles and light/dark. PNGs land in
 * `build/extension-alerts-shots/` (or `-Dpersona.shots=<dir>`) for inspection and PR attachment; the committed
 * `scripts/app/android.sh shots` emulator flow is the on-device equivalent and runs in hosted Android CI.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h2400dp-xhdpi")
class ExtensionAlertsShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val feature = setOf(ExtensionNotificationChannels.FEATURE)

    private class NotifyDeviceSettings : DeviceSettings {
        override suspend fun devices() = PairedDevices(emptyList(), null)
        override suspend fun revoke(credentialId: String) = Unit
        override suspend fun preferences() = DeviceNotificationPreferences()
        override suspend fun savePreferences(preferences: DeviceNotificationPreferences) = preferences
    }

    /** The five category rows of `spec/fixtures/extension-notifications/categories.json`, decoded through the wire codec. */
    private fun alertCategories(): ExtensionAlertCategories {
        val root = generateSequence(File(System.getProperty("persona.repo.root") ?: System.getProperty("user.dir"))) {
            it.parentFile
        }.first { File(it, "spec/fixtures/extension-notifications/categories.json").isFile }
        val fixture = Json.parseToJsonElement(
            File(root, "spec/fixtures/extension-notifications/categories.json").readText(),
        ).jsonObject
        val view = fixture["cases"]!!.jsonArray.first().jsonObject["expected"]!!.jsonObject["categories"]!!.jsonObject
        return JsonCodec.decodeFromJsonElement(ExtensionAlertCategories.serializer(), view)
    }

    private fun schedules(): List<ExtensionScheduleView> = listOf(
        ExtensionScheduleView(
            id = ExtensionScheduleID("water"), title = "Water reminders",
            rule = ExtensionScheduleRule(kind = ExtensionScheduleRuleKind.Interval, everyMinutes = 30),
            ruleText = "Every 30 minutes", state = ExtensionScheduleState.On,
            nextRun = "2026-12-07T07:00:00Z", nextText = "Next: Mon, Dec 7, 07:00 GMT+8",
            lastRun = ExtensionScheduleRun(status = ExtensionScheduleRunStatus.Ok, statusText = "Done"),
        ),
        ExtensionScheduleView(
            id = ExtensionScheduleID("digest"), title = "Morning check",
            rule = ExtensionScheduleRule(kind = ExtensionScheduleRuleKind.Cron, cron = "0 7 * * 1-5"),
            ruleText = "Weekdays at 07:00", state = ExtensionScheduleState.On,
            nextRun = "2026-12-08T07:00:00Z", nextText = "Next: Tue, Dec 8, 07:00 GMT+8",
            lastRun = ExtensionScheduleRun(status = ExtensionScheduleRunStatus.Failed, statusText = "Failed"),
        ),
        ExtensionScheduleView(
            id = ExtensionScheduleID("backup"), title = "Nightly backup",
            rule = ExtensionScheduleRule(kind = ExtensionScheduleRuleKind.Interval, everyMinutes = 1440),
            ruleText = "Every day", state = ExtensionScheduleState.Off,
            lastRun = ExtensionScheduleRun(status = ExtensionScheduleRunStatus.Interrupted, statusText = "Interrupted"),
        ),
        ExtensionScheduleView(
            id = ExtensionScheduleID("health"), title = "Health reminders",
            rule = ExtensionScheduleRule(kind = ExtensionScheduleRuleKind.Cron, cron = "0 9 * * *"),
            ruleText = "Daily at 09:00", state = ExtensionScheduleState.Held,
            lastRun = ExtensionScheduleRun(status = ExtensionScheduleRunStatus.Skipped, statusText = "Skipped"),
        ),
    )

    private fun extensionDetail(): ExtensionDetail = ExtensionDetail(
        HubExtension(
            id = "health-reminders", name = "Health reminders", kind = "extension",
            status = "running", source = "installed", enabled = true, version = "1.0.0",
        ),
        contributions = listOf(
            ExtensionContribution(point = "schedules", id = "water", title = "Water reminders", enabled = true, canDisable = true),
            ExtensionContribution(point = "schedules", id = "digest", title = "Morning check", enabled = true, canDisable = true),
            ExtensionContribution(
                point = "notification_categories", id = "medication", title = "Medication reminders",
                enabled = true, canDisable = false,
            ),
        ),
        schedules = schedules(),
    )

    private fun out(): File = File(System.getProperty("persona.shots") ?: "build/extension-alerts-shots").also { it.mkdirs() }

    private fun captureLoop(
        tag: String,
        scrollTo: String,
        filePrefix: String,
        setTheme: (AppStyle, Boolean) -> Unit,
        assertContent: () -> Unit,
    ) {
        rule.waitUntil { rule.onAllNodesWithText(scrollTo).fetchSemanticsNodes().isNotEmpty() }
        assertContent()
        val dir = out()
        for (style in AppStyle.entries) {
            var lightPixels: IntArray? = null
            for (dark in listOf(false, true)) {
                rule.runOnIdle { setTheme(style, dark) }
                rule.waitForIdle()
                rule.onNodeWithText(scrollTo).performScrollTo()
                rule.waitForIdle()
                val image = rule.onNodeWithTag(tag).captureToImage().asAndroidBitmap()
                val pixels = IntArray(image.width * image.height)
                image.getPixels(pixels, 0, image.width, 0, 0, image.width, image.height)
                assertTrue("$filePrefix $style $dark drew content", pixels.distinct().size > 100)
                if (!dark) lightPixels = pixels else assertTrue("light/dark must differ", pixels.contentEquals(lightPixels!!).not())
                File(dir, "$filePrefix-${style.key}-${if (dark) "dark" else "light"}.png")
                    .outputStream().use { image.compress(Bitmap.CompressFormat.PNG, 100, it) }
            }
        }
    }

    @Test fun notificationExtensionAlertsInEveryStyleAndTheme() {
        val categories = alertCategories()
        val api = object : ExtensionApiStub() {
            override suspend fun notificationCategories() = categories
        }
        val controller = DeviceSettingsState(NotifyDeviceSettings()) {}
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(style = style, darkTheme = dark, reduceMotion = true) {
                androidx.compose.runtime.CompositionLocalProvider(LocalHubFeatures provides feature) {
                    Box(Modifier.fillMaxSize().background(PersonaTheme.palette.background)) {
                        val preferences = NotificationPreferences(
                            controller = controller,
                            available = true,
                            extensions = api,
                        )
                        LazyColumn(Modifier.testTag("notify-shots").fillMaxSize()) { preferences() }
                    }
                }
            }
        }
        captureLoop(
            tag = "notify-shots",
            scrollTo = "Extension alerts",
            filePrefix = "notify-extension-alerts",
            setTheme = { s, d -> style = s; dark = d },
        ) {
            rule.onNodeWithText("Water reminders").assertExists()
            rule.onNodeWithText("Medication reminders").assertExists()
            // The can_disable=false Medication row is dimmed because its extension is read-only (set in the
            // assistant's configuration file); its composed secondary line (extension name · reason) must carry the
            // plain-language read-only reason, never a "required alert" claim.
            rule.onNodeWithText("Set in this assistant's configuration file; change it there", substring = true).assertExists()
            rule.onNodeWithText("Turning an alert off stops it on all your devices.").assertExists()
        }
    }

    @Test fun extensionAutomaticRunsInEveryStyleAndTheme() {
        val detail = extensionDetail()
        val api = object : ExtensionApiStub() {
            override suspend fun extension(id: String) = detail
            override suspend fun autoUpgrades() = null
        }
        var style by mutableStateOf(AppStyle.Glass)
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(style = style, darkTheme = dark, reduceMotion = true) {
                Box(Modifier.testTag("extension-shot").fillMaxSize().background(PersonaTheme.palette.background)) {
                    ExtensionPage(api, detail.extension.id, onBack = {})
                }
            }
        }
        captureLoop(
            tag = "extension-shot",
            scrollTo = "Automatic runs",
            filePrefix = "extension-automatic-runs",
            setTheme = { s, d -> style = s; dark = d },
        ) {
            // The schedule row's second line is one composed Text ("rule · Next … · Last …"), so match its segments
            // as substrings rather than exact nodes.
            rule.onNodeWithText("Every 30 minutes", substring = true).assertExists()
            rule.onNodeWithText("Next: Mon, Dec 7, 07:00 GMT+8", substring = true).assertExists()
            rule.onNodeWithText("Weekdays at 07:00", substring = true).assertExists()
            rule.onNodeWithText("Waiting until the extension can run", substring = true).assertExists()
            rule.onNodeWithText("These run on their own on the hub machine. To stop one, switch it off in the list above.").assertExists()
        }
    }
}
