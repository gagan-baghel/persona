package persona.platform.phonetools.control

import android.app.Notification
import android.os.Bundle
import android.service.notification.NotificationListenerService
import android.service.notification.StatusBarNotification
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow

/**
 * Feeds [PhoneControlGateState.notificationBuffer] with incoming notifications, so remote screen control can read or
 * fill a verification code (`read_verification_code`, `fill_verification_code`, `otp_consume`).
 *
 * The person grants it in Android's notification access settings. It records nothing unless remote screen control and
 * "Verification codes from notifications" are both on: every callback checks that first and returns without
 * allocating. Entries stay in memory only (bounded, cleared when either switch turns off), Persona's own
 * notifications are skipped, and nothing here is logged.
 *
 * It is also the component the Music phone tools name to MediaSessionManager.getActiveSessions (MediaAccess in
 * MediaTool.kt): Android lists other apps' media sessions only to an allowed notification listener, so the one grant
 * covers both. Those tools read no notifications.
 */
class PhoneControlNotificationListener : NotificationListenerService() {

    override fun onListenerConnected() {
        super.onListenerConnected()
        connected.value = true
        if (!PhoneControlGateState.isOtpIngestionActive()) return
        // Codes that arrived while the listener was unbound (for example right after access was granted).
        val _ = runCatching { activeNotifications?.forEach(::record) }
    }

    override fun onListenerDisconnected() {
        connected.value = false
        super.onListenerDisconnected()
    }

    override fun onNotificationPosted(sbn: StatusBarNotification?) {
        if (!PhoneControlGateState.isOtpIngestionActive()) return
        if (sbn != null) record(sbn)
    }

    private fun record(sbn: StatusBarNotification) {
        val entry = entryOf(
            key = sbn.key.orEmpty(),
            packageName = sbn.packageName.orEmpty(),
            postTime = sbn.postTime,
            extras = sbn.notification?.extras,
            ownPackage = packageName,
        ) ?: return
        PhoneControlGateState.recordNotification(entry)
    }

    companion object {
        private val connected = MutableStateFlow(false)

        /** True while Android has the listener bound, which means notification access is granted. */
        val isConnected: StateFlow<Boolean> = connected.asStateFlow()

        /**
         * The buffered form of one notification: title, text (the expanded text when there is one) and sub text.
         * Null for Persona's own notifications and for notifications without any text.
         */
        internal fun entryOf(
            key: String,
            packageName: String,
            postTime: Long,
            extras: Bundle?,
            ownPackage: String,
            now: () -> Long = System::currentTimeMillis,
        ): NotificationEntry? {
            if (packageName == ownPackage || extras == null) return null
            val title = extras.getCharSequence(Notification.EXTRA_TITLE)?.toString().orEmpty()
            val bigText = extras.getCharSequence(Notification.EXTRA_BIG_TEXT)?.toString().orEmpty()
            val text = bigText.ifBlank { extras.getCharSequence(Notification.EXTRA_TEXT)?.toString().orEmpty() }
            val subText = extras.getCharSequence(Notification.EXTRA_SUB_TEXT)?.toString().orEmpty()
            if (title.isBlank() && text.isBlank()) return null
            val postedAt = postTime.takeIf { it > 0L } ?: now()
            return NotificationEntry(
                id = "$key:$postedAt",
                packageName = packageName,
                title = title,
                text = text,
                subText = subText,
                postedAtMs = postedAt,
            )
        }

        internal fun setConnectedForTest(value: Boolean) {
            connected.value = value
        }
    }
}
