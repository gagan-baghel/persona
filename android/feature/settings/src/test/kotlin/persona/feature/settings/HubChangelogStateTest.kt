package persona.feature.settings

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.SessionKey
import persona.core.contracts.api.HubChangelog
import persona.core.contracts.api.HubChangelogAutoPopupSetting
import persona.core.contracts.api.HubChangelogChange
import persona.core.contracts.api.HubChangelogHighlight
import persona.core.contracts.api.HubChangelogManualReadSetting
import persona.core.contracts.api.HubChangelogPreference
import persona.core.contracts.api.HubChangelogTryIt
import persona.core.contracts.api.HubPreferences
import persona.core.contracts.api.HubPreferencesSnapshot
import persona.core.contracts.api.HubUpdateActionUnsupportedException
import persona.core.contracts.api.HubUpdateRecord
import persona.core.contracts.api.HubUpdateStatus
import persona.core.contracts.api.HubUpdates
import persona.core.contracts.api.ReadSettingsState
import persona.core.navigation.SettingsPage
import persona.core.navigation.SettingsPageRoute
import java.io.IOException

class HubChangelogStateTest {
    private class MemorySeenStore : WhatsNewSeenStore {
        private val map = mutableMapOf<String, WhatsNewSeen>()
        override fun load(hubId: String): WhatsNewSeen? = map[hubId]
        override fun save(hubId: String, seen: WhatsNewSeen) {
            map[hubId] = seen
        }
    }

    private class FakeChangelogUpdates(
        var changelogQueue: ArrayDeque<() -> HubChangelog?> = ArrayDeque(),
        var prefResult: () -> HubChangelogPreference? = { HubChangelogPreference(true) },
        var savePrefResult: (Boolean) -> HubChangelogPreference = { HubChangelogPreference(it) },
    ) : HubUpdates {
        val calls = mutableListOf<String>()
        override suspend fun status() = HubUpdateStatus(version = "1.45.0", build = 450, state = "idle")
        override suspend fun check() = status()
        override suspend fun start(now: Boolean) = status()
        override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?) = status()
        override suspend fun history(): List<HubUpdateRecord> = emptyList()
        override suspend fun changelog(since: String?, lang: String?): HubChangelog? {
            calls += "changelog since=$since lang=$lang"
            return changelogQueue.removeFirstOrNull()?.invoke()
        }
        override suspend fun changelogSettings(): HubChangelogPreference? {
            calls += "changelogSettings"
            return prefResult()
        }
        override suspend fun setChangelogAutoPopup(enabled: Boolean): HubChangelogPreference {
            calls += "setChangelogAutoPopup=$enabled"
            return savePrefResult(enabled)
        }
    }

    private class FakeReadPreferences(initialManual: Boolean = false, var confirm: Boolean = true) : HubPreferences {
        private val mutable = MutableStateFlow(
            HubPreferencesSnapshot(read = ReadSettingsState(manual = initialManual, canWrite = true, supported = true, known = true)),
        )
        override val preferences: StateFlow<HubPreferencesSnapshot> = mutable
        override suspend fun refresh() = Unit
        override suspend fun togglePin(path: String, space: Boolean) = Unit
        override suspend fun toggleMute(path: String, space: Boolean) = Unit
        override suspend fun markSeen(session: SessionKey, version: String) = Unit
        override suspend fun setManualRead(on: Boolean) {
            if (confirm) {
                mutable.value = mutable.value.copy(
                    read = mutable.value.read.copy(manual = on),
                )
            }
        }
    }

    @Test fun validatesPrUrlsAndAllowlistedTryItActionsSafely() {
        assertEquals(
            "https://github.com/nwverse/persona/pull/123",
            WhatsNewLinks.safePrUrl("https://github.com/nwverse/persona/pull/123", 123),
        )
        assertNull(WhatsNewLinks.safePrUrl("https://github.com/nwverse/persona/pull/124", 123))
        assertNull(WhatsNewLinks.safePrUrl("http://github.com/nwverse/persona/pull/123", 123))
        assertNull(WhatsNewLinks.safePrUrl("https://evil.example/nwverse/persona/pull/123", 123))
        assertNull(WhatsNewLinks.safePrUrl("https://github.com/nwverse/persona/pull/123?x=1", 123))
        assertNull(WhatsNewLinks.safePrUrl("https://github.com/nwverse/persona/pull/0", 0))

        assertEquals(
            HubChangelogManualReadSetting,
            WhatsNewLinks.safeToggleKey(HubChangelogTryIt("toggle", HubChangelogManualReadSetting, "/settings/hub#read-group", false)),
        )
        assertEquals(
            HubChangelogAutoPopupSetting,
            WhatsNewLinks.safeToggleKey(HubChangelogTryIt("toggle", HubChangelogAutoPopupSetting, "/settings/hub#hub-version", true)),
        )
        assertNull(WhatsNewLinks.safeToggleKey(HubChangelogTryIt("toggle", "arbitrary.key", "/settings/hub#x", false)))
        assertNull(WhatsNewLinks.safeToggleKey(HubChangelogTryIt("toggle", HubChangelogManualReadSetting, "/settings/hub#read-group", null)))
        assertNull(WhatsNewLinks.safeToggleKey(HubChangelogTryIt("open_settings", HubChangelogManualReadSetting, "/settings/hub#read-group", true)))
    }

    @Test fun resolvesKnownSettingsV2PathsAndRejectsUnknownOrUnsafePaths() {
        assertEquals(
            SettingsPageRoute(SettingsPage.Triage),
            WhatsNewLinks.resolveSettingsRoute(HubChangelogTryIt("open_settings", "k", "/settings/automation#orchestration-policy")),
        )
        assertEquals(
            SettingsPageRoute(SettingsPage.StandingAuthorizations),
            WhatsNewLinks.resolveSettingsRoute(HubChangelogTryIt("open_settings", "k", "/settings/safety#outbound-messages")),
        )
        assertEquals(
            SettingsPageRoute(SettingsPage.AgentSettings),
            WhatsNewLinks.resolveSettingsRoute(HubChangelogTryIt("open_settings", "k", "/settings/hub#read-group")),
        )
        assertEquals(
            SettingsPageRoute(SettingsPage.HubUpdate),
            WhatsNewLinks.resolveSettingsRoute(HubChangelogTryIt("open_settings", "k", "/settings/hub#hub-version")),
        )
        assertEquals(
            SettingsPageRoute(SettingsPage.Labs),
            WhatsNewLinks.resolveSettingsRoute(HubChangelogTryIt("open_settings", "k", "/settings/labs#feature")),
        )
        assertNull(WhatsNewLinks.resolveSettingsRoute(HubChangelogTryIt("open_settings", "k", "/settings/unknown-page#x")))
        assertNull(WhatsNewLinks.resolveSettingsRoute(HubChangelogTryIt("open_settings", "k", "/settings/../etc/passwd")))
        assertNull(WhatsNewLinks.resolveSettingsRoute(HubChangelogTryIt("open_settings", "k", "https://example.com/settings/hub")))
        assertNull(WhatsNewLinks.resolveSettingsRoute(HubChangelogTryIt("open_settings", "k", "/settings/hub?tab=labs")))
    }

    @Test fun groupsChangesInFixedOrderWithUnknownKindsUnderOther() {
        val grouped = WhatsNewLinks.groupChanges(
            listOf(
                HubChangelogChange("improvement", "Polish copy"),
                HubChangelogChange("mystery_kind", "New kind"),
                HubChangelogChange("feature", "Add What's New"),
                HubChangelogChange("fix", "Fix crash"),
                HubChangelogChange("performance", "Faster startup"),
                HubChangelogChange("", "Chore"),
            ),
        )
        assertEquals(
            listOf(
                HubChangelogCategory.Feature,
                HubChangelogCategory.Fix,
                HubChangelogCategory.Performance,
                HubChangelogCategory.Improvement,
                HubChangelogCategory.Other,
            ),
            grouped.map { it.category },
        )
        assertEquals(listOf("New kind", "Chore"), grouped.last().entries.map { it.title })
    }

    @Test fun autoCheckBaselinesFirstRunQuietlyPopsOncePerUpgradeAndIsolatesHubs() = runBlocking {
        val store = MemorySeenStore()
        val firstHead = HubChangelog(
            headSha = "sha-1",
            hasUserFacingChanges = true,
            summaryStatus = "cached",
            autoPopupEnabled = true,
            changes = listOf(HubChangelogChange("feature", "Initial")),
        )
        val secondHead = HubChangelog(
            headSha = "sha-2",
            sinceSha = "sha-1",
            hasUserFacingChanges = true,
            summaryStatus = "cached",
            autoPopupEnabled = true,
            changes = listOf(HubChangelogChange("feature", "Upgrade")),
        )
        val api = FakeChangelogUpdates(
            changelogQueue = ArrayDeque(
                listOf(
                    { firstHead },
                    { secondHead },
                    { secondHead },
                    { secondHead },
                ),
            ),
        )

        // Fresh device on hub-a records sha-1 quietly without popping up.
        assertEquals(WhatsNewAutoCheckResult.None, checkForAutoWhatsNew(api, store, "hub-a", "en"))
        assertEquals(WhatsNewSeen(head = "sha-1", since = null), store.load("hub-a"))

        // Upgrade on hub-a to sha-2 with auto_popup_enabled & user-facing changes triggers one popup.
        val shown = checkForAutoWhatsNew(api, store, "hub-a", "en") as WhatsNewAutoCheckResult.Show
        assertEquals("sha-2", shown.changelog.headSha)
        assertEquals("sha-1", shown.previous.head)

        // Acknowledging on dismiss persists sha-2 with since=sha-1 so re-checking does not pop again.
        assertTrue(store.acknowledge("hub-a", shown.changelog, shown.previous))
        assertEquals(WhatsNewSeen(head = "sha-2", since = "sha-1"), store.load("hub-a"))
        assertEquals(WhatsNewAutoCheckResult.None, checkForAutoWhatsNew(api, store, "hub-a", "en"))

        // A second hub (hub-b) has independent seen state and baselines quietly too.
        assertEquals(WhatsNewAutoCheckResult.None, checkForAutoWhatsNew(api, store, "hub-b", "en"))
        assertEquals(WhatsNewSeen(head = "sha-2", since = null), store.load("hub-b"))
    }

    @Test fun whatsNewModelPollsPendingSummaryAndTogglesSettingsWithUndo() = runBlocking {
        val pending = HubChangelog(
            headSha = "sha-2",
            sinceSha = "sha-1",
            locale = "en",
            hasUserFacingChanges = true,
            summaryStatus = "fallback",
            summaryPending = true,
            autoPopupEnabled = true,
            changes = listOf(HubChangelogChange("feature", "Add sheet")),
        )
        val ready = pending.copy(
            summaryStatus = "cached",
            summaryPending = false,
            highlights = listOf(
                HubChangelogHighlight(
                    title = "Manual mark as read",
                    description = "Keep chats unread.",
                    tryIt = HubChangelogTryIt("toggle", HubChangelogManualReadSetting, "/settings/hub#read-group", false),
                ),
            ),
        )
        val synced = mutableListOf<Boolean>()
        val api = FakeChangelogUpdates(
            changelogQueue = ArrayDeque(listOf({ pending }, { ready })),
        )
        val readPrefs = FakeReadPreferences(initialManual = false)
        val model = HubWhatsNewModel(
            api = api,
            readSettings = readPrefs,
            lang = "en",
            pollDelaysMs = listOf(0L, 0L),
            onAutoPopupChanged = { synced += it },
        )

        model.load()
        assertFalse(model.state.value.loading)
        assertFalse(model.state.value.polling)
        assertEquals(1, model.state.value.highlights.size)

        // Toggle manual read on and undo back off.
        model.toggleSetting(HubChangelogManualReadSetting, true)
        assertEquals(true, model.state.value.undoableToggles[HubChangelogManualReadSetting])
        assertTrue(readPrefs.preferences.value.read.manual)
        model.toggleSetting(HubChangelogManualReadSetting, false)
        assertEquals(false, model.state.value.undoableToggles[HubChangelogManualReadSetting])
        assertFalse(readPrefs.preferences.value.read.manual)

        // Disable auto-popup syncs outward and sets notice.
        assertTrue(model.disableAutoPopup())
        assertEquals(false, model.state.value.autoPopupEnabled)
        assertTrue(model.state.value.autoPopupDisabledNotice)
        assertEquals(listOf(true, false), synced)
    }

    @Test fun hubUpdateModelLoadsSavesAndDegradesChangelogPreference() = runBlocking {
        val api = FakeChangelogUpdates(
            prefResult = { HubChangelogPreference(true) },
            savePrefResult = { HubChangelogPreference(it) },
        )
        val model = HubUpdateModel(api)
        model.loadChangelogPreference()
        assertEquals(HubChangelogPreferenceStatus.Ready, model.state.value.changelogPreferenceStatus)
        assertEquals(true, model.state.value.changelogAutoPopupEnabled)

        model.setChangelogAutoPopup(false)
        assertEquals(false, model.state.value.changelogAutoPopupEnabled)
        assertNull(model.state.value.actionError)

        // Failure rolls back to previous value and surfaces error.
        api.savePrefResult = { throw IOException("timeout") }
        model.setChangelogAutoPopup(true)
        assertEquals(false, model.state.value.changelogAutoPopupEnabled)
        assertTrue(model.state.value.actionError != null)

        // 404/unsupported degrades to Unavailable.
        api.prefResult = { null }
        model.loadChangelogPreference()
        assertEquals(HubChangelogPreferenceStatus.Unavailable, model.state.value.changelogPreferenceStatus)
        assertNull(model.state.value.changelogAutoPopupEnabled)

        // PUT returning ActionUnsupported hides preference cleanly.
        api.prefResult = { HubChangelogPreference(true) }
        model.loadChangelogPreference()
        api.savePrefResult = { throw HubUpdateActionUnsupportedException() }
        model.setChangelogAutoPopup(false)
        assertEquals(HubChangelogPreferenceStatus.Unavailable, model.state.value.changelogPreferenceStatus)
    }
}
