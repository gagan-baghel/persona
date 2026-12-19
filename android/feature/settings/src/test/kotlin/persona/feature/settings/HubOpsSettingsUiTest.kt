package persona.feature.settings

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasClickAction
import androidx.compose.ui.test.onLast
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextClearance
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.unit.dp
import android.content.Context
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.api.ExtensionMarketSettings
import persona.core.contracts.api.HubBackupBreadcrumb
import persona.core.contracts.api.HubBackupBrowseEntry
import persona.core.contracts.api.HubBackupEntriesResponse
import persona.core.contracts.api.HubBackupScopeResponse
import persona.core.contracts.api.HubBackupSnapshotMeta
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.HubOpsApi
import persona.core.contracts.api.HubUpdateBackup
import persona.core.contracts.api.HubUpdateDevelopment
import persona.core.contracts.api.HubUpdateStatus
import persona.core.contracts.api.ManagerRoster
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalManagerRoster
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h1800dp-xhdpi")
class HubOpsSettingsUiTest {

    @get:Rule
    val rule = createComposeRule()

    private class FakeHubOpsApi(
        var backups: List<HubUpdateBackup> = listOf(
            HubUpdateBackup(
                id = "snap-1",
                version = "1.50.0",
                build = 50,
                commit = "abcdef1234567890",
                updatedAt = "2026-12-03T10:00:00Z",
                createdAt = "2026-12-03T10:05:00Z",
            ),
        ),
        var scopeByPath: Map<String, HubBackupScopeResponse> = mapOf(
            "" to HubBackupScopeResponse(
                policyVersion = 2,
                path = "",
                parent = "",
                breadcrumbs = emptyList(),
                entries = listOf(
                    HubBackupBrowseEntry(
                        name = "managers",
                        path = "managers",
                        kind = "dir",
                        included = true,
                        hubVersionCoupled = true,
                        category = "state",
                        purposeKey = "local_managers",
                        purpose = "Local managers fallback",
                        hasChildren = true,
                        hasNestedExclusions = true,
                    ),
                    HubBackupBrowseEntry(
                        name = "scratch.tmp",
                        path = "scratch.tmp",
                        kind = "file",
                        size = 2048,
                        included = false,
                        hubVersionCoupled = false,
                        category = "excluded",
                        purposeKey = "undeclared",
                        purpose = "Undeclared fallback",
                        hasChildren = false,
                    ),
                ),
            ),
            "managers" to HubBackupScopeResponse(
                policyVersion = 2,
                path = "managers",
                parent = "",
                breadcrumbs = listOf(HubBackupBreadcrumb("managers", "managers")),
                entries = listOf(
                    HubBackupBrowseEntry(
                        name = "hub.json",
                        path = "managers/hub.json",
                        kind = "file",
                        size = 512,
                        included = true,
                        hubVersionCoupled = true,
                        category = "config",
                        purposeKey = "hub_config",
                        purpose = "Hub config fallback",
                    ),
                ),
            ),
        ),
        var entriesBySnapshot: Map<String, HubBackupEntriesResponse> = mapOf(
            "snap-1" to HubBackupEntriesResponse(
                path = "",
                parent = "",
                breadcrumbs = emptyList(),
                entries = listOf(
                    HubBackupBrowseEntry(
                        name = "hub.bin",
                        path = "hub.bin",
                        kind = "program",
                        size = 1048576,
                        fileCount = 1,
                        included = true,
                        category = "programs",
                        purposeKey = "hub_program",
                        purpose = "Hub program fallback",
                    ),
                ),
                backup = HubBackupSnapshotMeta(
                    id = "snap-1",
                    version = "1.50.0",
                    build = 50,
                    commit = "abcdef1234567890",
                    updatedAt = "2026-12-03T10:00:00Z",
                    createdAt = "2026-12-03T10:05:00Z",
                    policyVersion = null,
                ),
            ),
        ),
        val mirrorsByManager: MutableMap<String, ExtensionMarketSettings> = mutableMapOf(
            "assistant" to ExtensionMarketSettings(
                registryMirror = "https://registry.example.com/persona",
                catalogMirror = "",
            ),
            "work" to ExtensionMarketSettings(
                registryMirror = "",
                catalogMirror = "https://catalog.work.example.com/official.json",
            ),
        ),
        var failMirrorRead: Boolean = false,
    ) : HubOpsApi {
        var listBackupsCalls = 0
        val appliedBackups = mutableListOf<String>()
        val savedBackupSettings = mutableListOf<Pair<String?, Int?>>()
        val savedMirrors = mutableListOf<Pair<String, ExtensionMarketSettings>>()

        override suspend fun listBackups(): List<HubUpdateBackup> {
            listBackupsCalls++
            return backups
        }

        override suspend fun backupScope(path: String?): HubBackupScopeResponse =
            scopeByPath[path.orEmpty()] ?: error("Unknown scope path: $path")

        override suspend fun backupEntries(id: String, path: String?): HubBackupEntriesResponse =
            entriesBySnapshot[id] ?: error("Unknown snapshot: $id")

        override suspend fun applyBackup(id: String): HubUpdateStatus {
            appliedBackups += id
            return HubUpdateStatus(
                version = "1.50.0",
                build = 50,
                channel = "dev",
                source = "web-dev",
                state = "applying_backup",
                canUpdate = true,
            )
        }

        override suspend fun saveBackupSettings(directory: String?, retain: Int?): HubUpdateStatus {
            savedBackupSettings += directory to retain
            return HubUpdateStatus(
                version = "1.50.0",
                build = 50,
                channel = "dev",
                source = "web-dev",
                state = "idle",
                canUpdate = true,
                development = HubUpdateDevelopment(
                    configured = true,
                    branch = "main",
                    backupDirectory = directory?.ifBlank { "/var/lib/persona/backups" } ?: "/var/lib/persona/backups",
                    backupDefaultDirectory = "/var/lib/persona/backups",
                    backupDirectoryIsDefault = directory.isNullOrBlank(),
                    backupRetain = retain ?: 3,
                    builtinQuiesce = true,
                ),
            )
        }

        override suspend fun getExtensionMarketSettings(manager: String): ExtensionMarketSettings {
            if (failMirrorRead) error("database unavailable")
            return mirrorsByManager[manager] ?: ExtensionMarketSettings()
        }

        override suspend fun setExtensionMarketSettings(
            manager: String,
            settings: ExtensionMarketSettings,
        ): ExtensionMarketSettings {
            savedMirrors += manager to settings
            mirrorsByManager[manager] = settings
            return settings
        }
    }

    @Test
    fun backupExplorerNavigatesScopeFiltersAndSwitchesToLegacySnapshot() {
        val api = FakeHubOpsApi()
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                HubBackupExplorerPanel(
                    hubOps = api,
                    backups = api.backups,
                )
            }
        }
        rule.waitForIdle()

        rule.onNodeWithText("managers").assertIsDisplayed()
        rule.onNodeWithText("scratch.tmp").assertIsDisplayed()

        // Filter to excluded only
        rule.onNodeWithTag("backup-filter-excluded").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("scratch.tmp").assertIsDisplayed()
        assertEquals(0, rule.onAllNodesWithText("managers").fetchSemanticsNodes().size)

        // Reset filter and drill into managers/
        rule.onNodeWithTag("backup-filter-all").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("backup-entry-managers").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("hub.json").assertIsDisplayed()
        rule.onNodeWithTag("backup-up-button").assertIsEnabled()

        // Navigate back up
        rule.onNodeWithTag("backup-up-button").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("managers").assertIsDisplayed()

        // Switch to Saved snapshot mode and verify legacy snapshot pill
        rule.onNode(hasText("Saved snapshot") and hasClickAction()).performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Legacy snapshot").assertIsDisplayed()
        rule.onNodeWithText("hub.bin").assertIsDisplayed()
    }

    @Test
    fun developmentBackupPanelSavesSettingsInspectsAndConfirmsApplyBackup() {
        val api = FakeHubOpsApi()
        val dev = HubUpdateDevelopment(
            configured = true,
            branch = "main",
            backupDirectory = "/var/lib/persona/backups",
            backupDefaultDirectory = "/var/lib/persona/backups",
            backupDirectoryIsDefault = true,
            backupRetain = 3,
            builtinQuiesce = true,
        )
        val status = HubUpdateStatus(
            version = "1.50.0",
            build = 50,
            channel = "dev",
            source = "web-dev",
            state = "idle",
            canUpdate = true,
            development = dev,
        )
        val updatedStatuses = mutableListOf<HubUpdateStatus>()

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                HubDevelopmentBackupPanel(
                    status = status,
                    development = dev,
                    hubOps = api,
                    onStatusUpdated = { updatedStatuses += it },
                )
            }
        }
        rule.waitForIdle()

        // Change retain count to 10 and save
        rule.onNodeWithTag("backup-retain-10").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("backup-settings-save").assertIsEnabled().performClick()
        rule.waitForIdle()
        assertEquals(listOf(null to 10), api.savedBackupSettings)
        rule.onNodeWithText("Backup settings saved.").assertIsDisplayed()

        // Inspect backup opens explorer directly in Snapshot mode
        rule.onNodeWithTag("inspect-backup-button").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("hub-backup-explorer").assertIsDisplayed()
        rule.onNodeWithText("hub.bin").assertIsDisplayed()

        // Apply backup requires explicit confirmation dialog
        rule.onNodeWithTag("apply-backup-button").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Apply this program version? The current database and history will be kept. A new backup is made before installation; development auto-update will be turned off. The update waits for running sessions to become idle.")
            .assertIsDisplayed()
        assertTrue(api.appliedBackups.isEmpty())

        // Confirm dialog triggers applyBackup
        rule.onAllNodes(hasText("Apply backup") and hasClickAction()).onLast().performClick()
        rule.waitForIdle()
        assertEquals(listOf("snap-1"), api.appliedBackups)
        assertEquals("applying_backup", updatedStatuses.last().state)
    }

    @Test
    fun extensionMirrorsValidatesSavesClearsAndSwitchesManagers() {
        val api = FakeHubOpsApi()
        val roster = ManagerRoster(
            managers = listOf(
                HubManager(id = "assistant", name = "Personal", isDefault = true, online = true),
                HubManager(id = "work", name = "Work", isDefault = false, online = true),
            ),
            defaultId = "assistant",
        )
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    ExtensionDownloadMirrorsPanel(hubOps = api)
                }
            }
        }
        rule.waitForIdle()

        // Initial assistant has saved registry mirror, Save disabled until dirty, Clear enabled
        rule.onNodeWithTag("mirror-save-button").assertIsNotEnabled()
        rule.onNodeWithTag("mirror-clear-button").assertIsEnabled()

        // Enter invalid HTTP URL -> validation alert & Save remains disabled
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("mirror-catalog-input")))
            .performTextInput("http://insecure.example.com/catalog.json")
        rule.waitForIdle()
        rule.onNodeWithText("Use an HTTPS URL without credentials, a query or a fragment.").assertIsDisplayed()
        rule.onNodeWithTag("mirror-save-button").assertIsNotEnabled()

        // Replace with valid HTTPS URL -> Save enabled -> saves for "assistant"
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("mirror-catalog-input"))).performTextClearance()
        rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("mirror-catalog-input")))
            .performTextInput("https://catalog.example.com/official.json")
        rule.waitForIdle()
        rule.onNodeWithTag("mirror-save-button").assertIsEnabled().performClick()
        rule.waitForIdle()
        assertEquals(
            "assistant" to ExtensionMarketSettings(
                registryMirror = "https://registry.example.com/persona",
                catalogMirror = "https://catalog.example.com/official.json",
            ),
            api.savedMirrors.last(),
        )
        rule.onNodeWithText("Mirror settings saved.").assertIsDisplayed()

        // Switch to Work manager and clear its mirrors
        rule.onNodeWithTag("mirror-manager-work").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("mirror-clear-button").assertIsEnabled().performClick()
        rule.waitForIdle()
        assertEquals(
            "work" to ExtensionMarketSettings(registryMirror = "", catalogMirror = ""),
            api.savedMirrors.last(),
        )
    }

    @Test
    fun extensionMirrorsRemainVisibleWhenHubUpdaterIsUnsupported() {
        val api = FakeHubOpsApi()
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(400.dp).height(1500.dp)) {
                    HubUpdateContent(
                        state = HubUpdateState(unsupported = true),
                        machines = emptyList(),
                        onBack = {},
                        onMachine = null,
                        model = null,
                        hubOps = api,
                    )
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("extension-download-mirrors").performScrollTo().assertIsDisplayed()
    }

    @Test
    fun developmentBackupSectionHiddenAndBackupsNotFetchedForReleaseSource() {
        assertDevelopmentBackupHiddenForSource("release")
    }

    @Test
    fun developmentBackupSectionHiddenAndBackupsNotFetchedForBetaSource() {
        assertDevelopmentBackupHiddenForSource("beta")
    }

    private fun assertDevelopmentBackupHiddenForSource(source: String) {
        val dev = HubUpdateDevelopment(
            configured = true,
            branch = "main",
            backupDirectory = "/var/lib/persona/backups",
            backupDefaultDirectory = "/var/lib/persona/backups",
            backupDirectoryIsDefault = true,
            backupRetain = 3,
            builtinQuiesce = true,
        )
        val api = FakeHubOpsApi()
        val status = HubUpdateStatus(
            version = "1.50.0",
            build = 50,
            channel = source,
            source = source,
            state = "idle",
            canUpdate = true,
            development = dev,
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(400.dp).height(1500.dp)) {
                    HubUpdateContent(
                        state = HubUpdateState(status = status),
                        machines = emptyList(),
                        onBack = {},
                        onMachine = null,
                        model = null,
                        hubOps = api,
                    )
                }
            }
        }
        rule.waitForIdle()
        assertEquals(
            "Development backup section must be hidden for source=$source",
            0,
            rule.onAllNodesWithTag("hub-development-backup").fetchSemanticsNodes().size,
        )
        assertEquals(
            "GET /hub/update/backups must not be called for source=$source",
            0,
            api.listBackupsCalls,
        )
        rule.onNodeWithTag("extension-download-mirrors").performScrollTo().assertIsDisplayed()
    }

    @Test
    fun hubUpdateTextResolvesLocalizedLabelsForAllWorkingStates() {
        val resources = ApplicationProvider.getApplicationContext<Context>().resources
        val upToDate = resources.getString(R.string.settings_hub_update_state_current)
        val expected = mapOf(
            "resolving" to resources.getString(R.string.settings_hub_update_state_checking),
            "building" to resources.getString(R.string.settings_hub_ops_state_building),
            "backing_up" to resources.getString(R.string.settings_hub_ops_state_backing_up),
            "applying_backup" to resources.getString(R.string.settings_hub_ops_state_applying_backup),
            "installing" to resources.getString(R.string.settings_hub_update_state_restarting),
        )
        for ((state, expectedLabel) in expected) {
            val status = HubUpdateStatus(version = "1.50.0", build = 50, state = state)
            assertTrue("Expected working=true for state=$state", status.working)
            val label = HubUpdateText.state(status, resources)
            assertEquals("Unexpected state label for $state", expectedLabel, label)
            assertTrue("State $state must not fall back to Up to date", label != upToDate)
            assertEquals("Unexpected summary for $state", expectedLabel, HubUpdateText.summary(status, resources))
        }
    }
}
