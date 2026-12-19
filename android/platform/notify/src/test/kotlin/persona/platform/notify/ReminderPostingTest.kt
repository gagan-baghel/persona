package persona.platform.notify

import android.Manifest
import android.app.Notification
import android.app.NotificationManager
import androidx.test.core.app.ApplicationProvider
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import persona.core.contracts.NotifyEvent
import persona.core.contracts.api.DeviceNotificationPreferences
import persona.core.contracts.api.ExtensionNotificationActionRecord
import persona.core.contracts.api.ExtensionNotificationScope
import persona.core.contracts.api.ExtensionUi

/**
 * #28878: an explicit assistant reminder (`notify.kind = assistant`, what the assistant chose to push) is posted on the
 * existing high-importance alert channel, so it shows heads-up; the Needs-you input switch still only gates ordinary
 * alerts, and quiet hours still post it without a sound.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], application = NotifyRestoreApplication::class)
class ReminderPostingTest {
    private lateinit var app: NotifyRestoreApplication
    private lateinit var manager: NotificationManager
    private val reminder = NotifyEvent("assistant", "machine", "conversation", title = "Reminder", body = "Ready")

    @Before fun setUp() {
        app = ApplicationProvider.getApplicationContext()
        shadowOf(app).grantPermissions(Manifest.permission.POST_NOTIFICATIONS)
        manager = app.getSystemService(NotificationManager::class.java)
        app.extensions = object : ExtensionNotificationEnvironment {
            override fun currentScope(): ExtensionNotificationScope? = null
            override fun extensionUi(record: ExtensionNotificationActionRecord): ExtensionUi? = null
        }
    }

    private fun posted() = manager.activeNotifications.single().notification

    @Test fun assistantRemindersShowHeadsUpEvenWithRequestNotificationsOff() {
        app.setNotificationPreferences(DeviceNotificationPreferences(input = false))
        app.notifier().postNotify(reminder)
        val notice = posted()
        assertEquals(Notifier.CH_ALERT, notice.channelId)
        assertEquals(NotificationManager.IMPORTANCE_HIGH, manager.getNotificationChannel(notice.channelId).importance)
        assertEquals("Reminder", notice.extras.getCharSequence(Notification.EXTRA_TITLE).toString())
    }

    @Test fun aReminderWithoutATitleIsStillSignedPersona() {
        app.setNotificationPreferences(DeviceNotificationPreferences())
        app.notifier().postNotify(reminder.copy(title = ""))
        assertEquals("Persona", posted().extras.getCharSequence(Notification.EXTRA_TITLE).toString())
    }

    @Test fun theCheckedPreferencesPostWhileTheBindingIsGoneAndKeepTheLockScreenPrivate() {
        // The connection picks a route again: the binding's preferences are null until it is back.
        app.setNotificationPreferences(null)
        app.notifier().postNotify(reminder, DeviceNotificationPreferences(lockDetails = false))
        val notice = posted()
        assertEquals(Notification.VISIBILITY_PRIVATE, notice.visibility)
        assertNotNull(notice.publicVersion)
        assertEquals("Ready", notice.extras.getCharSequence(Notification.EXTRA_TEXT).toString())
    }

    @Test fun anOrdinaryAlertStillFollowsTheRequestSwitch() {
        app.setNotificationPreferences(DeviceNotificationPreferences(input = false))
        app.notifier().postNotify(reminder.copy(kind = "alert", id = "ordinary"))
        assertTrue(manager.activeNotifications.isEmpty())
    }

    @Test fun quietHoursStillPostTheReminderWithoutASound() {
        app.setNotificationPreferences(DeviceNotificationPreferences())
        app.notifier().postNotify(reminder.copy(quiet = true))
        val notice = posted()
        assertNull(notice.sound)
        assertNull(notice.vibrate)
    }
}
