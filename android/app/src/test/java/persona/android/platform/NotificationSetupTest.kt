package persona.android.platform

import android.Manifest
import android.app.Application
import android.content.Context
import android.os.Looper
import android.os.PowerManager
import android.provider.Settings
import androidx.activity.ComponentActivity
import org.junit.After
import org.junit.Assert.*
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.android.controller.ActivityController
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], application = Application::class)
class NotificationSetupTest {
    private lateinit var controller: ActivityController<ComponentActivity>
    private val activity get() = controller.get()
    private var paired = false
    private lateinit var setup: NotificationSetup

    @Before fun prepare() {
        controller = Robolectric.buildActivity(ComponentActivity::class.java).create()
        activity.getSharedPreferences("settings-readiness", Context.MODE_PRIVATE).edit().clear().commit()
        shadowOf(activity.application).denyPermissions(Manifest.permission.POST_NOTIFICATIONS)
        shadowOf(activity.getSystemService(PowerManager::class.java))
            .setIgnoringBatteryOptimizations(activity.packageName, false)
        setup = NotificationSetup(activity) { paired }
        controller.start().resume()
    }

    @After fun close() { controller.pause().stop().destroy() }

    @Test fun waitsForPairingAndForegroundWithoutConsumingAttempts() {
        setup.check()
        assertNull(shadowOf(activity).lastRequestedPermission)
        assertNull(shadowOf(activity).nextStartedActivityForResult)
        paired = true
        controller.pause()
        setup.check()
        assertFalse(activity.getSharedPreferences("settings-readiness", Context.MODE_PRIVATE)
            .getBoolean("notification-requested", false))
        controller.resume()
        setup.check()
        assertArrayEquals(arrayOf(Manifest.permission.POST_NOTIFICATIONS), shadowOf(activity).lastRequestedPermission.requestedPermissions)
    }

    @Test fun alreadyConfiguredDeviceGetsNoPrompt() {
        paired = true
        shadowOf(activity.application).grantPermissions(Manifest.permission.POST_NOTIFICATIONS)
        shadowOf(activity.getSystemService(PowerManager::class.java))
            .setIgnoringBatteryOptimizations(activity.packageName, true)
        setup.check()
        assertNull(shadowOf(activity).lastRequestedPermission)
        assertNull(shadowOf(activity).nextStartedActivityForResult)
    }

    @Test fun requestsSequentiallyAndDoesNotRepeatAfterRefusalOrRecreation() {
        paired = true
        setup.check()
        val permission = shadowOf(activity).lastRequestedPermission
        assertArrayEquals(arrayOf(Manifest.permission.POST_NOTIFICATIONS), permission.requestedPermissions)
        assertEquals(permission.requestCode, shadowOf(activity).nextStartedActivityForResult.requestCode)
        setup.check()
        assertNull(shadowOf(activity).nextStartedActivityForResult)
        activity.activityResultRegistry.dispatchResult(permission.requestCode, false)
        shadowOf(Looper.getMainLooper()).idle()
        val request = shadowOf(activity).nextStartedActivityForResult
        assertEquals(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, request.intent.action)
        assertEquals("package:${activity.packageName}", request.intent.dataString)
        setup.check()
        assertNull(shadowOf(activity).nextStartedActivityForResult)
        controller.pause().stop().destroy()
        controller = Robolectric.buildActivity(ComponentActivity::class.java).create()
        setup = NotificationSetup(activity) { paired }
        controller.start().resume()
        setup.check()
        assertNull(shadowOf(activity).lastRequestedPermission)
        assertNull(shadowOf(activity).nextStartedActivityForResult)
    }

    @Test fun readinessRefusalIsNotAskedAgain() {
        paired = true
        activity.getSharedPreferences("settings-readiness", Context.MODE_PRIVATE)
            .edit().putBoolean("notification-requested", true).commit()
        setup.check()
        assertNull(shadowOf(activity).lastRequestedPermission)
        assertEquals(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,
            shadowOf(activity).nextStartedActivityForResult.intent.action)
    }

    @Test @Config(sdk = [32]) fun olderAndroidOnlyRequestsBatteryExemption() {
        paired = true
        setup.check()
        assertNull(shadowOf(activity).lastRequestedPermission)
        assertEquals(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,
            shadowOf(activity).nextStartedActivityForResult.intent.action)
    }
}
