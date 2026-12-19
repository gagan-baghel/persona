package persona.platform.phonetools.control

import android.content.ComponentName
import android.content.Context
import android.provider.Settings
import androidx.test.core.app.ApplicationProvider
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class PrivacySafePauseStoreTest {
    private lateinit var context: Context

    @Before
    fun setUp() {
        context = ApplicationProvider.getApplicationContext()
        PrivacySafePauseStore.resetForTest(context)
    }

    @After
    fun tearDown() {
        PrivacySafePauseStore.resetForTest(context)
    }

    @Test
    fun defaultsAreNotPausedWithAllSwitchesSelected() {
        PrivacySafePauseStore.initialize(context)
        assertFalse(PrivacySafePauseStore.isPaused(context))
        assertEquals(0L, PrivacySafePauseStore.pausedAtMillis(context))
        assertEquals(SafePauseSwitch.entries.toSet(), PrivacySafePauseStore.pauseSwitches(context))
        assertEquals(WirelessAdbPauseOutcome.NotAttempted, PrivacySafePauseStore.wirelessAdbOutcome(context))
        assertNull(PrivacySafePauseStore.snapshot(context))
    }

    @Test
    fun snapshotPersistsSynchronouslyAndClearsCleanly() {
        val snapshot = SafePauseSnapshot(
            accessibilityServices = "com.example/.SvcA:com.example/.SvcB",
            accessibilityEnabled = 1,
            adbWifiEnabled = 1,
            adbEnabled = 1,
            developmentSettingsEnabled = 1,
            tcpAdbPort = 5555,
            paused = setOf(SafePauseSwitch.Accessibility, SafePauseSwitch.UsbDebugging),
        )
        PrivacySafePauseStore.saveSnapshot(context, snapshot)
        val restored = PrivacySafePauseStore.snapshot(context)
        assertNotNull(restored)
        assertEquals(snapshot, restored)

        PrivacySafePauseStore.clearSnapshot(context)
        assertNull(PrivacySafePauseStore.snapshot(context))
    }

    @Test
    fun setPausedNotifiesListenersAndClearsLeftOnWhenUnpaused() {
        var notifications = 0
        val listener = { notifications += 1 }
        PrivacySafePauseStore.registerListener(listener)

        PrivacySafePauseStore.setPaused(context, paused = true, nowMillis = 123_456L)
        PrivacySafePauseStore.setSwitchesLeftOn(context, setOf(SafePauseSwitch.DeveloperOptions))
        PrivacySafePauseStore.setWirelessAdbOutcome(context, WirelessAdbPauseOutcome.DisabledViaSecureSettings)

        assertTrue(PrivacySafePauseStore.isPaused(context))
        assertEquals(123_456L, PrivacySafePauseStore.pausedAtMillis(context))
        assertEquals(setOf(SafePauseSwitch.DeveloperOptions), PrivacySafePauseStore.switchesLeftOn(context))
        assertTrue(notifications >= 3)

        PrivacySafePauseStore.setPaused(context, paused = false, nowMillis = 0L)
        assertFalse(PrivacySafePauseStore.isPaused(context))
        assertEquals(0L, PrivacySafePauseStore.pausedAtMillis(context))
        assertTrue(PrivacySafePauseStore.switchesLeftOn(context).isEmpty())
        assertEquals(WirelessAdbPauseOutcome.NotAttempted, PrivacySafePauseStore.wirelessAdbOutcome(context))
    }

    @Test
    fun accessibilityConnectClearsUnrecordedPauseButPreservesSnapshotPause() {
        PrivacySafePauseStore.setPaused(context, paused = true, nowMillis = 100L)
        PrivacySafePauseStore.onAccessibilityServiceConnected(context)
        assertFalse("Unrecorded pause should clear when accessibility reconnects", PrivacySafePauseStore.isPaused(context))

        PrivacySafePauseStore.setPaused(context, paused = true, nowMillis = 200L)
        PrivacySafePauseStore.saveSnapshot(
            context,
            SafePauseSnapshot(
                accessibilityServices = "com.example/.Svc",
                accessibilityEnabled = 1,
                adbWifiEnabled = 1,
                adbEnabled = 1,
                developmentSettingsEnabled = 1,
                tcpAdbPort = 0,
                paused = SafePauseSwitch.entries.toSet(),
            ),
        )
        PrivacySafePauseStore.onAccessibilityServiceConnected(context)
        assertTrue("Snapshot pause must stay active until full restore", PrivacySafePauseStore.isPaused(context))
    }

    @Test
    fun isAccessibilityServiceEnabledChecksSettingsSecureAndLiveBound() {
        val component = ComponentName("com.example.persona", "com.example.persona.Svc")
        assertFalse(PrivacySafePauseStore.isAccessibilityServiceEnabled(context, component, liveBound = false))
        assertTrue(PrivacySafePauseStore.isAccessibilityServiceEnabled(context, component, liveBound = true))

        Settings.Secure.putString(
            context.contentResolver,
            Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES,
            component.flattenToString(),
        )
        assertTrue(PrivacySafePauseStore.isAccessibilityServiceEnabled(context, component, liveBound = false))
    }
}
