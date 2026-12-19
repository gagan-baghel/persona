package persona.platform.notify

import android.Manifest
import android.app.Notification
import android.app.NotificationManager
import androidx.test.core.app.ApplicationProvider
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import persona.core.contracts.ServerEvent
import persona.core.contracts.api.DeviceNotificationPreferences
import persona.core.contracts.api.ExtensionNotificationActionRecord
import persona.core.contracts.api.ExtensionNotificationScope
import persona.core.contracts.api.ExtensionUi

/**
 * T13402-16: [Notifier.postNotify] routes a categorized extension alert to `ext.<extension>.<category>` (creating
 * the channel lazily) while an uncategorized alert keeps the shared `alert` channel and the Needs-you input gate
 * still suppresses categorized alerts when request notifications are off.
 */
@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], application = NotifyRestoreApplication::class)
class ExtensionAlertChannelNotifierTest {
    private lateinit var app: NotifyRestoreApplication
    private lateinit var manager: NotificationManager

    @Before fun setUp() {
        app = ApplicationProvider.getApplicationContext()
        shadowOf(app).grantPermissions(Manifest.permission.POST_NOTIFICATIONS)
        manager = app.getSystemService(NotificationManager::class.java)
        // The extension payload has no routable action scope in this fixture; postNotify still builds the alert.
        app.extensions = object : ExtensionNotificationEnvironment {
            override fun currentScope(): ExtensionNotificationScope? = null
            override fun extensionUi(record: ExtensionNotificationActionRecord): ExtensionUi? = null
        }
    }

    private fun categorizedEvent(id: String, extension: String = "example-gateway", category: String = "digest") =
        (ServerEvent.decode("""{
            "type":"notify","kind":"alert","machine_id":"","session_id":"",
            "title":"Extension alert","body":"Something happened","id":"$id",
            "extension_notification":{"extension":"$extension","category":"$category"}
        }""") as persona.core.contracts.NotifyEvent)

    @Test fun categorizedAlertPostsOnItsOwnChannelAndCreatesTheGroup() {
        app.setNotificationPreferences(DeviceNotificationPreferences(input = true))
        val notifier = app.notifier()

        notifier.postNotify(categorizedEvent("cat-alert-1"))

        val notice = manager.activeNotifications.single { it.tag == "alert:id:cat-alert-1" }.notification
        assertEquals("ext.example-gateway.digest", notice.channelId)

        val channel = manager.getNotificationChannel("ext.example-gateway.digest")
        assertNotNull("the lazy category channel must exist", channel)
        // Lazy creation uses the id-derived temporary name and HIGH importance until the connect sync renames it.
        assertEquals("example-gateway · digest", channel!!.name.toString())
        assertEquals(NotificationManager.IMPORTANCE_HIGH, channel.importance)
        assertEquals("ext.example-gateway", channel.group)
        assertNotNull(manager.getNotificationChannelGroup("ext.example-gateway"))
    }

    @Test fun uncategorizedAlertStillPostsOnTheSharedAlertChannel() {
        app.setNotificationPreferences(DeviceNotificationPreferences(input = true))
        val notifier = app.notifier()

        notifier.postNotify(persona.core.contracts.NotifyEvent(
            kind = "alert", machineId = "", sessionId = "", title = "Plain alert", id = "plain-1",
        ))

        val notice = manager.activeNotifications.single { it.tag == "alert:id:plain-1" }.notification
        assertEquals(Notifier.CH_ALERT, notice.channelId)
    }

    @Test fun categorizedAlertUsesTheDeliveringGroupsLockScreenPreference() {
        app.setNotificationPreferences(DeviceNotificationPreferences(input = true, lockDetails = true))
        app.notifier().postNotify(
            categorizedEvent("private-alert"),
            DeviceNotificationPreferences(input = true, lockDetails = false),
        )

        val notice = manager.activeNotifications.single { it.tag == "alert:id:private-alert" }.notification
        assertEquals("ext.example-gateway.digest", notice.channelId)
        assertEquals(Notification.VISIBILITY_PRIVATE, notice.visibility)
        assertNotNull(notice.publicVersion)
    }

    @Test fun theInputGateStillBlocksCategorizedAlerts() {
        app.setNotificationPreferences(DeviceNotificationPreferences(input = false))
        val notifier = app.notifier()

        notifier.postNotify(categorizedEvent("cat-muted-1", category = "reminders"))

        assertTrue(manager.activeNotifications.none { it.tag == "alert:id:cat-muted-1" })
    }

    @Test fun aCategoryOnADifferentExtensionUsesThatExtensionsNamespace() {
        app.setNotificationPreferences(DeviceNotificationPreferences(input = true))
        val notifier = app.notifier()

        notifier.postNotify(categorizedEvent("cat-health-1", extension = "health-reminders", category = "checkup"))

        val notice = manager.activeNotifications.single { it.tag == "alert:id:cat-health-1" }.notification
        assertEquals("ext.health-reminders.checkup", notice.channelId)
        assertNotNull(manager.getNotificationChannel("ext.health-reminders.checkup"))
        assertNotNull(manager.getNotificationChannelGroup("ext.health-reminders"))
    }
}
