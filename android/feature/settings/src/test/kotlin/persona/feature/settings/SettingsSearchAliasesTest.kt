package persona.feature.settings

import android.content.Context
import android.content.res.Configuration
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.navigation.SettingsPage
import java.util.Locale

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class SettingsSearchAliasesTest {
    @Test fun completeFormerEntryNamesFindTheirNewHomesInAllThreeLanguages() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val entries = listOf(
            Triple(SettingsPage.ModelConfig, R.string.settings_home_models, listOf(R.string.settings_providers_title, R.string.settings_src_model_title)),
            Triple(SettingsPage.AgentSettings, R.string.settings_home_agents, listOf(R.string.settings_row_claude, R.string.settings_row_codex, R.string.settings_row_agy, R.string.settings_triage_title)),
            Triple(SettingsPage.Triage, R.string.settings_home_automation, listOf(R.string.settings_triage_title)),
            Triple(SettingsPage.StandingAuthorizations, R.string.settings_standing_title, listOf(R.string.settings_sent_title)),
            Triple(
                SettingsPage.NotificationBackground,
                R.string.settings_notification_background_title,
                listOf(
                    R.string.settings_ready_notifications,
                    R.string.settings_capsule_title,
                    R.string.settings_row_background,
                    R.string.settings_desktops_mute,
                    R.string.settings_notify_low_distraction,
                    R.string.settings_push_grading_held_entry,
                    R.string.settings_push_grading_attention_title,
                ),
            ),
            Triple(SettingsPage.Diagnostics, R.string.settings_home_connection, listOf(R.string.settings_diag_title, R.string.settings_hub_address, R.string.settings_row_pairing)),
            Triple(SettingsPage.About, R.string.settings_home_about, listOf(R.string.settings_about_persona, R.string.settings_update_check)),
            Triple(SettingsPage.Integrations, R.string.settings_home_integrations, listOf(R.string.settings_src_channels_title, R.string.settings_section_connectors, R.string.settings_inbox_sources, R.string.settings_section_extensions, R.string.settings_ext_market)),
            Triple(SettingsPage.Connectors, R.string.settings_section_connectors, listOf(R.string.settings_sent_title, R.string.settings_phone_data_title)),
            Triple(SettingsPage.General, R.string.settings_home_general, listOf(R.string.settings_language_title, R.string.settings_sidebar_pages_title, R.string.settings_translation_title, R.string.settings_home_about)),
            Triple(SettingsPage.Advanced, R.string.settings_home_advanced, listOf(R.string.settings_managers_title, R.string.settings_devices_title)),
            Triple(
                SettingsPage.Labs,
                R.string.settings_home_labs,
                listOf(
                    R.string.settings_update_v7_native_title,
                    R.string.settings_labs_timeline_highlights_title,
                    R.string.settings_labs_agents_highlights_title,
                ),
            ),
        )
        for (language in listOf("en", "zh-CN", "ja")) {
            val config = Configuration(context.resources.configuration).apply { setLocale(Locale.forLanguageTag(language)) }
            val resources = context.createConfigurationContext(config).resources
            for ((page, title, formerNames) in entries) {
                val aliases = settingsFormerEntryAliases(resources, page)
                for (name in formerNames) {
                    val query = resources.getString(name)
                    assertTrue("$language: $query must find $page", settingsSearchMatches(query, resources.getString(title), aliases = aliases))
                }
            }
        }
    }

    @Test fun retiredIntegrationQueriesDoNotFindLabsInAnyLanguage() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val formerAliases = mapOf("en" to "integrations", "zh-CN" to "统一集成", "ja" to "拡張機能")
        for ((language, query) in formerAliases) {
            val config = Configuration(context.resources.configuration).apply { setLocale(Locale.forLanguageTag(language)) }
            val resources = context.createConfigurationContext(config).resources
            val title = resources.getString(R.string.settings_home_labs)
            val subtitle = resources.getString(R.string.settings_home_labs_detail)
            val aliases = resources.getString(R.string.settings_search_labs_aliases) + " " +
                settingsFormerEntryAliases(resources, SettingsPage.Labs)
            assertFalse("$language: $query should not find Labs", settingsSearchMatches(query, title, subtitle, aliases))
        }
    }
}
