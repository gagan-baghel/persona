package persona.feature.settings

import java.io.File
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Wiring guards for Settings › Notifications › Extension alerts (#13402):
 *
 * 1. The Settings load sees one selected/paired hub's category list, so it must apply the non-destructive
 *    `ExtensionNotificationChannels.upsert`; deleting absent `ext.*` channels belongs solely to the resident all-hub
 *    union coordinator (`ExtensionChannelUnionTracker.deletionUnionIfAuthorized` in `HubService`).
 * 2. A dimmed row (`can_disable=false`, in-flight write, or scoped credential) composes the localized disabled reason
 *    into its secondary line, using the read-only config reason (`settings_extension_alerts_reason_read_only`) in
 *    every locale rather than calling a category "required".
 * 3. `SettingsScreen` passes the assistant-scoped `mine.extensions` to `NotificationPreferences`, and
 *    `PinnedExtensionManagement` wraps both `notificationCategories()` and `setContribution(...)` in `withContext(pins)`
 *    so reads and toggles always target the same manager.
 *
 * Behavioral coverage lives in `ExtensionAlertsStateTest`, `ManagerScopedApisTest`,
 * `ExtensionNotificationChannelsTest`, `ExtensionChannelUnionReconciliationTest`, and `ExtensionAlertsShotsTest`.
 */
class ExtensionAlertsChannelWiringTest {
    private val repoRoot: File = generateSequence(
        File(System.getProperty("persona.repo.root") ?: System.getProperty("user.dir")),
    ) { it.parentFile }
        .first {
            File(it, "android/feature/settings/src/main/kotlin/persona/feature/settings/DeviceSettingsPages.kt").isFile
        }

    private val pages: String = File(
        repoRoot,
        "android/feature/settings/src/main/kotlin/persona/feature/settings/DeviceSettingsPages.kt",
    ).readText()

    private val state: String = File(
        repoRoot,
        "android/feature/settings/src/main/kotlin/persona/feature/settings/DeviceSettingsState.kt",
    ).readText()

    private val settingsScreen: String = File(
        repoRoot,
        "android/feature/settings/src/main/kotlin/persona/feature/settings/SettingsScreen.kt",
    ).readText()

    private val pinnedApis: String = File(
        repoRoot,
        "android/core/contracts/src/main/kotlin/persona/core/contracts/api/PinnedApis.kt",
    ).readText()

    private val stringsEn: String = File(
        repoRoot,
        "android/feature/settings/src/main/res/values/strings.xml",
    ).readText()

    private val stringsZh: String = File(
        repoRoot,
        "android/feature/settings/src/main/res/values-zh/strings.xml",
    ).readText()

    private val stringsJa: String = File(
        repoRoot,
        "android/feature/settings/src/main/res/values-ja/strings.xml",
    ).readText()

    @Test fun settingsAlertLoadUpsertsItsSingleHubListAndNeverCallsDestructiveSync() {
        assertTrue(
            "the Extension alerts onLoaded hook must call ExtensionNotificationChannels.upsert with the single loaded list",
            pages.contains("ExtensionNotificationChannels.upsert(context.applicationContext, categories)"),
        )
        assertFalse(
            "DeviceSettingsPages must not call the destructive ExtensionNotificationChannels.sync with one hub's list; " +
                "deletion belongs to the all-hub union coordinator in HubService",
            pages.contains("ExtensionNotificationChannels.sync"),
        )
    }

    @Test fun lockedAlertRowAppendsTheLocalizedDisabledReasonToItsSecondaryLine() {
        assertTrue(
            "the state must map a can_disable=false category to the read-only config reason string",
            state.contains("R.string.settings_extension_alerts_reason_read_only"),
        )
        assertFalse(
            "the state must not reference the old required reason key",
            state.contains("settings_extension_alerts_reason_required"),
        )
        assertTrue(
            "the state must reuse the shared Saving word for an in-flight row",
            state.contains("R.string.settings_saving"),
        )
        assertTrue(
            "the state must give a scoped credential the owner-only reason",
            state.contains("R.string.settings_extension_alerts_reason_owner_only"),
        )
        assertTrue(
            "the row must ask ExtensionAlertsState for the localized disabled reason",
            pages.contains("alerts.disabledReason(category)"),
        )
        assertTrue(
            "the secondary line must compose the extension name with the reason through the row-subtitle format",
            pages.contains("R.string.settings_extension_alerts_row_subtitle"),
        )
    }

    @Test fun lockedReasonUsesReadOnlyConfigWordingInEveryLocale() {
        for ((locale, xml, expectedText) in listOf(
            Triple("en", stringsEn, "Set in this assistant\\'s configuration file; change it there"),
            Triple("zh-Hans", stringsZh, "在这个助手的配置文件中设置，请到那里修改"),
            Triple("ja", stringsJa, "このアシスタントの設定ファイルで設定されているため、そこで変更してください"),
        )) {
            assertTrue(
                "$locale strings must define settings_extension_alerts_reason_read_only",
                xml.contains("name=\"settings_extension_alerts_reason_read_only\""),
            )
            assertTrue(
                "$locale strings must carry the read-only config wording",
                xml.contains(expectedText),
            )
            assertFalse(
                "$locale strings must not keep the old required-reason key",
                xml.contains("settings_extension_alerts_reason_required"),
            )
        }
        assertFalse("en must not call the alert required", stringsEn.contains("This alert is required"))
        assertFalse("zh-Hans must not call the alert a required item", stringsZh.contains("这类提醒为必需项"))
        assertFalse("ja must not call the notification required", stringsJa.contains("この通知は必須のため"))
    }

    @Test fun assistantScopedNotificationPreferencesAndPinnedExtensionManagementMatch() {
        assertTrue(
            "SettingsScreen must pass assistant-scoped mine.extensions to NotificationPreferences",
            settingsScreen.contains("extensions = mine.extensions.takeUnless { services.demo }"),
        )
        assertTrue(
            "PinnedExtensionManagement must override notificationCategories() inside withContext(pins)",
            pinnedApis.contains("override suspend fun notificationCategories() = withContext(pins) { source.notificationCategories() }"),
        )
        assertTrue(
            "PinnedExtensionManagement must override setContribution(...) inside withContext(pins)",
            pinnedApis.contains("override suspend fun setContribution(") &&
                pinnedApis.contains("withContext(pins) { source.setContribution(id, point, contribution, enabled) }"),
        )
    }
}
