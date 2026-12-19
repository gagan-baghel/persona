package persona.feature.settings

import android.content.Context
import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.SemanticsNodeInteraction
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onLast
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.unit.dp
import androidx.navigation3.runtime.NavKey
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubChangelog
import persona.core.contracts.api.HubChangelogChange
import persona.core.contracts.api.HubChangelogFeature
import persona.core.contracts.api.HubChangelogHighlight
import persona.core.contracts.api.HubChangelogManualReadSetting
import persona.core.contracts.api.HubChangelogPreference
import persona.core.contracts.api.HubChangelogTryIt
import persona.core.contracts.api.HubPreferences
import persona.core.contracts.api.HubPreferencesSnapshot
import persona.core.contracts.api.HubUpdateRecord
import persona.core.contracts.api.HubUpdateStatus
import persona.core.contracts.api.HubUpdates
import persona.core.contracts.api.ReadSettingsState
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalHubFeatures
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.SettingsPage
import persona.core.navigation.SettingsPageRoute
import java.io.File
import java.io.IOException
import java.time.Instant

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h1000dp-xhdpi")
class HubWhatsNewUiTest {
    @get:Rule val rule = createComposeRule()

    private val recent = Instant.now().minusSeconds(300).toString()

    private fun outDir(): File =
        File(System.getProperty("persona.shots") ?: "build/hub-whats-new-shots").also { it.mkdirs() }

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

    private class FakeReadPrefs : HubPreferences {
        private val mutable = MutableStateFlow(
            HubPreferencesSnapshot(read = ReadSettingsState(manual = false, canWrite = true, supported = true, known = true)),
        )
        override val preferences: StateFlow<HubPreferencesSnapshot> = mutable
        override suspend fun refresh() = Unit
        override suspend fun togglePin(path: String, space: Boolean) = Unit
        override suspend fun toggleMute(path: String, space: Boolean) = Unit
        override suspend fun markSeen(session: SessionKey, version: String) = Unit
        override suspend fun setManualRead(on: Boolean) {
            mutable.value = mutable.value.copy(read = mutable.value.read.copy(manual = on))
        }
    }

    private val richChangelog = HubChangelog(
        headSha = "a1b2c3d4e5f6",
        sinceSha = "000111222333",
        locale = "en",
        hasUserFacingChanges = true,
        summaryStatus = "cached",
        summaryPending = false,
        truncated = true,
        autoPopupEnabled = true,
        highlights = listOf(
            HubChangelogHighlight(
                title = "Manual mark as read",
                description = "Keep conversations unread until you mark them as read yourself.",
                prNumber = 7356,
                prUrl = "https://github.com/nwverse/persona/pull/7356",
                tryIt = HubChangelogTryIt(
                    action = "toggle",
                    settingKey = HubChangelogManualReadSetting,
                    settingsPath = "/settings/hub#read-group",
                    enabled = false,
                ),
            ),
            HubChangelogHighlight(
                title = "Orchestration policy controls",
                description = "Choose how independently the assistant can coordinate agents.",
                prNumber = 31200,
                prUrl = "https://github.com/nwverse/persona/pull/31200",
                tryIt = HubChangelogTryIt(
                    action = "open_settings",
                    settingKey = "assistant.orchestration_policy",
                    settingsPath = "/settings/automation#orchestration-policy",
                ),
            ),
            HubChangelogHighlight(
                title = "Safe unknown path ignored",
                description = "Highlights without a matching local screen stay clean.",
                tryIt = HubChangelogTryIt(
                    action = "open_settings",
                    settingKey = "unknown.setting",
                    settingsPath = "/settings/not-a-route#section",
                ),
            ),
        ),
        changes = listOf(
            HubChangelogChange("feature", "Add Hub What's New sheet", 31370, "https://github.com/nwverse/persona/pull/31370"),
            HubChangelogChange("fix", "Prevent duplicate reconnect fetches", 31340, "https://github.com/nwverse/persona/pull/31340"),
            HubChangelogChange("performance", "Reduce idle socket memory usage"),
            HubChangelogChange("improvement", "Sharper dark-mode tag contrast"),
        ),
    )

    @Test fun settingsEntrySwitchAndWhatsNewSheetWorkAndCaptureAt360dp() {
        val openedUrls = mutableListOf<String>()
        val navigated = mutableListOf<NavKey>()
        val prefSaves = mutableListOf<Boolean>()
        val readPrefs = FakeReadPrefs()
        var autoPopup = true
        val api = object : HubUpdates {
            override suspend fun status() = HubUpdateStatus(
                version = "1.46.0",
                build = 460,
                channel = "release",
                source = "release",
                canUpdate = true,
                state = "idle",
                lastCheck = recent,
            )
            override suspend fun check() = status()
            override suspend fun start(now: Boolean) = status()
            override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?) = status()
            override suspend fun history() = emptyList<HubUpdateRecord>()
            override suspend fun changelog(since: String?, lang: String?) = richChangelog.copy(autoPopupEnabled = autoPopup)
            override suspend fun changelogSettings() = HubChangelogPreference(autoPopup)
            override suspend fun setChangelogAutoPopup(enabled: Boolean): HubChangelogPreference {
                prefSaves += enabled
                autoPopup = enabled
                return HubChangelogPreference(enabled)
            }
        }
        val uriHandler = object : UriHandler {
            override fun openUri(uri: String) {
                openedUrls += uri
            }
        }
        val seenStore = object : WhatsNewSeenStore {
            var stored: WhatsNewSeen? = null
            override fun load(hubId: String) = stored
            override fun save(hubId: String, seen: WhatsNewSeen) {
                stored = seen
            }
        }

        var dark by mutableStateOf(false)
        rule.setContent {
            CompositionLocalProvider(
                LocalHubFeatures provides setOf(HubChangelogFeature),
                LocalUriHandler provides uriHandler,
            ) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                    Box(Modifier.testTag("shot").width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                        HubUpdatePage(
                            updates = api,
                            machines = emptyList(),
                            onBack = {},
                            onMachine = { navigated += it },
                            hubIdentity = "hub-test",
                            readSettings = readPrefs,
                            seenStore = seenStore,
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("hub-changelog-open-row").assertIsDisplayed()
        rule.onNodeWithTag("hub-changelog-auto-popup-row").assertIsDisplayed()
        capture("hub-update-whats-new-entry-light")
        rule.runOnIdle { dark = true }
        capture("hub-update-whats-new-entry-dark")

        // Toggle auto-popup switch off and back on.
        rule.runOnIdle { dark = false }
        rule.onNodeWithTag("hub-changelog-auto-popup-row").performClick()
        rule.waitForIdle()
        assertEquals(listOf(false), prefSaves)
        rule.onNodeWithTag("hub-changelog-auto-popup-row").performClick()
        rule.waitForIdle()
        assertEquals(listOf(false, true), prefSaves)

        // Open What's New sheet.
        rule.onNodeWithTag("hub-changelog-open-row").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("whats-new-sheet").assertIsDisplayed()
        rule.onNodeWithTag("whats-new-version-tag").assertIsDisplayed()
        rule.onNodeWithTag("whats-new-highlights").assertIsDisplayed()
        // Unknown settings path gracefully hides its Try-it button.
        rule.onNodeWithTag("whats-new-try-it-2").assertDoesNotExist()
        // Expand categorized changes so tags + PR links are visible in the screenshot and verified.
        rule.onNodeWithTag("whats-new-toggle-all").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("whats-new-group-feature").assertIsDisplayed()
        rule.onNodeWithTag("whats-new-group-fix").assertIsDisplayed()
        rule.onNodeWithTag("whats-new-group-performance").assertIsDisplayed()
        rule.onNodeWithTag("whats-new-group-improvement").assertIsDisplayed()

        assertSingleLineNoClip(rule.onNodeWithText("Got it", useUnmergedTree = true), "Got it")
        assertSingleLineNoClip(rule.onNodeWithText("Don't show automatically", useUnmergedTree = true), "Don't show automatically")
        assertSingleLineNoClip(rule.onNodeWithText("Try it", useUnmergedTree = true), "Try it")
        assertSingleLineNoClip(rule.onNodeWithText("Open in Settings →", useUnmergedTree = true), "Open in Settings →")

        capture("whats-new-sheet-light", dialogOrSheet = true)
        rule.runOnIdle { dark = true }
        capture("whats-new-sheet-dark", dialogOrSheet = true)

        // Click PR link -> opens external URI.
        rule.runOnIdle { dark = false }
        rule.onNodeWithTag("whats-new-pr-7356").performClick()
        rule.waitForIdle()
        assertEquals(listOf("https://github.com/nwverse/persona/pull/7356"), openedUrls)

        // Click Try it toggle -> updates manual read and switches label to Enabled · Undo.
        rule.onNodeWithTag("whats-new-try-it-0").performClick()
        rule.waitForIdle()
        assertTrue(readPrefs.preferences.value.read.manual)
        rule.onNodeWithText("Enabled · Undo").assertIsDisplayed()

        // Click Open in Settings -> closes sheet, acknowledges seen head, and navigates to Triage.
        rule.onNodeWithTag("whats-new-try-it-1").performClick()
        rule.waitForIdle()
        assertEquals(listOf<NavKey>(SettingsPageRoute(SettingsPage.Triage)), navigated)
        assertEquals("a1b2c3d4e5f6", seenStore.stored?.head)
    }

    @Test fun hidesChangelogEntriesOnLegacyHubAndHandlesEmptyAndRetryStates() {
        var failOnce = true
        val api = object : HubUpdates {
            override suspend fun status() = HubUpdateStatus(version = "1.40.0", build = 400, state = "idle")
            override suspend fun check() = status()
            override suspend fun start(now: Boolean) = status()
            override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?) = status()
            override suspend fun history() = emptyList<HubUpdateRecord>()
            override suspend fun changelog(since: String?, lang: String?): HubChangelog? {
                if (failOnce) {
                    failOnce = false
                    throw IOException("offline")
                }
                return HubChangelog(headSha = "empty-head", summaryStatus = "empty", autoPopupEnabled = true)
            }
            override suspend fun changelogSettings(): HubChangelogPreference? = null
            override suspend fun setChangelogAutoPopup(enabled: Boolean) = HubChangelogPreference(enabled)
        }

        // Without hub_changelog feature, neither entry nor switch appears.
        var features by mutableStateOf(emptySet<String>())
        rule.setContent {
            CompositionLocalProvider(LocalHubFeatures provides features) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    Box(Modifier.width(360.dp).height(900.dp).background(PersonaTheme.palette.background)) {
                        HubUpdatePage(api, emptyList(), onBack = {})
                    }
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("hub-changelog-open-row").assertDoesNotExist()
        rule.onNodeWithTag("hub-changelog-auto-popup-row").assertDoesNotExist()

        // Enable feature: settings returned null (404), so auto-popup switch stays hidden while View what's new shows.
        rule.runOnIdle { features = setOf(HubChangelogFeature) }
        rule.waitForIdle()
        rule.onNodeWithTag("hub-changelog-open-row").assertIsDisplayed()
        rule.onNodeWithTag("hub-changelog-auto-popup-row").assertDoesNotExist()

        // First open fails -> shows error & retry; tapping Try again loads empty state.
        rule.onNodeWithTag("hub-changelog-open-row").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("whats-new-error").assertIsDisplayed()
        rule.onNodeWithTag("whats-new-retry").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("whats-new-empty").assertIsDisplayed()

        // Opt-out button disables auto-popup cleanly.
        rule.onNodeWithTag("whats-new-disable-auto").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("whats-new-auto-disabled-notice").assertIsDisplayed()
        rule.onNodeWithTag("whats-new-disable-auto").assertDoesNotExist()
    }

    @Test fun autoPopupHostPersistsSeenHeadAndShowsOnceAfterUpgrade() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        context.getSharedPreferences(SharedPreferencesWhatsNewSeenStore.PREFS_NAME, Context.MODE_PRIVATE)
            .edit().clear().commit()
        val store = SharedPreferencesWhatsNewSeenStore(context)
        store.save("hub-auto-test", WhatsNewSeen(head = "sha-old"))

        val api = object : HubUpdates {
            override suspend fun status() = HubUpdateStatus(version = "1.46.0", build = 460, state = "idle")
            override suspend fun check() = status()
            override suspend fun start(now: Boolean) = status()
            override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?) = status()
            override suspend fun history() = emptyList<HubUpdateRecord>()
            override suspend fun changelog(since: String?, lang: String?) = richChangelog
        }

        rule.setContent {
            CompositionLocalProvider(LocalHubFeatures provides setOf(HubChangelogFeature)) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    HubWhatsNewAutoPopupHost(
                        hubUpdates = api,
                        hubIdentity = "hub-auto-test",
                        connectionState = ConnectionState.Online,
                        enabled = true,
                    )
                }
            }
        }
        rule.waitForIdle()

        rule.onNodeWithTag("whats-new-sheet").assertIsDisplayed()
        rule.onNodeWithTag("whats-new-got-it").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("whats-new-sheet").assertDoesNotExist()

        val persisted = store.load("hub-auto-test")
        assertEquals(WhatsNewSeen(head = "a1b2c3d4e5f6", since = "sha-old"), persisted)
    }
}
