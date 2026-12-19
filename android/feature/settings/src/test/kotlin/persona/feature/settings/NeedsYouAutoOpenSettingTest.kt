package persona.feature.settings

import android.content.Context
import androidx.activity.ComponentActivity
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertIsOff
import androidx.compose.ui.test.assertIsOn
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.After
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.api.ConnectionState
import persona.core.designsystem.AppStyle
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaTheme

/**
 * Regression coverage for Settings › Appearance › Auto-open "Needs you" on entering main chat (#17100)
 * and Settings search discovery for all three assistant parity settings.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h2400dp")
class NeedsYouAutoOpenSettingTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun prefs() = rule.activity.getSharedPreferences("persona-appearance", Context.MODE_PRIVATE)

    @Before
    @After
    fun clearPrefs() {
        prefs().edit().clear().commit()
    }

    @Test fun storeDefaultsOffPersistsOnRemovesOptInOnOffAndHandlesCorruptStorage() {
        val fresh = AppStyleStore(rule.activity)
        assertFalse(fresh.needsYouAutoOpen.value)
        assertFalse(prefs().contains("needs_you_auto_open"))

        fresh.setNeedsYouAutoOpen(true)
        assertTrue(fresh.needsYouAutoOpen.value)
        assertTrue(AppStyleStore(rule.activity).needsYouAutoOpen.value)

        fresh.setNeedsYouAutoOpen(false)
        assertFalse(fresh.needsYouAutoOpen.value)
        assertFalse("turning off clears stored opt-in", prefs().contains("needs_you_auto_open"))
        assertFalse(AppStyleStore(rule.activity).needsYouAutoOpen.value)

        // Invalid non-boolean value in storage safely falls back to off without throwing.
        prefs().edit().putString("needs_you_auto_open", "not-a-boolean").commit()
        assertFalse(AppStyleStore(rule.activity).needsYouAutoOpen.value)
    }

    @Test fun appearanceSettingsToggleUpdatesPreferenceAcrossAllThreeStyles() {
        val store = AppStyleStore(rule.activity)
        var style by mutableStateOf(AppStyle.Glass)
        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(style = style, reduceMotion = true) {
                    AppearanceSettings(Modifier.verticalScroll(rememberScrollState()))
                }
            }
        }
        rule.waitForIdle()

        for (s in AppStyle.entries) {
            rule.runOnIdle { style = s }
            rule.waitForIdle()
            rule.onNodeWithText("Auto-open \"Needs you\" on entering main chat").assertExists()
            rule.onNodeWithTag("settings-needs-you-auto-open").performScrollTo().assertIsOff()
        }

        rule.onNodeWithTag("settings-needs-you-auto-open").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("settings-needs-you-auto-open").assertIsOn()
        assertTrue(store.needsYouAutoOpen.value)
        assertTrue(AppStyleStore(rule.activity).needsYouAutoOpen.value)

        rule.onNodeWithTag("settings-needs-you-auto-open").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("settings-needs-you-auto-open").assertIsOff()
        assertFalse(store.needsYouAutoOpen.value)
        assertFalse(prefs().contains("needs_you_auto_open"))
    }

    @Test fun returnKeySendsDefaultsOffPersistsOnRemovesOptInOnOffAndHandlesCorruptStorage() {
        val fresh = AppStyleStore(rule.activity)
        assertFalse(fresh.returnKeySends.value)
        assertFalse(prefs().contains("return_key_sends"))

        fresh.setReturnKeySends(true)
        assertTrue(fresh.returnKeySends.value)
        assertTrue(AppStyleStore(rule.activity).returnKeySends.value)

        fresh.setReturnKeySends(false)
        assertFalse(fresh.returnKeySends.value)
        assertFalse("turning off clears stored opt-in", prefs().contains("return_key_sends"))
        assertFalse(AppStyleStore(rule.activity).returnKeySends.value)

        prefs().edit().putString("return_key_sends", "not-a-boolean").commit()
        assertFalse(AppStyleStore(rule.activity).returnKeySends.value)
    }

    @Test fun appearanceSettingsReturnKeySendsToggleUpdatesPreferenceAcrossAllThreeStyles() {
        val store = AppStyleStore(rule.activity)
        var style by mutableStateOf(AppStyle.Glass)
        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(style = style, reduceMotion = true) {
                    AppearanceSettings(Modifier.verticalScroll(rememberScrollState()))
                }
            }
        }
        rule.waitForIdle()

        for (s in AppStyle.entries) {
            rule.runOnIdle { style = s }
            rule.waitForIdle()
            rule.onNodeWithText("Return Key Sends").assertExists()
            rule.onNodeWithText("Send with Return; Shift-Return starts a new line").assertExists()
            rule.onNodeWithTag("settings-return-key-sends").performScrollTo().assertIsOff()
        }

        rule.onNodeWithTag("settings-return-key-sends").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("settings-return-key-sends").assertIsOn()
        assertTrue(store.returnKeySends.value)
        assertTrue(AppStyleStore(rule.activity).returnKeySends.value)

        rule.onNodeWithTag("settings-return-key-sends").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("settings-return-key-sends").assertIsOff()
        assertFalse(store.returnKeySends.value)
        assertFalse(prefs().contains("return_key_sends"))
    }

    @Test fun settingsHomeSearchFindsAppearanceAndAssistantProfileByNewAliases() {
        val services = demoSettingsServices(rule.activity.resources).copy(demo = false)
        var query by mutableStateOf("")
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                SettingsHomePage(
                    services = services,
                    query = query,
                    onQuery = { query = it },
                    extensionsAvailable = false,
                    inboxSources = false,
                    extensionSummary = null,
                    channelsAvailable = false,
                    channelList = null,
                    knowledgeSelectionAvailable = false,
                    connection = ConnectionState.Online,
                    translationValue = null,
                    hubUpdateStatus = null,
                    updateValue = null,
                    selected = null,
                    onOpen = {},
                    onNavigate = {},
                    onClose = null,
                    onDemo = null,
                    onExitDemo = null,
                    footer = {},
                )
            }
        }

        rule.runOnIdle { query = "Needs you" }
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithText("Appearance").fetchSemanticsNodes().isNotEmpty())

        rule.runOnIdle { query = "return enter" }
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithText("Appearance").fetchSemanticsNodes().isNotEmpty())

        rule.runOnIdle { query = "keyboard send" }
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithText("Appearance").fetchSemanticsNodes().isNotEmpty())

        rule.runOnIdle { query = "supervision" }
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithText("Assistant profile").fetchSemanticsNodes().isNotEmpty())

        rule.runOnIdle { query = "standing memory" }
        rule.waitForIdle()
        assertTrue(rule.onAllNodesWithText("Assistant profile").fetchSemanticsNodes().isNotEmpty())
    }
}
