package persona.platform.phonetools.control

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.net.Uri
import androidx.core.net.toUri
import java.util.concurrent.atomic.AtomicReference
import persona.platform.phonetools.R

/** Receives what the person picks on a remote screen control notification. */
internal fun interface PhoneControlNotificationHandler {
    fun onNotificationAction(action: String, taskId: String)
}

/** Routes notification actions to the live runtime; one per process (one pairing at a time). */
internal object PhoneControlNotificationBridge {
    private val handler = AtomicReference<PhoneControlNotificationHandler?>(null)

    fun register(h: PhoneControlNotificationHandler) = handler.set(h)

    fun unregister(h: PhoneControlNotificationHandler) {
        val _ = handler.compareAndSet(h, null)
    }

    fun dispatch(action: String, taskId: String) {
        handler.get()?.onNotificationAction(action, taskId)
    }
}

/** The notification's buttons; not exported, so only Persona's own pending intents reach it. */
class PhoneControlNotificationReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val action = intent.action ?: return
        val taskId = intent.getStringExtra(PhoneControlNotifications.EXTRA_TASK_ID).orEmpty()
        PhoneControlNotificationBridge.dispatch(action, taskId)
    }
}

/**
 * The heads-up notification shown when a remote screen control task needs the person (`waiting_on_phone`): what it
 * waits for, with Take over (also on tap) and Stop. It goes away when the person answers it, the task moves on or ends.
 * Nothing is posted when notifications are off for Persona or for this channel; the overlay still shows the request.
 */
internal class PhoneControlNotifications(context: Context) {
    private val appContext = context.applicationContext
    private val manager: NotificationManager? get() = appContext.getSystemService(NotificationManager::class.java)

    /** Posts or replaces the request; false when it could not be shown. */
    fun showAttention(request: AttentionRequest, appLabel: String?): Boolean {
        val nm = manager ?: return false
        return runCatching {
            nm.createNotificationChannel(
                NotificationChannel(
                    CHANNEL_ATTENTION,
                    appContext.getString(R.string.phonetools_control_notif_channel),
                    NotificationManager.IMPORTANCE_HIGH,
                ),
            )
            if (!nm.areNotificationsEnabled() || nm.getNotificationChannel(CHANNEL_ATTENTION)?.importance == NotificationManager.IMPORTANCE_NONE) {
                return@runCatching false
            }
            val title = if (appLabel.isNullOrBlank()) {
                appContext.getString(R.string.phonetools_control_notif_title)
            } else {
                appContext.getString(R.string.phonetools_control_notif_title_app, appLabel)
            }
            val notification = Notification.Builder(appContext, CHANNEL_ATTENTION)
                .setSmallIcon(persona.core.designsystem.R.drawable.ic_stat)
                .setContentTitle(title)
                .setContentText(request.reason)
                .setStyle(Notification.BigTextStyle().bigText(request.reason))
                .setCategory(Notification.CATEGORY_REMINDER)
                .setVisibility(Notification.VISIBILITY_PRIVATE)
                .setOnlyAlertOnce(true)
                .setAutoCancel(true)
                .setContentIntent(pendingIntent(ACTION_TAKE_OVER, request.taskId, REQUEST_TAP))
                .addAction(
                    Notification.Action.Builder(
                        null,
                        appContext.getString(R.string.phonetools_overlay_action_take_over),
                        pendingIntent(ACTION_TAKE_OVER, request.taskId, REQUEST_TAKE_OVER),
                    ).build(),
                )
                .addAction(
                    Notification.Action.Builder(
                        null,
                        appContext.getString(R.string.phonetools_overlay_action_stop),
                        pendingIntent(ACTION_STOP, request.taskId, REQUEST_STOP),
                    ).build(),
                )
                .build()
            nm.notify(NOTIFICATION_ID, notification)
            true
        }.getOrDefault(false)
    }

    fun cancelAttention() {
        val _ = runCatching { manager?.cancel(NOTIFICATION_ID) }
    }

    private fun pendingIntent(action: String, taskId: String, requestCode: Int): PendingIntent {
        val intent = Intent(appContext, PhoneControlNotificationReceiver::class.java)
            .setAction(action)
            .setData("persona-phone-control://task/$requestCode/${Uri.encode(taskId)}".toUri())
            .putExtra(EXTRA_TASK_ID, taskId)
        return PendingIntent.getBroadcast(appContext, requestCode, intent, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
    }

    companion object {
        const val CHANNEL_ATTENTION = "phone_control_attention"
        const val ACTION_TAKE_OVER = "persona.platform.phonetools.control.TAKE_OVER"
        const val ACTION_STOP = "persona.platform.phonetools.control.STOP"
        const val EXTRA_TASK_ID = "task_id"
        const val NOTIFICATION_ID = 41_001
        private const val REQUEST_TAP = 41_010
        private const val REQUEST_TAKE_OVER = 41_011
        private const val REQUEST_STOP = 41_012
    }
}
