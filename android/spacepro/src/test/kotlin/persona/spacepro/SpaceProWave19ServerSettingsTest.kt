package persona.spacepro

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.CoreText
import persona.core.contracts.HubScope
import persona.core.contracts.api.DeviceCredentialsUnavailable
import persona.core.contracts.api.DeviceNotificationPreferences
import persona.core.contracts.api.DeviceSettings
import persona.core.contracts.api.DoneNotification
import persona.core.contracts.api.HubUpdateConflictException
import persona.core.contracts.api.HubUpdateRecord
import persona.core.contracts.api.HubUpdateStatus
import persona.core.contracts.api.HubUpdates
import persona.core.contracts.api.HubUpdatesUnsupported
import persona.core.contracts.api.MessageRequest
import persona.core.contracts.api.MessageTransport
import persona.core.contracts.api.MessageTransportResult
import persona.core.contracts.api.PairedDevice
import persona.core.contracts.api.PairedDevices
import persona.core.contracts.api.QuietHours
import persona.core.contracts.generated.HubUpgradeRisk
import persona.core.contracts.generated.HubUpgradeStatus
import persona.spacepro.state.QuietHoursDraft
import persona.spacepro.state.QuietHoursValidation
import persona.spacepro.state.SpatialAppController
import persona.spacepro.state.SpatialServerSettingsModel
import persona.spacepro.state.SpatialServerSettingsState
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.WorkspaceMode

@OptIn(ExperimentalCoroutinesApi::class)
class SpaceProWave19ServerSettingsTest {

    private object NoopMessageTransport : MessageTransport {
        override val readyToSend: StateFlow<Boolean> = MutableStateFlow(true)
        override val supportsClientOps: Boolean = true
        override suspend fun send(request: MessageRequest): MessageTransportResult = MessageTransportResult.Accepted
    }

    private class FakeHubUpdates(
        var statusResult: suspend () -> HubUpdateStatus = { SpatialServerSettingsModel.demoUpdateStatus() },
        var checkResult: suspend (Boolean) -> HubUpdateStatus = { SpatialServerSettingsModel.demoUpdateStatus() },
        var startResult: suspend (Boolean, String?) -> HubUpdateStatus = { _, _ ->
            SpatialServerSettingsModel.demoUpdateStatus().copy(state = "downloading")
        },
        var settingsResult: suspend (Boolean?) -> HubUpdateStatus = { auto ->
            SpatialServerSettingsModel.demoUpdateStatus().copy(auto = auto == true)
        },
        var cancelResult: suspend () -> HubUpdateStatus = {
            SpatialServerSettingsModel.demoUpdateStatus().copy(state = "available")
        },
        var historyResult: suspend () -> List<HubUpdateRecord> = { SpatialServerSettingsModel.demoUpdateHistory() },
    ) : HubUpdates {
        val startCalls = mutableListOf<Pair<Boolean, String?>>()
        var cancelCalls = 0

        override suspend fun status(): HubUpdateStatus = statusResult()
        override suspend fun check(): HubUpdateStatus = checkResult(false)
        override suspend fun check(preview: Boolean): HubUpdateStatus = checkResult(preview)
        override suspend fun start(now: Boolean): HubUpdateStatus = start(now, null)
        override suspend fun start(now: Boolean, confirmClientCompat: String?): HubUpdateStatus {
            startCalls += now to confirmClientCompat
            return startResult(now, confirmClientCompat)
        }
        override suspend fun settings(auto: Boolean?, noticeSeen: Boolean?): HubUpdateStatus = settingsResult(auto)
        override suspend fun cancel(): HubUpdateStatus {
            cancelCalls += 1
            return cancelResult()
        }
        override suspend fun history(): List<HubUpdateRecord> = historyResult()
    }

    private class FakeDeviceSettings(
        var devicesResult: suspend () -> PairedDevices = { SpatialServerSettingsModel.demoPairedDevices() },
        var revokeHandler: suspend (String) -> Unit = {},
        var prefsResult: suspend () -> DeviceNotificationPreferences = { SpatialServerSettingsModel.demoNotificationPrefs() },
        var savePrefsHandler: suspend (DeviceNotificationPreferences) -> DeviceNotificationPreferences = { it },
        var saveQuietHandler: suspend (QuietHours) -> QuietHours = { it },
        var lowDistResult: suspend () -> Boolean? = { false },
        var saveLowDistHandler: suspend (Boolean) -> Boolean = { it },
    ) : DeviceSettings {
        val revokedIds = mutableListOf<String>()
        val savedQuiet = mutableListOf<QuietHours>()
        val savedLowDist = mutableListOf<Boolean>()

        override suspend fun devices(): PairedDevices = devicesResult()
        override suspend fun revoke(credentialId: String) {
            revokedIds += credentialId
            revokeHandler(credentialId)
        }
        override suspend fun preferences(): DeviceNotificationPreferences = prefsResult()
        override suspend fun savePreferences(preferences: DeviceNotificationPreferences): DeviceNotificationPreferences =
            savePrefsHandler(preferences)
        override suspend fun saveQuietHours(quiet: QuietHours): QuietHours {
            savedQuiet += quiet
            return saveQuietHandler(quiet)
        }
        override suspend fun lowDistraction(): Boolean? = lowDistResult()
        override suspend fun saveLowDistraction(on: Boolean): Boolean {
            savedLowDist += on
            return saveLowDistHandler(on)
        }
    }

    @Test
    fun pureModelValidatesQuietHoursDeviceRevocationAndUpdateSafetyGuards() {
        // Quiet hours validation & normalization (including midnight crossing).
        val valid = SpatialServerSettingsModel.validateQuietHours(enabled = true, rawStart = "23:00", rawEnd = "07:00")
        assertEquals(QuietHoursValidation.Valid("23:00", "07:00"), valid)
        val normalized = SpatialServerSettingsModel.validateQuietHours(enabled = true, rawStart = "9:5", rawEnd = "21:30")
        assertEquals(QuietHoursValidation.Valid("09:05", "21:30"), normalized)
        assertEquals(
            QuietHoursValidation.InvalidTimeFormat,
            SpatialServerSettingsModel.validateQuietHours(enabled = true, rawStart = "25:00", rawEnd = "07:00"),
        )
        assertEquals(
            QuietHoursValidation.InvalidTimeFormat,
            SpatialServerSettingsModel.validateQuietHours(enabled = false, rawStart = "bad", rawEnd = "07:00"),
        )
        assertEquals(
            QuietHoursValidation.EmptyWindow,
            SpatialServerSettingsModel.validateQuietHours(enabled = true, rawStart = "08:00", rawEnd = "08:00"),
        )
        assertEquals(
            QuietHoursValidation.Valid("08:00", "08:00"),
            SpatialServerSettingsModel.validateQuietHours(enabled = false, rawStart = "08:00", rawEnd = "08:00"),
        )

        // Current device protection & already-revoked guard.
        val paired = SpatialServerSettingsModel.demoPairedDevices()
        val currentDev = paired.devices.first { it.id == paired.currentId }
        val otherDev = paired.devices.first { it.id != paired.currentId }
        assertTrue(SpatialServerSettingsModel.isCurrentDevice(paired, currentDev.id))
        assertFalse(SpatialServerSettingsModel.canRevokeDevice(paired, currentDev))
        assertTrue(SpatialServerSettingsModel.canRevokeDevice(paired, otherDev))
        assertFalse(SpatialServerSettingsModel.canRevokeDevice(paired, otherDev.copy(revokedAt = "2026-12-18T00:00:00Z")))

        // Update eligibility & hard-block non-bypassable invariant.
        val available = SpatialServerSettingsModel.demoUpdateStatus()
        assertTrue(SpatialServerSettingsModel.canStartUpdate(available))
        assertFalse(SpatialServerSettingsModel.canStartUpdate(available.copy(state = "downloading")))
        val hardBlocked = available.copy(
            upgrade = HubUpgradeStatus(risk = HubUpgradeRisk.HardBlock),
            confirmClientCompat = "tok-must-never-bypass",
        )
        assertFalse("Hard block must disable update start", SpatialServerSettingsModel.canStartUpdate(hardBlocked))
        assertFalse("Hard block must NEVER be confirmable away", SpatialServerSettingsModel.canConfirmClientCompat(hardBlocked))

        val compatWarning = available.copy(
            upgrade = HubUpgradeStatus(risk = HubUpgradeRisk.ClientCompatWarning),
            confirmClientCompat = "scoped-compat-token",
        )
        assertTrue(SpatialServerSettingsModel.canConfirmClientCompat(compatWarning))
        assertFalse(SpatialServerSettingsModel.canConfirmClientCompat(compatWarning.copy(confirmClientCompat = null)))
    }

    @Test
    fun serverUpdatesHandle409CompatConfirmationHardBlock404AndHubTeardown() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        val updatesApi = FakeHubUpdates()

        controller.installLiveTransportsForTest(
            hubScope = HubScope(hubId = "hub-w19", pairingGeneration = "1"),
            transport = NoopMessageTransport,
            composer = null,
        )
        controller.hubUpdatesOverrideForTest = updatesApi
        val gen = controller.currentLifecycleGenForTest()

        // 1. Stale generation rejected cleanly.
        controller.refreshServerUpdates(expectedHubGen = gen - 1L)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updatesLoaded)

        // 2. Refresh loads status + history.
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updatesLoaded)
        assertEquals("1.14.0", controller.state.value.serverSettings.updateStatus?.version)
        assertEquals(1, controller.state.value.serverSettings.updateHistory.size)

        // 3. 409 ClientCompatWarning -> arms 2-step confirmation -> confirmClientCompatUpdate replays exact token!
        val compatStatus = SpatialServerSettingsModel.demoUpdateStatus().copy(
            upgrade = HubUpgradeStatus(risk = HubUpgradeRisk.ClientCompatWarning),
            confirmClientCompat = "compat-tok-42",
        )
        updatesApi.startResult = { _, token ->
            if (token == null) {
                throw HubUpdateConflictException(compatStatus)
            } else {
                compatStatus.copy(state = "downloading", canCancel = true, confirmClientCompat = null)
            }
        }
        controller.startServerUpdate(now = true, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("compat-tok-42", controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat)
        assertFalse(controller.state.value.serverSettings.updatesHardBlocked)

        // Confirm with stale generation is ignored!
        controller.confirmClientCompatUpdate(expectedConfirmToken = "compat-tok-42", expectedHubGen = gen - 1L)
        advanceUntilIdle()
        assertNotNull(controller.state.value.serverSettings.pendingCompatConfirmStatus)

        // Confirm with current generation dispatches exact scoped token!
        val downloadingAfterConfirm = compatStatus.copy(state = "downloading", canCancel = true, confirmClientCompat = null)
        updatesApi.statusResult = { compatStatus }
        controller.confirmClientCompatUpdate(expectedConfirmToken = "compat-tok-42", expectedHubGen = gen)
        advanceUntilIdle()
        assertNull(controller.state.value.serverSettings.pendingCompatConfirmStatus)
        assertEquals("downloading", controller.state.value.serverSettings.updateStatus?.state)
        assertEquals(listOf(true to null, true to "compat-tok-42"), updatesApi.startCalls)

        // Cancel running update works cleanly.
        updatesApi.statusResult = { downloadingAfterConfirm }
        controller.cancelServerUpdate(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(1, updatesApi.cancelCalls)
        assertEquals("available", controller.state.value.serverSettings.updateStatus?.state)
        updatesApi.statusResult = { SpatialServerSettingsModel.demoUpdateStatus() }

        // 4. 409 HardBlock must NEVER arm pendingCompatConfirmStatus even if a token string is present.
        val hardBlockedStatus = SpatialServerSettingsModel.demoUpdateStatus().copy(
            upgrade = HubUpgradeStatus(risk = HubUpgradeRisk.HardBlock),
            confirmClientCompat = "ignored-token",
            error = "Incompatible schema",
        )
        updatesApi.startResult = { _, _ -> throw HubUpdateConflictException(hardBlockedStatus) }
        controller.startServerUpdate(now = false, expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updatesHardBlocked)
        assertTrue("Error-only HardBlock conflict must mark updatesStatusStale=true", controller.state.value.serverSettings.updatesStatusStale)
        assertNull(controller.state.value.serverSettings.pendingCompatConfirmStatus)
        val callsBefore = updatesApi.startCalls.size
        controller.confirmClientCompatUpdate(expectedConfirmToken = "ignored-token", expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("Hard block confirmation must be a no-op", callsBefore, updatesApi.startCalls.size)
        var autoCalledAfterErrorOnlyHardBlock = false
        val origSettingsResult = updatesApi.settingsResult
        updatesApi.settingsResult = { auto ->
            autoCalledAfterErrorOnlyHardBlock = true
            origSettingsResult(auto)
        }
        controller.setServerAutoUpdate(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse("Error-only HardBlock conflict must block setServerAutoUpdate until refreshed", autoCalledAfterErrorOnlyHardBlock)
        updatesApi.settingsResult = origSettingsResult

        // 5. 404 HubUpdatesUnsupported clears stale update status gracefully.
        updatesApi.statusResult = { throw HubUpdatesUnsupported() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updatesSupported)
        assertNull(controller.state.value.serverSettings.updateStatus)

        // 6. Hub teardown cancels in-flight update refresh and fences late responses!
        val delayedStatus = CompletableDeferred<HubUpdateStatus>()
        updatesApi.statusResult = { delayedStatus.await() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        controller.teardownActiveHubForTest()
        delayedStatus.complete(SpatialServerSettingsModel.demoUpdateStatus())
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updatesLoaded)
        assertNull(controller.state.value.serverSettings.updateStatus)
    }

    @Test
    fun pairedDevicesAndNotificationsEnforceCurrentDeviceProtectionQuietHoursAnd404503Degradation() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        val deviceApi = FakeDeviceSettings()
        var currentPaired = SpatialServerSettingsModel.demoPairedDevices()
        deviceApi.devicesResult = { currentPaired }
        deviceApi.revokeHandler = { id ->
            val target = currentPaired.devices.first { it.id == id }
            currentPaired = currentPaired.copy(
                devices = currentPaired.devices.filterNot { it.id == id },
                revoked = currentPaired.revoked + target.copy(revokedAt = "2026-12-18T11:00:00Z"),
                onlineIds = currentPaired.onlineIds - id,
            )
        }

        controller.installLiveTransportsForTest(
            hubScope = HubScope(hubId = "hub-dev-w19", pairingGeneration = "1"),
            transport = NoopMessageTransport,
            composer = null,
        )
        controller.deviceSettingsOverrideForTest = deviceApi
        val gen = controller.currentLifecycleGenForTest()

        // 1. Paired devices load & current-device revocation protection.
        controller.refreshPairedDevices(expectedHubGen = gen)
        advanceUntilIdle()
        val loaded = controller.state.value.serverSettings.pairedDevices!!
        assertEquals(3, loaded.devices.size)

        val currentId = loaded.currentId!!
        controller.requestRevokePairedDevice(currentId, expectedHubGen = gen)
        assertNull("Current headset must NEVER enter revoke confirmation", controller.state.value.serverSettings.pendingRevokeDeviceId)
        controller.confirmRevokePairedDevice(currentId, expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue("Current headset must NEVER be revoked", deviceApi.revokedIds.isEmpty())

        // Revoking a non-current device succeeds and refreshes authoritative list.
        val otherId = SpatialServerSettingsModel.DEMO_IPHONE_DEVICE_ID
        controller.requestRevokePairedDevice(otherId, expectedHubGen = gen)
        assertEquals(otherId, controller.state.value.serverSettings.pendingRevokeDeviceId)
        controller.confirmRevokePairedDevice(otherId, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(listOf(otherId), deviceApi.revokedIds)
        assertNull(controller.state.value.serverSettings.pendingRevokeDeviceId)
        assertEquals(2, controller.state.value.serverSettings.pairedDevices?.devices?.size)
        assertEquals(1, controller.state.value.serverSettings.pairedDevices?.revoked?.size)

        // 404/503 DeviceCredentialsUnavailable distinguishes 503 temporary no-DB from 404 unsupported.
        deviceApi.devicesResult = { throw DeviceCredentialsUnavailable(CoreText.of(CoreText.Key.DeviceCredentialsNoDatabase)) }
        controller.refreshPairedDevices(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue("503 no-DB keeps devicesSupported=true so card stays recoverable", controller.state.value.serverSettings.devicesSupported)
        assertTrue(controller.state.value.serverSettings.devicesTemporarilyUnavailable)
        assertNull(controller.state.value.serverSettings.pairedDevices)

        deviceApi.devicesResult = { throw DeviceCredentialsUnavailable(CoreText.of(CoreText.Key.DeviceCredentialsUnsupported)) }
        controller.refreshPairedDevices(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.devicesSupported)
        assertFalse(controller.state.value.serverSettings.devicesTemporarilyUnavailable)
        assertNull(controller.state.value.serverSettings.pairedDevices)

        // 2. Notifications: lowDistraction() returning null hides toggle; returning boolean enables toggle.
        deviceApi.lowDistResult = { null }
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.lowDistractionSupported)
        controller.setLowDistractionMode(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue("Unsupported low-distraction must not call API", deviceApi.savedLowDist.isEmpty())

        deviceApi.lowDistResult = { false }
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.lowDistractionSupported)
        controller.setLowDistractionMode(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.lowDistractionEnabled)
        assertEquals(listOf(true), deviceApi.savedLowDist)

        // 3. Quiet hours validation rejects invalid/empty windows before API call and normalizes valid HH:MM.
        assertEquals(
            QuietHoursValidation.InvalidTimeFormat,
            controller.saveQuietHours(enabled = true, start = "99:00", end = "07:00", expectedHubGen = gen),
        )
        assertEquals(
            QuietHoursValidation.EmptyWindow,
            controller.saveQuietHours(enabled = true, start = "22:00", end = "22:00", expectedHubGen = gen),
        )
        assertTrue(deviceApi.savedQuiet.isEmpty())

        val validResult = controller.saveQuietHours(enabled = true, start = "22:5", end = "7:30", expectedHubGen = gen)
        assertEquals(QuietHoursValidation.Valid("22:05", "07:30"), validResult)
        advanceUntilIdle()
        assertEquals("22:05", controller.state.value.serverSettings.devicePrefs?.quiet?.start)
        assertEquals("07:30", controller.state.value.serverSettings.devicePrefs?.quiet?.end)

        // Updating input/done prefs preserves quiet hours.
        controller.updateServerNotificationPrefs(input = false, done = DoneNotification.Always, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(false, controller.state.value.serverSettings.devicePrefs?.input)
        assertEquals(DoneNotification.Always, controller.state.value.serverSettings.devicePrefs?.done)
        assertEquals("22:05", controller.state.value.serverSettings.devicePrefs?.quiet?.start)
    }

    @Test
    fun demoModeProvidesCompleteOfflineParityForAllThreeServerSettingsCards() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        controller.seedTestStateForTest(
            SpatialUiState(
                workspaceMode = WorkspaceMode.Demo,
                serverSettings = SpatialServerSettingsState(hubGeneration = controller.currentLifecycleGenForTest()),
            ),
        )
        val gen = controller.currentLifecycleGenForTest()

        controller.refreshServerUpdates(expectedHubGen = gen)
        assertEquals("1.14.0", controller.state.value.serverSettings.updateStatus?.version)
        controller.setServerAutoUpdate(true, expectedHubGen = gen)
        assertTrue(controller.state.value.serverSettings.updateStatus?.auto == true)
        controller.startServerUpdate(now = false, expectedHubGen = gen)
        assertEquals("1.14.2", controller.state.value.serverSettings.updateStatus?.version)

        controller.refreshPairedDevices(expectedHubGen = gen)
        val currentId = controller.state.value.serverSettings.pairedDevices!!.currentId!!
        controller.confirmRevokePairedDevice(currentId, expectedHubGen = gen)
        assertEquals(3, controller.state.value.serverSettings.pairedDevices?.devices?.size)
        // Confirm without prior requestRevokePairedDevice must be a no-op (Round 1 #7).
        controller.confirmRevokePairedDevice(SpatialServerSettingsModel.DEMO_IPHONE_DEVICE_ID, expectedHubGen = gen)
        assertEquals(3, controller.state.value.serverSettings.pairedDevices?.devices?.size)
        controller.requestRevokePairedDevice(SpatialServerSettingsModel.DEMO_IPHONE_DEVICE_ID, expectedHubGen = gen)
        controller.confirmRevokePairedDevice(SpatialServerSettingsModel.DEMO_IPHONE_DEVICE_ID, expectedHubGen = gen)
        assertEquals(2, controller.state.value.serverSettings.pairedDevices?.devices?.size)

        controller.refreshServerNotifications(expectedHubGen = gen)
        assertTrue(controller.state.value.serverSettings.lowDistractionSupported)
        controller.setLowDistractionMode(true, expectedHubGen = gen)
        assertTrue(controller.state.value.serverSettings.lowDistractionEnabled)
        assertEquals(
            QuietHoursValidation.Valid("22:00", "08:00"),
            controller.saveQuietHours(enabled = true, start = "22:00", end = "08:00", expectedHubGen = gen),
        )
        assertEquals("22:00", controller.state.value.serverSettings.devicePrefs?.quiet?.start)
    }

    @Test
    fun round1AuditHardeningCoversHardBlockClearanceConcurrentRevokeErrorsPendingMatchAndTransientPrefs() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        val updatesApi = FakeHubUpdates()
        val deviceApi = FakeDeviceSettings()
        val initialPaired = SpatialServerSettingsModel.demoPairedDevices()
        var currentPaired = initialPaired
        deviceApi.devicesResult = { currentPaired }

        controller.installLiveTransportsForTest(
            hubScope = HubScope(hubId = "hub-r1-w19", pairingGeneration = "1"),
            transport = NoopMessageTransport,
            composer = null,
        )
        controller.hubUpdatesOverrideForTest = updatesApi
        controller.deviceSettingsOverrideForTest = deviceApi
        val gen = controller.currentLifecycleGenForTest()

        // Finding #1: 409 arms compat confirm, then setAutoUpdate returns HardBlock -> pending confirm cleared & cannot replay!
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val compatStatus = SpatialServerSettingsModel.demoUpdateStatus().copy(
            upgrade = HubUpgradeStatus(risk = HubUpgradeRisk.ClientCompatWarning),
            confirmClientCompat = "tok-warn-99",
        )
        updatesApi.startResult = { _, _ -> throw HubUpdateConflictException(compatStatus) }
        controller.startServerUpdate(now = true, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("tok-warn-99", controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat)

        val hardBlockedAfterAuto = SpatialServerSettingsModel.demoUpdateStatus().copy(
            auto = true,
            upgrade = HubUpgradeStatus(risk = HubUpgradeRisk.HardBlock),
        )
        updatesApi.settingsResult = { _ -> hardBlockedAfterAuto }
        controller.setServerAutoUpdate(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertNull("Auto-update status update must clear stale pending compat confirm", controller.state.value.serverSettings.pendingCompatConfirmStatus)
        assertTrue(controller.state.value.serverSettings.updatesHardBlocked)
        val callsBefore = updatesApi.startCalls.size
        controller.confirmClientCompatUpdate(expectedConfirmToken = "tok-warn-99", expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("Confirm must never replay after hard-block status", callsBefore, updatesApi.startCalls.size)

        // Finding #6 & #7: Matching pendingRevokeDeviceId required + concurrent revoke failure on A preserved when B succeeds!
        controller.refreshPairedDevices(expectedHubGen = gen)
        advanceUntilIdle()
        val devA = SpatialServerSettingsModel.DEMO_MAC_DEVICE_ID
        val devB = SpatialServerSettingsModel.DEMO_IPHONE_DEVICE_ID
        // Without requestRevokePairedDevice, confirmRevokePairedDevice is strictly rejected.
        controller.confirmRevokePairedDevice(devA, expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(deviceApi.revokedIds.isEmpty())

        val deferA = CompletableDeferred<Unit>()
        val deferB = CompletableDeferred<Unit>()
        deviceApi.revokeHandler = { id ->
            if (id == devA) {
                deferA.await()
                throw IllegalStateException("network failure")
            } else {
                deferB.await()
                currentPaired = currentPaired.copy(devices = currentPaired.devices.filterNot { it.id == id })
            }
        }
        controller.requestRevokePairedDevice(devA, expectedHubGen = gen)
        controller.confirmRevokePairedDevice(devA, expectedHubGen = gen)
        controller.requestRevokePairedDevice(devB, expectedHubGen = gen)
        controller.confirmRevokePairedDevice(devB, expectedHubGen = gen)
        runCurrent()
        deferA.complete(Unit)
        runCurrent()
        assertNotNull("Device A failure must be recorded under deviceRevokeErrors", controller.state.value.serverSettings.deviceRevokeErrors[devA])
        deferB.complete(Unit)
        advanceUntilIdle()
        assertNotNull(
            "Device B success + auto-refresh must NOT erase unresolved failure for Device A",
            controller.state.value.serverSettings.deviceRevokeErrors[devA],
        )

        // Finding #5: Transient preferences() failure keeps devicePrefsAvailable=true so Retry stays available!
        deviceApi.prefsResult = { throw java.net.SocketTimeoutException("timeout") }
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue("Transient preferences timeout must keep devicePrefsAvailable=true", controller.state.value.serverSettings.devicePrefsAvailable)
        assertNull(controller.state.value.serverSettings.devicePrefs)
        assertNotNull(controller.state.value.serverSettings.notificationsError)
        // Retrying once transient timeout clears recovers preferences cleanly!
        deviceApi.prefsResult = { SpatialServerSettingsModel.demoNotificationPrefs() }
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertNotNull(controller.state.value.serverSettings.devicePrefs)
        assertNull(controller.state.value.serverSettings.notificationsError)

        // Round 2 #1 & Round 10 #2: Server updates operations serialize cleanly so refresh never cancels an in-flight cancel!
        val workingStatus = SpatialServerSettingsModel.demoUpdateStatus().copy(state = "downloading", canCancel = true)
        updatesApi.statusResult = { workingStatus }
        updatesApi.historyResult = { SpatialServerSettingsModel.demoUpdateHistory() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val pendingCancel = CompletableDeferred<HubUpdateStatus>()
        updatesApi.cancelResult = { pendingCancel.await() }
        controller.cancelServerUpdate(expectedHubGen = gen)
        runCurrent()
        assertTrue(controller.state.value.serverSettings.updatesBusy)
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        assertTrue("Refresh must NOT cancel an in-flight cancelServerUpdate mutation", controller.state.value.serverSettings.updatesBusy)
        pendingCancel.complete(workingStatus.copy(state = "idle", canCancel = false))
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updatesLoading)
        assertFalse(controller.state.value.serverSettings.updatesBusy)

        // Round 2 #7: Transient history() failure marks updateHistoryStale=true; Check now recovers history!
        updatesApi.historyResult = { throw java.net.SocketTimeoutException("history timeout") }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updateHistoryStale)
        updatesApi.historyResult = { SpatialServerSettingsModel.demoUpdateHistory() }
        controller.checkServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updateHistoryStale)
        assertEquals(1, controller.state.value.serverSettings.updateHistory.size)

        // Round 2 #4: Manual refresh completing after a concurrent revoke failure preserves that device's revoke error!
        val manualRefreshDefer = CompletableDeferred<PairedDevices>()
        deviceApi.devicesResult = { manualRefreshDefer.await() }
        controller.refreshPairedDevices(expectedHubGen = gen)
        runCurrent()
        // While manual refresh is in-flight, devA fails to revoke!
        deviceApi.revokeHandler = { throw IllegalStateException("revoke failed mid-refresh") }
        controller.requestRevokePairedDevice(devA, expectedHubGen = gen)
        controller.confirmRevokePairedDevice(devA, expectedHubGen = gen)
        runCurrent()
        assertNotNull(controller.state.value.serverSettings.deviceRevokeErrors[devA])
        manualRefreshDefer.complete(currentPaired)
        advanceUntilIdle()
        assertNotNull(
            "Manual refresh completing after concurrent revoke failure must NOT wipe devA's revoke error",
            controller.state.value.serverSettings.deviceRevokeErrors[devA],
        )

        // Round 3 #2: lowDistractionFetchFailed survives an unrelated saveQuietHours success so Retry stays available!
        deviceApi.prefsResult = { SpatialServerSettingsModel.demoNotificationPrefs() }
        deviceApi.lowDistResult = { throw java.net.SocketTimeoutException("low-distraction timeout") }
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.lowDistractionFetchFailed)
        controller.saveQuietHours(enabled = true, start = "22:00", end = "07:00", expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "Saving quiet hours must NOT clear lowDistractionFetchFailed while low-distraction fetch remains unresolved",
            controller.state.value.serverSettings.lowDistractionFetchFailed,
        )
        deviceApi.lowDistResult = { true }
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.lowDistractionFetchFailed)
        assertTrue(controller.state.value.serverSettings.lowDistractionEnabled)

        // Round 3 #5 & Round 16: 409 conflict sanitizes raw whyNot on clean ClientCompatWarning,
        // and rejects arming confirmation (marking updatesStatusStale=true) when raw error is nonblank!
        val rawConflict = SpatialServerSettingsModel.demoUpdateStatus().copy(
            upgrade = HubUpgradeStatus(risk = HubUpgradeRisk.ClientCompatWarning),
            confirmClientCompat = "tok-clean-1",
            error = null,
            whyNot = "raw hub blocker",
        )
        updatesApi.statusResult = { SpatialServerSettingsModel.demoUpdateStatus() }
        updatesApi.startResult = { _, _ -> throw HubUpdateConflictException(rawConflict) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        controller.startServerUpdate(now = false, expectedHubGen = gen)
        advanceUntilIdle()
        assertNull(controller.state.value.serverSettings.updateStatus?.error)
        assertNull(controller.state.value.serverSettings.updateStatus?.whyNot)
        assertNull(controller.state.value.serverSettings.pendingCompatConfirmStatus?.error)
        assertNull(controller.state.value.serverSettings.pendingCompatConfirmStatus?.whyNot)

        val errorCompatConflict = SpatialServerSettingsModel.demoUpdateStatus().copy(
            upgrade = HubUpgradeStatus(risk = HubUpgradeRisk.ClientCompatWarning),
            confirmClientCompat = "tok-error-conflict",
            error = "raw hub server detail",
        )
        updatesApi.statusResult = { SpatialServerSettingsModel.demoUpdateStatus() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        updatesApi.startResult = { _, _ -> throw HubUpdateConflictException(errorCompatConflict) }
        controller.startServerUpdate(now = false, expectedHubGen = gen)
        advanceUntilIdle()
        assertNull("Error-bearing 409 compat conflict must NOT arm pendingCompatConfirmStatus", controller.state.value.serverSettings.pendingCompatConfirmStatus)
        assertTrue("Error-bearing 409 compat conflict must mark updatesStatusStale=true", controller.state.value.serverSettings.updatesStatusStale)
        val callsBeforeErrCompat = updatesApi.startCalls.size
        controller.confirmClientCompatUpdate(expectedConfirmToken = "tok-error-conflict", expectedHubGen = gen)
        var autoCalledAfterErrCompat = false
        val origAutoHandler = updatesApi.settingsResult
        updatesApi.settingsResult = { auto ->
            autoCalledAfterErrCompat = true
            origAutoHandler(auto)
        }
        controller.setServerAutoUpdate(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("Error-bearing compat conflict must block confirmClientCompatUpdate", callsBeforeErrCompat, updatesApi.startCalls.size)
        assertFalse("Error-bearing compat conflict must block setServerAutoUpdate until refreshed", autoCalledAfterErrCompat)
        updatesApi.settingsResult = origAutoHandler
        // Refresh back to clean status for subsequent checks in this test.
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()

        // Round 4 #3: Generic 409 conflict without compat token stores canonical "hub_err_server" (never raw CoreText).
        val genericConflict = SpatialServerSettingsModel.demoUpdateStatus().copy(
            upgrade = null,
            confirmClientCompat = null,
            error = "raw server jargon",
        )
        updatesApi.startResult = { _, _ -> throw HubUpdateConflictException(genericConflict) }
        controller.startServerUpdate(now = false, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("hub_err_server", controller.state.value.serverSettings.updatesError)

        // Round 4 #1: Standalone API CancellationException while owning coroutine is active clears busy flag cleanly!
        updatesApi.statusResult = { SpatialServerSettingsModel.demoUpdateStatus() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        var cancelApiInvoked = false
        updatesApi.settingsResult = {
            cancelApiInvoked = true
            throw kotlinx.coroutines.CancellationException("downstream cancelled")
        }
        controller.setServerAutoUpdate(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue("CancellationException regression must actually invoke api.settings()", cancelApiInvoked)
        assertFalse("Standalone API CancellationException must NOT strand updatesBusy=true", controller.state.value.serverSettings.updatesBusy)

        // Round 4 #4: devicePrefsFetchFailed survives an unrelated setLowDistractionMode success!
        deviceApi.prefsResult = { throw java.net.SocketTimeoutException("prefs timeout") }
        deviceApi.lowDistResult = { false }
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.devicePrefsFetchFailed)
        controller.setLowDistractionMode(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "Toggling low-distraction must NOT clear devicePrefsFetchFailed while prefs refresh remains unresolved",
            controller.state.value.serverSettings.devicePrefsFetchFailed,
        )

        // Round 5 #2: Saving quiet hours while devicePrefsFetchFailed=true preserves devicePrefsFetchFailed until authoritative prefs refresh!
        controller.saveQuietHours(enabled = true, start = "22:30", end = "07:00", expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "Saving quiet hours returns only QuietHours and must NOT clear devicePrefsFetchFailed",
            controller.state.value.serverSettings.devicePrefsFetchFailed,
        )

        // Round 6 #2: updateNotificationPrefs is blocked while devicePrefsFetchFailed=true so stale cached prefs cannot overwrite server!
        val beforeBlockedPrefs = controller.state.value.serverSettings.devicePrefs
        var savePrefsCallsWhileFailed = 0
        val origSavePrefs = deviceApi.savePrefsHandler
        deviceApi.savePrefsHandler = { prefs ->
            savePrefsCallsWhileFailed += 1
            origSavePrefs(prefs)
        }
        controller.updateServerNotificationPrefs(input = false, done = DoneNotification.Always, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(0, savePrefsCallsWhileFailed)
        assertEquals(beforeBlockedPrefs, controller.state.value.serverSettings.devicePrefs)
        deviceApi.savePrefsHandler = origSavePrefs

        // Round 6 #3 & #5: Authoritative prefs refresh bumps notificationsRefreshVersion (reconciling any failed quiet-hours draft)!
        val versionBeforeRefresh = controller.state.value.serverSettings.notificationsRefreshVersion
        deviceApi.prefsResult = {
            SpatialServerSettingsModel.demoNotificationPrefs().copy(input = false, done = DoneNotification.Off)
        }
        deviceApi.lowDistResult = { false }
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.devicePrefsFetchFailed)
        assertFalse(controller.state.value.serverSettings.lowDistractionEnabled)
        assertEquals(DoneNotification.Off, controller.state.value.serverSettings.devicePrefs?.done)
        assertTrue(
            "Successful prefs refresh must increment notificationsRefreshVersion to reconcile failed drafts",
            controller.state.value.serverSettings.notificationsRefreshVersion > versionBeforeRefresh,
        )

        // Round 6 #4: Current-device revocation protection holds via localDeviceId even when server omits currentId!
        val missingCurrentIdPaired = PairedDevices(
            currentId = "",
            devices = listOf(
                PairedDevice(id = "dev-local-headset", name = "PICO Space Pro", kind = "headset", role = "full"),
                PairedDevice(id = "dev-other", name = "Mac", kind = "desktop", role = "full"),
            ),
            onlineIds = setOf("dev-local-headset"),
        )
        assertTrue(
            "Known localDeviceId must be protected as current device even when server currentId is blank",
            SpatialServerSettingsModel.isCurrentDevice(missingCurrentIdPaired, "dev-local-headset", localDeviceId = "dev-local-headset"),
        )
        assertFalse(
            "Known localDeviceId must NEVER be revocable when server currentId is blank",
            SpatialServerSettingsModel.canRevokeDevice(missingCurrentIdPaired, missingCurrentIdPaired.devices[0], localDeviceId = "dev-local-headset"),
        )
        assertTrue(
            SpatialServerSettingsModel.canRevokeDevice(missingCurrentIdPaired, missingCurrentIdPaired.devices[1], localDeviceId = "dev-local-headset"),
        )

        // Round 6 #5: Unsupported server updates recover cleanly within the same hub generation when retried!
        updatesApi.statusResult = { throw HubUpdatesUnsupported() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updatesSupported)
        updatesApi.statusResult = { SpatialServerSettingsModel.demoUpdateStatus() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue("Retry must recover server updates support within the same hub generation", controller.state.value.serverSettings.updatesSupported)
        assertNotNull(controller.state.value.serverSettings.updateStatus)

        // Round 7 #1: Ambiguous timeout on updateNotificationPrefs marks devicePrefsFetchFailed=true to block stale overwrites!
        deviceApi.savePrefsHandler = { throw java.net.SocketTimeoutException("ambiguous write timeout") }
        controller.updateServerNotificationPrefs(input = true, done = null, expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "Ambiguous savePreferences timeout must set devicePrefsFetchFailed=true until reconciled",
            controller.state.value.serverSettings.devicePrefsFetchFailed,
        )
        deviceApi.savePrefsHandler = { it }
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.devicePrefsFetchFailed)

        // Round 7 #2: Failed quiet-hours save sets quietHoursSaveFailed=true, surviving an unrelated low-distraction toggle!
        deviceApi.saveQuietHandler = { throw java.net.SocketTimeoutException("quiet save timeout") }
        controller.saveQuietHours(enabled = true, start = "23:15", end = "06:45", expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.quietHoursSaveFailed)
        controller.setLowDistractionMode(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "Unrelated setLowDistraction success must NOT hide quietHoursSaveFailed",
            controller.state.value.serverSettings.quietHoursSaveFailed,
        )
        deviceApi.saveQuietHandler = { it }
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.quietHoursSaveFailed)

        // Round 8 #1: Unrelated updateNotificationPrefs success must NOT clear quietHoursSaveFailed!
        deviceApi.saveQuietHandler = { throw java.net.SocketTimeoutException("quiet fail") }
        controller.saveQuietHours(enabled = true, start = "23:10", end = "06:30", expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.quietHoursSaveFailed)
        controller.updateServerNotificationPrefs(input = false, done = null, expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "Unrelated notification pref save must NOT clear quietHoursSaveFailed",
            controller.state.value.serverSettings.quietHoursSaveFailed,
        )
        deviceApi.saveQuietHandler = { it }
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.quietHoursSaveFailed)

        // Round 8 #2: Coordinator serializes notification writes (cannot cancel an in-flight savePreferences)!
        val inFlightSave = CompletableDeferred<DeviceNotificationPreferences>()
        deviceApi.savePrefsHandler = { inFlightSave.await() }
        controller.updateServerNotificationPrefs(input = true, done = null, expectedHubGen = gen)
        runCurrent()
        assertTrue(controller.state.value.serverSettings.notificationsBusy)
        var secondLowDistCalled = false
        val origLowDistSave = deviceApi.saveLowDistHandler
        deviceApi.saveLowDistHandler = { secondLowDistCalled = true; it }
        controller.setLowDistractionMode(false, expectedHubGen = gen)
        runCurrent()
        assertFalse("Concurrent write must NOT supersede an in-flight notification mutation", secondLowDistCalled)
        inFlightSave.complete(SpatialServerSettingsModel.demoNotificationPrefs())
        advanceUntilIdle()
        deviceApi.savePrefsHandler = { it }
        deviceApi.saveLowDistHandler = origLowDistSave

        // Round 8 #3: Ambiguous setLowDistraction failure sets lowDistractionFetchFailed=true across unrelated saves!
        deviceApi.saveLowDistHandler = { throw java.net.SocketTimeoutException("low-distraction timeout") }
        controller.setLowDistractionMode(false, expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.lowDistractionFetchFailed)
        controller.saveQuietHours(enabled = true, start = "22:00", end = "07:00", expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.lowDistractionFetchFailed)
        deviceApi.saveLowDistHandler = { it }
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.lowDistractionFetchFailed)

        // Round 8 #4: When BOTH status & history fail, updateHistoryStale MUST become true!
        updatesApi.statusResult = { throw java.net.SocketTimeoutException("status down") }
        updatesApi.historyResult = { throw java.net.SocketTimeoutException("history down") }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue("Failed history alongside failed status must mark updateHistoryStale=true", controller.state.value.serverSettings.updateHistoryStale)

        // Round 8 #5: When BOTH server currentId AND localDeviceId are absent, revocation fails CLOSED!
        assertFalse(
            "Revocation must fail closed when neither server currentId nor localDeviceId is resolved",
            SpatialServerSettingsModel.canRevokeDevice(missingCurrentIdPaired, missingCurrentIdPaired.devices[1], localDeviceId = null),
        )

        // Round 9 #1: HubFailure(status=409, delivered="unknown") is classified as an ambiguous write!
        val unknownDelivery409 = persona.core.hub.HubFailure(
            kind = persona.core.hub.HubError.Server,
            message = "conflict uncertain",
            status = 409,
            delivered = "unknown",
        )
        assertTrue(SpatialServerSettingsModel.isAmbiguousWriteError(unknownDelivery409))
        deviceApi.saveLowDistHandler = { throw unknownDelivery409 }
        controller.setLowDistractionMode(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "409 with delivered=unknown must mark lowDistractionFetchFailed=true",
            controller.state.value.serverSettings.lowDistractionFetchFailed,
        )
        deviceApi.saveLowDistHandler = { it }
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()

        // Visual QA collision-proof shortDeviceId: distinct demo suffixes & automatic fallback on suffix collisions!
        val demoDevices = SpatialServerSettingsModel.demoPairedDevices().devices
        val demoIds = demoDevices.map { it.id }
        val demoShorts = demoIds.map { SpatialServerSettingsModel.shortDeviceId(it, demoIds) }
        assertEquals("All demo paired devices must render distinct short IDs", demoShorts.size, demoShorts.distinct().size)
        val collidingIds = listOf("dev_alpha_o_demo", "dev_beta_o_demo")
        assertEquals("#dev_alpha_o_demo", SpatialServerSettingsModel.shortDeviceId(collidingIds[0], collidingIds))
        assertEquals("#dev_beta_o_demo", SpatialServerSettingsModel.shortDeviceId(collidingIds[1], collidingIds))

        // Round 10 #1: quietHoursError is tracked independently of notificationsError (never conflates Retry with Save quiet hours)
        // and survives unrelated low-distraction or preference mutations!
        deviceApi.saveQuietHandler = { throw java.net.SocketTimeoutException("quiet save timeout") }
        controller.saveQuietHours(enabled = true, start = "23:15", end = "06:45", expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.quietHoursSaveFailed)
        assertNotNull(controller.state.value.serverSettings.quietHoursError)
        assertNull(controller.state.value.serverSettings.notificationsError)
        controller.setLowDistractionMode(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertNotNull(
            "Unrelated low-distraction toggle must NOT erase unresolved quietHoursError",
            controller.state.value.serverSettings.quietHoursError,
        )
        deviceApi.saveQuietHandler = { it }
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.quietHoursSaveFailed)
        assertNull(controller.state.value.serverSettings.quietHoursError)

        // Round 10 #2: Cached update mutations are blocked while updatesLoading=true, while Paired Devices & Notifications remain independent!
        updatesApi.statusResult = { SpatialServerSettingsModel.demoUpdateStatus() }
        updatesApi.historyResult = { SpatialServerSettingsModel.demoUpdateHistory() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(
            "Precondition: updatesStatusStale must be false so only updatesLoading blocks the mutation",
            controller.state.value.serverSettings.updatesStatusStale,
        )
        val pendingRefresh = CompletableDeferred<HubUpdateStatus>()
        updatesApi.statusResult = { pendingRefresh.await() }
        updatesApi.historyResult = { SpatialServerSettingsModel.demoUpdateHistory() }
        var autoUpdateCalledWhileLoading = false
        updatesApi.settingsResult = { auto ->
            autoUpdateCalledWhileLoading = true
            SpatialServerSettingsModel.demoUpdateStatus().copy(auto = auto == true)
        }
        var pairedLoadedWhileUpdatesLoading = false
        deviceApi.devicesResult = {
            pairedLoadedWhileUpdatesLoading = true
            currentPaired
        }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        assertTrue(controller.state.value.serverSettings.updatesLoading)
        controller.setServerAutoUpdate(true, expectedHubGen = gen)
        controller.refreshPairedDevices(expectedHubGen = gen)
        runCurrent()
        assertFalse("Mutation must NOT cancel an in-flight updates refresh", autoUpdateCalledWhileLoading)
        assertTrue("Paired Devices refresh must stay independent of updatesLoading", pairedLoadedWhileUpdatesLoading)
        pendingRefresh.complete(SpatialServerSettingsModel.demoUpdateStatus())
        advanceUntilIdle()

        // Round 10 #3: Reopen/automatic refreshPairedDevices preserves unresolved deviceRevokeErrors for still-active devices!
        deviceApi.devicesResult = { currentPaired }
        controller.refreshPairedDevices(expectedHubGen = gen)
        advanceUntilIdle()
        deviceApi.revokeHandler = { throw IllegalStateException("still failing") }
        controller.requestRevokePairedDevice(devA, expectedHubGen = gen)
        controller.confirmRevokePairedDevice(devA, expectedHubGen = gen)
        advanceUntilIdle()
        assertNotNull(controller.state.value.serverSettings.deviceRevokeErrors[devA])
        controller.refreshPairedDevices(expectedHubGen = gen)
        advanceUntilIdle()
        assertNotNull(
            "Default reopen refresh must preserve unresolved revocation error while device remains active",
            controller.state.value.serverSettings.deviceRevokeErrors[devA],
        )

        // Round 11 P2 #4: Opening and dismissing revocation retry must NOT erase unresolved deviceRevokeErrors!
        controller.requestRevokePairedDevice(devA, expectedHubGen = gen)
        controller.dismissRevokePairedDevice(expectedHubGen = gen)
        assertNotNull(
            "Opening and dismissing revocation confirmation must NOT clear unresolved failure",
            controller.state.value.serverSettings.deviceRevokeErrors[devA],
        )

        // Round 11 P1: confirmClientCompatUpdate binds to exact expectedConfirmToken so stale callback cannot submit a replacement token!
        updatesApi.statusResult = { SpatialServerSettingsModel.demoUpdateStatus() }
        updatesApi.historyResult = { SpatialServerSettingsModel.demoUpdateHistory() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val compatWarnA = SpatialServerSettingsModel.demoUpdateStatus().copy(
            upgrade = HubUpgradeStatus(risk = HubUpgradeRisk.ClientCompatWarning),
            confirmClientCompat = "tok-warn-A",
        )
        val compatWarnB = SpatialServerSettingsModel.demoUpdateStatus().copy(
            upgrade = HubUpgradeStatus(risk = HubUpgradeRisk.ClientCompatWarning),
            confirmClientCompat = "tok-warn-B",
        )
        updatesApi.startResult = { _, _ -> throw HubUpdateConflictException(compatWarnA) }
        controller.startServerUpdate(now = false, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("tok-warn-A", controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat)
        updatesApi.statusResult = { compatWarnA }
        updatesApi.startResult = { _, _ -> throw HubUpdateConflictException(compatWarnB) }
        controller.startServerUpdate(now = false, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("tok-warn-B", controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat)
        val startCallsBeforeStaleConfirm = updatesApi.startCalls.size
        controller.confirmClientCompatUpdate(expectedConfirmToken = "tok-warn-A", expectedHubGen = gen)
        controller.confirmClientCompatUpdate(expectedConfirmToken = "   ", expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(
            "Stale or blank confirmation token callback must NEVER submit replacement warning token",
            startCallsBeforeStaleConfirm,
            updatesApi.startCalls.size,
        )
        updatesApi.statusResult = { compatWarnB }
        updatesApi.startResult = { _, _ -> SpatialServerSettingsModel.demoUpdateStatus().copy(state = "downloading") }
        controller.confirmClientCompatUpdate(expectedConfirmToken = "tok-warn-B", expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(startCallsBeforeStaleConfirm + 1, updatesApi.startCalls.size)

        // Round 11 P2 #1: Failed status refresh marks updatesStatusStale=true and blocks cached update mutations until refreshed!
        updatesApi.statusResult = { SpatialServerSettingsModel.demoUpdateStatus() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updatesStatusStale)
        updatesApi.statusResult = { throw java.net.SocketTimeoutException("status timeout") }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updatesStatusStale)
        val startCallsWhileStale = updatesApi.startCalls.size
        controller.startServerUpdate(now = false, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("Stale status refresh must block startServerUpdate until refreshed", startCallsWhileStale, updatesApi.startCalls.size)

        // Round 11 P2 #2: Coordinator enforces canUpdate=true for setServerAutoUpdate and canConfirmClientCompat!
        val readOnlyStatus = SpatialServerSettingsModel.demoUpdateStatus().copy(canUpdate = false)
        updatesApi.statusResult = { readOnlyStatus }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        var autoCalledWhenReadOnly = false
        updatesApi.settingsResult = { auto ->
            autoCalledWhenReadOnly = true
            readOnlyStatus.copy(auto = auto == true)
        }
        controller.setServerAutoUpdate(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse("Coordinator must block setServerAutoUpdate when canUpdate=false", autoCalledWhenReadOnly)
        assertFalse(
            "canConfirmClientCompat must require canUpdate=true",
            SpatialServerSettingsModel.canConfirmClientCompat(
                readOnlyStatus.copy(
                    upgrade = HubUpgradeStatus(risk = HubUpgradeRisk.ClientCompatWarning),
                    confirmClientCompat = "tok-ro",
                ),
            ),
        )

        // Round 11 P2 #5: Definitive HTTP 400 preference-save error lives in devicePrefsError and survives unrelated low-distraction toggle!
        deviceApi.prefsResult = { SpatialServerSettingsModel.demoNotificationPrefs() }
        deviceApi.lowDistResult = { false }
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        val badRequest400 = persona.core.hub.HubFailure(
            kind = persona.core.hub.HubError.Server,
            message = "bad request",
            status = 400,
        )
        deviceApi.savePrefsHandler = { throw badRequest400 }
        controller.updateServerNotificationPrefs(input = false, done = null, expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.devicePrefsFetchFailed)
        assertNotNull(controller.state.value.serverSettings.devicePrefsError)
        deviceApi.saveLowDistHandler = { it }
        controller.setLowDistractionMode(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertNotNull(
            "Unrelated low-distraction success must NOT erase definitive devicePrefsError",
            controller.state.value.serverSettings.devicePrefsError,
        )
        deviceApi.savePrefsHandler = { it }
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertNull(controller.state.value.serverSettings.devicePrefsError)

        // Round 11 P2 #6: Demo release notes use localized sentinel key rather than hardcoded English!
        assertEquals(
            SpatialServerSettingsModel.DEMO_RELEASE_NOTES_SENTINEL,
            SpatialServerSettingsModel.demoUpdateStatus().latest?.notes,
        )

        // Round 12 P2 #1 & #2: Failed status payload and ambiguous update writes mark updatesStatusStale=true!
        val failedPayloadStatus = SpatialServerSettingsModel.demoUpdateStatus().copy(state = "failed", error = "checksum mismatch")
        assertFalse("Failed update payload must not be startable", SpatialServerSettingsModel.canStartUpdate(failedPayloadStatus))
        updatesApi.statusResult = { failedPayloadStatus }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue("Failed status payload must mark updatesStatusStale=true", controller.state.value.serverSettings.updatesStatusStale)

        updatesApi.statusResult = { SpatialServerSettingsModel.demoUpdateStatus() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updatesStatusStale)
        updatesApi.settingsResult = { throw java.net.SocketTimeoutException("ambiguous auto-update write") }
        controller.setServerAutoUpdate(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "Ambiguous auto-update timeout must mark updatesStatusStale=true until refreshed",
            controller.state.value.serverSettings.updatesStatusStale,
        )

        // Round 12 P2 #4: In-flight paired-devices refresh started before revoke completes cannot resurrect the revoked device!
        val staleRefreshDefer = CompletableDeferred<PairedDevices>()
        deviceApi.devicesResult = { staleRefreshDefer.await() }
        controller.refreshPairedDevices(expectedHubGen = gen)
        runCurrent()
        val devToRevoke = SpatialServerSettingsModel.DEMO_MAC_DEVICE_ID
        val snapshotWithDevToRevoke = currentPaired
        deviceApi.revokeHandler = { id ->
            currentPaired = currentPaired.copy(devices = currentPaired.devices.filterNot { it.id == id })
        }
        deviceApi.devicesResult = { currentPaired }
        controller.requestRevokePairedDevice(devToRevoke, expectedHubGen = gen)
        controller.confirmRevokePairedDevice(devToRevoke, expectedHubGen = gen)
        advanceUntilIdle()
        staleRefreshDefer.complete(snapshotWithDevToRevoke)
        advanceUntilIdle()
        assertTrue(
            "Stale pre-revoke paired-devices refresh must NEVER resurrect a successfully revoked device",
            controller.state.value.serverSettings.pairedDevices?.devices.orEmpty().none { it.id == devToRevoke },
        )

        // Round 12 P2 #5: Recovering a failed low-distraction fetch via successful toggle clears stale notificationsError!
        deviceApi.prefsResult = { SpatialServerSettingsModel.demoNotificationPrefs() }
        deviceApi.lowDistResult = { throw java.net.SocketTimeoutException("low-distraction fetch down") }
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.lowDistractionFetchFailed)
        assertNotNull(controller.state.value.serverSettings.notificationsError)
        deviceApi.saveLowDistHandler = { it }
        controller.setLowDistractionMode(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.lowDistractionFetchFailed)
        assertNull(
            "Successful low-distraction save must clear stale fetch notificationsError when prefs are healthy",
            controller.state.value.serverSettings.notificationsError,
        )

        // Round 13 P2 #1: 409 ClientCompatWarning with state="failed" must NOT arm pendingCompatConfirmStatus and marks updatesStatusStale=true!
        updatesApi.statusResult = { SpatialServerSettingsModel.demoUpdateStatus() }
        updatesApi.historyResult = { SpatialServerSettingsModel.demoUpdateHistory() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val failedCompatConflict = SpatialServerSettingsModel.demoUpdateStatus().copy(
            state = "failed",
            upgrade = HubUpgradeStatus(risk = HubUpgradeRisk.ClientCompatWarning),
            confirmClientCompat = "tok-failed-conflict",
        )
        assertFalse(SpatialServerSettingsModel.canConfirmClientCompat(failedCompatConflict))
        updatesApi.startResult = { _, _ -> throw HubUpdateConflictException(failedCompatConflict) }
        controller.startServerUpdate(now = false, expectedHubGen = gen)
        advanceUntilIdle()
        assertNull("409 conflict with state=failed must NOT arm compat confirmation", controller.state.value.serverSettings.pendingCompatConfirmStatus)
        assertTrue("409 conflict with state=failed must mark updatesStatusStale=true", controller.state.value.serverSettings.updatesStatusStale)

        // Round 14 P2 #1 & #2: HardBlock+failed marks updatesStatusStale=true (blocking auto-update), and working compat warning cannot arm duplicate start!
        val workingCompatConflict = SpatialServerSettingsModel.demoUpdateStatus().copy(
            state = "downloading",
            upgrade = HubUpgradeStatus(risk = HubUpgradeRisk.ClientCompatWarning),
            confirmClientCompat = "tok-working-conflict",
        )
        assertFalse(
            "canConfirmClientCompat must reject status.working=true to prevent duplicate update starts",
            SpatialServerSettingsModel.canConfirmClientCompat(workingCompatConflict),
        )
        updatesApi.statusResult = { SpatialServerSettingsModel.demoUpdateStatus() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val failedHardBlockConflict = SpatialServerSettingsModel.demoUpdateStatus().copy(
            state = "failed",
            canUpdate = true,
            upgrade = HubUpgradeStatus(risk = HubUpgradeRisk.HardBlock),
        )
        updatesApi.startResult = { _, _ -> throw HubUpdateConflictException(failedHardBlockConflict) }
        controller.startServerUpdate(now = false, expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updatesHardBlocked)
        assertTrue("HardBlock with state=failed must mark updatesStatusStale=true", controller.state.value.serverSettings.updatesStatusStale)
        var autoCalledAfterFailedHardBlock = false
        updatesApi.settingsResult = { auto ->
            autoCalledAfterFailedHardBlock = true
            SpatialServerSettingsModel.demoUpdateStatus().copy(auto = auto == true)
        }
        controller.setServerAutoUpdate(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse("Failed HardBlock conflict must block setServerAutoUpdate until refreshed", autoCalledAfterFailedHardBlock)

        // Round 13 P2 #2 & #3: Source-scoped fetch errors clear cleanly on low-distraction recovery even after an ambiguous pref write,
        // and delivered="unknown" maps to settings-specific "settings_err_uncertain" (never chat "hub_err_in_doubt")!
        deviceApi.prefsResult = { SpatialServerSettingsModel.demoNotificationPrefs() }
        deviceApi.lowDistResult = { throw java.net.SocketTimeoutException("low-distraction down") }
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertNotNull(controller.state.value.serverSettings.lowDistractionFetchError)
        deviceApi.savePrefsHandler = { throw unknownDelivery409 }
        controller.updateServerNotificationPrefs(input = false, done = null, expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.devicePrefsFetchFailed)
        assertEquals("settings_err_uncertain", controller.state.value.serverSettings.devicePrefsError)
        deviceApi.saveLowDistHandler = { it }
        controller.setLowDistractionMode(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertNull(
            "Successful low-distraction toggle must clear obsolete lowDistractionFetchError even while devicePrefsFetchFailed=true",
            controller.state.value.serverSettings.lowDistractionFetchError,
        )
        assertNull(controller.state.value.serverSettings.notificationsError)
        assertTrue(controller.state.value.serverSettings.devicePrefsFetchFailed)
        deviceApi.savePrefsHandler = { it }
        deviceApi.lowDistResult = { true }
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()

        // Round 11 P2 #3 & Round 12 P2 #3: Revoked live connection rejects mutations and drops late in-flight revoke completions!
        val lateRevokeDefer = CompletableDeferred<Unit>()
        val targetForLateRevoke = SpatialServerSettingsModel.DEMO_IPHONE_DEVICE_ID
        deviceApi.devicesResult = { SpatialServerSettingsModel.demoPairedDevices() }
        controller.refreshPairedDevices(expectedHubGen = gen)
        advanceUntilIdle()
        deviceApi.revokeHandler = {
            lateRevokeDefer.await()
            throw IllegalStateException("late failure after revocation")
        }
        controller.requestRevokePairedDevice(targetForLateRevoke, expectedHubGen = gen)
        controller.confirmRevokePairedDevice(targetForLateRevoke, expectedHubGen = gen)
        runCurrent()
        val revokedMode = WorkspaceMode.Live(
            hubAddress = "https://hub.example.com",
            hubId = "hub-r1-w19",
            connectionState = persona.core.contracts.api.ConnectionState.Revoked,
        )
        val r42RevokedPaired = SpatialServerSettingsModel.demoPairedDevices()
        assertTrue(
            "Precondition: fresh fixture must contain revocable target devA",
            SpatialServerSettingsModel.canRevokeDevice(
                devices = r42RevokedPaired,
                device = r42RevokedPaired.devices.first { it.id == devA },
                localDeviceId = r42RevokedPaired.currentId,
            ),
        )
        controller.seedTestStateForTest(
            controller.state.value.copy(
                workspaceMode = revokedMode,
                serverSettings = SpatialServerSettingsState(
                    hubGeneration = gen,
                    pairedDevices = r42RevokedPaired,
                    localDeviceId = r42RevokedPaired.currentId,
                ),
            ),
        )
        lateRevokeDefer.complete(Unit)
        advanceUntilIdle()
        assertTrue(
            "Late revoke completion after ConnectionState.Revoked must NOT repopulate deviceRevokeErrors",
            controller.state.value.serverSettings.deviceRevokeErrors.isEmpty(),
        )
        val revokesBefore = deviceApi.revokedIds.size
        controller.requestRevokePairedDevice(devA, expectedHubGen = gen)
        assertNull(
            "Revoked connection must reject requestRevokePairedDevice even when pairedDevices holds eligible target devA",
            controller.state.value.serverSettings.pendingRevokeDeviceId,
        )
        // Separately seed pendingRevokeDeviceId = devA so confirmRevokePairedDevice is gated strictly by ConnectionState.Revoked!
        controller.seedTestStateForTest(
            controller.state.value.copy(
                workspaceMode = revokedMode,
                serverSettings = controller.state.value.serverSettings.copy(
                    pendingRevokeDeviceId = devA,
                ),
            ),
        )
        controller.confirmRevokePairedDevice(devA, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("Revoked connection must reject confirmRevokePairedDevice even with armed pendingRevokeDeviceId", revokesBefore, deviceApi.revokedIds.size)
        assertEquals(devA, controller.state.value.serverSettings.pendingRevokeDeviceId)
    }

    @Test
    fun round17CheckingInProgressCompatImpactQuietUnsupportedAndRouteFencing() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        controller.installLiveTransportsForTest(
            hubScope = HubScope(hubId = "hub-r17-w19", pairingGeneration = "1"),
            transport = NoopMessageTransport,
            composer = null,
        )
        val gen = controller.currentLifecycleGenForTest()

        // 1. P2 #1: state="checking" with cached newer candidate is in-progress and blocks start & confirm!
        val checkingWithStaleCandidate = SpatialServerSettingsModel.demoUpdateStatus().copy(
            state = "checking",
            canUpdate = true,
            latest = persona.core.contracts.api.HubRelease(
                version = "1.14.2",
                build = 1402,
                newer = true,
                bad = true,
                held = "replaces newer build",
            ),
            upgrade = HubUpgradeStatus(risk = HubUpgradeRisk.ClientCompatWarning),
            confirmClientCompat = "tok-checking",
        )
        assertTrue(SpatialServerSettingsModel.isInProgress(checkingWithStaleCandidate))
        assertFalse(SpatialServerSettingsModel.canStartUpdate(checkingWithStaleCandidate))
        assertFalse(SpatialServerSettingsModel.canConfirmClientCompat(checkingWithStaleCandidate))

        val updatesApi = FakeHubUpdates(
            statusResult = { checkingWithStaleCandidate },
        )
        var startInvoked = false
        updatesApi.startResult = { _, _ ->
            startInvoked = true
            checkingWithStaleCandidate
        }
        controller.hubUpdatesOverrideForTest = updatesApi
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        controller.startServerUpdate(now = false, expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse("startServerUpdate must not invoke start while state=checking", startInvoked)

        // 2. P2 #3: clientCompatImpact respects newlyIncompatibleCount / previouslyIncompatibleCount & online-only count.
        val compatStatus = SpatialServerSettingsModel.demoUpdateStatus().copy(
            upgrade = HubUpgradeStatus(
                risk = HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 1,
                previouslyIncompatibleCount = 2,
                affectedClients = listOf(
                    persona.core.contracts.generated.HubUpgradeClient(
                        name = "iPhone",
                        online = true,
                        previouslyIncompatible = false,
                    ),
                    persona.core.contracts.generated.HubUpgradeClient(
                        name = "Old iPad",
                        online = false,
                        previouslyIncompatible = true,
                    ),
                    persona.core.contracts.generated.HubUpgradeClient(
                        name = "Legacy Mac",
                        online = true,
                        previouslyIncompatible = true,
                    ),
                ),
            ),
        )
        val impact = SpatialServerSettingsModel.clientCompatImpact(compatStatus)
        assertEquals(1, impact.newlyIncompatibleCount)
        assertEquals(2, impact.previouslyIncompatibleCount)
        assertEquals(1, impact.onlineNewlyIncompatibleCount)

        // 3. P2 #4: Older hub returning prefs.quiet == null rejects saveQuietHours with Unsupported and 0 API calls!
        val deviceApi = FakeDeviceSettings(
            prefsResult = {
                DeviceNotificationPreferences(
                    input = true,
                    done = DoneNotification.Long,
                    quiet = null,
                )
            },
        )
        controller.deviceSettingsOverrideForTest = deviceApi
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertNull(controller.state.value.serverSettings.devicePrefs?.quiet)
        val quietResult = controller.saveQuietHours(
            enabled = true,
            start = "23:00",
            end = "07:00",
            expectedHubGen = gen,
        )
        advanceUntilIdle()
        assertEquals(QuietHoursValidation.Unsupported, quietResult)
        assertTrue("Unsupported quiet hours must make 0 saveQuietHours calls", deviceApi.savedQuiet.isEmpty())

        // 4. P1 #1 & Round 18 P2 #2: Without a verified route, device refresh & quiet-hours save surface recoverable hub_err_connect!
        controller.deviceSettingsOverrideForTest = null
        controller.refreshPairedDevices(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(
            "Unverified route must not start device refresh",
            controller.state.value.serverSettings.devicesLoading,
        )
        assertNull(controller.state.value.serverSettings.pairedDevices)
        assertEquals("hub_err_unreachable", controller.state.value.serverSettings.devicesError)

        // Seed supported quiet hours, then save without a verified route -> must record quietHoursSaveFailed + hub_err_connect!
        controller.deviceSettingsOverrideForTest = FakeDeviceSettings(
            prefsResult = { SpatialServerSettingsModel.demoNotificationPrefs() },
        )
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        controller.deviceSettingsOverrideForTest = null
        controller.saveQuietHours(enabled = true, start = "22:30", end = "06:30", expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "Quiet hours save without verified route must mark quietHoursSaveFailed=true",
            controller.state.value.serverSettings.quietHoursSaveFailed,
        )
        assertEquals("hub_err_unreachable", controller.state.value.serverSettings.quietHoursError)

        // 5. Round 18 P2 #1: Route change cancelling an in-flight preference save marks prefs stale and blocks silent overwrites!
        val pendingPrefSave = CompletableDeferred<DeviceNotificationPreferences>()
        var prefSaveCalls = 0
        val routeTestDeviceApi = FakeDeviceSettings(
            prefsResult = { SpatialServerSettingsModel.demoNotificationPrefs() },
            savePrefsHandler = { prefs ->
                prefSaveCalls += 1
                if (prefSaveCalls == 1) pendingPrefSave.await() else prefs
            },
        )
        controller.deviceSettingsOverrideForTest = routeTestDeviceApi
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        controller.updateServerNotificationPrefs(input = false, done = null, expectedHubGen = gen)
        runCurrent()
        assertTrue(controller.state.value.serverSettings.notificationsBusy)
        controller.simulateServerSettingsRouteChangeForTest(gen)
        assertFalse(controller.state.value.serverSettings.notificationsBusy)
        assertTrue(
            "Route change during in-flight pref save must mark devicePrefsFetchFailed=true",
            controller.state.value.serverSettings.devicePrefsFetchFailed,
        )
        assertFalse(
            "Route change during in-flight pref save must NOT falsely mark unrelated lowDistractionFetchFailed",
            controller.state.value.serverSettings.lowDistractionFetchFailed,
        )
        assertFalse(
            "Route change during in-flight pref save must NOT falsely mark unrelated quietHoursSaveFailed",
            controller.state.value.serverSettings.quietHoursSaveFailed,
        )
        // Subsequent preference write MUST be blocked until reconciled via refresh!
        controller.updateServerNotificationPrefs(input = null, done = DoneNotification.Off, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("Stale prefs after route change must block subsequent savePreferences", 1, prefSaveCalls)
        pendingPrefSave.complete(SpatialServerSettingsModel.demoNotificationPrefs().copy(input = false))
        advanceUntilIdle()

        // 6. Round 18 P2 #3: Manual checkForUpdates tracks updatesChecking=true while in-flight and clears on completion!
        val pendingCheck = CompletableDeferred<HubUpdateStatus>()
        updatesApi.checkResult = { _ -> pendingCheck.await() }
        updatesApi.historyResult = { SpatialServerSettingsModel.demoUpdateHistory() }
        controller.checkServerUpdates(expectedHubGen = gen)
        runCurrent()
        assertTrue("Manual check must set updatesChecking=true while awaiting server check", controller.state.value.serverSettings.updatesChecking)
        val lateCompatStatus = SpatialServerSettingsModel.demoUpdateStatus().copy(
            state = "available",
            canUpdate = true,
            upgrade = HubUpgradeStatus(risk = HubUpgradeRisk.ClientCompatWarning, newlyIncompatibleCount = 2),
            confirmClientCompat = "tok-late-compat-1",
        )
        pendingCheck.complete(lateCompatStatus)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updatesChecking)

        // 7. Round 18 P2 #4: Late compatibility warning returned by refresh/check surfaces pending confirmation & respects dismiss until fresh token!
        assertEquals(
            "tok-late-compat-1",
            controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat,
        )
        controller.dismissClientCompatConfirmation(expectedHubGen = gen)
        assertNull(controller.state.value.serverSettings.pendingCompatConfirmStatus)
        // Polling same dismissed token stays dismissed.
        updatesApi.statusResult = { lateCompatStatus }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertNull(
            "Dismissed compat token must stay dismissed on routine poll",
            controller.state.value.serverSettings.pendingCompatConfirmStatus,
        )
        // Fresh server token (e.g. newly changed client compatibility) re-arms confirmation banner!
        updatesApi.statusResult = { lateCompatStatus.copy(confirmClientCompat = "tok-late-compat-2") }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(
            "Fresh server compat token must surface confirmation banner",
            "tok-late-compat-2",
            controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat,
        )

        // 8. Round 19 P2 #1, #2, #3, #4:
        // - canConfirmClientCompat rejects non-newer/backup-restore targets (latest.newer != true).
        val nonNewerCompat = lateCompatStatus.copy(
            latest = lateCompatStatus.latest?.copy(newer = false),
            confirmClientCompat = "tok-restore-backup",
        )
        assertFalse(
            "canConfirmClientCompat must reject non-newer targets so rollback is never confirmed undisclosed",
            SpatialServerSettingsModel.canConfirmClientCompat(nonNewerCompat),
        )
        // - Manual checkForUpdates respects explicit dismissal when the server returns the same token!
        controller.dismissClientCompatConfirmation(expectedHubGen = gen)
        assertNull(controller.state.value.serverSettings.pendingCompatConfirmStatus)
        updatesApi.checkResult = { _ -> lateCompatStatus.copy(confirmClientCompat = "tok-late-compat-2") }
        controller.checkServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertNull(
            "Manual check returning the same dismissed token must not reopen the dismissed banner",
            controller.state.value.serverSettings.pendingCompatConfirmStatus,
        )
        // - Route change during in-flight device revocation records settings_err_uncertain!
        val pendingRevokeDefer = CompletableDeferred<Unit>()
        val revokeRouteApi = FakeDeviceSettings(
            devicesResult = { SpatialServerSettingsModel.demoPairedDevices() },
            revokeHandler = { pendingRevokeDefer.await() },
        )
        controller.deviceSettingsOverrideForTest = revokeRouteApi
        controller.refreshPairedDevices(expectedHubGen = gen)
        advanceUntilIdle()
        val revokeDevId = SpatialServerSettingsModel.DEMO_MAC_DEVICE_ID
        controller.requestRevokePairedDevice(revokeDevId, expectedHubGen = gen)
        controller.confirmRevokePairedDevice(revokeDevId, expectedHubGen = gen)
        runCurrent()
        assertTrue(revokeDevId in controller.state.value.serverSettings.revokingDeviceIds)
        controller.simulateServerSettingsRouteChangeForTest(gen)
        assertFalse(revokeDevId in controller.state.value.serverSettings.revokingDeviceIds)
        assertEquals(
            "settings_err_uncertain",
            controller.state.value.serverSettings.deviceRevokeErrors[revokeDevId],
        )
        assertEquals("settings_err_uncertain", controller.state.value.serverSettings.devicesError)
        pendingRevokeDefer.complete(Unit)
        advanceUntilIdle()

        // 9. Round 20 P2-1 & P2-2:
        // - Interrupted notification READ on route change & unreachable refresh both mark prefs stale and block writes!
        val pendingPrefsRead = CompletableDeferred<DeviceNotificationPreferences>()
        var savePrefsAfterReadInterruptCount = 0
        val readInterruptApi = FakeDeviceSettings(
            prefsResult = { pendingPrefsRead.await() },
            savePrefsHandler = { prefs ->
                savePrefsAfterReadInterruptCount += 1
                prefs
            },
        )
        controller.deviceSettingsOverrideForTest = readInterruptApi
        controller.refreshServerNotifications(expectedHubGen = gen)
        runCurrent()
        assertTrue(controller.state.value.serverSettings.notificationsLoading)
        controller.simulateServerSettingsRouteChangeForTest(gen)
        assertFalse(controller.state.value.serverSettings.notificationsLoading)
        assertTrue(
            "Interrupted notification refresh must mark devicePrefsFetchFailed=true",
            controller.state.value.serverSettings.devicePrefsFetchFailed,
        )
        controller.updateServerNotificationPrefs(input = false, done = null, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("Interrupted refresh must block stale preference writes", 0, savePrefsAfterReadInterruptCount)
        pendingPrefsRead.complete(SpatialServerSettingsModel.demoNotificationPrefs())
        advanceUntilIdle()

        // Unreachable refresh without verified route also marks devicePrefsFetchFailed=true!
        val foreignTz = if (java.util.TimeZone.getDefault().id == "UTC") "Pacific/Auckland" else "UTC"
        val tzApi = FakeDeviceSettings(
            prefsResult = {
                DeviceNotificationPreferences(
                    input = true,
                    done = DoneNotification.Long,
                    quiet = QuietHours(enabled = true, start = "22:00", end = "06:00", tz = foreignTz),
                )
            },
        )
        controller.deviceSettingsOverrideForTest = tzApi
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.devicePrefsFetchFailed)
        // Editing quiet hours always sends THIS headset's current time zone, never retaining an obsolete foreign zone!
        controller.saveQuietHours(enabled = true, start = "23:00", end = "07:00", expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(
            "Edited quiet hours must save using this headset's current time zone",
            java.util.TimeZone.getDefault().id,
            tzApi.savedQuiet.lastOrNull()?.tz,
        )
        // Refreshing with no verified route marks cached prefs stale so subsequent writes are blocked until reconciled.
        controller.deviceSettingsOverrideForTest = null
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "Unreachable notification refresh must mark devicePrefsFetchFailed=true",
            controller.state.value.serverSettings.devicePrefsFetchFailed,
        )

        // 10. Round 21 P2-1: Candidate replacement on server between display and Install must abort start & refresh UI!
        val candidateA = SpatialServerSettingsModel.demoUpdateStatus()
        val candidateB = candidateA.copy(
            latest = candidateA.latest!!.copy(
                version = "1.15.0",
                build = 1500,
                notes = "Major server upgrade",
            ),
        )
        updatesApi.statusResult = { candidateA }
        updatesApi.historyResult = { SpatialServerSettingsModel.demoUpdateHistory() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("1.14.2", controller.state.value.serverSettings.updateStatus?.latest?.version)

        // Another client checks and replaces candidate A with B before user taps Install.
        updatesApi.statusResult = { candidateB }
        val startCallsBeforeReplacement = updatesApi.startCalls.size
        updatesApi.startResult = { _, _ -> candidateB.copy(state = "downloading", canCancel = true) }
        controller.startServerUpdate(now = false, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(
            "Replaced candidate must abort unscoped api.start until user reviews the new release",
            startCallsBeforeReplacement,
            updatesApi.startCalls.size,
        )
        assertEquals("1.15.0", controller.state.value.serverSettings.updateStatus?.latest?.version)
        assertEquals("server_update_candidate_changed", controller.state.value.serverSettings.updatesError)

        // Renewed user Install now matches candidate B and proceeds!
        controller.startServerUpdate(now = false, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(startCallsBeforeReplacement + 1, updatesApi.startCalls.size)
        assertEquals("downloading", controller.state.value.serverSettings.updateStatus?.state)

        // Live HubUpdateEvent broadcast updates displayed release immediately in real time!
        val candidateC = candidateB.copy(
            state = "available",
            latest = candidateB.latest!!.copy(version = "1.16.0", build = 1600),
        )
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(candidateC), expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("1.16.0", controller.state.value.serverSettings.updateStatus?.latest?.version)

        // 11. Round 23 P1 & P2 regressions:
        // (a) P1: Tap on stale displayed candidate A after live push replaced it with B must reject without calling api.start!
        val fpCandidateA = SpatialServerSettingsModel.candidateFingerprint(candidateA)!!
        val startCountBeforeStaleTap = updatesApi.startCalls.size
        controller.startServerUpdate(now = false, expectedHubGen = gen, expectedCandidate = fpCandidateA)
        advanceUntilIdle()
        assertEquals(
            "Stale UI candidate fingerprint must reject Install before calling api.start",
            startCountBeforeStaleTap,
            updatesApi.startCalls.size,
        )
        assertEquals("server_update_candidate_changed", controller.state.value.serverSettings.updatesError)

        // (b) P2-1: Live push arriving while refreshUpdates is waiting on api.history() reconciles to server's candidateD!
        val historyGate = kotlinx.coroutines.CompletableDeferred<List<HubUpdateRecord>>()
        val candidateD = candidateC.copy(
            latest = candidateC.latest!!.copy(version = "1.17.0", build = 1700),
        )
        updatesApi.statusResult = { candidateC }
        updatesApi.historyResult = { historyGate.await() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        assertTrue(controller.state.value.serverSettings.updatesLoading)
        // Server advances to candidateD and broadcasts HubUpdateEvent(candidateD) while history() is still in flight.
        updatesApi.statusResult = { candidateD }
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(candidateD), expectedHubGen = gen)
        historyGate.complete(SpatialServerSettingsModel.demoUpdateHistory())
        advanceUntilIdle()
        assertEquals(
            "Live HubUpdateEvent received during refreshUpdates must reconcile to candidateD after load completes",
            "1.17.0",
            controller.state.value.serverSettings.updateStatus?.latest?.version,
        )

        // (c) P2-2: Read-only push (canUpdate = false) for the same candidate must clear armed pendingCompatConfirmStatus!
        val r23CompatStatus = candidateD.copy(
            canUpdate = true,
            whyNot = null,
            error = null,
            confirmClientCompat = "tok-r23-compat",
            upgrade = HubUpgradeStatus(
                risk = HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 1,
                affectedClients = listOf(
                    persona.core.contracts.generated.HubUpgradeClient(
                        name = "Old Phone",
                        online = true,
                        previouslyIncompatible = false,
                    ),
                ),
            ),
        )
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r23CompatStatus), expectedHubGen = gen)
        assertNotNull(controller.state.value.serverSettings.pendingCompatConfirmStatus)
        val readOnlySameCandidate = r23CompatStatus.copy(canUpdate = false, confirmClientCompat = null)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(readOnlySameCandidate), expectedHubGen = gen)
        assertNull(
            "Read-only push (canUpdate=false) must clear pendingCompatConfirmStatus for the same candidate",
            controller.state.value.serverSettings.pendingCompatConfirmStatus,
        )

        // (d) P2-3: Terminal update push must immediately mark updateHistoryStale and refresh updateHistory!
        val downloadingStatus = candidateD.copy(state = "downloading", canUpdate = true, canCancel = true)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(downloadingStatus), expectedHubGen = gen)
        val refreshedHistoryGate = kotlinx.coroutines.CompletableDeferred<List<HubUpdateRecord>>()
        val updatedHistoryRecord = HubUpdateRecord(
            fromVersion = "1.14.1",
            toVersion = "1.17.0",
            toBuild = 1700L,
            result = "updated",
            auto = false,
        )
        updatesApi.historyResult = { refreshedHistoryGate.await() }
        val terminalUpdatedPush = downloadingStatus.copy(
            version = "1.17.0",
            build = 1700L,
            state = "updated",
            canCancel = false,
            latest = downloadingStatus.latest?.copy(newer = false),
        )
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(terminalUpdatedPush), expectedHubGen = gen)
        assertTrue(
            "Terminal update push must immediately mark stale prior history as updateHistoryStale=true",
            controller.state.value.serverSettings.updateHistoryStale,
        )
        refreshedHistoryGate.complete(listOf(updatedHistoryRecord))
        advanceUntilIdle()
        assertFalse(
            "Completed background history refresh after terminal push must clear updateHistoryStale",
            controller.state.value.serverSettings.updateHistoryStale,
        )
        assertEquals(
            "1.17.0",
            controller.state.value.serverSettings.updateHistory.firstOrNull()?.toVersion,
        )

        // 12. Round 24 P1 & P2 regressions:
        // (a) P1: Live push replacing candidate A with B while preflight api.status() is suspended MUST abort api.start (0 calls)!
        val r24CandA = SpatialServerSettingsModel.demoUpdateStatus()
        val r24CandB = r24CandA.copy(
            latest = r24CandA.latest!!.copy(version = "1.18.0", build = 1800),
        )
        updatesApi.statusResult = { r24CandA }
        updatesApi.historyResult = { listOf(updatedHistoryRecord) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val preflightGate = kotlinx.coroutines.CompletableDeferred<HubUpdateStatus>()
        var preflightCalls = 0
        updatesApi.statusResult = {
            preflightCalls += 1
            if (preflightCalls == 1) preflightGate.await() else r24CandB
        }
        val startsBeforeR24P1 = updatesApi.startCalls.size
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r24CandA),
        )
        runCurrent()
        // Candidate B arrives via live push while preflight api.status() is still suspended.
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r24CandB), expectedHubGen = gen)
        // Preflight returns stale A -> coordinator MUST see buffered B and abort api.start!
        preflightGate.complete(r24CandA)
        advanceUntilIdle()
        assertEquals(
            "Candidate replacement pushed during preflight must abort unscoped api.start",
            startsBeforeR24P1,
            updatesApi.startCalls.size,
        )
        assertEquals("1.18.0", controller.state.value.serverSettings.updateStatus?.latest?.version)
        assertEquals("server_update_candidate_changed", controller.state.value.serverSettings.updatesError)

        // (b) P2-1: Older buffered push (auto=false) during setServerAutoUpdate(true) must NOT overwrite newer auto=true!
        val autoOffStatus = r24CandB.copy(auto = false)
        val autoOnStatus = r24CandB.copy(auto = true)
        updatesApi.statusResult = { autoOffStatus }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val settingsGate = kotlinx.coroutines.CompletableDeferred<HubUpdateStatus>()
        updatesApi.settingsResult = { _ -> settingsGate.await() }
        updatesApi.statusResult = { autoOnStatus }
        controller.setServerAutoUpdate(enabled = true, expectedHubGen = gen)
        runCurrent()
        // Older push with auto=false arrives while api.settings(true) is in flight.
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(autoOffStatus), expectedHubGen = gen)
        settingsGate.complete(autoOnStatus)
        advanceUntilIdle()
        assertTrue(
            "Older buffered auto=false push must reconcile to authoritative auto=true response",
            controller.state.value.serverSettings.updateStatus?.auto == true,
        )

        // (c) P2-2: Concurrent poll where history() returns old record before status() reports completed version MUST re-fetch history!
        val pollDownloading = autoOnStatus.copy(state = "downloading", canCancel = true)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(pollDownloading), expectedHubGen = gen)
        val pollCompleted = autoOnStatus.copy(
            version = "1.18.0",
            build = 1800L,
            state = "updated",
            canCancel = false,
            latest = autoOnStatus.latest?.copy(newer = false),
        )
        val r24NewRecord = HubUpdateRecord(
            fromVersion = "1.14.1",
            toVersion = "1.18.0",
            toBuild = 1800L,
            result = "updated",
            auto = true,
        )
        var pollHistoryCalls = 0
        updatesApi.statusResult = { pollCompleted }
        updatesApi.historyResult = {
            pollHistoryCalls += 1
            if (pollHistoryCalls == 1) listOf(updatedHistoryRecord) else listOf(r24NewRecord)
        }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(
            "HTTP completion transition during refreshUpdates must trigger sequential post-status history re-fetch",
            2,
            pollHistoryCalls,
        )
        assertFalse(controller.state.value.serverSettings.updateHistoryStale)
        assertEquals("1.18.0", controller.state.value.serverSettings.updateHistory.firstOrNull()?.toVersion)

        // (d) P2-3: Same-candidate tokenless push with changed affected-client counts must invalidate stale pendingCompatConfirmStatus!
        val r23CompatAutoOn = r23CompatStatus.copy(auto = true)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r23CompatAutoOn), expectedHubGen = gen)
        assertNotNull(controller.state.value.serverSettings.pendingCompatConfirmStatus)
        val changedImpactPush = r23CompatAutoOn.copy(
            confirmClientCompat = null,
            upgrade = r23CompatAutoOn.upgrade!!.copy(
                newlyIncompatibleCount = 3,
                affectedClients = r23CompatAutoOn.upgrade!!.affectedClients.orEmpty() + persona.core.contracts.generated.HubUpgradeClient(
                    name = "Second iPad",
                    online = true,
                    previouslyIncompatible = false,
                ),
            ),
        )
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(changedImpactPush), expectedHubGen = gen)
        assertNull(
            "Changed compatibility impact on tokenless push must invalidate stale confirmation banner",
            controller.state.value.serverSettings.pendingCompatConfirmStatus,
        )

        // 13. Round 25 P1 & P2 regressions:
        // (a) P1: Multiple preflight pushes (B then A) must still abort api.start (sticky preflight invalidation)!
        updatesApi.statusResult = { r24CandA }
        updatesApi.historyResult = { listOf(r24NewRecord) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val multiPushGate = kotlinx.coroutines.CompletableDeferred<HubUpdateStatus>()
        var multiPushStatusCalls = 0
        updatesApi.statusResult = {
            multiPushStatusCalls += 1
            if (multiPushStatusCalls == 1) multiPushGate.await() else r24CandB
        }
        val startsBeforeMultiPush = updatesApi.startCalls.size
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r24CandA),
        )
        runCurrent()
        // Candidate B arrives, then an older eligible A arrives before preflight returns A.
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r24CandB), expectedHubGen = gen)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r24CandA), expectedHubGen = gen)
        multiPushGate.complete(r24CandA)
        advanceUntilIdle()
        assertEquals(
            "Multiple preflight pushes (B then A) must still abort unscoped api.start",
            startsBeforeMultiPush,
            updatesApi.startCalls.size,
        )
        assertEquals("server_update_candidate_changed", controller.state.value.serverSettings.updatesError)

        // (b) P2-4: Same-candidate eligibility withdrawal push (canUpdate=false) during preflight aborts AND surfaces notice
        // even when reconciliation returns the original eligible candidate!
        updatesApi.statusResult = { r24CandA }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val eligGate = kotlinx.coroutines.CompletableDeferred<HubUpdateStatus>()
        var eligStatusCalls = 0
        updatesApi.statusResult = {
            eligStatusCalls += 1
            if (eligStatusCalls == 1) eligGate.await() else r24CandA
        }
        val startsBeforeEligAbort = updatesApi.startCalls.size
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r24CandA),
        )
        runCurrent()
        controller.applyServerEventForTest(
            persona.core.contracts.HubUpdateEvent(r24CandA.copy(canUpdate = false)),
            expectedHubGen = gen,
        )
        eligGate.complete(r24CandA)
        advanceUntilIdle()
        assertEquals(startsBeforeEligAbort, updatesApi.startCalls.size)
        assertEquals(
            "Eligibility-withdrawal abort returning startable candidate must surface explicit localized notice",
            "server_update_candidate_changed",
            controller.state.value.serverSettings.updatesError,
        )

        // (c) P2-1: Late push arriving during sequential post-completion history refetch must NOT be discarded!
        val latePushDownloading = r24CandB.copy(state = "downloading", canCancel = true)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(latePushDownloading), expectedHubGen = gen)
        val lateHistoryGate = kotlinx.coroutines.CompletableDeferred<List<HubUpdateRecord>>()
        val candidateE = r24CandB.copy(
            version = "1.18.0",
            build = 1800L,
            state = "available",
            latest = r24CandB.latest!!.copy(version = "1.19.0", build = 1900, newer = true),
        )
        var lateHistCalls = 0
        var lateStatusCalls = 0
        updatesApi.statusResult = {
            lateStatusCalls += 1
            if (lateStatusCalls == 1) pollCompleted else candidateE
        }
        updatesApi.historyResult = {
            lateHistCalls += 1
            if (lateHistCalls == 1) listOf(updatedHistoryRecord) else lateHistoryGate.await()
        }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        // While sequential post-completion api.history() is suspended, server announces candidateE via live push.
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(candidateE), expectedHubGen = gen)
        lateHistoryGate.complete(listOf(r24NewRecord))
        advanceUntilIdle()
        assertEquals(
            "Late push arriving during sequential history refetch must reconcile to candidateE",
            "1.19.0",
            controller.state.value.serverSettings.updateStatus?.latest?.version,
        )

        // (d) P2-2: Failed reconciliation after HTTP completion must keep updateHistoryStale=true (never expose stale pre-completion history)!
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(latePushDownloading), expectedHubGen = gen)
        val failRecGate = kotlinx.coroutines.CompletableDeferred<HubUpdateStatus>()
        var failRecStatusCalls = 0
        updatesApi.statusResult = {
            failRecStatusCalls += 1
            if (failRecStatusCalls == 1) failRecGate.await() else throw java.net.SocketTimeoutException("reconcile down")
        }
        updatesApi.historyResult = { listOf(updatedHistoryRecord) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        // Conflicting push arrives during refreshUpdates so reconciliation will invoke api.status() and fail.
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(candidateE), expectedHubGen = gen)
        failRecGate.complete(pollCompleted)
        advanceUntilIdle()
        assertTrue(
            "Failed reconciliation after completion transition must keep updateHistoryStale=true",
            controller.state.value.serverSettings.updateHistoryStale,
        )

        // (e) P2-3: Changed-impact push during api.start() must reconcile before arming a stale 409 confirmation banner!
        val r25CompatStatus = r23CompatStatus.copy(
            latest = r23CompatStatus.latest!!.copy(version = "1.17.25", build = 1725L),
        )
        val r25ChangedImpactPush = changedImpactPush.copy(
            latest = r25CompatStatus.latest,
        )
        updatesApi.statusResult = { r25CompatStatus.copy(confirmClientCompat = null) }
        updatesApi.historyResult = { listOf(r24NewRecord) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val conflictGate = kotlinx.coroutines.CompletableDeferred<HubUpdateStatus>()
        var r25StartEntered = false
        var r25StatusCalls = 0
        updatesApi.startResult = { _, _ ->
            r25StartEntered = true
            conflictGate.await()
        }
        updatesApi.statusResult = {
            r25StatusCalls += 1
            if (r25StatusCalls == 1) r25CompatStatus.copy(confirmClientCompat = null) else r25ChangedImpactPush
        }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r25CompatStatus.copy(confirmClientCompat = null)),
        )
        runCurrent()
        assertTrue("Changed-impact 409 regression must actually enter api.start()", r25StartEntered)
        // While api.start() is suspended, server pushes changed affected-client impact (newlyIncompatibleCount = 3).
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r25ChangedImpactPush), expectedHubGen = gen)
        // Older 409 returns with stale newlyIncompatibleCount = 1 and confirm token.
        conflictGate.completeExceptionally(HubUpdateConflictException(r25CompatStatus))
        advanceUntilIdle()
        assertNull(
            "409 conflict with stale compatibility impact must NOT arm confirmation after server impact changed",
            controller.state.value.serverSettings.pendingCompatConfirmStatus,
        )
        assertEquals(
            3,
            controller.state.value.serverSettings.updateStatus?.upgrade?.newlyIncompatibleCount,
        )

        // 14. Round 26 P2 regressions:
        // (a) P2-1: Exhausting reconciliation rounds with a still-conflicting push must fail closed (updatesStatusStale=true)!
        val exhaustGate1 = kotlinx.coroutines.CompletableDeferred<HubUpdateStatus>()
        val exhaustGate2 = kotlinx.coroutines.CompletableDeferred<HubUpdateStatus>()
        val exhaustGate3 = kotlinx.coroutines.CompletableDeferred<HubUpdateStatus>()
        var exhaustCalls = 0
        val exhaustV1 = r24CandA.copy(latest = r24CandA.latest!!.copy(version = "2.0.1", build = 2001))
        val exhaustV2 = r24CandA.copy(latest = r24CandA.latest!!.copy(version = "2.0.2", build = 2002))
        val exhaustV3 = r24CandA.copy(latest = r24CandA.latest!!.copy(version = "2.0.3", build = 2003))
        val exhaustV4 = r24CandA.copy(latest = r24CandA.latest!!.copy(version = "2.0.4", build = 2004))
        updatesApi.statusResult = {
            exhaustCalls += 1
            when (exhaustCalls) {
                1 -> exhaustGate1.await()
                2 -> exhaustGate2.await()
                else -> exhaustGate3.await()
            }
        }
        updatesApi.historyResult = { listOf(r24NewRecord) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(exhaustV2), expectedHubGen = gen)
        exhaustGate1.complete(exhaustV1)
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(exhaustV3), expectedHubGen = gen)
        exhaustGate2.complete(exhaustV2)
        runCurrent()
        // Conflicting push V4 arrives at the final round -> exhaustion MUST fail closed rather than discard V4!
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(exhaustV4), expectedHubGen = gen)
        exhaustGate3.complete(exhaustV3)
        advanceUntilIdle()
        assertTrue(
            "Reconciliation exhaustion with an unresolved conflicting push must mark updatesStatusStale=true",
            controller.state.value.serverSettings.updatesStatusStale,
        )
        assertEquals("server_update_sync_stale", controller.state.value.serverSettings.updatesError)

        // (b) P2-2: Initial status failure alongside buffered completion push must NOT expose pre-completion parallel history!
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(latePushDownloading), expectedHubGen = gen)
        val failInitStatusGate = kotlinx.coroutines.CompletableDeferred<HubUpdateStatus>()
        updatesApi.statusResult = { failInitStatusGate.await() }
        updatesApi.historyResult = { listOf(updatedHistoryRecord) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(pollCompleted), expectedHubGen = gen)
        failInitStatusGate.completeExceptionally(java.net.SocketTimeoutException("status timeout"))
        advanceUntilIdle()
        assertTrue(
            "Initial status failure after a buffered completion push must keep updateHistoryStale=true",
            controller.state.value.serverSettings.updateHistoryStale,
        )

        // (c) P2-3 & P2-4: Multi-push burst during api.start() must still trigger 409 reconciliation, AND
        // reconciliation returning a refreshed confirmation token for the same impact must adopt the new token!
        val r26CompatStatus = r23CompatStatus.copy(
            latest = r23CompatStatus.latest!!.copy(version = "1.17.26", build = 1726L),
        )
        val r26ChangedImpactPush = changedImpactPush.copy(latest = r26CompatStatus.latest)
        updatesApi.statusResult = { r26CompatStatus.copy(confirmClientCompat = null) }
        updatesApi.historyResult = { listOf(r24NewRecord) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val multi409Gate = kotlinx.coroutines.CompletableDeferred<HubUpdateStatus>()
        val refreshedTokenStatus = r26CompatStatus.copy(confirmClientCompat = "tok-r26-refreshed")
        var r26StartStatusCalls = 0
        updatesApi.statusResult = {
            r26StartStatusCalls += 1
            if (r26StartStatusCalls == 1) r26CompatStatus.copy(confirmClientCompat = null) else refreshedTokenStatus
        }
        updatesApi.startResult = { _, _ -> multi409Gate.await() }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r26CompatStatus.copy(confirmClientCompat = null)),
        )
        runCurrent()
        // Changed-impact push followed by an older matching push during api.start().
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r26ChangedImpactPush), expectedHubGen = gen)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r26CompatStatus.copy(confirmClientCompat = null)), expectedHubGen = gen)
        multi409Gate.completeExceptionally(HubUpdateConflictException(r26CompatStatus))
        advanceUntilIdle()
        assertEquals(
            "Reconciliation returning a refreshed confirmation token must replace the outdated 409 token",
            "tok-r26-refreshed",
            controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat,
        )

        // (d) P2-5: Inverse eligibility race (preflight HTTP returns ineligible while eligible same-candidate push is buffered)
        // aborts install and surfaces server_update_candidate_changed rather than silently succeeding as a no-op!
        updatesApi.statusResult = { r24CandA }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val invEligGate = kotlinx.coroutines.CompletableDeferred<HubUpdateStatus>()
        var invEligCalls = 0
        updatesApi.statusResult = {
            invEligCalls += 1
            if (invEligCalls == 1) invEligGate.await() else r24CandA
        }
        val startsBeforeInvElig = updatesApi.startCalls.size
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r24CandA),
        )
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r24CandA), expectedHubGen = gen)
        invEligGate.complete(r24CandA.copy(canUpdate = false))
        advanceUntilIdle()
        assertEquals(startsBeforeInvElig, updatesApi.startCalls.size)
        assertEquals(
            "Inverse eligibility abort restoring startable candidate must surface explicit localized notice",
            "server_update_candidate_changed",
            controller.state.value.serverSettings.updatesError,
        )

        // 15. Round 27 P2 regressions:
        // (a) P2-1: Failed preflight api.status() after a buffered completion push must keep updateHistoryStale=true!
        updatesApi.statusResult = { r24CandA }
        updatesApi.historyResult = { listOf(r24NewRecord) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updateHistoryStale)
        val failPreflightGate = kotlinx.coroutines.CompletableDeferred<HubUpdateStatus>()
        updatesApi.statusResult = { failPreflightGate.await() }
        updatesApi.historyResult = { throw java.net.SocketTimeoutException("history down") }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r24CandA),
        )
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(pollCompleted), expectedHubGen = gen)
        failPreflightGate.completeExceptionally(java.net.SocketTimeoutException("preflight down"))
        advanceUntilIdle()
        assertTrue(
            "Failed preflight after buffered completion push must mark updateHistoryStale=true",
            controller.state.value.serverSettings.updateHistoryStale,
        )

        // (b) P2-2: Failed mutation (HTTP 400 / unsupported) alongside buffered completion push must mark status & history stale!
        updatesApi.statusResult = { latePushDownloading }
        updatesApi.historyResult = { listOf(updatedHistoryRecord) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updatesStatusStale)
        assertFalse(controller.state.value.serverSettings.updateHistoryStale)
        val cancelFailGate = kotlinx.coroutines.CompletableDeferred<HubUpdateStatus>()
        updatesApi.cancelResult = { cancelFailGate.await() }
        updatesApi.historyResult = { throw java.net.SocketTimeoutException("history down") }
        controller.cancelServerUpdate(expectedHubGen = gen)
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(pollCompleted), expectedHubGen = gen)
        cancelFailGate.completeExceptionally(
            persona.core.hub.HubFailure(
                kind = persona.core.hub.HubError.Server,
                status = 400,
                code = "not_running",
                message = "not running",
            ),
        )
        advanceUntilIdle()
        assertTrue(
            "Failed cancel mutation after buffered completion push must mark updatesStatusStale=true",
            controller.state.value.serverSettings.updatesStatusStale,
        )
        assertTrue(
            "Failed cancel mutation after buffered completion push must mark updateHistoryStale=true",
            controller.state.value.serverSettings.updateHistoryStale,
        )

        // (c) P2-3 & P2-4: Multi-push burst during 409 reconciliation triggers extra recheck / fails closed,
        // AND a reconciled 409 returning an actionable changed candidate without a token surfaces server_update_candidate_changed!
        val r27CompatStatus = r23CompatStatus.copy(
            latest = r23CompatStatus.latest!!.copy(version = "1.17.27", build = 1727L),
        )
        val r27ChangedImpactPush = changedImpactPush.copy(latest = r27CompatStatus.latest)
        updatesApi.statusResult = { r27CompatStatus.copy(confirmClientCompat = null) }
        updatesApi.historyResult = { listOf(r24NewRecord) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val r27ConflictGate = kotlinx.coroutines.CompletableDeferred<HubUpdateStatus>()
        val r27RecGate1 = kotlinx.coroutines.CompletableDeferred<HubUpdateStatus>()
        var r27StatusCalls = 0
        updatesApi.statusResult = {
            r27StatusCalls += 1
            when (r27StatusCalls) {
                1 -> r27CompatStatus.copy(confirmClientCompat = null)
                2 -> r27RecGate1.await()
                else -> r27ChangedImpactPush
            }
        }
        updatesApi.startResult = { _, _ -> r27ConflictGate.await() }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r27CompatStatus.copy(confirmClientCompat = null)),
        )
        runCurrent()
        // Initial push forces 409 reconciliation.
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r27ChangedImpactPush), expectedHubGen = gen)
        r27ConflictGate.completeExceptionally(HubUpdateConflictException(r27CompatStatus))
        runCurrent()
        // During reconciliation round 1, TWO pushes arrive (r27ChangedImpactPush then older matching push).
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r27ChangedImpactPush), expectedHubGen = gen)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r27CompatStatus.copy(confirmClientCompat = null)), expectedHubGen = gen)
        r27RecGate1.complete(r27CompatStatus.copy(confirmClientCompat = null))
        advanceUntilIdle()
        assertEquals(
            "Multi-push burst during 409 reconciliation must force a 3rd authoritative status() recheck",
            3,
            r27StatusCalls,
        )
        assertEquals(
            "Final reconciled status after multi-push 409 burst must reflect latest newlyIncompatibleCount=3",
            3,
            controller.state.value.serverSettings.updateStatus?.upgrade?.newlyIncompatibleCount,
        )
        assertNull(
            "Multi-push burst during 409 reconciliation must recheck and NOT arm outdated confirmation",
            controller.state.value.serverSettings.pendingCompatConfirmStatus,
        )
        assertEquals(
            "Reconciled 409 returning actionable changed impact without token must surface localized review notice",
            "server_update_candidate_changed",
            controller.state.value.serverSettings.updatesError,
        )

        // 16. Round 28 P2 regressions:
        // (a) P2-1: Failed authoritative reconciliation (HTTP 400/403) after a conflicting push during setServerAutoUpdate
        // must STILL mark updatesStatusStale=true (never leave stale cached controls actionable)!
        updatesApi.statusResult = { autoOffStatus }
        updatesApi.historyResult = { listOf(r24NewRecord) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updatesStatusStale)
        val r28SetGate = kotlinx.coroutines.CompletableDeferred<HubUpdateStatus>()
        updatesApi.settingsResult = { _ -> r28SetGate.await() }
        var r28StatusCalls = 0
        updatesApi.statusResult = {
            r28StatusCalls += 1
            if (r28StatusCalls == 1) {
                autoOffStatus
            } else {
                throw persona.core.hub.HubFailure(
                    kind = persona.core.hub.HubError.Server,
                    status = 403,
                    code = "forbidden",
                    message = "forbidden",
                )
            }
        }
        controller.setServerAutoUpdate(enabled = true, expectedHubGen = gen)
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(autoOffStatus), expectedHubGen = gen)
        r28SetGate.complete(autoOnStatus)
        advanceUntilIdle()
        assertTrue(
            "Failed HTTP 403 reconciliation after conflicting push must mark updatesStatusStale=true",
            controller.state.value.serverSettings.updatesStatusStale,
        )

        // (b) P2-2: Matching 409 reconciliation returning newer server settings (auto=true) must keep auto=true AND preserve the 409 token!
        val r28CompatStatus = r23CompatStatus.copy(
            latest = r23CompatStatus.latest!!.copy(version = "1.17.28", build = 1728L),
        )
        val compatAutoFalse = r28CompatStatus.copy(auto = false)
        val compatAutoTrueNoToken = r28CompatStatus.copy(auto = true, confirmClientCompat = null)
        updatesApi.statusResult = { compatAutoFalse.copy(confirmClientCompat = null) }
        updatesApi.historyResult = { listOf(r24NewRecord) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val r28Match409Gate = kotlinx.coroutines.CompletableDeferred<HubUpdateStatus>()
        var r28MatchCalls = 0
        updatesApi.statusResult = {
            r28MatchCalls += 1
            if (r28MatchCalls == 1) compatAutoFalse.copy(confirmClientCompat = null) else compatAutoTrueNoToken
        }
        updatesApi.startResult = { _, _ -> r28Match409Gate.await() }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(compatAutoFalse.copy(confirmClientCompat = null)),
        )
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(compatAutoTrueNoToken), expectedHubGen = gen)
        r28Match409Gate.completeExceptionally(HubUpdateConflictException(compatAutoFalse))
        advanceUntilIdle()
        assertTrue(
            "Matching 409 reconciliation must preserve newer auto=true from authoritative status",
            controller.state.value.serverSettings.updateStatus?.auto == true,
        )
        assertEquals(
            "Matching 409 reconciliation must retain the valid 409 confirmation token",
            compatAutoFalse.confirmClientCompat,
            controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat,
        )

        // (c) P2-3: Direct 409 carrying state="failed" without concurrent pushes must STILL invalidate updateHistoryStale!
        updatesApi.statusResult = { r24CandA }
        updatesApi.historyResult = { listOf(r24NewRecord) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updateHistoryStale)
        updatesApi.startResult = { _, _ ->
            throw HubUpdateConflictException(r24CandA.copy(state = "failed", error = "checksum mismatch"))
        }
        updatesApi.historyResult = { throw java.net.SocketTimeoutException("history down") }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r24CandA),
        )
        advanceUntilIdle()
        assertTrue(
            "Direct 409 with state=failed must invalidate updateHistoryStale=true",
            controller.state.value.serverSettings.updateHistoryStale,
        )

        // 17. Round 29 P2 regressions:
        // (a) P2-1: Successful preflight returning newer settings (auto=true) must be preserved when api.start() fails with HTTP 400!
        updatesApi.statusResult = { autoOffStatus }
        updatesApi.historyResult = { listOf(r24NewRecord) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updateStatus?.auto == true)
        updatesApi.statusResult = { autoOnStatus }
        updatesApi.startResult = { _, _ ->
            throw persona.core.hub.HubFailure(
                kind = persona.core.hub.HubError.Server,
                status = 400,
                code = "bad_request",
                message = "bad request",
            )
        }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(autoOffStatus),
        )
        advanceUntilIdle()
        assertTrue(
            "Newer auto=true from successful preflight must be preserved even when api.start() returns HTTP 400",
            controller.state.value.serverSettings.updateStatus?.auto == true,
        )

        // (b) P2-2: Dismissed compat confirmation must NOT reopen after a matching tokenless status refresh followed by a check returning the same token!
        updatesApi.statusResult = { r23CompatStatus }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertNotNull(controller.state.value.serverSettings.pendingCompatConfirmStatus)
        controller.dismissClientCompatConfirmation(expectedHubGen = gen)
        assertNull(controller.state.value.serverSettings.pendingCompatConfirmStatus)
        // Tokenless status refresh with identical candidate & compat impact:
        updatesApi.statusResult = { r23CompatStatus.copy(confirmClientCompat = null) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        // Subsequent check returning the exact same dismissed token:
        updatesApi.checkResult = { r23CompatStatus }
        controller.checkServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertNull(
            "Dismissed confirmation must NOT reopen for the same token after a matching tokenless refresh",
            controller.state.value.serverSettings.pendingCompatConfirmStatus,
        )

        // (c) P2-3: Authoritative recovery/terminal push must clear earlier updatesError (e.g. install timeout)!
        updatesApi.statusResult = { r24CandA }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        updatesApi.startResult = { _, _ -> throw java.net.SocketTimeoutException("install timed out") }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r24CandA),
        )
        advanceUntilIdle()
        assertNotNull(controller.state.value.serverSettings.updatesError)
        updatesApi.historyResult = { listOf(r24NewRecord) }
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(pollCompleted), expectedHubGen = gen)
        advanceUntilIdle()
        assertNull(
            "Authoritative non-failed terminal push must clear earlier stale updatesError",
            controller.state.value.serverSettings.updatesError,
        )

        // 18. Round 30 P2 regressions:
        // (a) P2-1: check() returning a valid compat token while a matching tokenless push is buffered must preserve the check token!
        updatesApi.statusResult = { r24CandA }
        updatesApi.historyResult = { listOf(r24NewRecord) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val r30CheckGate = kotlinx.coroutines.CompletableDeferred<HubUpdateStatus>()
        val r30FreshCompat = r23CompatStatus.copy(confirmClientCompat = "tok-r30-check")
        val r30TokenlessSame = r30FreshCompat.copy(confirmClientCompat = null)
        updatesApi.checkResult = { r30CheckGate.await() }
        updatesApi.statusResult = { r30TokenlessSame }
        controller.checkServerUpdates(expectedHubGen = gen)
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r30TokenlessSame), expectedHubGen = gen)
        r30CheckGate.complete(r30FreshCompat)
        advanceUntilIdle()
        assertEquals(
            "Reconciling check() against matching tokenless status() must preserve the valid check compat token",
            "tok-r30-check",
            controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat,
        )

        // (b) P2-2: Successful preflight observing a changed running version/build followed by HTTP 400 start() must invalidate history!
        updatesApi.statusResult = { r24CandA }
        updatesApi.historyResult = { listOf(r24NewRecord) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updateHistoryStale)
        val preflightChangedRunningVersion = r24CandA.copy(version = "1.14.1-hotfix", build = 14019L)
        updatesApi.statusResult = { preflightChangedRunningVersion }
        updatesApi.historyResult = { throw java.net.SocketTimeoutException("history down") }
        updatesApi.startResult = { _, _ ->
            throw persona.core.hub.HubFailure(
                kind = persona.core.hub.HubError.Server,
                status = 400,
                code = "bad_request",
                message = "bad request",
            )
        }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r24CandA),
        )
        advanceUntilIdle()
        assertTrue(
            "Preflight observing changed running version/build before HTTP 400 start() must mark updateHistoryStale=true",
            controller.state.value.serverSettings.updateHistoryStale,
        )

        // (c) P2-3: Retrying an unrelated low-distraction failure must NOT increment notificationsRefreshVersion when quiet schedule is unchanged!
        val r30Quiet = QuietHours(enabled = true, start = "22:00", end = "07:00", tz = "UTC")
        var failLowDist = true
        val r30NotifApi = FakeDeviceSettings(
            prefsResult = {
                SpatialServerSettingsModel.demoNotificationPrefs().copy(quiet = r30Quiet)
            },
            lowDistResult = {
                if (failLowDist) throw java.net.SocketTimeoutException("low-distraction down")
                false
            },
        )
        controller.deviceSettingsOverrideForTest = r30NotifApi
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.devicePrefsFetchFailed)
        assertTrue(controller.state.value.serverSettings.lowDistractionFetchFailed)
        val versionBeforeRetry = controller.state.value.serverSettings.notificationsRefreshVersion
        failLowDist = false
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.lowDistractionFetchFailed)
        assertEquals(
            "Retrying unrelated low-distraction failure with unchanged quiet schedule must preserve unsaved quiet-hours drafts",
            versionBeforeRetry,
            controller.state.value.serverSettings.notificationsRefreshVersion,
        )

        // Round 31 regressions:
        // (a) P2-2: Multi-round reconciliation returning replacement token B in round 1 then tokenless in round 2
        // must preserve token B (NEVER restoring superseded initial token A)!
        val r31TokA = r23CompatStatus.copy(confirmClientCompat = "tok-r31-A")
        val r31TokB = r23CompatStatus.copy(confirmClientCompat = "tok-r31-B")
        val r31Tokenless = r23CompatStatus.copy(confirmClientCompat = null)
        val r31Push1 = r31Tokenless.copy(auto = true)
        val r31Push2 = r31Tokenless.copy(auto = false)
        var r31RoundCalls = 0
        updatesApi.checkResult = {
            controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r31Push1), expectedHubGen = gen)
            r31TokA
        }
        updatesApi.statusResult = {
            r31RoundCalls += 1
            if (r31RoundCalls == 1) {
                controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r31Push2), expectedHubGen = gen)
                r31TokB
            } else {
                r31Tokenless
            }
        }
        controller.checkServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(
            "Multi-round reconciliation must retain the latest matching replacement token B instead of restoring A",
            "tok-r31-B",
            controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat,
        )

        // (b) P2-3: Reopening Updates (refreshServerUpdates) with an identical tokenless status() response
        // must preserve an armed pendingCompatConfirmStatus and pendingCompatNow!
        val r31ReopenBase = r23CompatStatus.copy(
            latest = r23CompatStatus.latest!!.copy(version = "1.17.31", build = 1731L),
        )
        val r31ArmedTok = r31ReopenBase.copy(confirmClientCompat = "tok-r31-reopen")
        val r31ReopenTokenless = r31ReopenBase.copy(confirmClientCompat = null)
        updatesApi.statusResult = { r31ReopenTokenless }
        updatesApi.historyResult = { emptyList() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        updatesApi.startResult = { _, _ -> throw HubUpdateConflictException(r31ArmedTok) }
        controller.startServerUpdate(
            now = true,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(controller.state.value.serverSettings.updateStatus),
        )
        advanceUntilIdle()
        assertEquals("tok-r31-reopen", controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat)
        assertTrue(controller.state.value.serverSettings.pendingCompatNow)
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(
            "Reopening Updates with an identical tokenless status() must preserve valid compat confirmation token",
            "tok-r31-reopen",
            controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat,
        )
        assertTrue(
            "Reopening Updates with an identical tokenless status() must preserve pendingCompatNow",
            controller.state.value.serverSettings.pendingCompatNow,
        )

        // (c) P2-4 & P2-5: Route change during saveLowDistraction() must mark ONLY lowDistractionFetchFailed
        // and preserve hoisted QuietHoursDraft & notificationsRefreshVersion across subsequent retry!
        val r31LowDistGate = CompletableDeferred<Boolean>()
        val r31NotifApi = FakeDeviceSettings(
            prefsResult = { SpatialServerSettingsModel.demoNotificationPrefs().copy(quiet = r30Quiet) },
            lowDistResult = { false },
            saveLowDistHandler = { r31LowDistGate.await() },
        )
        controller.deviceSettingsOverrideForTest = r31NotifApi
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        val unsavedDraft = QuietHoursDraft(enabled = true, start = "23:30", end = "06:30")
        controller.updateQuietHoursDraft(unsavedDraft, expectedHubGen = gen)
        assertEquals(unsavedDraft, controller.state.value.serverSettings.quietHoursDraft)
        val versionBeforeRouteChange = controller.state.value.serverSettings.notificationsRefreshVersion
        controller.setLowDistractionMode(true, expectedHubGen = gen)
        runCurrent()
        controller.simulateServerSettingsRouteChangeForTest(gen)
        assertTrue(controller.state.value.serverSettings.lowDistractionFetchFailed)
        assertFalse(
            "Route change during saveLowDistraction must NOT mark devicePrefsFetchFailed",
            controller.state.value.serverSettings.devicePrefsFetchFailed,
        )
        assertFalse(
            "Route change during saveLowDistraction must NOT mark quietHoursSaveFailed",
            controller.state.value.serverSettings.quietHoursSaveFailed,
        )
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(
            "Retrying after low-distraction route change must preserve notificationsRefreshVersion",
            versionBeforeRouteChange,
            controller.state.value.serverSettings.notificationsRefreshVersion,
        )
        assertEquals(
            "Hoisted QuietHoursDraft must survive unrelated low-distraction route change & refresh",
            unsavedDraft,
            controller.state.value.serverSettings.quietHoursDraft,
        )
        // Successful saveQuietHours clears the hoisted draft cleanly!
        controller.saveQuietHours(true, "23:30", "06:30", expectedHubGen = gen)
        advanceUntilIdle()
        assertNull(
            "Successful saveQuietHours must clear the hoisted QuietHoursDraft",
            controller.state.value.serverSettings.quietHoursDraft,
        )
        assertEquals("23:30", controller.state.value.serverSettings.devicePrefs?.quiet?.start)

        // (d) P1: Candidate replacement push arriving AFTER preflight passes (in the inter-phase transition window
        // before api.start() dispatch) must be caught by the final pre-dispatch gate and abort BEFORE api.start()!
        val r31CandA = r24CandA.copy(confirmClientCompat = null, upgrade = null)
        val r31CandB = r24CandB.copy(confirmClientCompat = null, upgrade = null)
        updatesApi.statusResult = { r31CandA }
        updatesApi.historyResult = { emptyList() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val startsBeforeR31 = updatesApi.startCalls.size
        var r31PrecheckCount = 0
        updatesApi.statusResult = {
            r31PrecheckCount += 1
            if (r31PrecheckCount == 1) r31CandA else r31CandB
        }
        controller.beforeServerUpdateStartDispatchForTest = {
            controller.beforeServerUpdateStartDispatchForTest = null
            controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r31CandB), expectedHubGen = gen)
        }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r31CandA),
        )
        advanceUntilIdle()
        controller.beforeServerUpdateStartDispatchForTest = null
        assertEquals(
            "Candidate replacement push arriving AFTER preflight passes must abort BEFORE calling api.start()",
            startsBeforeR31,
            updatesApi.startCalls.size,
        )
        assertEquals("server_update_candidate_changed", controller.state.value.serverSettings.updatesError)

        // Round 32 P2 regressions:
        // (a) P2-1: Reopening with pending token A, receiving buffered push with replacement token B while loading,
        // and reconciling against an identical tokenless status() must NOT resurrect superseded token A!
        val r32Base = r23CompatStatus.copy(
            latest = r23CompatStatus.latest!!.copy(version = "1.17.32", build = 1732L),
        )
        val r32TokA = r32Base.copy(confirmClientCompat = "tok-r32-A")
        val r32TokB = r32Base.copy(confirmClientCompat = "tok-r32-B")
        val r32Tokenless = r32Base.copy(confirmClientCompat = null)
        updatesApi.statusResult = { r32Tokenless }
        updatesApi.historyResult = { emptyList() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        updatesApi.startResult = { _, _ -> throw HubUpdateConflictException(r32TokA) }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r32Tokenless),
        )
        advanceUntilIdle()
        assertEquals("tok-r32-A", controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat)
        val r32ReopenGate = CompletableDeferred<HubUpdateStatus>()
        var r32StatusCount = 0
        updatesApi.statusResult = {
            r32StatusCount += 1
            if (r32StatusCount == 1) r32ReopenGate.await() else r32Tokenless
        }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r32TokB), expectedHubGen = gen)
        r32ReopenGate.complete(r32Tokenless)
        advanceUntilIdle()
        assertNull(
            "Buffered replacement token B during reopen followed by tokenless status() must NEVER resurrect superseded token A",
            controller.state.value.serverSettings.pendingCompatConfirmStatus,
        )

        // (b) P2-2: Fresh quiet-hours draft edited after an unrelated devicePrefsFetchFailed must survive a subsequent
        // successful refresh when the server's quiet schedule is unchanged!
        val r32Quiet = QuietHours(enabled = true, start = "22:00", end = "07:00", tz = "UTC")
        var failPrefs = false
        val r32NotifApi = FakeDeviceSettings(
            prefsResult = {
                if (failPrefs) throw java.net.SocketTimeoutException("prefs blip")
                SpatialServerSettingsModel.demoNotificationPrefs().copy(quiet = r32Quiet)
            },
            lowDistResult = { false },
        )
        controller.deviceSettingsOverrideForTest = r32NotifApi
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        failPrefs = true
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.devicePrefsFetchFailed)
        val freshDraftAfterPrefsFail = QuietHoursDraft(enabled = true, start = "21:15", end = "06:45")
        controller.updateQuietHoursDraft(freshDraftAfterPrefsFail, expectedHubGen = gen)
        failPrefs = false
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.devicePrefsFetchFailed)
        assertEquals(
            "Fresh quiet-hours draft edited after unrelated devicePrefsFetchFailed must survive refresh when quiet is unchanged",
            freshDraftAfterPrefsFail,
            controller.state.value.serverSettings.quietHoursDraft,
        )

        // (c) P2-3: savePreferences() returning a changed non-null quiet schedule must immediately clear stale quietHoursDraft!
        val serverChangedQuiet = QuietHours(enabled = true, start = "20:00", end = "05:30", tz = "UTC")
        r32NotifApi.savePrefsHandler = { prefs -> prefs.copy(quiet = serverChangedQuiet) }
        controller.updateServerNotificationPrefs(input = false, done = null, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(serverChangedQuiet, controller.state.value.serverSettings.devicePrefs?.quiet)
        assertNull(
            "savePreferences() returning a changed non-null quiet schedule must reconcile and clear stale quietHoursDraft",
            controller.state.value.serverSettings.quietHoursDraft,
        )

        // Round 33 P2 regressions:
        // (a) P2-1: Editing a new quiet-hours draft after an earlier failed save must survive reopening/refreshing
        // when the server's stored quiet schedule is unchanged (while an unedited failed draft IS reset)!
        val r33Quiet = QuietHours(enabled = true, start = "22:00", end = "07:00", tz = "UTC")
        var failQuietSave = true
        val r33NotifApi = FakeDeviceSettings(
            prefsResult = { SpatialServerSettingsModel.demoNotificationPrefs().copy(quiet = r33Quiet) },
            lowDistResult = { false },
            saveQuietHandler = { q ->
                if (failQuietSave) throw java.net.SocketTimeoutException("save failed")
                q
            },
        )
        controller.deviceSettingsOverrideForTest = r33NotifApi
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        controller.saveQuietHours(true, "23:15", "06:15", expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.quietHoursSaveFailed)
        // User edits a brand-new draft after the failed save -> reopening/refreshing with unchanged server quiet preserves it!
        val newerDraftAfterFail = QuietHoursDraft(enabled = true, start = "21:45", end = "06:30")
        controller.updateQuietHoursDraft(newerDraftAfterFail, expectedHubGen = gen)
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.quietHoursSaveFailed)
        assertEquals(
            "New quiet-hours draft edited after an earlier failed save must survive refresh when server quiet is unchanged",
            newerDraftAfterFail,
            controller.state.value.serverSettings.quietHoursDraft,
        )
        // Contrast: if the user did NOT edit after a failed save, refresh reconciles and clears the failed draft!
        controller.saveQuietHours(true, "23:45", "06:00", expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.quietHoursSaveFailed)
        assertEquals("23:45", controller.state.value.serverSettings.quietHoursDraft?.start)
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertNull(
            "Unedited failed quiet-hours draft must reconcile and clear on refresh",
            controller.state.value.serverSettings.quietHoursDraft,
        )
        failQuietSave = false

        // (b) P2-2: Preflight cancellation when another client already completed the update (latest.newer=false,
        // no Install button!) must NOT display server_update_candidate_changed!
        val r33CandA = r24CandA.copy(confirmClientCompat = null, upgrade = null)
        val r33AlreadyUpdated = r33CandA.copy(
            version = "1.14.2",
            build = 1402L,
            state = "updated",
            canUpdate = false,
            latest = r33CandA.latest?.copy(newer = false),
        )
        updatesApi.statusResult = { r33CandA }
        updatesApi.historyResult = { emptyList() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        var r33StatusCalls = 0
        updatesApi.statusResult = {
            r33StatusCalls += 1
            if (r33StatusCalls == 1) {
                controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r33AlreadyUpdated), expectedHubGen = gen)
                r33CandA
            } else {
                r33AlreadyUpdated
            }
        }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r33CandA),
        )
        advanceUntilIdle()
        assertEquals("updated", controller.state.value.serverSettings.updateStatus?.state)
        assertNull(
            "Preflight abort reconciling to non-actionable updated status (latest.newer=false) must NOT show server_update_candidate_changed",
            controller.state.value.serverSettings.updatesError,
        )

        // Round 34 P2-2 regression: Stale Install callback arriving AFTER a live push replaced candidate A
        // with a hard-blocked candidate B must NOT emit server_update_candidate_changed (no Install button exists)!
        val r34HardBlockedB = r24CandB.copy(
            upgrade = HubUpgradeStatus(risk = HubUpgradeRisk.HardBlock),
            confirmClientCompat = null,
        )
        updatesApi.statusResult = { r33CandA }
        updatesApi.historyResult = { emptyList() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r34HardBlockedB), expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updatesHardBlocked)
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r33CandA),
        )
        advanceUntilIdle()
        assertNull(
            "Stale Install click after live push replaced candidate with hard-blocked status must NOT show server_update_candidate_changed",
            controller.state.value.serverSettings.updatesError,
        )

        // Round 35 P2-1 regression: A failed live push arriving AFTER a valid server_update_candidate_changed notice
        // must clear the obsolete Install instruction when the incoming status is non-actionable!
        updatesApi.statusResult = { r33CandA }
        updatesApi.historyResult = { emptyList() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r24CandB), expectedHubGen = gen)
        advanceUntilIdle()
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r33CandA),
        )
        advanceUntilIdle()
        assertEquals("server_update_candidate_changed", controller.state.value.serverSettings.updatesError)
        val failedPush = r24CandB.copy(state = "failed", canUpdate = false, error = "checksum mismatch")
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(failedPush), expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updatesStatusStale)
        assertNull(
            "Failed live push making status non-actionable must clear obsolete server_update_candidate_changed instruction",
            controller.state.value.serverSettings.updatesError,
        )

        // Round 36 P2-1 regression: Read-only settings fetches (refreshUpdates, preflight api.status(),
        // refreshPairedDevices, refreshNotifications) failing with HubFailure(delivered="unknown") must
        // report the transport/timeout error — NEVER "settings_err_uncertain" or chat "hub_err_unknown",
        // while actual write mutations still map delivered="unknown" to "settings_err_uncertain"!
        val readUnknownTimeout = persona.core.hub.HubFailure(
            kind = persona.core.hub.HubError.Timeout,
            message = "read timed out",
            delivered = "unknown",
        )
        val readUnknownTransport = persona.core.hub.HubFailure(
            kind = persona.core.hub.HubError.Transport,
            message = "socket closed",
            delivered = "unknown",
        )
        val readUnknownUnreachable = persona.core.hub.HubFailure(
            kind = persona.core.hub.HubError.Unreachable,
            message = "host unreachable",
            delivered = "unknown",
        )
        // (1) refreshUpdates read failure -> "hub_err_timeout"
        updatesApi.statusResult = { throw readUnknownTimeout }
        updatesApi.historyResult = { emptyList() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(
            "Read-only refreshUpdates with delivered=unknown must map to hub_err_timeout, not settings_err_uncertain",
            "hub_err_timeout",
            controller.state.value.serverSettings.updatesError,
        )
        // (2) startServerUpdate preflight api.status() read failure (api.start() never called!) -> "hub_err_transport"
        updatesApi.statusResult = { r33CandA }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        var r36StartDispatched = false
        updatesApi.statusResult = { throw readUnknownTransport }
        updatesApi.startResult = { _, _ ->
            r36StartDispatched = true
            r33CandA
        }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r33CandA),
        )
        advanceUntilIdle()
        assertFalse("Preflight failure must abort before api.start()", r36StartDispatched)
        assertEquals(
            "Read-only preflight status() failure with delivered=unknown must map to hub_err_transport, not settings_err_uncertain",
            "hub_err_transport",
            controller.state.value.serverSettings.updatesError,
        )
        // (3) Contrast: actual post-dispatch api.start() write failure with delivered="unknown" -> "settings_err_uncertain"
        updatesApi.statusResult = { r33CandA }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        updatesApi.startResult = { _, _ -> throw readUnknownTimeout }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r33CandA),
        )
        advanceUntilIdle()
        assertEquals(
            "Actual api.start() write failure with delivered=unknown must still map to settings_err_uncertain",
            "settings_err_uncertain",
            controller.state.value.serverSettings.updatesError,
        )
        // (4) refreshPairedDevices & refreshNotifications read failures -> transport errors, NEVER settings_err_uncertain
        val r36DeviceApi = FakeDeviceSettings(
            devicesResult = { throw readUnknownUnreachable },
            prefsResult = { throw readUnknownTimeout },
            lowDistResult = { throw readUnknownTransport },
            saveLowDistHandler = { throw readUnknownTimeout },
        )
        controller.deviceSettingsOverrideForTest = r36DeviceApi
        controller.refreshPairedDevices(expectedHubGen = gen)
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("hub_err_unreachable", controller.state.value.serverSettings.devicesError)
        assertEquals("hub_err_timeout", controller.state.value.serverSettings.devicePrefsFetchError)
        assertEquals("hub_err_transport", controller.state.value.serverSettings.lowDistractionFetchError)
        // (5) Contrast: setLowDistraction write failure with delivered="unknown" -> "settings_err_uncertain"
        val r36ReadyNotifApi = FakeDeviceSettings(
            prefsResult = { SpatialServerSettingsModel.demoNotificationPrefs() },
            lowDistResult = { false },
            saveLowDistHandler = { throw readUnknownTimeout },
        )
        controller.deviceSettingsOverrideForTest = r36ReadyNotifApi
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        controller.setLowDistractionMode(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(
            "Actual setLowDistraction write failure with delivered=unknown must still map to settings_err_uncertain",
            "settings_err_uncertain",
            controller.state.value.serverSettings.lowDistractionError,
        )

        // Round 37 regressions:
        // (a) P2-1: A hard-block push arriving after compatibility confirmation is accepted but before api.start()
        // executes MUST abort before dispatch and surface the hard-block state without sending the obsolete token!
        val r37CompatStatus = r23CompatStatus.copy(confirmClientCompat = "tok-r37-compat")
        val r37HardBlockPush = r37CompatStatus.copy(
            upgrade = HubUpgradeStatus(risk = HubUpgradeRisk.HardBlock),
            confirmClientCompat = null,
        )
        updatesApi.statusResult = { r37CompatStatus }
        updatesApi.historyResult = { emptyList() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("tok-r37-compat", controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat)
        var r37StartDispatched = false
        updatesApi.startResult = { _, _ ->
            r37StartDispatched = true
            r37CompatStatus
        }
        updatesApi.statusResult = { r37HardBlockPush }
        controller.beforeServerUpdateStartDispatchForTest = {
            controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r37HardBlockPush), expectedHubGen = gen)
        }
        try {
            controller.confirmClientCompatUpdate(
                expectedConfirmToken = "tok-r37-compat",
                expectedHubGen = gen,
            )
            advanceUntilIdle()
        } finally {
            controller.beforeServerUpdateStartDispatchForTest = null
        }
        assertFalse(
            "Hard-block push before api.start() on compatibility confirmation must abort without calling api.start()",
            r37StartDispatched,
        )
        assertTrue(
            "Aborted compatibility confirmation must reconcile and surface updatesHardBlocked=true",
            controller.state.value.serverSettings.updatesHardBlocked,
        )
        assertNull(controller.state.value.serverSettings.pendingCompatConfirmStatus)
        assertNull(controller.state.value.serverSettings.updatesError)

        // (b) P2-2: Route change interrupting an in-flight paired-devices refresh with cached devices
        // must surface devicesError="hub_err_transport" instead of silently leaving stale data with no error!
        val r37CachedDevices = SpatialServerSettingsModel.demoPairedDevices()
        val r37RefreshGate = CompletableDeferred<PairedDevices>()
        var r37ListCallCount = 0
        val r37DevicesApi = FakeDeviceSettings(
            devicesResult = {
                r37ListCallCount += 1
                if (r37ListCallCount == 1) r37CachedDevices else r37RefreshGate.await()
            },
        )
        controller.deviceSettingsOverrideForTest = r37DevicesApi
        controller.refreshPairedDevices(expectedHubGen = gen)
        advanceUntilIdle()
        assertNotNull(controller.state.value.serverSettings.pairedDevices)
        assertNull(controller.state.value.serverSettings.devicesError)
        // Start a refresh that hangs, then simulate a route change mid-refresh:
        controller.refreshPairedDevices(expectedHubGen = gen)
        runCurrent()
        assertTrue(controller.state.value.serverSettings.devicesLoading)
        controller.simulateServerSettingsRouteChangeForTest(gen)
        assertFalse(controller.state.value.serverSettings.devicesLoading)
        assertNotNull(controller.state.value.serverSettings.pairedDevices)
        assertEquals(
            "Route change cancelling an in-flight paired-devices refresh must record hub_err_transport so stale data is flagged",
            "hub_err_transport",
            controller.state.value.serverSettings.devicesError,
        )
        r37RefreshGate.complete(r37CachedDevices)
        advanceUntilIdle()

        // Round 38 & Round 39 regressions:
        // (a) P2-1 / R39 P2-3: Withdrawn compatibility warning (upgrade becomes null) before api.start() on an eligible
        // newer-release confirmed start MUST reach the pre-dispatch hook and abort without dispatching the obsolete token!
        val r38CompatEligible = r37CompatStatus.copy(confirmClientCompat = "tok-r38-withdrawn")
        val r38WithdrawnPush = r38CompatEligible.copy(upgrade = null, confirmClientCompat = null)
        updatesApi.statusResult = { r38CompatEligible }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("tok-r38-withdrawn", controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat)
        var r38HookFired = 0
        var r38StartCount = 0
        updatesApi.startResult = { _, _ ->
            r38StartCount += 1
            r38WithdrawnPush
        }
        var r38StatusCalls = 0
        updatesApi.statusResult = {
            r38StatusCalls += 1
            if (r38StatusCalls == 1) r38CompatEligible else r38WithdrawnPush
        }
        controller.beforeServerUpdateStartDispatchForTest = {
            r38HookFired += 1
            controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r38WithdrawnPush), expectedHubGen = gen)
        }
        try {
            controller.confirmClientCompatUpdate(expectedConfirmToken = "tok-r38-withdrawn", expectedHubGen = gen)
            advanceUntilIdle()
        } finally {
            controller.beforeServerUpdateStartDispatchForTest = null
        }
        assertEquals(
            "Eligible confirmed start must reach the pre-dispatch hook before aborting on withdrawn warning",
            1,
            r38HookFired,
        )
        assertEquals(
            "Withdrawn compatibility warning before api.start() must abort without dispatching obsolete token",
            0,
            r38StartCount,
        )

        // (b) P2-2 + R39 P2-1: Both in-flight pushes AND stale pre-click Install callbacks must abort before api.start()
        // when same-release compatibility impact worsens (1 -> 3) OR a confirmation token is introduced/replaced!
        val r38Impact1 = r33CandA.copy(
            latest = r33CandA.latest?.copy(version = "1.14.38", build = 1438L),
            upgrade = HubUpgradeStatus(
                risk = HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 1,
            ),
            confirmClientCompat = null,
        )
        val r38Impact3 = r38Impact1.copy(
            upgrade = HubUpgradeStatus(
                risk = HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 3,
            ),
        )
        updatesApi.statusResult = { r38Impact1 }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val staleImpact1Fingerprint = SpatialServerSettingsModel.candidateFingerprint(r38Impact1)
        // Push worsens impact BEFORE the stale Install callback fires!
        var r39PreflightCalls = 0
        updatesApi.statusResult = {
            r39PreflightCalls += 1
            r38Impact3
        }
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r38Impact3), expectedHubGen = gen)
        advanceUntilIdle()
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = staleImpact1Fingerprint,
        )
        advanceUntilIdle()
        assertEquals(
            "Stale Install callback after pre-click impact increase (1 -> 3) must abort before preflight status() call",
            0,
            r39PreflightCalls,
        )
        assertEquals(
            "Stale Install callback after pre-click impact increase (1 -> 3) must abort without calling api.start()",
            0,
            r38StartCount,
        )
        assertEquals("server_update_candidate_changed", controller.state.value.serverSettings.updatesError)

        // Push introduces a confirmation token AND is followed by a matching tokenless push BEFORE a stale tokenless
        // Install callback fires -> preserved token MUST stay on updateStatus so stale callback STILL aborts!
        val r40TokenBearingPush = r38Impact1.copy(confirmClientCompat = "tok-r40-new")
        val r40TokenlessSamePush = r38Impact1.copy(confirmClientCompat = null)
        updatesApi.statusResult = { r40TokenlessSamePush }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val staleTokenlessFingerprint = SpatialServerSettingsModel.candidateFingerprint(r40TokenlessSamePush)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r40TokenBearingPush), expectedHubGen = gen)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r40TokenlessSamePush), expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("tok-r40-new", controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat)
        assertEquals("tok-r40-new", controller.state.value.serverSettings.updateStatus?.confirmClientCompat)
        var r40PreflightCalls = 0
        updatesApi.statusResult = {
            r40PreflightCalls += 1
            r40TokenlessSamePush
        }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = staleTokenlessFingerprint,
        )
        advanceUntilIdle()
        assertEquals(
            "Stale tokenless Install callback after token-bearing + tokenless push must abort before preflight",
            0,
            r40PreflightCalls,
        )
        assertEquals(
            "Stale tokenless Install callback after token-bearing + tokenless push must NOT call api.start()",
            0,
            r38StartCount,
        )
        assertEquals(
            "Preserved pending confirmation warning must survive rejected stale Install callback",
            "tok-r40-new",
            controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat,
        )

        // Round 41 P2-1 regression: In-flight refresh receiving a token-bearing push followed by a matching tokenless
        // push that reconciles to a tokenless actionable candidate must FAIL CLOSED (updatesStatusStale=true) so a
        // stale pre-push tokenless Install callback can NEVER pass validation and reach api.start()!
        updatesApi.statusResult = { r33CandA }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        updatesApi.statusResult = { r40TokenlessSamePush }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertNull(controller.state.value.serverSettings.pendingCompatConfirmStatus)
        val r41RefreshGate = CompletableDeferred<HubUpdateStatus>()
        var r41StatusCalls = 0
        updatesApi.statusResult = {
            r41StatusCalls += 1
            if (r41StatusCalls == 1) r41RefreshGate.await() else r40TokenlessSamePush
        }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        assertTrue(controller.state.value.serverSettings.updatesLoading)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r40TokenBearingPush), expectedHubGen = gen)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r40TokenlessSamePush), expectedHubGen = gen)
        r41RefreshGate.complete(r40TokenlessSamePush)
        advanceUntilIdle()
        assertTrue(
            "In-flight burst that drops a pushed compat confirmation token on an actionable candidate must mark updatesStatusStale=true",
            controller.state.value.serverSettings.updatesStatusStale,
        )
        assertEquals("server_update_sync_stale", controller.state.value.serverSettings.updatesError)
        assertNull(controller.state.value.serverSettings.pendingCompatConfirmStatus)
        var r41PreflightCalls = 0
        updatesApi.statusResult = {
            r41PreflightCalls += 1
            r40TokenlessSamePush
        }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = staleTokenlessFingerprint,
        )
        advanceUntilIdle()
        assertEquals("Stale tokenless Install callback after lost-token burst must not call preflight status()", 0, r41PreflightCalls)
        assertEquals("Stale tokenless Install callback after lost-token burst must not call api.start()", 0, r38StartCount)

        // Round 42 P2-1 regression: A subsequent idle matching tokenless push MUST NOT clear the lost-token stale guard!
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r40TokenlessSamePush), expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "Subsequent matching tokenless push must preserve updatesStatusStale=true after lost-token burst",
            controller.state.value.serverSettings.updatesStatusStale,
        )
        assertEquals("server_update_sync_stale", controller.state.value.serverSettings.updatesError)
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = staleTokenlessFingerprint,
        )
        advanceUntilIdle()
        assertEquals("Stale tokenless Install callback after subsequent idle tokenless push must not call preflight", 0, r41PreflightCalls)
        assertEquals("Stale tokenless Install callback after subsequent idle tokenless push must not call api.start()", 0, r38StartCount)

        // Round 42 P2-2 regression: Armed confirmation BEFORE refresh + two matching tokenless pushes during refresh
        // must fail closed (updatesStatusStale=true) instead of committing actionable tokenless status!
        updatesApi.statusResult = { r40TokenBearingPush }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("tok-r40-new", controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat)
        val r42TokenlessBurstGate = CompletableDeferred<HubUpdateStatus>()
        var r42BurstStatusCalls = 0
        updatesApi.statusResult = {
            r42BurstStatusCalls += 1
            if (r42BurstStatusCalls == 1) r42TokenlessBurstGate.await() else r40TokenlessSamePush
        }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        assertTrue(controller.state.value.serverSettings.updatesLoading)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r40TokenlessSamePush), expectedHubGen = gen)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r40TokenlessSamePush), expectedHubGen = gen)
        r42TokenlessBurstGate.complete(r40TokenlessSamePush)
        advanceUntilIdle()
        assertTrue(
            "Two matching tokenless pushes discarding an armed confirmation during refresh must fail closed (updatesStatusStale=true)",
            controller.state.value.serverSettings.updatesStatusStale,
        )
        assertEquals("server_update_sync_stale", controller.state.value.serverSettings.updatesError)
        assertNull(controller.state.value.serverSettings.pendingCompatConfirmStatus)
        var r42PostBurstPreflight = 0
        updatesApi.statusResult = {
            r42PostBurstPreflight += 1
            r40TokenlessSamePush
        }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = staleTokenlessFingerprint,
        )
        advanceUntilIdle()
        assertEquals("Stale tokenless Install callback after armed-token multi-push burst must not call preflight", 0, r42PostBurstPreflight)
        assertEquals("Stale tokenless Install callback after armed-token multi-push burst must not call api.start()", 0, r38StartCount)

        // Round 43 P2-1 regressions: Manual checkServerUpdates() AND setServerAutoUpdate() with an armed confirmation
        // + two matching tokenless pushes + tokenless reconciliation MUST fail closed (updatesStatusStale=true)!
        // (i) checkServerUpdates():
        updatesApi.statusResult = { r40TokenBearingPush }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("tok-r40-new", controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat)
        val r43CheckGate = CompletableDeferred<HubUpdateStatus>()
        updatesApi.checkResult = { _ -> r43CheckGate.await() }
        updatesApi.statusResult = { r40TokenlessSamePush }
        controller.checkServerUpdates(expectedHubGen = gen)
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r40TokenlessSamePush), expectedHubGen = gen)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r40TokenlessSamePush), expectedHubGen = gen)
        r43CheckGate.complete(r40TokenlessSamePush)
        advanceUntilIdle()
        assertTrue(
            "Manual checkServerUpdates losing armed confirmation to tokenless multi-push burst must mark updatesStatusStale=true",
            controller.state.value.serverSettings.updatesStatusStale,
        )
        assertEquals("server_update_sync_stale", controller.state.value.serverSettings.updatesError)
        var r43PreflightCalls = 0
        updatesApi.statusResult = {
            r43PreflightCalls += 1
            r40TokenlessSamePush
        }
        controller.startServerUpdate(now = false, expectedHubGen = gen, expectedCandidate = staleTokenlessFingerprint)
        advanceUntilIdle()
        assertEquals(0, r43PreflightCalls)
        assertEquals(0, r38StartCount)

        // (ii) setServerAutoUpdate():
        updatesApi.statusResult = { r40TokenBearingPush }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("tok-r40-new", controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat)
        val r43AutoGate = CompletableDeferred<HubUpdateStatus>()
        val r43TokenlessAutoOn = r40TokenlessSamePush.copy(auto = true)
        updatesApi.settingsResult = { _ -> r43AutoGate.await() }
        updatesApi.statusResult = { r43TokenlessAutoOn }
        controller.setServerAutoUpdate(enabled = true, expectedHubGen = gen)
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r43TokenlessAutoOn), expectedHubGen = gen)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r43TokenlessAutoOn), expectedHubGen = gen)
        r43AutoGate.complete(r43TokenlessAutoOn)
        advanceUntilIdle()
        assertTrue(
            "setServerAutoUpdate losing armed confirmation to tokenless multi-push burst must mark updatesStatusStale=true",
            controller.state.value.serverSettings.updatesStatusStale,
        )
        assertEquals("server_update_sync_stale", controller.state.value.serverSettings.updatesError)
        updatesApi.statusResult = {
            r43PreflightCalls += 1
            r43TokenlessAutoOn
        }
        controller.startServerUpdate(now = false, expectedHubGen = gen, expectedCandidate = staleTokenlessFingerprint)
        advanceUntilIdle()
        assertEquals(0, r43PreflightCalls)
        assertEquals(0, r38StartCount)

        // Round 43 P2-2 regression: Failed refresh / reconciliation timeout MUST preserve token-loss protection
        // against a subsequent idle matching tokenless push!
        updatesApi.statusResult = { r40TokenBearingPush }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("tok-r40-new", controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat)
        updatesApi.statusResult = { throw java.net.SocketTimeoutException("refresh timed out") }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updatesStatusStale)
        // Subsequent matching idle tokenless push MUST keep updatesStatusStale=true and block stale Install callback!
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r40TokenlessSamePush), expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "Idle matching tokenless push after failed refresh of a token-bearing candidate must keep updatesStatusStale=true",
            controller.state.value.serverSettings.updatesStatusStale,
        )
        assertEquals("server_update_sync_stale", controller.state.value.serverSettings.updatesError)
        updatesApi.statusResult = {
            r43PreflightCalls += 1
            r40TokenlessSamePush
        }
        controller.startServerUpdate(now = false, expectedHubGen = gen, expectedCandidate = staleTokenlessFingerprint)
        advanceUntilIdle()
        assertEquals("Stale Install callback after failed refresh + idle tokenless push must not call preflight", 0, r43PreflightCalls)
        assertEquals("Stale Install callback after failed refresh + idle tokenless push must not call api.start()", 0, r38StartCount)

        // Round 44 P2-1/P2-2/P2-3 regressions:
        // (i) P2-1: Non-confirmable token-bearing HTTP response (state="checking") + buffered tokenless push +
        // reconciliation timeout MUST retain token protection against a subsequent idle tokenless push!
        updatesApi.statusResult = { r33CandA }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val r44CheckingWithToken = r40TokenBearingPush.copy(state = "checking")
        val r44InitGate = CompletableDeferred<HubUpdateStatus>()
        var r44Calls = 0
        updatesApi.statusResult = {
            r44Calls += 1
            if (r44Calls == 1) r44InitGate.await() else throw java.net.SocketTimeoutException("reconcile timeout")
        }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r40TokenlessSamePush), expectedHubGen = gen)
        r44InitGate.complete(r44CheckingWithToken)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updatesStatusStale)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r40TokenlessSamePush), expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "Token observed on non-confirmable checking HTTP response must keep subsequent idle tokenless push stale",
            controller.state.value.serverSettings.updatesStatusStale,
        )
        var r44Preflight = 0
        updatesApi.statusResult = {
            r44Preflight += 1
            r40TokenlessSamePush
        }
        val startsBeforeR44P1 = updatesApi.startCalls.size
        controller.startServerUpdate(now = false, expectedHubGen = gen, expectedCandidate = staleTokenlessFingerprint)
        advanceUntilIdle()
        assertEquals(0, r44Preflight)
        assertEquals(startsBeforeR44P1, updatesApi.startCalls.size)

        // (ii) P2-2: Dismissed armed warning -> Install receives tokenless preflight + HTTP 400 must mark updatesStatusStale=true!
        updatesApi.statusResult = { r40TokenBearingPush }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        controller.dismissClientCompatConfirmation(expectedHubGen = gen, expectedConfirmToken = "tok-r40-new")
        assertNull(controller.state.value.serverSettings.pendingCompatConfirmStatus)
        val fpWithDismissedTok = SpatialServerSettingsModel.candidateFingerprint(r40TokenBearingPush)
        updatesApi.statusResult = { r40TokenlessSamePush }
        updatesApi.startResult = { _, _ ->
            throw persona.core.hub.HubFailure(
                kind = persona.core.hub.HubError.Server,
                status = 400,
                code = "bad_request",
                message = "bad request",
            )
        }
        controller.startServerUpdate(now = false, expectedHubGen = gen, expectedCandidate = fpWithDismissedTok)
        advanceUntilIdle()
        assertTrue(
            "Definitive HTTP 400 committing tokenless preflight for a token-required candidate must mark updatesStatusStale=true",
            controller.state.value.serverSettings.updatesStatusStale,
        )
        updatesApi.statusResult = {
            r44Preflight += 1
            r40TokenlessSamePush
        }
        val startsBeforeR44P2 = updatesApi.startCalls.size
        controller.startServerUpdate(now = false, expectedHubGen = gen, expectedCandidate = staleTokenlessFingerprint)
        advanceUntilIdle()
        assertEquals(0, r44Preflight)
        assertEquals(startsBeforeR44P2, updatesApi.startCalls.size)

        // (iii) P2-3: Error-bearing 409 for candidate B must NOT clear token-loss protection for candidate A!
        updatesApi.statusResult = { r40TokenBearingPush }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val r44ErrorBearing409B = r40TokenlessSamePush.copy(
            latest = r40TokenlessSamePush.latest?.copy(version = "1.14.9", build = 1409L),
            error = "failed update",
        )
        assertTrue(SpatialServerSettingsModel.isFailedStatus(r44ErrorBearing409B))
        updatesApi.startResult = { _, _ -> throw HubUpdateConflictException(r44ErrorBearing409B) }
        controller.confirmClientCompatUpdate(expectedConfirmToken = "tok-r40-new", expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updatesStatusStale)
        // Idle tokenless push for candidate A arrives next -> MUST stay stale!
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r40TokenlessSamePush), expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "Error-bearing 409 for candidate B must NOT clear token-loss protection for candidate A",
            controller.state.value.serverSettings.updatesStatusStale,
        )
        updatesApi.statusResult = {
            r44Preflight += 1
            r40TokenlessSamePush
        }
        val startsBeforeR44P3 = updatesApi.startCalls.size
        controller.startServerUpdate(now = false, expectedHubGen = gen, expectedCandidate = staleTokenlessFingerprint)
        advanceUntilIdle()
        assertEquals(0, r44Preflight)
        assertEquals(startsBeforeR44P3, updatesApi.startCalls.size)

        // Round 45 P2-1 & P2-2 regressions:
        // (i) P2-1: Repeated in-progress "checking" status without token (push or HTTP) must NOT clear tokenRequiredCandidates!
        updatesApi.statusResult = { r33CandA }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val r45CheckingTokenless = r40TokenlessSamePush.copy(state = "checking")
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r44CheckingWithToken), expectedHubGen = gen)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r45CheckingTokenless), expectedHubGen = gen)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r40TokenlessSamePush), expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "Repeated tokenless checking push must NOT clear tokenRequiredCandidates before actionable tokenless push",
            controller.state.value.serverSettings.updatesStatusStale,
        )
        val startsBeforeR45P1 = updatesApi.startCalls.size
        controller.startServerUpdate(now = false, expectedHubGen = gen, expectedCandidate = staleTokenlessFingerprint)
        advanceUntilIdle()
        assertEquals(startsBeforeR45P1, updatesApi.startCalls.size)
        // Same check over HTTP refresh:
        updatesApi.statusResult = { r33CandA }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        updatesApi.statusResult = { r44CheckingWithToken }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        updatesApi.statusResult = { r45CheckingTokenless }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        updatesApi.statusResult = { r40TokenlessSamePush }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "Repeated tokenless checking HTTP refresh must NOT clear tokenRequiredCandidates before actionable tokenless refresh",
            controller.state.value.serverSettings.updatesStatusStale,
        )
        val startsBeforeR45Http = updatesApi.startCalls.size
        controller.startServerUpdate(now = false, expectedHubGen = gen, expectedCandidate = staleTokenlessFingerprint)
        advanceUntilIdle()
        assertEquals(startsBeforeR45Http, updatesApi.startCalls.size)

        // (ii) P2-2: Pending cancelServerUpdate for update A must abort before api.cancel() when A fails and update B
        // starts downloading before the cancel coroutine dispatches!
        val r45DownloadingA = r33CandA.copy(state = "downloading", canCancel = true)
        val r45FailedA = r33CandA.copy(state = "failed", canCancel = false, error = "checksum failed")
        val r45DownloadingB = r24CandB.copy(state = "downloading", canCancel = true)
        updatesApi.statusResult = { r45DownloadingA }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        var r45CancelCalls = 0
        updatesApi.cancelResult = {
            r45CancelCalls += 1
            r45DownloadingB
        }
        updatesApi.statusResult = { r45DownloadingB }
        controller.cancelServerUpdate(expectedHubGen = gen)
        // Before cancel coroutine dispatches, A fails and replacement update B starts downloading!
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r45FailedA), expectedHubGen = gen)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r45DownloadingB), expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(
            "Pending cancel for update A must abort before api.cancel() when replacement update B took over before dispatch",
            0,
            r45CancelCalls,
        )
        assertEquals(
            "Aborted cancel must reconcile to replacement update B",
            r45DownloadingB.latest?.version,
            controller.state.value.serverSettings.updateStatus?.latest?.version,
        )

        // Round 46 P2-1/P2-2/P2-3 regressions:
        // (i) P2-1: staging & applying phases (tokenless, canUpdate=false) MUST NOT clear tokenRequiredCandidates!
        for (midPhase in listOf("staging", "applying")) {
            updatesApi.statusResult = { r33CandA }
            controller.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            val midStatus = r40TokenlessSamePush.copy(state = midPhase, canUpdate = false)
            controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r44CheckingWithToken), expectedHubGen = gen)
            controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(midStatus), expectedHubGen = gen)
            controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r40TokenlessSamePush), expectedHubGen = gen)
            advanceUntilIdle()
            assertTrue(
                "Tokenless $midPhase push must NOT clear tokenRequiredCandidates before available push",
                controller.state.value.serverSettings.updatesStatusStale,
            )
            val startsBeforeMid = updatesApi.startCalls.size
            controller.startServerUpdate(now = false, expectedHubGen = gen, expectedCandidate = staleTokenlessFingerprint)
            advanceUntilIdle()
            assertEquals(startsBeforeMid, updatesApi.startCalls.size)
        }

        // (ii) P2-2: Pending cancelServerUpdate must abort when same release transitions from attempt-a to attempt-b!
        val attemptA = r45DownloadingA.copy(
            upgrade = HubUpgradeStatus(
                candidateId = persona.core.contracts.generated.HubUpgradeCandidateID("release-1402"),
                attempt = persona.core.contracts.generated.HubUpgradeAttempt(
                    id = persona.core.contracts.generated.HubUpgradeAttemptID("attempt-a"),
                ),
            ),
        )
        val attemptB = attemptA.copy(
            upgrade = HubUpgradeStatus(
                candidateId = persona.core.contracts.generated.HubUpgradeCandidateID("release-1402"),
                attempt = persona.core.contracts.generated.HubUpgradeAttempt(
                    id = persona.core.contracts.generated.HubUpgradeAttemptID("attempt-b"),
                ),
            ),
        )
        updatesApi.statusResult = { attemptA }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        var r46CancelCalls = 0
        updatesApi.cancelResult = {
            r46CancelCalls += 1
            attemptB
        }
        updatesApi.statusResult = { attemptB }
        controller.cancelServerUpdate(
            expectedHubGen = gen,
            expectedTarget = SpatialServerSettingsModel.cancelTarget(attemptA),
        )
        // Replacement attempt-b for the SAME release arrives before cancel dispatches:
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(attemptB), expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(
            "Pending cancel targeting attempt-a must abort before api.cancel() when attempt-b replaces it",
            0,
            r46CancelCalls,
        )
        assertEquals(
            "attempt-b",
            controller.state.value.serverSettings.updateStatus?.upgrade?.attempt?.id?.raw,
        )

        // (iii) P2-3: Stale Cancel callback captured for release A invoked AFTER A failed and release B began downloading
        // must be rejected via expectedTarget without calling api.cancel()!
        val staleCancelTargetA = SpatialServerSettingsModel.cancelTarget(r45DownloadingA)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r45FailedA), expectedHubGen = gen)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r45DownloadingB), expectedHubGen = gen)
        advanceUntilIdle()
        controller.cancelServerUpdate(expectedHubGen = gen, expectedTarget = staleCancelTargetA)
        advanceUntilIdle()
        assertEquals(
            "Stale Cancel callback captured for release A must NOT cancel replacement downloading release B",
            0,
            r46CancelCalls,
        )

        // Round 47 P2-1/P2-2/P2-3 regressions:
        // (i) P2-1: Intermediate latest.newer=false status MUST NOT clear monotonic hub-gen tokenRequiredCandidates!
        val r47UniqueBase = r40TokenlessSamePush.copy(
            latest = r40TokenlessSamePush.latest?.copy(version = "1.20.0", build = 2000L),
        )
        val r47WithToken = r47UniqueBase.copy(confirmClientCompat = "tok-r47-mono")
        val r47NotNewer = r47UniqueBase.copy(latest = r47UniqueBase.latest?.copy(newer = false))
        val r47TokenlessFp = SpatialServerSettingsModel.candidateFingerprint(r47UniqueBase)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r47WithToken), expectedHubGen = gen)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r47NotNewer), expectedHubGen = gen)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r47UniqueBase), expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "Intermediate latest.newer=false push must NOT clear tokenRequiredCandidates when identical actionable candidate returns tokenless",
            controller.state.value.serverSettings.updatesStatusStale,
        )
        val startsBeforeR47P1 = updatesApi.startCalls.size
        controller.startServerUpdate(now = false, expectedHubGen = gen, expectedCandidate = r47TokenlessFp)
        advanceUntilIdle()
        assertEquals(startsBeforeR47P1, updatesApi.startCalls.size)

        // (ii) P2-2: cancelTarget() preserves upgrade.candidateId even when latest is absent or newer=false!
        val r47DownloadCandA = r45DownloadingA.copy(
            latest = null,
            upgrade = HubUpgradeStatus(
                candidateId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-A"),
            ),
        )
        val r47DownloadCandB = r45DownloadingA.copy(
            latest = null,
            upgrade = HubUpgradeStatus(
                candidateId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-B"),
            ),
        )
        assertTrue(
            "cancelTarget must distinguish candidateId even when latest is null",
            SpatialServerSettingsModel.cancelTarget(r47DownloadCandA) != SpatialServerSettingsModel.cancelTarget(r47DownloadCandB),
        )
        updatesApi.statusResult = { r47DownloadCandA }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        var r47CancelCalls = 0
        updatesApi.cancelResult = {
            r47CancelCalls += 1
            r47DownloadCandB
        }
        updatesApi.statusResult = { r47DownloadCandB }
        controller.cancelServerUpdate(
            expectedHubGen = gen,
            expectedTarget = SpatialServerSettingsModel.cancelTarget(r47DownloadCandA),
        )
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r47DownloadCandB), expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("Pending cancel for cand-A (latest=null) must abort before api.cancel() when cand-B replaces it", 0, r47CancelCalls)
        // Stale Cancel callback carrying cand-A's target after cand-B is active must also be rejected:
        controller.cancelServerUpdate(
            expectedHubGen = gen,
            expectedTarget = SpatialServerSettingsModel.cancelTarget(r47DownloadCandA),
        )
        advanceUntilIdle()
        assertEquals("Stale Cancel callback for cand-A (latest=null) must NOT cancel cand-B", 0, r47CancelCalls)

        // (iii) P2-3: Stale compatibility confirmation carrying same token but outdated impact (1 -> 3) must be rejected!
        val r47Impact1Tok = r47UniqueBase.copy(
            upgrade = HubUpgradeStatus(
                risk = HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 1,
            ),
            confirmClientCompat = "tok-r47-same",
        )
        val r47Impact3SameTok = r47UniqueBase.copy(
            upgrade = HubUpgradeStatus(
                risk = HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 3,
            ),
            confirmClientCompat = "tok-r47-same",
        )
        updatesApi.statusResult = { r47Impact1Tok }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val staleConfirmFp1 = SpatialServerSettingsModel.candidateFingerprint(r47Impact1Tok)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r47Impact3SameTok), expectedHubGen = gen)
        advanceUntilIdle()
        val startsBeforeStaleConfirm = updatesApi.startCalls.size
        controller.confirmClientCompatUpdate(
            expectedConfirmToken = "tok-r47-same",
            expectedHubGen = gen,
            expectedCandidate = staleConfirmFp1,
        )
        advanceUntilIdle()
        assertEquals(
            "Stale confirmation callback carrying same token with outdated impact (1 -> 3) must NOT call api.start()",
            startsBeforeStaleConfirm,
            updatesApi.startCalls.size,
        )
        // Also verify stale Dismiss callback with outdated impact does NOT dismiss the worsened warning:
        controller.dismissClientCompatConfirmation(
            expectedHubGen = gen,
            expectedConfirmToken = "tok-r47-same",
            expectedCandidate = staleConfirmFp1,
        )
        assertNotNull(
            "Stale Dismiss callback with outdated impact (1 -> 3) must NOT dismiss worsened warning",
            controller.state.value.serverSettings.pendingCompatConfirmStatus,
        )

        // Also verify in-flight pre-dispatch hook aborts when impact worsens mid-flight (distinct release from tok-r40-new):
        val r39MidImpact1 = r38Impact1.copy(
            latest = r38Impact1.latest!!.copy(version = "1.14.39", build = 1439L),
        )
        val r39MidImpact3 = r38Impact3.copy(
            latest = r39MidImpact1.latest,
        )
        updatesApi.statusResult = { r33CandA }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        updatesApi.statusResult = { r39MidImpact1 }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertNull(
            "Precondition: pendingCompatConfirmStatus must be null so unscoped start reaches pre-dispatch hook",
            controller.state.value.serverSettings.pendingCompatConfirmStatus,
        )
        assertFalse(controller.state.value.serverSettings.updatesStatusStale)
        var r39MidFlightHookFired = 0
        val startsBeforeR39MidFlight = updatesApi.startCalls.size
        updatesApi.statusResult = { r39MidImpact1 }
        controller.beforeServerUpdateStartDispatchForTest = {
            r39MidFlightHookFired += 1
            updatesApi.statusResult = { r39MidImpact3 }
            controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r39MidImpact3), expectedHubGen = gen)
        }
        try {
            controller.startServerUpdate(
                now = false,
                expectedHubGen = gen,
                expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r39MidImpact1),
            )
            advanceUntilIdle()
        } finally {
            controller.beforeServerUpdateStartDispatchForTest = null
        }
        assertEquals(
            "Unscoped start for matching r39MidImpact1 must actually reach the pre-dispatch hook",
            1,
            r39MidFlightHookFired,
        )
        assertEquals(
            "Unscoped start must abort before api.start() when same-release compatibility impact worsens mid-flight",
            startsBeforeR39MidFlight,
            updatesApi.startCalls.size,
        )
        assertEquals(
            "Aborted mid-flight start must reconcile updateStatus to worsened newlyIncompatibleCount=3",
            3,
            controller.state.value.serverSettings.updateStatus?.upgrade?.newlyIncompatibleCount,
        )

        // (c) R39 P2-2: Stale dismissal callback carrying warning A's token must NOT dismiss or suppress replacement warning B!
        val r39WarnA = r37CompatStatus.copy(confirmClientCompat = "tok-r39-warn-A")
        val r39WarnB = r37CompatStatus.copy(confirmClientCompat = "tok-r39-warn-B")
        updatesApi.statusResult = { r39WarnA }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("tok-r39-warn-A", controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat)
        // Server pushes replacement warning B before stale dismiss callback from A runs:
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r39WarnB), expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("tok-r39-warn-B", controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat)
        controller.dismissClientCompatConfirmation(expectedHubGen = gen, expectedConfirmToken = "tok-r39-warn-A")
        assertEquals(
            "Stale dismissal callback from warning A must NOT dismiss replacement warning B",
            "tok-r39-warn-B",
            controller.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat,
        )
        // Matching dismissal for B succeeds cleanly:
        controller.dismissClientCompatConfirmation(expectedHubGen = gen, expectedConfirmToken = "tok-r39-warn-B")
        assertNull(controller.state.value.serverSettings.pendingCompatConfirmStatus)

        // (d) P2-3: A route change AFTER a paired-devices refresh already completed must NOT record a false transport error!
        val r38DoneDevicesApi = FakeDeviceSettings(devicesResult = { r37CachedDevices })
        controller.deviceSettingsOverrideForTest = r38DoneDevicesApi
        controller.refreshPairedDevices(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.devicesLoading)
        assertNull(controller.state.value.serverSettings.devicesError)
        controller.simulateServerSettingsRouteChangeForTest(gen)
        assertNull(
            "Route change AFTER a completed paired-devices refresh must NOT set a false hub_err_transport error",
            controller.state.value.serverSettings.devicesError,
        )

        // Round 48 P2-1/P2-2/P2-3/P2-4 regressions:
        // (1) P2-1: Dismissing a compat warning affecting 1 app must NOT suppress a subsequent warning affecting 3 apps
        // even when the server reuses the exact same confirmClientCompat token!
        val r48Release = r47UniqueBase.copy(
            latest = r47UniqueBase.latest!!.copy(version = "1.21.0", build = 2100L),
        )
        val r48Warn1 = r48Release.copy(
            upgrade = HubUpgradeStatus(
                risk = HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 1,
            ),
            confirmClientCompat = "tok-r48-reused",
        )
        val r48Warn3SameTok = r48Release.copy(
            upgrade = HubUpgradeStatus(
                risk = HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 3,
            ),
            confirmClientCompat = "tok-r48-reused",
        )
        updatesApi.statusResult = { r48Warn1 }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(1, controller.state.value.serverSettings.pendingCompatConfirmStatus?.upgrade?.newlyIncompatibleCount)
        controller.dismissClientCompatConfirmation(
            expectedHubGen = gen,
            expectedConfirmToken = "tok-r48-reused",
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r48Warn1),
        )
        assertNull(controller.state.value.serverSettings.pendingCompatConfirmStatus)
        // Server pushes worsened impact (1 -> 3) reusing the exact same token -> banner MUST reopen!
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r48Warn3SameTok), expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(
            "Changed compatibility impact (1 -> 3) reusing the same token must NOT be suppressed by prior impact-1 dismissal",
            3,
            controller.state.value.serverSettings.pendingCompatConfirmStatus?.upgrade?.newlyIncompatibleCount,
        )

        // (2) P2-2: confirmClientCompatUpdate() must run HTTP preflight api.status() and abort BEFORE api.start()
        // when server compatibility impact already changed (1 -> 3, same token) before any push arrived!
        updatesApi.statusResult = { r48Warn1 }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(1, controller.state.value.serverSettings.pendingCompatConfirmStatus?.upgrade?.newlyIncompatibleCount)
        var r48ConfirmStartCalls = 0
        updatesApi.startResult = { _, _ ->
            r48ConfirmStartCalls += 1
            r48Warn3SameTok
        }
        // Server already transitioned to impact=3 (no push arrived yet!), so preflight api.status() returns r48Warn3SameTok:
        updatesApi.statusResult = { r48Warn3SameTok }
        controller.confirmClientCompatUpdate(
            expectedConfirmToken = "tok-r48-reused",
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r48Warn1),
        )
        advanceUntilIdle()
        assertEquals(
            "confirmClientCompatUpdate must run HTTP preflight and abort before api.start() when impact changed without a push",
            0,
            r48ConfirmStartCalls,
        )
        assertEquals(
            3,
            controller.state.value.serverSettings.updateStatus?.upgrade?.newlyIncompatibleCount,
        )
        assertEquals(
            3,
            controller.state.value.serverSettings.pendingCompatConfirmStatus?.upgrade?.newlyIncompatibleCount,
        )

        // (3) P2-3: cancelServerUpdate() must run HTTP preflight api.status() and abort BEFORE api.cancel()
        // when server replaced downloading release A with release B before any push arrived!
        val r48DlA = r45DownloadingA.copy(
            latest = r45DownloadingA.latest!!.copy(version = "1.21.1", build = 2101L),
        )
        val r48DlB = r45DownloadingA.copy(
            latest = r45DownloadingA.latest!!.copy(version = "1.21.2", build = 2102L),
        )
        updatesApi.statusResult = { r48DlA }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        var r48CancelCalls = 0
        updatesApi.cancelResult = {
            r48CancelCalls += 1
            r48DlB
        }
        // Server already replaced downloading release A with B (no push arrived yet!):
        updatesApi.statusResult = { r48DlB }
        controller.cancelServerUpdate(
            expectedHubGen = gen,
            expectedTarget = SpatialServerSettingsModel.cancelTarget(r48DlA),
        )
        advanceUntilIdle()
        assertEquals(
            "cancelServerUpdate must run HTTP preflight and abort before api.cancel() when server switched to release B without a push",
            0,
            r48CancelCalls,
        )
        assertEquals(
            "1.21.2",
            controller.state.value.serverSettings.updateStatus?.latest?.version,
        )

        // (4) P2-4: Token first observed on a status with latest.newer=false MUST still be recorded in
        // tokenRequiredCandidates so returning tokenless with latest.newer=true fails closed!
        val r48NonNewerBase = r48Release.copy(
            latest = r48Release.latest!!.copy(version = "1.21.4", build = 2104L, newer = true),
            upgrade = HubUpgradeStatus(
                risk = HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 6,
            ),
            confirmClientCompat = null,
        )
        val r48NonNewerWithTok = r48NonNewerBase.copy(
            latest = r48NonNewerBase.latest!!.copy(newer = false),
            confirmClientCompat = "tok-r48-non-newer",
        )
        updatesApi.statusResult = { r48NonNewerBase }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val r48StaleTokenlessFp = SpatialServerSettingsModel.candidateFingerprint(r48NonNewerBase)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r48NonNewerWithTok), expectedHubGen = gen)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r48NonNewerBase), expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "Token first observed on latest.newer=false must still fail closed when identical candidate returns actionable and tokenless",
            controller.state.value.serverSettings.updatesStatusStale,
        )
        var r48TokenlessStartCalls = 0
        updatesApi.statusResult = { r48NonNewerBase }
        updatesApi.startResult = { _, _ ->
            r48TokenlessStartCalls += 1
            r48NonNewerBase
        }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = r48StaleTokenlessFp,
        )
        advanceUntilIdle()
        assertEquals(
            "Stale Install callback must NOT reach api.start() after token was first observed with latest.newer=false",
            0,
            r48TokenlessStartCalls,
        )

        // Round 49 P2-1 & P2-2 regressions:
        // (1) P2-1: Canonical tokenRequirementKey matches consistently across attempt, bad, and held variants!
        val r49Base = r48Release.copy(
            latest = r48Release.latest!!.copy(version = "1.22.0", build = 2200L, newer = true, bad = true, held = "held-ring"),
            upgrade = HubUpgradeStatus(
                risk = HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 2,
                attempt = persona.core.contracts.generated.HubUpgradeAttempt(
                    id = persona.core.contracts.generated.HubUpgradeAttemptID("attempt-r49"),
                ),
            ),
            confirmClientCompat = null,
        )
        val r49NonNewerTok = r49Base.copy(
            latest = r49Base.latest!!.copy(newer = false),
            confirmClientCompat = "tok-r49-canonical",
        )
        val r49ActionableTokenless = r49Base.copy(
            upgrade = r49Base.upgrade!!.copy(attempt = null),
            confirmClientCompat = null,
        )
        assertEquals(
            "Recording and lookup must produce identical canonical tokenRequirementKey across attempt/bad/held/newer",
            SpatialServerSettingsModel.tokenRequirementKey(r49NonNewerTok),
            SpatialServerSettingsModel.tokenRequirementKey(r49ActionableTokenless),
        )
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r49NonNewerTok), expectedHubGen = gen)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r49ActionableTokenless), expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "Actionable tokenless push with attempt/bad/held differences must still fail closed via canonical tokenRequirementKey",
            controller.state.value.serverSettings.updatesStatusStale,
        )
        var r49StartCalls = 0
        updatesApi.statusResult = { r49ActionableTokenless }
        updatesApi.startResult = { _, _ ->
            r49StartCalls += 1
            r49ActionableTokenless
        }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r49ActionableTokenless),
        )
        advanceUntilIdle()
        assertEquals(0, r49StartCalls)

        // (2) P2-2: HubUpdatesUnsupported during Install or Cancel preflight must clear updateHistory, and a subsequent
        // non-terminal recovery push must invalidate and refresh updateHistory to the authoritative record!
        val r49OldRec = HubUpdateRecord(fromVersion = "1.14.0", toVersion = "1.14.1", toBuild = 1401L, result = "updated", auto = false)
        val r49NewRec = HubUpdateRecord(fromVersion = "1.14.1", toVersion = "1.22.1", toBuild = 2201L, result = "updated", auto = false)
        val r49Avail = SpatialServerSettingsModel.demoUpdateStatus()
        val r49Recovered = r49Avail.copy(
            version = "1.22.1",
            build = 2201L,
            state = "available",
            latest = r49Avail.latest?.copy(newer = false),
        )
        updatesApi.statusResult = { r49Avail }
        updatesApi.historyResult = { listOf(r49OldRec) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("1.14.1", controller.state.value.serverSettings.updateHistory.firstOrNull()?.toVersion)
        // Preflight returns HubUpdatesUnsupported -> clears updateStatus AND updateHistory!
        updatesApi.statusResult = { throw HubUpdatesUnsupported() }
        updatesApi.historyResult = { listOf(r49NewRec) }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r49Avail),
        )
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updatesSupported)
        assertTrue(
            "Unsupported preflight must clear obsolete updateHistory",
            controller.state.value.serverSettings.updateHistory.isEmpty(),
        )
        // Non-terminal recovery push arrives -> MUST refresh authoritative history (1.22.1)!
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r49Recovered), expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updatesSupported)
        assertEquals(
            "Recovery push after unsupported preflight must refresh authoritative updateHistory",
            "1.22.1",
            controller.state.value.serverSettings.updateHistory.firstOrNull()?.toVersion,
        )

        // Round 50 P2-1/P2-2/P2-3 regressions:
        // (1) P2-1: Conflicting push aborting install preflight whose reconciliation api.status() throws
        // HubUpdatesUnsupported MUST mark updatesSupported=false and clear updateStatus & updateHistory!
        val r50AvailA = r49Avail.copy(latest = r49Avail.latest!!.copy(version = "1.23.0", build = 2300L))
        val r50AvailB = r49Avail.copy(latest = r49Avail.latest!!.copy(version = "1.23.1", build = 2301L))
        updatesApi.statusResult = { r50AvailA }
        updatesApi.historyResult = { listOf(r49OldRec) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("1.14.1", controller.state.value.serverSettings.updateHistory.firstOrNull()?.toVersion)
        val r50PreflightGate = CompletableDeferred<HubUpdateStatus>()
        var r50StatusCalls = 0
        updatesApi.statusResult = {
            r50StatusCalls += 1
            if (r50StatusCalls == 1) r50PreflightGate.await() else throw HubUpdatesUnsupported()
        }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r50AvailA),
        )
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r50AvailB), expectedHubGen = gen)
        r50PreflightGate.complete(r50AvailA)
        advanceUntilIdle()
        assertFalse(
            "Unsupported reconciliation in abortBeforeStart must set updatesSupported=false",
            controller.state.value.serverSettings.updatesSupported,
        )
        assertNull(controller.state.value.serverSettings.updateStatus)
        assertTrue(
            "Unsupported reconciliation in abortBeforeStart must clear obsolete updateHistory",
            controller.state.value.serverSettings.updateHistory.isEmpty(),
        )

        // (2) P2-3 + P2-2: Consecutive failed pushes for distinct attempts on the same running version/build
        // must invalidate updateHistory AND immediately fence out any earlier in-flight background history fetch!
        val r50Attempt1Fail = r50AvailA.copy(
            state = "failed",
            error = "checksum mismatch",
            upgrade = HubUpgradeStatus(
                candidateId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-2300"),
                attempt = persona.core.contracts.generated.HubUpgradeAttempt(
                    id = persona.core.contracts.generated.HubUpgradeAttemptID("attempt-r50-1"),
                ),
            ),
        )
        val r50Attempt2Fail = r50Attempt1Fail.copy(
            upgrade = r50Attempt1Fail.upgrade!!.copy(
                attempt = persona.core.contracts.generated.HubUpgradeAttempt(
                    id = persona.core.contracts.generated.HubUpgradeAttemptID("attempt-r50-2"),
                ),
            ),
        )
        val r50StaleHistGate = CompletableDeferred<List<HubUpdateRecord>>()
        val r50HistRec1 = HubUpdateRecord(fromVersion = "1.14.0", toVersion = "1.23.0", toBuild = 2300L, result = "failed-1", auto = false)
        var r50HistCalls = 0
        updatesApi.historyResult = {
            r50HistCalls += 1
            if (r50HistCalls == 1) r50StaleHistGate.await() else throw java.net.SocketTimeoutException("history 2 down")
        }
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r50Attempt1Fail), expectedHubGen = gen)
        runCurrent()
        assertTrue(controller.state.value.serverSettings.updateHistoryStale)
        // Second distinct failed attempt arrives while history fetch #1 is still in flight; fetch #2 fails ->
        // completing fetch #1 MUST be ignored (fenced by invalidateUpdateHistoryLocked) so updateHistoryStale stays true!
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r50Attempt2Fail), expectedHubGen = gen)
        r50StaleHistGate.complete(listOf(r50HistRec1))
        advanceUntilIdle()
        assertEquals(2, r50HistCalls)
        assertTrue(
            "Distinct failed attempt push must fence out earlier background history fetch and keep updateHistoryStale=true when replacement fetch fails",
            controller.state.value.serverSettings.updateHistoryStale,
        )
        assertTrue(
            "Fenced stale history response from attempt 1 must NOT overwrite history after attempt 2 invalidated it",
            controller.state.value.serverSettings.updateHistory.isEmpty(),
        )

        // Round 51 P2-1 & P2-2 regressions:
        // (1) P2-2: Buffered in-progress (downloading) push during available->available refresh followed by
        // authoritative available status after cancellation MUST invalidate and refetch updateHistory!
        val r51Avail = r50AvailA.copy(latest = r50AvailA.latest!!.copy(version = "1.24.0", build = 2400L))
        val r51Downloading = r51Avail.copy(state = "downloading", canCancel = true)
        val r51PreCancelRec = HubUpdateRecord(fromVersion = "1.14.0", toVersion = "1.14.1", toBuild = 1401L, result = "updated", auto = false)
        val r51PostCancelRec = HubUpdateRecord(fromVersion = "1.14.0", toVersion = "1.24.0", toBuild = 2400L, result = "canceled", auto = false)
        updatesApi.statusResult = { r51Avail }
        updatesApi.historyResult = { listOf(r51PreCancelRec) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("1.14.1", controller.state.value.serverSettings.updateHistory.firstOrNull()?.toVersion)
        val r51InitGate = CompletableDeferred<HubUpdateStatus>()
        var r51StatusCalls = 0
        var r51HistoryCalls = 0
        updatesApi.statusResult = {
            r51StatusCalls += 1
            if (r51StatusCalls == 1) r51InitGate.await() else r51Avail
        }
        updatesApi.historyResult = {
            r51HistoryCalls += 1
            if (r51HistoryCalls == 1) listOf(r51PreCancelRec) else listOf(r51PostCancelRec)
        }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        // Buffered downloading push arrives during refreshUpdates; server then cancels back to available:
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r51Downloading), expectedHubGen = gen)
        r51InitGate.complete(r51Avail)
        advanceUntilIdle()
        assertEquals(2, r51StatusCalls)
        assertEquals(
            "Reconciliation observing buffered downloading -> authoritative available must re-fetch updateHistory",
            2,
            r51HistoryCalls,
        )
        assertEquals(
            "canceled",
            controller.state.value.serverSettings.updateHistory.firstOrNull()?.result,
        )
        assertFalse(controller.state.value.serverSettings.updateHistoryStale)

        // (2) P2-1: Manual refresh racing with push-invalidated background history refresh MUST preserve authoritative
        // manual refresh history (fenced expectedHistorySeq prevents background refresh from overtaking manual seq)!
        val r51ManualFreshRec = HubUpdateRecord(fromVersion = "1.14.0", toVersion = "1.24.0", toBuild = 2400L, result = "manual-fresh", auto = false)
        val r51BgStaleGate = CompletableDeferred<List<HubUpdateRecord>>()
        var r51RaceHistCalls = 0
        updatesApi.statusResult = { r51Avail }
        updatesApi.historyResult = {
            r51RaceHistCalls += 1
            if (r51RaceHistCalls == 1) r51BgStaleGate.await() else listOf(r51ManualFreshRec)
        }
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r51Downloading), expectedHubGen = gen)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r51Avail), expectedHubGen = gen)
        runCurrent()
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("manual-fresh", controller.state.value.serverSettings.updateHistory.firstOrNull()?.result)
        r51BgStaleGate.complete(listOf(r51PreCancelRec))
        advanceUntilIdle()
        assertEquals(
            "Delayed background history fetch must NOT overwrite newer manual refresh history",
            "manual-fresh",
            controller.state.value.serverSettings.updateHistory.firstOrNull()?.result,
        )

        // Round 52 P2 regression: Failed (timeout) OR exhausted reconciliation after a buffered downloading push
        // in BOTH refreshServerUpdates and checkServerUpdates MUST mark updateHistoryStale=true, AND a subsequent
        // available recovery push MUST trigger a fresh history fetch replacing pre-cancellation history!
        val r52Avail = r51Avail.copy(latest = r51Avail.latest!!.copy(version = "1.25.0", build = 2500L))
        val r52Downloading = r52Avail.copy(state = "downloading", canCancel = true)
        val r52PreCancel = HubUpdateRecord(fromVersion = "1.14.0", toVersion = "1.14.1", toBuild = 1401L, result = "pre-cancel", auto = false)
        val r52PostCancel = HubUpdateRecord(fromVersion = "1.14.0", toVersion = "1.25.0", toBuild = 2500L, result = "post-cancel", auto = false)
        // (i) Timeout during refresh reconciliation:
        updatesApi.statusResult = { r52Avail }
        updatesApi.historyResult = { listOf(r52PreCancel) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updateHistoryStale)
        assertEquals("pre-cancel", controller.state.value.serverSettings.updateHistory.firstOrNull()?.result)
        val r52TimeoutGate = CompletableDeferred<HubUpdateStatus>()
        var r52TimeoutCalls = 0
        updatesApi.statusResult = {
            r52TimeoutCalls += 1
            if (r52TimeoutCalls == 1) r52TimeoutGate.await() else throw java.net.SocketTimeoutException("reconcile timeout")
        }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r52Downloading), expectedHubGen = gen)
        r52TimeoutGate.complete(r52Avail)
        advanceUntilIdle()
        assertTrue(
            "Timed-out reconciliation after buffered downloading push must mark updateHistoryStale=true",
            controller.state.value.serverSettings.updateHistoryStale,
        )
        updatesApi.historyResult = { listOf(r52PostCancel) }
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r52Avail), expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updateHistoryStale)
        assertEquals(
            "Recovery available push after timed-out downloading reconciliation must fetch post-cancel history",
            "post-cancel",
            controller.state.value.serverSettings.updateHistory.firstOrNull()?.result,
        )
        // (ii) Exhausted reconciliation during checkServerUpdates:
        updatesApi.statusResult = { r52Avail }
        updatesApi.historyResult = { listOf(r52PreCancel) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updateHistoryStale)
        val r52CheckGate = CompletableDeferred<HubUpdateStatus>()
        val r52RecGate1 = CompletableDeferred<HubUpdateStatus>()
        val r52RecGate2 = CompletableDeferred<HubUpdateStatus>()
        val r52DlStage2 = r52Downloading.copy(state = "staging")
        val r52DlStage3 = r52Downloading.copy(state = "applying")
        var r52ExhaustCalls = 0
        updatesApi.checkResult = { r52CheckGate.await() }
        updatesApi.statusResult = {
            r52ExhaustCalls += 1
            if (r52ExhaustCalls == 1) r52RecGate1.await() else r52RecGate2.await()
        }
        controller.checkServerUpdates(expectedHubGen = gen)
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r52Downloading), expectedHubGen = gen)
        r52CheckGate.complete(r52Avail)
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r52DlStage2), expectedHubGen = gen)
        r52RecGate1.complete(r52Downloading)
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r52DlStage3), expectedHubGen = gen)
        r52RecGate2.complete(r52DlStage2)
        advanceUntilIdle()
        assertTrue(
            "Exhausted check reconciliation after buffered in-progress pushes must mark updateHistoryStale=true",
            controller.state.value.serverSettings.updateHistoryStale,
        )
        updatesApi.historyResult = { listOf(r52PostCancel) }
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r52Avail), expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updateHistoryStale)
        assertEquals(
            "Recovery available push after exhausted check reconciliation must fetch post-cancel history",
            "post-cancel",
            controller.state.value.serverSettings.updateHistory.firstOrNull()?.result,
        )

        // Round 53 P2 regression: Stale retry (refresh & check) with buffered available recovery push arriving while
        // status/check is suspended MUST fetch authoritative post-cancellation history AFTER status settles (never
        // committing pre-cancellation parallel history and clearing updateHistoryStale)!
        updatesApi.statusResult = { r52Avail }
        updatesApi.historyResult = { listOf(r52PreCancel) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        // Step 1: Time out reconciliation after buffered downloading push -> marks both status & history stale.
        val r53FailGate = CompletableDeferred<HubUpdateStatus>()
        var r53FailCalls = 0
        updatesApi.statusResult = {
            r53FailCalls += 1
            if (r53FailCalls == 1) r53FailGate.await() else throw java.net.SocketTimeoutException("reconcile down")
        }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r52Downloading), expectedHubGen = gen)
        r53FailGate.complete(r52Avail)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updatesStatusStale)
        assertTrue(controller.state.value.serverSettings.updateHistoryStale)
        // Step 2: Retry refresh while cancellation has NOT completed yet; cancellation completes before status resolves
        // and sends a matching available recovery push -> history MUST be fetched AFTER cancellation ("post-cancel")!
        var r53Canceled = false
        val r53RetryGate = CompletableDeferred<HubUpdateStatus>()
        updatesApi.statusResult = { r53RetryGate.await() }
        updatesApi.historyResult = { if (r53Canceled) listOf(r52PostCancel) else listOf(r52PreCancel) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        r53Canceled = true
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r52Avail), expectedHubGen = gen)
        r53RetryGate.complete(r52Avail)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.updatesStatusStale)
        assertFalse(controller.state.value.serverSettings.updateHistoryStale)
        assertEquals(
            "Retry refresh from stale state with buffered recovery push must fetch post-cancellation history",
            "post-cancel",
            controller.state.value.serverSettings.updateHistory.firstOrNull()?.result,
        )

        // Round 54 P2-1 & P2-2 regressions:
        // (1) P2-1: Stale recovery with a matching buffered recovery push must fetch history ONLY ONCE (never
        // issuing a redundant second history() call whose timeout would discard the first valid fetch)!
        updatesApi.statusResult = { r52Avail }
        updatesApi.historyResult = { listOf(r52PreCancel) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val r54FailGate = CompletableDeferred<HubUpdateStatus>()
        var r54FailCalls = 0
        updatesApi.statusResult = {
            r54FailCalls += 1
            if (r54FailCalls == 1) r54FailGate.await() else throw java.net.SocketTimeoutException("timeout")
        }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r52Downloading), expectedHubGen = gen)
        r54FailGate.complete(r52Avail)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updateHistoryStale)
        val r54RetryGate = CompletableDeferred<HubUpdateStatus>()
        var r54HistoryCalls = 0
        updatesApi.statusResult = { r54RetryGate.await() }
        updatesApi.historyResult = {
            r54HistoryCalls += 1
            if (r54HistoryCalls == 1) listOf(r52PostCancel) else throw java.net.SocketTimeoutException("second call should never happen")
        }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r52Avail), expectedHubGen = gen)
        r54RetryGate.complete(r52Avail)
        advanceUntilIdle()
        assertEquals("Stale recovery with matching buffered push must invoke api.history() exactly once", 1, r54HistoryCalls)
        assertFalse(controller.state.value.serverSettings.updateHistoryStale)
        assertEquals("post-cancel", controller.state.value.serverSettings.updateHistory.firstOrNull()?.result)

        // (2) P2-2: Replacement download attempt (attempt A canceled -> attempt B downloading same release)
        // must invalidate and refetch updateHistory in both refresh and cancel preflight!
        val r54AttemptA = r52Downloading.copy(
            upgrade = HubUpgradeStatus(
                candidateId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-2500"),
                attempt = persona.core.contracts.generated.HubUpgradeAttempt(
                    id = persona.core.contracts.generated.HubUpgradeAttemptID("attempt-r54-A"),
                ),
            ),
        )
        val r54AttemptB = r54AttemptA.copy(
            upgrade = r54AttemptA.upgrade!!.copy(
                attempt = persona.core.contracts.generated.HubUpgradeAttempt(
                    id = persona.core.contracts.generated.HubUpgradeAttemptID("attempt-r54-B"),
                ),
            ),
        )
        updatesApi.statusResult = { r54AttemptA }
        updatesApi.historyResult = { listOf(r52PreCancel) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("pre-cancel", controller.state.value.serverSettings.updateHistory.firstOrNull()?.result)
        // Cancel preflight observes replacement attempt B -> aborts cancel AND refreshes history to post-cancel!
        updatesApi.statusResult = { r54AttemptB }
        updatesApi.historyResult = { listOf(r52PostCancel) }
        controller.cancelServerUpdate(
            expectedHubGen = gen,
            expectedTarget = SpatialServerSettingsModel.cancelTarget(r54AttemptA),
        )
        advanceUntilIdle()
        assertEquals("attempt-r54-B", controller.state.value.serverSettings.updateStatus?.upgrade?.attempt?.id?.raw)
        assertFalse(controller.state.value.serverSettings.updateHistoryStale)
        assertEquals(
            "Replacement download attempt (attempt A -> attempt B) must invalidate and refresh updateHistory",
            "post-cancel",
            controller.state.value.serverSettings.updateHistory.firstOrNull()?.result,
        )

        // Round 55 P2-1 & P2-2 regressions:
        // (1) P2-1: Identical recovery push arriving DURING the sequential post-stale api.history() call must NOT
        // trigger a redundant second history() fetch!
        updatesApi.statusResult = { r52Avail }
        updatesApi.historyResult = { listOf(r52PreCancel) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val r55TimeoutGate = CompletableDeferred<HubUpdateStatus>()
        var r55TimeoutCalls = 0
        updatesApi.statusResult = {
            r55TimeoutCalls += 1
            if (r55TimeoutCalls == 1) r55TimeoutGate.await() else throw java.net.SocketTimeoutException("reconcile down")
        }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r52Downloading), expectedHubGen = gen)
        r55TimeoutGate.complete(r52Avail)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updateHistoryStale)
        val r55HistGate = CompletableDeferred<List<HubUpdateRecord>>()
        var r55HistCalls = 0
        updatesApi.statusResult = { r52Avail }
        updatesApi.historyResult = {
            r55HistCalls += 1
            if (r55HistCalls == 1) r55HistGate.await() else throw java.net.SocketTimeoutException("redundant call must not happen")
        }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        // Identical available push arrives DURING sequential api.history():
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r52Avail), expectedHubGen = gen)
        r55HistGate.complete(listOf(r52PostCancel))
        advanceUntilIdle()
        assertEquals("Identical push during sequential stale-recovery api.history() must not trigger a 2nd history call", 1, r55HistCalls)
        assertFalse(controller.state.value.serverSettings.updateHistoryStale)
        assertEquals("post-cancel", controller.state.value.serverSettings.updateHistory.firstOrNull()?.result)

        // (2) P2-2: Duplicate identical terminal push arriving while background updateHistoryJob is already active
        // must NOT cancel or restart the in-flight history fetch!
        val r55BgGate = CompletableDeferred<List<HubUpdateRecord>>()
        var r55BgCalls = 0
        updatesApi.historyResult = {
            r55BgCalls += 1
            if (r55BgCalls == 1) r55BgGate.await() else throw java.net.SocketTimeoutException("duplicate push must not restart fetch")
        }
        val r55Completed = r52Avail.copy(version = "1.25.0", build = 2500L, state = "updated", latest = r52Avail.latest?.copy(newer = false))
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r55Completed), expectedHubGen = gen)
        runCurrent()
        assertTrue(controller.state.value.serverSettings.updateHistoryStale)
        // Identical duplicate push arrives while r55BgGate is still pending:
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r55Completed), expectedHubGen = gen)
        r55BgGate.complete(listOf(r52PostCancel))
        advanceUntilIdle()
        assertEquals("Identical duplicate push while background history job is active must NOT cancel/restart fetch", 1, r55BgCalls)
        assertFalse(controller.state.value.serverSettings.updateHistoryStale)
        assertEquals("post-cancel", controller.state.value.serverSettings.updateHistory.firstOrNull()?.result)

        // Round 57 regressions (all 5 state-machine findings from Round 56 Astra):
        // (1) P2-1: Identical duplicate `failed` push while background history job is active must NOT cancel/restart fetch!
        val r57FailGate = CompletableDeferred<List<HubUpdateRecord>>()
        var r57FailHistCalls = 0
        updatesApi.historyResult = {
            r57FailHistCalls += 1
            if (r57FailHistCalls == 1) r57FailGate.await() else throw java.net.SocketTimeoutException("duplicate failed push must not restart fetch")
        }
        val r57FailedPush = r52Avail.copy(
            state = "failed",
            error = "checksum mismatch",
            canUpdate = false,
            latest = r52Avail.latest?.copy(newer = true),
        )
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r57FailedPush), expectedHubGen = gen)
        runCurrent()
        assertTrue(controller.state.value.serverSettings.updatesStatusStale)
        assertTrue(controller.state.value.serverSettings.updateHistoryStale)
        // Deliver identical duplicate `failed` push while r57FailGate is suspended:
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r57FailedPush), expectedHubGen = gen)
        r57FailGate.complete(listOf(r52PostCancel))
        advanceUntilIdle()
        assertEquals("Identical duplicate failed push while background history job is active must NOT cancel/restart fetch", 1, r57FailHistCalls)
        assertFalse(controller.state.value.serverSettings.updateHistoryStale)
        assertEquals("post-cancel", controller.state.value.serverSettings.updateHistory.firstOrNull()?.result)

        // (2) P2-2: Matching push arriving during sequential post-status history after status advanced (`downloading` -> `available`)
        // must compare against the reconciled `available` baseline, NOT stale pre-refresh `downloading`, avoiding a 2nd history call!
        updatesApi.statusResult = { r52Downloading }
        updatesApi.historyResult = { throw java.net.SocketTimeoutException("initial history fail") }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("downloading", controller.state.value.serverSettings.updateStatus?.state)
        assertTrue(controller.state.value.serverSettings.updateHistoryStale)

        val r57SeqHistGate = CompletableDeferred<List<HubUpdateRecord>>()
        var r57SeqHistCalls = 0
        updatesApi.statusResult = { r52Avail }
        updatesApi.historyResult = {
            r57SeqHistCalls += 1
            if (r57SeqHistCalls == 1) r57SeqHistGate.await() else throw java.net.SocketTimeoutException("redundant 2nd history call must not happen")
        }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        // Identical `available` push arrives while sequential post-status history is suspended:
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r52Avail), expectedHubGen = gen)
        r57SeqHistGate.complete(listOf(r52PostCancel))
        advanceUntilIdle()
        assertEquals("Matching push after status advance must NOT duplicate sequential history fetch", 1, r57SeqHistCalls)
        assertFalse(controller.state.value.serverSettings.updateHistoryStale)
        assertEquals("available", controller.state.value.serverSettings.updateStatus?.state)

        // (3) P2-3: Delayed same-epoch push carrying an older upgrade revision MUST be ignored and NEVER overwrite a newer HardBlock!
        val r57Epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r57")
        val r57Rev9HardBlock = r52Avail.copy(
            canUpdate = false,
            latest = persona.core.contracts.api.HubRelease(version = "1.26.0", build = 2600L, newer = true),
            upgrade = HubUpgradeStatus(
                epoch = r57Epoch,
                revision = 9,
                candidateId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r57-rev9"),
                risk = HubUpgradeRisk.HardBlock,
            ),
        )
        val r57Rev8Delayed = r57Rev9HardBlock.copy(
            canUpdate = true,
            upgrade = HubUpgradeStatus(
                epoch = r57Epoch,
                revision = 8,
                candidateId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r57-rev8"),
                risk = null,
            ),
        )
        var r57SettingsCalls = 0
        updatesApi.settingsResult = { auto ->
            r57SettingsCalls += 1
            r57Rev9HardBlock.copy(auto = auto == true)
        }
        updatesApi.statusResult = { r57Rev9HardBlock }
        updatesApi.historyResult = { listOf(r52PostCancel) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updatesHardBlocked)
        assertEquals(9, controller.state.value.serverSettings.updateStatus?.upgrade?.revision)
        // Deliver delayed older same-epoch revision 8:
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r57Rev8Delayed), expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("Delayed older revision must NOT overwrite revision 9", 9, controller.state.value.serverSettings.updateStatus?.upgrade?.revision)
        assertTrue("Delayed older revision must NOT clear HardBlock", controller.state.value.serverSettings.updatesHardBlocked)
        assertFalse("Delayed older revision must NOT re-enable canUpdate", controller.state.value.serverSettings.updateStatus?.canUpdate == true)
        controller.setServerAutoUpdate(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("Auto-update write must remain blocked after ignored older-revision replay", 0, r57SettingsCalls)

        // (4) P2-4: Redacted compatibility broadcast (same epoch, revision, candidate, risk, counts; omitting affectedClients & token)
        // must preserve valid pending confirmation state, affected-client details, and allow Confirm Install without spurious candidate_changed!
        val r57CompatEpoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r57-compat")
        val r57Affected = listOf(
            persona.core.contracts.generated.HubUpgradeClient(
                name = "Tony iPhone",
                version = "0.9.0",
                online = true,
            ),
        )
        val r57AuthorizedCompat = HubUpdateStatus(
            version = "1.25.0",
            build = 2500L,
            channel = "release",
            canUpdate = true,
            state = "available",
            latest = persona.core.contracts.api.HubRelease(version = "1.27.0", build = 2700L, newer = true),
            upgrade = HubUpgradeStatus(
                epoch = r57CompatEpoch,
                revision = 5,
                candidateId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r57-compat"),
                risk = HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 1,
                previouslyIncompatibleCount = 0,
                affectedClients = r57Affected,
            ),
            confirmClientCompat = "tok-r57-compat",
        )
        val r57RedactedBroadcast = r57AuthorizedCompat.copy(
            confirmClientCompat = null,
            upgrade = r57AuthorizedCompat.upgrade?.copy(affectedClients = null),
        )
        updatesApi.statusResult = { r57AuthorizedCompat }
        updatesApi.historyResult = { listOf(r52PostCancel) }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertNotNull(controller.state.value.serverSettings.pendingCompatConfirmStatus)
        assertEquals(r57Affected, controller.state.value.serverSettings.updateStatus?.upgrade?.affectedClients)

        // Deliver matching redacted broadcast:
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r57RedactedBroadcast), expectedHubGen = gen)
        advanceUntilIdle()
        assertNotNull(
            "Redacted broadcast of exact same compat revision must preserve pendingCompatConfirmStatus",
            controller.state.value.serverSettings.pendingCompatConfirmStatus,
        )
        assertFalse(controller.state.value.serverSettings.updatesStatusStale)
        assertEquals(
            "Redacted broadcast must preserve authorized affectedClients details",
            r57Affected,
            controller.state.value.serverSettings.updateStatus?.upgrade?.affectedClients,
        )
        var r57ConfirmedToken: String? = null
        updatesApi.startResult = { _, token ->
            r57ConfirmedToken = token
            r57AuthorizedCompat.copy(state = "downloading", confirmClientCompat = null)
        }
        controller.confirmClientCompatUpdate(
            expectedConfirmToken = "tok-r57-compat",
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(r57AuthorizedCompat),
            expectedHubGen = gen,
        )
        advanceUntilIdle()
        assertEquals("tok-r57-compat", r57ConfirmedToken)
        assertNull(controller.state.value.serverSettings.updatesError)

        // Contrast: redacted broadcast with bumped revision 6 (genuine revision change, token omitted) MUST fail closed!
        updatesApi.statusResult = { r57AuthorizedCompat }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val r57Rev6Redacted = r57RedactedBroadcast.copy(
            upgrade = r57RedactedBroadcast.upgrade?.copy(revision = 6),
        )
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(r57Rev6Redacted), expectedHubGen = gen)
        advanceUntilIdle()
        assertNull("Bumped revision without token must clear stale rev-5 confirmation banner", controller.state.value.serverSettings.pendingCompatConfirmStatus)
        assertTrue("Bumped revision without token must fail closed as stale instead of offering ordinary Install", controller.state.value.serverSettings.updatesStatusStale)
        assertEquals("server_update_sync_stale", controller.state.value.serverSettings.updatesError)

        // (5) P2-5: Ambiguous quiet-hours save that actually applied on server must NOT erase a newer unsaved draft
        // when reopening/refreshing Notifications!
        val r57InitialQuiet = QuietHours(enabled = true, start = "23:00", end = "07:00", tz = "UTC")
        val r57ServerAppliedQuiet = QuietHours(enabled = true, start = "22:25", end = "05:10", tz = "UTC")
        var r57CurrentServerQuiet = r57InitialQuiet
        val r57NotifApi = FakeDeviceSettings(
            prefsResult = { SpatialServerSettingsModel.demoNotificationPrefs().copy(quiet = r57CurrentServerQuiet) },
            lowDistResult = { false },
            saveQuietHandler = { _ ->
                // Simulate server applying the schedule before the response times out!
                r57CurrentServerQuiet = r57ServerAppliedQuiet
                throw java.net.SocketTimeoutException("response timed out after apply")
            },
        )
        controller.deviceSettingsOverrideForTest = r57NotifApi
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("23:00", controller.state.value.serverSettings.devicePrefs?.quiet?.start)

        // Save 22:25-05:10 -> server applies it, client times out:
        controller.saveQuietHours(true, "22:25", "05:10", expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.quietHoursSaveFailed)

        // User edits a newer unsaved draft 21:35-06:30:
        val r57NewerDraft = QuietHoursDraft(enabled = true, start = "21:35", end = "06:30")
        controller.updateQuietHoursDraft(r57NewerDraft, expectedHubGen = gen)

        // Reopen/refresh Notifications -> receives applied 22:25-05:10, MUST preserve newer draft 21:35-06:30!
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(r57ServerAppliedQuiet, controller.state.value.serverSettings.devicePrefs?.quiet)
        assertFalse(controller.state.value.serverSettings.quietHoursSaveFailed)
        assertEquals(
            "Newer unsaved quiet-hours draft edited after an ambiguous save must survive refresh even when server applied the earlier save",
            r57NewerDraft,
            controller.state.value.serverSettings.quietHoursDraft,
        )
    }

    @Test
    fun round58HardeningCoversBufferedRevisionGuardCountNormalizedTokenKeyVersionedRedactionEquivalentPushDedupAndDelayedQuietSave() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r58", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = emptyList(),
        )
        val gen = controller.currentLifecycleGenForTest()
        val updatesApi = FakeHubUpdates()
        controller.hubUpdatesOverrideForTest = updatesApi

        val epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r58")
        val candId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r58")
        val rev8 = HubUpdateStatus(
            version = "1.27.0",
            build = 2700L,
            channel = "release",
            canUpdate = true,
            state = "available",
            latest = persona.core.contracts.api.HubRelease(version = "1.28.0", build = 2800L, newer = true),
            upgrade = HubUpgradeStatus(epoch = epoch, revision = 8, candidateId = candId, risk = null),
        )
        val rev9HardBlock = rev8.copy(
            canUpdate = false,
            upgrade = HubUpgradeStatus(epoch = epoch, revision = 9, candidateId = candId, risk = HubUpgradeRisk.HardBlock),
        )

        // (1) P2-1: Buffered rev-9 HardBlock during refresh MUST NEVER be overwritten by stale rev-8 reconciliation!
        updatesApi.statusResult = { rev8 }
        updatesApi.historyResult = { emptyList() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val r58Gate = CompletableDeferred<HubUpdateStatus>()
        var r58Calls = 0
        updatesApi.statusResult = {
            r58Calls += 1
            if (r58Calls == 1) r58Gate.await() else rev8
        }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        // Deliver rev-9 HardBlock while refresh is in flight, then return stale rev-8 from initial & recheck!
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(rev9HardBlock), expectedHubGen = gen)
        r58Gate.complete(rev8)
        advanceUntilIdle()
        assertTrue(
            "Stale rev-8 reconciliation behind buffered rev-9 HardBlock must fail closed as stale",
            controller.state.value.serverSettings.updatesStatusStale,
        )
        assertEquals("server_update_sync_stale", controller.state.value.serverSettings.updatesError)
        val startCountBefore = updatesApi.startCalls.size
        controller.startServerUpdate(now = false, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("Install must stay blocked when stale rev-8 tried to overwrite buffered rev-9 HardBlock", startCountBefore, updatesApi.startCalls.size)

        // (2) P2-2: Changed compatibility counts on a newer tokenless revision MUST still be blocked by tokenRequiredCandidates!
        val affected1 = listOf(persona.core.contracts.generated.HubUpgradeClient(name = "Phone 1", version = "0.9", online = true))
        val compatRev10 = HubUpdateStatus(
            version = "1.27.0",
            build = 2700L,
            channel = "release",
            canUpdate = true,
            state = "available",
            latest = persona.core.contracts.api.HubRelease(version = "1.29.0", build = 2900L, newer = true),
            upgrade = HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r58-counts"),
                revision = 10,
                candidateId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r58-counts"),
                risk = HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 1,
                affectedClients = affected1,
            ),
            confirmClientCompat = "tok-r58-counts",
        )
        updatesApi.statusResult = { compatRev10 }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertNotNull(controller.state.value.serverSettings.pendingCompatConfirmStatus)
        val tokenlessRev11Count3 = compatRev10.copy(
            confirmClientCompat = null,
            upgrade = compatRev10.upgrade?.copy(revision = 11, newlyIncompatibleCount = 3, affectedClients = null),
        )
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(tokenlessRev11Count3), expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(
            "Tokenless newer revision with changed compat count (1->3) must fail closed as stale",
            controller.state.value.serverSettings.updatesStatusStale,
        )
        val startBeforeCountChange = updatesApi.startCalls.size
        controller.startServerUpdate(now = false, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("Ordinary Install must be blocked when compat counts changed without token", startBeforeCountChange, updatesApi.startCalls.size)

        // (3) P2-3: Unversioned redaction (blank epoch / revision 0) omitting affectedClients & token MUST NOT preserve banner!
        val unversionedCompat = compatRev10.copy(
            latest = persona.core.contracts.api.HubRelease(version = "1.30.0", build = 3000L, newer = true),
            upgrade = HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch(""),
                revision = 0,
                candidateId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r58-unver"),
                risk = HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 1,
                affectedClients = affected1,
            ),
            confirmClientCompat = "tok-r58-unver",
        )
        updatesApi.statusResult = { unversionedCompat }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertNotNull(controller.state.value.serverSettings.pendingCompatConfirmStatus)
        val unversionedRedacted = unversionedCompat.copy(
            confirmClientCompat = null,
            upgrade = unversionedCompat.upgrade?.copy(affectedClients = null),
        )
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(unversionedRedacted), expectedHubGen = gen)
        advanceUntilIdle()
        assertNull(
            "Unversioned (blank epoch, rev 0) redaction must NOT preserve unverifiable confirmation banner",
            controller.state.value.serverSettings.pendingCompatConfirmStatus,
        )
        assertTrue(controller.state.value.serverSettings.updatesStatusStale)

        // (4) P2-4: Two identical `available` pushes OR a matching versioned redacted compat push during sequential
        // post-status history MUST NOT duplicate api.history()!
        val dlEpoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r58-seq")
        val dlStatus = HubUpdateStatus(
            version = "1.27.0",
            build = 2700L,
            channel = "release",
            canUpdate = false,
            state = "downloading",
            latest = persona.core.contracts.api.HubRelease(version = "1.31.0", build = 3100L, newer = true),
            upgrade = HubUpgradeStatus(epoch = dlEpoch, revision = 1, candidateId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r58-seq")),
        )
        val availCompat = dlStatus.copy(
            canUpdate = true,
            state = "available",
            upgrade = HubUpgradeStatus(
                epoch = dlEpoch,
                revision = 2,
                candidateId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r58-seq"),
                risk = HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 1,
                affectedClients = affected1,
            ),
            confirmClientCompat = "tok-r58-seq",
        )
        val availRedacted = availCompat.copy(
            confirmClientCompat = null,
            upgrade = availCompat.upgrade?.copy(affectedClients = null),
        )
        updatesApi.statusResult = { dlStatus }
        updatesApi.historyResult = { throw java.net.SocketTimeoutException("stale history") }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updateHistoryStale)

        val seqHistGate = CompletableDeferred<List<HubUpdateRecord>>()
        var seqHistCalls = 0
        updatesApi.statusResult = { availCompat }
        updatesApi.historyResult = {
            seqHistCalls += 1
            if (seqHistCalls == 1) seqHistGate.await() else throw java.net.SocketTimeoutException("must not duplicate")
        }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        // Deliver TWO matching pushes (one redacted broadcast, one identical) while sequential history is suspended:
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(availRedacted), expectedHubGen = gen)
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(availCompat), expectedHubGen = gen)
        seqHistGate.complete(listOf(HubUpdateRecord(fromVersion = "1.26.0", toVersion = "1.27.0", result = "updated")))
        advanceUntilIdle()
        assertEquals("Matching identical/versioned-redacted pushes must NOT duplicate sequential api.history()", 1, seqHistCalls)
        assertFalse(controller.state.value.serverSettings.updateHistoryStale)

        // (5) P2-5: Delayed server application AFTER an intermediate refresh MUST STILL preserve a newer unsaved
        // quiet-hours draft across BOTH refreshNotifications() and updateNotificationPrefs()!
        val initialQuiet = QuietHours(enabled = true, start = "23:00", end = "07:00", tz = "UTC")
        val delayedAppliedQuiet = QuietHours(enabled = true, start = "22:25", end = "05:10", tz = "UTC")
        var serverQuiet = initialQuiet
        val notifApi = FakeDeviceSettings(
            prefsResult = { SpatialServerSettingsModel.demoNotificationPrefs().copy(quiet = serverQuiet) },
            lowDistResult = { false },
            saveQuietHandler = { throw java.net.SocketTimeoutException("delayed write") },
            savePrefsHandler = { prefs -> prefs.copy(quiet = serverQuiet) },
        )
        controller.deviceSettingsOverrideForTest = notifApi
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()

        // Step 1: Save 22:25-05:10 -> times out BEFORE server applies it:
        controller.saveQuietHours(true, "22:25", "05:10", expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.quietHoursSaveFailed)

        // Step 2: User edits newer unsaved draft 21:35-06:30:
        val newerDraft = QuietHoursDraft(enabled = true, start = "21:35", end = "06:30")
        controller.updateQuietHoursDraft(newerDraft, expectedHubGen = gen)

        // Step 3: Intermediate refresh BEFORE server applies 22:25-05:10 (still sees 23:00-07:00):
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.quietHoursSaveFailed)
        assertEquals(newerDraft, controller.state.value.serverSettings.quietHoursDraft)

        // Step 4: Server finally applies delayed 22:25-05:10; subsequent refresh AND updateNotificationPrefs() MUST preserve 21:35-06:30!
        serverQuiet = delayedAppliedQuiet
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(delayedAppliedQuiet, controller.state.value.serverSettings.devicePrefs?.quiet)
        assertEquals(
            "Delayed server save landing after an intermediate refresh must NOT erase newer unsaved quiet-hours draft",
            newerDraft,
            controller.state.value.serverSettings.quietHoursDraft,
        )
        controller.updateServerNotificationPrefs(input = false, done = null, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(
            "updateNotificationPrefs() after delayed server save must also preserve newer unsaved quiet-hours draft",
            newerDraft,
            controller.state.value.serverSettings.quietHoursDraft,
        )
    }

    @Test
    fun round59HardeningCoversPersistentRevisionWatermarkDirect409RegressionAndDelayedQuietTargetIdentity() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r59", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = emptyList(),
        )
        val gen = controller.currentLifecycleGenForTest()
        val updatesApi = FakeHubUpdates()
        controller.hubUpdatesOverrideForTest = updatesApi

        val epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r59")
        val candId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r59")
        val rev8 = HubUpdateStatus(
            version = "1.28.0",
            build = 2800L,
            channel = "release",
            canUpdate = true,
            state = "available",
            latest = persona.core.contracts.api.HubRelease(version = "1.29.0", build = 2900L, newer = true),
            upgrade = HubUpgradeStatus(epoch = epoch, revision = 8, candidateId = candId, risk = null),
        )
        val rev9HardBlock = rev8.copy(
            canUpdate = false,
            upgrade = HubUpgradeStatus(epoch = epoch, revision = 9, candidateId = candId, risk = HubUpgradeRisk.HardBlock),
        )

        // (1) P2-1: Persistent per-epoch revision watermark survives failed reconciliation so subsequent stale rev-8
        // pushes OR stale rev-8 refreshes NEVER clear server_update_sync_stale or enable Install!
        updatesApi.statusResult = { rev8 }
        updatesApi.historyResult = { emptyList() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        val gate = CompletableDeferred<HubUpdateStatus>()
        var calls = 0
        updatesApi.statusResult = {
            calls += 1
            if (calls == 1) gate.await() else rev8
        }
        controller.refreshServerUpdates(expectedHubGen = gen)
        runCurrent()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(rev9HardBlock), expectedHubGen = gen)
        gate.complete(rev8)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updatesStatusStale)
        assertEquals("server_update_sync_stale", controller.state.value.serverSettings.updatesError)

        // Subsequent rev-8 push MUST be ignored (cannot clear stale):
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(rev8), expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue("Stale rev-8 push after failed reconciliation must NOT clear stale guard", controller.state.value.serverSettings.updatesStatusStale)
        // Subsequent rev-8 refresh MUST ALSO fail closed:
        updatesApi.statusResult = { rev8 }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue("Stale rev-8 refresh after failed reconciliation must NOT clear stale guard", controller.state.value.serverSettings.updatesStatusStale)
        assertEquals("server_update_sync_stale", controller.state.value.serverSettings.updatesError)
        val startsBefore = updatesApi.startCalls.size
        controller.startServerUpdate(now = false, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(startsBefore, updatesApi.startCalls.size)

        // (2) P2-2: Direct HTTP 409 returning an older same-epoch revision (rev 7 behind rev 8) WITHOUT concurrent
        // pushes MUST force reconciliation and NEVER regress revision or arm a superseded confirmation banner!
        val epoch409 = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r59-409")
        val rev8Clean = rev8.copy(
            latest = persona.core.contracts.api.HubRelease(version = "1.30.0", build = 3000L, newer = true),
            upgrade = HubUpgradeStatus(epoch = epoch409, revision = 8, candidateId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r59-409"), risk = null),
        )
        val rev7Compat409 = rev8Clean.copy(
            upgrade = HubUpgradeStatus(
                epoch = epoch409,
                revision = 7,
                candidateId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r59-409"),
                risk = HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 1,
            ),
            confirmClientCompat = "tok-stale-rev7",
        )
        updatesApi.statusResult = { rev8Clean }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(8, controller.state.value.serverSettings.updateStatus?.upgrade?.revision)
        updatesApi.startResult = { _, _ -> throw HubUpdateConflictException(rev7Compat409) }
        controller.startServerUpdate(
            now = false,
            expectedHubGen = gen,
            expectedCandidate = SpatialServerSettingsModel.candidateFingerprint(rev8Clean),
        )
        advanceUntilIdle()
        assertEquals("Direct rev-7 409 must NOT regress committed rev 8", 8, controller.state.value.serverSettings.updateStatus?.upgrade?.revision)
        assertNull("Direct rev-7 409 must NOT arm confirmation for superseded revision 7", controller.state.value.serverSettings.pendingCompatConfirmStatus)

        // (3) P2-3: Delayed quiet-hours save landing AFTER an intermediate refresh when the newer draft was edited
        // AFTER that intermediate refresh MUST STILL preserve the newer draft on both refresh & updateNotificationPrefs!
        val baseQuiet = QuietHours(enabled = true, start = "23:00", end = "07:00", tz = "UTC")
        val delayedQuiet = QuietHours(enabled = true, start = "22:25", end = "05:10", tz = "UTC")
        var serverQuiet = baseQuiet
        val notifApi = FakeDeviceSettings(
            prefsResult = { SpatialServerSettingsModel.demoNotificationPrefs().copy(quiet = serverQuiet) },
            lowDistResult = { false },
            saveQuietHandler = { throw java.net.SocketTimeoutException("delayed apply") },
            savePrefsHandler = { prefs -> prefs.copy(quiet = serverQuiet) },
        )
        controller.deviceSettingsOverrideForTest = notifApi
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()

        // Step 1: Save 22:25-05:10 -> times out:
        controller.saveQuietHours(true, "22:25", "05:10", expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.quietHoursSaveFailed)

        // Step 2: Intermediate refresh BEFORE delayed save applies (clears unedited failed draft):
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertFalse(controller.state.value.serverSettings.quietHoursSaveFailed)
        assertNull(controller.state.value.serverSettings.quietHoursDraft)

        // Step 3: User edits NEW draft 21:35-06:30 AFTER the intermediate refresh:
        val draftAfterRefresh = QuietHoursDraft(enabled = true, start = "21:35", end = "06:30")
        controller.updateQuietHoursDraft(draftAfterRefresh, expectedHubGen = gen)

        // Step 4: Earlier 22:25-05:10 write finally applies on server -> Refresh preserves 21:35-06:30!
        serverQuiet = delayedQuiet
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(delayedQuiet, controller.state.value.serverSettings.devicePrefs?.quiet)
        assertEquals(
            "Delayed ambiguous quiet-hours write landing after intermediate refresh must NOT erase draft edited after refresh",
            draftAfterRefresh,
            controller.state.value.serverSettings.quietHoursDraft,
        )

        // Same reverse-order protection on updateNotificationPrefs()!
        serverQuiet = baseQuiet
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        controller.saveQuietHours(true, "22:25", "05:10", expectedHubGen = gen)
        advanceUntilIdle()
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        controller.updateQuietHoursDraft(draftAfterRefresh, expectedHubGen = gen)
        serverQuiet = delayedQuiet
        controller.updateServerNotificationPrefs(input = false, done = null, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(
            "Delayed ambiguous quiet-hours write observed via updateNotificationPrefs() must NOT erase newer draft",
            draftAfterRefresh,
            controller.state.value.serverSettings.quietHoursDraft,
        )
    }

    @Test
    fun round60HardeningCoversCancelPreflightWatermarkAndPreservingEarlierAmbiguousQuietTargetsAcrossSubsequentSaves() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r60", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = emptyList(),
        )
        val gen = controller.currentLifecycleGenForTest()
        val updatesApi = FakeHubUpdates()
        controller.hubUpdatesOverrideForTest = updatesApi

        // (1) P2-1: Cancel preflight returning an older same-epoch revision MUST abort before api.cancel()
        // and fail closed without regressing committed revision 9 to revision 8!
        val epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r60")
        val cand = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r60")
        val attempt = persona.core.contracts.generated.HubUpgradeAttempt(
            id = persona.core.contracts.generated.HubUpgradeAttemptID("att-r60"),
        )
        val rev9Downloading = HubUpdateStatus(
            version = "1.28.0",
            build = 2800L,
            channel = "release",
            canUpdate = false,
            canCancel = true,
            state = "downloading",
            latest = persona.core.contracts.api.HubRelease(version = "1.29.0", build = 2900L, newer = true),
            upgrade = HubUpgradeStatus(epoch = epoch, revision = 9, candidateId = cand, attempt = attempt),
        )
        val rev8Downloading = rev9Downloading.copy(
            upgrade = rev9Downloading.upgrade?.copy(revision = 8),
        )
        updatesApi.statusResult = { rev9Downloading }
        updatesApi.historyResult = { emptyList() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(9, controller.state.value.serverSettings.updateStatus?.upgrade?.revision)

        updatesApi.statusResult = { rev8Downloading }
        val cancelsBefore = updatesApi.cancelCalls
        controller.cancelServerUpdate(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("Cancel preflight behind revision watermark must NOT dispatch api.cancel()", cancelsBefore, updatesApi.cancelCalls)
        assertEquals("Failed stale cancel preflight must NOT regress committed revision 9 to 8", 9, controller.state.value.serverSettings.updateStatus?.upgrade?.revision)
        assertTrue("Failed stale cancel preflight must mark status stale", controller.state.value.serverSettings.updatesStatusStale)
        assertEquals("server_update_sync_stale", controller.state.value.serverSettings.updatesError)

        // (2) P2-2: A subsequent successful quiet-hours save B MUST NOT clear earlier unresolved ambiguous target A,
        // so when A lands later on the server, a newer unsaved draft C survives both refreshNotifications() and updateNotificationPrefs()!
        val origQuiet = QuietHours(enabled = true, start = "23:00", end = "07:00", tz = "UTC")
        val targetA = QuietHours(enabled = true, start = "22:25", end = "05:10", tz = "UTC")
        val targetB = QuietHours(enabled = true, start = "22:00", end = "08:00", tz = "UTC")
        var serverQuiet = origQuiet
        var failNextSave = true
        val notifApi = FakeDeviceSettings(
            prefsResult = { SpatialServerSettingsModel.demoNotificationPrefs().copy(quiet = serverQuiet) },
            lowDistResult = { false },
            saveQuietHandler = { q ->
                if (failNextSave) throw java.net.SocketTimeoutException("A delayed")
                serverQuiet = q
                q
            },
            savePrefsHandler = { prefs -> prefs.copy(quiet = serverQuiet) },
        )
        controller.deviceSettingsOverrideForTest = notifApi
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()

        // Step 1: Save A times out (unresolved ambiguous target A):
        controller.saveQuietHours(true, targetA.start, targetA.end, expectedHubGen = gen)
        advanceUntilIdle()
        // Step 2: Intermediate refresh still sees origQuiet:
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        // Step 3: Save B succeeds (must NOT forget unresolved target A!):
        failNextSave = false
        controller.saveQuietHours(true, targetB.start, targetB.end, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(targetB.start, controller.state.value.serverSettings.devicePrefs?.quiet?.start)
        // Step 4: User drafts C:
        val draftC = QuietHoursDraft(enabled = true, start = "21:35", end = "06:30")
        controller.updateQuietHoursDraft(draftC, expectedHubGen = gen)
        // Step 5: Earlier ambiguous save A finally lands on server -> refreshNotifications() preserves draft C!
        serverQuiet = targetA
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(targetA, controller.state.value.serverSettings.devicePrefs?.quiet)
        assertEquals(
            "Delayed ambiguous save A landing after successful save B must NOT erase draft C on refresh",
            draftC,
            controller.state.value.serverSettings.quietHoursDraft,
        )

        // Same invariant through updateNotificationPrefs()!
        serverQuiet = origQuiet
        failNextSave = true
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        controller.saveQuietHours(true, targetA.start, targetA.end, expectedHubGen = gen)
        advanceUntilIdle()
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        failNextSave = false
        controller.saveQuietHours(true, targetB.start, targetB.end, expectedHubGen = gen)
        advanceUntilIdle()
        controller.updateQuietHoursDraft(draftC, expectedHubGen = gen)
        serverQuiet = targetA
        controller.updateServerNotificationPrefs(input = false, done = null, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(
            "Delayed ambiguous save A landing after successful save B must NOT erase draft C on updateNotificationPrefs()",
            draftC,
            controller.state.value.serverSettings.quietHoursDraft,
        )
    }

    @Test
    fun round61HardeningCoversCrossEpochReplayUnfamiliarEpochReconciliationAndIdenticalQuietRetry() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r61", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = emptyList(),
        )
        val gen = controller.currentLifecycleGenForTest()
        val updatesApi = FakeHubUpdates()
        controller.hubUpdatesOverrideForTest = updatesApi

        // (1) P2-1: Cross-epoch replay from superseded epoch A MUST be discarded after HTTP established epoch B
        // (HardBlock), and an unfamiliar new epoch C broadcast must fail closed & reconcile through HTTP before mutations!
        val epochA = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r61-A")
        val epochB = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r61-B")
        val epochC = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r61-C")
        val candId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r61")
        val epochARev9 = HubUpdateStatus(
            version = "1.28.0",
            build = 2800L,
            channel = "release",
            canUpdate = true,
            state = "available",
            latest = persona.core.contracts.api.HubRelease(version = "1.29.0", build = 2900L, newer = true),
            upgrade = HubUpgradeStatus(epoch = epochA, revision = 9, candidateId = candId, risk = null),
        )
        val epochBRev1HardBlock = epochARev9.copy(
            canUpdate = false,
            upgrade = HubUpgradeStatus(epoch = epochB, revision = 1, candidateId = candId, risk = HubUpgradeRisk.HardBlock),
        )
        val epochCRev1Eligible = epochARev9.copy(
            canUpdate = true,
            upgrade = HubUpgradeStatus(epoch = epochC, revision = 1, candidateId = candId, risk = null),
        )
        var settingsWrites = 0
        updatesApi.settingsResult = { auto ->
            settingsWrites += 1
            epochBRev1HardBlock.copy(auto = auto == true)
        }
        updatesApi.historyResult = { emptyList() }
        // Step 1: HTTP establishes epoch A rev 9:
        updatesApi.statusResult = { epochARev9 }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("epoch-r61-A", controller.state.value.serverSettings.updateStatus?.upgrade?.epoch?.raw)
        // Step 2: HTTP establishes epoch B rev 1 HardBlock (supersedes epoch A!):
        updatesApi.statusResult = { epochBRev1HardBlock }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updatesHardBlocked)
        assertEquals("epoch-r61-B", controller.state.value.serverSettings.updateStatus?.upgrade?.epoch?.raw)
        // Step 3: Delayed WebSocket replay of superseded epoch A rev 9 MUST be discarded!
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev9), expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("Superseded epoch A replay must NOT overwrite epoch B", "epoch-r61-B", controller.state.value.serverSettings.updateStatus?.upgrade?.epoch?.raw)
        assertTrue("Superseded epoch A replay must NOT clear HardBlock", controller.state.value.serverSettings.updatesHardBlocked)
        controller.setServerAutoUpdate(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("Auto-update write must stay blocked after superseded epoch A replay", 0, settingsWrites)

        // Step 4: Unfamiliar epoch C push while idle MUST NOT clear HardBlock until HTTP confirms epoch C!
        val epochCHttpGate = CompletableDeferred<HubUpdateStatus>()
        updatesApi.statusResult = { epochCHttpGate.await() }
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochCRev1Eligible), expectedHubGen = gen)
        runCurrent()
        assertTrue("Unfamiliar epoch C push must mark status stale while HTTP reconciles", controller.state.value.serverSettings.updatesStatusStale)
        assertTrue("Unfamiliar epoch C push must NOT clear HardBlock before HTTP confirmation", controller.state.value.serverSettings.updatesHardBlocked)
        controller.setServerAutoUpdate(true, expectedHubGen = gen)
        assertEquals("Mutations must remain blocked while unfamiliar epoch reconciles via HTTP", 0, settingsWrites)
        // Once HTTP confirms epoch B is still authoritative, HardBlock stays intact!
        epochCHttpGate.complete(epochBRev1HardBlock)
        advanceUntilIdle()
        assertEquals("epoch-r61-B", controller.state.value.serverSettings.updateStatus?.upgrade?.epoch?.raw)
        assertTrue(controller.state.value.serverSettings.updatesHardBlocked)

        // (2) P2-2: Retrying an identical quiet-hours save A successfully MUST NOT forget that the earlier timed-out
        // request for A may still land late after save B and erase unsaved draft C (on BOTH refresh and prefs update)!
        val origQuiet = QuietHours(enabled = true, start = "23:00", end = "07:00", tz = "UTC")
        val targetA = QuietHours(enabled = true, start = "22:25", end = "05:10", tz = "UTC")
        val targetB = QuietHours(enabled = true, start = "22:00", end = "08:00", tz = "UTC")
        val draftC = QuietHoursDraft(enabled = true, start = "21:35", end = "06:30")
        var serverQuiet = origQuiet
        var failNext = true
        val notifApi = FakeDeviceSettings(
            prefsResult = { SpatialServerSettingsModel.demoNotificationPrefs().copy(quiet = serverQuiet) },
            lowDistResult = { false },
            saveQuietHandler = { q ->
                if (failNext) throw java.net.SocketTimeoutException("original A timed out")
                serverQuiet = q
                q
            },
            savePrefsHandler = { prefs -> prefs.copy(quiet = serverQuiet) },
        )
        controller.deviceSettingsOverrideForTest = notifApi
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()

        // Step 1: Original save A times out:
        controller.saveQuietHours(true, targetA.start, targetA.end, expectedHubGen = gen)
        advanceUntilIdle()
        // Step 2: Retry IDENTICAL save A succeeds:
        failNext = false
        controller.saveQuietHours(true, targetA.start, targetA.end, expectedHubGen = gen)
        advanceUntilIdle()
        // Step 3: Save B succeeds:
        controller.saveQuietHours(true, targetB.start, targetB.end, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(targetB.start, controller.state.value.serverSettings.devicePrefs?.quiet?.start)
        // Step 4: User enters unsaved draft C:
        controller.updateQuietHoursDraft(draftC, expectedHubGen = gen)
        // Step 5: Original timed-out A finally lands late -> BOTH refreshNotifications() and updateNotificationPrefs() preserve draft C!
        serverQuiet = targetA
        controller.refreshServerNotifications(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(targetA, controller.state.value.serverSettings.devicePrefs?.quiet)
        assertEquals(
            "Late arrival of original timed-out A after identical retry + B must NOT erase draft C on refresh",
            draftC,
            controller.state.value.serverSettings.quietHoursDraft,
        )
        // Reset server to B, keep draft C, then observe late A through updateNotificationPrefs():
        serverQuiet = targetB
        controller.saveQuietHours(true, targetB.start, targetB.end, expectedHubGen = gen)
        advanceUntilIdle()
        controller.updateQuietHoursDraft(draftC, expectedHubGen = gen)
        serverQuiet = targetA
        controller.updateServerNotificationPrefs(input = false, done = null, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(
            "Late arrival of original timed-out A after identical retry + B must NOT erase draft C on updateNotificationPrefs()",
            draftC,
            controller.state.value.serverSettings.quietHoursDraft,
        )
    }

    @Test
    fun round62HardeningCoversEpochlessBroadcastFailedReconcileReplayCancelBroadcastBaselineAndLeavingSettingsCheckStop() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r62", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = emptyList(),
        )
        val gen = controller.currentLifecycleGenForTest()
        val updatesApi = FakeHubUpdates()
        controller.hubUpdatesOverrideForTest = updatesApi

        val epochA = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r62-A")
        val epochB = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r62-B")
        val epochFake = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r62-fake")
        val candId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r62")
        val latestRel = persona.core.contracts.api.HubRelease(version = "1.30.0", build = 3000L, newer = true)
        val epochARev9Eligible = HubUpdateStatus(
            version = "1.29.0",
            build = 2900L,
            channel = "release",
            canUpdate = true,
            state = "available",
            latest = latestRel,
            upgrade = HubUpgradeStatus(epoch = epochA, revision = 9, candidateId = candId, risk = null),
        )
        val epochBRev1HardBlock = epochARev9Eligible.copy(
            canUpdate = false,
            upgrade = HubUpgradeStatus(epoch = epochB, revision = 1, candidateId = candId, risk = HubUpgradeRisk.HardBlock),
        )
        val epochlessEligible = epochARev9Eligible.copy(upgrade = null)

        var settingsWrites = 0
        updatesApi.settingsResult = { auto ->
            settingsWrites += 1
            epochARev9Eligible.copy(auto = auto == true)
        }
        updatesApi.historyResult = { emptyList() }

        // (1) P2-1: Epochless broadcast (upgrade == null) MUST NOT clear an HTTP-established HardBlock!
        updatesApi.statusResult = { epochBRev1HardBlock }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updatesHardBlocked)
        val reconcileGate1 = CompletableDeferred<HubUpdateStatus>()
        updatesApi.statusResult = { reconcileGate1.await() }
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessEligible), expectedHubGen = gen)
        runCurrent()
        assertTrue("Epochless broadcast after established epoch must mark status stale", controller.state.value.serverSettings.updatesStatusStale)
        assertTrue("Epochless broadcast must NOT clear HardBlock before HTTP confirms", controller.state.value.serverSettings.updatesHardBlocked)
        controller.setServerAutoUpdate(true, expectedHubGen = gen)
        assertEquals("Auto-update write must stay blocked during epochless reconciliation", 0, settingsWrites)
        reconcileGate1.complete(epochBRev1HardBlock)
        advanceUntilIdle()
        assertTrue(controller.state.value.serverSettings.updatesHardBlocked)
        assertEquals("epoch-r62-B", controller.state.value.serverSettings.updateStatus?.upgrade?.epoch?.raw)

        // (2) P2-2: Failed unfamiliar-epoch reconciliation MUST NOT be bypassed by a replay of the old epoch!
        val controller2 = SpatialAppController(scope = TestScope(dispatcher))
        controller2.installLiveTransportsForTest(
            hubScope = HubScope("hub-r62-p2", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = emptyList(),
        )
        val gen2 = controller2.currentLifecycleGenForTest()
        val api2 = FakeHubUpdates()
        controller2.hubUpdatesOverrideForTest = api2
        var writes2 = 0
        api2.settingsResult = { auto ->
            writes2 += 1
            epochARev9Eligible.copy(auto = auto == true)
        }
        api2.historyResult = { emptyList() }
        // Step 1: HTTP establishes eligible epoch A rev 9:
        api2.statusResult = { epochARev9Eligible }
        controller2.refreshServerUpdates(expectedHubGen = gen2)
        advanceUntilIdle()
        assertFalse(controller2.state.value.serverSettings.updatesStatusStale)
        // Step 2: Unfamiliar epoch B HardBlock broadcast triggers HTTP reconciliation which FAILS!
        api2.statusResult = { throw java.io.IOException("transient hub error") }
        controller2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBRev1HardBlock), expectedHubGen = gen2)
        advanceUntilIdle()
        assertTrue("Failed unfamiliar-epoch reconciliation must keep updatesStatusStale=true", controller2.state.value.serverSettings.updatesStatusStale)
        // Step 3: Identical replay of epoch A rev 9 arrives -> MUST NOT clear stale protection or permit writes!
        controller2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev9Eligible), expectedHubGen = gen2)
        advanceUntilIdle()
        assertTrue("Old-epoch replay after failed unfamiliar reconciliation must NOT clear stale", controller2.state.value.serverSettings.updatesStatusStale)
        controller2.setServerAutoUpdate(true, expectedHubGen = gen2)
        advanceUntilIdle()
        assertEquals("Auto-update write must stay blocked after old-epoch replay", 0, writes2)
        // Step 4: Authoritative HTTP finally recovers with epoch B HardBlock:
        api2.statusResult = { epochBRev1HardBlock }
        controller2.refreshServerUpdates(expectedHubGen = gen2)
        advanceUntilIdle()
        assertFalse(controller2.state.value.serverSettings.updatesStatusStale)
        assertTrue(controller2.state.value.serverSettings.updatesHardBlocked)

        // (3) P2-3: Cancel dispatch aborted by a conflicting broadcast MUST keep HTTP freshStatus as baseline
        // and NEVER establish the broadcast's epoch as authoritative (preventing lockout of the real epoch)!
        val controller3 = SpatialAppController(scope = TestScope(dispatcher))
        controller3.installLiveTransportsForTest(
            hubScope = HubScope("hub-r62-p3", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = emptyList(),
        )
        val gen3 = controller3.currentLifecycleGenForTest()
        val api3 = FakeHubUpdates()
        controller3.hubUpdatesOverrideForTest = api3
        val workingEpochARev1 = HubUpdateStatus(
            version = "1.29.0",
            build = 2900L,
            channel = "release",
            canUpdate = false,
            canCancel = true,
            state = "downloading",
            latest = latestRel,
            upgrade = HubUpgradeStatus(epoch = epochA, revision = 1, candidateId = candId, risk = null),
        )
        val workingEpochARev2 = workingEpochARev1.copy(
            upgrade = HubUpgradeStatus(epoch = epochA, revision = 2, candidateId = candId, risk = null),
        )
        val fakeEpochBroadcast = HubUpdateStatus(
            version = "1.29.0",
            build = 2900L,
            channel = "release",
            canUpdate = true,
            canCancel = false,
            state = "available",
            latest = latestRel,
            upgrade = HubUpgradeStatus(epoch = epochFake, revision = 5, candidateId = candId, risk = null),
        )
        api3.historyResult = { emptyList() }
        api3.statusResult = { workingEpochARev1 }
        controller3.refreshServerUpdates(expectedHubGen = gen3)
        advanceUntilIdle()
        var statusCalls3 = 0
        var cancelCalls3 = 0
        val preflightGate3 = CompletableDeferred<HubUpdateStatus>()
        api3.statusResult = {
            statusCalls3 += 1
            if (statusCalls3 == 1) {
                preflightGate3.await()
            } else {
                // Reconcile HTTP returns real epoch A rev 2!
                workingEpochARev2
            }
        }
        api3.cancelResult = {
            cancelCalls3 += 1
            workingEpochARev2
        }
        controller3.cancelServerUpdate(
            expectedHubGen = gen3,
            expectedTarget = SpatialServerSettingsModel.cancelTarget(workingEpochARev1),
        )
        runCurrent()
        // Complete preflight with real epoch A rev 1, then deliver conflicting fake-epoch broadcast before dispatch:
        preflightGate3.complete(workingEpochARev1)
        controller3.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(fakeEpochBroadcast), expectedHubGen = gen3)
        advanceUntilIdle()
        assertEquals("Cancel must abort before POST /cancel when conflicting broadcast arrives", 0, cancelCalls3)
        assertEquals(
            "Real epoch A rev 2 from authoritative HTTP MUST NOT be rejected as superseded by aborted broadcast!",
            "epoch-r62-A",
            controller3.state.value.serverSettings.updateStatus?.upgrade?.epoch?.raw,
        )
        assertEquals(2, controller3.state.value.serverSettings.updateStatus?.upgrade?.revision)
        assertFalse(controller3.state.value.serverSettings.updatesStatusStale)

        // (4) P2-4: Leaving Settings Connection (e.g. navigating to About or closing Settings) MUST cancel
        // active asynchronous update check polling (docs/operations/hub-update.md#L1629)!
        val controller4 = SpatialAppController(scope = TestScope(dispatcher))
        controller4.installLiveTransportsForTest(
            hubScope = HubScope("hub-r62-p4", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = emptyList(),
        )
        val gen4 = controller4.currentLifecycleGenForTest()
        val api4 = FakeHubUpdates()
        controller4.hubUpdatesOverrideForTest = api4
        var pollReadsAfterLeave = 0
        var checkCancelled = false
        val startedCheck = CompletableDeferred<Unit>()
        api4.historyResult = { emptyList() }
        api4.checkResult = {
            startedCheck.complete(Unit)
            try {
                kotlinx.coroutines.delay(2_000L)
                pollReadsAfterLeave += 1
                epochARev9Eligible
            } catch (e: kotlinx.coroutines.CancellationException) {
                checkCancelled = true
                throw e
            }
        }
        controller4.openSettings(persona.spacepro.state.SettingsSection.Connection)
        controller4.checkServerUpdates(expectedHubGen = gen4)
        runCurrent()
        assertTrue(startedCheck.isCompleted)
        assertTrue(controller4.state.value.serverSettings.updatesChecking)
        // Navigate from Connection to About -> must stop async check polling immediately!
        controller4.selectSettingsSection(persona.spacepro.state.SettingsSection.About)
        advanceUntilIdle()
        assertTrue("Leaving Settings Connection to About must cancel active async check job", checkCancelled)
        assertEquals("Zero check-progress poll reads may execute after leaving Settings Connection", 0, pollReadsAfterLeave)
        assertFalse(controller4.state.value.serverSettings.updatesChecking)
        assertFalse(controller4.state.value.serverSettings.updatesBusy)
        assertTrue("Leaving mid-check must mark status stale so reopening reconciles via HTTP", controller4.state.value.serverSettings.updatesStatusStale)
    }

    @Test
    fun round63HardeningCoversSingleGetUncontestedRefreshNewerRevisionDuringHistoryAndCancelEpochIdentity() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val controller = SpatialAppController(scope = TestScope(dispatcher))
        controller.installLiveTransportsForTest(
            hubScope = HubScope("hub-r63", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = emptyList(),
        )
        val gen = controller.currentLifecycleGenForTest()
        val api = FakeHubUpdates()
        controller.hubUpdatesOverrideForTest = api

        val epochA = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r63-A")
        val epochB = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r63-B")
        val candId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r63")
        val rel = persona.core.contracts.api.HubRelease(version = "1.31.0", build = 3100L, newer = true)
        val epochARev1 = HubUpdateStatus(
            version = "1.30.0",
            build = 3000L,
            channel = "release",
            canUpdate = true,
            state = "available",
            latest = rel,
            upgrade = HubUpgradeStatus(epoch = epochA, revision = 1, candidateId = candId, risk = null),
        )
        val epochBRev1Eligible = epochARev1.copy(
            upgrade = HubUpgradeStatus(epoch = epochB, revision = 1, candidateId = candId, risk = null),
        )
        val epochBRev2HardBlock = epochARev1.copy(
            canUpdate = false,
            upgrade = HubUpgradeStatus(epoch = epochB, revision = 2, candidateId = candId, risk = HubUpgradeRisk.HardBlock),
        )

        // (1) P2-1: Uncontested refresh with an established epoch MUST issue EXACTLY ONE status() GET!
        var statusGets = 0
        api.statusResult = {
            statusGets += 1
            epochARev1
        }
        api.historyResult = { emptyList() }
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("First uncontested refresh must call status() exactly once", 1, statusGets)
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("Second uncontested refresh with empty push buffer must also call status() exactly once", 2, statusGets)
        assertFalse(controller.state.value.serverSettings.updatesStatusStale)

        // (2) P2-2: Newer HardBlock revision (B rev 2) arriving during sequential history after unfamiliar-epoch
        // reconciliation (A -> B rev 1) MUST NOT be discarded and MUST block auto-update writes!
        var writes = 0
        var latestHttpStatus = epochBRev1Eligible
        val historyGate = CompletableDeferred<List<HubUpdateRecord>>()
        api.statusResult = { latestHttpStatus }
        api.historyResult = { historyGate.await() }
        api.settingsResult = { auto ->
            writes += 1
            latestHttpStatus.copy(auto = auto == true)
        }
        // Unfamiliar epoch B rev 1 broadcast triggers HTTP reconciliation (startedFromStale -> sequential history):
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBRev1Eligible), expectedHubGen = gen)
        runCurrent()
        // HTTP status() established B rev 1; now while sequential history() is in flight, B rev 2 HardBlock arrives!
        latestHttpStatus = epochBRev2HardBlock
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBRev2HardBlock), expectedHubGen = gen)
        historyGate.complete(emptyList())
        advanceUntilIdle()
        assertEquals(2, controller.state.value.serverSettings.updateStatus?.upgrade?.revision)
        assertTrue(
            "Newer HardBlock revision B rev 2 arriving during sequential history MUST be preserved and block updates",
            controller.state.value.serverSettings.updatesHardBlocked,
        )
        controller.setServerAutoUpdate(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("Auto-update write MUST be blocked after B rev 2 HardBlock", 0, writes)

        // (3) P2-3: Cancel preflight MUST include normalized epoch in UpdateCancelTarget and reject A -> B
        // and A -> epochless transitions when candidateId/attemptId are absent (while keeping epochless == epochless)!
        val workingEpochA = HubUpdateStatus(
            version = "1.30.0",
            build = 3000L,
            channel = "release",
            canUpdate = false,
            canCancel = true,
            state = "downloading",
            latest = rel,
            upgrade = HubUpgradeStatus(epoch = epochA, revision = 1, candidateId = null, risk = null),
        )
        val workingEpochB = workingEpochA.copy(
            upgrade = HubUpgradeStatus(epoch = epochB, revision = 1, candidateId = null, risk = null),
        )
        val workingEpochless = workingEpochA.copy(upgrade = null)
        val targetA = SpatialServerSettingsModel.cancelTarget(workingEpochA)!!
        val targetB = SpatialServerSettingsModel.cancelTarget(workingEpochB)!!
        val targetEpochless = SpatialServerSettingsModel.cancelTarget(workingEpochless)!!
        assertEquals("epoch-r63-A", targetA.epoch)
        assertEquals("epoch-r63-B", targetB.epoch)
        assertNull(targetEpochless.epoch)
        assertTrue("Epoch change A -> B must produce distinct cancel target", targetA != targetB)
        assertTrue("Epoch disappearance A -> null must produce distinct cancel target", targetA != targetEpochless)
        assertEquals("Legacy epochless snapshots stay compatible", targetEpochless, SpatialServerSettingsModel.cancelTarget(workingEpochless.copy(state = "restarting")))

        val controller3 = SpatialAppController(scope = TestScope(dispatcher))
        controller3.installLiveTransportsForTest(
            hubScope = HubScope("hub-r63-cancel", "gen-1"),
            transport = NoopMessageTransport,
            composer = null,
            sessions = emptyList(),
        )
        val gen3 = controller3.currentLifecycleGenForTest()
        val api3 = FakeHubUpdates()
        controller3.hubUpdatesOverrideForTest = api3
        var cancelCalls = 0
        api3.historyResult = { emptyList() }
        api3.cancelResult = {
            cancelCalls += 1
            workingEpochA.copy(canCancel = false, state = "idle")
        }
        // Load epoch A working update, then preflight returns epoch B -> MUST NOT dispatch cancel():
        api3.statusResult = { workingEpochA }
        controller3.refreshServerUpdates(expectedHubGen = gen3)
        advanceUntilIdle()
        api3.statusResult = { workingEpochB }
        controller3.cancelServerUpdate(expectedHubGen = gen3, expectedTarget = targetA)
        advanceUntilIdle()
        assertEquals("Cancel preflight returning epoch B must NOT cancel epoch A tap", 0, cancelCalls)
        // Reload epoch B working update, then preflight returns epochless -> MUST NOT dispatch cancel():
        api3.statusResult = { workingEpochless }
        controller3.cancelServerUpdate(expectedHubGen = gen3, expectedTarget = targetB)
        advanceUntilIdle()
        assertEquals("Cancel preflight returning epochless must NOT cancel epoch B tap", 0, cancelCalls)
        // Epochless working update + epochless preflight -> compatible, dispatches cancel() once:
        controller3.cancelServerUpdate(expectedHubGen = gen3, expectedTarget = targetEpochless)
        advanceUntilIdle()
        assertEquals("Compatible epochless preflight must dispatch cancel() once", 1, cancelCalls)
    }

    @Test
    fun round64HardeningCoversReconfirmedEpochHistoryNewerRevUnfamiliarRevWatermarkAndBroadcastEpochDrop() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val epochA = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r64-A")
        val epochB = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r64-B")
        val candId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r64")
        val rel = persona.core.contracts.api.HubRelease(version = "1.32.0", build = 3200L, newer = true)
        val epochlessEligible = HubUpdateStatus(
            version = "1.31.0",
            build = 3100L,
            channel = "release",
            canUpdate = true,
            state = "available",
            latest = rel,
            upgrade = null,
        )
        val epochARev1Eligible = epochlessEligible.copy(
            upgrade = HubUpgradeStatus(epoch = epochA, revision = 1, candidateId = candId, risk = null),
        )
        val epochARev2HardBlock = epochlessEligible.copy(
            canUpdate = false,
            upgrade = HubUpgradeStatus(epoch = epochA, revision = 2, candidateId = candId, risk = HubUpgradeRisk.HardBlock),
        )
        val epochBRev1Eligible = epochlessEligible.copy(
            upgrade = HubUpgradeStatus(epoch = epochB, revision = 1, candidateId = candId, risk = null),
        )
        val epochBRev2HardBlock = epochlessEligible.copy(
            canUpdate = false,
            upgrade = HubUpgradeStatus(epoch = epochB, revision = 2, candidateId = candId, risk = HubUpgradeRisk.HardBlock),
        )

        // (1) P2-1: HTTP establishes A rev 1 -> unfamiliar B triggers reconcile -> HTTP reconfirms A rev 1 ->
        //     during sequential history(), A rev 2 HardBlock arrives -> MUST NOT be discarded and MUST block writes!
        val c1 = SpatialAppController(scope = TestScope(dispatcher))
        c1.installLiveTransportsForTest(HubScope("hub-r64-1", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen1 = c1.currentLifecycleGenForTest()
        val api1 = FakeHubUpdates()
        c1.hubUpdatesOverrideForTest = api1
        var writes1 = 0
        var latestHttp1 = epochARev1Eligible
        val historyGate1 = CompletableDeferred<List<HubUpdateRecord>>()
        api1.statusResult = { latestHttp1 }
        api1.historyResult = { emptyList() }
        api1.settingsResult = { auto ->
            writes1 += 1
            latestHttp1.copy(auto = auto == true)
        }
        c1.refreshServerUpdates(expectedHubGen = gen1)
        advanceUntilIdle()
        api1.historyResult = { historyGate1.await() }
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBRev1Eligible), expectedHubGen = gen1)
        runCurrent()
        // HTTP reconfirmed A rev 1 and entered sequential history(); now A rev 2 HardBlock arrives:
        latestHttp1 = epochARev2HardBlock
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev2HardBlock), expectedHubGen = gen1)
        historyGate1.complete(emptyList())
        advanceUntilIdle()
        assertEquals(2, c1.state.value.serverSettings.updateStatus?.upgrade?.revision)
        assertTrue("A rev 2 HardBlock arriving during reconfirmed-A sequential history must block updates", c1.state.value.serverSettings.updatesHardBlocked)
        c1.setServerAutoUpdate(true, expectedHubGen = gen1)
        advanceUntilIdle()
        assertEquals("Auto-update PUT must be blocked after A rev 2 HardBlock", 0, writes1)

        // (2) P2-2: Idle unfamiliar B rev 2 HardBlock broadcast records B's rev-2 watermark so stale HTTP B rev 1
        //     eligible is rejected and fails closed (0 writes)!
        val c2 = SpatialAppController(scope = TestScope(dispatcher))
        c2.installLiveTransportsForTest(HubScope("hub-r64-2", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen2 = c2.currentLifecycleGenForTest()
        val api2 = FakeHubUpdates()
        c2.hubUpdatesOverrideForTest = api2
        var writes2 = 0
        api2.statusResult = { epochARev1Eligible }
        api2.historyResult = { emptyList() }
        api2.settingsResult = { auto ->
            writes2 += 1
            epochBRev1Eligible.copy(auto = auto == true)
        }
        c2.refreshServerUpdates(expectedHubGen = gen2)
        advanceUntilIdle()
        // Now HTTP returns stale B rev 1 eligible while idle WS delivers B rev 2 HardBlock:
        api2.statusResult = { epochBRev1Eligible }
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBRev2HardBlock), expectedHubGen = gen2)
        advanceUntilIdle()
        assertTrue("Stale HTTP B rev 1 after idle B rev 2 HardBlock broadcast must fail closed stale", c2.state.value.serverSettings.updatesStatusStale)
        c2.setServerAutoUpdate(true, expectedHubGen = gen2)
        advanceUntilIdle()
        assertEquals("Auto-update PUT must be blocked when HTTP returns stale B rev 1 after B rev 2 broadcast", 0, writes2)

        // (3) P2-3: HTTP initially returns epochless -> WS delivers controlled B rev 2 HardBlock -> delayed
        //     epochless eligible broadcast MUST NOT clear HardBlock without HTTP reconciliation!
        val c3 = SpatialAppController(scope = TestScope(dispatcher))
        c3.installLiveTransportsForTest(HubScope("hub-r64-3", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen3 = c3.currentLifecycleGenForTest()
        val api3 = FakeHubUpdates()
        c3.hubUpdatesOverrideForTest = api3
        var writes3 = 0
        val reconcileGate3 = CompletableDeferred<HubUpdateStatus>()
        api3.statusResult = { epochlessEligible }
        api3.historyResult = { emptyList() }
        api3.settingsResult = { auto ->
            writes3 += 1
            epochlessEligible.copy(auto = auto == true)
        }
        c3.refreshServerUpdates(expectedHubGen = gen3)
        advanceUntilIdle()
        // Controlled B rev 2 HardBlock broadcast arrives:
        c3.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBRev2HardBlock), expectedHubGen = gen3)
        advanceUntilIdle()
        assertTrue(c3.state.value.serverSettings.updatesHardBlocked)
        // Delayed epochless eligible broadcast arrives -> must fail closed & reconcile via HTTP!
        api3.statusResult = { reconcileGate3.await() }
        c3.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessEligible), expectedHubGen = gen3)
        runCurrent()
        assertTrue("Delayed epochless broadcast after controlled B HardBlock must mark status stale", c3.state.value.serverSettings.updatesStatusStale)
        assertTrue("Delayed epochless broadcast must NOT clear broadcast-delivered HardBlock before HTTP confirms", c3.state.value.serverSettings.updatesHardBlocked)
        c3.setServerAutoUpdate(true, expectedHubGen = gen3)
        assertEquals("Auto-update PUT must stay blocked during epochless reconciliation", 0, writes3)
        reconcileGate3.complete(epochBRev2HardBlock)
        advanceUntilIdle()
        assertTrue(c3.state.value.serverSettings.updatesHardBlocked)
        c3.setServerAutoUpdate(true, expectedHubGen = gen3)
        advanceUntilIdle()
        assertEquals("Auto-update PUT must remain blocked after HTTP confirms B rev 2 HardBlock", 0, writes3)
    }

    @Test
    fun round65HardeningCoversPreReconfirmNewerSourceRevFailedRefreshControlledEvidenceAndEpochlessRetiringBroadcastEpoch() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val epochA = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r65-A")
        val epochB = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r65-B")
        val candId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r65")
        val rel = persona.core.contracts.api.HubRelease(version = "1.33.0", build = 3300L, newer = true)
        val epochlessEligible = HubUpdateStatus(
            version = "1.32.0",
            build = 3200L,
            channel = "release",
            canUpdate = true,
            state = "available",
            latest = rel,
            upgrade = null,
        )
        val epochlessBlocked = epochlessEligible.copy(canUpdate = false)
        val epochARev1Eligible = epochlessEligible.copy(
            upgrade = HubUpgradeStatus(epoch = epochA, revision = 1, candidateId = candId, risk = null),
        )
        val epochARev2HardBlock = epochlessEligible.copy(
            canUpdate = false,
            upgrade = HubUpgradeStatus(epoch = epochA, revision = 2, candidateId = candId, risk = HubUpgradeRisk.HardBlock),
        )
        val epochBRev1Eligible = epochlessEligible.copy(
            upgrade = HubUpgradeStatus(epoch = epochB, revision = 1, candidateId = candId, risk = null),
        )

        // (1) P2-1: HTTP establishes A rev 1 -> unfamiliar B triggers reconcile -> A rev 2 HardBlock arrives
        //     BEFORE the pending HTTP response returns stale A rev 1 -> A rev 2 watermark MUST reject A rev 1!
        val c1 = SpatialAppController(scope = TestScope(dispatcher))
        c1.installLiveTransportsForTest(HubScope("hub-r65-1", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen1 = c1.currentLifecycleGenForTest()
        val api1 = FakeHubUpdates()
        c1.hubUpdatesOverrideForTest = api1
        var writes1 = 0
        val reconcileGate1 = CompletableDeferred<HubUpdateStatus>()
        var statusCalls1 = 0
        api1.statusResult = {
            statusCalls1 += 1
            when (statusCalls1) {
                1 -> epochARev1Eligible
                2 -> reconcileGate1.await()
                else -> epochARev1Eligible
            }
        }
        api1.historyResult = { emptyList() }
        api1.settingsResult = { auto ->
            writes1 += 1
            epochARev1Eligible.copy(auto = auto == true)
        }
        c1.refreshServerUpdates(expectedHubGen = gen1)
        advanceUntilIdle()
        // Unfamiliar B starts reconciliation (in-flight on reconcileGate1):
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBRev1Eligible), expectedHubGen = gen1)
        runCurrent()
        // A rev 2 HardBlock arrives BEFORE reconcileGate1 returns stale A rev 1:
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev2HardBlock), expectedHubGen = gen1)
        reconcileGate1.complete(epochARev1Eligible)
        advanceUntilIdle()
        assertTrue("Stale HTTP A rev 1 after A rev 2 HardBlock arrived during reconcile must fail closed stale", c1.state.value.serverSettings.updatesStatusStale)
        c1.setServerAutoUpdate(true, expectedHubGen = gen1)
        advanceUntilIdle()
        assertEquals("Auto-update PUT must be blocked after A rev 2 HardBlock watermark", 0, writes1)

        // (2) P2-2: HTTP establishes epochless -> during refresh, controlled A rev 2 HardBlock is buffered ->
        //     HTTP fails -> delayed epochless eligible broadcast MUST NOT clear stale protection without HTTP!
        val c2 = SpatialAppController(scope = TestScope(dispatcher))
        c2.installLiveTransportsForTest(HubScope("hub-r65-2", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen2 = c2.currentLifecycleGenForTest()
        val api2 = FakeHubUpdates()
        c2.hubUpdatesOverrideForTest = api2
        var writes2 = 0
        val refreshGate2 = CompletableDeferred<HubUpdateStatus>()
        val reconcileGate2 = CompletableDeferred<HubUpdateStatus>()
        var statusCalls2 = 0
        api2.statusResult = {
            statusCalls2 += 1
            when (statusCalls2) {
                1 -> epochlessEligible
                2 -> refreshGate2.await()
                else -> reconcileGate2.await()
            }
        }
        api2.historyResult = { emptyList() }
        api2.settingsResult = { auto ->
            writes2 += 1
            epochlessEligible.copy(auto = auto == true)
        }
        c2.refreshServerUpdates(expectedHubGen = gen2)
        advanceUntilIdle()
        // Start second refresh, buffer controlled A rev 2 HardBlock, then fail the refresh:
        c2.refreshServerUpdates(expectedHubGen = gen2)
        runCurrent()
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev2HardBlock), expectedHubGen = gen2)
        refreshGate2.completeExceptionally(java.io.IOException("refresh failed"))
        advanceUntilIdle()
        assertTrue(c2.state.value.serverSettings.updatesStatusStale)
        // Delayed epochless eligible broadcast MUST fail closed and trigger HTTP reconciliation (NOT clear stale!):
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessEligible), expectedHubGen = gen2)
        runCurrent()
        assertTrue("Epochless broadcast after failed refresh with controlled broadcast must keep updatesStatusStale=true", c2.state.value.serverSettings.updatesStatusStale)
        assertEquals("Epochless broadcast must trigger a fresh HTTP status() reconciliation", 3, statusCalls2)
        c2.setServerAutoUpdate(true, expectedHubGen = gen2)
        assertEquals("Auto-update PUT must remain blocked", 0, writes2)
        reconcileGate2.complete(epochARev2HardBlock)
        advanceUntilIdle()
        assertTrue(c2.state.value.serverSettings.updatesHardBlocked)

        // (3) P2-3: Controlled B rev 1 broadcast establishes displayed status -> authoritative HTTP returns
        //     epochless canUpdate=false -> replaying B rev 1 MUST be discarded as retired (0 PUTs)!
        val c3 = SpatialAppController(scope = TestScope(dispatcher))
        c3.installLiveTransportsForTest(HubScope("hub-r65-3", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen3 = c3.currentLifecycleGenForTest()
        val api3 = FakeHubUpdates()
        c3.hubUpdatesOverrideForTest = api3
        var writes3 = 0
        api3.statusResult = { epochlessBlocked }
        api3.historyResult = { emptyList() }
        api3.settingsResult = { auto ->
            writes3 += 1
            epochBRev1Eligible.copy(auto = auto == true)
        }
        // First, B rev 1 broadcast arrives before any controlled HTTP epoch:
        c3.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBRev1Eligible), expectedHubGen = gen3)
        advanceUntilIdle()
        assertEquals("epoch-r65-B", c3.state.value.serverSettings.updateStatus?.upgrade?.epoch?.raw)
        // Authoritative HTTP returns epochless canUpdate=false -> MUST retire broadcast-established epoch B!
        c3.refreshServerUpdates(expectedHubGen = gen3)
        advanceUntilIdle()
        assertEquals(false, c3.state.value.serverSettings.updateStatus?.canUpdate)
        assertNull(c3.state.value.serverSettings.updateStatus?.upgrade)
        // Replay of B rev 1 arrives -> MUST be discarded as superseded!
        c3.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBRev1Eligible), expectedHubGen = gen3)
        advanceUntilIdle()
        assertEquals("Replaying retired broadcast epoch B must NOT restore canUpdate=true", false, c3.state.value.serverSettings.updateStatus?.canUpdate)
        c3.setServerAutoUpdate(true, expectedHubGen = gen3)
        advanceUntilIdle()
        assertEquals("Auto-update PUT must remain blocked after retired B replay", 0, writes3)
    }

    @Test
    fun round66HardeningCoversCausalEpochRetirementUnfamiliarEpochRetirementAndSameRevisionAutoWriteProtection() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val epochA = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r66-A")
        val epochB = persona.core.contracts.generated.HubUpgradeEpoch("epoch-r66-B")
        val candId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r66")
        val rel = persona.core.contracts.api.HubRelease(version = "1.34.0", build = 3400L, newer = true)
        val epochlessEligible = HubUpdateStatus(
            version = "1.33.0",
            build = 3300L,
            channel = "release",
            canUpdate = true,
            state = "available",
            latest = rel,
            upgrade = null,
        )
        val epochlessBlocked = epochlessEligible.copy(canUpdate = false)
        val epochARev5AutoOff = epochlessEligible.copy(
            auto = false,
            upgrade = HubUpgradeStatus(epoch = epochA, revision = 5, candidateId = candId, risk = null),
        )
        val epochARev5AutoOn = epochARev5AutoOff.copy(auto = true)
        val epochBRev1Eligible = epochlessEligible.copy(
            upgrade = HubUpgradeStatus(epoch = epochB, revision = 1, candidateId = candId, risk = null),
        )
        val epochBRev1HardBlock = epochlessEligible.copy(
            canUpdate = false,
            upgrade = HubUpgradeStatus(epoch = epochB, revision = 1, candidateId = candId, risk = HubUpgradeRisk.HardBlock),
        )
        val epochBRev2HardBlock = epochlessEligible.copy(
            canUpdate = false,
            upgrade = HubUpgradeStatus(epoch = epochB, revision = 2, candidateId = candId, risk = HubUpgradeRisk.HardBlock),
        )

        // (1) P2-1: An older epochless HTTP status returning while parallel history is pending MUST NOT permanently
        //     retire a newly arrived controlled broadcast epoch B; fresh HTTP returning B rev 1/rev 2 MUST succeed!
        val c1 = SpatialAppController(scope = TestScope(dispatcher))
        c1.installLiveTransportsForTest(HubScope("hub-r66-1", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen1 = c1.currentLifecycleGenForTest()
        val api1 = FakeHubUpdates()
        c1.hubUpdatesOverrideForTest = api1
        val historyGate1 = CompletableDeferred<List<HubUpdateRecord>>()
        var statusCalls1 = 0
        api1.statusResult = {
            statusCalls1 += 1
            when (statusCalls1) {
                1 -> epochlessEligible
                2 -> epochBRev1HardBlock
                else -> epochBRev2HardBlock
            }
        }
        api1.historyResult = {
            if (statusCalls1 == 1) historyGate1.await() else emptyList()
        }
        c1.refreshServerUpdates(expectedHubGen = gen1)
        runCurrent()
        // While parallel historyGate1 is still pending (after status() returned epochless), B rev 1 HardBlock arrives:
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBRev1HardBlock), expectedHubGen = gen1)
        historyGate1.complete(emptyList())
        advanceUntilIdle()
        assertFalse("Fresh HTTP B rev 1 MUST NOT be permanently retired by earlier epochless snapshot", c1.state.value.serverSettings.updatesStatusStale)
        assertEquals("epoch-r66-B", c1.state.value.serverSettings.updateStatus?.upgrade?.epoch?.raw)
        assertTrue(c1.state.value.serverSettings.updatesHardBlocked)
        // Subsequent refresh returning B rev 2 must also succeed cleanly!
        c1.refreshServerUpdates(expectedHubGen = gen1)
        advanceUntilIdle()
        assertFalse(c1.state.value.serverSettings.updatesStatusStale)
        assertEquals(2, c1.state.value.serverSettings.updateStatus?.upgrade?.revision)

        // (2) P2-2: Unfamiliar broadcast epoch B arriving while HTTP epoch A is active MUST be retired when a
        //     causally subsequent authoritative HTTP returns epochless canUpdate=false (replaying B rev 1 -> 0 PUTs)!
        val c2 = SpatialAppController(scope = TestScope(dispatcher))
        c2.installLiveTransportsForTest(HubScope("hub-r66-2", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen2 = c2.currentLifecycleGenForTest()
        val api2 = FakeHubUpdates()
        c2.hubUpdatesOverrideForTest = api2
        var writes2 = 0
        api2.historyResult = { emptyList() }
        api2.settingsResult = { auto ->
            writes2 += 1
            epochBRev1Eligible.copy(auto = auto == true)
        }
        api2.statusResult = { epochARev5AutoOff }
        c2.refreshServerUpdates(expectedHubGen = gen2)
        advanceUntilIdle()
        // Unfamiliar B rev 1 triggers causally subsequent HTTP reconciliation which returns epochless canUpdate=false:
        api2.statusResult = { epochlessBlocked }
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBRev1Eligible), expectedHubGen = gen2)
        advanceUntilIdle()
        assertEquals(false, c2.state.value.serverSettings.updateStatus?.canUpdate)
        // Replaying B rev 1 MUST be discarded as retired (0 PUTs):
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBRev1Eligible), expectedHubGen = gen2)
        advanceUntilIdle()
        assertEquals("Retired unfamiliar broadcast epoch B must NOT restore canUpdate=true", false, c2.state.value.serverSettings.updateStatus?.canUpdate)
        c2.setServerAutoUpdate(true, expectedHubGen = gen2)
        advanceUntilIdle()
        assertEquals("Auto-update PUT must remain blocked after retired B replay", 0, writes2)

        // (3) P2-3: Delayed pre-write same-revision broadcast (A rev 5, auto=false) arriving after a successful
        //     settings PUT (A rev 5, auto=true) MUST reconcile via authoritative HTTP instead of flipping UI back off!
        val c3 = SpatialAppController(scope = TestScope(dispatcher))
        c3.installLiveTransportsForTest(HubScope("hub-r66-3", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen3 = c3.currentLifecycleGenForTest()
        val api3 = FakeHubUpdates()
        c3.hubUpdatesOverrideForTest = api3
        var hubAuto3 = false
        val reconcileGate3 = CompletableDeferred<HubUpdateStatus>()
        var statusCalls3 = 0
        api3.historyResult = { emptyList() }
        api3.statusResult = {
            statusCalls3 += 1
            if (statusCalls3 <= 2) {
                epochARev5AutoOff
            } else {
                reconcileGate3.await()
            }
        }
        api3.settingsResult = { auto ->
            hubAuto3 = auto == true
            if (hubAuto3) epochARev5AutoOn else epochARev5AutoOff
        }
        c3.refreshServerUpdates(expectedHubGen = gen3)
        advanceUntilIdle()
        assertEquals(false, c3.state.value.serverSettings.updateStatus?.auto)
        // Successful PUT sets auto=true at same A rev 5:
        c3.setServerAutoUpdate(true, expectedHubGen = gen3)
        advanceUntilIdle()
        assertEquals(true, c3.state.value.serverSettings.updateStatus?.auto)
        // Delayed pre-write broadcast arrives with A rev 5, auto=false:
        c3.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev5AutoOff), expectedHubGen = gen3)
        runCurrent()
        assertEquals(
            "Delayed pre-write same-revision broadcast must NOT silently revert displayed auto=true",
            true,
            c3.state.value.serverSettings.updateStatus?.auto,
        )
        assertTrue(
            "Conflicting same-revision auto broadcast must mark stale and trigger authoritative HTTP reconciliation",
            c3.state.value.serverSettings.updatesStatusStale,
        )
        assertEquals(3, statusCalls3)
        // Authoritative HTTP confirms auto=true -> UI stays true and clears stale!
        reconcileGate3.complete(epochARev5AutoOn)
        advanceUntilIdle()
        assertEquals(true, c3.state.value.serverSettings.updateStatus?.auto)
        assertFalse(c3.state.value.serverSettings.updatesStatusStale)
    }

    @Test
    fun round67HardeningCoversCausalUnfamiliarBlockProvisionalAutoWriteAndEpochlessReplayPersistence() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val epochA = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a-r67")
        val epochB = persona.core.contracts.generated.HubUpgradeEpoch("epoch-b-r67")
        val candId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r67")
        val rel = persona.core.contracts.api.HubRelease(version = "1.34.0", build = 3400L, newer = true)
        val epochlessAvailOff = HubUpdateStatus(
            version = "1.33.0",
            build = 3300L,
            channel = "release",
            canUpdate = true,
            auto = false,
            state = "available",
            latest = rel,
            upgrade = null,
        )
        val epochARev5 = epochlessAvailOff.copy(
            upgrade = HubUpgradeStatus(epoch = epochA, revision = 5, candidateId = candId, risk = null),
        )
        val epochARev5AutoOn = epochARev5.copy(auto = true)
        val epochBRev1HardBlock = epochlessAvailOff.copy(
            canUpdate = false,
            upgrade = HubUpgradeStatus(epoch = epochB, revision = 1, candidateId = candId, risk = HubUpgradeRisk.HardBlock),
        )

        // (1) P2-1: Overlapping refresh started BEFORE unfamiliar epoch B arrives MUST NOT clear
        //     pendingUnfamiliarSourceEpochs["epoch-a-r67"] when its older HTTP response completes and
        //     the follow-up reconciliation GET fails — replay of A rev 5 stays blocked (0 PUTs).
        val c1 = SpatialAppController(scope = TestScope(dispatcher))
        c1.installLiveTransportsForTest(HubScope("hub-r67-1", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen1 = c1.currentLifecycleGenForTest()
        val api1 = FakeHubUpdates()
        c1.hubUpdatesOverrideForTest = api1
        val overlappingGetGate = CompletableDeferred<HubUpdateStatus>()
        var statusCalls1 = 0
        var puts1 = 0
        api1.historyResult = { emptyList() }
        api1.statusResult = {
            statusCalls1 += 1
            when (statusCalls1) {
                1 -> epochARev5
                2 -> overlappingGetGate.await()
                else -> throw IllegalStateException("reconcile_failed_r67")
            }
        }
        api1.settingsResult = { auto ->
            puts1 += 1
            epochARev5.copy(auto = auto == true)
        }
        c1.refreshServerUpdates(expectedHubGen = gen1)
        advanceUntilIdle()
        // Start overlapping refresh (statusCalls1 == 2), then deliver unfamiliar epoch B while it is in flight:
        c1.refreshServerUpdates(expectedHubGen = gen1)
        runCurrent()
        assertEquals(2, statusCalls1)
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBRev1HardBlock), expectedHubGen = gen1)
        runCurrent()
        // Complete the older HTTP request with A rev 5; follow-up reconcile GET (statusCalls1 == 3) fails:
        overlappingGetGate.complete(epochARev5)
        advanceUntilIdle()
        assertEquals(3, statusCalls1)
        assertTrue(c1.state.value.serverSettings.updatesStatusStale)
        // Replay A rev 5 and try setServerAutoUpdate(true) -> MUST stay stale and dispatch 0 PUTs!
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev5), expectedHubGen = gen1)
        advanceUntilIdle()
        assertTrue("Replayed old-epoch A rev 5 must NOT clear updatesStatusStale", c1.state.value.serverSettings.updatesStatusStale)
        c1.setServerAutoUpdate(true, expectedHubGen = gen1)
        advanceUntilIdle()
        assertEquals("Auto-update PUT must remain blocked after failed reconciliation + A replay", 0, puts1)

        // (2) P2-2: Successful auto-update PUT whose buffered-push reconciliation GET fails MUST retain
        //     provisional auto-write protection so a repeated pre-write broadcast triggers HTTP reconcile
        //     instead of clearing stale and reverting displayed auto to false.
        val c2 = SpatialAppController(scope = TestScope(dispatcher))
        c2.installLiveTransportsForTest(HubScope("hub-r67-2", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen2 = c2.currentLifecycleGenForTest()
        val api2 = FakeHubUpdates()
        c2.hubUpdatesOverrideForTest = api2
        val putGate2 = CompletableDeferred<HubUpdateStatus>()
        val finalReconcileGate2 = CompletableDeferred<HubUpdateStatus>()
        var statusCalls2 = 0
        api2.historyResult = { emptyList() }
        api2.statusResult = {
            statusCalls2 += 1
            when (statusCalls2) {
                1, 2 -> epochARev5
                3 -> throw IllegalStateException("reconcile_after_put_failed")
                else -> finalReconcileGate2.await()
            }
        }
        api2.settingsResult = { _ -> putGate2.await() }
        c2.refreshServerUpdates(expectedHubGen = gen2)
        advanceUntilIdle()
        c2.setServerAutoUpdate(true, expectedHubGen = gen2)
        runCurrent()
        // Old pre-write broadcast arrives during PUT:
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev5), expectedHubGen = gen2)
        runCurrent()
        // PUT succeeds with auto=true, then reconciliation GET (statusCalls2 == 3) fails:
        putGate2.complete(epochARev5AutoOn)
        advanceUntilIdle()
        assertEquals(3, statusCalls2)
        assertTrue(c2.state.value.serverSettings.updatesStatusStale)
        // Deliver identical pre-write broadcast again -> MUST NOT clear stale; MUST trigger status GET #4!
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev5), expectedHubGen = gen2)
        runCurrent()
        assertTrue("Pre-write broadcast after failed PUT reconcile must keep stale", c2.state.value.serverSettings.updatesStatusStale)
        assertEquals("Pre-write broadcast must trigger authoritative reconciliation GET", 4, statusCalls2)
        finalReconcileGate2.complete(epochARev5AutoOn)
        advanceUntilIdle()
        assertEquals(true, c2.state.value.serverSettings.updateStatus?.auto)
        assertFalse(c2.state.value.serverSettings.updatesStatusStale)

        // (3) P2-3a & P2-3b: Epochless lifecycle transitions (via WS broadcast OR directly in PUT response)
        //     apply immediately AND preserve exact pre-write replay protection.
        val epochlessAvailOn = epochlessAvailOff.copy(auto = true)
        val epochlessDownloadingOn = epochlessAvailOn.copy(state = "downloading")

        // (3a) PUT returns available+auto=true, then WS delivers downloading+auto=true, then available+auto=false replays:
        val c3 = SpatialAppController(scope = TestScope(dispatcher))
        c3.installLiveTransportsForTest(HubScope("hub-r67-3a", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen3 = c3.currentLifecycleGenForTest()
        val api3 = FakeHubUpdates()
        c3.hubUpdatesOverrideForTest = api3
        var statusCalls3 = 0
        val reconcileGate3 = CompletableDeferred<HubUpdateStatus>()
        api3.historyResult = { emptyList() }
        api3.statusResult = {
            statusCalls3 += 1
            if (statusCalls3 <= 2) epochlessAvailOff else reconcileGate3.await()
        }
        api3.settingsResult = { _ -> epochlessAvailOn }
        c3.refreshServerUpdates(expectedHubGen = gen3)
        advanceUntilIdle()
        c3.setServerAutoUpdate(true, expectedHubGen = gen3)
        advanceUntilIdle()
        // Legitimate epochless lifecycle transition applies immediately without extra GET:
        c3.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessDownloadingOn), expectedHubGen = gen3)
        advanceUntilIdle()
        assertEquals("downloading", c3.state.value.serverSettings.updateStatus?.state)
        assertEquals(true, c3.state.value.serverSettings.updateStatus?.auto)
        assertEquals(2, statusCalls3)
        // Replaying the exact pre-write available+auto=false MUST NOT regress downloading+auto=true; MUST trigger GET #3!
        c3.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessAvailOff), expectedHubGen = gen3)
        runCurrent()
        assertEquals("downloading", c3.state.value.serverSettings.updateStatus?.state)
        assertEquals(true, c3.state.value.serverSettings.updateStatus?.auto)
        assertTrue(c3.state.value.serverSettings.updatesStatusStale)
        assertEquals(3, statusCalls3)
        reconcileGate3.complete(epochlessDownloadingOn)
        advanceUntilIdle()
        assertEquals("downloading", c3.state.value.serverSettings.updateStatus?.state)
        assertEquals(true, c3.state.value.serverSettings.updateStatus?.auto)
        assertFalse(c3.state.value.serverSettings.updatesStatusStale)

        // (3b) PUT response itself advances to downloading+auto=true; replaying pre-write available+auto=false MUST reconcile!
        val c4 = SpatialAppController(scope = TestScope(dispatcher))
        c4.installLiveTransportsForTest(HubScope("hub-r67-3b", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen4 = c4.currentLifecycleGenForTest()
        val api4 = FakeHubUpdates()
        c4.hubUpdatesOverrideForTest = api4
        var statusCalls4 = 0
        val reconcileGate4 = CompletableDeferred<HubUpdateStatus>()
        api4.historyResult = { emptyList() }
        api4.statusResult = {
            statusCalls4 += 1
            if (statusCalls4 <= 2) epochlessAvailOff else reconcileGate4.await()
        }
        api4.settingsResult = { _ -> epochlessDownloadingOn }
        c4.refreshServerUpdates(expectedHubGen = gen4)
        advanceUntilIdle()
        c4.setServerAutoUpdate(true, expectedHubGen = gen4)
        advanceUntilIdle()
        assertEquals("downloading", c4.state.value.serverSettings.updateStatus?.state)
        c4.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessAvailOff), expectedHubGen = gen4)
        runCurrent()
        assertEquals("downloading", c4.state.value.serverSettings.updateStatus?.state)
        assertTrue(c4.state.value.serverSettings.updatesStatusStale)
        assertEquals(3, statusCalls4)
        reconcileGate4.complete(epochlessDownloadingOn)
        advanceUntilIdle()
        assertEquals("downloading", c4.state.value.serverSettings.updateStatus?.state)
        assertFalse(c4.state.value.serverSettings.updatesStatusStale)
    }

    @Test
    fun round68HardeningCoversFirstRefreshUnfamiliarEpochBlockAndBufferedEpochlessAutoReplay() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val epochA = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a-r68")
        val epochB = persona.core.contracts.generated.HubUpgradeEpoch("epoch-b-r68")
        val candId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r68")
        val rel = persona.core.contracts.api.HubRelease(version = "1.35.0", build = 3500L, newer = true)
        val epochlessIdleOff = HubUpdateStatus(
            version = "1.34.0",
            build = 3400L,
            channel = "release",
            canUpdate = true,
            auto = false,
            state = "idle",
            latest = rel,
            upgrade = null,
        )
        val epochlessAvailOff = epochlessIdleOff.copy(state = "available")
        val epochlessDownloadingOn = epochlessIdleOff.copy(state = "downloading", auto = true)
        val epochARev5 = epochlessAvailOff.copy(
            upgrade = HubUpgradeStatus(epoch = epochA, revision = 5, candidateId = candId, risk = null),
        )
        val epochBRev1HardBlock = epochlessAvailOff.copy(
            canUpdate = false,
            upgrade = HubUpgradeStatus(epoch = epochB, revision = 1, candidateId = candId, risk = HubUpgradeRisk.HardBlock),
        )

        // (1) P2-1: First refresh (no established epoch yet) racing with WS epoch B HardBlock ->
        //     initial HTTP returns epoch A rev 5 -> reconciliation GET fails -> replaying A rev 5
        //     MUST keep updatesStatusStale=true and block setServerAutoUpdate (0 PUTs)!
        val c1 = SpatialAppController(scope = TestScope(dispatcher))
        c1.installLiveTransportsForTest(HubScope("hub-r68-1", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen1 = c1.currentLifecycleGenForTest()
        val api1 = FakeHubUpdates()
        c1.hubUpdatesOverrideForTest = api1
        val firstGetGate = CompletableDeferred<HubUpdateStatus>()
        var statusCalls1 = 0
        var puts1 = 0
        api1.historyResult = { emptyList() }
        api1.statusResult = {
            statusCalls1 += 1
            if (statusCalls1 == 1) firstGetGate.await() else throw IllegalStateException("reconcile_failed_r68")
        }
        api1.settingsResult = { auto ->
            puts1 += 1
            epochARev5.copy(auto = auto == true)
        }
        c1.refreshServerUpdates(expectedHubGen = gen1)
        runCurrent()
        assertEquals(1, statusCalls1)
        // WS delivers epoch B rev 1 HardBlock while no epoch was established yet:
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBRev1HardBlock), expectedHubGen = gen1)
        runCurrent()
        // Initial HTTP completes with epoch A rev 5; follow-up reconcile GET (#2) fails:
        firstGetGate.complete(epochARev5)
        advanceUntilIdle()
        assertEquals(2, statusCalls1)
        assertTrue(c1.state.value.serverSettings.updatesStatusStale)
        // Replay epoch A rev 5 and invoke setServerAutoUpdate(true) -> MUST stay stale and dispatch 0 PUTs!
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev5), expectedHubGen = gen1)
        advanceUntilIdle()
        assertTrue("Replaying A rev 5 after first-refresh epoch conflict + failed reconcile must stay stale", c1.state.value.serverSettings.updatesStatusStale)
        c1.setServerAutoUpdate(true, expectedHubGen = gen1)
        advanceUntilIdle()
        assertEquals("Auto-update PUT must stay blocked after first-refresh conflict + A replay", 0, puts1)

        // (2) P2-2: Buffered epochless broadcast (available/off) arriving during setServerAutoUpdate(true)
        //     from idle/off -> PUT returns downloading/on -> reconcile confirms downloading/on ->
        //     replaying buffered available/off MUST NOT regress state; MUST trigger authoritative GET!
        val c2 = SpatialAppController(scope = TestScope(dispatcher))
        c2.installLiveTransportsForTest(HubScope("hub-r68-2", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen2 = c2.currentLifecycleGenForTest()
        val api2 = FakeHubUpdates()
        c2.hubUpdatesOverrideForTest = api2
        val putGate2 = CompletableDeferred<HubUpdateStatus>()
        val postReplayGetGate2 = CompletableDeferred<HubUpdateStatus>()
        var statusCalls2 = 0
        api2.historyResult = { emptyList() }
        api2.statusResult = {
            statusCalls2 += 1
            when (statusCalls2) {
                1, 2 -> epochlessIdleOff
                3 -> epochlessDownloadingOn
                else -> postReplayGetGate2.await()
            }
        }
        api2.settingsResult = { _ -> putGate2.await() }
        c2.refreshServerUpdates(expectedHubGen = gen2)
        advanceUntilIdle()
        assertEquals("idle", c2.state.value.serverSettings.updateStatus?.state)
        c2.setServerAutoUpdate(true, expectedHubGen = gen2)
        runCurrent()
        // Deliver intermediate epochless broadcast available/off while PUT is suspended:
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessAvailOff), expectedHubGen = gen2)
        runCurrent()
        // Complete PUT with downloading/on; reconciliation GET (#3) confirms downloading/on:
        putGate2.complete(epochlessDownloadingOn)
        advanceUntilIdle()
        assertEquals(3, statusCalls2)
        assertEquals("downloading", c2.state.value.serverSettings.updateStatus?.state)
        assertEquals(true, c2.state.value.serverSettings.updateStatus?.auto)
        // Replay buffered available/off -> MUST NOT regress; MUST trigger authoritative GET (#4)!
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessAvailOff), expectedHubGen = gen2)
        runCurrent()
        assertEquals("downloading", c2.state.value.serverSettings.updateStatus?.state)
        assertEquals(true, c2.state.value.serverSettings.updateStatus?.auto)
        assertTrue(c2.state.value.serverSettings.updatesStatusStale)
        assertEquals(4, statusCalls2)
        postReplayGetGate2.complete(epochlessDownloadingOn)
        advanceUntilIdle()
        assertEquals("downloading", c2.state.value.serverSettings.updateStatus?.state)
        assertFalse(c2.state.value.serverSettings.updatesStatusStale)

        // (2b) Same buffered available/off replay when reconciliation GET after PUT FAILS:
        val c3 = SpatialAppController(scope = TestScope(dispatcher))
        c3.installLiveTransportsForTest(HubScope("hub-r68-3", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen3 = c3.currentLifecycleGenForTest()
        val api3 = FakeHubUpdates()
        c3.hubUpdatesOverrideForTest = api3
        val putGate3 = CompletableDeferred<HubUpdateStatus>()
        val postReplayGetGate3 = CompletableDeferred<HubUpdateStatus>()
        var statusCalls3 = 0
        api3.historyResult = { emptyList() }
        api3.statusResult = {
            statusCalls3 += 1
            when (statusCalls3) {
                1, 2 -> epochlessIdleOff
                3 -> throw IllegalStateException("reconcile_failed_after_put_r68")
                else -> postReplayGetGate3.await()
            }
        }
        api3.settingsResult = { _ -> putGate3.await() }
        c3.refreshServerUpdates(expectedHubGen = gen3)
        advanceUntilIdle()
        c3.setServerAutoUpdate(true, expectedHubGen = gen3)
        runCurrent()
        c3.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessAvailOff), expectedHubGen = gen3)
        runCurrent()
        putGate3.complete(epochlessDownloadingOn)
        advanceUntilIdle()
        assertEquals(3, statusCalls3)
        assertTrue(c3.state.value.serverSettings.updatesStatusStale)
        // Replaying buffered available/off after failed reconcile MUST keep stale and trigger GET (#4)!
        c3.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessAvailOff), expectedHubGen = gen3)
        runCurrent()
        assertTrue(c3.state.value.serverSettings.updatesStatusStale)
        assertEquals(4, statusCalls3)
        postReplayGetGate3.complete(epochlessDownloadingOn)
        advanceUntilIdle()
        assertEquals("downloading", c3.state.value.serverSettings.updateStatus?.state)
        assertFalse(c3.state.value.serverSettings.updatesStatusStale)
    }

    @Test
    fun round69HardeningCoversFirstRefreshMultiPushBurstAndLateReconcileEpochlessReplay() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val epochA = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a-r69")
        val epochB = persona.core.contracts.generated.HubUpgradeEpoch("epoch-b-r69")
        val candId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r69")
        val rel = persona.core.contracts.api.HubRelease(version = "1.36.0", build = 3600L, newer = true)
        val epochlessIdleOff = HubUpdateStatus(
            version = "1.35.0",
            build = 3500L,
            channel = "release",
            canUpdate = true,
            auto = false,
            state = "idle",
            latest = rel,
            upgrade = null,
        )
        val epochlessAvailOff = epochlessIdleOff.copy(state = "available")
        val epochlessDownloadingOn = epochlessIdleOff.copy(state = "downloading", auto = true)
        val epochARev5 = epochlessAvailOff.copy(
            upgrade = HubUpgradeStatus(epoch = epochA, revision = 5, candidateId = candId, risk = null),
        )
        val epochBRev1HardBlock = epochlessAvailOff.copy(
            canUpdate = false,
            upgrade = HubUpgradeStatus(epoch = epochB, revision = 1, candidateId = candId, risk = HubUpgradeRisk.HardBlock),
        )

        // (1) P2-1: First refresh with multi-push burst (B rev 1 HardBlock followed by A rev 5 eligible) ->
        //     GET #1 returns A rev 5 -> reconciliation GET #2 fails -> replaying A rev 5 MUST keep stale (0 PUTs)!
        val c1 = SpatialAppController(scope = TestScope(dispatcher))
        c1.installLiveTransportsForTest(HubScope("hub-r69-1", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen1 = c1.currentLifecycleGenForTest()
        val api1 = FakeHubUpdates()
        c1.hubUpdatesOverrideForTest = api1
        val getGate1 = CompletableDeferred<HubUpdateStatus>()
        var statusCalls1 = 0
        var puts1 = 0
        api1.historyResult = { emptyList() }
        api1.statusResult = {
            statusCalls1 += 1
            if (statusCalls1 == 1) getGate1.await() else throw IllegalStateException("reconcile_failed_r69")
        }
        api1.settingsResult = { auto ->
            puts1 += 1
            epochARev5.copy(auto = auto == true)
        }
        c1.refreshServerUpdates(expectedHubGen = gen1)
        runCurrent()
        // Burst: B rev 1 HardBlock, THEN A rev 5 eligible overwrites deferredHubUpdatePush:
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBRev1HardBlock), expectedHubGen = gen1)
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev5), expectedHubGen = gen1)
        runCurrent()
        getGate1.complete(epochARev5)
        advanceUntilIdle()
        assertEquals(2, statusCalls1)
        assertTrue(c1.state.value.serverSettings.updatesStatusStale)
        // Replaying A rev 5 MUST stay blocked (0 PUTs)!
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev5), expectedHubGen = gen1)
        advanceUntilIdle()
        assertTrue("Replaying A rev 5 after first-refresh multi-push burst + failed reconcile must stay stale", c1.state.value.serverSettings.updatesStatusStale)
        c1.setServerAutoUpdate(true, expectedHubGen = gen1)
        advanceUntilIdle()
        assertEquals(0, puts1)

        // (2) P2-2: Epochless broadcast (available/off) arriving DURING a suspended reconciliation GET #2
        //     after an accepted PUT (downloading/on) -> GET #2 fails -> replaying available/off MUST NOT
        //     clear stale or regress state; MUST trigger authoritative GET #3!
        val c2 = SpatialAppController(scope = TestScope(dispatcher))
        c2.installLiveTransportsForTest(HubScope("hub-r69-2", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen2 = c2.currentLifecycleGenForTest()
        val api2 = FakeHubUpdates()
        c2.hubUpdatesOverrideForTest = api2
        val putGate2 = CompletableDeferred<HubUpdateStatus>()
        val recheckGate2 = CompletableDeferred<HubUpdateStatus>()
        val postReplayGate2 = CompletableDeferred<HubUpdateStatus>()
        var statusCalls2 = 0
        var puts2 = 0
        api2.historyResult = { emptyList() }
        api2.statusResult = {
            statusCalls2 += 1
            when (statusCalls2) {
                1, 2 -> epochlessIdleOff
                3 -> recheckGate2.await()
                else -> postReplayGate2.await()
            }
        }
        api2.settingsResult = { _ ->
            puts2 += 1
            putGate2.await()
        }
        c2.refreshServerUpdates(expectedHubGen = gen2)
        advanceUntilIdle()
        c2.setServerAutoUpdate(true, expectedHubGen = gen2)
        runCurrent()
        // Deliver idle/off during PUT so PUT triggers reconciliation GET #3:
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessIdleOff), expectedHubGen = gen2)
        runCurrent()
        putGate2.complete(epochlessDownloadingOn)
        runCurrent()
        assertEquals(3, statusCalls2)
        // Now deliver available/off DURING suspended reconciliation GET #3, then fail GET #3:
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessAvailOff), expectedHubGen = gen2)
        runCurrent()
        recheckGate2.completeExceptionally(IllegalStateException("recheck_get2_failed_r69"))
        advanceUntilIdle()
        assertTrue(c2.state.value.serverSettings.updatesStatusStale)
        // Replay available/off -> MUST keep stale, NOT display available/off, and trigger GET #4!
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessAvailOff), expectedHubGen = gen2)
        runCurrent()
        assertTrue("Replaying available/off observed during failed reconcile must stay stale", c2.state.value.serverSettings.updatesStatusStale)
        assertEquals("Replaying available/off must trigger authoritative GET #4", 4, statusCalls2)
        c2.setServerAutoUpdate(true, expectedHubGen = gen2)
        runCurrent()
        assertEquals("No second PUT while stale", 1, puts2)
        postReplayGate2.complete(epochlessDownloadingOn)
        advanceUntilIdle()
        assertEquals("downloading", c2.state.value.serverSettings.updateStatus?.state)
        assertEquals(true, c2.state.value.serverSettings.updateStatus?.auto)
        assertFalse(c2.state.value.serverSettings.updatesStatusStale)
    }

    @Test
    fun round70HardeningCoversUnresolvedControlledEpochAfterRetireAndDedupedEpochlessAutoReplay() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val epochA = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a-r70")
        val epochB = persona.core.contracts.generated.HubUpgradeEpoch("epoch-b-r70")
        val candId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r70")
        val rel = persona.core.contracts.api.HubRelease(version = "1.37.0", build = 3700L, newer = true)
        val epochlessIdleOff = HubUpdateStatus(
            version = "1.36.0",
            build = 3600L,
            channel = "release",
            canUpdate = true,
            auto = false,
            state = "idle",
            latest = rel,
            upgrade = null,
        )
        val epochlessAvailOff = epochlessIdleOff.copy(state = "available")
        val epochlessDownloadingOn = epochlessIdleOff.copy(state = "downloading", auto = true)
        val epochARev5 = epochlessAvailOff.copy(
            upgrade = HubUpgradeStatus(epoch = epochA, revision = 5, candidateId = candId, risk = null),
        )
        val epochBRev1HardBlock = epochlessAvailOff.copy(
            canUpdate = false,
            upgrade = HubUpgradeStatus(epoch = epochB, revision = 1, candidateId = candId, risk = HubUpgradeRisk.HardBlock),
        )

        // (1) P2-1: Epochless replay MUST NOT bypass an unresolved controlled epoch B after GET #2 retired A!
        val c1 = SpatialAppController(scope = TestScope(dispatcher))
        c1.installLiveTransportsForTest(HubScope("hub-r70-1", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen1 = c1.currentLifecycleGenForTest()
        val api1 = FakeHubUpdates()
        c1.hubUpdatesOverrideForTest = api1
        val get1Gate = CompletableDeferred<HubUpdateStatus>()
        val get2Gate = CompletableDeferred<HubUpdateStatus>()
        val get4Gate = CompletableDeferred<HubUpdateStatus>()
        var statusCalls1 = 0
        var puts1 = 0
        api1.historyResult = { emptyList() }
        api1.statusResult = {
            statusCalls1 += 1
            when (statusCalls1) {
                1 -> get1Gate.await()
                2 -> get2Gate.await()
                3 -> throw IllegalStateException("get3_failed_r70")
                else -> get4Gate.await()
            }
        }
        api1.settingsResult = { auto ->
            puts1 += 1
            epochlessAvailOff.copy(auto = auto == true)
        }
        c1.refreshServerUpdates(expectedHubGen = gen1)
        runCurrent()
        // Epochless push during GET #1, then GET #1 completes with A rev 5 -> triggers GET #2:
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessAvailOff), expectedHubGen = gen1)
        get1Gate.complete(epochARev5)
        runCurrent()
        assertEquals(2, statusCalls1)
        // During GET #2, deliver B rev 1 HardBlock followed by epochless eligible push:
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBRev1HardBlock), expectedHubGen = gen1)
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessAvailOff), expectedHubGen = gen1)
        // Complete GET #2 with epochless eligible (retires A; leaves B unresolved!) -> triggers GET #3 which fails:
        get2Gate.complete(epochlessAvailOff)
        advanceUntilIdle()
        assertEquals(3, statusCalls1)
        assertTrue(c1.state.value.serverSettings.updatesStatusStale)
        // Replaying epochless eligible MUST stay stale, trigger authoritative GET #4, and allow 0 PUTs!
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessAvailOff), expectedHubGen = gen1)
        runCurrent()
        assertTrue("Epochless replay must NOT bypass unresolved controlled epoch B", c1.state.value.serverSettings.updatesStatusStale)
        assertEquals("Epochless replay with unresolved B must trigger authoritative GET #4", 4, statusCalls1)
        c1.setServerAutoUpdate(true, expectedHubGen = gen1)
        runCurrent()
        assertEquals(0, puts1)
        get4Gate.complete(epochBRev1HardBlock)
        advanceUntilIdle()
        assertTrue(c1.state.value.serverSettings.updatesHardBlocked)

        // (2) P2-2: Equivalent-push deduplication during suspended GET #3 MUST NOT drop epochless replay evidence!
        val c2 = SpatialAppController(scope = TestScope(dispatcher))
        c2.installLiveTransportsForTest(HubScope("hub-r70-2", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen2 = c2.currentLifecycleGenForTest()
        val api2 = FakeHubUpdates()
        c2.hubUpdatesOverrideForTest = api2
        val putGate2 = CompletableDeferred<HubUpdateStatus>()
        val get2Gate2 = CompletableDeferred<HubUpdateStatus>()
        val get3Gate2 = CompletableDeferred<HubUpdateStatus>()
        val get4Gate2 = CompletableDeferred<HubUpdateStatus>()
        var statusCalls2 = 0
        api2.historyResult = { emptyList() }
        api2.statusResult = {
            statusCalls2 += 1
            when (statusCalls2) {
                1, 2 -> epochlessIdleOff
                3 -> get2Gate2.await()
                4 -> get3Gate2.await()
                else -> get4Gate2.await()
            }
        }
        api2.settingsResult = { _ -> putGate2.await() }
        c2.refreshServerUpdates(expectedHubGen = gen2)
        advanceUntilIdle()
        c2.setServerAutoUpdate(true, expectedHubGen = gen2)
        runCurrent()
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessIdleOff), expectedHubGen = gen2)
        putGate2.complete(epochlessDownloadingOn)
        runCurrent()
        assertEquals(3, statusCalls2)
        // Deliver idle/off during GET #3, then complete GET #3 with available/off -> triggers GET #4:
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessIdleOff), expectedHubGen = gen2)
        get2Gate2.complete(epochlessAvailOff)
        runCurrent()
        assertEquals(4, statusCalls2)
        // Deliver available/off while GET #4 is suspended (hits equivalent-push dedup branch!), then fail GET #4:
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessAvailOff), expectedHubGen = gen2)
        runCurrent()
        get3Gate2.completeExceptionally(IllegalStateException("get3_failed_r70"))
        advanceUntilIdle()
        assertTrue(c2.state.value.serverSettings.updatesStatusStale)
        // Replay available/off -> MUST stay stale and trigger authoritative GET #5!
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessAvailOff), expectedHubGen = gen2)
        runCurrent()
        assertTrue("Deduped epochless available/off replay must keep stale", c2.state.value.serverSettings.updatesStatusStale)
        assertEquals("Deduped epochless available/off replay must trigger GET #5", 5, statusCalls2)
        get4Gate2.complete(epochlessDownloadingOn)
        advanceUntilIdle()
        assertEquals("downloading", c2.state.value.serverSettings.updateStatus?.state)
        assertEquals(true, c2.state.value.serverSettings.updateStatus?.auto)
        assertFalse(c2.state.value.serverSettings.updatesStatusStale)
    }

    @Test
    fun round71HardeningCoversUnconfirmedEpochCPromotionAndAuthoritativeOppositeAutoOverrideReplay() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val epochA = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a-r71")
        val epochB = persona.core.contracts.generated.HubUpgradeEpoch("epoch-b-r71")
        val epochC = persona.core.contracts.generated.HubUpgradeEpoch("epoch-c-r71")
        val candId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r71")
        val rel = persona.core.contracts.api.HubRelease(version = "1.38.0", build = 3800L, newer = true)
        val epochlessIdleOff = HubUpdateStatus(
            version = "1.37.0",
            build = 3700L,
            channel = "release",
            canUpdate = true,
            auto = false,
            state = "idle",
            latest = rel,
            upgrade = null,
        )
        val epochlessAvailOff = epochlessIdleOff.copy(state = "available")
        val epochlessAvailOn = epochlessAvailOff.copy(auto = true)
        val epochARev5Off = epochlessAvailOff.copy(
            upgrade = HubUpgradeStatus(epoch = epochA, revision = 5, candidateId = candId, risk = null),
        )
        val epochARev5On = epochARev5Off.copy(auto = true)
        val epochBRev1HardBlock = epochlessAvailOff.copy(
            canUpdate = false,
            upgrade = HubUpgradeStatus(epoch = epochB, revision = 1, candidateId = candId, risk = HubUpgradeRisk.HardBlock),
        )
        val epochCRev1Eligible = epochlessAvailOff.copy(
            upgrade = HubUpgradeStatus(epoch = epochC, revision = 1, candidateId = candId, risk = null),
        )

        // (1) P2-1: Unconfirmed broadcast epoch C arriving during GET #3 while B remains unresolved MUST NOT
        //     promote itself to observedControlledEpoch; after GET #3 fails, replaying C MUST keep stale (0 PUTs)!
        val c1 = SpatialAppController(scope = TestScope(dispatcher))
        c1.installLiveTransportsForTest(HubScope("hub-r71-1", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen1 = c1.currentLifecycleGenForTest()
        val api1 = FakeHubUpdates()
        c1.hubUpdatesOverrideForTest = api1
        val get1Gate = CompletableDeferred<HubUpdateStatus>()
        val get2Gate = CompletableDeferred<HubUpdateStatus>()
        val get3Gate = CompletableDeferred<HubUpdateStatus>()
        val get4Gate = CompletableDeferred<HubUpdateStatus>()
        var statusCalls1 = 0
        var puts1 = 0
        api1.historyResult = { emptyList() }
        api1.statusResult = {
            statusCalls1 += 1
            when (statusCalls1) {
                1 -> get1Gate.await()
                2 -> get2Gate.await()
                3 -> get3Gate.await()
                else -> get4Gate.await()
            }
        }
        api1.settingsResult = { auto ->
            puts1 += 1
            epochCRev1Eligible.copy(auto = auto == true)
        }
        c1.refreshServerUpdates(expectedHubGen = gen1)
        runCurrent()
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessAvailOff), expectedHubGen = gen1)
        get1Gate.complete(epochARev5Off)
        runCurrent()
        assertEquals(2, statusCalls1)
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBRev1HardBlock), expectedHubGen = gen1)
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessAvailOff), expectedHubGen = gen1)
        get2Gate.complete(epochlessAvailOff)
        runCurrent()
        assertEquals(3, statusCalls1)
        // Deliver eligible epoch C rev 1 during GET #3, then fail GET #3:
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochCRev1Eligible), expectedHubGen = gen1)
        get3Gate.completeExceptionally(IllegalStateException("get3_failed_r71"))
        advanceUntilIdle()
        assertTrue(c1.state.value.serverSettings.updatesStatusStale)
        // Replay C rev 1 -> MUST stay stale, trigger GET #4, and allow 0 PUTs!
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochCRev1Eligible), expectedHubGen = gen1)
        runCurrent()
        assertTrue("Replaying unconfirmed C rev 1 while B is unresolved must keep stale", c1.state.value.serverSettings.updatesStatusStale)
        assertEquals("Replaying C rev 1 must trigger authoritative GET #4", 4, statusCalls1)
        c1.setServerAutoUpdate(true, expectedHubGen = gen1)
        runCurrent()
        assertEquals(0, puts1)
        get4Gate.complete(epochBRev1HardBlock)
        advanceUntilIdle()
        assertTrue(c1.state.value.serverSettings.updatesHardBlocked)

        // (2a) P2-2 (epochless): Authoritative opposite-auto override (available/false) after PUT (available/true)
        //      MUST guard against replaying buffered available/true!
        val c2 = SpatialAppController(scope = TestScope(dispatcher))
        c2.installLiveTransportsForTest(HubScope("hub-r71-2a", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen2 = c2.currentLifecycleGenForTest()
        val api2 = FakeHubUpdates()
        c2.hubUpdatesOverrideForTest = api2
        val putGate2 = CompletableDeferred<HubUpdateStatus>()
        val get3Gate2 = CompletableDeferred<HubUpdateStatus>()
        var statusCalls2 = 0
        api2.historyResult = { emptyList() }
        api2.statusResult = {
            statusCalls2 += 1
            when (statusCalls2) {
                1, 2 -> epochlessIdleOff
                3 -> epochlessAvailOff
                else -> get3Gate2.await()
            }
        }
        api2.settingsResult = { _ -> putGate2.await() }
        c2.refreshServerUpdates(expectedHubGen = gen2)
        advanceUntilIdle()
        c2.setServerAutoUpdate(true, expectedHubGen = gen2)
        runCurrent()
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessAvailOn), expectedHubGen = gen2)
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessAvailOff), expectedHubGen = gen2)
        putGate2.complete(epochlessAvailOn)
        advanceUntilIdle()
        assertEquals(3, statusCalls2)
        assertEquals(false, c2.state.value.serverSettings.updateStatus?.auto)
        // Replay buffered available/true -> MUST NOT flip toggle to true; MUST trigger GET #4!
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessAvailOn), expectedHubGen = gen2)
        runCurrent()
        assertEquals(false, c2.state.value.serverSettings.updateStatus?.auto)
        assertTrue(c2.state.value.serverSettings.updatesStatusStale)
        assertEquals(4, statusCalls2)
        get3Gate2.complete(epochlessAvailOff)
        advanceUntilIdle()
        assertEquals(false, c2.state.value.serverSettings.updateStatus?.auto)
        assertFalse(c2.state.value.serverSettings.updatesStatusStale)

        // (2b) P2-2 (controlled epoch A rev 5): Authoritative opposite-auto override (A rev 5, auto=false)
        //      after PUT (A rev 5, auto=true) MUST guard against replaying A rev 5, auto=true!
        val c3 = SpatialAppController(scope = TestScope(dispatcher))
        c3.installLiveTransportsForTest(HubScope("hub-r71-2b", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen3 = c3.currentLifecycleGenForTest()
        val api3 = FakeHubUpdates()
        c3.hubUpdatesOverrideForTest = api3
        val putGate3 = CompletableDeferred<HubUpdateStatus>()
        val get3Gate3 = CompletableDeferred<HubUpdateStatus>()
        var statusCalls3 = 0
        api3.historyResult = { emptyList() }
        api3.statusResult = {
            statusCalls3 += 1
            when (statusCalls3) {
                1, 2, 3 -> epochARev5Off
                else -> get3Gate3.await()
            }
        }
        api3.settingsResult = { _ -> putGate3.await() }
        c3.refreshServerUpdates(expectedHubGen = gen3)
        advanceUntilIdle()
        c3.setServerAutoUpdate(true, expectedHubGen = gen3)
        runCurrent()
        c3.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev5On), expectedHubGen = gen3)
        c3.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev5Off), expectedHubGen = gen3)
        putGate3.complete(epochARev5On)
        advanceUntilIdle()
        assertEquals(3, statusCalls3)
        assertEquals(false, c3.state.value.serverSettings.updateStatus?.auto)
        c3.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev5On), expectedHubGen = gen3)
        runCurrent()
        assertEquals(false, c3.state.value.serverSettings.updateStatus?.auto)
        assertTrue(c3.state.value.serverSettings.updatesStatusStale)
        assertEquals(4, statusCalls3)
        get3Gate3.complete(epochARev5Off)
        advanceUntilIdle()
        assertEquals(false, c3.state.value.serverSettings.updateStatus?.auto)
        assertFalse(c3.state.value.serverSettings.updatesStatusStale)
    }

    @Test
    fun round72HardeningPreservesEpochlessAutoWriteAcrossLifecycleTransitionForAuthoritativeOverrideReanchoring() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val rel = persona.core.contracts.api.HubRelease(version = "1.39.0", build = 3900L, newer = true)
        val availOff = HubUpdateStatus(
            version = "1.38.0",
            build = 3800L,
            channel = "release",
            canUpdate = true,
            auto = false,
            state = "available",
            latest = rel,
            upgrade = null,
        )
        val availOn = availOff.copy(auto = true)
        val downloadingOn = availOn.copy(state = "downloading")
        val stagingOn = availOn.copy(state = "staging")

        val controller = SpatialAppController(scope = TestScope(dispatcher))
        controller.installLiveTransportsForTest(HubScope("hub-r72", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen = controller.currentLifecycleGenForTest()
        val api = FakeHubUpdates()
        controller.hubUpdatesOverrideForTest = api
        val get3Gate = CompletableDeferred<HubUpdateStatus>()
        val get4Gate = CompletableDeferred<HubUpdateStatus>()
        var statusCalls = 0
        api.historyResult = { emptyList() }
        api.statusResult = {
            statusCalls += 1
            when (statusCalls) {
                1, 2, 3 -> availOff
                4 -> get3Gate.await()
                else -> get4Gate.await()
            }
        }
        api.settingsResult = { _ -> availOn }

        // 1. GET #1 returns available/false:
        controller.refreshServerUpdates(expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(false, controller.state.value.serverSettings.updateStatus?.auto)
        // 2. PUT succeeds with available/true (after preflight GET #2):
        controller.setServerAutoUpdate(true, expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(true, controller.state.value.serverSettings.updateStatus?.auto)
        // 3. Multiple legitimate same-auto WS lifecycle transitions (downloading/true -> staging/true):
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(downloadingOn), expectedHubGen = gen)
        advanceUntilIdle()
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(stagingOn), expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals("staging", controller.state.value.serverSettings.updateStatus?.state)
        assertEquals(true, controller.state.value.serverSettings.updateStatus?.auto)
        assertEquals(2, statusCalls)
        // 4-5. Replayed available/false triggers GET #3, which authoritatively confirms available/false:
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(availOff), expectedHubGen = gen)
        advanceUntilIdle()
        assertEquals(3, statusCalls)
        assertEquals(false, controller.state.value.serverSettings.updateStatus?.auto)
        assertFalse(controller.state.value.serverSettings.updatesStatusStale)
        // 6a. Replaying earlier intermediate downloading/true MUST keep auto=false, mark stale, and trigger GET #4!
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(downloadingOn), expectedHubGen = gen)
        runCurrent()
        assertEquals("Replaying earlier intermediate downloading/true after authoritative override must keep auto=false", false, controller.state.value.serverSettings.updateStatus?.auto)
        assertTrue(controller.state.value.serverSettings.updatesStatusStale)
        assertEquals("Replaying earlier intermediate downloading/true must trigger GET #4", 4, statusCalls)
        get3Gate.complete(availOff)
        advanceUntilIdle()
        assertEquals(false, controller.state.value.serverSettings.updateStatus?.auto)
        assertFalse(controller.state.value.serverSettings.updatesStatusStale)
        // 6b. Replaying superseded PUT status available/true MUST also keep auto=false, mark stale, and trigger GET #5!
        controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(availOn), expectedHubGen = gen)
        runCurrent()
        assertEquals("Replaying superseded PUT available/true after authoritative override must keep auto=false", false, controller.state.value.serverSettings.updateStatus?.auto)
        assertTrue(controller.state.value.serverSettings.updatesStatusStale)
        assertEquals("Replaying superseded PUT available/true must trigger GET #5", 5, statusCalls)
        get4Gate.complete(availOff)
        advanceUntilIdle()
        assertEquals(false, controller.state.value.serverSettings.updateStatus?.auto)
        assertFalse(controller.state.value.serverSettings.updatesStatusStale)
    }

    @Test
    fun round74HardeningCoversBufferedSameAutoOppositeLifecycleAndRepeatedOverridesInEpochlessReplay() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val rel = persona.core.contracts.api.HubRelease(version = "1.40.0", build = 4000L, newer = true)
        val availOff = HubUpdateStatus(
            version = "1.39.0",
            build = 3900L,
            channel = "release",
            canUpdate = true,
            auto = false,
            state = "available",
            latest = rel,
            upgrade = null,
        )
        val availOn = availOff.copy(auto = true)
        val downloadingOn = availOn.copy(state = "downloading")
        val stagingOn = availOn.copy(state = "staging")
        val stagingOff = stagingOn.copy(auto = false)

        // (A) Buffered lifecycle transition (downloading/true) during PUT -> PUT returns available/true ->
        //     reconcile GET returns staging/true -> WS available/false -> GET confirms available/false ->
        //     replay downloading/true MUST stay auto=false, mark stale, and trigger suspended GET #4!
        val cA = SpatialAppController(scope = TestScope(dispatcher))
        cA.installLiveTransportsForTest(HubScope("hub-r74-a", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val genA = cA.currentLifecycleGenForTest()
        val apiA = FakeHubUpdates()
        cA.hubUpdatesOverrideForTest = apiA
        val putGateA = CompletableDeferred<HubUpdateStatus>()
        val get4GateA = CompletableDeferred<HubUpdateStatus>()
        var getsA = 0
        apiA.historyResult = { emptyList() }
        apiA.statusResult = {
            getsA += 1
            when (getsA) {
                1, 2 -> availOff
                3 -> stagingOn
                4 -> availOff
                else -> get4GateA.await()
            }
        }
        apiA.settingsResult = { _ -> putGateA.await() }
        cA.refreshServerUpdates(expectedHubGen = genA)
        advanceUntilIdle()
        cA.setServerAutoUpdate(true, expectedHubGen = genA)
        runCurrent()
        cA.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(downloadingOn), expectedHubGen = genA)
        putGateA.complete(availOn)
        advanceUntilIdle()
        assertEquals(3, getsA)
        assertEquals("staging", cA.state.value.serverSettings.updateStatus?.state)
        cA.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(availOff), expectedHubGen = genA)
        advanceUntilIdle()
        assertEquals(4, getsA)
        assertEquals(false, cA.state.value.serverSettings.updateStatus?.auto)
        // Replay buffered downloading/true -> MUST trigger suspended GET #5!
        cA.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(downloadingOn), expectedHubGen = genA)
        runCurrent()
        assertEquals(false, cA.state.value.serverSettings.updateStatus?.auto)
        assertTrue(cA.state.value.serverSettings.updatesStatusStale)
        assertEquals(5, getsA)
        get4GateA.complete(availOff)
        advanceUntilIdle()
        assertEquals(false, cA.state.value.serverSettings.updateStatus?.auto)
        assertFalse(cA.state.value.serverSettings.updatesStatusStale)

        // (B) Opposite-auto lifecycle push (staging/false after staging/true) MUST trigger authoritative GET #3
        //     and retain replay protection for earlier downloading/true (triggering suspended GET #4)!
        val cB = SpatialAppController(scope = TestScope(dispatcher))
        cB.installLiveTransportsForTest(HubScope("hub-r74-b", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val genB = cB.currentLifecycleGenForTest()
        val apiB = FakeHubUpdates()
        cB.hubUpdatesOverrideForTest = apiB
        val get3GateB = CompletableDeferred<HubUpdateStatus>()
        var getsB = 0
        apiB.historyResult = { emptyList() }
        apiB.statusResult = {
            getsB += 1
            when (getsB) {
                1, 2 -> availOff
                3 -> stagingOff
                else -> get3GateB.await()
            }
        }
        apiB.settingsResult = { _ -> availOn }
        cB.refreshServerUpdates(expectedHubGen = genB)
        advanceUntilIdle()
        cB.setServerAutoUpdate(true, expectedHubGen = genB)
        advanceUntilIdle()
        cB.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(downloadingOn), expectedHubGen = genB)
        cB.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(stagingOn), expectedHubGen = genB)
        advanceUntilIdle()
        assertEquals(2, getsB)
        // Opposite-auto lifecycle push staging/false triggers authoritative GET #3 -> confirms staging/false:
        cB.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(stagingOff), expectedHubGen = genB)
        advanceUntilIdle()
        assertEquals(3, getsB)
        assertEquals(false, cB.state.value.serverSettings.updateStatus?.auto)
        // Replay earlier downloading/true -> MUST NOT flip auto back on; MUST trigger suspended GET #4!
        cB.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(downloadingOn), expectedHubGen = genB)
        runCurrent()
        assertEquals(false, cB.state.value.serverSettings.updateStatus?.auto)
        assertTrue(cB.state.value.serverSettings.updatesStatusStale)
        assertEquals(4, getsB)
        get3GateB.complete(stagingOff)
        advanceUntilIdle()
        assertEquals(false, cB.state.value.serverSettings.updateStatus?.auto)
        assertFalse(cB.state.value.serverSettings.updatesStatusStale)

        // (C) Repeated authoritative overrides (available/false -> available/true -> available/false) MUST preserve
        //     earlier lifecycle snapshot downloading/true in monotonic history (triggering suspended GET #6)!
        val cC = SpatialAppController(scope = TestScope(dispatcher))
        cC.installLiveTransportsForTest(HubScope("hub-r74-c", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val genC = cC.currentLifecycleGenForTest()
        val apiC = FakeHubUpdates()
        cC.hubUpdatesOverrideForTest = apiC
        val get5GateC = CompletableDeferred<HubUpdateStatus>()
        var getsC = 0
        apiC.historyResult = { emptyList() }
        apiC.statusResult = {
            getsC += 1
            when (getsC) {
                1, 2, 3 -> availOff
                4 -> availOn
                5 -> availOff
                else -> get5GateC.await()
            }
        }
        apiC.settingsResult = { _ -> availOn }
        cC.refreshServerUpdates(expectedHubGen = genC)
        advanceUntilIdle()
        cC.setServerAutoUpdate(true, expectedHubGen = genC)
        advanceUntilIdle()
        cC.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(downloadingOn), expectedHubGen = genC)
        cC.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(stagingOn), expectedHubGen = genC)
        advanceUntilIdle()
        // Override 1: available/false (GET #3)
        cC.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(availOff), expectedHubGen = genC)
        advanceUntilIdle()
        // Override 2: available/true (GET #4)
        cC.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(availOn), expectedHubGen = genC)
        advanceUntilIdle()
        // Override 3: available/false (GET #5)
        cC.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(availOff), expectedHubGen = genC)
        advanceUntilIdle()
        assertEquals(5, getsC)
        assertEquals(false, cC.state.value.serverSettings.updateStatus?.auto)
        // Replay earlier downloading/true after 3 overrides -> MUST trigger suspended GET #6!
        cC.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(downloadingOn), expectedHubGen = genC)
        runCurrent()
        assertEquals(false, cC.state.value.serverSettings.updateStatus?.auto)
        assertTrue(cC.state.value.serverSettings.updatesStatusStale)
        assertEquals(6, getsC)
        get5GateC.complete(availOff)
        advanceUntilIdle()
        assertEquals(false, cC.state.value.serverSettings.updateStatus?.auto)
        assertFalse(cC.state.value.serverSettings.updatesStatusStale)
    }

    @Test
    fun round75HardeningCoversSupersededHttpFailedRefreshAndCancelledCheckEpochlessObservations() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val rel = persona.core.contracts.api.HubRelease(version = "1.40.0", build = 4000L, newer = true)
        val availOff = HubUpdateStatus(
            version = "1.39.0",
            build = 3900L,
            channel = "release",
            canUpdate = true,
            auto = false,
            state = "available",
            latest = rel,
            upgrade = null,
        )
        val availOn = availOff.copy(auto = true)
        val downloadingOn = availOn.copy(state = "downloading")
        val stagingOn = availOn.copy(state = "staging")

        // (1) Superseded HTTP response: GET #1 availOff -> PUT availOn -> suspend GET #2 -> WS stagingOn ->
        //     GET #2 returns downloadingOn -> reconciliation GET #3 returns stagingOn -> GET #4 returns availOff ->
        //     replay downloadingOn MUST keep auto=false, mark stale, and trigger suspended GET #5!
        val c1 = SpatialAppController(scope = TestScope(dispatcher))
        c1.installLiveTransportsForTest(HubScope("hub-r75-1", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen1 = c1.currentLifecycleGenForTest()
        val api1 = FakeHubUpdates()
        c1.hubUpdatesOverrideForTest = api1
        val get2Gate1 = CompletableDeferred<HubUpdateStatus>()
        val get5Gate1 = CompletableDeferred<HubUpdateStatus>()
        var gets1 = 0
        api1.historyResult = { emptyList() }
        api1.settingsResult = { _ -> availOn }
        api1.statusResult = {
            gets1 += 1
            when (gets1) {
                1, 2 -> availOff
                3 -> get2Gate1.await()
                4 -> stagingOn
                5 -> availOff
                else -> get5Gate1.await()
            }
        }
        c1.refreshServerUpdates(expectedHubGen = gen1)
        advanceUntilIdle()
        c1.setServerAutoUpdate(true, expectedHubGen = gen1)
        advanceUntilIdle()
        c1.refreshServerUpdates(expectedHubGen = gen1)
        runCurrent()
        assertEquals(3, gets1)
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(stagingOn), expectedHubGen = gen1)
        get2Gate1.complete(downloadingOn)
        advanceUntilIdle()
        assertEquals(4, gets1)
        assertEquals("staging", c1.state.value.serverSettings.updateStatus?.state)
        c1.refreshServerUpdates(expectedHubGen = gen1)
        advanceUntilIdle()
        assertEquals(5, gets1)
        assertEquals(false, c1.state.value.serverSettings.updateStatus?.auto)
        // Replay earlier superseded HTTP snapshot downloadingOn -> MUST trigger suspended GET #6!
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(downloadingOn), expectedHubGen = gen1)
        runCurrent()
        assertEquals(false, c1.state.value.serverSettings.updateStatus?.auto)
        assertTrue(c1.state.value.serverSettings.updatesStatusStale)
        assertEquals(6, gets1)
        get5Gate1.complete(availOff)
        advanceUntilIdle()
        assertEquals(false, c1.state.value.serverSettings.updateStatus?.auto)
        assertFalse(c1.state.value.serverSettings.updatesStatusStale)

        // (2) Failed refresh: GET #1 availOff -> preflight #2 + PUT availOn -> suspend GET #3 -> WS downloadingOn ->
        //     GET #3 fails with IOException -> recovery GET #4 returns availOff ->
        //     replay downloadingOn MUST keep auto=false, mark stale, and trigger suspended GET #5!
        val c2 = SpatialAppController(scope = TestScope(dispatcher))
        c2.installLiveTransportsForTest(HubScope("hub-r75-2", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen2 = c2.currentLifecycleGenForTest()
        val api2 = FakeHubUpdates()
        c2.hubUpdatesOverrideForTest = api2
        val get2Gate2 = CompletableDeferred<HubUpdateStatus>()
        val get4Gate2 = CompletableDeferred<HubUpdateStatus>()
        var gets2 = 0
        api2.historyResult = { emptyList() }
        api2.settingsResult = { _ -> availOn }
        api2.statusResult = {
            gets2 += 1
            when (gets2) {
                1, 2 -> availOff
                3 -> get2Gate2.await()
                4 -> availOff
                else -> get4Gate2.await()
            }
        }
        c2.refreshServerUpdates(expectedHubGen = gen2)
        advanceUntilIdle()
        c2.setServerAutoUpdate(true, expectedHubGen = gen2)
        advanceUntilIdle()
        c2.refreshServerUpdates(expectedHubGen = gen2)
        runCurrent()
        assertEquals(3, gets2)
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(downloadingOn), expectedHubGen = gen2)
        get2Gate2.completeExceptionally(java.io.IOException("transient refresh failure"))
        advanceUntilIdle()
        c2.refreshServerUpdates(expectedHubGen = gen2)
        advanceUntilIdle()
        assertEquals(4, gets2)
        assertEquals(false, c2.state.value.serverSettings.updateStatus?.auto)
        // Replay buffered downloadingOn from failed refresh -> MUST trigger suspended GET #5!
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(downloadingOn), expectedHubGen = gen2)
        runCurrent()
        assertEquals(false, c2.state.value.serverSettings.updateStatus?.auto)
        assertTrue(c2.state.value.serverSettings.updatesStatusStale)
        assertEquals(5, gets2)
        get4Gate2.complete(availOff)
        advanceUntilIdle()
        assertEquals(false, c2.state.value.serverSettings.updateStatus?.auto)
        assertFalse(c2.state.value.serverSettings.updatesStatusStale)

        // (3) Cancelled check: GET #1 availOff -> preflight #2 + PUT availOn -> suspend Check -> WS downloadingOn ->
        //     stopServerUpdateCheck -> GET #3 returns availOff ->
        //     replay downloadingOn MUST keep auto=false, mark stale, and trigger suspended GET #4!
        val c3 = SpatialAppController(scope = TestScope(dispatcher))
        c3.installLiveTransportsForTest(HubScope("hub-r75-3", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen3 = c3.currentLifecycleGenForTest()
        val api3 = FakeHubUpdates()
        c3.hubUpdatesOverrideForTest = api3
        val checkGate3 = CompletableDeferred<HubUpdateStatus>()
        val get3Gate3 = CompletableDeferred<HubUpdateStatus>()
        var gets3 = 0
        api3.historyResult = { emptyList() }
        api3.settingsResult = { _ -> availOn }
        api3.checkResult = { _ -> checkGate3.await() }
        api3.statusResult = {
            gets3 += 1
            when (gets3) {
                1, 2, 3 -> availOff
                else -> get3Gate3.await()
            }
        }
        c3.refreshServerUpdates(expectedHubGen = gen3)
        advanceUntilIdle()
        c3.setServerAutoUpdate(true, expectedHubGen = gen3)
        advanceUntilIdle()
        c3.checkServerUpdates(expectedHubGen = gen3)
        runCurrent()
        c3.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(downloadingOn), expectedHubGen = gen3)
        c3.stopServerUpdateCheck(expectedHubGen = gen3)
        advanceUntilIdle()
        c3.refreshServerUpdates(expectedHubGen = gen3)
        advanceUntilIdle()
        assertEquals(3, gets3)
        assertEquals(false, c3.state.value.serverSettings.updateStatus?.auto)
        // Replay buffered downloadingOn from cancelled check -> MUST trigger suspended GET #4!
        c3.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(downloadingOn), expectedHubGen = gen3)
        runCurrent()
        assertEquals(false, c3.state.value.serverSettings.updateStatus?.auto)
        assertTrue(c3.state.value.serverSettings.updatesStatusStale)
        assertEquals(4, gets3)
        get3Gate3.complete(availOff)
        advanceUntilIdle()
        assertEquals(false, c3.state.value.serverSettings.updateStatus?.auto)
        assertFalse(c3.state.value.serverSettings.updatesStatusStale)
    }

    @Test
    fun round76HardeningRecordsCompletedCheckAndRefreshStatusWhileHistorySuspended() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val rel = persona.core.contracts.api.HubRelease(version = "1.40.0", build = 4000L, newer = true)
        val availOff = HubUpdateStatus(
            version = "1.39.0",
            build = 3900L,
            channel = "release",
            canUpdate = true,
            auto = false,
            state = "available",
            latest = rel,
            upgrade = null,
        )
        val availOn = availOff.copy(auto = true)
        val downloadingOn = availOn.copy(state = "downloading")

        // (1) Completed check while history is suspended, then cancelled via stopServerUpdateCheck:
        val c1 = SpatialAppController(scope = TestScope(dispatcher))
        c1.installLiveTransportsForTest(HubScope("hub-r76-1", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen1 = c1.currentLifecycleGenForTest()
        val api1 = FakeHubUpdates()
        c1.hubUpdatesOverrideForTest = api1
        val historyGate1 = CompletableDeferred<List<HubUpdateRecord>>()
        val get3Gate1 = CompletableDeferred<HubUpdateStatus>()
        var gets1 = 0
        var blockHistory1 = false
        api1.historyResult = {
            if (blockHistory1) historyGate1.await() else emptyList()
        }
        api1.settingsResult = { _ -> availOn }
        api1.checkResult = { _ -> downloadingOn }
        api1.statusResult = {
            gets1 += 1
            when (gets1) {
                1, 2, 3 -> availOff
                else -> get3Gate1.await()
            }
        }
        c1.refreshServerUpdates(expectedHubGen = gen1)
        advanceUntilIdle()
        c1.setServerAutoUpdate(true, expectedHubGen = gen1)
        advanceUntilIdle()
        blockHistory1 = true
        c1.checkServerUpdates(expectedHubGen = gen1)
        runCurrent()
        // checkDeferred returned downloadingOn while historyDeferred is still suspended -> stop check:
        c1.stopServerUpdateCheck(expectedHubGen = gen1)
        advanceUntilIdle()
        blockHistory1 = false
        c1.refreshServerUpdates(expectedHubGen = gen1)
        advanceUntilIdle()
        assertEquals(3, gets1)
        assertEquals(false, c1.state.value.serverSettings.updateStatus?.auto)
        // Replay downloadingOn -> MUST keep auto=false, mark stale, and initiate suspended GET #4!
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(downloadingOn), expectedHubGen = gen1)
        runCurrent()
        assertEquals(false, c1.state.value.serverSettings.updateStatus?.auto)
        assertTrue(c1.state.value.serverSettings.updatesStatusStale)
        assertEquals(4, gets1)
        get3Gate1.complete(availOff)
        advanceUntilIdle()
        assertEquals(false, c1.state.value.serverSettings.updateStatus?.auto)
        assertFalse(c1.state.value.serverSettings.updatesStatusStale)

        // (2) Completed refresh status while history is suspended, followed by failed reconciliation GET:
        val c2 = SpatialAppController(scope = TestScope(dispatcher))
        c2.installLiveTransportsForTest(HubScope("hub-r76-2", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen2 = c2.currentLifecycleGenForTest()
        val api2 = FakeHubUpdates()
        c2.hubUpdatesOverrideForTest = api2
        val stagingOn = availOn.copy(state = "staging")
        val historyGate2 = CompletableDeferred<List<HubUpdateRecord>>()
        val get5Gate2 = CompletableDeferred<HubUpdateStatus>()
        var gets2 = 0
        var blockHistory2 = false
        api2.historyResult = {
            if (blockHistory2) historyGate2.await() else emptyList()
        }
        api2.settingsResult = { _ -> availOn }
        api2.statusResult = {
            gets2 += 1
            when (gets2) {
                1, 2 -> availOff
                3 -> downloadingOn
                4 -> throw java.io.IOException("reconciliation network drop")
                5 -> availOff
                else -> get5Gate2.await()
            }
        }
        c2.refreshServerUpdates(expectedHubGen = gen2)
        advanceUntilIdle()
        c2.setServerAutoUpdate(true, expectedHubGen = gen2)
        advanceUntilIdle()
        blockHistory2 = true
        c2.refreshServerUpdates(expectedHubGen = gen2)
        runCurrent()
        assertEquals(3, gets2)
        // statusDeferred already returned downloadingOn while historyDeferred is suspended; WS stagingOn arrives:
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(stagingOn), expectedHubGen = gen2)
        blockHistory2 = false
        historyGate2.complete(emptyList())
        advanceUntilIdle()
        // Reconciliation GET #4 threw IOException -> recovery GET #5 returns availOff:
        assertEquals(4, gets2)
        c2.refreshServerUpdates(expectedHubGen = gen2)
        advanceUntilIdle()
        assertEquals(5, gets2)
        assertEquals(false, c2.state.value.serverSettings.updateStatus?.auto)
        // Replay downloadingOn -> MUST keep auto=false, mark stale, and initiate suspended GET #6!
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(downloadingOn), expectedHubGen = gen2)
        runCurrent()
        assertEquals(false, c2.state.value.serverSettings.updateStatus?.auto)
        assertTrue(c2.state.value.serverSettings.updatesStatusStale)
        assertEquals(6, gets2)
        get5Gate2.complete(availOff)
        advanceUntilIdle()
        assertEquals(false, c2.state.value.serverSettings.updateStatus?.auto)
        assertFalse(c2.state.value.serverSettings.updatesStatusStale)
    }

    @Test
    fun round77HardeningPreservesControlledHardBlockAndCompatTokenWhenCheckCancelledDuringHistory() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val rel = persona.core.contracts.api.HubRelease(version = "1.41.0", build = 4100L, newer = true)

        // (1a) P2-1 same-epoch: Refresh Epoch A rev 8 eligible -> check returns Epoch A rev 9 HardBlock while
        //      history is suspended -> stopServerUpdateCheck -> recovery GET fails -> delayed rev 8 broadcast ->
        //      MUST keep updatesStatusStale=true and execute 0 api.settings() calls!
        val rev8Eligible = HubUpdateStatus(
            version = "1.40.0",
            build = 4000L,
            channel = "release",
            canUpdate = true,
            auto = false,
            state = "available",
            latest = rel,
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                revision = 8,
            ),
        )
        val rev9HardBlock = rev8Eligible.copy(
            canUpdate = false,
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                revision = 9,
                risk = persona.core.contracts.generated.HubUpgradeRisk.HardBlock,
            ),
        )
        val c1 = SpatialAppController(scope = TestScope(dispatcher))
        c1.installLiveTransportsForTest(HubScope("hub-r77-1a", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen1 = c1.currentLifecycleGenForTest()
        val api1 = FakeHubUpdates()
        c1.hubUpdatesOverrideForTest = api1
        val historyGate1 = CompletableDeferred<List<HubUpdateRecord>>()
        var blockHistory1 = false
        var gets1 = 0
        var settingsCalls1 = 0
        api1.historyResult = { if (blockHistory1) historyGate1.await() else emptyList() }
        api1.statusResult = {
            gets1 += 1
            if (gets1 == 1) rev8Eligible else throw java.io.IOException("recovery refresh failed")
        }
        api1.checkResult = { _ -> rev9HardBlock }
        api1.settingsResult = { _ ->
            settingsCalls1 += 1
            rev8Eligible.copy(auto = true)
        }
        c1.refreshServerUpdates(expectedHubGen = gen1)
        advanceUntilIdle()
        blockHistory1 = true
        c1.checkServerUpdates(expectedHubGen = gen1)
        runCurrent()
        c1.stopServerUpdateCheck(expectedHubGen = gen1)
        advanceUntilIdle()
        blockHistory1 = false
        c1.refreshServerUpdates(expectedHubGen = gen1)
        advanceUntilIdle()
        assertTrue(c1.state.value.serverSettings.updatesStatusStale)
        // Delayed Epoch A rev 8 broadcast MUST be dropped (maxRev["epoch-a"] == 9):
        c1.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(rev8Eligible), expectedHubGen = gen1)
        advanceUntilIdle()
        assertTrue("Delayed rev 8 broadcast after cancelled rev 9 hard-block check must NOT clear stale", c1.state.value.serverSettings.updatesStatusStale)
        c1.setServerAutoUpdate(true, expectedHubGen = gen1)
        advanceUntilIdle()
        assertEquals("Mutation must be refused when stale after cancelled rev 9 hard-block check", 0, settingsCalls1)

        // (1b) P2-1 cross-epoch (both observer-before-stop and stop-before-observer orderings):
        //      Refresh Epoch A rev 8 eligible -> check returns Epoch B rev 1 HardBlock while history is suspended ->
        //      stopServerUpdateCheck -> recovery GET fails -> delayed Epoch A rev 8 broadcast ->
        //      MUST stay stale and execute 0 api.settings() calls in BOTH orderings!
        val epochBHardBlock = rev8Eligible.copy(
            canUpdate = false,
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-b"),
                revision = 1,
                risk = persona.core.contracts.generated.HubUpgradeRisk.HardBlock,
            ),
        )
        suspend fun verifyCrossEpochCancelledHardBlock(hubId: String, stopBeforeObserver: Boolean) {
            val c1b = SpatialAppController(scope = TestScope(dispatcher))
            c1b.installLiveTransportsForTest(HubScope(hubId, "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen1b = c1b.currentLifecycleGenForTest()
            val api1b = FakeHubUpdates()
            c1b.hubUpdatesOverrideForTest = api1b
            val historyGate1b = CompletableDeferred<List<HubUpdateRecord>>()
            var blockHistory1b = false
            var gets1b = 0
            var settingsCalls1b = 0
            api1b.historyResult = { if (blockHistory1b) historyGate1b.await() else emptyList() }
            api1b.statusResult = {
                gets1b += 1
                if (gets1b == 1) rev8Eligible else throw java.io.IOException("recovery refresh failed")
            }
            api1b.checkResult = { _ ->
                if (stopBeforeObserver) {
                    c1b.stopServerUpdateCheck(expectedHubGen = gen1b)
                }
                epochBHardBlock
            }
            api1b.settingsResult = { _ ->
                settingsCalls1b += 1
                rev8Eligible.copy(auto = true)
            }
            c1b.refreshServerUpdates(expectedHubGen = gen1b)
            advanceUntilIdle()
            blockHistory1b = true
            c1b.checkServerUpdates(expectedHubGen = gen1b)
            runCurrent()
            if (!stopBeforeObserver) {
                c1b.stopServerUpdateCheck(expectedHubGen = gen1b)
            }
            advanceUntilIdle()
            blockHistory1b = false
            c1b.refreshServerUpdates(expectedHubGen = gen1b)
            advanceUntilIdle()
            c1b.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(rev8Eligible), expectedHubGen = gen1b)
            advanceUntilIdle()
            assertTrue(
                "Delayed Epoch A broadcast after cancelled Epoch B hard-block check must NOT clear stale (stopBeforeObserver=$stopBeforeObserver)",
                c1b.state.value.serverSettings.updatesStatusStale,
            )
            c1b.setServerAutoUpdate(true, expectedHubGen = gen1b)
            advanceUntilIdle()
            assertEquals("Mutation must be refused after cancelled Epoch B hard-block check (stopBeforeObserver=$stopBeforeObserver)", 0, settingsCalls1b)
        }
        verifyCrossEpochCancelledHardBlock("hub-r77-1b", stopBeforeObserver = false)
        verifyCrossEpochCancelledHardBlock("hub-r80-1b-late", stopBeforeObserver = true)

        // (2) P2-2: Load actionable rev 9 compat-warning candidate without token -> check returns same candidate WITH
        //     confirmation token while history is suspended -> stopServerUpdateCheck -> recovery GET fails ->
        //     matching tokenless broadcast -> tap Install -> MUST keep stale, execute 0 preflights and 0 api.start()!
        val compatWarnTokenless = HubUpdateStatus(
            version = "1.40.0",
            build = 4000L,
            channel = "release",
            canUpdate = true,
            auto = false,
            state = "available",
            latest = rel,
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-c"),
                revision = 9,
                risk = persona.core.contracts.generated.HubUpgradeRisk.ClientCompatWarning,
            ),
            confirmClientCompat = null,
        )
        val compatWarnWithToken = compatWarnTokenless.copy(confirmClientCompat = "compat-tok-r77")
        val c2 = SpatialAppController(scope = TestScope(dispatcher))
        c2.installLiveTransportsForTest(HubScope("hub-r77-2", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen2 = c2.currentLifecycleGenForTest()
        val api2 = FakeHubUpdates()
        c2.hubUpdatesOverrideForTest = api2
        val historyGate2 = CompletableDeferred<List<HubUpdateRecord>>()
        var blockHistory2 = false
        var gets2 = 0
        var preflightCalls2 = 0
        var startCalls2 = 0
        api2.historyResult = { if (blockHistory2) historyGate2.await() else emptyList() }
        api2.statusResult = {
            gets2 += 1
            when (gets2) {
                1 -> compatWarnTokenless
                2 -> throw java.io.IOException("recovery refresh failed")
                else -> {
                    preflightCalls2 += 1
                    compatWarnTokenless
                }
            }
        }
        api2.checkResult = { _ -> compatWarnWithToken }
        api2.startResult = { _, _ ->
            startCalls2 += 1
            compatWarnTokenless
        }
        c2.refreshServerUpdates(expectedHubGen = gen2)
        advanceUntilIdle()
        blockHistory2 = true
        c2.checkServerUpdates(expectedHubGen = gen2)
        runCurrent()
        c2.stopServerUpdateCheck(expectedHubGen = gen2)
        advanceUntilIdle()
        blockHistory2 = false
        c2.refreshServerUpdates(expectedHubGen = gen2)
        advanceUntilIdle()
        assertTrue(c2.state.value.serverSettings.updatesStatusStale)
        // Deliver matching tokenless broadcast -> MUST NOT clear stale (token requirement was recorded immediately on check)!
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(compatWarnTokenless), expectedHubGen = gen2)
        advanceUntilIdle()
        assertTrue("Matching tokenless push after cancelled token-bearing check must keep updatesStatusStale=true", c2.state.value.serverSettings.updatesStatusStale)
        assertEquals("server_update_sync_stale", c2.state.value.serverSettings.updatesError)
        c2.startServerUpdate(now = false, expectedHubGen = gen2)
        advanceUntilIdle()
        assertEquals("Stale Install tap after cancelled token-bearing check must execute 0 preflights", 0, preflightCalls2)
        assertEquals("Stale Install tap after cancelled token-bearing check must execute 0 api.start() calls", 0, startCalls2)
    }

    @Test
    fun round78HardeningPreservesUnfamiliarEpochReplayBlockOnCancelledCheck() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val rel = persona.core.contracts.api.HubRelease(version = "1.42.0", build = 4200L, newer = true)
        val epochlessEligible = HubUpdateStatus(
            version = "1.41.0",
            build = 4100L,
            channel = "release",
            canUpdate = true,
            auto = false,
            state = "available",
            latest = rel,
            upgrade = null,
        )
        val epochCEligible = epochlessEligible.copy(
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-c"),
                revision = 1,
            ),
        )
        val epochAEligible = epochlessEligible.copy(
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                revision = 8,
            ),
        )
        val epochBHardBlock = epochlessEligible.copy(
            canUpdate = false,
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-b"),
                revision = 1,
                risk = persona.core.contracts.generated.HubUpgradeRisk.HardBlock,
            ),
        )

        suspend fun verifyCancelledCheckPreservesUnfamiliarBlock(
            hubId: String,
            baseline: HubUpdateStatus,
            stopBeforeObserver: Boolean,
        ) {
            val controller = SpatialAppController(scope = TestScope(dispatcher))
            controller.installLiveTransportsForTest(HubScope(hubId, "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = controller.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            controller.hubUpdatesOverrideForTest = api
            val checkGate = CompletableDeferred<HubUpdateStatus>()
            val historyGate = CompletableDeferred<List<HubUpdateRecord>>()
            var blockHistory = false
            var gets = 0
            var settingsCalls = 0
            api.historyResult = { if (blockHistory) historyGate.await() else emptyList() }
            api.statusResult = {
                gets += 1
                if (gets == 1) baseline else throw java.io.IOException("recovery GET failed")
            }
            api.checkResult = { _ ->
                val result = checkGate.await()
                if (stopBeforeObserver) {
                    // Simulate stopServerUpdateCheck() acquiring hubStorageLock BEFORE the late check response observes it:
                    controller.stopServerUpdateCheck(expectedHubGen = gen)
                }
                result
            }
            api.settingsResult = { _ ->
                settingsCalls += 1
                epochAEligible.copy(auto = true)
            }

            controller.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            blockHistory = true
            controller.checkServerUpdates(expectedHubGen = gen)
            runCurrent()
            // Unfamiliar Epoch B HardBlock arrives while both Check and History are suspended:
            controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBHardBlock), expectedHubGen = gen)
            // Check returns eligible Epoch A rev 8 while History remains suspended:
            checkGate.complete(epochAEligible)
            runCurrent()
            if (!stopBeforeObserver) {
                // Cancel check before History finishes -> must establish source-epoch replay block for Epoch A!
                controller.stopServerUpdateCheck(expectedHubGen = gen)
            }
            advanceUntilIdle()
            blockHistory = false
            controller.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            assertTrue(controller.state.value.serverSettings.updatesStatusStale)
            // Replay eligible Epoch A rev 8 -> MUST NOT clear stale; auto-update mutation MUST execute 0 calls!
            controller.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochAEligible), expectedHubGen = gen)
            advanceUntilIdle()
            assertTrue(
                "Delayed Epoch A replay after cancelled check with buffered Epoch B must keep updatesStatusStale=true (stopBeforeObserver=$stopBeforeObserver)",
                controller.state.value.serverSettings.updatesStatusStale,
            )
            controller.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals("Auto-update write must be refused after cancelled conflicting-epoch check", 0, settingsCalls)
        }

        verifyCancelledCheckPreservesUnfamiliarBlock("hub-r78-epochless", epochlessEligible, stopBeforeObserver = false)
        verifyCancelledCheckPreservesUnfamiliarBlock("hub-r78-epoch-c", epochCEligible, stopBeforeObserver = false)
        verifyCancelledCheckPreservesUnfamiliarBlock("hub-r79-epochless-late", epochlessEligible, stopBeforeObserver = true)
        verifyCancelledCheckPreservesUnfamiliarBlock("hub-r79-epoch-c-late", epochCEligible, stopBeforeObserver = true)
    }

    @Test
    fun round81HardeningInvalidatesActionableUiOnLateObserverAndBlocksOverlappingRecoveryGet() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val rel = persona.core.contracts.api.HubRelease(version = "1.43.0", build = 4300L, newer = true)
        val epochARev8 = HubUpdateStatus(
            version = "1.42.0",
            build = 4200L,
            channel = "release",
            canUpdate = true,
            auto = false,
            state = "available",
            latest = rel,
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                revision = 8,
            ),
        )
        val epochARev9HardBlock = epochARev8.copy(
            canUpdate = false,
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                revision = 9,
                risk = persona.core.contracts.generated.HubUpgradeRisk.HardBlock,
            ),
        )
        val epochBRev1HardBlock = epochARev8.copy(
            canUpdate = false,
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-b"),
                revision = 1,
                risk = persona.core.contracts.generated.HubUpgradeRisk.HardBlock,
            ),
        )

        // (1) P2-1 (both A rev 9 HardBlock and B rev 1 HardBlock):
        //     Establish A rev 8 -> start Check & stop before its observer runs -> fail recovery GET ->
        //     deliver delayed A rev 8 broadcast (restoring UI) -> late cancelled Check response finally returns
        //     HardBlock -> MUST invalidate displayed UI (updatesStatusStale=true) and execute 0 settings writes!
        suspend fun verifyLateHardBlockInvalidatesRestoredUi(hubId: String, lateHardBlock: HubUpdateStatus) {
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope(hubId, "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val lateReturnGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var writes = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                if (gets == 1) epochARev8 else throw java.io.IOException("recovery GET failed")
            }
            api.checkResult = { _ ->
                // Simulate a network call that does not observe coroutine cancellation until after returning:
                kotlinx.coroutines.withContext(kotlinx.coroutines.NonCancellable) {
                    lateReturnGate.await()
                }
            }
            api.settingsResult = { _ ->
                writes += 1
                epochARev8.copy(auto = true)
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.checkServerUpdates(expectedHubGen = gen)
            runCurrent()
            c.stopServerUpdateCheck(expectedHubGen = gen)
            advanceUntilIdle()
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            assertTrue(c.state.value.serverSettings.updatesStatusStale)
            // Delayed A rev 8 broadcast restores UI before the late cancelled Check observer runs:
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev8), expectedHubGen = gen)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            // Now the late cancelled Check returns HardBlock -> MUST immediately re-mark updatesStatusStale=true!
            lateReturnGate.complete(lateHardBlock)
            advanceUntilIdle()
            assertTrue(
                "Late superseded HardBlock must invalidate already-restored eligible UI ($hubId)",
                c.state.value.serverSettings.updatesStatusStale,
            )
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals("Auto-update write must be refused after late HardBlock invalidated UI ($hubId)", 0, writes)
        }
        verifyLateHardBlockInvalidatesRestoredUi("hub-r81-p21-same", epochARev9HardBlock)
        verifyLateHardBlockInvalidatesRestoredUi("hub-r81-p21-cross", epochBRev1HardBlock)

        // (2) P2-2: Overlapping recovery GET suspended while late cancelled Check delivers Epoch B HardBlock ->
        //     earlier recovery GET completes with Epoch A rev 8 -> MUST treat newer replay block as conflict,
        //     initiate reconciliation GET #3, keep updatesStatusStale=true when GET #3 fails, and execute 0 writes!
        val c2 = SpatialAppController(scope = TestScope(dispatcher))
        c2.installLiveTransportsForTest(HubScope("hub-r81-p22", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
        val gen2 = c2.currentLifecycleGenForTest()
        val api2 = FakeHubUpdates()
        c2.hubUpdatesOverrideForTest = api2
        val lateCheckGate2 = CompletableDeferred<HubUpdateStatus>()
        val recoveryGet2Gate = CompletableDeferred<HubUpdateStatus>()
        var gets2 = 0
        var writes2 = 0
        api2.historyResult = { emptyList() }
        api2.statusResult = {
            gets2 += 1
            when (gets2) {
                1 -> epochARev8
                2 -> recoveryGet2Gate.await()
                else -> throw java.io.IOException("reconciliation GET #3 failed")
            }
        }
        api2.checkResult = { _ ->
            kotlinx.coroutines.withContext(kotlinx.coroutines.NonCancellable) {
                lateCheckGate2.await()
            }
        }
        api2.settingsResult = { _ ->
            writes2 += 1
            epochARev8.copy(auto = true)
        }
        c2.refreshServerUpdates(expectedHubGen = gen2)
        advanceUntilIdle()
        c2.checkServerUpdates(expectedHubGen = gen2)
        runCurrent()
        c2.stopServerUpdateCheck(expectedHubGen = gen2)
        advanceUntilIdle()
        // Start overlapping recovery GET #2 (suspended):
        c2.refreshServerUpdates(expectedHubGen = gen2)
        runCurrent()
        assertEquals(2, gets2)
        // Late cancelled Check delivers Epoch B HardBlock while recovery GET #2 is still in flight:
        lateCheckGate2.complete(epochBRev1HardBlock)
        runCurrent()
        // Earlier recovery GET #2 now completes with eligible A rev 8 -> MUST conflict and trigger GET #3!
        recoveryGet2Gate.complete(epochARev8)
        advanceUntilIdle()
        assertEquals("Overlapping recovery GET must trigger reconciliation GET #3 after newer replay block", 3, gets2)
        assertTrue("Failed reconciliation GET #3 must retain updatesStatusStale=true", c2.state.value.serverSettings.updatesStatusStale)
        // Replay A rev 8 -> MUST stay stale and refuse auto-update writes!
        c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev8), expectedHubGen = gen2)
        advanceUntilIdle()
        assertTrue(c2.state.value.serverSettings.updatesStatusStale)
        c2.setServerAutoUpdate(true, expectedHubGen = gen2)
        advanceUntilIdle()
        assertEquals("Auto-update write must execute 0 calls when overlapping recovery GET conflicted with replay block", 0, writes2)
    }

    @Test
    fun round82HardeningCoversPreDispatchMutationGuardsFinalCommitWatermarkBlockedHigherRevisionAndCrossEpochRecovery() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val rel = persona.core.contracts.api.HubRelease(version = "1.44.0", build = 4400L, newer = true)
        val epochlessEligible = HubUpdateStatus(
            version = "1.43.0",
            build = 4300L,
            channel = "release",
            canUpdate = true,
            auto = false,
            state = "available",
            latest = rel,
        )
        val epochARev8 = epochlessEligible.copy(
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                revision = 8,
            ),
        )
        val epochARev9HardBlock = epochARev8.copy(
            canUpdate = false,
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                revision = 9,
                risk = persona.core.contracts.generated.HubUpgradeRisk.HardBlock,
            ),
        )
        val epochBRev1HardBlock = epochARev8.copy(
            canUpdate = false,
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-b"),
                revision = 1,
                risk = persona.core.contracts.generated.HubUpgradeRisk.HardBlock,
            ),
        )
        val epochCRev1Eligible = epochARev8.copy(
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-c"),
                revision = 1,
            ),
        )
        val epochARev8Scheduled = epochARev8.copy(
            canUpdate = false,
            state = "downloading",
            canCancel = true,
        )

        // (1a) P2-1 Install: late A rev 9 or B rev 1 HardBlock released via beforeServerUpdateStartDispatchForTest
        //      MUST block api.start() (0 startCalls)!
        suspend fun verifyStartPreDispatchBlocked(hubId: String, lateHardBlock: HubUpdateStatus) {
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope(hubId, "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val lateGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var starts = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1 -> epochARev8
                    2 -> throw java.io.IOException("recovery failed")
                    3 -> epochARev8 // start preflight succeeds with A rev 8
                    else -> lateHardBlock
                }
            }
            api.checkResult = { _ ->
                kotlinx.coroutines.withContext(kotlinx.coroutines.NonCancellable) { lateGate.await() }
            }
            api.startResult = { _, _ ->
                starts += 1
                epochARev8.copy(state = "downloading")
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.checkServerUpdates(expectedHubGen = gen)
            runCurrent()
            c.stopServerUpdateCheck(expectedHubGen = gen)
            advanceUntilIdle()
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev8), expectedHubGen = gen)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            c.beforeServerUpdateStartDispatchForTest = {
                lateGate.complete(lateHardBlock)
                runCurrent()
            }
            try {
                c.startServerUpdate(now = false, expectedHubGen = gen)
                advanceUntilIdle()
            } finally {
                c.beforeServerUpdateStartDispatchForTest = null
            }
            assertEquals("Late HardBlock before api.start() must execute 0 startCalls ($hubId)", 0, starts)
        }
        verifyStartPreDispatchBlocked("hub-r82-start-same", epochARev9HardBlock)
        verifyStartPreDispatchBlocked("hub-r82-start-cross", epochBRev1HardBlock)

        // (1b) P2-1 Cancel: late HardBlock released via beforeServerUpdateCancelDispatchForTest MUST block api.cancel() (0 cancelCalls)!
        run {
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r82-cancel", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val lateGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var cancels = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1 -> epochARev8Scheduled
                    2 -> throw java.io.IOException("recovery failed")
                    3 -> epochARev8Scheduled // cancel preflight returns A rev 8 scheduled
                    else -> epochBRev1HardBlock
                }
            }
            api.checkResult = { _ ->
                kotlinx.coroutines.withContext(kotlinx.coroutines.NonCancellable) { lateGate.await() }
            }
            api.cancelResult = {
                cancels += 1
                epochARev8
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.checkServerUpdates(expectedHubGen = gen)
            runCurrent()
            c.stopServerUpdateCheck(expectedHubGen = gen)
            advanceUntilIdle()
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev8Scheduled), expectedHubGen = gen)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            c.beforeServerUpdateCancelDispatchForTest = {
                lateGate.complete(epochBRev1HardBlock)
                runCurrent()
            }
            try {
                c.cancelServerUpdate(expectedHubGen = gen)
                advanceUntilIdle()
            } finally {
                c.beforeServerUpdateCancelDispatchForTest = null
            }
            assertEquals("Late HardBlock before api.cancel() must execute 0 cancelCalls", 0, cancels)
        }

        // (1c) P2-1 Auto-update: late HardBlock released after queuing setServerAutoUpdate coroutine but before
        //      execution MUST abort api.settings() (0 settingsCalls)!
        run {
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r82-auto", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val lateGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var writes = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1 -> epochARev8
                    2 -> throw java.io.IOException("recovery failed")
                    else -> throw java.io.IOException("reconcile after aborted auto-write failed")
                }
            }
            api.checkResult = { _ ->
                kotlinx.coroutines.withContext(kotlinx.coroutines.NonCancellable) { lateGate.await() }
            }
            api.settingsResult = { _ ->
                writes += 1
                epochARev8.copy(auto = true)
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.checkServerUpdates(expectedHubGen = gen)
            runCurrent()
            c.stopServerUpdateCheck(expectedHubGen = gen)
            advanceUntilIdle()
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev8), expectedHubGen = gen)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            // Release late HardBlock (queued on dispatcher ahead of auto-update, not yet executed -> entry guard still sees stale=false):
            lateGate.complete(epochARev9HardBlock)
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            // Queue auto-update write; when it executes after the late observer runs, the pre-dispatch guard MUST abort api.settings()!
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals("Queued auto-update write must execute 0 settingsCalls after late HardBlock invalidation", 0, writes)
            assertTrue("Aborted auto-update write with failed recheck must stay stale", c.state.value.serverSettings.updatesStatusStale)
        }

        // (2) P2-2: Late same-epoch A rev 9 HardBlock arriving AFTER reconciliation's final watermark check
        //     (while post-reconcile history() is suspended) MUST keep updatesStatusStale=true at commit lock!
        run {
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r82-commit", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val lateGate = CompletableDeferred<HubUpdateStatus>()
            var writes = 0
            api.statusResult = { epochARev8 }
            api.historyResult = { emptyList() }
            api.checkResult = { _ ->
                kotlinx.coroutines.withContext(kotlinx.coroutines.NonCancellable) { lateGate.await() }
            }
            api.settingsResult = { _ ->
                writes += 1
                epochARev8.copy(auto = true)
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.checkServerUpdates(expectedHubGen = gen)
            runCurrent()
            c.stopServerUpdateCheck(expectedHubGen = gen)
            advanceUntilIdle()
            // Start refresh #3: status returns A rev 8 cleanly, reconciliation completes, then hook fires
            // right before the final commit lock acquires hubStorageLock!
            c.beforeServerUpdateRefreshCommitLockForTest = {
                lateGate.complete(epochARev9HardBlock)
                runCurrent()
                assertTrue("Late observer immediately marks UI stale", c.state.value.serverSettings.updatesStatusStale)
            }
            try {
                c.refreshServerUpdates(expectedHubGen = gen)
                advanceUntilIdle()
            } finally {
                c.beforeServerUpdateRefreshCommitLockForTest = null
            }
            assertTrue(
                "Final commit must preserve updatesStatusStale=true when late A rev 9 HardBlock arrived before commit lock",
                c.state.value.serverSettings.updatesStatusStale,
            )
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals("Auto-update write must be refused after late commit-window watermark invalidation", 0, writes)
        }

        // (3) P2-3: Blocked HTTP GET #2 returning A rev 9 HardBlock (while blocked by late B rev 1 HardBlock)
        //     MUST preserve the higher A rev 9 watermark so subsequent stale A rev 8 GET #4 cannot clear stale!
        run {
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r82-p23", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val lateCheckGate = CompletableDeferred<HubUpdateStatus>()
            val recoveryGet2Gate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var writes = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1 -> epochARev8
                    2 -> recoveryGet2Gate.await()
                    3 -> throw java.io.IOException("reconciliation GET #3 failed")
                    else -> epochARev8 // stale A rev 8 on GET #4 & any retry!
                }
            }
            api.checkResult = { _ ->
                kotlinx.coroutines.withContext(kotlinx.coroutines.NonCancellable) { lateCheckGate.await() }
            }
            api.settingsResult = { _ ->
                writes += 1
                epochARev8.copy(auto = true)
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.checkServerUpdates(expectedHubGen = gen)
            runCurrent()
            c.stopServerUpdateCheck(expectedHubGen = gen)
            advanceUntilIdle()
            c.refreshServerUpdates(expectedHubGen = gen)
            runCurrent()
            assertEquals(2, gets)
            // Late cancelled Check delivers B rev 1 HardBlock; then blocked GET #2 delivers A rev 9 HardBlock!
            lateCheckGate.complete(epochBRev1HardBlock)
            runCurrent()
            recoveryGet2Gate.complete(epochARev9HardBlock)
            advanceUntilIdle()
            assertTrue(c.state.value.serverSettings.updatesStatusStale)
            // Refresh again with stale A rev 8 -> MUST fail closed because A rev 9 watermark was preserved!
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            assertTrue(
                "Stale A rev 8 refresh after blocked A rev 9 response must stay stale (A rev 9 watermark preserved)",
                c.state.value.serverSettings.updatesStatusStale,
            )
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals("Auto-update write must execute 0 calls when A rev 9 watermark blocks stale A rev 8", 0, writes)
        }

        // (4) P2-4: Overlapping recovery GET returning a different controlled epoch (A rev 8 from epochless baseline,
        //     OR C rev 1 from A rev 8 baseline) after late B rev 1 HardBlock MUST trigger reconciliation GET #3!
        suspend fun verifyCrossEpochOverlappingRecovery(
            hubId: String,
            baselineStatus: HubUpdateStatus,
            overlappingRecoveryStatus: HubUpdateStatus,
        ) {
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope(hubId, "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val lateCheckGate = CompletableDeferred<HubUpdateStatus>()
            val recoveryGet2Gate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var writes = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1 -> baselineStatus
                    2 -> recoveryGet2Gate.await()
                    else -> throw java.io.IOException("reconciliation GET #3 failed")
                }
            }
            api.checkResult = { _ ->
                kotlinx.coroutines.withContext(kotlinx.coroutines.NonCancellable) { lateCheckGate.await() }
            }
            api.settingsResult = { _ ->
                writes += 1
                overlappingRecoveryStatus.copy(auto = true)
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.checkServerUpdates(expectedHubGen = gen)
            runCurrent()
            c.stopServerUpdateCheck(expectedHubGen = gen)
            advanceUntilIdle()
            c.refreshServerUpdates(expectedHubGen = gen)
            runCurrent()
            assertEquals(2, gets)
            lateCheckGate.complete(epochBRev1HardBlock)
            runCurrent()
            recoveryGet2Gate.complete(overlappingRecoveryStatus)
            advanceUntilIdle()
            assertEquals("Overlapping different-epoch recovery must trigger reconciliation GET #3 ($hubId)", 3, gets)
            assertTrue("Failed reconciliation GET #3 must keep updatesStatusStale=true ($hubId)", c.state.value.serverSettings.updatesStatusStale)
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals("Auto-update write must execute 0 calls ($hubId)", 0, writes)
        }
        verifyCrossEpochOverlappingRecovery("hub-r82-p24-epochless-to-a", epochlessEligible, epochARev8)
        verifyCrossEpochOverlappingRecovery("hub-r82-p24-a-to-c", epochARev8, epochCRev1Eligible)
    }

    @Test
    fun round83HardeningCoversCompetingEpochRevisionAdvanceAnd409PrematureEpochRetirement() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val rel = persona.core.contracts.api.HubRelease(version = "1.45.0", build = 4500L, newer = true)
        val epochlessEligible = HubUpdateStatus(
            version = "1.44.0",
            build = 4400L,
            channel = "release",
            canUpdate = true,
            auto = false,
            state = "available",
            latest = rel,
        )
        val epochARev8 = epochlessEligible.copy(
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                revision = 8,
            ),
        )
        val epochARev9HardBlock = epochARev8.copy(
            canUpdate = false,
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                revision = 9,
                risk = persona.core.contracts.generated.HubUpgradeRisk.HardBlock,
            ),
        )
        val epochARev10Eligible = epochARev8.copy(
            canUpdate = true,
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                revision = 10,
            ),
        )
        val epochBRev1 = epochARev8.copy(
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-b"),
                revision = 1,
            ),
        )
        val epochBRev2HardBlock = epochARev8.copy(
            canUpdate = false,
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-b"),
                revision = 2,
                risk = persona.core.contracts.generated.HubUpgradeRisk.HardBlock,
            ),
        )
        val epochCRev1Eligible = epochARev8.copy(
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-c"),
                revision = 1,
            ),
        )
        val epochCRev1HardBlock = epochCRev1Eligible.copy(
            canUpdate = false,
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-c"),
                revision = 1,
                risk = persona.core.contracts.generated.HubUpgradeRisk.HardBlock,
            ),
        )

        // (1) P2-1: Known competing epoch B advances from rev 1 -> rev 2 HardBlock while recovery GET #2 is in flight ->
        //     GET #2 returning C rev 1 OR epochless MUST NOT retire B; must trigger GET #3, stay stale, and execute 0 writes!
        suspend fun verifyCompetingEpochRevisionAdvanceBlocksRecovery(hubId: String, get2Response: HubUpdateStatus) {
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope(hubId, "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val lateCheckGate = CompletableDeferred<HubUpdateStatus>()
            val recoveryGet2Gate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var writes = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1 -> epochARev8
                    2 -> recoveryGet2Gate.await()
                    else -> throw java.io.IOException("reconciliation GET #3 failed")
                }
            }
            api.checkResult = { _ ->
                kotlinx.coroutines.withContext(kotlinx.coroutines.NonCancellable) { lateCheckGate.await() }
            }
            api.settingsResult = { _ ->
                writes += 1
                get2Response.copy(auto = true)
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.checkServerUpdates(expectedHubGen = gen)
            runCurrent()
            // Deliver B rev 1 via WebSocket before recovery GET #2 starts (so B is already in retireCandidates):
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBRev1), expectedHubGen = gen)
            c.stopServerUpdateCheck(expectedHubGen = gen)
            advanceUntilIdle()
            // Start suspended recovery GET #2:
            c.refreshServerUpdates(expectedHubGen = gen)
            runCurrent()
            assertEquals(2, gets)
            // Cancelled Check returns higher B rev 2 HardBlock while GET #2 is still in flight:
            lateCheckGate.complete(epochBRev2HardBlock)
            runCurrent()
            // Now GET #2 returns C rev 1 (or epochless) -> MUST trigger GET #3 and refuse to retire B!
            recoveryGet2Gate.complete(get2Response)
            advanceUntilIdle()
            assertEquals("Higher revision of known competing epoch B must trigger reconciliation GET #3 ($hubId)", 3, gets)
            assertTrue("Failed reconciliation GET #3 must retain updatesStatusStale=true ($hubId)", c.state.value.serverSettings.updatesStatusStale)
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals("Auto-update write must execute 0 calls ($hubId)", 0, writes)
        }
        verifyCompetingEpochRevisionAdvanceBlocksRecovery("hub-r83-p21-c", epochCRev1Eligible)
        verifyCompetingEpochRevisionAdvanceBlocksRecovery("hub-r83-p21-epochless", epochlessEligible)

        // (2) P2-2: Direct Install 409 carrying C rev 1 HardBlock after WS delivered B rev 2 HardBlock while api.start()
        //     was suspended MUST NOT prematurely retire established Epoch A -> reconciliation GETs returning A rev 9 HardBlock
        //     and subsequent refresh returning A rev 10 Eligible MUST succeed cleanly!
        run {
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r83-p22-409", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val startGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1 -> epochARev8 // initial refresh
                    2 -> epochARev8 // start preflight
                    3 -> epochARev9HardBlock // 409 reconciliation GET
                    else -> epochARev10Eligible // subsequent refresh
                }
            }
            api.startResult = { _, _ -> startGate.await() }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.startServerUpdate(now = false, expectedHubGen = gen)
            runCurrent()
            assertEquals(2, gets)
            // Deliver B rev 2 HardBlock through WebSocket while api.start() is suspended:
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochBRev2HardBlock), expectedHubGen = gen)
            // Complete api.start() with 409 carrying C rev 1 HardBlock:
            startGate.completeExceptionally(HubUpdateConflictException(epochCRev1HardBlock))
            advanceUntilIdle()
            assertFalse(
                "Reconciliation GET returning A rev 9 HardBlock after blocked 409 must succeed (Epoch A NOT prematurely retired)",
                c.state.value.serverSettings.updatesStatusStale,
            )
            assertEquals(9, c.state.value.serverSettings.updateStatus?.upgrade?.revision)
            // Subsequent refresh returning eligible A rev 10 MUST be accepted cleanly:
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            assertFalse("Subsequent A rev 10 Eligible refresh must clear stale cleanly", c.state.value.serverSettings.updatesStatusStale)
            assertEquals(10, c.state.value.serverSettings.updateStatus?.upgrade?.revision)
            assertTrue(c.state.value.serverSettings.updateStatus?.canUpdate == true)
        }

        // (3) Round 84 P2-1a: Late epochless HardBlock (canUpdate=false) while recovery GET #2 is in flight ->
        //     GET #2 returning eligible C rev 1 MUST see the newer source-epoch replay block, trigger GET #3,
        //     keep updatesStatusStale=true when GET #3 fails, and execute 0 settings writes!
        run {
            val epochlessBlocked = epochlessEligible.copy(canUpdate = false)
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r84-p21a", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val lateCheckGate = CompletableDeferred<HubUpdateStatus>()
            val recoveryGet2Gate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var writes = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1 -> epochARev8
                    2 -> recoveryGet2Gate.await()
                    else -> throw java.io.IOException("reconciliation GET #3 failed")
                }
            }
            api.checkResult = { _ ->
                kotlinx.coroutines.withContext(kotlinx.coroutines.NonCancellable) { lateCheckGate.await() }
            }
            api.settingsResult = { _ ->
                writes += 1
                epochCRev1Eligible.copy(auto = true)
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.checkServerUpdates(expectedHubGen = gen)
            runCurrent()
            c.stopServerUpdateCheck(expectedHubGen = gen)
            advanceUntilIdle()
            c.refreshServerUpdates(expectedHubGen = gen)
            runCurrent()
            assertEquals(2, gets)
            lateCheckGate.complete(epochlessBlocked)
            runCurrent()
            recoveryGet2Gate.complete(epochCRev1Eligible)
            advanceUntilIdle()
            assertEquals("Late epochless HardBlock must force reconciliation GET #3 for overlapping C rev 1", 3, gets)
            assertTrue("Failed GET #3 must keep updatesStatusStale=true", c.state.value.serverSettings.updatesStatusStale)
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals("Auto-update write must execute 0 calls", 0, writes)
        }

        // (4) Round 84 P2-1b: Direct Install 409 carrying C rev 1 HardBlock after late cancelled Check returns
        //     epochless canUpdate=false while api.start() is suspended MUST NOT prematurely retire Epoch A!
        run {
            val epochlessBlocked = epochlessEligible.copy(canUpdate = false)
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r84-p21b", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val lateCheckGate = CompletableDeferred<HubUpdateStatus>()
            val startGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1 -> epochARev8 // initial
                    2 -> epochARev8 // recovery refresh
                    3 -> epochARev8 // start preflight
                    4 -> epochARev9HardBlock // 409 reconciliation GET
                    else -> epochARev10Eligible // subsequent refresh
                }
            }
            api.checkResult = { _ ->
                kotlinx.coroutines.withContext(kotlinx.coroutines.NonCancellable) { lateCheckGate.await() }
            }
            api.startResult = { _, _ -> startGate.await() }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.checkServerUpdates(expectedHubGen = gen)
            runCurrent()
            c.stopServerUpdateCheck(expectedHubGen = gen)
            advanceUntilIdle()
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.startServerUpdate(now = false, expectedHubGen = gen)
            runCurrent()
            assertEquals(3, gets)
            lateCheckGate.complete(epochlessBlocked)
            runCurrent()
            startGate.completeExceptionally(HubUpdateConflictException(epochCRev1HardBlock))
            advanceUntilIdle()
            assertFalse(
                "Blocked 409 after late epochless observer must NOT retire Epoch A -> A rev 9 HardBlock accepted",
                c.state.value.serverSettings.updatesStatusStale,
            )
            assertEquals(9, c.state.value.serverSettings.updateStatus?.upgrade?.revision)
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            assertFalse("Subsequent A rev 10 Eligible refresh must clear stale cleanly", c.state.value.serverSettings.updatesStatusStale)
            assertEquals(10, c.state.value.serverSettings.updateStatus?.upgrade?.revision)
            assertTrue(c.state.value.serverSettings.updateStatus?.canUpdate == true)
        }

        // (5) Round 85 P2-1a: Buffered WS A rev 8 during api.start() + epochless HardBlock 409 + failed GET #3 ->
        //     replaying A rev 8 MUST stay stale (source-epoch replay block established) and execute 0 auto-update PUTs!
        run {
            val epochlessHardBlock = epochlessEligible.copy(canUpdate = false)
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r85-p21a", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val startGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var writes = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1 -> epochARev8 // initial
                    2 -> epochARev8 // start preflight
                    else -> throw java.io.IOException("reconciliation GET #3 failed")
                }
            }
            api.startResult = { _, _ -> startGate.await() }
            api.settingsResult = { _ ->
                writes += 1
                epochARev8.copy(auto = true)
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.startServerUpdate(now = false, expectedHubGen = gen)
            runCurrent()
            assertEquals(2, gets)
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev8), expectedHubGen = gen)
            startGate.completeExceptionally(HubUpdateConflictException(epochlessHardBlock))
            advanceUntilIdle()
            assertTrue("Failed reconciliation after buffered epochless 409 must leave stale=true", c.state.value.serverSettings.updatesStatusStale)
            // Replay A rev 8 -> MUST stay stale and refuse auto-update write!
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev8), expectedHubGen = gen)
            advanceUntilIdle()
            assertTrue("Replaying A rev 8 after buffered epochless 409 must stay stale", c.state.value.serverSettings.updatesStatusStale)
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals("Auto-update write must execute 0 calls after buffered epochless 409", 0, writes)
        }

        // (6) Round 85 P2-1b: During refresh GET #2, WS delivers A rev 9, then GET #2 returns epochless HardBlock
        //     and reconciliation GET #3 fails -> replaying A rev 9 MUST stay stale and execute 0 auto-update PUTs!
        run {
            val epochlessHardBlock = epochlessEligible.copy(canUpdate = false)
            val epochARev9Eligible = epochARev8.copy(
                upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                    epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                    revision = 9,
                ),
            )
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r85-p21b", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val get2Gate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var writes = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1 -> epochARev8
                    2 -> get2Gate.await()
                    else -> throw java.io.IOException("reconciliation GET #3 failed")
                }
            }
            api.settingsResult = { _ ->
                writes += 1
                epochARev9Eligible.copy(auto = true)
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.refreshServerUpdates(expectedHubGen = gen)
            runCurrent()
            assertEquals(2, gets)
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev9Eligible), expectedHubGen = gen)
            get2Gate.complete(epochlessHardBlock)
            advanceUntilIdle()
            assertTrue("Failed reconciliation after blocked epochless GET #2 must leave stale=true", c.state.value.serverSettings.updatesStatusStale)
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev9Eligible), expectedHubGen = gen)
            advanceUntilIdle()
            assertTrue("Replaying A rev 9 after blocked epochless GET #2 must stay stale", c.state.value.serverSettings.updatesStatusStale)
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals("Auto-update write must execute 0 calls after blocked epochless GET #2", 0, writes)
        }

        // (7) Round 86 P2-1: HTTP 404 (HubUpdatesUnsupported) MUST preserve pending source-epoch replay
        //     protection across (a) overlapping recovery GET #2, (b) buffered 409 reconciliation GET #3,
        //     and (c) blocked refresh reconciliation GET #3 -> replaying A executes 0 PUTs!
        run {
            val epochlessBlocked = epochlessEligible.copy(canUpdate = false)
            // (7a) Overlapping recovery GET #2 returns 404 after late cancelled Check established A -> 1 block:
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r86-404-overlap", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val lateCheckGate = CompletableDeferred<HubUpdateStatus>()
            val recoveryGet2Gate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var writes = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1 -> epochARev8
                    else -> recoveryGet2Gate.await()
                }
            }
            api.checkResult = { _ ->
                kotlinx.coroutines.withContext(kotlinx.coroutines.NonCancellable) { lateCheckGate.await() }
            }
            api.settingsResult = { _ ->
                writes += 1
                epochARev8.copy(auto = true)
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.checkServerUpdates(expectedHubGen = gen)
            runCurrent()
            c.stopServerUpdateCheck(expectedHubGen = gen)
            advanceUntilIdle()
            c.refreshServerUpdates(expectedHubGen = gen)
            runCurrent()
            lateCheckGate.complete(epochlessBlocked)
            runCurrent()
            recoveryGet2Gate.completeExceptionally(HubUpdatesUnsupported())
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesSupported)
            // Replaying A rev 8 through WebSocket MUST stay blocked (0 PUTs):
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev8), expectedHubGen = gen)
            advanceUntilIdle()
            assertFalse("Replaying A rev 8 after 404 with pending replay block must NOT restore updatesSupported", c.state.value.serverSettings.updatesSupported)
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals("Auto-update write must execute 0 calls after overlapping 404 + A replay", 0, writes)

            // (7b) Buffered Install 409 epochless HardBlock + GET #3 returns 404 -> A rev 8 replay executes 0 PUTs!
            val c2 = SpatialAppController(scope = TestScope(dispatcher))
            c2.installLiveTransportsForTest(HubScope("hub-r86-404-409", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen2 = c2.currentLifecycleGenForTest()
            val api2 = FakeHubUpdates()
            c2.hubUpdatesOverrideForTest = api2
            val startGate2 = CompletableDeferred<HubUpdateStatus>()
            var gets2 = 0
            var writes2 = 0
            api2.historyResult = { emptyList() }
            api2.statusResult = {
                gets2 += 1
                when (gets2) {
                    1 -> epochARev8
                    2 -> epochARev8
                    else -> throw HubUpdatesUnsupported()
                }
            }
            api2.startResult = { _, _ -> startGate2.await() }
            api2.settingsResult = { _ ->
                writes2 += 1
                epochARev8.copy(auto = true)
            }
            c2.refreshServerUpdates(expectedHubGen = gen2)
            advanceUntilIdle()
            c2.startServerUpdate(now = false, expectedHubGen = gen2)
            runCurrent()
            c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev8), expectedHubGen = gen2)
            startGate2.completeExceptionally(HubUpdateConflictException(epochlessBlocked))
            advanceUntilIdle()
            c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev8), expectedHubGen = gen2)
            advanceUntilIdle()
            c2.setServerAutoUpdate(true, expectedHubGen = gen2)
            advanceUntilIdle()
            assertEquals("Auto-update write must execute 0 calls after 409 GET #3 404 + A replay", 0, writes2)

            // (7c) Blocked refresh GET #2 epochless HardBlock + GET #3 returns 404 -> A rev 9 replay executes 0 PUTs!
            val epochARev9Eligible = epochARev8.copy(
                upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                    epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                    revision = 9,
                ),
            )
            val c3 = SpatialAppController(scope = TestScope(dispatcher))
            c3.installLiveTransportsForTest(HubScope("hub-r86-404-refresh", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen3 = c3.currentLifecycleGenForTest()
            val api3 = FakeHubUpdates()
            c3.hubUpdatesOverrideForTest = api3
            val get2Gate3 = CompletableDeferred<HubUpdateStatus>()
            var gets3 = 0
            var writes3 = 0
            api3.historyResult = { emptyList() }
            api3.statusResult = {
                gets3 += 1
                when (gets3) {
                    1 -> epochARev8
                    2 -> get2Gate3.await()
                    else -> throw HubUpdatesUnsupported()
                }
            }
            api3.settingsResult = { _ ->
                writes3 += 1
                epochARev9Eligible.copy(auto = true)
            }
            c3.refreshServerUpdates(expectedHubGen = gen3)
            advanceUntilIdle()
            c3.refreshServerUpdates(expectedHubGen = gen3)
            runCurrent()
            c3.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev9Eligible), expectedHubGen = gen3)
            get2Gate3.complete(epochlessBlocked)
            advanceUntilIdle()
            c3.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochARev9Eligible), expectedHubGen = gen3)
            advanceUntilIdle()
            c3.setServerAutoUpdate(true, expectedHubGen = gen3)
            advanceUntilIdle()
            assertEquals("Auto-update write must execute 0 calls after refresh GET #3 404 + A rev 9 replay", 0, writes3)

            // (7d) Round 87 P2-1: Auto-update PUT succeeds (A rev 5 auto=false -> auto=true) with buffered pre-write
            //      broadcast, reconciliation GET #2 returns 404 -> replaying A rev 5 auto=false MUST still trigger
            //      authoritative reconciliation (keep stale / 0 extra PUTs until confirmed)!
            val a5AutoOff = epochARev8.copy(
                auto = false,
                upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                    epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                    revision = 5,
                ),
            )
            val a5AutoOn = a5AutoOff.copy(auto = true)
            val c4 = SpatialAppController(scope = TestScope(dispatcher))
            c4.installLiveTransportsForTest(HubScope("hub-r87-404-auto", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen4 = c4.currentLifecycleGenForTest()
            val api4 = FakeHubUpdates()
            c4.hubUpdatesOverrideForTest = api4
            val putGate4 = CompletableDeferred<HubUpdateStatus>()
            val postReplayGetGate4 = CompletableDeferred<HubUpdateStatus>()
            var gets4 = 0
            var writes4 = 0
            api4.historyResult = { emptyList() }
            api4.statusResult = {
                gets4 += 1
                when (gets4) {
                    1, 2 -> a5AutoOff
                    3 -> throw HubUpdatesUnsupported() // reconciliation GET #3 returns 404
                    else -> postReplayGetGate4.await() // reconciliation triggered by conflicting pre-write replay
                }
            }
            api4.settingsResult = { _ ->
                writes4 += 1
                putGate4.await()
            }
            c4.refreshServerUpdates(expectedHubGen = gen4)
            advanceUntilIdle()
            c4.setServerAutoUpdate(true, expectedHubGen = gen4)
            runCurrent()
            assertEquals(1, writes4)
            // Buffer pre-write auto=false broadcast while PUT is in flight, then complete PUT with auto=true:
            c4.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a5AutoOff), expectedHubGen = gen4)
            putGate4.complete(a5AutoOn)
            advanceUntilIdle()
            assertEquals(3, gets4)
            assertFalse(c4.state.value.serverSettings.updatesSupported)
            // Replay identical pre-write auto=false broadcast -> MUST trigger GET #4 and keep stale/refuse extra PUT!
            c4.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a5AutoOff), expectedHubGen = gen4)
            runCurrent()
            assertEquals("Conflicting pre-write broadcast after 404 must trigger authoritative reconciliation GET #4", 4, gets4)
            assertTrue("Conflicting pre-write broadcast after 404 must mark status stale until reconciled", c4.state.value.serverSettings.updatesStatusStale)
            c4.setServerAutoUpdate(true, expectedHubGen = gen4)
            runCurrent()
            assertEquals("Extra auto-update write must be refused while conflicting replay reconciles", 1, writes4)
            postReplayGetGate4.completeExceptionally(java.io.IOException("reconcile failed"))
            advanceUntilIdle()
            assertTrue(c4.state.value.serverSettings.updatesStatusStale)
            c4.setServerAutoUpdate(true, expectedHubGen = gen4)
            advanceUntilIdle()
            assertEquals("Extra auto-update write must stay refused after failed reconciliation", 1, writes4)
        }

        // (8) Round 88 P2-1: PUT succeeds with A rev 5 auto=true while an unfamiliar epochless hard-block
        //     arrives during PUT -> reconciliation GET #2 returns 404 -> manual GET #3 confirms A rev 5 auto=true ->
        //     replaying A rev 5 auto=false MUST STILL trigger reconciliation and refuse extra PUTs!
        run {
            val a5AutoOff = epochARev8.copy(
                auto = false,
                upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                    epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                    revision = 5,
                ),
            )
            val a5AutoOn = a5AutoOff.copy(auto = true)
            val epochlessHardBlock = epochlessEligible.copy(canUpdate = false)
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r88-p21", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val putGate = CompletableDeferred<HubUpdateStatus>()
            val postReplayGetGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var writes = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1, 2 -> a5AutoOff
                    3 -> throw HubUpdatesUnsupported() // reconciliation GET #3 returns 404
                    4 -> a5AutoOn // manual retry GET #4 confirms A rev 5 auto=true
                    else -> postReplayGetGate.await() // triggered by pre-write replay
                }
            }
            api.settingsResult = { _ ->
                writes += 1
                putGate.await()
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            runCurrent()
            // Deliver unfamiliar epochless hard-block while PUT is suspended, then complete PUT with A rev 5 auto=true:
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessHardBlock), expectedHubGen = gen)
            putGate.complete(a5AutoOn)
            advanceUntilIdle()
            assertEquals(3, gets)
            // Manual refresh GET #4 confirms A rev 5 auto=true and clears source-epoch block:
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(4, gets)
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            // Replay pre-write A rev 5 auto=false -> MUST NOT flip back to false; MUST trigger GET #5 and refuse PUT!
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a5AutoOff), expectedHubGen = gen)
            runCurrent()
            assertEquals("Pre-write A rev 5 auto=false replay must trigger authoritative GET #5", 5, gets)
            assertEquals("Displayed auto must NOT silently flip back to false on pre-write replay", true, c.state.value.serverSettings.updateStatus?.auto)
            assertTrue(c.state.value.serverSettings.updatesStatusStale)
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            runCurrent()
            assertEquals("Extra PUT must be refused while pre-write replay reconciles", 1, writes)
            postReplayGetGate.complete(a5AutoOn)
            advanceUntilIdle()
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
        }

        // (9) Round 88 P2-2: Dispatched auto-update PUT fails with ambiguous SocketTimeoutException (with no prior
        //     auto-write snapshot) -> delayed pre-write A rev 5 auto=false broadcast MUST NOT clear stale; MUST
        //     trigger authoritative reconciliation and refuse another PUT!
        run {
            val a5AutoOff = epochARev8.copy(
                auto = false,
                upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                    epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                    revision = 5,
                ),
            )
            val a5AutoOn = a5AutoOff.copy(auto = true)
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r88-p22", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val postReplayGetGate = CompletableDeferred<HubUpdateStatus>()
            val postRecoveryReplayGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var writes = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1, 2 -> a5AutoOff
                    3 -> postReplayGetGate.await()
                    else -> postRecoveryReplayGate.await()
                }
            }
            api.settingsResult = { _ ->
                writes += 1
                throw java.net.SocketTimeoutException("server applied write before timeout")
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(1, writes)
            assertTrue("Ambiguous PUT timeout must mark updatesStatusStale=true", c.state.value.serverSettings.updatesStatusStale)
            // Delayed pre-write A rev 5 auto=false broadcast arrives -> MUST keep stale and trigger GET #3!
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a5AutoOff), expectedHubGen = gen)
            runCurrent()
            assertEquals("Pre-write broadcast after ambiguous PUT timeout must trigger authoritative GET #3", 3, gets)
            assertTrue("Pre-write broadcast after ambiguous PUT timeout must NOT clear stale", c.state.value.serverSettings.updatesStatusStale)
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            runCurrent()
            assertEquals("Second PUT must be refused until authoritative GET resolves ambiguous write", 1, writes)
            postReplayGetGate.complete(a5AutoOn)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            // Round 90 P2-1: Second replay of A rev 5 auto=false AFTER authoritative recovery MUST STILL reconcile!
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a5AutoOff), expectedHubGen = gen)
            runCurrent()
            assertEquals("Post-recovery A rev 5 auto=false replay must trigger GET #4", 4, gets)
            assertTrue("Post-recovery replay must mark stale instead of flipping auto=false", c.state.value.serverSettings.updatesStatusStale)
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            runCurrent()
            assertEquals("Extra PUT must stay blocked while post-recovery replay reconciles", 1, writes)
            postRecoveryReplayGate.complete(a5AutoOn)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
        }

        // (10) Round 89 P2-1: A rev 5 auto=true -> successful PUT auto=false -> retry PUT auto=true times out
        //      (ambiguous!) -> replaying original A rev 5 auto=true MUST NOT overwrite prior auto=false guard
        //      or clear stale; MUST trigger authoritative HTTP reconciliation and execute 0 extra PUTs!
        run {
            val a5AutoOn = epochARev8.copy(
                auto = true,
                upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                    epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                    revision = 5,
                ),
            )
            val a5AutoOff = a5AutoOn.copy(auto = false)
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r89-p21", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val postReplayGetGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var writes = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1, 2 -> a5AutoOn
                    3 -> a5AutoOff
                    else -> postReplayGetGate.await()
                }
            }
            api.settingsResult = { auto ->
                writes += 1
                if (writes == 1 && auto == false) {
                    a5AutoOff
                } else {
                    throw java.net.SocketTimeoutException("ambiguous retry timeout")
                }
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            // Step 2: successfully PUT auto=false:
            c.setServerAutoUpdate(false, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
            // Step 3: retry PUT auto=true times out before server applies it:
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(2, writes)
            assertTrue(c.state.value.serverSettings.updatesStatusStale)
            // Step 4: replay original A rev 5 auto=true -> MUST keep stale, NOT flip UI to true, trigger GET #4, 0 extra PUTs!
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a5AutoOn), expectedHubGen = gen)
            runCurrent()
            assertEquals("Replaying same-polarity A rev 5 auto=true after ambiguous timeout must trigger GET #4", 4, gets)
            assertTrue("Replaying A rev 5 auto=true after ambiguous timeout must NOT clear stale", c.state.value.serverSettings.updatesStatusStale)
            assertEquals("UI must NOT flip to auto=true on unconfirmed replay", false, c.state.value.serverSettings.updateStatus?.auto)
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            runCurrent()
            assertEquals("Extra PUT must be refused until authoritative GET resolves ambiguity", 2, writes)
            postReplayGetGate.complete(a5AutoOff)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
        }

        // (11) Round 89 P2-2: A rev 5 auto=false -> PUT auto=true suspended -> WS delivers A rev 6 auto=false ->
        //      PUT times out -> replaying buffered A rev 6 auto=false MUST NOT clear stale (independent of rev 6
        //      watermark); MUST trigger authoritative HTTP reconciliation and execute 0 extra PUTs!
        run {
            val a5AutoOff = epochARev8.copy(
                auto = false,
                upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                    epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                    revision = 5,
                ),
            )
            val a6AutoOff = a5AutoOff.copy(
                upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                    epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                    revision = 6,
                ),
            )
            val a6AutoOn = a6AutoOff.copy(auto = true)
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r89-p22", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val putGate = CompletableDeferred<HubUpdateStatus>()
            val postReplayGetGate = CompletableDeferred<HubUpdateStatus>()
            val postRecoveryReplayGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var writes = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1, 2 -> a5AutoOff
                    3 -> postReplayGetGate.await()
                    else -> postRecoveryReplayGate.await()
                }
            }
            api.settingsResult = { _ ->
                writes += 1
                putGate.await()
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            runCurrent()
            assertEquals(1, writes)
            // Deliver A rev 6 auto=false while PUT is in flight (advancing revision watermark to 6):
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a6AutoOff), expectedHubGen = gen)
            // PUT times out after server applied auto=true:
            putGate.completeExceptionally(java.net.SocketTimeoutException("timeout after apply"))
            advanceUntilIdle()
            assertTrue(c.state.value.serverSettings.updatesStatusStale)
            // Replay buffered A rev 6 auto=false -> MUST keep stale, trigger GET #3, and refuse extra PUT!
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a6AutoOff), expectedHubGen = gen)
            runCurrent()
            assertEquals("Replaying buffered A rev 6 auto=false after ambiguous timeout must trigger GET #3", 3, gets)
            assertTrue("Replaying buffered A rev 6 auto=false must NOT clear stale", c.state.value.serverSettings.updatesStatusStale)
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            runCurrent()
            assertEquals("Second PUT must be refused until authoritative GET confirms server state", 1, writes)
            postReplayGetGate.complete(a6AutoOn)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            // Round 90 P2-1: Second replay of A rev 6 auto=false AFTER authoritative recovery MUST STILL reconcile!
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a6AutoOff), expectedHubGen = gen)
            runCurrent()
            assertEquals("Post-recovery A rev 6 auto=false replay must trigger GET #4", 4, gets)
            assertTrue("Post-recovery A rev 6 replay must mark stale instead of flipping auto=false", c.state.value.serverSettings.updatesStatusStale)
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            runCurrent()
            assertEquals("Extra PUT must stay blocked while post-recovery A rev 6 replay reconciles", 1, writes)
            postRecoveryReplayGate.complete(a6AutoOn)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
        }

        // (12) Round 90 P2-2: Combined unfamiliar-epoch block + ambiguous PUT timeout ->
        //      idle replay of A rev 6 auto=false MUST still trigger authoritative GET #2 instead of silently returning!
        run {
            val a5AutoOff = epochARev8.copy(
                auto = false,
                upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                    epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                    revision = 5,
                ),
            )
            val a6AutoOff = a5AutoOff.copy(
                upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                    epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                    revision = 6,
                ),
            )
            val a6AutoOn = a6AutoOff.copy(auto = true)
            val epochlessHardBlock = epochlessEligible.copy(canUpdate = false)
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r90-p22", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val putGate = CompletableDeferred<HubUpdateStatus>()
            val recoveryGet2Gate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var writes = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                if (gets <= 2) a5AutoOff else recoveryGet2Gate.await()
            }
            api.settingsResult = { _ ->
                writes += 1
                putGate.await()
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            runCurrent()
            // Deliver A rev 6 auto=false AND unfamiliar epochless hard-block while PUT is suspended:
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a6AutoOff), expectedHubGen = gen)
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessHardBlock), expectedHubGen = gen)
            putGate.completeExceptionally(java.net.SocketTimeoutException("ambiguous timeout with source block"))
            advanceUntilIdle()
            assertTrue(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(2, gets)
            // Now idle replay of A rev 6 auto=false arrives -> MUST trigger GET #3 while staying stale & blocking PUTs!
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a6AutoOff), expectedHubGen = gen)
            runCurrent()
            assertEquals("Idle A rev 6 replay under combined source-epoch + ambiguous-write blocks must start GET #3", 3, gets)
            assertTrue(c.state.value.serverSettings.updatesStatusStale)
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            runCurrent()
            assertEquals("Extra PUT must remain blocked while GET #2 reconciles", 1, writes)
            recoveryGet2Gate.complete(a6AutoOn)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
        }

        // (13) Round 91 P2-1: Failed Install or Cancel after authoritative preflight MUST reconcile any active
        //      auto-write snapshot against safePreflight so a delayed opposite-polarity broadcast triggers GET #4
        //      and executes 0 additional PUTs (both controlled-epoch and epochless)!
        suspend fun verifyFailedActionAfterPreflightReconcilesAutoWriteGuard(
            hubId: String,
            baseAutoOff: HubUpdateStatus,
            testCancel: Boolean,
        ) {
            val baseAutoOn = baseAutoOff.copy(auto = true)
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope(hubId, "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val get4Gate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var writes = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1, 2 -> baseAutoOff
                    3 -> baseAutoOn // authoritative recovery confirms auto=true
                    4 -> baseAutoOff // another client turned auto=false; Install/Cancel preflight observes it
                    else -> get4Gate.await() // triggered by delayed auto=true replay
                }
            }
            api.settingsResult = { _ ->
                writes += 1
                throw java.net.SocketTimeoutException("initial ambiguous PUT timeout")
            }
            api.startResult = { _, _ -> throw java.net.SocketTimeoutException("start timed out") }
            api.cancelResult = { throw java.net.SocketTimeoutException("cancel timed out") }

            // 1-3: Load auto=false -> ambiguous PUT auto=true -> replay auto=false -> GET #3 confirms auto=true:
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(baseAutoOff), expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(3, gets)
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            assertFalse(c.state.value.serverSettings.updatesStatusStale)

            // 4-6: Install (or Cancel) preflight GET #4 observes auto=false, then action throws SocketTimeoutException:
            if (testCancel) {
                c.cancelServerUpdate(expectedHubGen = gen)
            } else {
                c.startServerUpdate(now = false, expectedHubGen = gen)
            }
            advanceUntilIdle()
            assertEquals(4, gets)
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
            assertTrue(c.state.value.serverSettings.updatesStatusStale)

            // 7-8: Delayed auto=true broadcast arrives -> MUST keep auto=false & stale=true, trigger GET #5, 0 extra PUTs!
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(baseAutoOn), expectedHubGen = gen)
            runCurrent()
            assertEquals("Delayed auto=true replay after failed action preflight must trigger GET #5 ($hubId)", 5, gets)
            assertTrue("Delayed auto=true replay must NOT clear stale ($hubId)", c.state.value.serverSettings.updatesStatusStale)
            assertEquals("Displayed auto must remain false ($hubId)", false, c.state.value.serverSettings.updateStatus?.auto)
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            runCurrent()
            assertEquals("No extra auto-update PUT allowed until GET #4 completes ($hubId)", 1, writes)
            get4Gate.complete(baseAutoOff)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
        }
        val r91ControlledStart = epochARev8.copy(
            auto = false,
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                revision = 5,
            ),
        )
        val r91ControlledCancel = r91ControlledStart.copy(state = "downloading", canCancel = true)
        verifyFailedActionAfterPreflightReconcilesAutoWriteGuard("hub-r91-start-ctrl", r91ControlledStart, testCancel = false)
        verifyFailedActionAfterPreflightReconcilesAutoWriteGuard("hub-r91-start-epochless", epochlessEligible, testCancel = false)
        verifyFailedActionAfterPreflightReconcilesAutoWriteGuard("hub-r91-cancel-ctrl", r91ControlledCancel, testCancel = true)

        // (14) Round 92 P2-1: Aborted Cancel (epochless downloading preflight invalidated by available broadcast) +
        //      failed forced reconciliation GET publishing safePreflight (auto=false) -> replaying earlier
        //      downloading auto=true broadcast MUST stay stale, keep auto=false, trigger GET, and allow 0 extra PUTs!
        run {
            val epochlessDlOff = epochlessEligible.copy(state = "downloading", canCancel = true, auto = false)
            val epochlessDlOn = epochlessDlOff.copy(auto = true)
            val epochlessAvail = epochlessEligible.copy(state = "available", canCancel = false, auto = true)
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r92-p21", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val preflightGate = CompletableDeferred<HubUpdateStatus>()
            val postReplayGetGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var writes = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1, 2 -> epochlessDlOff
                    3 -> preflightGate.await() // Cancel preflight
                    4 -> throw java.io.IOException("forced reconciliation failed")
                    else -> postReplayGetGate.await()
                }
            }
            api.settingsResult = { auto ->
                writes += 1
                epochlessDlOff.copy(auto = auto == true)
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            // Start Cancel; deliver available/canCancel=false while preflight is suspended:
            c.cancelServerUpdate(expectedHubGen = gen)
            runCurrent()
            assertEquals(3, gets)
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessAvail), expectedHubGen = gen)
            // Complete preflight with auto=false -> Cancel aborted, forced GET #4 fails, safePreflight auto=false published:
            preflightGate.complete(epochlessDlOff)
            advanceUntilIdle()
            assertEquals(4, gets)
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
            assertTrue(c.state.value.serverSettings.updatesStatusStale)
            // Replay earlier downloading auto=true -> MUST trigger GET #5, keep stale & auto=false, 0 extra PUTs!
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(epochlessDlOn), expectedHubGen = gen)
            runCurrent()
            assertEquals("Replaying downloading auto=true after aborted Cancel safePreflight must start GET #5", 5, gets)
            assertTrue(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            runCurrent()
            assertEquals("No extra PUT allowed until GET #4 completes", 1, writes)
            postReplayGetGate.complete(epochlessDlOff)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
        }

        // (15) Round 92 P2-2: Refresh returning A rev 5 auto=false hits residual commit conflict (delayed A rev 5
        //      auto=true broadcast injected right before commit lock) -> publishes auto=false, stale=true ->
        //      subsequent identical A rev 5 auto=true replay MUST start authoritative GET #3 and block extra PUTs!
        run {
            val a5Off = epochARev8.copy(
                auto = false,
                upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                    epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                    revision = 5,
                ),
            )
            val a5On = a5Off.copy(auto = true)
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r92-p22", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val postReplayGetGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var writes = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1, 2, 3 -> a5Off // initial refresh, auto preflight, then another client turned auto=false
                    else -> postReplayGetGate.await()
                }
            }
            api.settingsResult = { auto ->
                writes += 1
                a5Off.copy(auto = auto == true)
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            // Refresh returns A rev 5 auto=false; inject delayed A rev 5 auto=true right before commit lock:
            c.beforeServerUpdateRefreshCommitLockForTest = {
                c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a5On), expectedHubGen = gen)
            }
            try {
                c.refreshServerUpdates(expectedHubGen = gen)
                advanceUntilIdle()
            } finally {
                c.beforeServerUpdateRefreshCommitLockForTest = null
            }
            assertEquals(3, gets)
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
            assertTrue(c.state.value.serverSettings.updatesStatusStale)
            // Replay A rev 5 auto=true again -> MUST start GET #4, stay stale, keep auto=false, 0 extra PUTs!
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a5On), expectedHubGen = gen)
            runCurrent()
            assertEquals("Replaying A rev 5 auto=true after conflicted refresh commit must start GET #4", 4, gets)
            assertTrue(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            runCurrent()
            assertEquals("No extra PUT allowed until GET #3 completes", 1, writes)
            postReplayGetGate.complete(a5Off)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
        }

        // (16) Round 93 P2-1a + Round 94 P2-1: Failed Refresh reconciliation (IOException OR 404 HubUpdatesUnsupported)
        //      after GET #2 returned auto=false (while parallel history suspended and delayed auto=true broadcast arrived) ->
        //      replaying auto=true MUST start GET #4, keep stale=true (and not restore updatesSupported=true on 404),
        //      and execute 0 extra PUTs (both controlled-epoch and epochless)!
        suspend fun verifyFailedRefreshAutoDisagreementRequiresRecovery(
            hubId: String,
            baseOff: HubUpdateStatus,
            reconcileError: Throwable = java.io.IOException("reconciliation GET #3 failed"),
        ) {
            val baseOn = baseOff.copy(auto = true)
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope(hubId, "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val history2Gate = CompletableDeferred<List<HubUpdateRecord>>()
            val get4Gate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var histCalls = 0
            var writes = 0
            api.statusResult = {
                gets += 1
                when (gets) {
                    1, 2, 3 -> baseOff // initial refresh, auto preflight, then another client turned auto=false
                    4 -> throw reconcileError
                    else -> get4Gate.await()
                }
            }
            api.historyResult = {
                histCalls += 1
                if (histCalls == 2) history2Gate.await() else emptyList()
            }
            api.settingsResult = { auto ->
                writes += 1
                baseOff.copy(auto = auto == true)
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            // Refresh GET #3 returns auto=false while parallel history #2 suspends:
            c.refreshServerUpdates(expectedHubGen = gen)
            runCurrent()
            assertEquals(3, gets)
            assertEquals(2, histCalls)
            // Deliver delayed auto=true broadcast while history is pending, then release history -> GET #4 fails/404s:
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(baseOn), expectedHubGen = gen)
            history2Gate.complete(emptyList())
            advanceUntilIdle()
            assertEquals(4, gets)
            if (reconcileError is HubUpdatesUnsupported) {
                assertFalse(c.state.value.serverSettings.updatesSupported)
                assertNull(c.state.value.serverSettings.updateStatus)
            } else {
                assertTrue(c.state.value.serverSettings.updatesStatusStale)
            }
            // Replay auto=true -> MUST start GET #5, keep stale=true, and refuse toggle (0 extra PUTs)!
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(baseOn), expectedHubGen = gen)
            runCurrent()
            assertEquals("Replaying auto=true after failed/404 Refresh auto disagreement must start GET #5 ($hubId)", 5, gets)
            assertTrue("Stale must remain true until GET #4 completes ($hubId)", c.state.value.serverSettings.updatesStatusStale)
            if (reconcileError is HubUpdatesUnsupported) {
                assertFalse("Replaying old auto=true anchor must not restore updatesSupported=true before GET #4 ($hubId)", c.state.value.serverSettings.updatesSupported)
            }
            c.setServerAutoUpdate(false, expectedHubGen = gen)
            runCurrent()
            assertEquals("No extra PUT allowed until GET #4 completes ($hubId)", 1, writes)
            get4Gate.complete(baseOff)
            advanceUntilIdle()
            assertTrue(c.state.value.serverSettings.updatesSupported)
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
        }

        // (17) Round 93 P2-1b: Cancelled Check whose status returned auto=false while history was pending ->
        //      reopen refresh fails -> replaying auto=true MUST start GET #3, keep stale=true, and execute 0 extra PUTs!
        suspend fun verifyCancelledCheckAutoDisagreementRequiresRecovery(hubId: String, baseOff: HubUpdateStatus) {
            val baseOn = baseOff.copy(auto = true)
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope(hubId, "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val checkHistoryGate = CompletableDeferred<List<HubUpdateRecord>>()
            val get3Gate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var histCalls = 0
            var writes = 0
            api.statusResult = {
                gets += 1
                when (gets) {
                    1, 2 -> baseOff
                    3 -> throw java.io.IOException("reopen refresh failed")
                    else -> get3Gate.await()
                }
            }
            api.checkResult = { _ -> baseOff }
            api.historyResult = {
                histCalls += 1
                if (histCalls == 2) checkHistoryGate.await() else emptyList()
            }
            api.settingsResult = { auto ->
                writes += 1
                baseOff.copy(auto = auto == true)
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            // Start Check: check() returns auto=false immediately while parallel history suspends:
            c.checkServerUpdates(expectedHubGen = gen)
            runCurrent()
            assertEquals(2, histCalls)
            // Cancel Check before history finishes, then reopen refresh fails:
            c.stopServerUpdateCheck(expectedHubGen = gen)
            advanceUntilIdle()
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(3, gets)
            assertTrue(c.state.value.serverSettings.updatesStatusStale)
            // Replay auto=true -> MUST start GET #4, keep stale=true, and refuse toggle off (0 extra PUTs)!
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(baseOn), expectedHubGen = gen)
            runCurrent()
            assertEquals("Replaying auto=true after cancelled Check auto disagreement must start GET #4 ($hubId)", 4, gets)
            assertTrue("Stale must remain true until GET #3 completes ($hubId)", c.state.value.serverSettings.updatesStatusStale)
            c.setServerAutoUpdate(false, expectedHubGen = gen)
            runCurrent()
            assertEquals("No extra PUT allowed until GET #3 completes ($hubId)", 1, writes)
            get3Gate.complete(baseOff)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
        }

        val r93CtrlOff = epochARev8.copy(
            auto = false,
            upgrade = persona.core.contracts.generated.HubUpgradeStatus(
                epoch = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a"),
                revision = 5,
            ),
        )
        verifyFailedRefreshAutoDisagreementRequiresRecovery("hub-r93-refresh-ctrl", r93CtrlOff)
        verifyFailedRefreshAutoDisagreementRequiresRecovery("hub-r93-refresh-epochless", epochlessEligible)
        verifyFailedRefreshAutoDisagreementRequiresRecovery("hub-r94-refresh-404-ctrl", r93CtrlOff, HubUpdatesUnsupported())
        verifyFailedRefreshAutoDisagreementRequiresRecovery("hub-r94-refresh-404-epochless", epochlessEligible, HubUpdatesUnsupported())
        verifyCancelledCheckAutoDisagreementRequiresRecovery("hub-r93-check-ctrl", r93CtrlOff)
        verifyCancelledCheckAutoDisagreementRequiresRecovery("hub-r93-check-epochless", epochlessEligible)

        // (18) Round 94 P2-2: Buffered Install 409 carrying auto=false (disagreeing with A5 auto=true anchor) +
        //      failed forced reconciliation GET -> replaying A5 checking auto=true MUST stay stale, trigger GET #4,
        //      and refuse extra PUTs!
        run {
            val a5CompatOn = r93CtrlOff.copy(
                auto = true,
                state = "available",
                canUpdate = true,
                upgrade = r93CtrlOff.upgrade?.copy(
                    risk = persona.core.contracts.generated.HubUpgradeRisk.ClientCompatWarning,
                ),
            )
            val a5CheckingOn = a5CompatOn.copy(state = "checking")
            val a5Compat409Off = a5CompatOn.copy(
                auto = false,
                confirmClientCompat = "tok-r94-compat",
            )
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r94-409-auto", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val startGate = CompletableDeferred<HubUpdateStatus>()
            val get4Gate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var writes = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1, 2 -> r93CtrlOff.copy(upgrade = a5CompatOn.upgrade)
                    3 -> a5CompatOn // Install preflight
                    4 -> throw java.io.IOException("forced reconciliation after 409 failed")
                    else -> get4Gate.await()
                }
            }
            api.settingsResult = { auto ->
                writes += 1
                a5CompatOn.copy(auto = auto == true)
            }
            api.startResult = { _, _ -> startGate.await() }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            // Start Install: preflight GET #3 returns A5 auto=true, POST suspends:
            c.startServerUpdate(now = true, expectedHubGen = gen)
            runCurrent()
            assertEquals(3, gets)
            // Buffer A5 checking auto=true push while POST is outstanding, then throw structured 409 with auto=false:
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a5CheckingOn), expectedHubGen = gen)
            startGate.completeExceptionally(HubUpdateConflictException(a5Compat409Off))
            advanceUntilIdle()
            assertEquals(4, gets)
            assertTrue("Failed reconciliation after buffered 409 must leave stale=true", c.state.value.serverSettings.updatesStatusStale)
            // Replay A5 checking auto=true -> MUST NOT clear stale; MUST trigger GET #5 and refuse PUT!
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a5CheckingOn), expectedHubGen = gen)
            runCurrent()
            assertEquals("Replaying A5 checking auto=true after buffered 409 auto disagreement must start GET #5", 5, gets)
            assertTrue("Stale must remain true until GET #4 completes", c.state.value.serverSettings.updatesStatusStale)
            c.setServerAutoUpdate(false, expectedHubGen = gen)
            runCurrent()
            assertEquals("No extra PUT allowed before GET #4 completes", 1, writes)
            get4Gate.complete(a5Compat409Off)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
        }

        // (19) Round 94 P2-3: Redacted epochless broadcast (omitting latest.notes present in HTTP GET/PUT) MUST NOT
        //      evade historical replay protection or silently flip auto back to false without HTTP reconciliation!
        run {
            val fullRelease = epochlessEligible.latest!!.copy(notes = "Detailed private release notes")
            val redactedRelease = fullRelease.copy(notes = "")
            val fullOff = epochlessEligible.copy(auto = false, latest = fullRelease)
            val fullOn = fullOff.copy(auto = true)
            val redactedOff = fullOff.copy(latest = redactedRelease)
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r94-redacted-epochless", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val get2Gate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                if (gets <= 2) fullOff else get2Gate.await()
            }
            api.settingsResult = { auto -> fullOff.copy(auto = auto == true) }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            // Deliver delayed redacted auto=false broadcast (notes stripped):
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(redactedOff), expectedHubGen = gen)
            runCurrent()
            assertEquals("Delayed redacted epochless broadcast must NOT flip displayed auto to false", true, c.state.value.serverSettings.updateStatus?.auto)
            assertTrue("Delayed redacted epochless broadcast must mark stale", c.state.value.serverSettings.updatesStatusStale)
            assertEquals("Delayed redacted epochless broadcast must trigger authoritative GET #3", 3, gets)
            get2Gate.complete(fullOn)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
        }

        // (20) Round 94 P2-4: Definitive HTTP 429 failure after preflight reconciled auto=true -> auto=false MUST
        //      publish auto=false with updatesStatusStale=false AND leave NO invisible mutation block (user's next
        //      setServerAutoUpdate(true) immediately dispatches PUT #2), while stale auto=true replay still reconciles!
        suspend fun verifyDefinitive429AfterPreflightAutoReconcileLeavesNoHiddenBlock(
            hubId: String,
            testCancel: Boolean,
        ) {
            val baseOff = if (testCancel) {
                r93CtrlOff.copy(state = "downloading", canCancel = true, canUpdate = true)
            } else {
                r93CtrlOff.copy(state = "available", canCancel = false, canUpdate = true)
            }
            val baseOn = baseOff.copy(auto = true)
            val rateLimited429 = persona.core.hub.HubFailure(
                kind = persona.core.hub.HubError.Server,
                message = "Too many requests",
                status = 429,
            )
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope(hubId, "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            var gets = 0
            var writes = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                baseOff
            }
            api.settingsResult = { auto ->
                writes += 1
                baseOff.copy(auto = auto == true)
            }
            api.startResult = { _, _ -> throw rateLimited429 }
            api.cancelResult = { throw rateLimited429 }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            assertEquals(1, writes)
            // Trigger Install or Cancel: preflight reconciles auto=false, action fails definitively with HTTP 429:
            if (testCancel) {
                c.cancelServerUpdate(expectedHubGen = gen)
            } else {
                c.startServerUpdate(now = true, expectedHubGen = gen)
            }
            advanceUntilIdle()
            assertEquals(3, gets)
            assertEquals("Published status must reflect reconciled preflight auto=false ($hubId)", false, c.state.value.serverSettings.updateStatus?.auto)
            assertFalse("Definitive 429 failure after reconciled preflight must keep updatesStatusStale=false ($hubId)", c.state.value.serverSettings.updatesStatusStale)
            // User re-enables auto-update: MUST dispatch PUT #2 directly (NOT silently abort with 0 PUTs)!
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals("User toggle after definitive 429 must dispatch PUT #2 ($hubId)", 2, writes)
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            // And replaying opposite-polarity baseOff still requires HTTP GET #5:
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(baseOff), expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(5, gets)
            // Verify stale replay of baseOn right after 429 (before toggling) also reconciles:
            val c2 = SpatialAppController(scope = TestScope(dispatcher))
            c2.installLiveTransportsForTest(HubScope("$hubId-replay", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen2 = c2.currentLifecycleGenForTest()
            val api2 = FakeHubUpdates()
            c2.hubUpdatesOverrideForTest = api2
            val get3Gate2 = CompletableDeferred<HubUpdateStatus>()
            var gets2 = 0
            api2.historyResult = { emptyList() }
            api2.statusResult = {
                gets2 += 1
                when (gets2) {
                    1, 2, 3 -> baseOff
                    else -> get3Gate2.await()
                }
            }
            api2.settingsResult = { auto -> baseOff.copy(auto = auto == true) }
            api2.startResult = { _, _ -> throw rateLimited429 }
            api2.cancelResult = { throw rateLimited429 }
            c2.refreshServerUpdates(expectedHubGen = gen2)
            advanceUntilIdle()
            c2.setServerAutoUpdate(true, expectedHubGen = gen2)
            advanceUntilIdle()
            if (testCancel) c2.cancelServerUpdate(expectedHubGen = gen2) else c2.startServerUpdate(now = true, expectedHubGen = gen2)
            advanceUntilIdle()
            assertEquals(false, c2.state.value.serverSettings.updateStatus?.auto)
            assertFalse(c2.state.value.serverSettings.updatesStatusStale)
            c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(baseOn), expectedHubGen = gen2)
            runCurrent()
            assertEquals("Replaying old auto=true after 429-reconciled auto=false must still trigger GET #4 ($hubId)", 4, gets2)
            assertTrue(c2.state.value.serverSettings.updatesStatusStale)
            get3Gate2.complete(baseOff)
            advanceUntilIdle()
            assertFalse(c2.state.value.serverSettings.updatesStatusStale)
            assertEquals(false, c2.state.value.serverSettings.updateStatus?.auto)
        }
        verifyDefinitive429AfterPreflightAutoReconcileLeavesNoHiddenBlock("hub-r94-429-install", testCancel = false)
        verifyDefinitive429AfterPreflightAutoReconcileLeavesNoHiddenBlock("hub-r94-429-cancel", testCancel = true)
    }

    @Test
    fun round95HardeningCoversRouteFencingSourceBindingAsyncCheckRedactedCompatAndPartialPrefs() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val rel = persona.core.contracts.api.HubRelease(version = "1.45.0", build = 4500L, newer = true)
        val epochA = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a-r95")
        val candId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r95")
        val a5Off = HubUpdateStatus(
            version = "1.44.0",
            build = 4400L,
            channel = "release",
            source = "release",
            canUpdate = true,
            auto = false,
            state = "available",
            latest = rel,
            upgrade = HubUpgradeStatus(epoch = epochA, revision = 5, candidateId = candId),
        )
        val a5On = a5Off.copy(auto = true)
        val a6Off = a5Off.copy(upgrade = a5Off.upgrade!!.copy(revision = 6))
        val a6On = a6Off.copy(auto = true)
        val epochlessOff = a5Off.copy(upgrade = null)
        val epochlessOn = epochlessOff.copy(auto = true)

        // (21) Round 94 P1: Route change before dispatch fences Install, Cancel, and Auto-Update with 0 mutation calls
        //      and marks updatesStatusStale=true + hub_err_transport; route change AFTER dispatch marks
        //      settings_err_uncertain (+ arms pendingAmbiguousAutoWriteBlockSeq for interrupted AutoWrite).
        run {
            // (21a) Route change between preflight and dispatch aborts Start, Cancel, and AutoWrite with 0 dispatches:
            val cStart = SpatialAppController(scope = TestScope(dispatcher))
            cStart.installLiveTransportsForTest(HubScope("hub-r95-route-start", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val genStart = cStart.currentLifecycleGenForTest()
            val apiStart = FakeHubUpdates()
            cStart.hubUpdatesOverrideForTest = apiStart
            apiStart.historyResult = { emptyList() }
            apiStart.statusResult = { a5Off }
            cStart.refreshServerUpdates(expectedHubGen = genStart)
            advanceUntilIdle()
            cStart.beforeServerUpdateStartDispatchForTest = {
                cStart.simulateServerSettingsRouteChangeForTest(genStart)
            }
            cStart.startServerUpdate(now = true, expectedHubGen = genStart)
            advanceUntilIdle()
            assertEquals("Route change before Start dispatch must execute 0 start calls", 0, apiStart.startCalls.size)
            assertTrue(cStart.state.value.serverSettings.updatesStatusStale)
            assertEquals("hub_err_transport", cStart.state.value.serverSettings.updatesError)

            val cCancel = SpatialAppController(scope = TestScope(dispatcher))
            cCancel.installLiveTransportsForTest(HubScope("hub-r95-route-cancel", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val genCancel = cCancel.currentLifecycleGenForTest()
            val apiCancel = FakeHubUpdates()
            cCancel.hubUpdatesOverrideForTest = apiCancel
            apiCancel.historyResult = { emptyList() }
            apiCancel.statusResult = { a5Off.copy(state = "downloading", canCancel = true) }
            cCancel.refreshServerUpdates(expectedHubGen = genCancel)
            advanceUntilIdle()
            cCancel.beforeServerUpdateCancelDispatchForTest = {
                cCancel.simulateServerSettingsRouteChangeForTest(genCancel)
            }
            cCancel.cancelServerUpdate(expectedHubGen = genCancel)
            advanceUntilIdle()
            assertEquals("Route change before Cancel dispatch must execute 0 cancel calls", 0, apiCancel.cancelCalls)
            assertTrue(cCancel.state.value.serverSettings.updatesStatusStale)
            assertEquals("hub_err_transport", cCancel.state.value.serverSettings.updatesError)

            val cAuto = SpatialAppController(scope = TestScope(dispatcher))
            cAuto.installLiveTransportsForTest(HubScope("hub-r95-route-auto", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val genAuto = cAuto.currentLifecycleGenForTest()
            val apiAuto = FakeHubUpdates()
            cAuto.hubUpdatesOverrideForTest = apiAuto
            var autoPuts = 0
            apiAuto.historyResult = { emptyList() }
            apiAuto.statusResult = { a5Off }
            apiAuto.settingsResult = { auto ->
                autoPuts += 1
                a5Off.copy(auto = auto == true)
            }
            cAuto.refreshServerUpdates(expectedHubGen = genAuto)
            advanceUntilIdle()
            cAuto.beforeServerUpdateAutoDispatchForTest = {
                cAuto.simulateServerSettingsRouteChangeForTest(genAuto)
            }
            cAuto.setServerAutoUpdate(true, expectedHubGen = genAuto, expectedSource = "release")
            advanceUntilIdle()
            assertEquals("Route change before AutoWrite dispatch must execute 0 PUTs", 0, autoPuts)
            assertTrue(cAuto.state.value.serverSettings.updatesStatusStale)
            assertEquals("hub_err_transport", cAuto.state.value.serverSettings.updatesError)

            // (21b) Route change AFTER AutoWrite dispatch marks settings_err_uncertain AND arms ambiguous-write barrier
            //       so replaying A5 auto=false cannot clear stale without authoritative GET!
            val cMid = SpatialAppController(scope = TestScope(dispatcher))
            cMid.installLiveTransportsForTest(HubScope("hub-r95-route-midput", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val genMid = cMid.currentLifecycleGenForTest()
            val apiMid = FakeHubUpdates()
            cMid.hubUpdatesOverrideForTest = apiMid
            val putGate = CompletableDeferred<HubUpdateStatus>()
            val recoveryGate = CompletableDeferred<HubUpdateStatus>()
            var midGets = 0
            var midPuts = 0
            apiMid.historyResult = { emptyList() }
            apiMid.statusResult = {
                midGets += 1
                if (midGets <= 2) a5Off else recoveryGate.await()
            }
            apiMid.settingsResult = { _ ->
                midPuts += 1
                putGate.await()
            }
            cMid.refreshServerUpdates(expectedHubGen = genMid)
            advanceUntilIdle()
            cMid.setServerAutoUpdate(true, expectedHubGen = genMid, expectedSource = "release")
            runCurrent()
            assertEquals(1, midPuts)
            // Route changes while PUT is in flight:
            cMid.simulateServerSettingsRouteChangeForTest(genMid)
            advanceUntilIdle()
            assertTrue(cMid.state.value.serverSettings.updatesStatusStale)
            assertEquals("settings_err_uncertain", cMid.state.value.serverSettings.updatesError)
            // Replaying pre-write A5 auto=false MUST stay stale and trigger authoritative GET #3:
            cMid.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a5Off), expectedHubGen = genMid)
            runCurrent()
            assertEquals(3, midGets)
            assertTrue(cMid.state.value.serverSettings.updatesStatusStale)
            recoveryGate.complete(a5On)
            advanceUntilIdle()
            assertFalse(cMid.state.value.serverSettings.updatesStatusStale)
            assertEquals(true, cMid.state.value.serverSettings.updateStatus?.auto)
        }

        // (22) Round 94 P2-1: Idle opposite-auto broadcast whose recovery GET fails with IOException OR 404 retains
        //      pendingAmbiguousAutoWriteBlockSeq so replaying the old anchor stays stale, triggers GET, and allows 0 extra PUTs.
        suspend fun verifyIdleConflictingBroadcastFailedRecoveryRetainsBarrier(
            hubId: String,
            baseOff: HubUpdateStatus,
            recoveryError: Throwable,
        ) {
            val baseOn = baseOff.copy(auto = true)
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope(hubId, "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val postReplayGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var puts = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1, 2 -> baseOff
                    3 -> throw recoveryError
                    else -> postReplayGate.await()
                }
            }
            api.settingsResult = { auto ->
                puts += 1
                baseOff.copy(auto = auto == true)
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            assertEquals(1, puts)
            // Idle opposite-auto broadcast triggers recovery GET #3 which fails / 404s:
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(baseOff), expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(3, gets)
            // Replaying old anchor baseOn MUST NOT clear stale or restore updatesSupported; MUST trigger GET #4 & 0 extra PUTs!
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(baseOn), expectedHubGen = gen)
            runCurrent()
            assertEquals("Replaying old anchor after failed idle conflict recovery must start GET #4 ($hubId)", 4, gets)
            assertTrue("Stale must stay true until GET #4 finishes ($hubId)", c.state.value.serverSettings.updatesStatusStale)
            c.setServerAutoUpdate(false, expectedHubGen = gen)
            runCurrent()
            assertEquals("No extra PUT allowed before GET #4 completes ($hubId)", 1, puts)
            postReplayGate.complete(baseOff)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
        }
        verifyIdleConflictingBroadcastFailedRecoveryRetainsBarrier("hub-r95-p21-ctrl-io", a5Off, java.io.IOException("recovery drop"))
        verifyIdleConflictingBroadcastFailedRecoveryRetainsBarrier("hub-r95-p21-ctrl-404", a5Off, HubUpdatesUnsupported())
        verifyIdleConflictingBroadcastFailedRecoveryRetainsBarrier("hub-r95-p21-epochless-io", epochlessOff, java.io.IOException("recovery drop"))

        // (23) Round 94 P2-2: PUT A5 auto=true -> authoritative refresh GET returns A6 auto=false (higher revision!) ->
        //      delayed A6 auto=true broadcast MUST mark stale and trigger authoritative GET instead of flipping toggle back to true!
        run {
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r95-p22-rev-advance", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val replayGetGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1, 2 -> a5Off
                    3 -> a6Off // revision advanced to A6 with auto=false
                    else -> replayGetGate.await()
                }
            }
            api.settingsResult = { auto -> a5Off.copy(auto = auto == true) }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            // Refresh observes higher controlled revision A6 auto=false:
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(3, gets)
            assertEquals(6, c.state.value.serverSettings.updateStatus?.upgrade?.revision)
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
            // Delayed same-revision A6 auto=true broadcast MUST NOT flip toggle to true; MUST trigger GET #4!
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a6On), expectedHubGen = gen)
            runCurrent()
            assertEquals("Delayed A6 auto=true broadcast must NOT revert auto=false", false, c.state.value.serverSettings.updateStatus?.auto)
            assertTrue("Delayed A6 auto=true broadcast must mark stale", c.state.value.serverSettings.updatesStatusStale)
            assertEquals("Delayed A6 auto=true broadcast must trigger GET #4", 4, gets)
            replayGetGate.complete(a6Off)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
        }

        // (24) Round 94 P2-3: Silent release -> web-dev source switch by another client -> setServerAutoUpdate(true)
        //      preflight detects web-dev, aborts with 0 PUTs, publishes web-dev status + server_update_source_changed;
        //      AND SpatialServerSettingsModel.isDevelopmentUpdateSource distinguishes web-dev vs release.
        run {
            val webDevOff = a5Off.copy(
                source = "web-dev",
                development = persona.core.contracts.api.HubUpdateDevelopment(configured = true, branch = "main"),
            )
            assertFalse(SpatialServerSettingsModel.isDevelopmentUpdateSource(a5Off))
            assertTrue(SpatialServerSettingsModel.isDevelopmentUpdateSource(webDevOff))
            assertEquals("release", SpatialServerSettingsModel.effectiveUpdateSource(a5Off))
            assertEquals("web-dev", SpatialServerSettingsModel.effectiveUpdateSource(webDevOff))

            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r95-p23-source", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            var gets = 0
            var puts = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                if (gets == 1) a5Off else webDevOff
            }
            api.settingsResult = { auto ->
                puts += 1
                webDevOff.copy(auto = auto == true)
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals("release", SpatialServerSettingsModel.effectiveUpdateSource(c.state.value.serverSettings.updateStatus))
            // User clicks toggle thinking it is release; another client already switched source to web-dev:
            c.setServerAutoUpdate(true, expectedHubGen = gen, expectedSource = "release")
            advanceUntilIdle()
            assertEquals("Source switch detected in preflight must execute 0 PUTs", 0, puts)
            assertEquals("web-dev", SpatialServerSettingsModel.effectiveUpdateSource(c.state.value.serverSettings.updateStatus))
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
            assertEquals("server_update_source_changed", c.state.value.serverSettings.updatesError)
            assertFalse(c.state.value.serverSettings.updatesStatusStale)

            // Stale UI callback passing expectedSource="release" after UI already moved to web-dev also rejects cleanly:
            c.setServerAutoUpdate(true, expectedHubGen = gen, expectedSource = "release")
            advanceUntilIdle()
            assertEquals(0, puts)
            assertEquals("server_update_source_changed", c.state.value.serverSettings.updatesError)
        }

        // (25) Round 94 P2-4 + Round 97 P2: PUT auto=false -> checkServerUpdates() returns 15s server-cached
        //      snapshot with auto=true -> MUST NOT commit cached auto=true directly; MUST force fresh live
        //      api.status() GET, AND a genuine A5 auto=true push arriving while that live GET is suspended
        //      MUST NOT be deduplicated against the unconfirmed cached Check baseline!
        run {
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r95-p24-cached-check", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val liveRecheckGate = CompletableDeferred<HubUpdateStatus>()
            val postPushGet4Gate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1, 2 -> a5On // initial refresh + preflight before PUT auto=false
                    3 -> liveRecheckGate.await() // forced live GET after cached check contradicted auto=false
                    else -> postPushGet4Gate.await() // follow-up GET after genuine auto=true push during GET #3
                }
            }
            api.settingsResult = { auto -> a5On.copy(auto = auto == true) }
            api.checkResult = { _ -> a5On } // stale 15s server-cached check snapshot still carrying auto=true!
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.setServerAutoUpdate(false, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
            assertEquals(2, gets)
            c.checkServerUpdates(expectedHubGen = gen)
            runCurrent()
            assertEquals("Auto-contradicting async check must force live GET #3 instead of committing auto=true", 3, gets)
            assertEquals("UI must NOT flash cached auto=true while live recheck runs", false, c.state.value.serverSettings.updateStatus?.auto)
            // Genuine opposite-auto A5 auto=true push arrives while GET #3 is suspended; GET #3 returns pre-push auto=false:
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a5On), expectedHubGen = gen)
            liveRecheckGate.complete(a5Off)
            runCurrent()
            assertEquals("Genuine A5 auto=true push during suspended GET #3 must NOT be deduped; must trigger GET #4", 4, gets)
            postPushGet4Gate.complete(a5On)
            advanceUntilIdle()
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
        }

        // (26) Round 94 P2-5: Ordinary install in downloading (auto=false) receives redacted HubUpdateEvent
        //      (available + ClientCompatWarning + confirmClientCompat=null + affectedClients=null, redacted=true) ->
        //      MUST mark updatesStatusStale=true and immediately trigger authorized api.status() GET arming
        //      pendingCompatConfirmStatus with token & affectedClients!
        run {
            val downloadingOff = a5Off.copy(state = "downloading", canCancel = true)
            val redactedCompatWarn = a5Off.copy(
                state = "available",
                canUpdate = true,
                confirmClientCompat = null,
                upgrade = HubUpgradeStatus(
                    epoch = epochA,
                    revision = 6,
                    candidateId = candId,
                    risk = HubUpgradeRisk.ClientCompatWarning,
                    newlyIncompatibleCount = 1,
                    affectedClients = null,
                ),
            )
            val authorizedCompatWarn = redactedCompatWarn.copy(
                confirmClientCompat = "tok-r95-redacted-compat",
                upgrade = redactedCompatWarn.upgrade!!.copy(
                    affectedClients = listOf(
                        persona.core.contracts.generated.HubUpgradeClient(
                            name = "Studio iPhone",
                            online = true,
                            previouslyIncompatible = false,
                        ),
                    ),
                ),
            )
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r95-p25-redacted-compat", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val authRefreshGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                if (gets == 1) downloadingOff else authRefreshGate.await()
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals("downloading", c.state.value.serverSettings.updateStatus?.state)
            assertEquals(1, gets)
            // Deliver redacted mid-install client_compat_warning push:
            c.applyServerEventForTest(
                persona.core.contracts.HubUpdateEvent(update = redactedCompatWarn, redacted = true),
                expectedHubGen = gen,
            )
            runCurrent()
            assertEquals("Redacted client_compat_warning push must immediately trigger authorized GET #2", 2, gets)
            assertTrue("Ordinary Install button must be disabled (updatesStatusStale=true) while fetching compat token", c.state.value.serverSettings.updatesStatusStale)
            assertNull(c.state.value.serverSettings.pendingCompatConfirmStatus)
            authRefreshGate.complete(authorizedCompatWarn)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(
                "tok-r95-redacted-compat",
                c.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat,
            )
            assertEquals(
                1,
                c.state.value.serverSettings.pendingCompatConfirmStatus?.upgrade?.affectedClients?.size,
            )
        }

        // (27) Round 94 P2-6: Partial PUT /api/v1/devices/{id}/prefs sends ONLY edited field(s) so a route-interrupted
        //      input=false write + Retry reading stale pre-commit input=true + editing done=Off NEVER overwrites input!
        run {
            val doneOnlyPayload = SpatialServerSettingsModel.partialNotificationPrefsPayload(
                input = null,
                done = DoneNotification.Off,
            )
            assertEquals(setOf("done"), doneOnlyPayload.keys)
            assertEquals("off", doneOnlyPayload["done"]?.toString()?.trim('"'))
            val inputOnlyPayload = SpatialServerSettingsModel.partialNotificationPrefsPayload(
                input = false,
                done = null,
            )
            assertEquals(setOf("input"), inputOnlyPayload.keys)

            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r95-p26-partial-prefs", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val devApi = FakeDeviceSettings()
            c.deviceSettingsOverrideForTest = devApi
            val initialPrefs = DeviceNotificationPreferences(
                input = true,
                done = DoneNotification.Always,
                quiet = QuietHours(enabled = false, start = "22:00", end = "08:00"),
            )
            var serverInput = true
            var serverDone = DoneNotification.Always
            val firstSaveGate = CompletableDeferred<DeviceNotificationPreferences>()
            val partialCalls = mutableListOf<Pair<Boolean?, DoneNotification?>>()
            var prefsReads = 0
            devApi.prefsResult = {
                prefsReads += 1
                // Retry read returns stale pre-commit input=true even though interrupted write already persisted input=false:
                initialPrefs.copy(input = true, done = serverDone)
            }
            devApi.lowDistResult = { false }
            c.savePartialNotificationPrefsOverrideForTest = { input, done ->
                partialCalls += input to done
                if (partialCalls.size == 1) {
                    // Server actually applies input=false, then client route drops before response returns:
                    serverInput = input ?: serverInput
                    firstSaveGate.await()
                } else {
                    input?.let { serverInput = it }
                    done?.let { serverDone = it }
                    initialPrefs.copy(input = serverInput, done = serverDone)
                }
            }
            c.refreshServerNotifications(expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(true, c.state.value.serverSettings.devicePrefs?.input)
            // Step 1: Turn input=false; route changes before HTTP response arrives:
            c.updateServerNotificationPrefs(input = false, expectedHubGen = gen)
            runCurrent()
            assertEquals(listOf(false to null), partialCalls)
            c.simulateServerSettingsRouteChangeForTest(gen)
            advanceUntilIdle()
            assertTrue(c.state.value.serverSettings.devicePrefsFetchFailed)
            // Step 2: Retry reads stale pre-commit input=true:
            c.refreshServerNotifications(expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(2, prefsReads)
            assertEquals(true, c.state.value.serverSettings.devicePrefs?.input)
            // Step 3: Edit ONLY done=Off -> partial PUT sends (input=null, done=Off) and preserves server's input=false!
            c.updateServerNotificationPrefs(done = DoneNotification.Off, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(listOf(false to null, null to DoneNotification.Off), partialCalls)
            assertEquals("Partial PUT for done=Off must NOT overwrite server's input=false back to true", false, serverInput)
            assertEquals(DoneNotification.Off, serverDone)
            assertEquals(false, c.state.value.serverSettings.devicePrefs?.input)
            assertEquals(DoneNotification.Off, c.state.value.serverSettings.devicePrefs?.done)
        }
    }

    @Test
    fun round96HardeningCoversObsoleteRoutePreflightCachedCheckBarrierBufferedOppositeAutoAndDeferredRedactedCompat() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val rel = persona.core.contracts.api.HubRelease(version = "1.46.0", build = 4600L, newer = true)
        val epochA = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a-r96")
        val epochB = persona.core.contracts.generated.HubUpgradeEpoch("epoch-b-r96")
        val candId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r96")
        val a5Off = HubUpdateStatus(
            version = "1.45.0",
            build = 4500L,
            channel = "release",
            source = "release",
            canUpdate = true,
            auto = false,
            state = "available",
            latest = rel,
            upgrade = HubUpgradeStatus(epoch = epochA, revision = 5, candidateId = candId),
        )
        val a5On = a5Off.copy(auto = true)
        val b1HardBlock = a5Off.copy(
            canUpdate = false,
            upgrade = HubUpgradeStatus(
                epoch = epochB,
                revision = 1,
                candidateId = candId,
                risk = HubUpgradeRisk.HardBlock,
            ),
        )
        val sampleHistory = listOf(
            HubUpdateRecord(
                fromVersion = "1.44.0",
                toVersion = "1.45.0",
                toBuild = 4500L,
                result = "updated",
                auto = false,
            ),
        )

        // (28a) Round 95 P1: Obsolete-route 404 arriving BEFORE onHubRouteChangedLocked runs during Install,
        //       Auto, or Cancel preflight MUST NOT clear status/history or publish updatesSupported=false!
        suspend fun verifyObsoleteRoute404PreflightPreservesSupport(
            hubId: String,
            mode: String,
        ) {
            val initial = if (mode == "cancel") a5Off.copy(state = "downloading", canCancel = true) else a5Off
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope(hubId, "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            var routeCurrent = true
            c.updatesRouteCurrentOverrideForTest = { routeCurrent }
            var gets = 0
            api.historyResult = { sampleHistory }
            api.statusResult = {
                gets += 1
                if (gets == 1) {
                    initial
                } else {
                    // Route identity flips BEFORE onHubRouteChangedLocked runs, then old route returns 404!
                    routeCurrent = false
                    throw HubUpdatesUnsupported()
                }
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            assertTrue(c.state.value.serverSettings.updatesSupported)
            assertEquals(sampleHistory, c.state.value.serverSettings.updateHistory)
            when (mode) {
                "install" -> c.startServerUpdate(now = true, expectedHubGen = gen)
                "auto" -> c.setServerAutoUpdate(true, expectedHubGen = gen, expectedSource = "release")
                "cancel" -> c.cancelServerUpdate(expectedHubGen = gen)
            }
            advanceUntilIdle()
            assertTrue("Obsolete-route 404 in $mode preflight must NOT flip updatesSupported=false", c.state.value.serverSettings.updatesSupported)
            assertNotNull("Obsolete-route 404 in $mode preflight must preserve cached status", c.state.value.serverSettings.updateStatus)
            assertEquals("Obsolete-route 404 in $mode preflight must preserve cached history", sampleHistory, c.state.value.serverSettings.updateHistory)
            assertTrue(c.state.value.serverSettings.updatesStatusStale)
            assertEquals("hub_err_transport", c.state.value.serverSettings.updatesError)
        }
        verifyObsoleteRoute404PreflightPreservesSupport("hub-r96-p1-install-404", "install")
        verifyObsoleteRoute404PreflightPreservesSupport("hub-r96-p1-auto-404", "auto")
        verifyObsoleteRoute404PreflightPreservesSupport("hub-r96-p1-cancel-404", "cancel")

        // (28b) Round 95 P1: Obsolete-route 200 carrying epoch B rev 1 (arriving after route flips but before
        //       onHubRouteChangedLocked runs) MUST NOT establish epoch B or retire epoch A!
        run {
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r96-p1-epoch-retire", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            var routeCurrent = true
            c.updatesRouteCurrentOverrideForTest = { routeCurrent }
            var gets = 0
            api.historyResult = { sampleHistory }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1 -> a5Off
                    2 -> {
                        routeCurrent = false
                        b1HardBlock // obsolete-route response carrying competing epoch B!
                    }
                    else -> a5Off
                }
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(epochA, c.state.value.serverSettings.updateStatus?.upgrade?.epoch)
            // Obsolete-route refresh returns epoch B rev 1 after route flipped:
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            assertTrue(c.state.value.serverSettings.updatesStatusStale)
            assertEquals("hub_err_transport", c.state.value.serverSettings.updatesError)
            assertFalse("Obsolete-route response must not apply HardBlock", c.state.value.serverSettings.updatesHardBlocked)
            // Route recovers: epoch A MUST NOT have been retired into supersededUpgradeEpochs!
            routeCurrent = true
            val a5Downloading = a5Off.copy(state = "downloading", canCancel = true)
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a5Downloading), expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(
                "Epoch A must remain live and un-retired after obsolete-route epoch B response was fenced",
                "downloading",
                c.state.value.serverSettings.updateStatus?.state,
            )
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
        }

        // (29) Round 95 P2-1: Cached Check returning pre-write auto=false matching anchor MUST NOT clear an
        //      unresolved ambiguous-write barrier without forcing a live api.status() GET!
        run {
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r96-p21-cached-check-barrier", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val liveGetGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var puts = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1, 2 -> a5Off // initial refresh + preflight before PUT auto=true
                    else -> liveGetGate.await() // forced live GET required to resolve ambiguity barrier
                }
            }
            api.settingsResult = { _ ->
                puts += 1
                throw java.net.SocketTimeoutException("server applied auto=true before response lost")
            }
            // Cached async check still returns pre-write auto=false matching lastCommittedAutoWrite!
            api.checkResult = { _ -> a5Off }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(1, puts)
            assertEquals(2, gets)
            assertTrue(c.state.value.serverSettings.updatesStatusStale)
            // Check returns cached auto=false -> MUST force live GET #3 instead of clearing barrier!
            c.checkServerUpdates(expectedHubGen = gen)
            runCurrent()
            assertEquals("Cached Check matching pre-write anchor must force live GET #3 while barrier is active", 3, gets)
            assertTrue(c.state.value.serverSettings.updatesStatusStale)
            liveGetGate.complete(a5On)
            advanceUntilIdle()
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
        }

        // (30) Round 95 P2-2: Buffered opposite-auto broadcast during active refresh whose initial GET matched
        //      the anchor (A5 auto=true) and whose reconciliation GET fails (IOException OR 404) MUST preserve
        //      pendingAmbiguousAutoWriteBlockSeq so replaying old anchor A5 auto=true stays stale & triggers GET!
        suspend fun verifyBufferedOppositeAutoPreservedOnFailedReconcile(
            hubId: String,
            reconcileError: Throwable,
        ) {
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope(hubId, "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val refreshGetGate = CompletableDeferred<HubUpdateStatus>()
            val postReplayGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            var puts = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1, 2 -> a5Off
                    3 -> refreshGetGate.await() // active refresh initial GET returns A5 auto=true (matching anchor!)
                    4 -> throw reconcileError // reconciliation GET fails / 404s after consuming buffer
                    else -> postReplayGate.await()
                }
            }
            api.settingsResult = { auto ->
                puts += 1
                a5Off.copy(auto = auto == true)
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.setServerAutoUpdate(true, expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            // Start active refresh GET #3, buffer opposite-auto A5 auto=false, then complete GET #3 with A5 auto=true:
            c.refreshServerUpdates(expectedHubGen = gen)
            runCurrent()
            assertEquals(3, gets)
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a5Off), expectedHubGen = gen)
            refreshGetGate.complete(a5On)
            advanceUntilIdle()
            assertEquals(4, gets)
            // Replay old anchor A5 auto=true -> MUST NOT clear stale; MUST trigger GET #5 and execute 0 extra PUTs!
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a5On), expectedHubGen = gen)
            runCurrent()
            assertEquals("Replaying old anchor after failed buffered-conflict reconcile must trigger GET #5 ($hubId)", 5, gets)
            assertTrue("Stale must remain true until GET #5 completes ($hubId)", c.state.value.serverSettings.updatesStatusStale)
            c.setServerAutoUpdate(false, expectedHubGen = gen)
            runCurrent()
            assertEquals("No extra PUT allowed before GET #5 resolves conflict ($hubId)", 1, puts)
            postReplayGate.complete(a5Off)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
        }
        verifyBufferedOppositeAutoPreservedOnFailedReconcile("hub-r96-p22-io", java.io.IOException("reconcile drop"))
        verifyBufferedOppositeAutoPreservedOnFailedReconcile("hub-r96-p22-404", HubUpdatesUnsupported())

        // (31) Round 95 P2-3: Redacted client_compat_warning push arriving DURING an active Check whose check()
        //      subsequently FAILS MUST automatically trigger an authorized refreshUpdates() GET arming
        //      pendingCompatConfirmStatus with token & affectedClients!
        run {
            val redactedCompatWarn = a5Off.copy(
                state = "available",
                canUpdate = true,
                confirmClientCompat = null,
                upgrade = HubUpgradeStatus(
                    epoch = epochA,
                    revision = 6,
                    candidateId = candId,
                    risk = HubUpgradeRisk.ClientCompatWarning,
                    newlyIncompatibleCount = 1,
                    affectedClients = null,
                ),
            )
            val authorizedCompatWarn = redactedCompatWarn.copy(
                confirmClientCompat = "tok-r96-deferred-redacted",
                upgrade = redactedCompatWarn.upgrade!!.copy(
                    affectedClients = listOf(
                        persona.core.contracts.generated.HubUpgradeClient(
                            name = "Studio MacBook",
                            online = true,
                            previouslyIncompatible = false,
                        ),
                    ),
                ),
            )
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r96-p23-deferred-redacted", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val checkGate = CompletableDeferred<HubUpdateStatus>()
            val authRefreshGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                if (gets == 1) a5Off else authRefreshGate.await()
            }
            api.checkResult = { _ -> checkGate.await() }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(1, gets)
            // Start Check; deliver redacted compat warning while Check is suspended; fail Check:
            c.checkServerUpdates(expectedHubGen = gen)
            runCurrent()
            c.applyServerEventForTest(
                persona.core.contracts.HubUpdateEvent(update = redactedCompatWarn, redacted = true),
                expectedHubGen = gen,
            )
            checkGate.completeExceptionally(java.io.IOException("check request timed out"))
            runCurrent()
            assertEquals(
                "Failed Check after buffered redacted compat-warning must immediately schedule authorized GET #2",
                2,
                gets,
            )
            assertTrue(c.state.value.serverSettings.updatesStatusStale)
            authRefreshGate.complete(authorizedCompatWarn)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals(
                "tok-r96-deferred-redacted",
                c.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat,
            )
            assertEquals(
                1,
                c.state.value.serverSettings.pendingCompatConfirmStatus?.upgrade?.affectedClients?.size,
            )
        }
    }

    @Test
    fun round97HardeningCoversSourceBlockedConflictsFailedCompatReconcileLateIdenticalRedactedAndDuplicateMatchingPushes() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val rel = persona.core.contracts.api.HubRelease(version = "1.47.0", build = 4700L, newer = true)
        val epochA = persona.core.contracts.generated.HubUpgradeEpoch("epoch-a-r97")
        val epochB = persona.core.contracts.generated.HubUpgradeEpoch("epoch-b-r97")
        val candId = persona.core.contracts.generated.HubUpgradeCandidateID("cand-r97")
        val a5On = HubUpdateStatus(
            version = "1.46.0",
            build = 4600L,
            channel = "release",
            source = "release",
            canUpdate = true,
            auto = true,
            state = "available",
            latest = rel,
            upgrade = HubUpgradeStatus(epoch = epochA, revision = 5, candidateId = candId),
        )
        val a5Off = a5On.copy(auto = false)
        val b1Block = a5On.copy(
            canUpdate = false,
            upgrade = HubUpgradeStatus(epoch = epochB, revision = 1, candidateId = candId, risk = HubUpgradeRisk.HardBlock),
        )
        val a6RedactedCompat = a5Off.copy(
            state = "available",
            canUpdate = true,
            confirmClientCompat = null,
            upgrade = HubUpgradeStatus(
                epoch = epochA,
                revision = 6,
                candidateId = candId,
                risk = HubUpgradeRisk.ClientCompatWarning,
                newlyIncompatibleCount = 1,
                affectedClients = null,
            ),
        )
        val a6AuthorizedCompat = a6RedactedCompat.copy(
            confirmClientCompat = "tok-r97-compat",
            upgrade = a6RedactedCompat.upgrade!!.copy(
                affectedClients = listOf(
                    persona.core.contracts.generated.HubUpgradeClient(
                        name = "Studio iPad",
                        online = true,
                        previouslyIncompatible = false,
                    ),
                ),
            ),
        )

        // (32) Round 96 P2-1: With an active unfamiliar-epoch block (epoch A blocked by B1), an opposite-auto
        //      push (A5 auto=false) OR redacted compat warning arriving during an active Check MUST NOT be dropped
        //      by source-epoch suppression: a cached Check MUST force live GET (and redacted compat warning MUST
        //      schedule authorized recovery)!
        run {
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r97-p21-source-block", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val check1Gate = CompletableDeferred<HubUpdateStatus>()
            val liveRecheckGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1 -> a5On
                    2 -> throw java.io.IOException("unfamiliar epoch recovery failed")
                    else -> liveRecheckGate.await()
                }
            }
            var checks = 0
            api.checkResult = { _ ->
                checks += 1
                if (checks == 1) check1Gate.await() else a5On // cached Check #2 returns stale auto=true!
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            // Unfamiliar epoch B1 establishes pendingUnfamiliarSourceEpochs["epoch-a-r97"], recovery GET #2 fails:
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(b1Block), expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(2, gets)
            assertTrue(c.state.value.serverSettings.updatesStatusStale)
            // Start Check #1; deliver opposite-auto A5 auto=false while source-epoch blocked, then fail Check #1:
            c.checkServerUpdates(expectedHubGen = gen)
            runCurrent()
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a5Off), expectedHubGen = gen)
            check1Gate.completeExceptionally(java.io.IOException("check 1 failed"))
            advanceUntilIdle()
            // Now Check #2 returns cached A5 auto=true -> MUST force live GET #3 because opposite-auto barrier was recorded!
            c.checkServerUpdates(expectedHubGen = gen)
            runCurrent()
            assertEquals("Cached Check #2 must force live GET #3 instead of clearing stale with auto=true", 3, gets)
            liveRecheckGate.complete(a5Off)
            advanceUntilIdle()
            assertEquals(false, c.state.value.serverSettings.updateStatus?.auto)
            assertFalse(c.state.value.serverSettings.updatesStatusStale)

            // Same source-epoch suppression check for redacted compat warning during failing Check:
            val c2 = SpatialAppController(scope = TestScope(dispatcher))
            c2.installLiveTransportsForTest(HubScope("hub-r97-p21-source-compat", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen2 = c2.currentLifecycleGenForTest()
            val api2 = FakeHubUpdates()
            c2.hubUpdatesOverrideForTest = api2
            val checkGate2 = CompletableDeferred<HubUpdateStatus>()
            val authGetGate2 = CompletableDeferred<HubUpdateStatus>()
            var gets2 = 0
            api2.historyResult = { emptyList() }
            api2.statusResult = {
                gets2 += 1
                when (gets2) {
                    1 -> a5Off
                    2 -> throw java.io.IOException("unfamiliar epoch recovery failed")
                    else -> authGetGate2.await()
                }
            }
            api2.checkResult = { _ -> checkGate2.await() }
            c2.refreshServerUpdates(expectedHubGen = gen2)
            advanceUntilIdle()
            c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(b1Block), expectedHubGen = gen2)
            advanceUntilIdle()
            assertEquals(2, gets2)
            c2.checkServerUpdates(expectedHubGen = gen2)
            runCurrent()
            c2.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a6RedactedCompat, redacted = true), expectedHubGen = gen2)
            checkGate2.completeExceptionally(java.io.IOException("check failed"))
            runCurrent()
            assertEquals("Redacted compat warning under source-epoch block must schedule authorized GET #3", 3, gets2)
            authGetGate2.complete(a6AuthorizedCompat)
            advanceUntilIdle()
            assertEquals("tok-r97-compat", c2.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat)
            assertFalse(c2.state.value.serverSettings.updatesStatusStale)
        }

        // (33) Round 96 P2-2: Redacted compat warning buffered during Check -> check() succeeds -> reconciliation
        //      GET throws transient IOException -> coordinator MUST retain deferred recovery flag and schedule one
        //      follow-up authorized refreshUpdates() GET (which arms confirmation without looping if it fails)!
        run {
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r97-p22-reconcile-fail-compat", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val checkGate = CompletableDeferred<HubUpdateStatus>()
            val followUpGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                when (gets) {
                    1 -> a5Off
                    2 -> throw java.io.IOException("transient reconcile GET failure")
                    else -> followUpGate.await()
                }
            }
            api.checkResult = { _ -> checkGate.await() }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            c.checkServerUpdates(expectedHubGen = gen)
            runCurrent()
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a6RedactedCompat, redacted = true), expectedHubGen = gen)
            checkGate.complete(a5Off)
            runCurrent()
            assertEquals("Failed reconciliation GET #2 on redacted compat warning must schedule follow-up GET #3", 3, gets)
            followUpGate.complete(a6AuthorizedCompat)
            advanceUntilIdle()
            assertEquals("tok-r97-compat", c.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat)
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
        }

        // (34) Round 96 P2-3: Identical late redacted compat warning injected right before refresh commit lock
        //      (matching the tokenless HTTP status verbatim!) MUST still produce a residual conflict, keep stale=true,
        //      and immediately trigger authorized GET #2!
        run {
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r97-p23-late-identical-redacted", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            val followUpGate = CompletableDeferred<HubUpdateStatus>()
            var gets = 0
            api.historyResult = { emptyList() }
            api.statusResult = {
                gets += 1
                if (gets == 1) a6RedactedCompat else followUpGate.await()
            }
            var injected = false
            c.beforeServerUpdateRefreshCommitLockForTest = {
                if (!injected) {
                    injected = true
                    c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a6RedactedCompat, redacted = true), expectedHubGen = gen)
                }
            }
            try {
                c.refreshServerUpdates(expectedHubGen = gen)
                runCurrent()
            } finally {
                c.beforeServerUpdateRefreshCommitLockForTest = null
            }
            assertEquals("Identical late redacted compat warning must trigger authorized GET #2", 2, gets)
            assertTrue("Status must remain stale until authorized GET #2 returns token", c.state.value.serverSettings.updatesStatusStale)
            followUpGate.complete(a6AuthorizedCompat)
            advanceUntilIdle()
            assertFalse(c.state.value.serverSettings.updatesStatusStale)
            assertEquals("tok-r97-compat", c.state.value.serverSettings.pendingCompatConfirmStatus?.confirmClientCompat)
        }

        // (35) Round 96 P2-4: Duplicate identical same-polarity pushes arriving during sequential history after
        //      recovery GET #2 already confirmed the ambiguity barrier MUST be deduped instead of forcing GET #3!
        run {
            val c = SpatialAppController(scope = TestScope(dispatcher))
            c.installLiveTransportsForTest(HubScope("hub-r97-p24-dup-matching-history", "gen-1"), NoopMessageTransport, null, sessions = emptyList())
            val gen = c.currentLifecycleGenForTest()
            val api = FakeHubUpdates()
            c.hubUpdatesOverrideForTest = api
            var gets = 0
            api.statusResult = {
                gets += 1
                when (gets) {
                    1 -> a5On
                    2 -> a5On // recovery GET #2 confirms auto=true
                    else -> throw java.io.IOException("unexpected GET #3")
                }
            }
            api.historyResult = {
                if (gets == 2) {
                    // Deliver two identical matching A5 auto=true pushes while sequential history runs:
                    c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a5On), expectedHubGen = gen)
                    c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a5On), expectedHubGen = gen)
                }
                emptyList()
            }
            c.refreshServerUpdates(expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals(1, gets)
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            // Opposite-auto push arms barrier & triggers recovery GET #2:
            c.applyServerEventForTest(persona.core.contracts.HubUpdateEvent(a5Off), expectedHubGen = gen)
            advanceUntilIdle()
            assertEquals("Duplicate matching pushes during history must NOT force an extra GET #3", 2, gets)
            assertEquals(true, c.state.value.serverSettings.updateStatus?.auto)
            assertFalse("Successfully recovered status must stay non-stale", c.state.value.serverSettings.updatesStatusStale)
            assertNull(c.state.value.serverSettings.updatesError)
        }
    }
}
