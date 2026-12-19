package persona.platform.phonetools.control

import android.app.NotificationManager
import android.content.Context
import android.content.Intent
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

/** The `waiting_on_phone` notification (A8): what it says, its two actions, and where a tap on them goes. */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en")
class PhoneControlNotificationsTest {
    private val context: Context = ApplicationProvider.getApplicationContext()
    private val manager = context.getSystemService(NotificationManager::class.java)

    @Test
    fun postsTheRequestWithTakeOverAndStopAndCancelsIt() {
        val notifications = PhoneControlNotifications(context)
        val request = AttentionRequest(taskId = "t1", waitingFor = "payment", reason = "Confirm the payment", app = "com.example.shop")
        assertTrue(notifications.showAttention(request, appLabel = "Shop"))

        val posted = shadowOf(manager).allNotifications.single()
        assertEquals(PhoneControlNotifications.CHANNEL_ATTENTION, posted.channelId)
        assertEquals(NotificationManager.IMPORTANCE_HIGH, manager.getNotificationChannel(PhoneControlNotifications.CHANNEL_ATTENTION).importance)
        assertEquals("Persona needs you in Shop", shadowOf(posted).contentTitle.toString())
        assertEquals("Confirm the payment", shadowOf(posted).contentText.toString())
        assertEquals(listOf("Take over", "Stop"), posted.actions.map { it.title.toString() })

        // The same request again replaces it instead of stacking a second one.
        assertTrue(notifications.showAttention(request, appLabel = null))
        assertEquals(1, shadowOf(manager).allNotifications.size)
        assertEquals("Persona needs you on this phone", shadowOf(shadowOf(manager).allNotifications.single()).contentTitle.toString())

        notifications.cancelAttention()
        assertTrue(shadowOf(manager).allNotifications.isEmpty())
    }

    @Test
    fun nothingIsPostedWhileNotificationsAreOff() {
        shadowOf(manager).setNotificationsEnabled(false)
        val shown = PhoneControlNotifications(context).showAttention(AttentionRequest("t1", "hand_to_user", "Unlock"), null)
        assertFalse(shown)
        assertTrue(shadowOf(manager).allNotifications.isEmpty())
    }

    @Test
    fun theReceiverRoutesActionsToTheRegisteredHandler() {
        val seen = mutableListOf<Pair<String, String>>()
        val handler = PhoneControlNotificationHandler { action, taskId -> val _ = seen.add(action to taskId) }
        PhoneControlNotificationBridge.register(handler)
        val receiver = PhoneControlNotificationReceiver()
        receiver.onReceive(
            context,
            Intent(PhoneControlNotifications.ACTION_STOP).putExtra(PhoneControlNotifications.EXTRA_TASK_ID, "t1"),
        )
        PhoneControlNotificationBridge.unregister(handler)
        receiver.onReceive(context, Intent(PhoneControlNotifications.ACTION_TAKE_OVER))
        assertEquals(listOf(PhoneControlNotifications.ACTION_STOP to "t1"), seen)
    }
}
