package persona.android.privacy

import android.app.Notification
import android.app.NotificationManager
import android.content.Context
import android.provider.Settings
import androidx.test.core.app.ApplicationProvider
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.UnconfinedTestDispatcher
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import persona.android.capsule.CapsuleKeeper
import persona.platform.phonetools.control.PrivacySafePauseStore
import persona.platform.phonetools.control.SafePauseSwitch
import persona.platform.phonetools.control.SafePauseSwitches
import persona.platform.phonetools.control.SafePauseSystemSettings
import persona.platform.phonetools.control.WirelessAdbPauseOutcome

internal class InMemorySafePauseSettings(
    var writable: Boolean = true,
    var refuseGlobalWrites: Set<String> = emptySet(),
) : SafePauseSystemSettings {
    val secureStrings = mutableMapOf<String, String>()
    val secureInts = mutableMapOf<String, Int>()
    val globalInts = mutableMapOf<String, Int>()

    override fun canWrite(): Boolean = writable
    override fun secureString(key: String): String? = secureStrings[key]
    override fun secureInt(key: String): Int = secureInts[key] ?: 0
    override fun globalInt(key: String): Int = globalInts[key] ?: 0
    override fun putSecureString(key: String, value: String): Boolean {
        if (!writable) return false
        secureStrings[key] = value
        return true
    }

    override fun putSecureInt(key: String, value: Int): Boolean {
        if (!writable) return false
        secureInts[key] = value
        return true
    }

    override fun putGlobalInt(key: String, value: Int): Boolean {
        if (!writable || key in refuseGlobalWrites) return false
        globalInts[key] = value
        return true
    }
}

@OptIn(ExperimentalCoroutinesApi::class)
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class SafePauseControllerTest {
    private lateinit var context: Context
    private var controller: SafePauseControllerImpl? = null

    private fun noPermission(phone: InMemorySafePauseSettings = InMemorySafePauseSettings(writable = false)) =
        SafePauseSwitches(phone) { emptySet() }

    @Before
    fun setUp() {
        context = ApplicationProvider.getApplicationContext()
        PrivacySafePauseStore.resetForTest(context)
        CapsuleKeeper.setInstanceForTest(null)
    }

    @After
    fun tearDown() {
        controller?.disposeForTest()
        controller = null
        CapsuleKeeper.setInstanceForTest(null)
        PrivacySafePauseStore.resetForTest(context)
    }

    @Test
    fun pauseWithoutPermissionDisablesOwnServicesHidesOverlaysRefreshesWidgetAndPostsOngoingNotice() {
        var phoneControlDisabled = 0
        var capsuleKeeperDisabled = 0
        var capsuleHidden = 0
        var taskOverlayHidden = 0
        var reminderCleared = 0
        var widgetRefreshes = 0
        var phoneEnabled = true
        var keeperEnabled = true
        var lastReport: SafePauseReport? = null

        val phone = InMemorySafePauseSettings(writable = false).apply {
            globalInts[SafePauseSwitches.ADB_WIFI_ENABLED] = 1
            globalInts[SafePauseSwitches.DEVELOPMENT_SETTINGS_ENABLED] = 1
        }
        val sut = SafePauseControllerImpl(
            context = context,
            disablePhoneControl = {
                phoneControlDisabled += 1
                phoneEnabled = false
                true
            },
            disableCapsuleKeeper = {
                capsuleKeeperDisabled += 1
                keeperEnabled = false
                true
            },
            hideCapsule = { capsuleHidden += 1 },
            hideTaskOverlay = { taskOverlayHidden += 1 },
            clearKeeperReminder = { reminderCleared += 1 },
            refreshWidget = { widgetRefreshes += 1 },
            openAccessibilitySettings = {},
            checkPhoneControlEnabled = { phoneEnabled },
            checkCapsuleKeeperEnabled = { keeperEnabled },
            disableWirelessAdb = { WirelessAdbPauseOutcome.ManualRequired },
            switches = noPermission(phone),
            notifyPause = { _, report -> lastReport = report },
            ioDispatcher = UnconfinedTestDispatcher(),
            clock = { 9_000_000L },
        )
        controller = sut

        assertTrue(sut.status.value.anyAccessibilityEnabled)
        assertFalse(sut.status.value.paused)

        val after = sut.pause()
        assertTrue(after.paused)
        assertEquals(9_000_000L, after.pausedAtMillis)
        assertFalse(after.anyAccessibilityEnabled)
        assertTrue(PrivacySafePauseStore.isPaused(context))
        assertEquals(1, phoneControlDisabled)
        assertEquals(1, capsuleKeeperDisabled)
        assertEquals(1, capsuleHidden)
        assertEquals(1, taskOverlayHidden)
        assertEquals(1, reminderCleared)
        assertTrue(widgetRefreshes >= 1)
        assertEquals(WirelessAdbPauseOutcome.ManualRequired, sut.status.value.wirelessAdbOutcome)
        assertEquals(
            setOf(SafePauseSwitch.WirelessDebugging, SafePauseSwitch.DeveloperOptions),
            sut.status.value.switchesLeftOn,
        )
        assertNotNull(lastReport)
        assertFalse(lastReport!!.canWriteSecureSettings)
        assertEquals(setOf(SafePauseSwitch.WirelessDebugging, SafePauseSwitch.DeveloperOptions), lastReport!!.leftOn)
    }

    @Test
    fun restoreWithoutPermissionClearsPauseCancelsNoticeAndOpensAccessibilitySettings() {
        var openedSettings = 0
        val notices = mutableListOf<SafePauseReport?>()
        val sut = SafePauseControllerImpl(
            context = context,
            disablePhoneControl = { true },
            disableCapsuleKeeper = { true },
            hideCapsule = {},
            hideTaskOverlay = {},
            clearKeeperReminder = {},
            refreshWidget = {},
            openAccessibilitySettings = { openedSettings += 1 },
            checkPhoneControlEnabled = { false },
            checkCapsuleKeeperEnabled = { false },
            disableWirelessAdb = { WirelessAdbPauseOutcome.AlreadyOff },
            switches = noPermission(),
            notifyPause = { _, report -> notices += report },
            ioDispatcher = UnconfinedTestDispatcher(),
            clock = { 1_000L },
        )
        controller = sut

        val _ = sut.pause()
        assertTrue(sut.status.value.paused)
        assertTrue(sut.status.value.restoreOpensSettings)

        val restored = sut.restore()
        assertFalse(restored.paused)
        assertEquals(1, openedSettings)
        assertEquals(null, notices.last())
    }

    @Test
    fun capsuleKeeperSuppressesRestoreAndRecoverWhilePaused() {
        context.getSharedPreferences("capsule-keeper", Context.MODE_PRIVATE)
            .edit().putBoolean("wanted", true).apply()
        Settings.Secure.putString(
            context.contentResolver,
            Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES,
            "",
        )

        PrivacySafePauseStore.setPaused(context, paused = true, nowMillis = 42L)

        assertFalse(CapsuleKeeper.restore(context))
        assertEquals(
            "",
            Settings.Secure.getString(
                context.contentResolver,
                Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES,
            ).orEmpty(),
        )

        CapsuleKeeper.recover(context)
        val nm = shadowOf(context.getSystemService(NotificationManager::class.java))
        assertEquals(0, nm.allNotifications.size)
    }

    @Test
    fun safePauseNoticePostsOngoingNotificationWithRestoreActionAndDirectSystemSettingsTarget() {
        val nm = context.getSystemService(NotificationManager::class.java)
        val shadowNm = shadowOf(nm)

        SafePauseNotice.showPause(
            context,
            SafePauseReport(
                turnedOff = setOf(SafePauseSwitch.Accessibility),
                leftOn = setOf(SafePauseSwitch.DeveloperOptions),
                canWriteSecureSettings = false,
            ),
        )
        val posted = shadowNm.allNotifications.single()
        assertTrue((posted.flags and Notification.FLAG_ONGOING_EVENT) != 0)
        assertEquals(1, posted.actions.size)
        assertNotNull(posted.contentIntent)
        val targetAction = shadowOf(posted.contentIntent).savedIntent.action
        assertEquals(Settings.ACTION_APPLICATION_DEVELOPMENT_SETTINGS, targetAction)

        SafePauseNotice.showPause(context, null)
        assertEquals(0, shadowNm.allNotifications.size)
    }
}
