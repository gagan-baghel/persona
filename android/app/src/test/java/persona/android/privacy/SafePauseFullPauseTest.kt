package persona.android.privacy

import android.content.ComponentName
import android.content.Context
import android.content.pm.PackageManager
import androidx.test.core.app.ApplicationProvider
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import persona.platform.phonetools.control.PrivacySafePauseStore
import persona.platform.phonetools.control.SafePauseSwitch
import persona.platform.phonetools.control.SafePauseSwitches
import persona.platform.phonetools.control.TcpAdbRestoreOutcome
import persona.platform.phonetools.control.WirelessAdbPauseOutcome

@OptIn(ExperimentalCoroutinesApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class SafePauseFullPauseTest {
    private lateinit var context: Context
    private var controller: SafePauseControllerImpl? = null

    @Before
    fun setUp() {
        context = ApplicationProvider.getApplicationContext()
        PrivacySafePauseStore.resetForTest(context)
    }

    @After
    fun tearDown() {
        controller?.disposeForTest()
        controller = null
        PrivacySafePauseStore.resetForTest(context)
    }

    @Test
    fun fullPauseAndRestoreRoundTripPreservesExactPrePauseStateAndChecksTcpAdb() {
        val phone = InMemorySafePauseSettings(writable = true).apply {
            secureStrings[SafePauseSwitches.ENABLED_ACCESSIBILITY_SERVICES] = "com.example/.Own:com.other/.Third"
            secureInts[SafePauseSwitches.ACCESSIBILITY_ENABLED] = 1
            globalInts[SafePauseSwitches.ADB_WIFI_ENABLED] = 1
            globalInts[SafePauseSwitches.ADB_ENABLED] = 1
            globalInts[SafePauseSwitches.DEVELOPMENT_SETTINGS_ENABLED] = 1
        }
        val tcpNotices = mutableListOf<Pair<TcpAdbRestoreOutcome, Int>>()
        val pauseNotices = mutableListOf<SafePauseReport?>()
        var openedSettings = 0

        val sut = SafePauseControllerImpl(
            context = context,
            disablePhoneControl = { error("not used when WRITE_SECURE_SETTINGS is granted") },
            disableCapsuleKeeper = { error("not used when WRITE_SECURE_SETTINGS is granted") },
            hideCapsule = {},
            hideTaskOverlay = {},
            clearKeeperReminder = {},
            refreshWidget = {},
            openAccessibilitySettings = { openedSettings += 1 },
            checkPhoneControlEnabled = { false },
            checkCapsuleKeeperEnabled = { false },
            switches = SafePauseSwitches(phone) { setOf("com.example/.Own") },
            listeningTcpPort = { 5555 },
            restoreTcpAdb = { TcpAdbRestoreOutcome.ManualRequired },
            notifyTcpAdb = { _, outcome, port -> tcpNotices += outcome to port },
            notifyPause = { _, report -> pauseNotices += report },
            ioDispatcher = UnconfinedTestDispatcher(),
            clock = { 10_000L },
        )
        controller = sut

        val _ = sut.pause()
        val pausedStatus = sut.status.value
        assertTrue(pausedStatus.paused)
        assertTrue(pausedStatus.pauseRecorded)
        assertFalse(pausedStatus.restoreOpensSettings)
        assertEquals(SafePauseSwitch.entries.toSet(), pausedStatus.switchesPaused)
        assertTrue(pausedStatus.switchesLeftOn.isEmpty())
        assertEquals(WirelessAdbPauseOutcome.DisabledViaSecureSettings, pausedStatus.wirelessAdbOutcome)
        assertEquals(0, phone.globalInt(SafePauseSwitches.ADB_WIFI_ENABLED))
        assertEquals(0, phone.globalInt(SafePauseSwitches.ADB_ENABLED))
        assertEquals(0, phone.globalInt(SafePauseSwitches.DEVELOPMENT_SETTINGS_ENABLED))
        assertEquals("", phone.secureString(SafePauseSwitches.ENABLED_ACCESSIBILITY_SERVICES))
        assertEquals(SafePauseSwitch.entries.toSet(), pauseNotices.last()?.turnedOff)

        val _ = sut.restore()
        val restoredStatus = sut.status.value
        assertFalse(restoredStatus.paused)
        assertEquals(0, openedSettings)
        assertEquals(1, phone.globalInt(SafePauseSwitches.ADB_WIFI_ENABLED))
        assertEquals(1, phone.globalInt(SafePauseSwitches.ADB_ENABLED))
        assertEquals(1, phone.globalInt(SafePauseSwitches.DEVELOPMENT_SETTINGS_ENABLED))
        assertEquals("com.example/.Own:com.other/.Third", phone.secureString(SafePauseSwitches.ENABLED_ACCESSIBILITY_SERVICES))
        assertEquals(null, pauseNotices.last())
        assertEquals(listOf(TcpAdbRestoreOutcome.ManualRequired to 5555), tcpNotices)
        assertEquals(TcpAdbRestoreOutcome.ManualRequired, restoredStatus.tcpAdbRestore)
        assertEquals(5555, restoredStatus.tcpAdbPort)
    }

    @Test
    fun scheduledRestoreAutomaticallyRestoresAfterDelay() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val phone = InMemorySafePauseSettings(writable = true).apply {
            globalInts[SafePauseSwitches.ADB_ENABLED] = 1
            globalInts[SafePauseSwitches.DEVELOPMENT_SETTINGS_ENABLED] = 1
        }
        val sut = SafePauseControllerImpl(
            context = context,
            disablePhoneControl = { false },
            disableCapsuleKeeper = { false },
            hideCapsule = {},
            hideTaskOverlay = {},
            clearKeeperReminder = {},
            refreshWidget = {},
            openAccessibilitySettings = {},
            checkPhoneControlEnabled = { false },
            checkCapsuleKeeperEnabled = { false },
            switches = SafePauseSwitches(phone) { emptySet() },
            listeningTcpPort = { 0 },
            restoreTcpAdb = { TcpAdbRestoreOutcome.NotNeeded },
            notifyTcpAdb = { _, _, _ -> },
            notifyPause = { _, _ -> },
            ioDispatcher = dispatcher,
            clock = { 50_000L },
        )
        controller = sut

        sut.scheduleRestore(15_000L)
        val _ = sut.pause()
        runCurrent()
        assertTrue(sut.status.value.paused)
        assertEquals(0, phone.globalInt(SafePauseSwitches.ADB_ENABLED))

        advanceTimeBy(15_000L)
        runCurrent()
        assertFalse(sut.status.value.paused)
        assertEquals(1, phone.globalInt(SafePauseSwitches.ADB_ENABLED))
        assertEquals(1, phone.globalInt(SafePauseSwitches.DEVELOPMENT_SETTINGS_ENABLED))
    }

    @Test
    fun shellReceiverRequiresDumpPermissionAndRestoreReceiverIsNotExported() {
        val shellInfo = context.packageManager.getReceiverInfo(
            ComponentName(context, SafePauseShellReceiver::class.java),
            PackageManager.GET_META_DATA,
        )
        assertTrue(shellInfo.exported)
        assertEquals(android.Manifest.permission.DUMP, shellInfo.permission)

        val restoreInfo = context.packageManager.getReceiverInfo(
            ComponentName(context, SafePauseRestoreReceiver::class.java),
            PackageManager.GET_META_DATA,
        )
        assertFalse(restoreInfo.exported)
    }
}
