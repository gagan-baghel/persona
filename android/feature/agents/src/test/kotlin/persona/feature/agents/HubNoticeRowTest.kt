package persona.feature.agents

import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.emptyPreferences
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.*
import persona.core.contracts.*
import persona.core.contracts.api.*
import org.junit.Test
import persona.core.contracts.api.HubCompat
import persona.core.contracts.api.HubNotice
import persona.core.contracts.api.HubRelease
import persona.core.contracts.api.HubUpdateStatus
import persona.core.contracts.generated.HubUpgradeCandidateID
import persona.core.contracts.generated.HubUpgradeEpoch
import persona.core.contracts.generated.HubUpgradeRisk
import persona.core.contracts.generated.HubUpgradeStatus

@OptIn(ExperimentalCoroutinesApi::class)
class HubNoticeRowTest {
    private val newer = HubRelease(version = "1.1.0", build = 110, newer = true)

    private class FakeHubUpdates(private var currentStatus: HubUpdateStatus = HubUpdateStatus()) : HubUpdates {
        val eventFlow = MutableSharedFlow<HubUpdateStatus>()
        override val events = eventFlow
        var lastAuto: Boolean? = null
        var lastNoticeSeen: Boolean? = null
        var startCalled = false

        override suspend fun status() = currentStatus
        override suspend fun check() = currentStatus
        override suspend fun start(now: Boolean): HubUpdateStatus {
            startCalled = true
            currentStatus = currentStatus.copy(state = "downloading")
            return currentStatus
        }
        override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?): HubUpdateStatus {
            lastAuto = auto
            lastNoticeSeen = noticeSeen
            currentStatus = currentStatus.copy(
                auto = auto ?: currentStatus.auto,
                autoNotice = if (noticeSeen == true) false else currentStatus.autoNotice,
            )
            return currentStatus
        }
        override suspend fun history() = emptyList<HubUpdateRecord>()
    }

    private class FakeConnection(private val hello: () -> Hello? = { null }) : HubConnection {
        override val state = MutableStateFlow(ConnectionState.Online)
        override val compatibility = MutableStateFlow(HubCompat.Ok)
        val eventFlow = MutableSharedFlow<ServerEvent>()
        override val events = eventFlow
        override val lastHello: Hello? get() = hello()
        override fun reconnect() = Unit
        override fun send(message: JsonObject) = true
    }

    /** Two online hub groups; [select] moves the selection as Settings › Hub does, and each hub says its own (#5725). */
    private class TwoGroups(private val statuses: Map<String, HubUpdateStatus>, private val hellos: Map<String, Hello> = emptyMap()) :
        HubGroups by HubGroups.None {
        override val groups = MutableStateFlow(listOf(
            HubGroupInfo("g11111111", "home", null, true, ConnectionState.Online, emptyList()),
            HubGroupInfo("g0a1b2c3d", "work", "g0a1b2c3d", false, ConnectionState.Online, emptyList())))
        override suspend fun select(groupId: String) { groups.value = groups.value.map { it.copy(selected = it.id == groupId) } }
        private val selected get() = groups.value.first { it.selected }.id
        /** The selected group's hub, as the app's HubUpdates and ConnectionRuntime.lastHello read it. */
        val updates: HubUpdates = object : HubUpdates by FakeHubUpdates() {
            override suspend fun status() = statuses[selected] ?: throw HubUpdatesUnsupported()
        }
        val hello: Hello? get() = hellos[selected]
    }

    private class FakeInteractionCenter : InteractionCenter {
        override val pending = MutableStateFlow<List<Interaction>>(emptyList())
        override suspend fun refresh() = Unit
        override suspend fun resolve(id: String, resolution: Resolution) = Unit
    }

    private class FakeMessageSender : MessageSender {
        override val outbox = MutableStateFlow<List<OutboxMessage>>(emptyList())
        override suspend fun send(session: SessionKey, text: String, clientMessageId: String, clearDraft: String?) = Unit
    }

    private class FakeSessionsRepository : SessionsRepository {
        override val sessions = MutableStateFlow<List<Session>>(emptyList())
        override val machines = MutableStateFlow<List<Machine>>(emptyList())
        override suspend fun refresh() = Unit
    }

    private fun preferences(): AgentsPreferences {
        val store = object : DataStore<Preferences> {
            override val data = MutableStateFlow<Preferences>(emptyPreferences())
            override suspend fun updateData(transform: suspend (Preferences) -> Preferences): Preferences =
                transform(data.value).also { data.value = it }
        }
        val hub = object : HubPreferences {
            override val preferences = MutableStateFlow(HubPreferencesSnapshot())
            override suspend fun refresh() = Unit
            override suspend fun togglePin(path: String, space: Boolean) = Unit
            override suspend fun toggleMute(path: String, space: Boolean) = Unit
            override suspend fun markSeen(session: SessionKey, version: String) = Unit
        }
        return AgentsPreferences(store, hub)
    }

    /** [groups] stand in for [status] and the kept hello with the selected group's own. */
    private suspend fun TestScope.withModel(
        status: HubUpdateStatus = HubUpdateStatus(),
        appBuild: Long = 1L,
        deliverHello: Boolean = true,
        groups: TwoGroups? = null,
        block: suspend TestScope.(AgentsViewModel, FakeHubUpdates, FakeConnection) -> Unit,
    ) {
        Dispatchers.setMain(StandardTestDispatcher(testScheduler))
        try {
            val updates = FakeHubUpdates(status)
            val connection = FakeConnection { groups?.hello }
            val model = AgentsViewModel(
                repository = FakeSessionsRepository(),
                interactions = FakeInteractionCenter(),
                connection = connection,
                sender = FakeMessageSender(),
                preferences = preferences(),
                hubUpdates = groups?.updates ?: updates,
                appBuild = appBuild,
                hubGroups = groups ?: HubGroups.None,
            )
            val observer = backgroundScope.launch(UnconfinedTestDispatcher(testScheduler)) {
                model.hubNotice.collect {}
            }
            try {
                // WhileSubscribed needs a real collector; deliver the hot hello only after observers have started.
                runCurrent()
                if (deliverHello) connection.eventFlow.emit(Hello(serverVersion = "1.0.0", protocol = 1))
                runCurrent()
                block(model, updates, connection)
            } finally {
                observer.cancel()
                model.viewModelScope.cancel()
                runCurrent()
            }
        } finally {
            Dispatchers.resetMain()
        }
    }

    @Test
    fun textMappingMatchesCopy() {
        assertEquals("App 版本太旧，配不上这个 Hub：请更新 Android App", HubNotice.text(HubNotice.AppTooOld).shown)
        assertFalse(HubNotice.text(HubNotice.AppTooOld).shown.contains("TestFlight"))
        assertEquals("hub 版本太旧，部分功能用不了", HubNotice.text(HubNotice.HubTooOld).shown)
        assertEquals("hub 正在更新：正在下载", HubNotice.text(HubNotice.Updating(persona.core.contracts.CoreText.of(persona.core.contracts.CoreText.Key.HubDownloading))).shown)
        assertEquals("起不来", HubNotice.text(HubNotice.RolledBack("起不来", 123)).shown)
        assertEquals("hub 会在空闲时自动更新", HubNotice.text(HubNotice.AutoOn).shown)
        assertEquals("hub 1.5.0 更新受阻：请先查看阻断详情", HubNotice.text(HubNotice.UpgradeBlocked("1.5.0", 150)).shown)
        assertEquals("hub 1.5.0 自动更新已暂停：部分设备需要先更新 App", HubNotice.text(HubNotice.AutoPaused("1.5.0", 150)).shown)
        assertEquals("升级 hub 1.5.0 前，有 2 台设备需要先更新 App", HubNotice.text(HubNotice.ClientCompatWarning("1.5.0", 150, count = 2)).shown)
        assertEquals("升级 hub 1.5.0 前，部分设备需要先更新 App", HubNotice.text(HubNotice.ClientCompatWarning("1.5.0", 150, count = 0)).shown)
        assertEquals("hub 有新版本 1.5.0", HubNotice.text(HubNotice.Available("1.5.0", 150)).shown)
        assertEquals("hub 有新镜像 1.5.0", HubNotice.text(HubNotice.NewImage("1.5.0")).shown)
    }

    @Test fun theMostPressingComesFirstAndAClosedOneStaysClosed() {
        val status = HubUpdateStatus(channel = "release", canUpdate = true, latest = newer, autoNotice = true)
        assertEquals(HubNotice.AutoOn, HubNotice.of(status))
        val available = HubNotice.of(status.copy(autoNotice = false))
        assertEquals(HubNotice.Available("1.1.0", 110), available)
        assertNull(HubNotice.of(status.copy(autoNotice = false), dismissed = setOf(available!!.dismissKey!!)))
        assertEquals(HubNotice.Updating(persona.core.contracts.CoreText.of(persona.core.contracts.CoreText.Key.HubDownloading)), HubNotice.of(status.copy(state = "downloading")))
    }

    @Test fun anAppTooOldPreemptsTheRestAndPersistsAfterDisconnect() {
        val status = HubUpdateStatus(channel = "release", canUpdate = true, latest = newer, autoNotice = true)
        assertEquals(HubNotice.AppTooOld, HubNotice.of(status, HubCompat.AppTooOld))
        assertEquals(HubCompat.AppTooOld, HubCompat.of(protocolVersion = 1, minAppBuild = 200, appBuild = 150))
        assertEquals(HubCompat.AppTooOld, HubCompat.of(protocolVersion = 1, minAppBuild = 200, appBuild = 150, connected = false))
        assertEquals(HubCompat.AppTooOld, HubCompat.of(protocolVersion = 1, minAppBuild = 0, appBuild = 150, connected = false, minClientProtocol = 3))
    }

    @Test
    fun incompatibilityNoticePersistsAfterDisconnectFromConnectionCompatibility() = runTest {
        withModel(HubUpdateStatus(version = "1.0.0", build = 100, canUpdate = true), appBuild = 10L) { model, _, connection ->
            connection.compatibility.value = HubCompat.AppTooOld
            connection.state.value = ConnectionState.Connecting
            runCurrent()
            assertEquals(HubNotice.AppTooOld, model.hubNotice.value)

            connection.compatibility.value = HubCompat.HubTooOld
            runCurrent()
            assertEquals(HubNotice.HubTooOld, model.hubNotice.value)
        }
    }
    @Test
    fun modelComputesNoticeAndDismisses() = runTest {
        withModel(
            HubUpdateStatus(
                version = "1.0.0", build = 100, canUpdate = true, autoNotice = true,
                latest = HubRelease(version = "1.1.0", build = 110, newer = true),
            )
        ) { model, updates, _ ->
            assertEquals(HubNotice.AutoOn, model.hubNotice.value)
            model.dismissHubNotice(HubNotice.AutoOn)
            runCurrent()
            assertEquals(HubNotice.AutoOn, model.hubNotice.value)

            model.noticeSeen()
            runCurrent()
            assertEquals(true, updates.lastNoticeSeen)

            updates.eventFlow.emit(
                HubUpdateStatus(
                    version = "1.0.0", build = 100, canUpdate = true, auto = false,
                    latest = HubRelease(version = "1.1.0", build = 110, newer = true),
                )
            )
            runCurrent()
            assertEquals(HubNotice.Available("1.1.0", 110), model.hubNotice.value)
            model.dismissHubNotice(HubNotice.Available("1.1.0", 110))
            runCurrent()
            assertNull(model.hubNotice.value)

            updates.eventFlow.emit(HubUpdateStatus(version = "1.0.0", build = 100, state = "downloading"))
            runCurrent()
            assertEquals(HubNotice.Updating(persona.core.contracts.CoreText.of(persona.core.contracts.CoreText.Key.HubDownloading)), model.hubNotice.value)
        }
    }

    @Test
    fun helloUpdatesCompatAndPreemptsStatus() = runTest {
        withModel(HubUpdateStatus(version = "1.0.0", build = 100, canUpdate = true), appBuild = 10L) { model, _, connection ->
            connection.eventFlow.emit(Hello(serverVersion = "1.0.0", minAppBuild = 20, protocol = 1))
            runCurrent()
            assertEquals(HubNotice.AppTooOld, model.hubNotice.value)
        }
    }

    @Test
    fun onlineWithoutHelloDoesNotInventALegacyHub() = runTest {
        withModel(HubUpdateStatus(state = "downloading"), deliverHello = false) { model, _, connection ->
            assertEquals(HubNotice.Updating(persona.core.contracts.CoreText.of(persona.core.contracts.CoreText.Key.HubDownloading)), model.hubNotice.value)
            connection.eventFlow.emit(Hello(serverVersion = "legacy", protocol = 0))
            runCurrent()
            assertEquals(HubNotice.HubTooOld, model.hubNotice.value)
            connection.eventFlow.emit(Hello(serverVersion = "1.0.0", protocol = 1))
            runCurrent()
            assertEquals(HubNotice.Updating(persona.core.contracts.CoreText.of(persona.core.contracts.CoreText.Key.HubDownloading)), model.hubNotice.value)
        }
    }

    @Test
    fun switchingToAnotherOnlineGroupShowsThatHubsUpdate() = runTest {
        val groups = TwoGroups(mapOf(
            "g11111111" to HubUpdateStatus(version = "1.0.0", build = 100, canUpdate = true, latest = newer),
            "g0a1b2c3d" to HubUpdateStatus(version = "1.1.0", build = 110, canUpdate = true)))
        withModel(groups = groups) { model, _, _ ->
            assertEquals(HubNotice.Available("1.1.0", 110), model.hubNotice.value)
            groups.select("g0a1b2c3d")
            runCurrent()
            assertNull("the work group's hub is up to date", model.hubNotice.value)
            groups.select("g11111111")
            runCurrent()
            assertEquals(HubNotice.Available("1.1.0", 110), model.hubNotice.value)
        }
    }

    @Test
    fun switchingToAnotherOnlineGroupChecksThatHubsHello() = runTest {
        val groups = TwoGroups(
            mapOf("g11111111" to HubUpdateStatus(), "g0a1b2c3d" to HubUpdateStatus()),
            mapOf("g11111111" to Hello(serverVersion = "1.0.0", protocol = 1),
                "g0a1b2c3d" to Hello(serverVersion = "1.2.0", minAppBuild = 20, protocol = 1)))
        withModel(appBuild = 10L, groups = groups) { model, _, _ ->
            assertNull(model.hubNotice.value)
            groups.select("g0a1b2c3d")
            runCurrent()
            assertEquals(HubNotice.AppTooOld, model.hubNotice.value)
        }
    }

    @Test
    fun remembersOnlyEightDistinctDismissalsWithoutReorderingDuplicates() = runTest {
        withModel(HubUpdateStatus()) { model, updates, _ ->
            suspend fun show(build: Long): HubNotice.Available {
                val notice = HubNotice.Available("1.$build.0", build)
                updates.eventFlow.emit(
                    HubUpdateStatus(canUpdate = true, auto = false, latest = HubRelease(notice.version, build, newer = true))
                )
                runCurrent()
                return notice
            }
            for (build in 1L..10L) {
                val notice = show(build)
                assertEquals(notice, model.hubNotice.value)
                model.dismissHubNotice(notice)
                runCurrent()
                assertNull(model.hubNotice.value)
            }
            for (build in 1L..2L) assertEquals(show(build), model.hubNotice.value)
            for (build in 3L..10L) {
                show(build)
                assertNull("build $build must remain dismissed", model.hubNotice.value)
            }

            // Repeated callbacks do not grow the set or promote an old key ahead of newer distinct keys.
            model.dismissHubNotice(HubNotice.Available("1.3.0", 3))
            runCurrent()
            val next = show(11)
            assertEquals(next, model.hubNotice.value)
            model.dismissHubNotice(next)
            runCurrent()
            assertEquals(show(3), model.hubNotice.value)
            for (build in 4L..11L) {
                show(build)
                assertNull("build $build must remain dismissed", model.hubNotice.value)
            }
        }
    }

    @Test
    fun modelSurfacesManualClientCompatWarningAutoPausedAndHardBlockAndDismisses() = runTest {
        val epoch = HubUpgradeEpoch("11111111111111111111111111111111")
        val warnCandidate = HubUpgradeCandidateID("22222222222222222222222222222222")
        val blockCandidate = HubUpgradeCandidateID("33333333333333333333333333333333")
        withModel(
            HubUpdateStatus(
                version = "1.0.0",
                build = 100,
                channel = "release",
                canUpdate = true,
                auto = false,
                state = "available",
                latest = newer,
                upgrade = HubUpgradeStatus(
                    epoch = epoch,
                    revision = 1,
                    candidateId = warnCandidate,
                    risk = HubUpgradeRisk.ClientCompatWarning,
                    newlyIncompatibleCount = 2,
                ),
            ),
        ) { model, updates, _ ->
            val manualNotice = HubNotice.ClientCompatWarning("1.1.0", 110, count = 2, candidateId = warnCandidate.raw)
            assertEquals(manualNotice, model.hubNotice.value)
            model.dismissHubNotice(manualNotice)
            runCurrent()
            assertNull(model.hubNotice.value)

            // Switching to auto-update keeps AutoPaused distinct from manual dismissal.
            updates.eventFlow.emit(
                HubUpdateStatus(
                    version = "1.0.0",
                    build = 100,
                    channel = "release",
                    canUpdate = true,
                    auto = true,
                    state = "available",
                    latest = newer,
                    upgrade = HubUpgradeStatus(
                        epoch = epoch,
                        revision = 2,
                        candidateId = warnCandidate,
                        risk = HubUpgradeRisk.ClientCompatWarning,
                        newlyIncompatibleCount = 2,
                    ),
                ),
            )
            runCurrent()
            assertEquals(HubNotice.AutoPaused("1.1.0", 110), model.hubNotice.value)

            // Hard block surfaces UpgradeBlocked even when canUpdate is false, and dismisses by candidateId.
            updates.eventFlow.emit(
                HubUpdateStatus(
                    version = "1.0.0",
                    build = 100,
                    channel = "release",
                    canUpdate = false,
                    auto = false,
                    state = "available",
                    latest = newer,
                    upgrade = HubUpgradeStatus(
                        epoch = epoch,
                        revision = 3,
                        candidateId = blockCandidate,
                        risk = HubUpgradeRisk.HardBlock,
                    ),
                ),
            )
            runCurrent()
            val blockedNotice = HubNotice.UpgradeBlocked("1.1.0", 110, candidateId = blockCandidate.raw)
            assertEquals(blockedNotice, model.hubNotice.value)
            model.dismissHubNotice(blockedNotice)
            runCurrent()
            assertNull(model.hubNotice.value)
        }
    }
}
